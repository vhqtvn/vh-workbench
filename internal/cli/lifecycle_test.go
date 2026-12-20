package cli

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/vhqtvn/vh-workbench/internal/home"
	"github.com/vhqtvn/vh-workbench/internal/store"
)

// projectStore opens the state store of the project bound at dir.
func projectStore(t *testing.T, e *env, dir string) (*store.Store, string) {
	t.Helper()
	id := str(e.js(dir, "status"), "project", "id")
	p := home.Home{Root: e.home}.ProjectState(id)
	s, err := store.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, p
}

func TestGitRevisionIsResolvedNotBranchName(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "x")
	head := git(t, dir, "rev-parse", "HEAD")
	a := e.js(dir, "handoff", "--to", "agent:a")
	if got := str(a, "assignment", "source", "head"); got != head {
		t.Fatalf("assignment pinned %q, want %q", got, head)
	}
	if str(a, "assignment", "source", "branch") != "main" || at(a, "assignment", "source", "dirty") != nil {
		t.Fatalf("unexpected source: %v", at(a, "assignment", "source"))
	}

	// The branch moves on. The assignment still means the original commit.
	write(t, filepath.Join(dir, "more.txt"), "x\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "second")
	c := e.js(dir, "check", "A2")
	if c["branch_moved"] != true || str(c, "source_relation") != "descendant" || str(c, "assignment", "source", "head") != head {
		t.Fatalf("branch movement not reported: %v", c)
	}
	mustContain(t, e.ok(dir, "check", "A2"), "has moved since handoff", head)

	// Detached HEAD: there is no branch name to rely on at all.
	git(t, dir, "checkout", "-q", "--detach", head)
	d := e.js(dir, "handoff", "--to", "agent:b")
	if str(d, "assignment", "source", "head") != head || str(d, "assignment", "source", "branch") != "" {
		t.Fatalf("detached source wrong: %v", at(d, "assignment", "source"))
	}
}

func TestMismatchedSourceRevisionIsRecorded(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "x")
	write(t, filepath.Join(dir, "f.txt"), "1\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "second")
	e.ok(dir, "handoff", "--to", "agent:a") // A2 pinned to "second"

	// The participant ends up on history that does not contain that commit.
	git(t, dir, "reset", "-q", "--hard", "HEAD~1")
	write(t, filepath.Join(dir, "g.txt"), "2\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "other line of history")

	out := e.ok(dir, "report", "A2", "--status", "done", "-m", "done elsewhere")
	mustContain(t, out, "does not contain commit")
	r := e.js(dir, "show", "R3")
	if str(r, "source_relation") != "diverged" {
		t.Fatalf("relation = %q, want diverged", str(r, "source_relation"))
	}
	mustContain(t, attention(e, dir), "R3", "does not contain the commit")
	mustContain(t, e.ok(dir, "check", "A2"), "DOES NOT contain the handoff commit")
}

func TestDirtyWorkingTreeIsPartOfSourceIdentity(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "x")
	write(t, filepath.Join(dir, "data.txt"), "alpha\nCHANGED\n")
	write(t, filepath.Join(dir, "untracked.txt"), "one\n")
	// Uncommitted changes go with an assignment only when the sender
	// chooses them, after a preview, by digest.
	pre := e.js(dir, "handoff", "--to", "agent:a", "--include", "data.txt", "--include", "untracked.txt")
	tok := str(pre, "digest")[:16]
	a := e.js(dir, "handoff", "--to", "agent:a", "--include", "data.txt", "--include", "untracked.txt", "--parcel", tok)
	src := at(a, "assignment", "source")
	if at(src, "dirty") != true || num(src, "untracked") != 1 || str(src, "dirty_hash") == "" {
		t.Fatalf("dirty state not captured: %v", src)
	}
	mustContain(t, str(a, "package"), "Uncommitted changes handed over", "`untracked.txt` (new file)", "vhwb show A2 --patch")
	mustContain(t, e.ok(dir, "show", "A2", "--patch"), "+CHANGED", "untracked.txt", "+one")

	// Same commit, different uncommitted content => different identity.
	write(t, filepath.Join(dir, "untracked.txt"), "two\n")
	pre = e.js(dir, "handoff", "--to", "agent:b", "--include", ".")
	b := e.js(dir, "handoff", "--to", "agent:b", "--include", ".", "--parcel", str(pre, "digest")[:16])
	if str(b, "assignment", "source", "head") != str(src, "head") {
		t.Fatal("commit changed unexpectedly")
	}
	if str(b, "assignment", "source", "dirty_hash") == str(src, "dirty_hash") {
		t.Fatal("changing an untracked file did not change the source fingerprint")
	}
	mustContain(t, e.ok(dir, "check", "A2"), "uncommitted changes differ", "paths Git lists as changed since the handoff source", "untracked.txt")

	// Committing the same content leaves a commit-to-commit comparison.
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "commit it")
	c := e.js(dir, "check", "A2")
	if got := list(c, "files_changed_since_handoff"); c["files_changed_known"] != true || len(got) != 2 {
		t.Fatalf("changed files after commit = %v", got)
	}
}

