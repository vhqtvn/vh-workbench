// Package handoff prepares a bounded context package for one assignment.
//
// A package is a selection, not a summary: the objective and the owner's
// corrections are carried verbatim, everything else is included in priority
// order for the stated purpose until the size budget is reached, and whatever
// is left out is named with the command that retrieves it. The owner's
// private notes are never an input.
package handoff

import (
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/vhqtvn/vh-workbench/internal/artifact"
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
	// Parcel is the uncommitted change the sender chose to hand over (nil:
	// none). Withheld: the sender's tree had uncommitted changes that are
	// not in it.
	Parcel   *gitx.Parcel
	Withheld bool
	// Owner is the project owner's actor name: an objective recorded under
	// it is labelled as the owner's; any other author is named as such.
	Owner string
}

type item struct {
	id   string // what `vhwb show` retrieves; "" for text that has no record
	text string
}

type section struct {
	title string
	items []item
	hint  string // how to get it when omitted; "" means it is never left out
}

// RecordedBy says who recorded an objective revision. Who recorded it is
// what the workbench knows; it does not certify who first said the words or
// agreed to them. Only an objective recorded under the owner's name is
// called the owner's.
func RecordedBy(author, owner string) string {
	switch {
	case author == "":
		return "no author was recorded"
	case owner != "" && author == owner:
		return "recorded by the owner (" + view.LineSafe(author) + ")"
	default:
		return "recorded by " + view.LineSafe(author) + ", not by the owner"
	}
}

// Build renders the package for assignment a from an overview that was built
// without private notes.
func Build(o *view.Overview, a store.Assignment, opt Options) string {
	pkg, _ := Render(o, a, opt)
	return pkg
}

