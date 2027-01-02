package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/colinsurprenant/parley/internal/antigravity"
	"github.com/colinsurprenant/parley/internal/channel"
	"github.com/colinsurprenant/parley/internal/doctor"
	"github.com/colinsurprenant/parley/internal/opencode"
	"github.com/colinsurprenant/parley/internal/primer"
	"github.com/colinsurprenant/parley/internal/state"
	"github.com/colinsurprenant/parley/internal/stream"
)

// codexNetworkNotice is said where `line add` writes a Codex config, and in the
// docs: the file turns network access on for Codex in that working directory.
const codexNetworkNotice = "network access is ON for Codex in this working directory: the config.toml this line wrote sets network_access = true under workspace-write, " +
	"so that parley send can reach the loopback IRC server from inside the sandbox. It applies to every Codex session in the working directory, not only this one."

// cmdLineAdd puts one session on an existing line: its launch file in its
// working directory (an OpenCode or an Antigravity session has none), for a Codex or an OpenCode session its
// reply directory and its thread or session, started on the line's primer and
// recorded for `parley codex --thread auto` or `parley opencode --session auto`. An
// Antigravity session gets a reply directory only: its human starts it, on a
// primer that has it start its own pump, since that takes an approval nobody
// could give in a run of parley's.
// It prints what is left for that session. Everything it made is taken down again
// if a step fails or the run is interrupted; the Codex thread or OpenCode
// session itself is deleted by the rollback, and by nothing else.
func cmdLineAdd(args []string) error {
	fs := flag.NewFlagSet("parley line add", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), lineUsageAdd)
		fs.PrintDefaults()
	}
	nick := fs.String("nick", "", "required: the session's nick; it must differ from the chair's and from every other session's, without regard to ASCII case")
	harness := fs.String("harness", "", "required: claude, codex, opencode (OpenCode 2) or antigravity (the Antigravity CLI, agy)")
	model := fs.String("model", "", "the model, at most 128 bytes of letters, digits and . _ - : / @ [ ] +; passed to codex exec -m for a Codex session, to opencode run -m (provider/model, or provider/model#variant) for an OpenCode one, and printed as --model on a Claude or an Antigravity one's launch line")
	workdir := fs.String("workdir", "", "the absolute path of the session's own working directory, an existing directory (default: the current directory, when it is the top directory of a git repository's working tree, a linked worktree's included); a Claude session gets .mcp.json there, a Codex session .codex/config.toml, unless this line already wrote that file for another session of the working directory; an OpenCode or an Antigravity session gets no file there")
	stateDir := fs.String("state-dir", "", "the state directory the line was set up under (default $XDG_STATE_HOME/parley)")
	pos, err := parseInterleaved(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return &configError{err: err}
	}
	switch {
	case len(pos) == 0:
		return cfgErrf("the line id is required: parley line add <id> --nick <nick> --harness claude|codex|opencode|antigravity [--workdir <absolute dir>]")
	case len(pos) > 1:
		return cfgErrf("unexpected argument %q", pos[1])
	}
	// The context is made before the plan: the default for --workdir asks git.
	ctx, stop := signalContext()
	defer stop()
	p, err := planLineAdd(ctx, lineAddInput{
		id: pos[0], nick: *nick, nickGiven: given(fs, "nick"), harness: *harness, harnessGiven: given(fs, "harness"),
		model: *model, modelGiven: given(fs, "model"), workdir: *workdir, workdirGiven: given(fs, "workdir"),
		stateDir: *stateDir,
	})
	if err != nil {
		return err
	}
	// A line that is not there is the invocation's mistake and takes no lock.
	if !lineDirIsThere(p.base, p.id) {
		return noLineErr(p.base, p.id)
	}

	// The id's lock comes before the record is read, and is held to the end: a
	// line verb for this id, or a table or build one, is refused while this one
	// runs, so the record read below is the one that is changed.
	unlock, err := lockID(p.base, p.id)
	if err != nil {
		return err
	}
	defer unlock()
	if err := p.bind(); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "parley line add: checking the machine (parley doctor's static checks)\n")
	if err := p.checkMachine(ctx, os.Stderr); err != nil {
		// A machine that cannot host the session fails before anything is made,
		// exit 1, as `table new` and `line new` fail on doctor's FAIL.
		return err
	}
	if err := p.measureClaude(); err != nil {
		return err
	}

	run := &lineAddRun{lineRun: lineRun{log: os.Stderr, verb: "line add"}, plan: p}
	err = run.setUp(ctx)
	if err == nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		if ctx.Err() != nil {
			err = fmt.Errorf("interrupted: %w", err)
		}
		run.rollback()
	}
	// The nick's lock is held through the rollback, and no longer. Its lock file
	// stays, as a pump's does: see lockNick.
	run.release()
	if err != nil {
		return err
	}
	signal.Ignore(syscall.SIGPIPE)
	if _, err := io.WriteString(os.Stdout, p.runbook(run)); err != nil {
		return fmt.Errorf("session %s is added but its instructions could not be written (%v): parley line drop -- %s %s takes it off", p.nick, err, p.id, p.nick)
	}
	return nil
}

// lineAddInput is what planLineAdd validates: the flags as given.
type lineAddInput struct {
	id           string
	nick         string
	nickGiven    bool
	harness      string
	harnessGiven bool
	model        string
	modelGiven   bool
	workdir      string
	workdirGiven bool
	stateDir     string
}

// linePlan is everything `line add` has validated; the part that needs the
// record is bind's, made under the id's lock.
type linePlan struct {
	id, nick, harness, model string
	workdir                  string
	// workdirDefaulted is whether --workdir was left out and the current directory
	// stands in for it.
	workdirDefaulted bool
	base, self, tmp  string

	rec      lineRecord
	recBytes []byte
	// group is the line's sessions that already use the launch file this session
	// would have: the same harness in the same working directory.
	group []lineSession
	// reuse is whether that file is there with the digest the record holds, so
	// this session shares it and nothing is written.
	reuse bool
	// data is the launch file to write when there is none to share.
	data []byte
	// codexBin is the resolved codex a Codex session runs; codexGiven whether the
	// line was made with --codex-bin, in which case the lines printed carry it.
	// openCodeBin and openCodeGiven are the same for an OpenCode session and
	// --opencode-bin.
	codexBin      string
	codexGiven    bool
	openCodeBin   string
	openCodeGiven bool
	serverDown    bool
}

