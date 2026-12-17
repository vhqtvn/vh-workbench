// Package registry is the small user-level database that says which
// directories on this machine are workspaces of which project.
//
// It is the only source of authority for that binding. Nothing a repository
// contains (including .vhwb/project.yml) can create or change a row here;
// only an explicit vhwb init / vhwb open does.
package registry

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/vhqtvn/vh-workbench/internal/store"
)

const schema = `
CREATE TABLE IF NOT EXISTS project (
  id TEXT PRIMARY KEY, name TEXT NOT NULL, created_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS workspace (
  path TEXT PRIMARY KEY,                -- canonical root of the working tree
  project_id TEXT NOT NULL REFERENCES project(id),
  common_dir TEXT NOT NULL DEFAULT '',  -- git common dir when bound; '' for plain directories
  focus TEXT NOT NULL DEFAULT '',       -- work item commands default to here
  bound_at TEXT NOT NULL);
-- Hash of each integration file vhwb last wrote into a workspace, so an
-- update can tell its own previous output from the owner's edits.
CREATE TABLE IF NOT EXISTS managed_file (
  workspace TEXT NOT NULL, rel TEXT NOT NULL, sha256 TEXT NOT NULL, written_at TEXT NOT NULL,
  PRIMARY KEY (workspace, rel));
`

const version = 1

type Registry struct {
	db   *sql.DB
	Path string
}

type Project struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	CreatedAt string `json:"created_at"`
}

type Workspace struct {
	Path      string `json:"path"`
	ProjectID string `json:"project_id"`
	CommonDir string `json:"common_dir,omitempty"`
	Focus     string `json:"focus,omitempty"`
	BoundAt   string `json:"bound_at"`
}

var ErrNotFound = errors.New("not found")

