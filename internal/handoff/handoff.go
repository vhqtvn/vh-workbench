// Package handoff prepares a bounded context package for one assignment.
//
// A package is a selection, not a summary: the objective and the owner's
// corrections are carried verbatim, everything else is included in priority
// order for the stated purpose until the size budget is reached, and whatever
// is left out is named with the command that retrieves it. The owner's
// private notes are never an input.
package handoff

import (
	"errors"
	"fmt"
	"strings"

	"github.com/vhqtvn/vh-workbench/internal/gitx"
	"github.com/vhqtvn/vh-workbench/internal/store"
	"github.com/vhqtvn/vh-workbench/internal/view"
	"github.com/vhqtvn/vh-workbench/internal/workspace"
)

// Purposes and what each is for. "investigate" and "review" are independent:
// they withhold earlier participants' interpretations.
var Purposes = map[string]string{
	"implement":   "build or change something toward the objective",
	"debug":       "find the cause of a specific failure",
	"investigate": "form an independent view from the objective and raw material",
	"review":      "independently assess the current candidate",
	"continue":    "pick up where earlier participants left off",
}

func Independent(purpose string) bool { return purpose == "investigate" || purpose == "review" }

type Options struct {
	Budget int
	// OutputTail returns the last n bytes of an execution's captured output.
	OutputTail func(e store.Execution, n int) string
	// References are repository paths the project file asks to point at.
	References []string
	// PatchErr: the working tree was dirty and its diff could not be kept.
	PatchErr error
}

type section struct {
	title string
	body  string
	hint  string // how to get it when omitted
}

