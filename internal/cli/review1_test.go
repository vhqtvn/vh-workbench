package cli

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The tests in this file reproduce counterexamples from an independent
// review of 729e8ff. Each failed on that commit.

// aspect returns the status compare gives one aspect, checking that the
// text and the JSON say the same thing.
func aspect(t *testing.T, e *env, dir, a, b, name string) string {
	t.Helper()
	v := e.js(dir, "compare", a, b)
	st := ""
	for _, x := range list(v, "aspects") {
		if str(x, "name") == name {
			st = str(x, "status")
		}
	}
	if st == "" {
		t.Fatalf("compare %s %s has no aspect %q: %v", a, b, name, v["aspects"])
	}
	inList := false
	for _, n := range list(v, map[string]string{"same": "same", "different": "different", "unknown": "unknown"}[st]) {
		inList = inList || n == name
	}
	text := e.ok(dir, "compare", a, b)
	mark := map[string]string{"same": "same      ", "different": "DIFFERENT ", "unknown": "unknown   "}[st]
	if !inList || !strings.Contains(text, "\n"+mark+name+"\n") {
		t.Fatalf("%s: JSON says %s (listed: %v) but the text does not:\n%s", name, st, inList, text)
	}
	return st
}

// Counterexample 2: compare decided from display labels. "under r1" of two
// different work items read as the same objective; two assignments under the
// same revision read as different objectives; argv that differ only in
// spaces inside one argument read as the same command; a branch label read
// as a different source.
func TestCompareDecidesFromTheRecordsNotTheirLabels(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "Reader")
	e.ok(dir, "run", "--", "echo", "ok") // X2 on W1
	e.ok(dir, "work", "create", "Billing")
	e.ok(dir, "run", "--", "echo", "ok") // X4 on W3
	if st := aspect(t, e, dir, "X2", "X4", "work"); st != "different" {
		t.Fatalf("work: %s", st)
	}
	if st := aspect(t, e, dir, "X2", "X4", "objective"); st != "different" {
		t.Fatalf("two objectives with different text, both r1: %s", st)
	}
	// The same objective text in two work items is the same objective text;
	// a different work item alone does not make it different.
	e.ok(dir, "work", "create", "Reader")
	e.ok(dir, "run", "--", "echo", "ok") // X6 on W5
	if st := aspect(t, e, dir, "X2", "X6", "objective"); st != "same" {
		t.Fatalf("same objective text in two works: %s", st)
	}
	mustContain(t, e.ok(dir, "compare", "X2", "X6"), "DIFFERENT work", "W1", "W5")

	// Two assignments under the same revision: one objective, two assignments.
	e.ok(dir, "work", "focus", "W1")
	e.ok(dir, "handoff", "--to", "ann") // A7
	e.ok(dir, "handoff", "--to", "bob") // A8
	e.ok(dir, "run", "--for", "A7", "--", "echo", "ok")
	e.ok(dir, "run", "--for", "A8", "--", "echo", "ok")
	if st := aspect(t, e, dir, "X9", "X10", "objective"); st != "same" {
		t.Fatalf("same revision via two assignments: %s", st)
	}
	if st := aspect(t, e, dir, "X9", "X10", "assignment"); st != "different" {
		t.Fatalf("assignment: %s", st)
	}

	// One argument with two spaces is not the same command as one with one.
	e.ok(dir, "run", "--", "printf", "%s", "a  b") // X11
	e.ok(dir, "run", "--", "printf", "%s", "a b")  // X12
	if st := aspect(t, e, dir, "X11", "X12", "command"); st != "different" {
		t.Fatalf("command: %s", st)
	}
	mustContain(t, e.ok(dir, "compare", "X11", "X12"), "'a  b'")

	// A placeholder is not a value: a criterion that reads "(none stated)"
	// is not the absence of one.
	e.ok(dir, "run", "--", "true")                              // X13
	e.ok(dir, "run", "--checks", "(none stated)", "--", "true") // X14
	if st := aspect(t, e, dir, "X13", "X14", "criterion"); st != "different" {
		t.Fatalf("criterion: %s", st)
	}

	// Another branch name at the same clean commit: the same source, a
	// different label.
	git(t, dir, "checkout", "-q", "-b", "other")
	e.ok(dir, "run", "--", "true") // X15
	if st := aspect(t, e, dir, "X13", "X15", "source"); st != "same" {
		t.Fatalf("source at the same commit, other branch: %s", st)
	}
	if st := aspect(t, e, dir, "X13", "X15", "branch"); st != "different" {
		t.Fatalf("branch: %s", st)
	}
}

