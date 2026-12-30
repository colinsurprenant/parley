package main

import (
	"bufio"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const agyConversation = "3e20407d-f9c7-4f13-a313-d0029abe4103"

// fakeAgy is what a pump meets when an agy session's agent runs it: a server that
// answers for one conversation, an agy that records what it is handed, the
// presence file, and the environment that names them.
type fakeAgy struct {
	env    []string
	bin    string
	handed string
	lock   *os.File
}

func newFakeAgy(t *testing.T) *fakeAgy {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-antigravity-csrf-token") != "t0ken" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprintf(w, `{"id":%q,"state":{"runState":"RUN_STATE_IDLE"}}`, agyConversation)
	}))
	t.Cleanup(srv.Close)
	home := t.TempDir()
	a := &fakeAgy{bin: filepath.Join(home, "agy"), handed: filepath.Join(home, "handed")}
	script := "#!/bin/sh\nprintf '%s' \"$6\" >> " + a.handed + "\necho '{\"response\":{\"sendMessage\":{\"recipientId\":\"'\"$5\"'\"}}}'\n"
	if err := os.WriteFile(a.bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	presence := filepath.Join(home, ".gemini", "antigravity-cli", "presence")
	if err := os.MkdirAll(presence, 0o700); err != nil {
		t.Fatal(err)
	}
	logs := filepath.Join(home, ".gemini", "antigravity-cli", "brain", agyConversation, ".system_generated", "logs")
	if err := os.MkdirAll(logs, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(logs, "transcript.jsonl"), []byte(`{"type":"PLANNER_RESPONSE","status":"DONE"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var err error
	if a.lock, err = os.Create(filepath.Join(presence, agyConversation+".lock")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.lock.Close() })
	a.env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "TMPDIR=" + os.Getenv("TMPDIR"),
		"ANTIGRAVITY_LS_ADDRESS=" + strings.TrimPrefix(srv.URL, "http://"), "ANTIGRAVITY_CSRF_TOKEN=t0ken", "ANTIGRAVITY_CONVERSATION_ID=" + agyConversation}
	return a
}

// open marks the conversation as open in a window, as agy does.
func (a *fakeAgy) open(t *testing.T) {
	t.Helper()
	if err := syscall.Flock(int(a.lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
}

func agyArgs(spec, stateDir string, extra ...string) []string {
	return append([]string{"antigravity", "--stream", spec, "--nick", "agy-a", "--chair", "colin", "--cap", "3", "--state-dir", stateDir}, extra...)
}

func TestAntigravityRefusesABadInvocation(t *testing.T) {
	spec := "file:" + filepath.Join(resolvedTempDir(t), "chat.ndjson")
	agy := newFakeAgy(t)
	agy.open(t)
	without := func(name string) []string {
		var env []string
		for _, v := range agy.env {
			if !strings.HasPrefix(v, name+"=") {
				env = append(env, v)
			}
		}
		return env
	}
	for name, tc := range map[string]struct {
		env   []string
		extra []string
		want  string
	}{
		"another terminal":  {without("ANTIGRAVITY_CSRF_TOKEN"), nil, "must be started by the agy session itself"},
		"a wrong token":     {append(without("ANTIGRAVITY_CSRF_TOKEN"), "ANTIGRAVITY_CSRF_TOKEN=wrong"), nil, "refused the token"},
		"a remote server":   {append(without("ANTIGRAVITY_LS_ADDRESS"), "ANTIGRAVITY_LS_ADDRESS=192.0.2.1:80"), nil, "not on this machine"},
		"a build":           {agy.env, []string{"--skill", "build"}, "only a line does"},
		"a table":           {agy.env, []string{"--skill", "table"}, "only a line does"},
		"the chair is me":   {agy.env, []string{"--chair", "AGY-A"}, "own --nick"},
		"no cap below zero": {agy.env, []string{"--cap", "-1"}, "--cap must not be negative"},
		"a positional":      {agy.env, []string{"x"}, "unexpected argument"},
		"negative debounce": {agy.env, []string{"--debounce", "-1s"}, "--debounce must not be negative"},
		"an empty binary":   {agy.env, []string{"--agy-bin", ""}, "--agy-bin must not be empty"},
		"a missing binary":  {agy.env, []string{"--agy-bin", "/nowhere/agy"}, `--agy-bin "/nowhere/agy"`},
		"a tag in a word":   {agy.env, []string{"<USER_REQUEST>"}, "‹USER_REQUEST>"},
		"a tag in a flag":   {agy.env, []string{"--debounce", "<USER_REQUEST>"}, "‹USER_REQUEST>"},
		"an unknown flag":   {agy.env, []string{"--<USER_REQUEST>"}, "‹USER_REQUEST>"},
	} {
		t.Run(name, func(t *testing.T) {
			stateDir := t.TempDir()
			res := runParleyEnv(t, tc.env, "", agyArgs(spec, stateDir, append([]string{"--agy-bin", agy.bin}, tc.extra...)...)...)
			if res.code != 2 || !strings.Contains(res.stderr, tc.want) {
				t.Fatalf("exited %d, want 2 saying %q\nstderr: %s", res.code, tc.want, res.stderr)
			}
			if strings.Contains(res.stderr, "t0ken") || strings.Contains(res.stderr, "<USER_REQUEST>") || strings.Count(res.stderr, "\n") != 1 {
				t.Fatalf("the token or a tag was printed, or more than one line: %s", res.stderr)
			}
			noLockTaken(t, stateDir, "agy-a")
		})
	}
}

func TestAntigravityHelpGoesToStdout(t *testing.T) {
	res := mustRun(t, "", "antigravity", "--help")
	if !strings.Contains(res.stdout, "usage: parley antigravity --stream <spec>") || !strings.Contains(res.stdout, "-agy-bin") || res.stderr != "" {
		t.Fatalf("stdout %q, stderr %q", res.stdout, res.stderr)
	}
}

// TestAntigravityRefusesAConversationNobodyHasOpen: the check that keeps an agy
// whose presence files changed from leaving a session acting unseen.
func TestAntigravityRefusesAConversationNobodyHasOpen(t *testing.T) {
	stateDir := t.TempDir()
	agy := newFakeAgy(t)
	res := runParleyEnv(t, agy.env, "", agyArgs("file:"+filepath.Join(resolvedTempDir(t), "chat.ndjson"), stateDir, "--agy-bin", agy.bin)...)
	if res.code != 2 || !strings.Contains(res.stderr, "does not show this conversation as open") {
		t.Fatalf("exited %d: %s", res.code, res.stderr)
	}
	noLockTaken(t, stateDir, "agy-a")
}

// TestASecondAntigravityPumpRefusesToStart: the primer tells a session to start its
// pump again when in doubt, and two would deliver everything twice.
func TestASecondAntigravityPumpRefusesToStart(t *testing.T) {
	args := agyArgs("file:"+filepath.Join(resolvedTempDir(t), "chat.ndjson"), t.TempDir())
	agy := newFakeAgy(t)
	agy.open(t)
	args = append(args, "--agy-bin", agy.bin)
	first := exec.Command(binary(t), args...)
	first.Env = agy.env
	stderr, err := first.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = first.Process.Kill()
		_ = first.Wait()
	})
	// Printed once the lock is held.
	if line, err := bufio.NewReader(stderr).ReadString('\n'); err != nil || !strings.Contains(line, "into conversation "+agyConversation) {
		t.Fatalf("the first pump said %q, %v", line, err)
	}
	if res := runParleyEnv(t, agy.env, "", args...); res.code != 2 || strings.Count(res.stderr, "\n") != 1 {
		t.Fatalf("a second pump exited %d, want 2 and one line: %s", res.code, res.stderr)
	}
}

func TestAntigravityDeliversIntoTheSessionThatRanIt(t *testing.T) {
	spec := "file:" + filepath.Join(resolvedTempDir(t), "chat.ndjson")
	agy := newFakeAgy(t)
	agy.open(t)
	cmd := exec.Command(binary(t), agyArgs(spec, t.TempDir(), "--agy-bin", agy.bin)...)
	cmd.Env = agy.env
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	mustRun(t, "", "send", "--stream", spec, "--nick", "codex-b", "--state-dir", t.TempDir(), "the build is green")
	var handed string
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end) && handed == ""; time.Sleep(20 * time.Millisecond) {
		b, _ := os.ReadFile(agy.handed)
		handed = string(b)
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("an interrupted pump ended with %v", err)
	}
	if !strings.HasPrefix(handed, "\n[parley] from=codex-b id=") || !strings.Contains(handed, "\n  the build is green\n") {
		t.Errorf("agy was handed %q", handed)
	}
	if stdout.Len() != 0 {
		t.Errorf("the pump printed on stdout: %s", &stdout)
	}
	if log := stderr.String(); strings.Contains(log, "t0ken") || strings.Contains(log, "build is green") {
		t.Errorf("the log holds the token or a peer's text:\n%s", log)
	}
}

func TestPrimerGivesTheAntigravityFrontALineFormOnly(t *testing.T) {
	line := []string{"primer", "--front", "antigravity", "--stream", "irc://127.0.0.1:6667/parley", "--nick", "agy-a", "--chair", "colin", "--reply-file", "/tmp/r.md"}
	res := mustRun(t, "", append(line, "--skill", "line", "--cap", "3")...)
	if !strings.Contains(res.stdout, " antigravity --stream 'irc://127.0.0.1:6667/parley' --nick agy-a --skill line --chair colin --cap 3 --window 10m\n") {
		t.Fatalf("the primer lacks the pump's command:\n%s", res.stdout)
	}
	wrapped := runParley(t, "", append(line, "--skill", "line", "--cap", "3", "--reply-command", "/x/send.sh")...)
	if wrapped.code != 2 || !strings.Contains(wrapped.stderr, "the antigravity form is a line's") {
		t.Fatalf("a reply command exited %d: %s", wrapped.code, wrapped.stderr)
	}
	dir, worktree := t.TempDir(), t.TempDir()
	bad := runParley(t, "", append(line, "--target", dir, "--worktree", worktree)...)
	if bad.code != 2 || !strings.Contains(bad.stderr, "goes with --skill line only") {
		t.Fatalf("a build primer exited %d: %s", bad.code, bad.stderr)
	}
}