// Build renders the package for assignment a from an overview that was built
// without private notes.
func Build(o *view.Overview, a store.Assignment, opt Options) string {
	if len(o.Notes) > 0 {
		panic("handoff.Build: overview contains private notes")
	}
	ind := Independent(a.Purpose)
	var b strings.Builder
	w := o.Work

	fmt.Fprintf(&b, "# Assignment %s — %s (%s)\n\n", a.ID, w.Title, w.ID)
	fmt.Fprintf(&b, "You are `%s`. Purpose: **%s** — %s.\nProject: %s. Prepared %s by %s.\n\n", a.Participant, a.Purpose, Purposes[a.Purpose], o.ProjectName, a.CreatedAt, a.CreatedBy)

	fmt.Fprintf(&b, "## Objective (revision r%d — verbatim from the owner)\n\n%s\n\n", o.Intent.Rev, o.Intent.Text)
	if len(o.History) > 1 {
		b.WriteString("The objective has changed before. Earlier wording is history, not instruction:\n\n")
		for i := 1; i < len(o.History); i++ {
			h := o.History[i]
			reason := h.Reason
			if reason == "" {
				reason = "(no reason recorded)"
			}
			fmt.Fprintf(&b, "- r%d → r%d: %s\n  - r%d was: %s\n", h.Rev-1, h.Rev, reason, h.Rev-1, view.Clip(o.History[i-1].Text, 240))
		}
		b.WriteString("\n")
	}
	if len(o.Corrections) > 0 {
		b.WriteString("## Corrections from the owner (verbatim — these override anything below)\n\n")
		b.WriteString("All of these are in force. If two of them, or one of them and the objective, seem to conflict, do not choose between them: report `blocked` naming both, or record a proposal.\n\n")
		for _, e := range o.Corrections {
			tag := fmt.Sprintf("under r%d", e.IntentRev)
			if e.IntentRev < o.Intent.Rev {
				tag = fmt.Sprintf("given under r%d, before the current objective; still in force", e.IntentRev)
			}
			if e.ReID != "" && ended(o, e.ReID) {
				tag += ", replaces " + e.ReID
			}
			fmt.Fprintf(&b, "- (%s, %s) %s\n", e.ID, tag, strings.ReplaceAll(e.Body, "\n", "\n  "))
		}
		b.WriteString("\n")
	}
	if len(o.Ended) > 0 {
		b.WriteString("No longer in force — do not follow these, even if an earlier package or report quotes them:\n\n")
		for _, x := range o.Ended {
			how := "replaced by " + x.By
			if x.How == "withdrawn" {
				how = "withdrawn by the owner: " + view.Clip(x.Reason, 200)
			}
			fmt.Fprintf(&b, "- %s (%s): was \"%s\"\n", x.ID, how, view.Clip(x.Body, 160))
		}
		b.WriteString("\n")
	}
	if a.Brief != "" {
		fmt.Fprintf(&b, "## Your part\n\n%s\n\n", a.Brief)
	}

	fmt.Fprintf(&b, "## Source\n\n- Workspace: `%s`\n- Prepared against: `%s`\n", a.Source.Root, a.Source.Short())
	switch {
	case a.Source.Dirty && a.PatchSHA != "":
		fmt.Fprintf(&b, "- The working tree had uncommitted changes at handoff (%d untracked file(s)); the tracked diff is kept: `vhwb show %s --patch`\n", a.Source.Untracked, a.ID)
	case a.Source.Dirty:
		why := "it was not captured"
		if opt.PatchErr != nil {
			why = "capturing it failed: " + view.Clip(opt.PatchErr.Error(), 200)
		}
		fmt.Fprintf(&b, "- The working tree had uncommitted changes at handoff (%d untracked file(s)). The diff was NOT kept (%s); only a fingerprint of each changed file is recorded, so this exact source cannot be restored from the workbench.\n", a.Source.Untracked, why)
	}
	if a.Source.Branch != "" {
		b.WriteString("- The branch name is a label and may move; the commit id above is what this assignment means.\n")
	}
	for _, r := range opt.References {
		fmt.Fprintf(&b, "- Project reference: `%s`\n", view.Clip(r, 200))
	}
	b.WriteString("\n")

	b.WriteString(protocol(a))

	// Optional sections, most important first for this purpose.
	var secs []section
	add := func(title, body, hint string) {
		if strings.TrimSpace(body) != "" {
			secs = append(secs, section{title, body, hint})
		}
	}
	show := "vhwb work show " + w.ID + " --json"
	if !strings.ContainsAny(a.Participant, " \t\n'\"`$\\") {
		show += " --as " + a.Participant
	}

	entries := func(es []store.Entry, max int) string { return entries(o, es, max) }
	decisions := entries(o.Decisions, 400)
	candidates := entries(o.Candidates, 400)
	material := resources(o)
	execs := executions(o, a.Purpose == "debug", opt)
	observed := entries(o.Observed, 300)
	results := results(o)
	open := entries(o.Hypotheses, 300) + entries(o.Proposals, 300)
	others := otherAssignments(o, a.ID)

	switch {
	case ind:
		add("Decisions already made by the owner (constraints)", decisions, show)
		add("What to look at", candidates, show)
		add("Material (inspect it yourself: `vhwb show <id>`)", material, show)
		add("Executions recorded by the workbench (raw; draw your own conclusions)", execs, show)
		add("Observations (attributed; as reported, not verified)", observed, show)
		withheld := len(o.Results) + len(o.Hypotheses) + len(o.Proposals)
		if withheld > 0 {
			add("Deliberately withheld", fmt.Sprintf("%d earlier report(s), %d hypothesis(es) and %d proposal(s) exist for this work and were left out on purpose so that your view is your own. Do not go looking for them before you report.\n",
				len(o.Results), len(o.Hypotheses), len(o.Proposals)), "")
		}
	case a.Purpose == "debug":
		add("Executions recorded by the workbench", execs, show)
		add("Material", material, show)
		add("Observations (attributed claims)", observed, show)
		add("Earlier reports (attributed claims, not verified facts)", results, show)
		add("Hypotheses and proposals (open)", open, show)
		add("Decisions", decisions, show)
		add("Candidates", candidates, show)
	default: // implement, continue
		add("Decisions already made by the owner", decisions, show)
		add("Current candidate(s)", candidates, show)
		add("Earlier reports (attributed claims, not verified facts)", results, show)
		add("Executions recorded by the workbench", execs, show)
		add("Hypotheses and proposals (open)", open, show)
		add("Observations (attributed claims)", observed, show)
		add("Material", material, show)
		add("Other assignments on this work", others, show)
	}

	budget := opt.Budget
	var omitted []string
	for _, s := range secs {
		chunk := "## " + s.title + "\n\n" + s.body + "\n"
		if budget > 0 && b.Len()+len(chunk) > budget && s.hint != "" {
			omitted = append(omitted, s.title)
			continue
		}
		b.WriteString(chunk)
	}
	if len(omitted) > 0 {
		fmt.Fprintf(&b, "## Left out to keep this package small\n\nThese exist and were not included: %s. Retrieve what you need with `%s` or `vhwb show <id>`; do not assume they are empty.\n",
			strings.Join(omitted, "; "), show)
	}
	return b.String()
}

func ended(o *view.Overview, id string) bool {
	for _, x := range o.Ended {
		if x.ID == id {
			return true
		}
	}
	return false
}

