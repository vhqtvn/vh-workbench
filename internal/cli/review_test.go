package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Findings of an independent review of this series, each from its
// reproduction.
func TestReviewIndependenceHasNoSideDoor(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "objective")
	e.ok(dir, "run", "--", "echo", "x")                                                         // X2
	e.ok(dir, "add", "proposal", "PROPOSALBODY change the parser")                              // N3
	e.ok(dir, "handoff", "--to", "agent:a", "--purpose", "implement")                           // A4
	e.ok(dir, "report", "A4", "--as", "agent:a", "--status", "done", "-m", "REPORTBODY parser") // R5
	e.ok(dir, "add", "hypothesis", "--as", "agent:a", "--for", "A4", "--re", "X2", "HYPOBODY")  // N6
	e.ok(dir, "handoff", "--to", "agent:d", "--purpose", "continue")                            // A7, carries R5
	e.ok(dir, "handoff", "--to", "agent:c", "--purpose", "review")                              // A8
	e.ok(dir, "run", "--", "echo", "y")                                                         // X9
	t.Setenv("VHWB_ACTOR", "agent:c")
	leak := func(where, s string) {
		t.Helper()
		for _, w := range []string{"PROPOSALBODY", "REPORTBODY", "HYPOBODY"} {
			if strings.Contains(s, w) {
				t.Fatalf("%s shows %s:\n%s", where, w, s)
			}
		}
	}
	// 1: another participant's package.
	mustContain(t, e.fails(1, dir, "show", "A7", "--raw"), "withheld")
	mustContain(t, e.fails(1, dir, "show", "A4"), "withheld")
	leak("own package", e.ok(dir, "show", "A8", "--raw"))
	// 2: compare's "recorded about".
	leak("compare", e.ok(dir, "compare", "X2", "X9"))
	// 3: status JSON attention.
	b, _ := json.Marshal(e.js(dir, "status"))
	leak("status --json", string(b))
	leak("work list --json", e.ok(dir, "work", "list", "--json"))
	// 12: find stops withholding once the reviewer has reported.
	leak("find", e.ok(dir, "find", "--work", "parser"))
	e.ok(dir, "report", "A8", "--status", "done", "-m", "mine")
	mustContain(t, e.ok(dir, "find", "--work", "parser"), "REPORTBODY")
}

func TestReviewTryCannotLeakThroughDerivedRecords(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "objective")
	e.ok(dir, "run", "--private", "--", "echo", "SECRET2") // X2
	// 5a: a run reading the try is itself private.
	_, errb, _ := e.run(dir, "run", "--stdin-from", "X2", "--", "cat") // X3
	mustContain(t, errb, "this run is private too")
	// 5b: a public entry about the try is refused; a note is fine.
	mustContain(t, e.fails(1, dir, "add", "observation", "--re", "X2", "seen"), "private try", "note --re X2")
	e.ok(dir, "note", "--re", "X2", "my reading")
	t.Setenv("VHWB_ACTOR", "agent:a")
	mustContain(t, e.fails(1, dir, "show", "X3"), "not found")
	out := e.ok(dir, "work", "show")
	if strings.Contains(out, "SECRET2") || strings.Contains(out, "X2") || strings.Contains(out, "X3") {
		t.Fatalf("participant view shows the try:\n%s", out)
	}
}

// 4: on earlier source, the text still carries the earlier-objective mark,
// the share and the owner's reading.
func TestReviewEarlierSourceRunsKeepTheirNotes(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "objective")
	e.ok(dir, "run", "--", "echo", "x") // X2
	e.ok(dir, "revise", "--base", "1", "--reason", "r", "objective two")
	e.ok(dir, "add", "observation", "--re", "X2", "OBSABOUTX2")
	write(t, filepath.Join(dir, "data.txt"), "changed\n")
	out := e.ok(dir, "work", "show")
	mustContain(t, out, "on EARLIER SOURCE", "made under an EARLIER objective (now r2)", "OBSABOUTX2")
}

// 6: new records do not push the first ones out of the continuity sample.
func TestReviewContinuityWarningSurvivesManyNewRecords(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "reader")
	e.ok(dir, "run", "--", "true")
	os.Rename(dir, dir+"-old")
	write(t, filepath.Join(dir, "other.txt"), "another\n")
	git(t, dir, "init", "-q", "-b", "main")
	for i := 0; i < 10; i++ {
		write(t, filepath.Join(dir, "other.txt"), strings.Repeat("x", i+1))
		git(t, dir, "add", ".")
		git(t, dir, "commit", "-q", "-m", "c")
		e.ok(dir, "run", "--", "true")
	}
	mustContain(t, e.ok(dir, "status"), "WARNING", "are not in the repository there now")
}

// 8 and 9: doctor checks patches; corrupt output is not "complete".
func TestReviewDoctorChecksPatchesAndJSONSaysOutputIsUnusable(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "objective")
	write(t, filepath.Join(dir, "data.txt"), "dirty\n")
	pre := e.js(dir, "handoff", "--to", "agent:a", "--include", "data.txt")
	a := e.js(dir, "handoff", "--to", "agent:a", "--include", "data.txt", "--parcel", str(pre, "digest")[:16])
	patch := str(a, "assignment", "patch_sha")
	if patch == "" {
		t.Fatal("no patch kept")
	}
	os.WriteFile(e.blobPath(dir, patch), []byte("garbage"), 0o600)
	out, errb, code := e.run(dir, "doctor")
	if code != 1 {
		t.Fatalf("doctor exit %d", code)
	}
	mustContain(t, out+errb, "A2", "corrupt")

	e.ok(dir, "run", "--", "echo", "out")
	x := e.js(dir, "show", "X3")
	os.WriteFile(e.blobPath(dir, str(x, "execution", "output_sha")), []byte("zzzz"), 0o600)
	v := e.js(dir, "show", "X3")
	if at(v, "output_complete") != false || str(v, "output_error") == "" {
		t.Fatalf("corrupt output JSON: %v", v)
	}
}

// 10: the never-cut "withheld" note counts as mandatory, not optional.
func TestReviewWithheldNoteIsNotOptional(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "objective")
	e.ok(dir, "handoff", "--to", "agent:a")
	e.ok(dir, "report", "A2", "--as", "agent:a", "--status", "done", "-m", "x")
	v := e.js(dir, "handoff", "--to", "agent:r", "--purpose", "review", "--budget", "3000")
	if inc := at(v, "manifest", "included").([]any); len(inc) == 0 && at(v, "manifest", "optional").(float64) != 0 {
		t.Fatalf("manifest: %v", v["manifest"])
	}
}
