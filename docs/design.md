# Design

How vhwb is built and why. Each decision says what would make it worth
revisiting. Status words: **requirement** (from the product definition),
**hypothesis** (a bet that use should confirm), **choice** (convenient now,
cheap to change).

## Shape

One Go module, one static binary, pure-Go SQLite (`modernc.org/sqlite`),
`CGO_ENABLED=0`. Every command is a short-lived process: open the stores, do
one thing, exit. There is no daemon; `vhwb serve` is an optional viewer over
the same stores and nothing depends on it running.

    cli ─┬─ workspace ── registry      which directory is which project
         │       └────── store         facts about one project's work
         ├─ view      derives the current picture from those facts
         ├─ handoff   selects a context package for one assignment
         ├─ gitx      source identity      artifact   blobs by hash
         └─ web       the same views over HTTP

## Where data lives

    $VHWB_HOME/  (default ~/.vhwb, mode 0700)
        config.yml                      optional: owner name, default handoff budget
        registry.sqlite                 projects, workspace bindings, focus, hashes of files vhwb wrote into projects
        projects/<project-id>/
            state.sqlite                work, intents, entries, assignments, results, executions, references
            artifacts/<aa>/<sha256>     handoff packages, captured output, dirty patches, copied material

    <repo>/.vhwb/project.yml            optional, created only by `init --write-project-file`: id, name, references

Nothing else is created. `personal/`, `local/`, `work/`, `cache/`, `backups/`
from the original proposal have no producer or consumer yet, so they do not
exist; add each with the first feature that needs it.

A project's state is not in its repository (**choice**, following the
requirement that runtime databases and private notes stay out of tracked
files). The cost: cloning a repository does not bring its work history. What
*should* travel with a repository — mission, decisions, methods — is plain
files the project already owns; `project.yml` `references:` points handoffs at
them. Revisit when work state needs to move between machines: an explicit
export/import of one work item is the likely next step, not database sync.

## Decisions

### 1. Append-only facts, derived status (hypothesis, load-bearing)

The store holds only things that happened and stay true: an objective
revision was written, an assignment was prepared against revision *n* and
commit *c*, a result was delivered, a command exited 3. Everything that can
*become* untrue is computed when read, in `internal/view`:

| Shown as | Computed from |
|---|---|
| result answers an earlier objective | `assignment.intent_rev < current rev` |
| result arrived late | `result.received_intent_rev > assignment.intent_rev` |
| evidence is from changed source | execution snapshot ≠ snapshot now |
| participant has not reported | open assignment with no result |
| outcome unknown | execution never reached `finished` |
| material missing / changed | hash on disk vs. recorded hash |

So most of the consistency properties are not maintained by code that could
forget to run; there is no status column to forget to update. This replaced
the proposal's larger noun list: Intent revision, Assignment, Result,
Execution and Resource are tables because each has its own identity and
attribution; note, correction, observation, hypothesis, proposal, decision,
candidate and outcome are one `entry` table with a `kind`, because they
differ only in who may write them and where they are shown. Participant,
Application and Method are strings or absent.

*Revisit if* a derived fact becomes expensive to compute, or entries of
different kinds start needing different fields.

### 2. Objective revisions are compare-and-append

`intent(work_id, rev)` is a primary key and a revision inserts `base+1`. Two
revisions from the same base cannot both exist; the loser gets exit status 3
and the current text, and nothing is merged. `vhwb revise` without `--base`
uses the current revision (fine at a terminal); the web form and scripts
always send the base they showed.

### 3. Source identity is a snapshot, not a branch

`gitx.Snapshot` = commit id + branch *label* + every uncommitted path
(modified, deleted, untracked) with a hash of its content. Assignments,
results, executions and attachments each store one. Two snapshots are the
same source only if all of that matches, and `gitx.Changed` can name the
files in which they differ — which is what makes "this evidence is from
earlier source" something the reader can judge instead of a bare flag (added
after the first dogfooding run; see `dogfood.md`).

When a handoff is made from a dirty tree the tracked diff is stored as an
artifact (`vhwb show A --patch`). Untracked file *content* is hashed but not
stored (**choice**: avoids swallowing build output; revisit if a handoff is
ever unreproducible because of it). Staleness is per snapshot, not per
command: vhwb does not know which files a command depended on.

### 4. The registry is the only authority for "this directory is that project"

Project ids are random. A directory is bound by `vhwb init` (new project) or
`vhwb open` (existing). `open` binds without being told the project only when
the directory shares its git common dir with an already bound workspace —
i.e. it is a worktree of the same repository on disk, which is local evidence
a repository cannot forge by editing a file. A `project.yml` id is a hint
used in messages; binding a clone or a moved directory needs
`vhwb open --project ID`. The store also records its own project id and
refuses to open under another.

Worktrees therefore share work and differ in source snapshot, which is what
the snapshot on every record captures.

### 5. Three kinds of statement, kept visibly apart

- **Run by the workbench**: `vhwb run` writes `requested` before starting the
  command, `started` once it is running, `finished` with the real exit status
  and captured output. A crash in between leaves the truth: *unknown*.
- **Said by the owner**: decisions, outcomes, corrections, reconciliations.
- **Claimed by a participant**: reports, observations. Shown as claims, with
  author, never promoted automatically.

A zero exit is recorded against `--checks "<one criterion>"`; nothing in the
tool equates it with the objective being met. That judgment is an owner
`outcome` entry.

### 6. Owner authority is cooperative, not enforced (choice, stated limit)

