#!/bin/sh
# Replays one piece of work from start to finish in a throwaway directory:
# an objective that turns out to be the wrong one, a result that arrives
# after the objective changed, and a continuation by a different participant.
#
# Every `vhwb` line below is a separate process. The "participants" are this
# script: it is a scripted replay, not a model doing the work.
#
#   make demo            (or: VHWB=/path/to/vhwb examples/reader/demo.sh)
#
# Needs: vhwb, git, go. Touches nothing outside the directory it prints.
set -eu

VHWB="${VHWB:-vhwb}"
SRC="$(cd "$(dirname "$0")" && pwd)"
T="$(mktemp -d "${TMPDIR:-/tmp}/vhwb-demo.XXXXXX")"
export VHWB_HOME="$T/home"
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export GIT_AUTHOR_NAME=demo GIT_AUTHOR_EMAIL=demo@example.invalid
export GIT_COMMITTER_NAME=demo GIT_COMMITTER_EMAIL=demo@example.invalid
unset VHWB_ACTOR VHWB_WORK || true

say()  { printf '\n\033[1m== %s\033[0m\n' "$*"; }
run()  { printf '\033[2m$ vhwb %s\033[0m\n' "$*" >&2; "$VHWB" "$@"; }
# as <actor> <args...>: what a participant other than the owner runs
as()   { a="$1"; shift; printf '\033[2m[%s] $ vhwb %s\033[0m\n' "$a" "$*" >&2; VHWB_ACTOR="$a" "$VHWB" "$@"; }

say "A small project: a message reader that reconnects (in $T/reader)"
mkdir "$T/reader" && cd "$T/reader"
cp "$SRC/reader.go" "$SRC/main.go" "$SRC/inspector.html" "$SRC/reader_test.go" .
printf 'module example.invalid/reader\n\ngo 1.22\n' > go.mod
echo refetch > STRATEGY
go build -o trial . && printf 'trial\ninspector-out.html\n' > .gitignore
git init -q -b main && git add . && git commit -q -m "reader: refetch everything on reconnect"

say "Owner: register the project and say what is wanted"
run init --name reader
run work create "Reconnecting takes almost a second. Reduce reconnect latency to under 200 ms."
run run --checks "reconnect within the 200 ms budget" -- ./trial -check latency || true

say "Owner: hand it to an agent and leave"
run handoff --to agent:impl --purpose implement --brief "Make ./trial -check latency pass." > "$T/A-impl.md"
echo "(package saved to $T/A-impl.md)"
run note "Is latency really what bothers people? Nobody has complained about it in those words."

say "Agent: implements delta fetch, verifies it, commits"
echo delta > STRATEGY
git commit -q -am "reader: fetch only the delta on reconnect"
as agent:impl run --for A3 --checks "reconnect within the 200 ms budget" -- ./trial -check latency

say "Owner: tries it as a user would, reading in the middle of the history"
run run --checks "reading position survives a reconnect while reading at #40" -- ./trial -at 40 -check position || true
run revise --base 1 \
  --reason "Direct trial: every check passed, but when I read older messages and new ones arrive, I am thrown to the end. That is the actual complaint." \
  "When I am reading in the middle, keep my reading position across reconnects. When I am at the end, keep following new messages. Do not give up the latency improvement."

say "Agent: its report arrives after the objective changed"
as agent:impl check A3 || true
as agent:impl report A3 --status done -m "Reconnect now fetches only messages newer than the last one held. Latency 965 ms -> 65 ms with 5 new messages (X5, at commit $(git rev-parse --short HEAD)). Not examined: what the viewport does after the fetch."
run reconcile R7 evidence-only -m "The latency gain is real and stays. It says nothing about reading position."
run correct "The fix must not bring back the full refetch: latency stays under 200 ms."

say "A different participant continues, with no transcript of the first"
run handoff --to local:small --purpose continue --brief "Make ./trial -at 40 -check position pass without failing -check latency." > "$T/A-continue.md"
echo "(package saved to $T/A-continue.md — read it: it is all the new participant gets)"
as local:small run --for A10 --checks "reproduce: position lost at #40" -- ./trial -at 40 -check position || true
as local:small add hypothesis --for A10 "Reconnect always moves the window to the end. It should do that only if the reader was already at the end."

say "The participant builds a project-specific inspector (project code, not workbench code)"
./trial -html inspector-out.html
as local:small attach --for A10 --copy inspector-out.html --label "all three strategies at every reading position; drag the slider"

say "The participant implements the anchored strategy and verifies both requirements"
echo anchored > STRATEGY
git commit -q -am "reader: keep the reading position unless the reader was at the end"
as local:small run --for A10 --checks "reading position survives a reconnect while reading at #40" -- ./trial -at 40 -check position
as local:small run --for A10 --checks "still follows new messages when reading at the end" -- ./trial -at 0 -check position
as local:small run --for A10 --checks "reconnect within the 200 ms budget" -- ./trial -check latency
as local:small report A10 --status done -m "Window moves to the end only if the reader was at the end (X14, X15). Latency unchanged at 65 ms (X16). Not verified: behaviour when the anchor message itself is deleted server-side; the model has no deletions."

say "Owner: comes back, tries an example of their own choosing, and records what actually changed"
run run --checks "my own trial: reading at #70 with the current build" -- ./trial -at 70
run add outcome "Tried it myself at #70 and at the end: I stay where I am reading, and reconnect is fast. This is what I wanted."
run work show

cat <<EOF

== Explore it yourself
  export VHWB_HOME=$T/home
  cd $T/reader
  vhwb work show                 # the picture above
  vhwb show X6                   # the trial that changed the objective
  vhwb show A10 --raw            # exactly what the second participant was given
  ./trial -at 70 -strategy delta # pick your own example
  vhwb serve                     # then open http://127.0.0.1:7878/ (open the inspector under Material: it renders sandboxed)
EOF
