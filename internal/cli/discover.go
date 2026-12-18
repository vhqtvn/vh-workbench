package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"

	vhworkbench "github.com/vhqtvn/vh-workbench"
	"github.com/vhqtvn/vh-workbench/internal/agentkit"
	"github.com/vhqtvn/vh-workbench/internal/discover"
	"github.com/vhqtvn/vh-workbench/internal/handoff"
	"github.com/vhqtvn/vh-workbench/internal/home"
	"github.com/vhqtvn/vh-workbench/internal/store"
	"github.com/vhqtvn/vh-workbench/internal/view"
	"github.com/vhqtvn/vh-workbench/internal/workspace"
)

// Discovery: guide, find, docs, help. Everything they show is read from the
// command table, the commands' own flag sets, the embedded documents and the
// skill; nothing is registered twice.

type flagInfo struct {
	Name    string `json:"name"`
	Default string `json:"default,omitempty"`
	Usage   string `json:"usage"`
}

type cmdInfo struct {
	Name     string     `json:"name"` // "work create" for a subcommand
	Usage    string     `json:"usage"`
	Summary  string     `json:"summary"`
	About    string     `json:"about,omitempty"`
	Flags    []flagInfo `json:"flags"`
	Subs     []string   `json:"subcommands,omitempty"`
	Examples []string   `json:"examples,omitempty"`
	See      []string   `json:"see,omitempty"`
}

// commonFlags are accepted by every command.
var commonFlags = map[string]bool{"json": true, "as": true, "C": true}

// flagsOf runs a command with -h against a home that does not exist and
// reads back the flag set it built. Every command parses its flags before
// opening anything, which a test checks for all of them.
func flagsOf(cmd command, sub string) []flagInfo {
	c := &ctx{stdin: strings.NewReader(""), out: io.Discard, errw: io.Discard, home: home.Home{Root: "/nonexistent/vhwb-discovery"}}
	args := []string{"-h"}
	if sub != "" {
		args = []string{sub, "-h"}
	}
	func() {
		defer func() { recover() }()
		cmd.run(c, args)
	}()
	out := []flagInfo{}
	if c.fs == nil {
		return out
	}
	c.fs.VisitAll(func(f *flag.Flag) {
		if !commonFlags[f.Name] {
			d := f.DefValue
			if d == "false" || d == "0" {
				d = ""
			}
			out = append(out, flagInfo{Name: f.Name, Default: d, Usage: f.Usage})
		}
	})
	return out
}

func lookup(name string) (command, bool) {
	for _, c := range commands {
		if c.name == name {
			return c, true
		}
	}
	return command{}, false
}

func info(cmd command, sub string) cmdInfo {
	ci := cmdInfo{Name: cmd.name, Usage: "vhwb " + cmd.name + " " + cmd.args, Summary: cmd.summary, About: cmd.about,
		Flags: flagsOf(cmd, sub), Subs: cmd.subs, Examples: cmd.examples, See: cmd.see}
	if sub != "" {
		ci.Name, ci.Usage, ci.Subs = cmd.name+" "+sub, "vhwb "+cmd.name+" "+sub, nil
		var ex []string
		for _, e := range cmd.examples {
			if strings.HasPrefix(e, "vhwb "+cmd.name+" "+sub) {
				ex = append(ex, e)
			}
		}
		ci.Examples = ex
	}
	ci.Usage = strings.TrimSpace(ci.Usage)
	return ci
}

func allInfo() []cmdInfo {
	var out []cmdInfo
	for _, c := range commands {
		if c.hidden {
			continue
		}
		out = append(out, info(c, ""))
	}
	return out
}

// document is one embedded text: a file of docs/, the README, the skill or
// the worked example.
type document struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"` // doc | skill | example
	Title string `json:"title"`
	text  string
}

var discoveryCommand = map[string]bool{"guide": true, "find": true, "docs": true, "help": true}

