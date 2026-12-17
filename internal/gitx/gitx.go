// Package gitx reads source identity from a Git working tree by running git.
//
// A Snapshot is what "the source" meant at one moment: the commit, the branch
// label that happened to point at it, and a fingerprint of everything not yet
// committed. Branch names are labels only; identity is Head + DirtyHash.
package gitx

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
)

type Snapshot struct {
	Git       bool   `json:"git"`                  // false: plain directory, nothing below is set
	Root      string `json:"root,omitempty"`       // working tree top level
	CommonDir string `json:"common_dir,omitempty"` // shared by all worktrees of one repository
	Head      string `json:"head,omitempty"`       // commit id; empty on an unborn branch
	Branch    string `json:"branch,omitempty"`     // label only; empty when detached
	Dirty     bool   `json:"dirty,omitempty"`
	DirtyHash string `json:"dirty_hash,omitempty"` // fingerprint of tracked diff + untracked content
	Untracked int    `json:"untracked,omitempty"`
}

// Short renders the snapshot for humans.
func (s Snapshot) Short() string {
	if !s.Git {
		return "no git"
	}
	h := s.Head
	if h == "" {
		h = "(no commits)"
	} else if len(h) > 10 {
		h = h[:10]
	}
	out := h
	if s.Branch != "" {
		out += " [" + s.Branch + "]"
	}
	if s.Dirty {
		out += " +dirty:" + s.DirtyHash[:8]
	}
	return out
}

// SameSource reports whether two snapshots identify identical source content.
func (s Snapshot) SameSource(o Snapshot) bool {
	return s.Git == o.Git && s.Head == o.Head && s.DirtyHash == o.DirtyHash
}

func run(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

// Available reports whether a git executable can be run.
func Available() bool { _, err := exec.LookPath("git"); return err == nil }

// Take captures the snapshot of the working tree containing dir.
// A directory outside any repository yields Snapshot{Git:false} and no error.
func Take(dir string) (Snapshot, error) {
	if !Available() {
		return Snapshot{}, nil
	}
	top, err := run(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return Snapshot{}, nil
	}
	s := Snapshot{Git: true, Root: strings.TrimSpace(top)}
	cd, err := run(dir, "rev-parse", "--git-common-dir")
	if err != nil {
		return s, err
	}
	cdp := strings.TrimSpace(cd)
	if !filepath.IsAbs(cdp) {
		cdp = filepath.Join(dir, cdp)
	}
	if r, err := filepath.EvalSymlinks(cdp); err == nil {
		cdp = r
	}
	s.CommonDir = filepath.Clean(cdp)
	if h, err := run(dir, "rev-parse", "--verify", "-q", "HEAD"); err == nil {
		s.Head = strings.TrimSpace(h)
	}
	if b, err := run(dir, "symbolic-ref", "-q", "--short", "HEAD"); err == nil {
		s.Branch = strings.TrimSpace(b)
	}
	st, err := run(s.Root, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return s, err
	}
	if st == "" {
		return s, nil
	}
	s.Dirty = true
	h := sha256.New()
	h.Write([]byte(st))
	if s.Head != "" {
		d, err := run(s.Root, "diff", "HEAD", "--binary", "--no-ext-diff")
		if err != nil {
			return s, err
		}
		h.Write([]byte(d))
	}
	// Untracked files are invisible to diff; hash their content too.
	un, err := run(s.Root, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return s, err
	}
	if un != "" {
		names := strings.Split(strings.TrimRight(un, "\x00"), "\x00")
		s.Untracked = len(names)
		cmd := exec.Command("git", "hash-object", "--stdin-paths")
		cmd.Dir = s.Root
		cmd.Stdin = strings.NewReader(strings.Join(names, "\n") + "\n")
		if out, err := cmd.Output(); err == nil {
			h.Write(out)
		}
	}
	s.DirtyHash = hex.EncodeToString(h.Sum(nil))
	return s, nil
}

// Patch returns the uncommitted tracked changes as a binary-safe patch.
// Untracked files are not included (their names are, via `git status`).
func Patch(root string) ([]byte, error) {
	st, err := run(root, "status", "--porcelain=v1", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	d, err := run(root, "diff", "HEAD", "--binary", "--no-ext-diff")
	if err != nil {
		d = "" // unborn branch: status alone
	}
	return []byte("# git status --porcelain\n" + prefixLines(st, "# ") + d), nil
}

func prefixLines(s, p string) string {
	if s == "" {
		return ""
	}
	return p + strings.ReplaceAll(strings.TrimRight(s, "\n"), "\n", "\n"+p) + "\n"
}

// Relation describes how a later commit relates to an earlier pinned one.
type Relation string

const (
	RelSame       Relation = "same"       // identical commit
	RelDescendant Relation = "descendant" // pinned commit is an ancestor of the later one
	RelDiverged   Relation = "diverged"   // later commit does not contain the pinned one
	RelUnknown    Relation = "unknown"    // could not be determined (missing commit, no git)
)

// Relate reports how `later` relates to `pinned` in the repository at dir.
func Relate(dir, pinned, later string) Relation {
	if pinned == "" || later == "" {
		return RelUnknown
	}
	if pinned == later {
		return RelSame
	}
	cmd := exec.Command("git", "merge-base", "--is-ancestor", pinned, later)
	cmd.Dir = dir
	err := cmd.Run()
	if err == nil {
		return RelDescendant
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == 1 {
		return RelDiverged
	}
	return RelUnknown
}

// ShowFile returns the content of a path at a commit, for inspecting pinned source.
func ShowFile(root, commit, rel string) ([]byte, error) {
	cmd := exec.Command("git", "show", commit+":"+filepath.ToSlash(rel))
	cmd.Dir = root
	return cmd.Output()
}
