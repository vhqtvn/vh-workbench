package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// What a package says about each recorded run's source, as the receiver
// reads it: the receiver has the commit plus the files handed over, not the
// sender's tree.
const (
	onGiven  = "(on the source handed over;"
	keptOnly = "(on the commit handed over, with uncommitted changes that were not handed over;"
	onOther  = "(on another source: "
	noneOn   = "No run below is on the source handed over"
)

// kindOf says which of the three a run's line claims; a line must claim
// exactly one, so a line that drops the judgement fails as surely as one
// that gets it wrong.
func kindOf(t *testing.T, line string) string {
	t.Helper()
	var got []string
	for _, k := range []string{onGiven, keptOnly, onOther} {
		if strings.Contains(line, k) {
			got = append(got, k)
		}
	}
	if len(got) != 1 {
		t.Fatalf("a run line must say one thing about its source:\n%s", line)
	}
	return got[0]
}

// The sender has a failing case and, uncommitted, a local change that makes
// it pass. They hand over the case only. The run made on exactly what was
// handed over is told so; the run that also had the kept change is told
// that, with the same command's outcome on the source handed over beside it
// and no cause claimed; the kept change reaches the receiver by no word.
// What the receiver really has is checked, not only what the text says.
func TestRunsInAPackageAreToldAgainstWhatIsHandedOver(t *testing.T) {
	e := newEnv(t)
	dir := e.project("sender", "Pass on a failing example without my local fix.")
	write(t, filepath.Join(dir, "case.sh"), "grep -q '^fixed$' data.txt\n")
	run := func(path string, want int) {
		t.Helper()
		out, errb, code := e.run(path, "run", "--", "sh", "case.sh")
		if code != want {
			t.Fatalf("case exit %d, want %d: %s %s", code, want, out, errb)
		}
	}
	run(dir, 1) // X2: exactly the commit and the case
	write(t, filepath.Join(dir, "data.txt"), "fixed\nNOT-FOR-THE-PACKAGE\n")
	run(dir, 0) // X3: also the kept change
	args := []string{"handoff", "W1", "--to", "agent:next", "--budget", "100000", "--include", "case.sh"}
	digest := str(e.js(dir, args...), "token")
	sent := e.js(dir, append(args, "--parcel", digest)...)
	id, pkg := str(sent, "assignment", "id"), str(sent, "package")
	patch := e.ok(dir, "show", id, "--patch")
	mustNotContain(t, pkg+patch, "NOT-FOR-THE-PACKAGE")
	mustNotContain(t, pkg, "data.txt")

	// What the receiver really has: X2's source, and X2's outcome.
	recv := filepath.Join(t.TempDir(), "receiver")
	git(t, dir, "clone", "-q", dir, recv)
	e.ok(recv, "open", "--project", str(e.js(dir, "status"), "project", "id"))
	cmd := exec.Command("git", "apply", "-")
	cmd.Dir, cmd.Stdin = recv, strings.NewReader(patch)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("applying the patch: %v: %s", err, b)
	}
	t.Setenv("VHWB_ACTOR", "agent:next")
	if c := e.js(recv, "check", id); str(c, "source_relation") != "same" || len(list(c, "files_changed_since_handoff")) != 0 || at(c, "files_changed_known") != true {
		t.Fatalf("receiver after applying the patch: %v", c)
	}
	if b, _ := os.ReadFile(filepath.Join(recv, "data.txt")); string(b) != "alpha\nbeta\n" {
		t.Fatalf("receiver's data.txt: %q", b)
	}
	run(recv, 1) // the receiver's own run fails as X2 did

	lines := runLines(t, pkg, "X2", "X3")
	if kindOf(t, lines["X2"]) != onGiven {
		t.Errorf("X2 ran on exactly what was handed over, yet:\n%s", lines["X2"])
	}
	if kindOf(t, lines["X3"]) != keptOnly || !strings.Contains(lines["X3"], "the same command on the source handed over: X2 → exit 1") {
		t.Errorf("X3 ran with a change that was not handed over, yet:\n%s", lines["X3"])
	}
	mustNotContain(t, pkg, noneOn, "because", "fixed by", "caused")

	// Nothing uncommitted handed over: the assignment means the commit
	// alone, and neither run was made on it (both had case.sh).
	t.Setenv("VHWB_ACTOR", "")
	bare := str(e.js(dir, "handoff", "W1", "--to", "agent:bare", "--budget", "100000"), "package")
	mustNotContain(t, bare, "NOT-FOR-THE-PACKAGE", "data.txt")
	mustContain(t, bare, noneOn)
	for x, l := range runLines(t, bare, "X2", "X3") {
		if kindOf(t, l) != keptOnly || strings.Contains(l, "the same command on") {
			t.Errorf("%s had uncommitted files that were not handed over, yet:\n%s", x, l)
		}
	}

	// After a commit, the runs on the earlier one are told as another source.
	write(t, filepath.Join(dir, "other.txt"), "o\n")
	git(t, dir, "add", "other.txt")
	git(t, dir, "commit", "-q", "-m", "other")
	again := []string{"handoff", "W1", "--to", "agent:c", "--budget", "100000", "--include", "case.sh"}
	later := str(e.js(dir, append(again, "--parcel", str(e.js(dir, again...), "token"))...), "package")
	if l := runLines(t, later, "X2")["X2"]; kindOf(t, l) != onOther {
		t.Errorf("X2 ran on an earlier commit, yet:\n%s", l)
	}
}