func protocol(a store.Assignment) string {
	id := a.ID
	return fmt.Sprintf(`## How to work with the workbench

Run these from the workspace. First identify yourself, so that what you record is attributed to you and you are shown what participants are shown:

    export VHWB_ACTOR=%[2]s

- `+"`vhwb check %[1]s`"+` — has the objective changed since this was prepared? Run it before you report and after any long step.
- `+"`vhwb run --for %[1]s --checks \"<what a zero exit shows>\" -- <command...>`"+` — run a test or tool so the workbench records the real exit code and output. A result you only describe is a claim; one run this way is evidence.
- `+"`vhwb attach --for %[1]s <path>`"+` — reference a file as material or evidence (`+"`--copy`"+` keeps a snapshot).
- `+"`vhwb add observation|hypothesis|proposal|candidate --for %[1]s \"<text>\"`"+` — record something as you go. Say under what conditions you observed it.
- `+"`vhwb report %[1]s --status done|partial|blocked|failed -m \"<text>\"`"+` — deliver your result (for a long one, pipe it: `+"`--file -`"+`; avoid writing a report file into the workspace). State what you did, what you verified and how, and what remains uncertain. To correct a report, deliver another: both are kept.

Evidence is tied to the exact source it ran on, including uncommitted and untracked files. `+"`vhwb check %[1]s`"+` lists the files that differ from the handoff source; if files you did not touch are changing, someone else is working in the tree — record that as an observation instead of re-running until it looks clean.

If something you need is missing, report `+"`blocked`"+` and name it instead of guessing. You may question the objective, the decomposition or the approach: record it with `+"`vhwb add proposal`"+`. Changing the objective is the owner's decision, not yours.

`, id, shellQuote(a.Participant))
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(view.Clip(s, 80), "'", "'\\''") + "'"
}

func entries(o *view.Overview, es []store.Entry, max int) string {
	var b strings.Builder
	for _, e := range es {
		fmt.Fprintf(&b, "- %s (%s, %s): %s\n", e.ID, e.Author, o.Attribution(e.IntentRev, e.AssignmentID), view.Clip(e.Body, max))
	}
	return b.String()
}

func results(o *view.Overview) string {
	var b strings.Builder
	for _, r := range o.Results {
		tag := fmt.Sprintf("answers objective r%d", r.IntentRev)
		if r.Earlier {
			tag = fmt.Sprintf("answers the EARLIER objective r%d — may still be useful, does not by itself satisfy r%d", r.IntentRev, o.Intent.Rev)
		}
		fmt.Fprintf(&b, "- %s [%s] by %s on %s (%s): %s", r.ID, r.Status, r.Author, r.AssignmentID, tag, view.Clip(r.Body, 500))
		if r.Reconciled != nil {
			fmt.Fprintf(&b, "\n  - owner's reading against r%d: %s. %s", r.Reconciled.IntentRev, r.Reconciled.Verdict, r.Reconciled.Note)
		}
		fmt.Fprintf(&b, "\n  - full text: `vhwb show %s`\n", r.ID)
	}
	return b.String()
}

func executions(o *view.Overview, tails bool, opt Options) string {
	var b strings.Builder
	es := o.Executions
	if len(es) > 8 {
		fmt.Fprintf(&b, "(%d earlier executions not listed)\n", len(es)-8)
		es = es[len(es)-8:]
	}
	for _, e := range es {
		src := "same source as now"
		if !e.SourceCurrent {
			src = "source has changed since: " + e.Source.Short()
		}
		if !e.SourceTracked {
			src = "source not tracked"
		}
		fmt.Fprintf(&b, "- %s: `%s` → %s (%s; %s)", e.ID, view.Clip(strings.Join(e.Argv, " "), 300), e.Outcome, src, e.Attribution)
		if e.Criterion != "" {
			fmt.Fprintf(&b, "; meant to check: %s", view.Clip(e.Criterion, 300))
		}
		for _, in := range e.Inputs {
			fmt.Fprintf(&b, "; input %s sha256:%s", view.Clip(in.Path, 200), short(in.SHA256))
		}
		fmt.Fprintf(&b, "; output: `vhwb show %s`\n", e.ID)
		failed := e.ExitCode != nil && *e.ExitCode != 0
		if tails && failed && opt.OutputTail != nil {
			if t := opt.OutputTail(e.Execution, 1500); t != "" {
				fmt.Fprintf(&b, "\n  ```\n  %s\n  ```\n", strings.ReplaceAll(strings.TrimSpace(t), "\n", "\n  "))
			}
		}
	}
	return b.String()
}

