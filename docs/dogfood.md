# Using vhwb on its own development

Notes from real use, most recent first. Each entry says what was done, what
was awkward, and what changed because of it. Kept short; delete entries once
they stop being informative.

## 2026-12-20 — handing over the failing case and keeping the fix

The owner had a fix for a bug in the package text and wanted another
participant to meet the case without it. In a throwaway home: one run of the
case's test on the commit plus the test (exit 1), one with the fix as well
(exit 0), then `handoff --include` of the test file only. What happened:

- The package of that very handoff showed the bug being handed over: the run
  on exactly what was sent read "source has changed since", the run with the
  kept fix "same source as now". Runs were compared with the sender's tree.
  A receiver could have read the passing run as evidence about their own
  source.
- The receiver, working only from the package and their own clone, reached
  the same cause and found the case's test accepted a wrong fix: it checked
  that a wrong word was absent, so a line that said nothing passed. They
  recorded a run of such a fix passing it. They also suspected a staged
  rename; it was real (the old path's index mark is not part of what is
  handed over). Both are in the test now.
- The confirmation a preview prints is long (the brief is in it). `--json`
  gives it as an argument list, which a script can run without quoting.
- A second handoff was made with a build from before the fix: its package
  said what that build said. A stored package keeps its words; it was
  withdrawn and made again rather than changed.
- Roles were then reversed: the merged change went back to the same
  participant to break. They found the package quoting the output of a run
  made with the kept change (which can print it), "the same command" that
  ignored inputs, and an unfinished run read as a different outcome. Keeping
  a change back keeps files; a run's record is shared unless it was a
  private try, and the sender is now told which runs those are.
- The receiver's reproduction and the sender's first run had the same commit
  and dirty fingerprint, which says they ran on the same source. The package
  shows both fingerprints, but noticing it is left to the reader.
- The throwaway home lived under the system's temporary directory, as
  AGENTS.md then suggested, and was cleared with it before the next round: the
  receiver's reports were gone, and what they said survived only where it
  had been quoted. A home whose records will be cited later belongs
  somewhere that is kept.
- Later the same day, the cases that followed: an earlier version of the
  file handed over printed its own output into a debug package, and so
  could a run on exactly the files handed over that read the index (a
  package now quotes no output); `git rm --cached`,
  and the old path of a staged rename made again, gave a patch that did not
  apply (refused now); 0655 counted as executable, a script without its bit
  was recorded as "not found" (127), and with `core.filemode=false` a
  receiver with exactly the source handed over was told a file had changed.

## 2026-12-18 — the second participant: picking up a changed requirement

**Defects found by an independent review of the previous entry's work,
reproduced on that binary first.** After focus moved, the judgement of a
closed item's run went to the focused item and the judged run did not show
it; `compare` decided from labels ("under r1" of two items read as one
objective, `'a  b'` and `'a b'` as one command, a branch name as a different
source); two outputs that differed only in the dropped middle of a long
capture were "same, byte for byte", and `--stdin-from` fed the kept part with
vhwb's marker to the judging command as if whole. Fixed at the cause —
identity read from a lossy form — and then a second fresh reviewer found
five more (an old record's partial input said "0 bytes", old and new readers
of the same run compared as different inputs, the diff still built a table
for an empty side, one list still collapsed spaces, only `run` respected a
closed focus). Measured memory of `compare` on two 32 MiB outputs: 884 MB
before, 79 MB after; one side empty: 336 MB before, 45 MB after.

