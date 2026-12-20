package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/vhqtvn/vh-workbench/internal/artifact"
	"github.com/vhqtvn/vh-workbench/internal/gitx"
	"github.com/vhqtvn/vh-workbench/internal/store"
	"github.com/vhqtvn/vh-workbench/internal/view"
	"github.com/vhqtvn/vh-workbench/internal/workspace"
)

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

// warnContinuity tells, before something is recorded, that the repository
// at this path no longer holds commits recorded from it. It does not stop
// the command: a rewritten history is legitimate, and the owner decides.
func (c *ctx) warnContinuity(s *workspace.Session, snap gitx.Snapshot) {
	if w := view.CheckContinuity(s, snap).Warning(s.Workspace.Path, s.Project.ID); w != "" {
		fmt.Fprintf(c.errw, "vhwb: warning: %s\n", w)
	}
}

// target resolves the work (and default actor) from --for A or a work id.
func (c *ctx) target(s *workspace.Session, forA string, pos []string) (workID, assignID, fallback string, rest []string, err error) {
	if forA != "" {
		a, err := s.Store.Assignment(store.NormID(forA))
		if err != nil {
			return "", "", "", nil, err
		}
		// A work id given as well must be the assignment's: two names for
		// two work items is a contradiction, not a choice to make silently.
		if len(pos) > 0 && isID(pos[0], "W") {
			if w := store.NormID(pos[0]); w != a.WorkID {
				return "", "", "", nil, usageErr("%s and --for %s (on %s) name different work items; nothing was recorded. Give one of them", w, a.ID, a.WorkID)
			}
			pos = pos[1:]
		}
		return a.WorkID, a.ID, a.Participant, pos, nil
	}
	workID, rest, err = c.recordWork(s, pos, "recorded")
	return workID, "", "", rest, err
}

// runTarget decides where a run is recorded, and says so before it runs
// when that is not plain.
//
// Named (W or --for A): there. Otherwise, a run judging the stored output of
// src belongs to src's work item: that is what it is about, whatever the
// focus is. A work item a run would be filed on implicitly must be open: a
// closed one is never reopened, nor written to without being named.
func (c *ctx) runTarget(s *workspace.Session, forA string, pos []string, src store.Execution) (workID, assignID, fallback string, err error) {
	named := forA != "" || (len(pos) > 0 && isID(pos[0], "W"))
	if named {
		if workID, assignID, fallback, _, err = c.target(s, forA, pos); err != nil {
			return
		}
		if src.ID != "" && src.WorkID != workID {
			fmt.Fprintf(c.errw, "vhwb: %s is on %s; this run is recorded on %s, as you named it\n", src.ID, src.WorkID, workID)
		}
		if w, _ := s.Store.Work(workID); w.Status == "closed" {
			fmt.Fprintf(c.errw, "vhwb: %s is closed; this run is recorded on it and %s stays closed\n", workID, workID)
		}
		return
	}
	if src.ID == "" {
		workID, _, err = c.recordWork(s, pos, "run")
		return workID, "", "", err
	}
	here, _, hereErr := c.workArg(s, pos)
	if w, _ := s.Store.Work(src.WorkID); w.Status == "closed" {
		alt := ""
		if hereErr == nil && here != src.WorkID {
			if hw, _ := s.Store.Work(here); hw.Status != "closed" {
				alt = fmt.Sprintf("\n  on %s, the work you are on:   vhwb run %s --stdin-from %s ...", here, here, src.ID)
			}
		}
		return "", "", "", usageErr("%s is on %s, which is closed; nothing was run. Name where this judgement is recorded:\n  on %s (it stays closed):   vhwb run %s --stdin-from %s ...%s", src.ID, src.WorkID, src.WorkID, src.WorkID, src.ID, alt)
	}
	if hereErr == nil && here != src.WorkID {
		fmt.Fprintf(c.errw, "vhwb: recorded on %s, the work of %s (you are on %s; to record it there: vhwb run %s --stdin-from %s ...)\n", src.WorkID, src.ID, here, here, src.ID)
	}
	return src.WorkID, "", "", nil
}

// verbatim keeps text as written (inner spacing included), dropping only
// surrounding whitespace; displays escape line breaks (view.LineSafe).
func verbatim(s string) string { return strings.TrimSpace(s) }

// relTo expresses p relative to the workspace when it is inside it.
func relTo(root, p string) string {
	if rel, err := filepath.Rel(root, p); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel)
	}
	return p
}

