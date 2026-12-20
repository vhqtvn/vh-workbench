package cli

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/vhqtvn/vh-workbench/internal/gitx"
	"github.com/vhqtvn/vh-workbench/internal/handoff"
	"github.com/vhqtvn/vh-workbench/internal/store"
	"github.com/vhqtvn/vh-workbench/internal/view"
	"github.com/vhqtvn/vh-workbench/internal/workspace"
)

func cmdHandoff(c *ctx, args []string) error {
	fs := c.flags("handoff")
	to := fs.String("to", "", "who receives it, e.g. claude-code, opencode, local:qwen, alice")
	purpose := fs.String("purpose", "continue", "implement | debug | investigate | review | continue")
	brief := fs.String("brief", "", "the bounded part you want from this participant")
	budget := fs.Int("budget", 0, "size bound in bytes for the package; optional items are left out (and named) to fit, the objective, corrections and instructions never are (default from config; use a small value for local models)")
	outFile := fs.String("out", "", "also write the package to this file")
	seen := fs.Int("seen", 0, "the objective revision the brief was written against: if the package would state another, no assignment is made")
	var include multiFlag
	fs.Var(&include, "include", "hand over the uncommitted change of this file (or of every changed file under this directory) as well; repeatable. Without --parcel this only previews: nothing is created")
	parcelTok := fs.String("parcel", "", "with --include: the token the preview printed; the handoff is made only if the files, their commit, the work item, objective revision, receiver, purpose and brief are still what you previewed, and only once (the package lists the runs and notes recorded when you confirm)")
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
	id, _, err := c.recordWork(s, pos, "handed off")
	if err != nil {
		return err
	}
	if *to == "" {
		return usageErr("who is this for? pass --to NAME")
	}
	now := s.Snapshot()
	c.warnContinuity(s, now)
	var parcel *gitx.Parcel
	var bound *binding
	head := ""
	if len(include) == 0 && *parcelTok != "" {
		return usageErr("--parcel confirms a preview of --include; pass the same --include paths")
	}
	if len(include) > 0 {
		// The command that confirms a preview names the work item and the
		// objective revision the preview was made under, so a focus that
		// moves or a revision that lands in between creates nothing
		// instead of pairing these files and this brief with another.
		again := []string{"vhwb", "handoff"}
		if len(pos) == 0 {
			again = append(again, id)
		}
		for _, a := range args {
			if a != "--json" && a != "--json=true" {
				again = append(again, a)
			}
		}
		if *seen == 0 {
			if in, err := s.Store.CurrentIntent(id); err == nil {
				again = append(again, "--seen", strconv.Itoa(in.Rev))
			}
		}
		b := binding{Work: id, To: strings.Join(strings.Fields(*to), " "), Purpose: *purpose, Brief: *brief}
		if in, err := s.Store.CurrentIntent(id); err == nil {
			b.Rev = in.Rev
		}
		if *seen != 0 {
			b.Rev = *seen
		}
		p, preview, err := c.parcel(s, now, include, *parcelTok, again, &b)
		if err != nil || preview {
			return err
		}
		parcel = &p
		bound = &b
		head = b.Head
		// The objective the preview was made under is the one the
		// assignment must state, whatever lands in between.
		*seen = b.Rev
	}
	a, pkg, man, err := handoff.CreateWithManifest(s, handoff.Request{WorkID: id, To: *to, Purpose: *purpose, Brief: *brief, Budget: *budget, Actor: c.actor(s, ""), ExpectRev: *seen, Parcel: parcel, Head: head})
	if err != nil {
		if bound != nil { // no assignment was published: the preview can be confirmed again
			bound.release()
		}
		return err
	}
	if bound != nil {
		bound.markUsed(s, a.ID)
	}
	kept := keptBack(now, parcel)
	withKept := []string{}
	if f, err := view.Load(s.Store, id); err == nil {
		withKept = handoff.RunsWithKept(view.Derive(s, f, a.Source, false), a.Source)
	}
	if w, err := s.Store.Work(id); err == nil && (w.Status == "parked" || w.Status == "closed") {
		fmt.Fprintf(c.errw, "warning: %s is %s; the package says so (vhwb work reopen %s to make it current)\n", id, w.Status, id)
	}
	snap := a.Source
	// The assignment exists from here on, whatever happens to the copy on
	// disk: every outcome below names it and how to get its package again.
	v := map[string]any{"assignment": a, "package": pkg, "manifest": man, "kept_back": kept, "runs_with_kept_changes": withKept}
	if parcel != nil {
		v["handed_over"] = parcel.Files
	}
	var exportErr error
	if *outFile != "" {
		p := *outFile
		if !filepath.IsAbs(p) {
			p = filepath.Join(c.cwd(), p)
		}
		export := map[string]any{"path": p, "written": false, "retrieve": "vhwb show " + a.ID + " --raw"}
		if exportErr = os.WriteFile(p, []byte(pkg), 0o600); exportErr != nil {
			export["error"] = exportErr.Error()
			c.exit = 1 // as before: the command did not do all it was asked
		} else {
			export["written"] = true
		}
		v["export"] = export
	}
	return c.emit(v, func(w io.Writer) {
		fmt.Fprint(w, pkg)
		fmt.Fprintf(c.errw, "\n-- %s created for %s (%d bytes, objective r%d, source %s). Reprint: vhwb show %s --raw\n", a.ID, a.Participant, len(pkg), a.IntentRev, snap.Short(), a.ID)
		if parcel != nil {
			fmt.Fprintf(c.errw, "-- handed over with it: the uncommitted change of %d file(s) you previewed (%s)\n", len(parcel.Files), parcel.Digest[:16])
		}
		if len(kept) > 0 {
			fmt.Fprintf(c.errw, "-- kept with you, not in %s: %d uncommitted file(s): %s\n   To hand some over, preview first: vhwb handoff ... --include PATH\n", a.ID, len(kept), clipList(kept, 8))
		}
		if len(withKept) > 0 {
			fmt.Fprintf(c.errw, "-- %s ran with uncommitted content that is not handed over. The package quotes no output, but %s can read each run's recorded output (vhwb show %s), which may show that content, as for any run you did not keep private (run --private)\n", clipList(withKept, 8), a.Participant, withKept[0])
		}
		if man.Overrun > 0 {
			fmt.Fprintf(c.errw, "-- over the budget: %d bytes for a budget of %d (%d over); only text that is never cut is in it\n", man.Size, man.Budget, man.Overrun)
		}
		if exportErr != nil {
			fmt.Fprintf(c.errw, "-- %s WAS created, but the package could not be written to %s: %v\n   Write it from the store instead of running handoff again (that would create a second assignment):\n   vhwb show %s --raw > %s\n", a.ID, *outFile, exportErr, a.ID, *outFile)
		}
	})
}

