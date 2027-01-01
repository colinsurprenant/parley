package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTextParleyDidNotWriteIsQuotedInAFailure: what git's stderr says, which a
// hook or an alias can write, and what a link leads to are not parley's text, so
// a control character in either reaches the human's terminal quoted.
func TestTextParleyDidNotWriteIsQuotedInAFailure(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	odd := filepath.Join(root, "odd\x1b[31mred")
	if err := os.Mkdir(odd, 0o755); err != nil {
		t.Skipf("this filesystem refuses a control character in a name: %v", err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(odd, link); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(root, "dangling")
	if err := os.Symlink(filepath.Join(odd, "gone"), dangling); err != nil {
		t.Fatal(err)
	}
	// Behind a directory nobody can search, the resolve fails with an error that
	// names the path and is not "does not exist", which workdirMoved reads as
	// nothing left to remove. Root can search it all the same.
	closed := mkdir(t, odd, "closed")
	toClosed := filepath.Join(root, "to-closed")
	if err := os.Symlink(filepath.Join(closed, "x"), toClosed); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(closed, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(closed, 0o755) })
	unresolved := workdirMoved(toClosed)
	if os.Geteuid() == 0 {
		unresolved = `odd\x1b[31mred/`
	}

	message := func(err error) string {
		if err == nil {
			return ""
		}
		return err.Error()
	}
	_, _, gitErr := runGit(context.Background(), root, gitEnv(),
		[]string{"-c", `alias.x=!printf 'error: \033[31mred\n' >&2; exit 1`, "x"}, []string{"x"})
	for _, tc := range []struct{ name, got, want string }{
		{"git's failure line", message(gitErr), `"error: \x1b[31mred"`},
		{"a working directory that became a link", workdirMoved(link), `odd\x1b[31mred"`},
		{"a working directory that cannot be resolved", unresolved, `odd\x1b[31mred/`},
		{"a write a link sends to an odd directory", message(checkParentIn(mkdir(t, root, "wt"), "the worktree", filepath.Join(link, "x"))), `odd\x1b[31mred"`},
		{"a write whose directory cannot be resolved", message(checkParentIn(root, "the worktree", filepath.Join(dangling, "x"))), `odd\x1b[31mred/`},
	} {
		if tc.got == "" {
			t.Errorf("%s: no failure", tc.name)
		}
		if hasControl(tc.got) {
			t.Errorf("%s: a control character reaches the terminal: %q", tc.name, tc.got)
		}
		if !strings.Contains(tc.got, tc.want) {
			t.Errorf("%s: got %s, want it to hold %s", tc.name, tc.got, tc.want)
		}
	}
	if got := gitFailureLine("error: plain\n"); got != "error: plain" {
		t.Errorf("a plain line came back as %q", got)
	}
}

func mkdir(t *testing.T, elem ...string) string {
	t.Helper()
	dir := filepath.Join(elem...)
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}
