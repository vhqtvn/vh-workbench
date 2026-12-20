package gitx

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec"
	"path"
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
		out[p] = code
	}
	return out, nil
}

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
	var buf bytes.Buffer
	var pf []ParcelFile
	for _, f := range files {
		code, ok := dirty[f]
		if !ok {
			return Parcel{}, fmt.Errorf("%s %w (any more)", f, ErrNotChanged)
		}
		pf = append(pf, ParcelFile{Path: f, Status: code, State: pathState(root, f)})
	}
	// The header names each file with a fingerprint of its content, so two
	// parcels can be compared file by file from their bytes alone.
	fmt.Fprintf(&buf, "# vhwb parcel: the uncommitted change of %d file(s) the sender chose; nothing else\n", len(files))
	for _, f := range pf {
		fmt.Fprintf(&buf, "#   %s %s %s\n", strings.ReplaceAll(f.Status, " ", "."), short12(f.State), f.Path)
	}
	for i, f := range files {
		code := pf[i].Status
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
	r := Snapshot{Git: s.Git, Root: s.Root, CommonDir: s.CommonDir, Head: s.Head, Branch: s.Branch}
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
	if len(s) > 12 {
		return s[:12]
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