func TestNoteNeverChangesIntent(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "the original objective")
	e.ok(dir, "note", "Actually we should rewrite everything in Rust. New objective: rewrite.")
	e.ok(dir, "add", "observation", "the objective should be different")
	e.ok(dir, "add", "proposal", "change the objective to X")
	v := e.js(dir, "work", "show")
	if num(v, "objective", "rev") != 1 || str(v, "objective", "text") != "the original objective" || len(list(v, "objective_history")) != 1 {
		t.Fatalf("an entry changed the objective: %v", v["objective"])
	}
	mustNotContain(t, str(e.js(dir, "handoff", "--to", "a"), "package"), "Rust")
}

func TestConcurrentRevisionIsRefusedNotMerged(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "v1")
	// Two parties both read r1 and decide to revise.
	e.ok(dir, "revise", "--base", "1", "--reason", "first", "v2 from the phone")
	errOut := e.fails(3, dir, "revise", "--base", "1", "--reason", "second", "v2 from the laptop")
	mustContain(t, errOut, "objective changed since revision 1", "Nothing was written", "--base 2")
	v := e.js(dir, "work", "show")
	if str(v, "objective", "text") != "v2 from the phone" || len(list(v, "objective_history")) != 2 {
		t.Fatalf("lost or merged a revision: %v", v["objective_history"])
	}
	// Having read r2, the second party can now revise deliberately.
	e.ok(dir, "revise", "--base", "2", "--reason", "second, after reading", "v3")
	if h := list(e.js(dir, "work", "show"), "objective_history"); len(h) != 3 || str(h[0], "text") != "v1" || str(h[1], "text") != "v2 from the phone" {
		t.Fatalf("history rewritten: %v", h)
	}
}

func TestConcurrentRevisionRaceHasExactlyOneWinner(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "v1")
	_, path := projectStore(t, e, dir)
	const n = 8
	var wg sync.WaitGroup
	wins, conflicts := make(chan string, n), make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			s, err := store.Open(path) // a separate connection, as a separate process would have
			if err != nil {
				conflicts <- err
				return
			}
			defer s.Close()
			text := "candidate " + string(rune('a'+i))
			if _, err := s.Revise("W1", 1, text, "race", "owner"); err != nil {
				conflicts <- err
			} else {
				wins <- text
			}
		}(i)
	}
	wg.Wait()
	close(wins)
	close(conflicts)
	if len(wins) != 1 {
		t.Fatalf("%d revisions from the same base succeeded, want exactly 1", len(wins))
	}
	for err := range conflicts {
		var rc *store.RevisionConflict
		if !asConflict(err, &rc) {
			t.Fatalf("loser got %v, want a RevisionConflict", err)
		}
	}
	if got := str(e.js(dir, "work", "show"), "objective", "text"); got != <-wins {
		t.Fatalf("stored objective %q is not the winner's", got)
	}
}

