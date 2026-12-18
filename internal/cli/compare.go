package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/vhqtvn/vh-workbench/internal/artifact"
	"github.com/vhqtvn/vh-workbench/internal/gitx"
	"github.com/vhqtvn/vh-workbench/internal/store"
	"github.com/vhqtvn/vh-workbench/internal/view"
	"github.com/vhqtvn/vh-workbench/internal/workspace"
)

// storedInput is how a run that read another run's stored output names that
// input: `run --stdin-from X9` records it as "X9 (stored output)".
func storedInput(id string) string { return id + " (stored output)" }

func cmdCompare(c *ctx, args []string) error {
	fs := c.flags("compare")
	budget := fs.Int("budget", 4000, "bytes of differing output lines to show; 0 for all")
	pos, _, err := c.parse(args)
	if err != nil {
		return err
	}
	if len(pos) != 2 || !isID(pos[0], "X") || !isID(pos[1], "X") {
		return usageErr("usage: vhwb compare X<a> X<b>   (two recorded runs; `vhwb work show` lists them)")
	}
	s, err := c.session()
	if err != nil {
		return err
	}
	var sides [2]view.RunSide
	for k, id := range pos {
		if sides[k], err = runSide(c, s, store.NormID(id)); err != nil {
			return err
		}
	}
	a, b := sides[0].Exec, sides[1].Exec
	var changed []string
	known := false
	if a.Source.Git && b.Source.Git && !a.Source.SameSource(b.Source) {
		changed, known = gitx.Changed(s.Workspace.Path, a.Source, b.Source)
	}
	cmp := view.CompareRuns(sides[0], sides[1], changed, known, *budget)
	return c.emit(cmp, func(w io.Writer) {
		fmt.Fprintf(w, "%s vs %s\n", cmp.A, cmp.B)
		for _, as := range cmp.Aspects {
			mark := map[string]string{"same": "same     ", "different": "DIFFERENT", "unknown": "unknown  "}[as.Status]
			fmt.Fprintf(w, "\n%s %s\n", mark, as.Name)
			if as.Status == "same" {
				fmt.Fprintf(w, "    both: %s\n", view.Clip(as.A, 300))
			} else {
				fmt.Fprintf(w, "    %s: %s\n    %s: %s\n", cmp.A, view.Clip(as.A, 300), cmp.B, view.Clip(as.B, 300))
			}
			if as.Note != "" {
				fmt.Fprintf(w, "    (%s)\n", as.Note)
			}
		}
		if len(cmp.OutputDiff) > 0 {
			fmt.Fprintf(w, "\noutput lines that differ (- only in %s, + only in %s; with line numbers):\n", cmp.A, cmp.B)
			for _, l := range cmp.OutputDiff {
				fmt.Fprintf(w, "    %s\n", l)
			}
			if cmp.DiffOmitted > 0 {
				fmt.Fprintf(w, "    … %d more differing line(s) not shown (--budget 0 for all, or vhwb show %s --raw)\n", cmp.DiffOmitted, cmp.A)
			}
		}
		for _, id := range []string{cmp.A, cmp.B} {
			if items := cmp.Judgments[id]; len(items) > 0 {
				fmt.Fprintf(w, "\nrecorded about %s:\n", id)
				for _, it := range items {
					fmt.Fprintf(w, "    %s  %s\n", it.ID, it.Text)
				}
			}
		}
		fmt.Fprintf(w, "\nsame: %s;  different: %s;  unknown: %s\n", orDashList(cmp.Same), orDashList(cmp.Different), orDashList(cmp.Unknown))
		fmt.Fprintf(w, "not recorded for either run: %s.\n", strings.Join(cmp.NotRecorded, ", "))
		for _, l := range cmp.Limits {
			fmt.Fprintf(w, "%s\n", l)
		}
		fmt.Fprintf(w, "To judge stored output under another criterion without re-running: vhwb run --stdin-from %s --checks \"...\" -- <command reading stdin>\n", cmp.A)
	})
}

func orDashList(l []string) string {
	if len(l) == 0 {
		return "—"
	}
	return strings.Join(l, ", ")
}

