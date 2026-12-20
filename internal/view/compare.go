package view

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"

	"github.com/vhqtvn/vh-workbench/internal/gitx"
	"github.com/vhqtvn/vh-workbench/internal/store"
)

// A comparison of two recorded runs lists, aspect by aspect, what is the
// same, what differs and what was never recorded. It infers nothing: a
// difference in input next to a difference in output is two differences,
// not a cause and its effect, and exit 0 is the command's exit status, not
// the objective met.

// Aspect is one dimension along which two runs are compared.
type Aspect struct {
	Name   string `json:"name"`
	Status string `json:"status"` // same | different | unknown
	A      string `json:"a"`
	B      string `json:"b"`
	Note   string `json:"note,omitempty"`
}

// RunSide is what is known about one run, as read now.
type RunSide struct {
	Exec        store.Execution
	Work        store.Work
	Objective   store.Intent // the revision the run bears on (its assignment's, if any)
	CurrentRev  int          // of its work item, now
	Assignment  *store.Assignment
	Output      []byte // nil unless verified
	OutputState string // verified | corrupt | missing | none (not finished)
	Judgments   []store.Entry
	Rejudged    []store.Reader // later runs, on any work item, given this run's output (or that may have been)
}

// Comparison is the result: aspects in a fixed order, then the output.
type Comparison struct {
	A          string   `json:"a"`
	B          string   `json:"b"`
	Aspects    []Aspect `json:"aspects"`
	Same       []string `json:"same"`
	Different  []string `json:"different"`
	Unknown    []string `json:"unknown"`
	OutputDiff []string `json:"output_diff,omitempty"`
	// OutputDiffOf says what the diff is of: "output" or "kept part".
	OutputDiffOf string `json:"output_diff_of,omitempty"`
	// DiffOmitted: differing lines not shown because of the budget.
	DiffOmitted int               `json:"output_diff_omitted_lines,omitempty"`
	NotRecorded []string          `json:"not_recorded"`
	Judgments   map[string][]Item `json:"judgments"`
	Limits      []string          `json:"limits"`
	// Next: commands to go on from here, with their destination named.
	Next []string `json:"next,omitempty"`
}

