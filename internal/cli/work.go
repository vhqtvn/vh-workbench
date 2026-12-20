package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/vhqtvn/vh-workbench/internal/store"
	"github.com/vhqtvn/vh-workbench/internal/view"
)

func cmdWork(c *ctx, args []string) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	sub, args := args[0], args[1:]
	switch sub {
	case "create", "new":
		return workCreate(c, args)
	case "list", "ls":
		return workList(c, args)
	case "show":
		return workShow(c, args)
	case "focus", "seen", "park", "close", "reopen":
		return workSet(c, sub, args)
	}
	return usageErr("unknown: vhwb work %s (create, list, show, focus, seen, park, close, reopen)", sub)
}

func workCreate(c *ctx, args []string) error {
	fs := c.flags("work create")
	title := fs.String("title", "", "short title (default: first line of the request)")
	file := fs.String("file", "", "read the request from a file (- for stdin)")
	noFocus := fs.Bool("no-focus", false, "do not make this the workspace's focus")
	pos, _, err := c.parse(args)
	if err != nil {
		return err
	}
	s, err := c.session()
	if err != nil {
		return err
	}
	text, err := c.text(pos, *file)
	if err != nil {
		return err
	}
	w, in, err := s.Store.CreateWork(*title, text, c.actor(s, ""))
	if err != nil {
		return err
	}
	if !*noFocus {
		if err := s.Registry.SetFocus(s.Workspace.Path, w.ID); err != nil {
			return err
		}
	}
	snap := s.Snapshot()
	return c.emit(map[string]any{"work": w, "objective": in, "source": snap, "focus": !*noFocus}, func(out io.Writer) {
		fmt.Fprintf(out, "%s  %s\n  objective r1 recorded; source now %s\n", w.ID, w.Title, snap.Short())
		fmt.Fprintf(out, "next: vhwb handoff --to <agent>     or just start working; vhwb note / vhwb run as you go\n")
	})
}

func workList(c *ctx, args []string) error {
	fs := c.flags("work list")
	all := fs.Bool("all", false, "include closed work")
	if _, _, err := c.parse(args); err != nil {
		return err
	}
	s, err := c.session()
	if err != nil {
		return err
	}
	lines, err := workLines(s, *all, c.actor(s, ""))
	if err != nil {
		return err
	}
	return c.emit(lines, func(w io.Writer) {
		if len(lines) == 0 {
			fmt.Fprintln(w, "no work yet")
		}
		for _, l := range lines {
			f := " "
			if l.Focus {
				f = ">"
			}
			fmt.Fprintf(w, "%s %-4s [%-6s] r%d  %s\n", f, l.ID, l.Status, l.Rev, l.Title)
		}
	})
}

func workShow(c *ctx, args []string) error {
	fs := c.flags("work show")
	seen := fs.Bool("mark-seen", false, "after showing, mark everything as seen")
	pos, _, err := c.parse(args)
	if err != nil {
		return err
	}
	s, err := c.session()
	if err != nil {
		return err
	}
	id, _, err := c.workArg(s, pos)
	if err != nil {
		return err
	}
	// Private notes are shown to the owner only.
	actor := c.actor(s, "")
	o, err := view.Build(s, id, actor == s.Config.Owner)
	if err != nil {
		return err
	}
	if actor != s.Config.Owner {
		o.ScopeSources(actor)
	}
	if a, ok := independentOn(s, actor, id); ok {
		o.WithholdInterpretations(a.ID)
	}
	cont := view.CheckContinuity(s, o.Source)
	o.Continuity = &cont
	if w := cont.Warning(s.Workspace.Path, s.Project.ID); w != "" {
		o.Attention = append([]string{"source: " + w}, o.Attention...)
	}
	if err := c.emit(o, func(w io.Writer) { fmt.Fprint(w, view.Text(o)) }); err != nil {
		return err
	}
	if *seen {
		return s.Store.MarkSeen(id)
	}
	return nil
}

func workSet(c *ctx, sub string, args []string) error {
	fs := c.flags("work " + sub)
	note := fs.String("m", "", "note (for close/park: what was the outcome, or why)")
	pos, _, err := c.parse(args)
	if err != nil {
		return err
	}
	s, err := c.session()
	if err != nil {
		return err
	}
	id, _, err := c.workArg(s, pos)
	if err != nil {
		return err
	}
	switch sub {
	case "focus":
		err = s.Registry.SetFocus(s.Workspace.Path, id)
	case "seen":
		err = s.Store.MarkSeen(id)
	default:
		if err := c.ownerOnly(s, "Changing a work item's status", "Report your result instead (`vhwb report`)."); err != nil {
			return err
		}
		status := map[string]string{"park": "parked", "close": "closed", "reopen": "active"}[sub]
		err = s.Store.SetWorkStatus(id, status, *note)
	}
	if err != nil {
		return err
	}
	return c.emit(map[string]any{"work": id, "action": sub}, func(w io.Writer) { fmt.Fprintf(w, "%s: %s\n", id, sub) })
}

