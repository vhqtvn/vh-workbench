// Package cli implements the vhwb commands. Each command is one function
// that parses its flags, does its work through the other packages and prints
// either text or, with --json, one JSON value.
package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/vhqtvn/vh-workbench/internal/home"
	"github.com/vhqtvn/vh-workbench/internal/store"
	"github.com/vhqtvn/vh-workbench/internal/workspace"
)

type ctx struct {
	stdin  io.Reader
	out    io.Writer
	errw   io.Writer
	json   bool
	as     string
	dir    string
	home   home.Home
	exit   int // exit status to use on success (vhwb run propagates the child's)
	fs     *flag.FlagSet
	closer []func()
}

// command is the one description of a command. Usage, help, `vhwb guide
// --json`, `vhwb find` and the reference checks in tests all read it; flags
// are not listed here but taken from the command's own flag set.
type command struct {
	name    string
	args    string
	summary string
	run     func(c *ctx, args []string) error
	// about says when to use it, in the words someone with that problem
	// would use; it is what `vhwb find` matches intent against.
	about    string
	examples []string
	see      []string // related commands, or docs as "docs TOPIC"
	subs     []string // subcommands, each with its own flags
	hidden   bool     // an alias, not listed
}

var commands []command

func init() {
	commands = []command{
		{name: "guide", args: "[--json]", summary: "start here: what vhwb is, where you stand, how to find anything else", run: cmdGuide,
			about:    "Orientation for a participant new to vhwb or to this project, or coming back after a session ran out of context. Shows the current workspace state and the few commands that lead to everything else. --json lists every command, flag, document section and skill for tools.",
			examples: []string{"vhwb guide", "vhwb guide --json"}, see: []string{"find", "help", "docs"}},
		{name: "find", args: "WORDS... [--work] [--for A]", summary: "search commands, documentation and (with --work) recorded work by what you want to do", run: cmdFind,
			about:    "Use when you know the problem but not the command, document or record: describe the goal in your own words. Searches command descriptions, embedded documentation, the agent skill and examples. --work also searches the work items, notes, reports and runs you are allowed to see; private owner notes are only searched for the owner, and an independent assignment (--for A, or your open investigate/review assignment) never searches earlier interpretations. Deterministic word matching; no model.",
			examples: []string{`vhwb find "continue after the session ran out of context"`, `vhwb find "why is this evidence stale"`, `vhwb find --work "reconnect timeout"`}, see: []string{"guide", "docs", "help"}},
		{name: "docs", args: "[TOPIC]", summary: "read the documentation shipped in this binary, whole or by section", run: cmdDocs,
			about:    "Read vhwb's documentation without the source checkout: design decisions and their reasons, scenarios and the tests that check them, the vision and its boundaries, dogfooding notes, the README and the worked example. With no topic, lists documents and sections; a topic is a document name, a document#section, or words from a heading.",
			examples: []string{"vhwb docs", "vhwb docs design", "vhwb docs design#7-a-handoff-is-a-selection-with-pointers-not-a-summary", "vhwb docs known gaps"}, see: []string{"find", "guide"}},
		{name: "help", args: "[COMMAND [SUB]]", summary: "how to use one command: when, flags, examples, related", run: cmdHelp,
			about: "Exact lookup of one command or subcommand: what it is for, its usage and every flag, examples, related commands and the documentation sections that mention it.", examples: []string{"vhwb help handoff", "vhwb help work create"}, see: []string{"find", "guide"}},
		{name: "init", args: "[dir] [--name N] [--write-project-file]", summary: "register a directory as a new project", run: cmdInit,
			about:    "The owner starts tracking a project: binds a directory (normally a git repository) to a new project in the user's vhwb home. Writes nothing into the directory unless --write-project-file. An agent should not run it on its own; if a directory is not a workspace, tell the owner.",
			examples: []string{"vhwb init", "vhwb init --name reader"}, see: []string{"open", "projects", "docs design#4-the-registry-is-the-only-authority-for-this-directory-is-that-project"}},
		{name: "open", args: "[dir] [--project ID] [--unbind]", summary: "bind a worktree, clone or moved copy to an existing project", run: cmdOpen,
			about:    "Use when a git worktree, a clone or a moved copy of a project should share its work: binds the directory to an existing project. A worktree of a bound repository is recognised automatically; a clone or moved directory needs --project ID. A project id written in .vhwb/project.yml binds nothing by itself.",
			examples: []string{"vhwb open", "vhwb open --project p-1a2b3c4d5e"}, see: []string{"init", "projects"}},
		{name: "projects", args: "", summary: "list registered projects and their workspaces", run: cmdProjects,
			about: "List every project this vhwb home knows and the directories bound to each.", see: []string{"status", "open"}},
		{name: "status", args: "", summary: "where am I: project, source, current work, what is open", run: cmdStatus,
			about:    "First look in a project directory: which project, which commit and uncommitted changes, the focused work item, open assignments and who is expected to report. Says so when the directory is not a registered workspace.",
			examples: []string{"vhwb status", "vhwb status --json"}, see: []string{"work", "guide"}},
		{name: "work", args: "create|list|show|focus|seen|park|close|reopen ...", summary: "create and inspect work items", run: cmdWork, subs: []string{"create", "list", "show", "focus", "seen", "park", "close", "reopen"},
			about:    "A work item holds one objective and everything done toward it. `work show` is the full current picture: objective and its history, corrections in force, evidence (and whether the source changed since), reports and whether they answer an earlier objective, who has not reported, and what may need the owner. `work seen` marks everything as seen; `park` and `close` end active work with a note.",
			examples: []string{`vhwb work create "Reduce reconnect latency below 200 ms"`, "vhwb work show W1", "vhwb work show --json", `vhwb work close W1 -m "shipped in v2"`}, see: []string{"status", "show", "revise", "docs design#1-append-only-facts-derived-status-hypothesis-load-bearing"}},
		{name: "note", args: "[W] TEXT", summary: "keep a private thought (never changes the objective, never handed off)", run: cmdNote,
			about:    "The owner keeps a private thought, doubt or reminder about a work item without instructing anyone: a note never changes the objective, is never put in a handoff package and is not shown to participants (cooperatively hidden by the CLI, not encrypted). To instruct participants use `correct`; to change the goal use `revise`.",
			examples: []string{`vhwb note "the vendor may slip the deadline; not telling participants yet"`}, see: []string{"correct", "revise"}},
		{name: "correct", args: "[W] TEXT | --replaces N TEXT | --withdraw N REASON", summary: "tell every current and future participant something they must respect; replace or withdraw an earlier correction", run: cmdCorrect,
			about:    "The owner gives an instruction or constraint every participant must follow, without changing the objective. It is carried verbatim in every later package, and participants already working see it in `vhwb check`. A correction stays in force across objective revisions until the owner replaces it (--replaces N) or withdraws it (--withdraw N, with the reason); the earlier text is kept as history. vhwb never chooses between conflicting corrections.",
			examples: []string{`vhwb correct "never change the wire protocol; old clients must work"`, `vhwb correct --replaces N3 "use UTC everywhere"`, `vhwb correct --withdraw N4 "covered by the logging policy now"`}, see: []string{"note", "revise", "check"}},
		{name: "add", args: "KIND [W] TEXT [--for A] [--re ID]", summary: "record an observation, hypothesis, proposal, decision, candidate or outcome", run: cmdAdd,
			about:    "Record something as you go, attributed to you: observation (what you saw and under what conditions), hypothesis (a possible explanation), proposal (a different approach, decomposition or objective — the way a participant questions the objective), candidate (where the current solution is and how to try it). decision and outcome carry the owner's authority. Use --for A to tie it to your assignment.",
			examples: []string{`vhwb add observation --for A7 "timeouts only with the VPN on"`, `vhwb add proposal --for A7 "split this into protocol and UI parts"`, `vhwb add decision --re N9 "yes, split it"`}, see: []string{"report", "run"}},
		{name: "revise", args: "[W] TEXT --reason WHY [--base N]", summary: "change the objective (a new revision; history is kept)", run: cmdRevise,
			about:    "The owner changes the objective of a work item. A new revision is appended and the earlier one kept; a second revision from the same base is refused (exit 3) rather than merged. Results delivered later keep the revision their assignment was issued under, and stay flagged until reconciled. Corrections are not ended by a revision.",
			examples: []string{`vhwb revise --reason "a user trial showed reading position is lost" "Preserve reading position while following new messages"`}, see: []string{"reconcile", "check", "correct"}},
		{name: "handoff", args: "[W] --to WHO [--purpose P] [--brief TEXT] [--include PATH... [--parcel TOKEN]]", summary: "create an assignment and print its context package", run: cmdHandoff,
			about:    "Give work to a participant — another agent, a local model, a person, or yourself — or pick up work after a session ran out of context or was compacted: creates an assignment pinned to the current objective and source, and prints a bounded context package (objective and corrections verbatim, selected attributed material, the commands to use). Purposes: implement, debug, continue (resume where others left off), and investigate or review for an independent investigation or review: the package withholds previous participants' conclusions — earlier reports, hypotheses and proposals — so the new view is not inherited. --budget bounds the size for small local models; what is left out is named. The assignment stays open, shown as awaiting a report, until it is reported or withdrawn. Uncommitted changes stay with you unless you choose files to hand over — to give someone a failing test and keep your local fix, include only the test: --include PATH previews exactly what would go (whole files, nothing else) and creates nothing; it prints the command that hands over exactly that preview (--parcel TOKEN), which is refused if a chosen file, the commit, the work item, the objective revision, the receiver, the purpose or the brief changed since, and works once. Files a patch cannot reproduce (a line break in the name, a file git converts on storing, a nested repository) are refused before anything is made.",
			examples: []string{`vhwb handoff --to agent:claude --purpose implement --brief "only the parser"`, `vhwb handoff --to "$VHWB_ACTOR" --purpose continue`, `vhwb handoff --to local:qwen --purpose continue --budget 4000`, "vhwb handoff --to agent:b --purpose investigate", "vhwb handoff --to agent:b --purpose debug --include tests/repro_test.go", "vhwb handoff --to agent:b --purpose debug --include tests/repro_test.go --seen 1 --parcel 3f9c0a1b2c3d4e5f"}, see: []string{"check", "report", "show", "docs design#7-a-handoff-is-a-selection-with-pointers-not-a-summary"}},
		{name: "check", args: "A", summary: "has the objective or source moved since assignment A was prepared?", run: cmdCheck,
			about:    "A participant asks whether their assignment is still current: whether the objective was revised, corrections added, replaced or withdrawn since the package was built, and which files changed since the source it was prepared against. Run it before reporting and after long steps. --exit-code exits 3 when something changed.",
			examples: []string{"vhwb check A7", "vhwb check A7 --exit-code"}, see: []string{"handoff", "report"}},
		{name: "report", args: "A --status S [-m TEXT | --file F]", summary: "deliver a result against assignment A (alias: receive)", run: cmdReport,
			about:    "Deliver your result for an assignment: done, partial, blocked (name what is missing) or failed. It keeps the objective revision of the assignment even if the objective changed meanwhile. Delivering identical content twice is harmless; to correct a report deliver another, both are kept.",
			examples: []string{`vhwb report A7 --status done -m "fixed; verified by X12"`, `vhwb report A7 --status blocked -m "need the production log format"`, "cat report.md | vhwb report A7 --status partial --file -"}, see: []string{"check", "run", "reconcile"}},
		{name: "receive", args: "A --status S [-m TEXT | --file F]", summary: "same as report, for a result brought in from elsewhere", run: cmdReport, hidden: true},
		{name: "reconcile", args: "R VERDICT [-m NOTE]", summary: "judge how a result bears on the current objective", run: cmdReconcile,
			about: "The owner judges a result that answers an earlier objective against the current one (applies, partial, evidence-only or obsolete), which clears the attention item. Whether a previous result is still relevant after the objective changed is the owner's reading, recorded here.", see: []string{"revise", "work"}},
		{name: "withdraw", args: "A [-m NOTE]", summary: "stop expecting a report on an assignment", run: cmdWithdraw,
			about: "Stop waiting for a participant who is gone or no longer needed. A report that still arrives is accepted and kept.", see: []string{"handoff", "status"}},
		{name: "attach", args: "[W] PATH|URL [--copy] [--label L] [--for A]", summary: "reference a file, artifact or URL as material", run: cmdAttach,
			about:    "Reference material or evidence — a file, a URL, a generated HTML inspector — with its hash, so later readers can see whether it changed or went missing. --copy keeps a snapshot in the artifact store. HTML is shown in the web view only inside a sandboxed frame.",
			examples: []string{`vhwb attach --for A7 --label "trace of the failure" trace.log`, "vhwb attach --copy inspector.html"}, see: []string{"show", "serve"}},
		{name: "run", args: "[W] [--for A] [--checks TEXT] [--input PATH] [--stdin-from X [--partial]] [--private] -- CMD...", summary: "run a real command and record what actually happened", run: cmdRun,
			about:    "Run a test, tool or experiment so the workbench records the real exit code, the captured output and the exact source state (commit and uncommitted files) — evidence rather than a claim. --checks says what a zero exit is meant to show; --for ties it to your assignment and the objective it was issued under. If vhwb dies mid-run the outcome stays unknown, never failed. Later views say when the source has changed since a run (stale evidence) and which files differ. --stdin-from X feeds the stored output of an earlier run to the command, to judge it under another criterion without re-running it; the new run is recorded on X's work item unless you name one (W or --for), and X lists it. If X's output was truncated when captured this is refused unless --partial, which the new run records. A run never goes to a closed work item unless you name it. The owner's --private runs are tries kept out of every package until shared (`vhwb share`).",
			examples: []string{`vhwb run --for A7 --checks "reconnect test passes" -- go test ./reconnect/`, `vhwb run --input case.txt -- ./reader -at 40 case.txt`}, see: []string{"show", "compare", "report", "docs design#3-source-identity-is-a-snapshot-not-a-branch"}},
		{name: "share", args: "X [-m WHY]", summary: "hand over one of your private tries (run --private) as evidence", run: cmdShare,
			about:    "The owner tries things privately with `vhwb run --private`: such a run is kept like a private note — never put in a package, not shown to participants, not found by them. `share` hands one over: from then on it is evidence like any other run, with your reason. Nothing else changes: the objective is not revised, nothing is published elsewhere, packages already handed over stay as they were.",
			examples: []string{`vhwb run --private --checks "my own sample: reading at #91" -- ./trial -at 91`, `vhwb share X12 -m "the case I care about; the report only tried #90"`}, see: []string{"run", "note", "compare"}},
		{name: "compare", args: "X X [--budget N]", summary: "compare two recorded runs: what is the same, what differs, what was never recorded", run: cmdCompare,
			about:    "Put two runs side by side by id — say the run a report relied on and one you made yourself with a sample of your own: command, directory, inputs, source (and which files differ), criterion, objective, participant, exit status and output, each marked same, different or unknown, then the output lines that differ (bounded by --budget). Nothing is re-run and nothing is inferred: differences are listed, not explained, and exit 0 is not the objective met. To judge stored output under another criterion, `vhwb run --stdin-from X`; to record your reading, `vhwb add observation --re X`.",
			examples: []string{"vhwb compare X3 X9", "vhwb compare X3 X9 --json", "vhwb run W1 --stdin-from X9 --checks \"position kept at #91\" -- grep -q \"reading position kept\""}, see: []string{"run", "show", "add"}},
		{name: "show", args: "ID [--raw [--current]] [--range FROM:TO] [--patch]", summary: "open any item in full, with what was recorded since: W, A, R, X, F, N or C", run: cmdShow,
			about:    "Open any record by id: a work item, an assignment's exact stored package (--raw) or its uncommitted-changes patch (--patch), a report's full text, a run's command and original captured output, a file reference, an entry, or the result an owner's reading (C) judges. Use it to go from a summary line or a package back to the authoritative record. What was recorded later and changes what the item means is printed with it: a correction withdrawn or replaced, a decision on a proposal, the owner's readings of a result, the objective moved, reports on an assignment, the paths Git lists as changed since a run; --raw prints the record alone, as it was. Content is checked against its sha256 when opened; --raw fails rather than print other bytes.",
			examples: []string{"vhwb show A7 --raw", "vhwb show X12", "vhwb show R9", "vhwb show A7 --patch"}, see: []string{"work", "compare", "find"}},
		{name: "serve", args: "[--addr HOST:PORT | --socket PATH]", summary: "serve the owner's web view from this binary", run: cmdServe,
			about:    "The owner's web view of the same state, served by this binary: work items, evidence, reports, attention, and attached HTML inspectors in a sandboxed frame. Loopback only by default, no login; --socket for a reverse proxy. Nothing depends on it running.",
			examples: []string{"vhwb serve", "vhwb serve --socket /tmp/vhwb.sock"}, see: []string{"docs design#9-the-web-view-runs-no-scripts-and-isolates-generated-content"}},
		{name: "agent", args: "show | install [--target T]", summary: "instructions that let a coding agent use the workbench", run: cmdAgent, subs: []string{"show", "install"},
			about:    "Print the compact skill an agent needs to work with vhwb, or (owner) install it for Claude Code or OpenCode in the project. An installed file that was edited is never overwritten without --force.",
			examples: []string{"vhwb agent show", "vhwb agent install --target claude"}, see: []string{"guide"}},
		{name: "doctor", args: "", summary: "check the installation and every registered project", run: cmdDoctor,
			about: "Troubleshooting: checks the binary, git, the vhwb home, the registry and every project's state store, and reports missing workspaces, unreadable or newer stores and unfinished runs. Changes nothing.", see: []string{"status", "version"}},
		{name: "version", args: "", summary: "print version and build metadata", run: cmdVersion},
	}
}

