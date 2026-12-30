// Package antigravity delivers peer messages into a live Antigravity CLI (agy)
// session. It is the Antigravity front: one long-running pump that blocks on the
// stream as `parley wait` does and hands each delivery to the running session
// with `agy agentapi send-message`.
//
// The session starts the pump itself, as a background command. agy gives the
// address of its local server, the token it asks for and the conversation's id
// only to the commands its agent runs, so a pump started anywhere else has
// nothing to call with, and this package never looks for the token elsewhere.
//
// agy records what is sent as a message of the system's, "not actually sent by
// the user", and writes a line of its own ahead of the text. The text therefore
// starts with a newline, which keeps Render's first header at column zero. The
// rest is Render's output but for two things: a message too long for one call is
// replaced by a stub, as on the Codex front, and a tag of agy's own in a peer's
// text is defused (see defuse).
//
// Two things hold a delivery back, and both leave it in the stream. A
// conversation no agy window has open would act where its human cannot see it: a
// /clear leaves the pump running and tied to the conversation that was cleared
// away. And an interrupted session is one its human stopped, which a message
// would start again. A session that is only working is not a reason to hold: agy
// hands the message over at the next model call.
package antigravity

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/colinsurprenant/parley/internal/stream"
)

const (
	// defaultTimeout is how long one wait blocks before it starts again; an idle
	// pump does nothing else.
	defaultTimeout = time.Hour

	// holdPoll is how often a held delivery looks at the session again.
	holdPoll = 500 * time.Millisecond

	// grace is how long the session may be unreadable before the pump gives up on
	// it. Nothing is delivered meanwhile.
	grace = 30 * time.Second
)

// CursorStore persists the stream position between runs; *state.Dir implements it.
type CursorStore interface {
	LoadCursor() (string, error)
	SaveCursor(cursor string) error
}

// Session is the live conversation a Pump delivers into.
type Session interface {
	// RunState reads what the conversation is doing.
	RunState(ctx context.Context) (RunState, error)
	// OnScreen reports whether an agy window has the conversation open.
	OnScreen() (bool, error)
	// TurnEnded reports whether the last turn ran to its end. It means something
	// only while the session is idle.
	TurnEnded() (bool, error)
	// Send hands text over, and returns nil once agy has taken it.
	Send(ctx context.Context, text string) error
}

// Config is everything a Pump needs. Deliverer, Cursors and Session are required.
type Config struct {
	Deliverer *stream.Deliverer
	Cursors   CursorStore
	Session   Session

	// Timeout bounds one delivery wait; Debounce is the quiet window that joins
	// a burst into one delivery, as for `parley wait`.
	Timeout  time.Duration
	Debounce time.Duration

	// Log receives every diagnostic. Defaults to discarding. agy puts what a
	// background command printed into the session when the command ends, so no
	// line written here ever quotes a peer.
	Log io.Writer

	// The intervals above, for the tests; zero means the default.
	HoldPoll, Grace time.Duration
}

// Pump is one Antigravity front session.
type Pump struct {
	deliverer *stream.Deliverer
	cursors   CursorStore
	session   Session

	timeout, debounce time.Duration
	holdPoll, grace   time.Duration

	log io.Writer
}

// New validates cfg and returns the pump. Nothing is read until Run is called.
func New(cfg Config) (*Pump, error) {
	switch {
	case cfg.Deliverer == nil:
		return nil, errors.New("antigravity: nil deliverer")
	case cfg.Cursors == nil:
		return nil, errors.New("antigravity: nil cursor store")
	case cfg.Session == nil:
		return nil, errors.New("antigravity: nil session")
	case cfg.Timeout < 0 || cfg.Debounce < 0:
		return nil, errors.New("antigravity: negative timeout or debounce")
	}
	p := &Pump{
		deliverer: cfg.Deliverer,
		cursors:   cfg.Cursors,
		session:   cfg.Session,
		timeout:   orDefault(cfg.Timeout, defaultTimeout),
		debounce:  cfg.Debounce,
		holdPoll:  orDefault(cfg.HoldPoll, holdPoll),
		grace:     orDefault(cfg.Grace, grace),
		log:       cfg.Log,
	}
	if p.log == nil {
		p.log = io.Discard
	}
	return p, nil
}

func orDefault(d, def time.Duration) time.Duration {
	if d <= 0 {
		return def
	}
	return d
}

// Check reads the session once, and is how a pump that cannot work says so
// before anything is opened for it. The conversation that starts a pump is on
// screen, so an agy that does not show it as open either was detached or no
// longer marks open conversations the way OnScreen reads them; a pump that went
// on would hold for ever or deliver unseen, and this one refuses.
func Check(ctx context.Context, s Session) error {
	if _, err := s.RunState(ctx); err != nil {
		return fmt.Errorf("read the conversation's state: %w", err)
	}
	open, err := s.OnScreen()
	if err != nil {
		return fmt.Errorf("look for the conversation's window: %w", err)
	}
	if !open {
		return ErrNotOnScreen
	}
	if _, err := s.TurnEnded(); err != nil {
		return fmt.Errorf("read the conversation's transcript: %w", err)
	}
	return nil
}

