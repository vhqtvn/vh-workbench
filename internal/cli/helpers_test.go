package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"github.com/vhqtvn/vh-workbench/internal/store"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// env is an isolated workbench: its own VHWB_HOME and a decoy HOME, so a
// test can never touch the real user's configuration.
type env struct {
	t    *testing.T
	home string
	base string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	base := t.TempDir()
	if r, err := filepath.EvalSymlinks(base); err == nil {
		base = r
	}
	e := &env{t: t, home: filepath.Join(base, "vhwb-home"), base: base}
	t.Setenv("VHWB_HOME", e.home)
	t.Setenv("HOME", filepath.Join(base, "decoy-home"))
	t.Setenv("VHWB_ACTOR", "")
	t.Setenv("VHWB_WORK", "")
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		t.Setenv(k, "Test")
	}
	for _, k := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "test@example.invalid")
	}
	return e
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// repo creates a git repository with one commit.
func (e *env) repo(name string) string {
	e.t.Helper()
	dir := filepath.Join(e.base, name)
	write(e.t, filepath.Join(dir, "README.md"), "# "+name+"\n")
	write(e.t, filepath.Join(dir, "data.txt"), "alpha\nbeta\n")
	git(e.t, dir, "init", "-q", "-b", "main")
	git(e.t, dir, "add", ".")
	git(e.t, dir, "commit", "-q", "-m", "initial")
	return dir
}

// run invokes vhwb in-process and returns stdout, stderr and the exit status.
func (e *env) run(dir string, args ...string) (string, string, int) {
	e.t.Helper()
	var out, errb bytes.Buffer
	full := append([]string{}, args...)
	// -C goes right after the (sub)command name so it precedes any "--".
	at := 1
	if len(args) > 1 && (args[0] == "work" || args[0] == "agent") {
		at = 2
	}
	full = append(full[:at], append([]string{"-C", dir}, full[at:]...)...)
	code := Run(full, strings.NewReader(""), &out, &errb)
	return out.String(), errb.String(), code
}

// ok runs a command that must succeed.
func (e *env) ok(dir string, args ...string) string {
	e.t.Helper()
	out, errb, code := e.run(dir, args...)
	if code != 0 {
		e.t.Fatalf("vhwb %v: exit %d\nstdout: %s\nstderr: %s", args, code, out, errb)
	}
	return out
}

// fails runs a command that must fail with the given status; returns stderr.
func (e *env) fails(want int, dir string, args ...string) string {
	e.t.Helper()
	out, errb, code := e.run(dir, args...)
	if code != want {
		e.t.Fatalf("vhwb %v: exit %d, want %d\nstdout: %s\nstderr: %s", args, code, want, out, errb)
	}
	return errb
}

// js runs a command with --json and decodes its output.
func (e *env) js(dir string, args ...string) map[string]any {
	e.t.Helper()
	out := e.ok(dir, append(args, "--json")...)
	var v map[string]any
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		e.t.Fatalf("vhwb %v: not a JSON object: %v\n%s", args, err, out)
	}
	return v
}

// at walks nested JSON: at(v, "assignment", "source", "head").
func at(v any, path ...any) any {
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, _ := v.(map[string]any)
			v = m[k]
		case int:
			a, _ := v.([]any)
			if k >= len(a) {
				return nil
			}
			v = a[k]
		}
	}
	return v
}

func str(v any, path ...any) string { s, _ := at(v, path...).(string); return s }
func num(v any, path ...any) int    { f, _ := at(v, path...).(float64); return int(f) }
func list(v any, path ...any) []any { a, _ := at(v, path...).([]any); return a }

func mustContain(t *testing.T, s string, subs ...string) {
	t.Helper()
	for _, sub := range subs {
		if !strings.Contains(s, sub) {
			t.Fatalf("expected to find %q in:\n%s", sub, s)
		}
	}
}

func mustNotContain(t *testing.T, s string, subs ...string) {
	t.Helper()
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			t.Fatalf("did not expect %q in:\n%s", sub, s)
		}
	}
}

// project is a repo with a registered project and one work item W1.
func (e *env) project(name, objective string) string {
	e.t.Helper()
	dir := e.repo(name)
	e.ok(dir, "init")
	e.ok(dir, "work", "create", objective)
	return dir
}

func attention(e *env, dir string) string {
	v := e.js(dir, "work", "show", "W1")
	b, _ := json.Marshal(v["attention"])
	return string(b)
}

func jsonUnmarshal(t *testing.T, s string, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(s), v); err != nil {
		t.Fatalf("bad JSON: %v\n%s", err, s)
	}
}

func asConflict(err error, target **store.RevisionConflict) bool { return errors.As(err, target) }
