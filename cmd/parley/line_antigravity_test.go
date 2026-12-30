package main

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// newAgyLineBench is a line bench with an agy on its PATH that answers doctor's
// questions and writes every other call down in agy-calls.
func newAgyLineBench(t *testing.T) (*lineBench, string) {
	t.Helper()
	b := newLineBench(t)
	testdata, err := filepath.Abs(filepath.Join("..", "..", "internal", "doctor", "testdata"))
	if err != nil {
		t.Fatal(err)
	}
	calls := filepath.Join(b.root, "agy-calls")
	script := "#!/bin/sh\ncase \"$*\" in\n--version) echo 1.6.5 ;;\n--help) cat '" + testdata + "/agy-1.6.5.help' ;;\n" +
		"\"agentapi send-message --help\") cat '" + testdata + "/agy-1.6.5-send-message.help' ;;\n" +
		"*) for a in \"$@\"; do printf '%s\\0' \"$a\"; done >> '" + calls + "' ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(filepath.Dir(b.db.opencode), "agy"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return b, calls
}

// printedCommands returns the command lines of a runbook, those indented by four.
func printedCommands(out string) []string {
	var cmds []string
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "    ") && !strings.HasPrefix(line, "     ") {
			cmds = append(cmds, strings.TrimSpace(line))
		}
	}
	return cmds
}

// wantTextInOrder is wantInOrder for parts of lines.
func wantTextInOrder(t *testing.T, out string, parts []string) {
	t.Helper()
	rest := out
	for _, part := range parts {
		_, after, ok := strings.Cut(rest, part)
		if !ok {
			t.Fatalf("the output lacks %q, or has it out of order:\n%s", part, out)
		}
		rest = after
	}
}

// TestLineAntigravitySession takes one session through add, set and drop. No
// session is started and nothing is written in its working directory (the bench's agy
// writes down every call but doctor's); the launch line is run as printed, by a
// shell, to see what the session would get.
func TestLineAntigravitySession(t *testing.T) {
	b, calls := newAgyLineBench(t)
	lineUp(t, b, "demo")
	co := b.gitWorkdir(t, "it's a dir")
	before := treeListing(t, co)

	res := mustLine(t, b, b.ladd("demo", "ops", "antigravity", co, "--model", "gemini-4-neon-high")...)
	if _, err := os.Lstat(calls); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("line add ran agy for more than doctor's checks (%v)", err)
	}
	if got := treeListing(t, co); got != before {
		t.Errorf("line add touched the working directory:\n%s", got)
	}
	s := sessionByNick(t, b.record(t, "demo"), "ops")
	if s.Harness != "antigravity" || s.Thread != "" || len(s.Files) != 0 || s.ReplyDir == "" || s.Model != "gemini-4-neon-high" {
		t.Errorf("recorded as %+v", s)
	}
	wantTextInOrder(t, res.stdout, []string{"Session ops (antigravity) is added to line demo", "Wrote nothing in the working directory.",
		"--prompt-interactive", "Approve two commands", "/tasks", "type /parley-line", "agy --conversation <id>", "last verified against Antigravity CLI"})

	cmds := printedCommands(res.stdout)
	if len(cmds) != 4 {
		t.Fatalf("got %d commands, want the cd, the launch, the pump and the primer:\n%s", len(cmds), res.stdout)
	}
	sh := exec.Command("/bin/sh", "-c", cmds[0]+" && "+cmds[1])
	sh.Env = b.env()
	if out, err := sh.CombinedOutput(); err != nil {
		t.Fatalf("the launch line failed: %v\n%s", err, out)
	}
	raw, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00")
	if len(args) != 4 || args[0] != "--model" || args[1] != "gemini-4-neon-high" || args[2] != "--prompt-interactive" {
		t.Fatalf("agy was launched with %q", args)
	}
	primer := args[3]
	pump := cmds[2]
	for _, want := range []string{"\n" + pump + "\n", filepath.Join(s.ReplyDir, "ops.reply"), "--cap 8 --window 10m", "/parley-line"} {
		if !strings.Contains(primer, want) {
			t.Errorf("the primer lacks %q:\n%s", want, primer)
		}
	}

	set := mustLine(t, b, "line", "set", "demo", "--cap", "3", "--state-dir", b.base)
	wantTextInOrder(t, set.stdout, []string{"ops (Antigravity): ask the session to stop its pump", strings.Replace(pump, "--cap 8", "--cap 3", 1)})

	drop := mustLine(t, b, b.ldrop("demo", "ops")...)
	if _, err := os.Lstat(s.ReplyDir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the reply directory is still there (%v)", err)
	}
	if rec := b.record(t, "demo"); len(rec.Sessions) != 0 {
		t.Errorf("sessions left: %+v", rec.Sessions)
	}
	wantTextInOrder(t, drop.stdout, []string{"Session ops is dropped from line demo. Removed:", "reply directory " + s.ReplyDir})
	if got := treeListing(t, co); got != before {
		t.Errorf("the working directory changed:\n%s", got)
	}
}

func TestLineEndTakesDownAnAntigravitySession(t *testing.T) {
	b, _ := newAgyLineBench(t)
	lineUp(t, b, "demo")
	mustLine(t, b, b.ladd("demo", "ops", "antigravity", b.gitWorkdir(t, "co"))...)
	s := sessionByNick(t, b.record(t, "demo"), "ops")
	mustLine(t, b, b.lend("demo")...)
	for _, gone := range []string{s.ReplyDir, filepath.Join(b.base, "lines", "demo")} {
		if _, err := os.Lstat(gone); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s is still there (%v)", gone, err)
		}
	}
}

func TestLineSessionCheckForAntigravity(t *testing.T) {
	rec := lineRecord{ID: "demo"}
	good := lineSession{Nick: "ops", Harness: harnessAntigravity, Workdir: "/w", ReplyDir: "/tmp/" + lineReplyPrefix("demo") + "1", Files: []lineFile{}}
	if err := good.check(rec); err != nil {
		t.Fatalf("a session as line add records it is refused: %v", err)
	}
	thread, file, dir := good, good, good
	thread.Thread = "3e20407d-f9c7-4f13-a313-d0029abe4103"
	file.Files = []lineFile{{Path: "/w/.mcp.json"}}
	dir.ReplyDir = "/etc"
	for name, tc := range map[string]struct {
		s    lineSession
		want string
	}{
		"a thread": {thread, "an Antigravity session holds no thread"}, "a launch file": {file, "an Antigravity session has none"}, "another directory": {dir, "is not a reply directory"},
	} {
		if err := tc.s.check(rec); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", name, err, tc.want)
		}
	}
}

func TestTableAndBuildRefuseAntigravity(t *testing.T) {
	b, _ := newAgyLineBench(t)
	for name, args := range map[string][]string{
		"seat": b.newArgs("t1", []string{"o=antigravity"}), "peer": b.buildArgs("b1", []string{"o=antigravity", "c=claude"}),
	} {
		if res := b.run(t, args...); res.code != 2 || !strings.Contains(res.stderr, "Antigravity "+name+"s are not supported yet: a line takes") {
			t.Errorf("%s: exit %d, %s", name, res.code, res.stderr)
		}
	}
}
