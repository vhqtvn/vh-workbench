// Command interleave replays `vhwb handoff` with another action placed at a
// chosen point inside it, against real vhwb binaries, and checks whether the
// published assignment, its package and later reports still agree.
//
// It treats vhwb as a black box. The handoff process runs with a `git`
// wrapper first on PATH; the wrapper logs every git call and blocks at the
// one you choose. While it is blocked, this tool looks at what any other
// process can see, performs the owner action you chose (revise, correct,
// commit, kill the handoff, or nothing), and then lets the handoff continue.
// Git calls are the only places the handoff can be stopped from outside, so
// they are the available "points" — listed with -list.
//
//	go run ./tools/interleave -list
//	go run ./tools/interleave -bin old -pause-at "diff --name-only" -action revise
//	go run ./tools/interleave -bin new -pause 9 -action kill
//	go run ./tools/interleave -html /tmp/interleave.html     # every point × action, both binaries
//
// "old" is built from -old-rev (default the commit before the fix), "new"
// from the working tree. Nothing here is simulated: every fact shown is
// read back from the binaries' own output.
//
// Limit: the old binary's objective/package mismatch needs a revision
// between its assignment insert and its first overview query, where no git
// call happens, so it cannot be placed from outside; the deterministic
// in-process tests in internal/handoff cover it. What this tool does show
// from outside is the published-without-package state (kill at the git call
// inside the overview) and execution attribution.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type binary struct{ Name, Path, Label string }

func main() {
	oldRev := flag.String("old-rev", "9c0f28f", "commit to build the 'old' binary from")
	oldBin := flag.String("old", "", "use this binary as 'old' instead of building -old-rev")
	newBin := flag.String("new", "", "use this binary as 'new' instead of building the working tree")
	which := flag.String("bin", "both", "old | new | both")
	list := flag.Bool("list", false, "list the git calls a handoff makes (the points you can pause at) and exit")
	pause := flag.Int("pause", 0, "pause at the Nth git call of the handoff (see -list)")
	pauseAt := flag.String("pause-at", "diff --name-only", "pause at the first git call containing this text (ignored when -pause is set)")
	action := flag.String("action", "revise", "what happens during the pause: none | revise | correct | commit | kill")
	dirty := flag.Bool("dirty", false, "make the working tree dirty before the handoff (exercises patch capture)")
	then := flag.Bool("then", true, "afterwards, let the participant run a check for the assignment and prepare a second handoff")
	html := flag.String("html", "", "run every point × action for the selected binaries and write an interactive page here")
	flag.Parse()

	work, err := os.MkdirTemp("", "interleave-")
	check(err)
	defer os.RemoveAll(work)

	var bins []binary
	if *which == "old" || *which == "both" {
		p := *oldBin
		if p == "" {
			p = buildRev(work, *oldRev)
		}
		bins = append(bins, binary{"old", p, "old (" + *oldRev + ")"})
	}
	if *which == "new" || *which == "both" {
		p := *newBin
		if p == "" {
			p = buildTree(work)
		}
		bins = append(bins, binary{"new", p, "new (working tree)"})
	}

	opt := options{Dirty: *dirty, Then: *then}
	if *html != "" {
		var all []result
		for _, b := range bins {
			calls := dryRun(work, b, opt)
			for i := range calls {
				for _, act := range []string{"none", "revise", "correct", "commit", "kill"} {
					o := opt
					o.Pause, o.Action = i+1, act
					all = append(all, replay(work, b, o))
				}
			}
			fmt.Fprintf(os.Stderr, "%s: %d points × 5 actions\n", b.Label, len(calls))
		}
		writeHTML(*html, bins, all)
		fmt.Printf("wrote %s (%d replays)\n", *html, len(all))
		return
	}

	for _, b := range bins {
		calls := dryRun(work, b, opt)
		if *list {
			fmt.Printf("%s — git calls made by `vhwb handoff` (pause points):\n", b.Label)
			for i, c := range calls {
				fmt.Printf("  %2d  git %s\n", i+1, c)
			}
			fmt.Println()
			continue
		}
		o := opt
		o.Action = *action
		o.Pause = *pause
		if o.Pause == 0 {
			for i, c := range calls {
				if strings.Contains(c, *pauseAt) {
					o.Pause = i + 1
					break
				}
			}
			if o.Pause == 0 {
				fmt.Printf("%s: no git call contains %q; use -list\n\n", b.Label, *pauseAt)
				continue
			}
		}
		fmt.Print(replay(work, b, o).Text)
		fmt.Println()
	}
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "interleave:", err)
		os.Exit(1)
	}
}

