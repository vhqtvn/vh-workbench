package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// A parcel previewed, then changed by deleting a chosen file or adding a
// file under a chosen directory, is refused and the file is named.
func TestAParcelChangedByDeletionOrNewFileIsRefused(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "x")
	write(t, filepath.Join(dir, "data.txt"), "changed\n")
	write(t, filepath.Join(dir, "cases", "one.txt"), "1\n")
	tok := str(e.js(dir, "handoff", "--to", "agent:r", "--include", "data.txt", "--include", "cases"), "token")[:16]
	os.Remove(filepath.Join(dir, "data.txt"))
	errb := e.fails(3, dir, "handoff", "--to", "agent:r", "--include", "data.txt", "--include", "cases", "--parcel", tok)
	mustContain(t, errb, "changed since the preview: the files: data.txt")
	write(t, filepath.Join(dir, "data.txt"), "changed\n")
	write(t, filepath.Join(dir, "cases", "two.txt"), "2\n")
	errb = e.fails(3, dir, "handoff", "--to", "agent:r", "--include", "data.txt", "--include", "cases", "--parcel", tok)
	mustContain(t, errb, "changed since the preview: the files: cases/two.txt")
}
