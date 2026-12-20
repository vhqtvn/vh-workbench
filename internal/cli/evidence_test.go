package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vhqtvn/vh-workbench/internal/store"
)

func TestRunRecordsWhatActuallyHappened(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "x")
	e.ok(dir, "handoff", "--to", "agent:a")

	// A real tool against an identified input.
	out, _, code := e.run(dir, "run", "--for", "A2", "--checks", "data mentions beta", "--input", "data.txt", "--", "grep", "-n", "beta", "data.txt")
	if code != 0 || !strings.Contains(out, "2:beta") {
		t.Fatalf("exit %d, output %q", code, out)
	}
	x := e.js(dir, "show", "X3")
	ex := x["execution"]
	if str(ex, "state") != "finished" || num(ex, "exit_code") != 0 || str(x, "output") != "2:beta\n" {
		t.Fatalf("execution record wrong: %v", x)
	}
	if str(ex, "actor") != "agent:a" || str(ex, "assignment_id") != "A2" || str(ex, "criterion") != "data mentions beta" {
		t.Fatalf("attribution wrong: %v", ex)
	}
	if str(ex, "source", "head") != git(t, dir, "rev-parse", "HEAD") {
		t.Fatal("source revision not recorded with the execution")
	}
	if str(ex, "inputs", 0, "path") != "data.txt" || len(str(ex, "inputs", 0, "sha256")) != 64 {
		t.Fatalf("input not identified: %v", at(ex, "inputs"))
	}

	// A failing command: the real exit status is propagated and recorded.
	_, _, code = e.run(dir, "run", "--", "sh", "-c", "echo to-stdout; echo to-stderr >&2; exit 7")
	if code != 7 {
		t.Fatalf("exit status %d, want 7", code)
	}
	x = e.js(dir, "show", "X4")
	if num(x, "execution", "exit_code") != 7 || !strings.Contains(str(x, "output"), "to-stdout") || !strings.Contains(str(x, "output"), "to-stderr") {
		t.Fatalf("failure not recorded faithfully: %v", x)
	}
	mustContain(t, e.ok(dir, "work", "show"), "X3  exit 0", "X4  exit 7")

	// Evidence is tied to the source it was produced from.
	write(t, filepath.Join(dir, "data.txt"), "alpha\n")
	v := e.js(dir, "work", "show")
	if at(v, "executions", 0, "source_unchanged_since") != false {
		t.Fatal("evidence still looks current after the source changed")
	}
	mustContain(t, e.ok(dir, "work", "show"), "on EARLIER SOURCE: 2 run(s)", "changed since: data.txt")

	// A missing input means nothing runs and nothing is recorded.
	e.fails(1, dir, "run", "--input", "nope.txt", "--", "true")
	if n := len(list(e.js(dir, "work", "show"), "executions")); n != 2 {
		t.Fatalf("%d executions, want 2", n)
	}
}

