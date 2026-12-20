// Package view derives the current picture of a work item from stored facts.
//
// Everything interpretive lives here and is recomputed on every read: whether
// a result answers an earlier objective, whether evidence was produced from
// source that has since changed, what may need the owner's decision. None of
// it is stored, so none of it can go stale.
package view

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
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
	// Unprepared: recorded without a package (an interrupted handoff of an
	// earlier version); never handed to anyone.
	Unprepared bool `json:"never_prepared,omitempty"`
}

type ExecView struct {
	store.Execution
	Outcome       string `json:"outcome"`
	SourceCurrent bool   `json:"source_unchanged_since"`
	// SourceTracked is false when the run or the present has no git
	// snapshot: whether the source changed cannot then be told.
	SourceTracked bool `json:"source_tracked"`
	// ChangedSince names the paths Git lists as changed between the source the
	// command ran on and the source now; nil with ChangedKnown=false when
	// that could not be determined.
	ChangedSince []string `json:"changed_since,omitempty"`
	ChangedKnown bool     `json:"changed_since_known,omitempty"`
	// ChangedWithheld: paths that were uncommitted in someone else's run
	// were left out of ChangedSince for this reader (ScopeSources).
	ChangedWithheld bool `json:"changed_since_withheld,omitempty"`
	// ChangedInputs: the changed files this run recorded reading, with the
	// digest it read and whether the file is gone now. "Changed since" says
	// the file is not what it was; these say what it was.
	ChangedInputs []ChangedInput `json:"changed_inputs,omitempty"`
	OutputMissing bool           `json:"output_missing,omitempty"`
	// AssignmentRev: the objective revision the assignment this run was
	// made for was issued under (0 when it was made for none).
	AssignmentRev int `json:"assignment_objective_rev,omitempty"`
	// Attribution is the one-line reading of the two revisions.
	Attribution string `json:"attribution"`
	// Earlier: made under (or for an assignment issued under) an objective
	// revision that is no longer current. Whether it still bears on the
	// current one is a judgment; this only says the objective moved.
	Earlier bool `json:"earlier_objective"`
	// SharedBy: the share entry that made an owner's private try visible.
	SharedBy string `json:"shared_by,omitempty"`
	// About: entries recorded with --re this run that this view may show —
	// how someone has since judged it.
	About []store.Entry `json:"recorded_about,omitempty"`
}

// Ended is a correction that is no longer in force, and what ended it.
type Ended struct {
	store.Entry
	// By is the correction that replaced it or the retraction that withdrew it.
	By     string `json:"ended_by"`
	How    string `json:"how"` // replaced | withdrawn
	Reason string `json:"reason,omitempty"`
}

type ResourceView struct {
	store.Resource
	State string `json:"state"` // file: ok | changed | missing; artifact: stored | missing; url: unverified
	// AttachedIn: a file referenced in place that was attached in another
	// checkout; "changed" then may only mean "a different file".
	AttachedIn string `json:"attached_in,omitempty"`
}

type Overview struct {
	ProjectID   string         `json:"project_id"`
	ProjectName string         `json:"project_name"`
	Work        store.Work     `json:"work"`
	Intent      store.Intent   `json:"objective"`
	History     []store.Intent `json:"objective_history"`
	Source      gitx.Snapshot  `json:"source_now"`
	// Corrections in force, oldest first; Ended, those replaced or withdrawn.
	Corrections []store.Entry    `json:"corrections"`
	Ended       []Ended          `json:"corrections_no_longer_in_force"`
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
	// Tries: the owner's private runs not shared; only in the owner's view.
	Tries     []ExecView     `json:"private_tries,omitempty"`
	Resources []ResourceView `json:"resources"`
	Attention []string       `json:"attention"`
	// New lists ids created since the owner last marked the work as seen.
	New []string `json:"new_since_seen"`
	// Withheld is set when this view is for an independent participant:
	// earlier interpretations were left out, as in their package.
	Withheld *Withheld `json:"withheld,omitempty"`
	// Continuity: whether this checkout still holds the commits recorded
	// from it (set by callers that may run git; see CheckContinuity).
	Continuity *Continuity `json:"source_continuity,omitempty"`

	assignRev map[string]int
}

