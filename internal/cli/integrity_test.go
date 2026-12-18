package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// blobPath finds where the artifact store keeps a blob of this project.
func (e *env) blobPath(dir, sha string) string {
	e.t.Helper()
	m, _ := filepath.Glob(filepath.Join(e.home, "projects", "*", "artifacts", sha[:2], sha))
	if len(m) != 1 {
		e.t.Fatalf("blob %s not found under %s: %v", sha, e.home, m)
	}
	return m[0]
}

// Reproduces an investigation of 311499a: six bytes of a kept copy were
// replaced by six others ("restored from the wrong backup"). show printed
// the wrong bytes as [ok]; a second attach --copy and a run whose output had
// the same digest reused the damaged blob, and --raw returned it with exit 0.
func TestSameSizeDamageIsNeverShownAsTheRecordedBytes(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "objective")
	write(t, filepath.Join(dir, "sample"), "alpha\n")
	e.ok(dir, "attach", "--copy", "sample")
	r := e.js(dir, "show", "F2")
	sha := str(r, "resource", "sha256")
	if str(r, "state") != "verified" {
		t.Fatalf("intact copy: state %q, want verified", str(r, "state"))
	}
	if err := os.WriteFile(e.blobPath(dir, sha), []byte("bravo\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Listing does not hash: it says what it knows.
	mustContain(t, e.ok(dir, "work", "show"), "F2  artifact stored")
	// Opening does, on the bytes it would print.
	out := e.ok(dir, "show", "F2")
	mustContain(t, out, "[corrupt]", "not shown")
	if strings.Contains(out, "bravo") {
		t.Fatalf("show printed the damaged bytes:\n%s", out)
	}
	if str(e.js(dir, "show", "F2"), "state") != "corrupt" {
		t.Fatal("JSON state is not corrupt")
	}
	mustContain(t, e.fails(1, dir, "show", "F2", "--raw"), "corrupt", "nothing printed")

	// A run whose output has the same digest must not inherit the damage.
	e.ok(dir, "run", "--", "cat", "sample")
	if got := e.ok(dir, "show", "X3", "--raw"); got != "alpha\n" {
		t.Fatalf("run output reused the damaged blob: %q", got)
	}
	// And the store is repaired for the earlier reference too.
	if got := e.ok(dir, "show", "F2", "--raw"); got != "alpha\n" {
		t.Fatalf("F2 after repair: %q", got)
	}

	// Captured output damaged after the fact: refused, in text, raw and JSON.
	os.WriteFile(e.blobPath(dir, sha), []byte("bravo\n"), 0o600)
	mustContain(t, e.fails(1, dir, "show", "X3", "--raw"), "corrupt")
	mustContain(t, e.ok(dir, "show", "X3"), "corrupt")
	if v := e.js(dir, "show", "X3"); str(v, "output") != "" || !strings.Contains(str(v, "output_error"), "corrupt") {
		t.Fatalf("JSON hands out damaged output: %v", v)
	}
	// A package built now does not carry the damaged tail as evidence.
	pkg := e.ok(dir, "handoff", "--to", "agent:a")
	if strings.Contains(pkg, "bravo") {
		t.Fatalf("package carries damaged output:\n%s", pkg)
	}
}

// Shorter-than-recorded and missing copies are told apart.
func TestTruncatedAndMissingCopies(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "objective")
	write(t, filepath.Join(dir, "sample"), "alpha\n")
	e.ok(dir, "attach", "--copy", "sample")
	p := e.blobPath(dir, str(e.js(dir, "show", "F2"), "resource", "sha256"))
	os.WriteFile(p, []byte("alp"), 0o600)
	if st := str(e.js(dir, "show", "F2"), "state"); st != "corrupt" {
		t.Fatalf("shortened copy: %q", st)
	}
	os.Remove(p)
	if st := str(e.js(dir, "show", "F2"), "state"); st != "missing" {
		t.Fatalf("removed copy: %q", st)
	}
	mustContain(t, e.fails(1, dir, "show", "F2", "--raw"), "missing")
}

// Two worktrees of one project, the same relative path, different bytes.
// A reference made in one is not silently read as the original in the
// other; a kept copy is the same everywhere.
func TestReferenceFromAnotherWorktreeIsNotTheOriginal(t *testing.T) {
	e := newEnv(t)
	main := e.project("p", "objective")
	wt := filepath.Join(e.base, "p-wt")
	git(t, main, "worktree", "add", "-q", "-b", "b", wt)
	e.ok(wt, "open")
	e.ok(wt, "work", "focus", "W1")
	write(t, filepath.Join(main, "sample.txt"), "apple\n")
	write(t, filepath.Join(wt, "sample.txt"), "mango\n")
	e.ok(main, "attach", "sample.txt")
	e.ok(main, "attach", "--copy", "sample.txt")

	if got := e.ok(main, "show", "F2", "--raw"); got != "apple\n" {
		t.Fatalf("in its own checkout: %q", got)
	}
	errb := e.fails(1, wt, "show", "F2", "--raw")
	mustContain(t, errb, "changed since it was attached", main, "--current")
	if got := e.ok(wt, "show", "F2", "--raw", "--current"); got != "mango\n" {
		t.Fatalf("--current: %q", got)
	}
	v := e.js(wt, "show", "F2")
	if str(v, "state") != "changed" || str(v, "attached_in") != main {
		t.Fatalf("JSON: %v", v)
	}
	mustContain(t, e.ok(wt, "work", "show"), "attached in another checkout")
	if got := e.ok(wt, "show", "F3", "--raw"); got != "apple\n" {
		t.Fatalf("kept copy read from the other worktree: %q", got)
	}
}
