# Scenarios

The product is developed against these. They are acceptance cases and
regression tests, not a workflow anyone has to follow.

"Scripted" means a test or script played the participant. "Live" means a
model did. A passing scripted test is evidence about vhwb's behaviour, not
about a model's competence or the product's value.

| | Scenario | What exists | Checked by | Status |
|---|---|---|---|---|
| P1 | **Delegation.** Give a task, leave, inspect the result. | `work create`, `handoff`, `report`, `work show` | `tests/e2e` complete flow; `make demo` | scripted; one live run, see `dogfood.md` |
| P2 | **Co-solving.** Agent is stuck; owner inspects, picks an example, tries an assumption, contributes. | `work show`, `show`, `run --private` for the owner's own samples, `compare`, `run --stdin-from` to judge stored output under another criterion, `share`, `correct`, `note`, web view with sandboxed inspector | `TestCompareTwoRunsByID`, `TestAPrivateTryStaysOutOfDelegationUntilShared`; demo | scripted. vhwb puts two runs side by side; it does not *explain* a solution or say which difference caused another |
| P9 | **Return and re-check.** The owner comes back to closed work after the focus moved, tries a sample outside the report, sees how it differs from the run the report relied on, and delegates exactly that re-check to an independent participant, who loses context and resumes the right assignment. | `find --work`, `run --private`, `compare`, `share`, `handoff --purpose review --brief`, `guide` listing the participant's open assignments | e2e `TestReturnTryCompareAndDelegateAcrossProcesses`; session replay in `dogfood.md` | scripted; one recorded owner session (the author) |
| P10 | **A condition stops holding.** A measurement passed under an implicit condition (a default not in the command); the objective changes so that the condition no longer holds. | runs marked as made under an earlier objective; `compare` shows the output lines carrying the condition; `add observation --re X` travels with the run | `TestEvidenceFromAnEarlierObjectiveSaysSo` | scripted. vhwb cannot know that a default changed meaning; the owner's reading is what tells the next participant |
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
| Every suggested path of an independent participant withholds what its package withholds; guide resumes the open assignment, never picks one by focus | `TestSuggestedPathsKeepAReviewIndependent`, `TestGuideResumesTheOpenAssignmentNotTheFocus` |
| Stored bytes are checked when opened; corrupt, missing and changed are told apart; a reference from another checkout says so | `TestSameSizeDamageIsNeverShownAsTheRecordedBytes`, `TestTruncatedAndMissingCopies`, `TestReferenceFromAnotherWorktreeIsNotTheOriginal`, `internal/artifact` |
| A different repository at a bound path is noticed; ordinary history changes are not | `TestADifferentRepositoryAtTheSamePathIsNoticed`, `TestOrdinaryHistoryChangesAreNotADifferentRepository` |
| An export failure names the assignment that was made; manifest-only overrun reported; check states a withdrawal | `internal/cli/checkpoint_test.go` |
| A private try never enters a package or a participant's view until shared | `TestAPrivateTryStaysOutOfDelegationUntilShared` |
| Long output keeps its end; show is bounded | `TestLargeOutputKeepsItsEndAndIsShownBounded`, `TestCaptureKeepsHeadAndTail` |
| compare decides each aspect from recorded values (argv as a list, work, revision, assignment, commit and changes apart from the branch label), text and JSON alike | `TestCompareDecidesFromTheRecordsNotTheirLabels` |
| Outputs that differ only where capture dropped bytes are different, not "same"; a record without a whole-output digest is unknown; a partial stored output is judged only when asked, and the judging run says so in show and packages | `TestOutputsDifferingInTheDroppedPartAreNotTheSame`, `TestSmallOutputsOfOldRecordsStillCompare` |
| A judgement of stored output is recorded on the judged run's work unless another is named; a closed work is never written to implicitly or reopened; the judged run lists it from any work, as the reader may see it; a file label is not a run | `TestAJudgementOfStoredOutputGoesWhereItWasMeant`, `TestAPrivateJudgementIsNotListedOnItsSource`, `TestAFileNamedLikeStoredOutputIsNotAJudgement`, `TestALegacyJudgementIsStillListed`, `TestNothingIsRecordedOnAClosedWorkItemUnlessNamed` |
| A destination is never dropped: a work id and an assignment on another item, or extra words before `--`, are refused before anything runs or an id is taken | `TestContradictoryDestinationsAreRefusedBeforeRunning` |
| A run's criterion is stored as written (inner spacing kept); displays escape line breaks | `TestACriterionIsKeptAsWritten` |
| A path Git lists as changed after a run that declared it is shown with the digest taken before the run started, and only what is seen at the path here (not found, still here with bytes not compared, cannot be looked at); never that the command read it or that its bytes differ; matched across worktrees | `TestAChangedInputSaysWhatWasDeclared` |
| A package and `check` say who recorded the objective revision; only one recorded by the owner is called the owner's; a missing author is said | `TestThePackageSaysWhoRecordedTheObjective` |
| An input says where it came from when recorded (a declared file, or a run's output given as stdin); a file named like a stored-output label with the same bytes is not that run's reader; an older record matched by label and digest is listed only as a candidate, on any work item, hidden where private | `TestAFileWithTheSameBytesAsStoredOutputIsNotItsReader`, `TestALegacyJudgementIsStillListed` |
| `check` says when the work item was closed or parked while the assignment was open, with the owner's note, and exits 3 under `--exit-code`; the assignment is not withdrawn by it | `TestCheckSaysTheWorkItemWasClosed` |
| `show` of a result carries the owner's readings of it, each with the objective revision it was made against and whether that is still current, text and JSON; `show C` shows the result a reading judges | `TestShowResultCarriesTheOwnersReading`, `TestShowAReadingShowsTheResultItJudges` |
| `show` of an entry says what was recorded later about it: the correction or retraction that ended it, the owner's decisions on it; the package that listed it is not rewritten | `TestShowAnEntrySaysWhatWasRecordedLaterAboutIt` |
| The owner's web item pages show the same later facts as the commands: a result's readings, the runs given a run's output, what ended a correction; a reading's id opens its result; the package page is unchanged | `TestWebItemPagesSayWhatWasRecordedLater` |
| A package prepared while its work item is parked or closed says so, with the owner's note, and `handoff` warns; a package for active work does not mention status | `TestAPackageForStoppedWorkSaysSo` |
| `check` marks a correction added since the handoff that has itself been replaced or withdrawn as no longer in force, and advises on conflicts only while a new correction is in force | `TestCheckMarksANewCorrectionThatHasEndedSince` |
| A decided proposal leaves OPEN / UNCERTAIN in `work show` and is listed with the decision that answered it; the web work page tags it | `TestADecidedProposalIsNotListedAsOpen` |
| `show` of an assignment says what came since (objective now, reports, withdrawal, work stopped) above the package, which is unchanged; `show` of a run says the objective moved, the paths Git lists as changed, and what was recorded about it, withholding for a reviewer what `work show` withholds | `TestShowAssignmentAndRunSayWhatCameSince` |
| `show` of an assignment and its web page say which corrections were added, replaced or withdrawn after the package was prepared; the package is unchanged | `TestAnAssignmentSaysCorrectionsChangedSince` |
| A package lists a proposal the owner has decided apart from the open ones, with its decision, and a decision names what it answers; an independent package names neither | `TestAPackageDoesNotListADecidedProposalAsOpen` |
| `show` of a result and its web page say when the objective has moved past the revision it answers and the owner has not read it against the current one | `TestAResultSaysWhenTheObjectiveMovedPastIt` |
| Entries recorded about an entry or a result (an observation answering a hypothesis, an outcome), another report on the same assignment, and on the web what bears on a run now, are shown with the item; an independent participant does not see hypotheses or proposals through them | `TestEntriesRecordedAboutAnItemAreShownWithIt` |
| A state that may predate an item (a work item parked before its package; the objective a late result arrived under) is said as "now", never "since"; no reading recorded is not said to be no reading; a package names what a decision is on only if that record is in the package | `TestNowIsNotSince` |
| The owner finds a private note about a private try, and a later revision, on the try itself (CLI, JSON, web) before sharing it; after sharing, the note is still marked private there and no participant, package or participant JSON carries it | `TestANoteOnAPrivateTryIsFoundFromIt` |
| A reading, a handoff or an entry participants see, submitted from a web page that showed r2 after another client revised to r3, is not recorded (no reading, assignment or entry); a form that does not say which objective it showed is refused; reloaded, the same request is recorded once under r3 | `TestFormsFromAPageAreNotRecordedUnderALaterObjective`, `TestHandoffWithExpectedRevisionIsRefusedWhenItMoves` |
| A note or an entry recorded --re an assignment or an attached file is shown when that item is opened (CLI text and JSON, web), as for runs, results and entries; the package is unchanged; a participant does not see the note, an independent reviewer no interpretation | `TestANoteOnAnAssignmentOrFileIsFoundFromIt` |
| A message about the outcome of an action is shown only if this server issued it: a link carrying text (?flash=…) or an unknown id shows nothing; a real outcome shows after the redirect, behind a path prefix too, and no text the owner wrote is put in the URL | `TestOnlyTheServerSaysWhatHappened` |
| Every form the pages render for an action bound to the objective (decide, reconcile, handoff, entries, revise) says which objective it showed, and the decide form records a decision as rendered; on the command line `--seen N` on add, reconcile and handoff refuses the write if rN is no longer current, and without it nothing changes | `TestEveryRevisionBoundFormSaysWhichObjective`, `TestSeenOnTheCommandLine` |
| A handoff from a dirty tree hands over no uncommitted change unless files are chosen, and says only that the sender kept some; `--include` previews whole files with a digest and creates nothing; the printed confirmation names the work item and objective revision, so a moved focus or a new revision creates nothing; a file changed, deleted or added under a chosen directory after the preview is refused and named; a receiver in a clone applies the patch and has the source the assignment means, for staged, re-edited, new, deleted, renamed, executable and binary files; the kept file reaches no path a participant reads; the web handoff form says the uncommitted changes stay and gives the command that chooses files | `TestHandoffSendsOnlyTheChosenFiles`, `TestAParcelCarriesEveryKindOfChange`, `TestAParcelChangedByDeletionOrNewFileIsRefused`, `TestAConfirmationNamesWhatItWasPreviewedFor`, `TestTheWebHandoffSaysUncommittedChangesStay` |
| A package tells each run against what the receiver is given: the run on exactly the commit and the files handed over is said to be on it, a run that also had a kept change is said to have changes not handed over (unnamed) with the same command's differing outcome on the source handed over beside it, a run on another commit is another source; a kept note that changes nothing gets no such line; when no run is on the source handed over, that is said; a staged rename handed over still matches; a run that lacked or changed a file handed over is another source; runs fed different inputs, or unfinished, are not set beside each other; the output of a failed run with kept changes is not quoted, and the sender is told its record stays readable | `TestRunsInAPackageAreToldAgainstWhatIsHandedOver`, `TestAKeptNoteThatChangesNothingIsNotSetBesideTheCase`, `TestARunWithARenameHandedOverIsOnTheSourceHandedOver`, `TestAKeptChangeDoesNotArriveInAFailedRunsOutputTail`, `TestRunsFedDifferentInputsAreNotTheSameCommand`, `TestAnUnfinishedRunIsNotADifferentOutcome`, `TestARunWithOtherContentOfAHandedOverFileIsAnotherSource` |
| A receiver and an independent reviewer learn that the owner's tree was dirty when a run or an attachment was recorded, not the names of its uncommitted files, by any participant path (show, work show, check, guide, find, package, JSON); "changed since" and compare say that such paths are not shown rather than that nothing changed; the owner sees them, and a participant sees the names in their own records | `TestUncommittedNamesStayWithWhoeverRecorded` |
| Another participant who delivers the same words on an assignment gets a report of their own and never the earlier author's record; a key one author used is refused to another; a participant reading someone else's report (text or JSON) learns that their tree was dirty, not its file names; a run made private by reading a private try stays off the assignment it was recorded for | `TestAnIdenticalReportFromAnotherAuthorIsTheirOwn`, `TestARunMadePrivateByItsInputStaysOffTheAssignment` |