func (c *ctx) abs(p string) string {
	if !filepath.IsAbs(p) {
		p = filepath.Join(c.cwd(), p)
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

const maxCapture = store.CaptureLimit

// capWriter keeps the first and the last max/2 bytes of a stream and counts
// what it dropped in between: a failure is usually reported at the end, so
// the end is kept too. It hashes everything written, so that the whole
// output stays identifiable when its middle is not kept.
type capWriter struct {
	mu      sync.Mutex
	sum     hash.Hash // of every byte written, kept or not
	written int64
	w       io.Writer // receives the head as it comes
	n, max  int64     // head bytes written; total bound
	tail    []byte    // ring buffer for the last max/2 bytes
	pos     int       // next write position in tail
	full    bool      // the ring has wrapped
	dropped int64     // bytes neither in the head nor in the tail
}

func (c *capWriter) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sum == nil {
		c.sum = sha256.New()
	}
	c.sum.Write(p)
	c.written += int64(len(p))
	total := len(p)
	head := c.max / 2
	if room := head - c.n; room > 0 {
		q := p
		if int64(len(q)) > room {
			q = q[:room]
		}
		n, _ := c.w.Write(q)
		c.n += int64(n)
		p = p[len(q):]
	}
	if len(p) == 0 {
		return total, nil
	}
	if c.tail == nil {
		c.tail = make([]byte, c.max-head)
	}
	for len(p) > 0 {
		if c.full {
			// Overwriting the oldest tail bytes: they are dropped.
			k := len(c.tail) - c.pos
			if k > len(p) {
				k = len(p)
			}
			c.dropped += int64(k)
		}
		k := copy(c.tail[c.pos:], p)
		p = p[k:]
		c.pos += k
		if c.pos == len(c.tail) {
			c.pos, c.full = 0, true
		}
	}
	return total, nil
}

// droppedFromMarker reads the count from the marker finish() writes where
// the middle was dropped: right after the kept head, so a command's own
// output cannot be mistaken for it. 0 when there is no such marker.
func droppedFromMarker(kept []byte) int64 {
	at := maxCapture / 2
	if len(kept) <= at {
		return 0
	}
	var n int64
	if _, err := fmt.Sscanf(string(kept[at:min(len(kept), at+120)]), "\n[vhwb: output truncated: %d bytes omitted here", &n); err != nil {
		return 0
	}
	return n
}

// stream returns the digest and length of everything written.
func (c *capWriter) stream() (string, int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sum == nil {
		c.sum = sha256.New()
	}
	return hex.EncodeToString(c.sum.Sum(nil)), c.written
}

// finish writes the kept tail after the head, with a marker for the gap.
func (c *capWriter) finish() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.tail == nil {
		return false
	}
	if c.dropped > 0 {
		fmt.Fprintf(c.w, "\n[vhwb: output truncated: %d bytes omitted here; the first %d and the last %d bytes are kept]\n", c.dropped, c.n, len(c.tail))
		c.w.Write(c.tail[c.pos:])
		c.w.Write(c.tail[:c.pos])
		return true
	}
	if c.full {
		c.w.Write(c.tail[c.pos:])
	}
	c.w.Write(c.tail[:c.pos])
	return false
}