func documents() []document {
	var out []document
	fs.WalkDir(vhworkbench.Docs, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, _ := vhworkbench.Docs.ReadFile(p)
		name, kind := strings.TrimSuffix(path.Base(p), ".md"), "doc"
		switch {
		case p == "README.md":
			name = "readme"
		case strings.HasPrefix(p, "examples/"):
			name, kind = "example", "example"
		}
		out = append(out, document{Name: name, Kind: kind, Title: title(string(b), p), text: string(b)})
		return nil
	})
	skill := agentkit.Skill
	if strings.HasPrefix(skill, "---\n") { // frontmatter is for the agent runtime
		if i := strings.Index(skill[4:], "\n---\n"); i >= 0 {
			skill = skill[4+i+5:]
		}
	}
	out = append(out, document{Name: "skill", Kind: "skill", Title: "The instructions agents are given (vhwb agent show)", text: skill})
	return out
}

func title(text, fallback string) string {
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(l, "# ") {
			return strings.TrimPrefix(l, "# ")
		}
	}
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(l, "# ") || strings.HasPrefix(l, "#!") || strings.TrimSpace(l) == "" {
			continue
		}
		return strings.TrimSpace(strings.TrimLeft(l, "# "))
	}
	return fallback
}

func sections(d document) []discover.Section {
	if d.Kind == "example" {
		return []discover.Section{{Doc: d.Name, Heading: d.Title, Body: d.text}}
	}
	return discover.Sections(d.Name, d.text)
}

func docRef(d, anchor string) string {
	if anchor == "" {
		return d
	}
	return d + "#" + anchor
}

// capabilityItems: commands first (they win ties), then document sections.
func capabilityItems() []discover.Item {
	var items []discover.Item
	for _, ci := range allInfo() {
		var b strings.Builder
		// The discovery commands' own descriptions are full of example
		// questions; indexing them would make them answer every question.
		if !discoveryCommand[ci.Name] {
			b.WriteString(ci.About + "\n" + strings.Join(ci.Examples, "\n") + "\n")
			for _, f := range ci.Flags {
				b.WriteString("--" + f.Name + " " + f.Usage + "\n")
			}
		}
		items = append(items, discover.Item{Kind: "command", ID: ci.Name, Title: ci.Summary, Open: "vhwb help " + ci.Name,
			Name: ci.Name + " " + ci.Summary + " " + strings.Join(ci.Subs, " "), Text: b.String()})
	}
	for _, d := range documents() {
		for _, s := range sections(d) {
			t := d.Title
			if s.Level > 0 {
				t = d.Name + " › " + s.Heading
			}
			items = append(items, discover.Item{Kind: d.Kind, ID: docRef(d.Name, s.Anchor), Title: t, Open: "vhwb docs " + docRef(d.Name, s.Anchor),
				Name: s.Heading, Text: s.Body})
		}
	}
	return items
}

// workItems are the recorded facts the caller may see, as the CLI would show
// them to that caller: private notes only to the owner, and for an
// independent participant none of the earlier interpretations a handoff for
// that purpose withholds. This is the same cooperative filtering as
// `work show --as`, not isolation: anyone with the owner's shell account can
// read the store directly.
func workItems(s *workspace.Session, private, independent bool) ([]discover.Item, error) {
	works, err := s.Store.Works(true)
	if err != nil {
		return nil, err
	}
	var items []discover.Item
	addE := func(es []store.Entry, kind string) {
		for _, e := range es {
			items = append(items, discover.Item{Kind: "work", ID: e.ID, Title: fmt.Sprintf("%s %s on %s by %s: %s", kind, e.ID, e.WorkID, e.Author, view.Clip(e.Body, 80)), Open: "vhwb show " + e.ID, Name: kind, Text: e.Body})
		}
	}
	for _, w := range works {
		o, err := view.Build(s, w.ID, private)
		if err != nil {
			return nil, err
		}
		items = append(items, discover.Item{Kind: "work", ID: w.ID, Title: fmt.Sprintf("work %s (%s): %s", w.ID, w.Status, view.Clip(w.Title, 80)), Open: "vhwb work show " + w.ID,
			Name: w.Title, Text: o.Intent.Text})
		addE(o.Corrections, "correction")
		addE(o.Decisions, "decision")
		addE(o.Outcomes, "outcome")
		addE(o.Candidates, "candidate")
		addE(o.Observed, "observation")
		if private {
			addE(o.Notes, "private note")
		}
		if !independent {
			addE(o.Hypotheses, "hypothesis")
			addE(o.Proposals, "proposal")
			for _, r := range o.Results {
				items = append(items, discover.Item{Kind: "work", ID: r.ID, Title: fmt.Sprintf("report %s on %s by %s [%s]: %s", r.ID, r.AssignmentID, r.Author, r.Status, view.Clip(r.Body, 80)), Open: "vhwb show " + r.ID, Name: "report", Text: r.Body})
			}
		}
		for _, x := range o.Executions {
			items = append(items, discover.Item{Kind: "work", ID: x.ID, Title: fmt.Sprintf("run %s: `%s` → %s", x.ID, view.Clip(strings.Join(x.Argv, " "), 60), x.Outcome), Open: "vhwb show " + x.ID,
				Name: "run execution", Text: strings.Join(x.Argv, " ") + "\n" + x.Criterion})
		}
		for _, r := range o.Resources {
			items = append(items, discover.Item{Kind: "work", ID: r.ID, Title: fmt.Sprintf("material %s: %s", r.ID, view.Clip(r.Ref, 80)), Open: "vhwb show " + r.ID, Name: "material attachment", Text: r.Ref + "\n" + r.Label})
		}
	}
	return items, nil
}