// Item is a short reference to a record bearing on one of the runs.
type Item struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// CompareRuns compares two runs. changed lists the paths Git lists as changed
// between their sources (known false: could not be determined). budget
// bounds the bytes of output diff shown.
//
// Every status is decided from the recorded values (argv as a list,
// identifiers, digests), never from the text shown for them: labels may
// collapse what differs ("under r1" of two work items) or split what is the
// same (two branch names for one commit).
func CompareRuns(a, b RunSide, changed []string, changedKnown bool, budget int) Comparison {
	c := Comparison{A: a.Exec.ID, B: b.Exec.ID, Same: []string{}, Different: []string{}, Unknown: []string{}, Judgments: map[string][]Item{}}
	put := func(name, status, va, vb, note string) {
		c.Aspects = append(c.Aspects, Aspect{name, status, LineSafe(va), LineSafe(vb), note})
	}
	eq := func(same bool) string {
		if same {
			return "same"
		}
		return "different"
	}
	ea, eb := a.Exec, b.Exec

	put("command", eq(equalStrings(ea.Argv, eb.Argv)), QuoteArgv(ea.Argv), QuoteArgv(eb.Argv), "each argument as given; what a default or the program itself does with them is not seen")
	put("directory", eq(ea.Cwd == eb.Cwd), ea.Cwd, eb.Cwd, "")

	switch {
	case len(ea.Inputs) == 0 && len(eb.Inputs) == 0:
		put("inputs", "unknown", "not recorded", "not recorded", "no --input was given: files the command read are not known")
	case len(ea.Inputs) == 0 || len(eb.Inputs) == 0:
		put("inputs", "unknown", inputs(ea), inputs(eb), "recorded for one run only")
	default:
		note := "the path (or run) and sha256 of each input"
		if partial(ea) || partial(eb) {
			note += "; a PARTIAL input lacks bytes its run wrote"
		}
		put("inputs", eq(equalInputs(ea.Inputs, eb.Inputs)), inputs(ea), inputs(eb), note)
	}

	sa, sb := ea.Source, eb.Source
	switch {
	case !sa.Git || !sb.Git:
		put("source", "unknown", sa.Short(), sb.Short(), "not in git: the source content is not known")
	case sa.SameSource(sb):
		note := "same commit and the same uncommitted changes"
		if sa.Root != sb.Root {
			note += fmt.Sprintf("; run in different checkouts (%s, %s)", sa.Root, sb.Root)
		}
		put("source", "same", sourceDesc(sa), sourceDesc(sb), note)
	default:
		note := "paths Git lists as changed: unknown"
		if sa.FilesWithheld || sb.FilesWithheld {
			note = "paths Git lists as changed: not shown to you (the uncommitted file names of a run someone else made stay with them)"
		}
		if changedKnown {
			note = "paths Git lists as changed: " + Paths(changed, true, 20)
		}
		if sa.Root != sb.Root {
			note += fmt.Sprintf("; run in different checkouts (%s, %s)", sa.Root, sb.Root)
		}
		put("source", "different", sourceDesc(sa), sourceDesc(sb), note)
	}
	if sa.Git && sb.Git {
		put("branch", eq(sa.Branch == sb.Branch), orDetached(sa.Branch), orDetached(sb.Branch), "a label at the time of the run; what ran is the source above")
	}

	put("criterion", eq(ea.Criterion == eb.Criterion), orNone(ea.Criterion), orNone(eb.Criterion), "what the person running it said a zero exit would show")

	put("work", eq(ea.WorkID == eb.WorkID), workDesc(a), workDesc(b), "")
	switch {
	case ea.WorkID == eb.WorkID:
		put("objective", eq(a.Objective.Rev == b.Objective.Rev), objDesc(a), objDesc(b), "the revision each run bears on")
	case a.Objective.Text == "" || b.Objective.Text == "":
		put("objective", "unknown", objDesc(a), objDesc(b), "the objective of one run could not be read")
	default:
		note := "two work items; their objective texts are compared"
		if a.Objective.Text == b.Objective.Text {
			note = "two work items with the same objective text"
		}
		put("objective", eq(a.Objective.Text == b.Objective.Text), objDesc(a), objDesc(b), note)
	}
	put("assignment", eq(ea.AssignmentID == eb.AssignmentID), assignDesc(a), assignDesc(b), "")
	put("by", eq(ea.Actor == eb.Actor), ea.Actor, eb.Actor, "")
	put("outcome", eq(sameOutcome(ea, eb)), ea.Outcome(), eb.Outcome(), "an exit status, not a verdict on the objective")

	c.compareOutput(a, b, budget)

	for _, as := range c.Aspects {
		switch as.Status {
		case "same":
			c.Same = append(c.Same, as.Name)
		case "different":
			c.Different = append(c.Different, as.Name)
		default:
			c.Unknown = append(c.Unknown, as.Name)
		}
	}
	c.NotRecorded = []string{"environment variables", "versions of the tools the command used", "files read that were not given with --input", "machine and time-dependent state"}
	for _, s := range []RunSide{a, b} {
		var items []Item
		for _, e := range s.Judgments {
			items = append(items, Item{e.ID, fmt.Sprintf("%s by %s: %s", e.Kind, e.Author, clip(e.Body, 160))})
		}
		for _, x := range s.Rejudged {
			how := "was given its output as stdin"
			if x.Candidate {
				how = "may have been given its output (older record: label and digest only; may be a file of that name)"
			}
			items = append(items, Item{x.ID, fmt.Sprintf("%s on %s: `%s` → %s; checks: %s", how, x.WorkID, ClipLine(QuoteArgv(x.Argv), 80), x.Outcome(), LineSafe(orNone(x.Criterion)))})
		}
		c.Judgments[s.Exec.ID] = append([]Item{}, items...)
	}
	c.Limits = []string{
		"Differences are listed, not explained: vhwb does not say which difference caused another.",
		"A same command with the same exit status can still have measured different things; read the output.",
		"Exit 0 means the command exited 0. Whether that meets the objective is a judgment.",
	}
	return c
}