// Counterexample 3: two outputs larger than what is kept, equal at both ends
// and different in the middle, were reported "same output, byte for byte";
// --stdin-from fed the kept part with vhwb's marker to the judging command,
// which counted the marker as output.
func TestOutputsDifferingInTheDroppedPartAreNotTheSame(t *testing.T) {
	if testing.Short() {
		t.Skip("writes 2 x 32 MiB")
	}
	e := newEnv(t)
	dir := e.project("p", "Large")
	big := func(mid string) string {
		return `head -c 16777216 /dev/zero | tr '\0' x; printf ` + mid + `; head -c 16777216 /dev/zero | tr '\0' z`
	}
	e.ok(dir, "run", "--quiet", "--", "sh", "-c", big("a")) // X2
	e.ok(dir, "run", "--quiet", "--", "sh", "-c", big("b")) // X3
	e.ok(dir, "run", "--quiet", "--", "sh", "-c", big("a")) // X4
	if st := aspect(t, e, dir, "X2", "X3", "output"); st != "different" {
		t.Fatalf("outputs differing in the dropped middle: %s", st)
	}
	mustContain(t, e.ok(dir, "compare", "X2", "X3"), "the kept parts are identical")
	if st := aspect(t, e, dir, "X2", "X4", "output"); st != "same" {
		t.Fatalf("identical large outputs: %s", st)
	}
	x2 := e.js(dir, "show", "X2")
	if num(x2, "execution", "output_stream_size") != 33554433 || str(x2, "execution", "output_stream_sha") == "" {
		t.Fatalf("the whole output is not described: %v", at(x2, "execution"))
	}

	// The judging command does not silently get the kept part as if whole.
	errb := e.fails(1, dir, "run", "--stdin-from", "X2", "--", "wc", "-c")
	mustContain(t, errb, "X2", "not kept", "nothing was run", "--partial")
	mustContain(t, e.fails(1, dir, "show", "X5"), "not found")
	// Asked for explicitly, it runs, and the run says what it read.
	e.ok(dir, "run", "--quiet", "--partial", "--stdin-from", "X2", "--", "wc", "-c") // X5
	in := at(e.js(dir, "show", "X5"), "execution", "inputs", 0)
	if str(in, "from_run") != "X2" || at(in, "partial") != true || num(in, "omitted") != 1 {
		t.Fatalf("partial input not recorded: %v", in)
	}
	mustContain(t, e.ok(dir, "show", "X5"), "input     X2 stored output", "PARTIAL: 1 bytes X2 wrote were not kept")
	mustContain(t, e.ok(dir, "handoff", "--to", "agent:a"), "PARTIAL")

	// A record from before whole-output digests: truncated means unknown.
	forgetStreamDigest(t, e, dir, "X3")
	if st := aspect(t, e, dir, "X2", "X3", "output"); st != "unknown" {
		t.Fatalf("old truncated record: %s", st)
	}
	// Read with --partial, how much is missing comes from vhwb's own marker,
	// not from a digest the old record does not have (review of 632e404).
	in3 := at(runJSON(t, e, dir, "--quiet", "--partial", "--stdin-from", "X3", "--", "true"), "inputs", 0)
	if num(in3, "omitted") != 1 {
		t.Fatalf("omitted bytes of an old record: %v", in3)
	}
}

// forgetStreamDigest makes a run look like one recorded before vhwb kept a
// digest of the whole output.
func forgetStreamDigest(t *testing.T, e *env, dir, id string) {
	t.Helper()
	_, path := projectStore(t, e, dir)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE execution SET output_stream_sha=NULL, output_stream_size=NULL WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
}

// Small outputs: the whole output is kept, so old records compare as before.
func TestSmallOutputsOfOldRecordsStillCompare(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "o")
	e.ok(dir, "run", "--", "echo", "same") // X2
	e.ok(dir, "run", "--", "echo", "same") // X3
	forgetStreamDigest(t, e, dir, "X2")
	if st := aspect(t, e, dir, "X2", "X3", "output"); st != "same" {
		t.Fatalf("old small record: %s", st)
	}
	// Damaged kept bytes: unknown, not the recorded digest taken on trust.
	sha := str(e.js(dir, "show", "X3"), "execution", "output_sha")
	os.WriteFile(e.blobPath(dir, sha), []byte("emas\n"), 0o600)
	if st := aspect(t, e, dir, "X2", "X3", "output"); st != "unknown" {
		t.Fatalf("damaged output: %s", st)
	}
}

