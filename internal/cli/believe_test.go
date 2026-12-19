package cli

import (
	"database/sql"
	"encoding/json"
	"html"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/vhqtvn/vh-workbench/internal/home"
	"github.com/vhqtvn/vh-workbench/internal/web"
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

// X2 printed "a". A file at the root named "X2 (stored output)" held the
// same two bytes; X3 only declared it with --input and ran `true`. Nothing
// gave X3 the output of X2, yet show X2 said "read by X3", show X3 named
// X2's stored output as its input, and compare said X3 "re-read its
// output": a label and a digest that match by coincidence of content were
// taken for the source. Where an input came from is known when it is
// recorded; it is now recorded, and a match afterwards is only a candidate.
func TestAFileWithTheSameBytesAsStoredOutputIsNotItsReader(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "o")
	e.ok(dir, "run", "--", "echo", "a") // X2
	write(t, filepath.Join(dir, "X2 (stored output)"), "a\n")
	e.ok(dir, "run", "--input", "X2 (stored output)", "--", "true") // X3
	e.ok(dir, "run", "--stdin-from", "X2", "--", "cat")             // X4

	x2 := e.ok(dir, "show", "X2")
	mustContain(t, x2, "given to  X4 on W1 as stdin")
	if strings.Contains(x2, "X3") {
		t.Fatalf("show X2 lists the run that only declared a file:\n%s", x2)
	}
	if b, _ := json.Marshal(e.js(dir, "show", "X2")["read_by"]); strings.Contains(string(b), "X3") || !strings.Contains(string(b), `"match":"stdin_from"`) {
		t.Fatalf("read_by: %s", b)
	}
	in3 := at(e.js(dir, "show", "X3"), "execution", "inputs", 0)
	if str(in3, "kind") != "file" || str(in3, "from_run") != "" {
		t.Fatalf("X3's input: %v", in3)
	}
	mustContain(t, e.ok(dir, "show", "X3"), "input     X2 (stored output) sha256:")
	if in4 := at(e.js(dir, "show", "X4"), "execution", "inputs", 0); str(in4, "kind") != "stdin" || str(in4, "from_run") != "X2" {
		t.Fatalf("X4's input: %v", in4)
	}
	cmp := e.ok(dir, "compare", "X2", "X2")
	mustContain(t, cmp, "X4  was given its output as stdin")
	if strings.Contains(cmp, "X3") {
		t.Fatalf("compare lists X3 as a judgement of X2:\n%s", cmp)
	}
	// compare X3 X4: different kinds of input, same bytes.
	if st := aspect(t, e, dir, "X3", "X4", "inputs"); st != "different" {
		t.Fatalf("a file and a stored output compare as %s", st)
	}
	mustContain(t, e.ok(dir, "handoff", "--to", "agent:a"), "input X2 (stored output) sha256:", "input X2 stored output given as stdin")

	// An older record of the same shape stays findable, as a candidate,
	// on any work item; a private one stays hidden from participants.
	_, path := projectStore(t, e, dir)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	sha := str(e.js(dir, "show", "X2"), "execution", "output_sha")
	e.ok(dir, "work", "create", "other")        // W6
	e.ok(dir, "run", "W6", "--", "true")        // X7
	e.ok(dir, "run", "--private", "--", "true") // X8 (owner's try on W6, the focus)
	legacy := `[{"path":"X2 (stored output)","sha256":"` + sha + `","size":2}]`
	for _, id := range []string{"X3", "X7", "X8"} {
		if _, err := db.Exec(`UPDATE execution SET inputs=? WHERE id=?`, legacy, id); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	x2 = e.ok(dir, "show", "X2")
	mustContain(t, x2, "maybe to  X3 on W1", "maybe to  X7 on W6", "maybe to  X8 on W6", "given to  X4 on W1 as stdin")
	mustContain(t, e.ok(dir, "show", "X7"), "an older record; label and digest match X2's stored output, but it may also be a file of that name")
	t.Setenv("VHWB_ACTOR", "agent:b")
	if out := e.ok(dir, "show", "X2"); strings.Contains(out, "X8") {
		t.Fatalf("a private try is listed to a participant:\n%s", out)
	}
	t.Setenv("VHWB_ACTOR", "")
	// Another file of a different content under the label is not a candidate.
	e.ok(dir, "run", "W1", "--", "echo", "b") // X9
	write(t, filepath.Join(dir, "X9 (stored output)"), "not b\n")
	e.ok(dir, "run", "W1", "--input", "X9 (stored output)", "--", "true") // X10
	if strings.Contains(e.ok(dir, "show", "X9"), "X10") {
		t.Fatal("a file with other bytes is listed")
	}
}

// The owner closed W1 while A2 was open. `check A2`, the command a
// participant runs to learn whether their assignment is still current, was
// the same as if nothing had happened: "OBJECTIVE UNCHANGED", exit 0 with
// --exit-code. It now says the work item is closed (or parked), with the
// owner's note, without claiming when that happened (a handoff on parked
// work is allowed); reopening makes it current again.
func TestCheckSaysTheWorkItemWasClosed(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "o")
	e.ok(dir, "handoff", "--to", "agent:c") // A2
	t.Setenv("VHWB_ACTOR", "agent:c")
	if _, _, code := e.run(dir, "check", "A2", "--exit-code"); code != 0 {
		t.Fatalf("exit %d before anything changed", code)
	}
	t.Setenv("VHWB_ACTOR", "")
	for _, c := range []struct{ sub, status string }{{"close", "CLOSED"}, {"park", "PARKED"}} {
		e.ok(dir, "work", c.sub, "W1", "-m", "not needed any more")
		t.Setenv("VHWB_ACTOR", "agent:c")
		out, _, code := e.run(dir, "check", "A2", "--exit-code")
		if code != 3 {
			t.Fatalf("%s: check --exit-code exit %d, want 3", c.sub, code)
		}
		mustContain(t, out, "THE WORK ITEM W1 IS "+c.status+" — not needed any more", "this assignment itself was not withdrawn")
		if st := str(e.js(dir, "check", "A2"), "work_status"); st != strings.ToLower(c.status) {
			t.Fatalf("json work_status %q", st)
		}
		t.Setenv("VHWB_ACTOR", "")
		e.ok(dir, "work", "reopen", "W1")
	}
	t.Setenv("VHWB_ACTOR", "agent:c")
	if out := e.ok(dir, "check", "A2"); strings.Contains(out, "THE WORK ITEM") {
		t.Fatalf("reopened work still reported as stopped:\n%s", out)
	}
}