// planLineAdd validates everything that needs no look at the line's record. Each
// refusal is a configuration error, exit 2, and nothing has been created. ctx is
// for git, which a missing --workdir asks about the current directory.
func planLineAdd(ctx context.Context, in lineAddInput) (*linePlan, error) {
	if err := checkLineID(in.id); err != nil {
		return nil, err
	}
	p := &linePlan{id: in.id}
	if !in.nickGiven || in.nick == "" {
		return nil, cfgErrf("--nick is required: the session's nick")
	}
	if err := stream.ValidNick(in.nick); err != nil {
		return nil, cfgErrf("--nick %q %v", in.nick, err)
	}
	p.nick = in.nick

	if !in.harnessGiven {
		return nil, cfgErrf("--harness is required: claude, codex, opencode or antigravity")
	}
	switch in.harness {
	case harnessClaude, harnessCodex, harnessOpenCode, harnessAntigravity:
	default:
		return nil, cfgErrf("--harness %q: the harnesses are claude, codex, opencode and antigravity", in.harness)
	}
	p.harness = in.harness

	if in.modelGiven {
		if in.model == "" {
			return nil, cfgErrf("--model is empty: name a model, or leave the flag out")
		}
		// opencode run -m takes provider/model with an optional #variant; anything
		// else would make the session and then fail its turn. The models
		// of the other harnesses never carry a '#'.
		check := checkModel
		if in.harness == harnessOpenCode {
			check = checkOpenCodeModel
		}
		if err := check("--model", in.model, in.model); err != nil {
			return nil, err
		}
		p.model = in.model
	}

	// What the checks below call the path: the flag, or the current directory
	// when the flag was left out.
	what := "--workdir"
	if in.workdirGiven {
		if in.workdir == "" {
			return nil, cfgErrf("--workdir is empty: name the session's working directory, or leave the flag out")
		}
	} else {
		cwd, err := defaultWorkdir(ctx)
		if err != nil {
			return nil, err
		}
		in.workdir, what = cwd, "the current directory"
		p.workdirDefaulted = true
	}
	if err := checkUTF8(pathField{what, in.workdir}); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(in.workdir) {
		return nil, cfgErrf("--workdir %q must be an absolute path", in.workdir)
	}
	if strings.Contains(in.workdir, "$") {
		return nil, cfgErrf("%s %q holds a '$': it is printed into commands, and a shell would expand it", what, in.workdir)
	}
	if hasControl(in.workdir) {
		return nil, cfgErrf("%s %q holds a control character: it is printed into commands and into the text the session reads", what, in.workdir)
	}
	if fi, err := os.Stat(in.workdir); err != nil {
		return nil, cfgErrf("%s %q: %v", what, in.workdir, err)
	} else if !fi.IsDir() {
		return nil, cfgErrf("%s %q is not a directory", what, in.workdir)
	}
	// The working directory is resolved once, here, and the resolved path is the
	// only one used from now on, recorded and printed: two spellings of one
	// directory (a symlinked parent, /tmp and /private/tmp) would otherwise be two
	// working directories to the record's text and one to its sharing, and the
	// record would not hold. The path is resolved as spelled, not cleaned first: a
	// ".." after a link climbs from where the link leads, as the Stat above did,
	// and cleaning it away first would land on a different directory than the one
	// checked.
	resolved, err := filepath.EvalSymlinks(in.workdir)
	if err != nil {
		return nil, cfgErrf("%s %q: %v", what, in.workdir, err)
	}
	if resolved != filepath.Clean(in.workdir) {
		// What a link led to is held to what was asked of the spelling that led there.
		if err := checkUTF8(pathField{what + ", resolved,", resolved}); err != nil {
			return nil, err
		}
		if strings.Contains(resolved, "$") {
			return nil, cfgErrf("%s %q resolves to %q, which holds a '$': it is printed into commands, and a shell would expand it", what, in.workdir, resolved)
		}
		if hasControl(resolved) {
			return nil, cfgErrf("%s %q resolves to %q, which holds a control character: it is printed into commands and into the text the session reads", what, in.workdir, resolved)
		}
	}
	p.workdir = resolved

	base, err := state.ResolveBase(in.stateDir)
	if err != nil {
		return nil, cfgErrf("--state-dir: %v", err)
	}
	p.base = base
	p.self = selfPath()
	if !filepath.IsAbs(p.self) {
		return nil, cfgErrf("cannot find this binary's absolute path (got %q): the .mcp.json and every command printed name it", p.self)
	}
	if p.tmp, err = filepath.Abs(os.TempDir()); err != nil {
		return nil, cfgErrf("resolve the temp directory %q: %v", os.TempDir(), err)
	}
	// Every path that line.json or a launch file will name must survive
	// encoding/json as it is, so each is checked before anything is made.
	if err := checkUTF8(pathField{"the state directory (--state-dir, or $XDG_STATE_HOME, or $HOME)", p.base},
		pathField{"this binary's path", p.self},
		pathField{"the temp directory ($TMPDIR), which the reply directory is made under,", p.tmp}); err != nil {
		return nil, err
	}
	if err := checkPrintedPaths(p.harness == harnessClaude, p.base, p.self); err != nil {
		return nil, err
	}
	// The state directory holds every nick's IRC password, and the reply directory
	// is the scratch of a session of any harness but Claude: neither belongs in a working
	// directory, where git status shows them and a careless add commits them.
	if within(p.workdir, p.base) {
		return nil, cfgErrf("the state directory %s is inside the working directory %s: it holds the IRC passwords, so name a --state-dir outside it", p.base, p.workdir)
	}
	if p.harness != harnessClaude && within(p.workdir, p.tmp) {
		return nil, cfgErrf("the temp directory ($TMPDIR) %s is inside the working directory %s: the reply directory is made in it, so run with a TMPDIR outside it", p.tmp, p.workdir)
	}
	return p, nil
}