Commands that carry the owner's authority (revise, note, correct, decision,
outcome, reconcile, withdraw, close, agent install) refuse when the caller
has set `VHWB_ACTOR` to someone else. An agent that ignores its instructions
can simply not set it: this prevents honest mistakes, not hostile agents.
Private notes are likewise hidden from participants by the CLI, not
encrypted. *Revisit if* agents are ever run that should not be trusted with
the owner's shell account; the fix is then OS-level separation, not flags.

### 7. A handoff is a selection with pointers, not a summary

`handoff.Build` is one function. Always included, verbatim: the objective,
why it changed, the owner's corrections in force (and which ones ended), the
brief, the pinned source, and the commands a participant needs. Then
purpose-ordered optional sections, whose items (each a record with an id) are
chosen one at a time, newest first, until the byte budget is reached. A
closing "About this package" section — also returned as JSON — states the
budget, the size, the mandatory part, any overrun (the mandatory part is
never cut), and names every item left out with the command that retrieves
it. `investigate` and `review` omit earlier reports, hypotheses and
proposals and say that they did; their ids are not named either. Private
notes are not an input to the function at all.

There is no model call and no summarisation anywhere in vhwb. The package is
stored exactly as handed over. *Revisit if* budgets for small local models
routinely cut things a participant then has to fetch one by one — the next
step is letting the owner pin specific items into a handoff, before anything
cleverer.

### 8. Agent integration is the CLI plus one instruction file

Any agent that can run shell commands can participate; the package itself
lists the commands. `vhwb agent install` writes one skill file for Claude
Code or OpenCode. It is the only "managed file", tracked by the hash of what
was written: an edited or foreign file is never overwritten without
`--force`, a symlink never followed. No MCP server yet (**choice**): nothing
so far needs more than the CLI. *Revisit if* a runtime cannot run commands.

### 9. The web view runs no scripts and isolates generated content

Management pages are server-rendered with `default-src 'none'`; changes need
a per-process form token, an allowed `Host`, and a same-origin request.
Attached HTML is shown as text, and rendered only inside
`<iframe sandbox="allow-scripts">` with its own CSP (opaque origin, no
network). Requested any other way, the same URL returns plain text, so the
isolation does not depend on a proxy preserving headers.

There is no login. It listens on loopback by default; remote and phone use is
meant to go through something that authenticates (VH-Solara, a tailnet).

### 10. VH-Solara: plug in as a managed view, later

Solara can supervise a process and proxy it as a sandboxed tab from a
project's `.vh-solara/project.jsonc`. `vhwb serve --socket` and
`X-Forwarded-Prefix` handling are in place for that; see the README. Not
verified inside a running Solara.

### 11. Every capability and piece of knowledge has a way to be found (requirement)

Agents first, people second. A participant often knows what it wants and
not what vhwb calls it, and an agent that cannot find a capability builds
its own. So discovery is part of each feature, not a list kept elsewhere:

- **One source per fact.** The command table (`internal/cli/cli.go`) holds
  each command's summary, when to use it (in the words of someone with that
  problem), examples and related items; flags come from the command's own
  flag set; documents are embedded as they are (`docs.go`). Help, `vhwb guide
  --json`, `vhwb find` and the reference tests all read those.
- **Progressive disclosure.** The skill and every package carry only the way
  in — `vhwb guide`, `vhwb find "<what you want>"`, `vhwb help`, `vhwb docs` —
  never the whole manual. The installed binary needs no source checkout.
- **Deterministic and rebuilt on every call.** Plain term weighting over the
  sources (`internal/discover`); no model, embedding or stored index, so it
  works offline and cannot drift.
- **Boundaries hold in search too.** `find --work` searches what the caller
  may see: private notes only for the owner, and no earlier interpretations
  for an independent participant (with `--for A`, or automatically for an
  open investigate/review assignment). This is the same cooperative filtering
  as the rest of the CLI (decision 6), not isolation. Discovery never runs
  project code.
- **Measured by tasks.** Tests check that representative tasks, worded
  without command names, find their capability; that shipped text names only
  real commands, flags and sections; and that discovery creates no state.
  Adding a capability means adding its words and, when it answers a new kind
  of question, a task.

*Revisit if* tasks stop being found by word matching — first by improving the
descriptions, then by more structure, before anything model-based.

## Reused from vh-agent-harness

- `install.sh` (adapted: user bin dir by default, checksum mandatory).
- GoReleaser and Makefile version scheme, `-X` build metadata, release workflow shape, the single aggregate CI job.
- The origin-hash rule for managed files, reduced to one file and kept in the registry instead of a tracked manifest.
- Test patterns: temp git repositories, building the real binary in `TestMain`.
- Lessons, as tests rather than prose: never overwrite without a recorded origin, never follow a non-regular path, do not write state for a partial operation.

Not carried over: template rendering, ownership classes, lineage and render
manifests, roster/governance, the large `doctor`, self-update (see below).

## Known gaps

- **No self-update command.** `install.sh` re-run is the update path. Add `vhwb self-update` once a release exists to test against.
- **No export/import or backup** of a project's state; copy `projects/<id>/` by hand for now.
- **No live local-model run.** Continuation packages are tested structurally, and one implement handoff was run by a live frontier subagent; none on a real small model.
- **No place for reusable methods or tools.** "Has this been measured before?" is answered only by recorded runs and attachments (`vhwb find --work`).
- **Discovery is word matching.** Synonyms that share no prefix are not found; the remedy so far is better command descriptions.
- **linux/arm64 and darwin binaries are cross-compiled and packaged but have not been executed** by the author; CI runs the tests on arm64 Linux and macOS once pushed.
- **Untracked file content is not captured** in dirty handoffs.
- **One owner identity per home**; no notion of several humans.
