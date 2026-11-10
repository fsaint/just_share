// Package share holds domain rules shared by server and CLI: slugs, kinds, TTLs.
package share

import (
	"crypto/rand"
	"math/big"
	"regexp"
)

const slugAlphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// SlugLen is the length of random slugs.
const SlugLen = 8

var customSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{2,63}$`)

var reservedSlugs = map[string]bool{
	"v1": true, "raw": true, "mcp": true, "healthz": true, "llms.txt": true,
	"appcast.xml": true, "login": true, "dashboard": true, "static": true,
}

// NewSlug returns a random 8-character base62 slug from crypto/rand.
func NewSlug() string {
	b := make([]byte, SlugLen)
	max := big.NewInt(int64(len(slugAlphabet)))
	for i := range b {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			panic(err)
		}
		b[i] = slugAlphabet[n.Int64()]
	}
	return string(b)
}

// ValidCustomSlug reports whether s is acceptable as a user-chosen slug.
func ValidCustomSlug(s string) bool {
	return customSlugRe.MatchString(s) && !reservedSlugs[s]
}
