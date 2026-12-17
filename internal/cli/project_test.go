package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFreshHomeIsIsolatedAndLazy(t *testing.T) {
	e := newEnv(t)
	dir := e.repo("p")
	mustContain(t, e.fails(4, dir, "status"), "vhwb init")
	e.ok(dir, "doctor")
	if _, err := os.Stat(e.home); err == nil {
		t.Fatal("reading commands created the home directory")
	}
	e.ok(dir, "init")
	if _, err := os.Stat(filepath.Join(e.home, "registry.sqlite")); err != nil {
		t.Fatal("registry was not created under VHWB_HOME:", err)
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("HOME"), ".vhwb")); err == nil {
		t.Fatal("state leaked into $HOME/.vhwb although VHWB_HOME was set")
	}
}

func TestExistingProjectIsNotModified(t *testing.T) {
	e := newEnv(t)
	dir := e.repo("p")
	write(t, filepath.Join(dir, "AGENTS.md"), "project rules\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "agents")
	before := git(t, dir, "ls-files", "-s")

	e.ok(dir, "init")
	e.ok(dir, "work", "create", "do something")
	e.ok(dir, "handoff", "--to", "agent:a")
	e.ok(dir, "note", "a thought")
	e.ok(dir, "run", "--", "git", "--version")
	e.ok(dir, "attach", "data.txt")
	e.ok(dir, "report", "A2", "--status", "done", "-m", "did it")
	e.ok(dir, "work", "show")

	if st := git(t, dir, "status", "--porcelain", "--ignored"); st != "" {
		t.Fatalf("the repository was modified:\n%s", st)
	}
	if after := git(t, dir, "ls-files", "-s"); after != before {
		t.Fatal("the index changed")
	}
}

func TestRegistrationIsExplicit(t *testing.T) {
	e := newEnv(t)
	a, b := e.repo("a"), e.repo("b")
	e.ok(a, "init")
	// A sibling directory is not discovered or registered implicitly.
	e.fails(4, b, "status")
	e.fails(4, b, "work", "create", "x")
	// A subdirectory of a registered workspace resolves to it.
	sub := filepath.Join(a, "deep", "er")
	os.MkdirAll(sub, 0o755)
	if got := str(e.js(sub, "status"), "workspace"); got != a {
		t.Fatalf("subdirectory resolved to %q, want %q", got, a)
	}
	if n := len(listTop(e, a, "projects")); n != 1 {
		t.Fatalf("%d projects registered, want 1", n)
	}
}

func listTop(e *env, dir string, args ...string) []any {
	out := e.ok(dir, append(args, "--json")...)
	var v []any
	jsonUnmarshal(e.t, out, &v)
	return v
}

func TestTwoProjectsAreIndependent(t *testing.T) {
	e := newEnv(t)
	a := e.project("a", "objective of A")
	b := e.project("b", "objective of B")
	e.ok(a, "note", "secret thought about A")
	va, vb := e.js(a, "work", "show", "W1"), e.js(b, "work", "show", "W1")
	if str(va, "objective", "text") != "objective of A" || str(vb, "objective", "text") != "objective of B" {
		t.Fatal("projects share work state")
	}
	if str(va, "project_id") == str(vb, "project_id") {
		t.Fatal("projects share an id")
	}
	if len(list(vb, "private_notes")) != 0 {
		t.Fatal("a note from project A is visible in project B")
	}
}

func TestWorktreesShareProjectNotSource(t *testing.T) {
	e := newEnv(t)
	main := e.project("p", "the objective")
	wt := filepath.Join(e.base, "p-wt")
	git(t, main, "worktree", "add", "-q", "-b", "feature", wt)

	// Not bound implicitly, but recognised as the same repository on disk.
	mustContain(t, e.fails(4, wt, "status"), "another worktree of project", "vhwb open")
	mustContain(t, e.fails(1, wt, "init"), "another worktree")
	e.ok(wt, "open")

	if str(e.js(wt, "status"), "project", "id") != str(e.js(main, "status"), "project", "id") {
		t.Fatal("worktree bound to a different project")
	}
	write(t, filepath.Join(wt, "new.txt"), "x\n")
	git(t, wt, "add", ".")
	git(t, wt, "commit", "-q", "-m", "on feature")

	// Same work, different source identity per worktree.
	e.ok(wt, "work", "focus", "W1")
	am := e.js(main, "handoff", "--to", "m")
	aw := e.js(wt, "handoff", "--to", "w")
	if str(am, "assignment", "source", "head") == str(aw, "assignment", "source", "head") {
		t.Fatal("assignments from different worktrees recorded the same commit")
	}
	if str(aw, "assignment", "source", "branch") != "feature" || str(aw, "assignment", "source", "root") != wt {
		t.Fatalf("worktree assignment has wrong source: %v", at(aw, "assignment", "source"))
	}
	if str(aw, "assignment", "work_id") != "W1" || str(am, "assignment", "work_id") != "W1" {
		t.Fatal("worktrees do not share the work item")
	}
}

func TestDeclaredIdentifierGrantsNothing(t *testing.T) {
	e := newEnv(t)
	a := e.project("a", "private objective of A")
	e.ok(a, "note", "A's private thought")
	id := str(e.js(a, "status"), "project", "id")

	// An unrelated repository declares A's id in its tracked project file.
	b := e.repo("impostor")
	write(t, filepath.Join(b, ".vhwb", "project.yml"), "id: "+id+"\nname: a\n")

	mustNotContain(t, e.fails(4, b, "status"), "private objective")
	e.fails(4, b, "work", "show", "W1")
	e.fails(4, b, "show", "N2")
	mustContain(t, e.fails(4, b, "open"), "not proof of identity")
	mustContain(t, e.fails(1, b, "init"), "not proof of identity")
	if n := len(listTop(e, a, "projects")); n != 1 {
		t.Fatalf("%d projects, want 1", n)
	}
	// Only the owner's explicit statement binds it (a real clone or moved copy).
	e.ok(b, "open", "--project", id)
	mustContain(t, e.ok(b, "work", "show", "W1"), "private objective of A")
}

func TestUnknownDeclaredIdIsAdoptedOnInit(t *testing.T) {
	e := newEnv(t)
	dir := e.repo("clone")
	write(t, filepath.Join(dir, ".vhwb", "project.yml"), "id: p-0123456789\nname: shared-name\nreferences: [README.md]\n")
	v := e.js(dir, "init")
	if str(v, "project", "id") != "p-0123456789" || str(v, "project", "name") != "shared-name" {
		t.Fatalf("declared id not adopted: %v", v["project"])
	}
	e.ok(dir, "work", "create", "x")
	mustContain(t, e.ok(dir, "handoff", "--to", "a"), "Project reference: `README.md`")
}

func TestMovedWorkspaceKeepsItsState(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "survives a move")
	id := str(e.js(dir, "status"), "project", "id")
	moved := filepath.Join(e.base, "moved")
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	e.fails(4, moved, "status")
	mustContain(t, e.ok(moved, "doctor"), "is gone")
	e.ok(moved, "open", "--project", id)
	mustContain(t, e.ok(moved, "work", "show", "W1"), "survives a move")
}