// A package lists R3 with "owner's reading against r1: obsolete" and points
// to `vhwb show R3` for the full text; show R3 printed the report alone, as
// if nobody had judged it. The owner's readings now go with the result,
// each with the objective revision it was made against.
func TestShowResultCarriesTheOwnersReading(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "o")
	e.ok(dir, "handoff", "--to", "agent:c") // A2
	t.Setenv("VHWB_ACTOR", "agent:c")
	e.ok(dir, "report", "A2", "--status", "done", "-m", "done it") // R3
	t.Setenv("VHWB_ACTOR", "")
	mustContain(t, e.ok(dir, "show", "R3"), "owner's reading: none recorded", "done it")
	e.ok(dir, "reconcile", "R3", "obsolete", "-m", "answers r1 only") // C4
	mustContain(t, e.ok(dir, "show", "R3"), "owner's reading C4 against r1 (the current objective): obsolete — answers r1 only", "done it")
	e.ok(dir, "revise", "--base", "1", "--reason", "wider", "o and p")
	e.ok(dir, "reconcile", "R3", "evidence-only") // C5
	out := e.ok(dir, "show", "R3")
	mustContain(t, out, "owner's reading C4 against r1 (an earlier objective; it is now r2): obsolete", "owner's reading C5 against r2 (the current objective): evidence-only")
	v := e.js(dir, "show", "R3")
	if str(v, "id") != "R3" || str(v, "body") != "done it" || str(v, "reconciliations", 1, "verdict") != "evidence-only" {
		t.Fatalf("json: %v", v)
	}
	// The participant sees the same.
	t.Setenv("VHWB_ACTOR", "agent:c")
	mustContain(t, e.ok(dir, "show", "R3"), "owner's reading C5 against r2")
}

// reconcile prints "C4  R3 judged ..."; `show C4` was refused as a usage
// error. It now shows the result with its readings.
func TestShowAReadingShowsTheResultItJudges(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "o")
	e.ok(dir, "handoff", "--to", "agent:c") // A2
	t.Setenv("VHWB_ACTOR", "agent:c")
	e.ok(dir, "report", "A2", "--status", "done", "-m", "done it") // R3
	t.Setenv("VHWB_ACTOR", "")
	mustContain(t, e.ok(dir, "reconcile", "R3", "partial", "-m", "half"), "C4")
	mustContain(t, e.ok(dir, "show", "C4"), "R3  [done]", "owner's reading C4 against r1 (the current objective): partial — half", "done it")
	if str(e.js(dir, "show", "c4"), "reconciliations", 0, "id") != "C4" {
		t.Fatal("json of show C4")
	}
	if out := e.ok(dir, "show", "--raw", "C4"); strings.TrimSpace(out) != "done it" {
		t.Fatalf("--raw: %q", out)
	}
	_, stderr, code := e.run(dir, "show", "C3")
	if code == 0 || !strings.Contains(stderr, "belongs to R3") {
		t.Fatalf("C3: exit %d %s", code, stderr)
	}
}

