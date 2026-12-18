package e2e

import (
	"strings"
	"testing"
)

// What a later participant is told about who recorded the objective and
// where a run's input came from, through separate processes: an agent's
// r1 is not presented as the owner's words, a declared input is not said to
// have been read, and a file named like a stored-output label with the same
// bytes is not taken for that output.
func TestAttributionAcrossProcesses(t *testing.T) {
	e := newEnv(t)
	e.ok("init")
	e.as("agent:a", "work", "create", "--title", "csv", "try importing CSV")       // W1
	pkg := e.as("agent:b", "handoff", "--to", "agent:c", "--purpose", "implement") // A2
	has(t, pkg, "Prepared ", "by agent:b", "recorded by agent:a, not by the owner")
	if strings.Contains(pkg, "from the owner)") {
		t.Fatalf("package attributes an agent's objective to the owner:\n%s", pkg)
	}
	has(t, e.as("agent:c", "check", "A2"), "OBJECTIVE UNCHANGED (r1, recorded by agent:a, not by the owner)")

	e.ok("run", "--", "echo", "a") // X3
	e.sh(`printf 'a\n' > "X3 (stored output)" && printf 'x\n' > declared.txt`)
	e.ok("run", "--input", "X3 (stored output)", "--", "true") // X4
	e.ok("run", "--input", "declared.txt", "--", "true")       // X5
	e.ok("run", "--stdin-from", "X3", "--", "cat")             // X6
	x3 := e.ok("show", "X3")
	has(t, x3, "given to  X6 on W1 as stdin")
	if strings.Contains(x3, "X4") {
		t.Fatalf("a file with the same bytes is listed as reading X3:\n%s", x3)
	}
	e.sh(`rm declared.txt`)
	ws := e.ok("work", "show")
	has(t, ws, "declared.txt: declared input, sha256:", "taken before the run started; not found here now")
	if strings.Contains(ws, "the run read") {
		t.Fatalf("work show says a declared input was read:\n%s", ws)
	}
}