// binding is what a confirmation stands for: the files previewed, on the
// commit they were previewed on, for this work item, objective revision,
// receiver, purpose and brief. The token the preview prints is a digest of
// all of it, so confirming the files cannot pair them with another commit,
// work item, objective, receiver or brief; each token is used once.
type binding struct {
	Head     string `json:"head"`
	Work     string `json:"work"`
	Rev      int    `json:"rev"`
	To       string `json:"to"`
	Purpose  string `json:"purpose"`
	Brief    string `json:"-"`
	BriefSHA string `json:"brief_sha256"`
	Files    string `json:"files"` // the parcel header: paths and fingerprints, no content
	Patch    string `json:"patch_sha256"`
	Used     string `json:"used_by,omitempty"`
	// Nonce makes each preview's token its own: a token cannot be made
	// without its preview, and previewing again gives a new one.
	Nonce   string `json:"nonce"`
	token   string
	dir     string
	claimed bool
}

func (b *binding) seal(s *workspace.Session, head string, p gitx.Parcel) {
	b.Head, b.Patch, b.Files = head, p.Digest, string(gitx.HeaderOf(p.Bytes))
	sum := sha256.Sum256([]byte(b.Brief))
	b.BriefSHA = hex.EncodeToString(sum[:])
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00%d\x00%s\x00%s\x00%s\x00%s", b.Nonce, b.Head, b.Work, b.Rev, b.To, b.Purpose, b.BriefSHA, b.Patch)
	b.token = hex.EncodeToString(h.Sum(nil))[:16]
	b.dir = filepath.Join(filepath.Dir(s.Artifacts.Dir), "previews")
}

func (b *binding) save() {
	if os.MkdirAll(b.dir, 0o700) != nil {
		return
	}
	if j, err := json.Marshal(b); err == nil {
		os.WriteFile(filepath.Join(b.dir, b.token), j, 0o600)
	}
}

