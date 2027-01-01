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
// once a read has completed, a connection that is lost is dialed again until it is
// back, for as long as the caller's context allows, and the read that was cut
// short is made again. logf is told once when an outage begins and once when it is
// over.
//
// Three things still end the call. A first connection that fails, or a first read,
// because a wrong port or a server this adapter cannot use should show at launch
// and not as a front that waits for ever. An answer from the server, a refused
// nick or password among them, because asking again gets the same one. And a line
// that cannot be parsed, because it is still in the history on the next
// connection.
//
// It never repeats a Send: see stream.ErrOutcomeUnknown.
func KeepConnected(logf func(format string, a ...any)) Option {
	return func(s *Stream) { s.keep, s.logf = true, logf }
}

// DialFor makes the stream try for up to d to open its first connection, which is
// what a one-shot verb needs to ride out a server that is being restarted. Nothing
// has been written to the channel while there is no connection, so nothing can be
// repeated by it. logf is told once, when the first attempt fails.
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

// outage is the time a Stream spends without a working connection, shared by
// every call that is waiting for one.
type outage struct {
	mu sync.Mutex
	// up is set by the first read that completes, and stays set.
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
	if (!s.keep && s.dialFor <= 0) || !isLost(err) {
		return err
	}
	// The cause goes in as text: what is returned here is the caller's own
	// deadline or cancel, and must not read as a lost connection to retry again.
	if cerr := ctx.Err(); cerr != nil {
		return fmt.Errorf("%w (%v)", cerr, err)
	}
	now := time.Now()
	s.out.mu.Lock()
	began := s.out.since.IsZero()
	if began {
		s.out.since, s.out.delay = now, firstRetryDelay
	}
	up, delay := s.out.up, s.out.delay
	s.out.delay = nextDelay(delay)
	if !up {
		// The last wait is cut to what is left, so the bound is used whole.
		delay = min(delay, s.dialFor-now.Sub(s.out.since))
	}
	if up && !s.keep || delay <= 0 {
		s.out.mu.Unlock()
		return err
	}
	s.out.mu.Unlock()
	if began {
		if up {
			s.logf("lost the connection to %s (%v); trying again until it is back", s.spec.Addr, err)
		} else {
			s.logf("no connection to %s yet (%v); nothing has been sent, trying for up to %s", s.spec.Addr, err, s.dialFor)
		}
	}
	if serr := sleep(ctx, delay); serr != nil {
		return fmt.Errorf("%w (%v)", serr, err)
	}
	return nil
}

// nextDelay is the wait after the one that was d.
func nextDelay(d time.Duration) time.Duration { return min(2*d, maxRetryDelay) }

// answered records that a read completed: the connection works, and whatever
// outage there was is over.
func (s *Stream) answered() {
	s.out.mu.Lock()
	up, since := s.out.up, s.out.since
	s.out.up, s.out.since = true, time.Time{}
	s.out.mu.Unlock()
	if s.keep && up && !since.IsZero() {
		s.logf("connected to %s again after %s", s.spec.Addr, time.Since(since).Round(100*time.Millisecond))
	}
}
