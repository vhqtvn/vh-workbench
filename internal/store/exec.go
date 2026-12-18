package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/vhqtvn/vh-workbench/internal/gitx"
)

// Input identifies what an execution was run against: a file given with
// --input, or the stored output of an earlier run (--stdin-from).
type Input struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	// FromRun: the run whose stored output this is. Identity is this field,
	// never Path, which is a label (a file may be named anything).
	FromRun string `json:"from_run,omitempty"`
	// Partial: that output was truncated when captured and the command read
	// only its kept part; Omitted bytes of what the run wrote never reached it.
	Partial bool  `json:"partial,omitempty"`
	Omitted int64 `json:"omitted,omitempty"` // 0 on a partial input: not known
	// Kind says where the input came from, as known when it was recorded:
	// "file" (given with --input) or "stdin" (FromRun's stored output given
	// as the command's stdin). Empty on records written before vhwb kept it.
	Kind string `json:"kind,omitempty"`
	// Recognised: FromRun (and Partial) were not recorded but derived when
	// read, from a label and digest an older record carries. It makes the
	// input a candidate only: a file bearing that label with the same bytes
	// would be recorded the same way.
	Recognised bool `json:"recognised,omitempty"`
}

// legacyStoredInput is the label runs recorded before FromRun existed.
func legacyStoredInput(id string) string { return id + " (stored output)" }

// Reads reports whether this input is certainly src's stored output: it was
// recorded as given from src (--stdin-from), not matched afterwards.
func (in Input) Reads(src Execution) bool {
	return in.FromRun == src.ID && !in.Recognised
}

// MayRead reports whether this input is src's stored output or not known to
// be anything else: a record that did not say where its input came from,
// bearing src's legacy label and exactly src's output digest. That is either
// src's output given as stdin by an older vhwb, or a file named after it with
// the same bytes; the record cannot tell which.
func (in Input) MayRead(src Execution) bool {
	if in.Recognised {
		return in.FromRun == src.ID
	}
	return in.FromRun == "" && in.Kind == "" && in.Path == legacyStoredInput(src.ID) && src.OutputSHA != "" && in.SHA256 == src.OutputSHA
}

// CaptureLimit bounds the output kept for one run: its first and last
// halves. Whether anything was dropped is derived from the kept size: a
// capture that dropped bytes keeps both halves plus a marker, so more than
// the limit; one that dropped nothing keeps at most the limit.
const CaptureLimit = 32 << 20

// Execution is one attempt to run a command, recorded in three separate
// steps so that "asked", "began" and "finished with exit code N" are never
// confused. Only the workbench process that ran the command writes these.
type Execution struct {
	ID           string   `json:"id"`
	WorkID       string   `json:"work_id"`
	AssignmentID string   `json:"assignment_id,omitempty"`
	Argv         []string `json:"argv"`
	Cwd          string   `json:"cwd"`
	Criterion    string   `json:"criterion,omitempty"`
	Inputs       []Input  `json:"inputs,omitempty"`
	State        string   `json:"state"` // requested | started | finished
	ExitCode     *int     `json:"exit_code,omitempty"`
	OutputSHA    string   `json:"output_sha,omitempty"`
	OutputSize   int64    `json:"output_size,omitempty"`
	// OutputStreamSHA/Size: digest and length of everything written while
	// capturing, before anything was dropped. Empty on older records.
	OutputStreamSHA  string        `json:"output_stream_sha,omitempty"`
	OutputStreamSize int64         `json:"output_stream_size,omitempty"`
	Source           gitx.Snapshot `json:"source"`
	Actor            string        `json:"actor"`
	// Private: an owner's try, kept like a private note until shared.
	Private bool `json:"private,omitempty"`
	// IntentRev is the objective current when the run was requested. For a
	// run made for an assignment that is not what the run was meant to serve:
	// the assignment's own revision is (see view.Attribution).
	IntentRev   int    `json:"objective_rev_at_request"`
	RequestedAt string `json:"requested_at"`
	StartedAt   string `json:"started_at,omitempty"`
	FinishedAt  string `json:"finished_at,omitempty"`
}

// Outcome summarises what is actually known about the execution.
func (e Execution) Outcome() string {
	switch {
	case e.State == "finished" && e.ExitCode != nil && *e.ExitCode == 0:
		return "exit 0"
	case e.State == "finished" && e.ExitCode != nil:
		return fmt.Sprintf("exit %d", *e.ExitCode)
	case e.State == "started":
		return "outcome unknown (started, no completion recorded)"
	default:
		return "outcome unknown (requested, never confirmed started)"
	}
}