// A package handed over before a correction was withdrawn still lists it, as
// it was (the package is what was given). Whoever follows its id read
// "N2  correction ..." with nothing saying it is no longer in force; the
// same for a replaced correction, and for a proposal the owner has decided.
// show N now says what was recorded later about the entry.
func TestShowAnEntrySaysWhatWasRecordedLaterAboutIt(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "o")
	e.ok(dir, "correct", "never change the wire format")              // N2
	e.ok(dir, "handoff", "--to", "agent:c", "--purpose", "implement") // A3
	pkg := e.ok(dir, "show", "A3", "--raw")
	e.ok(dir, "correct", "--withdraw", "N2", "the format is ours now") // N4
	for _, actor := range []string{"", "agent:c"} {
		t.Setenv("VHWB_ACTOR", actor)
		mustContain(t, e.ok(dir, "show", "N2"), "NO LONGER IN FORCE: withdrawn by N4 — the format is ours now", "never change the wire format")
		if raw := e.ok(dir, "show", "N2", "--raw"); raw != "never change the wire format\n" {
			t.Fatalf("--raw is the entry alone: %q", raw)
		}
		if l := e.js(dir, "show", "N2"); str(l, "later", "ended_by") != "N4" || str(l, "body") != "never change the wire format" {
			t.Fatalf("%q json: %v", actor, l)
		}
		// What was handed over is not rewritten.
		if e.ok(dir, "show", "A3", "--raw") != pkg {
			t.Fatal("the package changed")
		}
	}
	t.Setenv("VHWB_ACTOR", "")
	e.ok(dir, "correct", "keep v1 clients working")                    // N5
	e.ok(dir, "correct", "--replaces", "N5", "keep v1 and v2 working") // N6
	mustContain(t, e.ok(dir, "show", "N5"), "NO LONGER IN FORCE: replaced by N6")
	if strings.Contains(e.ok(dir, "show", "N6"), "NO LONGER") {
		t.Fatal("the replacement is in force")
	}
	t.Setenv("VHWB_ACTOR", "agent:c")
	e.ok(dir, "add", "proposal", "--for", "A3", "split the parser out") // N7
	t.Setenv("VHWB_ACTOR", "")
	e.ok(dir, "add", "decision", "--re", "N7", "no: keep it in one package") // N8
	mustContain(t, e.ok(dir, "show", "N7"), "decided in N8 by owner: no: keep it in one package")
}

// The owner's web item pages had the same blind spots as the commands: a
// result page without the owner's reading, a run page without the runs given
// its output, a correction page without its withdrawal, and no page for a
// reading's own id.
func TestWebItemPagesSayWhatWasRecordedLater(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "o")
	pid := regexp.MustCompile(`\bp-[0-9a-f]{10}\b`).FindString(e.ok(dir, "projects", "--json"))
	h := web.New(home.Home{Root: e.home}, nil).Handler()
	page := func(id string) string {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/p/"+pid+"/i/"+id, nil))
		if rec.Code != 200 {
			t.Fatalf("%s: %d %s", id, rec.Code, rec.Body)
		}
		return html.UnescapeString(rec.Body.String())
	}
	e.ok(dir, "correct", "never change the wire format")              // N2
	e.ok(dir, "handoff", "--to", "agent:c", "--purpose", "implement") // A3
	t.Setenv("VHWB_ACTOR", "agent:c")
	e.ok(dir, "report", "A3", "--status", "done", "-m", "done it") // R4
	t.Setenv("VHWB_ACTOR", "")
	mustContain(t, page("R4"), "none recorded")
	e.ok(dir, "reconcile", "R4", "obsolete", "-m", "answers r1 only") // C5
	mustContain(t, page("R4"), "owner's reading C5 against r1 (the current objective): obsolete — answers r1 only")
	mustContain(t, page("C5"), "R4", "owner's reading C5")
	e.ok(dir, "correct", "--withdraw", "N2", "the format is ours now") // N6
	mustContain(t, page("N2"), "NO LONGER IN FORCE: withdrawn by N6 — the format is ours now")
	pkg := page("A3")
	if strings.Contains(pkg, "NO LONGER") {
		t.Fatal("the package page rewrote what was handed over")
	}
	e.ok(dir, "run", "--", "echo", "a")                 // X7
	e.ok(dir, "run", "--stdin-from", "X7", "--", "cat") // X8
	mustContain(t, page("X7"), "given to", "X8 on W1 as stdin")
}

