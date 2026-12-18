// Package store is the transactional state of one project: work, intent
// revisions, entries, assignments, results, executions and resource references.
//
// It knows nothing about Git commands, the filesystem layout or rendering;
// callers hand it facts (including source snapshots) and it keeps them
// attributed and ordered.
package store

import (
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrations embed.FS

var (
	ErrNotFound = errors.New("not found")
	// ErrUnusable marks a state file that exists but cannot be used as-is.
	ErrUnusable = errors.New("state store unusable")
)

type Store struct {
	db   *sql.DB // writes: every transaction takes the write lock at BEGIN
	rdb  *sql.DB // snapshots: deferred transactions that only read (opened on first use)
	q    querier // where reads go: db, or the transaction of a snapshot
	Path string
	// Now is replaceable so tests can order events deterministically.
	Now func() time.Time
}

func migrationList() ([]string, error) {
	names, err := fs.Glob(migrations, "migrations/*.sql")
	sort.Strings(names)
	return names, err
}

// SchemaVersion is the newest schema this binary understands.
func SchemaVersion() int { n, _ := migrationList(); return len(n) }

// OpenDB opens a SQLite file with the pragmas every vhwb database uses.
func OpenDB(path string) (*sql.DB, error) {
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(10000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "foreign_keys(1)")
	q.Set("_txlock", "immediate")
	db, err := sql.Open("sqlite", "file:"+path+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err == nil {
		os.Chmod(path, 0o600) // state holds private notes and captured output
	}
	return db, nil
}

// Create makes a new project store. It refuses to reuse an existing file.
func Create(path, projectID string) (*Store, error) {
	if _, err := os.Stat(path); err == nil {
		return nil, fmt.Errorf("%s already exists", path)
	}
	s, err := open(path)
	if err != nil {
		return nil, err
	}
	if _, err := s.db.Exec(`INSERT INTO meta(key,value) VALUES('project_id',?)`, projectID); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

// Open opens an existing project store, migrating older schemas forward.
// A missing, corrupt or too-new file is reported, never replaced.
func Open(path string) (*Store, error) {
	if st, err := os.Stat(path); err == nil && st.Size() == 0 {
		return nil, fmt.Errorf("%w: %s is empty (truncated or never written). It was left untouched; restore it from a backup", ErrUnusable, path)
	} else if err != nil {
		return nil, fmt.Errorf("%w: %s is missing (the project is registered but its state file is gone; restore it from a backup or re-register the project)", ErrUnusable, path)
	}
	return open(path)
}

func open(path string) (*Store, error) {
	db, err := OpenDB(path)
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, q: db, Path: path, Now: time.Now}
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		db.Close()
		return nil, fmt.Errorf("%w: %s is not a readable SQLite database (%v). The file was left untouched; move it aside or restore a backup", ErrUnusable, path, err)
	}
	names, err := migrationList()
	if err != nil {
		db.Close()
		return nil, err
	}
	if v > len(names) {
		db.Close()
		return nil, fmt.Errorf("%w: %s has schema version %d but this vhwb understands up to %d. Use a newer vhwb; the file was left untouched", ErrUnusable, path, v, len(names))
	}
	for i := v; i < len(names); i++ {
		b, _ := migrations.ReadFile(names[i])
		// The version is re-read under the write lock: another process may
		// have applied this migration since we looked.
		err := s.tx(func(tx *sql.Tx) error {
			var cur int
			if err := tx.QueryRow(`PRAGMA user_version`).Scan(&cur); err != nil {
				return err
			}
			if cur > i {
				return nil
			}
			if _, err := tx.Exec(string(b)); err != nil {
				return fmt.Errorf("migration %s failed: %v", names[i], err)
			}
			_, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, i+1))
			return err
		})
		if err != nil {
			db.Close()
			return nil, fmt.Errorf("%w: %s: %v", ErrUnusable, path, err)
		}
	}
	return s, nil
}

func (s *Store) Close() error {
	if s.rdb != nil {
		s.rdb.Close()
	}
	return s.db.Close()
}

type querier interface {
	Query(string, ...any) (*sql.Rows, error)
	QueryRow(string, ...any) *sql.Row
}

// Read runs fn with a view of the store in which every read sees the same
// committed state, however many queries fn makes and whatever other
// processes commit meanwhile. It holds no write lock (SQLite WAL snapshot),
// so slow work inside fn delays nobody; still, keep git and file work out.
// The *Store passed to fn is for reading only.
func (s *Store) Read(fn func(r *Store) error) error {
	if s.rdb == nil {
		q := url.Values{}
		q.Add("_pragma", "busy_timeout(10000)")
		q.Add("_pragma", "foreign_keys(1)")
		q.Set("_txlock", "deferred")
		rdb, err := sql.Open("sqlite", "file:"+s.Path+"?"+q.Encode())
		if err != nil {
			return err
		}
		rdb.SetMaxOpenConns(1)
		s.rdb = rdb
	}
	tx, err := s.rdb.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	r := *s
	r.q = tx
	return fn(&r)
}

