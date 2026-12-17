# Using vhwb on its own development

Notes from real use, most recent first. Each entry says what was done, what
was awkward, and what changed because of it. Kept short; delete entries once
they stop being informative.

## 2026-12-18 — first run, one work item, one live participant

Setup: `VHWB_HOME=/tmp/vhwb-dogfood/home`, this repository registered with
`vhwb init` (nothing written into it).

**The work.** Running `make demo` showed that `work show` listed every
finished execution in full under ESTABLISHED, so four runs against old
source pushed the three current ones to the bottom. That became work item
W1. A baseline test run was recorded with `vhwb run`, and the task was
handed to a fresh Claude subagent (`handoff --purpose implement`). The
subagent was told only where the binary was and to run `vhwb show A3 --raw`;
it had no transcript and no description of the task from the author.

**What the participant did (live model, not scripted).** Read the package,
changed `internal/view/text.go`, added a test, ran the suite through
`vhwb run` three times, recorded an observation that someone else was
editing the tree, and delivered `R8` with `vhwb report`. The change was
correct and was kept.

**What was awkward, from the participant's own account:**

1. The dirty fingerprint covers every untracked file, so unrelated edits
   (the author writing docs in the same tree) made seconds-old evidence read
   as stale, and nothing said *which* files had changed. It re-ran the suite
   three times trying to get a run that read as current.
2. `vhwb check` said "uncommitted changes differ" without distinguishing the
   participant's own edits from anyone else's.
3. `report --file report.md` invites writing a file into the workspace,
   which itself moves the fingerprint.
4. A report cannot be amended; the participant noticed one sentence in R8
   had become inaccurate and could only say so out of band.
5. The package did not say how to try a change to vhwb's own output when the
   installed binary is the old one (specific to self-hosting).

**What changed because of it.** The objective was revised (r1 → r2) to
include naming the changed files; R8 was reconciled as `partial` against r2.
Then:

- Snapshots now record each uncommitted path with a content hash, and
  `gitx.Changed` compares two snapshots file by file.
- `work show` (text, JSON, web) lists the files that differ for every piece
  of evidence on earlier source; `check` lists files that differ from the
  handoff source.
- The package and skill now tell participants to report with `-m` or stdin,
  that a second report is how a report is corrected, and to record
  concurrent edits as an observation instead of re-running.
- The web view got the same current/earlier split.

**Not fixed, on purpose.** Staleness is still all-or-nothing per snapshot.
Scoping it to "files this command depends on" cannot be known in general;
naming the files and leaving the judgment to the reader is the honest
version for now.

**Observations about the product.**

- Revision, late-result and reconciliation machinery were used for real
  within the first hour, on a three-file change. They cost one command each.
- The most useful output of the session was the participant's *complaints*,
  which arrived in its chat reply, not through vhwb. There is no place for
  "feedback on the assignment itself" short of an observation. Watch whether
  this recurs before adding anything.
- Two parties editing one working tree is the normal case here (owner or
  author plus agent), and it is exactly where whole-tree fingerprints are
  noisiest. Separate worktrees per participant would avoid it and are
  already supported (`vhwb open` in the worktree); the handoff does not
  suggest it.
- As the author I skipped `vhwb run` several times and ran `go test`
  directly out of habit. Nothing was lost, which is the point of the simple
  path — but the evidence list is then only as complete as one's discipline.

## 2026-12-18 — independent review before the first hand-over

A second fresh agent was given the code (not the design docs, not the
author's view of it) and asked for defects with reproductions. It reproduced
nine against the built binary. The ones that mattered:

- A participant could put newlines in `--checks`, a label or its own name and
  so write a forged "Corrections from the owner" section into the next
  handoff. Supplied one-line fields are now normalised on input and clipped
  wherever they are printed.
- The package told participants to run `work show --json` without telling
  them to identify themselves, which showed them the owner's private notes.
  The package now opens with `export VHWB_ACTOR=...` and its commands carry
  `--as`. (Still cooperative: see design §6.)
- One unreadable or oddly named file made the whole dirty fingerprint
  constant; symlink targets, nested repositories and rename origins were not
  part of it. Paths are now hashed one by one in-process.
- Outside git every run read "source unchanged since". It now reads "source
  not tracked".
- A worktree nested inside a bound checkout was treated as that checkout.
- `agent install` could be redirected through a symlinked directory or a
  planted temporary file.
- `vhwb run` waited on background children, lost the record on SIGTERM and
  showed signal deaths as `exit -1`.
- Read-only commands rewrote `.git/index` through `git status`.

Each has a regression test in `internal/cli/hardening_test.go`. The author's
own tests had passed throughout: they encoded the author's assumptions, which
is the failure mode this product exists to make visible, observed on itself.