// independentFor decides whether a search must withhold earlier
// interpretations: when asked for an independent assignment, or when the
// caller is a participant with an open independent assignment.
func independentFor(s *workspace.Session, actor, forA string) (bool, string, error) {
	if forA != "" {
		a, err := s.Store.Assignment(store.NormID(forA))
		if err != nil {
			return false, "", err
		}
		return handoff.Independent(a.Purpose), a.ID, nil
	}
	if actor == s.Config.Owner {
		return false, "", nil
	}
	as, err := s.Store.Assignments("")
	if err != nil {
		return false, "", err
	}
	for _, a := range as {
		if a.Participant == actor && a.Status == "open" && handoff.Independent(a.Purpose) {
			return true, a.ID, nil
		}
	}
	return false, "", nil
}

func cmdFind(c *ctx, args []string) error {
	fs := c.flags("find")
	work := fs.Bool("work", false, "also search the recorded work you may see (work items, corrections, observations, reports, runs, material)")
	forA := fs.String("for", "", "search as the participant of this assignment (an independent one never sees earlier interpretations)")
	n := fs.Int("n", 8, "how many results")
	pos, _, err := c.parse(args)
	if err != nil {
		return err
	}
	q := strings.Join(pos, " ")
	if strings.TrimSpace(q) == "" {
		return usageErr("what are you looking for? vhwb find \"<what you want to do, or a question>\"")
	}
	items := capabilityItems()
	scope := "commands, documentation, skill and example"
	if *work || *forA != "" {
		s, err := c.session()
		if err != nil {
			return err
		}
		actor := c.actor(s, "")
		ind, aid, err := independentFor(s, actor, *forA)
		if err != nil {
			return err
		}
		// --for searches on behalf of that assignment's participant, who
		// never sees private notes, whoever runs the command.
		private := actor == s.Config.Owner && *forA == ""
		wi, err := workItems(s, private, ind)
		if err != nil {
			return err
		}
		// Asked for recorded work: the project's own records come before
		// vhwb's documentation about itself.
		for k := range wi {
			wi[k].Weight = 2
		}
		items = append(items, wi...)
		who := actor
		if *forA != "" {
			who = "the participant of " + store.NormID(*forA)
		}
		scope += ", and the work recorded in " + s.Project.Name + " as " + who + " may see it"
		if ind {
			scope += fmt.Sprintf(" (independent participant of %s: earlier reports, hypotheses and proposals are not searched)", aid)
		}
	}
	hits := discover.Search(items, q, *n)
	if hits == nil {
		hits = []discover.Hit{}
	}
	return c.emit(map[string]any{"query": q, "searched": scope, "results": hits}, func(w io.Writer) {
		if len(hits) == 0 {
			fmt.Fprintf(w, "Nothing matched %q in %s.\nTry other words, `vhwb guide` for an overview, or `vhwb docs` for the list of documents.\n", q, scope)
			return
		}
		for _, h := range hits {
			fmt.Fprintf(w, "%-8s %s — %s\n         open: %s\n", h.Kind, h.ID, view.Clip(h.Title, 110), h.Open)
			if h.Snippet != "" && h.Kind != "command" {
				fmt.Fprintf(w, "         “%s”\n", h.Snippet)
			}
		}
		fmt.Fprintf(w, "\n(searched %s; plain word matching, no model)\n", scope)
	})
}

