package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

var stampedLine = regexp.MustCompile(`^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2} - parley`)

// wantStamped fails for each line of a pump's stderr that does not begin with the
// date and time.
func wantStamped(t *testing.T, what, stderr string) {
	t.Helper()
	for _, line := range strings.Split(strings.TrimSuffix(stderr, "\n"), "\n") {
		if !stampedLine.MatchString(line) {
			t.Errorf("%s printed a line with no date and time: %q", what, line)
		}
	}
}

// errWriter refuses every write.
type errWriter struct{}

func (errWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

func TestStampedLogWritesEachEntryAsOnePlainLineWithTheTime(t *testing.T) {
	zone := time.FixedZone("here", -5*60*60)
	at := time.Date(2026, 11, 17, 18, 28, 4, 999, time.UTC)
	var out bytes.Buffer
	log := stampedLog{w: &out, now: func() time.Time { return at.In(zone) }}

	n, err := fmt.Fprintf(log, "parley codex: delivering %d message(s)\n", 1)
	if want := len("parley codex: delivering 1 message(s)\n"); err != nil || n != want {
		t.Fatalf("the write returned %d, %v, want the %d bytes it was given and no error", n, err, want)
	}
	at = at.Add(61 * time.Second)
	fmt.Fprintln(log, "parley codex: skipping message id=\x1b]52;c;eA==\a\n2026-11-17 13:29:05 - parley codex: forged\x1b[2J, 9 bytes")
	fmt.Fprintln(log, "parley codex: shutting down")

	want := "2026-11-17 13:28:04 - parley codex: delivering 1 message(s)\n" +
		"2026-11-17 13:29:05 - parley codex: skipping message id=]52;c;eA== 2026-11-17 13:29:05 - parley codex: forged[2J, 9 bytes\n" +
		"2026-11-17 13:29:05 - parley codex: shutting down\n"
	if got := out.String(); got != want {
		t.Fatalf("the log reads\n%s\nwant\n%s", got, want)
	}
	if n, err := (stampedLog{w: errWriter{}, now: time.Now}).Write([]byte("x\n")); err == nil || n != 0 {
		t.Fatalf("a write the terminal refused returned %d, %v, want 0 and the error", n, err)
	}
}

// TestCodexPumpStampsAWarningAndItsEnd: the line that says codex named no thread for
// the Desktop wake and the one that says the pump stopped carry the time as well. The
// stand-in codex confirms its first call without a thread id, so nothing is ever
// opened, and fails the second.
func TestCodexPumpStampsAWarningAndItsEnd(t *testing.T) {
	spec := "file:" + filepath.Join(t.TempDir(), "chat.ndjson")
	stateDir, dir := t.TempDir(), t.TempDir()
	called := filepath.Join(dir, "called")
	bin := filepath.Join(dir, "codex")
	script := "#!/bin/sh\nif [ -e '" + called + "' ]; then echo 'no such thread' >&2; exit 1; fi\n: > '" + called + "'\necho 'Queued.'\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	args := []string{"codex", "--stream", spec, "--nick", "codex-a", "--state-dir", stateDir,
		"--thread", "0199c0de-c0de-7c0d-8c0d-ec0dec0dec0d", "--codex-bin", bin, "--debounce", "50ms"}
	if runtime.GOOS == "darwin" {
		args = append(args, "--wake-desktop")
	}
	cmd := exec.Command(binary(t), args...)
	stderr := &syncBuffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })

	mustRun(t, "", "send", "--stream", spec, "--nick", "peer", "--", "the first")
	if runtime.GOOS == "darwin" {
		waitForStderr(t, stderr, "did not report a thread ID for Desktop wake")
	}
	eventually(t, "the first delivery is committed", func() bool { _, err := os.Stat(called); return err == nil })
	mustRun(t, "", "send", "--stream", spec, "--nick", "peer", "--", "the second")
	select {
	case err := <-joinCmd(cmd):
		if err == nil {
			t.Fatalf("the pump ended cleanly on a codex that failed\nstderr: %s", stderr.String())
		}
	case <-time.After(childDeadline):
		t.Fatalf("the pump outlived a codex that failed\nstderr: %s", stderr.String())
	}

	// The last thing printed is the error main reports for any verb, which has no
	// time of its own: the line before it says when.
	log, last, ok := strings.Cut(stderr.String(), "\nparley: codex: ")
	if !ok || !strings.Contains(last, "no such thread") {
		t.Fatalf("the error that ended the pump is not its last line:\n%s", stderr.String())
	}
	if !strings.HasSuffix(log, " - parley codex: stopped by the error below") {
		t.Errorf("no line says when the pump stopped:\n%s", log)
	}
	wantStamped(t, "parley codex", log)
}
