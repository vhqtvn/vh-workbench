package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

// git rm --cached keeps the file in the tree and removes it from the index;
// Git then lists the path twice (deleted, untracked). Neither listing gives
// a patch that makes the receiver's tree the sender's, so naming the file is
// refused before anything is made, whether or not its content changed; left
// out, it is a kept change like any other. The old path of a staged rename
// made again is the same case.
func TestAFileRemovedFromTheIndexButKeptIsRefused(t *testing.T) {
	for _, content := range []string{"alpha\nbeta\nedited\n", "alpha\nbeta\n"} {
		e := newEnv(t)
		dir := e.project("sender", "x")
		git(t, dir, "rm", "-q", "--cached", "data.txt")
		write(t, filepath.Join(dir, "data.txt"), content)
		write(t, filepath.Join(dir, "case.sh"), "exit 1\n")
		mustContain(t, e.fails(2, dir, "handoff", "W1", "--to", "agent:next", "--include", "data.txt"),
			"data.txt cannot be handed over: it is removed from the index but still in your working tree")
		pkg := handOver(e, dir, "agent:next", "debug", "case.sh")
		mustNotContain(t, pkg, "data.txt")
		mustContain(t, e.ok(dir, "show", "A2", "--patch"), "case.sh")
	}
	// The old path of a staged rename, made again: the same two listings.
	e := newEnv(t)
	dir := e.project("sender", "x")
	git(t, dir, "mv", "data.txt", "moved.txt")
	write(t, filepath.Join(dir, "data.txt"), "again\n")
	mustContain(t, e.fails(2, dir, "handoff", "W1", "--to", "agent:next", "--include", "data.txt", "--include", "moved.txt"),
		"data.txt cannot be handed over: it is removed from the index but still in your working tree")
}

// A change only in the index: staged, then the working copy put back to the
// commit's content. What a patch carries is the working tree, which has no
// change there; naming the file is refused, and nothing is made.
func TestAChangeOnlyInTheIndexIsNotHandedOver(t *testing.T) {
	e := newEnv(t)
	dir := e.project("sender", "x")
	write(t, filepath.Join(dir, "data.txt"), "staged\n")
	git(t, dir, "add", "data.txt")
	write(t, filepath.Join(dir, "data.txt"), "alpha\nbeta\n")
	if !strings.HasPrefix(git(t, dir, "status", "--porcelain"), "MM data.txt") {
		t.Skip("git does not list it as staged and changed back")
	}
	mustContain(t, e.fails(2, dir, "handoff", "W1", "--to", "agent:next", "--include", "data.txt"),
		"data.txt cannot be handed over: a patch of it is empty")
}