// Counterexample 1: after W1 was closed and focus moved to a new W4, the
// suggestion printed by compare X2 X3 recorded the re-judgement of X2 on W4,
// and returning to X2 showed no trace of it.
func TestAJudgementOfStoredOutputGoesWhereItWasMeant(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "Reader")
	e.ok(dir, "run", "--", "echo", "first")  // X2
	e.ok(dir, "run", "--", "echo", "second") // X3
	e.ok(dir, "work", "close", "W1", "-m", "closed")
	e.ok(dir, "work", "create", "New") // W4, focus

	// The suggestion names the work, and that W1 is closed.
	out := e.ok(dir, "compare", "X2", "X3")
	mustContain(t, out, "W1 is closed", "vhwb run W1 --stdin-from X2", "vhwb run W4 --stdin-from X2")
	// Without a destination it refuses before running anything.
	errb := e.fails(2, dir, "run", "--stdin-from", "X2", "--", "cat")
	mustContain(t, errb, "X2 is on W1, which is closed", "nothing was run", "vhwb run W1 --stdin-from X2", "vhwb run W4 --stdin-from X2")
	mustContain(t, e.fails(1, dir, "show", "X5"), "not found")

	// Using it on another work is a choice the caller names.
	_, errb, _ = e.run(dir, "run", "W4", "--stdin-from", "X2", "--", "cat") // X5
	mustContain(t, errb, "X2 is on W1; this run is recorded on W4")
	if str(e.js(dir, "show", "X5"), "execution", "work_id") != "W4" {
		t.Fatal("X5 not on W4")
	}
	// Returning to X2 shows it, wherever it was recorded.
	mustContain(t, e.ok(dir, "compare", "X2", "X3"), "X5  was given its output as stdin on W4")
	mustContain(t, e.ok(dir, "show", "X2"), "X5 on W4")

	// Recording on the closed work is said before it runs and reopens nothing.
	_, errb, _ = e.run(dir, "run", "W1", "--stdin-from", "X3", "--", "cat") // X6
	mustContain(t, errb, "W1 is closed; this run is recorded on it and W1 stays closed")
	if str(e.js(dir, "work", "show", "W1"), "work", "status") != "closed" {
		t.Fatal("W1 was reopened")
	}

	// A plain run whose focus is a closed work is refused, not filed there.
	e.ok(dir, "work", "focus", "W1")
	mustContain(t, e.fails(2, dir, "run", "--", "echo", "x"), "W1 is closed", "nothing was run")

	// Open source work, focus elsewhere: the judgement goes to the source's
	// work by the published rule, and says so before running.
	e.ok(dir, "work", "reopen", "W1")
	e.ok(dir, "work", "focus", "W4")
	_, errb, _ = e.run(dir, "run", "--stdin-from", "X2", "--", "cat") // X7
	mustContain(t, errb, "recorded on W1, the work of X2")
	if str(e.js(dir, "show", "X7"), "execution", "work_id") != "W1" {
		t.Fatal("X7 not on W1")
	}
	// After a revision it is attributed to the revision current then.
	e.ok(dir, "revise", "W1", "--base", "1", "--reason", "r", "Reader, revised")
	x := runJSON(t, e, dir, "--stdin-from", "X2", "--", "cat")
	if num(x, "objective_rev_at_request") != 2 || str(x, "work_id") != "W1" {
		t.Fatalf("not on W1 under r2: %v", x)
	}
	// --for names the destination too.
	aid := str(e.js(dir, "handoff", "W4", "--to", "agent:z"), "assignment", "id")
	x = runJSON(t, e, dir, "--for", aid, "--stdin-from", "X2", "--", "cat")
	if str(x, "work_id") != "W4" || str(x, "assignment_id") != aid {
		t.Fatalf("--for did not decide the destination: %v", x)
	}
}

// runJSON runs `vhwb run --json ARGS` (whose last words are the command).
func runJSON(t *testing.T, e *env, dir string, args ...string) map[string]any {
	t.Helper()
	var v map[string]any
	jsonUnmarshal(t, e.ok(dir, append([]string{"run", "--json"}, args...)...), &v)
	return v
}

// A private judgement is not shown, through the source run, to a participant.
func TestAPrivateJudgementIsNotListedOnItsSource(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "o")
	e.ok(dir, "run", "--", "echo", "a")                                                    // X2
	e.ok(dir, "run", "--private", "--stdin-from", "X2", "--checks", "my-own", "--", "cat") // X3
	mustContain(t, e.ok(dir, "show", "X2"), "X3")
	t.Setenv("VHWB_ACTOR", "agent:a")
	out := e.ok(dir, "show", "X2")
	cmp := e.ok(dir, "compare", "X2", "X2")
	if strings.Contains(out, "X3") || strings.Contains(cmp, "my-own") {
		t.Fatalf("private judgement shown:\n%s\n%s", out, cmp)
	}
}

