package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/colinsurprenant/parley/internal/primer"
	"github.com/colinsurprenant/parley/internal/state"
	"github.com/colinsurprenant/parley/internal/stream"
)

// A line is a few long-running sessions, each in a working directory of its own,
// and one human on one channel, under --skill line. What `line new` keeps of it is
// <state base>/lines/<id>/line.json, the record `line add`, `line set`, `line drop`
// and `line end` read and write; the rest is elsewhere: each session's launch file in its
// working directory (.mcp.json or .codex/config.toml, and a line in the
// repository's info/exclude when the directory is a repository's top; an OpenCode
// or an Antigravity session has none), a Codex session's thread record or
// an OpenCode session's session record under its own nick's directory of the
// base, its reply directory under $TMPDIR, and the id's lock
// <base>/.ids/<id>.lock. "lines" sits beside the per-nick directories of the
// same base, as "tables" and "builds" do, which is why no participant may be
// called any of the three.
//
// What parley trusts, for the commands in line_new.go, line_add.go, line_set.go
// and line_drop.go (written out in docs/line.md, "What parley trusts"):
//
//   - Trusted: parley's own state (line.json under <state base>/lines/<id>/,
//     made 0700; the thread records, cursors and lock files under the nicks' own
//     directories of the base; the id's lock), and the flags the human gives.
//     A deliberate hand edit of that state is out of scope.
//   - Not parley's state: the user's working directories. A launch file there is the
//     line's only if its bytes still hash to the digest the record holds, and
//     only that proof lets `line drop` delete it or `line set` rewrite it, and
//     `line set` does it atomically and never through a link. Nothing in a working
//     directory is overwritten, written through a link or removed on any other ground.
//     Nor does `line set` print or decide anything from the bytes of a launch file
//     unless they hash to the recorded digest: a command, a window or a path in
//     other bytes could be anyone's, and a refusal echoes none of them. Bytes that
//     do hash to it are parsed, for the command and the numbers, which is how it
//     knows a file already has the numbers asked for. The one other thing it does
//     with bytes that do not is compare them with what the run would write, which
//     never parses them, and which a file left by a run cut short after it replaced
//     the file is recognized by; it proves them again before it records their digest.
//   - Untrusted: Codex's output and the thread id it announces (checked to be a
//     UUID), OpenCode's output and the session id it announces (checked to have
//     the shape of one, and to be the one every event of the turn carries),
//     git's output, and what a session wrote in its working directory.
//   - Not parley's to police: what an OpenCode session does with its harness's
//     permissions. Its bash tool runs without approval by default, and its
//     file tools ask only before writing outside the working directory; parley is
//     not a sandbox, and `line add` writes nothing in an OpenCode session's
//     working directory.
const (
	linesDirName    = state.LinesDir
	lineRecordName  = "line.json"
	lineReplyMarker = ".parley-line"

	// lineMCPName and lineCodexConfigName are the launch files, relative to the
	// working directory, and the lines `line add` puts in info/exclude for them.
	lineMCPName         = ".mcp.json"
	lineCodexDirName    = ".codex"
	lineCodexConfigName = ".codex/config.toml"
)

// lineRecordMax bounds what readLineRecord reads: the line's facts and a few
// sessions' paths, a few KiB. A larger file is damage, and `line add` refuses to
// write one that `line drop` and `line end` would then refuse to read.
const lineRecordMax = 64 << 10

func lineDirOf(base, id string) string { return filepath.Join(base, linesDirName, id) }

// lineReplyPrefix is the name of a session's reply directory, which every harness's
// but Claude's has, up to the random string os.MkdirTemp adds.
func lineReplyPrefix(id string) string { return "parley-line-" + id + "-" }

func checkLineID(id string) error {
	if !tableIDRE.MatchString(id) {
		return cfgErrf("line id %q must match [a-z0-9][a-z0-9-]{0,31}: it is the channel #<id> and a directory name", id)
	}
	return nil
}

