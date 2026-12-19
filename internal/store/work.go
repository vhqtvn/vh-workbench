package store

import (
	"database/sql"
	"fmt"
	"strings"
)

type Work struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	CreatedAt string `json:"created_at"`
	CreatedBy string `json:"created_by"`
	ClosedAt  string `json:"closed_at,omitempty"`
	CloseNote string `json:"close_note,omitempty"`
	SeenAt    string `json:"seen_at,omitempty"`
}

// Intent is one revision of what a work item is pursuing.
type Intent struct {
	WorkID    string `json:"work_id"`
	Rev       int    `json:"rev"`
	Text      string `json:"text"`
	Reason    string `json:"reason,omitempty"`
	Author    string `json:"author"`
	CreatedAt string `json:"created_at"`
}

// RevisionConflict is returned when a revision was based on an objective
// that is no longer current. Nothing was written.
type RevisionConflict struct {
	Base    int
	Current Intent
	// What was being recorded when it was not a revision ("observation",
	// "reading", "assignment"); empty for a revision.
	What string
}

func (e *RevisionConflict) Error() string {
	if e.What != "" {
		return fmt.Sprintf("the objective changed: this %s was written against revision %d, and it is now revision %d (by %s at %s). Nothing was recorded; read r%d, then record it again if it still holds",
			e.What, e.Base, e.Current.Rev, e.Current.Author, e.Current.CreatedAt, e.Current.Rev)
	}
	return fmt.Sprintf("objective changed since revision %d: it is now revision %d (by %s at %s). Nothing was written; read the current objective and revise from --base %d",
		e.Base, e.Current.Rev, e.Current.Author, e.Current.CreatedAt, e.Current.Rev)
}

const workCols = `id,title,status,created_at,created_by,COALESCE(closed_at,''),close_note,COALESCE(seen_at,'')`

func scanWork(r interface{ Scan(...any) error }) (Work, error) {
	var w Work
	err := r.Scan(&w.ID, &w.Title, &w.Status, &w.CreatedAt, &w.CreatedBy, &w.ClosedAt, &w.CloseNote, &w.SeenAt)
	return w, err
}

// CreateWork starts a work item with revision 1 of its intent.
func (s *Store) CreateWork(title, intent, actor string) (Work, Intent, error) {
	intent = strings.TrimSpace(intent)
	if intent == "" {
		return Work{}, Intent{}, fmt.Errorf("a work item needs a request, question or idea to start from")
	}
	if title == "" {
		title = firstLine(intent, 72)
	}
	var w Work
	var in Intent
	err := s.tx(func(tx *sql.Tx) error {
		id, err := nextID(tx, "W")
		if err != nil {
			return err
		}
		now := s.now()
		w = Work{ID: id, Title: title, Status: "active", CreatedAt: now, CreatedBy: actor}
		if _, err := tx.Exec(`INSERT INTO work(id,title,status,created_at,created_by) VALUES(?,?,?,?,?)`, id, title, "active", now, actor); err != nil {
			return err
		}
		in = Intent{WorkID: id, Rev: 1, Text: intent, Author: actor, CreatedAt: now}
		_, err = tx.Exec(`INSERT INTO intent(work_id,rev,text,reason,author,created_at) VALUES(?,?,?,?,?,?)`, id, 1, intent, "", actor, now)
		return err
	})
	return w, in, err
}

func firstLine(s string, max int) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	r := []rune(strings.TrimSpace(s))
	if len(r) > max {
		return string(r[:max-1]) + "…"
	}
	return string(r)
}

func (s *Store) Work(id string) (Work, error) {
	w, err := scanWork(s.q.QueryRow(`SELECT `+workCols+` FROM work WHERE id=?`, id))
	return w, notFound("work", id, err)
}

