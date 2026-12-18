package view

import (
	"bytes"
	"runtime"
	"strings"
	"testing"
)

func TestLineDiff(t *testing.T) {
	cases := []struct {
		a, b string
		want string
	}{
		{"x\ny\nz\n", "x\nY\nz\n", "-A:2 y|+B:2 Y"},
		{"x\n", "x\n", ""},
		{"", "new\n", "+B:1 new"},
		{"keep\nold\n", "keep\n", "-A:2 old"},
		{"a\nb\nc\n", "a\nc\n", "-A:2 b"},
		{"same\nend", "same\nEND", "-A:2 end|+B:2 END"},
	}
	for _, c := range cases {
		got, omitted := lineDiff([]byte(c.a), []byte(c.b), "A", "B", 0)
		if strings.Join(got, "|") != c.want || omitted != 0 {
			t.Errorf("%q vs %q: %q (+%d omitted), want %q", c.a, c.b, got, omitted, c.want)
		}
	}
	got, omitted := lineDiff([]byte("1\n2\n3\n"), []byte("4\n5\n6\n"), "A", "B", 20)
	if len(got) != 2 || omitted != 4 {
		t.Errorf("budget: %q, %d omitted", got, omitted)
	}
}

// Reproduces a measurement on the review fixes: comparing two 32 MiB
// outputs of four million short lines took 884 MB, building every line
// before applying the budget.
func TestLineDiffOfLargeOutputsStaysBounded(t *testing.T) {
	if testing.Short() {
		t.Skip("allocates 2 x 32 MiB")
	}
	mk := func(line string) []byte {
		var b bytes.Buffer
		for b.Len() < 32<<20 {
			b.WriteString(line)
		}
		return b.Bytes()
	}
	a, b := mk("line of output A\n"), mk("line of output B\n")
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	got, omitted := lineDiff(a, b, "A", "B", 4000)
	runtime.ReadMemStats(&after)
	if len(got) == 0 || omitted == 0 {
		t.Fatalf("diff: %d lines, %d omitted", len(got), omitted)
	}
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 8<<20 {
		t.Fatalf("lineDiff allocated %d MB for a 4000-byte budget", alloc>>20)
	}
	// One side empty after a common start (review of 632e404: 336 MB).
	runtime.GC()
	runtime.ReadMemStats(&before)
	got, omitted = lineDiff(nil, b, "A", "B", 4000)
	runtime.ReadMemStats(&after)
	if len(got) == 0 || omitted == 0 {
		t.Fatalf("diff against empty: %d lines, %d omitted", len(got), omitted)
	}
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 8<<20 {
		t.Fatalf("lineDiff against an empty side allocated %d MB", alloc>>20)
	}
}
