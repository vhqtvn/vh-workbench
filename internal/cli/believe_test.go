package cli

import (
	"database/sql"
	"strings"
	"testing"
)

// Agent a recorded r1 ("try importing CSV"), agent b prepared the package and
// agent c took it over. The package said "verbatim from the owner": c had
// reason to believe the owner had said those words, perhaps narrowing an
// earlier goal. The workbench knows who recorded each revision; it now says
// that, and calls a revision the owner's only when the owner recorded it.
func TestThePackageSaysWhoRecordedTheObjective(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "keep the reading position") // r1 by the owner
	pkg := e.ok(dir, "handoff", "--to", "agent:x")     // A2
	mustContain(t, pkg, "## Objective (revision r1 — recorded by the owner (")

	t.Setenv("VHWB_ACTOR", "agent:a")
	e.ok(dir, "work", "create", "--title", "csv", "try importing CSV") // W3
	t.Setenv("VHWB_ACTOR", "agent:b")
	pkg = e.ok(dir, "handoff", "W3", "--to", "agent:c", "--purpose", "implement") // A4
	t.Setenv("VHWB_ACTOR", "")
	mustContain(t, pkg, "Prepared ", "by agent:b", "## Objective (revision r1 — recorded by agent:a, not by the owner, quoted as recorded)")
	if strings.Contains(pkg, "from the owner)") || strings.Contains(pkg, "recorded by agent:b") {
		t.Fatalf("the package attributes the objective to the owner or to whoever prepared it:\n%s", pkg)
	}
	// A small budget keeps the attribution with the objective.
	mustContain(t, e.ok(dir, "handoff", "W3", "--to", "agent:d", "--budget", "600"), "recorded by agent:a, not by the owner") // A5
	t.Setenv("VHWB_ACTOR", "agent:c")
	mustContain(t, e.ok(dir, "check", "A4"), "OBJECTIVE UNCHANGED (r1, recorded by agent:a, not by the owner)")
	t.Setenv("VHWB_ACTOR", "")

	// The owner revises it, and gives a correction. The new package calls r2
	// the owner's; the package already handed over is not rewritten.
	e.ok(dir, "revise", "W3", "--base", "1", "--reason", "the owner wants the workbook path too", "import CSV and the workbook format") // r2
	e.ok(dir, "correct", "W3", "keep the old importer until both pass")
	pkg2 := e.ok(dir, "handoff", "W3", "--to", "agent:e")
	mustContain(t, pkg2, "## Objective (revision r2 — recorded by the owner (", "r1 was: try importing CSV", "keep the old importer")
	mustContain(t, e.ok(dir, "show", "A4", "--raw"), "recorded by agent:a, not by the owner")
	t.Setenv("VHWB_ACTOR", "agent:c")
	mustContain(t, e.ok(dir, "check", "A4"), "Current objective (r2, recorded by the owner (")
	t.Setenv("VHWB_ACTOR", "")

	// A revision whose author was not recorded says so; it is not the owner's.
	_, path := projectStore(t, e, dir)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE intent SET author='' WHERE work_id='W3' AND rev=2`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	mustContain(t, e.ok(dir, "handoff", "W3", "--to", "agent:f"), "## Objective (revision r2 — no author was recorded, quoted as recorded)")
}
