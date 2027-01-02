package main

import (
	"bufio"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/colinsurprenant/parley/internal/stream"
)

// eventually waits for what a child process does in its own time.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(childDeadline); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("not within %s: %s", childDeadline, what)
}

// TestEveryFrontOutlivesAServerRestart (issue #6) runs the four fronts as a person
// does, on one channel of one `parley server`, and stops and starts that server.
// Nothing else is started again. Each front must still be the process it was, say
// on stderr that it lost the server and that it is back, and hand its session the
// next post, under the line that says history was missed.
func TestEveryFrontOutlivesAServerRestart(t *testing.T) {
	ergo, records := pidWrapper(t, realErgo(t))
	addr, root := freeAddr(t), shortRoot(t)
	serve := []string{"--listen", addr, "--datastore", filepath.Join(root, "ds"), "--ergo-bin", ergo}
	server, serverErr, done := startServer(t, records, serve...)
	waitListening(t, addr, serverErr)
	spec, stateDir := "irc://"+addr+"/front", filepath.Join(root, "s")

	type front struct {
		cmd    *exec.Cmd
		stderr *syncBuffer
		// got is everything the front's session has been handed so far.
		got func() string
	}
	fronts := map[string]front{}
	start := func(verb string, env []string, got func() string, args ...string) *exec.Cmd {
		cmd := exec.Command(binary(t), args...)
		cmd.Env = env
		stderr := &syncBuffer{}
		cmd.Stderr = stderr
		fronts[verb] = front{cmd, stderr, got}
		return cmd
	}
	fileText := func(path string) func() string {
		return func() string { b, _ := os.ReadFile(path); return string(b) }
	}

	notified := &syncBuffer{}
	channel := start("channel", nil, notified.String,
		launchFacts(t).verb("channel", "--stream", spec, "--nick", "claude-a", "--state-dir", stateDir)...)
	channel.Stdout = notified
	stdin, err := channel.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}

	binDir, argv := fakeCodex(t)
	start("codex", append(os.Environ(), "PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"), "PARLEY_TEST_RECORD="+argv), fileText(argv),
		"codex", "--stream", spec, "--nick", "codex-a", "--state-dir", stateDir, "--thread", "0199c0de-c0de-7c0d-8c0d-ec0dec0dec0d")

	oc := newOCServer(t)
	start("opencode", ocEnv(), func() string {
		var b strings.Builder
		for _, p := range oc.postBodies() {
			b.WriteString(ocPostedText(t, p))
		}
		return b.String()
	}, append([]string{"opencode"}, ocArgs(spec, "oc-a", oc.port(), ocSession, stateDir)...)...)

	agy := newFakeAgy(t)
	agy.open(t)
	start("antigravity", agy.env, fileText(agy.handed), agyArgs(spec, stateDir, "--agy-bin", agy.bin)...)

	for verb, f := range fronts {
		if err := f.cmd.Start(); err != nil {
			t.Fatalf("start %s: %v", verb, err)
		}
		t.Cleanup(func() { _ = f.cmd.Process.Kill() })
	}
	if _, err := io.WriteString(stdin, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`+"\n"+
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n"); err != nil {
		t.Fatal(err)
	}
	post := func(text string) {
		t.Helper()
		if res := runParleyWithin(t, childDeadline, "send", "--stream", spec, "--nick", "peer", "--state-dir", stateDir, "--", text); res.code != exitOK {
			t.Fatalf("send exited %d\nstderr: %s", res.code, res.stderr)
		}
	}
	each := func(what string, ok func(f front) bool) {
		t.Helper()
		for verb, f := range fronts {
			eventually(t, "parley "+verb+" "+what+"\nstderr: "+f.stderr.String(), func() bool { return ok(f) })
		}
	}

	post("before the restart")
	each("hands over the first post", func(f front) bool { return strings.Contains(f.got(), "before the restart") })

	stopServer(t, server, serverErr, done)
	each("says it lost the server", func(f front) bool {
		return strings.Contains(f.stderr.String(), "lost the connection to "+addr)
	})
	if err := os.Remove(filepath.Join(records, "pid")); err != nil {
		t.Fatal(err)
	}
	server, serverErr, done = startServer(t, records, serve...)
	waitListening(t, addr, serverErr)
	each("says it is back", func(f front) bool {
		return strings.Contains(f.stderr.String(), "connected to "+addr+" again after ")
	})

	post("after the restart")
	each("hands over the post made after the restart", func(f front) bool { return strings.Contains(f.got(), "after the restart") })
	for verb, f := range fronts {
		got := f.got()
		gap, header, after := strings.LastIndex(got, "[parley] gap: history after cursor "), strings.LastIndex(got, "[parley] from=peer id="), strings.Index(got, "after the restart")
		if gap < 0 || header < gap || after < header {
			t.Errorf("parley %s handed over the post without the gap line and the peer header before it:\n%s", verb, got)
		}
		if n := strings.Count(f.stderr.String(), "lost the connection"); n != 1 {
			t.Errorf("parley %s said %d times that it lost the server, want once:\n%s", verb, n, f.stderr.String())
		}
	}

	// Still the processes that were started, and still stopped by what stops them.
	for verb, f := range fronts {
		if verb == "channel" {
			stdin.Close()
		} else if err := f.cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Errorf("parley %s was gone: %v", verb, err)
		}
		select {
		case err := <-joinCmd(f.cmd):
			if err != nil {
				t.Errorf("parley %s ended with %v\nstderr: %s", verb, err, f.stderr.String())
			}
		case <-time.After(childDeadline):
			t.Errorf("parley %s did not end within %s\nstderr: %s", verb, childDeadline, f.stderr.String())
		}
	}
	// The pumps of a terminal (issue #26): the start, each delivery, the outage and
	// the end all say when.
	for _, verb := range []string{"codex", "opencode"} {
		wantStamped(t, "parley "+verb, fronts[verb].stderr.String())
	}
	stopServer(t, server, serverErr, done)
}

// TestSendSaysWhatIsKnownOfAPost: a send that never had a connection has posted
// nothing and says so after waiting its bound, and one whose answer was lost says
// that it cannot know and what to do, since an agent's next move after a failed
// command is to run it again (issue #7).
func TestSendSaysWhatIsKnownOfAPost(t *testing.T) {
	t.Run("no server", func(t *testing.T) {
		start := time.Now()
		res := runParleyWithin(t, childDeadline, "send", "--stream", "irc://"+freeAddr(t)+"/x", "--nick", "alpha", "--state-dir", t.TempDir(), "--", "hello")
		if res.code != exitRuntime || !strings.Contains(res.stderr, "connection refused") || !strings.Contains(res.stderr, "nothing has been sent") || strings.Contains(res.stderr, "may or may not") {
			t.Errorf("exit %d, stderr:\n%s", res.code, res.stderr)
		}
		if elapsed := time.Since(start); elapsed > sendDialFor+5*time.Second {
			t.Errorf("it took %v to give up, with a bound of %v", elapsed, sendDialFor)
		}
	})
	t.Run("the answer is lost", func(t *testing.T) {
		ergo, records := pidWrapper(t, realErgo(t))
		addr, root := freeAddr(t), shortRoot(t)
		_, serverErr, _ := startServer(t, records, "--listen", addr, "--datastore", filepath.Join(root, "ds"), "--ergo-bin", ergo)
		waitListening(t, addr, serverErr)
		relay := cutAfterPost(t, addr)
		res := runParleyWithin(t, childDeadline, "send", "--stream", "irc://"+relay+"/x", "--nick", "alpha", "--state-dir", t.TempDir(), "--", "hello")
		if res.code != exitRuntime || res.stdout != "" || !strings.Contains(res.stderr, stream.ErrOutcomeUnknown.Error()) || !strings.Contains(res.stderr, "do not send it again") {
			t.Errorf("exit %d, stdout %q, stderr:\n%s", res.code, res.stdout, res.stderr)
		}
	})
}

// cutAfterPost is a relay in front of the server at addr that drops both ends as
// soon as a client's post has gone through, before the server's answer comes back.
func cutAfterPost(t *testing.T, addr string) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			client, err := l.Accept()
			if err != nil {
				return
			}
			server, err := net.Dial("tcp", addr)
			if err != nil {
				client.Close()
				return
			}
			var posted atomic.Bool
			go func() {
				in := bufio.NewReader(client)
				for {
					l, err := in.ReadString('\n')
					if strings.Contains(l, "PRIVMSG") {
						posted.Store(true)
					}
					if _, werr := io.WriteString(server, l); err != nil || werr != nil {
						return
					}
				}
			}()
			go func() {
				defer client.Close()
				defer server.Close()
				buf := make([]byte, 64<<10)
				for {
					n, err := server.Read(buf)
					if err != nil || posted.Load() {
						return
					}
					if _, err := client.Write(buf[:n]); err != nil {
						return
					}
				}
			}()
		}
	}()
	return l.Addr().String()
}
