package irc

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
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
	_ = s.cmd.Wait()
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
		// The session's own post is not delivered back to it, so the Wait goes on,
		// from a position in this history that the next restart takes away.
		mustSend(t, newStream(t, srv, channel, "alpha"), "its own")
		time.Sleep(300 * time.Millisecond)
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
	type waited struct {
		msgs []stream.Message
		err  error
	}
	done := make(chan waited, 1)
	go func() {
		msgs, _, err := a.Wait(testContext(t), cursor, 10*time.Second, debounce)
		done <- waited{msgs, err}
	}()
	mustSend(t, b, "just before the server went")
	time.Sleep(300 * time.Millisecond)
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
	msgs, next, err := a.Wait(context.Background(), cursor, 400*time.Millisecond, 50*time.Millisecond)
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
	if err := ended("a Close", done); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Errorf("a Wait on a closed stream returned %v", err)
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

	s := &Stream{keep: true, logf: func(string, ...any) {}}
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
	_, err := openWith(t, srv, channel, "alpha", DialFor(300*time.Millisecond, log.logf)).Send(context.Background(), "never")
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
	a := openWith(t, srv, channel, "alpha", KeepConnected(t.Logf))
	mustSend(t, a, "before")
	_, cursor := mustRead(t, a, "")

	srv.pause(t)
	done := make(chan error, 1)
	go func() {
		_, err := a.Send(testContext(t), "cut off")
		done <- err
	}()
	c := heldConn(t, a)
	waitForRequest(t, c)
	// The write follows the request's registration, and takes the slot.
	time.Sleep(50 * time.Millisecond)
	c.nc.Close()
	if err := <-done; !errors.Is(err, stream.ErrOutcomeUnknown) {
		t.Errorf("a send cut off returned %v, want ErrOutcomeUnknown", err)
	}
	srv.resume(t)

	b := newStream(t, srv, channel, "beta")
	msgs, _, err := b.Wait(testContext(t), cursor, 5*time.Second, 300*time.Millisecond)
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if got := bodies(msgs); len(got) != 1 || got[0] != "cut off" {
		t.Errorf("the channel holds %q after the cut, want the post once", got)
	}
}