// exitError carries a specific exit status.
type exitError struct {
	code int
	err  error
}

func (e *exitError) Error() string { return e.err.Error() }
func (e *exitError) Unwrap() error { return e.err }

func usageErr(format string, a ...any) error {
	return &exitError{2, fmt.Errorf(format, a...)}
}

// Exit statuses: 0 ok, 1 failure, 2 usage, 3 conflict (nothing written),
// 4 not a registered workspace. `vhwb run` exits with the command's status.
func exitCode(err error) int {
	var ee *exitError
	var rc *store.RevisionConflict
	var dc *store.DeliveryConflict
	switch {
	case err == nil:
		return 0
	case errors.As(err, &ee):
		return ee.code
	case errors.As(err, &rc), errors.As(err, &dc):
		return 3
	case errors.Is(err, workspace.ErrUnbound):
		return 4
	}
	return 1
}

// Run executes one vhwb invocation and returns its exit status.
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		usage(stdout)
		return 0
	}
	// `vhwb CMD help`, and -h or --help anywhere before "--", are `vhwb help CMD [SUB]`.
	if cmd, ok := lookup(args[0]); ok {
		asked := len(args) >= 2 && args[1] == "help"
		for _, a := range args[1:] {
			if a == "--" {
				break
			}
			asked = asked || a == "-h" || a == "--help"
		}
		if asked {
			h := []string{"help", cmd.name}
			if len(args) >= 2 {
				for _, sub := range cmd.subs {
					if sub == args[1] {
						h = append(h, sub)
					}
				}
			}
			args = h
		}
	}
	if args[0] == "--version" {
		args[0] = "version"
	}
	for _, cmd := range commands {
		if cmd.name != args[0] {
			continue
		}
		c := &ctx{stdin: stdin, out: stdout, errw: stderr}
		h, err := home.Resolve()
		if err != nil {
			fmt.Fprintln(stderr, "vhwb:", err)
			return 1
		}
		c.home = h
		err = cmd.run(c, args[1:])
		for _, f := range c.closer {
			f()
		}
		if err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			code := exitCode(err)
			if c.json {
				json.NewEncoder(stdout).Encode(map[string]any{"error": err.Error(), "exit": code})
			}
			fmt.Fprintln(stderr, "vhwb:", err)
			return code
		}
		return c.exit
	}
	if strings.HasPrefix(args[0], "-") {
		err := usageErr("flags go after the command: vhwb <command> %s ... (`vhwb help` lists commands)", args[0])
		fmt.Fprintln(stderr, "vhwb:", err)
		return exitCode(err)
	}
	err := unknown(&ctx{}, args[0])
	fmt.Fprintln(stderr, "vhwb:", err)
	return exitCode(err)
}

