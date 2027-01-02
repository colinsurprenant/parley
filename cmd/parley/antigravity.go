package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"time"

	"github.com/colinsurprenant/parley/internal/antigravity"
	"github.com/colinsurprenant/parley/internal/primer"
	"github.com/colinsurprenant/parley/internal/state"
	"github.com/colinsurprenant/parley/internal/stream"
	"github.com/colinsurprenant/parley/internal/stream/irc"
)

// cmdAntigravity is runAntigravity with its error made safe to print. agy puts what
// a background command printed into the session when the command ends, so the last
// words of this one are held to what a line of its log is.
func cmdAntigravity(args []string) error {
	err := runAntigravity(args)
	if err == nil {
		return nil
	}
	safe := errors.New(antigravity.Diagnostic(err.Error()))
	var cfg *configError
	if errors.As(err, &cfg) {
		return &configError{err: safe}
	}
	return safe
}

// runAntigravity runs the Antigravity front: a pump that an agy session starts for
// itself, as a background command, and that hands every delivery to that session.
// It opens the stream, the state directory, the lock and the cursor as cmdCodex
// does. There is no flag for the session, because the environment agy gave this
// process names it, and what is checked before anything is opened is that there
// is such a session and that it can be delivered into. Nothing goes to stdout.
func runAntigravity(args []string) error {
	fs := flag.NewFlagSet("parley antigravity", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "usage: parley antigravity --stream <spec> --nick <nick> --skill line --chair <nick> --cap <n> [--window 10m] [--debounce 250ms] [--state-dir <dir>] [--agy-bin agy]")
		fmt.Fprintln(fs.Output(), "run by an agy session's own agent, as a background command outside agy's terminal sandbox; it delivers into the session that ran it")
		fs.PrintDefaults()
	}
	spec := fs.String("stream", "", "stream to read, e.g. irc://127.0.0.1:6667/parley")
	nick := fs.String("nick", "", "this participant's nick")
	debounce := fs.Duration("debounce", 250*time.Millisecond, "quiet window that joins a burst into one delivery")
	stateDir := fs.String("state-dir", "", "state directory holding <nick>/ (default $XDG_STATE_HOME/parley)")
	agyBin := fs.String("agy-bin", antigravity.DefaultBin, "the agy binary to hand deliveries over with")
	skillFlag := fs.String("skill", string(primer.SkillLine), "the skill the session was started with: line, the only one this front takes")
	chair := fs.String("chair", "", "required: the human's nick, matched without regard to ASCII case: its posts always pass and release what the breaker held")
	capN := addCapFlag(fs)
	window := addWindowFlag(fs, true)
	// Not parseFlags: it prints the flag package's own words for a bad flag as they
	// are, and the error returned here says the same through cmdAntigravity.
	var usage bytes.Buffer
	fs.SetOutput(&usage)
	if err := fs.Parse(args); errors.Is(err, flag.ErrHelp) {
		_, _ = os.Stdout.Write(usage.Bytes())
		return nil
	} else if err != nil {
		return cfgErrf("%w (parley antigravity --help lists the flags)", err)
	}
	if err := checkNick(*nick); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return cfgErrf("unexpected argument %q", fs.Arg(0))
	}
	if *debounce < 0 {
		return cfgErrf("--debounce must not be negative")
	}
	if *agyBin == "" {
		return cfgErrf("--agy-bin must not be empty")
	}
	// Resolved before anything is opened, as cmdCodex resolves codex: a pump that
	// cannot run agy would look healthy until the first delivery.
	bin, err := exec.LookPath(*agyBin)
	if err != nil {
		return cfgErrf("--agy-bin %q: %v", *agyBin, err)
	}
	skill, err := parseSkill(*skillFlag)
	if err != nil {
		return err
	}
	if skill != primer.SkillLine {
		return cfgErrf("--skill %s: tables and builds take no Antigravity sessions yet, only a line does", skill)
	}
	if err := checkChair(fs, *chair, *nick, skill); err != nil {
		return err
	}
	gate, err := gateOptions(fs, skill, *chair, *capN, *window)
	if err != nil {
		return err
	}
	// The last of an option given twice is the one that counts.
	gate = append(gate, stream.WithNoticeLog(antigravity.DiagnosticLog(os.Stderr)))
	if _, _, err := resolveSpec(*spec); err != nil {
		return err
	}

	// Before the stream is opened, which for an irc: stream connects and registers.
	home, err := os.UserHomeDir()
	if err != nil {
		return cfgErrf("find the home directory agy keeps its data in: %v", err)
	}
	session, err := antigravity.FromEnv(os.Getenv, home, bin)
	if err != nil {
		return &configError{err: err}
	}
	if err := antigravity.Check(context.Background(), session); err != nil {
		return &configError{err: err}
	}

	s, canonical, err := openStream(*spec, *nick, *stateDir, irc.KeepConnected(func(format string, a ...any) {
		fmt.Fprintln(os.Stderr, antigravity.Diagnostic("parley antigravity: "+fmt.Sprintf(format, a...)))
	}))
	if err != nil {
		return err
	}
	defer closeStream(s)
	dir, err := state.Open(*stateDir, *nick, canonical)
	if err != nil {
		return err
	}
	lock, err := dir.Lock()
	if err != nil {
		var held *state.LockedError
		if errors.As(err, &held) {
			return &configError{err: err}
		}
		return err
	}
	defer lock.Release()

	pump, err := antigravity.New(antigravity.Config{
		Deliverer: stream.NewDeliverer(s, *nick, gate...),
		Cursors:   dir,
		Session:   session,
		Debounce:  *debounce,
		Log:       os.Stderr,
	})
	if err != nil {
		return err
	}
	ctx, stop := signalContext()
	defer stop()
	fmt.Fprintln(os.Stderr, antigravity.Diagnostic(fmt.Sprintf("parley antigravity: %s as %s into conversation %s", canonical, *nick, session.Conversation())))
	if err := pump.Run(ctx); err != nil {
		return fmt.Errorf("antigravity: %w", err)
	}
	return nil
}