func TestProjectFileIsOptInAndNeverOverwritten(t *testing.T) {
	e := newEnv(t)
	dir := e.repo("p")
	e.ok(dir, "init", "--write-project-file")
	b, err := os.ReadFile(filepath.Join(dir, ".vhwb", "project.yml"))
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, string(b), "id: p-")
	if entries, _ := os.ReadDir(filepath.Join(dir, ".vhwb")); len(entries) != 1 {
		t.Fatalf(".vhwb contains %d entries, want only project.yml", len(entries))
	}

	other := e.repo("q")
	write(t, filepath.Join(other, ".vhwb", "project.yml"), "id: p-aaaaaaaaaa\n# my comment\n")
	e.ok(other, "init", "--write-project-file")
	got, _ := os.ReadFile(filepath.Join(other, ".vhwb", "project.yml"))
	mustContain(t, string(got), "# my comment")
}

func TestAgentInstructionsAreNotSilentlyOverwritten(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "x")
	rel := filepath.Join(dir, ".claude", "skills", "vhwb", "SKILL.md")

	// A file vhwb did not write is preserved.
	write(t, rel, "my own skill\n")
	mustContain(t, e.fails(1, dir, "agent", "install"), "left untouched")
	if b, _ := os.ReadFile(rel); string(b) != "my own skill\n" {
		t.Fatal("pre-existing file was overwritten")
	}
	os.Remove(rel)

	e.ok(dir, "agent", "install")
	mustContain(t, e.ok(dir, "agent", "install"), "already current")

	// The owner's edit to a file vhwb wrote is preserved too.
	orig, _ := os.ReadFile(rel)
	write(t, rel, string(orig)+"\nmy addition\n")
	e.fails(1, dir, "agent", "install")
	if b, _ := os.ReadFile(rel); string(b) != string(orig)+"\nmy addition\n" {
		t.Fatal("edited file was overwritten")
	}
	e.ok(dir, "agent", "install", "--force")
	if b, _ := os.ReadFile(rel); string(b) != string(orig) {
		t.Fatal("--force did not restore the built-in content")
	}

	// A symlink at the path is never followed.
	os.Remove(rel)
	victim := filepath.Join(e.base, "victim")
	write(t, victim, "untouched\n")
	os.Symlink(victim, rel)
	e.fails(1, dir, "agent", "install", "--force")
	if b, _ := os.ReadFile(victim); string(b) != "untouched\n" {
		t.Fatal("wrote through a symlink")
	}

	// An agent cannot install integration files.
	t.Setenv("VHWB_ACTOR", "agent:x")
	e.fails(1, dir, "agent", "install", "--target", "opencode")
}
