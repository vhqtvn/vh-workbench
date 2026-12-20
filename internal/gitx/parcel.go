package gitx

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// A Parcel is the uncommitted change of some chosen files, nothing else.
//
// The sender names files; the parcel holds, for each, the diff from HEAD to
// the working tree (a new file as a whole). Files are the unit: a parcel
// never holds part of a file, and never a file that was not named. The
// bytes are a patch `git apply` reads; Digest identifies them exactly, so
// "send what I saw" can be checked by recomputing.
type Parcel struct {
	Files  []ParcelFile `json:"files"`
	Bytes  []byte       `json:"-"`
	Digest string       `json:"digest"` // sha256 of Bytes
}

type ParcelFile struct {
	Path   string `json:"path"`
	Status string `json:"status"` // git porcelain code: " M", "??", " D", "A ", ...
	State  string `json:"state"`  // the working-tree content fingerprint, as in Snapshot.Files
	Size   int    `json:"patch_bytes"`
}

// MaxParcel bounds a parcel; a larger change is better committed.
const MaxParcel = 4 << 20

// ErrNotChanged: a named path has no uncommitted change.
var ErrNotChanged = errors.New("has no uncommitted change")

// ErrCannotCarry: a chosen file whose working-tree state a patch would not
// reproduce. Said before anything is handed over, never after.
var ErrCannotCarry = errors.New("cannot be handed over")

func isCtl(r rune) bool { return r < 0x20 || r == 0x7f }

// Dirty lists the uncommitted paths of the working tree at root with their
// porcelain status, sorted. A rename is listed under its new path.
func Dirty(root string) (map[string]string, error) {
	st, err := run(root, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	toks := strings.Split(strings.TrimRight(st, "\x00"), "\x00")
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if len(t) < 4 {
			continue
		}
		code, p := t[:2], t[3:]
		if (code[0] == 'R' || code[0] == 'C') && i+1 < len(toks) {
			i++
			if code[0] == 'R' {
				out[toks[i]] = " D" // the old path is gone from the working tree
			}
		}
		if prev, ok := out[p]; ok && (strings.Contains(prev, "D") && code == "??" || prev == "??" && strings.Contains(code, "D")) {
			code = unindexed
		}
		out[p] = code
	}
	return out, nil
}

// unindexed: removed from the index (git rm --cached, or the old path of a
// staged rename) and present in the working tree. Git lists it twice,
// deleted and untracked; neither is what the sender's tree holds against
// the commit.
const unindexed = "D?"

// Choose resolves what the sender named (paths relative to root, or
// directories, which stand for every changed file below them) to changed
// files. A name that matches no changed file is an error: the sender meant
// something that would not be sent.
func Choose(dirty map[string]string, names []string) ([]string, error) {
	set := map[string]bool{}
	for _, n := range names {
		n = strings.TrimSuffix(path.Clean(strings.ReplaceAll(n, "\\", "/")), "/")
		if n == "." || n == "" {
			for p := range dirty {
				set[p] = true
			}
			continue
		}
		if strings.IndexFunc(n, isCtl) >= 0 {
			return nil, fmt.Errorf("a path with a control character (such as a line break) %w as a patch; rename it or commit it", ErrCannotCarry)
		}
		hit := false
		for p := range dirty {
			if p == n || strings.HasPrefix(p, n+"/") {
				set[p], hit = true, true
			}
		}
		if !hit {
			return nil, fmt.Errorf("%s %w", n, ErrNotChanged)
		}
	}
	out := make([]string, 0, len(set))
	for p := range set {
		if strings.IndexFunc(p, isCtl) >= 0 {
			return nil, fmt.Errorf("%q: a path with a control character (such as a line break) %w as a patch; rename it or commit it", p, ErrCannotCarry)
		}
		out = append(out, p)
	}
	sort.Strings(out)
	return out, nil
}

