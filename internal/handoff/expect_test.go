package handoff

import (
	"errors"
	"testing"

	"github.com/vhqtvn/vh-workbench/internal/store"
)

// A brief written while reading r1 must not be handed over under r2. With
// ExpectRev the handoff is refused when another client revises before the
// package is read, and when it revises between storing the package and
// publishing; no assignment is made either way. Without ExpectRev (the CLI)
// the existing behaviour holds: rebuild under the current objective.
func TestHandoffWithExpectedRevisionIsRefusedWhenItMoves(t *testing.T) {
	for _, at := range []string{"before", "loaded", "stored"} {
		t.Run(at, func(t *testing.T) {
			s, other := setup(t)
			cur := 1
			revise := func() {
				in, err := other.Revise("W1", cur, "OBJECTIVE-NEXT", "moved by another client", "agent:x")
				if err != nil {
					t.Fatal(err)
				}
				cur = in.Rev
			}
			if at == "before" {
				revise()
			}
			pause := func(step string) {
				if step == at {
					revise()
				}
			}
			_, _, err := Create(s, Request{WorkID: "W1", To: "agent:a", Purpose: "implement", Brief: "written at r1", Actor: "owner", ExpectRev: 1, Pause: pause})
			var c *store.RevisionConflict
			if !errors.As(err, &c) || c.Base != 1 || c.Current.Rev != 2 || c.What != "assignment" {
				t.Fatalf("want a conflict from r1 to r2, got %v", err)
			}
			if as, _ := s.Store.Assignments("W1"); len(as) != 0 {
				t.Fatalf("an assignment was made: %+v", as)
			}
		})
	}
	s, other := setup(t)
	other.Revise("W1", 1, "OBJECTIVE-R2", "moved", "agent:x")
	a, pkg, err := Create(s, Request{WorkID: "W1", To: "agent:a", Purpose: "implement", Actor: "owner"})
	if n, _ := statedObjective(t, pkg); err != nil || a.IntentRev != 2 || n != 2 {
		t.Fatalf("without ExpectRev: %v %d %d", err, a.IntentRev, n)
	}
	a, pkg, err = Create(s, Request{WorkID: "W1", To: "agent:b", Purpose: "implement", Actor: "owner", ExpectRev: 2})
	if n, _ := statedObjective(t, pkg); err != nil || a.IntentRev != 2 || n != 2 {
		t.Fatalf("matching ExpectRev: %v %d %d", err, a.IntentRev, n)
	}
}

// An entry or a reading written against r1 is not recorded once r2 is
// current; one without an expected revision is recorded under r2.
func TestEntryAndReadingWithExpectedRevision(t *testing.T) {
	s, other := setup(t)
	a, _, err := Create(s, Request{WorkID: "W1", To: "agent:a", Purpose: "implement", Actor: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	r, _, err := s.Store.AddResult(store.Result{AssignmentID: a.ID, Status: "done", Body: "done"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Revise("W1", 1, "OBJECTIVE-R2", "moved", "agent:x"); err != nil {
		t.Fatal(err)
	}
	var c *store.RevisionConflict
	if _, err := s.Store.AddEntry(store.Entry{WorkID: "W1", Kind: "observation", Author: "owner", Body: "read at r1", ExpectRev: 1}); !errors.As(err, &c) || c.What != "observation" {
		t.Fatalf("entry: %v", err)
	}
	if _, err := s.Store.ReconcileAt(r.ID, "applies", "read at r1", "owner", 1); !errors.As(err, &c) || c.What != "reading" {
		t.Fatalf("reading: %v", err)
	}
	es, _ := s.Store.Entries("W1")
	if rcs, _ := s.Store.Reconciliations("W1"); len(es) != 0 || len(rcs) != 0 {
		t.Fatalf("something was recorded: %+v %+v", es, rcs)
	}
	if e, err := s.Store.AddEntry(store.Entry{WorkID: "W1", Kind: "observation", Author: "owner", Body: "no expectation"}); err != nil || e.IntentRev != 2 {
		t.Fatalf("entry without ExpectRev: %v %+v", err, e)
	}
	if rc, err := s.Store.ReconcileAt(r.ID, "applies", "", "owner", 2); err != nil || rc.IntentRev != 2 {
		t.Fatalf("reading at r2: %v", err)
	}
}