func (s *Store) Works(includeClosed bool) ([]Work, error) {
	q := `SELECT ` + workCols + ` FROM work`
	if !includeClosed {
		q += ` WHERE status != 'closed'`
	}
	rows, err := s.q.Query(q + ` ORDER BY CAST(substr(id,2) AS INTEGER)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Work
	for rows.Next() {
		w, err := scanWork(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// SetWorkStatus moves a work item between active, parked and closed.
func (s *Store) SetWorkStatus(id, status, note string) error {
	switch status {
	case "active", "parked", "closed":
	default:
		return fmt.Errorf("unknown work status %q (active, parked, closed)", status)
	}
	var closed any
	if status == "closed" {
		closed = s.now()
	}
	res, err := s.db.Exec(`UPDATE work SET status=?, closed_at=?, close_note=? WHERE id=?`, status, closed, note, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return notFound("work", id, sql.ErrNoRows)
	}
	return nil
}

// MarkSeen records that the owner has looked at the work as of now.
func (s *Store) MarkSeen(id string) error {
	_, err := s.db.Exec(`UPDATE work SET seen_at=? WHERE id=?`, s.now(), id)
	return err
}

func scanIntent(r interface{ Scan(...any) error }) (Intent, error) {
	var i Intent
	err := r.Scan(&i.WorkID, &i.Rev, &i.Text, &i.Reason, &i.Author, &i.CreatedAt)
	return i, err
}

const intentCols = `work_id,rev,text,reason,author,created_at`

func currentIntent(q interface {
	QueryRow(string, ...any) *sql.Row
}, workID string) (Intent, error) {
	i, err := scanIntent(q.QueryRow(`SELECT `+intentCols+` FROM intent WHERE work_id=? ORDER BY rev DESC LIMIT 1`, workID))
	return i, notFound("work", workID, err)
}

func (s *Store) CurrentIntent(workID string) (Intent, error) { return currentIntent(s.q, workID) }

func (s *Store) Intents(workID string) ([]Intent, error) {
	rows, err := s.q.Query(`SELECT `+intentCols+` FROM intent WHERE work_id=? ORDER BY rev`, workID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Intent
	for rows.Next() {
		i, err := scanIntent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// Revise appends intent revision base+1. If base is not the current revision
// the call fails with *RevisionConflict and writes nothing: a concurrent
// revision is never overwritten and never silently merged.
func (s *Store) Revise(workID string, base int, text, reason, actor string) (Intent, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return Intent{}, fmt.Errorf("the revised objective is empty")
	}
	var out Intent
	err := s.tx(func(tx *sql.Tx) error {
		cur, err := currentIntent(tx, workID)
		if err != nil {
			return err
		}
		if cur.Rev != base {
			return &RevisionConflict{Base: base, Current: cur}
		}
		out = Intent{WorkID: workID, Rev: base + 1, Text: text, Reason: reason, Author: actor, CreatedAt: s.now()}
		_, err = tx.Exec(`INSERT INTO intent(work_id,rev,text,reason,author,created_at) VALUES(?,?,?,?,?,?)`,
			out.WorkID, out.Rev, out.Text, out.Reason, out.Author, out.CreatedAt)
		return err
	})
	return out, err
}

// Entry kinds. A note is the owner's private thought; a correction is the
// owner speaking to every future participant; the rest are attributed claims
// or choices.
var EntryKinds = []string{"note", "correction", "observation", "hypothesis", "proposal", "decision", "candidate", "outcome", "retraction", "share"}

// A correction with `ends` set replaces that correction; a retraction
// (`ends`, body = the reason) withdraws it. Either way the earlier
// correction is kept and shown as no longer in force. Nothing else ends a
// correction: a new objective revision does not.

type Entry struct {
	ID      string `json:"id"`
	WorkID  string `json:"work_id"`
	Kind    string `json:"kind"`
	Private bool   `json:"private,omitempty"`
	Author  string `json:"author"`
	// IntentRev is the objective current when the entry was recorded. For an
	// entry made for an assignment, the objective it bears on is the
	// assignment's (see view.Attribution).
	IntentRev    int    `json:"objective_rev_at_record"`
	AssignmentID string `json:"assignment_id,omitempty"`
	ReID         string `json:"re,omitempty"`
	// Ends: the correction this entry ends — a correction replacing it or a
	// retraction withdrawing it. Never inferred from ReID.
	Ends      string `json:"ends,omitempty"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at"`
	// ExpectRev, when set, is the objective revision the writer was looking
	// at. AddEntry refuses (*RevisionConflict) if another is current when it
	// commits. Not stored: IntentRev records what was current.
	ExpectRev int `json:"-"`
}

// AddEntry appends an entry stamped with the objective revision current at
// that moment. It never touches the intent, whatever the entry says.
func (s *Store) AddEntry(e Entry) (Entry, error) {
	ok := false
	for _, k := range EntryKinds {
		ok = ok || k == e.Kind
	}
	if !ok {
		return e, fmt.Errorf("unknown entry kind %q (one of %s)", e.Kind, strings.Join(EntryKinds, ", "))
	}
	e.Body = strings.TrimSpace(e.Body)
	if e.Body == "" {
		return e, fmt.Errorf("empty %s", e.Kind)
	}
	if e.Kind == "note" {
		e.Private = true
	}
	err := s.tx(func(tx *sql.Tx) error {
		cur, err := currentIntent(tx, e.WorkID)
		if err != nil {
			return err
		}
		if e.ExpectRev != 0 && e.ExpectRev != cur.Rev {
			return &RevisionConflict{Base: e.ExpectRev, Current: cur, What: e.Kind}
		}
		if err := endsCorrection(tx, e); err != nil {
			return err
		}
		if e.AssignmentID != "" {
			var work string
			if err := tx.QueryRow(`SELECT work_id FROM assignment WHERE id=?`, e.AssignmentID).Scan(&work); err != nil {
				return notFound("assignment", e.AssignmentID, err)
			}
			if work != e.WorkID {
				return fmt.Errorf("%s belongs to %s, not %s", e.AssignmentID, work, e.WorkID)
			}
		}
		if e.ID, err = nextID(tx, "N"); err != nil {
			return err
		}
		e.IntentRev, e.CreatedAt = cur.Rev, s.now()
		_, err = tx.Exec(`INSERT INTO entry(id,work_id,kind,private,author,intent_rev,assignment_id,re_id,ends,body,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
			e.ID, e.WorkID, e.Kind, e.Private, e.Author, e.IntentRev, nullStr(e.AssignmentID), nullStr(e.ReID), nullStr(e.Ends), e.Body, e.CreatedAt)
		return err
	})
	return e, err
}

// endsCorrection checks, inside the writing transaction, that an entry which
// replaces or withdraws a correction names one that is still in force on the
// same work item. Two owners' edits racing to end the same correction cannot
// both succeed.
func endsCorrection(tx *sql.Tx, e Entry) error {
	switch {
	case e.Kind == "retraction" && e.Ends == "":
		return fmt.Errorf("a retraction must name the correction it withdraws")
	case e.Ends == "":
		return nil
	case e.Kind != "retraction" && e.Kind != "correction":
		return fmt.Errorf("only a correction or a retraction can end a correction")
	}
	var kind, work string
	err := tx.QueryRow(`SELECT kind, work_id FROM entry WHERE id=?`, e.Ends).Scan(&kind, &work)
	if err == sql.ErrNoRows {
		return fmt.Errorf("%s not found", e.Ends)
	}
	if err != nil {
		return err
	}
	if kind != "correction" {
		return fmt.Errorf("%s is a %s, not a correction; only corrections are replaced or withdrawn", e.Ends, kind)
	}
	if work != e.WorkID {
		return fmt.Errorf("%s belongs to %s, not %s", e.Ends, work, e.WorkID)
	}
	var by, byKind string
	err = tx.QueryRow(`SELECT id, kind FROM entry WHERE ends=? ORDER BY CAST(substr(id,2) AS INTEGER) LIMIT 1`, e.Ends).Scan(&by, &byKind)
	if err == nil {
		how := "replaced by"
		if byKind == "retraction" {
			how = "withdrawn by"
		}
		return fmt.Errorf("%s is no longer in force (%s %s); replace or withdraw %s instead, or give a new correction", e.Ends, how, by, by)
	}
	if err != sql.ErrNoRows {
		return err
	}
	return nil
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

const entryCols = `id,work_id,kind,private,author,intent_rev,COALESCE(assignment_id,''),COALESCE(re_id,''),COALESCE(ends,''),body,created_at`

func scanEntry(r interface{ Scan(...any) error }) (Entry, error) {
	var e Entry
	err := r.Scan(&e.ID, &e.WorkID, &e.Kind, &e.Private, &e.Author, &e.IntentRev, &e.AssignmentID, &e.ReID, &e.Ends, &e.Body, &e.CreatedAt)
	return e, err
}

func (s *Store) Entries(workID string) ([]Entry, error) {
	rows, err := s.q.Query(`SELECT `+entryCols+` FROM entry WHERE work_id=? ORDER BY CAST(substr(id,2) AS INTEGER)`, workID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Entry
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) Entry(id string) (Entry, error) {
	e, err := scanEntry(s.q.QueryRow(`SELECT `+entryCols+` FROM entry WHERE id=?`, id))
	return e, notFound("entry", id, err)
}
