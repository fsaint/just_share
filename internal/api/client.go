package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/fsaint/justshare/internal/share"
)

var (
	ErrNotFound  = errors.New("share not found")
	ErrExpired   = errors.New("share has expired")
	ErrUploading = errors.New("share is still uploading")
)

// Client talks to a jsd server.
type Client struct {
	Base       string
	Token      string
	HTTP       *http.Client
	CacheDir   string        // resumable-upload cache; default ~/.cache/justshare
	ChunkSize  int64         // tus PATCH size; default 50 MB (under Cloudflare's 100 MB cap)
	RetryDelay time.Duration // base backoff; default 500ms
	Retries    int           // per upload; default 5
}

// NewClient returns a client for base (e.g. https://js.btv.pw).
func NewClient(base, token string) *Client {
	cache := os.Getenv("JS_CACHE_DIR")
	if cache == "" {
		if d, err := os.UserCacheDir(); err == nil {
			cache = filepath.Join(d, "justshare")
		}
	}
	return &Client{Base: strings.TrimRight(base, "/"), Token: token, HTTP: &http.Client{}, CacheDir: cache,
		ChunkSize: 50 << 20, RetryDelay: 500 * time.Millisecond, Retries: 5}
}

// LocalFile is a file to upload. Path is its name inside the share.
type LocalFile struct {
	Path string
	MIME string
	Size int64
	Open func() (io.ReadSeekCloser, error)
}

// OpenLocal wraps a file on disk.
func OpenLocal(diskPath, sharePath string) (LocalFile, error) {
	st, err := os.Stat(diskPath)
	if err != nil {
		return LocalFile{}, err
	}
	if st.IsDir() {
		return LocalFile{}, fmt.Errorf("%s is a folder: folder shares arrive in v1", diskPath)
	}
	if sharePath == "" {
		sharePath = filepath.Base(diskPath)
	}
	return LocalFile{Path: sharePath, Size: st.Size(), Open: func() (io.ReadSeekCloser, error) { return os.Open(diskPath) }}, nil
}

// PutOptions describes a share to publish (or a new version when Update is set).
type PutOptions struct {
	Files    []LocalFile
	Kind     share.Kind
	Title    string
	TTL      string
	MaxViews *int
	Slug     string
	Update   string
	Collab   bool // let anyone with the link edit and comment (Markdown only)
	Force    bool // with Update: publish over edits made from the link
	Progress func(ProgressEvent)
}

// ProgressEvent is one NDJSON progress line (`js put --progress=ndjson`), the contract with the Mac app.
// Phases: hash, created (URL known before any upload), upload, finalize, done, error.
type ProgressEvent struct {
	Phase string `json:"phase"`
	Path  string `json:"path,omitempty"`
	Bytes int64  `json:"bytes,omitempty"`
	Total int64  `json:"total,omitempty"`
	URL   string `json:"url,omitempty"`
	Slug  string `json:"slug,omitempty"`
	Error string `json:"error,omitempty"`
}

// ListOptions filters List.
type ListOptions struct {
	Kind   share.Kind
	Status string
	Q      string
	Limit  int
}

// APIError is a non-2xx response.
type APIError struct {
	Status int
	Msg    string
}

func (e *APIError) Error() string { return fmt.Sprintf("server: %s (%d)", e.Msg, e.Status) }