func repoRoot() string {
	out, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	check(err)
	return strings.TrimSpace(string(out))
}

func buildTree(work string) string {
	out := filepath.Join(work, "vhwb-new")
	cmd := exec.Command("go", "build", "-o", out, "./cmd/vhwb")
	cmd.Dir = repoRoot()
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	b, err := cmd.CombinedOutput()
	if err != nil {
		check(fmt.Errorf("building the working tree: %v\n%s", err, b))
	}
	return out
}

func buildRev(work, rev string) string {
	src := filepath.Join(work, "src-"+rev)
	check(os.MkdirAll(src, 0o755))
	sh := fmt.Sprintf("git -C %q archive %q | tar -x -C %q", repoRoot(), rev, src)
	if b, err := exec.Command("sh", "-c", sh).CombinedOutput(); err != nil {
		check(fmt.Errorf("extracting %s: %v\n%s", rev, err, b))
	}
	out := filepath.Join(work, "vhwb-"+rev)
	cmd := exec.Command("go", "build", "-o", out, "./cmd/vhwb")
	cmd.Dir = src
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		check(fmt.Errorf("building %s: %v\n%s", rev, err, b))
	}
	return out
}

type options struct {
	Pause  int
	Action string
	Dirty  bool
	Then   bool
}

// world is one throwaway repository and workbench home.
type world struct {
	dir, home, repo, shim string
	bin                   binary
	env                   []string
	trace                 []string
}

func newWorld(work string, b binary) *world {
	dir, err := os.MkdirTemp(work, "w-")
	check(err)
	w := &world{dir: dir, home: filepath.Join(dir, "home"), repo: filepath.Join(dir, "repo"), shim: filepath.Join(dir, "shim"), bin: b}
	w.env = append(os.Environ(), "VHWB_HOME="+w.home, "VHWB_ACTOR=", "VHWB_WORK=",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=demo", "GIT_AUTHOR_EMAIL=demo@example.invalid", "GIT_COMMITTER_NAME=demo", "GIT_COMMITTER_EMAIL=demo@example.invalid")
	return w
}

func (w *world) sh(script string) {
	cmd := exec.Command("sh", "-c", script)
	cmd.Dir, cmd.Env = w.repo, w.env
	if b, err := cmd.CombinedOutput(); err != nil {
		check(fmt.Errorf("%s: %v\n%s", script, err, b))
	}
}

// vhwb runs the binary normally (real git) and records it in the trace.
func (w *world) vhwb(who string, args ...string) (string, int) {
	cmd := exec.Command(w.bin.Path, args...)
	cmd.Dir, cmd.Env = w.repo, w.env
	if who != "" && who != "owner" {
		cmd.Env = append(cmd.Env, "VHWB_ACTOR="+who)
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	done := make(chan error, 1)
	check(cmd.Start())
	go func() { done <- cmd.Wait() }()
	code := 0
	select {
	case err := <-done:
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		}
	case <-time.After(8 * time.Second):
		cmd.Process.Kill()
		<-done
		return "BLOCKED: did not finish within 8s (something holds the database)", -1
	}
	return out.String(), code
}

func (w *world) js(args ...string) map[string]any {
	out, _ := w.vhwb("", append(args, "--json")...)
	var v map[string]any
	json.Unmarshal([]byte(out), &v)
	return v
}

// setup: one work item at r1 and an execution on an earlier commit, so that
// building the package compares sources (which makes a git call).
func (w *world) setup(o options) {
	check(os.MkdirAll(w.repo, 0o755))
	w.sh("git init -q -b main && echo 'v1' > reader.txt && git add . && git commit -q -m one")
	w.vhwb("", "init", "--name", "demo")
	w.vhwb("", "work", "create", "Reduce reconnect latency below 200 ms")
	w.vhwb("", "run", "--quiet", "--checks", "baseline", "--", "true")
	w.sh("echo 'v2' > reader.txt && git commit -q -am two")
	if o.Dirty {
		w.sh("echo 'uncommitted' >> reader.txt")
	}
}

const shimScript = `#!/bin/sh
d=%q
n=$(( $(cat "$d/count" 2>/dev/null || echo 0) + 1 ))
echo "$n" > "$d/count"
printf '%%s\n' "$*" >> "$d/log"
if [ "$n" = "$(cat "$d/pause" 2>/dev/null)" ]; then
  : > "$d/paused"
  while [ ! -e "$d/resume" ]; do sleep 0.02; done
fi
exec %q "$@"
`

func (w *world) installShim(pause int) {
	real, err := exec.LookPath("git")
	check(err)
	check(os.MkdirAll(w.shim, 0o755))
	check(os.WriteFile(filepath.Join(w.shim, "git"), []byte(fmt.Sprintf(shimScript, w.shim, real)), 0o755))
	os.Remove(filepath.Join(w.shim, "log"))
	os.Remove(filepath.Join(w.shim, "count"))
	os.WriteFile(filepath.Join(w.shim, "pause"), []byte(strconv.Itoa(pause)), 0o644)
}

func (w *world) calls() []string {
	b, _ := os.ReadFile(filepath.Join(w.shim, "log"))
	var out []string
	for _, l := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		if l != "" {
			out = append(out, strings.TrimPrefix(l, "--no-optional-locks "))
		}
	}
	return out
}