// addEntry is shared by note, correct and add.
func addEntry(c *ctx, name, kind string, args []string) error {
	fs := c.flags(name)
	forA := fs.String("for", "", "the assignment this was produced under")
	re := fs.String("re", "", "the item this responds to (e.g. a decision on proposal N7)")
	file := fs.String("file", "", "read the text from a file (- for stdin)")
	var seen *int
	if kind != "note" {
		seen = fs.Int("seen", 0, "the objective revision you wrote this against: if another is current, nothing is recorded")
	}
	var withdraw, replaces *string
	if kind == "correction" {
		replaces = fs.String("replaces", "", "the correction this one replaces (it is kept, marked as replaced)")
		withdraw = fs.String("withdraw", "", "withdraw this correction; the text is the reason")
	}
	pos, _, err := c.parse(args)
	if err != nil {
		return err
	}
	ends := ""
	if replaces != nil {
		switch {
		case *withdraw != "" && *replaces != "":
			return usageErr("--withdraw and --replaces: withdraw one correction, or replace it, not both")
		case *withdraw != "":
			kind, ends = "retraction", *withdraw
		default:
			ends = *replaces
		}
	}
	if kind == "" {
		if len(pos) == 0 {
			return usageErr("which kind? one of %s", strings.Join(store.EntryKinds, ", "))
		}
		kind, pos = pos[0], pos[1:]
	}
	if kind == "share" {
		return usageErr("to hand over a private try use `vhwb share X`")
	}
	s, err := c.session()
	if err != nil {
		return err
	}
	e := store.Entry{Kind: kind, AssignmentID: store.NormID(*forA), ReID: store.NormID(*re), Ends: store.NormID(ends)}
	fallback := ""
	if e.AssignmentID != "" {
		a, err := s.Store.Assignment(e.AssignmentID)
		if err != nil {
			return err
		}
		e.WorkID, fallback = a.WorkID, a.Participant
	} else if e.WorkID, pos, err = c.recordWork(s, pos, "recorded"); err != nil {
		return err
	}
	e.Author = c.actor(s, fallback)
	if isID(e.ReID, "X") && kind != "note" {
		if x, err := s.Store.Execution(e.ReID); err == nil && x.Private && sharedRun(s, x) == "" {
			return fmt.Errorf("%s is your private try; a %s about it would show it to participants. Keep your reading as `vhwb note --re %s`, or share it first (vhwb share %s)", x.ID, kind, x.ID, x.ID)
		}
	}
	switch kind {
	case "note", "correction", "decision", "outcome", "retraction":
		if e.Author != s.Config.Owner {
			return fmt.Errorf("a %s carries the owner's authority and you are acting as %q. Record what you think as `vhwb add proposal` or `vhwb add observation`", kind, e.Author)
		}
	}
	if e.Body, err = c.text(pos, *file); err != nil {
		return err
	}
	if seen != nil {
		e.ExpectRev = *seen
	}
	if e, err = s.Store.AddEntry(e); err != nil {
		return err
	}
	return c.emit(e, func(w io.Writer) {
		switch kind {
		case "note":
			fmt.Fprintf(w, "%s  private note kept on %s. The objective is unchanged (r%d) and no participant will be shown this.\n", e.ID, e.WorkID, e.IntentRev)
		case "retraction":
			fmt.Fprintf(w, "%s  %s withdrawn. It stays in the history; handoffs from now on list it as no longer in force, and `vhwb check` tells participants already working.\n", e.ID, e.Ends)
		case "correction":
			if e.Ends != "" {
				fmt.Fprintf(w, "%s  replaces %s (kept, marked as replaced). ", e.ID, e.Ends)
			}
			fmt.Fprintf(w, "%s  correction recorded on %s. Every handoff from now on carries it verbatim; `vhwb check` shows it to participants already working.\n", e.ID, e.WorkID)
		default:
			fmt.Fprintf(w, "%s  %s recorded on %s by %s (under objective r%d)\n", e.ID, kind, e.WorkID, e.Author, e.IntentRev)
		}
	})
}

func cmdNote(c *ctx, args []string) error    { return addEntry(c, "note", "note", args) }
func cmdCorrect(c *ctx, args []string) error { return addEntry(c, "correct", "correction", args) }
func cmdAdd(c *ctx, args []string) error     { return addEntry(c, "add", "", args) }

func cmdRevise(c *ctx, args []string) error {
	fs := c.flags("revise")
	reason := fs.String("reason", "", "why the objective is changing (shown to every later participant)")
	base := fs.Int("base", 0, "the revision you read before deciding (refuses if it is no longer current)")
	file := fs.String("file", "", "read the new objective from a file (- for stdin)")
	pos, _, err := c.parse(args)
	if err != nil {
		return err
	}
	s, err := c.session()
	if err != nil {
		return err
	}
	id, pos, err := c.recordWork(s, pos, "revised")
	if err != nil {
		return err
	}
	if err := c.ownerOnly(s, "Changing the objective", "Record the change you think is needed with `vhwb add proposal \"...\"`."); err != nil {
		return err
	}
	text, err := c.text(pos, *file)
	if err != nil {
		return err
	}
	if *base == 0 {
		cur, err := s.Store.CurrentIntent(id)
		if err != nil {
			return err
		}
		*base = cur.Rev
	}
	in, err := s.Store.Revise(id, *base, text, *reason, c.actor(s, ""))
	if err != nil {
		return err
	}
	o, err := view.Build(s, id, false)
	if err != nil {
		return err
	}
	return c.emit(map[string]any{"objective": in, "attention": o.Attention}, func(w io.Writer) {
		fmt.Fprintf(w, "%s objective is now r%d (r%d is kept as history).\n", id, in.Rev, in.Rev-1)
		for _, a := range o.Assignments {
			if a.Stale && a.Awaiting {
				fmt.Fprintf(w, "  %s (%s) is still out under r%d; their `vhwb check %s` now reports the change, and whatever they deliver stays attributed to r%d.\n", a.ID, a.Participant, a.IntentRev, a.ID, a.IntentRev)
			}
		}
		for _, r := range o.Results {
			if r.Earlier && r.Reconciled == nil {
				fmt.Fprintf(w, "  %s answered r%d: kept, not counted toward r%d until you `vhwb reconcile %s ...`.\n", r.ID, r.IntentRev, in.Rev, r.ID)
			}
		}
	})
}
