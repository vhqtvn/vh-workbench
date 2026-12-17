// Package home resolves the user-level VHWorkbench directory and its layout.
//
// Nothing here scans the filesystem: every path is derived from one root,
// which is $VHWB_HOME when set and ~/.vhwb otherwise.
package home

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

type Home struct{ Root string }

// Resolve returns the home root without creating anything.
func Resolve() (Home, error) {
	if v := os.Getenv("VHWB_HOME"); v != "" {
		abs, err := filepath.Abs(v)
		if err != nil {
			return Home{}, err
		}
		return Home{Root: abs}, nil
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return Home{}, fmt.Errorf("cannot determine home directory (set VHWB_HOME): %w", err)
	}
	return Home{Root: filepath.Join(h, ".vhwb")}, nil
}

func (h Home) RegistryPath() string          { return filepath.Join(h.Root, "registry.sqlite") }
func (h Home) ConfigPath() string            { return filepath.Join(h.Root, "config.yml") }
func (h Home) ProjectDir(id string) string   { return filepath.Join(h.Root, "projects", id) }
func (h Home) ProjectState(id string) string { return filepath.Join(h.ProjectDir(id), "state.sqlite") }
func (h Home) ArtifactsDir(id string) string { return filepath.Join(h.ProjectDir(id), "artifacts") }

// Ensure creates the root (0700: it holds private notes and captured output).
func (h Home) Ensure() error { return os.MkdirAll(h.Root, 0o700) }

// Config is the user-level configuration. Every field has a working default,
// so a missing config.yml is normal.
type Config struct {
	// Owner is the actor name used when no --as / VHWB_ACTOR is given.
	Owner string `yaml:"owner"`
	// HandoffBudget is the default size bound (bytes) of a context package.
	HandoffBudget int `yaml:"handoff_budget"`
}

func (h Home) LoadConfig() (Config, error) {
	c := Config{Owner: "owner", HandoffBudget: 16000}
	b, err := os.ReadFile(h.ConfigPath())
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := yaml.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("%s: %w", h.ConfigPath(), err)
	}
	if c.Owner == "" {
		c.Owner = "owner"
	}
	if c.HandoffBudget <= 0 {
		c.HandoffBudget = 16000
	}
	return c, nil
}
