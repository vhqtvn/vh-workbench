package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

// story builds a work item with a history: a first assignment and report, the
// owner's private doubts, a correction, a change of objective and evidence.
func story(e *env) string {
	dir := e.project("p", "Reduce reconnect latency")
	e.ok(dir, "handoff", "--to", "agent:first", "--purpose", "implement")                                                       // A2
	e.ok(dir, "note", "PRIVATE-DOUBT: I suspect the cache layer, but do not want to bias anyone")                               // N3
	e.ok(dir, "correct", "CORRECTION-ONE: never change the wire protocol; old clients must work")                               // N4
	e.ok(dir, "run", "--quiet", "--for", "A2", "--checks", "reconnect test", "--", "sh", "-c", "echo RAW-OUTPUT latency=120ms") // X5
	e.ok(dir, "add", "hypothesis", "--for", "A2", "INTERPRETATION-H: the delay is DNS")                                         // N6
	e.ok(dir, "report", "A2", "--status", "done", "-m", "INTERPRETATION-R: fixed by caching DNS")                               // R7
	e.ok(dir, "revise", "--reason", "REASON-TRIAL: a user trial showed reading position is lost", "Preserve reading position while following new messages")
	e.ok(dir, "add", "observation", "OBSERVED-FACT: viewport jumps to bottom when a message arrives") // N8
	e.ok(dir, "add", "decision", "DECISION-KEEP: keep the latency improvement")                       // N9
	e.ok(dir, "attach", "data.txt", "--label", "sample messages")                                     // F10
	return dir
}

func TestIndependentHandoffWithholdsNotesAndInterpretation(t *testing.T) {
	e := newEnv(t)
	dir := story(e)
	for _, purpose := range []string{"investigate", "review"} {
		pkg := str(e.js(dir, "handoff", "--to", "agent:fresh", "--purpose", purpose), "package")
		// What an independent participant must have.
		mustContain(t, pkg, "Preserve reading position while following new messages", "CORRECTION-ONE", "DECISION-KEEP",
			"OBSERVED-FACT", "X5", "data.txt", "Deliberately withheld", "1 earlier report(s), 1 hypothesis(es)")
		// What it must not inherit.
		mustNotContain(t, pkg, "PRIVATE-DOUBT", "cache layer", "INTERPRETATION-H", "INTERPRETATION-R", "caching DNS")
	}
}

func TestNoHandoffEverContainsPrivateNotes(t *testing.T) {
	e := newEnv(t)
	dir := story(e)
	for _, purpose := range []string{"implement", "debug", "investigate", "review", "continue"} {
		for _, budget := range []string{"200", "100000"} {
			pkg := str(e.js(dir, "handoff", "--to", "x", "--purpose", purpose, "--budget", budget), "package")
			mustNotContain(t, pkg, "PRIVATE-DOUBT", "cache layer")
		}
	}
	// Nor does a stored package, or anything a participant can list.
	t.Setenv("VHWB_ACTOR", "agent:x")
	mustNotContain(t, e.ok(dir, "work", "show", "--json"), "PRIVATE-DOUBT")
	mustNotContain(t, e.ok(dir, "show", "A11", "--raw"), "PRIVATE-DOUBT")
}

func TestContinuationCarriesObjectiveCorrectionsAndHistory(t *testing.T) {
	e := newEnv(t)
	dir := story(e)
	pkg := str(e.js(dir, "handoff", "--to", "local:small", "--purpose", "continue"), "package")
	mustContain(t, pkg,
		"## Objective (revision r2", "Preserve reading position while following new messages",
		"REASON-TRIAL", "r1 was: Reduce reconnect latency", // the change of direction and why
		"CORRECTION-ONE",   // verbatim owner correction
		"DECISION-KEEP",    // decisions
		"INTERPRETATION-R", // earlier work, as an attributed claim
		"answers the EARLIER objective r1", "does not by itself satisfy r2",
		"attributed claims, not verified facts",
		"X5", "vhwb show R7", "vhwb check A11", "vhwb report A11")
	// The objective comes before anything derived.
	if strings.Index(pkg, "## Objective") > strings.Index(pkg, "INTERPRETATION-R") {
		t.Fatal("earlier interpretation precedes the objective")
	}

	// Under a budget too small for anything optional, the essentials survive
	// verbatim and what was dropped is named, not silently lost.
	small := str(e.js(dir, "handoff", "--to", "local:tiny", "--purpose", "continue", "--budget", "300"), "package")
	mustContain(t, small, "Preserve reading position while following new messages", "CORRECTION-ONE", "REASON-TRIAL",
		"Left out to keep this package small", "Earlier reports", "do not assume they are empty", "vhwb report A12")
	mustNotContain(t, small, "INTERPRETATION-R")
	if len(small) >= len(pkg) {
		t.Fatal("budget had no effect")
	}

	// A correction added after a handoff reaches the participant already working.
	e.ok(dir, "correct", "CORRECTION-TWO: also keep keyboard navigation working")
	c := e.ok(dir, "check", "A11")
	mustContain(t, c, "NEW CORRECTIONS FROM THE OWNER", "CORRECTION-TWO")
	mustNotContain(t, c, "CORRECTION-ONE") // already in their package
	_, _, code := e.run(dir, "check", "A11", "--exit-code")
	if code != 3 {
		t.Fatalf("check --exit-code = %d, want 3", code)
	}
}

