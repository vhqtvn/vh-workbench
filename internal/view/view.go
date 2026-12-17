// Package view derives the current picture of a work item from stored facts.
//
// Everything interpretive lives here and is recomputed on every read: whether
// a result answers an earlier objective, whether evidence was produced from
// source that has since changed, what may need the owner's decision. None of
// it is stored, so none of it can go stale.
package view

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/vhqtvn/vh-workbench/internal/artifact"
	"github.com/vhqtvn/vh-workbench/internal/gitx"
	"github.com/vhqtvn/vh-workbench/internal/store"
	"github.com/vhqtvn/vh-workbench/internal/workspace"
)

type ResultView struct {
	store.Result
	// Earlier: answers an objective revision that is no longer current.
	Earlier bool `json:"earlier_objective"`
	// Late: the objective had already changed when the result arrived.
	Late bool `json:"arrived_after_revision"`
	// Reconciled is the owner's latest judgment against the current objective.
	Reconciled *store.Reconciliation `json:"reconciled,omitempty"`
	// Differs: the same assignment has another report with different content.
	Differs bool `json:"differs_from_other_report"`
}

type AssignmentView struct {
	store.Assignment
	Stale    bool     `json:"prepared_for_earlier_objective"`
	Results  []string `json:"results"`
	Awaiting bool     `json:"awaiting_report"`
}

type ExecView struct {
	store.Execution
	Outcome       string `json:"outcome"`
	SourceCurrent bool   `json:"source_unchanged_since"`
	// SourceTracked is false when the run or the present has no git
	// snapshot: whether the source changed cannot then be told.
	SourceTracked bool `json:"source_tracked"`
	// ChangedSince names the files that differ between the source the
	// command ran on and the source now; nil with ChangedKnown=false when
	// that could not be determined.
	ChangedSince  []string `json:"changed_since,omitempty"`
	ChangedKnown  bool     `json:"changed_since_known,omitempty"`
	OutputMissing bool     `json:"output_missing,omitempty"`
}

type ResourceView struct {
	store.Resource
	State string `json:"state"` // ok | changed | missing | unverified
}

type Overview struct {
	ProjectID   string           `json:"project_id"`
	ProjectName string           `json:"project_name"`
	Work        store.Work       `json:"work"`
	Intent      store.Intent     `json:"objective"`
	History     []store.Intent   `json:"objective_history"`
	Source      gitx.Snapshot    `json:"source_now"`
	Corrections []store.Entry    `json:"corrections"`
	Decisions   []store.Entry    `json:"decisions"`
	Outcomes    []store.Entry    `json:"outcomes"`
	Candidates  []store.Entry    `json:"candidates"`
	Observed    []store.Entry    `json:"observations"`
	Hypotheses  []store.Entry    `json:"hypotheses"`
	Proposals   []store.Entry    `json:"proposals"`
	Notes       []store.Entry    `json:"private_notes,omitempty"`
	Assignments []AssignmentView `json:"assignments"`
	Results     []ResultView     `json:"results"`
	Executions  []ExecView       `json:"executions"`
	Resources   []ResourceView   `json:"resources"`
	Attention   []string         `json:"attention"`
	// New lists ids created since the owner last marked the work as seen.
	New []string `json:"new_since_seen"`
}

func (o *Overview) IsNew(id string) bool {
	for _, n := range o.New {
		if n == id {
			return true
		}
	}
	return false
}

// ResourceState checks a reference against what is on disk right now.
func ResourceState(s *workspace.Session, r store.Resource) string {
	switch r.Kind {
	case "url":
		return "unverified"
	case "artifact":
		if _, err := s.Artifacts.Path(r.SHA256); err != nil {
			return "missing"
		}
		return "ok"
	}
	p := ResourcePath(s, r)
	if _, err := os.Stat(p); err != nil {
		return "missing"
	}
	if sha, _, err := artifact.HashFile(p); err != nil || sha != r.SHA256 {
		return "changed"
	}
	return "ok"
}