// checkPrintedPaths refuses a state directory or a binary path that cannot be
// printed into a command and into the text a session reads as it is: one with a
// control character, and, when a Claude session's .mcp.json (claude) will carry
// them, one with a '$'. `line add` and `line set` both write that file.
func checkPrintedPaths(claude bool, base, self string) error {
	for _, x := range []struct{ name, path string }{{"the state directory", base}, {"this binary's path", self}} {
		if hasControl(x.path) {
			return cfgErrf("%s %q holds a control character: it is printed into commands and into the text the session reads", x.name, x.path)
		}
		// A Claude session's .mcp.json carries both, and Claude Code expands ${...}
		// in a .mcp.json's command and args.
		if claude && strings.Contains(x.path, "$") {
			return cfgErrf("%s %q holds a '$': Claude Code expands ${...} in a .mcp.json's command and args, so the path would not reach the channel as written", x.name, x.path)
		}
	}
	return nil
}

// bind reads the line's record, under the id's lock, and checks the session
// against it: the nick, the launch file in the working directory (an OpenCode or an
// Antigravity session has none), the Claude launch and the Codex or OpenCode binary. It sets what the
// machine check and the run need.
func (p *linePlan) bind() error {
	rec, raw, err := readLineRecord(p.base, p.id)
	if err != nil {
		return err
	}
	p.rec, p.recBytes = rec, raw
	if stream.NickEqual(p.nick, rec.Chair) {
		return cfgErrf("--nick %q is the chair's (%q): the chair is another voice than any session, and nicks are the same without regard to ASCII case", p.nick, rec.Chair)
	}
	if i, ok := rec.session(p.nick); ok {
		return cfgErrf("--nick %q is already session %q of line %q, and nicks are the same without regard to ASCII case: parley line drop -- %s %s takes it off first", p.nick, rec.Sessions[i].Nick, p.id, p.id, rec.Sessions[i].Nick)
	}
	p.group = rec.sharing(p.harness, p.workdir, -1)

	if p.harness == harnessCodex {
		p.codexGiven = rec.CodexBin != ""
		p.codexBin = rec.CodexBin
		if p.codexBin == "" {
			if p.codexBin, err = doctor.Resolve(codexDefault); err != nil {
				return cfgErrf("codex: %v: install it, or make the line with `parley line new --codex-bin <path>`", err)
			}
		}
		if err := checkUTF8(pathField{"the codex binary's path", p.codexBin}); err != nil {
			return err
		}
		if err := p.checkNoStaleRecord(rec.Stream); err != nil {
			return err
		}
	}

	if p.harness == harnessOpenCode {
		p.openCodeGiven = rec.OpenCodeBin != ""
		p.openCodeBin = rec.OpenCodeBin
		if p.openCodeBin == "" {
			if p.openCodeBin, err = doctor.Resolve(doctor.DefaultOpenCodeBin); err != nil {
				return cfgErrf("opencode: %v: %s, or make the line with `parley line new --opencode-bin <path>`", err, opencode.InstallHint)
			}
		}
		if err := checkUTF8(pathField{"the opencode binary's path", p.openCodeBin}); err != nil {
			return err
		}
		if err := p.checkNoStaleRecord(rec.Stream); err != nil {
			return err
		}
		// No launch file: nothing is looked for in the working directory, and nothing will
		// be written there.
		return nil
	}

	if p.harness == harnessAntigravity {
		// No launch file, no record of a conversation, and no session started: agy is
		// run by checkMachine alone, for its version and its help.
		return nil
	}

	if err := p.checkLaunchFile(); err != nil {
		return err
	}
	if p.harness == harnessClaude && !p.reuse {
		if p.data, err = p.mcpJSON(); err != nil {
			return err
		}
	}
	return nil
}

// checkNoStaleRecord refuses a nick that already has a record, for the line's
// stream, of the session the harness of this one makes, or of the other of the two
// that keep one: a Codex thread's or an OpenCode session's. A record that no
// session of line.json owns was left by a drop that did not finish, or is a pump's
// own, and `--thread auto` or `--session auto` would deliver into whatever it
// names. The harness's own kind is looked for first, so that it is the one named
// when both are there.
func (p *linePlan) checkNoStaleRecord(stream string) error {
	tr, err := state.OpenThreadRecord(p.base, p.nick, stream)
	if err != nil {
		return cfgErrf("--nick %q: %v", p.nick, err)
	}
	sr, err := state.OpenSessionRecord(p.base, p.nick, stream)
	if err != nil {
		return cfgErrf("--nick %q: %v", p.nick, err)
	}
	records := []struct{ what, path string }{
		{"a Codex thread", tr.Path()},
		{"an OpenCode session", sr.Path()},
	}
	if p.harness == harnessOpenCode {
		records[0], records[1] = records[1], records[0]
	}
	for _, r := range records {
		if _, err := os.Lstat(r.path); err == nil {
			return cfgErrf("--nick %q already has %s record for this line's stream, %s: a session that is not in line.json made it (a drop that did not finish, or a pump of your own); remove it, or give this session another nick",
				p.nick, r.what, r.path)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("look for %s: %w", r.path, err)
		}
	}
	return nil
}

// codexDefault is the codex a line that was made without --codex-bin runs.
const codexDefault = "codex"

// checkLaunchFile holds the launch file in the working directory to what the line may
// write over, which is nothing: the file is not there, or it is the one the line
// wrote for another session of the working directory and still holds the digest the record
// has. Anything else is the user's, and is never overwritten, shared or followed.
func (p *linePlan) checkLaunchFile() error {
	path, _ := launchFileOf(p.harness, p.workdir)
	if p.harness == harnessCodex {
		dir := filepath.Dir(path)
		if fi, err := os.Lstat(dir); err == nil && !fi.IsDir() {
			kind := "not a directory"
			if fi.Mode()&fs.ModeSymlink != 0 {
				kind = "a symlink"
			}
			return cfgErrf("%s is %s: a Codex session's config goes in a real .codex directory, and nothing is written through a link", dir, kind)
		} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return cfgErrf("look for %s: %v", dir, err)
		}
	}
	fi, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// Absent from the working directory is not enough: a file git still tracks there,
		// moved aside by the user, would come back as a tracked modification,
		// which no exclude line can hide and a commit could carry.
		rel, rerr := filepath.Rel(p.workdir, path)
		if rerr != nil {
			return cfgErrf("place %s in %s: %v", path, p.workdir, rerr)
		}
		if tracked(p.workdir, rel) {
			return cfgErrf("%s is tracked by git in %s, though it is not there now: a file parley wrote at that path would show as a change to it and could be committed; set this session up by hand as docs/line.md describes, or use another working directory", rel, p.workdir)
		}
		return nil
	case err != nil:
		return cfgErrf("look for %s: %v", path, err)
	}
	if len(p.group) == 0 {
		return cfgErrf("%s exists and is not one this line wrote (the record of line %q holds no digest for it): it is yours, so it is not touched; move it aside, or set this session up by hand as docs/line.md describes", path, p.id)
	}
	want := p.group[0].Files[0].SHA256
	if !fi.Mode().IsRegular() {
		return cfgErrf("%s is not a regular file, and it is the file this line wrote for session %s of this working directory: it is not shared or touched", path, p.group[0].Nick)
	}
	got, err := fileDigest(path)
	if err != nil {
		return cfgErrf("read %s: %v", path, err)
	}
	if got != want {
		return cfgErrf("%s is not the file this line wrote for session %s of this working directory: its digest is %s and the record has %s, so it was edited or replaced; it is not shared or touched", path, p.group[0].Nick, got, want)
	}
	p.reuse = true
	return nil
}