// checkNotALine refuses, for the table or build that is being made (what), an id
// that is live as a line: the id is one namespace for the three, the channel and
// the lock. Called under the id's lock.
func checkNotALine(base, id, what string) error {
	if _, err := os.Lstat(lineDirOf(base, id)); err == nil {
		return cfgErrf("%q is already a line under %s: parley line end %s takes it down, and %s takes another id", id, base, id, what)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("look for %s: %w", lineDirOf(base, id), err)
	}
	return nil
}

// cmdLine runs the line verbs: new sets a line up, add puts a session on it, set
// changes its breaker, drop takes a session off and end takes the line down.
func cmdLine(args []string) error {
	if len(args) == 0 {
		lineUsage(os.Stderr)
		return cfgErrf("parley line needs a verb: new, add, set, drop or end")
	}
	switch args[0] {
	case "-h", "-help", "--help", "help":
		lineUsage(os.Stdout)
		return nil
	case "new":
		return cmdLineNew(args[1:])
	case "add":
		return cmdLineAdd(args[1:])
	case "set":
		return cmdLineSet(args[1:])
	case "drop":
		return cmdLineDrop(args[1:])
	case "end":
		return cmdLineEnd(args[1:])
	}
	lineUsage(os.Stderr)
	return cfgErrf("unknown line verb %q: the verbs are new, add, set, drop and end", args[0])
}

func lineUsage(w io.Writer) {
	fmt.Fprint(w, lineUsageNew+"\n"+lineUsageAdd+"\n"+lineUsageSet+"\n"+lineUsageDrop+"\n"+lineUsageEnd+"\n")
}

const (
	lineUsageNew  = "usage: parley line new <id> --chair <nick> [--cap 20] [--window 10m] [--server 127.0.0.1:6667] [--state-dir <dir>] [--codex-bin codex] [--opencode-bin opencode]"
	lineUsageAdd  = "usage: parley line add <id> --nick <nick> --harness claude|codex|opencode|antigravity [--model <model>] [--workdir <absolute dir>] [--state-dir <dir>]"
	lineUsageSet  = "usage: parley line set <id> [--cap <n>] [--window 10m] [--state-dir <dir>]  (at least one of --cap and --window)"
	lineUsageDrop = "usage: parley line drop <id> <nick> [--force] [--state-dir <dir>]"
	lineUsageEnd  = "usage: parley line end <id> [--force] [--state-dir <dir>]"
)

