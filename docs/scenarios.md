# Scenarios

The product is developed against these. They are acceptance cases and
regression tests, not a workflow anyone has to follow.

"Scripted" means a test or script played the participant. "Live" means a
model did. A passing scripted test is evidence about vhwb's behaviour, not
about a model's competence or the product's value.

| | Scenario | What exists | Checked by | Status |
|---|---|---|---|---|
| P1 | **Delegation.** Give a task, leave, inspect the result. | `work create`, `handoff`, `report`, `work show` | `tests/e2e` complete flow; `make demo` | scripted; one live run, see `dogfood.md` |
| P2 | **Co-solving.** Agent is stuck; owner inspects, picks an example, tries an assumption, contributes. | `work show`, `show`, `run` with the owner's own input, `correct`, `note`, web view with sandboxed inspector | demo: the owner's `-at 40` and `-at 70` trials | scripted. Weakest area: vhwb shows material and records what was tried; it does not yet help *explain* a solution |
| P3 | **Direction.** Checks pass, a trial shows the goal is not met; redirect and keep the work. | `revise`, `reconcile`, evidence labelled with the objective it was produced under | `TestLateResultKeepsItsMeaning`; demo | scripted |
| P4 | **Local takeover.** Frontier session gone; a local participant continues a bounded part and can say what is missing. | `handoff --purpose continue --budget N`, omissions named, `report --status blocked` | `TestContinuationCarriesObjectiveCorrectionsAndHistory` | structure only. Not run on a local model |
| P5 | **Mid-flight revision.** Objective changes while someone works; their result arrives later. | results pinned to the assignment's revision; `check`; attention item until reconciled | `TestLateResultKeepsItsMeaning`, `TestScriptedAgentFollowsTheSkill` | scripted |
| P6 | **Independent continuation.** New participant, no transcript. | `handoff --purpose investigate\|review` withholds interpretations; stored package | `TestIndependentHandoffWithholdsNotesAndInterpretation` | scripted for content; live run in `dogfood.md` |
| P8 | **Discovery.** A participant who knows the problem but not the command finds the capability, its limits and an example, from the installed binary alone. | `guide`, `find`, `help`, `docs`; commands described by intent; docs embedded | `TestRepresentativeTasksFindTheirCapability`, `TestShippedTextNamesOnlyRealCommandsFlagsAndSections`; live runs in `dogfood.md` | scripted ranking; two live runs (frontier models, not local) |
| P7 | **Simple path.** A small task needs no ceremony. | every command works on a bare work item; nothing is mandatory; no model calls anywhere | `TestFocusAndSimplePath` | scripted |

## Consistency properties and their tests

All in `internal/cli/*_test.go` unless noted.

| Property | Test |
|---|---|
| Fresh isolated home; nothing created by read-only commands | `TestFreshHomeIsIsolatedAndLazy` |
| Existing project not modified | `TestExistingProjectIsNotModified` |
| Explicit registration; two independent projects | `TestRegistrationIsExplicit`, `TestTwoProjectsAreIndependent` |
| Worktrees share work, not source | `TestWorktreesShareProjectNotSource` |
| An identifier claims nothing | `TestDeclaredIdentifierGrantsNothing`, `TestSwappedStateFileIsRejected` |
| Moved path | `TestMovedWorkspaceKeepsItsState` |
| Revision resolved; branch moves; detached HEAD | `TestGitRevisionIsResolvedNotBranchName` |
| Dirty tree is part of identity | `TestDirtyWorkingTreeIsPartOfSourceIdentity` |
| Mismatched source revision | `TestMismatchedSourceRevisionIsRecorded` |
| Note does not change intent | `TestNoteNeverChangesIntent` |
| Concurrent revision | `TestConcurrentRevisionIsRefusedNotMerged`, `…RaceHasExactlyOneWinner`, e2e `TestConcurrentRevisionFromSeparateProcesses` |
| Late / duplicate / conflicting result; unknown assignment | `TestLateResultKeepsItsMeaning`, `TestDuplicateAndConflictingDelivery`, `TestUnknownAssignment` |
| Missing acknowledgment is unknown, not failure, not retried | `TestMissingAcknowledgmentIsUnknownNotFailure`, e2e `TestKilledWorkbenchLeavesAnUnknownOutcome` |
| Private notes and prior interpretation withheld | `TestNoHandoffEverContainsPrivateNotes`, `TestIndependentHandoff…` |
| Assignment keeps its original meaning | `TestAssignmentKeepsTheExactPackageAndObjectiveItWasGiven` |
| Unavailable participant ≠ done | `TestUnavailableParticipantLeavesWorkOpen` |
| Real tool, attributable output | `TestRunRecordsWhatActuallyHappened` |
| Evidence from earlier source is separate and names the changed files | `TestEarlierSourceEvidenceIsCompactAndSeparate` |
| Missing source/artifact visible; tool gone, artifacts readable | `TestMissingSourceAndArtifactAreVisible`, `TestToolDisappearingLeavesArtifactsReadable` |
| Corrupt / newer / missing store | `TestCorruptAndUnsupportedStateIsReportedAndLeftAlone` |
| Runtime unavailable | `TestUnavailableToolDoesNotDestroyWork` |
| Managed files not silently overwritten | `TestAgentInstructionsAreNotSilentlyOverwritten`, `TestProjectFileIsOptInAndNeverOverwritten` |
| Fresh process resumes | e2e `TestCompleteFlowAcrossProcesses` |
| Supplied text cannot forge sections; fingerprint covers symlinks, nested repos, renames; nested worktrees; install symlink safety; run signals | `internal/cli/hardening_test.go` |
| Web: authority and isolation | `internal/web/web_test.go` |
| Publication: an assignment is visible only with its package, stating its objective; interruption leaves nothing | `internal/handoff/publish_test.go` |
| Evidence for an old assignment is not read as evidence for the new objective | `TestEvidenceForAnOldAssignmentIsNotReadAsEvidenceForTheNewObjective` |
| Corrections end only explicitly, history kept | `TestCorrectionsAreReplacedOrWithdrawnExplicitly` |
| Socket ownership | e2e `TestServeSocketOwnership` |
| Discovery creates no state; search respects private and independent boundaries | `TestEveryCommandIsDescribedAndHelpCreatesNothing`, `TestSearchRespectsWhoIsAskingAndWhy` |
