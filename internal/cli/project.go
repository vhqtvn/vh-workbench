package cli

import (
	"fmt"
	"io"
	"os"

	"github.com/vhqtvn/vh-workbench/internal/buildinfo"
	"github.com/vhqtvn/vh-workbench/internal/gitx"
	"github.com/vhqtvn/vh-workbench/internal/registry"
	"github.com/vhqtvn/vh-workbench/internal/store"
	"github.com/vhqtvn/vh-workbench/internal/view"
	"github.com/vhqtvn/vh-workbench/internal/workspace"
)

func cmdVersion(c *ctx, args []string) error {
	c.flags("version")
	if _, _, err := c.parse(args); err != nil {
		return err
	}
	v := map[string]any{"version": buildinfo.Version, "commit": buildinfo.Commit, "date": buildinfo.Date, "schema": store.SchemaVersion()}
	return c.emit(v, func(w io.Writer) { fmt.Fprintln(w, "vhwb", buildinfo.String()) })
}

func dirArg(c *ctx, pos []string) (string, error) {
	if len(pos) > 1 {
		return "", usageErr("expected at most one directory")
	}
	if len(pos) == 1 {
		return pos[0], nil
	}
	return c.cwd(), nil
}

func cmdInit(c *ctx, args []string) error {
	fs := c.flags("init")
	name := fs.String("name", "", "project name (default: directory name)")
	write := fs.Bool("write-project-file", false, "also create .vhwb/project.yml in the directory so clones can name their project")
	pos, _, err := c.parse(args)
	if err != nil {
		return err
	}
	dir, err := dirArg(c, pos)
	if err != nil {
		return err
	}
	s, err := workspace.Init(c.home, dir, workspace.InitOptions{Name: *name, WriteProjectFile: *write})
	if err != nil {
		return err
	}
	defer s.Close()
	v := map[string]any{"project": s.Project, "workspace": s.Workspace, "state": s.Store.Path, "wrote_project_file": *write}
	return c.emit(v, func(w io.Writer) {
		fmt.Fprintf(w, "project %s (%s)\n  workspace  %s\n  state      %s\n", s.Project.Name, s.Project.ID, s.Workspace.Path, s.Store.Path)
		if *write {
			fmt.Fprintf(w, "  wrote      %s (untracked until you commit it)\n", workspace.ProjectFileRel)
		} else {
			fmt.Fprintln(w, "  the directory itself was not modified")
		}
		fmt.Fprintln(w, "next: vhwb work create \"what you want to pursue\"")
	})
}

func cmdOpen(c *ctx, args []string) error {
	fs := c.flags("open")
	project := fs.String("project", "", "bind to this project id (required for clones and moved copies)")
	unbind := fs.Bool("unbind", false, "remove this directory's binding (state is kept)")
	pos, _, err := c.parse(args)
	if err != nil {
		return err
	}
	dir, err := dirArg(c, pos)
	if err != nil {
		return err
	}
	if *unbind {
		s, err := workspace.Resolve(c.home, dir)
		if err != nil {
			return err
		}
		defer s.Close()
		if err := s.Registry.Unbind(s.Workspace.Path); err != nil {
			return err
		}
		return c.emit(map[string]any{"unbound": s.Workspace.Path, "project": s.Project.ID}, func(w io.Writer) {
			fmt.Fprintf(w, "unbound %s from project %s (its state is untouched)\n", s.Workspace.Path, s.Project.ID)
		})
	}
	s, bound, err := workspace.Bind(c.home, dir, *project)
	if err != nil {
		return err
	}
	c.closer = append(c.closer, s.Close)
	if !c.json && bound {
		fmt.Fprintf(c.out, "bound %s to project %s (%s)\n\n", s.Workspace.Path, s.Project.Name, s.Project.ID)
	}
	return status(c, s)
}

