package view

import (
	"fmt"

	"github.com/vhqtvn/vh-workbench/internal/store"
)

// What was recorded after an item and changes what it means. A page or
// command that shows the item by its id shows these with it: the reader
// came by the id (from a package, a report, a link) and may not look
// anywhere else. Derived on every read; the item itself is unchanged.

// Readings are the owner's reconciliations of a result, oldest first, and
// the objective revision current now (0 if it cannot be read).
func Readings(st *store.Store, r store.Result) ([]store.Reconciliation, int) {
	out := []store.Reconciliation{}
	all, _ := st.Reconciliations(r.WorkID)
	for _, rc := range all {
		if rc.ResultID == r.ID {
			out = append(out, rc)
		}
	}
	cur := 0
	if in, err := st.CurrentIntent(r.WorkID); err == nil {
		cur = in.Rev
	}
	return out, cur
}

// ReadingLine is one reading as one line, saying whether the revision it was
// made against is still the current one.
func ReadingLine(rc store.Reconciliation, cur int) string {
	when := "the current objective"
	if rc.IntentRev != cur {
		when = fmt.Sprintf("an earlier objective; it is now r%d", cur)
	}
	s := fmt.Sprintf("owner's reading %s against r%d (%s): %s", rc.ID, rc.IntentRev, when, rc.Verdict)
	if rc.Note != "" {
		s += " — " + LineSafe(rc.Note)
	}
	return s
}

// EntryLater is what was recorded later about an entry: the entry that
// ended it (a correction replaced or withdrawn) and the owner's decisions on
// it (a proposal answered). Private entries count only when private is set.
type EntryLater struct {
	EndedBy   string        `json:"ended_by,omitempty"`
	EndedHow  string        `json:"ended_how,omitempty"` // replaced | withdrawn
	Reason    string        `json:"ended_reason,omitempty"`
	Decisions []store.Entry `json:"decisions,omitempty"`
}

func LaterAbout(st *store.Store, e store.Entry, private bool) EntryLater {
	var l EntryLater
	all, _ := st.Entries(e.WorkID)
	for _, x := range all {
		if x.Private && !private {
			continue
		}
		if x.Ends == e.ID && l.EndedBy == "" {
			l.EndedBy, l.EndedHow = x.ID, "replaced"
			if x.Kind == "retraction" {
				l.EndedHow, l.Reason = "withdrawn", x.Body
			}
		}
		if x.Kind == "decision" && x.ReID == e.ID {
			l.Decisions = append(l.Decisions, x)
		}
	}
	return l
}

// Lines are the later facts, one line each, for text output.
func (l EntryLater) Lines() []string {
	var out []string
	switch l.EndedHow {
	case "withdrawn":
		out = append(out, fmt.Sprintf("NO LONGER IN FORCE: withdrawn by %s — %s", l.EndedBy, Clip(l.Reason, 200)))
	case "replaced":
		out = append(out, fmt.Sprintf("NO LONGER IN FORCE: replaced by %s (vhwb show %s)", l.EndedBy, l.EndedBy))
	}
	for _, d := range l.Decisions {
		out = append(out, fmt.Sprintf("decided in %s by %s: %s", d.ID, d.Author, Clip(d.Body, 200)))
	}
	return out
}

// DecisionOn is the first decision in this overview recorded on entry id
// (a proposal answered), or "".
func (o *Overview) DecisionOn(id string) string {
	for _, d := range o.Decisions {
		if d.ReID == id {
			return d.ID
		}
	}
	return ""
}
