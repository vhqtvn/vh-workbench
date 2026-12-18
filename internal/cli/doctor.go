package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/vhqtvn/vh-workbench/internal/agentkit"
	"github.com/vhqtvn/vh-workbench/internal/artifact"
	"github.com/vhqtvn/vh-workbench/internal/buildinfo"
	"github.com/vhqtvn/vh-workbench/internal/gitx"
	"github.com/vhqtvn/vh-workbench/internal/registry"
	"github.com/vhqtvn/vh-workbench/internal/store"
	"github.com/vhqtvn/vh-workbench/internal/view"
	"github.com/vhqtvn/vh-workbench/internal/workspace"
)

type finding struct {
	Level  string `json:"level"` // ok | info | warn | fail
	Scope  string `json:"scope"`
	Detail string `json:"detail"`
}

func cmdDoctor(c *ctx, args []string) error {
	c.flags("doctor")
	if _, _, err := c.parse(args); err != nil {
		return err
	}
	var fs []finding
	add := func(level, scope, format string, a ...any) {
		fs = append(fs, finding{level, scope, fmt.Sprintf(format, a...)})
	}
	add("info", "binary", "vhwb %s, state schema %d", buildinfo.String(), store.SchemaVersion())
	if gitx.Available() {
		add("ok", "git", "available")
	} else {
		add("warn", "git", "not found on PATH: source revisions cannot be recorded")
	}
	h := c.home
	src := "default"
	if os.Getenv("VHWB_HOME") != "" {
		src = "from VHWB_HOME"
	}
	if st, err := os.Stat(h.Root); err != nil {
		add("info", "home", "%s (%s) does not exist yet; `vhwb init` creates it", h.Root, src)
	} else if !st.IsDir() {
		add("fail", "home", "%s is not a directory", h.Root)
	} else {
		probe := filepath.Join(h.Root, ".doctor-probe")
		if err := os.WriteFile(probe, nil, 0o600); err != nil {
			add("fail", "home", "%s is not writable: %v", h.Root, err)
		} else {
			os.Remove(probe)
			add("ok", "home", "%s (%s)", h.Root, src)
		}
	}
	if _, err := h.LoadConfig(); err != nil {
		add("fail", "config", "%v", err)
	}
	reg, err := registry.Open(h.RegistryPath(), false)
	if err != nil {
		if _, serr := os.Stat(h.RegistryPath()); serr == nil {
			add("fail", "registry", "%v", err)
		} else {
			add("info", "registry", "no projects registered")
		}
	} else {
		defer reg.Close()
		projects, err := reg.Projects()
		if err != nil {
			add("fail", "registry", "%v", err)
		}
		add("ok", "registry", "%d project(s)", len(projects))
		for _, p := range projects {
			doctorProject(c, reg, p, add)
		}
	}
	bad := 0
	for _, f := range fs {
		if f.Level == "fail" {
			bad++
		}
	}
	if bad > 0 {
		c.exit = 1
	}
	return c.emit(map[string]any{"findings": fs, "healthy": bad == 0}, func(w io.Writer) {
		for _, f := range fs {
			fmt.Fprintf(w, "%-4s  %-22s %s\n", f.Level, f.Scope, f.Detail)
		}
		if bad > 0 {
			fmt.Fprintf(w, "\n%d problem(s). Nothing was changed.\n", bad)
		}
	})
}

func doctorProject(c *ctx, reg *registry.Registry, p registry.Project, add func(level, scope, format string, a ...any)) {
	scope := p.ID
	wss, _ := reg.Workspaces(p.ID)
	if len(wss) == 0 {
		add("warn", scope, "%q has no bound workspace; bind one with `vhwb open --project %s`", p.Name, p.ID)
	}
	for _, ws := range wss {
		if _, err := os.Stat(ws.Path); err != nil {
			add("warn", scope, "workspace %s is gone (moved or deleted). State is intact; rebind at the new location with `vhwb open --project %s`", ws.Path, p.ID)
			continue
		}
		snap, _ := gitx.Take(ws.Path)
		if ws.CommonDir != "" && snap.CommonDir != ws.CommonDir {
			add("warn", scope, "workspace %s is no longer the repository it was bound as (git dir was %s)", ws.Path, ws.CommonDir)
		}
		for name, rel := range agentkit.Targets {
			switch st := agentkit.Classify(filepath.Join(ws.Path, rel), reg.ManagedHash(ws.Path, rel)); st {
			case agentkit.Outdated:
				add("info", scope, "%s: %s agent instructions are from an older vhwb; `vhwb agent install --target %s` updates them", ws.Path, name, name)
			case agentkit.Edited:
				add("info", scope, "%s: %s differs from the built-in instructions (edited); it will not be overwritten", ws.Path, rel)
			}
		}
	}
	s, err := workspace.OpenProject(c.home, reg, p.ID)
	if err != nil {
		add("fail", scope, "%v", err)
		return
	}
	defer s.Store.Close()
	if err := s.Store.Check(); err != nil {
		add("fail", scope, "%s: %v", s.Store.Path, err)
		return
	}
	works, _ := s.Store.Works(true)
	missing, unknown := 0, 0
	var corrupt []string
	for _, w := range works {
		rs, _ := s.Store.Resources(w.ID)
		for _, r := range rs {
			if r.Kind != "artifact" {
				continue
			}
			if err := s.Artifacts.Check(r.SHA256); errors.Is(err, artifact.ErrCorrupt) {
				corrupt = append(corrupt, r.ID)
			} else if err != nil {
				missing++
			}
		}
		xs, _ := s.Store.Executions(w.ID)
		for _, x := range xs {
			if x.State != "finished" {
				unknown++
			} else if err := s.Artifacts.Check(x.OutputSHA); errors.Is(err, artifact.ErrCorrupt) {
				corrupt = append(corrupt, x.ID)
			} else if err != nil {
				missing++
			}
		}
		as, _ := s.Store.Assignments(w.ID)
		for _, a := range as {
			for _, sha := range []string{a.PackageSHA, a.PatchSHA} {
				if sha == "" {
					continue
				}
				if err := s.Artifacts.Check(sha); errors.Is(err, artifact.ErrCorrupt) {
					corrupt = append(corrupt, a.ID)
				} else if err != nil {
					missing++
				}
			}
		}
	}
	add("ok", scope, "%q: %d work item(s), state readable", p.Name, len(works))
	if len(corrupt) > 0 {
		add("fail", scope, "stored content of %s is corrupt (its bytes no longer match the recorded sha256); vhwb will not show it as the original", strings.Join(corrupt, ", "))
	}
	for _, ws := range wss {
		snap, _ := gitx.Take(ws.Path)
		if w := view.CheckContinuityOf(s.Store, snap, ws.BoundAt).Warning(ws.Path, p.ID); w != "" {
			add("warn", scope, "%s", w)
		}
	}
	if missing > 0 {
		add("warn", scope, "%d stored artifact(s) are missing from %s; the records that reference them remain", missing, s.Artifacts.Dir)
	}
	if unknown > 0 {
		add("info", scope, "%d execution(s) have no recorded completion (outcome unknown, not retried)", unknown)
	}
}
