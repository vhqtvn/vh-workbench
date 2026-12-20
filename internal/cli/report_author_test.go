package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// Another participant who delivers the same words on an assignment gets a
// report of their own, attributed to them; they are never handed the
// earlier author's record (which carries that author's uncommitted file
// names in its source). A retry by either author is still a no-op.
func TestAnIdenticalReportFromAnotherAuthorIsTheirOwn(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "x")
	e.ok(dir, "handoff", "--to", "agent:y") // A2
	e.ok(dir, "handoff", "--to", "agent:z") // A3
	t.Setenv("VHWB_ACTOR", "agent:y")
	write(t, filepath.Join(dir, "MARKER-Y-NAME.txt"), "y\n")
	e.ok(dir, "report", "A2", "--status", "done", "-m", "same words") // R4
	os.Remove(filepath.Join(dir, "MARKER-Y-NAME.txt"))                // z's tree is not y's
	t.Setenv("VHWB_ACTOR", "agent:z")
	// Reading y's report: that y's tree was dirty, not what it held.
	for _, a := range [][]string{{"show", "R4", "--json"}, {"show", "R4"}, {"work", "show", "--json"}, {"work", "show"}} {
		mustNotContain(t, e.ok(dir, a...), "MARKER-Y-NAME")
	}
	out := e.ok(dir, "report", "A2", "--status", "done", "-m", "same words", "--json")
	mustNotContain(t, out, "MARKER-Y-NAME", "\"R4\"")
	v := e.js(dir, "report", "A2", "--status", "done", "-m", "same words")
	if at(v, "duplicate") != true || str(v, "result", "author") != "agent:z" || str(v, "result", "id") == "R4" {
		t.Fatalf("a retry by agent:z: %v", v)
	}
	t.Setenv("VHWB_ACTOR", "agent:y")
	if v := e.js(dir, "report", "A2", "--status", "done", "-m", "same words"); at(v, "duplicate") != true || str(v, "result", "id") != "R4" {
		t.Fatalf("a retry by agent:y: %v", v)
	}
	// A key one author used is not another's.
	e.ok(dir, "report", "A2", "--status", "done", "-m", "keyed", "--key", "k1")
	t.Setenv("VHWB_ACTOR", "agent:z")
	errb := e.fails(1, dir, "report", "A2", "--status", "done", "-m", "keyed", "--key", "k1")
	mustContain(t, errb, "already used on A2 by another author; nothing was recorded")
	mustNotContain(t, errb, "MARKER-Y-NAME")
}

// A run that reads the owner's private try becomes private too, even when
// it is recorded --for an assignment; it then reaches no participant path:
// not the receiver's package, show, check, find, compare or work show, and
// not a later package.
func TestARunMadePrivateByItsInputStaysOffTheAssignment(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "x")
	e.ok(dir, "handoff", "--to", "agent:y")                                                               // A2
	e.ok(dir, "run", "--private", "--", "echo", "PRIVATE-OUT-1")                                          // X3
	_, errb, _ := e.run(dir, "run", "--for", "A2", "--stdin-from", "X3", "--", "sh", "-c", "cat; exit 1") // X4
	mustContain(t, errb, "X4 is your private try")
	e.ok(dir, "handoff", "--to", "agent:w") // A5
	mustNotContain(t, e.ok(dir, "show", "A5", "--raw"), "PRIVATE-OUT", "X4")
	t.Setenv("VHWB_ACTOR", "agent:y")
	e.ok(dir, "report", "A2", "--status", "done", "-m", "fine")
	seen := ""
	for _, a := range [][]string{{"show", "A2"}, {"show", "A2", "--json"}, {"show", "A2", "--raw"}, {"check", "A2"}, {"check", "A2", "--json"}, {"work", "show"}, {"work", "show", "--json"}, {"show", "R6"}, {"show", "R6", "--json"}, {"status"}} {
		seen += e.ok(dir, a...)
	}
	mustNotContain(t, seen, "PRIVATE-OUT", "X4")
	for _, a := range [][]string{{"show", "X4"}, {"compare", "X4", "X3"}} {
		_, errb, code := e.run(dir, a...)
		if code == 0 {
			t.Fatalf("%v succeeded for agent:y", a)
		}
		mustNotContain(t, errb, "PRIVATE-OUT")
	}
}
