package artifact

import (
	"errors"
	"os"
	"testing"
)

// A blob whose bytes were replaced by others of the same size (a restore
// from the wrong copy) must not be returned, nor reused by the next Put.
func TestSameSizeDamageIsDetectedAndRepaired(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	sha, _, err := s.PutBytes([]byte("alpha\n"))
	if err != nil {
		t.Fatal(err)
	}
	p, _ := s.Path(sha)
	if err := os.WriteFile(p, []byte("bravo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, err := s.Read(sha); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Read returned %q, %v; want ErrCorrupt", b, err)
	}
	if err := s.Check(sha); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Check: %v; want ErrCorrupt", err)
	}
	// Storing the right bytes again repairs the blob instead of reusing it.
	if again, _, err := s.PutBytes([]byte("alpha\n")); err != nil || again != sha {
		t.Fatalf("re-put: %s %v", again, err)
	}
	if b, err := s.Read(sha); err != nil || string(b) != "alpha\n" {
		t.Fatalf("after re-put: %q %v", b, err)
	}
}

func TestMissingShorterAndIntact(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	sha, _, _ := s.PutBytes([]byte("alpha\n"))
	if err := s.Check(sha); err != nil {
		t.Fatalf("intact blob: %v", err)
	}
	p, _ := s.Path(sha)
	os.WriteFile(p, []byte("alp"), 0o600)
	if _, err := s.Read(sha); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("truncated blob: %v", err)
	}
	os.Remove(p)
	if _, err := s.Read(sha); !errors.Is(err, ErrMissing) {
		t.Fatalf("missing blob: %v", err)
	}
	if err := s.Check(sha); !errors.Is(err, ErrMissing) {
		t.Fatalf("missing blob Check: %v", err)
	}
}
