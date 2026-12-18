package cli

import (
	"strings"
	"testing"
)

// A measurement whose condition stopped holding: `trial -check latency`
// passed with an implicit default (5 messages); the requirement became 200.
// The run must not read as current evidence for the new objective without
// a word: it is marked as made under an earlier objective (a derived fact),
// and the owner's reading of it travels with it.
func TestEvidenceFromAnEarlierObjectiveSaysSo(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "reconnect within 200 ms")
	e.ok(dir, "run", "--checks", "within budget", "--", "echo", "arrived=5 latency PASS") // X2
	e.ok(dir, "revise", "--base", "1", "--reason", "users return after an hour", "reconnect within 200 ms after 200 new messages")
	e.run(dir, "run", "--checks", "200 arrivals", "--", "sh", "-c", "echo arrived=200 latency FAIL; exit 1") // X3

	out := e.ok(dir, "work", "show")
	mustContain(t, out, "made under an EARLIER objective (now r2)", "vhwb add observation --re X2")
	if strings.Count(out, "EARLIER objective (now") != 1 {
		t.Fatalf("only X2 is from an earlier objective:\n%s", out)
	}
	v := e.js(dir, "work", "show")
	if at(v, "executions", 0, "earlier_objective") != true || at(v, "executions", 1, "earlier_objective") != false {
		t.Fatalf("JSON: %v", at(v, "executions"))
	}
	e.ok(dir, "add", "observation", "--re", "X2", "measured with 5 arrivals; says nothing about 200")
	pkg := e.ok(dir, "handoff", "--to", "agent:next", "--purpose", "continue")
	i := strings.Index(pkg, "- X2:")
	j := strings.Index(pkg, "- X3:")
	if i < 0 || j < 0 {
		t.Fatalf("runs missing from package:\n%s", pkg)
	}
	mustContain(t, pkg[i:j], "EARLIER objective", "on X2: measured with 5 arrivals")
	if strings.Contains(pkg[j:], "EARLIER objective than") {
		t.Fatal("the run under the current objective is marked earlier")
	}
}