func usage(w io.Writer) {
	fmt.Fprint(w, "vhwb — a personal workbench for work done by you and by AI\n\nusage: vhwb <command> [flags]\n\n")
	for _, c := range commands {
		if c.hidden {
			continue
		}
		fmt.Fprintf(w, "  %-10s %s\n", c.name, c.summary)
	}
	fmt.Fprint(w, "\nNew here, or looking for something? `vhwb guide`, then `vhwb find \"what you want to do\"`.\nEvery command accepts --json, -C DIR and --as ACTOR. `vhwb help <command>` shows when to use it, its flags and examples.\nState lives in $VHWB_HOME (default ~/.vhwb); a project repository is not modified unless you ask.\n")
}

// flags creates the flag set for a command with the flags every command has.
func (c *ctx) flags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet("vhwb "+name, flag.ContinueOnError)
	fs.SetOutput(c.errw)
	fs.BoolVar(&c.json, "json", false, "print one JSON value instead of text")
	fs.StringVar(&c.as, "as", "", "act as this participant (default $VHWB_ACTOR, else the owner)")
	fs.StringVar(&c.dir, "C", "", "run as if started in this directory")
	for _, cmd := range commands {
		if cmd.name == name || strings.HasPrefix(name, cmd.name+" ") {
			args := cmd.args
			fs.Usage = func() {
				fmt.Fprintf(c.errw, "usage: vhwb %s %s\n", name, args)
				fs.PrintDefaults()
			}
		}
	}
	c.fs = fs
	return fs
}