// fileMax bounds what is read to take a digest of a launch file: the ones the
// line writes are a few hundred bytes.
const fileMax = 1 << 20

// fileDigest is the digest of the exact bytes of the regular file at path, which
// is not opened if it is a link. A file past fileMax is not one the line wrote.
func fileDigest(path string) (string, error) {
	b, err := readLaunchFile(path)
	if err != nil {
		return "", err
	}
	return tableDigest(b), nil
}

// readLaunchFile reads the exact bytes of the regular file at path, which is not
// opened if it is a link. A file past fileMax is not one the line wrote.
func readLaunchFile(path string) ([]byte, error) {
	f, err := state.OpenRegular(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, fileMax+1))
	if err != nil {
		return nil, err
	}
	if len(b) > fileMax {
		return nil, fmt.Errorf("%s is larger than %d bytes", path, fileMax)
	}
	return b, nil
}

// mcpJSON is the working directory's .mcp.json: one server, parley, whose args are the
// channel's launch flags with the session's nick left to the environment it is
// started in.
func (p *linePlan) mcpJSON() ([]byte, error) {
	return lineMCPJSON(p.self, p.rec, p.base)
}

// lineMCPJSON is the .mcp.json of a Claude session of the line rec, which `line
// add` writes and `line set` writes again with other numbers in rec: the one place
// that decides what the file holds, so that the bytes of the two agree.
func lineMCPJSON(self string, rec lineRecord, base string) ([]byte, error) {
	return mcpConfigJSON(self, []string{"channel", "--stream", rec.Stream, "--nick", "${PARLEY_NICK}", "--state-dir", base,
		"--skill", "line", "--chair", rec.Chair, "--cap", strconv.Itoa(rec.Cap), "--window", rec.Window})
}

// checkMachine runs doctor's static checks for the session's harness, the server
// and the parley-line skill under the root that harness reads; a FAIL ends the
// run before any change. A server that is not answering is remembered only to be
// reported by `line new`; here it is a warning.
func (p *linePlan) checkMachine(ctx context.Context, w io.Writer) error {
	down, err := checkMachineWith(ctx, w, "parley line add", doctor.Options{
		Codex:       p.harness == harnessCodex,
		Claude:      p.harness == harnessClaude,
		OpenCode:    p.harness == harnessOpenCode,
		Antigravity: p.harness == harnessAntigravity,
		CodexBin:    p.codexBin,
		OpenCodeBin: p.openCodeBin,
		Server:      p.rec.Server,
		LineSkill:   true,
	})
	p.serverDown = down
	return err
}

// measureClaude builds a Claude session's instructions in this process, the way
// `parley channel --check` does, and refuses a launch that would be cut at Claude
// Code's cap.
func (p *linePlan) measureClaude() error {
	if p.harness != harnessClaude {
		return nil
	}
	return measureLineClaude(p.rec, p.nick, p.base, "--state-dir, --stream or the path of the parley binary")
}

// measureLineClaude is measureClaude for the Claude session nick of the line rec,
// with rec's cap and window; remedy names what to shorten.
func measureLineClaude(rec lineRecord, nick, base, remedy string) error {
	return measureClaude("session", remedy, channel.Config{
		Spec:   rec.Stream,
		Skill:  primer.SkillLine,
		Chair:  rec.Chair,
		Cap:    rec.Cap,
		Window: rec.windowDuration(),
	}, nick, base, []stream.Option{stream.WithLine(rec.Chair, rec.Cap, rec.windowDuration())})
}

// lineAddRun is one `line add` in progress.
type lineAddRun struct {
	lineRun
	plan *linePlan
	// file is the launch file entry the session is recorded with; wrote is whether
	// this run wrote the file, and excludeNote what it has to say of the exclude.
	file        lineFile
	wrote       bool
	excludeNote string
	// thread is the Codex thread or the OpenCode session id.
	thread    string
	answer    string
	replyDir  string
	replyFile string
}

// lockNick takes the session's nick lock without waiting, before anything is
// made: a nick that a running pump or Claude Code session holds would make a
// printed launch fail after Codex turns were spent. The directory this makes is
// registered for the rollback; the lock file is not, and no parley code unlinks
// one: a lock is held on the file's inode, so once the path is unlinked another
// process can create a new file there and lock it while the old inode is still
// locked. A refused or failed run therefore leaves <base>/<nick>/lock behind, as
// a pump does.
func (r *lineAddRun) lockNick() error {
	p := r.plan
	release, err := lockNicksMaking(p.base, []string{p.nick}, r.mkdirAll, func(nick, dir string) error {
		return fmt.Errorf("session %q is in use by a running pump or Claude Code session: its lock under %s is held; stop it, or give this session another nick", nick, dir)
	})
	if err != nil {
		return err
	}
	r.unlock = release
	return nil
}

