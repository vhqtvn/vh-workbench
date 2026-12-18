package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

// In a recorded session on 311499a the owner's own exploratory runs went
// straight into the next review package as evidence ("meant to check: delta
// at #91"). A try and a delegation are separate actions: a --private run is
// kept like a private note until the owner shares it.
func TestAPrivateTryStaysOutOfDelegationUntilShared(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "keep the reading position")
	e.ok(dir, "run", "--checks", "agent's sample #90", "--", "echo", "agent-sample") // X2
	_, errb, _ := e.run(dir, "run", "--private", "--checks", "my own sample #91", "--", "echo", "owner-try-91")
	mustContain(t, errb, "X3 is your private try", "vhwb share X3")
	e.ok(dir, "handoff", "--to", "agent:a", "--purpose", "implement")

	// The owner sees it, apart from the evidence.
	out := e.ok(dir, "work", "show")
	mustContain(t, out, "MY TRIES", "X3", "my own sample #91")
	if strings.Index(out, "X3") < strings.Index(out, "MY TRIES") {
		t.Fatalf("the try is listed as evidence:\n%s", out)
	}
	mustContain(t, e.ok(dir, "find", "--work", "own sample"), "private try X3")

	// No participant channel carries it, at any purpose or budget.
	hidden := func(where, s string) {
		t.Helper()
		if strings.Contains(s, "owner-try-91") || strings.Contains(s, "my own sample") || strings.Contains(s, "X3") {
			t.Fatalf("%s shows the private try:\n%s", where, s)
		}
	}
	for _, p := range []string{"implement", "debug", "continue", "investigate", "review"} {
		for _, b := range []string{"0", "1200"} {
			args := []string{"handoff", "--to", "agent:" + p, "--purpose", p}
			if b != "0" {
				args = append(args, "--budget", b)
			}
			hidden("package "+p+"/"+b, e.ok(dir, args...))
		}
	}
	t.Setenv("VHWB_ACTOR", "agent:a")
	hidden("work show", e.ok(dir, "work", "show"))
	ws, _ := json.Marshal(e.js(dir, "work", "show"))
	hidden("work show --json", string(ws))
	hidden("find", e.ok(dir, "find", "--work", "own sample"))
	mustContain(t, e.fails(1, dir, "show", "X3"), "execution X3", "not found")
	mustContain(t, e.fails(1, dir, "compare", "X2", "X3"), "not found")
	mustContain(t, e.fails(1, dir, "run", "--stdin-from", "X3", "--", "cat"), "not found")
	// A participant cannot make one.
	mustContain(t, e.fails(1, dir, "run", "--private", "--", "true"), "owner's call")
	mustContain(t, e.fails(1, dir, "share", "X3"), "owner's call")
	t.Setenv("VHWB_ACTOR", "")

	// Sharing is one explicit act; it changes nothing else.
	before := e.js(dir, "work", "show")
	out = e.ok(dir, "share", "X3", "-m", "the case I care about; the report only tried #90")
	mustContain(t, out, "X3 shared", "Packages already handed over are not changed")
	after := e.js(dir, "work", "show")
	if at(before, "objective", "rev") != at(after, "objective", "rev") {
		t.Fatal("sharing changed the objective")
	}
	mustContain(t, e.fails(1, dir, "share", "X3"), "already shared")
	mustContain(t, e.fails(1, dir, "share", "X2"), "not a private try")
	mustContain(t, e.fails(2, dir, "add", "share", "--re", "X3", "x"), "vhwb share X")

	// The owner changes the requirement and says how the old run bears on
	// it. The next participant sees, per run, the objective it was made
	// under, that X3 was the owner's shared sample, and the owner's reading.
	e.ok(dir, "revise", "--base", "1", "--reason", "#91 is what users hit", "keep the reading position, including on the last page")
	e.ok(dir, "add", "observation", "--re", "X2", "only covers #90; says nothing about the last page")
	pkg := e.ok(dir, "handoff", "--to", "agent:b", "--purpose", "continue")
	mustContain(t, pkg, "X3: `echo owner-try-91`", "shared by the owner (N", "under r1",
		"observation by owner on X2: only covers #90")
}

// A participant asked about the "missing" run X5 in an evaluation: the
// number went to report R5. The not-found answer says so, but never points
// at a private note or try the caller may not see.
func TestMissingIDNamesTheKindThatHasItsNumber(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "objective")
	e.ok(dir, "handoff", "--to", "agent:a")                                     // A2
	e.ok(dir, "report", "A2", "--as", "agent:a", "--status", "done", "-m", "x") // R3
	e.ok(dir, "note", "private thought")                                        // N4
	mustContain(t, e.fails(1, dir, "show", "X3"), "not found", "belongs to R3", "ids share one sequence")
	mustContain(t, e.fails(1, dir, "show", "X4"), "belongs to N4") // the owner may see N4
	t.Setenv("VHWB_ACTOR", "agent:a")
	if errb := e.fails(1, dir, "show", "X4"); strings.Contains(errb, "N4") {
		t.Fatalf("not-found reveals a private note: %s", errb)
	}
}