// MakeParcel builds the parcel of the named files (already resolved by
// Choose) in the working tree at root.
func MakeParcel(root string, files []string) (Parcel, error) {
	dirty, err := Dirty(root)
	if err != nil {
		return Parcel{}, err
	}
	unborn := false
	if _, err := run(root, "rev-parse", "--verify", "-q", "HEAD"); err != nil {
		unborn = true
	}
	if err := keptRules(dirty, files); err != nil {
		return Parcel{}, err
	}
	var buf bytes.Buffer
	var pf []ParcelFile
	im := indexModes(root)
	for _, f := range files {
		code, ok := dirty[f]
		if !ok {
			return Parcel{}, fmt.Errorf("%s %w (any more)", f, ErrNotChanged)
		}
		pf = append(pf, ParcelFile{Path: f, Status: code, State: pathState(root, f, im)})
	}
	// The header names each file with a fingerprint of its content, so two
	// parcels can be compared file by file from their bytes alone.
	fmt.Fprintf(&buf, "# vhwb parcel: the uncommitted change of %d file(s) the sender chose; nothing else\n", len(files))
	for _, f := range pf {
		fmt.Fprintf(&buf, "#   %s %s %s\n", strings.ReplaceAll(f.Status, " ", "."), short12(f.State), f.Path)
	}
	for i, f := range files {
		code := pf[i].Status
		if code == unindexed {
			// A patch from either listing misleads: "new file" does not
			// apply where the commit has it, and "deleted" is the index,
			// not the file in the sender's tree.
			return Parcel{}, fmt.Errorf("%s %w: it is removed from the index but still in your working tree; git add it to hand over the file as it is, or commit its removal", f, ErrCannotCarry)
		}
		var d []byte
		if code == "??" || unborn {
			d, err = noIndex(root, f)
		} else {
			var s string
			s, err = run(root, "diff", "HEAD", "--binary", "--no-ext-diff", "--no-renames", "--", ":(literal)"+f)
			d = []byte(s)
		}
		if err != nil {
			return Parcel{}, fmt.Errorf("%s: %w", f, err)
		}
		if len(d) == 0 {
			return Parcel{}, fmt.Errorf("%s %w: a patch of it is empty (its working copy is the commit's and the change is only in the index, or it is a nested repository); commit it or leave it out", f, ErrCannotCarry)
		}
		if isGitlink(root, f) {
			return Parcel{}, fmt.Errorf("%s %w: it is a submodule's commit, which git apply does not move in a working tree; commit it, or name the commit in the brief", f, ErrCannotCarry)
		}
		if err := asStored(root, f); err != nil {
			return Parcel{}, err
		}
		if err := asApplied(root, f); err != nil {
			return Parcel{}, err
		}
		buf.Write(d)
		pf[i].Size = len(d)
		if buf.Len() > MaxParcel {
			return Parcel{}, fmt.Errorf("the chosen change is over %d MiB; commit it instead and hand over the commit", MaxParcel>>20)
		}
	}
	sum := sha256.Sum256(buf.Bytes())
	return Parcel{Files: pf, Bytes: buf.Bytes(), Digest: hex.EncodeToString(sum[:])}, nil
}