func TestLateResultKeepsItsMeaning(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "reduce latency")
	e.ok(dir, "handoff", "--to", "agent:a", "--purpose", "implement") // A2 under r1
	out := e.ok(dir, "revise", "--reason", "trial showed the real problem", "preserve reading position")
	mustContain(t, out, "A2 (agent:a) is still out under r1")
	mustContain(t, attention(e, dir), "A2", "may still be working toward the old objective")

	out = e.ok(dir, "report", "A2", "--status", "done", "-m", "latency cut by 80%", "--as", "agent:a")
	mustContain(t, out, "answering objective r1", "objective changed while you worked", "not counted toward r2")

	v := e.js(dir, "work", "show")
	r := at(v, "results", 0)
	if num(r, "intent_rev") != 1 || num(r, "received_intent_rev") != 2 || at(r, "earlier_objective") != true || at(r, "arrived_after_revision") != true {
		t.Fatalf("late result mislabelled: %v", r)
	}
	if str(r, "author") != "agent:a" || str(r, "assignment_id") != "A2" || str(r, "body") != "latency cut by 80%" {
		t.Fatalf("attribution lost: %v", r)
	}
	// Kept and visible, but not counted toward the new objective by itself.
	mustContain(t, attention(e, dir), "R3", "counts for nothing under r2 until reconciled")
	text := e.ok(dir, "work", "show")
	mustContain(t, text, "answers EARLIER objective r1", "arrived after the objective changed")
	if i, j := strings.Index(text, "ESTABLISHED"), strings.Index(text, "R3  [done]"); i >= 0 && j > i && j < strings.Index(text, "CLAIMED") {
		t.Fatal("a participant's report is listed as established")
	}

	// The owner reconciles it deliberately; only then does the flag clear.
	t.Setenv("VHWB_ACTOR", "agent:a")
	e.fails(1, dir, "reconcile", "R3", "applies")
	t.Setenv("VHWB_ACTOR", "")
	e.ok(dir, "reconcile", "R3", "evidence-only", "-m", "latency gain is real, keep it")
	mustNotContain(t, attention(e, dir), "R3")
	rr := at(e.js(dir, "work", "show"), "results", 0, "reconciled")
	if str(rr, "verdict") != "evidence-only" || num(rr, "intent_rev") != 2 {
		t.Fatalf("reconciliation wrong: %v", rr)
	}
	// A further revision makes the judgment stale again: it was made against r2.
	e.ok(dir, "revise", "--reason", "again", "third objective")
	mustContain(t, attention(e, dir), "R3")
}

func TestDuplicateAndConflictingDelivery(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "x")
	e.ok(dir, "handoff", "--to", "agent:a")
	first := e.js(dir, "report", "A2", "--status", "done", "-m", "result text", "--key", "k1")
	again := e.js(dir, "report", "A2", "--status", "done", "-m", "result text", "--key", "k1")
	if again["duplicate"] != true || str(again, "result", "id") != str(first, "result", "id") {
		t.Fatalf("retry was not idempotent: %v", again)
	}
	// Same content without a key is also the same delivery.
	e.ok(dir, "handoff", "--to", "agent:b")
	e.ok(dir, "report", "A4", "--status", "partial", "-m", "half")
	if e.js(dir, "report", "A4", "--status", "partial", "-m", "half")["duplicate"] != true {
		t.Fatal("identical keyless redelivery created a second result")
	}

	// Same key, different content: refused, the first stands.
	mustContain(t, e.fails(3, dir, "report", "A2", "--status", "failed", "-m", "something else", "--key", "k1"), "Nothing was overwritten")
	if got := str(e.js(dir, "show", "R3"), "body"); got != "result text" {
		t.Fatalf("first delivery was altered: %q", got)
	}

	// A genuinely different further report is kept alongside, and flagged.
	e.ok(dir, "report", "A2", "--status", "failed", "-m", "on reflection it does not work")
	v := e.js(dir, "work", "show")
	if len(list(v, "results")) != 3 {
		t.Fatalf("%d results, want 3", len(list(v, "results")))
	}
	if at(v, "results", 0, "differs_from_other_report") != true {
		t.Fatal("differing reports on one assignment are not flagged")
	}
	mustContain(t, attention(e, dir), "A2: 2 differing reports")
}

func TestUnknownAssignment(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "x")
	mustContain(t, e.fails(1, dir, "report", "A99", "--status", "done", "-m", "orphan"), "assignment A99: not found", "nothing was recorded")
	e.fails(1, dir, "check", "A99")
	e.fails(1, dir, "run", "--for", "A99", "--", "true")
	e.fails(1, dir, "add", "observation", "--for", "A99", "x")
	v := e.js(dir, "work", "show")
	if len(list(v, "results"))+len(list(v, "executions"))+len(list(v, "observations")) != 0 {
		t.Fatal("something was recorded against an unknown assignment")
	}
	// An assignment of another project is unknown here, even with a valid-looking id.
	other := e.project("q", "y")
	e.ok(other, "handoff", "--to", "agent:z") // A2 in q
	e.ok(other, "handoff", "--to", "agent:z") // A3 in q
	e.fails(1, dir, "report", "A3", "--status", "done", "-m", "wrong project")
}