// Withheld counts what an independent participant's view leaves out.
type Withheld struct {
	For        string `json:"for_assignment"`
	Reports    int    `json:"reports"`
	Hypotheses int    `json:"hypotheses"`
	Proposals  int    `json:"proposals"`
}

// WithholdInterpretations turns the overview into what the independent
// participant of assignment forA may read: the same selection as their
// package — no earlier reports, hypotheses or proposals, and no attention
// line about them. The owner's own view is never built this way.
func (o *Overview) WithholdInterpretations(forA string) {
	o.Withheld = &Withheld{For: forA, Reports: len(o.Results), Hypotheses: len(o.Hypotheses), Proposals: len(o.Proposals)}
	gone := map[string]bool{}
	for _, r := range o.Results {
		gone[r.ID] = true
	}
	for _, e := range append(append([]store.Entry{}, o.Hypotheses...), o.Proposals...) {
		gone[e.ID] = true
	}
	o.Results, o.Hypotheses, o.Proposals = []ResultView{}, []store.Entry{}, []store.Entry{}
	for k := range o.Executions {
		var keep []store.Entry
		for _, x := range o.Executions[k].About {
			if !gone[x.ID] {
				keep = append(keep, x)
			}
		}
		o.Executions[k].About = keep
	}
	keep := o.Attention[:0]
	for _, at := range o.Attention {
		id, _, _ := strings.Cut(at, ":")
		if !gone[id] {
			keep = append(keep, at)
		}
	}
	o.Attention = keep
}

// Attribution says which objective a record bears on. Something done for an
// assignment serves the objective that assignment was issued under; when a
// later objective was already current, both are named, so that nobody reads
// it as evidence about the later one. assignRev 0 means the assignment is
// not known.
func Attribution(rev int, assignID string, assignRev int) string {
	switch {
	case assignID == "":
		return fmt.Sprintf("under r%d", rev)
	case assignRev == rev:
		return fmt.Sprintf("for %s, under r%d", assignID, rev)
	case assignRev == 0:
		return fmt.Sprintf("for %s (its objective is not known), while r%d was current", assignID, rev)
	default:
		return fmt.Sprintf("for %s, issued under r%d, while r%d was already current — bears on r%d, not r%d", assignID, assignRev, rev, assignRev, rev)
	}
}

// Attribution of a record in this overview (see the package function).
func (o *Overview) Attribution(rev int, assignID string) string {
	return Attribution(rev, assignID, o.assignRev[assignID])
}

func (o *Overview) IsNew(id string) bool {
	for _, n := range o.New {
		if n == id {
			return true
		}
	}
	return false
}

// ResourceState is the cheap state of a reference, for lists: a kept
// snapshot is "stored" (present; its bytes are checked when it is opened),
// a file in place is hashed and is "ok", "changed" or "missing".
func ResourceState(s *workspace.Session, r store.Resource) string {
	switch r.Kind {
	case "url":
		return "unverified"
	case "artifact":
		if _, err := s.Artifacts.Path(r.SHA256); err != nil {
			return "missing"
		}
		return "stored"
	}
	// A list hashes the file as a stream; only opening it reads it whole.
	sha, _, err := artifact.HashFile(ResourcePath(s, r))
	switch {
	case err != nil:
		return "missing"
	case sha != r.SHA256:
		return "changed"
	}
	return "ok"
}

// OpenResource reads a reference once and judges those same bytes:
//
//	artifact  "verified" | "corrupt" | "missing"
//	file      "ok" | "changed" | "missing"   (content is the file as it is now)
//	url       "unverified", no content
//
// Content is nil for "corrupt": damaged bytes are never handed out as the
// snapshot.
func OpenResource(s *workspace.Session, r store.Resource) (state string, content []byte) {
	switch r.Kind {
	case "url":
		return "unverified", nil
	case "artifact":
		b, err := s.Artifacts.Read(r.SHA256)
		switch {
		case errors.Is(err, artifact.ErrCorrupt):
			return "corrupt", nil
		case err != nil:
			return "missing", nil
		}
		return "verified", b
	}
	b, err := os.ReadFile(ResourcePath(s, r))
	if err != nil {
		return "missing", nil
	}
	if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != r.SHA256 {
		return "changed", b
	}
	return "ok", b
}

