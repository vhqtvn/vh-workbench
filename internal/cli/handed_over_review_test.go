package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/vhqtvn/vh-workbench/internal/gitx"
	"github.com/vhqtvn/vh-workbench/internal/store"
)

// handOver makes a confirmed handoff of the named files and returns the package.
func handOver(e *env, dir, to, purpose string, files ...string) string {
	e.t.Helper()
	args := []string{"handoff", "W1", "--to", to, "--purpose", purpose, "--budget", "100000"}
	for _, f := range files {
		args = append(args, "--include", f)
	}
	return str(e.js(dir, append(args, "--parcel", str(e.js(dir, args...), "digest"))...), "package")
}

// A debug package carries the tail of each failed run's output. A run made
// with a change kept back can print that change; its line says it had
// changes not handed over, yet its output tail hands their content (here,
// and a file's name in a real failure message) to the receiver.
func TestAKeptChangeDoesNotArriveInAFailedRunsOutputTail(t *testing.T) {
	e := newEnv(t)
	dir := e.project("sender", "x")
	write(t, filepath.Join(dir, "case.sh"), "cat data.txt; grep -q '^fixed$' data.txt\n")
	e.run(dir, "run", "--", "sh", "case.sh") // X2: on what is handed over, fails
	write(t, filepath.Join(dir, "data.txt"), "almost KEPT-CONTENT\n")
	e.run(dir, "run", "--", "sh", "case.sh") // X3: with the kept change, still fails
	pkg := handOver(e, dir, "agent:next", "debug", "case.sh")
	if l := runLines(t, pkg, "X3")["X3"]; kindOf(t, l) != keptOnly {
		t.Fatalf("X3:\n%s", l)
	}
	mustNotContain(t, pkg, "KEPT-CONTENT")
	mustContain(t, pkg, "its output is not quoted here")
	// The run on what is handed over keeps its tail: the receiver can use it.
	if !strings.Contains(pkg, "alpha\n  beta") {
		t.Errorf("X2's output tail is missing:\n%s", pkg)
	}
	// The sender is told the record itself stays readable.
	args := []string{"handoff", "W1", "--to", "agent:other", "--purpose", "debug", "--include", "case.sh"}
	_, errb, _ := e.run(dir, append(args, "--parcel", str(e.js(dir, args...), "digest"))...)
	mustContain(t, errb, "X3 ran with uncommitted changes that are not handed over", "agent:other can read each run's recorded output (vhwb show X3)")
}

// The same argv is not the same command when each run read a different
// recorded output on stdin: the difference of outcome is the input's, and
// setting the runs side by side as "the same command" points at the kept
// changes instead.
func TestRunsFedDifferentInputsAreNotTheSameCommand(t *testing.T) {
	e := newEnv(t)
	dir := e.project("sender", "x")
	e.ok(dir, "run", "--", "printf", "nope")  // X2
	e.ok(dir, "run", "--", "printf", "fixed") // X3
	write(t, filepath.Join(dir, "case.sh"), "true\n")
	e.run(dir, "run", "--stdin-from", "X2", "--", "grep", "-q", "fixed") // X4: on what is handed over, exit 1
	write(t, filepath.Join(dir, "NOTES.txt"), "unrelated\n")
	e.run(dir, "run", "--stdin-from", "X3", "--", "grep", "-q", "fixed") // X5: kept note, exit 0
	pkg := handOver(e, dir, "agent:next", "debug", "case.sh")
	l := runLines(t, pkg, "X4", "X5")
	if kindOf(t, l["X4"]) != onGiven || kindOf(t, l["X5"]) != keptOnly {
		t.Fatalf("X4:\n%s\nX5:\n%s", l["X4"], l["X5"])
	}
	if strings.Contains(l["X5"], "the same command on the source handed over") {
		t.Errorf("X5 read X3's output, X4 read X2's; yet:\n%s", l["X5"])
	}
}

// A run on the source handed over that never finished has no outcome to
// differ from. Set beside a passing run with kept changes it reads as the
// case not passing there, though a finished run on that source (X2) had the
// very same outcome: the latest differing run is chosen, whatever it is.
func TestAnUnfinishedRunIsNotADifferentOutcome(t *testing.T) {
	e := newEnv(t)
	dir := e.project("sender", "x")
	write(t, filepath.Join(dir, "case.sh"), "true\n")
	e.ok(dir, "run", "--", "sh", "case.sh") // X2: records the cwd as vhwb does
	x2 := at(e.js(dir, "work", "show"), "executions", 0)
	src, err := gitx.Take(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := projectStore(t, e, dir)
	u, err := s.RequestExecution(store.Execution{WorkID: "W1", Argv: []string{"sh", "case.sh"}, Cwd: str(x2, "cwd"), Actor: "owner", Source: src, IntentRev: 1})
	if err != nil {
		t.Fatal(err)
	}
	s.StartExecution(u.ID)
	s.Close()
	write(t, filepath.Join(dir, "NOTES.txt"), "unrelated\n")
	e.ok(dir, "run", "--", "sh", "case.sh") // with a kept note, exit 0
	pkg := handOver(e, dir, "agent:next", "debug", "case.sh")
	if strings.Contains(pkg, "the same command on the source handed over: "+u.ID+" → outcome unknown") {
		t.Errorf("an unfinished run is set beside a passing one as a differing outcome:\n%s", pkg)
	}
}

// Kinds the merged tests do not pin: a run whose handed-over file had other
// content, or that lacked one, is on another source even when it also had
// kept changes; a run that had only some of the files handed over is not on
// the source handed over.
func TestARunWithOtherContentOfAHandedOverFileIsAnotherSource(t *testing.T) {
	e := newEnv(t)
	dir := e.project("sender", "x")
	write(t, filepath.Join(dir, "NOTES.txt"), "kept\n")
	e.run(dir, "run", "--", "sh", "-c", "true") // X2: kept note, no case.sh yet
	write(t, filepath.Join(dir, "case.sh"), "exit 1\n")
	e.run(dir, "run", "--", "sh", "case.sh") // X3: kept note, case.sh as it was
	write(t, filepath.Join(dir, "case.sh"), "exit 0\n")
	write(t, filepath.Join(dir, "b.sh"), "b\n")
	pkg := handOver(e, dir, "agent:next", "debug", "case.sh", "b.sh")
	l := runLines(t, pkg, "X2", "X3")
	for _, x := range []string{"X2", "X3"} {
		if kindOf(t, l[x]) != onOther {
			t.Errorf("%s did not have the files handed over as they are, yet:\n%s", x, l[x])
		}
	}

	// Only one of two files handed over, nothing kept: not the source handed over.
	e2 := newEnv(t)
	d2 := e2.project("sender", "x")
	write(t, filepath.Join(d2, "case.sh"), "true\n")
	e2.run(d2, "run", "--", "sh", "case.sh") // X2
	write(t, filepath.Join(d2, "b.sh"), "b\n")
	pkg2 := handOver(e2, d2, "agent:next", "debug", "case.sh", "b.sh")
	if k := kindOf(t, runLines(t, pkg2, "X2")["X2"]); k == onGiven {
		t.Errorf("X2 lacked b.sh, yet it is told as on the source handed over")
	}
}
