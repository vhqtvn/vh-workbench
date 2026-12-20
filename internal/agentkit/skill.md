---
name: vhwb
description: Use in a project tracked with VHWorkbench (the `vhwb` CLI) to find the current objective, get a context package, record evidence and report results. Use when the user mentions vhwb, a work id like W3 or an assignment like A7, or asks you to continue, pick up or hand off tracked work.
---

# Working with VHWorkbench (`vhwb`)

`vhwb` keeps the owner's work — objectives, their revisions, assignments,
evidence and results — outside any chat session, so work survives you and you
can pick up work you did not start. It is a plain CLI; run it from the
project directory. Add `--json` to any command for machine-readable output.

Nothing here is a ceremony. If the owner asks for a small direct task and the
workbench is not involved, just do the task.

## Finding what vhwb can do

Before building your own way to do something with tracked work, ask vhwb;
retrieve only what you need:

    vhwb guide                       # where you stand, and the next steps
    vhwb find "what you want to do"  # commands, docs and examples by intent; --work searches recorded work
    vhwb help <command>              # when to use it, flags, examples
    vhwb docs <topic>                # design reasons, scenarios, known gaps — shipped in the binary

## Identify yourself

Set this once per shell so what you record is attributed to you and not to the owner:

    export VHWB_ACTOR="agent:<your-runtime-or-model>"

## Find out where things stand

    vhwb status            # project, source revision, open work, who is expected to report
    vhwb work show W1      # the full current picture of one work item

If `vhwb status` says the directory is not a registered workspace, stop and
tell the owner; do not run `vhwb init` or `vhwb open` on your own.

## Take up work

- You were given an assignment id (say `A7`): `vhwb show A7 --raw` prints the
  exact context package prepared for it. Then `vhwb check A7`.
- You had one but lost it with your context: `vhwb guide` lists the open
  assignments of `$VHWB_ACTOR` with their work and purpose. Resume yours with
  `show --raw` and `check`; do not create a new one. With several, choose by
  work and purpose — the current focus may be someone else's work.
- You were not: `vhwb handoff W1 --to "$VHWB_ACTOR" --purpose continue` creates
  a new assignment for you on W1 and prints its package. Purposes: `implement`, `debug`,
  `investigate`, `review`, `continue`. Use `--brief "..."` to state the bounded
  part you are taking.

The package quotes the objective as recorded, saying who recorded it (an
objective recorded by another participant is not the owner's word), and the
owner's corrections verbatim. Everything
else in it is selected, attributed material: earlier reports are claims by
whoever wrote them, not established facts. On an `investigate` or `review`
assignment earlier conclusions are withheld, in the package and in what
`vhwb work show` and `vhwb show` give you, until you report. Open the sources it points at
(`vhwb show <id>`, the files, the commits) rather than relying on its wording.

## While you work

    vhwb check A7                      # did the objective change? any new correction?
    vhwb run --for A7 --checks "what a zero exit shows" -- <command...>
    vhwb attach --for A7 <path>        # reference a file as material or evidence
    vhwb add observation --for A7 "what you saw, and under what conditions"
    vhwb add hypothesis  --for A7 "a possible explanation"
    vhwb add proposal    --for A7 "a different approach, decomposition or objective"
    vhwb add candidate   --for A7 "where the current solution is: commit, files, how to try it"
    vhwb compare X3 X9                 # side by side, by id; nothing is re-run

Run tests and tools through `vhwb run` when their outcome matters: the
workbench records the real exit code, output and source state. Writing "tests
pass" in a report is a claim; `vhwb run` is evidence.

Run `vhwb check` before you report and after long steps. If the objective
changed, read the new one. Work done under the old objective is still worth
reporting, as an answer to the old objective.

You may question anything — the objective, the decomposition, the approach —
with `vhwb add proposal`. Revising the objective, corrections, decisions and
reconciliation are the owner's; the CLI will refuse them for you.

## Report

    vhwb report A7 --status done|partial|blocked|failed -m "..."      # or pipe a long report: --file -

Say what you did, what you verified and how (cite `X` ids), what you did not
verify, and what remains uncertain. If you lack information you need, report
`blocked` and name it; do not guess, and do not report `done` for something
you could not check. Reporting twice with the same content is harmless; to
correct a report, deliver another one — both are kept.

Evidence is tied to the exact source it ran on, uncommitted and untracked
files included. An assignment means its commit plus only the uncommitted
files the sender chose to hand over: `vhwb show A7 --patch` prints them (if
the package lists any), `git apply` it on that commit, and `vhwb check A7`
says whether your tree is that source. To hand work on, `vhwb handoff --to
WHO` gives the commit alone; `--include PATH` previews the files you add and
prints the command that confirms exactly that preview. `vhwb work show` and `vhwb check A7` name the files that have
changed since; if files you did not touch are changing, say so in an
observation rather than re-running until the evidence looks current.
