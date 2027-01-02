package irc

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/colinsurprenant/parley/internal/stream"
)

// stop ends the server with sig and waits until the process is gone.
func (s *ergoServer) stop(t *testing.T, sig syscall.Signal) {
	t.Helper()
	if err := s.cmd.Process.Signal(sig); err != nil {
		t.Fatalf("signal ergo: %v", err)
	}
	gone := make(chan struct{})
	go func() { _ = s.cmd.Wait(); close(gone) }()
	select {
	case <-gone:
	case <-time.After(15 * time.Second):
		_ = s.cmd.Process.Kill()
		<-gone
		t.Fatalf("ergo did not end on %v and was killed", sig)
	}
}

// start runs the stopped server again, on the same port and datastore.
func (s *ergoServer) start(t *testing.T) {
	t.Helper()
	next := exec.Command(s.cmd.Path, s.cmd.Args[1:]...)
	next.Dir, next.Stdout, next.Stderr = s.cmd.Dir, s.cmd.Stdout, s.cmd.Stderr
	if err := next.Start(); err != nil {
		t.Fatalf("start ergo again: %v", err)
	}
	s.cmd = next
}

// logLines collects what a stream says about its connection.
type logLines struct {
	mu    sync.Mutex
	lines []string
}

func (l *logLines) logf(format string, a ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(format, a...))
}

func (l *logLines) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.lines...)
}

