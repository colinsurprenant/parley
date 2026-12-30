package doctor

import (
	"context"
	"fmt"
	"strings"
)

// AntigravityVerified is the agy the Antigravity front was last verified against.
// agy updates itself, so a machine is soon past it.
const AntigravityVerified = "1.6.5"

// AntigravityVerifiedNote says so, in the words every surface that says it uses.
const AntigravityVerifiedNote = "last verified against Antigravity CLI " + AntigravityVerified + " on a live model"

// AntigravityInstallURL is the Antigravity CLI's documentation.
const AntigravityInstallURL = "https://antigravity.google/docs/cli"

const antigravityRemedy = "Parley was " + AntigravityVerifiedNote + "; run agy update."

// antigravityLaunch is the flags parley tells a human to launch and resume a
// session with.
var antigravityLaunch = surface{label: "agy flags", flags: []string{"--conversation", "--model", "--prompt-interactive"}}

// checkAntigravity is the static Antigravity check: the binary, its version, the
// flags a session is launched with, and the command its pump hands a delivery over
// with. The rest of what the pump depends on, agy's local server and the files
// that show an open conversation and an ended turn, exists only for a running
// session, and the pump checks it as it starts.
func checkAntigravity(ctx context.Context, bin string) []Result {
	path, err := Resolve(bin)
	if err != nil {
		return []Result{{Fail, "agy", fmt.Sprintf("%v: install the Antigravity CLI (%s), or name it with --agy-bin", err, AntigravityInstallURL)}}
	}
	return []Result{
		{OK, "agy", "found " + path},
		checkVersion(ctx, "agy", path, AntigravityVerified, antigravityRemedy),
		checkSurface(ctx, "agy", path, antigravityLaunch),
		checkAgentAPI(ctx, path),
	}
}

// checkAgentAPI reads the help of agy agentapi send-message, a usage line and not a
// list of options, for the arguments the pump gives it.
func checkAgentAPI(ctx context.Context, bin string) Result {
	const name, invoked = "agy agentapi", "agy agentapi send-message --help"
	stdout, stderr, err := probe(ctx, bin, "agentapi", "send-message", "--help")
	if err != nil {
		return Result{Fail, name, fmt.Sprintf("%s: %s", invoked, describe(err, stdout, stderr))}
	}
	for _, line := range strings.Split(stdout+"\n"+stderr, "\n") {
		if strings.Contains(line, "agentapi send-message ") && strings.Contains(line, "[--title=") && strings.HasSuffix(strings.TrimSpace(line), "<recipient_id> <content>") {
			return Result{OK, name, "send-message --title <recipient_id> <content>"}
		}
	}
	return Result{Fail, name, invoked + " does not show send-message taking --title, a recipient and a content, as the pump calls it"}
}
