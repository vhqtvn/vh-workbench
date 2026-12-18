package view

import (
	"fmt"
	"strings"
)

func when(ts string) string {
	if len(ts) >= 16 {
		return ts[:10] + " " + ts[11:16] + "Z"
	}
	return ts
}

func indent(s, p string) string {
	return p + strings.ReplaceAll(strings.TrimRight(s, "\n"), "\n", "\n"+p)
}

// Text renders the owner's view of a work item for a terminal.
func Text(o *Overview) string {
	var b strings.Builder
	mark := func(id string) string {
		if o.IsNew(id) {
			return "*"
		}
		return " "
	}
	sec := func(title string) { fmt.Fprintf(&b, "\n%s\n", title) }
	cur := o.Intent.Rev

	fmt.Fprintf(&b, "%s  %s  [%s]   project %s (%s)\n", o.Work.ID, o.Work.Title, o.Work.Status, o.ProjectName, o.ProjectID)
	fmt.Fprintf(&b, "source now: %s\n", o.Source.Short())
	if o.Work.SeenAt != "" {
		fmt.Fprintf(&b, "* = new since you last marked this seen (%s): %d item(s)\n", when(o.Work.SeenAt), len(o.New))
	}

	if w := o.Withheld; w != nil {
		fmt.Fprintf(&b, "\nWITHHELD for your independent %s: %d earlier report(s), %d hypothesis(es), %d proposal(s) — as in your package, so that your view is your own. The owner's view shows them.\n", w.For, w.Reports, w.Hypotheses, w.Proposals)
	}

	sec(fmt.Sprintf("OBJECTIVE  (r%d, %s, %s)", cur, o.Intent.Author, when(o.Intent.CreatedAt)))
	b.WriteString(indent(o.Intent.Text, "  ") + "\n")
	for i := len(o.History) - 1; i >= 1; i-- {
		h := o.History[i]
		reason := h.Reason
		if reason == "" {
			reason = "(no reason given)"
		}
		fmt.Fprintf(&b, " %sr%d replaced r%d (%s, %s): %s\n", mark(fmt.Sprintf("r%d", h.Rev)), h.Rev, h.Rev-1, h.Author, when(h.CreatedAt), reason)
		fmt.Fprintf(&b, "     r%d was: %s\n", h.Rev-1, clip(o.History[i-1].Text, 140))
	}

	if len(o.Corrections) > 0 {
		sec("CORRECTIONS  (given verbatim to every participant)")
		for _, e := range o.Corrections {
			fmt.Fprintf(&b, " %s%s  %s\n", mark(e.ID), e.ID, strings.TrimLeft(indent(e.Body, "      "), " "))
			if e.Ends != "" {
				fmt.Fprintf(&b, "      (replaces %s)\n", e.Ends)
			}
			if e.IntentRev < o.Intent.Rev {
				fmt.Fprintf(&b, "      given under r%d and still in force under r%d: vhwb correct --replaces %s \"...\" replaces it, vhwb correct --withdraw %s \"why\" ends it\n", e.IntentRev, o.Intent.Rev, e.ID, e.ID)
			}
		}
	}
	if len(o.Ended) > 0 {
		sec("NO LONGER IN FORCE  (kept as history; not given as instructions)")
		for _, x := range o.Ended {
			how := "replaced by " + x.By
			if x.How == "withdrawn" {
				how = fmt.Sprintf("withdrawn (%s): %s", x.By, clip(x.Reason, 120))
			}
			fmt.Fprintf(&b, " %s%s  %s — %s\n", mark(x.By), x.ID, clip(x.Body, 100), how)
		}
	}

	if len(o.Attention) > 0 {
		sec("MAY NEED YOU")
		for _, a := range o.Attention {
			fmt.Fprintf(&b, "  - %s\n", a)
		}
	}

	// est holds what is established about the source as it is now; earlier
	// holds finished runs made against source that has since changed, one line
	// each, so they stay visible without crowding out the current evidence.
	var est, earlier, claimed, open []string
	currentRuns := 0
	for _, e := range o.Executions {
		if e.State == "finished" && !e.SourceCurrent && e.SourceTracked {
			line := fmt.Sprintf(" %s%s  %-7s `%s`", mark(e.ID), e.ID, e.Outcome, ClipLine(QuoteArgv(e.Argv), 50))
			if e.Criterion != "" {
				line += "  meant to check: " + ClipLine(e.Criterion, 60)
			}
			line += fmt.Sprintf("  (%s, was %s)\n        changed since: %s", e.Attribution, e.Source.Short(), Paths(e.ChangedSince, e.ChangedKnown, 4))
			if l := ChangedInputsLine(e.ChangedInputs); l != "" {
				line += "\n        " + l
			}
			if e.Earlier {
				line += fmt.Sprintf("\n        made under an EARLIER objective (now r%d)", cur)
			}
			earlier = append(earlier, line+runNotes(e))
			continue
		}
		src := "source unchanged since"
		if !e.SourceTracked {
			src = "source not tracked (no git): whether it changed since cannot be told"
		} else if !e.SourceCurrent {
			src = "SOURCE HAS CHANGED since (was " + e.Source.Short() + ")"
		}
		line := fmt.Sprintf(" %s%s  %-7s `%s`", mark(e.ID), e.ID, e.Outcome, ClipLine(QuoteArgv(e.Argv), 70))
		if e.Criterion != "" {
			line += fmt.Sprintf("\n        meant to check: %s", ClipLine(e.Criterion, 200))
		}
		line += fmt.Sprintf("\n        %s, by %s, %s; %s", e.Attribution, e.Actor, when(e.RequestedAt), src)
		if e.Earlier {
			line += fmt.Sprintf("\n        made under an EARLIER objective (now r%d): whether it still applies is a judgment — vhwb add observation --re %s", cur, e.ID)
		}
		line += runNotes(e)
		if e.State == "finished" {
			est = append(est, line)
			currentRuns++
		} else {
			open = append(open, line)
		}
	}
	for _, e := range o.Decisions {
		re := ""
		if e.ReID != "" {
			re = " (re " + e.ReID + ")"
		}
		est = append(est, fmt.Sprintf(" %s%s  decision by %s%s, r%d: %s", mark(e.ID), e.ID, e.Author, re, e.IntentRev, clip(e.Body, 200)))
	}
	for _, e := range o.Outcomes {
		est = append(est, fmt.Sprintf(" %s%s  outcome recorded by %s, r%d: %s", mark(e.ID), e.ID, e.Author, e.IntentRev, clip(e.Body, 200)))
	}
	for _, r := range o.Results {
		tag := fmt.Sprintf("answers r%d", r.IntentRev)
		if r.Earlier {
			tag = fmt.Sprintf("answers EARLIER objective r%d", r.IntentRev)
		}
		if r.Late {
			tag += ", arrived after the objective changed"
		}
		if r.Differs {
			tag += ", differs from another report on " + r.AssignmentID
		}
		if r.SourceRelation != "same" && r.SourceRelation != "descendant" {
			tag += ", source " + r.SourceRelation
		}
		line := fmt.Sprintf(" %s%s  [%s] %s on %s (%s)\n        %s", mark(r.ID), r.ID, r.Status, r.Author, r.AssignmentID, tag, clip(r.Body, 200))
		if r.Reconciled != nil {
			line += fmt.Sprintf("\n        reconciled against r%d by %s: %s %s", r.Reconciled.IntentRev, r.Reconciled.Author, r.Reconciled.Verdict, r.Reconciled.Note)
		}
		claimed = append(claimed, line)
	}
	for _, e := range o.Observed {
		claimed = append(claimed, fmt.Sprintf(" %s%s  observation by %s, %s: %s", mark(e.ID), e.ID, e.Author, o.Attribution(e.IntentRev, e.AssignmentID), clip(e.Body, 200)))
	}
	for _, e := range o.Hypotheses {
		open = append(open, fmt.Sprintf(" %s%s  hypothesis by %s, %s: %s", mark(e.ID), e.ID, e.Author, o.Attribution(e.IntentRev, e.AssignmentID), clip(e.Body, 200)))
	}
	for _, e := range o.Proposals {
		line := fmt.Sprintf(" %s%s  proposal by %s, %s: %s", mark(e.ID), e.ID, e.Author, o.Attribution(e.IntentRev, e.AssignmentID), clip(e.Body, 200))
		if d := o.DecisionOn(e.ID); d != "" {
			est = append(est, line+" — decided in "+d)
			continue
		}
		open = append(open, line)
	}
	for _, a := range o.Assignments {
		if a.Awaiting {
			open = append(open, fmt.Sprintf(" %s%s  %s has not reported (%s, asked %s under r%d)", mark(a.ID), a.ID, a.Participant, a.Purpose, when(a.CreatedAt), a.IntentRev))
		}
	}
	list := func(title string, lines []string) {
		if len(lines) == 0 {
			return
		}
		sec(title)
		b.WriteString(strings.Join(lines, "\n") + "\n")
	}
	if len(earlier) > 0 {
		if currentRuns == 0 {
			est = append([]string{"  (no finished run against the source as it is now)"}, est...)
		}
		est = append(est, fmt.Sprintf("  -- on EARLIER SOURCE: %d run(s). Each held for the source it ran on; judge from the changed files whether it still holds --", len(earlier)))
		est = append(est, earlier...)
	}
	list("ESTABLISHED  (run by the workbench, or decided/recorded by the owner)", est)
	list("CLAIMED  (participants' reports; attributed, not independently verified)", claimed)
	list("OPEN / UNCERTAIN", open)

	if len(o.Candidates) > 0 {
		sec("CANDIDATES")
		for _, e := range o.Candidates {
			fmt.Fprintf(&b, " %s%s  by %s, r%d: %s\n", mark(e.ID), e.ID, e.Author, e.IntentRev, clip(e.Body, 200))
		}
	}
	if len(o.Assignments) > 0 {
		sec("ASSIGNMENTS")
		for _, a := range o.Assignments {
			st := "awaiting report"
			if len(a.Results) > 0 {
				st = "reported " + strings.Join(a.Results, ",")
			} else if a.Status != "open" {
				st = a.Status
			}
			old := ""
			if a.Stale {
				old = " (earlier objective)"
			}
			fmt.Fprintf(&b, " %s%s  -> %s  %s  r%d%s  source %s  %s\n", mark(a.ID), a.ID, clip(a.Participant, 60), a.Purpose, a.IntentRev, old, a.Source.Short(), st)
		}
	}
	if len(o.Resources) > 0 {
		sec("MATERIAL  (vhwb show <id> prints the content)")
		for _, r := range o.Resources {
			state := r.State
			if state != "ok" && state != "stored" {
				state = strings.ToUpper(state)
			}
			fmt.Fprintf(&b, " %s%s  %-8s %-10s %s  %s\n", mark(r.ID), r.ID, r.Kind, state, clip(r.Ref, 200), clip(r.Label, 200))
			if r.AttachedIn != "" {
				same := "here the file at that path holds the same bytes"
				if r.State != "ok" {
					same = "the file at that path here may be a different file"
				}
				fmt.Fprintf(&b, "        attached in another checkout (%s); %s\n", clip(r.AttachedIn, 200), same)
			}
		}
	}
	if len(o.Tries) > 0 {
		sec("MY TRIES  (private runs: never put into a handoff; `vhwb share X` hands one over)")
		for _, e := range o.Tries {
			fmt.Fprintf(&b, " %s%s  %-7s `%s`  %s, %s\n", mark(e.ID), e.ID, e.Outcome, ClipLine(QuoteArgv(e.Argv), 70), e.Attribution, when(e.RequestedAt))
			if e.Criterion != "" {
				fmt.Fprintf(&b, "        meant to check: %s\n", ClipLine(e.Criterion, 200))
			}
			if n := runNotes(e); n != "" {
				b.WriteString(strings.TrimPrefix(n, "\n") + "\n")
			}
		}
	}
	if len(o.Notes) > 0 {
		sec("MY NOTES  (private: never put into a handoff)")
		for _, e := range o.Notes {
			fmt.Fprintf(&b, " %s%s  %s r%d: %s\n", mark(e.ID), e.ID, when(e.CreatedAt), e.IntentRev, strings.TrimLeft(indent(e.Body, "      "), " "))
		}
	}
	sec("NEXT")
	fmt.Fprintf(&b, "  vhwb show <id>                               open any item above in full\n")
	fmt.Fprintf(&b, "  vhwb handoff %s --to <who> --purpose continue   prepare a context package\n", o.Work.ID)
	fmt.Fprintf(&b, "  vhwb revise %s --base %d --reason \"...\" \"...\"     change the objective\n", o.Work.ID, cur)
	return b.String()
}

// runNotes: how a run was shared and judged since, one line each.
func runNotes(e ExecView) string {
	var b strings.Builder
	if e.SharedBy != "" {
		fmt.Fprintf(&b, "\n        shared by the owner (%s); it was a private try", e.SharedBy)
	}
	for _, x := range e.About {
		fmt.Fprintf(&b, "\n        %s %s by %s: %s", x.ID, x.Kind, x.Author, clip(x.Body, 160))
	}
	return b.String()
}