// waitFor blocks until n lines have been said.
func (l *logLines) waitFor(t *testing.T, n int) []string {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if got := l.all(); len(got) >= n {
			return got
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("the stream said %q, want %d line(s)", l.all(), n)
	return nil
}

// openWith is newStream with options.
func openWith(t *testing.T, srv *ergoServer, channel, nick string, opts ...Option) *Stream {
	t.Helper()
	spec, err := ParseSpec("irc://" + srv.Addr + "/" + strings.TrimPrefix(channel, "#"))
	if err != nil {
		t.Fatalf("ParseSpec: %v", err)
	}
	s, err := Open(spec, nick, NewStateCredentials(srv.State, nick), opts...)
	if err != nil {
		t.Fatalf("Open as %s: %v", nick, err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// TestAWaitOutlivesAServerRestart is what a front lives through: it is blocked in
// one Wait when the server stops, and that same Wait returns the first post made
// after the restart, marked as a gap because the history went with the server.
func TestAWaitOutlivesAServerRestart(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		t.Run(sig.String(), func(t *testing.T) {
			srv := startErgo(t, testHistory)
			channel := fmtChannel(t)
			var log logLines
			a := openWith(t, srv, channel, "alpha", KeepConnected(log.logf))
			mustSend(t, newStream(t, srv, channel, "beta"), "before the restart")
			_, cursor := mustRead(t, a, "")

			type waited struct {
				d   *stream.Delivery
				err error
			}
			done := make(chan waited, 1)
			go func() {
				d, err := stream.NewDeliverer(a, "alpha").Wait(testContext(t), cursor, 15*time.Second, 50*time.Millisecond)
				done <- waited{d, err}
			}()
			srv.stop(t, sig)
			log.waitFor(t, 1)
			srv.start(t)
			log.waitFor(t, 2)
			mustSend(t, newStream(t, srv, channel, "beta"), "after the restart")

			got := <-done
			if got.err != nil {
				t.Fatalf("the Wait across the restart failed: %v", got.err)
			}
			if b := bodies(got.d.Messages); len(b) != 1 || b[0] != "after the restart" {
				t.Errorf("the Wait returned %q, want the post made after the restart", b)
			}
			if !got.d.Gap {
				t.Error("the delivery does not say that history was lost")
			}
			lines := log.all()
			if len(lines) != 2 || !strings.HasPrefix(lines[0], "lost the connection to "+srv.Addr) || !strings.HasPrefix(lines[1], "connected to "+srv.Addr+" again after ") {
				t.Errorf("the stream said %q, want one line at each end of the outage", lines)
			}
		})
	}
}

// TestAWaitOutlivesTwoRestarts: with no peer posting between them, both fall inside
// one Wait, which then meets two gaps. They are one to the session: what it missed
// is everything after the position it had.
func TestAWaitOutlivesTwoRestarts(t *testing.T) {
	srv := startErgo(t, testHistory)
	channel := fmtChannel(t)
	var log logLines
	a := openWith(t, srv, channel, "alpha", KeepConnected(log.logf))
	mustSend(t, newStream(t, srv, channel, "beta"), "before the restarts")
	_, cursor := mustRead(t, a, "")

	type waited struct {
		d   *stream.Delivery
		err error
	}
	done := make(chan waited, 1)
	go func() {
		d, err := stream.NewDeliverer(a, "alpha").Wait(testContext(t), cursor, 15*time.Second, 50*time.Millisecond)
		done <- waited{d, err}
	}()
	for n := range 2 {
		srv.stop(t, syscall.SIGTERM)
		log.waitFor(t, 2*n+1)
		srv.start(t)
		log.waitFor(t, 2*n+2)
		// Finding the gap takes three requests, and the read after it a fourth: only
		// then is the next one the post's.
		c := heldConn(t, a)
		waitAnswered(t, c, 3)
		asked := c.labels.Load()
		// The session's own post is not delivered back to it, so the Wait goes on,
		// from a position in this history that the next restart takes away.
		mustSend(t, newStream(t, srv, channel, "alpha"), "its own")
		waitAnswered(t, c, asked)
	}
	mustSend(t, newStream(t, srv, channel, "beta"), "after the restarts")
	got := <-done
	if got.err != nil {
		t.Fatalf("the Wait across two restarts failed: %v", got.err)
	}
	if b := bodies(got.d.Messages); len(b) != 1 || b[0] != "after the restarts" || !got.d.Gap || got.d.GapCursor != cursor {
		t.Errorf("the Wait returned %q (gap %v after %q), want the last post and the gap after %q", b, got.d.Gap, got.d.GapCursor, cursor)
	}
}

// TestAPostInHandIsNotHeldThroughAnOutage: the server goes while the Wait is still
// in its quiet window. The post it has is in no history any more, so it is handed
// over at once and not when there is a server again.
func TestAPostInHandIsNotHeldThroughAnOutage(t *testing.T) {
	srv := startErgo(t, testHistory)
	channel := fmtChannel(t)
	a := openWith(t, srv, channel, "alpha", KeepConnected(t.Logf))
	b := newStream(t, srv, channel, "beta")
	mustSend(t, b, "before")
	_, cursor := mustRead(t, a, "")

	const debounce = 10 * time.Second
	c := heldConn(t, a)
	asked := c.labels.Load()
	type waited struct {
		msgs []stream.Message
		err  error
	}
	done := make(chan waited, 1)
	go func() {
		msgs, _, err := a.Wait(testContext(t), cursor, 10*time.Second, debounce)
		done <- waited{msgs, err}
	}()
	waitAnswered(t, c, asked)
	asked = c.labels.Load()
	mustSend(t, b, "just before the server went")
	waitAnswered(t, c, asked)
	start := time.Now()
	srv.stop(t, syscall.SIGKILL)
	got := <-done
	if bs := bodies(got.msgs); got.err != nil || len(bs) != 1 || bs[0] != "just before the server went" {
		t.Errorf("the Wait returned (%q, %v), want the post it had", bs, got.err)
	}
	if elapsed := time.Since(start); elapsed > debounce/2 {
		t.Errorf("the post was held for %v after the server went", elapsed)
	}
}

// TestAReadCutShortIsMadeAgain: the server dies with a request unanswered, which
// is the other way for a read to find out.
func TestAReadCutShortIsMadeAgain(t *testing.T) {
	srv := startErgo(t, testHistory)
	channel := fmtChannel(t)
	var log logLines
	a := openWith(t, srv, channel, "alpha", KeepConnected(log.logf))
	mustSend(t, a, "before the restart")
	_, cursor := mustRead(t, a, "")

	srv.pause(t)
	done := make(chan error, 1)
	go func() {
		_, _, err := a.Read(testContext(t), cursor)
		done <- err
	}()
	waitForRequest(t, heldConn(t, a))
	srv.stop(t, syscall.SIGKILL)
	log.waitFor(t, 1)
	srv.start(t)
	if err := <-done; !errors.Is(err, stream.ErrHistoryGap) {
		t.Fatalf("the read across the restart returned %v, want a history gap", err)
	}
}

// waitForRequest blocks until a request is waiting for its answer on c.
func waitForRequest(t *testing.T, c *conn) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		n := len(c.waiters)
		c.mu.Unlock()
		if n > 0 {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("no request was made")
}

// waitAnswered blocks until c has made a request after the first n and has none
// left to answer, which is when a Wait on it has read what there is.
func waitAnswered(t *testing.T, c *conn, n uint64) {
	t.Helper()
	deadline, quiet := time.Now().Add(10*time.Second), 0
	for time.Now().Before(deadline) {
		c.mu.Lock()
		open := len(c.waiters)
		c.mu.Unlock()
		// One read can be two requests, so a moment with none open is not enough.
		if quiet++; open > 0 || c.labels.Load() <= n {
			quiet = 0
		}
		if quiet >= 20 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the connection's requests were not made and answered in time")
}

// TestAnOutageKeepsEveryBound: waiting for a server is still a Wait, so it ends
// at its timeout as a quiet one, and a cancel or a Close ends it at once.
func TestAnOutageKeepsEveryBound(t *testing.T) {
	srv := startErgo(t, testHistory)
	channel := fmtChannel(t)
	var log logLines
	a := openWith(t, srv, channel, "alpha", KeepConnected(log.logf))
	mustSend(t, a, "before the outage")
	_, cursor := mustRead(t, a, "")
	srv.stop(t, syscall.SIGKILL)

	start := time.Now()
	msgs, next, err := a.Wait(testContext(t), cursor, 400*time.Millisecond, 50*time.Millisecond)
	if err != nil || len(msgs) != 0 || next != cursor {
		t.Errorf("a Wait that ended in the outage returned (%q, %q, %v), want nothing, the same cursor and no error", bodies(msgs), next, err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("the Wait took %v, past its bound", elapsed)
	}

	wait := func(ctx context.Context) chan error {
		done := make(chan error, 1)
		go func() {
			_, _, err := a.Wait(ctx, cursor, time.Hour, 50*time.Millisecond)
			done <- err
		}()
		time.Sleep(50 * time.Millisecond)
		return done
	}
	ended := func(what string, done chan error) error {
		t.Helper()
		select {
		case err := <-done:
			return err
		case <-time.After(maxRetryDelay + 5*time.Second):
			t.Fatalf("the Wait did not end after %s", what)
			return nil
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := wait(ctx)
	start = time.Now()
	cancel()
	if err := ended("a cancel", done); !errors.Is(err, context.Canceled) {
		t.Errorf("a cancelled Wait returned %v, want context.Canceled", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("the cancel took %v to end the Wait", elapsed)
	}

	done = wait(context.Background())
	start = time.Now()
	a.Close()
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("Close took %v: it waited behind the outage", elapsed)
	}
	if err := ended("a Close", done); !errors.Is(err, errClosed) {
		t.Errorf("a Wait on a closed stream returned %v, want errClosed", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("the Close took %v to end the Wait", elapsed)
	}
	if lines := log.all(); len(lines) != 1 {
		t.Errorf("the stream said %q, want one line for one outage", lines)
	}
}

// TestWhatKeepConnectedDoesNotRetry: a front must still end when trying again
// cannot help, or nobody learns that it never will.
func TestWhatKeepConnectedDoesNotRetry(t *testing.T) {
	t.Run("a first connection", func(t *testing.T) {
		var log logLines
		a := openWith(t, &ergoServer{Addr: "127.0.0.1:" + freePort(t), State: t.TempDir()}, "#x", "alpha", KeepConnected(log.logf))
		start := time.Now()
		if _, _, err := a.Wait(testContext(t), "", 10*time.Second, 0); !errors.Is(err, syscall.ECONNREFUSED) {
			t.Errorf("a Wait with no server returned %v, want connection refused", err)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Errorf("it took %v to say so", elapsed)
		}
		if lines := log.all(); len(lines) != 0 {
			t.Errorf("the stream said %q about an outage that is not one", lines)
		}
	})
	t.Run("a refusal", func(t *testing.T) {
		srv := startErgo(t, testHistory)
		a := openWith(t, srv, fmtChannel(t), "alpha", KeepConnected(t.Logf))
		mustSend(t, a, "before")
		_, cursor := mustRead(t, a, "")
		// The account is there and the password held for it is not its own.
		if err := os.WriteFile(passwordPath(srv, "alpha"), []byte(strings.Repeat("0", 2*passwordBytes)+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		heldConn(t, a).nc.Close()
		_, _, err := a.Read(testContext(t), cursor)
		if err == nil || errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("a read the server refuses the login for returned %v, want the refusal", err)
		}
	})
	t.Run("an ERROR before the join", func(t *testing.T) {
		near, far := net.Pipe()
		defer near.Close()
		go io.Copy(io.Discard, far)
		go io.WriteString(far, "ERROR :You are not welcome\r\n")
		if err := newTestConn(near).register(testContext(t)); err == nil || isLost(err) {
			t.Errorf("the handshake ended with (%v, lost %v), want a refusal and not a lost connection", err, isLost(err))
		}
		// After the join it is how a server closes a connection it had taken, and
		// the next handshake says whether it would have another.
		c := newTestConn(near)
		c.dispatch(line{command: "ERROR", params: []string{"Closing link"}})
		if !isLost(c.connErr()) {
			t.Errorf("a connection the server closed ended with %v, want a lost connection", c.connErr())
		}
	})
	t.Run("a line that does not fit", func(t *testing.T) {
		near, far := net.Pipe()
		defer near.Close()
		go func() {
			fmt.Fprintf(far, "%s\r\n", strings.Repeat("x", maxLineLen))
			far.Close()
		}()
		c := newTestConn(near)
		if _, err := c.readLine(); !errors.Is(err, errLineTooLong) || isLost(err) {
			t.Errorf("an over-long line is (%v, lost %v), want errLineTooLong and not a lost connection", err, isLost(err))
		}
		if _, err := c.readLine(); !isLost(err) {
			t.Errorf("the end of the socket is %v, want a lost connection", err)
		}
	})
}

// TestTheDelayGrowsToItsCeiling, and nothing but a read that completes starts it
// over: a server that takes a connection and drops it is not back.
func TestTheDelayGrowsToItsCeiling(t *testing.T) {
	d, steps := firstRetryDelay, 0
	for ; d < maxRetryDelay; steps++ {
		next := nextDelay(d)
		if next != 2*d && next != maxRetryDelay {
			t.Fatalf("after %v comes %v", d, next)
		}
		d = next
	}
	if steps > 10 || nextDelay(d) != maxRetryDelay {
		t.Errorf("%d steps to %v and then %v, want a few steps to the ceiling and to stay there", steps, d, nextDelay(d))
	}

	s := &Stream{keep: true, logf: func(string, ...any) {}, gone: make(chan struct{})}
	s.out.up = true
	lost := &lostError{errors.New("gone")}
	for range 2 {
		if err := s.retry(context.Background(), lost); err != nil {
			t.Fatalf("retry: %v", err)
		}
	}
	if s.out.delay != 4*firstRetryDelay {
		t.Errorf("after two failures the next wait is %v, want %v", s.out.delay, 4*firstRetryDelay)
	}
	s.answered()
	if err := s.retry(context.Background(), lost); err != nil || s.out.delay != 2*firstRetryDelay {
		t.Errorf("an outage after a completed read goes on at %v (%v), want it to start over", s.out.delay, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.retry(ctx, lost); !errors.Is(err, context.Canceled) || isLost(err) {
		t.Errorf("a retry for a caller that is gone returned %v, want its cancel and nothing to retry", err)
	}
}

// TestASendWaitsOnlyForItsConnection: DialFor rides out a server that is being
// started, posts once, and gives up at its bound with nothing posted.
func TestASendWaitsOnlyForItsConnection(t *testing.T) {
	srv := startErgo(t, testHistory)
	channel := fmtChannel(t)
	srv.stop(t, syscall.SIGTERM)

	var log logLines
	start := time.Now()
	_, err := openWith(t, srv, channel, "alpha", DialFor(300*time.Millisecond, log.logf)).Send(testContext(t), "never")
	if !errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, stream.ErrOutcomeUnknown) {
		t.Errorf("a send with no server returned %v, want connection refused and a known outcome", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("it gave up after %v, with a bound of 300ms", elapsed)
	}
	if lines := log.all(); len(lines) != 1 || !strings.Contains(lines[0], "nothing has been sent") {
		t.Errorf("the send said %q, want one line", lines)
	}

	var again logLines
	a := openWith(t, srv, channel, "alpha", DialFor(15*time.Second, again.logf))
	done := make(chan error, 1)
	go func() {
		_, err := a.Send(testContext(t), "sent once the server was there")
		done <- err
	}()
	again.waitFor(t, 1)
	srv.start(t)
	if err := <-done; err != nil {
		t.Fatalf("the send did not ride out the start: %v", err)
	}
	msgs, _ := mustRead(t, newStream(t, srv, channel, "beta"), "")
	if b := bodies(msgs); len(b) != 1 || b[0] != "sent once the server was there" {
		t.Errorf("the channel holds %q, want the post once", b)
	}
}

// TestASendCutOffIsNeitherRepeatedNorCalledAFailure (issue #7): the server took
// the post and the answer never arrived. Whatever the options, the sender is told
// that it cannot know, and the channel holds the post once.
func TestASendCutOffIsNeitherRepeatedNorCalledAFailure(t *testing.T) {
	srv := startErgo(t, testHistory)
	channel := fmtChannel(t)
	r := startRelay(t, srv.Addr)
	a := openWith(t, &ergoServer{Addr: r.l.Addr().String(), State: t.TempDir()}, channel, "alpha", KeepConnected(t.Logf))
	mustSend(t, a, "before")
	_, cursor := mustRead(t, a, "")

	// The post goes through and its answer does not. The relay stays up, so a
	// stream that tried again would get there.
	r.mu.Lock()
	first, posts := r.conns[0], r.posts
	r.mu.Unlock()
	first.muted.Store(true)
	done := make(chan error, 1)
	go func() {
		_, err := a.Send(testContext(t), "cut off")
		done <- err
	}()
	b := newStream(t, srv, channel, "beta")
	msgs, next, err := b.Wait(testContext(t), cursor, 10*time.Second, 50*time.Millisecond)
	if got := bodies(msgs); err != nil || len(got) != 1 || got[0] != "cut off" {
		t.Fatalf("the channel got (%q, %v), want the post", got, err)
	}
	first.client.Close()
	if err := <-done; !errors.Is(err, stream.ErrOutcomeUnknown) {
		t.Errorf("a send cut off returned %v, want ErrOutcomeUnknown", err)
	}
	// A call that returned has nothing left to send.
	r.mu.Lock()
	if n := r.posts - posts; n != 1 {
		t.Errorf("the post went out %d times, want once", n)
	}
	r.mu.Unlock()
	msgs, _, err = b.Read(testContext(t), next)
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if got := bodies(msgs); len(got) != 0 {
		t.Errorf("the channel holds %q after the post, want nothing more", got)
	}
}

// TestASendThatNeverWentOutSaysSo: a failure before the first byte is a plain one,
// so that the sender may try again.
func TestASendThatNeverWentOutSaysSo(t *testing.T) {
	srv := startErgo(t, testHistory)
	a := newStream(t, srv, fmtChannel(t), "alpha")
	mustSend(t, a, "before")
	c := heldConn(t, a)
	// Another write has the connection, and the caller's time runs out behind it.
	c.wsem <- struct{}{}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, err := a.Send(ctx, "never written")
	<-c.wsem
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, stream.ErrOutcomeUnknown) {
		t.Errorf("a send that wrote nothing returned %v, want the deadline and a known outcome", err)
	}

	c.fail(errors.New("gone"))
	var unsent *unsentError
	if _, err := c.request(testContext(t), nil); !errors.As(err, &unsent) {
		t.Errorf("a request on a dead connection returned %v, want it marked as unsent", err)
	}
}

// shortWrite is a socket whose write fails after n bytes.
type shortWrite struct {
	net.Conn
	n int
}

func (s *shortWrite) Write([]byte) (int, error) { return s.n, syscall.EPIPE }

// TestAWriteThatTookNoBytesIsUnsent: the count is the socket's own word on whether
// anything left.
func TestAWriteThatTookNoBytesIsUnsent(t *testing.T) {
	for n, want := range map[int]bool{0: true, 1: false} {
		near, far := net.Pipe()
		defer far.Close()
		err := newTestConn(&shortWrite{near, n}).writeLines(testContext(t), line{command: "PING"})
		var unsent *unsentError
		if errors.As(err, &unsent) != want || !isLost(err) {
			t.Errorf("a write that failed after %d byte(s) returned %v (unsent %v), want unsent %v and a lost connection", n, err, !want, want)
		}
	}
}

// relay stands between a stream and its server, to lose a connection at a chosen
// point.
type relay struct {
	l    net.Listener
	addr string // the server's

	mu    sync.Mutex
	conns []*relayed
	// cutAt closes the relay and every connection through it when this many
	// CHATHISTORY requests have been made, before the last one is passed on.
	cutAt, asked int
	// posts counts the messages passed on whole.
	posts int
}

// relayed is one connection through a relay. While it is muted, what the server
// says on it goes nowhere.
type relayed struct {
	client, server net.Conn
	muted          atomic.Bool
}

func startRelay(t *testing.T, addr string) *relay {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r := &relay{l: l, addr: addr}
	t.Cleanup(r.close)
	go func() {
		for {
			client, err := l.Accept()
			if err != nil {
				return
			}
			server, err := net.Dial("tcp", addr)
			if err != nil {
				client.Close()
				continue
			}
			c := &relayed{client: client, server: server}
			r.mu.Lock()
			r.conns = append(r.conns, c)
			r.mu.Unlock()
			go r.forward(c)
			go func() {
				defer client.Close()
				buf := make([]byte, 64<<10)
				for {
					n, err := server.Read(buf)
					if err != nil {
						return
					}
					if !c.muted.Load() {
						client.Write(buf[:n])
					}
				}
			}()
		}
	}()
	return r
}

// forward passes on what the client says, a line at a time.
func (r *relay) forward(c *relayed) {
	defer c.server.Close()
	in := bufio.NewReader(c.client)
	for {
		l, err := in.ReadString('\n')
		if err != nil {
			return
		}
		if strings.Contains(l, "CHATHISTORY") {
			r.mu.Lock()
			r.asked++
			cut := r.cutAt > 0 && r.asked >= r.cutAt
			r.mu.Unlock()
			if cut {
				r.close()
				return
			}
		}
		// Counted first: whoever sees the post must find it counted.
		if strings.HasPrefix(l, "BATCH -") {
			r.mu.Lock()
			r.posts++
			r.mu.Unlock()
		}
		io.WriteString(c.server, l)
	}
}

// cutAfter cuts the relay at the n-th CHATHISTORY request from now.
func (r *relay) cutAfter(n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cutAt = r.asked + n
}

func (r *relay) close() {
	r.l.Close()
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range r.conns {
		c.client.Close()
		c.server.Close()
	}
}

// TestPagesInHandAreNotHeldThroughAnOutage: the connection goes between two pages
// of history, and the first is handed over at once, by a Read and by a Wait.
func TestPagesInHandAreNotHeldThroughAnOutage(t *testing.T) {
	for name, read := range map[string]func(*Stream, context.Context, stream.Cursor) ([]stream.Message, stream.Cursor, error){
		"Read": (*Stream).Read,
		"Wait": func(s *Stream, ctx context.Context, c stream.Cursor) ([]stream.Message, stream.Cursor, error) {
			return s.Wait(ctx, c, 15*time.Second, 50*time.Millisecond)
		},
	} {
		t.Run(name, func(t *testing.T) {
			srv := startErgoWith(t, testHistory, 3)
			channel := fmtChannel(t)
			r := startRelay(t, srv.Addr)
			a := openWith(t, &ergoServer{Addr: r.l.Addr().String(), State: t.TempDir()}, channel, "alpha", KeepConnected(t.Logf))
			b := newStream(t, srv, channel, "beta")
			mustSend(t, b, "first")
			// A position from elsewhere, as a front has from its last run: the read
			// that is cut short is alpha's first.
			_, cursor := mustRead(t, b, "")
			for i := range 7 {
				mustSend(t, b, fmt.Sprintf("page %d", i))
			}
			r.cutAfter(2)
			start := time.Now()
			msgs, next, err := read(a, testContext(t), cursor)
			if err != nil || len(msgs) == 0 || len(msgs) >= 7 || string(next) != msgs[len(msgs)-1].ID {
				t.Errorf("returned (%q, %q, %v), want the first page and the position after it", bodies(msgs), next, err)
			}
			if elapsed := time.Since(start); elapsed > 5*time.Second {
				t.Errorf("the page was held for %v", elapsed)
			}
			// The server answered, so what follows is an outage and is waited out.
			if _, _, err := a.Wait(testContext(t), next, 300*time.Millisecond, 0); err != nil {
				t.Errorf("the next Wait ended with %v, want it to wait for the server", err)
			}
		})
	}
}

// TestAFirstReadThatGotOneAnswerIsAnOutageAfterIt: the server answered, so the
// address and the account are right, whatever the answer held and wherever the read
// was when the connection went.
func TestAFirstReadThatGotOneAnswerIsAnOutageAfterIt(t *testing.T) {
	srv := startErgoWith(t, testHistory, 3)
	channel := fmtChannel(t)
	b := newStream(t, srv, channel, "beta")
	for i := range 7 {
		mustSend(t, b, fmt.Sprintf("message %d", i))
	}
	for _, tc := range []struct {
		name, nick string
		saved      bool
	}{
		{"back from the newest", "gamma", false},
		{"nothing after a cursor", "delta", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := startRelay(t, srv.Addr)
			through := &ergoServer{Addr: r.l.Addr().String(), State: t.TempDir()}
			// The front's last run, which left the nick in the channel: its first read
			// now finds nothing new, not even its own arrival.
			last := newStream(t, through, channel, tc.nick)
			_, cursor := mustRead(t, last, "")
			last.Close()
			if !tc.saved {
				cursor = ""
			}
			r.cutAfter(2)
			a := openWith(t, through, channel, tc.nick, KeepConnected(t.Logf))
			msgs, next, err := a.Wait(testContext(t), cursor, 400*time.Millisecond, 0)
			if err != nil || len(msgs) != 0 || next != cursor {
				t.Errorf("the first Wait returned (%q, %q, %v), want it to wait for the server", bodies(msgs), next, err)
			}
			r.mu.Lock()
			defer r.mu.Unlock()
			if r.asked < r.cutAt {
				t.Errorf("the read ended before its second request")
			}
		})
	}
}

// TestAServerThatGoesQuietGetsANewConnection: the socket stays open and nothing
// comes back on it, so waiting on it longer, or asking on it again, is no use.
func TestAServerThatGoesQuietGetsANewConnection(t *testing.T) {
	srv := startErgo(t, testHistory)
	channel := fmtChannel(t)
	r := startRelay(t, srv.Addr)
	a := openWith(t, &ergoServer{Addr: r.l.Addr().String(), State: t.TempDir()}, channel, "alpha", KeepConnected(t.Logf))
	_, cursor := mustRead(t, a, "")
	mustSend(t, newStream(t, srv, channel, "beta"), "said while the line was dead")

	was := replyTimeout
	replyTimeout = 300 * time.Millisecond
	defer func() { replyTimeout = was }()
	r.mu.Lock()
	r.conns[0].muted.Store(true)
	r.mu.Unlock()
	msgs, _, err := a.Read(testContext(t), cursor)
	if b := bodies(msgs); err != nil || len(b) != 1 || b[0] != "said while the line was dead" {
		t.Errorf("Read returned (%q, %v), want the message, read on a second connection", b, err)
	}
}

// TestAMessageInHandOutranksWhatEndedTheConnection: a line nobody can parse ends an
// idle connection, and the next one brings a message. The line was never in the
// history, so it is not the message's to answer for.
func TestAMessageInHandOutranksWhatEndedTheConnection(t *testing.T) {
	srv := startErgo(t, testHistory)
	channel := fmtChannel(t)
	r := startRelay(t, srv.Addr)
	a := openWith(t, &ergoServer{Addr: r.l.Addr().String(), State: t.TempDir()}, channel, "alpha", KeepConnected(t.Logf))
	_, cursor := mustRead(t, a, "")
	r.mu.Lock()
	first := r.conns[0]
	r.mu.Unlock()
	c := heldConn(t, a)
	asked := c.labels.Load()

	type waited struct {
		msgs []stream.Message
		err  error
	}
	done := make(chan waited, 1)
	go func() {
		msgs, _, err := a.Wait(testContext(t), cursor, 10*time.Second, 300*time.Millisecond)
		done <- waited{msgs, err}
	}()
	waitAnswered(t, c, asked)
	// Muted, so that the message is not what wakes the wait.
	first.muted.Store(true)
	mustSend(t, newStream(t, srv, channel, "beta"), "on the next connection")
	io.WriteString(first.client, strings.Repeat("x", maxLineLen)+"\r\n")
	got := <-done
	if b := bodies(got.msgs); got.err != nil || len(b) != 1 || b[0] != "on the next connection" {
		t.Errorf("the Wait returned (%q, %v), want the message and no error", b, got.err)
	}
}

// TestCloseEndsADialThatIsWaiting, and a call that Close cut off says so whatever
// the connection said last.
func TestCloseEndsADialThatIsWaiting(t *testing.T) {
	a := openWith(t, &ergoServer{Addr: "127.0.0.1:" + freePort(t), State: t.TempDir()}, "#x", "alpha", DialFor(time.Minute, t.Logf))
	done := make(chan error, 1)
	go func() {
		_, err := a.Send(testContext(t), "never")
		done <- err
	}()
	// By now the waits are 1.6 seconds and more.
	time.Sleep(1600 * time.Millisecond)
	start := time.Now()
	a.Close()
	if err := <-done; !errors.Is(err, errClosed) {
		t.Errorf("the send returned %v, want errClosed", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("the Close took %v to end the send", elapsed)
	}

	for name, opts := range map[string][]Option{"no option": nil, "KeepConnected": {KeepConnected(t.Logf)}} {
		k := openWith(t, &ergoServer{Addr: "127.0.0.1:1", State: t.TempDir()}, "#x", "alpha", opts...)
		k.Close()
		if err := k.retry(context.Background(), errors.New("irc: connection to the server ended")); !errors.Is(err, errClosed) {
			t.Errorf("with %s, a call cut off by Close returns %v, want errClosed", name, err)
		}
	}
}

// closeWatch is a socket that reports what had happened by the time it was closed.
type closeWatch struct {
	net.Conn
	onClose func()
}

func (c *closeWatch) Close() error {
	c.onClose()
	return c.Conn.Close()
}

// TestAConnectionIsDeadBeforeItsWaitersHearOfIt: a call released by the end of its
// connection asks isDead whether that is what released it, and must not be told no.
func TestAConnectionIsDeadBeforeItsWaitersHearOfIt(t *testing.T) {
	near, far := net.Pipe()
	defer far.Close()
	w := &waiter{done: make(chan struct{})}
	closed := false
	c := newTestConn(&closeWatch{near, func() {
		closed = true
		select {
		case <-w.done:
			t.Error("a waiter was released while the connection still passed for alive")
		default:
		}
	}})
	c.waiters["1"] = w
	c.fail(errors.New("gone"))
	if !closed || !c.isDead() {
		t.Error("the connection was not ended")
	}
	select {
	case <-w.done:
	default:
		t.Error("the waiter was not released")
	}
}

// TestADeadConnectionWakesWhoeverAsks: a wait that turns to a connection just
// after it ended has missed the wake-up its end caused, and must not sleep on.
func TestADeadConnectionWakesWhoeverAsks(t *testing.T) {
	near, far := net.Pipe()
	defer far.Close()
	c := newTestConn(near)
	before := c.arrivals()
	c.fail(errors.New("gone"))
	for when, ch := range map[string]<-chan struct{}{"before": before, "after": c.arrivals()} {
		select {
		case <-ch:
		default:
			t.Errorf("a wake-up taken %s the connection ended is still to come", when)
		}
	}
}

// TestDialForBoundsAHandshakeToo: a server that takes the connection and then says
// nothing holds a send no longer than one that is not there.
func TestDialForBoundsAHandshakeToo(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	a := openWith(t, &ergoServer{Addr: l.Addr().String(), State: t.TempDir()}, "#x", "alpha", DialFor(300*time.Millisecond, t.Logf))
	start := time.Now()
	_, err = a.Send(testContext(t), "never")
	if err == nil || errors.Is(err, stream.ErrOutcomeUnknown) || !strings.Contains(err.Error(), "within 300ms") {
		t.Errorf("a send to a silent server returned %v, want that there was no connection in time", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("it took %v, with a bound of 300ms", elapsed)
	}
}
