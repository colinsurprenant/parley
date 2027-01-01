package irc

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// The wait between two attempts to get a connection back: it starts short, so a
// server restarted at once is found at once, and doubles to a ceiling that costs
// nothing to keep up for hours against a loopback port and is still felt as
// "soon" by the person who just started the server again.
const (
	firstRetryDelay = 100 * time.Millisecond
	maxRetryDelay   = 5 * time.Second
)

// Option changes what a Stream does about a connection it cannot have. Without
// one, a call dials once and returns what went wrong.
type Option func(*Stream)

// KeepConnected makes the stream outlive its server, which is what a front needs:
// once the server has answered a read, a connection that is lost is dialed again
// until it is back, for as long as the caller's context allows, and a read that had
// nothing to return yet is made again. logf is told once when a call starts to wait
// and once when a read completes after it; a call that finds its connection dead and
// replaces it at the first try has not waited, and says nothing.
//
// Three things still end the call. A first connection that fails, or a first read
// that gets no answer, because a wrong port or a server this adapter cannot use
// should show at launch and not as a front that waits for ever. A server that
// refuses the connection, by a refused nick or password or by an ERROR before the
// join, because asking again gets the same answer. And a line in the history that
// cannot be parsed, because it is there again on the next connection.
//
// It never repeats a Send: see stream.ErrOutcomeUnknown.
func KeepConnected(logf func(format string, a ...any)) Option {
	return func(s *Stream) { s.keep, s.logf = true, logf }
}

// DialFor gives the stream d to open its connection, handshake included, dialing
// again when an attempt fails, which is what a one-shot verb needs to ride out a
// server that is being restarted. Nothing has been written to the channel while
// there is no connection, so nothing can be repeated by it. logf is told once, when
// the first attempt fails with time left for another.
func DialFor(d time.Duration, logf func(format string, a ...any)) Option {
	return func(s *Stream) { s.dialFor, s.logf = d, logf }
}

// lostError marks a failure of the connection: a dial nobody answered, a socket
// that ended, a server that closed it or went quiet. It is the one kind of failure
// that another connection can cure, so it is the only kind that is retried.
type lostError struct{ err error }

func (e *lostError) Error() string { return e.err.Error() }
func (e *lostError) Unwrap() error { return e.err }

func isLost(err error) bool {
	var l *lostError
	return errors.As(err, &l)
}

// errClosed is what a call on a closed stream returns.
var errClosed = errors.New("irc: stream is closed")

// outage is the time a Stream spends without a working connection, shared by
// every call that is waiting for one.
type outage struct {
	mu sync.Mutex
	// up is set by the first page of history the server answers with, and stays
	// set.
	up bool
	// since is when the current outage began, and zero when there is none. The
	// outage is over when a read completes, not when a dial does: a server that
	// takes a connection and drops it is not back, and must not reset the delay.
	since time.Time
	delay time.Duration
}

// retry decides what a failed attempt means for the call that made it. It returns
// nil when the call should try again, having waited out the delay this outage has
// reached, and otherwise the error the call returns.
func (s *Stream) retry(ctx context.Context, err error) error {
	select {
	case <-s.gone:
		// Closing a connection ends what was under way on it, and is no outage.
		return errClosed
	default:
	}
	if !s.keep || !isLost(err) {
		return err
	}
	// The cause goes in as text: what is returned here is the caller's own
	// deadline or cancel, and must not read as a lost connection to retry again.
	if cerr := ctx.Err(); cerr != nil {
		return fmt.Errorf("%w (%v)", cerr, err)
	}
	s.out.mu.Lock()
	if !s.out.up {
		s.out.mu.Unlock()
		return err
	}
	began := s.out.since.IsZero()
	if began {
		s.out.since, s.out.delay = time.Now(), firstRetryDelay
	}
	delay := s.out.delay
	s.out.delay = nextDelay(delay)
	// Said under the lock, here and in answered, so that the two lines of an
	// outage come in their order whichever goroutines see its ends.
	if began {
		s.logf("lost the connection to %s (%v); trying again until it is back", s.spec.Addr, err)
	}
	s.out.mu.Unlock()
	if perr := s.pause(ctx, delay); perr != nil {
		return fmt.Errorf("%w (%v)", perr, err)
	}
	return nil
}

// pause waits for d, and gives up when the caller does or the stream is closed.
func (s *Stream) pause(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-s.gone:
		return errClosed
	case <-ctx.Done():
		return ctx.Err()
	}
}

// dialWithin is ensure under DialFor. The bound is on the attempts as well as the
// waits between them, so a server that takes a connection and then says nothing
// does not hold the call past it.
func (s *Stream) dialWithin(ctx context.Context) (*conn, error) {
	bound, cancel := context.WithTimeout(ctx, s.dialFor)
	defer cancel()
	var last error
	for delay := firstRetryDelay; ; delay = nextDelay(delay) {
		c, err := s.connect(bound)
		if err == nil {
			return c, nil
		}
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
		expired := bound.Err() != nil || errors.Is(err, context.DeadlineExceeded)
		if !isLost(err) && !expired {
			return nil, err
		}
		// Why there is no connection says more than that time ran out on the
		// attempt after it.
		if last == nil {
			last = err
			if !expired {
				s.logf("no connection to %s yet (%v); nothing has been sent, trying for up to %s", s.spec.Addr, err, s.dialFor)
			}
		} else if !expired {
			last = err
		}
		if !expired {
			err = s.pause(bound, delay)
			if errors.Is(err, errClosed) {
				return nil, err
			}
		}
		if expired || err != nil {
			if cerr := ctx.Err(); cerr != nil {
				return nil, cerr
			}
			return nil, fmt.Errorf("irc: no connection to %s within %s: %w", s.spec.Addr, s.dialFor, last)
		}
	}
}

// nextDelay is the wait after the one that was d.
func nextDelay(d time.Duration) time.Duration { return min(2*d, maxRetryDelay) }

// worked records that the server has given this stream a page of history, an empty
// one included, which is enough to know that the address and the account are right
// and that what comes after is an outage. It does not end one: that takes a read
// that completes.
func (s *Stream) worked() {
	s.out.mu.Lock()
	defer s.out.mu.Unlock()
	s.out.up = true
}

// answered records that a read completed: the connection works, and whatever
// outage there was is over.
func (s *Stream) answered() {
	s.out.mu.Lock()
	defer s.out.mu.Unlock()
	since := s.out.since
	s.out.since = time.Time{}
	if !since.IsZero() {
		s.logf("connected to %s again after %s", s.spec.Addr, time.Since(since).Round(100*time.Millisecond))
	}
}
