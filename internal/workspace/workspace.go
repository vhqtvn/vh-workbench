// Package workspace turns "the directory I am in" into an opened project
// session, and holds the rules for when a directory may be bound to a project.
package workspace

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"

	"github.com/vhqtvn/vh-workbench/internal/artifact"
	"github.com/vhqtvn/vh-workbench/internal/gitx"
	"github.com/vhqtvn/vh-workbench/internal/home"
	"github.com/vhqtvn/vh-workbench/internal/registry"
	"github.com/vhqtvn/vh-workbench/internal/store"
)

// ProjectFile is the optional tracked <repo>/.vhwb/project.yml. Its id is a
// hint that helps a clone find its project; it grants nothing by itself.
type ProjectFile struct {
	ID   string `yaml:"id"`
	Name string `yaml:"name,omitempty"`
	// References are repository files worth pointing participants at
	// (AGENTS.md, a design note). They are referenced, never copied.
	References []string `yaml:"references,omitempty"`
}

const ProjectFileRel = ".vhwb/project.yml"

// ReadProjectFile returns (nil, nil) when the file does not exist.
func ReadProjectFile(root string) (*ProjectFile, error) {
	b, err := os.ReadFile(filepath.Join(root, ProjectFileRel))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var pf ProjectFile
	if err := yaml.Unmarshal(b, &pf); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(root, ProjectFileRel), err)
	}
	return &pf, nil
}

// Session is an opened project seen from one workspace.
type Session struct {
	Home      home.Home
	Config    home.Config
	Registry  *registry.Registry
	Project   registry.Project
	Workspace registry.Workspace
	Store     *store.Store
	Artifacts artifact.Store

	snap *gitx.Snapshot
}

func (s *Session) Close() {
	if s.Store != nil {
		s.Store.Close()
	}
	if s.Registry != nil {
		s.Registry.Close()
	}
}

// Snapshot returns the source state of the session's workspace, captured
// once per session: a session is one short command or one web request.
func (s *Session) Snapshot() gitx.Snapshot {
	if s.snap == nil {
		snap, _ := gitx.Take(s.Workspace.Path)
		s.snap = &snap
	}
	return *s.snap
}

// ProjectFile reads the workspace's optional project file.
func (s *Session) ProjectFile() *ProjectFile {
	pf, _ := ReadProjectFile(s.Workspace.Path)
	return pf
}

// Root returns the canonical workspace root for dir: the git top level when
// dir is inside a working tree, otherwise dir itself.
func Root(dir string) (string, gitx.Snapshot, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", gitx.Snapshot{}, err
	}
	if st, err := os.Stat(abs); err != nil || !st.IsDir() {
		return "", gitx.Snapshot{}, fmt.Errorf("%s is not a directory", abs)
	}
	snap, err := gitx.Take(abs)
	if err != nil {
		return "", snap, err
	}
	root := abs
	if snap.Git {
		root = snap.Root
	}
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	return root, snap, nil
}

// ErrUnbound means the directory is not a workspace of any registered project.
var ErrUnbound = errors.New("not a registered workspace")

func loadSession(h home.Home, reg *registry.Registry, ws registry.Workspace) (*Session, error) {
	cfg, err := h.LoadConfig()
	if err != nil {
		return nil, err
	}
	p, err := reg.Project(ws.ProjectID)
	if err != nil {
		return nil, err
	}
	st, err := store.Open(h.ProjectState(p.ID))
	if err != nil {
		return nil, err
	}
	// The registry says which store to open; the store must agree about
	// whose it is. A copied or swapped state file fails here.
	if id, err := st.ProjectID(); err != nil {
		st.Close()
		return nil, err
	} else if id != p.ID {
		st.Close()
		return nil, fmt.Errorf("%w: %s belongs to project %s, not %s", store.ErrUnusable, st.Path, id, p.ID)
	}
	return &Session{Home: h, Config: cfg, Registry: reg, Project: p, Workspace: ws, Store: st, Artifacts: artifact.Store{Dir: h.ArtifactsDir(p.ID)}}, nil
}

// Resolve opens the project whose bound workspace contains dir. It never
// binds anything: an unbound directory yields ErrUnbound with a hint.
func Resolve(h home.Home, dir string) (*Session, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		abs = r
	}
	reg, err := registry.Open(h.RegistryPath(), false)
	if err != nil {
		if errors.Is(err, registry.ErrNotFound) {
			return nil, fmt.Errorf("%w: %s (no projects registered in %s yet; run `vhwb init`)", ErrUnbound, abs, h.Root)
		}
		return nil, err
	}
	ws, err := containing(reg, abs)
	if err != nil {
		defer reg.Close()
		if !errors.Is(err, registry.ErrNotFound) {
			return nil, err
		}
		hint := "run `vhwb init` to register it as a new project"
		if _, snap, rerr := Root(abs); rerr == nil && snap.Git {
			if other, err := reg.ByCommonDir(snap.CommonDir); err == nil {
				hint = fmt.Sprintf("it is another worktree of project %s; run `vhwb open` here to bind it", other.ProjectID)
			}
		}
		return nil, fmt.Errorf("%w: %s (%s)", ErrUnbound, abs, hint)
	}
	s, err := loadSession(h, reg, ws)
	if err != nil {
		reg.Close()
		return nil, err
	}
	return s, nil
}

// containing finds the workspace dir belongs to. Inside a git working tree
// that is the tree's own top level and nothing above it: a worktree or
// separate repository nested in a bound checkout has different source and is
// not that checkout. Outside git it is the nearest bound ancestor.
func containing(reg *registry.Registry, dir string) (registry.Workspace, error) {
	if top := gitx.TopLevel(dir); top != "" {
		return reg.WorkspaceAt(top)
	}
	return reg.Containing(dir)
}

