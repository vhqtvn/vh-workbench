// Package e2e drives a freshly built vhwb binary as separate OS processes,
// from outside the source checkout. These are scripted tests: they are
// evidence about the binary's behaviour, not about any model's competence.
package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

var bin string

func TestMain(m *testing.M) {
	root, _ := filepath.Abs("../..")
	dir, err := os.MkdirTemp("", "vhwb-e2e-")
	if err != nil {
		panic(err)
	}
	bin = filepath.Join(dir, "vhwb")
	cmd := exec.Command("go", "build", "-trimpath",
		"-ldflags", "-X github.com/vhqtvn/vh-workbench/internal/buildinfo.Version=9.9.9-e2e -X github.com/vhqtvn/vh-workbench/internal/buildinfo.Commit=abc1234",
		"-o", bin, "./cmd/vhwb")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build failed: %v\n%s", err, out)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

type env struct {
	t    *testing.T
	home string
	repo string
	vars []string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	base := t.TempDir()
	if r, err := filepath.EvalSymlinks(base); err == nil {
		base = r
	}
	e := &env{t: t, home: filepath.Join(base, "home"), repo: filepath.Join(base, "repo")}
	e.vars = []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + filepath.Join(base, "decoy-home"), "VHWB_HOME=" + e.home,
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@example.invalid", "GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@example.invalid",
	}
	os.MkdirAll(e.repo, 0o755)
	os.WriteFile(filepath.Join(e.repo, "messages.txt"), []byte("m1\nm2\nm3\n"), 0o644)
	e.sh("git init -q -b main && git add . && git commit -q -m initial")
	return e
}

func (e *env) sh(script string) string {
	e.t.Helper()
	cmd := exec.Command("sh", "-c", script)
	cmd.Dir, cmd.Env = e.repo, e.vars
	out, err := cmd.CombinedOutput()
	if err != nil {
		e.t.Fatalf("%s: %v\n%s", script, err, out)
	}
	return strings.TrimSpace(string(out))
}

// vhwb runs one process and returns stdout, stderr and the exit status.
func (e *env) vhwb(extraEnv []string, args ...string) (string, string, int) {
	e.t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir, cmd.Env = e.repo, append(append([]string{}, e.vars...), extraEnv...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		e.t.Fatal(err)
	}
	return out.String(), errb.String(), code
}

func (e *env) ok(args ...string) string {
	e.t.Helper()
	out, errb, code := e.vhwb(nil, args...)
	if code != 0 {
		e.t.Fatalf("vhwb %v: exit %d\n%s\n%s", args, code, out, errb)
	}
	return out
}

func (e *env) as(actor string, args ...string) string {
	e.t.Helper()
	out, errb, code := e.vhwb([]string{"VHWB_ACTOR=" + actor}, args...)
	if code != 0 {
		e.t.Fatalf("[%s] vhwb %v: exit %d\n%s\n%s", actor, args, code, out, errb)
	}
	return out
}

func (e *env) js(args ...string) map[string]any {
	e.t.Helper()
	var v map[string]any
	out := e.ok(append(args, "--json")...)
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		e.t.Fatalf("vhwb %v: %v\n%s", args, err, out)
	}
	return v
}

func has(t *testing.T, s string, subs ...string) {
	t.Helper()
	for _, sub := range subs {
		if !strings.Contains(s, sub) {
			t.Fatalf("missing %q in:\n%s", sub, s)
		}
	}
}

func TestBinaryIsSelfContained(t *testing.T) {
	e := newEnv(t)
	has(t, e.ok("version"), "9.9.9-e2e", "abc1234")
	// Embedded resources work with no source checkout anywhere near.
	has(t, e.ok("agent", "show"), "name: vhwb", "vhwb report A7")
	has(t, e.ok("doctor"), "state schema ", "does not exist yet")
	if _, err := os.Stat(e.home); err == nil {
		t.Fatal("doctor created the home")
	}
	e.ok("init") // the embedded migration creates the store
	has(t, e.ok("doctor"), "0 work item(s), state readable")
}

