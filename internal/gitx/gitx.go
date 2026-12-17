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
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

type Snapshot struct {
	Git       bool   `json:"git"`                  // false: plain directory, nothing below is set
	Root      string `json:"root,omitempty"`       // working tree top level
	CommonDir string `json:"common_dir,omitempty"` // shared by all worktrees of one repository
	Head      string `json:"head,omitempty"`       // commit id; empty on an unborn branch
	Branch    string `json:"branch,omitempty"`     // label only; empty when detached
	Dirty     bool   `json:"dirty,omitempty"`
	DirtyHash string `json:"dirty_hash,omitempty"` // fingerprint of every uncommitted path and its content
	Untracked int    `json:"untracked,omitempty"`
	// Files maps each uncommitted path to a hash of its working-tree content
	// ("deleted" when removed). It is what lets two snapshots be compared
	// file by file. Omitted when there are more than maxFiles paths.
	Files map[string]string `json:"files,omitempty"`
}

const maxFiles = 400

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
	files := map[string]string{}
	var hashable []string
	toks := strings.Split(strings.TrimRight(st, "\x00"), "\x00")
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if len(t) < 4 {
			continue
		}
		code, path := t[:2], t[3:]
		if code[0] == 'R' || code[0] == 'C' {
			i++ // the following token is the path it was renamed or copied from
		}
		if code == "??" {
			s.Untracked++
		}
		if fi, err := os.Lstat(filepath.Join(s.Root, path)); err != nil {
			files[path] = "deleted"
		} else if !fi.Mode().IsRegular() {
			files[path] = "not-a-file:" + fi.Mode().Type().String()
		} else {
			hashable = append(hashable, path)
		}
	}
	if len(hashable) > 0 {
		cmd := exec.Command("git", "hash-object", "--no-filters", "--stdin-paths")
		cmd.Dir = s.Root
		cmd.Stdin = strings.NewReader(strings.Join(hashable, "\n") + "\n")
		out, err := cmd.Output()
		hashes := strings.Fields(string(out))
		for i, p := range hashable {
			if err == nil && i < len(hashes) {
				files[p] = hashes[i]
			} else {
				files[p] = "unreadable"
			}
		}
	}
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	h := sha256.New()
	for _, p := range paths {
		fmt.Fprintf(h, "%s\x00%s\x00", p, files[p])
	}
	s.DirtyHash = hex.EncodeToString(h.Sum(nil))
	if len(files) <= maxFiles {
		s.Files = files
	}
	return s, nil
}

// Changed lists the paths whose content differs between two snapshots of the
// same repository, sorted. ok is false when that cannot be determined (no
// git, a commit is missing, or a snapshot did not record its files).
func Changed(dir string, a, b Snapshot) (paths []string, ok bool) {
	if !a.Git || !b.Git || (a.Dirty && a.Files == nil) || (b.Dirty && b.Files == nil) {
		return nil, false
	}
	set := map[string]bool{}
	if a.Head != b.Head {
		if a.Head == "" || b.Head == "" {
			return nil, false
		}
		out, err := run(dir, "diff", "--name-only", "-z", a.Head, b.Head)
		if err != nil {
			return nil, false
		}
		for _, p := range strings.Split(strings.TrimRight(out, "\x00"), "\x00") {
			if p != "" {
				set[p] = true
			}
		}
		// A path dirty on either side may or may not end up equal; say it differs.
		for p := range a.Files {
			set[p] = true
		}
		for p := range b.Files {
			set[p] = true
		}
	} else {
		for p, h := range a.Files {
			if b.Files[p] != h {
				set[p] = true
			}
		}
		for p := range b.Files {
			if _, in := a.Files[p]; !in {
				set[p] = true
			}
		}
	}
	for p := range set {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return paths, true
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
