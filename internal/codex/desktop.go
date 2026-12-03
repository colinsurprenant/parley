package codex

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"time"
)

const (
	queueUUID          = `[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`
	desktopWakeTimeout = 5 * time.Second
)

// Read the resolved ID from Codex, since --thread can also be a session name.
var queueConfirmation = regexp.MustCompile(`(?m)^Queued message ` + queueUUID + ` for thread (` + queueUUID + `)\.$`)

// DesktopRunner queues into Codex and asks the macOS Desktop app to wake the
// session. A wake problem is logged after the successful queue write, so the
// pump commits that delivery as usual.
func DesktopRunner(bin string, log io.Writer) Runner {
	return desktopRunner(bin, log, wakeDesktop)
}

func desktopRunner(bin string, log io.Writer, wake func(context.Context, string) error) Runner {
	return execRunner(bin, func(ctx context.Context, output string) {
		match := queueConfirmation.FindStringSubmatch(output)
		if match == nil {
			fmt.Fprintln(log, "parley codex: queued message, but Codex did not report a thread ID for Desktop wake")
			return
		}
		if err := wake(ctx, match[1]); err != nil {
			fmt.Fprintf(log, "parley codex: queued message, but could not wake Desktop thread %s: %v\n", match[1], err)
		}
	})
}

func wakeDesktop(ctx context.Context, threadID string) error {
	ctx, cancel := context.WithTimeout(ctx, desktopWakeTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "/usr/bin/open", "-g", "-b", "com.openai.codex", "codex://threads/wake/"+threadID)
	stderr := &capped{limit: maxOutput}
	cmd.Stderr = stderr
	cmd.WaitDelay = waitDelay
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if detail := stderr.String(); detail != "" {
			return fmt.Errorf("open: %w: %s", err, detail)
		}
		return fmt.Errorf("open: %w", err)
	}
	return nil
}
