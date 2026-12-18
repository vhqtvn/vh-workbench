package cli

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// Reproduces an investigation of 311499a: a run printing 33 MiB then TAIL
// kept the first 32 MiB only (TAIL lost, no flag in JSON), and show X2
// --json returned 33 MB. Storage and display limits are now separate.
func TestLargeOutputKeepsItsEndAndIsShownBounded(t *testing.T) {
	if testing.Short() {
		t.Skip("writes 33 MiB")
	}
	e := newEnv(t)
	dir := e.project("p", "objective")
	e.ok(dir, "run", "--quiet", "--", "sh", "-c", `head -c 34000000 /dev/zero | tr '\0' x; echo; printf 'é%.0s' $(seq 40000); echo TAIL`)

	raw := e.ok(dir, "show", "X2", "--raw")
	if !strings.HasSuffix(raw, "TAIL\n") || !strings.Contains(raw, "bytes omitted here") {
		t.Fatalf("kept output lost its end (%d bytes, ends %q)", len(raw), raw[len(raw)-40:])
	}
	text := e.ok(dir, "show", "X2")
	if len(text) > 80<<10 || !strings.Contains(text, "TRUNCATED when captured") || !strings.Contains(text, "--range FROM:TO") || !strings.HasSuffix(text, "TAIL\n") {
		t.Fatalf("show X2 is %d bytes or does not say what it shows:\n%s", len(text), text[:400])
	}
	if !utf8.ValidString(text) {
		t.Fatal("preview cut a character in two")
	}
	v := e.js(dir, "show", "X2")
	if out := str(v, "output"); len(out) > 70<<10 || at(v, "output_complete") != false || at(v, "output_truncated_when_captured") != true {
		t.Fatalf("JSON: output %d bytes, complete %v, truncated %v", len(out), v["output_complete"], v["output_truncated_when_captured"])
	}
	if got := e.ok(dir, "show", "X2", "--range", "-5:"); got != "TAIL\n" {
		t.Fatalf("--range -5: %q", got)
	}
	mustContain(t, e.fails(2, dir, "show", "X2", "--range", "9"), "FROM:TO")

	// A small log is shown whole, without any of that.
	e.ok(dir, "run", "--", "echo", "small")
	small := e.js(dir, "show", "X3")
	if at(small, "output_complete") != true || at(small, "output_truncated_when_captured") != false || str(small, "output") != "small\n" {
		t.Fatalf("small log: %v", small)
	}
}

func TestCaptureKeepsHeadAndTail(t *testing.T) {
	var b strings.Builder
	w := &capWriter{w: &b, max: 10}
	for _, s := range []string{"abc", "defgh", "ijklmnop", "qrstuvwxyz"} {
		w.Write([]byte(s))
	}
	if !w.finish() {
		t.Fatal("not reported as truncated")
	}
	got := b.String()
	if !strings.HasPrefix(got, "abcde") || !strings.HasSuffix(got, "vwxyz") || !strings.Contains(got, "16 bytes omitted") {
		t.Fatalf("%q", got)
	}
	var c strings.Builder
	w = &capWriter{w: &c, max: 10}
	w.Write([]byte("0123456789"))
	if w.finish() || c.String() != "0123456789" {
		t.Fatalf("exactly full: %q", c.String())
	}
}
