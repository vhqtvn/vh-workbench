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

// Since is what was recorded after an item that bears on it: one line each,
// and the facts behind them for JSON.
type Since struct {
	Lines        []string      `json:"lines"`
	ObjectiveNow int           `json:"objective_now,omitempty"`
	Reports      []string      `json:"reports,omitempty"`
	Corrections  []string      `json:"corrections_changed,omitempty"`
	WorkStatus   string        `json:"work_status,omitempty"`
	Changed      []string      `json:"changed_since,omitempty"`
	About        []store.Entry `json:"recorded_about,omitempty"`
}

// AssignmentSince is what came after a package was prepared: the objective
// moved, corrections added, replaced or withdrawn, reports, a withdrawal, the
// work item stopped. The package itself is not changed by any of it.
func AssignmentSince(st *store.Store, a store.Assignment) Since {
	v := Since{Lines: []string{}}
	if in, err := st.CurrentIntent(a.WorkID); err == nil {
		v.ObjectiveNow = in.Rev
		if in.Rev != a.IntentRev {
			v.Lines = append(v.Lines, fmt.Sprintf("the objective is now r%d (this was prepared under r%d; vhwb check %s)", in.Rev, a.IntentRev, a.ID))
		}
	}
	es, _ := st.Entries(a.WorkID)
	for _, e := range es {
		if store.IDNum(e.ID) <= a.AsOf || e.Private {
			continue
		}
		switch {
		case e.Kind == "correction" && e.Ends != "":
			v.Corrections = append(v.Corrections, e.ID)
			v.Lines = append(v.Lines, fmt.Sprintf("correction %s replaces %s (vhwb check %s)", e.ID, e.Ends, a.ID))
		case e.Kind == "correction":
			v.Corrections = append(v.Corrections, e.ID)
			v.Lines = append(v.Lines, fmt.Sprintf("new correction %s (vhwb check %s)", e.ID, a.ID))
		case e.Kind == "retraction":
			v.Corrections = append(v.Corrections, e.ID)
			v.Lines = append(v.Lines, fmt.Sprintf("correction %s withdrawn by %s (vhwb check %s)", e.Ends, e.ID, a.ID))
		}
	}
	rs, _ := st.Results(a.WorkID)
	for _, r := range rs {
		if r.AssignmentID == a.ID {
			v.Reports = append(v.Reports, r.ID)
			v.Lines = append(v.Lines, fmt.Sprintf("reported in %s [%s] (vhwb show %s)", r.ID, r.Status, r.ID))
		}
	}
	if a.Status == "withdrawn" {
		note := a.CloseNote
		if note == "" {
			note = "-"
		}
		v.Lines = append(v.Lines, "withdrawn by the owner — "+Clip(note, 200))
	}
	if w, err := st.Work(a.WorkID); err == nil && (w.Status == "parked" || w.Status == "closed") {
		v.WorkStatus = w.Status
		v.Lines = append(v.Lines, fmt.Sprintf("the work item %s is %s", w.ID, w.Status))
	}
	return v
}

// ResultNow is one line when the objective has moved past the revision a
// result answers and the owner has not read it against the current one; ""
// otherwise.
func ResultNow(r store.Result, recs []store.Reconciliation, cur int) string {
	if cur == 0 || r.IntentRev == cur {
		return ""
	}
	for _, rc := range recs {
		if rc.IntentRev == cur {
			return ""
		}
	}
	return fmt.Sprintf("the objective is now r%d; this answers r%d, and the owner has not read it against r%d (vhwb reconcile %s ...)", cur, r.IntentRev, cur, r.ID)
}