// AsOf is the highest id number allocated in the committed state a reader
// sees. Records whose id is allocated in the same transaction that inserts
// them — entries, results, executions, attachments, work items — exist in
// that state exactly when their number is at or below it. Assignments are
// not among them: an id reserved (ReserveID) by a handoff still being
// prepared is counted but not yet visible. Revisions, status changes and an
// execution finishing are not numbered at all. `check` relies on it only for
// entries.
func (s *Store) AsOf() (int, error) {
	var n int
	err := s.q.QueryRow(`SELECT n FROM seq`).Scan(&n)
	return n, err
}

// IDNum is the number part of an id such as N12.
func IDNum(id string) int {
	n := 0
	for _, r := range id[min(1, len(id)):] {
		if r < '0' || r > '9' {
			return 0
		}
		n = n*10 + int(r-'0')
	}
	return n
}

// ReserveID allocates an id in a transaction of its own, for a record that
// will be inserted later only if everything it refers to was stored. An id
// that is never used leaves a gap; nothing else.
func (s *Store) ReserveID(prefix string) (string, error) {
	var id string
	err := s.tx(func(tx *sql.Tx) error {
		var err error
		id, err = nextID(tx, prefix)
		return err
	})
	return id, err
}

// ProjectID is the project this store was created for.
func (s *Store) ProjectID() (string, error) {
	var id string
	err := s.q.QueryRow(`SELECT value FROM meta WHERE key='project_id'`).Scan(&id)
	if err != nil {
		return "", fmt.Errorf("%w: %s: cannot read project id: %v", ErrUnusable, s.Path, err)
	}
	return id, nil
}

// Check runs SQLite's integrity check.
func (s *Store) Check() error {
	var r string
	if err := s.q.QueryRow(`PRAGMA quick_check`).Scan(&r); err != nil {
		return err
	}
	if r != "ok" {
		return fmt.Errorf("integrity check: %s", r)
	}
	return nil
}

// TimeFormat is how every stored time is written: UTC, fixed width, so
// that times written by one clock sort as text.
const TimeFormat = "2006-01-02T15:04:05.000Z"

func (s *Store) now() string { return s.Now().UTC().Format(TimeFormat) }

func (s *Store) tx(fn func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// nextID allocates W1, A2, R3 ... from one per-project counter, so ids are
// short, typed by their prefix and ordered by creation.
func nextID(tx *sql.Tx, prefix string) (string, error) {
	var n int
	if err := tx.QueryRow(`UPDATE seq SET n = n + 1 RETURNING n`).Scan(&n); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s%d", prefix, n), nil
}

// NormID upper-cases the prefix letter so "w1" typed on a phone still works.
func NormID(id string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return id
	}
	return strings.ToUpper(id[:1]) + id[1:]
}

func notFound(what, id string, err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%s %s: %w", what, id, ErrNotFound)
	}
	return err
}

// Recorded is a commit a record of this project was made at.
type Recorded struct {
	ID   string `json:"id"`
	Head string `json:"head"`
	At   string `json:"at"`
}

// RecordedHeads lists the commits that records made from the checkout at
// root since a time were made at (assignments, runs, reports, material):
// up to limit distinct ones, half the oldest and half the newest, so that
// a run of new records cannot push the first ones out of the sample.
func (s *Store) RecordedHeads(root, since string, limit int) ([]Recorded, error) {
	old, err := s.recordedHeads(root, since, limit/2, "ASC")
	if err != nil {
		return nil, err
	}
	recent, err := s.recordedHeads(root, since, limit, "DESC")
	if err != nil {
		return nil, err
	}
	out, seen := []Recorded{}, map[string]bool{}
	for _, l := range [][]Recorded{old, recent} {
		for _, r := range l {
			if !seen[r.Head] && len(out) < limit {
				seen[r.Head] = true
				out = append(out, r)
			}
		}
	}
	return out, nil
}

func (s *Store) recordedHeads(root, since string, limit int, order string) ([]Recorded, error) {
	rows, err := s.q.Query(`
SELECT id, head, at FROM (
  SELECT id, json_extract(source,'$.head') AS head, json_extract(source,'$.root') AS root, created_at AS at FROM assignment
  UNION ALL SELECT id, json_extract(source,'$.head'), json_extract(source,'$.root'), requested_at FROM execution
  UNION ALL SELECT id, json_extract(source,'$.head'), json_extract(source,'$.root'), created_at FROM result
  UNION ALL SELECT id, json_extract(source,'$.head'), json_extract(source,'$.root'), created_at FROM resource
) WHERE root = ? AND at >= ? AND head IS NOT NULL AND head != ''
ORDER BY at `+order, root, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Recorded
	seen := map[string]bool{}
	for rows.Next() && len(out) < limit {
		var r Recorded
		if err := rows.Scan(&r.ID, &r.Head, &r.At); err != nil {
			return nil, err
		}
		if !seen[r.Head] {
			seen[r.Head] = true
			out = append(out, r)
		}
	}
	return out, rows.Err()
}
