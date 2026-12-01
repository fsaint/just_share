// Package api holds wire types shared by jsd and js, and the HTTP client.
package api

import (
	"time"

	"github.com/fsaint/justshare/internal/share"
)

// FileSpec declares one file of a share being created.
type FileSpec struct {
	Path   string `json:"path"`
	MIME   string `json:"mime"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// CreateShareRequest is the body of POST /v1/shares and POST /v1/shares/{slug}/versions.
type CreateShareRequest struct {
	Kind     share.Kind `json:"kind"`
	Title    string     `json:"title"`
	Files    []FileSpec `json:"files"`
	TTL      string     `json:"ttl,omitempty"`
	MaxViews *int       `json:"max_views,omitempty"`
	Slug     string     `json:"slug,omitempty"`
	// Collab lets anyone with the link edit and comment (single-file Markdown shares only).
	Collab bool `json:"collab,omitempty"`
	// Force publishes a new version over edits made from the link that the file may not include.
	Force bool `json:"force,omitempty"`
}

// UploadTarget says whether a file must be uploaded (to the tus endpoint /v1/uploads/).
type UploadTarget struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Exists bool   `json:"exists"`
}

// CreateShareResponse is returned by create and new-version calls.
type CreateShareResponse struct {
	ShareID int64          `json:"share_id"`
	Slug    string         `json:"slug"`
	URL     string         `json:"url"`
	Uploads []UploadTarget `json:"uploads"`
}

// FinalizeResponse is returned by POST /v1/shares/{slug}/finalize.
type FinalizeResponse struct {
	URL      string   `json:"url"`
	Manifest Manifest `json:"manifest"`
}

// UpdateShareRequest is the body of PATCH /v1/shares/{slug}. TTL "" clears expiry; MaxViews 0 clears the view limit.
type UpdateShareRequest struct {
	Title    *string `json:"title,omitempty"`
	TTL      *string `json:"ttl,omitempty"`
	MaxViews *int    `json:"max_views,omitempty"`
	Collab   *bool   `json:"collab,omitempty"`
}

// Comment is a comment on a collab share. Replies carry parent_id; only root comments resolve.
type Comment struct {
	ID         int64      `json:"id"`
	ParentID   *int64     `json:"parent_id,omitempty"`
	Version    int        `json:"version"`
	Author     string     `json:"author"`
	Body       string     `json:"body"`
	Anchor     string     `json:"anchor,omitempty"` // identifies the paragraph; empty for the whole document
	Quote      string     `json:"quote"`            // a short excerpt of that paragraph
	CreatedAt  time.Time  `json:"created_at"`
	ResolvedAt *time.Time `json:"resolved_at,omitempty"`
	ResolvedBy string     `json:"resolved_by,omitempty"`
}

// Owner is the public identity on a manifest.
type Owner struct {
	DisplayName string `json:"display_name"`
}

// Media holds optional media metadata.
type Media struct {
	Width        *int     `json:"width"`
	Height       *int     `json:"height"`
	DurationS    *float64 `json:"duration_s"`
	ThumbnailURL *string  `json:"thumbnail_url"`
}

// ManifestFile is one file in a manifest.
type ManifestFile struct {
	Path   string `json:"path"`
	MIME   string `json:"mime"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	RawURL string `json:"raw_url"`
}

// Manifest is the machine-readable description of a share (GET /{slug}.json).
type Manifest struct {
	Slug      string         `json:"slug"`
	URL       string         `json:"url"`
	Kind      share.Kind     `json:"kind"`
	Title     string         `json:"title"`
	Version   int            `json:"version"`
	CreatedAt time.Time      `json:"created_at"`
	ExpiresAt *time.Time     `json:"expires_at"`
	MaxViews  *int           `json:"max_views,omitempty"`
	ViewCount int            `json:"view_count"`
	Status    string         `json:"status"`
	Owner     Owner          `json:"owner"`
	Files     []ManifestFile `json:"files"`
	TextURL   string         `json:"text_url"`
	Media     Media          `json:"media"`
	// Collab shares can be edited and commented on by anyone with the link.
	Collab      bool   `json:"collab,omitempty"`
	CommentsURL string `json:"comments_url,omitempty"`
}

// ErrorResponse is the JSON error body.
type ErrorResponse struct {
	Error  string `json:"error"`
	Status string `json:"status,omitempty"`
}