// A handoff on a parked or closed work item is allowed. The package read like
// any other: nothing said the owner had stopped the item. It now says so, and
// handoff warns the owner; a package for open work is unchanged.
func TestAPackageForStoppedWorkSaysSo(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "o")
	if _, stderr, _ := e.run(dir, "handoff", "--to", "agent:a"); strings.Contains(stderr, "warning: W1") {
		t.Fatal("open work")
	}
	if strings.Contains(e.ok(dir, "show", "A2", "--raw"), "**The work item") {
		t.Fatal("a package for open work mentions its status")
	}
	e.ok(dir, "work", "park", "W1", "-m", "waiting for the spec")
	_, stderr, code := e.run(dir, "handoff", "--to", "agent:c") // A3
	if code != 0 || !strings.Contains(stderr, "W1 is parked") {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	t.Setenv("VHWB_ACTOR", "agent:c")
	mustContain(t, e.ok(dir, "show", "A3", "--raw"), "**The work item W1 was parked when this package was prepared — waiting for the spec.**", "vhwb check A3")
}

// A correction added after the handoff and withdrawn since was listed by
// check under "NEW CORRECTIONS" as if in force, next to its own withdrawal,
// with advice to report blocked over a conflict that did not exist.
func TestCheckMarksANewCorrectionThatHasEndedSince(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "o")
	e.ok(dir, "handoff", "--to", "agent:c")          // A2
	e.ok(dir, "correct", "use tabs")                 // N3
	e.ok(dir, "correct", "--withdraw", "N3", "no")   // N4
	e.ok(dir, "correct", "keep v1 clients")          // N5
	e.ok(dir, "correct", "--replaces", "N5", "v1+2") // N6
	t.Setenv("VHWB_ACTOR", "agent:c")
	out := e.ok(dir, "check", "A2")
	mustContain(t, out, "N3 — NO LONGER IN FORCE: ended by N4; do not follow it: use tabs", "N5 — NO LONGER IN FORCE: ended by N6", "N6 (replaces N5 — stop following N5): v1+2", "seem to conflict")
	if strings.Contains(out, "N6 — NO LONGER") {
		t.Fatal("N6 is in force")
	}
	if str(e.js(dir, "check", "A2"), "corrections_since_ended", "N3") != "N4" {
		t.Fatal("json")
	}
	t.Setenv("VHWB_ACTOR", "")
	e.ok(dir, "handoff", "--to", "agent:d")        // A7
	e.ok(dir, "correct", "use spaces")             // N8
	e.ok(dir, "correct", "--withdraw", "N8", "no") // N9
	t.Setenv("VHWB_ACTOR", "agent:d")
	if out := e.ok(dir, "check", "A7"); strings.Contains(out, "seem to conflict") {
		t.Fatalf("nothing new is in force, yet:\n%s", out)
	}
}

// A proposal the owner had decided stayed under OPEN / UNCERTAIN in work
// show, with nothing saying it was decided; the web work page likewise.
func TestADecidedProposalIsNotListedAsOpen(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "o")
	e.ok(dir, "handoff", "--to", "agent:c") // A2
	t.Setenv("VHWB_ACTOR", "agent:c")
	e.ok(dir, "add", "proposal", "--for", "A2", "split the parser out") // N3
	t.Setenv("VHWB_ACTOR", "")
	open := func() string {
		out := e.ok(dir, "work", "show", "W1")
		i := strings.Index(out, "OPEN / UNCERTAIN")
		if i < 0 {
			return ""
		}
		return out[i:]
	}
	mustContain(t, open(), "N3  proposal by agent:c")
	e.ok(dir, "add", "decision", "--re", "N3", "no: one package") // N4
	if strings.Contains(open(), "N3") {
		t.Fatalf("decided proposal still open:\n%s", open())
	}
	mustContain(t, e.ok(dir, "work", "show", "W1"), "split the parser out — decided in N4")
	pid := regexp.MustCompile(`\bp-[0-9a-f]{10}\b`).FindString(e.ok(dir, "projects", "--json"))
	rec := httptest.NewRecorder()
	web.New(home.Home{Root: e.home}, nil).Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/p/"+pid+"/w/W1", nil))
	mustContain(t, rec.Body.String(), "decided in <a")
}

