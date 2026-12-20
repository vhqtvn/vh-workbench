package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The executable bit is part of the source: a new script run before
// `chmod +x` (refused, 126) is not on the source handed over once the
// script goes executable; the run after it is; the receiver gets the bit,
// and their tree is the assignment's source.
func TestTheExecutableBitIsPartOfTheSourceHandedOver(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "x")
	git(t, dir, "config", "core.filemode", "true")
	script := filepath.Join(dir, "check.sh")
	write(t, script, "#!/bin/sh\nexit 0\n")
	os.Chmod(script, 0o644)
	if st, _ := os.Stat(script); st.Mode().Perm() != 0o644 {
		t.Skip("filesystem does not keep modes")
	}
	e.run(dir, "run", "--", "./check.sh") // X2: 126
	os.Chmod(script, 0o755)
	e.run(dir, "run", "--", "./check.sh") // X3: 0
	args := []string{"handoff", "--to", "agent:r", "--include", "check.sh"}
	a := e.js(dir, append(args, "--parcel", str(e.js(dir, args...), "token"))...)
	l := runLines(t, str(a, "package"), "X2", "X3")
	if kindOf(t, l["X3"]) != onGiven || kindOf(t, l["X2"]) == onGiven {
		t.Fatalf("X2:\n%s\nX3:\n%s", l["X2"], l["X3"])
	}
	id := str(a, "assignment", "id")
	clone := filepath.Join(t.TempDir(), "clone")
	git(t, dir, "clone", "-q", dir, clone)
	git(t, clone, "config", "core.filemode", "true")
	e.ok(clone, "open", "--project", str(e.js(dir, "status"), "project", "id"))
	cmd := exec.Command("git", "apply", "-")
	cmd.Dir, cmd.Stdin = clone, strings.NewReader(e.ok(dir, "show", id, "--patch"))
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git apply: %v\n%s", err, b)
	}
	if st, _ := os.Stat(filepath.Join(clone, "check.sh")); st.Mode().Perm()&0o100 == 0 {
		t.Fatal("check.sh arrived without its executable bit")
	}
	c := e.js(clone, "check", id)
	if str(c, "source_relation") != "same" || len(list(c, "files_changed_since_handoff")) != 0 {
		t.Fatalf("receiver: %v", c)
	}
	// Changing only the bit after the preview is a change of that file.
	pre := e.js(dir, args...)
	os.Chmod(script, 0o644)
	mustContain(t, e.fails(3, dir, append(args, "--parcel", str(pre, "token"))...), "changed since the preview: the files: check.sh")
}

// Git hands over the owner's executable bit and nothing else of the mode:
// 0655 is 100644 to it (and its owner cannot run it), 0700 is 100755. A
// run is on the source handed over when its file had the bit the receiver
// gets, whatever the group and other bits were.
func TestTheOwnersExecutableBitIsWhatGitHandsOver(t *testing.T) {
	e := newEnv(t)
	dir := e.project("sender", "x")
	git(t, dir, "config", "core.filemode", "true")
	p := filepath.Join(dir, "check.sh")
	write(t, p, "#!/bin/sh\nexit 0\n")
	modes := []os.FileMode{0o644, 0o655, 0o700, 0o755} // X2..X5
	for _, m := range modes {
		os.Chmod(p, m)
		if st, err := os.Stat(p); err != nil || st.Mode().Perm() != m {
			t.Skip("filesystem does not keep modes")
		}
		e.run(dir, "run", "--", "./check.sh")
	}
	ids := []string{"X2", "X3", "X4", "X5"}
	for _, final := range []os.FileMode{0o755, 0o655} {
		os.Chmod(p, final)
		args := []string{"handoff", "W1", "--to", "agent:next", "--budget", "100000", "--include", "check.sh"}
		sent := e.js(dir, append(args, "--parcel", str(e.js(dir, args...), "token"))...)
		patch := e.ok(dir, "show", str(sent, "assignment", "id"), "--patch")
		want := "new file mode 100644"
		if final&0o100 != 0 {
			want = "new file mode 100755"
		}
		mustContain(t, patch, want)
		l := runLines(t, str(sent, "package"), ids...)
		for i, m := range modes {
			on := kindOf(t, l[ids[i]]) == onGiven
			if on != (m&0o100 == final&0o100) {
				t.Errorf("handed over at %o, the run at %o:\n%s", final, m, l[ids[i]])
			}
		}
	}
}
