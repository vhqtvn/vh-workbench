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

type command struct {
	name    string
	args    string
	summary string
	run     func(c *ctx, args []string) error
}

var commands []command

func init() {
	commands = []command{
		{"init", "[dir] [--name N] [--write-project-file]", "register a directory as a new project", cmdInit},
		{"open", "[dir] [--project ID] [--unbind]", "bind a worktree, clone or moved copy to an existing project", cmdOpen},
		{"projects", "", "list registered projects and their workspaces", cmdProjects},
		{"status", "", "where am I: project, source, current work, what is open", cmdStatus},
		{"work", "create|list|show|focus|seen|park|close|reopen ...", "create and inspect work items", cmdWork},
		{"note", "[W] TEXT", "keep a private thought (never changes the objective, never handed off)", cmdNote},
		{"correct", "[W] TEXT | --re N TEXT | --withdraw N REASON", "tell every current and future participant something they must respect; replace or withdraw an earlier correction", cmdCorrect},
		{"add", "KIND [W] TEXT [--for A] [--re ID]", "record an observation, hypothesis, proposal, decision, candidate or outcome", cmdAdd},
		{"revise", "[W] TEXT --reason WHY [--base N]", "change the objective (a new revision; history is kept)", cmdRevise},
		{"handoff", "[W] --to WHO [--purpose P] [--brief TEXT]", "create an assignment and print its context package", cmdHandoff},
		{"check", "A", "has the objective or source moved since assignment A was prepared?", cmdCheck},
		{"report", "A --status S [-m TEXT | --file F]", "deliver a result against assignment A (alias: receive)", cmdReport},
		{"receive", "A --status S [-m TEXT | --file F]", "same as report, for a result brought in from elsewhere", cmdReport},
		{"reconcile", "R VERDICT [-m NOTE]", "judge how a result bears on the current objective", cmdReconcile},
		{"withdraw", "A [-m NOTE]", "stop expecting a report on an assignment", cmdWithdraw},
		{"attach", "[W] PATH|URL [--copy] [--label L] [--for A]", "reference a file, artifact or URL as material", cmdAttach},
		{"run", "[W] [--for A] [--checks TEXT] [--input PATH] -- CMD...", "run a real command and record what actually happened", cmdRun},
		{"show", "ID [--raw] [--patch]", "open any item in full: W, A, R, X, F or N", cmdShow},
		{"serve", "[--addr HOST:PORT | --socket PATH]", "serve the owner's web view from this binary", cmdServe},
		{"agent", "show | install [--target T]", "instructions that let a coding agent use the workbench", cmdAgent},
		{"doctor", "", "check the installation and every registered project", cmdDoctor},
		{"version", "", "print version and build metadata", cmdVersion},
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
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		usage(stdout)
		return 0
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
	fmt.Fprintf(stderr, "vhwb: unknown command %q (try `vhwb help`)\n", args[0])
	return 2
}

func usage(w io.Writer) {
	fmt.Fprint(w, "vhwb — a personal workbench for work done by you and by AI\n\nusage: vhwb <command> [flags]\n\n")
	for _, c := range commands {
		if c.name == "receive" {
			continue
		}
		fmt.Fprintf(w, "  %-10s %s\n", c.name, c.summary)
	}
	fmt.Fprint(w, "\nEvery command accepts --json, -C DIR and --as ACTOR. `vhwb <command> -h` shows its flags.\nState lives in $VHWB_HOME (default ~/.vhwb); a project repository is not modified unless you ask.\n")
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