// Render is Build, also returning what was included and left out.
func Render(o *view.Overview, a store.Assignment, opt Options) (string, Manifest) {
	if len(o.Notes) > 0 {
		panic("handoff.Build: overview contains private notes")
	}
	ind := Independent(a.Purpose)
	var b strings.Builder
	w := o.Work

	fmt.Fprintf(&b, "# Assignment %s — %s (%s)\n\n", a.ID, w.Title, w.ID)
	fmt.Fprintf(&b, "You are `%s`. Purpose: **%s** — %s.\nProject: %s. Prepared %s by %s.\n\n", a.Participant, a.Purpose, Purposes[a.Purpose], o.ProjectName, a.CreatedAt, a.CreatedBy)

	if w.Status == "parked" || w.Status == "closed" {
		note := ""
		if w.CloseNote != "" {
			note = " — " + view.Clip(w.CloseNote, 200)
		}
		fmt.Fprintf(&b, "**The work item %s was %s when this package was prepared%s.** Ask the owner before working on it; `vhwb check %s` says whether that is still so.\n\n", w.ID, w.Status, note, a.ID)
	}

	fmt.Fprintf(&b, "## Objective (revision r%d — %s, quoted as recorded)\n\n%s\n\n", o.Intent.Rev, RecordedBy(o.Intent.Author, opt.Owner), o.Intent.Text)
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
			if e.Ends != "" {
				tag += ", replaces " + e.Ends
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
	case opt.Parcel != nil && a.PatchSHA != "":
		fmt.Fprintf(&b, "- Uncommitted changes handed over with this assignment — %d file(s), whole files, chosen by the sender:\n", len(opt.Parcel.Files))
		for _, f := range opt.Parcel.Files {
			fmt.Fprintf(&b, "  - `%s` (%s)\n", view.ClipLine(f.Path, 300), statusWord(f.Status))
		}
		fmt.Fprintf(&b, "  Get them with `vhwb show %s --patch`; on the commit above, `git apply` of that patch gives exactly this source.\n", a.ID)
	case a.Source.Dirty && a.PatchSHA != "":
		fmt.Fprintf(&b, "- The working tree had uncommitted changes at handoff (%d untracked file(s)); the tracked diff is kept: `vhwb show %s --patch`\n", a.Source.Untracked, a.ID)
	case a.Source.Dirty:
		why := "it was not captured"
		if opt.PatchErr != nil {
			why = "capturing it failed: " + view.Clip(opt.PatchErr.Error(), 200)
		}
		fmt.Fprintf(&b, "- The working tree had uncommitted changes at handoff (%d untracked file(s)). The diff was NOT kept (%s); only a fingerprint of each changed file is recorded, so this exact source cannot be restored from the workbench.\n", a.Source.Untracked, why)
	}
	if opt.Withheld {
		b.WriteString("- The sender also had uncommitted changes that were not handed over; they are not part of this assignment. If you need something that is not here, ask for it in your report.\n")
	}
	if a.Source.Branch != "" {
		b.WriteString("- The branch name is a label and may move; the commit id above is what this assignment means.\n")
	}
	for _, r := range opt.References {
		fmt.Fprintf(&b, "- Project reference: `%s`\n", view.Clip(r, 200))
	}
	b.WriteString("\n")

	b.WriteString(protocol(a))

	mandatory := b.Len()

	// Optional sections, most important first for this purpose. Each is a
	// list of items with ids; items are chosen one by one, so a budget drops
	// the least relevant items, not whole sections, and every dropped item
	// is named by id.
	var secs []section
	add := func(title string, items []item, hint string) {
		if len(items) > 0 {
			secs = append(secs, section{title: title, items: items, hint: hint})
		}
	}
	show := "vhwb work show " + w.ID + " --json"
	if !strings.ContainsAny(a.Participant, " \t\n'\"`$\\") {
		show += " --as " + a.Participant
	}

	entries := func(es []store.Entry, max int) []item { return entries(o, es, max) }
	decisions := entries(o.Decisions, 400)
	candidates := entries(o.Candidates, 400)
	material := resources(o)
	execs := executions(o, a.Purpose == "debug", ind, opt)
	observed := entries(o.Observed, 300)
	results := results(o)
	// A proposal the owner has decided is not open; it is listed with its
	// decision (never in an independent package, which withholds proposals).
	var undecided, decided []store.Entry
	for _, e := range o.Proposals {
		if o.DecisionOn(e.ID) != "" {
			decided = append(decided, e)
		} else {
			undecided = append(undecided, e)
		}
	}
	open := append(entries(o.Hypotheses, 300), entries(undecided, 300)...)
	var decidedItems []item
	for _, it := range entries(decided, 300) {
		it.text = strings.TrimSuffix(it.text, "\n") + " — decided in " + o.DecisionOn(it.id) + "\n"
		decidedItems = append(decidedItems, it)
	}
	others := otherAssignments(o, a.ID)

	switch {
	case ind:
		// Without what a decision answers: that is a proposal withheld here.
		var plain []store.Entry
		for _, d := range o.Decisions {
			d.ReID = ""
			plain = append(plain, d)
		}
		add("Decisions already made by the owner (constraints)", entries(plain, 400), show)
		add("What to look at", candidates, show)
		add("Material (inspect it yourself: `vhwb show <id>`)", material, show)
		add("Executions recorded by the workbench (raw; draw your own conclusions)", execs, show)
		add("Observations (attributed; as reported, not verified)", observed, show)
		withheld := len(o.Results) + len(o.Hypotheses) + len(o.Proposals)
		if withheld > 0 {
			add("Deliberately withheld", []item{{text: fmt.Sprintf("%d earlier report(s), %d hypothesis(es) and %d proposal(s) exist for this work and were left out on purpose so that your view is your own. Do not go looking for them before you report.\n",
				len(o.Results), len(o.Hypotheses), len(o.Proposals))}}, "")
		}
	case a.Purpose == "debug":
		add("Executions recorded by the workbench", execs, show)
		add("Material", material, show)
		add("Observations (attributed claims)", observed, show)
		add("Earlier reports (attributed claims, not verified facts)", results, show)
		add("Hypotheses and proposals (open)", open, show)
		add("Proposals the owner has decided", decidedItems, show)
		add("Decisions", decisions, show)
		add("Candidates", candidates, show)
	default: // implement, continue
		add("Decisions already made by the owner", decisions, show)
		add("Current candidate(s)", candidates, show)
		add("Earlier reports (attributed claims, not verified facts)", results, show)
		add("Executions recorded by the workbench", execs, show)
		add("Hypotheses and proposals (open)", open, show)
		add("Proposals the owner has decided", decidedItems, show)
		add("Observations (attributed claims)", observed, show)
		add("Material", material, show)
		add("Other assignments on this work", others, show)
	}

	// The budget covers the whole package, this manifest included: room
	// for it is reserved, and grown if the first try did not fit.
	fixed := b.String()
	render := func(reserve int) (string, Manifest) {
		var b strings.Builder
		b.WriteString(fixed)
		m := Manifest{Budget: opt.Budget, Mandatory: mandatory, Included: []string{}, Omitted: []string{}, Retrieve: show}
		limit := opt.Budget - reserve
		uncut := 0 // sections that are never cut (no retrieval hint) count as mandatory
		for _, s := range secs {
			head := "## " + s.title + "\n\n"
			// The newest items matter most; they are kept first and shown
			// in their original order.
			keep := make([]bool, len(s.items))
			used := len(head) + 1
			for k := len(s.items) - 1; k >= 0; k-- {
				it := s.items[k]
				if it.text == "" {
					continue
				}
				if opt.Budget > 0 && s.hint != "" && b.Len()+used+len(it.text) > limit {
					continue
				}
				keep[k], used = true, used+len(it.text)
			}
			var body strings.Builder
			for k, it := range s.items {
				switch {
				case keep[k]:
					body.WriteString(it.text)
					if it.id != "" {
						m.Included = append(m.Included, it.id)
					}
				case it.id != "":
					m.Omitted = append(m.Omitted, it.id)
				default:
					m.OmittedOther++
				}
			}
			if body.Len() > 0 {
				b.WriteString(head + body.String() + "\n")
				if s.hint == "" {
					uncut += len(head) + body.Len() + 1
				}
			}
		}
		m.Mandatory = mandatory + uncut
		m.Optional = b.Len() - m.Mandatory
		body := b.String()
		// The manifest states the final size, its own lines included; the
		// numbers settle after a pass or two (only their digits can move).
		for pass := 0; pass < 4; pass++ {
			size := len(body) + len(m.text())
			over := 0
			if m.Budget > 0 && size > m.Budget {
				over = size - m.Budget
			}
			if pass > 0 && size == m.Size && over == m.Overrun {
				break
			}
			m.Size, m.Overrun = size, over
		}
		return body + m.text(), m
	}
	reserve := 0
	pkg, m := render(reserve)
	for try := 0; try < 8 && m.Overrun > 0 && m.Optional > 0; try++ {
		reserve += m.Overrun
		pkg, m = render(reserve)
	}
	return pkg, m
}

