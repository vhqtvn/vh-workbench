// Package agentkit carries the instructions that let an existing coding
// agent use vhwb, and installs them into a workspace on request.
//
// Installing is a project integration change, separate from updating the
// binary: it happens only when the owner runs `vhwb agent install`, and it
// never overwrites a file the owner has edited.
package agentkit

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

//go:embed skill.md
var Skill string

// Targets maps an agent runtime to where its project-level skill file lives.
var Targets = map[string]string{
	"claude":   ".claude/skills/vhwb/SKILL.md",
	"opencode": ".opencode/skills/vhwb/SKILL.md",
}

func hash(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// State of an integration file relative to what this binary would write.
type State string

const (
	Absent   State = "absent"
	Current  State = "current"  // identical to this binary's version
	Outdated State = "outdated" // written by an earlier vhwb, untouched since
	Edited   State = "edited"   // differs from anything vhwb recorded writing
	Blocked  State = "blocked"  // not a regular file (symlink, directory, ...)
)

// Classify reports the state of path given the hash vhwb last wrote there.
func Classify(path, recorded string) State {
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return Absent
	}
	if err != nil || !st.Mode().IsRegular() {
		return Blocked
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return Blocked
	}
	switch h := hash(b); {
	case h == hash([]byte(Skill)):
		return Current
	case recorded != "" && h == recorded:
		return Outdated
	}
	return Edited
}

// Install writes the skill to root/rel. It returns the state found before
// writing and the hash to record. An Edited or Blocked file is left alone
// unless force is set (force never follows a non-regular file).
func Install(root, rel, recorded string, force bool) (before State, sha string, err error) {
	path := filepath.Join(root, filepath.FromSlash(rel))
	before = Classify(path, recorded)
	switch before {
	case Current:
		return before, hash([]byte(Skill)), nil
	case Blocked:
		return before, "", fmt.Errorf("%s exists and is not a regular file; move it away first", rel)
	case Edited:
		if !force {
			return before, "", fmt.Errorf("%s has content vhwb did not write (your edits, or another tool's). It was left untouched; compare with `vhwb agent show`, then rerun with --force to replace it", rel)
		}
	}
	// Create the directories one at a time, refusing to pass through anything
	// that is not a real directory: a symlinked .claude must not carry the
	// write outside the workspace.
	dir := root
	parts := strings.Split(filepath.ToSlash(filepath.Dir(rel)), "/")
	for _, part := range parts {
		dir = filepath.Join(dir, part)
		st, err := os.Lstat(dir)
		if errors.Is(err, os.ErrNotExist) {
			if err := os.Mkdir(dir, 0o755); err != nil {
				return before, "", err
			}
			continue
		}
		if err != nil || !st.IsDir() {
			return before, "", fmt.Errorf("%s is not a plain directory (a symlink or a file); nothing was written", dir)
		}
	}
	// A fresh, exclusively created temporary file: a planted name cannot redirect it.
	tmp, err := os.CreateTemp(dir, ".vhwb-skill-*")
	if err != nil {
		return before, "", err
	}
	_, werr := tmp.WriteString(Skill)
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(tmp.Name(), 0o644)
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), path)
	}
	if werr != nil {
		os.Remove(tmp.Name())
		return before, "", werr
	}
	return before, hash([]byte(Skill)), nil
}
