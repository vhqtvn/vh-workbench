package cli

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/vhqtvn/vh-workbench/internal/discover"
)

// Discovery is checked three ways: every capability is reachable from the
// installed binary without creating state; every command, flag and
// document section that any shipped text points at exists; and a set of
// representative tasks, phrased the way a participant who does not know the
// command names would, finds the capability that does it.

func TestEveryCommandIsDescribedAndHelpCreatesNothing(t *testing.T) {
	e := newEnv(t)
	dir := e.repo("p")
	for _, cmd := range commands {
		if cmd.hidden {
			continue
		}
		if cmd.summary == "" || (cmd.about == "" && cmd.name != "version") {
			t.Errorf("%s: no summary or no description of when to use it", cmd.name)
		}
		for _, s := range cmd.see {
			if !resolves(s) {
				t.Errorf("%s: see %q does not resolve", cmd.name, s)
			}
		}
		for _, args := range [][]string{{"help", cmd.name}, {cmd.name, "-h"}, {cmd.name, "--help"}} {
			out, errb, code := e.run(dir, args...)
			if code != 0 || !strings.Contains(out, "vhwb "+cmd.name) {
				t.Errorf("vhwb %v: exit %d\n%s%s", args, code, out, errb)
			}
		}
		for _, sub := range cmd.subs {
			if out, _, code := e.run(dir, cmd.name, sub, "-h"); code != 0 || !strings.Contains(out, "vhwb "+cmd.name+" "+sub) {
				t.Errorf("vhwb %s %s -h: exit %d\n%s", cmd.name, sub, code, out)
			}
		}
	}
	for _, args := range [][]string{{"guide"}, {"guide", "--json"}, {"docs"}, {"docs", "design"}, {"find", "anything at all"}, {"help"}} {
		if _, errb, code := e.run(dir, args...); code != 0 {
			t.Errorf("vhwb %v: exit %d: %s", args, code, errb)
		}
	}
	if _, err := os.Stat(e.home); err == nil {
		t.Fatal("discovery commands created the vhwb home")
	}
	// Flags come from the commands themselves.
	h := e.js(dir, "help", "handoff")
	names := map[string]bool{}
	for _, f := range list(h, "command", "flags") {
		names[str(f, "name")] = true
	}
	if !names["to"] || !names["budget"] || !names["purpose"] {
		t.Fatalf("handoff flags not read from its flag set: %v", names)
	}
}

func resolves(ref string) bool {
	if topic, ok := strings.CutPrefix(ref, "docs "); ok {
		name, anchor, _ := strings.Cut(topic, "#")
		for _, d := range documents() {
			if d.Name == name {
				if anchor == "" {
					return true
				}
				for _, s := range sections(d) {
					if s.Anchor == anchor {
						return true
					}
				}
			}
		}
		return false
	}
	_, ok := lookup(strings.Fields(ref)[0])
	return ok
}

var codeSpan = regexp.MustCompile("`[^`]+`")

// vhwbCall is `vhwb` used as a command: at the start, or after a space or
// shell punctuation, not inside a path or a word.
var vhwbCall = regexp.MustCompile("(^|[\\s$(\"'`|;])vhwb ([^`|;]*)")

// commandLines extracts the text that shows vhwb being run: inline code,
// indented and fenced code, and (for Go-held text) everything.
func commandLines(text string, everything bool) []string {
	var out []string
	fence := false
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fence = !fence
			continue
		}
		if everything {
			out = append(out, line)
			continue
		}
		if fence || strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "\t") {
			// In a code block, vhwb is a command where a command line or a
			// shell prompt starts, not in a description next to it.
			if t := strings.TrimLeft(strings.TrimSpace(line), "$ "); strings.HasPrefix(t, "vhwb ") {
				out = append(out, t)
			}
			continue
		}
		for _, m := range codeSpan.FindAllString(line, -1) {
			out = append(out, strings.Trim(m, "`"))
		}
	}
	return out
}