// show A printed the package and its header as of the handoff, and show X the
// run as of its finish: nothing said the objective had moved since, that a
// report had arrived, that Git lists the source as changed, or that someone
// had recorded an observation about the run, though work show said all of
// it. Both now print "since" lines; the package is unchanged, and a reviewer
// sees no more through show than through work show.
func TestShowAssignmentAndRunSayWhatCameSince(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "o")
	write(t, filepath.Join(dir, "f"), "a\n")
	git(t, dir, "add", "f")
	git(t, dir, "commit", "-qm", "f")
	e.ok(dir, "handoff", "--to", "agent:c") // A2
	pkg := e.ok(dir, "show", "A2", "--raw")
	e.ok(dir, "run", "--", "cat", "f") // X3
	before := e.ok(dir, "show", "X3")
	if strings.Contains(before, "since ") {
		t.Fatalf("nothing changed yet, but:\n%s", before)
	}
	e.ok(dir, "add", "observation", "--re", "X3", "zzstale-observation") // N4
	write(t, filepath.Join(dir, "f"), "b\n")
	e.ok(dir, "revise", "--base", "1", "--reason", "wider", "o2")
	t.Setenv("VHWB_ACTOR", "agent:c")
	e.ok(dir, "report", "A2", "--status", "done", "-m", "ok") // R5
	t.Setenv("VHWB_ACTOR", "")
	mustContain(t, e.ok(dir, "show", "A2"), "since: the objective is now r2 (this was prepared under r1", "since: reported in R5 [done]")
	if e.ok(dir, "show", "A2", "--raw") != pkg {
		t.Fatal("the package changed")
	}
	mustContain(t, e.ok(dir, "show", "X3"), "since     the objective is now r2", "since     paths Git lists as changed since it ran: f", "N4 observation by owner: zzstale-observation")
	if v := e.js(dir, "show", "X3"); str(v, "since", "recorded_about", 0, "id") != "N4" {
		t.Fatalf("json: %v", v["since"])
	}
	// An independent reviewer: show X3 withholds what work show withholds.
	e.ok(dir, "handoff", "--to", "agent:r", "--purpose", "review")
	t.Setenv("VHWB_ACTOR", "agent:r")
	ws, x := e.ok(dir, "work", "show", "W1"), e.ok(dir, "show", "X3")
	if strings.Contains(x, "zzstale-observation") != strings.Contains(ws, "zzstale-observation") {
		t.Fatalf("reviewer: work show and show X3 disagree on N4:\n%s\n----\n%s", ws, x)
	}
}

// show A and the web assignment page also say when corrections changed after
// the package was prepared; the package lists the correction as it was.
func TestAnAssignmentSaysCorrectionsChangedSince(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "o")
	e.ok(dir, "correct", "never change the wire format")              // N2
	e.ok(dir, "handoff", "--to", "agent:c", "--purpose", "implement") // A3
	pkg := e.ok(dir, "show", "A3", "--raw")
	e.ok(dir, "correct", "--withdraw", "N2", "the format is ours now") // N4
	e.ok(dir, "correct", "keep v1 clients")                            // N5
	t.Setenv("VHWB_ACTOR", "agent:c")
	mustContain(t, e.ok(dir, "show", "A3"), "since: correction N2 withdrawn by N4 (vhwb check A3)", "since: new correction N5")
	if e.ok(dir, "show", "A3", "--raw") != pkg {
		t.Fatal("package changed")
	}
	t.Setenv("VHWB_ACTOR", "")
	pid := regexp.MustCompile(`\bp-[0-9a-f]{10}\b`).FindString(e.ok(dir, "projects", "--json"))
	rec := httptest.NewRecorder()
	web.New(home.Home{Root: e.home}, nil).Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/p/"+pid+"/i/A3", nil))
	mustContain(t, html.UnescapeString(rec.Body.String()), "correction N2 withdrawn by N4")
}

// A package prepared after the owner decided a proposal listed it under
// "Hypotheses and proposals (open)", and the decision did not say what it
// answered. An independent package still names neither.
func TestAPackageDoesNotListADecidedProposalAsOpen(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "o")
	e.ok(dir, "handoff", "--to", "agent:a") // A2
	t.Setenv("VHWB_ACTOR", "agent:a")
	e.ok(dir, "add", "proposal", "--for", "A2", "split the parser out") // N3
	e.ok(dir, "add", "hypothesis", "--for", "A2", "the cache is stale") // N4
	t.Setenv("VHWB_ACTOR", "")
	e.ok(dir, "add", "decision", "--re", "N3", "no: one package") // N5
	e.ok(dir, "handoff", "--to", "agent:b")                       // A6
	pkg := e.ok(dir, "show", "A6", "--raw")
	open := pkg[strings.Index(pkg, "## Hypotheses and proposals (open)"):]
	open = open[:strings.Index(open[3:], "## ")+3]
	if strings.Contains(open, "N3") || !strings.Contains(open, "N4") {
		t.Fatalf("open section:\n%s", open)
	}
	mustContain(t, pkg, "## Proposals the owner has decided", "split the parser out — decided in N5", "N5 (owner, under r1, on N3): no: one package")
	e.ok(dir, "handoff", "--to", "agent:r", "--purpose", "review") // A7
	rev := e.ok(dir, "show", "A7", "--raw")
	if strings.Contains(rev, "N3") || strings.Contains(rev, "split the parser") {
		t.Fatalf("an independent package names the decided proposal:\n%s", rev)
	}
	mustContain(t, rev, "N5 (owner, under r1): no: one package")
}