// compareOutput decides the output aspect from the whole output, and shows
// the lines that differ in what was kept. When a run dropped part of its
// output and no digest of the whole was recorded, the whole is unknown,
// whatever the kept parts look like.
func (c *Comparison) compareOutput(a, b RunSide, budget int) {
	ea, eb := a.Exec, b.Exec
	oa, ob := outputDesc(a), outputDesc(b)
	if a.OutputState != "verified" || b.OutputState != "verified" {
		c.Aspects = append(c.Aspects, Aspect{"output", "unknown", oa, ob, "only verified output is compared"})
		return
	}
	keptSame := ea.OutputSHA == eb.OutputSHA
	wa, na, ka := ea.Whole()
	wb, nb, kb := eb.Whole()
	var st, note string
	switch {
	case !ka || !kb:
		st = "unknown"
		var who []string
		for _, e := range []store.Execution{ea, eb} {
			if _, _, k := e.Whole(); !k {
				who = append(who, e.ID)
			}
		}
		note = strings.Join(who, " and ") + ": truncated when captured, before vhwb recorded a digest of the whole output; the part not kept is unknown"
		if keptSame {
			note += "; the kept parts are identical"
		}
	case wa == wb && na == nb:
		st, note = "same", "byte for byte"
		if ea.Truncated() || eb.Truncated() {
			note = "by the digest of the whole output recorded at capture; only part of it is kept"
		}
	default:
		st = "different"
		if keptSame {
			note = "the kept parts are identical: the outputs differ in the part not kept"
		} else if ea.Truncated() || eb.Truncated() {
			note = "lines below are from the kept parts only"
		}
	}
	c.Aspects = append(c.Aspects, Aspect{"output", st, LineSafe(oa), LineSafe(ob), note})
	if !keptSame {
		c.OutputDiffOf = "output"
		if ea.Truncated() || eb.Truncated() {
			c.OutputDiffOf = "kept part"
		}
		c.OutputDiff, c.DiffOmitted = lineDiff(a.Output, b.Output, ea.ID, eb.ID, budget)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func equalInputs(a, b []store.Input) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		// A run's stored output is identified by the run, a file by its
		// path; the digest decides the bytes either way.
		x, y := a[i], b[i]
		if x.FromRun != y.FromRun || (x.FromRun == "" && x.Path != y.Path) || x.SHA256 != y.SHA256 {
			return false
		}
	}
	return true
}

func partial(e store.Execution) bool {
	for _, in := range e.Inputs {
		if in.Partial {
			return true
		}
	}
	return false
}

func sameOutcome(a, b store.Execution) bool {
	if a.State != b.State {
		return false
	}
	if a.ExitCode == nil || b.ExitCode == nil {
		return a.ExitCode == nil && b.ExitCode == nil
	}
	return *a.ExitCode == *b.ExitCode
}

func sourceDesc(s gitx.Snapshot) string {
	if !s.Git {
		return "no git"
	}
	h := s.Head
	if h == "" {
		h = "(no commits)"
	} else if len(h) > 10 {
		h = h[:10]
	}
	if s.Dirty {
		h += " + uncommitted " + short(s.DirtyHash)
	}
	return h
}

func orDetached(b string) string {
	if b == "" {
		return "(detached)"
	}
	return b
}

func workDesc(s RunSide) string {
	d := s.Exec.WorkID
	if s.Work.Title != "" {
		d += " " + OneLine(clip(s.Work.Title, 80))
	}
	if s.Work.Status == "closed" {
		d += " (closed)"
	}
	return d
}

func objDesc(s RunSide) string {
	if s.Objective.Rev == 0 {
		return fmt.Sprintf("%s r? (not readable)", s.Exec.WorkID)
	}
	d := fmt.Sprintf("%s r%d", s.Exec.WorkID, s.Objective.Rev)
	if s.CurrentRev != 0 && s.CurrentRev != s.Objective.Rev {
		d += fmt.Sprintf(" (current: r%d)", s.CurrentRev)
	}
	return d + ": " + OneLine(clip(s.Objective.Text, 120))
}