// ErrNotOnScreen is Check's refusal of a conversation that no window has open.
var ErrNotOnScreen = errors.New("agy does not show this conversation as open in a window: open it (agy --conversation <id>, or /resume) and start the pump again; if it is open, this version of agy marks open conversations in a way parley does not know, and the pump will not deliver where nobody can see")

// Run blocks until the context is canceled, which is a clean shutdown and
// returns nil, or until something fails, which is the error it returns.
func (p *Pump) Run(ctx context.Context) error {
	stored, err := p.cursors.LoadCursor()
	if err != nil {
		return err
	}
	cursor := stream.Cursor(stored)
	ended := func(err error) error {
		if ctx.Err() != nil {
			p.logf("shutting down; nothing in flight was committed")
			return nil
		}
		return err
	}
	for {
		if ctx.Err() != nil {
			return ended(nil)
		}
		delivery, err := p.deliverer.Wait(ctx, cursor, p.timeout, p.debounce)
		if err != nil {
			return ended(fmt.Errorf("wait: %w", err))
		}
		if !delivery.Empty() {
			held, err := p.awaitOpen(ctx)
			if err != nil {
				return ended(err)
			}
			if held {
				// What arrived meanwhile belongs in the same delivery, so it is all
				// read again from the cursor this loop still holds.
				continue
			}
			if err := p.deliver(ctx, delivery); err != nil {
				return ended(err)
			}
		}
		// Only now, and for an empty delivery too: see the Codex front's Run.
		// Delivery is at-least-once, so a crash before this re-delivers.
		cursor = delivery.Cursor
		p.deliverer.Commit(delivery)
		if err := p.cursors.SaveCursor(string(cursor)); err != nil {
			return err
		}
	}
}

// deliver hands d over in as many calls as it takes. The gate is looked at again
// before each: a call can be the last thing a human sees before they interrupt.
// A failure part way commits nothing, and the next run delivers the whole again.
func (p *Pump) deliver(ctx context.Context, d *stream.Delivery) error {
	texts := split(d, p.logf)
	p.logf("delivering %d message(s) in %d call(s)", len(d.Messages), len(texts))
	for _, text := range texts {
		if _, err := p.awaitOpen(ctx); err != nil {
			return err
		}
		if err := p.session.Send(ctx, text); err != nil {
			return fmt.Errorf("hand a delivery to the session: %w", err)
		}
	}
	return nil
}

// awaitOpen blocks until nothing holds a delivery back, and reports whether it
// had to wait. It returns an error when ctx ends or the session cannot be read.
func (p *Pump) awaitOpen(ctx context.Context) (held bool, err error) {
	said := ""
	readable := time.Now()
	for {
		why, err := p.heldBecause(ctx)
		switch {
		case ctx.Err() != nil:
			return held, ctx.Err()
		case errors.Is(err, ErrRefused) || (err != nil && time.Since(readable) > p.grace):
			return held, fmt.Errorf("the session can no longer be read: %w", err)
		case err != nil:
			why = "the session cannot be read: " + err.Error()
		default:
			readable = time.Now()
		}
		if why == "" {
			if held {
				p.logf("delivering again")
			}
			return held, nil
		}
		if why != said {
			p.logf("holding deliveries: %s", why)
			said = why
		}
		held = true
		if !sleep(ctx, p.holdPoll) {
			return held, ctx.Err()
		}
	}
}

// interrupted is why a session its human stopped is left alone. A message would
// not only start it: agy answers it together with the request that was cut short,
// so the session would go on with what it was told to stop.
const interrupted = "the session was interrupted; it hears the line again once you send it something"

// heldBecause says why a delivery cannot go over now, or "" when it can.
//
// An interrupt is read from what it leaves behind and not from the state while it
// happens: a cancel of text being written is over sooner than any reasonable poll
// would see. A session that is idle although its last turn did not end was
// stopped, and stays so until something runs it again.
func (p *Pump) heldBecause(ctx context.Context) (string, error) {
	open, err := p.session.OnScreen()
	if err != nil {
		return "", fmt.Errorf("look for the conversation's window: %w", err)
	}
	if !open {
		return "no agy window has this conversation open; open it again with /resume to go on", nil
	}
	state, err := p.session.RunState(ctx)
	if err != nil {
		return "", err
	}
	switch state {
	case Running:
		return "", nil
	case Cancelling:
		return interrupted, nil
	}
	ended, err := p.session.TurnEnded()
	if err != nil {
		return "", fmt.Errorf("read the conversation's transcript: %w", err)
	}
	if !ended {
		return interrupted, nil
	}
	return "", nil
}

func (p *Pump) logf(format string, a ...any) {
	fmt.Fprintf(p.log, "parley antigravity: "+format+"\n", a...)
}

// sleep waits for d and reports whether ctx is still live.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