// parse accepts flags before, between and after positional arguments, and
// returns everything after a bare "--" separately.
func (c *ctx) parse(args []string) (pos, rest []string, err error) {
	for i, a := range args {
		if a == "--" {
			args, rest = args[:i], args[i+1:]
			break
		}
	}
	for {
		if err := c.fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, nil, err
			}
			return nil, nil, &exitError{2, err}
		}
		if c.fs.NArg() == 0 {
			break
		}
		pos = append(pos, c.fs.Arg(0))
		args = c.fs.Args()[1:]
	}
	return pos, rest, nil
}

func (c *ctx) cwd() string {
	if c.dir != "" {
		return c.dir
	}
	d, _ := os.Getwd()
	return d
}

// session opens the project bound to the current directory.
func (c *ctx) session() (*workspace.Session, error) {
	s, err := workspace.Resolve(c.home, c.cwd())
	if err != nil {
		return nil, err
	}
	c.closer = append(c.closer, s.Close)
	return s, nil
}

// actor resolves who is acting: --as, then $VHWB_ACTOR, then fallback, then the owner.
func (c *ctx) actor(s *workspace.Session, fallback string) string {
	for _, v := range []string{c.as, os.Getenv("VHWB_ACTOR"), fallback} {
		if v = strings.Join(strings.Fields(v), " "); v != "" {
			return v
		}
	}
	return s.Config.Owner
}

