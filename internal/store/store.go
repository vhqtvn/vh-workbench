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
	db   *sql.DB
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
	s := &Store{db: db, Path: path, Now: time.Now}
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

func (s *Store) Close() error { return s.db.Close() }

// ProjectID is the project this store was created for.
func (s *Store) ProjectID() (string, error) {
	var id string
	err := s.db.QueryRow(`SELECT value FROM meta WHERE key='project_id'`).Scan(&id)
	if err != nil {
		return "", fmt.Errorf("%w: %s: cannot read project id: %v", ErrUnusable, s.Path, err)
	}
	return id, nil
}

// Check runs SQLite's integrity check.
func (s *Store) Check() error {
	var r string
	if err := s.db.QueryRow(`PRAGMA quick_check`).Scan(&r); err != nil {
		return err
	}
	if r != "ok" {
		return fmt.Errorf("integrity check: %s", r)
	}
	return nil
}

func (s *Store) now() string { return s.Now().UTC().Format("2006-01-02T15:04:05.000Z") }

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