func cmdDocs(c *ctx, args []string) error {
	c.flags("docs")
	pos, _, err := c.parse(args)
	if err != nil {
		return err
	}
	docs := documents()
	topic := strings.TrimSpace(strings.Join(pos, " "))
	if topic == "" {
		type entry struct {
			document
			Sections []discover.Section `json:"sections"`
		}
		var list []entry
		for _, d := range docs {
			e := entry{document: d, Sections: []discover.Section{}}
			for _, s := range sections(d) {
				if s.Level == 2 || s.Level == 3 {
					e.Sections = append(e.Sections, s)
				}
			}
			list = append(list, e)
		}
		return c.emit(list, func(w io.Writer) {
			fmt.Fprint(w, "Documentation shipped in this binary. `vhwb docs NAME` prints a document, `vhwb docs NAME#SECTION` one section,\n`vhwb docs WORDS` the section whose heading matches best, `vhwb find WORDS` searches everything.\n\n")
			for _, e := range list {
				fmt.Fprintf(w, "%-10s %s\n", e.Name, e.Title)
				for _, s := range e.Sections {
					if s.Level == 2 {
						fmt.Fprintf(w, "           #%s\n", s.Anchor)
					}
				}
			}
		})
	}
	name, anchor, _ := strings.Cut(topic, "#")
	for _, d := range docs {
		if d.Name != strings.ToLower(name) {
			continue
		}
		if anchor == "" {
			return c.emit(map[string]any{"doc": d.Name, "text": d.text}, func(w io.Writer) { fmt.Fprint(w, d.text) })
		}
		secs := sections(d)
		for i, s := range secs {
			if s.Anchor == anchor {
				body := discover.Body(secs, i)
				return c.emit(map[string]any{"doc": d.Name, "anchor": anchor, "text": body}, func(w io.Writer) { fmt.Fprint(w, body) })
			}
		}
		return fmt.Errorf("%s has no section #%s; `vhwb docs` lists them", d.Name, anchor)
	}
	// Words: the best-matching section heading or body, with alternatives.
	var items []discover.Item
	for _, it := range capabilityItems() {
		if it.Kind != "command" {
			items = append(items, it)
		}
	}
	hits := discover.Search(items, topic, 5)
	if len(hits) == 0 {
		return fmt.Errorf("no document or section matches %q; `vhwb docs` lists them", topic)
	}
	ref := strings.TrimPrefix(hits[0].Open, "vhwb docs ")
	if err := cmdDocs(c, []string{ref}); err != nil {
		return err
	}
	if !c.json && len(hits) > 1 {
		fmt.Fprintf(c.errw, "\n-- this was %s; also matching:", ref)
		for _, h := range hits[1:] {
			fmt.Fprintf(c.errw, " %s", strings.TrimPrefix(h.Open, "vhwb docs "))
		}
		fmt.Fprintln(c.errw)
	}
	return nil
}

func cmdHelp(c *ctx, args []string) error {
	c.flags("help")
	pos, _, err := c.parse(args)
	if err != nil {
		return err
	}
	if len(pos) == 0 {
		usage(c.out)
		return nil
	}
	return helpFor(c, pos[0], pos[1:])
}