// checkRefs reports every `vhwb CMD [SUB] --flag` in text that names a
// command, subcommand, flag or document section that does not exist.
func checkRefs(t *testing.T, where, text string, everything bool) {
	t.Helper()
	flagCache := map[string]map[string]bool{}
	flagsFor := func(cmd command, sub string) map[string]bool {
		k := cmd.name + " " + sub
		if m, ok := flagCache[k]; ok {
			return m
		}
		m := map[string]bool{"json": true, "as": true, "C": true, "h": true, "help": true}
		for _, f := range flagsOf(cmd, sub) {
			m[f.Name] = true
		}
		flagCache[k] = m
		return m
	}
	for _, line := range commandLines(text, everything) {
		for _, m := range vhwbCall.FindAllStringSubmatch(line, -1) {
			part := m[2]
			toks := strings.Fields(strings.NewReplacer("[", " ", "]", " ", "|", " | ", "\"", " ", "'", " ", "(", " ", ")", " ", ",", " ").Replace(part))
			if len(toks) == 0 {
				continue
			}
			name := toks[0]
			if strings.HasPrefix(name, "-") || strings.HasPrefix(name, "<") || strings.HasPrefix(name, "%") || strings.ToUpper(name) == name {
				continue // `vhwb --version`, `vhwb <command>`, `vhwb CMD`
			}
			cmd, ok := lookup(name)
			if !ok {
				if everything || regexp.MustCompile(`^[a-z]+$`).MatchString(name) {
					t.Errorf("%s: `vhwb %s` is not a command (in %q)", where, name, strings.TrimSpace(line))
				}
				continue
			}
			rest, sub := toks[1:], ""
			if len(cmd.subs) > 0 && len(rest) > 0 {
				for _, s := range cmd.subs {
					if s == rest[0] {
						sub = s
					}
				}
			}
			if name == "docs" && len(rest) > 0 && strings.Contains(rest[0], "#") && !resolves("docs "+rest[0]) {
				t.Errorf("%s: `vhwb docs %s` does not resolve", where, rest[0])
			}
			if name == "help" && len(rest) > 0 && !strings.HasPrefix(rest[0], "<") && strings.ToUpper(rest[0]) != rest[0] && !resolves(rest[0]) {
				t.Errorf("%s: `vhwb help %s` names no command", where, rest[0])
			}
			for _, tok := range rest {
				if tok == "--" || tok == "|" || tok == "#" || tok == "&&" || tok == ";" {
					break
				}
				if !regexp.MustCompile(`^--?[A-Za-z]`).MatchString(tok) {
					continue
				}
				f := strings.TrimLeft(strings.SplitN(tok, "=", 2)[0], "-")
				f = strings.TrimRight(f, ".:;`")
				if f != "" && !flagsFor(cmd, sub)[f] {
					t.Errorf("%s: `vhwb %s %s` has no flag --%s (in %q)", where, name, sub, f, strings.TrimSpace(line))
				}
			}
		}
	}
}

func TestShippedTextNamesOnlyRealCommandsFlagsAndSections(t *testing.T) {
	for _, d := range documents() {
		checkRefs(t, "doc "+d.Name, d.text, d.Kind == "example")
	}
	for _, cmd := range commands {
		checkRefs(t, "command "+cmd.name, "vhwb "+cmd.name+" "+cmd.args+"\n"+strings.Join(cmd.examples, "\n"), true)
		checkRefs(t, "command "+cmd.name+" about", cmd.about, false)
	}
	// What participants actually receive: a package, check, work show and
	// the guide, rendered from a real history.
	e := newEnv(t)
	dir := story(e)
	pkg := str(e.js(dir, "handoff", "--to", "agent:x", "--purpose", "continue"), "package")
	checkRefs(t, "package", pkg, false)
	checkRefs(t, "check", e.ok(dir, "check", "A11"), false)
	checkRefs(t, "work show", e.ok(dir, "work", "show"), false)
	checkRefs(t, "guide", e.ok(dir, "guide"), false)
}

// The representative tasks, worded by what the participant wants. Each
// must find its capability among the first few results.
func TestRepresentativeTasksFindTheirCapability(t *testing.T) {
	items := capabilityItems()
	for _, c := range []struct {
		query, want string
		within      int
	}{
		{"continue work after an earlier session ran out of context", "handoff", 2},
		{"why is an execution shown as stale", "design#3-source-identity-is-a-snapshot-not-a-branch", 3},
		{"keep a private thought without issuing an instruction", "note", 1},
		// Rank 3: a dogfood entry quotes this sentence verbatim, and show ties
		// the README section on work show to 0.01 of a point; any edit to
		// either text flips them. Not a ranking to tune prose against.
		{"find the original command output associated with a report", "show", 3},
		{"is a previous result still relevant after the owner changed the objective", "reconcile", 2},
		{"independent investigation without inheriting a previous reviewer's conclusions", "handoff", 3},
		{"replace an earlier correction", "correct", 1},
		{"what is different between two test runs", "compare", 2},
		// Either section of known gaps answers this.
		{"what are the known limitations", "design#known-gaps|design#limits-of-privacy-comparison-and-source-checks", 3},
		{"open the web view through a reverse proxy socket", "serve", 1},
		{"troubleshoot a broken installation", "doctor", 2},
		{"record test results as evidence rather than a claim", "run", 2},
		{"bind a git worktree to the same project", "open", 2},
	} {
		hits := discover.Search(items, c.query, c.within)
		found := false
		for _, h := range hits {
			for _, w := range strings.Split(c.want, "|") {
				found = found || h.ID == w
			}
		}
		if !found {
			var got []string
			for _, h := range discover.Search(items, c.query, 5) {
				got = append(got, h.ID)
			}
			t.Errorf("%q: want %s in the first %d, got %v", c.query, c.want, c.within, got)
		}
	}
}