func cmdRun(c *ctx, args []string) error {
	fs := c.flags("run")
	forA := fs.String("for", "", "the assignment this run belongs to")
	checks := fs.String("checks", "", "what a zero exit is meant to show (one criterion, not the objective)")
	var inputs multiFlag
	fs.Var(&inputs, "input", "a file this run is about; its hash is recorded (repeatable)")
	quiet := fs.Bool("quiet", false, "do not echo the command's output")
	private := fs.Bool("private", false, "owner only: a private try, kept like a private note (never handed off) until `vhwb share X`")
	stdinFrom := fs.String("stdin-from", "", "feed the stored output of run X to the command (judge old output under a new criterion; nothing is re-run). Recorded on X's work item unless you name one")
	partial := fs.Bool("partial", false, "with --stdin-from: accept that X's output was truncated when captured; the command reads the kept part and the run records that")
	pos, argv, err := c.parse(args)
	if err != nil {
		return err
	}
	if len(argv) == 0 {
		return usageErr("usage: vhwb run [W] [--for A] [--checks TEXT] [--input PATH] [--stdin-from X [--partial]] -- COMMAND [ARGS...]")
	}
	// At most one work id comes before "--"; anything else there was meant
	// for something and would otherwise be dropped silently.
	for i, p := range pos {
		if i > 0 || !isID(p, "W") {
			return usageErr("unexpected %q before --: run takes at most one work id (W...) before the command; nothing was run", p)
		}
	}
	s, err := c.session()
	if err != nil {
		return err
	}
	// Everything below is checked before anything runs: a refused run
	// leaves no record and no side effect.
	var src store.Execution
	if *stdinFrom != "" {
		if !isID(*stdinFrom, "X") {
			return usageErr("--stdin-from takes a run id, e.g. X9")
		}
		if src, err = s.Store.Execution(store.NormID(*stdinFrom)); err != nil {
			return err
		}
		if err := c.mayRead(s, src); err != nil {
			return err
		}
	} else if *partial {
		return usageErr("--partial goes with --stdin-from X: it accepts reading only the kept part of X's output")
	}
	workID, assignID, fallback, err := c.runTarget(s, *forA, pos, src)
	if err != nil {
		return err
	}
	e := store.Execution{WorkID: workID, AssignmentID: assignID, Argv: argv, Cwd: c.cwd(), Criterion: verbatim(*checks), Source: s.Snapshot(), Actor: c.actor(s, fallback), Private: *private}
	if *private {
		if err := c.ownerOnly(s, "A private try", "Your runs are evidence for your assignment; run without --private."); err != nil {
			return err
		}
		if assignID != "" {
			return usageErr("--private and --for: a private try belongs to no assignment")
		}
	}
	for _, in := range inputs {
		p := c.abs(in)
		sha, size, err := artifact.HashFile(p)
		if err != nil {
			return fmt.Errorf("input %s: %w (nothing was run)", in, err)
		}
		e.Inputs = append(e.Inputs, store.Input{Path: relTo(s.Workspace.Path, p), SHA256: sha, Size: size, Kind: "file"})
	}
	var stdin io.Reader = c.stdin
	if src.ID != "" {
		if src.State != "finished" || src.OutputSHA == "" {
			return fmt.Errorf("%s has no stored output (%s); nothing was run", src.ID, src.Outcome())
		}
		in := store.Input{Path: src.ID + " stored output", FromRun: src.ID, SHA256: src.OutputSHA, Kind: "stdin"}
		if src.Truncated() {
			omitted := "an unknown number of"
			if _, whole, known := src.Whole(); known {
				in.Omitted = whole - maxCapture
				omitted = strconv.FormatInt(in.Omitted, 10)
			}
			if !*partial {
				return fmt.Errorf("%s's output was truncated when captured: %s bytes of it were not kept, so a command reading it would judge a part as the whole; nothing was run.\nTo judge the kept part anyway (with vhwb's marker line where the middle was), add --partial: the new run records that its input was partial", src.ID, omitted)
			}
			in.Partial = true
		}
		b, err := s.Artifacts.Read(src.OutputSHA)
		if err != nil {
			return fmt.Errorf("%s: its stored output cannot be used: %w; nothing was run", src.ID, err)
		}
		if in.Partial && in.Omitted == 0 {
			in.Omitted = droppedFromMarker(b) // older records: vhwb's own marker says
		}
		if src.Private && sharedRun(s, src) == "" && !e.Private {
			// Its output would otherwise reach participants through this run.
			e.Private = true
			fmt.Fprintf(c.errw, "vhwb: %s is your private try, so this run is private too (share both to hand them over)\n", src.ID)
		}
		stdin = bytes.NewReader(b)
		in.Size = int64(len(b))
		e.Inputs = append(e.Inputs, in)
	}
	c.warnContinuity(s, e.Source)
	// Step 1: the request is durable before anything runs.
	if e, err = s.Store.RequestExecution(e); err != nil {
		return err
	}
	tmp, err := os.CreateTemp("", "vhwb-run-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	capw := &capWriter{w: tmp, max: maxCapture}
	var echoOut, echoErr io.Writer = c.out, c.errw
	if *quiet || c.json {
		echoOut, echoErr = io.Discard, io.Discard
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = c.cwd()
	cmd.Stdin = stdin
	cmd.Stdout = io.MultiWriter(capw, echoOut)
	cmd.Stderr = io.MultiWriter(capw, echoErr)
	cmd.Env = append(os.Environ(), "VHWB_EXECUTION="+e.ID, "VHWB_WORK="+workID)

	// The child gets terminal signals itself; we must outlive it to record the outcome.
	// A termination request is passed on, and we still wait and record.
	sig := make(chan os.Signal, 4)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sig)
	// Once the command itself has exited, do not wait indefinitely on
	// background processes that inherited its output.
	cmd.WaitDelay = 2 * time.Second

	exit := 0
	if err := cmd.Start(); err != nil {
		// Never started: that is known, so record it rather than leaving it open.
		fmt.Fprintf(capw, "vhwb: could not start %q: %v\n", argv[0], err)
		fmt.Fprintf(c.errw, "vhwb: could not start %q: %v\n", argv[0], err)
		exit = 127 // not found, as a shell says it
		if errors.Is(err, os.ErrPermission) {
			exit = 126 // found and not executable: another thing to do about it
		}
	} else {
		// Step 2: started. If this process dies now, the record says so.
		if err := s.Store.StartExecution(e.ID); err != nil {
			fmt.Fprintln(c.errw, "vhwb: warning: could not record start:", err)
		}
		go func() {
			for s := range sig {
				if s == syscall.SIGTERM {
					cmd.Process.Signal(s)
				}
			}
		}()
		if err := cmd.Wait(); err != nil {
			var ee *exec.ExitError
			switch {
			case errors.As(err, &ee):
				exit = ee.ExitCode()
				if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
					exit = 128 + int(ws.Signal()) // the shell convention for "killed by signal"
					fmt.Fprintf(capw, "\n[vhwb: the command was killed by signal %d (%s)]\n", int(ws.Signal()), ws.Signal())
				}
			case errors.Is(err, exec.ErrWaitDelay):
				fmt.Fprintf(capw, "\n[vhwb: the command exited 0 but left background processes holding its output; capture stopped]\n")
			default:
				exit = 126
			}
		}
	}
	streamSHA, streamSize := capw.stream()
	capw.finish()
	tmp.Seek(0, io.SeekStart)
	sha, size, err := s.Artifacts.Put(tmp)
	tmp.Close()
	if err != nil {
		return fmt.Errorf("the command exited %d but its output could not be stored: %w", exit, err)
	}
	// Step 3: the observed outcome.
	if err := s.Store.FinishExecution(e.ID, exit, sha, size, streamSHA, streamSize); err != nil {
		return fmt.Errorf("the command exited %d but that could not be recorded (%s stays 'started'): %w", exit, e.ID, err)
	}
	e, _ = s.Store.Execution(e.ID)
	c.exit = exit
	return c.emit(e, func(w io.Writer) {
		fmt.Fprintf(c.errw, "-- %s: exit %d, %d bytes of output kept, source %s. Open: vhwb show %s\n", e.ID, exit, size, e.Source.Short(), e.ID)
		if e.Private {
			fmt.Fprintf(c.errw, "-- %s is your private try: no package or participant sees it. To hand it over: vhwb share %s -m \"why\"\n", e.ID, e.ID)
		}
		if arev := assignmentRev(s, e.AssignmentID); arev != 0 && arev != e.IntentRev {
			fmt.Fprintf(c.errw, "-- recorded %s (vhwb check %s)\n", view.Attribution(e.IntentRev, e.AssignmentID, arev), e.AssignmentID)
		}
	})
}