// Manifest says how a package was cut to size: nothing in it is a judgment
// about relevance beyond the fixed priority order of the purpose.
type Manifest struct {
	Budget    int `json:"budget"`    // requested bound in bytes (0: none)
	Size      int `json:"size"`      // the whole package as handed over
	Mandatory int `json:"mandatory"` // objective, history, corrections, brief, source, protocol: never cut
	Optional  int `json:"optional"`  // bytes of optional items included
	// Overrun: how far the whole package exceeds the budget. Only the parts
	// that are never cut (mandatory text and this manifest) can cause it.
	Overrun      int      `json:"overrun,omitempty"`
	Included     []string `json:"included"`
	Omitted      []string `json:"omitted"`
	OmittedOther int      `json:"omitted_without_id,omitempty"`
	Retrieve     string   `json:"retrieve"`
}

func (m Manifest) text() string {
	var b strings.Builder
	b.WriteString("## About this package\n\n")
	if m.Budget > 0 {
		fmt.Fprintf(&b, "- Size budget: %d bytes. Everything above this section is %d bytes: %d mandatory (never shortened) and %d of optional items.\n", m.Budget, m.Mandatory+m.Optional, m.Mandatory, m.Optional)
	} else {
		fmt.Fprintf(&b, "- No size budget. Everything above this section is %d bytes.\n", m.Mandatory+m.Optional)
	}
	if m.Budget > 0 && m.Mandatory > m.Budget {
		fmt.Fprintf(&b, "- The mandatory part alone exceeds the budget by %d bytes. It was not cut: the objective, corrections and instructions are always given in full.\n", m.Mandatory-m.Budget)
	}
	if m.Overrun > 0 {
		fmt.Fprintf(&b, "- With this section the whole package is %d bytes: %d over the budget. Only text that is never cut, and this section, caused it.\n", m.Size, m.Overrun)
	}
	if len(m.Omitted)+m.OmittedOther == 0 {
		b.WriteString("- Nothing was left out to fit the budget.\n")
	} else {
		fmt.Fprintf(&b, "- Left out to fit (%d): %s. They exist; do not assume they are empty. Retrieve one with `vhwb show <id>`, everything with `%s`.\n", len(m.Omitted)+m.OmittedOther, idList(m.Omitted, m.OmittedOther), m.Retrieve)
	}
	b.WriteString("- Long item text is shortened (ending in …); `vhwb show <id>` has it in full. Objective and corrections are never shortened.\n")
	return b.String()
}