// TestCompleteFlowAcrossProcesses is the first-run demonstration: every step
// is a separate process, so nothing survives except what was persisted.
func TestCompleteFlowAcrossProcesses(t *testing.T) {
	e := newEnv(t)
	head := e.sh("git rev-parse HEAD")
	e.ok("init", "--name", "reader")

	// 1-2. Work from a natural-language request, bound to the source revision.
	has(t, e.ok("work", "create", "Reduce reconnect latency in the message reader"), "W1", head[:10])
	// 3. An assignment.
	has(t, e.ok("handoff", "--to", "agent:impl", "--purpose", "implement", "--out", filepath.Join(e.home, "a2.md")), "# Assignment A2", "Reduce reconnect latency", head[:10])
	// 4. A private owner thought.
	e.ok("note", "is latency even what users complain about?")
	// 5. The objective is revised while A2 is still out.
	has(t, e.ok("revise", "--base", "1", "--reason", "a user trial: position is lost when messages arrive",
		"Keep the reading position when reading in the middle, while still following new messages at the end"), "A2 (agent:impl) is still out under r1")
	// 6-7. The late result arrives and keeps its attribution.
	e.sh("echo 'delta fetch' > impl.txt && git add . && git commit -q -m 'delta fetch on reconnect'")
	has(t, e.as("agent:impl", "report", "A2", "--status", "done", "-m", "Reconnect now fetches only the delta; latency 900ms -> 120ms."),
		"answering objective r1", "not counted toward r2")
	// 8. Current state.
	state := e.ok("work", "show")
	has(t, state, "OBJECTIVE  (r2", "Keep the reading position", "answers EARLIER objective r1", "is latency even what users complain about?")
	// 9. A fresh continuation context, and an independent one.
	cont := e.ok("handoff", "--to", "local:small-model", "--purpose", "continue")
	has(t, cont, "Keep the reading position", "a user trial", "latency 900ms -> 120ms", "answers the EARLIER objective r1")
	indep := e.ok("handoff", "--to", "agent:reviewer", "--purpose", "investigate")
	if strings.Contains(indep, "latency 900ms") || strings.Contains(cont+indep, "is latency even") {
		t.Fatal("handoff leaked interpretation or a private note")
	}
	// 10. A real tool against an identified input.
	out, _, code := e.vhwb([]string{"VHWB_ACTOR=local:small-model"}, "run", "--for", "A5", "--checks", "fixture has 3 messages", "--input", "messages.txt", "--", "sh", "-c", "test $(wc -l < messages.txt) -eq 3 && echo three")
	if code != 0 || !strings.Contains(out, "three") {
		t.Fatalf("run: exit %d %q", code, out)
	}
	// 11. Evidence attached.
	e.as("local:small-model", "attach", "--for", "A5", "--copy", "messages.txt", "--label", "fixture used for the check")
	// 12-13. Every process above has exited. A fresh one continues the same work.
	e.as("local:small-model", "report", "A5", "--status", "partial", "-m", "Fixture verified (X7). Position anchoring not implemented yet; need the viewport model.")
	v := e.js("work", "show", "W1")
	if n := len(v["assignments"].([]any)); n != 3 {
		t.Fatalf("%d assignments, want 3", n)
	}
	final := e.ok("work", "show")
	has(t, final, "X7  exit 0", "meant to check: fixture has 3 messages", "R4  [done] agent:impl on A2 (answers EARLIER objective r1",
		"local:small-model on A5 (answers r2)", "A6  agent:reviewer has not reported", "artifact stored", "MY NOTES")
	if st := e.sh("git status --porcelain"); st != "" {
		t.Fatalf("vhwb modified the repository:\n%s", st)
	}
	has(t, e.ok("show", "X7"), "three", "input     messages.txt sha256:")
}

func TestKilledWorkbenchLeavesAnUnknownOutcome(t *testing.T) {
	e := newEnv(t)
	e.ok("init")
	e.ok("work", "create", "x")
	cmd := exec.Command(bin, "run", "--checks", "long job", "--", "sleep", "60")
	cmd.Dir, cmd.Env = e.repo, e.vars
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		v := e.js("work", "show")
		if xs := v["executions"].([]any); len(xs) == 1 && xs[0].(map[string]any)["state"] == "started" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("execution never reached 'started'")
		}
		time.Sleep(50 * time.Millisecond)
	}
	// The workbench and the command die without a word.
	syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	cmd.Wait()

	x := e.js("work", "show")["executions"].([]any)[0].(map[string]any)
	if _, has := x["exit_code"]; has || x["state"] != "started" || !strings.Contains(x["outcome"].(string), "outcome unknown") {
		t.Fatalf("unacknowledged execution misreported: %v", x)
	}
	text := e.ok("work", "show")
	has(t, text, "MAY NEED YOU", "may or may not have taken effect; it was not retried")
	if strings.Contains(text, "ESTABLISHED") {
		t.Fatalf("nothing was established:\n%s", text)
	}
	// The work is intact and usable.
	e.ok("note", "process died; investigate before rerunning")
}

