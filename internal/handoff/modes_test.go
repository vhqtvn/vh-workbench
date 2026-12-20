package handoff

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/vhqtvn/vh-workbench/internal/gitx"
)

// A run recorded before snapshots carried the executable bit has the
// content of its files, not their modes. Against a source handed over with
// the same contents it is neither "on the source handed over" nor "another
// source": that it had the same bits is not known, so it is not said.
func TestARunRecordedWithoutModesIsNotCalledTheSourceHandedOver(t *testing.T) {
	h := strings.Repeat("a", 64)
	var old gitx.Snapshot // as written before: no "modes" in the record
	if err := json.Unmarshal([]byte(`{"git":true,"head":"c1","dirty":true,"dirty_hash":"d","files":{"run.sh":"`+h+`"}}`), &old); err != nil {
		t.Fatal(err)
	}
	given := func(st string) gitx.Snapshot {
		return gitx.Snapshot{Git: true, Head: "c1", Dirty: true, DirtyHash: "given:" + st, Modes: true, Files: map[string]string{"run.sh": st}}
	}
	for _, g := range []gitx.Snapshot{given(h), given(h + ":x")} {
		if onGiven(old, g) || !modeUnknown(old, g) || keptOnly(old, g) || hadKept(old, g) {
			t.Errorf("old run against %v: onGiven %v, modeUnknown %v, keptOnly %v, hadKept %v",
				g.Files, onGiven(old, g), modeUnknown(old, g), keptOnly(old, g), hadKept(old, g))
		}
	}
	// The same record taken now carries modes, and is told as before.
	now := old
	now.Modes = true
	if !onGiven(now, given(h)) || modeUnknown(now, given(h)) || onGiven(now, given(h+":x")) {
		t.Error("a run recorded with modes is told by them")
	}
	// Another content, or a kept file beside it, is said whatever the modes.
	other := given(strings.Repeat("b", 64))
	if onGiven(old, other) || modeUnknown(old, other) {
		t.Error("an old run with other content is not on the source handed over")
	}
	kept := old
	kept.Files = map[string]string{"run.sh": h, "notes.txt": strings.Repeat("c", 64)}
	if !keptOnly(kept, given(h+":x")) || modeUnknown(kept, given(h+":x")) {
		t.Error("an old run with a kept file is told as having kept changes")
	}
	// Only regular files have a bit: an old run whose uncommitted paths are
	// deletions is told as before.
	del := old
	del.Files = map[string]string{"gone.txt": "deleted"}
	g := given("deleted")
	g.Files = map[string]string{"gone.txt": "deleted"}
	if !onGiven(del, g) || modeUnknown(del, g) {
		t.Error("a deletion has no executable bit to be unknown")
	}
}