func helpFor(c *ctx, name string, rest []string) error {
	cmd, ok := lookup(name)
	if !ok {
		return unknown(c, name)
	}
	sub := ""
	if len(rest) > 0 && len(cmd.subs) > 0 {
		for _, s := range cmd.subs {
			if s == rest[0] {
				sub = s
			}
		}
		if sub == "" {
			return usageErr("vhwb %s has no subcommand %q (%s)", name, rest[0], strings.Join(cmd.subs, ", "))
		}
	}
	ci := info(cmd, sub)
	mentions := mentionsOf(ci.Name)
	return c.emit(map[string]any{"command": ci, "documented_in": mentions}, func(w io.Writer) {
		fmt.Fprintf(w, "%s\n  %s\n", ci.Usage, ci.Summary)
		if ci.About != "" && sub == "" {
			fmt.Fprintf(w, "\n%s\n", wrap(ci.About, 78))
		}
		if len(ci.Subs) > 0 {
			fmt.Fprintf(w, "\nSubcommands (each: vhwb help %s SUB): %s\n", ci.Name, strings.Join(ci.Subs, ", "))
		}
		if len(ci.Flags) > 0 {
			fmt.Fprintln(w, "\nFlags:")
			for _, f := range ci.Flags {
				d := ""
				if f.Default != "" {
					d = " (default " + f.Default + ")"
				}
				fmt.Fprintf(w, "  --%-12s %s%s\n", f.Name, f.Usage, d)
			}
		}
		fmt.Fprintln(w, "  every command also takes --json, --as ACTOR and -C DIR")
		if len(ci.Examples) > 0 {
			fmt.Fprintln(w, "\nExamples:")
			for _, e := range ci.Examples {
				fmt.Fprintf(w, "  %s\n", e)
			}
		}
		if len(ci.See) > 0 {
			var see []string
			for _, s := range ci.See {
				if strings.HasPrefix(s, "docs ") {
					see = append(see, "vhwb "+s)
				} else {
					see = append(see, "vhwb help "+s)
				}
			}
			fmt.Fprintf(w, "\nSee also: %s\n", strings.Join(see, ", "))
		}
		if len(mentions) > 0 {
			fmt.Fprintln(w, "\nDocumentation that mentions it:")
			for _, m := range mentions {
				fmt.Fprintf(w, "  vhwb docs %s\n", m)
			}
		}
	})
}

// mentionsOf lists the document sections that show `vhwb NAME` in use.
func mentionsOf(name string) []string {
	out := []string{}
	for _, d := range documents() {
		for _, s := range sections(d) {
			if strings.Contains(s.Body, "vhwb "+name+" ") || strings.Contains(s.Body, "vhwb "+name+"`") || strings.Contains(s.Body, "vhwb "+name+"\n") {
				out = append(out, docRef(d.Name, s.Anchor))
			}
		}
	}
	if len(out) > 6 {
		out = out[:6]
	}
	return out
}

func wrap(s string, n int) string {
	var b strings.Builder
	col := 0
	for _, w := range strings.Fields(s) {
		if col > 0 && col+1+len(w) > n {
			b.WriteByte('\n')
			col = 0
		} else if col > 0 {
			b.WriteByte(' ')
			col++
		}
		b.WriteString(w)
		col += len(w)
	}
	return b.String()
}

// unknown answers a command name that does not exist with the capabilities
// that match it, instead of only pointing at the full list.
func unknown(c *ctx, name string) error {
	hits := discover.Search(capabilityItems(), name, 3)
	if len(hits) == 0 {
		return usageErr("unknown command %q. `vhwb guide` to start, or describe what you want: vhwb find \"...\"", name)
	}
	var b strings.Builder
	for _, h := range hits {
		fmt.Fprintf(&b, "\n  %s — %s", h.Open, view.Clip(h.Title, 80))
	}
	return usageErr("unknown command %q. Closest matches:%s\nOr describe what you want: vhwb find \"...\"", name, b.String())
}

type guideState struct {
	Workspace  string   `json:"workspace,omitempty"`
	Project    string   `json:"project,omitempty"`
	Actor      string   `json:"actor,omitempty"`
	ActorSet   bool     `json:"actor_set"`
	Yours      []string `json:"your_open_assignments,omitempty"`
	Open       int      `json:"open_work"`
	Attention  int      `json:"attention_items"`
	Unbound    string   `json:"not_a_workspace,omitempty"`
	NextSteps  []string `json:"next_steps"`
	Limitation string   `json:"limitations"`
}

