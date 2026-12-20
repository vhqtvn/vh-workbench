package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vhqtvn/vh-workbench/internal/store"
)

// git apply on the receiver's side converts what attributes or
// configuration tell it to (line endings, ident, filters): such a file is
// refused before anything is made, as is a submodule's commit (git apply
// does not move it) and a parcel that leaves an uncommitted .gitattributes
// behind. A plain text=auto file with LF endings goes.
func TestWhatGitApplyWouldWriteOtherwiseIsRefused(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "x")
	write(t, filepath.Join(dir, ".gitattributes"), "*.crlf text eol=crlf\n*.id ident\n*.txt text=auto\n")
	git(t, dir, "add", ".gitattributes")
	git(t, dir, "commit", "-qm", "attrs")
	write(t, filepath.Join(dir, "a.crlf"), "x\n")
	write(t, filepath.Join(dir, "v.id"), "$Id$\n")
	write(t, filepath.Join(dir, "plain.txt"), "lf\n")
	mustContain(t, e.fails(2, dir, "handoff", "--to", "agent:r", "--include", "a.crlf"), "a.crlf cannot be handed over: its git attribute eol=crlf")
	mustContain(t, e.fails(2, dir, "handoff", "--to", "agent:r", "--include", "v.id"), "v.id cannot be handed over: its git attribute ident=set")
	e.ok(dir, "handoff", "--to", "agent:r", "--include", "plain.txt")

	// core.autocrlf=input converts only when storing: a LF file goes.
	git(t, dir, "config", "core.autocrlf", "input")
	e.ok(dir, "handoff", "--to", "agent:r", "--include", "plain.txt")
	git(t, dir, "config", "core.autocrlf", "true")
	mustContain(t, e.fails(2, dir, "handoff", "--to", "agent:r", "--include", "plain.txt"), "core.autocrlf=true converts line endings")
	git(t, dir, "config", "--unset", "core.autocrlf")
	// A text file that merely mentions a submodule line is a text file.
	write(t, filepath.Join(dir, "fixture.diff"), "-Subproject commit 0123456789012345678901234567890123456789\n")
	e.ok(dir, "handoff", "--to", "agent:r", "--include", "fixture.diff")

	// An uncommitted .gitattributes, kept or handed over: the receiver
	// applies under the committed rules, so it is committed first.
	write(t, filepath.Join(dir, ".gitattributes"), "# none\n")
	for _, inc := range [][]string{{"--include", "plain.txt"}, {"--include", "plain.txt", "--include", ".gitattributes"}} {
		mustContain(t, e.fails(2, dir, append([]string{"handoff", "--to", "agent:r"}, inc...)...), ".gitattributes is uncommitted, and a receiver applies a patch under the committed rules")
	}

	e2 := newEnv(t)
	d2 := e2.project("p", "x")
	sub := filepath.Join(d2, "sub")
	write(t, filepath.Join(sub, "f"), "1\n")
	git(t, sub, "init", "-q", "-b", "main")
	git(t, sub, "add", ".")
	git(t, sub, "commit", "-qm", "one")
	git(t, d2, "add", "sub")
	git(t, d2, "commit", "-qm", "with sub")
	write(t, filepath.Join(sub, "f"), "2\n")
	git(t, sub, "commit", "-qam", "two")
	mustContain(t, e2.fails(2, d2, "handoff", "--to", "agent:r", "--include", "sub"), "sub cannot be handed over: it is a submodule's commit")
}

// Only a preview recorded here can be confirmed: a token whose record is
// gone is refused, and so is one that another confirmation holds; each
// preview has its own token.
func TestATokenNeedsItsRecordedPreview(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "x")
	write(t, filepath.Join(dir, "case.txt"), "c\n")
	args := []string{"handoff", "--to", "agent:r", "--include", "case.txt"}
	tok := str(e.js(dir, args...), "token")
	prev := filepath.Join(e.home, "projects", str(e.js(dir, "status"), "project", "id"), "previews")
	if err := os.Remove(filepath.Join(prev, tok)); err != nil {
		t.Fatalf("the preview record is not where expected: %v", err)
	}
	mustContain(t, e.fails(3, dir, append(args, "--parcel", tok)...), "no preview with that token was recorded here")
	tok = str(e.js(dir, args...), "token")
	os.WriteFile(filepath.Join(prev, tok+".used"), nil, 0o600) // another confirmation holds it
	mustContain(t, e.fails(3, dir, append(args, "--parcel", tok)...), "being handed over by another command")
	// A confirmation that died holding it leaves it held; previewing again
	// gives a new token, which works.
	again := str(e.js(dir, args...), "token")
	if again == tok {
		t.Fatal("previewing again gave the same token")
	}
	e.ok(dir, append(args, "--parcel", again)...)
	if n := len(list(e.js(dir, "work", "show"), "assignments")); n != 1 {
		t.Fatalf("%d assignments", n)
	}
}

// A patch kept before senders chose files begins with the sender's git
// status, naming files that were never sent. Another participant cannot
// open it; the owner and that assignment's participant can, as stored.
func TestAnOldPatchStaysWithItsParticipant(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "x")
	old := "# git status --porcelain\n# ?? SENDER-DRAFT.txt\n"
	write(t, filepath.Join(dir, "old.patch"), old)
	e.ok(dir, "attach", "--copy", "old.patch")
	sha := str(e.js(dir, "show", "F2"), "resource", "sha256")
	os.Remove(filepath.Join(dir, "old.patch"))
	st, _ := projectStore(t, e, dir)
	id, _ := st.ReserveID("A")
	if _, err := st.PublishAssignment(store.Assignment{ID: id, WorkID: "W1", IntentRev: 1, Participant: "agent:a", Purpose: "continue", PatchSHA: sha, PackageSHA: sha, CreatedBy: "owner"}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	e.ok(dir, "handoff", "--to", "agent:b")
	t.Setenv("VHWB_ACTOR", "agent:b")
	errb := e.fails(1, dir, "show", id, "--patch")
	mustContain(t, errb, "only the owner and agent:a read it")
	mustNotContain(t, errb, "SENDER-DRAFT")
	t.Setenv("VHWB_ACTOR", "agent:a")
	if got := e.ok(dir, "show", id, "--patch"); got != old {
		t.Fatalf("agent:a got %q", got)
	}
	t.Setenv("VHWB_ACTOR", "")
	if got := e.ok(dir, "show", id, "--patch"); !strings.Contains(got, "SENDER-DRAFT") {
		t.Fatal("the owner cannot read it")
	}
}