func cmdAttach(c *ctx, args []string) error {
	fs := c.flags("attach")
	forA := fs.String("for", "", "the assignment this was produced under")
	label := fs.String("label", "", "what this is")
	cp := fs.Bool("copy", false, "keep a snapshot in the artifact store instead of referencing the file in place")
	pos, _, err := c.parse(args)
	if err != nil {
		return err
	}
	s, err := c.session()
	if err != nil {
		return err
	}
	workID, assignID, fallback, pos, err := c.target(s, *forA, pos)
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		return usageErr("usage: vhwb attach [W] PATH|URL... [--copy] [--label L] [--for A]")
	}
	var out []store.Resource
	c.warnContinuity(s, s.Snapshot())
	for _, p := range pos {
		r := store.Resource{WorkID: workID, AssignmentID: assignID, Label: strings.Join(strings.Fields(*label), " "), AddedBy: c.actor(s, fallback), Source: s.Snapshot()}
		if strings.HasPrefix(p, "http://") || strings.HasPrefix(p, "https://") {
			r.Kind, r.Ref = "url", p
		} else {
			abs := c.abs(p)
			st, err := os.Stat(abs)
			if err != nil {
				return fmt.Errorf("%s: %w", p, err)
			}
			if st.IsDir() {
				return fmt.Errorf("%s is a directory; attach files", p)
			}
			r.Kind, r.Ref = "file", relTo(s.Workspace.Path, abs)
			if *cp {
				f, err := os.Open(abs)
				if err != nil {
					return err
				}
				r.SHA256, r.Size, err = s.Artifacts.Put(f)
				f.Close()
				if err != nil {
					return err
				}
				r.Kind = "artifact"
			} else if r.SHA256, r.Size, err = artifact.HashFile(abs); err != nil {
				return err
			}
		}
		if r, err = s.Store.AddResource(r); err != nil {
			return err
		}
		out = append(out, r)
	}
	return c.emit(out, func(w io.Writer) {
		for _, r := range out {
			how := "referenced in place"
			if r.Kind == "artifact" {
				how = "snapshot kept"
			} else if r.Kind == "url" {
				how = "link"
			}
			fmt.Fprintf(w, "%s  %s (%s, sha256 %s) on %s\n", r.ID, r.Ref, how, short(r.SHA256), r.WorkID)
		}
	})
}

// displayLimit bounds what show prints of an output by default; storage
// keeps up to maxCapture. Separate limits: reading a run must not mean
// putting all of it in someone's context.
const displayLimit = 64 << 10

type outPreview struct {
	text     string
	shown    string // byte ranges shown, e.g. "0:32768, 1048576:1081344"
	complete bool
}

// preview returns the whole output if it fits, else its first and last
// halves of limit, cut at UTF-8 boundaries, with a line saying what is not
// shown.
func preview(b []byte, limit int) outPreview {
	if len(b) <= limit {
		return outPreview{string(b), fmt.Sprintf("0:%d", len(b)), true}
	}
	h := utf8Cut(b, limit/2)
	t := len(b) - limit/2
	for t < len(b) && !utf8.RuneStart(b[t]) {
		t++
	}
	text := string(b[:h]) + fmt.Sprintf("\n[vhwb: %d bytes not shown here (bytes %d:%d)]\n", t-h, h, t) + string(b[t:])
	return outPreview{text, fmt.Sprintf("0:%d, %d:%d", h, t, len(b)), false}
}

func utf8Cut(b []byte, n int) int {
	for n > 0 && n < len(b) && !utf8.RuneStart(b[n]) {
		n--
	}
	return n
}

