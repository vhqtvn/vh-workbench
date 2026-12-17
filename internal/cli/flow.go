package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/vhqtvn/vh-workbench/internal/gitx"
	"github.com/vhqtvn/vh-workbench/internal/handoff"
	"github.com/vhqtvn/vh-workbench/internal/store"
	"github.com/vhqtvn/vh-workbench/internal/view"
	"github.com/vhqtvn/vh-workbench/internal/workspace"
)

func outputTail(s *workspace.Session) func(store.Execution, int) string {
	return func(e store.Execution, n int) string {
		b, err := s.Artifacts.Read(e.OutputSHA)
		if err != nil {
			return ""
		}
		if len(b) > n {
			b = b[len(b)-n:]
		}
		return string(b)
	}
}

func cmdHandoff(c *ctx, args []string) error {
	fs := c.flags("handoff")
	to := fs.String("to", "", "who receives it, e.g. claude-code, opencode, local:qwen, alice")
	purpose := fs.String("purpose", "continue", "implement | debug | investigate | review | continue")
	brief := fs.String("brief", "", "the bounded part you want from this participant")
	budget := fs.Int("budget", 0, "size bound in bytes for optional sections (default from config; use a small value for local models)")
	outFile := fs.String("out", "", "also write the package to this file")
	pos, _, err := c.parse(args)
	if err != nil {
		return err
	}
	if _, ok := handoff.Purposes[*purpose]; !ok {
		ps := []string{}
		for p := range handoff.Purposes {
			ps = append(ps, p)
		}
		sort.Strings(ps)
		return usageErr("unknown purpose %q (one of %s)", *purpose, strings.Join(ps, ", "))
	}
	s, err := c.session()
	if err != nil {
		return err
	}
	id, _, err := c.workArg(s, pos)
	if err != nil {
		return err
	}
	if *to == "" {
		return usageErr("who is this for? pass --to NAME")
	}
	snap := s.Snapshot()
	a := store.Assignment{WorkID: id, Participant: *to, Purpose: *purpose, Brief: *brief, Source: snap, CreatedBy: c.actor(s, "")}
	if snap.Git && snap.Dirty {
		// A commit id says nothing about uncommitted work; keep the diff.
		if patch, err := gitx.Patch(snap.Root); err == nil {
			if sha, _, err := s.Artifacts.PutBytes(patch); err == nil {
				a.PatchSHA = sha
			}
		}
	}
	if a, err = s.Store.CreateAssignment(a); err != nil {
		return err
	}
	o, err := view.Build(s, id, false) // false: private notes never enter a package
	if err != nil {
		return err
	}
	if *budget == 0 {
		*budget = s.Config.HandoffBudget
	}
	opt := handoff.Options{Budget: *budget, OutputTail: outputTail(s)}
	if pf := s.ProjectFile(); pf != nil {
		opt.References = pf.References
	}
	pkg := handoff.Build(o, a, opt)
	sha, _, err := s.Artifacts.PutBytes([]byte(pkg))
	if err != nil {
		return err
	}
	if err := s.Store.SetAssignmentPackage(a.ID, sha); err != nil {
		return err
	}
	a.PackageSHA = sha
	if *outFile != "" {
		p := *outFile
		if !filepath.IsAbs(p) {
			p = filepath.Join(c.cwd(), p)
		}
		if err := os.WriteFile(p, []byte(pkg), 0o600); err != nil {
			return err
		}
	}
	return c.emit(map[string]any{"assignment": a, "package": pkg}, func(w io.Writer) {
		fmt.Fprint(w, pkg)
		fmt.Fprintf(c.errw, "\n-- %s created for %s (%d bytes, objective r%d, source %s). Reprint: vhwb show %s --raw\n", a.ID, a.Participant, len(pkg), a.IntentRev, snap.Short(), a.ID)
	})
}

type checkReport struct {
	Assignment       store.Assignment `json:"assignment"`
	Current          store.Intent     `json:"current_objective"`
	ObjectiveChanged bool             `json:"objective_changed"`
	Revisions        []store.Intent   `json:"revisions_since,omitempty"`
	NewCorrections   []store.Entry    `json:"corrections_since,omitempty"`
	SourceNow        gitx.Snapshot    `json:"source_now"`
	SourceRelation   gitx.Relation    `json:"source_relation"`
	BranchMoved      bool             `json:"branch_moved"`
	Reported         []string         `json:"reported"`
}

