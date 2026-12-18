// Package artifact is a content-addressed blob store on the filesystem.
// Blobs are immutable and named by SHA-256, so a reference can always say
// whether the bytes it points at are present and intact.
package artifact

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

type Store struct{ Dir string }

var ErrMissing = errors.New("artifact missing")

func (s Store) path(sha string) string { return filepath.Join(s.Dir, sha[:2], sha) }

// Put copies r into the store and returns its hash and size.
func (s Store) Put(r io.Reader) (sha string, size int64, err error) {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return "", 0, err
	}
	tmp, err := os.CreateTemp(s.Dir, "incoming-*")
	if err != nil {
		return "", 0, err
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	size, err = io.Copy(io.MultiWriter(tmp, h), r)
	if err == nil {
		// On disk before anything refers to it: a record committed after
		// Put returns must not name a blob a power cut can still lose.
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", 0, err
	}
	sha = hex.EncodeToString(h.Sum(nil))
	dst := s.path(sha)
	if st, err := os.Stat(dst); err == nil && st.Size() == size {
		return sha, size, nil // already stored (a truncated copy is replaced below)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return "", 0, err
	}
	// The id is returned only once the blob is in place, so a caller cannot
	// record an id whose content was never stored.
	if err := os.Rename(tmp.Name(), dst); err != nil {
		return "", 0, err
	}
	if d, err := os.Open(filepath.Dir(dst)); err == nil {
		d.Sync()
		d.Close()
	}
	return sha, size, nil
}

func (s Store) PutBytes(b []byte) (string, int64, error) {
	return s.Put(bytes.NewReader(b))
}

// Path returns the file path of a stored blob, or ErrMissing.
func (s Store) Path(sha string) (string, error) {
	if len(sha) < 3 {
		return "", fmt.Errorf("bad artifact id %q", sha)
	}
	p := s.path(sha)
	if _, err := os.Stat(p); err != nil {
		return "", fmt.Errorf("%w: %s", ErrMissing, sha)
	}
	return p, nil
}

func (s Store) Read(sha string) ([]byte, error) {
	p, err := s.Path(sha)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(p)
}

// HashFile returns the SHA-256 and size of a file without storing it.
func HashFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}