// setUp adds the session, step by step; any error is the caller's cue to roll
// back, and then to release.
func (r *lineAddRun) setUp(ctx context.Context) error {
	p := r.plan
	if err := r.lockNick(); err != nil {
		return err
	}
	if hasLaunchFile(p.harness) {
		if err := r.writeLaunchFile(ctx); err != nil {
			return err
		}
	}
	switch p.harness {
	case harnessCodex:
		if err := r.startCodex(ctx); err != nil {
			return err
		}
	case harnessOpenCode:
		if err := r.startOpenCode(ctx); err != nil {
			return err
		}
	case harnessAntigravity:
		if err := r.makeReplyDir(); err != nil {
			return err
		}
	}
	return r.record()
}

// writeLaunchFile makes the session's launch file in the working directory,
// unless this line already wrote it for another session there, and puts its line
// in the repository's exclude file when it wrote it.
func (r *lineAddRun) writeLaunchFile(ctx context.Context) error {
	p := r.plan
	path, excludeLine := launchFileOf(p.harness, p.workdir)
	if len(p.group) > 0 {
		r.file = p.group[0].Files[0]
	}
	if p.reuse {
		r.logf("sharing %s with the other session of this working directory", path)
		return nil
	}

	// The working directory was resolved when planning began, and the doctor checks
	// ran since: one moved and replaced by a link meanwhile would put the file
	// in another directory, which teardown then refuses. Look again just before
	// anything is written.
	if moved := workdirMoved(p.workdir); moved != "" {
		return fmt.Errorf("session %s: %s; nothing was written there", p.nick, moved)
	}
	var data []byte
	if p.harness == harnessClaude {
		data = p.data
	} else {
		var err error
		if data, err = lineCodexConfig(p.id); err != nil {
			return err
		}
		dir := filepath.Dir(path)
		_, lerr := os.Lstat(dir)
		made := errors.Is(lerr, fs.ErrNotExist)
		if err := makeRealDir(dir); err != nil {
			return err
		}
		if made {
			r.file.MadeDir = true
			r.push("directory "+dir, func() error {
				if moved := workdirMoved(p.workdir); moved != "" {
					return leftAlone(moved)
				}
				return removeEmptyDir(dir)
			})
		}
	}
	if err := writeNewFileWithin(p.workdir, "the working directory", path, data, 0o644); err != nil {
		return err
	}
	digest := tableDigest(data)
	r.push("launch file "+path, func() error { return removeIfDigest(path, digest, p.workdir) })
	r.file.Path, r.file.SHA256 = path, digest
	r.wrote = true
	r.logf("wrote %s", path)

	file, note := excludeFileOf(ctx, p.workdir)
	if file == "" {
		r.excludeNote = note
		return nil
	}
	res, note, err := appendExcludeLine(file, excludeLine)
	switch {
	case err != nil:
		return err
	case note != "":
		r.excludeNote = note
	case res.added:
		// The file's creation is the line's whichever session made it: a Codex
		// session appending to the file a Claude session of this line created
		// shares the duty to remove it once empty, so teardown in any order leaves
		// no file behind. Rollback undoes only this append, so it keeps res.made.
		made := res.made || p.lineMadeExclude(file)
		r.file.ExcludeFile, r.file.ExcludeSep, r.file.ExcludeMade = file, res.sep, made
		r.push("exclude line "+excludeLine+" in "+file, func() error {
			_, err := removeExcludeLine(file, excludeLine, res.sep, res.made)
			return err
		})
		r.logf("added %s to %s", excludeLine, file)
	default:
		// The line is there. When another session of this line put it there (a
		// worktree of the same repository shares the exclude file), it is this
		// session's to take out too, once nothing else needs it.
		if owner, ok := p.excludeOwner(file, excludeLine); ok {
			r.file.ExcludeFile, r.file.ExcludeSep, r.file.ExcludeMade = file, owner.ExcludeSep, owner.ExcludeMade || p.lineMadeExclude(file)
		}
	}
	return nil
}

// lineMadeExclude reports whether a session of the line, of either harness,
// recorded creating the exclude file.
func (p *linePlan) lineMadeExclude(excludeFile string) bool {
	for _, s := range p.rec.Sessions {
		if len(s.Files) == 1 && s.Files[0].ExcludeMade && s.Files[0].ExcludeFile != "" &&
			resolveExisting(s.Files[0].ExcludeFile) == resolveExisting(excludeFile) {
			return true
		}
	}
	return false
}

// excludeOwner finds a session of the line that put the line in the exclude file:
// one whose launch file is of this harness's kind (it has the same line) and
// records that exclude file.
func (p *linePlan) excludeOwner(excludeFile, line string) (lineFile, bool) {
	for _, s := range p.rec.Sessions {
		_, l := launchFileOf(s.Harness, s.Workdir)
		if l != line || len(s.Files) != 1 || s.Files[0].ExcludeFile == "" {
			continue
		}
		if resolveExisting(s.Files[0].ExcludeFile) == resolveExisting(excludeFile) {
			return s.Files[0], true
		}
	}
	return lineFile{}, false
}

// lineCodexConfig is the Codex config a line writes: the constant body `table
// new` writes, behind a first comment line that names the line and carries a
// nonce. The body is a constant, so a copy of it that anyone else made would hash
// to the same digest; the nonce is what makes the digest a proof that this run
// wrote the file, and the record keeps the digest of the whole.
func lineCodexConfig(id string) ([]byte, error) {
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, fmt.Errorf("make a nonce for the Codex config: %w", err)
	}
	return []byte(fmt.Sprintf("# written by parley line add for line %s (%s)\n%s", id, hex.EncodeToString(nonce[:]), codexConfigTOML)), nil
}

// removeIfDigest removes the file at path if it is a regular file whose bytes
// hash to digest, which is the proof it is the one this run wrote; anything else
// there is left alone, and said.
func removeIfDigest(path, digest, workdir string) error {
	// The working directory was resolved when the run began; a path above it that
	// became a link since, or the directory moved away and replaced, puts the name
	// on another directory, and a file there is not shown to be this run's.
	if moved := workdirMoved(workdir); moved != "" {
		return leftAlone(moved)
	}
	// The same holds for the directory the file is in, .codex for a Codex
	// config: one replaced by a link since it was written points the name
	// outside the working directory.
	if dir := filepath.Dir(path); filepath.Clean(dir) != filepath.Clean(workdir) {
		if di, err := os.Lstat(dir); err == nil && di.Mode()&fs.ModeSymlink != 0 {
			return leftAlone(dir + " is a symlink now")
		}
	}
	li, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return errNothingToUndo
	case err != nil:
		return err
	case !li.Mode().IsRegular():
		return leftAlone("it is no longer a regular file")
	}
	got, err := fileDigest(path)
	if err != nil {
		return leftAlone(err.Error())
	}
	if got != digest {
		return leftAlone("it no longer holds what this run wrote")
	}
	return os.Remove(path)
}

