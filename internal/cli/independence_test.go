package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

// Reproduces an investigation of 311499a: an independent reviewer whose
// package withheld an earlier report found the work with find, ran the
// suggested `vhwb work show W1` and read the report. Here every suggestion
// is followed literally, in text and JSON, and none leads to the report.
func TestSuggestedPathsKeepAReviewIndependent(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "reader")
	e.ok(dir, "handoff", "--to", "first")
	e.ok(dir, "report", "A2", "--as", "first", "--status", "done", "-m", "amberonly conclusion")
	e.ok(dir, "add", "hypothesis", "--as", "first", "--for", "A2", "amberhypothesis")
	e.ok(dir, "handoff", "--to", "other", "--purpose", "review")
	t.Setenv("VHWB_ACTOR", "other")
	leaks := func(where, s string) {
		t.Helper()
		if strings.Contains(s, "amberonly") || strings.Contains(s, "amberhypothesis") {
			t.Fatalf("%s shows the withheld conclusion:\n%s", where, s)
		}
	}

	// find: text and JSON point at the assignment, not the whole work.
	out := e.ok(dir, "find", "--work", "reader")
	mustContain(t, out, "vhwb show A5 --raw (your assignment on W1)")
	leaks("find", out)
	v := e.js(dir, "find", "--work", "--for", "A5", "reader")
	b, _ := json.Marshal(v)
	if !strings.Contains(string(b), "vhwb show A5 --raw") {
		t.Fatalf("find --json suggests: %s", b)
	}
	// Follow every suggested command of every result.
	for _, r := range at(v, "results").([]any) {
		open, _ := r.(map[string]any)["open"].(string)
		for _, cmd := range strings.Split(open, ", then ") {
			args := strings.Fields(strings.TrimPrefix(cmd, "vhwb "))
			if i := strings.Index(cmd, " ("); i > 0 {
				args = strings.Fields(strings.TrimPrefix(cmd[:i], "vhwb "))
			}
			o, errb, _ := e.run(dir, args...)
			leaks("following "+cmd, o+errb)
		}
	}

	// The views a participant may open anyway.
	out = e.ok(dir, "work", "show", "W1")
	mustContain(t, out, "WITHHELD for your independent A5: 1 earlier report(s), 1 hypothesis(es)")
	leaks("work show", out)
	leaks("work show --as other", e.ok(dir, "work", "show", "W1", "--as", "other"))
	ws := e.js(dir, "work", "show", "W1")
	b, _ = json.Marshal(ws)
	leaks("work show --json", string(b))
	if at(ws, "withheld", "for_assignment") != "A5" {
		t.Fatalf("JSON does not say what was withheld: %v", ws["withheld"])
	}
	mustContain(t, e.fails(1, dir, "show", "R3"), "withheld from you while A5 (review) is open")
	mustContain(t, e.fails(1, dir, "show", "N4"), "withheld")
	// The retrieval command the package names, at a small budget.
	pkg := e.ok(dir, "show", "A5", "--raw")
	leaks("package", pkg)
	small := e.ok(dir, "handoff", "--to", "other2", "--purpose", "review", "--budget", "1500")
	leaks("small package", small)
	t.Setenv("VHWB_ACTOR", "other2")
	leaks("package retrieval", e.ok(dir, "work", "show", "W1", "--json"))
	t.Setenv("VHWB_ACTOR", "other")
	leaks("guide", e.ok(dir, "guide"))

	// After reporting, the reviewer may read everything.
	e.ok(dir, "report", "A5", "--status", "done", "-m", "my own view")
	mustContain(t, e.ok(dir, "work", "show", "W1"), "amberonly")
	mustContain(t, e.ok(dir, "show", "R3"), "amberonly")

	// The owner's view never withheld anything.
	t.Setenv("VHWB_ACTOR", "")
	mustContain(t, e.ok(dir, "work", "show", "W1"), "amberonly", "amberhypothesis")
}

// Reproduces an investigation of 311499a: with A2 (review on W1) open and
// the focus moved to W3, guide offered `handoff --to "$VHWB_ACTOR" --purpose
// continue`; running it created a new assignment on W3 and left A2 waiting.
func TestGuideResumesTheOpenAssignmentNotTheFocus(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "reader")
	e.ok(dir, "handoff", "--to", "lab", "--purpose", "review")
	e.ok(dir, "work", "create", "billing")
	t.Setenv("VHWB_ACTOR", "lab")

	out := e.ok(dir, "guide")
	mustContain(t, out, "A2 (review on W1 \"reader\")", "vhwb show A2 --raw", "rather than starting a new assignment")
	if strings.Contains(out, "--purpose continue") {
		t.Fatalf("guide offers a new assignment while A2 is open:\n%s", out)
	}
	g := e.js(dir, "guide")
	if at(g, "state", "your_assignments", 0, "work_id") != "W1" {
		t.Fatalf("guide JSON: %v", g["state"])
	}

	// Two open assignments: both are named with work and purpose; none chosen.
	t.Setenv("VHWB_ACTOR", "")
	e.ok(dir, "handoff", "W3", "--to", "lab", "--purpose", "implement")
	t.Setenv("VHWB_ACTOR", "lab")
	out = e.ok(dir, "guide")
	mustContain(t, out, "2 open assignments", "A2 (review on W1", "A4 (implement on W3", "does not choose")

	// Withdrawn: nothing open, so a new assignment is offered — on a named work.
	t.Setenv("VHWB_ACTOR", "")
	e.ok(dir, "withdraw", "A2")
	e.ok(dir, "withdraw", "A4")
	t.Setenv("VHWB_ACTOR", "lab")
	out = e.ok(dir, "guide")
	mustContain(t, out, "vhwb handoff W3 --to", "NEW assignment on W3")
}
