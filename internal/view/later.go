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
	// About: other entries recorded with --re this one (an observation
	// answering a hypothesis, an outcome).
	About []store.Entry `json:"recorded_about,omitempty"`
}

// LaterAbout: withhold leaves out interpretations an independent participant
// is not to start from (hypotheses and proposals).
func LaterAbout(st *store.Store, e store.Entry, private, withhold bool) EntryLater {
	var l EntryLater
	all, _ := st.Entries(e.WorkID)
	for _, x := range all {
		if x.Private && !private {
			continue
		}
		if x.ReID == e.ID && x.Ends == "" && x.Kind != "decision" && x.Kind != "share" && !(withhold && (x.Kind == "hypothesis" || x.Kind == "proposal")) {
			l.About = append(l.About, x)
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
	for _, x := range l.About {
		out = append(out, aboutLine(x, 200))
	}
	return out
}

// ResultLater is what was recorded after a result besides the owner's
// readings: entries recorded with --re it, and later reports on the same
// assignment (one may contradict it). withhold: as for LaterAbout.
func ResultLater(st *store.Store, r store.Result, private, withhold bool) []string {
	var out []string
	es, _ := st.Entries(r.WorkID)
	for _, x := range es {
		if x.ReID != r.ID || (x.Private && !private) || x.Kind == "share" || (withhold && (x.Kind == "hypothesis" || x.Kind == "proposal")) {
			continue
		}
		out = append(out, aboutLine(x, 200))
	}
	rs, _ := st.Results(r.WorkID)
	for _, o := range rs {
		// Only later ones: an earlier report lists this one on its own page.
		if o.AssignmentID == r.AssignmentID && store.IDNum(o.ID) > store.IDNum(r.ID) {
			out = append(out, fmt.Sprintf("a later report on %s: %s [%s] at %s (vhwb show %s)", r.AssignmentID, o.ID, o.Status, o.CreatedAt, o.ID))
		}
	}
	return out
}

// RunSince is what bears on run id now, read from o (built for the reader,
// with the same withholding as work show): the objective moved, the paths
// Git lists as changed since it ran, a share, what was recorded about it.
// The owner's unshared tries are in o only when o was built for the owner.
func (o *Overview) RunSince(id string) Since {
	v := Since{Lines: []string{}}
	for _, x := range append(append([]ExecView{}, o.Executions...), o.Tries...) {
		if x.ID != id {
			continue
		}
		if x.Earlier {
			v.ObjectiveNow = o.Intent.Rev
			v.Lines = append(v.Lines, fmt.Sprintf("the objective is now r%d; %s (whether this run still bears on r%d is a judgment)", o.Intent.Rev, x.Attribution, o.Intent.Rev))
		}
		if x.State == "finished" && x.SourceTracked && !x.SourceCurrent {
			v.Changed = x.ChangedSince
			v.Lines = append(v.Lines, "paths Git lists as changed since it ran: "+Paths(x.ChangedSince, x.ChangedKnown, 12))
		}
		if x.Private && x.SharedBy != "" {
			v.Lines = append(v.Lines, "shared by the owner in "+x.SharedBy)
		}
		for _, n := range x.About {
			v.About = append(v.About, n)
			v.Lines = append(v.Lines, aboutLine(n, 160))
		}
	}
	return v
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
	Lines []string `json:"lines"`
	// Now: states that hold now but may predate the item (a work item parked
	// before the package was prepared); shown as "now", never as "since".
	Now          []string      `json:"now,omitempty"`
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
		v.Now = append(v.Now, fmt.Sprintf("the work item %s is %s", w.ID, w.Status))
	}
	return v
}

// ResultNow is one line when the current objective is not the revision a
// result answers and no reading against the current one is recorded; ""
// otherwise. It says nothing about when the objective moved: a late result
// can arrive after it did.
func ResultNow(r store.Result, recs []store.Reconciliation, cur int) string {
	if cur == 0 || r.IntentRev == cur {
		return ""
	}
	for _, rc := range recs {
		if rc.IntentRev == cur {
			return ""
		}
	}
	return fmt.Sprintf("the objective is r%d; this answers r%d, and no reading of it against r%d is recorded (vhwb reconcile %s ...)", cur, r.IntentRev, cur, r.ID)
}

// Has reports whether id is a record this overview carries (as built for
// its reader: private notes only for the owner, withheld items removed).
func (o *Overview) Has(id string) bool {
	for _, l := range [][]store.Entry{o.Corrections, o.Decisions, o.Outcomes, o.Candidates, o.Observed, o.Hypotheses, o.Proposals, o.Notes} {
		for _, e := range l {
			if e.ID == id {
				return true
			}
		}
	}
	for _, e := range o.Ended {
		if e.ID == id {
			return true
		}
	}
	for _, r := range o.Results {
		if r.ID == id {
			return true
		}
	}
	for _, x := range o.Executions {
		if x.ID == id {
			return true
		}
	}
	for _, r := range o.Resources {
		if r.ID == id {
			return true
		}
	}
	for _, a := range o.Assignments {
		if a.ID == id {
			return true
		}
	}
	return false
}

// aboutLine is one entry recorded about an item. A private one says so: it
// sits beside material that may be handed over, and is not part of it.
func aboutLine(e store.Entry, n int) string {
	kind := e.Kind
	if e.Private {
		kind = "private " + kind
	}
	return fmt.Sprintf("%s %s by %s: %s", e.ID, kind, e.Author, Clip(e.Body, n))
}

// RecordedAbout lists the entries recorded --re id on a work item that the
// reader may see: private ones only for the owner (private), no hypotheses or
// proposals for an independent participant (withhold), never shares.
func RecordedAbout(st *store.Store, workID, id string, private, withhold bool) []store.Entry {
	es, _ := st.Entries(workID)
	var out []store.Entry
	for _, x := range es {
		if x.ReID != id || x.Kind == "share" || (x.Private && !private) || (withhold && (x.Kind == "hypothesis" || x.Kind == "proposal")) {
			continue
		}
		out = append(out, x)
	}
	return out
}

// AboutLines are RecordedAbout as text, one line each.
func AboutLines(es []store.Entry) []string {
	var out []string
	for _, e := range es {
		out = append(out, aboutLine(e, 200))
	}
	return out
}