// OpenProject opens a project by id without a workspace (used by the web
// view and diagnostics). The session's Workspace is the first bound one, if any.
func OpenProject(h home.Home, reg *registry.Registry, id string) (*Session, error) {
	wss, err := reg.Workspaces(id)
	if err != nil {
		return nil, err
	}
	ws := registry.Workspace{ProjectID: id}
	for _, w := range wss {
		if _, err := os.Stat(w.Path); err == nil {
			ws = w
			break
		}
	}
	return loadSession(h, reg, ws)
}

type InitOptions struct {
	Name             string
	WriteProjectFile bool
}

// Init registers the workspace containing dir as a new project and creates
// its state store under the home. The repository is not touched unless
// WriteProjectFile is set, and then only to create a file that does not exist.
func Init(h home.Home, dir string, o InitOptions) (*Session, error) {
	root, snap, err := Root(dir)
	if err != nil {
		return nil, err
	}
	if err := h.Ensure(); err != nil {
		return nil, err
	}
	reg, err := registry.Open(h.RegistryPath(), true)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*Session, error) { reg.Close(); return nil, err }
	if ws, err := containing(reg, root); err == nil {
		return fail(fmt.Errorf("%s is already a workspace of project %s", ws.Path, ws.ProjectID))
	}
	if snap.Git {
		if other, err := reg.ByCommonDir(snap.CommonDir); err == nil {
			return fail(fmt.Errorf("this is another worktree of project %s (%s); run `vhwb open` to bind it instead of creating a second project", other.ProjectID, other.Path))
		}
	}
	pf, err := ReadProjectFile(root)
	if err != nil {
		return fail(err)
	}
	id := registry.NewID()
	name := o.Name
	if pf != nil && pf.ID != "" {
		if !registry.ValidID(pf.ID) {
			return fail(fmt.Errorf("%s declares an invalid project id %q", ProjectFileRel, pf.ID))
		}
		if _, err := reg.Project(pf.ID); err == nil {
			return fail(fmt.Errorf("%s declares project %s, which already exists here. A declaration is not proof of identity: if this really is that project, bind it explicitly with `vhwb open --project %s`", ProjectFileRel, pf.ID, pf.ID))
		}
		id = pf.ID // unknown on this machine: adopting it claims nobody's state
		if name == "" {
			name = pf.Name
		}
	}
	if name == "" {
		name = filepath.Base(root)
	}
	if err := os.MkdirAll(h.ProjectDir(id), 0o700); err != nil {
		return fail(err)
	}
	st, err := store.Create(h.ProjectState(id), id)
	if err != nil {
		return fail(err)
	}
	st.Close()
	if _, err := reg.CreateProject(id, name); err != nil {
		return fail(err)
	}
	ws, err := reg.Bind(root, id, snap.CommonDir)
	if err != nil {
		return fail(err)
	}
	if o.WriteProjectFile && pf == nil {
		b, _ := yaml.Marshal(ProjectFile{ID: id, Name: name})
		p := filepath.Join(root, ProjectFileRel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return fail(err)
		}
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return fail(err)
		}
		f.Write(b)
		f.Close()
	}
	s, err := loadSession(h, reg, ws)
	if err != nil {
		return fail(err)
	}
	return s, nil
}

// Bind attaches the workspace containing dir to an existing project.
//
// With explicitID empty, binding happens only on local evidence: the
// directory shares its git common dir with an already bound workspace (it is
// a worktree of the same repository on disk). A project id written in
// .vhwb/project.yml is never enough; the owner must pass it explicitly.
func Bind(h home.Home, dir, explicitID string) (*Session, bool, error) {
	root, snap, err := Root(dir)
	if err != nil {
		return nil, false, err
	}
	reg, err := registry.Open(h.RegistryPath(), false)
	if err != nil {
		return nil, false, fmt.Errorf("%w: no projects registered in %s yet; run `vhwb init`", ErrUnbound, h.Root)
	}
	fail := func(err error) (*Session, bool, error) { reg.Close(); return nil, false, err }
	if ws, err := containing(reg, root); err == nil {
		if explicitID != "" && explicitID != ws.ProjectID {
			return fail(fmt.Errorf("%s is already a workspace of project %s", ws.Path, ws.ProjectID))
		}
		s, err := loadSession(h, reg, ws)
		if err != nil {
			return fail(err)
		}
		return s, false, nil
	}
	id := explicitID
	if id == "" {
		if other, err := reg.ByCommonDir(snap.CommonDir); snap.Git && err == nil {
			id = other.ProjectID
		} else {
			pf, _ := ReadProjectFile(root)
			if pf != nil && pf.ID != "" {
				if _, err := reg.Project(pf.ID); err == nil {
					return fail(fmt.Errorf("%w: %s declares project %s, but a declaration inside a directory is not proof of identity. If this is a clone or moved copy of that project, bind it explicitly: `vhwb open --project %s`", ErrUnbound, ProjectFileRel, pf.ID, pf.ID))
				}
			}
			return fail(fmt.Errorf("%w: %s (run `vhwb init` to register it as a new project, or `vhwb open --project ID` to bind it to an existing one)", ErrUnbound, root))
		}
	}
	if _, err := reg.Project(id); err != nil {
		return fail(err)
	}
	ws, err := reg.Bind(root, id, snap.CommonDir)
	if err != nil {
		return fail(err)
	}
	s, err := loadSession(h, reg, ws)
	if err != nil {
		return fail(err)
	}
	return s, true, nil
}
