package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Reproduces an investigation of 311499a: the repository at a bound path
// was moved away and a different repository created at the same path. The
// registry and the state still agreed, so status, check, run and doctor all
// carried on: `run --for A2` recorded evidence from the new repository on
// W1 and work show called it "source unchanged since".
func TestADifferentRepositoryAtTheSamePathIsNoticed(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "reader")
	e.ok(dir, "handoff", "--to", "lab")
	if out := e.ok(dir, "status"); strings.Contains(out, "WARNING") {
		t.Fatalf("warning on an unchanged repository:\n%s", out)
	}

	if err := os.Rename(dir, dir+"-old"); err != nil {
		t.Fatal(err)
	}
	// A new repository with a different root commit at the same path. (One
	// with byte-identical content committed in the same second has the same
	// commit id: by content it is the same history, and nothing is said.)
	write(t, filepath.Join(dir, "other.txt"), "another project\n")
	git(t, dir, "init", "-q", "-b", "main")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "unrelated")
	warn := "1 of 1 commit(s) recorded from " + dir + " are not in the repository there now"
	mustContain(t, e.ok(dir, "status"), "WARNING: "+warn, "A2 at", "vhwb open --unbind && vhwb open --project")
	mustContain(t, e.ok(dir, "work", "show", "W1"), "source: "+warn)
	if v := e.js(dir, "status"); len(at(v, "source_continuity", "absent").([]any)) != 1 {
		t.Fatalf("status JSON: %v", v["source_continuity"])
	}
	_, errb, code := e.run(dir, "run", "--for", "A2", "--", "echo", "newrepo")
	if code != 0 || !strings.Contains(errb, "warning: "+warn) {
		t.Fatalf("run: exit %d, stderr %s", code, errb)
	}
	// Recording new evidence does not make the warning go away.
	mustContain(t, e.ok(dir, "status"), "WARNING: 1 of 2 commit(s)")
	mustContain(t, e.ok(dir, "doctor"), "are not in the repository there now")

	// The owner confirms by binding again; nothing is rebound by itself.
	id := str(e.js(dir, "status"), "project", "id")
	e.ok(dir, "open", "--unbind")
	e.ok(dir, "open", "--project", id)
	if out := e.ok(dir, "status"); strings.Contains(out, "WARNING") {
		t.Fatalf("warning after the owner confirmed:\n%s", out)
	}
}

// The same repository after ordinary history changes, in another worktree,
// in a shallow clone and outside git: no warning.
func TestOrdinaryHistoryChangesAreNotADifferentRepository(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "reader")
	e.ok(dir, "handoff", "--to", "lab")
	quiet := func(where, d string) {
		t.Helper()
		if out := e.ok(d, "status"); strings.Contains(out, "WARNING") {
			t.Fatalf("%s: false warning:\n%s", where, out)
		}
	}
	// Amend and rebase-like rewrite: the old commit stays in the object store.
	write(t, filepath.Join(dir, "x.txt"), "x\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "--amend", "-m", "amended")
	quiet("after amend", dir)
	// An orphan branch.
	git(t, dir, "checkout", "-q", "--orphan", "fresh")
	git(t, dir, "commit", "-q", "-m", "orphan")
	quiet("orphan branch", dir)
	// Another worktree of the project.
	wt := filepath.Join(e.base, "p-wt")
	git(t, dir, "worktree", "add", "-q", "-b", "w", wt, "main")
	e.ok(wt, "open")
	e.ok(wt, "work", "focus", "W1")
	e.ok(wt, "run", "--", "true")
	quiet("worktree", wt)
	// A shallow clone bound to the same project.
	id := str(e.js(dir, "status"), "project", "id")
	sh := filepath.Join(e.base, "p-shallow")
	git(t, e.base, "clone", "-q", "--depth", "1", "file://"+dir, sh)
	e.ok(sh, "open", "--project", id)
	e.ok(sh, "work", "focus", "W1")
	e.ok(sh, "run", "--", "true")
	quiet("shallow clone", sh)
	// Moved: rebound at the new path.
	mv := filepath.Join(e.base, "p-moved")
	os.Rename(sh, mv)
	e.ok(mv, "open", "--project", id)
	quiet("moved", mv)
	// Not git.
	plain := filepath.Join(e.base, "plain")
	os.MkdirAll(plain, 0o755)
	e.ok(plain, "init")
	e.ok(plain, "work", "create", "x")
	e.ok(plain, "run", "--", "true")
	quiet("not git", plain)
}
