package main

import "testing"

func TestStrategies(t *testing.T) {
	cases := []struct {
		s                Strategy
		at               int
		latencyOK, posOK bool
	}{
		{Refetch, 0, false, true}, {Refetch, 40, false, false},
		{Delta, 0, true, true}, {Delta, 40, true, false},
		{Anchored, 0, true, true}, {Anchored, 40, true, true},
	}
	for _, c := range cases {
		got := Run(c.s, 100, 5, c.at)
		if got.LatencyOK != c.latencyOK || got.PositionRequirement != c.posOK {
			t.Errorf("%s at %d: latency ok=%v position ok=%v, want %v %v\n%s", c.s, c.at, got.LatencyOK, got.PositionRequirement, c.latencyOK, c.posOK, got)
		}
	}
}