// makeReplyDir makes the session's reply directory, the one its reply file goes
// in, and registers its removal.
func (r *lineAddRun) makeReplyDir() error {
	p := r.plan
	// The same kind of directory the channel front makes for a Claude session's
	// reply: 0700 under $TMPDIR, because Codex's workspace-write sandbox can write
	// $TMPDIR and, of the state base, nothing. For an OpenCode session it is a
	// place under $TMPDIR of the session's own, which OpenCode asks about before
	// the first write (external_directory) and the human answers in the TUI. An
	// Antigravity session wrote it with no question in Auto mode, on agy 1.6.5.
	dir, err := os.MkdirTemp("", lineReplyPrefix(p.id))
	if err != nil {
		return fmt.Errorf("create the reply directory: %w", err)
	}
	r.push("reply directory "+dir, func() error { return os.RemoveAll(dir) })
	if dir, err = filepath.Abs(dir); err != nil {
		return fmt.Errorf("resolve the reply directory: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("set permissions on %s: %w", dir, err)
	}
	// What lets `line drop` know the directory is this session's before it removes
	// it: the line's id and the session's nick.
	if err := writeNewFile(filepath.Join(dir, lineReplyMarker), []byte(lineReplyMarkerContent(p.id, p.nick)), 0o600); err != nil {
		return err
	}
	r.replyDir = dir
	r.replyFile = filepath.Join(dir, p.nick+".reply")
	return nil
}

// startCodex makes the session's reply directory and starts its Codex
// session on the line's primer, recording the thread for --thread auto.
func (r *lineAddRun) startCodex(ctx context.Context) error {
	p := r.plan
	if err := r.makeReplyDir(); err != nil {
		return err
	}

	text := primer.Render(primer.Params{
		Front:     primer.Codex,
		Command:   p.self,
		Spec:      p.rec.Stream,
		Nick:      p.nick,
		StateDir:  p.base,
		ReplyPath: r.replyFile,
		Skill:     primer.SkillLine,
		Chair:     p.rec.Chair,
		Cap:       p.rec.Cap,
		Window:    p.rec.windowDuration(),
	})
	thread, answer, err := startCodexSession(ctx, r, codexSession{
		noun: "session", nick: p.nick, model: p.model, dir: p.workdir,
		bin: p.codexBin, name: p.codexName(), prompt: text, base: p.base, stream: p.rec.Stream,
		// The primer turn answers a text and posts nothing; in the user's working
		// directory it has no business writing.
		sandbox: "read-only",
		// A line's working directory may be one that is no git repository.
		skipGitRepoCheck: true,
	})
	if err != nil {
		return err
	}
	r.thread, r.answer = thread, answer
	return nil
}

// startOpenCode makes the session's reply directory and starts its OpenCode
// session on the line's primer, under an id parley makes the way OpenCode does,
// recording the session for --session auto. A machine whose opencode is not an
// OpenCode 2 has failed doctor's static check before anything is made.
func (r *lineAddRun) startOpenCode(ctx context.Context) error {
	p := r.plan
	if err := r.makeReplyDir(); err != nil {
		return err
	}
	text := primer.Render(primer.Params{
		Front:     primer.OpenCode,
		Command:   p.self,
		Spec:      p.rec.Stream,
		Nick:      p.nick,
		StateDir:  p.base,
		ReplyPath: r.replyFile,
		Skill:     primer.SkillLine,
		Chair:     p.rec.Chair,
		Cap:       p.rec.Cap,
		Window:    p.rec.windowDuration(),
	})
	sid, err := opencode.NewSessionID()
	if err != nil {
		return err
	}
	id, answer, err := startOpenCodeSession(ctx, r, openCodeSession{
		nick: p.nick, model: p.model, dir: p.workdir,
		bin: p.openCodeBin, name: p.openCodeName(), sid: sid, title: fmt.Sprintf("parley line %s %s", p.id, p.nick),
		prompt: text, base: p.base, stream: p.rec.Stream,
	})
	if err != nil {
		return err
	}
	r.thread, r.answer = id, answer
	return nil
}

// lineReplyMarkerContent is what a session's reply directory
// holds in its marker: the line's id, then the session's nick, each ending in a
// newline.
func lineReplyMarkerContent(id, nick string) string { return id + "\n" + nick + "\n" }

// codexName is how the lines printed for the human, and the rollback's own
// account of what it ran, spell the codex this line uses: the one --codex-bin
// named when the line was made, shell-quoted, else plain codex.
func (p *linePlan) codexName() string {
	if p.codexGiven {
		return q(p.codexBin)
	}
	return codexDefault
}

// openCodeName is codexName's counterpart for the opencode --opencode-bin names.
func (p *linePlan) openCodeName() string {
	if p.openCodeGiven {
		return q(p.openCodeBin)
	}
	return doctor.DefaultOpenCodeBin
}

// record adds the session to line.json, through a temp file and a rename, after
// every other step; the previous record is put back by the rollback.
func (r *lineAddRun) record() error {
	p := r.plan
	rec := p.rec
	rec.Sessions = append([]lineSession(nil), rec.Sessions...)
	// A launch file rewritten for a working directory whose sessions had lost it has
	// a new digest, which every session of the working directory holds.
	if r.wrote {
		for i, s := range rec.Sessions {
			if s.Harness == p.harness && sameDir(s.Workdir, p.workdir) {
				rec.Sessions[i].Files = []lineFile{r.file}
			}
		}
	}
	// A session with no launch file has a record that says so with an empty list.
	files := []lineFile{}
	if hasLaunchFile(p.harness) {
		files = []lineFile{r.file}
	}
	rec.Sessions = append(rec.Sessions, lineSession{
		Nick: p.nick, Harness: p.harness, Model: p.model, Workdir: p.workdir,
		Thread: r.thread, ReplyDir: r.replyDir, Files: files,
	})
	dir := lineDirOf(p.base, p.id)
	// The write goes through a temp file and a rename, so a failure leaves the old
	// record whole and there is nothing to put back; once it has succeeded, an
	// interrupt is the only thing left that can undo it.
	if _, err := writeLineRecord(dir, rec); err != nil {
		return err
	}
	r.push("line record "+filepath.Join(dir, lineRecordName), func() error {
		return writeFileAtomic(filepath.Join(dir, lineRecordName), p.recBytes, 0o600)
	})
	return nil
}

// runbook is what goes to stdout: what the human runs next, in order. Shell
// commands have every path, stream, thread id and model quoted.
func (p *linePlan) runbook(r *lineAddRun) string {
	var b strings.Builder
	step := 0
	next := func(format string, a ...any) {
		step++
		fmt.Fprintf(&b, "\n%d. "+format+"\n\n", append([]any{step}, a...)...)
	}
	cmd := func(line string) { fmt.Fprintf(&b, "    %s\n", line) }

	file, _ := launchFileOf(p.harness, p.workdir)
	where := p.workdir
	if p.workdirDefaulted {
		where += " (the current directory)"
	}
	fmt.Fprintf(&b, "Session %s (%s) is added to line %s, working directory %s.\n", p.nick, p.harness, p.id, where)
	switch {
	case !hasLaunchFile(p.harness):
		b.WriteString("Wrote nothing in the working directory.\n")
	case r.wrote:
		fmt.Fprintf(&b, "Wrote %s.", file)
		if r.file.ExcludeFile != "" {
			_, line := launchFileOf(p.harness, p.workdir)
			fmt.Fprintf(&b, " Added %s to %s, to keep it out of git status.", line, r.file.ExcludeFile)
		}
		b.WriteString("\n")
	default:
		fmt.Fprintf(&b, "Shares %s, which this line wrote for another session of the working directory.\n", file)
	}
	if r.excludeNote != "" {
		fmt.Fprintf(&b, "Note: %s.\n", r.excludeNote)
	}

	if p.harness == harnessClaude {
		launch := claudeLaunch(p.nick, p.model)
		b.WriteString("What is left is yours, in this order:\n")
		next("Launch the session from its working directory, and approve the project server parley when it asks.")
		cmd("cd " + q(p.workdir))
		cmd(launch)
		b.WriteString("\n   A conversation that is already under way joins the line with the same launch plus --resume <session-id>,\n   and keeps its history:\n\n")
		cmd(launch + " --resume <session-id>")
		next("Check that /mcp shows parley connected, and that the notice below the startup banner reads\n   %q;\n   /mcp alone also passes on a launch without --dangerously-load-development-channels, which never hears the channel.\n   Then type /parley-line.", channelNotice)
		return b.String()
	}

	if p.harness == harnessOpenCode {
		b.WriteString(p.openCodeRunbook(r))
		return b.String()
	}

	if p.harness == harnessAntigravity {
		b.WriteString(p.antigravityRunbook(r))
		return b.String()
	}

	fmt.Fprintf(&b, "Codex thread %s.\n\n", r.thread)
	fmt.Fprintf(&b, "Network: %s\n", codexNetworkNotice)
	codexBin := ""
	if p.codexGiven {
		codexBin = p.codexBin
	}
	b.WriteString("\nWhat is left is yours, in this order:\n")
	next("In one terminal start its pump, before the session posts:")
	cmd(codexPump(p.self, p.rec, p.nick, p.base, codexBin))
	next("In another, resume its session, then type $parley-line:")
	cmd(fmt.Sprintf("%s resume %s -C %s -a on-request", p.codexName(), q(r.thread), q(p.workdir)))
	b.WriteString("\n   Check that /status shows workspace-write and network on")
	if p.model != "" {
		fmt.Fprintf(&b, ", and its model (%s); the model check is unverified on a resumed session, so confirm it here", p.model)
	}
	b.WriteString(".\n")
	fmt.Fprintf(&b, "\n   Session %s's answer to its primer (codex exec, thread %s):\n\n", p.nick, r.thread)
	answer := plainAnswer(r.answer)
	if answer == "" {
		answer = "(none: the turn ended without a final message)"
	}
	b.WriteString(indent(answer, "        ") + "\n")
	return b.String()
}

// openCodeRunbook is the part of the runbook that is an OpenCode session's.
// OpenCode's TUI, run and session commands reach one background service per user,
// which the pump finds from the file the service writes. So the TUI comes first,
// as it is what starts the service, and there is no port to share between the two
// commands and no password to carry: the service's own is in that file.
func (p *linePlan) openCodeRunbook(r *lineAddRun) string {
	var b strings.Builder
	step := 0
	next := func(format string, a ...any) {
		step++
		fmt.Fprintf(&b, "\n%d. "+format+"\n\n", append([]any{step}, a...)...)
	}
	cmd := func(line string) { fmt.Fprintf(&b, "    %s\n", line) }

	fmt.Fprintf(&b, "OpenCode session %s.\n", r.thread)
	b.WriteString("\nWhat is left is yours, in this order:\n")
	next("In one terminal, start OpenCode on its session, in its working directory. It comes first: it starts OpenCode's background\n   service if none runs, and the pump checks as it starts that the service answers and knows the session. There is no port\n   to choose: the pump finds the service from the file the service writes, service.json in $XDG_STATE_HOME/opencode\n   (~/.local/state/opencode if that is not set), so both commands need the same HOME and XDG_STATE_HOME.")
	cmd("cd " + q(p.workdir))
	cmd(fmt.Sprintf("%s -s %s", p.openCodeName(), q(r.thread)))
	next("In another, start its pump:")
	cmd(openCodePump(p.self, p.rec, p.nick, p.base))
	next("Check that the session has loaded the parley-line skill. OpenCode loads a skill with its skill tool and has no /parley-line\n   command; if its answer to the primer below does not show it did, ask it to load the skill.")
	fmt.Fprintf(&b, "Notes:\n")
	fmt.Fprintf(&b, "  The reply file, %s, is outside the session's working directory. OpenCode allows external_directory by default,\n", q(r.replyFile))
	b.WriteString("  so writing it asks nothing. To be asked, add this rule to your opencode.jsonc and answer for the\n  reply directory when it asks:\n")
	b.WriteString("    { \"permissions\": [ { \"action\": \"external_directory\", \"resource\": \"*\", \"effect\": \"ask\" } ] }\n")
	b.WriteString("  The session was made by opencode run --session, which adds no permission rules of its own to the session. A run has no one\n")
	b.WriteString("  to ask, so during the primer turn it rejected any permission ask and cancelled any question; from here the session's agent\n  and your configuration decide.\n")
	b.WriteString("  The service's password is in its service file (mode 600) and the pump reads it from there and sends it to the service's\n")
	b.WriteString("  loopback address only; it is never printed. For an opencode serve of your own, run the pump with --port <n> and\n")
	b.WriteString("  OPENCODE_PASSWORD (or OPENCODE_SERVER_PASSWORD) set to the password it was started with.\n")
	b.WriteString("  If you interrupt the session, the pump holds deliveries until you send it something.\n")
	fmt.Fprintf(&b, "  Parley was %s.\n", doctor.OpenCodeVerifiedNote)
	fmt.Fprintf(&b, "\n   Session %s's answer to its primer (opencode run, session %s):\n\n", p.nick, r.thread)
	answer := plainAnswer(r.answer)
	if answer == "" {
		answer = "(none: the turn ended without a final message)"
	}
	b.WriteString(indent(answer, "        ") + "\n")
	return b.String()
}

// antigravityRunbook is the part of the runbook that is an Antigravity session's.
// There is one terminal: the session starts its pump itself, because agy tells
// only the commands its agent runs where the session's server is. Its primer is
// made by the launch line and kept in no file, so none can go out of date.
func (p *linePlan) antigravityRunbook(r *lineAddRun) string {
	var b strings.Builder
	cmd := func(line string) { fmt.Fprintf(&b, "    %s\n", line) }

	model := ""
	if p.model != "" {
		model = " --model " + q(p.model)
	}
	made := antigravityPrimer(p.self, p.rec, p.nick, p.base, r.replyFile)
	b.WriteString("\nWhat is left is yours, in this order:\n")
	b.WriteString("\n1. Launch the session from its working directory. The primer is its first message, and has it start its own pump.\n\n")
	cmd("cd " + q(p.workdir))
	cmd(fmt.Sprintf("%s%s --prompt-interactive \"$(%s)\"", antigravity.DefaultBin, model, made))
	b.WriteString("\n2. Approve two commands when it asks: parley antigravity, its pump, at once, and parley send, at its first post. Both have to\n   run outside agy's terminal sandbox, which refuses connections to this machine. Yes, and always allow in this conversation,\n   spares you the question at each later post.\n")
	b.WriteString("\n3. Check that the session has loaded the parley-line skill, and that /tasks shows the pump running. If its answer to the\n   primer does not show it read the skill, type /parley-line.\n\n")
	b.WriteString("Notes:\n")
	b.WriteString("  The pump ends when agy does. After agy --conversation <id>, ask the session to start its parley pump again, as a background\n  command outside the terminal sandbox:\n\n")
	cmd(antigravityPump(p.self, p.rec, p.nick, p.base))
	b.WriteString("\n  A conversation that is already under way joins the line when you paste its primer into it; this prints it:\n\n")
	cmd(made)
	b.WriteString("\n  Deliveries are held while no agy window has the conversation open (after /clear or /detach, until /resume), and after you\n  interrupt the session, until you send it something.\n")
	fmt.Fprintf(&b, "  Parley was %s.\n", doctor.AntigravityVerifiedNote)
	return b.String()
}

// antigravityPrimer is the command that prints an Antigravity session's primer.
func antigravityPrimer(self string, rec lineRecord, nick, base, replyFile string) string {
	return fmt.Sprintf("%s primer --front antigravity --stream %s --nick %s --skill line --chair %s --cap %d --window %s --state-dir %s --reply-file %s",
		q(self), q(rec.Stream), nick, rec.Chair, rec.Cap, rec.Window, q(base), q(replyFile))
}

// antigravityPump is codexPump's counterpart for an Antigravity session, the one
// its primer has it run.
func antigravityPump(self string, rec lineRecord, nick, base string) string {
	return fmt.Sprintf("%s antigravity --stream %s --nick %s --state-dir %s --skill line --chair %s --cap %d --window %s",
		q(self), q(rec.Stream), nick, q(base), rec.Chair, rec.Cap, rec.Window)
}

// claudeLaunch is the line that starts a Claude session, in its working
// directory, on the project server parley: `line add` prints it, with --resume
// <session-id> after it for a conversation that is under way, and `line set` does
// when the session has to start again. model is the session's, when it has one.
func claudeLaunch(nick, model string) string {
	launch := "PARLEY_NICK=" + nick + " claude --dangerously-load-development-channels server:parley"
	if model != "" {
		launch += " --model " + q(model)
	}
	return launch
}

// codexPump is the pump line of a Codex session of the line rec: the one `line add`
// prints and `line set` prints again with the numbers that are in rec. codexBin is
// the codex the line was made with, or empty when plain codex is meant.
func codexPump(self string, rec lineRecord, nick, base, codexBin string) string {
	extra := ""
	if codexBin != "" {
		extra = " --codex-bin " + q(codexBin)
	}
	return fmt.Sprintf("%s codex --stream %s --nick %s --state-dir %s --thread auto --skill line --chair %s --cap %d --window %s%s",
		q(self), q(rec.Stream), nick, q(base), rec.Chair, rec.Cap, rec.Window, extra)
}

// openCodePump is codexPump's counterpart for an OpenCode session.
func openCodePump(self string, rec lineRecord, nick, base string) string {
	return fmt.Sprintf("%s opencode --stream %s --nick %s --session auto --skill line --chair %s --cap %d --window %s --state-dir %s",
		q(self), q(rec.Stream), nick, rec.Chair, rec.Cap, rec.Window, q(base))
}

// tracked reports whether git's index in dir holds rel. A directory outside any
// repository, or a git that cannot answer, holds nothing: such a directory has no
// index a written file could become a change to.
func tracked(dir, rel string) bool {
	args := append(append([]string(nil), wtGitFlags...), "ls-files", "--", filepath.ToSlash(rel))
	out, _, err := runGit(context.Background(), dir, gitEnv(), args, args)
	return err == nil && strings.TrimSpace(out) != ""
}