var handoffArgs = []string{"handoff", "--to", "agent:a", "--purpose", "implement", "--json"}

func dryRun(work string, b binary, o options) []string {
	w := newWorld(work, b)
	w.setup(o)
	w.installShim(-1)
	cmd := exec.Command(b.Path, handoffArgs...)
	cmd.Dir = w.repo
	cmd.Env = append(w.env, "PATH="+w.shim+string(os.PathListSeparator)+os.Getenv("PATH"))
	cmd.Run()
	return w.calls()
}

type property struct {
	Name, Detail string
	OK           bool
	NA           bool
}

type result struct {
	Bin      string     `json:"bin"`
	Pause    int        `json:"pause"`
	Action   string     `json:"action"`
	Calls    []string   `json:"calls"`
	AtPause  string     `json:"atPause"`
	Trace    []string   `json:"trace"`
	Facts    []string   `json:"facts"`
	Props    []property `json:"props"`
	Text     string     `json:"text"`
	Failures int        `json:"failures"`
}

var pkgObjective = regexp.MustCompile(`(?m)^## Objective \(revision r(\d+)[^\n]*\n\n([^\n]*)`)

func replay(work string, b binary, o options) result {
	w := newWorld(work, b)
	w.setup(o)
	w.installShim(o.Pause)
	r := result{Bin: b.Name, Pause: o.Pause, Action: o.Action}
	trace := func(f string, a ...any) { r.Trace = append(r.Trace, fmt.Sprintf(f, a...)) }

	cmd := exec.Command(b.Path, handoffArgs...)
	cmd.Dir = w.repo
	cmd.Env = append(w.env, "PATH="+w.shim+string(os.PathListSeparator)+os.Getenv("PATH"))
	var hout bytes.Buffer
	cmd.Stdout, cmd.Stderr = &hout, &hout
	check(cmd.Start())
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	paused := false
	deadline := time.Now().Add(10 * time.Second)
	for !paused && time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(w.shim, "paused")); err == nil {
			paused = true
			break
		}
		select {
		case <-done:
			deadline = time.Time{}
			done <- nil
		case <-time.After(10 * time.Millisecond):
		}
	}
	killed := false
	if paused {
		calls := w.calls()
		trace("handoff is paused inside git call #%d: git %s", o.Pause, calls[len(calls)-1])
		// What any other process can see at this moment.
		v := w.js("work", "show", "W1")
		var seen []string
		for _, a := range list(v["assignments"]) {
			am := a.(map[string]any)
			pk := "package stored"
			if s, _ := am["package_sha"].(string); s == "" {
				pk = "NO PACKAGE"
			}
			seen = append(seen, fmt.Sprintf("%s (objective r%v, %s, awaiting report: %v)", am["id"], am["intent_rev"], pk, am["awaiting_report"]))
		}
		if len(seen) == 0 {
			r.AtPause = "no assignment is visible yet"
		} else {
			r.AtPause = "visible now: " + strings.Join(seen, "; ")
		}
		trace("another process sees: %s", r.AtPause)
		switch o.Action {
		case "revise":
			out, code := w.vhwb("", "revise", "--base", "1", "--reason", "trial: position is lost", "Keep the reading position when reading in the middle")
			trace("owner: vhwb revise --base 1 … → exit %d %s", code, firstLine(out))
		case "correct":
			out, code := w.vhwb("", "correct", "CORRECTION-X: never change the wire protocol")
			trace("owner: vhwb correct … → exit %d %s", code, firstLine(out))
		case "commit":
			w.sh("echo v3 > reader.txt && git commit -q -am three")
			trace("someone commits to the branch")
		case "kill":
			cmd.Process.Kill()
			killed = true
			trace("the handoff process is killed")
		default:
			trace("nothing happens")
		}
		os.WriteFile(filepath.Join(w.shim, "resume"), nil, 0o644)
	} else {
		trace("the handoff made fewer than %d git calls; it ran without a pause", o.Pause)
	}
	err := <-done
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	}
	r.Calls = w.calls()
	var hv map[string]any
	json.Unmarshal(hout.Bytes(), &hv)
	aid := ""
	if a, ok := hv["assignment"].(map[string]any); ok {
		aid, _ = a["id"].(string)
	}
	switch {
	case killed:
		trace("handoff: killed, no output")
	case aid != "":
		trace("handoff finished: exit %d, published %s", code, aid)
	default:
		trace("handoff finished: exit %d, %s", code, firstLine(hout.String()))
	}
	r.evaluate(w, o, aid, hv, killed)
	r.render(b, o)
	return r
}