func idList(ids []string, other int) string {
	s := strings.Join(ids, ", ")
	if other > 0 {
		if s != "" {
			s += " and "
		}
		s += fmt.Sprintf("%d earlier item(s) without an id", other)
	}
	return s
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

Evidence is tied to the exact source it ran on, including uncommitted and untracked files. `+"`vhwb check %[1]s`"+` lists the paths Git reports as changed since the handoff source; if files you did not touch are changing, someone else is working in the tree — record that as an observation instead of re-running until it looks clean.

Looking for a capability, an earlier run or a document? `+"`vhwb find \"<what you want>\"`"+` (add `+"`--work --for %[1]s`"+` to search the recorded work you may see); `+"`vhwb help <command>`"+` for details.

If something you need is missing, report `+"`blocked`"+` and name it instead of guessing. You may question the objective, the decomposition or the approach: record it with `+"`vhwb add proposal`"+`. Changing the objective is the owner's decision, not yours.

`, id, shellQuote(a.Participant))
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(view.Clip(s, 80), "'", "'\\''") + "'"
}

func entries(o *view.Overview, es []store.Entry, max int) []item {
	var out []item
	for _, e := range es {
		// Name what a decision is on only if that is in this overview: a
		// private note's id is not to appear in a package.
		on := ""
		if e.Kind == "decision" && e.ReID != "" && o.Has(e.ReID) {
			on = ", on " + e.ReID
		}
		out = append(out, item{e.ID, fmt.Sprintf("- %s (%s, %s%s): %s\n", e.ID, e.Author, o.Attribution(e.IntentRev, e.AssignmentID), on, view.Clip(e.Body, max))})
	}
	return out
}