// parseRange reads FROM:TO over n bytes; empty ends mean the start or end,
// negative values count from the end.
func parseRange(r string, n int) (int, int, error) {
	a, b, ok := strings.Cut(r, ":")
	if !ok {
		return 0, 0, fmt.Errorf("--range wants FROM:TO, e.g. 0:4096 or -4096:")
	}
	conv := func(s string, def int) (int, error) {
		if s == "" {
			return def, nil
		}
		v, err := strconv.Atoi(s)
		if err != nil {
			return 0, fmt.Errorf("--range: %q is not a byte offset", s)
		}
		if v < 0 {
			v += n
		}
		return min(max(v, 0), n), nil
	}
	from, err := conv(a, 0)
	if err != nil {
		return 0, 0, err
	}
	to, err := conv(b, n)
	if err != nil {
		return 0, 0, err
	}
	if from > to {
		return 0, 0, fmt.Errorf("--range %s is empty", r)
	}
	return from, to, nil
}

// withheldErr: an independent participant asked for an earlier
// interpretation. Unlike a private note its existence is no secret (the
// package counts them), so this says why rather than "not found".
func withheldErr(id string, a store.Assignment) error {
	return &exitError{code: 1, err: fmt.Errorf("%s is withheld from you while %s (%s) is open: an independent %s should not start from earlier conclusions. Report first; the owner can show it to you", id, a.ID, a.Purpose, a.Purpose)}
}

func cmdShow(c *ctx, args []string) error {
	err := showItem(c, args)
	if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	// Ids share one sequence across kinds, so X5 may not exist because the
	// number went to R5. Say so — for records this caller may see.
	pos, _, perr := c.parse(append([]string{}, args...))
	if perr != nil || len(pos) != 1 || !isID(pos[0], "WARXFNC") {
		return err
	}
	id := store.NormID(pos[0])
	s, serr := c.session()
	if serr != nil {
		return err
	}
	owner := c.actor(s, "") == s.Config.Owner
	for _, k := range "WARXFNC" {
		if byte(k) == id[0] {
			continue
		}
		other := string(k) + id[1:]
		var found bool
		switch k {
		case 'W':
			_, e := s.Store.Work(other)
			found = e == nil
		case 'A':
			_, e := s.Store.Assignment(other)
			found = e == nil
		case 'R':
			_, e := s.Store.Result(other)
			found = e == nil
		case 'X':
			x, e := s.Store.Execution(other)
			found = e == nil && c.mayRead(s, x) == nil
		case 'F':
			_, e := s.Store.Resource(other)
			found = e == nil
		case 'N':
			x, e := s.Store.Entry(other)
			found = e == nil && (!x.Private || owner)
		case 'C':
			_, e := s.Store.Reconciliation(other)
			found = e == nil
		}
		if found {
			return fmt.Errorf("%w — the number %s belongs to %s: ids share one sequence across kinds, so gaps in one kind are normal (vhwb show %s)", err, id[1:], other, other)
		}
	}
	return err
}