// After a revision, show R said "answers objective r1" and nothing about r2
// being current; it now says no reading against r2 is recorded, until one
// is. It is a "now" line: a late result may arrive after the revision.
func TestAResultSaysWhenTheObjectiveMovedPastIt(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "o")
	e.ok(dir, "handoff", "--to", "agent:c") // A2
	t.Setenv("VHWB_ACTOR", "agent:c")
	e.ok(dir, "report", "A2", "--status", "done", "-m", "done it") // R3
	t.Setenv("VHWB_ACTOR", "")
	if strings.Contains(e.ok(dir, "show", "R3"), "now:") {
		t.Fatal("nothing moved yet")
	}
	e.ok(dir, "revise", "--base", "1", "--reason", "wider", "o2")
	t.Setenv("VHWB_ACTOR", "agent:c")
	mustContain(t, e.ok(dir, "show", "R3"), "now:   the objective is r2; this answers r1, and no reading of it against r2 is recorded")
	t.Setenv("VHWB_ACTOR", "")
	e.ok(dir, "reconcile", "R3", "partial", "-m", "half of r2")
	if strings.Contains(e.ok(dir, "show", "R3"), "now:") {
		t.Fatal("read against r2 now")
	}
}

// An observation answering a hypothesis, an outcome recorded on a result, a
// second report on the same assignment, and (on the web) what bears on a run
// now: each was recorded and not shown where its item is read. An
// independent reviewer still does not see others' hypotheses through them.
func TestEntriesRecordedAboutAnItemAreShownWithIt(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "o")
	e.ok(dir, "handoff", "--to", "agent:c") // A2
	t.Setenv("VHWB_ACTOR", "agent:c")
	e.ok(dir, "add", "hypothesis", "--for", "A2", "the cache is stale") // N3
	e.ok(dir, "report", "A2", "--status", "done", "-m", "done it")      // R4
	t.Setenv("VHWB_ACTOR", "")
	e.ok(dir, "add", "observation", "--re", "N3", "the cache was fresh") // N5
	e.ok(dir, "add", "outcome", "--re", "R4", "shipped")                 // N6
	t.Setenv("VHWB_ACTOR", "agent:c")
	e.ok(dir, "report", "A2", "--status", "failed", "-m", "it broke") // R7
	t.Setenv("VHWB_ACTOR", "")
	mustContain(t, e.ok(dir, "show", "N3"), "N5 observation by owner: the cache was fresh")
	mustContain(t, e.ok(dir, "show", "R4"), "since: N6 outcome by owner: shipped", "since: a later report on A2: R7 [failed]")
	if strings.Contains(e.ok(dir, "show", "R7"), "R4") {
		t.Fatal("an earlier report is not something that came since")
	}
	e.ok(dir, "run", "--", "echo", "a")                          // X8
	e.ok(dir, "add", "observation", "--re", "X8", "zz-about-x8") // N9
	pid := regexp.MustCompile(`\bp-[0-9a-f]{10}\b`).FindString(e.ok(dir, "projects", "--json"))
	rec := httptest.NewRecorder()
	web.New(home.Home{Root: e.home}, nil).Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/p/"+pid+"/i/X8", nil))
	mustContain(t, html.UnescapeString(rec.Body.String()), "N9 observation by owner: zz-about-x8")
	// An independent reviewer reading an observation does not see another
	// agent's hypothesis recorded about it.
	e.ok(dir, "add", "observation", "zz-owner-observation") // N10
	t.Setenv("VHWB_ACTOR", "agent:x")
	e.ok(dir, "add", "hypothesis", "--re", "N10", "zz-withheld-hypothesis")
	t.Setenv("VHWB_ACTOR", "")
	mustContain(t, e.ok(dir, "show", "N10"), "zz-withheld-hypothesis")
	e.ok(dir, "handoff", "--to", "agent:r", "--purpose", "review")
	t.Setenv("VHWB_ACTOR", "agent:r")
	if out := e.ok(dir, "show", "N10"); strings.Contains(out, "zz-withheld") || !strings.Contains(out, "zz-owner-observation") {
		t.Fatalf("reviewer's show N10:\n%s", out)
	}
}