// ResourceElsewhere says, for a file referenced in place, when it was
// attached in a different checkout than the one open now: a relative path
// then names a different file, which may or may not hold the same bytes.
func ResourceElsewhere(now gitx.Snapshot, r store.Resource) string {
	if r.Kind != "file" || filepath.IsAbs(r.Ref) || r.Source.Root == "" || now.Root == "" || r.Source.Root == now.Root {
		return ""
	}
	return r.Source.Root
}

// ResourcePath is where a file reference points on this machine.
func ResourcePath(s *workspace.Session, r store.Resource) string {
	if filepath.IsAbs(r.Ref) {
		return r.Ref
	}
	return filepath.Join(s.Workspace.Path, filepath.FromSlash(r.Ref))
}

// Facts are the stored records of one work item, read together from one
// consistent state of the store.
type Facts struct {
	// AsOf: see store.AsOf for which records it bounds.
	AsOf        int
	Work        store.Work
	History     []store.Intent
	Entries     []store.Entry
	Results     []store.Result
	Recs        []store.Reconciliation
	Assignments []store.Assignment
	Executions  []store.Execution
	Resources   []store.Resource
}

// Load reads every fact about a work item inside one read snapshot, so the
// objective, the corrections and everything else belong to the same moment
// even while other processes are writing. It does no git or file work.
func Load(st *store.Store, workID string) (*Facts, error) {
	f := &Facts{}
	err := st.Read(func(r *store.Store) error {
		var err error
		if f.AsOf, err = r.AsOf(); err != nil {
			return err
		}
		if f.Work, err = r.Work(workID); err != nil {
			return err
		}
		if f.History, err = r.Intents(workID); err != nil {
			return err
		}
		if f.Entries, err = r.Entries(workID); err != nil {
			return err
		}
		if f.Results, err = r.Results(workID); err != nil {
			return err
		}
		if f.Recs, err = r.Reconciliations(workID); err != nil {
			return err
		}
		if f.Assignments, err = r.Assignments(workID); err != nil {
			return err
		}
		if f.Executions, err = r.Executions(workID); err != nil {
			return err
		}
		f.Resources, err = r.Resources(workID)
		return err
	})
	return f, err
}

// ScopeSources leaves out, for reader, the uncommitted file names of runs
// and materials someone else recorded: a participant learns that the
// sender's tree was dirty, not what it held. The owner's view is never
// scoped; a reader keeps the names in their own records. The source now
// (the checkout the view was built in, possibly shared with the owner) is
// described without names too: git status says them to whoever may read
// that tree.
func (o *Overview) ScopeSources(reader string) {
	o.Source = o.Source.WithoutFiles()
	// An assignment's source names the files handed over with it (before
	// the sender chose files: every uncommitted path of their tree); only
	// its participant reads them.
	for i := range o.Assignments {
		if o.Assignments[i].Participant != reader {
			o.Assignments[i].Source = o.Assignments[i].Source.WithoutFiles()
		}
	}
	for i := range o.Results {
		if o.Results[i].Author != reader {
			o.Results[i].Source = o.Results[i].Source.WithoutFiles()
		}
	}
	for i := range o.Executions {
		x := &o.Executions[i]
		if x.Actor == reader {
			continue
		}
		var keep []string
		for _, p := range x.ChangedSince {
			if _, dirty := x.Source.Files[p]; dirty {
				x.ChangedWithheld = true
			} else {
				keep = append(keep, p)
			}
		}
		x.ChangedSince = keep
		x.Source = x.Source.WithoutFiles()
	}
	for i := range o.Resources {
		if o.Resources[i].AddedBy != reader {
			o.Resources[i].Source = o.Resources[i].Source.WithoutFiles()
		}
	}
}

// Build assembles the overview. Private owner notes are included only when
// private is true; callers preparing material for other participants pass false.
func Build(s *workspace.Session, workID string, private bool) (*Overview, error) {
	f, err := Load(s.Store, workID)
	if err != nil {
		return nil, err
	}
	return Derive(s, f, s.Snapshot(), private), nil
}