func TestOwnerAuthorityIsNotAvailableToParticipants(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "the objective")
	e.ok(dir, "handoff", "--to", "agent:a")
	e.ok(dir, "note", "owner's private thought")
	t.Setenv("VHWB_ACTOR", "agent:a")
	for _, args := range [][]string{
		{"revise", "new objective"}, {"note", "x"}, {"correct", "x"}, {"add", "decision", "x"}, {"add", "outcome", "x"},
		{"withdraw", "A2"}, {"work", "close"}, {"show", "N3"},
	} {
		e.fails(1, dir, args...)
	}
	// What a participant may do: question, observe, propose, and see shared state.
	e.ok(dir, "add", "proposal", "--for", "A2", "the objective itself looks wrong because ...")
	v := e.js(dir, "work", "show")
	if len(list(v, "private_notes")) != 0 || strings.Contains(e.ok(dir, "work", "show"), "private thought") {
		t.Fatal("a participant can read the owner's private notes")
	}
	if str(v, "proposals", 0, "author") != "agent:a" || num(v, "objective", "rev") != 1 {
		t.Fatalf("proposal misattributed or objective changed: %v", v["proposals"])
	}
	t.Setenv("VHWB_ACTOR", "")
	mustContain(t, attention(e, dir), "N4: proposal by agent:a has no decision yet")
	e.ok(dir, "add", "decision", "--re", "N4", "no, keep the objective")
	mustNotContain(t, attention(e, dir), "N4")
}

func TestUnavailableParticipantLeavesWorkOpen(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "x")
	e.ok(dir, "handoff", "--to", "local:model-that-is-down")
	v := e.js(dir, "work", "show")
	if at(v, "assignments", 0, "awaiting_report") != true || len(list(v, "results")) != 0 {
		t.Fatalf("silent participant treated as done: %v", v["assignments"])
	}
	mustContain(t, e.ok(dir, "work", "show"), "local:model-that-is-down has not reported")
	mustContain(t, e.ok(dir, "status"), "awaiting reports: [A2]")
	// Withdrawing records the owner's choice; it fabricates no result and deletes nothing.
	e.ok(dir, "withdraw", "A2", "-m", "runtime gone")
	v = e.js(dir, "work", "show")
	if str(v, "assignments", 0, "status") != "withdrawn" || len(list(v, "results")) != 0 || str(v, "work", "status") != "active" {
		t.Fatalf("withdraw changed more than the assignment: %v", v)
	}
	// And the participant coming back late is still heard.
	mustContain(t, e.ok(dir, "report", "A2", "--status", "partial", "-m", "back online, here is what I had"), "had been withdrawn; your report was kept")
}

func TestCorruptAndUnsupportedStateIsReportedAndLeftAlone(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "precious work")
	s, path := projectStore(t, e, dir)
	s.Close()

	// A store written by a newer vhwb.
	db, _ := sql.Open("sqlite", path)
	db.Exec(`PRAGMA user_version = 99`)
	db.Close()
	mustContain(t, e.fails(1, dir, "work", "show"), path, "schema version 99", "newer vhwb", "left untouched")
	if out, _, code := e.run(dir, "doctor"); code != 1 || !strings.Contains(out, "schema version 99") {
		t.Fatalf("doctor did not fail on the unsupported store (exit %d):\n%s", code, out)
	}
	db, _ = sql.Open("sqlite", path)
	db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, store.SchemaVersion()))
	db.Close()
	mustContain(t, e.ok(dir, "work", "show"), "precious work")

	// Unreadable stored data inside an otherwise valid store.
	db, _ = sql.Open("sqlite", path)
	e.ok(dir, "handoff", "--to", "a")
	db.Exec(`UPDATE assignment SET source = '{not json'`)
	db.Close()
	mustContain(t, e.fails(1, dir, "work", "show"), "assignment A2 has an unreadable source snapshot")

	// A file that is not a database at all.
	garbage := []byte("this is not sqlite\n")
	os.Remove(path + "-wal")
	os.Remove(path + "-shm")
	os.WriteFile(path, garbage, 0o600)
	mustContain(t, e.fails(1, dir, "status"), path, "left untouched")
	if b, _ := os.ReadFile(path); string(b) != string(garbage) {
		t.Fatal("the unreadable file was modified")
	}

	// A registered project whose state file is gone.
	os.Remove(path)
	mustContain(t, e.fails(1, dir, "status"), "is missing", "restore")
	if _, err := os.Stat(path); err == nil {
		t.Fatal("a missing state file was silently recreated empty")
	}
}

func TestSwappedStateFileIsRejected(t *testing.T) {
	e := newEnv(t)
	a := e.project("a", "A's objective")
	b := e.project("b", "B's objective")
	_, pa := projectStore(t, e, a)
	_, pb := projectStore(t, e, b)
	data, _ := os.ReadFile(pa)
	for _, suffix := range []string{"", "-wal", "-shm"} {
		os.Remove(pb + suffix)
	}
	os.WriteFile(pb, data, 0o600)
	mustContain(t, e.fails(1, b, "work", "show"), "belongs to project")
}
