package api

import (
	"errors"
	"path"
	"strings"
)

// ErrBadPath is returned for unsafe or empty share paths.
var ErrBadPath = errors.New("invalid file path")

// CleanPath normalizes a share-relative path and rejects traversal, absolute paths, NUL and >255 bytes.
func CleanPath(p string) (string, error) {
	if p == "" || len(p) > 255 || strings.ContainsRune(p, 0) {
		return "", ErrBadPath
	}
	p = strings.ReplaceAll(p, `\`, "/")
	if strings.HasPrefix(p, "/") || (len(p) >= 2 && p[1] == ':') {
		return "", ErrBadPath
	}
	c := path.Clean(p)
	if c == "." || c == ".." || strings.HasPrefix(c, "../") {
		return "", ErrBadPath
	}
	return c, nil
}
