package codex

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const confirmation = "Queued message 00000000-0000-4000-8000-000000000001 for thread " + thread + "."

func TestDesktopRunner(t *testing.T) {
	tests := []struct {
		name     string
		output   string
		exit     string
		wantWake string
		wantLog  string
	}{
		{name: "resolved thread", output: "Other output\n" + confirmation, exit: "0", wantWake: thread},
		{name: "failed queue write", output: confirmation, exit: "1"},
		{name: "missing thread ID", output: "Done.", exit: "0", wantLog: "did not report a thread ID"},
		{name: "invalid thread ID", output: strings.Replace(confirmation, thread, "../other", 1), exit: "0", wantLog: "did not report a thread ID"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var log bytes.Buffer
			var woken string
			run := desktopRunner("/bin/sh", &log, func(_ context.Context, id string) error {
				if woken != "" {
					t.Fatal("woke Desktop more than once")
				}
				woken = id
				return nil
			})
			err := run(context.Background(), []string{"-c", `printf '%s\n' "$1"; exit "$2"`, "codex", test.output, test.exit})
			if (err != nil) != (test.exit != "0") {
				t.Fatalf("queue returned %v, exit status was %s", err, test.exit)
			}
			if woken != test.wantWake {
				t.Errorf("woke %q, want %q", woken, test.wantWake)
			}
			if got := log.String(); (test.wantLog == "" && got != "") || !strings.Contains(got, test.wantLog) {
				t.Errorf("log = %q, want %q", got, test.wantLog)
			}
		})
	}
}

func TestDesktopWakeFailureCommitsDelivery(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "codex")
	script := "#!/bin/sh\nprintf '%s\\n' '" + confirmation + "'\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake codex: %v", err)
	}
	var log syncBuffer
	run := desktopRunner(bin, &log, func(context.Context, string) error {
		return errors.New("app unavailable")
	})
	h := newHarness(t, time.Millisecond, time.Hour, run)
	h.peerSend(peerNick, "deliver me once")
	cancel := h.start()
	h.nextCall()
	h.savedCursor()
	cancel()
	if err := h.join(); err != nil {
		t.Fatalf("pump stopped with error: %v", err)
	}
	for _, want := range []string{"queued message", "could not wake Desktop", "app unavailable"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("log = %q, want %q", log.String(), want)
		}
	}
}