// ResourcePath is where a file reference points on this machine.
func ResourcePath(s *workspace.Session, r store.Resource) string {
	if filepath.IsAbs(r.Ref) {
		return r.Ref
	}
	return filepath.Join(s.Workspace.Path, filepath.FromSlash(r.Ref))
}

// Build assembles the overview. Private owner notes are included only when
// private is true; callers preparing material for other participants pass false.
func Build(s *workspace.Session, workID string, private bool) (*Overview, error) {
	st := s.Store
	w, err := st.Work(workID)
	if err != nil {
		return nil, err
	}
	// Empty lists are [] in JSON, never null: consumers index them directly.
	o := &Overview{ProjectID: s.Project.ID, ProjectName: s.Project.Name, Work: w, Source: s.Snapshot(),
		Corrections: []store.Entry{}, Decisions: []store.Entry{}, Outcomes: []store.Entry{}, Candidates: []store.Entry{},
		Observed: []store.Entry{}, Hypotheses: []store.Entry{}, Proposals: []store.Entry{},
		Assignments: []AssignmentView{}, Results: []ResultView{}, Executions: []ExecView{}, Resources: []ResourceView{},
		Attention: []string{}, New: []string{}}
	if o.History, err = st.Intents(workID); err != nil {
		return nil, err
	}
	o.Intent = o.History[len(o.History)-1]
	cur := o.Intent.Rev
	isNew := func(id, at string) {
		if w.SeenAt != "" && at > w.SeenAt {
			o.New = append(o.New, id)
		}
	}
	for _, in := range o.History[1:] {
		isNew(fmt.Sprintf("r%d", in.Rev), in.CreatedAt)
	}

	entries, err := st.Entries(workID)
	if err != nil {
		return nil, err
	}
	answered := map[string]bool{}
	for _, e := range entries {
		if e.Kind == "decision" && e.ReID != "" {
			answered[e.ReID] = true
		}
	}
	for _, e := range entries {
		if e.Private && !private {
			continue
		}
		isNew(e.ID, e.CreatedAt)
		switch e.Kind {
		case "note":
			o.Notes = append(o.Notes, e)
		case "correction":
			o.Corrections = append(o.Corrections, e)
		case "decision":
			o.Decisions = append(o.Decisions, e)
		case "outcome":
			o.Outcomes = append(o.Outcomes, e)
		case "candidate":
			o.Candidates = append(o.Candidates, e)
		case "observation":
			o.Observed = append(o.Observed, e)
		case "hypothesis":
			o.Hypotheses = append(o.Hypotheses, e)
		case "proposal":
			o.Proposals = append(o.Proposals, e)
			if !answered[e.ID] {
				o.Attention = append(o.Attention, fmt.Sprintf("%s: proposal by %s has no decision yet — %s", e.ID, e.Author, clip(e.Body, 90)))
			}
		}
	}

	results, err := st.Results(workID)
	if err != nil {
		return nil, err
	}
	recs, err := st.Reconciliations(workID)
	if err != nil {
		return nil, err
	}
	byAssign := map[string][]store.Result{}
	for _, r := range results {
		byAssign[r.AssignmentID] = append(byAssign[r.AssignmentID], r)
	}
	for _, r := range results {
		rv := ResultView{Result: r, Earlier: r.IntentRev < cur, Late: r.ReceivedIntentRev > r.IntentRev}
		for i := range recs {
			if recs[i].ResultID == r.ID && recs[i].IntentRev == cur {
				rv.Reconciled = &recs[i]
			}
		}
		for _, other := range byAssign[r.AssignmentID] {
			if other.ID != r.ID && other.ContentSHA != r.ContentSHA {
				rv.Differs = true
			}
		}
		isNew(r.ID, r.CreatedAt)
		o.Results = append(o.Results, rv)
		switch {
		case rv.Earlier && rv.Reconciled == nil:
			o.Attention = append(o.Attention, fmt.Sprintf("%s: result from %s answers objective r%d, not the current r%d — it counts for nothing under r%d until reconciled (vhwb reconcile %s ...)", r.ID, r.Author, r.IntentRev, cur, cur, r.ID))
		case r.Status == "blocked" && rv.Reconciled == nil:
			o.Attention = append(o.Attention, fmt.Sprintf("%s: %s reports being blocked", r.ID, r.Author))
		}
		if r.SourceRelation == string(gitx.RelDiverged) {
			o.Attention = append(o.Attention, fmt.Sprintf("%s: reported from source that does not contain the commit %s was prepared against", r.ID, r.AssignmentID))
		}
	}
	assigns, err := st.Assignments(workID)
	if err != nil {
		return nil, err
	}
	for _, a := range assigns {
		av := AssignmentView{Assignment: a, Stale: a.IntentRev < cur, Results: []string{}}
		for _, r := range byAssign[a.ID] {
			av.Results = append(av.Results, r.ID)
		}
		av.Awaiting = a.Status == "open" && len(av.Results) == 0
		isNew(a.ID, a.CreatedAt)
		o.Assignments = append(o.Assignments, av)
		distinct := map[string]bool{}
		for _, r := range byAssign[a.ID] {
			distinct[r.ContentSHA] = true
		}
		if len(distinct) > 1 {
			o.Attention = append(o.Attention, fmt.Sprintf("%s: %d differing reports were delivered for this assignment; none replaces another", a.ID, len(distinct)))
		}
		if av.Awaiting && av.Stale {
			o.Attention = append(o.Attention, fmt.Sprintf("%s: %s was asked under objective r%d and has not reported; they may still be working toward the old objective", a.ID, a.Participant, a.IntentRev))
		}
	}

	execs, err := st.Executions(workID)
	if err != nil {
		return nil, err
	}
	for _, e := range execs {
		ev := ExecView{Execution: e, Outcome: e.Outcome(), SourceCurrent: e.Source.SameSource(o.Source)}
		ev.SourceTracked = e.Source.Git && o.Source.Git
		if !ev.SourceCurrent && ev.SourceTracked {
			ev.ChangedSince, ev.ChangedKnown = gitx.Changed(s.Workspace.Path, e.Source, o.Source)
		}
		if e.OutputSHA != "" {
			if _, err := s.Artifacts.Path(e.OutputSHA); err != nil {
				ev.OutputMissing = true
				o.Attention = append(o.Attention, fmt.Sprintf("%s: captured output is missing from the artifact store", e.ID))
			}
		}
		if e.State != "finished" {
			o.Attention = append(o.Attention, fmt.Sprintf("%s: `%s` — %s. It may or may not have taken effect; it was not retried", e.ID, clip(strings.Join(e.Argv, " "), 60), ev.Outcome))
		}
		isNew(e.ID, e.RequestedAt)
		o.Executions = append(o.Executions, ev)
	}

	ress, err := st.Resources(workID)
	if err != nil {
		return nil, err
	}
	for _, r := range ress {
		rv := ResourceView{Resource: r, State: ResourceState(s, r)}
		if rv.State == "missing" {
			o.Attention = append(o.Attention, fmt.Sprintf("%s: %s is missing (%s)", r.ID, r.Ref, r.Kind))
		}
		isNew(r.ID, r.CreatedAt)
		o.Resources = append(o.Resources, rv)
	}
	return o, nil
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// Clip shortens text to one line of at most n runes.
func Clip(s string, n int) string { return clip(s, n) }

// Paths renders a list of changed files for one line: the first few, then a count.
func Paths(paths []string, known bool, max int) string {
	if !known {
		return "which files changed is not known"
	}
	if len(paths) == 0 {
		return "no file differs"
	}
	if len(paths) <= max {
		return strings.Join(paths, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(paths[:max], ", "), len(paths)-max)
}