// ownerOnly refuses actions that carry the owner's authority when the caller
// has identified itself as someone else. It is cooperative, not a security
// boundary: an agent that follows its instructions sets VHWB_ACTOR.
func (c *ctx) ownerOnly(s *workspace.Session, what, instead string) error {
	if a := c.actor(s, ""); a != s.Config.Owner {
		return fmt.Errorf("%s is the owner's call and you are acting as %q. %s", what, a, instead)
	}
	return nil
}

// emit prints v as JSON, or calls text.
func (c *ctx) emit(v any, text func(w io.Writer)) error {
	if c.json {
		enc := json.NewEncoder(c.out)
		enc.SetIndent("", "  ")
		return enc.Encode(v)
	}
	text(c.out)
	return nil
}

func isID(s string, prefixes string) bool {
	if len(s) < 2 || !strings.ContainsRune(prefixes, rune(strings.ToUpper(s[:1])[0])) {
		return false
	}
	for _, r := range s[1:] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// workArg takes an optional leading work id from pos. Without one it uses
// $VHWB_WORK, then the workspace focus, then the only active work.
func (c *ctx) workArg(s *workspace.Session, pos []string) (string, []string, error) {
	if len(pos) > 0 && isID(pos[0], "W") {
		id := store.NormID(pos[0])
		if _, err := s.Store.Work(id); err != nil {
			return "", nil, err
		}
		return id, pos[1:], nil
	}
	if v := os.Getenv("VHWB_WORK"); v != "" {
		return store.NormID(v), pos, nil
	}
	if s.Workspace.Focus != "" {
		if _, err := s.Store.Work(s.Workspace.Focus); err == nil {
			return s.Workspace.Focus, pos, nil
		}
	}
	ws, err := s.Store.Works(false)
	if err != nil {
		return "", nil, err
	}
	if len(ws) == 1 {
		return ws[0].ID, pos, nil
	}
	if len(ws) == 0 {
		return "", nil, fmt.Errorf("this project has no open work; start one with `vhwb work create \"...\"`")
	}
	ids := make([]string, len(ws))
	for i, w := range ws {
		ids[i] = w.ID
	}
	sort.Strings(ids)
	return "", nil, usageErr("which work? name one of %s, or set a default with `vhwb work focus W`", strings.Join(ids, ", "))
}

// recordWork resolves the work item a command records on. A work item
// chosen implicitly (focus, VHWB_WORK) must be open: a closed one is never
// written to unless named, nor reopened. Naming it (W...) records there.
func (c *ctx) recordWork(s *workspace.Session, pos []string, what string) (string, []string, error) {
	named := len(pos) > 0 && isID(pos[0], "W")
	id, rest, err := c.workArg(s, pos)
	if err != nil || named {
		return id, rest, err
	}
	if w, _ := s.Store.Work(id); w.Status == "closed" {
		why := "it is your focus"
		if os.Getenv("VHWB_WORK") != "" {
			why = "VHWB_WORK names it"
		}
		return "", nil, usageErr("%s is closed (%s); nothing was %s.\nName it to record there anyway (it stays closed): vhwb <command> %s ...   or choose open work: vhwb work focus W   (or vhwb work reopen %s)", id, why, what, id, id)
	}
	return id, rest, nil
}

// text joins positional words, or reads a file / stdin.
func (c *ctx) text(pos []string, file string) (string, error) {
	switch {
	case file == "-" || (file == "" && len(pos) == 1 && pos[0] == "-"):
		b, err := io.ReadAll(c.stdin)
		return string(b), err
	case file != "":
		p := file
		if !filepath.IsAbs(p) {
			p = filepath.Join(c.cwd(), p)
		}
		b, err := os.ReadFile(p)
		return string(b), err
	}
	return strings.Join(pos, " "), nil
}