func buildCheck(s *workspace.Session, a store.Assignment) (checkReport, error) {
	r := checkReport{Assignment: a, SourceNow: s.Snapshot(), Reported: []string{}}
	hist, err := s.Store.Intents(a.WorkID)
	if err != nil {
		return r, err
	}
	r.Current = hist[len(hist)-1]
	for _, h := range hist {
		if h.Rev > a.IntentRev {
			r.Revisions = append(r.Revisions, h)
		}
	}
	r.ObjectiveChanged = len(r.Revisions) > 0
	es, err := s.Store.Entries(a.WorkID)
	if err != nil {
		return r, err
	}
	for _, e := range es {
		if e.Kind == "correction" && e.CreatedAt > a.CreatedAt {
			r.NewCorrections = append(r.NewCorrections, e)
		}
	}
	r.SourceRelation = relation(s, a.Source, r.SourceNow)
	r.BranchMoved = a.Source.Branch != "" && a.Source.Branch == r.SourceNow.Branch && a.Source.Head != r.SourceNow.Head
	rs, _ := s.Store.Results(a.WorkID)
	for _, x := range rs {
		if x.AssignmentID == a.ID {
			r.Reported = append(r.Reported, x.ID)
		}
	}
	return r, nil
}

// relation compares where an assignment was prepared with where we are now.
func relation(s *workspace.Session, pinned, now gitx.Snapshot) gitx.Relation {
	if !pinned.Git || !now.Git {
		return gitx.RelUnknown
	}
	return gitx.Relate(s.Workspace.Path, pinned.Head, now.Head)
}