func results(o *view.Overview) []item {
	var out []item
	for _, r := range o.Results {
		var b strings.Builder
		tag := fmt.Sprintf("answers objective r%d", r.IntentRev)
		if r.Earlier {
			tag = fmt.Sprintf("answers the EARLIER objective r%d — may still be useful, does not by itself satisfy r%d", r.IntentRev, o.Intent.Rev)
		}
		fmt.Fprintf(&b, "- %s [%s] by %s on %s (%s): %s", r.ID, r.Status, r.Author, r.AssignmentID, tag, view.Clip(r.Body, 500))
		if r.Reconciled != nil {
			fmt.Fprintf(&b, "\n  - owner's reading against r%d: %s. %s", r.Reconciled.IntentRev, r.Reconciled.Verdict, r.Reconciled.Note)
		}
		fmt.Fprintf(&b, "\n  - full text: `vhwb show %s`\n", r.ID)
		out = append(out, item{r.ID, b.String()})
	}
	return out
}

func executions(o *view.Overview, tails, ind bool, opt Options) []item {
	var out []item
	// o.Source is the source handed over (the commit plus the files chosen),
	// not the sender's tree: each run is told against what the receiver gets.
	matched := false
	for _, e := range o.Executions {
		var b strings.Builder
		src := "on the source handed over"
		switch {
		case !e.SourceTracked:
			src = "source not tracked"
		case onGiven(e.Source, o.Source):
			matched = true
		case modeUnknown(e.Source, o.Source):
			src = "on the commit handed over, with the same file contents; whether their executable bits matched was not recorded then"
		case keptOnly(e.Source, o.Source):
			src = "on the commit handed over, with uncommitted changes that were not handed over"
		default:
			src = "on another source: " + e.Source.Short()
		}
		fmt.Fprintf(&b, "- %s: `%s` → %s (%s; %s)", e.ID, view.ClipLine(view.QuoteArgv(e.Argv), 300), e.Outcome, src, e.Attribution)
		if src != "on the source handed over" && e.SourceTracked {
			// The same command on the source handed over, with another
			// outcome: something not handed over goes with the difference
			// (the kept changes, or the environment). Said as a fact, no cause.
			if m := sameCommandHandedOver(o, e); m != nil {
				fmt.Fprintf(&b, "; the same command on the source handed over: %s → %s", m.ID, m.Outcome)
			}
		}
		if e.Criterion != "" {
			fmt.Fprintf(&b, "; meant to check: %s", view.ClipLine(e.Criterion, 300))
		}
		for _, in := range e.Inputs {
			fmt.Fprintf(&b, "; input %s", view.Clip(view.InputLabel(in), 300))
		}
		fmt.Fprintf(&b, "; output: `vhwb show %s`\n", e.ID)
		if e.Earlier {
			fmt.Fprintf(&b, "  made under an EARLIER objective than the one above: check what it measured before relying on it\n")
		}
		if e.SharedBy != "" {
			fmt.Fprintf(&b, "  shared by the owner (%s) from their own tries\n", e.SharedBy)
		}
		for _, x := range e.About {
			if ind && (x.Kind == "hypothesis" || x.Kind == "proposal") {
				continue
			}
			fmt.Fprintf(&b, "  %s %s by %s on %s: %s\n", x.ID, x.Kind, x.Author, e.ID, view.Clip(x.Body, 300))
		}
		failed := e.ExitCode != nil && *e.ExitCode != 0
		if tails && failed && opt.OutputTail != nil && o.Source.Git && src != "on the source handed over" {
			// Only what ran on the source handed over is quoted: any other
			// run's output may show what is not handed over (a kept file, or
			// another version of a file that is). The record stays readable.
			fmt.Fprintf(&b, "  (its output is not quoted here: the run was not on the source handed over)\n")
		} else if tails && failed && opt.OutputTail != nil {
			if t := opt.OutputTail(e.Execution, 1500); t != "" {
				fmt.Fprintf(&b, "\n  ```\n  %s\n  ```\n", strings.ReplaceAll(strings.TrimSpace(t), "\n", "\n  "))
			}
		}
		out = append(out, item{e.ID, b.String()})
	}
	// Beyond the latest eight, runs are named rather than listed, budget or not.
	if n := len(out) - 8; n > 0 {
		for k := range out[:n] {
			out[k].text = ""
		}
	}
	if len(out) > 0 && !matched && o.Source.Git {
		out = append([]item{{text: "- No run below is on the source handed over; what these commands do there is not recorded.\n"}}, out...)
	}
	return out
}

