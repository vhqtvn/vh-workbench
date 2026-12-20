package cli

import (
	"path/filepath"
	"slices"
	"testing"
)

// No run's output enters a package, a debug package included. The source a
// run was on cannot say what it printed: an earlier version of the file
// handed over printed its own words; a run on exactly the files handed over
// read the index, which is not handed over. Each line points at the record
// instead, which the receiver reads as any run they may read, and the
// sender is told, before confirming and after, which runs had content that
// is not handed over.
func TestAPackageQuotesNoRunsOutput(t *testing.T) {
	e := newEnv(t)
	dir := e.project("sender", "x")
	write(t, filepath.Join(dir, "case.sh"), "echo EARLIER-VERSION-$((1+1))\nexit 1\n")
	e.run(dir, "run", "--", "sh", "case.sh") // X2
	write(t, filepath.Join(dir, "case.sh"), "echo HANDED-OVER-$((1+1))\ngit show :data.txt\nexit 1\n")
	write(t, filepath.Join(dir, "data.txt"), "INDEX-ONLY-732\n")
	git(t, dir, "add", "data.txt")
	write(t, filepath.Join(dir, "data.txt"), "chosen\n")
	e.run(dir, "run", "--", "sh", "case.sh") // X3
	mustContain(t, e.ok(dir, "show", "X3", "--raw"), "HANDED-OVER-2", "INDEX-ONLY-732")

	args := []string{"handoff", "W1", "--to", "agent:next", "--purpose", "debug", "--budget", "100000", "--include", "case.sh", "--include", "data.txt"}
	mustContain(t, e.ok(dir, args...), "X2 ran with uncommitted content that would not be handed over")
	sent := e.js(dir, append(args, "--parcel", str(e.js(dir, args...), "token"))...)
	pkg := str(sent, "package")
	mustNotContain(t, pkg+e.ok(dir, "show", str(sent, "assignment", "id"), "--patch"), "EARLIER-VERSION", "HANDED-OVER-2", "INDEX-ONLY-732")
	mustContain(t, pkg, "output: `vhwb show X2`", "output: `vhwb show X3`")
	l := runLines(t, pkg, "X2", "X3")
	if kindOf(t, l["X2"]) != onOther || kindOf(t, l["X3"]) != onGiven {
		t.Fatalf("X2:\n%s\nX3:\n%s", l["X2"], l["X3"])
	}
	var warned []string
	for _, x := range list(sent, "runs_with_kept_changes") {
		warned = append(warned, x.(string))
	}
	if !slices.Equal(warned, []string{"X2"}) {
		t.Fatalf("runs the sender is told about: %v", warned)
	}
}

// The token binds the files, commit, work item, objective revision,
// receiver, purpose and brief; the package is written when it is confirmed.
// A run recorded between preview and confirmation stops nothing: it is
// listed like any run, and nothing of its output comes with it.
func TestARunAddedAfterThePreviewDoesNotStopTheHandoff(t *testing.T) {
	e := newEnv(t)
	dir := e.project("sender", "x")
	write(t, filepath.Join(dir, "case.sh"), "exit 1\n")
	args := []string{"handoff", "W1", "--to", "agent:next", "--purpose", "debug", "--include", "case.sh"}
	pre := e.ok(dir, args...)
	mustContain(t, pre, "binds, once, the patch above and the commit, work item, objective revision, receiver, purpose and brief", "The rest of the package is written when you confirm")
	tok := str(e.js(dir, args...), "token")
	e.run(dir, "run", "--", "sh", "-c", "echo ADDED-AFTER-$((1+1)); exit 1") // X2
	pkg := str(e.js(dir, append(args, "--parcel", tok)...), "package")
	runLines(t, pkg, "X2")
	mustNotContain(t, pkg, "ADDED-AFTER-2")
}