// Review of the "since" lines: a state that may predate the item is said as
// "now", never "since"; a late result is not said to predate the revision;
// a package does not name a private note through a decision on it.
func TestNowIsNotSince(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "o")
	e.ok(dir, "work", "park", "W1", "-m", "later")
	e.ok(dir, "handoff", "--to", "agent:a") // A2, prepared while parked
	out := e.ok(dir, "show", "A2")
	mustContain(t, out, "now:   the work item W1 is parked")
	if strings.Contains(out, "since: the work item") {
		t.Fatalf("parked before the package, said as since:\n%s", out)
	}
	e.ok(dir, "work", "reopen", "W1")
	e.ok(dir, "revise", "--base", "1", "--reason", "wider", "o2")
	t.Setenv("VHWB_ACTOR", "agent:a")
	e.ok(dir, "report", "A2", "--status", "done", "-m", "late") // R3, arrives under r2
	t.Setenv("VHWB_ACTOR", "")
	r := e.ok(dir, "show", "R3")
	mustContain(t, r, "objective was r2 when it arrived", "now:   the objective is r2; this answers r1")
	if strings.Contains(r, "since: the objective") {
		t.Fatalf("a late result:\n%s", r)
	}
	e.ok(dir, "note", "zz-private")                          // N4
	e.ok(dir, "add", "decision", "--re", "N4", "go with it") // N5
	e.ok(dir, "handoff", "--to", "agent:c", "--purpose", "implement")
	t.Setenv("VHWB_ACTOR", "agent:c")
	pkg := e.ok(dir, "show", "A6", "--raw")
	if strings.Contains(pkg, "N4") || strings.Contains(pkg, "zz-private") {
		t.Fatalf("the package names the private note:\n%s", pkg)
	}
	mustContain(t, pkg, "N5 (owner, under r2): go with it")
}

// The owner kept a private try and a note about it (note --re X). Opening X
// showed neither the note nor a later revision until X was shared: what is
// recorded about a run was read only from shared runs. The owner now finds
// both on X before sharing; after sharing, the note is still marked private
// on X and no participant, package or JSON for them carries it.
func TestANoteOnAPrivateTryIsFoundFromIt(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "o")
	pid := regexp.MustCompile(`\bp-[0-9a-f]{10}\b`).FindString(e.ok(dir, "projects", "--json"))
	page := func(id string) string {
		rec := httptest.NewRecorder()
		web.New(home.Home{Root: e.home}, nil).Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/p/"+pid+"/i/"+id, nil))
		return html.UnescapeString(rec.Body.String())
	}
	e.ok(dir, "run", "--private", "--", "echo", "a")         // X2
	e.ok(dir, "run", "--", "echo", "b")                      // X3
	e.ok(dir, "note", "--re", "X2", "zz-doubt-on-x2")        // N4
	e.ok(dir, "run", "--private", "--", "echo", "unrelated") // X5
	mustContain(t, e.ok(dir, "show", "X2"), "N4 private note by owner: zz-doubt-on-x2")
	mustContain(t, e.ok(dir, "show", "X2", "--json"), "zz-doubt-on-x2")
	mustContain(t, page("X2"), "N4 private note by owner: zz-doubt-on-x2")
	for _, id := range []string{"X3", "X5"} {
		if strings.Contains(e.ok(dir, "show", id), "zz-doubt") {
			t.Fatalf("show %s carries a note about X2", id)
		}
	}
	e.ok(dir, "revise", "--base", "1", "--reason", "r", "o2")
	mustContain(t, e.ok(dir, "show", "X2"), "the objective is now r2")
	pkg := e.ok(dir, "handoff", "--to", "agent:r", "--purpose", "review") // A6
	e.ok(dir, "share", "X2", "-m", "look at this")                        // N7
	mustContain(t, e.ok(dir, "show", "X2"), "shared by the owner in N7", "N4 private note by owner: zz-doubt-on-x2")
	mustContain(t, page("X2"), "N4 private note by owner")
	pkg2 := e.ok(dir, "handoff", "--to", "agent:s")
	t.Setenv("VHWB_ACTOR", "agent:r")
	for _, out := range []string{pkg, pkg2, e.ok(dir, "show", "X2"), e.ok(dir, "show", "X2", "--json"), e.ok(dir, "work", "show", "--json"), e.ok(dir, "show", "A6", "--raw")} {
		if strings.Contains(out, "zz-doubt") {
			t.Fatalf("a participant was given the owner's note:\n%s", out)
		}
	}
}