func resources(o *view.Overview) []item {
	var out []item
	for _, r := range o.Resources {
		state := ""
		if r.State != "ok" && r.State != "stored" {
			state = " — " + strings.ToUpper(r.State)
		}
		if r.AttachedIn != "" {
			state += " — attached in another checkout; the same path here may be a different file"
		}
		label := ""
		if r.Label != "" {
			label = " — " + view.Clip(r.Label, 200)
		}
		out = append(out, item{r.ID, fmt.Sprintf("- %s: %s `%s`%s%s\n", r.ID, r.Kind, view.Clip(r.Ref, 300), label, state)})
	}
	return out
}

func otherAssignments(o *view.Overview, self string) []item {
	var out []item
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
		out = append(out, item{a.ID, fmt.Sprintf("- %s → %s (%s, under r%d): %s\n", a.ID, view.Clip(a.Participant, 60), a.Purpose, a.IntentRev, st)})
	}
	return out
}

// sameCommandHandedOver is the latest finished run of e's command — the
// same words, directory and inputs — on the source handed over, when every
// such run ended otherwise than e; nil when e did not finish, when there is
// none, or when one of them ended as e did (then the source handed over
// gave both outcomes, and nothing is set beside e).
func sameCommandHandedOver(o *view.Overview, e view.ExecView) *view.ExecView {
	if e.State != "finished" {
		return nil
	}
	var m *view.ExecView
	for i := range o.Executions {
		x := &o.Executions[i]
		if x.ID == e.ID || x.State != "finished" || !x.SourceTracked || !onGiven(x.Source, o.Source) || !slices.Equal(x.Argv, e.Argv) || x.Cwd != e.Cwd || !sameInputs(x.Inputs, e.Inputs) {
			continue
		}
		if x.Outcome == e.Outcome {
			return nil
		}
		if m == nil || store.IDNum(x.ID) > store.IDNum(m.ID) {
			m = x
		}
	}
	return m
}

func sameInputs(a, b []store.Input) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].SHA256 != b[i].SHA256 || a[i].Path != b[i].Path || a[i].FromRun != b[i].FromRun || a[i].Partial != b[i].Partial {
			return false
		}
	}
	return true
}

// hadKept: the run's source had uncommitted content that is not what is
// handed over: a path not handed over, another version of one that is, or
// paths it did not record.
func hadKept(run, given gitx.Snapshot) bool {
	if !run.Git || !run.Dirty {
		return false
	}
	if run.Files == nil {
		return true
	}
	for p, st := range run.Files {
		if g, ok := given.Files[p]; !ok || stripX(g) != stripX(content(st)) {
			return true
		}
	}
	return false
}

// RunsWithKept names the runs a package for this assignment lists that had
// uncommitted content not handed over: their recorded output is readable by
// the receiver like any run's, though the package does not quote it.
func RunsWithKept(o *view.Overview, given gitx.Snapshot) []string {
	var out []string
	for _, e := range o.Executions {
		if e.SourceTracked && hadKept(e.Source, given) {
			out = append(out, e.ID)
		}
	}
	return out
}

// onGiven: the run's source is the source handed over, by content. A
// snapshot marks the old path of a staged rename as its origin; handed
// over, and in the receiver's tree after git apply, it is simply deleted.
// The index is not part of what is handed over, so that mark is ignored.
func onGiven(run, given gitx.Snapshot) bool {
	if noModes(run) {
		return false // see modeUnknown
	}
	return run.SameSource(given) || sameFiles(run, given, content)
}

