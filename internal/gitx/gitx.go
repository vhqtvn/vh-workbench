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
	"io"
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
	// FilesWithheld: Files were left out for this reader (WithoutFiles).
	FilesWithheld bool `json:"files_withheld,omitempty"`
	// Modes: the states in Files carry the executable bit (":x"). Snapshots
	// recorded before that have content only: whether a file was executable
	// then is not known, and is not guessed.
	Modes bool `json:"modes,omitempty"`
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
// Outside git nothing is known about the content, so nothing is "the same".
func (s Snapshot) SameSource(o Snapshot) bool {
	return s.Git && o.Git && s.Head == o.Head && s.DirtyHash == o.DirtyHash
}

func run(dir string, args ...string) (string, error) {
	// --no-optional-locks: reading state must never rewrite the index.
	cmd := exec.Command("git", append([]string{"--no-optional-locks"}, args...)...)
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
	s := Snapshot{Git: true, Root: strings.TrimSpace(top), Modes: true}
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
	im := indexModes(s.Root)
	toks := strings.Split(strings.TrimRight(st, "\x00"), "\x00")
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if len(t) < 4 {
			continue
		}
		code, path := t[:2], t[3:]
		if (code[0] == 'R' || code[0] == 'C') && i+1 < len(toks) {
			i++ // the following token is the path it was renamed or copied from
			files[toks[i]] = "origin-of:" + path + ":" + pathState(s.Root, toks[i], im)
		}
		if code == "??" {
			s.Untracked++
		}
		files[path] = pathState(s.Root, path, im)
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

// pathState describes the content at one path so that any change to it
// changes the description. Each path stands alone: one unreadable file does
// not hide changes to the others. im is indexModes(root).
func pathState(root, rel string, im map[string]bool) string {
	p := filepath.Join(root, rel)
	fi, err := os.Lstat(p)
	switch {
	case err != nil:
		return "deleted"
	case fi.Mode()&os.ModeSymlink != 0:
		target, _ := os.Readlink(p)
		return "symlink:" + target
	case fi.IsDir():
		// An untracked directory is listed whole only when it is another
		// repository (or a submodule): identify it by its own state.
		head, _ := run(p, "rev-parse", "--verify", "-q", "HEAD")
		st, err := run(p, "status", "--porcelain=v1", "-z", "--untracked-files=all")
		if err != nil {
			return "dir:unreadable"
		}
		sum := sha256.Sum256([]byte(st))
		return "repo:" + strings.TrimSpace(head) + ":" + hex.EncodeToString(sum[:8])
	case !fi.Mode().IsRegular():
		return "special:" + fi.Mode().Type().String()
	}
	f, err := os.Open(p)
	if err != nil {
		return fmt.Sprintf("unreadable:%d:%d", fi.Size(), fi.ModTime().UnixNano())
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return fmt.Sprintf("unreadable:%d:%d", fi.Size(), fi.ModTime().UnixNano())
	}
	// The executable bit is part of what git hands over (mode 100755
	// against 100644): a script that runs and one that is refused with 126
	// are not the same source. Git reads the owner's bit only (0655 is
	// 100644 to it, and its owner cannot run it). The content hash stays
	// first, unchanged.
	x := fi.Mode().Perm()&0o100 != 0
	if ix, tracked := im[rel]; tracked {
		x = ix
	}
	if x {
		return hex.EncodeToString(h.Sum(nil)) + ":x"
	}
	return hex.EncodeToString(h.Sum(nil))
}

// indexModes is nil unless core.filemode is false. Then Git does not read
// the executable bit of a tracked file from the tree (a filesystem may show
// every file executable, or none); the mode it hands over is the index's.
// An untracked file is handed over as the tree shows it, so it is not here.
func indexModes(root string) map[string]bool {
	v, err := run(root, "config", "--bool", "core.filemode")
	if err != nil || strings.TrimSpace(v) != "false" {
		return nil
	}
	out, err := run(root, "ls-files", "-s", "-z")
	if err != nil {
		return nil
	}
	m := map[string]bool{}
	for _, l := range strings.Split(out, "\x00") {
		meta, path, ok := strings.Cut(l, "\t")
		if !ok {
			continue
		}
		m[path] = strings.HasPrefix(meta, "100755 ")
	}
	return m
}

// TopLevel returns the root of the working tree containing dir, or "" when
// dir is not inside one. It is cheap: no status is computed.
func TopLevel(dir string) string {
	if !Available() {
		return ""
	}
	out, err := run(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return ""
	}
	top := strings.TrimSpace(out)
	if r, err := filepath.EvalSymlinks(top); err == nil {
		top = r
	}
	return top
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

// Absent returns which of the given commits are not in the repository at
// dir. ok is false when that cannot be asked (no git, not a repository).
// shallow says the repository is a shallow clone, where old commits may be
// absent without the history being different.
func Absent(dir string, commits []string) (absent []string, shallow, ok bool) {
	if !Available() || len(commits) == 0 {
		return nil, false, false
	}
	if out, err := run(dir, "rev-parse", "--is-shallow-repository"); err == nil {
		shallow = strings.TrimSpace(out) == "true"
	} else {
		return nil, false, false
	}
	cmd := exec.Command("git", "--no-optional-locks", "cat-file", "--batch-check=%(objectname) %(objecttype)")
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(strings.Join(commits, "\n") + "\n")
	out, err := cmd.Output()
	if err != nil {
		return nil, shallow, false
	}
	lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	if len(lines) != len(commits) {
		return nil, shallow, false
	}
	for i, l := range lines {
		if !strings.HasSuffix(l, " commit") {
			absent = append(absent, commits[i])
		}
	}
	return absent, shallow, true
}

// WithoutFiles is s as told to a reader who may not learn the names of
// someone else's uncommitted files: that the tree was dirty, and its
// fingerprint, remain; which paths does not.
func (s Snapshot) WithoutFiles() Snapshot {
	if s.Files != nil {
		s.Files, s.FilesWithheld = nil, true
	}
	return s
}
