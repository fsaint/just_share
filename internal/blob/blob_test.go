package blob

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const helloSHA = "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"

func newStore(t *testing.T) *Store {
	t.Helper()
	s, err := New(filepath.Join(t.TempDir(), "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestPutOpenRoundTrip(t *testing.T) {
	s := newStore(t)
	sha, size, err := s.Put(strings.NewReader("hello"))
	if err != nil || sha != helloSHA || size != 5 {
		t.Fatalf("%s %d %v", sha, size, err)
	}
	f, err := s.Open(sha)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b, _ := io.ReadAll(f)
	if string(b) != "hello" {
		t.Fatal(string(b))
	}
}

func TestPutIdempotent(t *testing.T) {
	s := newStore(t)
	a, _, _ := s.Put(strings.NewReader("hello"))
	b, _, _ := s.Put(strings.NewReader("hello"))
	if a != b {
		t.Fatal("sha differs")
	}
	entries, _ := os.ReadDir(filepath.Join(s.Root, a[:2]))
	if len(entries) != 1 {
		t.Fatalf("want 1 file, got %d", len(entries))
	}
	// no stray temp files at root
	root, _ := os.ReadDir(s.Root)
	for _, e := range root {
		if !e.IsDir() {
			t.Fatalf("stray file %s", e.Name())
		}
	}
}

func TestAdopt(t *testing.T) {
	s := newStore(t)
	p := filepath.Join(t.TempDir(), "up")
	os.WriteFile(p, []byte("hello"), 0o600)
	sha, size, err := s.Adopt(p)
	if err != nil || sha != helloSHA || size != 5 || !s.Has(sha) {
		t.Fatalf("%s %d %v", sha, size, err)
	}
}

func TestOpenRejectsBadSHA(t *testing.T) {
	s := newStore(t)
	for _, bad := range []string{"../../etc/passwd", "ABC", strings.ToUpper(helloSHA)} {
		if ValidSHA(bad) {
			t.Error("valid:", bad)
		}
		if _, err := s.Open(bad); err == nil {
			t.Error("opened:", bad)
		}
	}
}

func TestDelete(t *testing.T) {
	s := newStore(t)
	sha, _, _ := s.Put(strings.NewReader("hello"))
	if err := s.Delete(sha); err != nil || s.Has(sha) {
		t.Fatal(err)
	}
}