// parseInterleaved parses fs over args with the positional arguments allowed
// anywhere among the flags, as `parley line drop demo plan --force` and `parley
// line drop demo --force plan` both write it, and returns the positionals in
// order. The flag package stops at the first one, so it is parsed again after
// each. A "--" ends the flags for good: what follows it is positional, a nick
// that begins with '-' (stream.ValidNick allows one) included, and is not parsed
// again, which is why every command a verb prints puts its options first, then
// "--", then the positionals. A help request is flag.ErrHelp, a bad flag any
// other error, as with parseFlags.
func parseInterleaved(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if end := flagsEnd(fs, args); end >= 0 {
			if err := parseFlags(fs, args[:end]); err != nil {
				return nil, err
			}
			return append(pos, args[end+1:]...), nil
		}
		if err := parseFlags(fs, args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			return pos, nil
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

// flagsEnd is the index in args of the "--" that ends its flags, or -1 when the
// flags end at a positional argument or at the end of args. It reads args the way
// the flag package does, up to its first positional: a flag that takes a value takes
// the next argument whatever it begins with, so a "--" that is a flag's value is not
// one that ends them. What it cannot place (an unknown flag, bad syntax) is left to
// the parse, which reports it.
func flagsEnd(fs *flag.FlagSet, args []string) int {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if len(a) < 2 || a[0] != '-' {
			return -1
		}
		if a == "--" {
			return i
		}
		name := strings.TrimPrefix(strings.TrimPrefix(a, "-"), "-")
		if name == "" || name[0] == '-' || name[0] == '=' {
			return -1
		}
		if strings.Contains(name, "=") {
			continue
		}
		f := fs.Lookup(name)
		if f == nil {
			return -1
		}
		if b, ok := f.Value.(interface{ IsBoolFlag() bool }); !ok || !b.IsBoolFlag() {
			i++
		}
	}
	return -1
}

// lineDropCommand is the `line drop` of session nick on line id, run by the binary
// self, as it is printed: options first, then "--", then the positionals, so that a
// nick that begins with '-' is not read as a flag. force adds --force.
func lineDropCommand(self, id, nick, base string, force bool) string {
	cmd := q(self) + " line drop"
	if force {
		cmd += " --force"
	}
	return fmt.Sprintf("%s --state-dir %s -- %s %s", cmd, q(base), id, nick)
}

// lineAddCommand is the `line add` that puts session s on line id again, run by the
// binary self, as it is printed: every option, then "--", then the id. The nick is
// the value of --nick, which the flag package takes whatever it begins with.
func lineAddCommand(self, id string, s lineSession, base string) string {
	cmd := fmt.Sprintf("%s line add --nick %s --harness %s --workdir %s", q(self), s.Nick, s.Harness, q(s.Workdir))
	if s.Model != "" {
		cmd += " --model " + q(s.Model)
	}
	return fmt.Sprintf("%s --state-dir %s -- %s", cmd, q(base), id)
}

// lineRecord is what `line new` keeps of a line so that the other verbs can act
// on it: the line's facts, which every session inherits, and what each session
// made. It holds no stream content, only names, paths and digests.
type lineRecord struct {
	ID       string `json:"id"`
	Stream   string `json:"stream"`
	Server   string `json:"server"`
	StateDir string `json:"state_dir"`
	Chair    string `json:"chair"`
	Cap      int    `json:"cap"`
	// Window is the breaker's window as it is written on a command line: 10m, 90s.
	Window string `json:"window"`
	// CodexBin is the resolved codex when --codex-bin was given to `line new`, and
	// empty when plain codex on the PATH is meant.
	CodexBin string `json:"codex_bin,omitempty"`
	// OpenCodeBin is CodexBin's counterpart for --opencode-bin.
	OpenCodeBin string        `json:"opencode_bin,omitempty"`
	Created     string        `json:"created"`
	Sessions    []lineSession `json:"sessions"`
}

// lineSession is one session of the line. Thread is the Codex thread's UUID or the
// OpenCode session's id; the other two harnesses have none, an Antigravity
// session's pump being told its conversation by agy. ReplyDir is every session's
// but a Claude one's. Files is the one launch file of a Claude or Codex session,
// and empty for the others, which have none.
type lineSession struct {
	Nick    string `json:"nick"`
	Harness string `json:"harness"`
	Model   string `json:"model,omitempty"`
	// Workdir is the session's working directory. The key stays "checkout", its
	// name before the flag became --workdir: a record is read with plain
	// json.Unmarshal, and a renamed key would load as empty from the records of
	// lines already running.
	Workdir  string     `json:"checkout"`
	Thread   string     `json:"thread,omitempty"`
	ReplyDir string     `json:"reply_dir,omitempty"`
	Files    []lineFile `json:"files"`
}

// lineFile is a launch file the line wrote in a working directory: its path, the
// digest of its exact bytes, and what else the line made for it. Every session of
// one working directory and harness lists the same file, and the same entry for it; the
// file is the line's until the last of them is dropped.
type lineFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	// ExcludeFile is the exclude file (the repository's info/exclude, which every
	// worktree of a repository shares) that holds the file's line because the line
	// put it there: this session appended it, or another session of the line had.
	// It is empty when the line added none: the working directory was not a git
	// repository's top, or the line was in the file already and no session of the
	// line had put it there.
	ExcludeFile string `json:"exclude_file,omitempty"`
	// ExcludeSep is whether the exclude file did not end in a newline, so that the
	// line had to end its last line first. That newline goes with the line when the
	// line is still the last in the file, and stays when another line was appended
	// after it, since it then ends a line that is no longer last.
	ExcludeSep bool `json:"exclude_sep,omitempty"`
	// ExcludeMade is whether the exclude file was not there and the line created
	// it; it is removed with the line if nothing else has been written to it.
	ExcludeMade bool `json:"exclude_made,omitempty"`
	// MadeDir is whether the line made the .codex directory the file is in.
	MadeDir bool `json:"made_dir,omitempty"`
}

