package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vhqtvn/vh-workbench/internal/gitx"
	"github.com/vhqtvn/vh-workbench/internal/store"
)

// A confirmation token stands for everything the preview showed: the
// files, the commit they sit on, the work item, the objective revision, the
// receiver, the purpose and the brief; and it is used once. A commit made
// between preview and confirmation (which could carry a change the preview
// said would stay with the sender) creates nothing; so does the same token
// for another receiver or brief, or a second time.
func TestAConfirmationTokenStandsForWholePreviewOnce(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "x")
	write(t, filepath.Join(dir, "case.txt"), "case\n")
	write(t, filepath.Join(dir, "README.md"), "KEPT-FIX\n")
	args := []string{"handoff", "--to", "agent:r", "--brief", "only the case", "--include", "case.txt"}
	tok := str(e.js(dir, args...), "token")
	git(t, dir, "commit", "-qam", "the fix") // README.md committed: it would now travel with the commit
	errb := e.fails(3, dir, append(args, "--parcel", tok)...)
	mustContain(t, errb, "nothing was handed over", "changed since the preview: the commit")
	git(t, dir, "reset", "-q", "--soft", "HEAD~1")

	for what, other := range map[string][]string{
		"the receiver": {"handoff", "--to", "agent:other", "--brief", "only the case", "--include", "case.txt"},
		"the brief":    {"handoff", "--to", "agent:r", "--brief", "everything", "--include", "case.txt"},
		"the purpose":  {"handoff", "--to", "agent:r", "--purpose", "debug", "--brief", "only the case", "--include", "case.txt"},
	} {
		mustContain(t, e.fails(3, dir, append(other, "--parcel", tok)...), "changed since the preview: "+what)
	}
	e.ok(dir, "work", "create", "other work") // the focus moves to W2
	mustContain(t, e.fails(3, dir, append(args, "--parcel", tok)...), "the work item (previewed for W1, now W")
	e.ok(dir, "work", "focus", "W1")
	a := e.js(dir, append(args, "--parcel", tok)...)
	id := str(a, "assignment", "id")
	if str(a, "assignment", "brief") != "only the case" || str(a, "assignment", "participant") != "agent:r" {
		t.Fatalf("made: %v", a["assignment"])
	}
	mustContain(t, e.fails(3, dir, append(args, "--parcel", tok)...), "already handed over as "+id)
}

// The printed confirmation is safe to paste into a POSIX shell: nothing in
// a brief expands, and a brief with a line break arrives as it was typed.
func TestThePrintedConfirmationIsShellSafe(t *testing.T) {
	brief := "only `id -un` and $HOME; 'quoted'\nsecond line"
	line, ok := shellLine([]string{"vhwb", "handoff", "W1", "--brief", brief, "--include", "a b.txt"})
	if !ok {
		t.Fatal("no line for a brief with a newline")
	}
	cmd := exec.Command("sh", "-c", `p() { for a in "$@"; do printf '%s\0' "$a"; done; }; p `+strings.TrimPrefix(line, "vhwb "))
	cmd.Env = append(os.Environ(), "HOME=/should/not/appear")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	want := []string{"handoff", "W1", "--brief", brief, "--include", "a b.txt"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("pasted, the command became %q", got)
	}
	if _, ok := shellLine([]string{"vhwb", "--brief", "a\x1b[2Jb"}); ok {
		t.Fatal("a line was printed for a brief with an escape character")
	}
}