func cmdCheck(c *ctx, args []string) error {
	fs := c.flags("check")
	exit := fs.Bool("exit-code", false, "exit 3 when the objective changed or a correction was added")
	pos, _, err := c.parse(args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || !isID(pos[0], "A") {
		return usageErr("usage: vhwb check A<n>")
	}
	s, err := c.session()
	if err != nil {
		return err
	}
	a, err := s.Store.Assignment(store.NormID(pos[0]))
	if err != nil {
		return err
	}
	r, err := buildCheck(s, a)
	if err != nil {
		return err
	}
	if *exit && (r.ObjectiveChanged || len(r.NewCorrections) > 0) {
		c.exit = 3
	}
	return c.emit(r, func(w io.Writer) {
		fmt.Fprintf(w, "%s for %s on %s (%s), prepared under objective r%d\n\n", a.ID, a.Participant, a.WorkID, a.Purpose, a.IntentRev)
		if !r.ObjectiveChanged {
			fmt.Fprintf(w, "OBJECTIVE UNCHANGED (r%d):\n%s\n", r.Current.Rev, indentText(r.Current.Text))
		} else {
			fmt.Fprintf(w, "THE OBJECTIVE HAS CHANGED: r%d -> r%d. Read this before doing more work.\n", a.IntentRev, r.Current.Rev)
			for _, h := range r.Revisions {
				fmt.Fprintf(w, "\n  r%d by %s at %s\n  reason: %s\n", h.Rev, h.Author, h.CreatedAt, orDash(h.Reason))
			}
			fmt.Fprintf(w, "\nCurrent objective (r%d):\n%s\n", r.Current.Rev, indentText(r.Current.Text))
			fmt.Fprintf(w, "\nWork already done under r%d is still worth reporting: `vhwb report %s` records it against r%d, and the owner decides how it bears on r%d. Do not present it as satisfying r%d.\n",
				a.IntentRev, a.ID, a.IntentRev, r.Current.Rev, r.Current.Rev)
		}
		if len(r.NewCorrections) > 0 {
			fmt.Fprintf(w, "\nNEW CORRECTIONS FROM THE OWNER since this assignment was prepared:\n")
			for _, e := range r.NewCorrections {
				fmt.Fprintf(w, "  %s: %s\n", e.ID, e.Body)
			}
		}
		fmt.Fprintf(w, "\nsource at handoff: %s\nsource now:        %s", a.Source.Short(), r.SourceNow.Short())
		switch r.SourceRelation {
		case gitx.RelSame:
			if a.Source.DirtyHash != r.SourceNow.DirtyHash {
				fmt.Fprint(w, "  (same commit, uncommitted changes differ)")
			} else {
				fmt.Fprint(w, "  (identical)")
			}
		case gitx.RelDescendant:
			fmt.Fprint(w, "  (contains the handoff commit)")
		case gitx.RelDiverged:
			fmt.Fprint(w, "  (DOES NOT contain the handoff commit: different branch, reset or rebase)")
		}
		fmt.Fprintln(w)
		if r.BranchMoved {
			fmt.Fprintf(w, "branch %s has moved since handoff; the assignment still means commit %s.\n", a.Source.Branch, a.Source.Head)
		}
		if len(r.Reported) > 0 {
			fmt.Fprintf(w, "already reported: %s\n", strings.Join(r.Reported, ", "))
		}
	})
}

func indentText(s string) string {
	return "  " + strings.ReplaceAll(strings.TrimSpace(s), "\n", "\n  ")
}
func orDash(s string) string {
	if s == "" {
		return "(none given)"
	}
	return s
}

func cmdReport(c *ctx, args []string) error {
	fs := c.flags("report")
	status := fs.String("status", "", "done | partial | blocked | failed (your own assessment)")
	msg := fs.String("m", "", "the report text")
	file := fs.String("file", "", "read the report from a file (- for stdin)")
	key := fs.String("key", "", "delivery key: retrying with the same key and content is a no-op")
	pos, _, err := c.parse(args)
	if err != nil {
		return err
	}
	if len(pos) == 0 || !isID(pos[0], "A") {
		return usageErr("usage: vhwb report A<n> --status done|partial|blocked|failed (-m TEXT | --file F | -)")
	}
	s, err := c.session()
	if err != nil {
		return err
	}
	a, err := s.Store.Assignment(store.NormID(pos[0]))
	if err != nil {
		return fmt.Errorf("%w — nothing was recorded. `vhwb status` lists the work and assignments of this project", err)
	}
	body := *msg
	if body == "" {
		if body, err = c.text(pos[1:], *file); err != nil {
			return err
		}
	}
	if *status == "" {
		return usageErr("say how it went: --status done|partial|blocked|failed")
	}
	now := s.Snapshot()
	res, dup, err := s.Store.AddResult(store.Result{
		AssignmentID: a.ID, Author: c.actor(s, a.Participant), Status: *status, Body: body, DeliveryKey: *key,
		Source: now, SourceRelation: string(relation(s, a.Source, now)),
	})
	if err != nil {
		return err
	}
	return c.emit(map[string]any{"result": res, "duplicate": dup, "objective_changed": res.ReceivedIntentRev > res.IntentRev}, func(w io.Writer) {
		if dup {
			fmt.Fprintf(w, "%s  already recorded (identical delivery); nothing added.\n", res.ID)
			return
		}
		fmt.Fprintf(w, "%s  recorded as %s's report on %s [%s], answering objective r%d, from source %s.\n", res.ID, res.Author, a.ID, res.Status, res.IntentRev, now.Short())
		if res.ReceivedIntentRev > res.IntentRev {
			fmt.Fprintf(w, "NOTE: the objective changed while you worked (r%d -> r%d). Your report is kept as an answer to r%d; it is not counted toward r%d. Run `vhwb check %s` to read the current objective.\n",
				res.IntentRev, res.ReceivedIntentRev, res.IntentRev, res.ReceivedIntentRev, a.ID)
		}
		if res.SourceRelation == string(gitx.RelDiverged) {
			fmt.Fprintf(w, "NOTE: the source you report from does not contain commit %s, which %s was prepared against. This is recorded with the result.\n", short(a.Source.Head), a.ID)
		}
		if a.Status == "withdrawn" {
			fmt.Fprintf(w, "NOTE: %s had been withdrawn; your report was kept anyway.\n", a.ID)
		}
	})
}

func short(s string) string {
	if len(s) > 10 {
		return s[:10]
	}
	return s
}

func cmdReconcile(c *ctx, args []string) error {
	fs := c.flags("reconcile")
	note := fs.String("m", "", "why")
	pos, _, err := c.parse(args)
	if err != nil {
		return err
	}
	if len(pos) != 2 || !isID(pos[0], "R") {
		return usageErr("usage: vhwb reconcile R<n> %s [-m NOTE]", strings.Join(store.Verdicts, "|"))
	}
	s, err := c.session()
	if err != nil {
		return err
	}
	if err := c.ownerOnly(s, "Deciding how a result bears on the objective", "Record your reading with `vhwb add observation`."); err != nil {
		return err
	}
	rc, err := s.Store.Reconcile(store.NormID(pos[0]), pos[1], *note, c.actor(s, ""))
	if err != nil {
		return err
	}
	return c.emit(rc, func(w io.Writer) {
		fmt.Fprintf(w, "%s  %s judged %q against objective r%d\n", rc.ID, rc.ResultID, rc.Verdict, rc.IntentRev)
	})
}

func cmdWithdraw(c *ctx, args []string) error {
	fs := c.flags("withdraw")
	note := fs.String("m", "", "why")
	pos, _, err := c.parse(args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || !isID(pos[0], "A") {
		return usageErr("usage: vhwb withdraw A<n> [-m NOTE]")
	}
	s, err := c.session()
	if err != nil {
		return err
	}
	if err := c.ownerOnly(s, "Withdrawing an assignment", "Report `blocked` or `failed` on it instead."); err != nil {
		return err
	}
	id := store.NormID(pos[0])
	if err := s.Store.WithdrawAssignment(id, *note); err != nil {
		return err
	}
	return c.emit(map[string]any{"withdrawn": id}, func(w io.Writer) {
		fmt.Fprintf(w, "%s withdrawn. Nothing is assumed about work already done; a report that still arrives is kept.\n", id)
	})
}