func assignDesc(s RunSide) string {
	if s.Exec.AssignmentID == "" {
		return "(none)"
	}
	if s.Assignment == nil {
		return s.Exec.AssignmentID
	}
	return fmt.Sprintf("%s (%s, %s)", s.Exec.AssignmentID, s.Assignment.Participant, s.Assignment.Purpose)
}

// QuoteArgv shows a command so that each argument can be told apart: an
// argument with spaces, quotes or control characters is quoted, and
// control characters are escaped, so the text stays on one line without
// merging or splitting arguments.
func isControl(r rune) bool { return r < 0x20 || r == 0x7f || r == 0x85 || r == 0x2028 || r == 0x2029 }

// LineSafe keeps s on one line without changing what it says: text with a
// line break or other control character is shown quoted with escapes;
// anything else, spaces included, is left as it is.
func LineSafe(s string) string {
	if strings.IndexFunc(s, isControl) >= 0 {
		return strconv.Quote(s)
	}
	return s
}

// ClipLine shortens one-line text to n runes without touching its spacing.
func ClipLine(s string, n int) string {
	r := []rune(LineSafe(s))
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return string(r)
}

func QuoteArgv(argv []string) string {
	q := make([]string, len(argv))
	for i, a := range argv {
		switch {
		case strings.IndexFunc(a, isControl) >= 0:
			a = strconv.Quote(a) // escapes shown as text, e.g. "a\nb"
		case a == "" || strings.ContainsAny(a, " '\"\\$`;&|<>()*?[]#~!{}"):
			a = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
		q[i] = a
	}
	return strings.Join(q, " ")
}

func inputs(e store.Execution) string {
	var l []string
	for _, in := range e.Inputs {
		l = append(l, InputLabel(in))
	}
	return strings.Join(l, ", ")
}

// InputLabel describes one input on one line: a file by path and digest,
// the stored output of a run by its id, and whether that was partial.
func InputLabel(in store.Input) string {
	if in.FromRun == "" {
		return fmt.Sprintf("%s sha256:%s", OneLine(in.Path), short(in.SHA256))
	}
	if in.Recognised {
		d := fmt.Sprintf("%s sha256:%s (%d bytes): an older record; label and digest match %s's stored output, but it may also be a file of that name", OneLine(in.Path), short(in.SHA256), in.Size, in.FromRun)
		if in.Partial {
			d += fmt.Sprintf("; if it was that output, %s's output had been truncated when captured and only the kept part was given", in.FromRun)
		}
		return d
	}
	d := fmt.Sprintf("%s stored output given as stdin, sha256:%s (%d bytes)", in.FromRun, short(in.SHA256), in.Size)
	if in.Partial {
		n := "an unknown number of"
		if in.Omitted > 0 {
			n = fmt.Sprintf("%d", in.Omitted)
		}
		d += fmt.Sprintf(", PARTIAL: %s bytes %s wrote were not kept and were never given to this command; its stdin had vhwb's marker line in their place", n, in.FromRun)
	}
	return d
}

func orNone(s string) string {
	if s == "" {
		return "(none stated)"
	}
	return s
}

func outputDesc(s RunSide) string {
	switch s.OutputState {
	case "verified":
		e := s.Exec
		if !e.Truncated() {
			return fmt.Sprintf("%d bytes, sha256:%s, verified", len(s.Output), short(e.OutputSHA))
		}
		kept := fmt.Sprintf("TRUNCATED when captured: its first and last %d bytes are kept, with vhwb's marker between (%d bytes stored, verified)", store.CaptureLimit/2, len(s.Output))
		if sha, n, ok := e.Whole(); ok {
			return fmt.Sprintf("%d bytes written, sha256:%s (recorded at capture); %s", n, short(sha), kept)
		}
		return kept + "; the whole is unknown (recorded before vhwb kept its digest)"
	case "none":
		return "none (" + s.Exec.Outcome() + ")"
	}
	return strings.ToUpper(s.OutputState)
}

// OneLine collapses whitespace so participant text stays on one line.
func OneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// lineDiff lists differing lines as "-X2:n text" / "+X9:n text", bounded by
// budget bytes (0: all). Lines common to the start and the end are skipped
// without splitting them; a small differing middle gets a longest-common-
// subsequence alignment; a large one lists X2's lines, then X9's, and stops
// building lines once the budget is spent, so memory stays near the size of
// the two outputs. It returns the lines and how many were not shown.
func lineDiff(a, b []byte, nameA, nameB string, budget int) ([]string, int) {
	// Common leading lines.
	pre, off := 0, 0
	for off < len(a) && off < len(b) {
		ia, ib := lineEnd(a, off), lineEnd(b, off)
		if ia != ib || !bytes.Equal(a[off:ia], b[off:ib]) {
			break
		}
		pre++
		off = ia
	}
	// Common trailing lines, not overlapping the leading ones.
	ea, eb := len(a), len(b)
	for ea > off && eb > off {
		sa, sb := lineStart(a, ea, off), lineStart(b, eb, off)
		if !bytes.Equal(a[sa:ea], b[sb:eb]) {
			break
		}
		ea, eb = sa, sb
	}
	ma, mb := a[off:ea], b[off:eb]
	na, nb := countLines(ma), countLines(mb)

	var out []string
	used, shown := 0, 0
	add := func(sign byte, side string, n int, text []byte) bool {
		line := fmt.Sprintf("%c%s:%d %s", sign, side, n, clipBytes(string(bytes.TrimSuffix(text, []byte("\n"))), 300))
		if budget > 0 && used+len(line)+1 > budget {
			return false
		}
		used += len(line) + 1
		out = append(out, line)
		shown++
		return true
	}
	// The alignment table is (na+1)*(nb+1): only small middles get one. A
	// bound on each side also keeps an empty side against a long one out.
	if na <= 1<<12 && nb <= 1<<12 && (na+1)*(nb+1) <= 1<<21 {
		la, lb := splitLines(string(ma)), splitLines(string(mb))
		w := len(lb) + 1
		t := make([]int32, (len(la)+1)*w)
		for i := len(la) - 1; i >= 0; i-- {
			for j := len(lb) - 1; j >= 0; j-- {
				if la[i] == lb[j] {
					t[i*w+j] = t[(i+1)*w+j+1] + 1
				} else if t[(i+1)*w+j] >= t[i*w+j+1] {
					t[i*w+j] = t[(i+1)*w+j]
				} else {
					t[i*w+j] = t[i*w+j+1]
				}
			}
		}
		total := 0
		i, j := 0, 0
		full := false
		for i < len(la) || j < len(lb) {
			switch {
			case i < len(la) && j < len(lb) && la[i] == lb[j]:
				i, j = i+1, j+1
				continue
			case j >= len(lb) || (i < len(la) && t[(i+1)*w+j] >= t[i*w+j+1]):
				if !full && !add('-', nameA, pre+i+1, []byte(la[i])) {
					full = true
				}
				i++
			default:
				if !full && !add('+', nameB, pre+j+1, []byte(lb[j])) {
					full = true
				}
				j++
			}
			total++
		}
		return out, total - shown
	}
	for _, side := range []struct {
		sign byte
		name string
		m    []byte
	}{{'-', nameA, ma}, {'+', nameB, mb}} {
		for k, o := 0, 0; o < len(side.m); k++ {
			e := lineEnd(side.m, o)
			if !add(side.sign, side.name, pre+k+1, side.m[o:e]) {
				return out, na + nb - shown
			}
			o = e
		}
	}
	return out, 0
}

// lineEnd returns the index just after the line starting at off (after its
// newline, or the end of b).
func lineEnd(b []byte, off int) int {
	if i := bytes.IndexByte(b[off:], '\n'); i >= 0 {
		return off + i + 1
	}
	return len(b)
}

// lineStart returns where the last line ending at end begins, not before min.
func lineStart(b []byte, end, min int) int {
	i := end - 1
	if i >= min && b[i] == '\n' {
		i--
	}
	for i >= min && b[i] != '\n' {
		i--
	}
	return i + 1
}

func countLines(b []byte) int {
	n := bytes.Count(b, []byte("\n"))
	if len(b) > 0 && b[len(b)-1] != '\n' {
		n++
	}
	return n
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

func clipBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && cut < len(s) && s[cut]&0xC0 == 0x80 {
		cut--
	}
	return s[:cut] + "…"
}