// Runs against the source as it is now lead ESTABLISHED in full; runs made
// against earlier source stay visible, one line each, in a separate block.
func TestEarlierSourceEvidenceIsCompactAndSeparate(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "x")
	e.ok(dir, "run", "--checks", "old data has beta", "--", "grep", "-c", "beta", "data.txt") // X2
	e.ok(dir, "run", "--", "true")                                                            // X3

	// Before the source changes nothing is set apart.
	mustNotContain(t, e.ok(dir, "work", "show"), "EARLIER SOURCE", "no finished run against the source as it is now")

	// The source changes: nothing established is about the current source.
	write(t, filepath.Join(dir, "data.txt"), "alpha\nbeta\ngamma\n")
	text := e.ok(dir, "work", "show")
	mustContain(t, text, "no finished run against the source as it is now", "EARLIER SOURCE: 2 run(s)")

	e.ok(dir, "run", "--checks", "new data has gamma", "--", "grep", "-c", "gamma", "data.txt") // X4
	e.ok(dir, "add", "decision", "ship it")
	before := e.js(dir, "work", "show")
	text = e.ok(dir, "work", "show")
	mustNotContain(t, text, "no finished run against the source as it is now")
	est := text[strings.Index(text, "ESTABLISHED"):]
	if i := strings.Index(est[1:], "\n\n"); i >= 0 {
		est = est[:i+1]
	}
	sep := strings.Index(est, "EARLIER SOURCE: 2 run(s)")
	if sep < 0 {
		t.Fatalf("no separate block for earlier-source runs in:\n%s", est)
	}
	now, old := est[:sep], est[sep:]
	// Current evidence comes first, in full, with the owner's decision.
	mustContain(t, now, "X4  exit 0", "meant to check: new data has gamma", "source unchanged since", "ship it")
	mustNotContain(t, now, "X2", "X3")
	// Earlier evidence is still there, attributed to its source, one line per run.
	mustNotContain(t, old, "X4", "source unchanged since")
	for _, id := range []string{"X2", "X3"} {
		n := 0
		for _, l := range strings.Split(old, "\n") {
			if strings.Contains(l, id+"  exit 0") {
				n++
				if !strings.Contains(l, "r1, was ") {
					t.Fatalf("%s does not say which source it ran against: %q", id, l)
				}
			}
		}
		if n != 1 {
			t.Fatalf("%s appears on %d lines of the earlier-source block, want 1:\n%s", id, n, old)
		}
	}
	mustContain(t, old, "meant to check: old data has beta")
	// ... each followed by the files that differ from the source as it is now.
	if got := len(strings.Split(strings.TrimSpace(old), "\n")); got != 5 || strings.Count(old, "changed since: data.txt") != 2 {
		t.Fatalf("earlier-source block is %d lines, want a heading and 2 runs with their changed files:\n%s", got, old)
	}
	if got := list(e.js(dir, "work", "show"), "executions", 0, "changed_since"); len(got) != 1 || got[0] != "data.txt" {
		t.Fatalf("changed_since = %v, want [data.txt]", got)
	}

	// The JSON view is untouched: same executions, same order, same flags.
	after := e.js(dir, "work", "show")
	for i, want := range []bool{false, false, true} {
		if at(after, "executions", i, "source_unchanged_since") != want || str(at(after, "executions", i), "id") != str(at(before, "executions", i), "id") {
			t.Fatalf("execution %d changed in JSON: %v", i, at(after, "executions", i))
		}
	}
}

func TestUnavailableToolDoesNotDestroyWork(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "important objective")
	e.ok(dir, "note", "keep me")
	_, errOut, code := e.run(dir, "run", "--", "definitely-not-an-installed-runtime-xyz", "--model", "big")
	if code != 127 || !strings.Contains(errOut, "could not start") {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	x := e.js(dir, "show", "X3")
	if num(x, "execution", "exit_code") != 127 || !strings.Contains(str(x, "output"), "could not start") {
		t.Fatalf("failed start not recorded: %v", x)
	}
	mustContain(t, e.ok(dir, "work", "show"), "important objective", "keep me", "exit 127")
	// Found but not executable is another case, with another thing to do:
	// recorded as a shell reports it, 126.
	write(t, filepath.Join(dir, "noexec.sh"), "#!/bin/sh\nexit 0\n")
	os.Chmod(filepath.Join(dir, "noexec.sh"), 0o644)
	if _, errOut, code := e.run(dir, "run", "--", "./noexec.sh"); code != 126 || !strings.Contains(errOut, "permission denied") {
		t.Fatalf("a script that is not executable: exit %d, stderr %q", code, errOut)
	}

	// Without git on PATH the work is still readable and usable.
	t.Setenv("PATH", t.TempDir())
	mustContain(t, e.ok(dir, "status"), "git is not available")
	mustContain(t, e.ok(dir, "work", "show"), "important objective", "source now: no git")
	e.ok(dir, "note", "written while git was unavailable")
	mustContain(t, e.ok(dir, "doctor"), "warn  git")
}

