package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/vhqtvn/vh-workbench/internal/gitx"
)

// Assignment is a bounded request to one participant. It pins the objective
// revision and the source it was prepared against; neither ever changes.
type Assignment struct {
	ID          string        `json:"id"`
	WorkID      string        `json:"work_id"`
	IntentRev   int           `json:"intent_rev"`
	Participant string        `json:"participant"`
	Purpose     string        `json:"purpose"`
	Brief       string        `json:"brief,omitempty"`
	Source      gitx.Snapshot `json:"source"`
	PatchSHA    string        `json:"patch_sha,omitempty"`
	PackageSHA  string        `json:"package_sha,omitempty"`
	// AsOf: the package was built from the state in which every record
	// numbered up to AsOf existed (see Store.AsOf).
	AsOf      int    `json:"as_of"`
	Status    string `json:"status"`
	CloseNote string `json:"close_note,omitempty"`
	CreatedBy string `json:"created_by"`
	CreatedAt string `json:"created_at"`
}

func js(v any) string { b, _ := json.Marshal(v); return string(b) }

// PublishAssignment makes a fully prepared assignment exist. Until this
// call nothing about it is visible; after it, the record, the package it
// names and the objective revision the package states are all in place.
//
// a.ID must come from ReserveID, a.PackageSHA must name a stored package, and
// a.IntentRev is the revision that package states. If the objective has moved
// on since the package was built, nothing is written and *RevisionConflict
// says what is current: build again from a fresh read and retry.
func (s *Store) PublishAssignment(a Assignment) (Assignment, error) {
	a.Participant = strings.Join(strings.Fields(a.Participant), " ")
	switch {
	case a.Participant == "":
		return a, fmt.Errorf("an assignment needs a participant (--to)")
	case a.ID == "" || a.PackageSHA == "" || a.IntentRev == 0:
		return a, fmt.Errorf("internal error: assignment published without a reserved id, a stored package or its objective revision")
	}
	err := s.tx(func(tx *sql.Tx) error {
		cur, err := currentIntent(tx, a.WorkID)
		if err != nil {
			return err
		}
		if cur.Rev != a.IntentRev {
			return &RevisionConflict{Base: a.IntentRev, Current: cur}
		}
		a.Status = "open"
		if a.CreatedAt == "" {
			a.CreatedAt = s.now()
		}
		_, err = tx.Exec(`INSERT INTO assignment(id,work_id,intent_rev,participant,purpose,brief,source,patch_sha,package_sha,status,created_by,created_at,as_of) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			a.ID, a.WorkID, a.IntentRev, a.Participant, a.Purpose, a.Brief, js(a.Source), a.PatchSHA, a.PackageSHA, a.Status, a.CreatedBy, a.CreatedAt, a.AsOf)
		return err
	})
	return a, err
}

// WithdrawAssignment marks an assignment as no longer expected to report.
// Results that still arrive are accepted and keep their attribution.
func (s *Store) WithdrawAssignment(id, note string) error {
	res, err := s.db.Exec(`UPDATE assignment SET status='withdrawn', close_note=? WHERE id=?`, note, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return notFound("assignment", id, sql.ErrNoRows)
	}
	return nil
}

const assignCols = `id,work_id,intent_rev,participant,purpose,brief,source,patch_sha,package_sha,as_of,status,close_note,created_by,created_at`

func scanAssign(r interface{ Scan(...any) error }) (Assignment, error) {
	var a Assignment
	var src string
	if err := r.Scan(&a.ID, &a.WorkID, &a.IntentRev, &a.Participant, &a.Purpose, &a.Brief, &src, &a.PatchSHA, &a.PackageSHA, &a.AsOf, &a.Status, &a.CloseNote, &a.CreatedBy, &a.CreatedAt); err != nil {
		return a, err
	}
	if err := json.Unmarshal([]byte(src), &a.Source); err != nil {
		return a, fmt.Errorf("%w: assignment %s has an unreadable source snapshot: %v", ErrUnusable, a.ID, err)
	}
	return a, nil
}

func (s *Store) Assignment(id string) (Assignment, error) {
	a, err := scanAssign(s.q.QueryRow(`SELECT `+assignCols+` FROM assignment WHERE id=?`, id))
	return a, notFound("assignment", id, err)
}

func (s *Store) Assignments(workID string) ([]Assignment, error) {
	q, args := `SELECT `+assignCols+` FROM assignment`, []any{}
	if workID != "" {
		q += ` WHERE work_id=?`
		args = append(args, workID)
	}
	rows, err := s.q.Query(q+` ORDER BY CAST(substr(id,2) AS INTEGER)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Assignment
	for rows.Next() {
		a, err := scanAssign(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Result is a participant's report against one assignment: an attributed
// claim, recorded with the objective it answered and the one in force when
// it arrived.
type Result struct {
	ID                string        `json:"id"`
	AssignmentID      string        `json:"assignment_id"`
	WorkID            string        `json:"work_id"`
	Author            string        `json:"author"`
	Status            string        `json:"status"`
	Body              string        `json:"body"`
	DeliveryKey       string        `json:"delivery_key"`
	ContentSHA        string        `json:"content_sha"`
	Source            gitx.Snapshot `json:"source"`
	SourceRelation    string        `json:"source_relation"`
	ReceivedIntentRev int           `json:"received_intent_rev"`
	CreatedAt         string        `json:"created_at"`
	// IntentRev is the assignment's revision: what this result was an answer to.
	IntentRev int `json:"intent_rev"`
}

var ResultStatuses = []string{"done", "partial", "blocked", "failed"}

// DeliveryConflict: the same delivery key arrived twice with different
// content. The first delivery stands; the second was not recorded.
type DeliveryConflict struct{ Existing Result }

func (e *DeliveryConflict) Error() string {
	return fmt.Sprintf("delivery key %q was already used by %s with different content (status %s, %s). Nothing was overwritten; deliver under a new --key if this is a genuine further report",
		e.Existing.DeliveryKey, e.Existing.ID, e.Existing.Status, e.Existing.CreatedAt)
}

// AddResult records a report. Delivering identical content again (or the
// same key and content) is a no-op that returns the first record with
// duplicate=true. The result is accepted whatever the current objective is.
func (s *Store) AddResult(r Result) (out Result, duplicate bool, err error) {
	ok := false
	for _, st := range ResultStatuses {
		ok = ok || st == r.Status
	}
	if !ok {
		return r, false, fmt.Errorf("unknown result status %q (one of %s)", r.Status, strings.Join(ResultStatuses, ", "))
	}
	r.Body = strings.TrimSpace(r.Body)
	if r.Body == "" {
		return r, false, fmt.Errorf("empty result: say what was done, what was observed and what remains uncertain")
	}
	sum := sha256.Sum256([]byte(r.Status + "\n" + r.Body))
	r.ContentSHA = hex.EncodeToString(sum[:])
	keyless := r.DeliveryKey == ""
	if keyless {
		r.DeliveryKey = "content:" + r.ContentSHA[:16]
	}
	err = s.tx(func(tx *sql.Tx) error {
		a, err := scanAssign(tx.QueryRow(`SELECT `+assignCols+` FROM assignment WHERE id=?`, r.AssignmentID))
		if err != nil {
			return notFound("assignment", r.AssignmentID, err)
		}
		if r.Author == "" {
			r.Author = a.Participant
		}
		// A delivery is the same one only from the same author: identical
		// words from someone else are their own report, and are never
		// answered with another author's record.
		q := `SELECT ` + resultCols + ` FROM result r JOIN assignment a ON a.id=r.assignment_id WHERE r.assignment_id=? AND `
		prev, err := scanResult(tx.QueryRow(q+`r.delivery_key=?`, r.AssignmentID, r.DeliveryKey))
		if err == nil && prev.Author != r.Author {
			if !keyless {
				return fmt.Errorf("delivery key %q is already used on %s by another author; nothing was recorded: deliver under another --key", r.DeliveryKey, r.AssignmentID)
			}
			r.DeliveryKey = "content:" + r.ContentSHA[:16] + "@" + authorTag(r.Author)
			prev, err = scanResult(tx.QueryRow(q+`r.delivery_key=?`, r.AssignmentID, r.DeliveryKey))
		}
		if err == sql.ErrNoRows && keyless {
			// Without a key, identical content from the same author is the
			// same delivery whatever key the first one used.
			prev, err = scanResult(tx.QueryRow(q+`r.content_sha=? AND r.author=? ORDER BY r.created_at LIMIT 1`, r.AssignmentID, r.ContentSHA, r.Author))
		}
		if err == nil {
			if prev.ContentSHA == r.ContentSHA {
				out, duplicate = prev, true
				return nil
			}
			return &DeliveryConflict{Existing: prev}
		} else if err != sql.ErrNoRows {
			return err
		}
		cur, err := currentIntent(tx, a.WorkID)
		if err != nil {
			return err
		}
		if r.ID, err = nextID(tx, "R"); err != nil {
			return err
		}
		r.WorkID, r.IntentRev, r.ReceivedIntentRev, r.CreatedAt = a.WorkID, a.IntentRev, cur.Rev, s.now()
		_, err = tx.Exec(`INSERT INTO result(id,assignment_id,work_id,author,status,body,delivery_key,content_sha,source,source_relation,received_intent_rev,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
			r.ID, r.AssignmentID, r.WorkID, r.Author, r.Status, r.Body, r.DeliveryKey, r.ContentSHA, js(r.Source), r.SourceRelation, r.ReceivedIntentRev, r.CreatedAt)
		out = r
		return err
	})
	return out, duplicate, err
}

const resultCols = `r.id,r.assignment_id,r.work_id,r.author,r.status,r.body,r.delivery_key,r.content_sha,r.source,r.source_relation,r.received_intent_rev,r.created_at,a.intent_rev`

func scanResult(r interface{ Scan(...any) error }) (Result, error) {
	var x Result
	var src string
	if err := r.Scan(&x.ID, &x.AssignmentID, &x.WorkID, &x.Author, &x.Status, &x.Body, &x.DeliveryKey, &x.ContentSHA, &src, &x.SourceRelation, &x.ReceivedIntentRev, &x.CreatedAt, &x.IntentRev); err != nil {
		return x, err
	}
	if err := json.Unmarshal([]byte(src), &x.Source); err != nil {
		return x, fmt.Errorf("%w: result %s has an unreadable source snapshot: %v", ErrUnusable, x.ID, err)
	}
	return x, nil
}

func (s *Store) Result(id string) (Result, error) {
	r, err := scanResult(s.q.QueryRow(`SELECT `+resultCols+` FROM result r JOIN assignment a ON a.id=r.assignment_id WHERE r.id=?`, id))
	return r, notFound("result", id, err)
}

func (s *Store) Results(workID string) ([]Result, error) {
	rows, err := s.q.Query(`SELECT `+resultCols+` FROM result r JOIN assignment a ON a.id=r.assignment_id WHERE r.work_id=? ORDER BY CAST(substr(r.id,2) AS INTEGER)`, workID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Result
	for rows.Next() {
		r, err := scanResult(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Reconciliation is the owner's judgment of how a result bears on one
// objective revision. Without one, a result on an earlier objective counts
// for nothing under the current one.
type Reconciliation struct {
	ID        string `json:"id"`
	ResultID  string `json:"result_id"`
	IntentRev int    `json:"intent_rev"`
	Verdict   string `json:"verdict"`
	Note      string `json:"note,omitempty"`
	Author    string `json:"author"`
	CreatedAt string `json:"created_at"`
}

var Verdicts = []string{"applies", "partial", "evidence-only", "obsolete"}

func (s *Store) Reconcile(resultID, verdict, note, actor string) (Reconciliation, error) {
	return s.ReconcileAt(resultID, verdict, note, actor, 0)
}

// ReconcileAt is Reconcile by someone who read the objective at revision
// expect: a reading is against the current objective, so if another is
// current when it commits nothing is written (*RevisionConflict). expect 0:
// against whatever is current.
func (s *Store) ReconcileAt(resultID, verdict, note, actor string, expect int) (Reconciliation, error) {
	ok := false
	for _, v := range Verdicts {
		ok = ok || v == verdict
	}
	if !ok {
		return Reconciliation{}, fmt.Errorf("unknown verdict %q (one of %s)", verdict, strings.Join(Verdicts, ", "))
	}
	var rc Reconciliation
	err := s.tx(func(tx *sql.Tx) error {
		var workID string
		if err := tx.QueryRow(`SELECT work_id FROM result WHERE id=?`, resultID).Scan(&workID); err != nil {
			return notFound("result", resultID, err)
		}
		cur, err := currentIntent(tx, workID)
		if err != nil {
			return err
		}
		if expect != 0 && expect != cur.Rev {
			return &RevisionConflict{Base: expect, Current: cur, What: "reading"}
		}
		id, err := nextID(tx, "C")
		if err != nil {
			return err
		}
		rc = Reconciliation{ID: id, ResultID: resultID, IntentRev: cur.Rev, Verdict: verdict, Note: note, Author: actor, CreatedAt: s.now()}
		_, err = tx.Exec(`INSERT INTO reconciliation(id,result_id,intent_rev,verdict,note,author,created_at) VALUES(?,?,?,?,?,?,?)`,
			rc.ID, rc.ResultID, rc.IntentRev, rc.Verdict, rc.Note, rc.Author, rc.CreatedAt)
		return err
	})
	return rc, err
}

// Reconciliation is one owner's reading, by its id.
func (s *Store) Reconciliation(id string) (Reconciliation, error) {
	var c Reconciliation
	err := s.q.QueryRow(`SELECT id,result_id,intent_rev,verdict,note,author,created_at FROM reconciliation WHERE id=?`, id).Scan(&c.ID, &c.ResultID, &c.IntentRev, &c.Verdict, &c.Note, &c.Author, &c.CreatedAt)
	if err != nil {
		return Reconciliation{}, notFound("reading", id, err)
	}
	return c, nil
}

func (s *Store) Reconciliations(workID string) ([]Reconciliation, error) {
	rows, err := s.q.Query(`SELECT c.id,c.result_id,c.intent_rev,c.verdict,c.note,c.author,c.created_at FROM reconciliation c JOIN result r ON r.id=c.result_id WHERE r.work_id=? ORDER BY CAST(substr(c.id,2) AS INTEGER)`, workID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Reconciliation
	for rows.Next() {
		var c Reconciliation
		if err := rows.Scan(&c.ID, &c.ResultID, &c.IntentRev, &c.Verdict, &c.Note, &c.Author, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// authorTag keeps keyless delivery keys of different authors apart.
func authorTag(author string) string {
	sum := sha256.Sum256([]byte(author))
	return hex.EncodeToString(sum[:4])
}