// The other side: the kept change is an unrelated note, and the run with it
// fails as the case does. It is still told that it had changes not handed
// over (that is all the workbench knows), and no difference of outcome is
// set beside it, because there is none.
func TestAKeptNoteThatChangesNothingIsNotSetBesideTheCase(t *testing.T) {
	e := newEnv(t)
	dir := e.project("sender", "x")
	write(t, filepath.Join(dir, "case.sh"), "grep -q '^fixed$' data.txt\n")
	e.run(dir, "run", "--", "sh", "case.sh") // X2
	write(t, filepath.Join(dir, "NOTES.txt"), "PRIVATE-NOTE\n")
	e.run(dir, "run", "--", "sh", "case.sh") // X3
	args := []string{"handoff", "W1", "--to", "agent:next", "--include", "case.sh"}
	pkg := str(e.js(dir, append(args, "--parcel", str(e.js(dir, args...), "token"))...), "package")
	lines := runLines(t, pkg, "X2", "X3")
	if kindOf(t, lines["X2"]) != onGiven || kindOf(t, lines["X3"]) != keptOnly || strings.Contains(lines["X3"], "the same command on") {
		t.Errorf("X2:\n%s\nX3:\n%s", lines["X2"], lines["X3"])
	}
	mustNotContain(t, pkg, "PRIVATE-NOTE", "NOTES.txt")
}

// A staged rename among the files handed over: the run made on exactly
// that source is told so.
func TestARunWithARenameHandedOverIsOnTheSourceHandedOver(t *testing.T) {
	e := newEnv(t)
	dir := e.project("sender", "x")
	git(t, dir, "mv", "data.txt", "moved.txt")
	write(t, filepath.Join(dir, "case.sh"), "test -f moved.txt\n")
	e.run(dir, "run", "--", "sh", "case.sh") // X2
	args := []string{"handoff", "W1", "--to", "agent:next", "--include", "data.txt", "--include", "moved.txt", "--include", "case.sh"}
	pkg := str(e.js(dir, append(args, "--parcel", str(e.js(dir, args...), "token"))...), "package")
	if l := runLines(t, pkg, "X2")["X2"]; kindOf(t, l) != onGiven {
		t.Errorf("X2 ran on exactly what was handed over, yet:\n%s", l)
	}
}

// runLines finds each named run's line in a package.
func runLines(t *testing.T, pkg string, ids ...string) map[string]string {
	t.Helper()
	lines := map[string]string{}
	for _, l := range strings.Split(pkg, "\n") {
		for _, x := range ids {
			if strings.HasPrefix(l, "- "+x+":") {
				lines[x] = l
			}
		}
	}
	for _, x := range ids {
		if lines[x] == "" {
			t.Fatalf("the package lists no %s run:\n%s", x, pkg)
		}
	}
	return lines
}