// Truncated reports whether the kept output lacks part of what was written.
func (e Execution) Truncated() bool { return e.OutputSize > CaptureLimit }

// Whole returns the digest and size of the whole output when they are
// known: recorded at capture, or, on older records, the kept output when
// nothing was dropped.
func (e Execution) Whole() (sha string, size int64, known bool) {
	switch {
	case e.State != "finished" || e.OutputSHA == "":
		return "", 0, false
	case e.OutputStreamSHA != "":
		return e.OutputStreamSHA, e.OutputStreamSize, true
	case !e.Truncated():
		return e.OutputSHA, e.OutputSize, true
	}
	return "", 0, false
}

// RequestExecution records the intention to run a command, before running it.
func (s *Store) RequestExecution(e Execution) (Execution, error) {
	if len(e.Argv) == 0 {
		return e, fmt.Errorf("no command given")
	}
	err := s.tx(func(tx *sql.Tx) error {
		cur, err := currentIntent(tx, e.WorkID)
		if err != nil {
			return err
		}
		if e.AssignmentID != "" {
			var w string
			if err := tx.QueryRow(`SELECT work_id FROM assignment WHERE id=?`, e.AssignmentID).Scan(&w); err != nil {
				return notFound("assignment", e.AssignmentID, err)
			}
			if w != e.WorkID {
				return fmt.Errorf("assignment %s belongs to %s, not %s", e.AssignmentID, w, e.WorkID)
			}
		}
		if e.ID, err = nextID(tx, "X"); err != nil {
			return err
		}
		e.State, e.IntentRev, e.RequestedAt = "requested", cur.Rev, s.now()
		if e.Inputs == nil {
			e.Inputs = []Input{}
		}
		_, err = tx.Exec(`INSERT INTO execution(id,work_id,assignment_id,argv,cwd,criterion,inputs,state,source,actor,intent_rev,requested_at,private) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			e.ID, e.WorkID, nullStr(e.AssignmentID), js(e.Argv), e.Cwd, e.Criterion, js(e.Inputs), e.State, js(e.Source), e.Actor, e.IntentRev, e.RequestedAt, e.Private)
		return err
	})
	return e, err
}

func (s *Store) StartExecution(id string) error {
	_, err := s.db.Exec(`UPDATE execution SET state='started', started_at=? WHERE id=? AND state='requested'`, s.now(), id)
	return err
}

// FinishExecution records the outcome: the exit status, the kept output and
// the digest and length of everything that was written.
func (s *Store) FinishExecution(id string, exit int, outputSHA string, outputSize int64, streamSHA string, streamSize int64) error {
	_, err := s.db.Exec(`UPDATE execution SET state='finished', finished_at=?, exit_code=?, output_sha=?, output_size=?, output_stream_sha=?, output_stream_size=? WHERE id=?`, s.now(), exit, outputSHA, outputSize, streamSHA, streamSize, id)
	return err
}

const execCols = `id,work_id,COALESCE(assignment_id,''),argv,cwd,criterion,inputs,state,exit_code,output_sha,output_size,source,actor,intent_rev,requested_at,COALESCE(started_at,''),COALESCE(finished_at,''),private,COALESCE(output_stream_sha,''),COALESCE(output_stream_size,0)`

func scanExec(r interface{ Scan(...any) error }) (Execution, error) {
	var e Execution
	var argv, inputs, src string
	var exit sql.NullInt64
	if err := r.Scan(&e.ID, &e.WorkID, &e.AssignmentID, &argv, &e.Cwd, &e.Criterion, &inputs, &e.State, &exit, &e.OutputSHA, &e.OutputSize, &src, &e.Actor, &e.IntentRev, &e.RequestedAt, &e.StartedAt, &e.FinishedAt, &e.Private, &e.OutputStreamSHA, &e.OutputStreamSize); err != nil {
		return e, err
	}
	if exit.Valid {
		v := int(exit.Int64)
		e.ExitCode = &v
	}
	for _, p := range []struct {
		s string
		v any
	}{{argv, &e.Argv}, {inputs, &e.Inputs}, {src, &e.Source}} {
		if err := json.Unmarshal([]byte(p.s), p.v); err != nil {
			return e, fmt.Errorf("%w: execution %s has unreadable stored data: %v", ErrUnusable, e.ID, err)
		}
	}
	return e, nil
}

func (s *Store) Execution(id string) (Execution, error) {
	e, err := s.execution(id)
	if err == nil {
		s.recognise(&e)
	}
	return e, err
}

func (s *Store) execution(id string) (Execution, error) {
	e, err := scanExec(s.q.QueryRow(`SELECT `+execCols+` FROM execution WHERE id=?`, id))
	return e, notFound("execution", id, err)
}

// recognise fills FromRun on inputs recorded before it existed: the label
// "X9 (stored output)" with exactly X9's output digest. Whether that input
// was partial follows from X9 (how much was missing is not known then).
func (s *Store) recognise(e *Execution) {
	for i, in := range e.Inputs {
		id, ok := strings.CutSuffix(in.Path, " (stored output)")
		if in.FromRun != "" || in.Kind != "" || !ok || !isRunID(id) {
			continue
		}
		src, err := s.execution(id)
		if err != nil || !in.MayRead(src) {
			continue
		}
		e.Inputs[i].FromRun, e.Inputs[i].Recognised, e.Inputs[i].Partial = id, true, src.Truncated()
	}
}

func isRunID(id string) bool {
	if len(id) < 2 || id[0] != 'X' {
		return false
	}
	for _, r := range id[1:] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func (s *Store) Executions(workID string) ([]Execution, error) {
	return s.executions(`WHERE work_id=?`, workID)
}

// Reader is a run that was given src's stored output. Candidate: only an
// older record's label and digest say so (see Input.MayRead).
type Reader struct {
	Execution
	Candidate bool
}

// ExecutionsReading returns the runs, on any work item, that were given the
// stored output of src, and the older records that may have been.
func (s *Store) ExecutionsReading(src Execution) ([]Reader, error) {
	all, err := s.executions(`WHERE inputs != '[]'`)
	if err != nil {
		return nil, err
	}
	var out []Reader
	for _, x := range all {
		for _, in := range x.Inputs {
			if in.Reads(src) || in.MayRead(src) {
				out = append(out, Reader{x, !in.Reads(src)})
				break
			}
		}
	}
	return out, nil
}

func (s *Store) executions(where string, args ...any) ([]Execution, error) {
	rows, err := s.q.Query(`SELECT `+execCols+` FROM execution `+where+` ORDER BY CAST(substr(id,2) AS INTEGER)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Execution
	for rows.Next() {
		e, err := scanExec(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i := range out {
		s.recognise(&out[i])
	}
	return out, nil
}

// Resource is a reference to material: a file left where it lives, a copy
// kept in the artifact store, or a URL.
type Resource struct {
	ID           string        `json:"id"`
	WorkID       string        `json:"work_id"`
	Kind         string        `json:"kind"` // file | artifact | url
	Label        string        `json:"label,omitempty"`
	Ref          string        `json:"ref"`
	SHA256       string        `json:"sha256,omitempty"`
	Size         int64         `json:"size,omitempty"`
	Source       gitx.Snapshot `json:"source"`
	AssignmentID string        `json:"assignment_id,omitempty"`
	AddedBy      string        `json:"added_by"`
	CreatedAt    string        `json:"created_at"`
}

func (s *Store) AddResource(r Resource) (Resource, error) {
	err := s.tx(func(tx *sql.Tx) error {
		if _, err := currentIntent(tx, r.WorkID); err != nil {
			return err
		}
		var err error
		if r.ID, err = nextID(tx, "F"); err != nil {
			return err
		}
		r.CreatedAt = s.now()
		_, err = tx.Exec(`INSERT INTO resource(id,work_id,kind,label,ref,sha256,size,source,assignment_id,added_by,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
			r.ID, r.WorkID, r.Kind, r.Label, r.Ref, r.SHA256, r.Size, js(r.Source), nullStr(r.AssignmentID), r.AddedBy, r.CreatedAt)
		return err
	})
	return r, err
}

const resCols = `id,work_id,kind,label,ref,sha256,size,source,COALESCE(assignment_id,''),added_by,created_at`

func scanRes(r interface{ Scan(...any) error }) (Resource, error) {
	var x Resource
	var src string
	if err := r.Scan(&x.ID, &x.WorkID, &x.Kind, &x.Label, &x.Ref, &x.SHA256, &x.Size, &src, &x.AssignmentID, &x.AddedBy, &x.CreatedAt); err != nil {
		return x, err
	}
	_ = json.Unmarshal([]byte(src), &x.Source)
	return x, nil
}

func (s *Store) Resource(id string) (Resource, error) {
	r, err := scanRes(s.q.QueryRow(`SELECT `+resCols+` FROM resource WHERE id=?`, id))
	return r, notFound("resource", id, err)
}

func (s *Store) Resources(workID string) ([]Resource, error) {
	rows, err := s.q.Query(`SELECT `+resCols+` FROM resource WHERE work_id=? ORDER BY CAST(substr(id,2) AS INTEGER)`, workID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Resource
	for rows.Next() {
		r, err := scanRes(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
