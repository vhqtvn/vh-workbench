package handoff

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/vhqtvn/vh-workbench/internal/gitx"
	"github.com/vhqtvn/vh-workbench/internal/home"
	"github.com/vhqtvn/vh-workbench/internal/store"
	"github.com/vhqtvn/vh-workbench/internal/view"
	"github.com/vhqtvn/vh-workbench/internal/workspace"
)

// These tests control the interleaving exactly: Create stops at a named
// point and another connection to the same store — standing in for another
// vhwb process — writes at that moment. No timing, no retries in the test.

func setup(t *testing.T) (*workspace.Session, *store.Store) {
	t.Helper()
	base := t.TempDir()
	dir := filepath.Join(base, "proj")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	s, err := workspace.Init(home.Home{Root: filepath.Join(base, "home")}, dir, workspace.InitOptions{Name: "proj"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if _, _, err := s.Store.CreateWork("", "OBJECTIVE-R1", "owner"); err != nil {
		t.Fatal(err)
	}
	other, err := store.Open(s.Store.Path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { other.Close() })
	return s, other
}

var objectiveLine = regexp.MustCompile(`(?m)^## Objective \(revision r(\d+)[^\n]*\n\n([^\n]*)`)

// statedObjective is what the package tells the participant.
func statedObjective(t *testing.T, pkg string) (int, string) {
	t.Helper()
	m := objectiveLine.FindStringSubmatch(pkg)
	if m == nil {
		t.Fatalf("package states no objective:\n%s", pkg)
	}
	n, _ := strconv.Atoi(m[1])
	return n, m[2]
}

// published returns the assignments another process can see, and checks
// that each names a stored package that states the recorded objective.
func published(t *testing.T, s *workspace.Session, other *store.Store) []store.Assignment {
	t.Helper()
	as, err := other.Assignments("W1")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range as {
		b, err := s.Artifacts.Read(a.PackageSHA)
		if err != nil {
			t.Fatalf("%s is visible but its package is not stored: %v", a.ID, err)
		}
		if rev, _ := statedObjective(t, string(b)); rev != a.IntentRev {
			t.Fatalf("%s is recorded under r%d but its package states r%d", a.ID, a.IntentRev, rev)
		}
	}
	return as
}

func TestRevisionAtEveryStepOfAHandoffYieldsAConsistentAssignment(t *testing.T) {
	for _, step := range []string{"loaded", "stored"} {
		t.Run(step, func(t *testing.T) {
			s, other := setup(t)
			revised := false
			pause := func(at string) {
				if at == step && !revised {
					revised = true
					if _, err := other.Revise("W1", 1, "OBJECTIVE-R2", "changed mid-handoff", "owner"); err != nil {
						t.Fatal(err)
					}
				}
			}
			a, pkg, err := Create(s, Request{WorkID: "W1", To: "agent:a", Purpose: "implement", Actor: "owner", Pause: pause})
			if err != nil {
				t.Fatal(err)
			}
			rev, text := statedObjective(t, pkg)
			if a.IntentRev != 2 || rev != 2 || text != "OBJECTIVE-R2" {
				t.Fatalf("assignment r%d, package r%d %q; want both r2 OBJECTIVE-R2", a.IntentRev, rev, text)
			}
			if as := published(t, s, other); len(as) != 1 || as[0].ID != a.ID {
				t.Fatalf("want exactly %s published, got %+v", a.ID, as)
			}
		})
	}
}

func TestAnAssignmentIsInvisibleUntilItsPackageIsStored(t *testing.T) {
	s, other := setup(t)
	seen := map[string]int{}
	pause := func(at string) {
		as, err := other.Assignments("W1")
		if err != nil {
			t.Fatal(err)
		}
		seen[at] = len(as)
	}
	if _, _, err := Create(s, Request{WorkID: "W1", To: "agent:a", Purpose: "implement", Actor: "owner", Pause: pause}); err != nil {
		t.Fatal(err)
	}
	if seen["loaded"] != 0 || seen["stored"] != 0 {
		t.Fatalf("another process saw an assignment before it was published: %v", seen)
	}
	if as := published(t, s, other); len(as) != 1 {
		t.Fatalf("want one assignment after publication, got %d", len(as))
	}
	f, _ := view.Load(other, "W1")
	o := view.Derive(s, f, s.Snapshot(), false)
	if !o.Assignments[0].Awaiting {
		t.Fatalf("a published assignment should be awaiting its report")
	}
}

func TestInterruptedHandoffLeavesNothingBehind(t *testing.T) {
	for _, step := range []string{"loaded", "stored"} {
		t.Run(step, func(t *testing.T) {
			s, other := setup(t)
			crash := errors.New("process killed")
			func() {
				defer func() {
					if r := recover(); r != crash {
						panic(r)
					}
				}()
				Create(s, Request{WorkID: "W1", To: "agent:a", Purpose: "implement", Actor: "owner", Pause: func(at string) {
					if at == step {
						panic(crash)
					}
				}})
			}()
			if as := published(t, s, other); len(as) != 0 {
				t.Fatalf("an interrupted handoff left %d assignment(s) that look handed over", len(as))
			}
			f, _ := view.Load(other, "W1")
			o := view.Derive(s, f, s.Snapshot(), false)
			for _, at := range o.Attention {
				if strings.Contains(at, "has not reported") {
					t.Fatalf("an interrupted handoff appears as awaiting a participant: %q", at)
				}
			}
		})
	}
}

func TestObjectiveThatKeepsChangingFailsTheHandoffCleanly(t *testing.T) {
	s, other := setup(t)
	pause := func(at string) {
		if at == "stored" {
			cur, _ := other.Intents("W1")
			if _, err := other.Revise("W1", len(cur), "OBJECTIVE-AGAIN", "", "owner"); err != nil {
				t.Fatal(err)
			}
		}
	}
	_, _, err := Create(s, Request{WorkID: "W1", To: "agent:a", Purpose: "implement", Actor: "owner", Pause: pause})
	if err == nil || !strings.Contains(err.Error(), "no assignment was made") {
		t.Fatalf("want a clean failure, got %v", err)
	}
	if as := published(t, s, other); len(as) != 0 {
		t.Fatalf("a failed handoff published %d assignment(s)", len(as))
	}
}

func TestUnstorablePackagePublishesNothing(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not stop root")
	}
	s, other := setup(t)
	os.MkdirAll(s.Artifacts.Dir, 0o700)
	if err := os.Chmod(s.Artifacts.Dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(s.Artifacts.Dir, 0o700)
	_, _, err := Create(s, Request{WorkID: "W1", To: "agent:a", Purpose: "implement", Actor: "owner"})
	if err == nil || !strings.Contains(err.Error(), "no assignment was made") {
		t.Fatalf("want a refusal naming that nothing was made, got %v", err)
	}
	if as := published(t, s, other); len(as) != 0 {
		t.Fatalf("an unstored package was published as %d assignment(s)", len(as))
	}
}

// A correction made while the package is being prepared is either in the
// package or reported by `check` as new — never neither.
func TestCorrectionDuringHandoffIsInThePackageOrReportedAsNew(t *testing.T) {
	for _, step := range []string{"loaded", "stored"} {
		t.Run(step, func(t *testing.T) {
			s, other := setup(t)
			var c store.Entry
			pause := func(at string) {
				if at == step && c.ID == "" {
					var err error
					if c, err = other.AddEntry(store.Entry{WorkID: "W1", Kind: "correction", Author: "owner", Body: "CORRECTION-MID-HANDOFF"}); err != nil {
						t.Fatal(err)
					}
				}
			}
			a, pkg, err := Create(s, Request{WorkID: "W1", To: "agent:a", Purpose: "implement", Actor: "owner", Pause: pause})
			if err != nil {
				t.Fatal(err)
			}
			inPackage := strings.Contains(pkg, "CORRECTION-MID-HANDOFF")
			newSince := store.IDNum(c.ID) > a.AsOf
			if inPackage == newSince {
				t.Fatalf("correction %s: in package %v, counted as new since %s (as_of %d) %v — exactly one must hold", c.ID, inPackage, a.ID, a.AsOf, newSince)
			}
		})
	}
}

func TestPackageDoesNotClaimAPatchThatWasNotKept(t *testing.T) {
	s, _ := setup(t)
	f, _ := view.Load(s.Store, "W1")
	o := view.Derive(s, f, s.Snapshot(), false)
	a := store.Assignment{ID: "A9", WorkID: "W1", Participant: "agent:a", Purpose: "implement"}
	a.Source.Git, a.Source.Dirty, a.Source.Head, a.Source.DirtyHash = true, true, strings.Repeat("c", 40), strings.Repeat("d", 64)
	pkg := Build(o, a, Options{PatchErr: errors.New("disk full")})
	if strings.Contains(pkg, "--patch") || !strings.Contains(pkg, "NOT kept") || !strings.Contains(pkg, "disk full") {
		t.Fatalf("package misdescribes a missing patch:\n%s", pkg)
	}
	a.PatchSHA = "abc"
	if pkg := Build(o, a, Options{}); !strings.Contains(pkg, "vhwb show A9 --patch") {
		t.Fatalf("package does not point at a kept patch:\n%s", pkg)
	}
}

// Found by an independent investigation: the artifact store returned a
// blob id together with its error, and the handoff recorded it, so the
// package pointed at a patch that was never stored. Uncommitted changes are
// now sent only when chosen, so failing to keep them makes no assignment.
//
// The shard made read-only is the patch's; the package's blob could share
// it (one chance in 256), which made an earlier form of this test flaky. A
// failure there is a failure of the handoff too, so both outcomes are
// checked to make nothing.
func TestPatchWhoseStoreFailedIsNotClaimed(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not stop root")
	}
	s, _ := setup(t)
	root := s.Workspace.Path
	// This test makes and commits to a repository at the workspace root.
	// When the temporary directory is inside another repository, the
	// workspace is bound to that repository's root, and the commit and the
	// files below would land in it.
	if _, err := os.Lstat(filepath.Join(root, ".git")); err == nil {
		t.Skipf("the workspace is an existing repository (%s): the temporary directory is inside one; nothing is written there", root)
	}
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.email=a@b.invalid", "-c", "user.name=a", "commit", "-q", "--allow-empty", "-m", "c"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(string(out))
		}
	}
	os.WriteFile(filepath.Join(root, "dirty.txt"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(root, "private.txt"), []byte("mine"), 0o644)
	p, err := gitx.MakeParcel(root, []string{"dirty.txt"})
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(p.Bytes)
	shard := filepath.Join(s.Artifacts.Dir, hex.EncodeToString(sum[:])[:2])
	os.MkdirAll(shard, 0o700)
	os.Chmod(shard, 0o500) // the rename of the patch into place fails
	t.Cleanup(func() { os.Chmod(shard, 0o700) })
	a, _, err := Create(s, Request{WorkID: "W1", To: "agent:a", Purpose: "implement", Actor: "owner", Parcel: &p})
	if err == nil || a.PatchSHA != "" {
		t.Fatalf("an assignment was made with a patch that was not kept: %+v", a)
	}
	if as, _ := s.Store.Assignments("W1"); len(as) != 0 {
		t.Fatalf("assignments after a failed handoff: %v", as)
	}
	os.Chmod(shard, 0o700)

	// Without a parcel nothing uncommitted is sent, and the source it
	// means is the commit alone.
	a, pkg, err := Create(s, Request{WorkID: "W1", To: "agent:a", Purpose: "implement", Actor: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	if a.PatchSHA != "" || a.Source.Dirty || a.Source.Files != nil || strings.Contains(pkg, "--patch") || strings.Contains(pkg, "private.txt") || !strings.Contains(pkg, "not handed over") {
		t.Fatalf("default handoff sent or described uncommitted changes: %+v\n%s", a, pkg)
	}
}

// A parcel confirmed on one commit is not made into an assignment on
// another: if the commit moved after the confirmation was checked, nothing
// is published.
func TestAParcelIsNotPublishedOnAnotherCommit(t *testing.T) {
	s, st := setup(t)
	_, _, err := Create(s, Request{WorkID: "W1", To: "agent:a", Purpose: "implement", Actor: "owner", Parcel: &gitx.Parcel{}, Head: strings.Repeat("0", 40)})
	if err == nil || !strings.Contains(err.Error(), "the commit moved while this handoff was being made") {
		t.Fatalf("err = %v", err)
	}
	if as, _ := st.Assignments("W1"); len(as) != 0 {
		t.Fatalf("published: %v", as)
	}
}