func showItem(c *ctx, args []string) error {
	fs := c.flags("show")
	raw := fs.Bool("raw", false, "print only the content (package text, captured output, file bytes)")
	rng := fs.String("range", "", "for a run: print only bytes FROM:TO of its kept output (either may be empty; negative counts from the end)")
	current := fs.Bool("current", false, "with --raw: print a changed file as it is now")
	patch := fs.Bool("patch", false, "for an assignment: the uncommitted changes handed over with it (the files the sender chose; older assignments: the tracked diff kept then)")
	pos, _, err := c.parse(args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || !isID(pos[0], "WARXFNC") {
		return usageErr("usage: vhwb show ID   (W work, A assignment, R result, X execution, F material, N entry, C owner's reading of a result)")
	}
	id := store.NormID(pos[0])
	if id[0] == 'W' {
		return workShow(c, append([]string{id}, flagsBack(c)...))
	}
	s, err := c.session()
	if err != nil {
		return err
	}
	blob := func(sha, what string) ([]byte, error) {
		if sha == "" {
			return nil, fmt.Errorf("%s has no stored %s", id, what)
		}
		b, err := s.Artifacts.Read(sha)
		if errors.Is(err, artifact.ErrCorrupt) {
			return nil, fmt.Errorf("%s: its %s is corrupt in the artifact store (%s): %w; nothing printed", id, what, s.Artifacts.Dir, err)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: its %s is missing from the artifact store (%s): %w", id, what, s.Artifacts.Dir, err)
		}
		return b, nil
	}
	switch id[0] {
	case 'C':
		// A reading is shown with the result it judges, which lists it.
		rc, err := s.Store.Reconciliation(id)
		if err != nil {
			return err
		}
		back := flagsBack(c)
		if *raw {
			back = append(back, "--raw")
		}
		return showItem(c, append([]string{rc.ResultID}, back...))
	case 'A':
		a, err := s.Store.Assignment(id)
		if err != nil {
			return err
		}
		// Another participant's package carries the earlier conclusions
		// this one is not to start from.
		if mine, ok := independentOn(s, c.actor(s, ""), a.WorkID); ok && a.ID != mine.ID {
			return withheldErr(id, mine)
		}
		a.Source = c.scopeSource(s, a.Participant, a.Source)
		sha, what := a.PackageSHA, "context package"
		if *patch {
			sha, what = a.PatchSHA, "uncommitted-changes patch"
		}
		b, err := blob(sha, what)
		if err != nil {
			return err
		}
		// A patch kept before senders chose files begins with the sender's
		// git status: every uncommitted path, sent or not. It is shown as
		// stored, so only to the owner and the assignment's participant.
		if r := c.actor(s, ""); *patch && r != s.Config.Owner && r != a.Participant && bytes.HasPrefix(b, []byte("# git status --porcelain")) {
			return fmt.Errorf("%s's patch was kept before senders chose files and lists the sender's other uncommitted files; only the owner and %s read it", a.ID, a.Participant)
		}
		if *raw || *patch {
			_, err = c.out.Write(b)
			return err
		}
		// The package is what was handed over and stays so; what was recorded
		// since goes next to it.
		since := view.AssignmentSince(s.Store, a)
		actor := c.actor(s, "")
		_, indep := independentOn(s, actor, a.WorkID)
		since.About = view.RecordedAbout(s.Store, a.WorkID, a.ID, actor == s.Config.Owner, indep)
		since.Lines = append(since.Lines, view.AboutLines(since.About)...)
		return c.emit(map[string]any{"assignment": a, "package": string(b), "since": since}, func(w io.Writer) {
			fmt.Fprintf(w, "%s -> %s  %s  objective r%d  source %s  [%s]  by %s at %s\n", a.ID, a.Participant, a.Purpose, a.IntentRev, a.Source.Short(), a.Status, a.CreatedBy, a.CreatedAt)
			for _, l := range since.Lines {
				fmt.Fprintf(w, "since: %s\n", l)
			}
			for _, l := range since.Now {
				fmt.Fprintf(w, "now:   %s\n", l)
			}
			fmt.Fprintf(w, "\n--- the package that was handed over (as it was then) ---\n%s", b)
		})
	case 'R':
		r, err := s.Store.Result(id)
		if err != nil {
			return err
		}
		if a, ok := independentOn(s, c.actor(s, ""), r.WorkID); ok && r.AssignmentID != a.ID {
			return withheldErr(id, a)
		}
		if *raw {
			fmt.Fprintln(c.out, r.Body)
			return nil
		}
		// The owner's readings of it go with it: a package points here for
		// the full text, and the reading is part of what the result now is.
		recs, cur := view.Readings(s.Store, r)
		_, indep := independentOn(s, c.actor(s, ""), r.WorkID)
		later := view.Since{Lines: view.ResultLater(s.Store, r, c.actor(s, "") == s.Config.Owner, indep)}
		if later.Lines == nil {
			later.Lines = []string{}
		}
		if l := view.ResultNow(r, recs, cur); l != "" {
			later.Now = []string{l}
		}
		v := struct {
			store.Result
			Reconciliations []store.Reconciliation `json:"reconciliations"`
			Since           view.Since             `json:"since"`
		}{r, recs, later}
		v.Result.Source = c.scopeSource(s, r.Author, r.Source)
		return c.emit(v, func(w io.Writer) {
			fmt.Fprintf(w, "%s  [%s] by %s on %s at %s\nanswers objective r%d (objective was r%d when it arrived)\nsource %s (%s relative to the assignment)\n", r.ID, r.Status, r.Author, r.AssignmentID, r.CreatedAt, r.IntentRev, r.ReceivedIntentRev, r.Source.Short(), r.SourceRelation)
			if len(recs) == 0 {
				fmt.Fprintf(w, "owner's reading: none recorded (vhwb reconcile %s ...)\n", r.ID)
			}
			for _, rc := range recs {
				fmt.Fprintln(w, view.ReadingLine(rc, cur))
			}
			for _, l := range later.Now {
				fmt.Fprintln(w, "now:   "+l)
			}
			for _, l := range later.Lines {
				fmt.Fprintln(w, "since: "+l)
			}
			fmt.Fprintf(w, "\n%s\n", r.Body)
		})
	case 'X':
		e, err := s.Store.Execution(id)
		if err != nil {
			return err
		}
		if err := c.mayRead(s, e); err != nil {
			return err
		}
		var out []byte
		var outErr error
		if e.State == "finished" {
			out, outErr = blob(e.OutputSHA, "captured output")
		}
		if *rng != "" {
			if outErr != nil {
				return outErr
			}
			from, to, err := parseRange(*rng, len(out))
			if err != nil {
				return usageErr("%v", err)
			}
			_, err = c.out.Write(out[from:to])
			return err
		}
		if *raw {
			if outErr != nil {
				return outErr
			}
			_, err = c.out.Write(out)
			return err
		}
		arev := assignmentRev(s, e.AssignmentID)
		attr := view.Attribution(e.IntentRev, e.AssignmentID, arev)
		pv := preview(out, displayLimit)
		truncated := e.Truncated()
		readers := c.readersOf(s, e)
		readBy := []map[string]string{}
		for _, x := range readers {
			match := "stdin_from"
			if x.Candidate {
				match = "label_and_digest"
			}
			readBy = append(readBy, map[string]string{"id": x.ID, "work_id": x.WorkID, "criterion": x.Criterion, "outcome": x.Outcome(), "match": match})
		}
		since := c.runSince(s, e)
		e.Source = c.scopeSource(s, e.Actor, e.Source)
		v := map[string]any{"execution": e, "outcome": e.Outcome(), "output": pv.text, "output_shown": pv.shown, "output_complete": pv.complete, "output_truncated_when_captured": truncated, "assignment_objective_rev": arev, "attribution": attr, "read_by": readBy, "since": since}
		if outErr != nil {
			v["output_error"] = outErr.Error()
			v["output_complete"], v["output_shown"] = false, ""
		}
		if e.Private {
			v["private_try"] = sharedRun(s, e) == ""
		}
		return c.emit(v, func(w io.Writer) {
			fmt.Fprintf(w, "%s  %s\n  work      %s\n  command   %s\n  cwd       %s\n  by        %s, %s\n  source    %s\n  requested %s  started %s  finished %s\n", e.ID, e.Outcome(), e.WorkID, view.QuoteArgv(e.Argv), e.Cwd, e.Actor, attr, e.Source.Short(), e.RequestedAt, orDash(e.StartedAt), orDash(e.FinishedAt))
			if e.Private && sharedRun(s, e) == "" {
				fmt.Fprintf(w, "  private   your try: not handed to anyone (vhwb share %s)\n", e.ID)
			}
			if e.Criterion != "" {
				fmt.Fprintf(w, "  checks    %s\n", view.LineSafe(e.Criterion))
			}
			for _, in := range e.Inputs {
				fmt.Fprintf(w, "  input     %s\n", view.InputLabel(in))
			}
			for _, l := range since.Lines {
				fmt.Fprintf(w, "  since     %s\n", l)
			}
			for _, x := range readers {
				if x.Candidate {
					fmt.Fprintf(w, "  maybe to  %s on %s: %s; checks: %s (an older record: its input bears this run's label and output digest, so it may also be a file of that name)\n", x.ID, x.WorkID, x.Outcome(), view.ClipLine(orDash(x.Criterion), 120))
					continue
				}
				fmt.Fprintf(w, "  given to  %s on %s as stdin: %s; checks: %s\n", x.ID, x.WorkID, x.Outcome(), view.ClipLine(orDash(x.Criterion), 120))
			}
			switch {
			case outErr != nil:
				fmt.Fprintf(w, "\n%v\n", outErr)
			case e.State == "finished":
				kept := fmt.Sprintf("%d bytes kept, sha256 verified", len(out))
				if truncated {
					kept += "; TRUNCATED when captured: the middle was not kept (see the marker)"
					if sha, n, ok := e.Whole(); ok {
						kept += fmt.Sprintf("; the whole was %d bytes, sha256 %s", n, short(sha))
					}
				}
				fmt.Fprintf(w, "\n--- output (%s) ---\n", kept)
				if !pv.complete {
					fmt.Fprintf(w, "[showing bytes %s of %d; all of it: vhwb show %s --raw; a part: --range FROM:TO]\n", pv.shown, len(out), e.ID)
				}
				fmt.Fprint(w, pv.text)
			}
		})
	case 'F':
		r, err := s.Store.Resource(id)
		if err != nil {
			return err
		}
		state, content := view.OpenResource(s, r)
		elsewhere := view.ResourceElsewhere(s.Snapshot(), r)
		if *raw {
			switch state {
			case "missing":
				return fmt.Errorf("%s: %s is missing", id, r.Ref)
			case "corrupt":
				return fmt.Errorf("%s: the kept snapshot of %s is corrupt (its bytes no longer hash to %s); nothing printed", id, r.Ref, short(r.SHA256))
			case "unverified":
				return fmt.Errorf("%s is a link, not stored content: %s", id, r.Ref)
			case "changed":
				if !*current {
					where := ""
					if elsewhere != "" {
						where = fmt.Sprintf(" It was attached in %s; this checkout has a different file at that path.", elsewhere)
					}
					return fmt.Errorf("%s: %s has changed since it was attached (sha256 %s then); the bytes here are not the ones referenced.%s `vhwb show %s --raw --current` prints the file as it is now", id, r.Ref, short(r.SHA256), where, id)
				}
			}
			_, err = c.out.Write(content)
			return err
		}
		actor := c.actor(s, "")
		_, indep := independentOn(s, actor, r.WorkID)
		about := view.RecordedAbout(s.Store, r.WorkID, r.ID, actor == s.Config.Owner, indep)
		r.Source = c.scopeSource(s, r.AddedBy, r.Source)
		return c.emit(map[string]any{"resource": r, "state": state, "attached_in": elsewhere, "recorded_about": about}, func(w io.Writer) {
			fmt.Fprintf(w, "%s  %s %s  [%s]  %s\n  added by %s at %s, source then %s\n  sha256 %s (%d bytes)\n", r.ID, r.Kind, r.Ref, state, r.Label, r.AddedBy, r.CreatedAt, r.Source.Short(), r.SHA256, r.Size)
			for _, l := range view.AboutLines(about) {
				fmt.Fprintf(w, "  since: %s\n", l)
			}
			if elsewhere != "" {
				if state == "ok" {
					fmt.Fprintf(w, "  attached in %s, another checkout; the file at that path here holds the same bytes\n", elsewhere)
				} else {
					fmt.Fprintf(w, "  attached in %s, another checkout; the file at that path here may be a different file\n", elsewhere)
				}
			}
			switch state {
			case "missing":
				fmt.Fprintln(w, "\nThe referenced content is no longer there. The reference and its hash are kept.")
				if r.Kind == "file" && r.Source.Head != "" && !r.Source.Dirty {
					fmt.Fprintf(w, "If it was committed, it may be recoverable: git show %s:%s\n", short(r.Source.Head), r.Ref)
				}
			case "corrupt":
				fmt.Fprintf(w, "\nThe kept snapshot is corrupt: the bytes in the artifact store (%s) no longer hash to the recorded sha256. They are not shown. If you still have the original file, `vhwb attach --copy` it again to repair the store.\n", s.Artifacts.Dir)
			case "changed":
				fmt.Fprintf(w, "\nThe file has changed since it was attached; what follows is its CURRENT content, not the referenced bytes.\n\n%s", content)
			case "unverified":
			default:
				fmt.Fprintf(w, "\n%s", content)
			}
		})
	default:
		e, err := s.Store.Entry(id)
		if err != nil {
			return err
		}
		if a, ok := independentOn(s, c.actor(s, ""), e.WorkID); ok && (e.Kind == "hypothesis" || e.Kind == "proposal") && e.AssignmentID != a.ID {
			return withheldErr(id, a)
		}
		if e.Private && c.actor(s, "") != s.Config.Owner {
			// The same answer as for an id that does not exist: a refusal
			// would tell a participant that a private note is there.
			return fmt.Errorf("entry %s: %w", id, store.ErrNotFound)
		}
		if *raw {
			fmt.Fprintln(c.out, e.Body)
			return nil
		}
		// What was recorded later changes what it means: a package handed
		// over before a withdrawal still lists the correction, and points here.
		_, indep := independentOn(s, c.actor(s, ""), e.WorkID)
		later := view.LaterAbout(s.Store, e, c.actor(s, "") == s.Config.Owner, indep)
		v := struct {
			store.Entry
			Later view.EntryLater `json:"later"`
		}{e, later}
		return c.emit(v, func(w io.Writer) {
			fmt.Fprintf(w, "%s  %s by %s at %s (%s)\n", e.ID, e.Kind, e.Author, e.CreatedAt, entryAttribution(s, e))
			for _, l := range later.Lines() {
				fmt.Fprintln(w, l)
			}
			fmt.Fprintf(w, "\n%s\n", e.Body)
		})
	}
}

// flagsBack re-creates the common flags for delegating to another command.
func flagsBack(c *ctx) []string {
	var out []string
	if c.json {
		out = append(out, "--json")
	}
	if c.as != "" {
		out = append(out, "--as", c.as)
	}
	if c.dir != "" {
		out = append(out, "-C", c.dir)
	}
	return out
}

var _ = gitx.Available

// assignmentRev is the objective revision an assignment was issued under, 0 if unknown.
func assignmentRev(s *workspace.Session, id string) int {
	if id == "" {
		return 0
	}
	a, err := s.Store.Assignment(id)
	if err != nil {
		return 0
	}
	return a.IntentRev
}

func entryAttribution(s *workspace.Session, e store.Entry) string {
	return view.Attribution(e.IntentRev, e.AssignmentID, assignmentRev(s, e.AssignmentID))
}

// runSince reads the run as work show does (the same withholding for an
// independent participant) and keeps what bears on it now.
func (c *ctx) runSince(s *workspace.Session, e store.Execution) view.Since {
	actor := c.actor(s, "")
	o, err := view.Build(s, e.WorkID, actor == s.Config.Owner)
	if err != nil {
		return view.Since{Lines: []string{}}
	}
	if actor != s.Config.Owner {
		o.ScopeSources(actor)
	}
	if a, ok := independentOn(s, actor, e.WorkID); ok {
		o.WithholdInterpretations(a.ID)
	}
	return o.RunSince(e.ID)
}

// scopeSource is a record's source as the caller may read it: the names of
// uncommitted files only for the owner and for whoever recorded it.
func (c *ctx) scopeSource(s *workspace.Session, by string, src gitx.Snapshot) gitx.Snapshot {
	if a := c.actor(s, ""); a != s.Config.Owner && a != by {
		return src.WithoutFiles()
	}
	return src
}
