package cli

import (
	"path/filepath"
	"strconv"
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
	privateID := ""
	for _, n := range list(e.js(dir, "work", "show"), "private_notes") {
		privateID = str(n, "id")
	}
	if privateID == "" {
		t.Fatal("story has no private note")
	}
	for _, purpose := range []string{"implement", "debug", "investigate", "review", "continue"} {
		for _, budget := range []string{"200", "100000"} {
			v := e.js(dir, "handoff", "--to", "x", "--purpose", purpose, "--budget", budget)
			pkg := str(v, "package")
			mustNotContain(t, pkg, "PRIVATE-DOUBT", "cache layer")
			// Nor do the ids the manifest names: a private note, or for an
			// independent purpose an earlier report, is not "left out to fit".
			for _, id := range append(list(v, "manifest", "omitted"), list(v, "manifest", "included")...) {
				if id == privateID || (purpose == "investigate" || purpose == "review") && strings.HasPrefix(id.(string), "R") {
					t.Fatalf("%s/%s: manifest names %s", purpose, budget, id)
				}
			}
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
	tiny := e.js(dir, "handoff", "--to", "local:tiny", "--purpose", "continue", "--budget", "300")
	small := str(tiny, "package")
	mustContain(t, small, "Preserve reading position while following new messages", "CORRECTION-ONE", "REASON-TRIAL",
		"## About this package", "Size budget: 300 bytes", "mandatory part alone exceeds the budget", "It was not cut",
		"Left out to fit", "R7", "X5", "do not assume they are empty", "vhwb report A12")
	mustNotContain(t, small, "INTERPRETATION-R")
	if len(small) >= len(pkg) {
		t.Fatal("budget had no effect")
	}
	// The manifest is machine-readable too, and honest about sizes.
	m := at(tiny, "manifest")
	if num(m, "budget") != 300 || num(m, "size") != len(small) || num(m, "overrun") != len(small)-300 || num(m, "optional") != 0 || len(list(m, "included")) != 0 {
		t.Fatalf("manifest does not describe the package: %v", m)
	}
	omitted := map[string]bool{}
	for _, id := range list(m, "omitted") {
		omitted[id.(string)] = true
	}
	for _, id := range []string{"R7", "X5", "N9"} {
		if !omitted[id] {
			t.Fatalf("%s left out but not named: %v", id, m)
		}
	}

	// A budget with room for some items keeps items, not whole sections:
	// within a section the newest are kept and the rest named.
	mid := e.js(dir, "handoff", "--to", "local:mid", "--purpose", "continue", "--budget", strconv.Itoa(num(m, "mandatory")+1000))
	mm := at(mid, "manifest")
	if len(list(mm, "included")) == 0 || len(list(mm, "omitted")) == 0 || num(mm, "size") != len(str(mid, "package")) {
		t.Fatalf("a middle budget should include some items and name the rest: %v", mm)
	}
	// Whenever the parts that are never cut fit, the whole package does.
	for extra := 750; extra <= 3000; extra += 450 {
		v := e.js(dir, "handoff", "--to", "local:fit", "--purpose", "continue", "--budget", strconv.Itoa(num(m, "mandatory")+extra))
		if got, budget := len(str(v, "package")), num(m, "mandatory")+extra; got > budget || num(v, "manifest", "overrun") != 0 {
			t.Fatalf("budget %d: package is %d bytes (manifest %v)", budget, got, at(v, "manifest"))
		}
	}
	full := at(e.js(dir, "handoff", "--to", "local:big", "--purpose", "continue"), "manifest") // default budget: room for everything here
	if len(list(full, "omitted")) != 0 {
		t.Fatalf("everything fits the default budget, yet items were left out: %v", full)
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

// A debug package gives the failing run's command, outcome, what it was
// meant to check and its inputs, and where its output is; it does not quote
// the output (it once did: an output can show what was not handed over).
func TestDebugHandoffPointsAtFailingOutput(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "make the check pass")
	write(t, filepath.Join(dir, "case.txt"), "input case\n")
	e.run(dir, "run", "--quiet", "--checks", "case passes", "--input", "case.txt", "--", "sh", "-c", "printf 'assertion %s: got 3 want 4\\n' failed; exit 1")
	pkg := str(e.js(dir, "handoff", "--to", "a", "--purpose", "debug"), "package")
	mustContain(t, pkg, "exit 1", "meant to check: case passes", "input case.txt sha256:", "output: `vhwb show X2`")
	mustNotContain(t, pkg, "assertion failed")
	mustContain(t, e.ok(dir, "show", "X2", "--raw"), "assertion failed: got 3 want 4")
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

// An execution made for an assignment issued under r1 while r2 is current
// keeps both facts, and nothing downstream presents it as bearing on r2.
func TestEvidenceForAnOldAssignmentIsNotReadAsEvidenceForTheNewObjective(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "first objective")
	e.ok(dir, "handoff", "--to", "agent:a") // A2 under r1
	e.ok(dir, "revise", "--reason", "narrowed", "second objective")
	_, stderr, code := e.run(dir, "run", "--quiet", "--as", "agent:a", "--for", "A2", "--checks", "parser accepts input", "--", "true")
	if code != 0 {
		t.Fatalf("run failed: %s", stderr)
	}
	mustContain(t, stderr, "for A2, issued under r1, while r2 was already current")
	e.ok(dir, "add", "observation", "--as", "agent:a", "--for", "A2", "parser is fine")
	e.run(dir, "run", "--quiet", "--", "true") // owner's own run, no assignment

	v := e.js(dir, "work", "show")
	x := at(v, "executions", 0)
	if num(x, "objective_rev_at_request") != 2 || num(x, "assignment_objective_rev") != 1 || !strings.Contains(str(x, "attribution"), "bears on r1, not r2") {
		t.Fatalf("execution for an r1 assignment is not attributed to r1: %v", x)
	}
	if y := at(v, "executions", 1); num(y, "assignment_objective_rev") != 0 || str(y, "attribution") != "under r2" {
		t.Fatalf("an unassigned run is misattributed: %v", y)
	}
	mustContain(t, e.ok(dir, "work", "show"), "for A2, issued under r1")
	mustContain(t, e.ok(dir, "show", "X3"), "for A2, issued under r1")
	mustContain(t, e.ok(dir, "show", "N4"), "for A2, issued under r1")

	// The next participant is not told X3 was done under r2.
	pkg := str(e.js(dir, "handoff", "--to", "agent:b"), "package")
	mustContain(t, pkg, "X3: `true` → exit 0", "for A2, issued under r1, while r2 was already current — bears on r1, not r2", "N4 (agent:a, for A2, issued under r1")
	mustNotContain(t, pkg, "X3: `true` → exit 0 (on the source handed over; under r2)")

	// A run for an assignment issued under the current objective says so plainly.
	e.run(dir, "run", "--quiet", "--as", "agent:b", "--for", "A6", "--", "true")
	if got := str(e.js(dir, "work", "show"), "executions", 2, "attribution"); got != "for A6, under r2" {
		t.Fatalf("current assignment run attributed as %q", got)
	}
}

// The owner ends a correction explicitly; nothing ends one implicitly, and
// the history of what was said stays readable.
func TestCorrectionsAreReplacedOrWithdrawnExplicitly(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "store dates")
	e.ok(dir, "handoff", "--to", "agent:a")          // A2
	e.ok(dir, "correct", "use the local timezone")   // N3
	e.ok(dir, "correct", "never log customer names") // N4
	e.ok(dir, "revise", "store dates and times")     // r2: does not end N3 or N4
	if v := e.js(dir, "work", "show"); len(list(v, "corrections")) != 2 {
		t.Fatalf("a revision ended corrections: %v", list(v, "corrections"))
	}
	mustContain(t, e.ok(dir, "work", "show"), "given under r1 and still in force under r2")

	mustContain(t, e.ok(dir, "correct", "--replaces", "N3", "use UTC everywhere"), "replaces N3")                 // N5
	mustContain(t, e.ok(dir, "correct", "--withdraw", "N4", "covered by the logging policy now"), "N4 withdrawn") // N6
	// An ended correction cannot be ended again, and only corrections can be withdrawn.
	mustContain(t, e.fails(1, dir, "correct", "--replaces", "N3", "something else"), "N3 is no longer in force (replaced by N5)")
	mustContain(t, e.fails(1, dir, "correct", "--withdraw", "N4", "again"), "withdrawn by N6")
	e.ok(dir, "add", "observation", "--as", "agent:a", "--for", "A2", "slow") // N7
	mustContain(t, e.fails(1, dir, "correct", "--withdraw", "N7", "x"), "only corrections are replaced or withdrawn")
	// --re keeps meaning "responds to": it never ends a correction, as
	// earlier versions recorded it on corrections that added to another.
	e.ok(dir, "correct", "--re", "N5", "and log times with their offset") // N8
	if v := e.js(dir, "work", "show"); len(list(v, "corrections")) != 2 {
		t.Fatalf("--re ended a correction: %v", list(v, "corrections"))
	}
	// Only the owner can end a correction.
	e.fails(1, dir, "correct", "--as", "agent:a", "--withdraw", "N5", "I disagree")

	v := e.js(dir, "work", "show")
	if c := list(v, "corrections"); len(c) != 2 || str(c[0], "id") != "N5" || str(c[1], "id") != "N8" {
		t.Fatalf("in force: %v", c)
	}
	ended := list(v, "corrections_no_longer_in_force")
	if len(ended) != 2 || str(ended[0], "how") != "replaced" || str(ended[1], "reason") != "covered by the logging policy now" {
		t.Fatalf("ended: %v", ended)
	}

	// The participant who started before all this is told.
	c := e.ok(dir, "check", "A2")
	mustContain(t, c, "N5 (replaces N3 — stop following N3): use UTC everywhere", "N4, withdrawn by N6: covered by the logging policy now", "do not choose between them")
	// A new participant gets only what is in force as instructions.
	pkg := str(e.js(dir, "handoff", "--to", "agent:b", "--purpose", "investigate"), "package")
	mustContain(t, pkg, "(N5, under r2, replaces N3) use UTC everywhere", "do not choose between them",
		"N3 (replaced by N5)", "N4 (withdrawn by the owner: covered by the logging policy now)")
	mustNotContain(t, pkg, "- (N3", "- (N4")
}