// noIndex is the diff that creates path from nothing (git exits 1 when
// there is a difference, which is the normal case here).
func noIndex(root, p string) ([]byte, error) {
	if fi, err := os.Lstat(filepath.Join(root, p)); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		// A new symlink is the link itself, whatever it points at (git diff
		// --no-index follows a link to a directory and shows nothing).
		target, err := os.Readlink(filepath.Join(root, p))
		if err != nil {
			return nil, err
		}
		if strings.IndexFunc(target, isCtl) >= 0 {
			return nil, fmt.Errorf("%s %w: its target has a control character", p, ErrCannotCarry)
		}
		cmd := exec.Command("git", "--no-optional-locks", "hash-object", "--stdin")
		cmd.Dir, cmd.Stdin = root, strings.NewReader(target)
		h, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("git hash-object: %w", err)
		}
		q := "a/" + p
		return []byte(fmt.Sprintf("diff --git %s b/%s\nnew file mode 120000\nindex 0000000..%s\n--- /dev/null\n+++ b/%s\n@@ -0,0 +1 @@\n+%s\n\\ No newline at end of file\n", q, p, strings.TrimSpace(string(h))[:7], p, target)), nil
	}
	cmd := exec.Command("git", "--no-optional-locks", "diff", "--no-index", "--binary", "--no-ext-diff", "--", "/dev/null", p)
	cmd.Dir = root
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == 1 {
		err = nil
	}
	if err != nil {
		return nil, fmt.Errorf("git diff --no-index: %w: %s", err, strings.TrimSpace(errb.String()))
	}
	return out.Bytes(), nil
}

// Restrict is the snapshot as the receiver of a parcel can know it: the
// same commit, with only the parcel's files counted as uncommitted. A
// receiver who applies the parcel to that commit has this exact source.
func (s Snapshot) Restrict(p Parcel) Snapshot {
	r := Snapshot{Git: s.Git, Root: s.Root, CommonDir: s.CommonDir, Head: s.Head, Branch: s.Branch, Modes: s.Modes}
	if len(p.Files) == 0 {
		return r
	}
	r.Dirty = true
	r.Files = map[string]string{}
	h := sha256.New()
	for _, f := range p.Files { // sorted by Choose
		r.Files[f.Path] = f.State
		if f.Status == "??" {
			r.Untracked++
		}
		fmt.Fprintf(h, "%s\x00%s\x00", f.Path, f.State)
	}
	r.DirtyHash = hex.EncodeToString(h.Sum(nil))
	return r
}

func short12(s string) string {
	s = strings.ReplaceAll(s, " ", "_")
	x := strings.HasSuffix(s, ":x")
	if len(s) > 12 {
		s = s[:12]
	}
	if x {
		s += ":x" // the executable bit, kept when shortened
	}
	return s
}

// ParcelHeader reads back the files a parcel's bytes say they hold, with
// their status and content fingerprint (shortened, as written).
func ParcelHeader(b []byte) []ParcelFile {
	var out []ParcelFile
	lines := strings.Split(string(b), "\n")
	if len(lines) == 0 || !strings.HasPrefix(lines[0], "# vhwb parcel:") {
		return nil
	}
	for _, l := range lines[1:] {
		if !strings.HasPrefix(l, "#   ") {
			break
		}
		f := strings.SplitN(l[4:], " ", 3)
		if len(f) == 3 {
			out = append(out, ParcelFile{Status: strings.ReplaceAll(f[0], ".", " "), State: f[1], Path: f[2]})
		}
	}
	return out
}

// Differ names the files whose content differs between two parcels, or
// that are in one only.
func Differ(a, b Parcel) []string {
	m := map[string]string{}
	for _, f := range a.Files {
		m[f.Path] = short12(f.State)
	}
	var out []string
	seen := map[string]bool{}
	for _, f := range b.Files {
		seen[f.Path] = true
		if st, ok := m[f.Path]; !ok || st != short12(f.State) {
			out = append(out, f.Path)
		}
	}
	for _, f := range a.Files {
		if !seen[f.Path] {
			out = append(out, f.Path)
		}
	}
	sort.Strings(out)
	return out
}

// HeaderOf is the header of a parcel's bytes: what it holds, without content.
func HeaderOf(b []byte) []byte {
	var out []string
	for i, l := range strings.Split(string(b), "\n") {
		if i > 0 && !strings.HasPrefix(l, "#   ") {
			break
		}
		out = append(out, l)
	}
	return []byte(strings.Join(out, "\n") + "\n")
}

