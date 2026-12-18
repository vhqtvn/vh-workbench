package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The owner's own sample next to the run a report relied on: one command
// says what is the same, what differs and what was never recorded, and
// shows the output lines that differ — here, that the two runs were judged
// by different criteria although the commands differ by one number.
func TestCompareTwoRunsByID(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "keep the reading position")
	write(t, filepath.Join(dir, "trial.sh"), "#!/bin/sh\nif [ \"$1\" -lt 91 ]; then echo 'reader in the middle'; echo 'position: FAIL (reading position kept)'; exit 1; fi\necho 'reader at the end'; echo 'position: PASS (newest message visible)'\n")
	os.Chmod(filepath.Join(dir, "trial.sh"), 0o755)
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "trial")
	e.run(dir, "run", "--checks", "mid-page at #90", "--", "./trial.sh", "90") // X2
	e.run(dir, "run", "--checks", "one row lower", "--", "./trial.sh", "91")   // X3

	out := e.ok(dir, "compare", "X2", "X3")
	mustContain(t, out,
		"DIFFERENT command", "DIFFERENT criterion", "DIFFERENT outcome", "DIFFERENT output",
		"same      source", "unknown   inputs",
		"-X2:2 position: FAIL (reading position kept)", "+X3:2 position: PASS (newest message visible)",
		"not explained", "Exit 0 means the command exited 0", "environment variables")
	v := e.js(dir, "compare", "X2", "X3")
	if strings.Join(toStrings(v["different"]), ",") != "command,criterion,outcome,output" || strings.Join(toStrings(v["unknown"]), ",") != "inputs" {
		t.Fatalf("JSON classification: %v / %v", v["different"], v["unknown"])
	}

	// Judge X3's stored output under the owner's criterion: a new run reads
	// the stored bytes; X3 is not run again and nothing about it changes.
	before, _ := json.Marshal(at(e.js(dir, "show", "X3"), "execution"))
	_, _, code := e.run(dir, "run", "--stdin-from", "X3", "--checks", "a reader at #91 keeps reading #91", "--", "grep", "-q", "reading position kept")
	if code != 1 {
		t.Fatalf("re-judging run: exit %d, want grep's 1", code)
	}
	// The record of X3 is unchanged; what is derived about it now names X4.
	x3 := e.js(dir, "show", "X3")
	if after, _ := json.Marshal(at(x3, "execution")); string(after) != string(before) {
		t.Fatalf("the judged run changed:\n%s\n%s", before, after)
	}
	if str(x3, "read_by", 0, "id") != "X4" {
		t.Fatalf("X3 does not say X4 read it: %v", x3["read_by"])
	}
	x4 := e.js(dir, "show", "X4")
	if str(x4, "execution", "inputs", 0, "from_run") != "X3" {
		t.Fatalf("re-judging run does not name what it read: %v", at(x4, "execution", "inputs"))
	}
	e.ok(dir, "add", "observation", "--re", "X3", "#91 is the last page: the trial judged it as 'at the end'")
	mustContain(t, e.ok(dir, "compare", "X2", "X3"), "recorded about X3:", "X4  was given its output as stdin", "N5  observation by owner")

	// Same run twice: everything the same, no diff.
	mustContain(t, e.ok(dir, "compare", "X2", "X2"), "same      output")

	// Output that no longer matches its digest is not compared.
	sha := str(e.js(dir, "show", "X3"), "execution", "output_sha")
	os.WriteFile(e.blobPath(dir, sha), []byte(strings.Repeat("z", 40)), 0o600)
	mustContain(t, e.ok(dir, "compare", "X2", "X3"), "unknown   output", "CORRUPT", "only verified output is compared")
	mustContain(t, e.fails(1, dir, "run", "--stdin-from", "X3", "--", "cat"), "cannot be used", "nothing was run")

	mustContain(t, e.fails(2, dir, "compare", "X2"), "usage: vhwb compare")
}

func toStrings(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}