// windowDuration is the breaker's window; the record check has shown it parses.
func (r lineRecord) windowDuration() time.Duration {
	d, _ := time.ParseDuration(r.Window)
	return d
}

// session finds the session called nick, matching nicks the way the server does.
func (r lineRecord) session(nick string) (int, bool) {
	for i, s := range r.Sessions {
		if stream.NickEqual(s.Nick, nick) {
			return i, true
		}
	}
	return 0, false
}

// sharing is the sessions of the record, but skip (an index, or -1), that use the
// launch file harness has in workdir: the same harness, the same directory. A
// harness with no launch file shares nothing.
func (r lineRecord) sharing(harness, workdir string, skip int) []lineSession {
	return sharingAmong(r.Sessions, harness, workdir, skip)
}

// sharingAmong is sharing over any slice of the record's sessions, so that `line
// add`, which decides to share a launch file, and `line drop`, which decides
// whether anyone still uses it, answer by one rule.
func sharingAmong(of []lineSession, harness, workdir string, skip int) []lineSession {
	if !hasLaunchFile(harness) {
		return nil
	}
	var out []lineSession
	for i, s := range of {
		if i != skip && s.Harness == harness && sameDir(s.Workdir, workdir) {
			out = append(out, s)
		}
	}
	return out
}

// sameDir reports whether two paths name one directory, links resolved as far as
// they exist.
func sameDir(a, b string) bool { return resolveExisting(a) == resolveExisting(b) }

// hasLaunchFile is whether a session of this harness has a launch file in its
// working directory. An OpenCode or an Antigravity session has none: nothing like
// .mcp.json or .codex/config.toml is written for it, so there is no file for the
// verbs to share, to prove by its digest, to exclude from git or to remove.
func hasLaunchFile(harness string) bool { return harness == harnessClaude || harness == harnessCodex }

// launchFileOf is the launch file a session of this harness has in workdir, and
// the line `line add` appends to the exclude file for it; both are empty for a
// harness with none.
func launchFileOf(harness, workdir string) (path, excludeLine string) {
	switch harness {
	case harnessCodex:
		return filepath.Join(workdir, lineCodexDirName, "config.toml"), "/" + lineCodexConfigName
	case harnessClaude:
		return filepath.Join(workdir, lineMCPName), "/" + lineMCPName
	}
	return "", ""
}

func noLineErr(base, id string) error {
	if fi, err := os.Lstat(lineDirOf(base, id)); err == nil && fi.IsDir() {
		return cfgErrf("no line %q under %s (looked for %s): its directory is there without a record, a line new that did not finish; if it holds nothing, parley line end %s removes it", id, base, filepath.Join(lineDirOf(base, id), lineRecordName), id)
	}
	return cfgErrf("no line %q under %s (looked for %s)", id, base, filepath.Join(lineDirOf(base, id), lineRecordName))
}

