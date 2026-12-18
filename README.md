# VHWorkbench

`vhwb` is a personal workbench for work done by you and by AI agents. It
keeps what a piece of work is *for*, how that changed, who was asked to do
what against which source, what they reported, and what was actually run —
outside any chat session, so the work outlives the agents and you can step
in or redirect at any point.

It is one static binary. There is no daemon, no account, no model call. Your
existing agent (Claude Code, OpenCode, a local model driver, you) does the
work and talks to `vhwb` through its CLI.

Status: first usable slice, built for its author's own use. See
[what is not there yet](docs/design.md#known-gaps).

## Build and install

Needs Go 1.25+ and git.

    make build              # bin/vhwb
    make install            # into ~/go/bin
    make check              # format check, vet, tests, cross-compile for linux/darwin × amd64/arm64
    make demo               # replay the worked example below in a throwaway directory

Once a release exists: `curl -fsSL https://raw.githubusercontent.com/vhqtvn/vh-workbench/main/install.sh | bash`
(installs to `~/.local/bin`, verifies the checksum, touches nothing else).

## Try it

Use a throwaway home while trying it out:

    export VHWB_HOME=/tmp/vhwb-try
    cd ~/some/git/repo

    vhwb init                                   # registers this directory; the repo is not modified
    vhwb work create "Reconnecting is slow. Get it under 200 ms."
    vhwb handoff --to claude-code --purpose implement     # prints a context package; creates assignment A2

Give the agent the package (or just the id — `vhwb show A2 --raw` reprints it).
A cooperating agent then does things like:

    export VHWB_ACTOR=agent:claude-code
    vhwb check A2                               # has the objective changed?
    vhwb run --for A2 --checks "reconnect under 200 ms" -- make bench
    vhwb report A2 --status done -m "Delta fetch; 965 ms -> 65 ms (X3). Viewport not examined."

Meanwhile, or afterwards, you:

    vhwb note "is latency really the complaint?"          # private; never shown to an agent
    vhwb run --checks "position kept at #40" -- ./trial -at 40     # your own example
    vhwb run --private -- ./trial -at 91        # a try only you see, until `vhwb share X9`
    vhwb compare X3 X9                          # what is the same, what differs, what was never recorded
    vhwb revise --reason "trial: I get thrown to the end" \
         "Keep my reading position when reading in the middle; follow new messages at the end."
    vhwb work show                              # the whole picture
    vhwb reconcile R4 evidence-only -m "latency gain is real; says nothing about position"
    vhwb handoff --to local:qwen --purpose continue --budget 4000
    vhwb serve                                  # the same picture at http://127.0.0.1:7878/

`make demo` runs this whole story — including the late result, a second
participant continuing without the first one's transcript, and a
project-specific inspector — against a small reader simulation in
`examples/reader`, and leaves the directory for you to explore.

## What `vhwb work show` tells you

- **Objective** — the current revision, and each earlier one with the reason it was replaced.
- **Corrections** — things you said every participant must respect; carried verbatim into every handoff.
- **May need you** — results that answer an earlier objective, undecided proposals, conflicting reports, executions whose outcome is unknown, missing material.
- **Established** — commands the workbench itself ran (real exit status, output, source state), and your decisions and recorded outcomes.
- **Claimed** — what participants reported. Attributed; not promoted to fact.
- **Open / uncertain** — hypotheses, proposals, participants who have not reported.
- **Material** — files, snapshots and links, each checked against its recorded hash.
- **My notes** — your private thoughts. They never enter a handoff.

Every item has an id; `vhwb show <id>` opens the original: the report, the
captured output, the exact package an agent was given, the file.

## Commands

The binary describes itself; nothing here needs the source checkout:

    vhwb guide                  where you stand and how to find anything else
    vhwb find "what you want"   commands, documentation and examples by intent (--work: recorded work)
    vhwb help COMMAND           when to use it, every flag, examples, related docs
    vhwb docs [TOPIC]           this README and docs/, shipped inside the binary
    vhwb guide --json           all of it, machine-readable

All commands accept `--json`, `-C DIR` and `--as ACTOR`.
Exit status: 0 ok, 1 failure, 2 usage, 3 conflict (nothing written), 4 not a
registered workspace; `vhwb run` exits with the command's own status.
`vhwb check A --exit-code` exits 3 when there is something to act on: the
objective changed, a correction was added, replaced or withdrawn, or (since
the version after 311499a) the assignment itself was withdrawn, which used
to exit 0.

## Agents

Any agent that can run shell commands can take part; a handoff package lists
the commands it needs. To make an agent aware of the workbench without being
told each time:

    vhwb agent install --target claude      # writes .claude/skills/vhwb/SKILL.md
    vhwb agent install --target opencode    # writes .opencode/skills/vhwb/SKILL.md
    vhwb agent show                         # print the instructions instead

This is the only thing `vhwb` writes into a project besides the optional
`.vhwb/project.yml`, it happens only when you run it, and it will not
overwrite a file you edited. Updating the binary never changes a project.

Agents identify themselves with `VHWB_ACTOR`. Changing the objective,
corrections, decisions, reconciliation and closing work are refused for
them. This is cooperative attribution, not a security boundary.

## Where things are

    ~/.vhwb/  (or $VHWB_HOME)
        registry.sqlite                       projects and the directories bound to them
        projects/<id>/state.sqlite            one project's work
        projects/<id>/artifacts/              packages, captured output, snapshots
    <repo>/.vhwb/project.yml                  optional; only with `vhwb init --write-project-file`

A directory becomes a workspace only through `vhwb init` or `vhwb open`.
Another git worktree of a registered repository is recognised and bound with
`vhwb open`; a clone or a moved copy needs `vhwb open --project <id>`. A
project id written inside a repository grants nothing.

## Web view

`vhwb serve` shows the same picture in a browser and lets you add notes and
corrections, revise, reconcile, decide and prepare handoffs. Pages run no
JavaScript. HTML attached to work (an inspector an agent generated, say) is
rendered only inside a sandboxed frame with no access to the workbench.

There is no login: it listens on loopback. For phone or remote use put it
behind something that authenticates. With VH-Solara, a project can declare it
as a managed view (not yet verified in a running Solara):

```jsonc
// <repo>/.vh-solara/project.jsonc
{
  "processes": [{ "id": "vhwb", "command": "vhwb serve --socket .vh-solara/run/vhwb.sock",
                  "readiness": { "unix": ".vh-solara/run/vhwb.sock" } }],
  "views": [{ "id": "vhwb", "title": "Workbench", "path_prefix": "/wb",
              "upstream": "unix:.vh-solara/run/vhwb.sock", "depends_on": "vhwb" }]
}
```

## Documents

- [docs/vision.md](docs/vision.md) — what this is for and what it must not become.
- [docs/design.md](docs/design.md) — architecture, decisions, what was reused, known gaps.
- [docs/scenarios.md](docs/scenarios.md) — acceptance scenarios and which tests cover them.
- [docs/dogfood.md](docs/dogfood.md) — notes from using vhwb on its own development.
- [AGENTS.md](AGENTS.md) — for agents working on this repository.

MIT licensed.