// What cannot be carried as a patch is refused before anything is made: a
// path with a line break (it could write into the patch's header), a file
// git converts when storing it (the patch would not give these bytes), a
// nested repository (its patch is empty). Naming a symlink hands over the
// link, not what it points at.
func TestWhatAPatchCannotCarryIsRefusedFirst(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "x")
	bad := "t/x\ndiff --git a/evil b/evil"
	write(t, filepath.Join(dir, bad), "x\n")
	mustContain(t, e.fails(2, dir, "handoff", "--to", "agent:r", "--include", "t"), "control character", "cannot be handed over")

	e2 := newEnv(t)
	d2 := e2.project("p", "x")
	write(t, filepath.Join(d2, ".gitattributes"), "*.txt text=auto\n")
	git(t, d2, "add", ".gitattributes")
	git(t, d2, "commit", "-qm", "attrs")
	write(t, filepath.Join(d2, "crlf.txt"), "a\r\nb\r\n")
	mustContain(t, e2.fails(2, d2, "handoff", "--to", "agent:r", "--include", "crlf.txt"), "crlf.txt cannot be handed over: git converts it")
	git(t, d2, "init", "-q", filepath.Join(d2, "nested"))
	write(t, filepath.Join(d2, "nested", "f.txt"), "n\n")
	mustContain(t, e2.fails(2, d2, "handoff", "--to", "agent:r", "--include", "nested"), "cannot be handed over: a patch of it is empty")

	e3 := newEnv(t)
	d3 := e3.project("p", "x")
	write(t, filepath.Join(d3, "src", "secret_fix.go"), "KEPT\n")
	if err := os.Symlink("src", filepath.Join(d3, "alias")); err != nil {
		t.Fatal(err)
	}
	pre := e3.js(d3, "handoff", "--to", "agent:r", "--include", "alias")
	files := list(pre, "files")
	if len(files) != 1 || at(pre, "files", 0, "path") != "alias" {
		t.Fatalf("--include alias hands over %v", files)
	}
	mustNotContain(t, str(pre, "patch"), "KEPT", "secret_fix")
	a := e3.js(d3, "handoff", "--to", "agent:r", "--include", "alias", "--parcel", str(pre, "token"))
	clone := filepath.Join(t.TempDir(), "clone")
	git(t, d3, "clone", "-q", d3, clone)
	e3.ok(clone, "open", "--project", str(e3.js(d3, "status"), "project", "id"))
	cmd := exec.Command("git", "apply", "-")
	cmd.Dir, cmd.Stdin = clone, strings.NewReader(e3.ok(d3, "show", str(a, "assignment", "id"), "--patch"))
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git apply: %v\n%s", err, b)
	}
	if l, _ := os.Readlink(filepath.Join(clone, "alias")); l != "src" {
		t.Fatalf("alias arrived as %q", l)
	}
	c := e3.js(clone, "check", str(a, "assignment", "id"))
	if str(c, "source_relation") != "same" || len(list(c, "files_changed_since_handoff")) != 0 {
		t.Fatalf("the clone is not the assignment's source: %v", c)
	}
}

// An assignment made before senders chose files recorded every uncommitted
// path of the sender's tree, handed over or not. Another participant does
// not learn those names from it; its own participant still reads what it
// was given then.
func TestAnotherParticipantDoesNotReadAnOldAssignmentsFileNames(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "x")
	write(t, filepath.Join(dir, "SENDER-DRAFT.txt"), "d\n")
	src, err := gitx.Take(dir)
	if err != nil || src.Files["SENDER-DRAFT.txt"] == "" {
		t.Fatalf("snapshot: %v %v", src.Files, err)
	}
	st, _ := projectStore(t, e, dir)
	id, _ := st.ReserveID("A")
	if _, err := st.PublishAssignment(store.Assignment{ID: id, WorkID: "W1", IntentRev: 1, Participant: "agent:a", Purpose: "continue", Source: src, PackageSHA: strings.Repeat("0", 64), CreatedBy: "owner"}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	os.Remove(filepath.Join(dir, "SENDER-DRAFT.txt"))
	e.ok(dir, "handoff", "--to", "agent:b")
	t.Setenv("VHWB_ACTOR", "agent:b")
	seen := ""
	for _, a := range [][]string{{"work", "show", "--json"}, {"work", "show"}, {"check", id}, {"check", id, "--json"}} {
		seen += e.ok(dir, a...)
	}
	mustNotContain(t, seen, "SENDER-DRAFT")
	t.Setenv("VHWB_ACTOR", "agent:a")
	mustContain(t, e.ok(dir, "check", id, "--json"), "SENDER-DRAFT")
}