func cmdGuide(c *ctx, args []string) error {
	c.flags("guide")
	if _, _, err := c.parse(args); err != nil {
		return err
	}
	st := guideState{NextSteps: []string{}, Limitation: "vhwb docs known gaps"}
	s, err := workspace.Resolve(c.home, c.cwd())
	switch {
	case errors.Is(err, workspace.ErrUnbound):
		st.Unbound = err.Error()
		st.NextSteps = append(st.NextSteps, "This directory is not a vhwb workspace. An agent should tell the owner rather than run `vhwb init`; the owner runs `vhwb init` (new project) or `vhwb open` (a worktree or clone of an existing one).")
	case err != nil:
		st.Unbound = err.Error()
		st.NextSteps = append(st.NextSteps, "vhwb doctor — the state could not be opened; doctor says why and changes nothing.")
	default:
		defer s.Close()
		st.Workspace, st.Project = s.Workspace.Path, s.Project.Name
		st.Actor = c.actor(s, "")
		st.ActorSet = c.as != "" || strings.TrimSpace(os.Getenv("VHWB_ACTOR")) != ""
		lines, err := workLines(s, false)
		if err != nil {
			return err
		}
		st.Open = len(lines)
		for _, l := range lines {
			st.Attention += len(l.Attention)
		}
		as, _ := s.Store.Assignments("")
		for _, a := range as {
			if a.Participant == st.Actor && a.Status == "open" && a.PackageSHA != "" {
				st.Yours = append(st.Yours, a.ID)
			}
		}
		if !st.ActorSet {
			st.NextSteps = append(st.NextSteps, "If you are an agent: export VHWB_ACTOR=agent:<name> so what you record is attributed to you (you are acting as the owner now).")
		}
		for _, id := range st.Yours {
			st.NextSteps = append(st.NextSteps, fmt.Sprintf("You have assignment %s: `vhwb show %s --raw` is its package, then `vhwb check %s`.", id, id, id))
		}
		st.NextSteps = append(st.NextSteps, "vhwb status — the open work here; `vhwb work show W` for one item in full.")
		st.NextSteps = append(st.NextSteps, "Resuming work after a session ran out of context? `vhwb handoff --to \"$VHWB_ACTOR\" --purpose continue` gives you a package of where things stand.")
		if st.Attention > 0 {
			st.NextSteps = append(st.NextSteps, fmt.Sprintf("%d item(s) may need the owner; `vhwb work show` lists them under MAY NEED YOU.", st.Attention))
		}
	}
	if c.json {
		var docs []map[string]any
		for _, d := range documents() {
			for _, s := range sections(d) {
				docs = append(docs, map[string]any{"doc": d.Name, "kind": d.Kind, "heading": s.Heading, "level": s.Level, "open": "vhwb docs " + docRef(d.Name, s.Anchor)})
			}
		}
		var cmds []cmdInfo
		for _, cmd := range commands {
			if cmd.hidden {
				continue
			}
			cmds = append(cmds, info(cmd, ""))
			for _, sub := range cmd.subs {
				cmds = append(cmds, info(cmd, sub))
			}
		}
		return c.emit(map[string]any{"state": st, "commands": cmds,
			"common_flags": []flagInfo{{Name: "json", Usage: "print one JSON value instead of text"}, {Name: "as", Usage: "act as this participant (default $VHWB_ACTOR, else the owner)"}, {Name: "C", Usage: "run as if started in this directory"}},
			"docs":         docs, "search": "vhwb find WORDS [--work] [--json]"}, nil)
	}
	w := c.out
	fmt.Fprint(w, `vhwb keeps an owner's work — objectives and their revisions, corrections, assignments,
evidence from real runs, and results — outside any chat session, so work survives the
session and another participant (an agent, a local model, a person) can pick it up.

`)
	if st.Project != "" {
		fmt.Fprintf(w, "Here: project %s, %d open work item(s), acting as %s.\n", st.Project, st.Open, st.Actor)
	}
	for _, n := range st.NextSteps {
		fmt.Fprintf(w, "  - %s\n", n)
	}
	fmt.Fprint(w, `
Finding anything else — start from what you want to do:
  vhwb find "WORDS"       commands, docs, skill and example by intent; --work adds recorded work
  vhwb help COMMAND       one command: when to use it, every flag, examples, related docs
  vhwb docs [TOPIC]       the documentation, shipped in this binary (vhwb docs known gaps: limits)
  vhwb guide --json       all commands, flags and document sections, machine-readable

Most used:
`)
	for _, n := range []string{"status", "work", "handoff", "check", "run", "report", "show", "correct", "note"} {
		cmd, _ := lookup(n)
		fmt.Fprintf(w, "  vhwb %-9s %s\n", cmd.name, cmd.summary)
	}
	return nil
}