// runSide reads one run as the caller may see it, with its output verified.
func runSide(c *ctx, s *workspace.Session, id string) (view.RunSide, error) {
	e, err := s.Store.Execution(id)
	if err != nil {
		return view.RunSide{}, err
	}
	if err := c.mayRead(s, e); err != nil {
		return view.RunSide{}, err
	}
	side := view.RunSide{Exec: e, Attribution: view.Attribution(e.IntentRev, e.AssignmentID, assignmentRev(s, e.AssignmentID)), OutputState: "none"}
	if e.State == "finished" && e.OutputSHA != "" {
		b, err := s.Artifacts.Read(e.OutputSHA)
		switch {
		case err == nil:
			side.Output, side.OutputState = b, "verified"
		case errors.Is(err, artifact.ErrCorrupt):
			side.OutputState = "corrupt"
		default:
			side.OutputState = "missing"
		}
		side.Truncated = e.OutputSize > maxCapture
	}
	es, _ := s.Store.Entries(e.WorkID)
	owner := c.actor(s, "") == s.Config.Owner
	mine, ind := independentOn(s, c.actor(s, ""), e.WorkID)
	for _, x := range es {
		if ind && (x.Kind == "hypothesis" || x.Kind == "proposal") && x.AssignmentID != mine.ID {
			continue // withheld from an independent participant, as in work show
		}
		if x.ReID == e.ID && (!x.Private || owner) {
			side.Judgments = append(side.Judgments, x)
		}
	}
	xs, _ := s.Store.Executions(e.WorkID)
	for _, x := range xs {
		for _, in := range x.Inputs {
			if in.Path == storedInput(e.ID) && c.mayRead(s, x) == nil {
				side.Rejudged = append(side.Rejudged, x)
			}
		}
	}
	return side, nil
}

// mayRead is the read rule for a run, applied by show, compare and
// run --stdin-from alike: an owner's private try that was not shared is,
// to anyone else, an id that does not exist (as for a private note).
func (c *ctx) mayRead(s *workspace.Session, e store.Execution) error {
	if !e.Private || c.actor(s, "") == s.Config.Owner || sharedRun(s, e) != "" {
		return nil
	}
	return fmt.Errorf("execution %s: %w", e.ID, store.ErrNotFound)
}

// sharedRun returns the share entry that handed a private try over, or "".
func sharedRun(s *workspace.Session, e store.Execution) string {
	es, _ := s.Store.Entries(e.WorkID)
	for _, x := range es {
		if x.Kind == "share" && x.ReID == e.ID {
			return x.ID
		}
	}
	return ""
}

func cmdShare(c *ctx, args []string) error {
	fs := c.flags("share")
	msg := fs.String("m", "", "why you are handing it over (shown with it)")
	pos, _, err := c.parse(args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || !isID(pos[0], "X") {
		return usageErr("usage: vhwb share X -m \"why\"   (a private try of yours, from `vhwb work show`)")
	}
	s, err := c.session()
	if err != nil {
		return err
	}
	if err := c.ownerOnly(s, "Sharing a private try", ""); err != nil {
		return err
	}
	e, err := s.Store.Execution(store.NormID(pos[0]))
	if err != nil {
		return err
	}
	if !e.Private {
		return fmt.Errorf("%s is not a private try: participants can already see it", e.ID)
	}
	if id := sharedRun(s, e); id != "" {
		return fmt.Errorf("%s was already shared (%s)", e.ID, id)
	}
	body := strings.Join(strings.Fields(*msg), " ")
	if body == "" {
		body = "shared " + e.ID
	}
	x, err := s.Store.AddEntry(store.Entry{WorkID: e.WorkID, Kind: "share", ReID: e.ID, Author: c.actor(s, ""), Body: body})
	if err != nil {
		return err
	}
	return c.emit(x, func(w io.Writer) {
		fmt.Fprintf(w, "%s  %s shared on %s: from now on it is evidence like any other run, in work show, find and every later package. Packages already handed over are not changed; participants already working do not see it until they look.\n", x.ID, e.ID, e.WorkID)
	})
}
