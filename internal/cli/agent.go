package cli

import (
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"

	"github.com/vhqtvn/vh-workbench/internal/agentkit"
)

func cmdAgent(c *ctx, args []string) error {
	if len(args) == 0 {
		args = []string{"show"}
	}
	sub, args := args[0], args[1:]
	fs := c.flags("agent")
	target := fs.String("target", "claude", "claude | opencode")
	path := fs.String("path", "", "install to this workspace-relative path instead of a known target")
	force := fs.Bool("force", false, "replace the file even if it was edited")
	if _, _, err := c.parse(args); err != nil {
		return err
	}
	switch sub {
	case "show":
		_, err := io.WriteString(c.out, agentkit.Skill)
		return err
	case "install":
		s, err := c.session()
		if err != nil {
			return err
		}
		if err := c.ownerOnly(s, "Installing integration files into the project", "Ask the owner to run `vhwb agent install`."); err != nil {
			return err
		}
		rel := *path
		if rel == "" {
			var ok bool
			if rel, ok = agentkit.Targets[*target]; !ok {
				names := []string{}
				for n := range agentkit.Targets {
					names = append(names, n)
				}
				sort.Strings(names)
				return usageErr("unknown target %q (one of %s, or use --path)", *target, strings.Join(names, ", "))
			}
		}
		if filepath.IsAbs(rel) || strings.HasPrefix(filepath.Clean(rel), "..") {
			return usageErr("--path must stay inside the workspace")
		}
		before, sha, err := agentkit.Install(s.Workspace.Path, rel, s.Registry.ManagedHash(s.Workspace.Path, rel), *force)
		if err != nil {
			return err
		}
		if err := s.Registry.SetManagedHash(s.Workspace.Path, rel, sha); err != nil {
			return err
		}
		return c.emit(map[string]any{"path": rel, "before": before}, func(w io.Writer) {
			if before == agentkit.Current {
				fmt.Fprintf(w, "%s is already current\n", rel)
				return
			}
			fmt.Fprintf(w, "wrote %s (was: %s). It is a normal project file: commit it or ignore it as you prefer.\n", rel, before)
			fmt.Fprintln(w, "Nothing else was changed. If your agent does not load skills, point it at the file from AGENTS.md / CLAUDE.md yourself, or paste `vhwb agent show`.")
		})
	}
	return usageErr("unknown: vhwb agent %s (show, install)", sub)
}