func (b *binding) markUsed(s *workspace.Session, id string) {
	b.Used = id
	b.save()
	os.WriteFile(filepath.Join(b.dir, b.token+".used"), []byte(id+"\n"), 0o600)
}

// release gives the claim back when no assignment was made.
func (b *binding) release() {
	if b.claimed {
		os.Remove(filepath.Join(b.dir, b.token+".used"))
	}
}

// differs says, for a token that does not match, what is no longer as the
// preview had it.
func (b *binding) differs(old binding, p gitx.Parcel) []string {
	var d []string
	if old.Head != b.Head {
		d = append(d, fmt.Sprintf("the commit (previewed on %s, now %s)", short(old.Head), short(b.Head)))
	}
	if old.Work != b.Work {
		d = append(d, fmt.Sprintf("the work item (previewed for %s, now %s)", old.Work, b.Work))
	}
	if old.Rev != b.Rev {
		d = append(d, fmt.Sprintf("the objective (previewed under r%d, now r%d)", old.Rev, b.Rev))
	}
	if old.To != b.To {
		d = append(d, "the receiver ("+view.LineSafe(old.To)+" in the preview)")
	}
	if old.Purpose != b.Purpose {
		d = append(d, "the purpose ("+view.LineSafe(old.Purpose)+" in the preview)")
	}
	if old.BriefSHA != b.BriefSHA {
		d = append(d, "the brief")
	}
	if old.Patch != b.Patch {
		if f := gitx.Differ(gitx.Parcel{Files: gitx.ParcelHeader([]byte(old.Files))}, p); len(f) > 0 {
			d = append(d, "the files: "+clipList(f, 8))
		} else {
			d = append(d, "the files")
		}
	}
	return d
}