// asStored refuses a file Git converts when it stores it (line endings,
// clean filters, working-tree encodings): its patch would give the receiver
// the converted bytes, not the ones in the sender's tree.
func asStored(root, f string) error {
	fi, err := os.Lstat(filepath.Join(root, f))
	if err != nil || !fi.Mode().IsRegular() {
		return nil // deleted, or a symlink: no conversion applies
	}
	raw, err1 := run(root, "hash-object", "--no-filters", "--", f)
	cooked, err2 := run(root, "hash-object", "--", f)
	if err1 != nil || err2 != nil {
		return fmt.Errorf("%s: cannot tell whether git converts it: %v %v", f, err1, err2)
	}
	if strings.TrimSpace(raw) != strings.TrimSpace(cooked) {
		return fmt.Errorf("%s %w: git converts it when storing it (line endings, a filter or an encoding set in .gitattributes), so a patch would not give the bytes in your tree; commit it, or normalise it first", f, ErrCannotCarry)
	}
	return nil
}

// isGitlink: the path is a submodule's commit in the index (mode 160000).
func isGitlink(root, f string) bool {
	out, err := run(root, "ls-files", "-s", "--", ":(literal)"+f)
	return err == nil && strings.HasPrefix(out, "160000 ")
}

// asApplied refuses a file git would convert when the receiver applies the
// patch (line endings set by attributes or configuration, ident expansion,
// smudge filters, working-tree encodings): the receiver would get other
// bytes than the sender's. "text" or "text=auto" alone converts nothing on
// apply where the line ending is LF, and is allowed.
func asApplied(root, f string) error {
	fi, err := os.Lstat(filepath.Join(root, f))
	if err != nil || !fi.Mode().IsRegular() {
		return nil // deleted, or a symlink: nothing is converted
	}
	out, err := run(root, "check-attr", "-z", "eol", "ident", "filter", "working-tree-encoding", "text", "--", f)
	if err != nil {
		return fmt.Errorf("%s: cannot read its git attributes: %w", f, err)
	}
	tok := strings.Split(out, "\x00")
	text := ""
	for i := 0; i+2 < len(tok); i += 3 {
		attr, val := tok[i+1], tok[i+2]
		if attr == "text" {
			text = val
			continue
		}
		if attr == "eol" && val == "lf" {
			continue // written as LF; a file with CR is refused by asStored
		}
		if val != "unspecified" && val != "unset" {
			return fmt.Errorf("%s %w: its git attribute %s=%s makes git apply write other bytes than yours; commit it instead", f, ErrCannotCarry, attr, val)
		}
	}
	if text != "unset" && !binary(filepath.Join(root, f)) {
		// core.autocrlf=input converts only when storing, which asStored
		// has checked; true, and core.eol=crlf, convert when git writes.
		for _, k := range []string{"core.autocrlf", "core.eol"} {
			v, _ := run(root, "config", "--get", k)
			v = strings.ToLower(strings.TrimSpace(v))
			if (k == "core.autocrlf" && v == "true") || (k == "core.eol" && v == "crlf") {
				return fmt.Errorf("%s %w: %s=%s converts line endings when git writes or stores it; commit it instead", f, ErrCannotCarry, k, v)
			}
		}
	}
	return nil
}

// keptRules refuses a parcel while a .gitattributes is uncommitted: the
// receiver applies the patch under the committed rules, whether the change
// to them is handed over or kept, and the checks above read the sender's.
func keptRules(dirty map[string]string, chosen []string) error {
	for p := range dirty {
		if path.Base(p) == ".gitattributes" {
			return fmt.Errorf("%s is uncommitted, and a receiver applies a patch under the committed rules, not these; commit it first: %w", p, ErrCannotCarry)
		}
	}
	return nil
}

// binary is git's test: a NUL in the first 8000 bytes.
func binary(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	b := make([]byte, 8000)
	n, _ := f.Read(b)
	return bytes.IndexByte(b[:n], 0) >= 0
}