// A file whose name looks like vhwb's label for stored output is a file.
func TestAFileNamedLikeStoredOutputIsNotAJudgement(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "o")
	e.ok(dir, "run", "--", "echo", "a") // X2
	write(t, filepath.Join(dir, "X2 (stored output)"), "other\n")
	e.ok(dir, "run", "--input", "X2 (stored output)", "--", "true") // X3
	if strings.Contains(e.ok(dir, "compare", "X2", "X2"), "X3") {
		t.Fatal("a file input was taken for a judgement of X2")
	}
	b, _ := json.Marshal(at(e.js(dir, "show", "X3"), "execution", "inputs"))
	if strings.Contains(string(b), "from_run") {
		t.Fatalf("file input marked as stored output: %s", b)
	}
}

// A run recorded by 729e8ff named the stored output it read by a label
// only. It is still found, by that label together with the digest, but as
// what it is: a candidate. A file bearing the label with the same bytes was
// recorded the same way, so the record cannot say which it was (it was
// listed as certainly read until a review of 66c397e; see
// TestAFileWithTheSameBytesAsStoredOutputIsNotItsReader).
func TestALegacyJudgementIsStillListed(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "o")
	e.ok(dir, "run", "--", "echo", "a")                 // X2
	e.ok(dir, "run", "--stdin-from", "X2", "--", "cat") // X3
	sha := str(e.js(dir, "show", "X2"), "execution", "output_sha")
	_, path := projectStore(t, e, dir)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	legacy := `[{"path":"X2 (stored output)","sha256":"` + sha + `","size":2}]`
	if _, err := db.Exec(`UPDATE execution SET inputs=? WHERE id='X3'`, legacy); err != nil {
		t.Fatal(err)
	}
	db.Close()
	mustContain(t, e.ok(dir, "show", "X2"), "maybe to  X3 on W1", "may also be a file of that name")
	if str(e.js(dir, "show", "X2"), "read_by", 0, "match") != "label_and_digest" {
		t.Fatal("a legacy reader is not marked as matched by label and digest")
	}
	mustContain(t, e.ok(dir, "compare", "X2", "X2"), "X3  may have been given its output (older record")
	// The same output read by an old and a new run is the same input.
	e.ok(dir, "run", "--stdin-from", "X2", "--", "cat") // X4
	if st := aspect(t, e, dir, "X3", "X4", "inputs"); st != "same" {
		t.Fatalf("old and new reader of X2: inputs %s", st)
	}
	if str(e.js(dir, "show", "X3"), "execution", "inputs", 0, "from_run") != "X2" {
		t.Fatal("old input not recognised in show")
	}
}

// Review of 632e404: judgements shown under a run kept their arguments apart
// only in show, not in compare; read_by was null; the hint was text only.
func TestJudgementsKeepTheirArgumentsAndJSONSaysWhatToDo(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "o")
	e.ok(dir, "run", "--", "printf", "a  b\n")                          // X2
	e.run(dir, "run", "--stdin-from", "X2", "--", "grep", "-q", "a  b") // X3
	e.run(dir, "run", "--stdin-from", "X2", "--", "grep", "-q", "a b")  // X4
	mustContain(t, e.ok(dir, "compare", "X2", "X2"), "`grep -q 'a  b'`", "`grep -q 'a b'`")
	v := e.js(dir, "compare", "X2", "X2")
	if !strings.Contains(fmt.Sprint(v["next"]), "vhwb run W1 --stdin-from X2") {
		t.Fatalf("JSON next: %v", v["next"])
	}
	e.ok(dir, "run", "--", "true") // X5
	if b, _ := json.Marshal(e.js(dir, "show", "X5")["read_by"]); string(b) != "[]" {
		t.Fatalf("read_by: %s", b)
	}
}

// Review of 632e404: with a closed focus, run was refused but note, add,
// attach and handoff recorded on the closed work item silently.
func TestNothingIsRecordedOnAClosedWorkItemUnlessNamed(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "o")
	e.ok(dir, "work", "close", "W1", "-m", "done")
	write(t, filepath.Join(dir, "f"), "x")
	for _, args := range [][]string{
		{"note", "afterthought"},
		{"add", "observation", "x"},
		{"attach", "f"},
		{"handoff", "--to", "agent:a"},
		{"run", "--", "true"},
	} {
		mustContain(t, e.fails(2, dir, args...), "W1 is closed (it is your focus)", "vhwb work reopen W1")
	}
	t.Setenv("VHWB_WORK", "W1")
	mustContain(t, e.fails(2, dir, "note", "x"), "W1 is closed (VHWB_WORK names it)")
	t.Setenv("VHWB_WORK", "")
	// Named, it is recorded there and W1 stays closed.
	e.ok(dir, "note", "W1", "afterthought")
	if str(e.js(dir, "work", "show", "W1"), "work", "status") != "closed" {
		t.Fatal("W1 reopened")
	}
}