func (c *Client) do(ctx context.Context, method, p string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Base+p, rd)
	if err != nil {
		return err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return decodeErr(resp)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func decodeErr(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var e ErrorResponse
	json.Unmarshal(b, &e)
	switch {
	case resp.StatusCode == 404:
		return ErrNotFound
	case resp.StatusCode == 410:
		return ErrExpired
	case e.Error != "":
		return &APIError{Status: resp.StatusCode, Msg: e.Error}
	}
	return &APIError{Status: resp.StatusCode, Msg: strings.TrimSpace(string(b))}
}

func hashFile(f LocalFile) (string, int64, error) {
	r, err := f.Open()
	if err != nil {
		return "", 0, err
	}
	defer r.Close()
	h := sha256.New()
	n, err := io.Copy(h, r)
	return hex.EncodeToString(h.Sum(nil)), n, err
}

// Put hashes, creates the share (emitting "created" with the final URL), uploads missing
// files over tus, and finalizes.
func (c *Client) Put(ctx context.Context, o PutOptions) (FinalizeResponse, error) {
	emit := func(ev ProgressEvent) {
		if o.Progress != nil {
			o.Progress(ev)
		}
	}
	if len(o.Files) == 0 {
		return FinalizeResponse{}, errors.New("nothing to share")
	}
	req := CreateShareRequest{Kind: o.Kind, Title: o.Title, TTL: o.TTL, MaxViews: o.MaxViews, Slug: o.Slug, Collab: o.Collab, Force: o.Force}
	if req.Title == "" {
		req.Title = path.Base(o.Files[0].Path)
	}
	byPath := map[string]LocalFile{}
	for _, f := range o.Files {
		emit(ProgressEvent{Phase: "hash", Path: f.Path, Total: f.Size})
		sha, n, err := hashFile(f)
		if err != nil {
			return FinalizeResponse{}, err
		}
		m := f.MIME
		if m == "" {
			m = mime.TypeByExtension(path.Ext(f.Path))
			if i := strings.Index(m, ";"); i > 0 {
				m = m[:i]
			}
		}
		if m == "" && share.DetectKind(f.Path, "") == share.KindMarkdown {
			m = "text/markdown"
		}
		f.Size = n
		byPath[f.Path] = f
		req.Files = append(req.Files, FileSpec{Path: f.Path, MIME: m, SHA256: sha, Size: n})
	}
	endpoint := "/v1/shares"
	if o.Update != "" {
		endpoint = "/v1/shares/" + url.PathEscape(SlugOf(o.Update)) + "/versions"
	}
	var cr CreateShareResponse
	if err := c.do(ctx, "POST", endpoint, req, &cr); err != nil {
		return FinalizeResponse{}, err
	}
	emit(ProgressEvent{Phase: "created", URL: cr.URL, Slug: cr.Slug})
	for _, u := range cr.Uploads {
		f, ok := byPath[u.Path]
		if !ok {
			// The server normalized the path (e.g. "./x" → "x"); match by sha.
			for _, fs := range req.Files {
				if fs.SHA256 == u.SHA256 {
					f = byPath[fs.Path]
				}
			}
		}
		if u.Exists {
			emit(ProgressEvent{Phase: "upload", Path: u.Path, Bytes: f.Size, Total: f.Size})
			continue
		}
		err := c.UploadTus(ctx, f, u.SHA256, func(n int64) {
			emit(ProgressEvent{Phase: "upload", Path: u.Path, Bytes: n, Total: f.Size})
		})
		if err != nil {
			return FinalizeResponse{}, err
		}
	}
	emit(ProgressEvent{Phase: "finalize", Slug: cr.Slug})
	var fr FinalizeResponse
	if err := c.do(ctx, "POST", "/v1/shares/"+url.PathEscape(cr.Slug)+"/finalize", nil, &fr); err != nil {
		return FinalizeResponse{}, err
	}
	emit(ProgressEvent{Phase: "done", URL: fr.URL, Slug: cr.Slug})
	return fr, nil
}

// List returns the caller's shares, newest first.
func (c *Client) List(ctx context.Context, o ListOptions) ([]Manifest, error) {
	q := url.Values{}
	if o.Kind != "" {
		q.Set("kind", string(o.Kind))
	}
	if o.Status != "" {
		q.Set("status", o.Status)
	}
	if o.Q != "" {
		q.Set("q", o.Q)
	}
	if o.Limit > 0 {
		q.Set("limit", strconv.Itoa(o.Limit))
	}
	var out []Manifest
	return out, c.do(ctx, "GET", "/v1/shares?"+q.Encode(), nil, &out)
}

func (c *Client) slugOp(ctx context.Context, method, slugOrURL, suffix string) (Manifest, error) {
	var m Manifest
	return m, c.do(ctx, method, "/v1/shares/"+url.PathEscape(SlugOf(slugOrURL))+suffix, nil, &m)
}

// Get returns one of the caller's shares (including expired ones).
func (c *Client) Get(ctx context.Context, slug string) (Manifest, error) {
	return c.slugOp(ctx, "GET", slug, "")
}

// Expire expires a share now.
func (c *Client) Expire(ctx context.Context, slug string) (Manifest, error) {
	return c.slugOp(ctx, "POST", slug, "/expire")
}

// Revive clears all expiry (within the purge grace period).
func (c *Client) Revive(ctx context.Context, slug string) (Manifest, error) {
	return c.slugOp(ctx, "POST", slug, "/revive")
}

// SetCollab turns editing and commenting from the link on or off.
func (c *Client) SetCollab(ctx context.Context, slug string, on bool) (Manifest, error) {
	var m Manifest
	return m, c.do(ctx, "PATCH", "/v1/shares/"+url.PathEscape(SlugOf(slug)), UpdateShareRequest{Collab: &on}, &m)
}

// Pull returns the current content of one of the caller's shares and records that the caller
// now has it, so a later Put with Update is not refused over edits made from the link.
func (c *Client) Pull(ctx context.Context, slug string) ([]byte, Manifest, error) {
	for attempt := 0; ; attempt++ {
		m, err := c.Get(ctx, slug)
		if err != nil {
			return nil, m, err
		}
		if len(m.Files) != 1 {
			return nil, m, errors.New("pull works on shares with a single file")
		}
		body, _, err := c.Raw(ctx, m.Files[0].RawURL)
		if err != nil {
			return nil, m, err
		}
		b, err := io.ReadAll(body)
		body.Close()
		if err != nil {
			return nil, m, err
		}
		if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != m.Files[0].SHA256 {
			if attempt < 3 {
				continue // someone saved between the two requests
			}
			return nil, m, errors.New("the share kept changing while it was read; try again")
		}
		seen := map[string]int{"version": m.Version}
		return b, m, c.do(ctx, "POST", "/v1/shares/"+url.PathEscape(m.Slug)+"/seen", seen, nil)
	}
}

// Accept marks the current text as taken: the Changes view compares from here on.
func (c *Client) Accept(ctx context.Context, slug string) (Manifest, error) {
	return c.slugOp(ctx, "POST", slug, "/accept")
}

// Comments lists the comments of a collab share. No token needed.
func (c *Client) Comments(ctx context.Context, slug string) ([]Comment, error) {
	var out []Comment
	return out, c.do(ctx, "GET", "/"+url.PathEscape(SlugOf(slug))+"/comments", nil, &out)
}

// DeleteComment removes a comment and its replies from one of the caller's shares.
func (c *Client) DeleteComment(ctx context.Context, slug string, id int64) error {
	return c.do(ctx, "DELETE", "/v1/shares/"+url.PathEscape(SlugOf(slug))+"/comments/"+strconv.FormatInt(id, 10), nil, nil)
}

// Delete deletes a share.
func (c *Client) Delete(ctx context.Context, slug string) error {
	return c.do(ctx, "DELETE", "/v1/shares/"+url.PathEscape(SlugOf(slug)), nil, nil)
}

// SlugOf extracts the slug from a share URL, or returns s unchanged.
func SlugOf(s string) string {
	if u, err := url.Parse(s); err == nil && u.Scheme != "" && u.Host != "" {
		seg := strings.SplitN(strings.TrimPrefix(u.Path, "/"), "/", 2)[0]
		return strings.TrimSuffix(seg, ".json")
	}
	return s
}

// Manifest fetches the public manifest for a share URL or slug. No token needed.
func (c *Client) Manifest(ctx context.Context, ref string) (Manifest, error) {
	base := c.Base
	if u, err := url.Parse(ref); err == nil && u.Scheme != "" && u.Host != "" {
		base = u.Scheme + "://" + u.Host
	}
	req, err := http.NewRequestWithContext(ctx, "GET", base+"/"+url.PathEscape(SlugOf(ref))+".json", nil)
	if err != nil {
		return Manifest{}, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return Manifest{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 202 {
		return Manifest{}, ErrUploading
	}
	if resp.StatusCode != 200 {
		return Manifest{}, decodeErr(resp)
	}
	var m Manifest
	return m, json.NewDecoder(resp.Body).Decode(&m)
}

// Raw fetches a raw_url (following the redirect to the content host for HTML).
func (c *Client) Raw(ctx context.Context, rawURL string) (io.ReadCloser, string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", rawURL, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", "js-cli")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode != 200 {
		defer resp.Body.Close()
		return nil, "", decodeErr(resp)
	}
	m, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	return resp.Body, m, nil
}