func TestMissingAcknowledgmentIsUnknownNotFailure(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "x")
	s, _ := projectStore(t, e, dir)
	// What the store holds if the workbench process dies at each stage.
	req, err := s.RequestExecution(store.Execution{WorkID: "W1", Argv: []string{"deploy", "--prod"}, Cwd: dir, Actor: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	started, _ := s.RequestExecution(store.Execution{WorkID: "W1", Argv: []string{"migrate"}, Cwd: dir, Actor: "owner"})
	s.StartExecution(started.ID)
	s.Close()

	v := e.js(dir, "work", "show")
	for i, want := range []string{"requested, never confirmed started", "started, no completion recorded"} {
		x := at(v, "executions", i)
		if at(x, "exit_code") != nil || !strings.Contains(str(x, "outcome"), "outcome unknown") || !strings.Contains(str(x, "outcome"), want) {
			t.Fatalf("execution %d: %v", i, x)
		}
	}
	text := e.ok(dir, "work", "show")
	mustContain(t, text, req.ID, started.ID, "may or may not have taken effect; it was not retried")
	// Unknown is neither established nor failed.
	est := text[strings.Index(text, "MAY NEED YOU"):]
	if i := strings.Index(est, "ESTABLISHED"); i >= 0 && strings.Contains(est[i:strings.Index(est, "OPEN / UNCERTAIN")], req.ID) {
		t.Fatal("an unacknowledged execution is listed as established")
	}
	mustNotContain(t, text, "exit 1", "failed")
	mustContain(t, e.ok(dir, "doctor"), "2 execution(s) have no recorded completion")
	if n := len(list(e.js(dir, "work", "show"), "executions")); n != 2 {
		t.Fatalf("something re-ran: %d executions", n)
	}
}

func TestMissingSourceAndArtifactAreVisible(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "x")
	write(t, filepath.Join(dir, "trace.log"), "line 1\n")
	write(t, filepath.Join(dir, "kept.log"), "snapshot me\n")
	e.ok(dir, "attach", "trace.log", "--label", "a trace")       // F2 by reference
	e.ok(dir, "attach", "kept.log", "--copy")                    // F3 snapshot
	e.ok(dir, "attach", "https://example.invalid/doc")           // F4 url
	e.ok(dir, "run", "--quiet", "--", "sh", "-c", "echo output") // X5
	mustContain(t, e.ok(dir, "show", "F2"), "line 1")

	// Referenced file changes, then disappears.
	write(t, filepath.Join(dir, "trace.log"), "edited\n")
	if got := str(e.js(dir, "show", "F2"), "state"); got != "changed" {
		t.Fatalf("state %q, want changed", got)
	}
	os.Remove(filepath.Join(dir, "trace.log"))
	os.Remove(filepath.Join(dir, "kept.log"))
	mustContain(t, e.ok(dir, "show", "F2"), "[missing]", "no longer there", "hash are kept")
	e.fails(1, dir, "show", "F2", "--raw")
	// The snapshot survives the loss of its original.
	if got := e.ok(dir, "show", "F3", "--raw"); got != "snapshot me\n" {
		t.Fatalf("snapshot content %q", got)
	}
	mustContain(t, attention(e, dir), "F2: trace.log is missing")
	mustContain(t, e.ok(dir, "work", "show"), "F2  file     MISSING", "F3  artifact stored", "F4  url      UNVERIFIED")

	// The artifact store loses blobs: records stay, the loss is named.
	id := str(e.js(dir, "status"), "project", "id")
	os.RemoveAll(filepath.Join(e.home, "projects", id, "artifacts"))
	mustContain(t, e.ok(dir, "show", "X5"), "exit 0", "captured output is missing")
	e.fails(1, dir, "show", "X5", "--raw")
	mustContain(t, attention(e, dir), "X5: captured output is missing", "F3")
	x := e.js(dir, "work", "show")
	if num(x, "executions", 0, "exit_code") != 0 || at(x, "executions", 0, "output_missing") != true {
		t.Fatalf("execution record lost with its output: %v", at(x, "executions", 0))
	}
	out, _, _ := e.run(dir, "doctor")
	mustContain(t, out, "stored artifact(s) are missing")
}

func TestToolDisappearingLeavesArtifactsReadable(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "x")
	tool := filepath.Join(dir, "inspect.sh")
	write(t, tool, "#!/bin/sh\necho \"inspected $1: $(wc -l < \"$1\") lines\"\n")
	os.Chmod(tool, 0o755)
	e.ok(dir, "run", "--quiet", "--input", "data.txt", "--", "./inspect.sh", "data.txt")
	os.Remove(tool)
	mustContain(t, e.ok(dir, "show", "X2"), "inspected data.txt", "./inspect.sh data.txt")
}
