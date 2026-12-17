# What VHWorkbench is for

A personal work environment for solving problems independently and with AI,
discovering what is worth doing next through the work itself, and turning
what is learned into better solutions, decisions and usable outcomes.

It is built for one person: an experienced engineer who now leads while AI
does most of the implementation, who delegates freely, and who still needs to
step into any piece of work — especially a stuck one — inspect the real
material, try an idea, redirect, and leave again. A useful analogy is an IDE
for developing *solutions*, where source code is only one part of a solution.

## Why it exists

The previous generation (vh-agent-harness) enabled a lot of work and showed
how that work goes wrong. These are the failures this product is measured
against:

- Much successful research, no usable product.
- Agents progressing on an intermediate objective that no longer represents the goal.
- Completed tasks and passing tests that solved the wrong problem.
- A correct experiment that bears on no pending decision.
- An excellent explanation built on an inherited, wrong decomposition.
- A reviewer agreeing because it shares the author's assumptions.
- Documentation accumulating until the system is harder to understand.
- Compaction preserving an outdated interpretation and losing the owner's correction.
- Many isolated results and no candidate solution.
- The owner losing the ability to notice things because implementation was delegated.
- An agent stuck on the wrong part; an agent confidently wrong without being stuck.
- The harness becoming the main maintenance burden.

They are requirements on the product, not a checklist for every agent call.

## Principles

1. **Work survives its participants.** It outlives a session, agent, model, runtime, branch or implementation.
2. **Participation is variable.** Delegate everything, join for one detail, try something alone, redirect, leave.
3. **Simple work stays simple.** No mandatory orchestration, reviewers or metadata when a native agent can just do it.
4. **The current solution can always be questioned** — problem, objective, decomposition, representation, algorithm. Authority to question is separate from authority to change.
5. **Direction can change.** Earlier work is not thereby invalid; evidence is kept apart from conclusions that need rethinking.
6. **Attention is separate from retention.** Worth keeping does not mean worth putting in every context.
7. **Direct inspection and experiment.** Real inputs, outputs, source and tools; the owner picks their own examples.
8. **Uncertainty is kept honest.** Requested, started, finished and verified are different; a success statement is not an execution.
9. **Local intelligence is useful by itself.** A suitable local task needs no frontier planner, reviewer or fallback.
10. **Lower the future cost of solving problems** — and measure that rather than assume it.
11. **No unnecessary permanent infrastructure.** The smallest intervention that addresses an observed problem.

## Boundaries

- Personal tool. Not multi-tenant, not a service, not optimised for other adopters.
- Useful without VH-Solara, without a harness, without a daemon, and when an existing native agent does all the work. It requires no agent runtime of its own.
- Native provider authentication is left alone: no subscription proxy, no credential extraction.
- Projects are registered explicitly. Nothing scans the home directory. Some projects are excluded from the workbench entirely and must never be used as fixtures, examples or memory.
- The repository is public: synthetic and public material only.
- Updating the binary never rewrites projects; integrating with a project is a separate, explicit act.

## Judging a redesign

Weigh expected lifetime maintenance cost, intrinsic quality of the solution
(does a representation remove invalid states or special cases?), systemic
loss if an assumption is wrong, and option value — without speculative
generality. Neither minimal-diff nor redesign-by-default. Ask: *had we known
this case when designing, would we still have chosen this representation?*
