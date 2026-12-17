// Package handoff prepares a bounded context package for one assignment.
//
// A package is a selection, not a summary: the objective and the owner's
// corrections are carried verbatim, everything else is included in priority
// order for the stated purpose until the size budget is reached, and whatever
// is left out is named with the command that retrieves it. The owner's
// private notes are never an input.
package handoff

import (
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
		for _, e := range o.Corrections {
			fmt.Fprintf(&b, "- (%s, under r%d) %s\n", e.ID, e.IntentRev, strings.ReplaceAll(e.Body, "\n", "\n  "))
		}
		b.WriteString("\n")
	}
	if a.Brief != "" {
		fmt.Fprintf(&b, "## Your part\n\n%s\n\n", a.Brief)
	}

	fmt.Fprintf(&b, "## Source\n\n- Workspace: `%s`\n- Prepared against: `%s`\n", a.Source.Root, a.Source.Short())
	if a.Source.Dirty {
		fmt.Fprintf(&b, "- The working tree had uncommitted changes at handoff (%d untracked file(s)); the tracked diff is kept: `vhwb show %s --patch`\n", a.Source.Untracked, a.ID)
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

func entries(es []store.Entry, max int) string {
	var b strings.Builder
	for _, e := range es {
		fmt.Fprintf(&b, "- %s (%s, under r%d): %s\n", e.ID, e.Author, e.IntentRev, view.Clip(e.Body, max))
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
		fmt.Fprintf(&b, "- %s: `%s` → %s (%s; under r%d)", e.ID, view.Clip(strings.Join(e.Argv, " "), 300), e.Outcome, src, e.IntentRev)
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
}

// Create records a new assignment against the current objective and source,
// renders its package and stores the exact text that was handed over.
func Create(s *workspace.Session, r Request) (store.Assignment, string, error) {
	if _, ok := Purposes[r.Purpose]; !ok {
		return store.Assignment{}, "", fmt.Errorf("unknown purpose %q", r.Purpose)
	}
	snap := s.Snapshot()
	a := store.Assignment{WorkID: r.WorkID, Participant: r.To, Purpose: r.Purpose, Brief: r.Brief, Source: snap, CreatedBy: r.Actor}
	if snap.Git && snap.Dirty {
		// A commit id says nothing about uncommitted work; keep the diff.
		if patch, err := gitx.Patch(snap.Root); err == nil {
			if sha, _, err := s.Artifacts.PutBytes(patch); err == nil {
				a.PatchSHA = sha
			}
		}
	}
	a, err := s.Store.CreateAssignment(a)
	if err != nil {
		return a, "", err
	}
	o, err := view.Build(s, r.WorkID, false) // false: private notes never enter a package
	if err != nil {
		return a, "", err
	}
	opt := Options{Budget: r.Budget, OutputTail: func(e store.Execution, n int) string {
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
	pkg := Build(o, a, opt)
	sha, _, err := s.Artifacts.PutBytes([]byte(pkg))
	if err != nil {
		return a, "", err
	}
	if err := s.Store.SetAssignmentPackage(a.ID, sha); err != nil {
		return a, "", err
	}
	a.PackageSHA = sha
	return a, pkg, nil
}