func resources(o *view.Overview) string {
	var b strings.Builder
	for _, r := range o.Resources {
		state := ""
		if r.State != "ok" {
			state = " — " + strings.ToUpper(r.State)
		}
		label := ""
		if r.Label != "" {
			label = " — " + view.Clip(r.Label, 200)
		}
		fmt.Fprintf(&b, "- %s: %s `%s`%s%s\n", r.ID, r.Kind, view.Clip(r.Ref, 300), label, state)
	}
	return b.String()
}

func otherAssignments(o *view.Overview, self string) string {
	var b strings.Builder
	for _, a := range o.Assignments {
		if a.ID == self {
			continue
		}
		st := "has not reported"
		if len(a.Results) > 0 {
			st = "reported " + strings.Join(a.Results, ", ")
		} else if a.Status != "open" {
			st = a.Status
		}
		fmt.Fprintf(&b, "- %s → %s (%s, under r%d): %s\n", a.ID, view.Clip(a.Participant, 60), a.Purpose, a.IntentRev, st)
	}
	return b.String()
}

func short(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

// Request is what the owner (or a participant taking up work) asks for.
type Request struct {
	WorkID, To, Purpose, Brief, Actor string
	Budget                            int
	// Pause, if set, is called at named points ("loaded", "stored") so a
	// test can let other writers act at exactly that moment.
	Pause func(step string)
}

// attempts bounds how often a handoff is rebuilt when the objective keeps
// changing underneath it. Each attempt costs a store read and a render, not
// a git call.
const attempts = 3

// Create prepares an assignment and publishes it in one step.
//
// The package is rendered from one read snapshot of the store and stored
// before anything about the assignment becomes visible; publishing then
// checks, in the same write that creates the record, that the objective is
// still the one the package states. If it is not, the package is rebuilt
// from a fresh snapshot. So a published assignment always has its package,
// and the package always states the objective the assignment records. An
// interruption at any point leaves either nothing or a stored package that
// nothing refers to.
//
// No write transaction is held while git runs or the package is rendered.
func Create(s *workspace.Session, r Request) (store.Assignment, string, error) {
	if _, ok := Purposes[r.Purpose]; !ok {
		return store.Assignment{}, "", fmt.Errorf("unknown purpose %q", r.Purpose)
	}
	pause := r.Pause
	if pause == nil {
		pause = func(string) {}
	}
	snap := s.Snapshot()
	a := store.Assignment{WorkID: r.WorkID, Participant: strings.Join(strings.Fields(r.To), " "), Purpose: r.Purpose, Brief: r.Brief, Source: snap, CreatedBy: r.Actor}
	if a.Participant == "" {
		return a, "", fmt.Errorf("an assignment needs a participant (--to)")
	}
	var patchErr error
	if snap.Git && snap.Dirty {
		// A commit id says nothing about uncommitted work; keep the diff.
		// If it cannot be kept the package says so instead of pointing at it.
		var patch []byte
		if patch, patchErr = gitx.Patch(snap.Root); patchErr == nil {
			a.PatchSHA, _, patchErr = s.Artifacts.PutBytes(patch)
		}
	}
	opt := Options{Budget: r.Budget, PatchErr: patchErr, OutputTail: func(e store.Execution, n int) string {
		b, err := s.Artifacts.Read(e.OutputSHA)
		if err != nil {
			return ""
		}
		if len(b) > n {
			b = b[len(b)-n:]
		}
		return string(b)
	}}
	if opt.Budget == 0 {
		opt.Budget = s.Config.HandoffBudget
	}
	if pf := s.ProjectFile(); pf != nil {
		opt.References = pf.References
	}
	id, err := s.Store.ReserveID("A")
	if err != nil {
		return a, "", err
	}
	a.ID = id
	for try := 1; ; try++ {
		f, err := view.Load(s.Store, r.WorkID)
		if err != nil {
			return a, "", err
		}
		pause("loaded")
		o := view.Derive(s, f, snap, false) // false: private notes never enter a package
		a.IntentRev, a.AsOf = o.Intent.Rev, f.AsOf
		a.CreatedAt = s.Store.Now().UTC().Format(store.TimeFormat)
		pkg := Build(o, a, opt)
		sha, _, err := s.Artifacts.PutBytes([]byte(pkg))
		if err != nil {
			return a, "", fmt.Errorf("storing the package failed; no assignment was made: %w", err)
		}
		a.PackageSHA = sha
		pause("stored")
		pub, err := s.Store.PublishAssignment(a)
		var conflict *store.RevisionConflict
		if errors.As(err, &conflict) && try < attempts {
			continue
		}
		if conflict != nil {
			return a, "", fmt.Errorf("the objective changed %d times while this handoff was being prepared (now r%d); no assignment was made — try again", attempts, conflict.Current.Rev)
		}
		return pub, pkg, err
	}
}