func TestAssignmentKeepsTheExactPackageAndObjectiveItWasGiven(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "first objective")
	given := str(e.js(dir, "handoff", "--to", "agent:a", "--brief", "only the parser"), "package")
	e.ok(dir, "revise", "--reason", "changed my mind", "second objective")
	e.ok(dir, "correct", "a later correction")

	// The stored package is what was handed over, not a re-rendering.
	if got := e.ok(dir, "show", "A2", "--raw"); got != given {
		t.Fatal("the stored package differs from what was handed over")
	}
	mustContain(t, given, "first objective", "only the parser")
	mustNotContain(t, given, "second objective", "a later correction")
	a := e.js(dir, "show", "A2")
	if num(a, "assignment", "intent_rev") != 1 {
		t.Fatal("the assignment's objective revision was rewritten")
	}
	// The participant learns of the change through check.
	c := e.js(dir, "check", "A2")
	if c["objective_changed"] != true || str(c, "current_objective", "text") != "second objective" || str(c, "revisions_since", 0, "reason") != "changed my mind" {
		t.Fatalf("check does not report the revision: %v", c)
	}
	// A new handoff is for the new objective.
	if num(e.js(dir, "handoff", "--to", "agent:b"), "assignment", "intent_rev") != 2 {
		t.Fatal("new assignment not pinned to the current objective")
	}
}

func TestDebugHandoffCarriesFailingOutput(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "make the check pass")
	write(t, filepath.Join(dir, "case.txt"), "input case\n")
	e.run(dir, "run", "--quiet", "--checks", "case passes", "--input", "case.txt", "--", "sh", "-c", "echo 'assertion failed: got 3 want 4'; exit 1")
	pkg := str(e.js(dir, "handoff", "--to", "a", "--purpose", "debug"), "package")
	mustContain(t, pkg, "exit 1", "assertion failed: got 3 want 4", "meant to check: case passes", "input case.txt sha256:")
}

func TestFocusAndSimplePath(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "first")
	e.ok(dir, "work", "create", "second", "--no-focus")
	// Commands without a work id go to the focus.
	e.ok(dir, "note", "about the first")
	if n := len(list(e.js(dir, "work", "show", "W1"), "private_notes")); n != 1 {
		t.Fatalf("note went elsewhere (%d on W1)", n)
	}
	e.ok(dir, "work", "focus", "w2") // lower case is accepted
	e.ok(dir, "note", "about the second")
	if n := len(list(e.js(dir, "work", "show", "W2"), "private_notes")); n != 1 {
		t.Fatalf("focus not honoured (%d on W2)", n)
	}
	// Closing is the owner's statement, with what actually came of it.
	e.ok(dir, "work", "close", "W2", "-m", "shipped; reading position holds in a real trial")
	mustNotContain(t, e.ok(dir, "work", "list"), "W2")
	mustContain(t, e.ok(dir, "work", "list", "--all"), "W2", "closed")

	// The simple path: a work item used with no assignment, no handoff, no report.
	e.ok(dir, "run", "--quiet", "W1", "--", "true")
	v := e.js(dir, "work", "show", "W1")
	if len(list(v, "assignments")) != 0 || len(list(v, "executions")) != 1 || len(list(v, "attention")) != 0 {
		t.Fatalf("simple use left obligations behind: %v", v["attention"])
	}
}

func TestSeenMarker(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "x")
	e.ok(dir, "add", "observation", "old")
	e.ok(dir, "work", "seen")
	e.ok(dir, "add", "observation", "fresh one")
	e.ok(dir, "revise", "--reason", "r", "y")
	v := e.js(dir, "work", "show")
	got := map[string]bool{}
	for _, id := range list(v, "new_since_seen") {
		got[id.(string)] = true
	}
	if !got["N3"] || !got["r2"] || got["N2"] {
		t.Fatalf("new since seen = %v", v["new_since_seen"])
	}
}
