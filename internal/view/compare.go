package view

import (
	"fmt"
	"strings"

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

// RunSide is what is known about one run's output, as read now.
type RunSide struct {
	Exec        store.Execution
	Attribution string
	Output      []byte // nil unless verified
	OutputState string // verified | corrupt | missing | none (not finished)
	Truncated   bool   // the run's output exceeded what was kept
	Judgments   []store.Entry
	Rejudged    []store.Execution // later runs that read this run's output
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
	// DiffOmitted: differing lines not shown because of the budget.
	DiffOmitted int               `json:"output_diff_omitted_lines,omitempty"`
	NotRecorded []string          `json:"not_recorded"`
	Judgments   map[string][]Item `json:"judgments"`
	Limits      []string          `json:"limits"`
}

// Item is a short reference to a record bearing on one of the runs.
type Item struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// CompareRuns compares two runs. changed lists the files that differ
// between their sources (known false: could not be determined). budget
// bounds the bytes of output diff shown.
func CompareRuns(a, b RunSide, changed []string, changedKnown bool, budget int) Comparison {
	c := Comparison{A: a.Exec.ID, B: b.Exec.ID, Same: []string{}, Different: []string{}, Unknown: []string{}, Judgments: map[string][]Item{}}
	add := func(name, va, vb, note string) {
		st := "same"
		if va != vb {
			st = "different"
		}
		c.Aspects = append(c.Aspects, Aspect{name, st, va, vb, note})
	}
	unknown := func(name, va, vb, note string) {
		c.Aspects = append(c.Aspects, Aspect{name, "unknown", va, vb, note})
	}
	ea, eb := a.Exec, b.Exec

	add("command", quoteArgv(ea.Argv), quoteArgv(eb.Argv), "the words given; what a default or the program itself does with them is not seen")
	add("directory", ea.Cwd, eb.Cwd, "")

	ia, ib := inputs(ea), inputs(eb)
	switch {
	case len(ea.Inputs) == 0 && len(eb.Inputs) == 0:
		unknown("inputs", "not recorded", "not recorded", "no --input was given: files the command read are not known")
	case len(ea.Inputs) == 0 || len(eb.Inputs) == 0:
		unknown("inputs", ia, ib, "recorded for one run only")
	default:
		add("inputs", ia, ib, "path and sha256 of each --input")
	}

	sa, sb := ea.Source, eb.Source
	switch {
	case !sa.Git || !sb.Git:
		unknown("source", sa.Short(), sb.Short(), "not in git: the source content is not known")
	case sa.SameSource(sb):
		add("source", sa.Short(), sb.Short(), "")
	default:
		note := "files that differ: unknown"
		if changedKnown {
			note = "files that differ: " + Paths(changed, true, 20)
		}
		if sa.Root != sb.Root {
			note += fmt.Sprintf("; run in different checkouts (%s, %s)", sa.Root, sb.Root)
		}
		c.Aspects = append(c.Aspects, Aspect{"source", "different", sa.Short(), sb.Short(), note})
	}

	add("criterion", orNone(ea.Criterion), orNone(eb.Criterion), "what the person running it said a zero exit would show")
	add("objective", a.Attribution, b.Attribution, "")
	add("by", ea.Actor, eb.Actor, "")
	add("outcome", ea.Outcome(), eb.Outcome(), "an exit status, not a verdict on the objective")

	oa, ob := outputDesc(a), outputDesc(b)
	switch {
	case a.OutputState != "verified" || b.OutputState != "verified":
		unknown("output", oa, ob, "only verified output is compared")
	case ea.OutputSHA == eb.OutputSHA:
		add("output", oa, ob, "byte for byte")
	default:
		note := ""
		if a.Truncated || b.Truncated {
			note = "only the kept part is compared"
		}
		c.Aspects = append(c.Aspects, Aspect{"output", "different", oa, ob, note})
		c.OutputDiff, c.DiffOmitted = lineDiff(string(a.Output), string(b.Output), ea.ID, eb.ID, budget)
	}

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
			items = append(items, Item{x.ID, fmt.Sprintf("re-read its output: `%s` → %s; checks: %s", clip(strings.Join(x.Argv, " "), 80), x.Outcome(), orNone(x.Criterion))})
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

func quoteArgv(argv []string) string {
	q := make([]string, len(argv))
	for i, a := range argv {
		if a == "" || strings.ContainsAny(a, " \t\n'\"\\$`") {
			a = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
		q[i] = a
	}
	return OneLine(strings.Join(q, " "))
}

func inputs(e store.Execution) string {
	var l []string
	for _, in := range e.Inputs {
		l = append(l, fmt.Sprintf("%s sha256:%s", in.Path, short(in.SHA256)))
	}
	return strings.Join(l, ", ")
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
		d := fmt.Sprintf("%d bytes, sha256:%s, verified", len(s.Output), short(s.Exec.OutputSHA))
		if s.Truncated {
			d += ", TRUNCATED when captured"
		}
		return d
	case "none":
		return "none (" + s.Exec.Outcome() + ")"
	}
	return strings.ToUpper(s.OutputState)
}

// OneLine collapses whitespace so participant text stays on one line.
func OneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// lineDiff lists differing lines as "-X2:n text" / "+X9:n text", bounded by
// budget bytes. Small outputs get a longest-common-subsequence alignment;
// large ones are trimmed to the region between a common head and tail.
func lineDiff(a, b, nameA, nameB string, budget int) ([]string, int) {
	la, lb := splitLines(a), splitLines(b)
	pre := 0
	for pre < len(la) && pre < len(lb) && la[pre] == lb[pre] {
		pre++
	}
	suf := 0
	for suf < len(la)-pre && suf < len(lb)-pre && la[len(la)-1-suf] == lb[len(lb)-1-suf] {
		suf++
	}
	ma, mb := la[pre:len(la)-suf], lb[pre:len(lb)-suf]
	type op struct {
		sign byte
		n    int
		text string
	}
	var ops []op
	if len(ma)*len(mb) <= 1<<21 {
		// LCS table over the differing middle.
		w := len(mb) + 1
		t := make([]int32, (len(ma)+1)*w)
		for i := len(ma) - 1; i >= 0; i-- {
			for j := len(mb) - 1; j >= 0; j-- {
				if ma[i] == mb[j] {
					t[i*w+j] = t[(i+1)*w+j+1] + 1
				} else if t[(i+1)*w+j] >= t[i*w+j+1] {
					t[i*w+j] = t[(i+1)*w+j]
				} else {
					t[i*w+j] = t[i*w+j+1]
				}
			}
		}
		i, j := 0, 0
		for i < len(ma) || j < len(mb) {
			switch {
			case i < len(ma) && j < len(mb) && ma[i] == mb[j]:
				i, j = i+1, j+1
			case j >= len(mb) || (i < len(ma) && t[(i+1)*w+j] >= t[i*w+j+1]):
				ops = append(ops, op{'-', pre + i + 1, ma[i]})
				i++
			default:
				ops = append(ops, op{'+', pre + j + 1, mb[j]})
				j++
			}
		}
	} else {
		for i, l := range ma {
			ops = append(ops, op{'-', pre + i + 1, l})
		}
		for j, l := range mb {
			ops = append(ops, op{'+', pre + j + 1, l})
		}
	}
	var out []string
	used := 0
	for k, o := range ops {
		side := nameA
		if o.sign == '+' {
			side = nameB
		}
		line := fmt.Sprintf("%c%s:%d %s", o.sign, side, o.n, clipBytes(o.text, 300))
		if budget > 0 && used+len(line)+1 > budget {
			return out, len(ops) - k
		}
		used += len(line) + 1
		out = append(out, line)
	}
	return out, 0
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
