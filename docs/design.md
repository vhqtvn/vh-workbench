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
(modified, deleted, untracked) with a hash of its content and, for an
executable file, its executable bit (git hands the bit over; a script that
runs and one refused with 126 are not the same source). The bit is the
owner's, as Git reads it: 0655 is not executable, 0700 is; with
`core.filemode=false` a tracked file's bit is the index's, as Git hands it
over, whatever the filesystem shows. Snapshots
recorded before the bit was have content only (no `modes`); a package does
not call such a run the source handed over, it says the contents matched
and the bits were not recorded. Elsewhere such a snapshot still compares by
content. Assignments,
results, executions and attachments each store one. Two snapshots are the
same source only if all of that matches, and `gitx.Changed` can name the
files in which they differ — which is what makes "this evidence is from
earlier source" something the reader can judge instead of a bare flag (added
after the first dogfooding run; see `dogfood.md`).

A handoff hands over the commit and nothing uncommitted unless the sender
chooses files (**choice**, changed from keeping the whole tracked diff: a
sender with a local fix or a private draft could not give the case without
also giving the fix). `handoff --include PATH` previews the exact patch of
the chosen files — whole files, new ones included — and creates nothing; the
command it prints, with `--parcel TOKEN`, stores that patch as an artifact
(`vhwb show A --patch`) only if it is still byte for byte the preview. The
token is a digest of the patch, the commit it applies to, the work item,
the objective revision, the receiver, the purpose and the brief, with a
nonce of that preview, and is used once (an exclusive claim, so two
confirmations at once cannot both pass); confirming the files cannot pair
them with another commit, objective or brief, and a token cannot be made
without its preview. It does not bind the rest of the package: that is
written when the handoff is confirmed, from what is recorded then, so a run
or a note added in between is in it and stops nothing. What a patch cannot reproduce
is refused before anything is made: a path with a control character, a
file Git converts when storing it or when `git apply` writes it (line
endings, ident, filters, encodings, `core.autocrlf=true`; `text=auto` and
`core.autocrlf=input` on LF files are fine), any uncommitted
`.gitattributes` (the receiver applies under the committed rules), an empty
patch (a nested repository, or a change only in the index: staged, with
the working copy back at the commit), a file removed from the index but
still in the tree (`git rm --cached`, or the old path of a staged rename
made again: Git lists it as deleted and as untracked, and neither patch
gives the sender's tree), a submodule's commit. A CRLF file under `eol=crlf` is refused
too, though applying would give it back. Git configurations beyond these
are not supported; `vhwb check A` after applying says whether
the receiver has the source. Naming a symlink hands over the link. The
assignment's source is then the commit plus the chosen files, which is what a
receiver has after `git apply` on that commit; the sender's other uncommitted
paths are not recorded in it and the package says only that some were kept.
Assignments made before this keep the source and patch they recorded.
A package tells each recorded run against that source, not the sender's
tree: on the source handed over; on its commit with uncommitted changes that
were not handed over (unnamed); or on another source. Beside a run of the
second kind it sets the latest finished run of the same command (words,
directory and inputs) on the source handed over, only when every such run
ended otherwise — a fact, not a cause: vhwb does not know what a command
read. The index is not part of what is handed over (a staged rename's
origin mark is ignored), but a path with a staged change is uncommitted, so
a run with one that is not handed over is said to have changes not handed
over even if its working copy matches the commit: what a command read, the
tree or the index, is not known.
A package quotes no run's output, a debug package included: it gives each
run's command, outcome, source, what it was meant to check, its inputs and
`vhwb show X` for the output. An output can show what was never handed
over (a kept file, another version of one handed over, the index, files
outside the repository, the environment), and the source a run was on
cannot tell; whether an output is fit to pass on is the sender's judgement,
made by quoting it in the brief. Keeping a change back keeps files, not
records: a run's recorded output is readable by the receiver like any run
they may read, and the sender is told, in the preview and again after,
which listed runs had content not handed over; a run meant to stay with the
owner is a `run --private` try.
Staleness is per snapshot, not per command: vhwb does not know which files a
command depended on.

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
Private notes, the owner's private tries (`run --private`) and, for an
independent participant until they report, earlier conclusions are likewise
hidden by the CLI — one read rule for packages, `work show`, `show`,
`find`, `compare` — not encrypted. *Revisit if* agents are ever run that should not be trusted with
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

### 12. Two runs are compared, not explained (choice)

`compare X Y` lists, aspect by aspect, what is the same, what differs and
what was never recorded (environment, tool versions, files read without
`--input`): command, directory, inputs, source with the paths Git lists as changed,
criterion, objective, participant, exit status, and the output lines that
differ, bounded. It draws no conclusion: two differences next to each other
are not a cause and its effect, and an exit status is not the objective
met. Output is compared only after its digest is checked.

Each status is decided from the recorded values, never from the text shown
for them: argv as a list of arguments; the work item, the revision the run
bears on (its assignment's, if any) and the assignment as separate
aspects; across two work items, their objective texts; the commit and
uncommitted changes apart from the branch label. A label may merge what
differs ("under r1" of two work items) or split what is the same (two
branch names for one commit). Output means everything the command wrote:
capture records the digest and length of the whole stream, so two outputs
that differ only in a part that was not kept are *different*; a run
recorded before that digest existed, with part of its output dropped, is
*unknown*, not "same" because the kept parts match.

Judging old output under a new criterion is a new run whose input is the
stored output (`run --stdin-from X`); the old run is neither re-run nor
edited, and nothing re-executes a recorded command by itself. That run is
recorded on X's work item unless another is named (`run W` or `--for A`),
since it is about X, not about whatever has the focus; if X's work item is
closed it is refused until a destination is named, and naming the closed
one records there without reopening it. Every command that records (run,
note, add, attach, handoff, revise) refuses a closed work item it would
pick implicitly (focus, `VHWB_WORK`) and says how to name it or reopen it. The input is recorded by run id, not by
a label, with where it came from (`kind`: a file given with `--input`, or a
run's output given as stdin), and X lists every run it was given to, on any
work item. Runs recorded before that are listed as candidates only, matched
by their label together with X's output digest: a file named like the label
with the same bytes was recorded the same way, and the record cannot say
which it was. When X's
output was truncated at capture, the judging command would read a part as
the whole, so it is refused unless `--partial` is given, and the new run
records the input as partial, with the number of bytes it never saw. A run made
under an objective revision that is no longer current is marked so; whether
it still applies is the owner's reading (`add observation --re X`), which
then travels with the run into later packages.

*Found from:* a recorded session where the owner's sample one row lower was
judged by the example program under a different criterion, visible only by
reading two outputs side by side; and a latency run whose condition was an
implicit default. *Revisit if* comparisons of more than two runs, or of
runs across projects, are needed in practice.

### 13. A try is not a delegation (choice)

The owner can try something without telling anyone: `run --private` keeps a
run like a private note — never in a package, invisible to participants
(an id that does not exist, as for a note) — and `share X` hands it over
explicitly, as an appended entry. Visibility is derived from that entry;
the run itself only records that it started as a try. Sharing revises
nothing and changes no package already handed over. Attachments have no
private form yet: an attached file is visible to participants.

### 14. Stored bytes are checked where they are used; a path is not an identity

Artifacts are content-addressed, so every read checks the digest of the
bytes it returns, and a write replaces a blob whose content does not match
its name. Lists say a kept copy is *stored*; opening it says *verified*,
*corrupt* or *missing*; `doctor` checks everything. A file referenced in
place is *changed* when its bytes differ, and names the checkout it was
attached in when that is another one; `show --raw` refuses to print bytes
that are not the recorded ones unless asked for the current file.

The registry binds a path. A different repository can appear at that path;
records made from it name commits, so a derived check looks for those
commits in the repository there now, and warns (status, work show, doctor,
and every command that records evidence) when some are absent. It does not
decide between "another repository" and "rewritten, pruned history", and
does not block: the owner confirms by binding again.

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
- **Discovery is English word matching.** Synonyms that share no prefix are not found, and queries in another language (Vietnamese was tried) find nothing unless they share words with the English text; the remedy so far is better command descriptions.
- **linux/arm64 and darwin binaries are cross-compiled and packaged but have not been executed** by the author; CI runs the tests on arm64 Linux and macOS once pushed.
- **Untracked file content is not captured** in dirty handoffs.
- **One owner identity per home**; no notion of several humans.

### Limits of privacy, comparison and source checks

- **Privacy and independence are cooperative.** Private notes and tries, and what an independent participant should not read yet, are filtered by the CLI for whoever `VHWB_ACTOR` names; `--as owner` or reading the store directly shows everything.
- **A different repository at a bound path** is noticed only once something has been recorded from that path, and not if the new repository's commits are byte-identical to recorded ones.
- **compare sees only what was recorded.** Defaults a program applies, files it read without `--input`, the environment and tool versions are not recorded; compare says so rather than guessing.
- **Output dropped at capture is gone.** A run keeps the first and last 16 MiB; paging cannot recover the middle. Its digest and length are kept, which is enough to tell two outputs apart, not to say how they differ.