// A note --re an assignment or an attached file was stored and listed on the
// work item, but opening the assignment or the file did not show it (CLI
// text and JSON, web): only runs, results and entries read what was recorded
// about them. Now every item does; the package handed over is unchanged, a
// participant sees what was shared and not the owner's note, and an
// independent reviewer is not given an interpretation through it.
func TestANoteOnAnAssignmentOrFileIsFoundFromIt(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "o")
	pid := regexp.MustCompile(`\bp-[0-9a-f]{10}\b`).FindString(e.ok(dir, "projects", "--json"))
	page := func(id string) string {
		rec := httptest.NewRecorder()
		web.New(home.Home{Root: e.home}, nil).Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/p/"+pid+"/i/"+id, nil))
		return html.UnescapeString(rec.Body.String())
	}
	if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte("data\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.ok(dir, "handoff", "--to", "agent:a") // A2
	e.ok(dir, "attach", "f.txt")            // F3
	pkgBefore := e.ok(dir, "show", "A2", "--raw")
	e.ok(dir, "note", "--re", "A2", "zz-note-on-a2")              // N4
	e.ok(dir, "note", "--re", "F3", "zz-note-on-f3")              // N5
	e.ok(dir, "add", "observation", "--re", "A2", "zz-obs-on-a2") // N6
	t.Setenv("VHWB_ACTOR", "agent:x")
	e.ok(dir, "add", "hypothesis", "--re", "F3", "zz-hyp-on-f3") // N7
	t.Setenv("VHWB_ACTOR", "")
	for id, want := range map[string][]string{"A2": {"N4 private note by owner: zz-note-on-a2", "N6 observation by owner: zz-obs-on-a2"}, "F3": {"N5 private note by owner: zz-note-on-f3", "N7 hypothesis by agent:x: zz-hyp-on-f3"}} {
		mustContain(t, e.ok(dir, "show", id), want...)
		mustContain(t, page(id), want...)
		mustContain(t, e.ok(dir, "show", id, "--json"), "zz-note-on-"+strings.ToLower(id))
	}
	if after := e.ok(dir, "show", "A2", "--raw"); after != pkgBefore {
		t.Fatal("the package handed over changed")
	}
	t.Setenv("VHWB_ACTOR", "agent:a")
	out := e.ok(dir, "show", "A2") + e.ok(dir, "show", "A2", "--json") + e.ok(dir, "show", "F3") + e.ok(dir, "show", "F3", "--json")
	if strings.Contains(out, "zz-note") || !strings.Contains(out, "zz-obs-on-a2") {
		t.Fatalf("participant:\n%s", out)
	}
	t.Setenv("VHWB_ACTOR", "")
	e.ok(dir, "handoff", "--to", "agent:r", "--purpose", "review") // A8
	t.Setenv("VHWB_ACTOR", "agent:r")
	if out := e.ok(dir, "show", "F3") + e.ok(dir, "show", "F3", "--json"); strings.Contains(out, "zz-hyp") || strings.Contains(out, "zz-note") {
		t.Fatalf("independent reviewer:\n%s", out)
	}
}

// An agent that read the objective at r1 can say so; if the owner has
// revised meanwhile, its observation, reading or handoff is not recorded
// against r2. Without --seen nothing changes.
func TestSeenOnTheCommandLine(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "o")
	e.ok(dir, "handoff", "--to", "agent:a") // A2
	t.Setenv("VHWB_ACTOR", "agent:a")
	e.ok(dir, "report", "A2", "--status", "done", "-m", "done") // R3
	t.Setenv("VHWB_ACTOR", "")
	e.ok(dir, "revise", "--base", "1", "--reason", "moved", "o2")
	for _, args := range [][]string{{"add", "observation", "--seen", "1", "zz-obs"}, {"reconcile", "R3", "applies", "--seen", "1"}, {"handoff", "--to", "agent:b", "--brief", "zz-brief", "--seen", "1"}} {
		if out := e.fails(3, dir, args...); !strings.Contains(out, "written against revision 1, and it is now revision 2") {
			t.Fatalf("%v: %s", args, out)
		}
	}
	if out := e.ok(dir, "work", "show", "--json"); strings.Contains(out, "zz-") || strings.Contains(out, "agent:b") {
		t.Fatalf("something was recorded:\n%s", out)
	}
	mustContain(t, e.ok(dir, "reconcile", "R3", "applies", "--seen", "2"), "against objective r2")
	mustContain(t, e.ok(dir, "add", "observation", "zz-no-seen"), "observation recorded")
}