func list(v any) []any { a, _ := v.([]any); return a }
func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 140 {
		s = s[:140] + "…"
	}
	return s
}
func str(v any, k string) string { m, _ := v.(map[string]any); s, _ := m[k].(string); return s }
func num(v any, k string) int    { m, _ := v.(map[string]any); f, _ := m[k].(float64); return int(f) }

// evaluate checks the properties against what the binary itself reports.
func (r *result) evaluate(w *world, o options, aid string, hv map[string]any, killed bool) {
	add := func(name string, ok bool, f string, a ...any) {
		r.Props = append(r.Props, property{Name: name, OK: ok, Detail: fmt.Sprintf(f, a...)})
	}
	na := func(name, why string) { r.Props = append(r.Props, property{Name: name, NA: true, Detail: why}) }

	v := w.js("work", "show", "W1")
	cur := num(v["objective"], "rev")
	texts := map[int]string{}
	for _, h := range list(v["objective_history"]) {
		texts[num(h, "rev")] = str(h, "text")
	}
	r.Facts = append(r.Facts, fmt.Sprintf("current objective: r%d", cur))

	// Every assignment others can see must have a package, and an assignment
	// without one must not look like someone who simply has not reported.
	for _, a := range list(v["assignments"]) {
		id := str(a, "id")
		pkg, code := w.vhwb("", "show", id, "--raw")
		stored := code == 0 && strings.TrimSpace(pkg) != ""
		awaiting, _ := a.(map[string]any)["awaiting_report"].(bool)
		r.Facts = append(r.Facts, fmt.Sprintf("assignment %s: recorded objective r%d, package stored: %v, shown as awaiting a report: %v", id, num(a, "intent_rev"), stored, awaiting))
		add("published ⇒ package exists", stored || !awaiting, "%s: package stored=%v, awaiting=%v", id, stored, awaiting)
	}
	if aid == "" {
		if killed {
			r.Facts = append(r.Facts, "the handoff was killed before reporting an assignment")
		} else {
			r.Facts = append(r.Facts, "the handoff published no assignment")
		}
		for _, n := range []string{"package objective = recorded objective", "check agrees with package", "owner's correction reaches participant", "execution attribution"} {
			na(n, "no assignment was handed over")
		}
		return
	}
	a := hv["assignment"]
	pkg := str(hv, "package")
	rec := num(a, "intent_rev")
	m := pkgObjective.FindStringSubmatch(pkg)
	prev, ptext := 0, ""
	if m != nil {
		prev, _ = strconv.Atoi(m[1])
		ptext = m[2]
	}
	r.Facts = append(r.Facts, fmt.Sprintf("%s: recorded under r%d; its package states r%d: %q", aid, rec, prev, ptext))
	add("package objective = recorded objective", prev == rec && ptext == texts[rec],
		"record r%d %q, package r%d %q", rec, texts[rec], prev, ptext)

	c := w.js("check", aid)
	changed, _ := c["objective_changed"].(bool)
	add("check agrees with package", changed == (prev != cur),
		"package r%d, current r%d, check says objective changed: %v", prev, cur, changed)

	if o.Action == "correct" {
		in := strings.Contains(pkg, "CORRECTION-X")
		reported := false
		for _, e := range list(c["corrections_since"]) {
			reported = reported || strings.Contains(str(e, "body"), "CORRECTION-X")
		}
		add("owner's correction reaches participant", in || reported, "in package: %v, reported by check: %v", in, reported)
	} else {
		na("owner's correction reaches participant", "no correction in this replay")
	}

	if !o.Then {
		na("execution attribution", "-then=false")
		return
	}
	// The participant keeps working on its assignment after the objective moves on.
	if cur == rec {
		w.vhwb("", "revise", "--reason", "moved on later", "Keep the reading position (later revision)")
		cur++
		r.Trace = append(r.Trace, fmt.Sprintf("owner: revises again → r%d (so the assignment is now for an earlier objective)", cur))
	}
	out, _ := w.vhwb("agent:a", "run", "--for", aid, "--checks", "reconnect test", "--", "true")
	xid := regexp.MustCompile(`X\d+`).FindString(out)
	r.Trace = append(r.Trace, fmt.Sprintf("participant: vhwb run --for %s … → %s", aid, xid))
	second := w.js("handoff", "--to", "agent:b", "--purpose", "continue")
	line := ""
	for _, l := range strings.Split(str(second, "package"), "\n") {
		if strings.HasPrefix(l, "- "+xid+":") {
			line = l
		}
	}
	r.Facts = append(r.Facts, fmt.Sprintf("next package describes %s as: %s", xid, strings.TrimPrefix(line, "- ")))
	mentionsAssigned := strings.Contains(line, fmt.Sprintf("r%d", rec))
	add("execution attribution", line != "" && (rec == cur || mentionsAssigned),
		"%s ran for %s (issued under r%d) while r%d was current; the next package mentions r%d: %v", xid, aid, rec, cur, rec, mentionsAssigned)
}

func (r *result) render(b binary, o options) {
	var s strings.Builder
	fmt.Fprintf(&s, "== %s   pause at git call #%d   action: %s\n", b.Label, o.Pause, o.Action)
	for i, c := range r.Calls {
		mark := " "
		if i+1 == o.Pause {
			mark = "▶"
		}
		fmt.Fprintf(&s, "   %s %2d  git %s\n", mark, i+1, c)
	}
	s.WriteString("  timeline\n")
	for _, t := range r.Trace {
		fmt.Fprintf(&s, "    - %s\n", t)
	}
	s.WriteString("  facts (read back from vhwb)\n")
	for _, f := range r.Facts {
		fmt.Fprintf(&s, "    - %s\n", f)
	}
	s.WriteString("  properties\n")
	for _, p := range r.Props {
		v := "ok  "
		if p.NA {
			v = "n/a "
		} else if !p.OK {
			v = "FAIL"
			r.Failures++
		}
		fmt.Fprintf(&s, "    %s %-40s %s\n", v, p.Name, p.Detail)
	}
	r.Text = s.String()
}