// modeUnknown: recorded before snapshots carried the executable bit, the
// run had the commit and the contents handed over; whether a file's mode was
// the one handed over is not known, so it is not called the same source.
func modeUnknown(run, given gitx.Snapshot) bool {
	if !noModes(run) {
		return false
	}
	if run.Files == nil { // too many paths to list: the fingerprint is all there is
		return run.Git && given.Git && run.Head == given.Head && run.DirtyHash == given.DirtyHash
	}
	return sameFiles(run, given, func(st string) string { return stripX(content(st)) })
}

// noModes: the run's uncommitted files include one whose executable bit was
// not recorded (a snapshot from before modes were).
func noModes(run gitx.Snapshot) bool {
	if !run.Git || !run.Dirty || run.Modes {
		return false
	}
	if run.Files == nil {
		return true
	}
	for _, st := range run.Files {
		if isContent(content(st)) {
			return true
		}
	}
	return false
}

// isContent: a regular file's state (its content hash), as opposed to a
// deletion, a symlink or a nested repository, which have no executable bit.
func isContent(st string) bool {
	h := stripX(st)
	if len(h) != 64 {
		return false
	}
	_, err := hex.DecodeString(h)
	return err == nil
}

// sameFiles: same commit and, path by path, the same state once norm is
// applied to both sides.
func sameFiles(run, given gitx.Snapshot, norm func(string) string) bool {
	if !run.Git || !given.Git || run.Head != given.Head || run.Files == nil || given.Files == nil || len(run.Files) != len(given.Files) {
		return false
	}
	for p, st := range run.Files {
		if g, ok := given.Files[p]; !ok || norm(g) != norm(st) {
			return false
		}
	}
	return true
}

func stripX(st string) string { return strings.TrimSuffix(st, ":x") }

// content is a recorded path state without a rename's origin mark.
func content(st string) string {
	if strings.HasPrefix(st, "origin-of:") && strings.HasSuffix(st, ":deleted") {
		return "deleted"
	}
	return st
}

// keptOnly: run had the same commit and the same content of every file
// handed over, and differs only in uncommitted paths that were not handed
// over. Their names are not said: they were not given.
func keptOnly(run, given gitx.Snapshot) bool {
	if !run.Git || !given.Git || run.Head != given.Head || run.Files == nil || !run.Dirty {
		return false
	}
	norm := content
	if noModes(run) { // compare what was recorded: content
		norm = func(st string) string { return stripX(content(st)) }
	}
	extra := false
	for p, st := range run.Files {
		if g, ok := given.Files[p]; ok {
			if norm(g) != norm(st) {
				return false
			}
		} else {
			extra = true
		}
	}
	for p := range given.Files {
		if _, ok := run.Files[p]; !ok {
			return false
		}
	}
	return extra
}

func statusWord(code string) string {
	switch {
	case code == "??":
		return "new file"
	case strings.Contains(code, "D"):
		return "deleted"
	case strings.Contains(code, "A"):
		return "added"
	default:
		return "changed"
	}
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
	// ExpectRev, when set, is the objective revision the requester was
	// looking at when writing the brief. The handoff is refused
	// (*store.RevisionConflict, no assignment) unless that revision is the
	// one the package states and is still current when it is published.
	ExpectRev int
	// Parcel is the uncommitted change to hand over, as the sender saw it
	// (gitx.MakeParcel). Without one, nothing uncommitted is handed over:
	// the assignment means the commit, and the package says the sender
	// kept other changes.
	Parcel *gitx.Parcel
	// Head, if set, is the commit the parcel was confirmed on: if the
	// source is on another one now, no assignment is made.
	Head string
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
	a, pkg, _, err := CreateWithManifest(s, r)
	return a, pkg, err
}

