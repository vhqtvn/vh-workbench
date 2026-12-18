package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Reproduces cases from an independent review of a31453b. Each failed there.

// `run W1 --for A3` with A3 on W2 ran and was recorded on W2: the named W1
// was dropped. `run W1 W2` and `run W1 junk` ran with the extra words
// ignored. Contradictory or extra destinations are refused before anything
// runs or an id is taken.
func TestContradictoryDestinationsAreRefusedBeforeRunning(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "one")                  // W1
	e.ok(dir, "work", "create", "two")            // W2
	e.ok(dir, "handoff", "W2", "--to", "agent:a") // A3
	e.ok(dir, "run", "W2", "--", "echo", "src")   // X4
	marker := filepath.Join(t.TempDir(), "ran")
	probe := []string{"--", "sh", "-c", "touch " + marker}
	write(t, filepath.Join(dir, "f"), "x")
	for _, c := range []struct {
		args []string
		want string
	}{
		{append([]string{"run", "W1", "--for", "A3"}, probe...), "W1 and --for A3 (on W2) name different work items"},
		{append([]string{"run", "W1", "W2"}, probe...), `unexpected "W2" before --`},
		{append([]string{"run", "W1", "junk"}, probe...), `unexpected "junk" before --`},
		{append([]string{"run", "junk"}, probe...), `unexpected "junk" before --`},
		{append([]string{"run", "W1", "junk", "--stdin-from", "X4"}, probe...), `unexpected "junk" before --`},
		{append([]string{"run", "W1", "--for", "A3", "--stdin-from", "X4"}, probe...), "name different work items"},
		{[]string{"attach", "W1", "--for", "A3", "f"}, "W1 and --for A3 (on W2) name different work items"},
	} {
		mustContain(t, e.fails(2, dir, c.args...), c.want, "nothing was")
		if _, err := os.Stat(marker); err == nil {
			t.Fatalf("%v ran its command", c.args)
		}
	}
	// No id was taken by a refusal.
	if id := str(runJSON(t, e, dir, "W1", "--", "true"), "id"); id != "X5" {
		t.Fatalf("next run is %s, want X5", id)
	}
	// Each destination alone, and both when they agree, still work.
	if w := str(runJSON(t, e, dir, "--for", "A3", "--", "true"), "work_id"); w != "W2" {
		t.Fatalf("--for A3 recorded on %s", w)
	}
	x := runJSON(t, e, dir, "W2", "--for", "A3", "--", "true")
	if str(x, "work_id") != "W2" || str(x, "assignment_id") != "A3" {
		t.Fatalf("W2 --for A3: %v", x)
	}
	if w := str(runJSON(t, e, dir, "W1", "--stdin-from", "X4", "--", "cat"), "work_id"); w != "W1" {
		t.Fatalf("W1 --stdin-from X4 recorded on %s", w)
	}
	mustContain(t, e.ok(dir, "attach", "W2", "--for", "A3", "f"), "on W2")
}

// --checks was normalised with Fields/Join before it was stored, so
// `expects "a  b"` and `expects "a b"` were recorded the same. The text is
// kept as written; displays escape line breaks to stay on one line.
func TestACriterionIsKeptAsWritten(t *testing.T) {
	e := newEnv(t)
	dir := e.project("p", "one")
	e.ok(dir, "run", "--checks", `expects "a  b"`, "--", "true") // X2
	e.ok(dir, "run", "--checks", `expects "a b"`, "--", "true")  // X3
	if c := str(e.js(dir, "show", "X2"), "execution", "criterion"); c != `expects "a  b"` {
		t.Fatalf("stored criterion %q", c)
	}
	if st := aspect(t, e, dir, "X2", "X3", "criterion"); st != "different" {
		t.Fatalf("criterion: %s", st)
	}
	mustContain(t, e.ok(dir, "compare", "X2", "X3"), `expects "a  b"`)
	mustContain(t, e.ok(dir, "show", "X2"), `checks    expects "a  b"`)

	e.ok(dir, "run", "--checks", "line1\nline2", "--", "true") // X4
	if c := str(e.js(dir, "show", "X4"), "execution", "criterion"); c != "line1\nline2" {
		t.Fatalf("stored criterion %q", c)
	}
	for where, out := range map[string]string{
		"show":      e.ok(dir, "show", "X4"),
		"work show": e.ok(dir, "work", "show"),
		"package":   e.ok(dir, "handoff", "--to", "agent:a"),
	} {
		mustContain(t, out, `"line1\nline2"`)
		for _, l := range strings.Split(out, "\n") {
			if strings.HasPrefix(strings.TrimSpace(l), "line2") {
				t.Fatalf("%s breaks the criterion over lines:\n%s", where, out)
			}
		}
	}
}
