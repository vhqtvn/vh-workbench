package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The sender hands over one regression case and keeps an experiment: the
// receiver gets exactly the chosen file, by every path it can read, and
// nothing of the rest — not its content, not its name.
func TestHandoffSendsOnlyTheChosenFiles(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "keep the reader position")
	write(t, filepath.Join(dir, "case_test.txt"), "regression: position lost at 91\n")
	write(t, filepath.Join(dir, "data.txt"), "alpha\nPRIVATE-MARKER-7\n")
	write(t, filepath.Join(dir, "experiment", "try.txt"), "PRIVATE-MARKER-8\n")

	// Default: nothing uncommitted goes, and the sender is told what stayed.
	out, errb, code := e.run(dir, "handoff", "--to", "agent:r", "--purpose", "investigate")
	if code != 0 {
		t.Fatal(errb)
	}
	mustContain(t, errb, "kept with you, not in A2: 3 uncommitted file(s)", "data.txt")
	mustContain(t, out, "not handed over")
	mustNotContain(t, out, "PRIVATE-MARKER", "data.txt", "experiment", "case_test", "+dirty")
	e.fails(1, dir, "show", "A2", "--patch")

	// Preview creates nothing.
	pre := e.ok(dir, "handoff", "--to", "agent:r", "--purpose", "debug", "--include", "case_test.txt")
	mustContain(t, pre, "PREVIEW: nothing was created", "+regression: position lost at 91", "Kept with you: 2 other")
	mustNotContain(t, pre[:strings.Index(pre, "-- PREVIEW")], "PRIVATE-MARKER", "data.txt")
	if n := len(list(e.js(dir, "work", "show"), "assignments")); n != 1 {
		t.Fatalf("a preview made an assignment (%d)", n)
	}
	tok := str(e.js(dir, "handoff", "--to", "agent:r", "--purpose", "debug", "--include", "case_test.txt"), "token")[:16]

	// Changed between preview and send: refused, and the file is named.
	write(t, filepath.Join(dir, "case_test.txt"), "regression: position lost at 92\n")
	errb = e.fails(3, dir, "handoff", "--to", "agent:r", "--purpose", "debug", "--include", "case_test.txt", "--parcel", tok)
	mustContain(t, errb, "nothing was handed over", "changed since the preview: the files: case_test.txt")
	write(t, filepath.Join(dir, "case_test.txt"), "regression: position lost at 91\n")
	e.ok(dir, "handoff", "--to", "agent:r", "--purpose", "debug", "--include", "case_test.txt", "--parcel", tok) // A3

	// Everything the receiver can open about A3.
	seen := ""
	for _, args := range [][]string{
		{"show", "A3", "--patch"}, {"show", "A3", "--raw"}, {"show", "A3"}, {"show", "A3", "--json"},
		{"check", "A3", "--as", "agent:r"}, {"check", "A3", "--json", "--as", "agent:r"},
		{"work", "show", "--as", "agent:r"}, {"work", "show", "--json", "--as", "agent:r"},
	} {
		seen += e.ok(dir, args...)
	}
	mustContain(t, seen, "+regression: position lost at 91", "case_test.txt")
	mustNotContain(t, seen, "PRIVATE-MARKER")

	// A receiver in a clone of the commit applies the patch and has exactly
	// the source the assignment means.
	clone := filepath.Join(t.TempDir(), "clone")
	git(t, dir, "clone", "-q", dir, clone)
	id := str(e.js(dir, "status"), "project", "id")
	e.ok(clone, "open", "--project", id)
	patch := e.ok(clone, "show", "A3", "--patch")
	cmd := exec.Command("git", "apply")
	cmd.Dir, cmd.Stdin = clone, strings.NewReader(patch)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git apply: %v\n%s", err, b)
	}
	if b, _ := os.ReadFile(filepath.Join(clone, "case_test.txt")); string(b) != "regression: position lost at 91\n" {
		t.Fatalf("applied content %q", b)
	}
	if _, err := os.Stat(filepath.Join(clone, "experiment")); err == nil {
		t.Fatal("the experiment arrived in the clone")
	}
	c := e.js(clone, "check", "A3", "--as", "agent:r")
	if str(c, "source_relation") != "same" || len(list(c, "files_changed_since_handoff")) != 0 {
		t.Fatalf("the clone with the parcel applied is not the assignment's source: %v", c)
	}

	// A name with no change is refused rather than silently skipped.
	errb = e.fails(2, dir, "handoff", "--to", "agent:r", "--include", "README.md")
	mustContain(t, errb, "README.md has no uncommitted change")
	// A directory stands for the changed files below it.
	mustContain(t, e.ok(dir, "handoff", "--to", "agent:r", "--include", "experiment"), "new      experiment/try.txt")
}
