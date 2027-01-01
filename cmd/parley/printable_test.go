package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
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
	// A byte that is not valid UTF-8 is no control character to a rune-wise check,
	// and 0x9b opens an escape sequence on a terminal that takes 8-bit controls.
	_, _, gitErr8 := runGit(context.Background(), root, gitEnv(),
		[]string{"-c", `alias.x=!printf 'error: \2332J\n' >&2; exit 1`, "x"}, []string{"x"})
	_, adminErr := worktreeAdminDir(filepath.Join(root, "bad\x9b2J"), filepath.Join(root, "wt"))
	for _, tc := range []struct{ name, got, want string }{
		{"git's failure line", message(gitErr), `"error: \x1b[31mred"`},
		{"git's failure line, with an 8-bit control", message(gitErr8), `"error: \x9b2J"`},
		{"a common git directory, with an 8-bit control", message(adminErr), `bad\x9b2J`},
		{"a working directory that became a link", workdirMoved(link), `odd\x1b[31mred"`},
		{"a working directory that cannot be resolved", unresolved, `odd\x1b[31mred/`},
		{"a write a link sends to an odd directory", message(checkParentIn(mkdir(t, root, "wt"), "the worktree", filepath.Join(link, "x"))), `odd\x1b[31mred"`},
		{"a write whose directory cannot be resolved", message(checkParentIn(root, "the worktree", filepath.Join(dangling, "x"))), `odd\x1b[31mred/`},
	} {
		if tc.got == "" {
			t.Errorf("%s: no failure", tc.name)
		}
		if !plainText(tc.got) {
			t.Errorf("%s: a control character reaches the terminal: %q", tc.name, tc.got)
		}
		if !strings.Contains(tc.got, tc.want) {
			t.Errorf("%s: got %s, want it to hold %s", tc.name, tc.got, tc.want)
		}
	}
	_, _, plainErr := runGit(context.Background(), root, gitEnv(), []string{"-c", "alias.x=!echo 'error: plain' >&2; exit 1", "x"}, []string{"x"})
	if got := message(plainErr); !strings.HasSuffix(got, ": error: plain") {
		t.Errorf("a line with no control character came back as %q, want it as git said it", got)
	}
}

// TestAPathGitNamesIsQuotedInARefusal: the paths git prints, a repository's top, its
// exclude file and its worktrees, are as the filesystem spells them, whatever the
// clean spelling the human gave, so each is quoted too.
func TestAPathGitNamesIsQuotedInARefusal(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(root, "odd\x1b[31mred")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Skipf("this filesystem refuses a control character in a name: %v", err)
	}
	mkdir(t, repo, "sub")
	link := filepath.Join(root, "link")
	if err := os.Symlink(filepath.Join(repo, "sub"), link); err != nil {
		t.Fatal(err)
	}
	wt, oddWT := filepath.Join(root, "wt"), filepath.Join(root, "wt\x1b[31mred")
	for _, args := range [][]string{
		{"init", "-q"},
		{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "x"},
		{"worktree", "add", "-q", "--detach", wt},
		{"worktree", "add", "-q", "--detach", oddWT},
	} {
		if out, err := gitOut(t, repo, args...); err != nil {
			t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
		}
	}
	ctx := context.Background()
	got := map[string]string{}
	got["the root of a target inside a checkout"] = checkTargetTracks(ctx, link, tableWorktreeMarker, "table new", "the worktree").Error()
	_, got["the top of a working directory's repository"] = excludeFileOf(ctx, link)
	_, got["the exclude file of a linked worktree's repository"] = excludeFileOf(ctx, wt)
	exclude := filepath.Join(repo, ".git", "info", "exclude")
	if os.Geteuid() != 0 { // root can look in a directory nobody else can
		if err := os.Chmod(oddWT, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(oddWT, 0o755) })
		_, got["a worktree that cannot be looked at"] = excludeLineStillNeeded(ctx, wt, exclude, "/.mcp.json")
	}
	if err := os.WriteFile(filepath.Join(repo, ".mcp.json"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	_, got["a launch file in another worktree"] = excludeLineStillNeeded(ctx, wt, exclude, "/.mcp.json")
	t.Chdir(link)
	_, err = defaultWorkdir(ctx)
	got["the top of the current directory's repository"] = err.Error()
	t.Chdir(filepath.Join(repo, "sub"))
	_, err = defaultWorkdir(ctx)
	got["the current directory"] = err.Error()
	if os.Geteuid() != 0 {
		// git cannot be started in a directory that cannot be reached, and the
		// error is then Go's, which names it.
		if err := os.Chmod(repo, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(repo, 0o755) })
		_, err = defaultWorkdir(ctx)
		got["a current directory that cannot be reached"] = err.Error()
	}
	for name, text := range got {
		if !plainText(text) {
			t.Errorf("%s: a control character reaches the terminal: %q", name, text)
		}
		if !strings.Contains(text, `\x1b[31mred`) {
			t.Errorf("%s: got %s, want it to name the path, quoted", name, text)
		}
	}
}

// TestAnExcludePathJSONWouldRewriteIsNotRecorded: the exclude file's path goes into
// line.json, where encoding/json would replace a byte that is not valid UTF-8, and
// line drop would then look for the line in another file.
func TestAnExcludePathJSONWouldRewriteIsNotRecorded(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "bad\xffname")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Skipf("this filesystem refuses a name that is not valid UTF-8: %v", err)
	}
	wt := filepath.Join(root, "wt")
	for _, args := range [][]string{
		{"init", "-q"},
		{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "x"},
		{"worktree", "add", "-q", "--detach", wt},
	} {
		if out, err := gitOut(t, repo, args...); err != nil {
			t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
		}
	}
	path, note := excludeFileOf(context.Background(), wt)
	if path != "" || !strings.Contains(note, `bad\xffname`) || !strings.Contains(note, "not valid UTF-8") {
		t.Errorf("excludeFileOf = %q, %q; want no path and a note that says why", path, note)
	}
}

// plainText reports whether every byte of s is part of a printable rune: the check
// is on the bytes a terminal gets, not only on the runes they decode to.
func plainText(s string) bool { return utf8.ValidString(s) && !hasControl(s) }

func mkdir(t *testing.T, elem ...string) string {
	t.Helper()
	dir := filepath.Join(elem...)
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}
