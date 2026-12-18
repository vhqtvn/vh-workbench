package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Reproduces a review of 311499a: handoff --out into a directory that does
// not exist failed with only {"error","exit"} after the assignment had been
// created, so a caller could not tell that A2 existed and ran it again.
func TestHandoffExportFailureNamesWhatWasCreated(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "Restore position")

	out, errb, code := e.run(dir, "handoff", "--to", "lab", "--out", "missing/package", "--json")
	if code != 1 {
		t.Fatalf("exit %d, want 1 (unchanged contract)\n%s", code, errb)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if str(v, "assignment", "id") != "A2" || at(v, "export", "written") != false ||
		str(v, "export", "retrieve") != "vhwb show A2 --raw" || str(v, "export", "error") == "" {
		t.Fatalf("JSON does not say what was created and how to get it: %v", v["export"])
	}

	_, errb, code = e.run(dir, "handoff", "--to", "lab", "--out", "missing/package")
	if code != 1 {
		t.Fatalf("text: exit %d", code)
	}
	mustContain(t, errb, "A3 WAS created", "vhwb show A3 --raw > missing/package", "second assignment")

	// Recovery is exactly the one assignment: no new one is made.
	os.MkdirAll(filepath.Join(dir, "missing"), 0o755)
	pkg := e.ok(dir, "show", "A2", "--raw")
	os.WriteFile(filepath.Join(dir, "missing", "package"), []byte(pkg), 0o600)
	if n := len(at(e.js(dir, "work", "show"), "assignments").([]any)); n != 2 {
		t.Fatalf("%d assignments after recovery, want the 2 already made", n)
	}

	// A successful export says so.
	v = e.js(dir, "handoff", "--to", "lab", "--out", "missing/ok.md")
	if at(v, "export", "written") != true {
		t.Fatalf("export: %v", v["export"])
	}
}

// When the text that is never cut fits the budget but the manifest pushes
// the package over, the overrun is still stated: in the package, on stderr
// and in JSON, and the numbers are the real ones.
func TestOverrunCausedOnlyByTheManifestIsReported(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "Restore position")
	v := e.js(dir, "handoff", "--to", "lab", "--budget", "100000")
	mandatory := int(at(v, "manifest", "mandatory").(float64))
	budget := mandatory + 5 // the mandatory part fits, the manifest does not
	b := itoa(budget)
	v = e.js(dir, "handoff", "--to", "lab", "--budget", b)
	pkg := str(v, "package")
	size, over := int(at(v, "manifest", "size").(float64)), int(at(v, "manifest", "overrun").(float64))
	if int(at(v, "manifest", "mandatory").(float64)) > budget {
		t.Skip("mandatory part grew between handoffs") // ids differ by a digit at most
	}
	if size != len(pkg) || over != len(pkg)-budget || over <= 0 {
		t.Fatalf("size %d overrun %d, package %d bytes, budget %d", size, over, len(pkg), budget)
	}
	mustContain(t, pkg, "whole package is "+itoa(len(pkg))+" bytes: "+itoa(over)+" over the budget")
	_, errb, _ := e.run(dir, "handoff", "--to", "lab", "--budget", b)
	mustContain(t, errb, "over the budget")
}

// Reproduces a review of 311499a: after withdraw, check --exit-code returned
// 0 and its text did not mention the withdrawal.
func TestCheckSaysTheAssignmentWasWithdrawn(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "Restore position")
	e.ok(dir, "handoff", "--to", "agent:lab")
	if out := e.ok(dir, "check", "A2"); strings.Contains(out, "WITHDRAWN") {
		t.Fatalf("an open assignment reads as withdrawn:\n%s", out)
	}
	e.ok(dir, "withdraw", "A2", "-m", "covered elsewhere")
	out, _, code := e.run(dir, "check", "A2", "--as", "agent:lab", "--exit-code")
	if code != 3 {
		t.Fatalf("check --exit-code after withdraw: exit %d, want 3", code)
	}
	mustContain(t, out, "WITHDRAWN", "covered elsewhere", "stopped waiting for a report", "stops nothing that is running")
	if v := e.js(dir, "check", "A2"); at(v, "assignment_withdrawn") != true {
		t.Fatalf("JSON: %v", v["assignment_withdrawn"])
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