// emptyLineDir is whether dir is what a `line new` that was killed between making
// the directory and writing the record leaves: a real directory that holds no
// line.json and nothing else, but for the temp file the record's write goes
// through.
func emptyLineDir(dir string) (bool, error) {
	fi, err := os.Lstat(dir)
	if err != nil || !fi.IsDir() {
		return false, err
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	for _, e := range ents {
		if !strings.HasPrefix(e.Name(), ".tmp-"+lineRecordName+"-") || !e.Type().IsRegular() {
			return false, nil
		}
	}
	return true, nil
}

// lineDirIsThere is whether anything is at the line's directory: the verbs ask it
// before they take the id's lock, so that an id that was never a line leaves no
// lock file in the base. The record is read after the lock is taken, and that
// read is the one that counts.
func lineDirIsThere(base, id string) bool {
	_, err := os.Lstat(lineDirOf(base, id))
	return !errors.Is(err, fs.ErrNotExist)
}

// readLineRecord loads and checks the record of line id under base, and returns
// the bytes it read too, which a rollback puts back. A line that is not there is
// the invocation's mistake; a record that is there and is not one this binary
// wrote is not trusted, because the verbs delete the paths it names.
func readLineRecord(base, id string) (lineRecord, []byte, error) {
	path := filepath.Join(lineDirOf(base, id), lineRecordName)
	b, err := readRecordFile(path, "line", lineRecordMax)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return lineRecord{}, nil, noLineErr(base, id)
		}
		return lineRecord{}, nil, err
	}
	var rec lineRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		return lineRecord{}, nil, fmt.Errorf("line record %s is not valid: %w", path, err)
	}
	if err := rec.check(id, base); err != nil {
		return lineRecord{}, nil, fmt.Errorf("line record %s is not valid: %w", path, err)
	}
	return rec, b, nil
}

// writeLineRecord stores the record in dir as line.json, mode 0600, through a
// temp file and a rename, and refuses one the reader would refuse for its size.
// It returns the bytes it wrote.
func writeLineRecord(dir string, rec lineRecord) ([]byte, error) {
	data, err := encodeLineRecord(rec)
	if err != nil {
		return nil, err
	}
	if err := writeFileAtomic(filepath.Join(dir, lineRecordName), data, 0o600); err != nil {
		return nil, err
	}
	return data, nil
}