func TestConcurrentRevisionFromSeparateProcesses(t *testing.T) {
	e := newEnv(t)
	e.ok("init")
	e.ok("work", "create", "v1")
	const n = 6
	codes := make([]int, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, _, codes[i] = e.vhwb(nil, "revise", "--base", "1", "--reason", "race", fmt.Sprintf("version from device %d", i))
		}(i)
	}
	wg.Wait()
	won, conflict := 0, 0
	for _, c := range codes {
		switch c {
		case 0:
			won++
		case 3:
			conflict++
		}
	}
	if won != 1 || conflict != n-1 {
		t.Fatalf("exit codes %v: want exactly one success and %d conflicts", codes, n-1)
	}
	if h := e.js("work", "show")["objective_history"].([]any); len(h) != 2 {
		t.Fatalf("history has %d revisions, want 2", len(h))
	}
}

// sockDir is a short directory for sockets. A socket path must fit in
// sun_path (104 bytes on macOS, 108 on Linux), which a test temp dir under
// macOS's $TMPDIR does not; real socket coverage stays on every platform.
func sockDir(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("/tmp", "vhwb-sock")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

type server struct {
	cmd  *exec.Cmd
	errb *bytes.Buffer
}

func (e *env) serve(t *testing.T, sock string) *server {
	t.Helper()
	cmd := exec.Command(bin, "serve", "--socket", sock)
	cmd.Dir, cmd.Env = e.repo, e.vars
	var errb bytes.Buffer
	cmd.Stderr = &errb
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	return &server{cmd, &errb}
}

// get waits for the socket to answer and returns the body of /.
func get(t *testing.T, sock string, srv *server) string {
	t.Helper()
	client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}}}
	for i := 0; ; i++ {
		// Any Host is accepted on the socket: the proxy in front is the authenticator.
		resp, err := client.Get("http://some-proxy-host/")
		if err == nil {
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			return string(b)
		}
		if i > 100 {
			t.Fatalf("server never came up: %v\n%s", err, srv.errb.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestServeOnUnixSocketAndStop(t *testing.T) {
	e := newEnv(t)
	e.ok("init", "--name", "served-project")
	e.ok("work", "create", "something visible in the web view")
	sock := filepath.Join(sockDir(t), "run", "vhwb.sock")
	srv := e.serve(t, sock)
	has(t, get(t, sock, srv), "served-project", "something visible in the web view")
	// The server is disposable: CLI use continues while it runs and after it stops.
	e.ok("note", "written while the server was running")
	srv.cmd.Process.Signal(syscall.SIGTERM)
	if err := srv.cmd.Wait(); err != nil {
		t.Fatalf("serve did not stop cleanly: %v\n%s", err, srv.errb.String())
	}
	if _, err := os.Stat(sock); err == nil {
		t.Fatal("socket left behind")
	}
	has(t, e.ok("work", "show"), "written while the server was running")
}

func TestServeSocketOwnership(t *testing.T) {
	e := newEnv(t)
	e.ok("init", "--name", "served-project")
	dir := sockDir(t)
	sock := filepath.Join(dir, "vhwb.sock")

	// Too long for sun_path: refused with the size and the limit, nothing created.
	long := filepath.Join(dir, strings.Repeat("d", 120), "vhwb.sock")
	_, stderr, code := e.vhwb(nil, "serve", "--socket", long)
	if code == 0 || !strings.Contains(stderr, fmt.Sprintf("socket path is %d bytes", len(long))) || !strings.Contains(stderr, "at most") {
		t.Fatalf("overlong path: exit %d, %s", code, stderr)
	}
	if _, err := os.Stat(filepath.Dir(long)); err == nil {
		t.Fatal("an overlong socket path created a directory")
	}

	// A second server does not replace a live one's socket.
	first := e.serve(t, sock)
	get(t, sock, first)
	_, stderr, code = e.vhwb(nil, "serve", "--socket", sock)
	if code == 0 || !strings.Contains(stderr, "already serving") {
		t.Fatalf("second server: exit %d, %s", code, stderr)
	}
	has(t, get(t, sock, first), "served-project") // the first still answers on its socket

	// A server killed outright leaves its socket; the next one takes over.
	first.cmd.Process.Kill()
	first.cmd.Wait()
	if st, err := os.Lstat(sock); err != nil || st.Mode()&os.ModeSocket == 0 {
		t.Fatalf("expected a stale socket after SIGKILL: %v", err)
	}
	second := e.serve(t, sock)
	has(t, get(t, sock, second), "served-project")
	second.cmd.Process.Signal(syscall.SIGTERM)
	second.cmd.Wait()

	// A live socket that vhwb does not own (another program, or a vhwb from
	// before the lock) is not replaced either.
	foreign := filepath.Join(dir, "foreign.sock")
	ln, err := net.Listen("unix", foreign)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_, stderr, code = e.vhwb(nil, "serve", "--socket", foreign)
	if code == 0 || !strings.Contains(stderr, "already listening") {
		t.Fatalf("foreign socket: exit %d, %s", code, stderr)
	}
	if st, err := os.Lstat(foreign); err != nil || st.Mode()&os.ModeSocket == 0 {
		t.Fatal("a live foreign socket was removed")
	}

	// A live datagram socket answers a stream dial with an error other
	// than "refused": not provably unused, so it is left alone.
	dgram := filepath.Join(dir, "dgram.sock")
	pc, err := net.ListenPacket("unixgram", dgram)
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	_, stderr, code = e.vhwb(nil, "serve", "--socket", dgram)
	if code == 0 || !strings.Contains(stderr, "could not be shown to be unused") {
		t.Fatalf("live datagram socket: exit %d, %s", code, stderr)
	}
	if st, err := os.Lstat(dgram); err != nil || st.Mode()&os.ModeSocket == 0 {
		t.Fatal("a live datagram socket was removed")
	}

	// Something that is not a socket is never removed.
	plain := filepath.Join(dir, "notes.txt")
	os.WriteFile(plain, []byte("keep me"), 0o600)
	_, stderr, code = e.vhwb(nil, "serve", "--socket", plain)
	if b, _ := os.ReadFile(plain); code == 0 || string(b) != "keep me" || !strings.Contains(stderr, "is not a socket") {
		t.Fatalf("regular file: exit %d, content %q, %s", code, b, stderr)
	}
}

// TestScriptedAgentFollowsTheSkill plays a participant that knows only the
// embedded instructions: it never sees the owner's terminal and exchanges no
// JSON by hand. It is a SIMULATED agent; see docs for live validation.
func TestScriptedAgentFollowsTheSkill(t *testing.T) {
	e := newEnv(t)
	e.ok("init")
	e.ok("work", "create", "Make the fixture have four messages")
	e.ok("correct", "Do not reorder existing messages.")
	e.ok("note", "private: maybe the fixture is the wrong place")

	const me = "agent:scripted"
	// Discover the current work and objective.
	st := e.as(me, "status")
	has(t, st, "W1", "Make the fixture have four messages")
	// No assignment was given: take one.
	pkg := e.as(me, "handoff", "W1", "--to", me, "--purpose", "implement", "--brief", "append m4")
	has(t, pkg, "# Assignment A4", "Do not reorder existing messages.", "vhwb report A4")
	if strings.Contains(pkg, "private:") {
		t.Fatal("private note in package")
	}
	// A fresh session can get the same package back.
	if again := e.as(me, "show", "A4", "--raw"); again != pkg {
		t.Fatal("stored package differs")
	}
	// Do the work, with evidence.
	e.sh("echo m4 >> messages.txt")
	if _, _, code := e.vhwb([]string{"VHWB_ACTOR=" + me}, "run", "--for", "A4", "--checks", "four messages, original order kept", "--input", "messages.txt", "--",
		"sh", "-c", "test \"$(tr '\\n' ' ' < messages.txt)\" = 'm1 m2 m3 m4 '"); code != 0 {
		t.Fatalf("check failed: %d", code)
	}
	e.as(me, "add", "candidate", "--for", "A4", "uncommitted change to messages.txt appending m4")
	// Meanwhile the owner changes the objective. The agent discovers it.
	e.ok("revise", "--reason", "we need five", "Make the fixture have five messages")
	chk, _, code := e.vhwb([]string{"VHWB_ACTOR=" + me}, "check", "A4", "--exit-code")
	if code != 3 {
		t.Fatalf("check --exit-code = %d, want 3", code)
	}
	has(t, chk, "THE OBJECTIVE HAS CHANGED: r1 -> r2", "we need five", "five messages")
	// It reports what it did under r1, honestly.
	rep := e.as(me, "report", "A4", "--status", "partial", "-m", "Appended m4 (X5 verifies four messages, order kept). Objective is now five; m5 not added.")
	has(t, rep, "answering objective r1", "not counted toward r2")
	// The agent cannot do the owner's part.
	if _, _, code := e.vhwb([]string{"VHWB_ACTOR=" + me}, "revise", "Make it six"); code == 0 {
		t.Fatal("an agent revised the objective")
	}
	final := e.ok("work", "show")
	has(t, final, "agent:scripted on A4 (answers EARLIER objective r1", "X5  exit 0", "N6  by agent:scripted")
}
