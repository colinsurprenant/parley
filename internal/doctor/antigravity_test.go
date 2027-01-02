package doctor

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeAgy writes an agy that prints the help texts of the version last verified,
// each passed through change, and returns its path.
func fakeAgy(t *testing.T, version string, change func(name, text string) string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"agy-" + AntigravityVerified + ".help", "agy-" + AntigravityVerified + "-send-message.help"} {
		raw, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(change(name, string(raw))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	script := fmt.Sprintf("#!/bin/sh\ncase \"$*\" in\n--version) echo %q ;;\n--help) cat %q ;;\n\"agentapi send-message --help\") cat %q ;;\n*) exit 64 ;;\nesac\n",
		version, filepath.Join(dir, "agy-"+AntigravityVerified+".help"), filepath.Join(dir, "agy-"+AntigravityVerified+"-send-message.help"))
	bin := filepath.Join(dir, "agy")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestAntigravityChecks(t *testing.T) {
	same := func(_, text string) string { return text }
	without := func(cut string) func(string, string) string {
		return func(_, text string) string { return strings.ReplaceAll(text, cut, "gone") }
	}
	for name, tc := range map[string]struct {
		version string
		change  func(string, string) string
		surface string
		level   Level
		says    string
	}{
		"as verified":        {AntigravityVerified, same, "", OK, ""},
		"newer":              {"1.9.0", same, "agy version", OK, "newer than"},
		"older":              {"1.0.2", same, "agy version", Warn, "run agy update"},
		"no launch flag":     {AntigravityVerified, without("--prompt-interactive "), "agy flags", Fail, "--prompt-interactive"},
		"no send-message":    {AntigravityVerified, without("agentapi send-message"), "agy agentapi", Fail, "does not show send-message"},
		"other arguments":    {AntigravityVerified, without("<recipient_id> <content>"), "agy agentapi", Fail, "does not show send-message"},
		"an empty agentapi ": {AntigravityVerified, func(string, string) string { return "" }, "agy agentapi", Fail, "does not show"},
	} {
		t.Run(name, func(t *testing.T) {
			rs := Check(context.Background(), Options{Antigravity: true, AgyBin: fakeAgy(t, tc.version, tc.change)})
			if len(rs) != 4 {
				t.Fatalf("got %d results, want 4: %v", len(rs), rs)
			}
			for _, r := range rs {
				switch {
				case r.Surface == tc.surface:
					if r.Level != tc.level || !strings.Contains(r.Detail, tc.says) {
						t.Errorf("got %s, want %s saying %q", r, tc.level, tc.says)
					}
				case tc.surface == "" && r.Level != OK:
					t.Errorf("got %s, want every check ok", r)
				}
			}
		})
	}
	rs := Check(context.Background(), Options{Antigravity: true, AgyBin: filepath.Join(t.TempDir(), "agy")})
	if len(rs) != 1 || rs[0].Level != Fail || !strings.Contains(rs[0].Detail, AntigravityInstallURL) {
		t.Errorf("a missing agy gave %v, want one FAIL that links the install page", rs)
	}
}

// TestAntigravityReadsTheSkillsCodexReads: agy finds parley-line under ~/.agents,
// so a machine with only Claude Code's links cannot host the session.
func TestAntigravityReadsTheSkillsCodexReads(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	check := func() Result {
		t.Helper()
		rs := checkHarnessSkill(lineSkillName, Options{Antigravity: true}.skillReaders())
		if len(rs) != 1 {
			t.Fatalf("got %v, want one result", rs)
		}
		return rs[0]
	}
	link := func(root string) {
		t.Helper()
		dir := filepath.Join(home, root, "skills", lineSkillName)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: parley-line\n---\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link(".claude")
	if r := check(); r.Level != Fail {
		t.Errorf("with ~/.claude only: %s, want a FAIL", r)
	}
	link(".agents")
	if r := check(); r.Level != OK {
		t.Errorf("with ~/.agents: %s, want ok", r)
	}
}
