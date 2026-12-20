package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Every kind of uncommitted change a sender can choose arrives as it is in
// the sender's working tree: a change only staged, a staged change edited
// again, a new file, a deleted file, a rename (both of its paths), an
// executable bit, and a binary file. In a clone of the commit, `git apply`
// of the patch gives the source the assignment means.
func TestAParcelCarriesEveryKindOfChange(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "x")
	write(t, filepath.Join(dir, "staged.txt"), "s0\n")
	write(t, filepath.Join(dir, "both.txt"), "b0\n")
	write(t, filepath.Join(dir, "gone.txt"), "g\n")
	write(t, filepath.Join(dir, "old.txt"), "moved content\n")
	write(t, filepath.Join(dir, "run.sh"), "echo hi\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "more")

	write(t, filepath.Join(dir, "staged.txt"), "s1\n")
	git(t, dir, "add", "staged.txt")
	write(t, filepath.Join(dir, "both.txt"), "b1\n")
	git(t, dir, "add", "both.txt")
	write(t, filepath.Join(dir, "both.txt"), "b2\n")
	write(t, filepath.Join(dir, "new.txt"), "n\n")
	os.Remove(filepath.Join(dir, "gone.txt"))
	git(t, dir, "mv", "old.txt", "renamed.txt")
	os.Chmod(filepath.Join(dir, "run.sh"), 0o755)
	os.WriteFile(filepath.Join(dir, "blob.bin"), []byte{0, 1, 2, 0xff, 0, 'x'}, 0o644)
	write(t, filepath.Join(dir, "kept.txt"), "KEPT-MARKER\n")

	chosen := []string{"staged.txt", "both.txt", "new.txt", "gone.txt", "old.txt", "renamed.txt", "run.sh", "blob.bin"}
	args := []string{"handoff", "--to", "agent:r"}
	for _, c := range chosen {
		args = append(args, "--include", c)
	}
	tok := str(e.js(dir, args...), "token")[:16]
	a := e.js(dir, append(args, "--parcel", tok)...)
	id := str(a, "assignment", "id")
	patch := e.ok(dir, "show", id, "--patch")
	mustNotContain(t, patch+str(a, "package"), "KEPT-MARKER", "kept.txt")

	clone := filepath.Join(t.TempDir(), "clone")
	git(t, dir, "clone", "-q", dir, clone)
	e.ok(clone, "open", "--project", str(e.js(dir, "status"), "project", "id"))
	cmd := exec.Command("git", "apply", "-")
	cmd.Dir, cmd.Stdin = clone, strings.NewReader(patch)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git apply: %v\n%s", err, b)
	}
	for f, want := range map[string]string{"staged.txt": "s1\n", "both.txt": "b2\n", "new.txt": "n\n", "renamed.txt": "moved content\n", "blob.bin": "\x00\x01\x02\xff\x00x"} {
		if b, _ := os.ReadFile(filepath.Join(clone, f)); string(b) != want {
			t.Errorf("%s arrived as %q, want %q", f, b, want)
		}
	}
	for _, f := range []string{"gone.txt", "old.txt", "kept.txt"} {
		if _, err := os.Stat(filepath.Join(clone, f)); err == nil {
			t.Errorf("%s exists in the clone", f)
		}
	}
	if st, _ := os.Stat(filepath.Join(clone, "run.sh")); st == nil || st.Mode()&0o100 == 0 {
		t.Errorf("run.sh lost its executable bit")
	}
	t.Setenv("VHWB_ACTOR", "agent:r")
	if c := e.js(clone, "check", id); str(c, "source_relation") != "same" || len(list(c, "files_changed_since_handoff")) != 0 || at(c, "files_changed_known") != true {
		t.Fatalf("the clone with the patch is not the assignment's source: %v", c)
	}
}
