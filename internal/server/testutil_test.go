package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/fsaint/justshare/internal/api"
	"github.com/fsaint/justshare/internal/blob"
	"github.com/fsaint/justshare/internal/store"
)

const contentHost = "content.test"

type testEnv struct {
	t       *testing.T
	ts      *httptest.Server
	st      *store.Store
	bl      *blob.Store
	token   string
	now     time.Time
	dataDir string
}

func newTestServer(t *testing.T) *testEnv { t.Helper(); return newTestServerWith(t, nil) }

// newTestServerWith lets a test adjust the Config (rate limiting is off unless mod sets Limits).
func newTestServerWith(t *testing.T, mod func(*Config)) *testEnv {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "js.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	bl, _ := blob.New(filepath.Join(dir, "blobs"))
	env := &testEnv{t: t, st: st, bl: bl, now: time.Now(), dataDir: dir}
	var h http.Handler
	env.ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.ServeHTTP(w, r) }))
	t.Cleanup(env.ts.Close)
	cfg := Config{Base: env.ts.URL, ContentBase: "http://" + contentHost, DataDir: dir, MaxFile: 1 << 30,
		Now: func() time.Time { return env.now }, Limits: Limits{PerSec: -1}}
	if mod != nil {
		mod(&cfg)
	}
	h, err = New(cfg, st, bl)
	if err != nil {
		t.Fatal(err)
	}
	env.token, _, _ = st.CreateToken(context.Background(), 1, "test", []string{"shares:read", "shares:write", "comments:write"})
	return env
}

func sha(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

// do sends a request to the main host. body may be nil, []byte or any (JSON-encoded).
func (e *testEnv) do(method, path, token string, body any, hdr ...string) *http.Response {
	e.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		rd = bytes.NewReader(b)
	default:
		j, _ := json.Marshal(b)
		rd = bytes.NewReader(j)
	}
	req, _ := http.NewRequest(method, e.ts.URL+path, rd)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		if hdr[i] == "Host" {
			req.Host = hdr[i+1]
		} else {
			req.Header.Set(hdr[i], hdr[i+1])
		}
	}
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	return resp
}

func decode[T any](t *testing.T, r *http.Response) T {
	t.Helper()
	defer r.Body.Close()
	var v T
	b, _ := io.ReadAll(r.Body)
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("decode %s: %v: %s", r.Status, err, b)
	}
	return v
}

func readBody(r *http.Response) string {
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return string(b)
}

// tusCreate creates a tus upload and returns its path (relative to the server).
func (e *testEnv) tusCreate(shaHex string, size int) string {
	e.t.Helper()
	r := e.do("POST", "/v1/uploads/", e.token, nil, "Tus-Resumable", "1.0.0", "Upload-Length", strconv.Itoa(size),
		"Upload-Metadata", "sha256 "+base64.StdEncoding.EncodeToString([]byte(shaHex)))
	readBody(r)
	if r.StatusCode != 201 {
		e.t.Fatalf("tus create: %s", r.Status)
	}
	loc := r.Header.Get("Location")
	if u := e.ts.URL; len(loc) > len(u) && loc[:len(u)] == u {
		loc = loc[len(u):]
	}
	return loc
}

func (e *testEnv) tusPatch(loc string, offset int, data []byte) *http.Response {
	return e.do("PATCH", loc, e.token, data, "Tus-Resumable", "1.0.0", "Upload-Offset", strconv.Itoa(offset), "Content-Type", "application/offset+octet-stream")
}

// publish creates, uploads and finalizes a single-file share.
func (e *testEnv) publish(req api.CreateShareRequest, content string) api.FinalizeResponse {
	e.t.Helper()
	if len(req.Files) == 0 {
		req.Files = []api.FileSpec{{Path: "file", Size: int64(len(content))}}
	}
	req.Files[0].SHA256 = sha(content)
	req.Files[0].Size = int64(len(content))
	r := e.do("POST", "/v1/shares", e.token, req)
	if r.StatusCode != 201 {
		e.t.Fatalf("create: %s %s", r.Status, readBody(r))
	}
	cr := decode[api.CreateShareResponse](e.t, r)
	if !cr.Uploads[0].Exists {
		loc := e.tusCreate(sha(content), len(content))
		if p := e.tusPatch(loc, 0, []byte(content)); p.StatusCode != 204 {
			e.t.Fatalf("patch: %s %s", p.Status, readBody(p))
		}
	}
	f := e.do("POST", "/v1/shares/"+cr.Slug+"/finalize", e.token, nil)
	if f.StatusCode != 200 {
		e.t.Fatalf("finalize: %s %s", f.Status, readBody(f))
	}
	return decode[api.FinalizeResponse](e.t, f)
}