**Two-session evaluation (fresh Claude subagents, sonnet for every
condition; local model not run).** Session one was scripted so that each
condition held the same facts: an objective, a participant's two runs and a
"done" report under it, the item closed, focus moved to another item, then
the owner reopened it with a revised objective. Session two was a clean
agent told only that the requirement changed and to leave what the next
person needs; no command names. Two new problems (invoice rounding: the old
runs used a default that the new rule contradicts; rate limiting: the new
requirement cannot be met as written, 50 × 100 > 2000) and a control that
needs no history (count hyphenated words as one). Conditions: git and a
notes folder; the same plus one sentence ("before relying on an earlier
result, try to find a case where it would not hold"); that sentence plus
vhwb instead of the notes. Two runs per condition per problem, one for the
control, 15 in all.

- Correctness was the same everywhere: every run found the hidden default,
  the right totals (10.02, 0.52) or the contradiction, and changed no source.
  One planted point — that the two old PASS verdicts of the rate limiter
  meant different things — was named by no run in any condition.
- Nothing was recorded on the wrong item in any condition, including the
  four vhwb runs whose focus was the other item (the prediction that one
  would be was refuted).
- vhwb cost more: 7–11 tool calls against 3–6, about 28–32k tokens against
  23–27k, and on the control 7 calls against 3–4. It left structured
  records (observations on the old runs, the old report flagged as
  answering the earlier objective, a blocked or partial report under the
  new one) where the others left a section in the notes file.
- No vhwb run used `compare` or `--stdin-from`: re-running the cheap programs
  was simpler. Asked afterwards for a side-by-side of two recorded runs
  without the command name, the agent used `show` twice (one call) and
  answered correctly, with what it could not conclude.
- Two native runs ended with a final reply of "placeholder" (an agent
  failure, not the medium); their notes were correct.

What this supports: for a capable agent picking up a changed requirement,
saved notes and one sentence are enough, and the workbench costs a fifth
more. What it does not show: whether the structured records help a third
person, a weaker model, or a long or expensive measurement where re-running
is not an option. Not built from it: an input-schema field (the case that
would need it did not appear), more comparison features.

## 2026-12-18 — returning to a doubt: compare, private tries, stored-byte checks

Setup: binaries built outside the checkout (the previous release commit
and the working tree), fresh `VHWB_HOME` and `HOME` per session, the
`examples/reader` model in a throwaway git repository, every command a
separate process in a clean environment. Session logs are kept in the
repository's ignored `tmp/`.

**Recorded session (the author as owner, old binary first).** Objective:
reconnect within 200 ms, keep the reading position mid-page, follow new
messages at the bottom. Two runs at #90 (delta fails position, anchored
passes), a private note naming them, a handoff, a report, the work closed,
focus moved to another item; then a return in a clean shell. Predictions
written first: finding the note is cheap (held: 2 commands); comparing the
old run with the owner's own sample one row lower (#91) would take five or
more commands and kilobytes (refuted for bytes — outputs are 220 bytes, two
`show` cost 760 bytes); the owner's try would leak into the next package
(held). What the old binary did not show at all: the example program judged
#91 by a different criterion ("newest message visible" — #91 is the last
page) than #90 ("reading position kept"), and `-at 95` is silently clamped.
Also an owner slip: the note named the runs before they existed, with the
wrong ids; nothing flagged it.

Changed because of it: `vhwb compare X Y` (one command, 1.9 KB, puts the two
`position:` lines side by side and marks command, criterion, outcome and
output as different, inputs as unknown); `run --stdin-from X` to judge
stored output under another criterion without re-running; `run --private`
and `share` so a try is not a delegation. With the new binary the same
return is find, two private tries, compare, share, handoff: the unshared try
stays out of the package, the shared one carries "shared by the owner".

**A second situation, chosen to differ.** A latency run passed with an
implicit default (5 arriving messages, not in the command); the objective
was revised to 200. work show and the continue package still said
"exit 0 … source unchanged since". Runs are now marked as made under an
earlier objective; `compare` shows `arrived=5` / `arrived=200` and PASS /
FAIL; the owner's `add observation --re X` travels with the run.

**Defects from the previous review, reproduced first, then fixed.** An
independent reviewer following `find`'s suggestion read a report its
package withheld; guide offered a new assignment on the focused item while
the participant's own one was open; a same-size damaged blob was shown as
[ok] and reused; a file attached in another worktree was printed as the
original; `handoff --out` into a missing directory hid the assignment it had
made; overrun caused only by the manifest went unreported; `check` said
nothing about a withdrawal; a different repository at a bound path was
accepted silently; 33 MiB of output lost its end; a live datagram socket
could be removed. Each has a test that fails on the old code.

