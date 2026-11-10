package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

var cacheMu sync.Mutex

type uploadCache map[string]string // base|sha → upload URL

func (c *Client) cachePath() string { return filepath.Join(c.CacheDir, "uploads.json") }

func (c *Client) cacheGet(sha string) string {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	m := uploadCache{}
	if b, err := os.ReadFile(c.cachePath()); err == nil {
		json.Unmarshal(b, &m)
	}
	return m[c.Base+"|"+sha]
}

func (c *Client) cacheSet(sha, loc string) {
	if c.CacheDir == "" {
		return
	}
	cacheMu.Lock()
	defer cacheMu.Unlock()
	m := uploadCache{}
	if b, err := os.ReadFile(c.cachePath()); err == nil {
		json.Unmarshal(b, &m)
	}
	if loc == "" {
		delete(m, c.Base+"|"+sha)
	} else {
		m[c.Base+"|"+sha] = loc
	}
	os.MkdirAll(c.CacheDir, 0o700)
	b, _ := json.Marshal(m)
	tmp := c.cachePath() + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		os.Rename(tmp, c.cachePath())
	}
}

func (c *Client) tusReq(ctx context.Context, method, u string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Tus-Resumable", "1.0.0")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	return req, nil
}

// head returns the server's offset for an upload, or -1 if it no longer exists.
func (c *Client) head(ctx context.Context, loc string) (int64, error) {
	req, err := c.tusReq(ctx, "HEAD", loc, nil)
	if err != nil {
		return 0, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, err
	}
	resp.Body.Close()
	if resp.StatusCode == 404 || resp.StatusCode == 410 {
		return -1, nil
	}
	if resp.StatusCode != 200 {
		return 0, fmt.Errorf("upload HEAD: %s", resp.Status)
	}
	return strconv.ParseInt(resp.Header.Get("Upload-Offset"), 10, 64)
}

func (c *Client) create(ctx context.Context, f LocalFile, sha string) (string, error) {
	req, err := c.tusReq(ctx, "POST", c.Base+"/v1/uploads/", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Upload-Length", strconv.FormatInt(f.Size, 10))
	req.Header.Set("Upload-Metadata", "sha256 "+base64.StdEncoding.EncodeToString([]byte(sha))+
		",filename "+base64.StdEncoding.EncodeToString([]byte(f.Path)))
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 201 {
		return "", decodeErr(resp)
	}
	loc, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		return "", err
	}
	base, _ := url.Parse(c.Base + "/v1/uploads/")
	return base.ResolveReference(loc).String(), nil
}

// errFatal marks upload errors that retrying cannot fix.
type errFatal struct{ error }

func (c *Client) patch(ctx context.Context, loc string, f LocalFile, offset int64) (int64, error) {
	r, err := f.Open()
	if err != nil {
		return 0, errFatal{err}
	}
	defer r.Close()
	if _, err := r.Seek(offset, io.SeekStart); err != nil {
		return 0, errFatal{err}
	}
	n := min(c.ChunkSize, f.Size-offset)
	req, err := c.tusReq(ctx, "PATCH", loc, io.LimitReader(r, n))
	if err != nil {
		return 0, errFatal{err}
	}
	req.ContentLength = n
	req.Header.Set("Content-Type", "application/offset+octet-stream")
	req.Header.Set("Upload-Offset", strconv.FormatInt(offset, 10))
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 204 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		msg := strings.TrimSpace(string(b))
		if strings.Contains(msg, "ERR_SHA_MISMATCH") || resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode == 413 {
			return 0, errFatal{fmt.Errorf("upload rejected: %s %s", resp.Status, msg)}
		}
		return 0, fmt.Errorf("upload PATCH: %s %s", resp.Status, msg)
	}
	return strconv.ParseInt(resp.Header.Get("Upload-Offset"), 10, 64)
}

// UploadTus uploads f (whose sha256 is sha) resumably. The upload URL is cached by sha so a
// re-run after a crash or restart resumes instead of starting over.
func (c *Client) UploadTus(ctx context.Context, f LocalFile, sha string, progress func(int64)) error {
	if progress == nil {
		progress = func(int64) {}
	}
	loc := c.cacheGet(sha)
	var offset int64 = -1
	if loc != "" {
		if o, err := c.head(ctx, loc); err == nil {
			offset = o
		}
	}
	retries := 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if offset < 0 {
			var err error
			if loc, err = c.create(ctx, f, sha); err != nil {
				return err
			}
			c.cacheSet(sha, loc)
			offset = 0
		}
		if offset >= f.Size {
			break
		}
		next, err := c.patch(ctx, loc, f, offset)
		if err == nil {
			offset = next
			progress(offset)
			retries = 0
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err() // cache entry kept so the next run resumes
		}
		var fatal errFatal
		if errors.As(err, &fatal) {
			c.cacheSet(sha, "")
			return fatal.error
		}
		if retries++; retries > c.Retries {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(c.RetryDelay * time.Duration(1<<(retries-1))):
		}
		if o, herr := c.head(ctx, loc); herr == nil {
			offset = o
		}
	}
	if f.Size == 0 {
		// A zero-length upload completes on creation; nothing to PATCH.
		progress(0)
	}
	c.cacheSet(sha, "")
	return nil
}
