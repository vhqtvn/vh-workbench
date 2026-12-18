package view

import (
	"fmt"
	"strings"

	"github.com/vhqtvn/vh-workbench/internal/gitx"
	"github.com/vhqtvn/vh-workbench/internal/store"
	"github.com/vhqtvn/vh-workbench/internal/workspace"
)

// Continuity says whether the repository now at a workspace's path still
// holds the commits that records made from that path (since it was bound)
// were made at. A binding names a path, and a different repository can
// appear at the same path: the registry and the state then still agree, so
// only the commits can tell.
//
//	Checked  how many recorded commits were looked up (0: nothing to go on)
//	Absent   those no longer in the repository here
//
// Absent commits mean either a different repository at this path, or this
// repository's history was rewritten and the old commits pruned. vhwb does
// not decide which; the owner confirms by binding the path again.
type Continuity struct {
	Checked int              `json:"checked"`
	Absent  []store.Recorded `json:"absent,omitempty"`
	Shallow bool             `json:"shallow,omitempty"`
	Known   bool             `json:"known"`
}

// CheckContinuity looks up to 8 recent recorded commits, in one git call.
func CheckContinuity(s *workspace.Session, now gitx.Snapshot) Continuity {
	return CheckContinuityOf(s.Store, now, s.Workspace.BoundAt)
}

// CheckContinuityOf is CheckContinuity for a checkout bound at boundAt.
func CheckContinuityOf(st *store.Store, now gitx.Snapshot, boundAt string) Continuity {
	if !now.Git || now.Root == "" {
		return Continuity{}
	}
	recs, err := st.RecordedHeads(now.Root, boundAt, 8)
	if err != nil || len(recs) == 0 {
		return Continuity{}
	}
	heads := make([]string, len(recs))
	for i, r := range recs {
		heads[i] = r.Head
	}
	absent, shallow, ok := gitx.Absent(now.Root, heads)
	if !ok {
		return Continuity{}
	}
	c := Continuity{Checked: len(recs), Shallow: shallow, Known: true}
	gone := map[string]bool{}
	for _, h := range absent {
		gone[h] = true
	}
	for _, r := range recs {
		if gone[r.Head] {
			c.Absent = append(c.Absent, r)
		}
	}
	return c
}

// Warning is one line for the owner when recorded commits are absent, or "".
func (c Continuity) Warning(path, projectID string) string {
	if len(c.Absent) == 0 {
		return ""
	}
	var ids []string
	for _, r := range c.Absent {
		ids = append(ids, fmt.Sprintf("%s at %s", r.ID, short(r.Head)))
	}
	why := "a different repository is now at this path, or this repository's history was rewritten and the old commits pruned"
	if c.Shallow {
		why = "this is a shallow clone (old commits may simply not be fetched), a different repository is now at this path, or history was rewritten"
	}
	return fmt.Sprintf("%d of %d commit(s) recorded from %s are not in the repository there now (%s): %s. Evidence recorded here is attributed to project %s; check before relying on it. If it is the same project, confirm: vhwb open --unbind && vhwb open --project %s",
		len(c.Absent), c.Checked, path, strings.Join(ids, ", "), why, projectID, projectID)
}

func short(h string) string {
	if len(h) > 10 {
		return h[:10]
	}
	return h
}
