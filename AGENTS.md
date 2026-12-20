# Working in this repository

VHWorkbench is one Go binary, `vhwb`: a personal workbench for work done by
its owner and by AI. Read `docs/vision.md` once (what it is for, what it must
not become) and `docs/design.md` when you touch the model.

## Commands

    make check        # gofmt check, vet, all tests, cross-compile 4 targets — run before committing
    make race         # tests under the race detector
    make build        # bin/vhwb
    make demo         # replay the worked example end to end in a throwaway directory
    make snapshot     # release archives into dist/ without publishing

Go is at `/usr/local/go/bin` on the owner's machines if it is not on PATH.

## Layout

    cmd/vhwb            main: calls internal/cli
    internal/cli        one function per command; flags, text and JSON output
    internal/store      project state in SQLite: work, intent revisions, entries,
                        assignments, results, executions, resource references
    internal/registry   user-level: which directory is a workspace of which project
    internal/workspace  rules for binding a directory to a project; opens a session
    internal/gitx       source snapshot (commit, branch label, dirty fingerprint)
    internal/artifact   content-addressed blobs on disk
    internal/view       the derived picture of a work item (stale, late, attention)
    internal/handoff    context package for one assignment
    internal/web        the owner's web view (server-rendered, no JavaScript)
    internal/agentkit   the skill text agents use, and its installation
    tests/e2e           drives a freshly built binary as separate processes
    examples/reader     a small problem the workbench is demonstrated on
    tools/interleave    replays `vhwb handoff` with an owner action placed inside it,
                        old binary vs new; `-html` writes an inspector page

`store` records facts; `view` interprets them. Anything that can become
untrue later (stale, late, superseded, "needs attention") is computed in
`view` on every read and never written to the database.

## Rules that tests enforce — keep them true

- Tests never touch the real home: use the `newEnv` helpers (isolated `VHWB_HOME`, decoy `HOME`).
- No command writes into a project directory except `init --write-project-file` and `agent install`.
- A note never changes the objective. A revision never rewrites history. A second revision from the same base fails.
- A result keeps the objective revision of its assignment, whatever is current when it arrives.
- Private notes never enter a handoff package, at any purpose or budget; nor does an owner's `run --private` until `vhwb share`.
- An independent participant's suggested paths (guide, find, work show, show) withhold what their package withholds, until they report.
- Stored bytes are shown as the recorded ones only if they match their digest; `show --raw` never prints other bytes silently.
- Only `vhwb run` creates execution records; an unfinished one is "unknown", not failed.
- Declaring a project id in `.vhwb/project.yml` binds nothing.
- Reading state never writes to the repository, including `.git/index` (git runs with `--no-optional-locks`).
- Text a participant supplies for a one-line field is printed on one line, everywhere.
- Management pages run no scripts; attached material renders only in a sandboxed frame.

If you change behaviour covered by one of these, change the test in the same
commit and say why in the message.

## Conventions

- Add a schema change as a new `internal/store/migrations/000N_*.sql`; never edit a released one.
- Prefer a derived view over a new stored field, and a plain function over a new interface.
- New concepts need a scenario that fails without them (`docs/scenarios.md`). Do not add packages for future use.
- This repository is public: synthetic examples only, no machine names, addresses, credentials or private project material.
- Do not publish releases or push tags; the owner does that.

## Using vhwb on its own development

Never use your real home. For a quick try, a throwaway home is enough; it
goes when the temporary directory is cleared:

    export VHWB_HOME="$(mktemp -d)/home"
    bin/vhwb init && bin/vhwb work create "..."

For dogfooding that is meant to continue across sessions, give it a home of
its own that is kept: outside this working tree and outside the temporary
directory (for example `export VHWB_HOME="$HOME/.local/share/vhwb-dogfood"`),
with the clones it binds outside the working tree too. Never commit a home
or copy one into the repository.

Before deciding something on a result recorded there, or cleaning up, check
that what you need to keep can be had without that home: the package or
report text (`vhwb show A3 --raw`, `vhwb show R4 --raw`) quoted where it is
used, the code on a branch or bundle that a clean clone restores, the case
as a test. Keep that, not the home.

Notes from doing this are in `docs/dogfood.md`.