// CreateWithManifest is Create, also returning how the package was cut to size.
func CreateWithManifest(s *workspace.Session, r Request) (store.Assignment, string, Manifest, error) {
	var m Manifest
	if _, ok := Purposes[r.Purpose]; !ok {
		return store.Assignment{}, "", m, fmt.Errorf("unknown purpose %q", r.Purpose)
	}
	pause := r.Pause
	if pause == nil {
		pause = func(string) {}
	}
	snap := s.Snapshot()
	if r.Head != "" && snap.Head != r.Head {
		return store.Assignment{}, "", m, fmt.Errorf("the commit moved while this handoff was being made (%.10s, now %.10s); no assignment was made: preview again", r.Head, snap.Head)
	}
	a := store.Assignment{WorkID: r.WorkID, Participant: strings.Join(strings.Fields(r.To), " "), Purpose: r.Purpose, Brief: r.Brief, Source: snap, CreatedBy: r.Actor}
	if a.Participant == "" {
		return a, "", m, fmt.Errorf("an assignment needs a participant (--to)")
	}
	var patchErr error
	withheld := false
	if r.Parcel != nil && len(r.Parcel.Files) > 0 {
		var sha string
		if sha, _, patchErr = s.Artifacts.PutBytes(r.Parcel.Bytes); patchErr != nil {
			return a, "", m, fmt.Errorf("keeping the chosen changes failed; no assignment was made: %w", patchErr)
		}
		a.PatchSHA = sha
	}
	if snap.Git && snap.Dirty {
		// What the receiver gets is the commit plus the parcel; that is the
		// source this assignment means. The rest of the sender's tree is
		// neither sent nor described.
		p := gitx.Parcel{}
		if r.Parcel != nil {
			p = *r.Parcel
		}
		in := map[string]bool{}
		for _, f := range p.Files {
			in[f.Path] = true
		}
		withheld = snap.Files == nil
		for f := range snap.Files {
			if !in[f] {
				withheld = true
			}
		}
		a.Source = snap.Restrict(p)
	}
	opt := Options{Budget: r.Budget, PatchErr: patchErr, Parcel: r.Parcel, Withheld: withheld, Owner: s.Config.Owner, OutputTail: func(e store.Execution, n int) string {
		b, err := s.Artifacts.Read(e.OutputSHA)
		if errors.Is(err, artifact.ErrCorrupt) {
			return "[vhwb: the captured output is corrupt in the artifact store; not included]\n"
		}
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
		return a, "", m, err
	}
	a.ID = id
	for try := 1; ; try++ {
		f, err := view.Load(s.Store, r.WorkID)
		if err != nil {
			return a, "", m, err
		}
		pause("loaded")
		// Runs are told against the source handed over, not the sender's tree.
		o := view.Derive(s, f, a.Source, false) // false: private notes never enter a package
		if r.ExpectRev != 0 && o.Intent.Rev != r.ExpectRev {
			return a, "", m, &store.RevisionConflict{Base: r.ExpectRev, Current: o.Intent, What: "assignment"}
		}
		a.IntentRev, a.AsOf = o.Intent.Rev, f.AsOf
		a.CreatedAt = s.Store.Now().UTC().Format(store.TimeFormat)
		var pkg string
		pkg, m = Render(o, a, opt)
		sha, _, err := s.Artifacts.PutBytes([]byte(pkg))
		if err != nil {
			return a, "", m, fmt.Errorf("storing the package failed; no assignment was made: %w", err)
		}
		a.PackageSHA = sha
		pause("stored")
		pub, err := s.Store.PublishAssignment(a)
		var conflict *store.RevisionConflict
		if errors.As(err, &conflict) && r.ExpectRev != 0 {
			// The brief was written against the objective the package states;
			// rebuilding under the new one would pair them wrongly.
			return a, "", m, &store.RevisionConflict{Base: r.ExpectRev, Current: conflict.Current, What: "assignment"}
		}
		if errors.As(err, &conflict) && try < attempts {
			continue
		}
		if conflict != nil {
			return a, "", m, fmt.Errorf("the objective changed %d times while this handoff was being prepared (now r%d); no assignment was made — try again", attempts, conflict.Current.Rev)
		}
		return pub, pkg, m, err
	}
}
