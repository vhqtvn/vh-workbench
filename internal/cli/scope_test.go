package cli

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The owner runs and attaches in a tree with an uncommitted private file,
// then hands off without it. A receiver and an independent reviewer learn
// that the owner's tree was dirty, not the file's name, by any path; the
// owner still sees it; a comparison says the paths are not shown rather
// than nothing changed; a participant's own run, in its own clone, keeps
// its own names.
func TestUncommittedNamesStayWithWhoeverRecorded(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "keep the reader position")
	write(t, filepath.Join(dir, "PRIVATE-NAME-plan.txt"), "x\n")
	write(t, filepath.Join(dir, "page.html"), "<p>hi</p>\n")
	x := str(e.js(dir, "run", "--json", "--", "true"), "id")
	f := regexp.MustCompile(`F\d+`).FindString(e.ok(dir, "attach", "--copy", "page.html"))
	write(t, filepath.Join(dir, "PRIVATE-NAME-plan.txt"), "x changed after the run\n")
	e.ok(dir, "handoff", "--to", "agent:r", "--purpose", "implement")
	e.ok(dir, "handoff", "--to", "agent:v", "--purpose", "review")
	// agent:r works in a clone of its own, with a file of its own.
	clone := filepath.Join(t.TempDir(), "clone")
	git(t, dir, "clone", "-q", dir, clone)
	e.ok(clone, "open", "--project", str(e.js(dir, "status"), "project", "id"))
	write(t, filepath.Join(clone, "own-AGENT-NAME.txt"), "y\n")
	mine := str(e.js(clone, "run", "--as", "agent:r", "--json", "--", "true"), "id")

	for _, who := range []string{"agent:r", "agent:v"} {
		seen := ""
		for _, args := range [][]string{
			{"show", x, "--json"}, {"show", x}, {"show", f, "--json"}, {"show", f},
			{"work", "show", "--json"}, {"work", "show"}, {"check"}, {"guide"}, {"find", "page", "--json"},
		} {
			out, errb, _ := e.run(clone, append(args, "--as", who)...)
			if i := strings.Index(out+errb, "PRIVATE-NAME"); i >= 0 {
				t.Logf("%v: %s", args, (out + errb)[max(0, i-400):i+20])
			}
			seen += out + errb
		}
		for _, a := range list(e.js(dir, "work", "show"), "assignments") {
			pk := e.ok(clone, "show", a.(map[string]any)["id"].(string), "--raw")
			if i := strings.Index(pk, "PRIVATE-NAME"); i >= 0 {
				t.Logf("package: %s", pk[max(0, i-400):i+20])
			}
			seen += pk
		}
		if strings.Contains(seen, "PRIVATE-NAME") {
			t.Fatalf("%s learns the owner's uncommitted file name", who)
		}
		cmp := e.ok(clone, "compare", x, mine, "--as", who)
		mustContain(t, cmp, "not shown to you")
		mustNotContain(t, cmp, "PRIVATE-NAME")
	}
	own := e.ok(clone, "show", mine, "--json", "--as", "agent:r")
	mustContain(t, own, "own-AGENT-NAME.txt")
	mustContain(t, e.ok(dir, "show", x, "--json"), "PRIVATE-NAME-plan.txt")
	mustContain(t, e.ok(dir, "work", "show", "--json"), "PRIVATE-NAME-plan.txt")
}