func TestSearchRespectsWhoIsAskingAndWhy(t *testing.T) {
	e := newEnv(t)
	dir := story(e)
	// The owner finds their own private note; a participant does not.
	if out := e.ok(dir, "find", "--work", "cache layer"); !strings.Contains(out, "N3") {
		t.Fatalf("owner does not find their private note:\n%s", out)
	}
	mustNotContain(t, e.ok(dir, "find", "--work", "--json", "--as", "agent:x", "cache layer suspect"), "\"N3\"", "PRIVATE-DOUBT", "bias anyone")

	// An independent participant finds raw material but none of the earlier
	// interpretations, whether it names its assignment or not.
	e.ok(dir, "handoff", "--to", "agent:fresh", "--purpose", "investigate") // A11
	for _, args := range [][]string{
		{"find", "--work", "--json", "--as", "agent:fresh", "DNS caching delay fixed"},
		{"find", "--json", "--for", "A11", "DNS caching delay fixed"},
	} {
		out := e.ok(dir, args...)
		mustNotContain(t, out, "INTERPRETATION-H", "INTERPRETATION-R", "\"R7\"", "\"N6\"", "PRIVATE-DOUBT")
		var v map[string]any
		json.Unmarshal([]byte(out), &v)
		if !strings.Contains(str(v, "searched"), "independent participant of A11") {
			t.Fatalf("%v: not searched as an independent participant: %s", args, str(v, "searched"))
		}
	}
	mustContain(t, e.ok(dir, "find", "--work", "--as", "agent:fresh", "viewport jumps"), "N8") // observations are raw material
	// A non-independent participant does see earlier reports.
	mustContain(t, e.ok(dir, "find", "--work", "--as", "agent:other", "caching DNS"), "R7")
}

func TestUnknownCommandSuggestsWhatMatches(t *testing.T) {
	e := newEnv(t)
	msg := e.fails(2, e.base, "resume")
	mustContain(t, msg, "unknown command \"resume\"", "vhwb find")
	msg = e.fails(2, e.base, "takeover")
	mustContain(t, msg, "vhwb find")
	// A common slip: a flag before the command.
	var errb strings.Builder
	if code := Run([]string{"-C", e.base, "status"}, strings.NewReader(""), &strings.Builder{}, &errb); code != 2 || !strings.Contains(errb.String(), "flags go after the command") {
		t.Fatalf("flag before command: exit %d, %s", code, errb.String())
	}
}

// From the live evaluation: a participant asking about a "benchmark" must
// find a run labelled "bench", and a private note must not be revealed by
// the way it is refused.
func TestFindingsFromTheLiveDiscoveryEvaluation(t *testing.T) {
	e := newEnv(t)
	dir := story(e)
	e.ok(dir, "run", "--quiet", "--checks", "bench: 20 reconnects, prints p50/p95", "--", "true")
	out := e.ok(dir, "find", "--work", "-n", "3", "benchmark reconnect latency")
	if !strings.Contains(out, "bench: 20 reconnects") && !strings.Contains(out, "X11") {
		t.Fatalf("a benchmark run was not found by 'benchmark':\n%s", out)
	}
	private := e.fails(1, dir, "show", "N3", "--as", "agent:x")
	missing := e.fails(1, dir, "show", "N999", "--as", "agent:x")
	if strings.Replace(private, "N3", "N999", 1) != missing {
		t.Fatalf("a private note is refused differently from a missing one:\n%s\n%s", private, missing)
	}
	mustContain(t, e.ok(dir, "guide"), "Resuming work after a session ran out of context")
}