func cmdProjects(c *ctx, args []string) error {
	c.flags("projects")
	if _, _, err := c.parse(args); err != nil {
		return err
	}
	type row struct {
		registry.Project
		Workspaces []registry.Workspace `json:"workspaces"`
	}
	rows := []row{}
	reg, err := registry.Open(c.home.RegistryPath(), false)
	if err == nil {
		defer reg.Close()
		ps, err := reg.Projects()
		if err != nil {
			return err
		}
		for _, p := range ps {
			ws, _ := reg.Workspaces(p.ID)
			rows = append(rows, row{p, ws})
		}
	}
	return c.emit(rows, func(w io.Writer) {
		if len(rows) == 0 {
			fmt.Fprintf(w, "no projects registered in %s (run `vhwb init` in a project directory)\n", c.home.Root)
		}
		for _, r := range rows {
			fmt.Fprintf(w, "%s  %s\n", r.ID, r.Name)
			for _, ws := range r.Workspaces {
				note := ""
				if _, err := os.Stat(ws.Path); err != nil {
					note = "  (MISSING: moved or deleted; rebind with `vhwb open --project " + r.ID + "` at its new location)"
				}
				fmt.Fprintf(w, "    %s%s\n", ws.Path, note)
			}
		}
	})
}

func cmdStatus(c *ctx, args []string) error {
	c.flags("status")
	if _, _, err := c.parse(args); err != nil {
		return err
	}
	s, err := c.session()
	if err != nil {
		return err
	}
	return status(c, s)
}

type workLine struct {
	store.Work
	Rev       int      `json:"objective_rev"`
	Objective string   `json:"objective"`
	Attention []string `json:"attention"`
	Open      []string `json:"open_assignments"`
	Focus     bool     `json:"focus"`
}

func workLines(s *workspace.Session, all bool, actor string) ([]workLine, error) {
	works, err := s.Store.Works(all)
	if err != nil {
		return nil, err
	}
	out := []workLine{}
	for _, w := range works {
		o, err := view.Build(s, w.ID, false)
		if err != nil {
			return nil, err
		}
		if a, ok := independentOn(s, actor, w.ID); ok {
			o.WithholdInterpretations(a.ID)
		}
		l := workLine{Work: w, Rev: o.Intent.Rev, Objective: o.Intent.Text, Attention: o.Attention, Open: []string{}, Focus: w.ID == s.Workspace.Focus}
		if l.Attention == nil {
			l.Attention = []string{}
		}
		for _, a := range o.Assignments {
			if a.Awaiting {
				l.Open = append(l.Open, a.ID)
			}
		}
		out = append(out, l)
	}
	return out, nil
}

func status(c *ctx, s *workspace.Session) error {
	snap := s.Snapshot()
	lines, err := workLines(s, false, c.actor(s, ""))
	if err != nil {
		return err
	}
	cont := view.CheckContinuity(s, snap)
	v := map[string]any{"project": s.Project, "workspace": s.Workspace.Path, "source": snap, "focus": s.Workspace.Focus, "work": lines, "home": s.Home.Root, "source_continuity": cont}
	return c.emit(v, func(w io.Writer) {
		fmt.Fprintf(w, "project    %s (%s)\nworkspace  %s\nsource     %s\n", s.Project.Name, s.Project.ID, s.Workspace.Path, snap.Short())
		if warn := cont.Warning(s.Workspace.Path, s.Project.ID); warn != "" {
			fmt.Fprintf(w, "\nWARNING: %s\n", warn)
		}
		if !gitx.Available() {
			fmt.Fprintln(w, "           git is not available: source revisions cannot be recorded")
		}
		if len(lines) == 0 {
			fmt.Fprintln(w, "\nno open work. Start with: vhwb work create \"what you want to pursue\"")
			return
		}
		fmt.Fprintln(w)
		for _, l := range lines {
			f := " "
			if l.Focus {
				f = ">"
			}
			fmt.Fprintf(w, "%s %s  %s  [%s]\n      objective r%d: %s\n", f, l.ID, l.Title, l.Status, l.Rev, view.Clip(l.Objective, 150))
			if len(l.Open) > 0 {
				fmt.Fprintf(w, "      awaiting reports: %v\n", l.Open)
			}
			if n := len(l.Attention); n > 0 {
				fmt.Fprintf(w, "      %d item(s) may need the owner — vhwb work show %s\n", n, l.ID)
			}
		}
		fmt.Fprintln(w, "\n> marks the focus: commands without a work id apply to it.")
	})
}