// Derive interprets loaded facts against the source as it is now (src) and
// the artifacts and files on disk. It reads nothing from the store.
func Derive(s *workspace.Session, f *Facts, src gitx.Snapshot, private bool) *Overview {
	w := f.Work
	// Empty lists are [] in JSON, never null: consumers index them directly.
	o := &Overview{ProjectID: s.Project.ID, ProjectName: s.Project.Name, Work: w, Source: src,
		Corrections: []store.Entry{}, Ended: []Ended{}, Decisions: []store.Entry{}, Outcomes: []store.Entry{}, Candidates: []store.Entry{},
		Observed: []store.Entry{}, Hypotheses: []store.Entry{}, Proposals: []store.Entry{},
		Assignments: []AssignmentView{}, Results: []ResultView{}, Executions: []ExecView{}, Resources: []ResourceView{},
		Attention: []string{}, New: []string{}}
	o.History = f.History
	o.assignRev = map[string]int{}
	for _, a := range f.Assignments {
		o.assignRev[a.ID] = a.IntentRev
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

	entries := f.Entries
	answered := map[string]bool{}
	for _, e := range entries {
		if e.Kind == "decision" && e.ReID != "" {
			answered[e.ReID] = true
		}
	}
	shared := map[string]string{}
	about := map[string][]store.Entry{}
	for _, e := range entries {
		if e.Kind == "share" && e.ReID != "" && shared[e.ReID] == "" {
			shared[e.ReID] = e.ID
		}
		if e.ReID != "" && (!e.Private || private) && e.Kind != "share" {
			about[e.ReID] = append(about[e.ReID], e)
		}
	}
	ended := map[string]Ended{}
	for _, e := range entries {
		if e.Ends != "" {
			if _, done := ended[e.Ends]; !done { // the store refuses a second ending
				x := Ended{By: e.ID, How: "replaced"}
				if e.Kind == "retraction" {
					x.How, x.Reason = "withdrawn", e.Body
				}
				ended[e.Ends] = x
			}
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
			if x, ok := ended[e.ID]; ok {
				x.Entry = e
				o.Ended = append(o.Ended, x)
			} else {
				o.Corrections = append(o.Corrections, e)
			}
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

	results, recs := f.Results, f.Recs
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
	for _, a := range f.Assignments {
		av := AssignmentView{Assignment: a, Stale: a.IntentRev < cur, Results: []string{}}
		for _, r := range byAssign[a.ID] {
			av.Results = append(av.Results, r.ID)
		}
		// Earlier versions recorded an assignment first and its package stored
		// afterwards; an interrupted handoff left one with no package.
		// Nobody was given it, so nobody is working on it.
		av.Unprepared = a.PackageSHA == ""
		av.Awaiting = a.Status == "open" && len(av.Results) == 0 && !av.Unprepared
		if av.Unprepared && a.Status == "open" {
			o.Attention = append(o.Attention, fmt.Sprintf("%s: its handoff was interrupted before a package was stored — nobody was given it; withdraw it (vhwb withdraw %s)", a.ID, a.ID))
		}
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

	for _, e := range f.Executions {
		try := e.Private && shared[e.ID] == ""
		if try && !private {
			continue // an owner's private try: like a private note
		}
		ev := ExecView{Execution: e, Outcome: e.Outcome(), SourceCurrent: e.Source.SameSource(o.Source), AssignmentRev: o.assignRev[e.AssignmentID], SharedBy: shared[e.ID], About: about[e.ID]}
		ev.Attribution = o.Attribution(e.IntentRev, e.AssignmentID)
		bears := e.IntentRev
		if r := o.assignRev[e.AssignmentID]; r != 0 {
			bears = r
		}
		ev.Earlier = bears < cur
		ev.SourceTracked = e.Source.Git && o.Source.Git
		if !ev.SourceCurrent && ev.SourceTracked {
			ev.ChangedSince, ev.ChangedKnown = gitx.Changed(s.Workspace.Path, e.Source, o.Source)
			ev.ChangedInputs = changedInputs(e, s.Workspace.Path, o.Source.Root, ev.ChangedSince)
		}
		if e.OutputSHA != "" {
			if _, err := s.Artifacts.Path(e.OutputSHA); err != nil {
				ev.OutputMissing = true
				o.Attention = append(o.Attention, fmt.Sprintf("%s: captured output is missing from the artifact store", e.ID))
			}
		}
		if e.State != "finished" {
			o.Attention = append(o.Attention, fmt.Sprintf("%s: `%s` — %s. It may or may not have taken effect; it was not retried", e.ID, ClipLine(QuoteArgv(e.Argv), 60), ev.Outcome))
		}
		isNew(e.ID, e.RequestedAt)
		if try {
			o.Tries = append(o.Tries, ev)
			continue
		}
		o.Executions = append(o.Executions, ev)
	}

	for _, r := range f.Resources {
		rv := ResourceView{Resource: r, State: ResourceState(s, r), AttachedIn: ResourceElsewhere(o.Source, r)}
		if rv.State == "missing" {
			o.Attention = append(o.Attention, fmt.Sprintf("%s: %s is missing (%s)", r.ID, r.Ref, r.Kind))
		}
		isNew(r.ID, r.CreatedAt)
		o.Resources = append(o.Resources, rv)
	}
	return o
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

// ChangedInput is a path Git lists as changed since a run that the run had
// declared with --input. SHA256 is the digest vhwb took of the declared file
// before the command started; whether the command then read it, all of it or
// none, is not recorded. Now describes the path in this workspace, without
// reading it: "not_found" (nothing there), "present" (something is there; its
// bytes were not compared, and Git listing a path does not mean they differ)
// or "unknown" (it could not be looked at). Gone is Now == "not_found"; false
// is not evidence that the file is there or that it differs.
type ChangedInput struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Now    string `json:"now"`
	Gone   bool   `json:"gone"`
}

// changedInputs matches the paths Git lists as changed (relative to the
// repository root) with the files the run declared (relative to the
// workspace), by their place in the repository, so that a run made in
// another checkout of it is matched too. The path is looked at here only.
func changedInputs(e store.Execution, ws, root string, changed []string) []ChangedInput {
	rel, err := filepath.Rel(root, ws)
	if root == "" || err != nil || strings.HasPrefix(rel, "..") {
		return nil
	}
	var out []ChangedInput
	for _, p := range changed {
		for _, in := range e.Inputs {
			if (in.FromRun != "" && !in.Recognised) || in.SHA256 == "" || filepath.Join(rel, in.Path) != filepath.Clean(p) {
				continue
			}
			c := ChangedInput{Path: p, SHA256: in.SHA256, Now: "present"}
			if _, err := os.Lstat(filepath.Join(ws, in.Path)); errors.Is(err, os.ErrNotExist) {
				c.Now, c.Gone = "not_found", true
			} else if err != nil {
				c.Now = "unknown"
			}
			out = append(out, c)
		}
	}
	return out
}

// ChangedInputsLine says, for the changed paths a run declared, what vhwb
// hashed before it started and what is at the path here now; "" when none.
func ChangedInputsLine(cs []ChangedInput) string {
	var parts []string
	for _, c := range cs {
		now := map[string]string{"not_found": "not found here now", "present": "still here, current bytes not compared", "unknown": "cannot be looked at here"}[c.Now]
		parts = append(parts, fmt.Sprintf("%s: declared input, sha256:%s taken before the run started; %s", LineSafe(c.Path), short(c.SHA256), now))
	}
	return strings.Join(parts, "; ")
}

// Paths renders a list of changed files for one line: the first few, then a count.
func Paths(paths []string, known bool, max int) string {
	if !known {
		return "which files changed is not known"
	}
	if len(paths) == 0 {
		return "Git lists no changed path"
	}
	if len(paths) <= max {
		return strings.Join(paths, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(paths[:max], ", "), len(paths)-max)
}

// ChangedText says which paths changed since the run, for n of them, and
// that some were not shown when they were withheld from this reader.
func (x ExecView) ChangedText(n int) string {
	t := Paths(x.ChangedSince, x.ChangedKnown, n)
	if x.ChangedWithheld {
		t += " (and files that were uncommitted in that run, not shown to you)"
	}
	return t
}
