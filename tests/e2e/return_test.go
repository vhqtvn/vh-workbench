package e2e

import (
	"strings"
	"testing"
)

// The owner returns to closed work, tries a sample of their own privately,
// compares it with the run the report relied on, judges the stored output
// under their own criterion, shares the try and delegates exactly that
// re-check to an independent reviewer, who loses context and resumes. Every
// line is a separate process of a binary built outside the checkout.
func TestReturnTryCompareAndDelegateAcrossProcesses(t *testing.T) {
	e := newEnv(t)
	e.sh(`printf '#!/bin/sh\nif [ "$1" -lt 91 ]; then echo "reader in the middle"; echo "position: FAIL (reading position kept)"; exit 1; fi\necho "reader at the end"; echo "position: PASS (newest message visible)"\n' > trial && chmod +x trial && git add . && git commit -q -m trial`)
	e.ok("init")
	e.ok("work", "create", "keep the reading position mid-page; follow new messages at the bottom")
	e.vhwb(nil, "run", "--checks", "mid-page at #90", "--", "./trial", "90")                 // X2
	e.ok("note", "the report only tried #90; try one row lower")                             // N3
	e.ok("handoff", "--to", "agent:impl", "--purpose", "implement")                          // A4
	e.as("agent:impl", "report", "A4", "--status", "done", "-m", "position handled; see X2") // R5
	e.ok("work", "close", "W1")
	e.ok("work", "create", "billing export") // W6

	// Return, in a fresh process: find the note, try privately, compare.
	has(t, e.ok("find", "--work", "one row lower"), "N3")
	_, errb, _ := e.vhwb(nil, "run", "W1", "--private", "--checks", "my sample #91", "--", "./trial", "91") // X7
	has(t, errb, "X7 is your private try")
	cmp := e.ok("compare", "X2", "X7")
	has(t, cmp, "DIFFERENT criterion", "-X2:2 position: FAIL (reading position kept)", "+X7:2 position: PASS (newest message visible)", "not explained")
	// Judge X7's stored output under the owner's criterion; nothing re-runs.
	_, _, code := e.vhwb(nil, "run", "W1", "--private", "--stdin-from", "X7", "--checks", "a reader at #91 keeps reading #91", "--", "grep", "-q", "reading position kept") // X8
	if code != 1 {
		t.Fatalf("re-judging: exit %d", code)
	}
	// Not yet visible to anyone else.
	_, errb, code = e.vhwb([]string{"VHWB_ACTOR=agent:rev"}, "show", "X7")
	if code != 1 || !strings.Contains(errb, "not found") {
		t.Fatalf("a participant can open the private try: %d %s", code, errb)
	}

	// Share the sample and delegate exactly the re-check, independently.
	e.ok("share", "X7", "-m", "the case users hit; the report only tried #90")
	pkg := e.ok("handoff", "W1", "--to", "agent:rev", "--purpose", "review", "--brief", "Does the strategy keep the reading position at #91 (X7)?")
	has(t, pkg, "X7:", "shared by the owner", "Deliberately withheld")
	if strings.Contains(pkg, "position handled") || strings.Contains(pkg, "X8") || strings.Contains(pkg, "one row lower") {
		t.Fatalf("package carries a report, an unshared try or a private note:\n%s", pkg)
	}

	// The reviewer lost their context: guide sends them back to A10 on W1,
	// not to a new assignment on the focused W6; following find's suggestion
	// does not reveal the report.
	rev := []string{"VHWB_ACTOR=agent:rev"}
	g, _, _ := e.vhwb(rev, "guide")
	has(t, g, "A10 (review on W1", "rather than starting a new assignment")
	if strings.Contains(g, "--purpose continue") {
		t.Fatalf("guide offers a new assignment:\n%s", g)
	}
	f, _, _ := e.vhwb(rev, "find", "--work", "reading position")
	has(t, f, "vhwb show A10 --raw (your assignment on W1)")
	ws, _, _ := e.vhwb(rev, "work", "show", "W1")
	has(t, ws, "WITHHELD for your independent A10")
	if strings.Contains(ws, "position handled") {
		t.Fatalf("work show reveals the earlier report:\n%s", ws)
	}
	c, _, _ := e.vhwb(rev, "compare", "X2", "X7")
	has(t, c, "DIFFERENT criterion")

	// The owner still sees everything, including the unshared re-judgment.
	has(t, e.ok("work", "show", "W1"), "position handled", "MY TRIES", "X8")
}
