package cli

import (
	"path/filepath"
	"slices"
	"testing"
)

// The same path, another version: a debug package quotes the output of a
// failed run only when the run was on the source handed over. An earlier
// version of the handed-over file printed something of its own; that output
// stays out of the package (the record stays readable), and the sender is
// told the run had content that is not handed over.
func TestOnlyARunOnTheSourceHandedOverHasItsOutputQuoted(t *testing.T) {
	e := newEnv(t)
	dir := e.project("sender", "x")
	p := filepath.Join(dir, "case.sh")
	write(t, p, "echo EARLIER-VERSION-PRINTS\nexit 1\n")
	e.run(dir, "run", "--", "sh", "case.sh") // X2
	write(t, p, "echo HANDED-OVER-PRINTS\nexit 1\n")
	e.run(dir, "run", "--", "sh", "case.sh") // X3
	args := []string{"handoff", "W1", "--to", "agent:next", "--purpose", "debug", "--budget", "100000", "--include", "case.sh"}
	// The sender hears it before confirming, not only after.
	mustContain(t, e.ok(dir, args...), "X2 ran with uncommitted content that would not be handed over")
	sent := e.js(dir, append(args, "--parcel", str(e.js(dir, args...), "token"))...)
	pkg := str(sent, "package")
	mustContain(t, pkg, "HANDED-OVER-PRINTS")
	mustNotContain(t, pkg, "EARLIER-VERSION-PRINTS")
	l := runLines(t, pkg, "X2", "X3")
	if kindOf(t, l["X2"]) != onOther || kindOf(t, l["X3"]) != onGiven {
		t.Fatalf("X2:\n%s\nX3:\n%s", l["X2"], l["X3"])
	}
	mustContain(t, pkg, "(its output is not quoted here: the run was not on the source handed over)")
	var warned []string
	for _, x := range list(sent, "runs_with_kept_changes") {
		warned = append(warned, x.(string))
	}
	if !slices.Equal(warned, []string{"X2"}) {
		t.Fatalf("runs the sender is told about: %v", warned)
	}
}
