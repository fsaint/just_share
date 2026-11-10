// Package blob is a content-addressed file store: <root>/<sha[0:2]>/<sha>.
package blob

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
)

var shaRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ErrBadSHA is returned for anything that isn't 64 lower-case hex chars.
var ErrBadSHA = errors.New("blob: invalid sha256")

// ValidSHA reports whether s is a lower-case hex sha256.
func ValidSHA(s string) bool { return shaRe.MatchString(s) }

// Store is a content-addressed blob store rooted at Root.
type Store struct{ Root string }

// New creates root if needed.
func New(root string) (*Store, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	return &Store{Root: root}, nil
}

// Path returns the on-disk path for sha (sha must be valid).
func (s *Store) Path(sha string) string { return filepath.Join(s.Root, sha[:2], sha) }

// Put streams r into the store and returns its sha256 and size. Idempotent.
func (s *Store) Put(r io.Reader) (string, int64, error) {
	tmp, err := os.CreateTemp(s.Root, ".put-*")
	if err != nil {
		return "", 0, err
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), r)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", 0, err
	}
	sha := hex.EncodeToString(h.Sum(nil))
	return sha, n, s.place(tmp.Name(), sha)
}

// HashFile returns the sha256 and size of the file at path without moving it.
func HashFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), n, err
}

// Adopt hashes the file at path and moves it into the store.
func (s *Store) Adopt(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	h := sha256.New()
	n, err := io.Copy(h, f)
	f.Close()
	if err != nil {
		return "", 0, err
	}
	sha := hex.EncodeToString(h.Sum(nil))
	if s.Has(sha) {
		return sha, n, os.Remove(path)
	}
	return sha, n, s.place(path, sha)
}

func (s *Store) place(src, sha string) error {
	dst := s.Path(sha)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if _, err := os.Stat(dst); err == nil {
		return nil
	}
	return os.Rename(src, dst)
}

// Has reports whether the blob exists.
func (s *Store) Has(sha string) bool {
	if !ValidSHA(sha) {
		return false
	}
	_, err := os.Stat(s.Path(sha))
	return err == nil
}

// Open opens the blob for reading.
func (s *Store) Open(sha string) (*os.File, error) {
	if !ValidSHA(sha) {
		return nil, ErrBadSHA
	}
	return os.Open(s.Path(sha))
}

// Delete removes the blob. Missing blobs are not an error.
func (s *Store) Delete(sha string) error {
	if !ValidSHA(sha) {
		return ErrBadSHA
	}
	err := os.Remove(s.Path(sha))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
