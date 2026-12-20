package cli

import (
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/vhqtvn/vh-workbench/internal/home"
	"github.com/vhqtvn/vh-workbench/internal/web"
)

// The command a preview prints confirms the files for the work item and
// objective revision it was previewed under: a focus that moves or a
// revision that lands in between creates nothing rather than pairing the
// files and the brief with something else. An edit to a file that was not
// chosen does not stop the confirmation; the confirmation really writes,
// and after a refusal a new preview can be confirmed.
func TestAConfirmationNamesWhatItWasPreviewedFor(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "the reader keeps its position")
	write(t, filepath.Join(dir, "case.sh"), "exit 1\n")
	write(t, filepath.Join(dir, "draft.txt"), "PRIVATE-DRAFT-1\n")
	pre := e.js(dir, "handoff", "--to", "agent:r", "--purpose", "debug", "--brief", "only the case", "--include", "case.sh")
	confirm := []string{}
	for _, a := range list(pre, "confirm") {
		confirm = append(confirm, a.(string))
	}
	if len(confirm) < 3 || confirm[0] != "vhwb" || confirm[2] != "W1" {
		t.Fatalf("the confirming command does not name the work item: %v", confirm)
	}
	mustContain(t, e.ok(dir, "handoff", "--to", "agent:r", "--include", "case.sh"), "--seen 1 --parcel ")

	// The focus moves to other work; the printed command still means W1.
	e.ok(dir, "work", "create", "Something else")
	e.ok(dir, "work", "focus", "W2")
	write(t, filepath.Join(dir, "draft.txt"), "PRIVATE-DRAFT-2\n")
	a := e.js(dir, append(confirm[1:], "--json")...)
	if got := str(a, "assignment", "work_id"); got != "W1" {
		t.Fatalf("confirmed onto %s", got)
	}
	if got := str(a, "assignment", "brief"); got != "only the case" {
		t.Fatalf("brief %q", got)
	}
	aid := str(a, "assignment", "id")
	mustContain(t, e.ok(dir, "show", aid, "--patch"), "+exit 1")
	mustNotContain(t, e.ok(dir, "show", aid, "--raw"), "PRIVATE-DRAFT", "draft.txt")

	// A revision between preview and confirmation: nothing is created.
	pre = e.js(dir, "handoff", "W1", "--to", "agent:s", "--include", "case.sh")
	confirm = confirm[:0]
	for _, x := range list(pre, "confirm") {
		confirm = append(confirm, x.(string))
	}
	before := len(list(e.js(dir, "work", "show", "W1"), "assignments"))
	e.ok(dir, "revise", "W1", "the reader keeps its position across reloads", "--reason", "seen in a trial")
	e.fails(3, dir, confirm[1:]...)
	if n := len(list(e.js(dir, "work", "show", "W1"), "assignments")); n != before {
		t.Fatalf("a confirmation under an older objective made an assignment (%d, was %d)", n, before)
	}
	// Preview again under the new objective, confirm: it is made.
	pre = e.js(dir, "handoff", "W1", "--to", "agent:s", "--include", "case.sh")
	confirm = confirm[:0]
	for _, x := range list(pre, "confirm") {
		confirm = append(confirm, x.(string))
	}
	a = e.js(dir, append(confirm[1:], "--json")...)
	if got := at(a, "assignment", "intent_rev"); got != float64(2) {
		t.Fatalf("made under r%v", got)
	}
}

// The web handoff form hands over the commit only; when the tree has
// uncommitted changes the form says they stay with the owner, without
// naming them, and gives the command that chooses files. A clean tree's
// form says nothing about it.
func TestTheWebHandoffSaysUncommittedChangesStay(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "x")
	pid := regexp.MustCompile(`\bp-[0-9a-f]{10}\b`).FindString(e.ok(dir, "projects", "--json"))
	page := func() string {
		rec := httptest.NewRecorder()
		web.New(home.Home{Root: e.home}, nil).Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/p/"+pid+"/w/W1", nil))
		return rec.Body.String()
	}
	mustNotContain(t, page(), "last commit only")
	write(t, filepath.Join(dir, "fix-PRIVATE.txt"), "PRIVATE-FIX\n")
	p := page()
	mustContain(t, p, "This hands over the last commit only", "vhwb handoff W1 --to WHO --include PATH")
	mustNotContain(t, p, "PRIVATE")
}