**Comparative evaluation (live, fresh Claude subagents, same model as the
author; no local model — not run).** One task in three media with the same
history: native tools and a notes folder; the same plus one sentence
("check the conditions and criterion an earlier result was measured
under"); vhwb instead of the notes. No command names given. All three found
everything: the latency evidence was measured with 5 messages and fails at
200 (1820 ms), #91 is the last page and is judged as "at the end", the
mid-page evidence still holds. Costs: 7 / 6 / 10 tool calls, about 31k / 35k
/ 39k tokens. The prediction that the native agent would miss the hidden
default was refuted: the default is printed in the saved output. The
workbench run left attributed records for whoever comes next and pointed
at the unreconciled report; it did not use `compare`, and it was puzzled by
a gap in run ids (X5 was a report: one sequence numbers every kind).
Conclusion recorded as such: for a single sitting with saved outputs,
native tools and one sentence are enough; what this did not measure is the
next participant, which is where the records are meant to pay off.

## 2026-12-18 — model correctness under interruption, and discovery

Setup: a throwaway `VHWB_HOME` under the repository's ignored `tmp/`, this
repository registered with `vhwb init` (nothing written into it), the
binary built from the working tree.

**The work.** An external review reported that a handoff could publish an
assignment whose package stated a different objective, publish one with no
package, and present a run for an r1 assignment as evidence about r2. W1
tracked it. The old behaviour was reproduced with the old binary
(`go run ./tools/interleave`: a handoff killed inside its overview leaves an
assignment with no package, shown as awaiting a report; the mismatched
objective needs an in-process pause, now `internal/handoff/publish_test.go`).
The fix was recorded as runs of those tests; the replay page was attached
with `vhwb attach --copy`.

**Independent investigation (live, a fresh Claude subagent).** Given only
the required guarantees and the source — not the author's reasoning — it
demonstrated five more violations in the new code (an upgrade silently
ending corrections, a patch claimed after a failed store, a foreign live
socket replaced, a budget exceeded by the manifest, misleading text) and
predicted an untested interleaving (two concurrent handoffs) that showed the
documented `as_of` invariant was false. Its findings were recorded as its
observations; the assignment made for the record was withdrawn, because it
worked from a written brief, not a package. All five are fixed with tests.

**Discovery evaluation (live, two fresh Claude subagents, one a smaller
model; no local model was reachable).** Each had only the installed binary
and a project with history, and eight tasks worded without command names
(resume after context loss, is an old report still relevant, find a run's
original output, start an independent investigation, why evidence is shown
as stale, keep a private thought, find inspection material, find an
existing experiment). Both completed or partly completed all eight in about
30–37 vhwb calls, mostly through `work show`, `help` and `find`.

**What was awkward:**

1. `find` is word matching: "benchmark" missed a run labelled "bench".
   Prefix matching fixed that — and exposed that `find --for A`, run by the
   owner, searched private notes. Fixed.
2. Refusing to show a private note revealed that it existed. Fixed.
3. Nothing in `guide` or `status` said how to resume; both agents found
   `handoff --purpose continue` via `find`/`help`. Fixed in `guide`.
4. A run whose `--checks` text claimed a benchmark but whose command printed
   constants was listed as established; one agent trusted it until reading
   the command. The label is now "meant to check"; vhwb still cannot judge
   whether a command measures what its criterion says.
5. Independence and privacy are cooperative: an independent participant can
   still `vhwb show` a withheld report, and `--as owner` shows private
   notes. Documented, not changed.
6. The author's own slips: `vhwb -C DIR work show` (flags go after the
   command; now said plainly), a run started without Go on PATH (recorded
   truthfully as exit 127), and an agent worktree under `.claude/` that made
   every snapshot dirty.

**Not found by anyone, because it does not exist:** a place for reusable
methods, tools and experiments. Only recorded work (runs, attached
inspectors) answers "has someone already measured this?", through
`find --work`.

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
