package api

import (
	"net/url"
	"strings"
	"time"

	"github.com/fsaint/justshare/internal/store"
)

// EscapePath URL-escapes each segment of a clean relative path.
func EscapePath(p string) string {
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}

// BuildManifest builds the public manifest for share s at its current version.
func BuildManifest(base string, s store.Share, files []store.File, now time.Time) Manifest {
	status := "active"
	if !store.Active(s, now) {
		status = "expired"
	}
	m := Manifest{
		Slug: s.Slug, URL: base + "/" + s.Slug, Kind: s.Kind, Title: s.Title, Version: s.CurrentVersion,
		CreatedAt: s.CreatedAt, ExpiresAt: s.ExpiresAt, MaxViews: s.MaxViews, ViewCount: s.ViewCount,
		Status: status, Owner: Owner{DisplayName: "Felipe"}, TextURL: base + "/" + s.Slug + ".md",
		Files: []ManifestFile{},
	}
	if s.Collab {
		m.Collab, m.CommentsURL = true, base+"/"+s.Slug+"/comments"
	}
	for _, f := range files {
		m.Files = append(m.Files, ManifestFile{Path: f.Path, MIME: f.MIME, Size: f.Size, SHA256: f.SHA256,
			RawURL: base + "/" + s.Slug + "/raw/" + EscapePath(f.Path)})
	}
	return m
}