// Open opens the registry, creating it when create is true.
func Open(path string, create bool) (*Registry, error) {
	if _, err := os.Stat(path); err != nil {
		if !create {
			return nil, fmt.Errorf("%w: no registry at %s", ErrNotFound, path)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
	}
	db, err := store.OpenDB(path)
	if err != nil {
		return nil, err
	}
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		db.Close()
		return nil, fmt.Errorf("%s is not a readable SQLite database (%v); it was left untouched", path, err)
	}
	if v > version {
		db.Close()
		return nil, fmt.Errorf("%s was written by a newer vhwb (registry version %d > %d); it was left untouched", path, v, version)
	}
	if v < version {
		if _, err := db.Exec(schema + fmt.Sprintf("PRAGMA user_version = %d;", version)); err != nil {
			db.Close()
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	return &Registry{db: db, Path: path}, nil
}

func (r *Registry) Close() error { return r.db.Close() }

func now() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }

var idRe = regexp.MustCompile(`^p-[a-z0-9]{6,24}$`)

// ValidID reports whether s has the shape of a project id.
func ValidID(s string) bool { return idRe.MatchString(s) }

func NewID() string {
	b := make([]byte, 5)
	rand.Read(b)
	return "p-" + hex.EncodeToString(b)
}

func (r *Registry) CreateProject(id, name string) (Project, error) {
	p := Project{ID: id, Name: name, CreatedAt: now()}
	_, err := r.db.Exec(`INSERT INTO project(id,name,created_at) VALUES(?,?,?)`, p.ID, p.Name, p.CreatedAt)
	return p, err
}

func (r *Registry) Project(id string) (Project, error) {
	var p Project
	err := r.db.QueryRow(`SELECT id,name,created_at FROM project WHERE id=?`, id).Scan(&p.ID, &p.Name, &p.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return p, fmt.Errorf("project %s: %w", id, ErrNotFound)
	}
	return p, err
}

func (r *Registry) Projects() ([]Project, error) {
	rows, err := r.db.Query(`SELECT id,name,created_at FROM project ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Project
	for rows.Next() {
		var p Project
		if err := rows.Scan(&p.ID, &p.Name, &p.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Bind records path as a workspace of the project. Rebinding a path that
// already belongs to a different project is refused.
func (r *Registry) Bind(path, projectID, commonDir string) (Workspace, error) {
	if ws, err := r.WorkspaceAt(path); err == nil {
		if ws.ProjectID != projectID {
			return ws, fmt.Errorf("%s is already a workspace of project %s; unbind it first (vhwb open --unbind)", path, ws.ProjectID)
		}
		return ws, nil
	}
	ws := Workspace{Path: path, ProjectID: projectID, CommonDir: commonDir, BoundAt: now()}
	_, err := r.db.Exec(`INSERT INTO workspace(path,project_id,common_dir,bound_at) VALUES(?,?,?,?)`, ws.Path, ws.ProjectID, ws.CommonDir, ws.BoundAt)
	return ws, err
}

func (r *Registry) Unbind(path string) error {
	_, err := r.db.Exec(`DELETE FROM workspace WHERE path=?`, path)
	if err == nil {
		_, err = r.db.Exec(`DELETE FROM managed_file WHERE workspace=?`, path)
	}
	return err
}

const wsCols = `path,project_id,common_dir,focus,bound_at`

func scanWS(s interface{ Scan(...any) error }) (Workspace, error) {
	var w Workspace
	err := s.Scan(&w.Path, &w.ProjectID, &w.CommonDir, &w.Focus, &w.BoundAt)
	return w, err
}

func (r *Registry) WorkspaceAt(path string) (Workspace, error) {
	w, err := scanWS(r.db.QueryRow(`SELECT `+wsCols+` FROM workspace WHERE path=?`, path))
	if errors.Is(err, sql.ErrNoRows) {
		return w, fmt.Errorf("workspace %s: %w", path, ErrNotFound)
	}
	return w, err
}

// Containing finds the bound workspace that is dir or its nearest ancestor.
func (r *Registry) Containing(dir string) (Workspace, error) {
	for d := dir; ; d = filepath.Dir(d) {
		if w, err := r.WorkspaceAt(d); err == nil {
			return w, nil
		} else if !errors.Is(err, ErrNotFound) {
			return w, err
		}
		if d == filepath.Dir(d) {
			return Workspace{}, fmt.Errorf("workspace for %s: %w", dir, ErrNotFound)
		}
	}
}

func (r *Registry) Workspaces(projectID string) ([]Workspace, error) {
	q, args := `SELECT `+wsCols+` FROM workspace`, []any{}
	if projectID != "" {
		q += ` WHERE project_id=?`
		args = append(args, projectID)
	}
	rows, err := r.db.Query(q+` ORDER BY bound_at, path`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Workspace
	for rows.Next() {
		w, err := scanWS(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// ByCommonDir finds a workspace sharing a git common dir: another worktree
// of the same on-disk repository.
func (r *Registry) ByCommonDir(commonDir string) (Workspace, error) {
	if commonDir == "" {
		return Workspace{}, ErrNotFound
	}
	w, err := scanWS(r.db.QueryRow(`SELECT `+wsCols+` FROM workspace WHERE common_dir=? ORDER BY bound_at LIMIT 1`, commonDir))
	if errors.Is(err, sql.ErrNoRows) {
		return w, ErrNotFound
	}
	return w, err
}

func (r *Registry) SetFocus(path, workID string) error {
	_, err := r.db.Exec(`UPDATE workspace SET focus=? WHERE path=?`, workID, path)
	return err
}

// ManagedHash returns the hash of the bytes vhwb last wrote at rel, or "".
func (r *Registry) ManagedHash(workspace, rel string) string {
	var h string
	r.db.QueryRow(`SELECT sha256 FROM managed_file WHERE workspace=? AND rel=?`, workspace, rel).Scan(&h)
	return h
}

func (r *Registry) SetManagedHash(workspace, rel, sha string) error {
	_, err := r.db.Exec(`INSERT INTO managed_file(workspace,rel,sha256,written_at) VALUES(?,?,?,?)
		ON CONFLICT(workspace,rel) DO UPDATE SET sha256=excluded.sha256, written_at=excluded.written_at`, workspace, rel, sha, now())
	return err
}