// parcel resolves --include to a parcel. Without a token it prints the
// preview and reports preview=true: nothing is created. With one, the
// parcel and everything it is bound to are rebuilt now and must be what
// was previewed.
func (c *ctx) parcel(s *workspace.Session, now gitx.Snapshot, include []string, tok string, again []string, b *binding) (gitx.Parcel, bool, error) {
	if !now.Git {
		return gitx.Parcel{}, false, usageErr("--include hands over uncommitted changes of a Git working tree; this workspace is not one")
	}
	dirty, err := gitx.Dirty(now.Root)
	if err != nil {
		return gitx.Parcel{}, false, err
	}
	var names []string
	for _, in := range include {
		names = append(names, rootRel(now.Root, c.cwd(), in))
	}
	files, err := gitx.Choose(dirty, names)
	if err != nil {
		return gitx.Parcel{}, false, usageErr("--include %v; `git status` lists what is uncommitted", err)
	}
	p, err := gitx.MakeParcel(now.Root, files)
	if err != nil {
		return gitx.Parcel{}, false, usageErr("nothing was handed over: %v", err)
	}
	if tok == "" {
		var n [8]byte
		if _, err := rand.Read(n[:]); err != nil {
			return gitx.Parcel{}, false, err
		}
		b.Nonce = hex.EncodeToString(n[:])
		b.seal(s, now.Head, p)
		b.save()
		kept := keptBack(now, &p)
		// Said before, not only after: which listed runs had content that
		// is not handed over, and whose output the receiver can read.
		withKept := []string{}
		if f, err := view.Load(s.Store, b.Work); err == nil {
			given := now.Restrict(p)
			withKept = handoff.RunsWithKept(view.Derive(s, f, given, false), given)
		}
		confirm := append(again, "--parcel", b.token)
		return p, true, c.emit(map[string]any{"preview": true, "created": false, "files": p.Files, "digest": p.Digest, "token": b.token, "binds": b, "patch": string(p.Bytes), "kept_back": kept, "runs_with_kept_changes": withKept, "confirm": confirm}, func(w io.Writer) {
			w.Write(p.Bytes)
			fmt.Fprintf(w, "\n-- PREVIEW: nothing was created. Only these %d file(s) would be handed over, whole, as shown above:\n", len(p.Files))
			for _, f := range p.Files {
				fmt.Fprintf(w, "     %-8s %s\n", statusWord(f.Status), view.LineSafe(f.Path))
			}
			if len(kept) > 0 {
				fmt.Fprintf(w, "   Kept with you: %d other uncommitted file(s): %s\n", len(kept), clipList(kept, 8))
			}
			if len(withKept) > 0 {
				fmt.Fprintf(w, "   %s ran with uncommitted content that would not be handed over. The package quotes no output, but %s could read each run's recorded output (vhwb show %s), which may show that content, as for any run you did not keep private (run --private)\n", clipList(withKept, 8), view.LineSafe(b.To), withKept[0])
			}
			fmt.Fprintf(w, "   On commit %s, for %s under objective r%d, to %s (%s)%s.\n", short(b.Head), b.Work, b.Rev, view.LineSafe(b.To), view.LineSafe(b.Purpose), briefNote(b.Brief))
			fmt.Fprintf(w, "   Token %s binds, once, the patch above and the commit, work item, objective revision, receiver, purpose and brief on the line above. The rest of the package is written when you confirm, from what is recorded then: a run or note added in between is in it.\n", b.token)
			if line, ok := shellLine(confirm); ok {
				fmt.Fprintf(w, "   To hand over these files:\n     %s\n", line)
			} else {
				fmt.Fprintf(w, "   To hand over these files, run the same command with --parcel %s. The brief has control characters, so no line to paste is printed; --json gives the command as a list.\n", b.token)
			}
		})
	}
	tok = strings.ToLower(tok)
	b.dir = filepath.Join(filepath.Dir(s.Artifacts.Dir), "previews")
	var rec binding
	if len(tok) == 16 && strings.Trim(tok, "0123456789abcdef") == "" {
		if j, err := os.ReadFile(filepath.Join(b.dir, tok)); err == nil && json.Unmarshal(j, &rec) == nil {
			b.Nonce = rec.Nonce
		}
	}
	b.seal(s, now.Head, p)
	if tok == b.token {
		// Only a preview this workbench recorded can be confirmed, and only
		// once: the claim is an exclusive create, so two confirmations at
		// the same moment cannot both pass.
		if _, err := os.Stat(filepath.Join(b.dir, b.token)); err != nil {
			return p, false, &exitError{3, fmt.Errorf("nothing was handed over: no preview with that token was recorded here. Preview first (the same command without --parcel)")}
		}
		f, err := os.OpenFile(filepath.Join(b.dir, b.token+".used"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			by, _ := os.ReadFile(filepath.Join(b.dir, b.token+".used"))
			if len(by) > 0 {
				return p, false, &exitError{3, fmt.Errorf("nothing was handed over: this preview was already handed over as %s. To hand it over again, preview again", strings.TrimSpace(string(by)))}
			}
			return p, false, &exitError{3, fmt.Errorf("nothing was handed over: this preview is being handed over by another command, or that one was interrupted. Preview again")}
		}
		f.Close()
		b.claimed = true
		return p, false, nil
	}
	what := "no preview with that token was recorded here"
	if rec.Nonce != "" {
		what = "it no longer matches its preview"
		if d := b.differs(rec, p); len(d) > 0 {
			what = "changed since the preview: " + strings.Join(d, "; ")
		}
	}
	return p, false, &exitError{3, fmt.Errorf("nothing was handed over: %s. Preview again (the same command without --parcel), look, then confirm the new token", what)}
}

func briefNote(brief string) string {
	if strings.TrimSpace(brief) == "" {
		return ", no brief"
	}
	return ", with the brief given"
}

// shellLine quotes argv for a POSIX shell: single quotes, which nothing
// inside expands. A control character other than a newline or a tab makes
// no line (ok=false): a terminal could act on it.
func shellLine(argv []string) (string, bool) {
	q := make([]string, len(argv))
	for i, a := range argv {
		if strings.IndexFunc(a, func(r rune) bool { return (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f }) >= 0 {
			return "", false
		}
		if a != "" && strings.Trim(a, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./:=,@+") == "" {
			q[i] = a
			continue
		}
		q[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return strings.Join(q, " "), true
}

// keptBack lists the uncommitted paths of the sender's tree that are not in
// the parcel: what stays with the sender.
func keptBack(now gitx.Snapshot, p *gitx.Parcel) []string {
	in := map[string]bool{}
	if p != nil {
		for _, f := range p.Files {
			in[f.Path] = true
		}
	}
	out := []string{}
	if now.Git && now.Dirty {
		dirty, err := gitx.Dirty(now.Root)
		if err != nil {
			return out
		}
		for f := range dirty {
			if !in[f] {
				out = append(out, f)
			}
		}
	}
	sort.Strings(out)
	return out
}

func rootRel(root, cwd, p string) string {
	if !filepath.IsAbs(p) {
		p = filepath.Join(cwd, p)
	}
	// The directory is resolved, never the name itself: naming a symlink
	// means the link, not what it points at.
	if d, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
		p = filepath.Join(d, filepath.Base(p))
	}
	rr := root
	if r, err := filepath.EvalSymlinks(root); err == nil {
		rr = r
	}
	rel, err := filepath.Rel(rr, p)
	if err != nil || strings.HasPrefix(rel, "..") {
		return p // outside the tree: Choose will say it is not a change
	}
	return filepath.ToSlash(rel)
}

func statusWord(code string) string {
	switch {
	case code == "??":
		return "new"
	case strings.Contains(code, "D"):
		return "deleted"
	case strings.Contains(code, "A"):
		return "added"
	}
	return "changed"
}

func clipList(xs []string, n int) string {
	var out []string
	for i, x := range xs {
		if i == n {
			out = append(out, fmt.Sprintf("and %d more", len(xs)-n))
			break
		}
		out = append(out, view.LineSafe(x))
	}
	return strings.Join(out, ", ")
}

type checkReport struct {
	Assignment       store.Assignment `json:"assignment"`
	Current          store.Intent     `json:"current_objective"`
	ObjectiveChanged bool             `json:"objective_changed"`
	Revisions        []store.Intent   `json:"revisions_since,omitempty"`
	NewCorrections   []store.Entry    `json:"corrections_since,omitempty"`
	// Withdrawn: retractions since; each names the correction (re) it ends.
	Withdrawn []store.Entry `json:"corrections_withdrawn_since,omitempty"`
	// EndedSince: corrections listed in NewCorrections that were themselves
	// replaced or withdrawn later, and the entry that ended each. They are no
	// longer in force.
	EndedSince map[string]string `json:"corrections_since_ended,omitempty"`
	// Replaces: new corrections that replace an earlier correction, and which.
	Replaces       map[string]string `json:"replaces,omitempty"`
	SourceNow      gitx.Snapshot     `json:"source_now"`
	SourceRelation gitx.Relation     `json:"source_relation"`
	BranchMoved    bool              `json:"branch_moved"`
	Changed        []string          `json:"files_changed_since_handoff"`
	ChangedKnown   bool              `json:"files_changed_known"`
	Reported       []string          `json:"reported"`
	// AssignmentWithdrawn: the owner stopped expecting a report. Nothing
	// was stopped: no process is signalled by a withdrawal.
	AssignmentWithdrawn bool `json:"assignment_withdrawn"`
	// WorkStatus is the work item's status now. It may be parked or closed
	// while the assignment is open; nothing ties the two together.
	WorkStatus    string `json:"work_status"`
	WorkCloseNote string `json:"work_close_note,omitempty"`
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
	endedBy := map[string]string{}
	for _, e := range es {
		if e.Ends != "" {
			endedBy[e.Ends] = e.ID
		}
	}
	for _, e := range es {
		if store.IDNum(e.ID) <= a.AsOf {
			continue // the package already reflected it
		}
		if e.Kind == "correction" && endedBy[e.ID] != "" {
			if r.EndedSince == nil {
				r.EndedSince = map[string]string{}
			}
			r.EndedSince[e.ID] = endedBy[e.ID]
		}
		if e.Kind == "correction" && e.Ends != "" {
			if r.Replaces == nil {
				r.Replaces = map[string]string{}
			}
			r.Replaces[e.ID] = e.Ends
		}
		switch e.Kind {
		case "correction":
			r.NewCorrections = append(r.NewCorrections, e)
		case "retraction":
			r.Withdrawn = append(r.Withdrawn, e)
		}
	}
	r.SourceRelation = relation(s, a.Source, r.SourceNow)
	r.Changed, r.ChangedKnown = gitx.Changed(s.Workspace.Path, a.Source, r.SourceNow)
	if r.Changed == nil {
		r.Changed = []string{}
	}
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
	exit := fs.Bool("exit-code", false, "exit 3 when the objective changed, a correction was added, replaced or withdrawn, the assignment was withdrawn, or the work item was parked or closed")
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
	a.Source = c.scopeSource(s, a.Participant, a.Source)
	r, err := buildCheck(s, a)
	if err != nil {
		return err
	}
	r.AssignmentWithdrawn = a.Status == "withdrawn"
	if w, err := s.Store.Work(a.WorkID); err == nil {
		r.WorkStatus, r.WorkCloseNote = w.Status, w.CloseNote
	}
	stopped := r.WorkStatus == "closed" || r.WorkStatus == "parked"
	if *exit && (r.ObjectiveChanged || len(r.NewCorrections) > 0 || len(r.Withdrawn) > 0 || r.AssignmentWithdrawn || stopped) {
		c.exit = 3
	}
	return c.emit(r, func(w io.Writer) {
		fmt.Fprintf(w, "%s for %s on %s (%s), prepared under objective r%d\n\n", a.ID, a.Participant, a.WorkID, a.Purpose, a.IntentRev)
		if r.AssignmentWithdrawn {
			note := ""
			if a.CloseNote != "" {
				note = " — " + view.Clip(a.CloseNote, 200)
			}
			fmt.Fprintf(w, "THIS ASSIGNMENT WAS WITHDRAWN by the owner%s.\nThe owner has stopped waiting for a report on it. That stops nothing that is running: if you are still working on it, stop, unless the owner tells you otherwise. A report sent anyway is kept, not treated as answering current work.\n\n", note)
		}
		if stopped {
			note := ""
			if r.WorkCloseNote != "" {
				note = " — " + view.Clip(r.WorkCloseNote, 200)
			}
			fmt.Fprintf(w, "THE WORK ITEM %s IS %s%s.\nThe owner has %s it; this assignment itself was not withdrawn. Ask before doing more: a report is still kept and shown to the owner.\n\n", a.WorkID, strings.ToUpper(r.WorkStatus), note, r.WorkStatus)
		}
		if !r.ObjectiveChanged {
			fmt.Fprintf(w, "OBJECTIVE UNCHANGED (r%d, %s):\n%s\n", r.Current.Rev, handoff.RecordedBy(r.Current.Author, s.Config.Owner), indentText(r.Current.Text))
		} else {
			fmt.Fprintf(w, "THE OBJECTIVE HAS CHANGED: r%d -> r%d. Read this before doing more work.\n", a.IntentRev, r.Current.Rev)
			for _, h := range r.Revisions {
				fmt.Fprintf(w, "\n  r%d by %s at %s\n  reason: %s\n", h.Rev, h.Author, h.CreatedAt, orDash(h.Reason))
			}
			fmt.Fprintf(w, "\nCurrent objective (r%d, %s):\n%s\n", r.Current.Rev, handoff.RecordedBy(r.Current.Author, s.Config.Owner), indentText(r.Current.Text))
			fmt.Fprintf(w, "\nWork already done under r%d is still worth reporting: `vhwb report %s` records it against r%d, and the owner decides how it bears on r%d. Do not present it as satisfying r%d.\n",
				a.IntentRev, a.ID, a.IntentRev, r.Current.Rev, r.Current.Rev)
		}
		if len(r.NewCorrections) > 0 {
			fmt.Fprintf(w, "\nNEW CORRECTIONS FROM THE OWNER since this assignment was prepared:\n")
			for _, e := range r.NewCorrections {
				re := ""
				if old := r.Replaces[e.ID]; old != "" {
					re = " (replaces " + old + " — stop following " + old + ")"
				}
				if by := r.EndedSince[e.ID]; by != "" {
					re += " — NO LONGER IN FORCE: ended by " + by + "; do not follow it"
				}
				fmt.Fprintf(w, "  %s%s: %s\n", e.ID, re, e.Body)
			}
		}
		if len(r.Withdrawn) > 0 {
			fmt.Fprintf(w, "\nCORRECTIONS WITHDRAWN by the owner since this assignment was prepared (no longer in force):\n")
			for _, e := range r.Withdrawn {
				fmt.Fprintf(w, "  %s, withdrawn by %s: %s\n", e.Ends, e.ID, e.Body)
			}
		}
		if len(r.NewCorrections) > len(r.EndedSince) {
			fmt.Fprintf(w, "If corrections now seem to conflict, do not choose between them: report blocked naming both.\n")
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
		if !a.Source.SameSource(r.SourceNow) {
			fmt.Fprintf(w, "paths Git lists as changed since the handoff source (yours and anyone else's): %s\n", view.Paths(r.Changed, r.ChangedKnown, 20))
		}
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
	c.warnContinuity(s, now)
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
	seen := fs.Int("seen", 0, "the objective revision you judged it against: if another is current, nothing is recorded")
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
	rc, err := s.Store.ReconcileAt(store.NormID(pos[0]), pos[1], *note, c.actor(s, ""), *seen)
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
