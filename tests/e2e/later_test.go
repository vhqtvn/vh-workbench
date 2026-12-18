package e2e

import (
	"strings"
	"testing"
)

// Following an id from an older package, through separate processes: what
// was recorded since is said where the reader lands, and the package itself
// is printed as it was handed over.
func TestWhatCameLaterAcrossProcesses(t *testing.T) {
	e := newEnv(t)
	e.ok("init")
	e.ok("work", "create", "o")                                          // W1
	e.ok("correct", "never change the wire format")                      // N2
	pkg := e.ok("handoff", "--to", "agent:c", "--purpose", "implement")  // A3
	e.as("agent:c", "report", "A3", "--status", "done", "-m", "done it") // R4
	e.ok("correct", "--withdraw", "N2", "the format is ours now")        // N5
	e.ok("reconcile", "R4", "obsolete", "-m", "answers r1 only")         // C6
	e.ok("work", "close", "W1", "-m", "not needed")

	has(t, e.as("agent:c", "show", "N2"), "NO LONGER IN FORCE: withdrawn by N5")
	has(t, e.as("agent:c", "show", "R4"), "owner's reading C6 against r1 (the current objective): obsolete")
	has(t, e.as("agent:c", "show", "C6"), "R4  [done]")
	has(t, e.as("agent:c", "show", "A3"), "since: correction N2 withdrawn by N5", "since: reported in R4", "since: the work item W1 is closed")
	has(t, e.as("agent:c", "check", "A3"), "THE WORK ITEM W1 IS CLOSED — not needed")
	if raw := e.as("agent:c", "show", "A3", "--raw"); !strings.Contains(pkg, strings.TrimSpace(raw)[:200]) || strings.Contains(raw, "NO LONGER") {
		t.Fatalf("the package changed after it was handed over:\n%s", raw)
	}
}