// encodeLineRecord is the bytes writeLineRecord stores for rec, or the refusal it
// would give: a verb that has to write several records asks it of each of them
// before it writes the first.
func encodeLineRecord(rec lineRecord) ([]byte, error) {
	if rec.Sessions == nil {
		rec.Sessions = []lineSession{}
	}
	// A record the readers would refuse is never written: the verb that would have
	// written it fails, and rolls back, instead of leaving a line nothing can take
	// down.
	if err := rec.check(rec.ID, rec.StateDir); err != nil {
		return nil, fmt.Errorf("the line record would not be valid, and the line verbs would then refuse it: %w", err)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(rec); err != nil {
		return nil, fmt.Errorf("encode the line record: %w", err)
	}
	if buf.Len() > lineRecordMax {
		return nil, fmt.Errorf("the line record would be %d bytes, over the %d bytes the line verbs read, and they would then refuse to take the line down: shorten what it holds (the paths, the models)", buf.Len(), lineRecordMax)
	}
	return buf.Bytes(), nil
}

// check holds the record to what a `line new` and the `line add`s after it write.
func (r lineRecord) check(id, base string) error {
	if r.ID != id {
		return fmt.Errorf("it is line %q, not %q", r.ID, id)
	}
	if !filepath.IsAbs(r.StateDir) || filepath.Clean(r.StateDir) != filepath.Clean(base) {
		return fmt.Errorf("it was made under the state directory %q, not %q", r.StateDir, base)
	}
	if r.Stream == "" || !strings.HasPrefix(r.Stream, "irc://"+r.Server+"/") {
		return fmt.Errorf("stream %q is not on server %q", r.Stream, r.Server)
	}
	if err := stream.ValidNick(r.Chair); err != nil {
		return fmt.Errorf("chair %q %v", r.Chair, err)
	}
	if r.Cap < 0 {
		return errors.New("the cap is negative")
	}
	if d, err := time.ParseDuration(r.Window); err != nil || d <= 0 {
		return fmt.Errorf("window %q is not a duration above zero", r.Window)
	}
	if r.CodexBin != "" && !filepath.IsAbs(r.CodexBin) {
		return fmt.Errorf("codex_bin %q is not an absolute path", r.CodexBin)
	}
	if r.OpenCodeBin != "" && !filepath.IsAbs(r.OpenCodeBin) {
		return fmt.Errorf("opencode_bin %q is not an absolute path", r.OpenCodeBin)
	}
	for i, s := range r.Sessions {
		if err := s.check(r); err != nil {
			return fmt.Errorf("session %d (%q): %w", i+1, s.Nick, err)
		}
		if stream.NickEqual(s.Nick, r.Chair) {
			return fmt.Errorf("session nick %q is the chair's", s.Nick)
		}
		for _, prev := range r.Sessions[:i] {
			if stream.NickEqual(s.Nick, prev.Nick) {
				return fmt.Errorf("session nick %q is also session %q's", s.Nick, prev.Nick)
			}
		}
	}
	return nil
}

var sha256DigestRE = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func (s lineSession) check(r lineRecord) error {
	if err := stream.ValidNick(s.Nick); err != nil {
		return fmt.Errorf("nick %v", err)
	}
	switch s.Harness {
	case harnessClaude, harnessCodex, harnessOpenCode, harnessAntigravity:
	default:
		return fmt.Errorf("harness %q is none of claude, codex, opencode and antigravity", s.Harness)
	}
	if s.Model != "" {
		check := checkModel
		if s.Harness == harnessOpenCode {
			check = checkOpenCodeModel
		}
		if err := check("model", s.Model, s.Model); err != nil {
			return err
		}
	}
	if !filepath.IsAbs(s.Workdir) {
		return fmt.Errorf("working directory %q is not an absolute path", s.Workdir)
	}
	switch s.Harness {
	case harnessOpenCode:
		if s.Thread == "" {
			return errors.New("an OpenCode session has no session id")
		}
		if !state.ValidSessionID(s.Thread) {
			return fmt.Errorf("thread %q is not an OpenCode session's id", s.Thread)
		}
	case harnessCodex:
		if s.Thread == "" {
			return errors.New("a Codex session has no thread")
		}
		if !state.ValidThreadID(s.Thread) {
			return fmt.Errorf("thread %q is not a Codex session's UUID", s.Thread)
		}
	case harnessAntigravity:
		if s.Thread != "" {
			return fmt.Errorf("an Antigravity session holds no thread, and this one has %q", s.Thread)
		}
	default:
		if s.Thread != "" {
			return fmt.Errorf("a Claude session holds no thread, and this one has %q", s.Thread)
		}
	}
	if s.ReplyDir != "" {
		if s.Harness == harnessClaude || !filepath.IsAbs(s.ReplyDir) || !strings.HasPrefix(filepath.Base(s.ReplyDir), lineReplyPrefix(r.ID)) {
			return fmt.Errorf("reply_dir %q is not a reply directory of line %q", s.ReplyDir, r.ID)
		}
	}
	if !hasLaunchFile(s.Harness) {
		if len(s.Files) != 0 {
			what := "an OpenCode"
			if s.Harness == harnessAntigravity {
				what = "an Antigravity"
			}
			return fmt.Errorf("it lists %d launch files, and %s session has none", len(s.Files), what)
		}
		return nil
	}
	if len(s.Files) != 1 {
		return fmt.Errorf("it lists %d launch files, and a session of the line has exactly one", len(s.Files))
	}
	f := s.Files[0]
	if want, _ := launchFileOf(s.Harness, s.Workdir); filepath.Clean(f.Path) != want {
		return fmt.Errorf("launch file %q is not %q", f.Path, want)
	}
	if !sha256DigestRE.MatchString(f.SHA256) {
		return fmt.Errorf("digest %q is not sha256: and 64 hex digits", f.SHA256)
	}
	if f.ExcludeFile != "" && !filepath.IsAbs(f.ExcludeFile) {
		return fmt.Errorf("exclude_file %q is not an absolute path", f.ExcludeFile)
	}
	if (f.ExcludeSep || f.ExcludeMade) && f.ExcludeFile == "" {
		return errors.New("exclude_sep or exclude_made without an exclude_file")
	}
	if f.MadeDir && s.Harness != harnessCodex {
		return errors.New("only a Codex session's file is in a directory the line made")
	}
	return nil
}

// lineWindowFlag is the spelling of d the record and the launch files carry.
func lineWindowFlag(d time.Duration) string { return primer.FormatWindow(d) }
