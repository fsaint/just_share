package server

import (
	"context"
	"strconv"
	"testing"

	"github.com/fsaint/justshare/internal/api"
	"github.com/fsaint/justshare/internal/share"
)

func htmlReq() api.CreateShareRequest {
	return api.CreateShareRequest{Kind: share.KindHTML, Title: "r", Files: []api.FileSpec{{Path: "r.html", MIME: "text/html"}}}
}

func TestCreateRequiresToken(t *testing.T) {
	e := newTestServer(t)
	if r := e.do("POST", "/v1/shares", "", htmlReq()); r.StatusCode != 401 {
		t.Fatal(r.Status)
	}
	if r := e.do("POST", "/v1/shares", "js_bogus", htmlReq()); r.StatusCode != 401 {
		t.Fatal(r.Status)
	}
	ro, _, _ := e.st.CreateToken(context.Background(), 1, "ro", []string{"shares:read"})
	if r := e.do("POST", "/v1/shares", ro, htmlReq()); r.StatusCode != 403 {
		t.Fatal(r.Status)
	}
	if r := e.do("POST", "/v1/uploads/", ro, nil, "Tus-Resumable", "1.0.0", "Upload-Length", "5"); r.StatusCode != 403 {
		t.Fatal("tus with read-only token:", r.Status)
	}
}

func TestCreateUploadFinalize(t *testing.T) {
	e := newTestServer(t)
	fr := e.publish(htmlReq(), "<h1>hi</h1>")
	if fr.URL != e.ts.URL+"/"+fr.Manifest.Slug || fr.Manifest.Version != 1 || fr.Manifest.Kind != share.KindHTML {
		t.Fatal(fr)
	}
	if !e.bl.Has(sha("<h1>hi</h1>")) {
		t.Fatal("blob missing")
	}
}

func TestCreateReturnsURLBeforeUpload(t *testing.T) {
	e := newTestServer(t)
	req := htmlReq()
	req.Files[0].SHA256, req.Files[0].Size = sha("x"), 1
	cr := decode[api.CreateShareResponse](t, e.do("POST", "/v1/shares", e.token, req))
	if cr.URL != e.ts.URL+"/"+cr.Slug {
		t.Fatal(cr.URL)
	}
}

func TestDedupExists(t *testing.T) {
	e := newTestServer(t)
	e.publish(htmlReq(), "same")
	req := htmlReq()
	req.Files[0].SHA256, req.Files[0].Size = sha("same"), 4
	cr := decode[api.CreateShareResponse](t, e.do("POST", "/v1/shares", e.token, req))
	if !cr.Uploads[0].Exists {
		t.Fatal("expected exists")
	}
	if r := e.do("POST", "/v1/shares/"+cr.Slug+"/finalize", e.token, nil); r.StatusCode != 200 {
		t.Fatal(r.Status)
	}
}

func TestFinalizeMissingBlob(t *testing.T) {
	e := newTestServer(t)
	req := htmlReq()
	req.Files[0].SHA256, req.Files[0].Size = sha("never uploaded"), 14
	cr := decode[api.CreateShareResponse](t, e.do("POST", "/v1/shares", e.token, req))
	if r := e.do("POST", "/v1/shares/"+cr.Slug+"/finalize", e.token, nil); r.StatusCode != 409 {
		t.Fatal(r.Status)
	}
	// Unfinalized shares report "uploading" (paste-before-upload decision), never content.
	if r := e.do("GET", "/"+cr.Slug+".json", "", nil); r.StatusCode != 202 {
		t.Fatal("unfinalized share status:", r.Status)
	}
}

func TestUploadSHAMismatch(t *testing.T) {
	e := newTestServer(t)
	loc := e.tusCreate(sha("expected"), 5)
	r := e.tusPatch(loc, 0, []byte("other"))
	if r.StatusCode/100 == 2 {
		t.Fatal("mismatch accepted:", r.Status)
	}
	if e.bl.Has(sha("other")) {
		t.Fatal("mismatched bytes stored")
	}
}

func TestTusRejectsMissingSHA(t *testing.T) {
	e := newTestServer(t)
	r := e.do("POST", "/v1/uploads/", e.token, nil, "Tus-Resumable", "1.0.0", "Upload-Length", "5")
	if r.StatusCode != 400 {
		t.Fatal(r.Status)
	}
}

func TestTusResume(t *testing.T) {
	e := newTestServer(t)
	content := "0123456789abcdefghij"
	loc := e.tusCreate(sha(content), len(content))
	if r := e.tusPatch(loc, 0, []byte(content[:10])); r.StatusCode != 204 {
		t.Fatal(r.Status)
	}
	h := e.do("HEAD", loc, e.token, nil, "Tus-Resumable", "1.0.0")
	if h.Header.Get("Upload-Offset") != "10" {
		t.Fatal("offset", h.Header.Get("Upload-Offset"))
	}
	if r := e.tusPatch(loc, 10, []byte(content[10:])); r.StatusCode != 204 {
		t.Fatal(r.Status)
	}
	if !e.bl.Has(sha(content)) {
		t.Fatal("blob missing after resume")
	}
}

func TestRejectsBadPath(t *testing.T) {
	e := newTestServer(t)
	req := htmlReq()
	req.Files[0].Path, req.Files[0].SHA256 = "../x", sha("x")
	if r := e.do("POST", "/v1/shares", e.token, req); r.StatusCode != 400 {
		t.Fatal(r.Status)
	}
	req.Files[0].Path, req.Files[0].SHA256 = "x", "not-a-sha"
	if r := e.do("POST", "/v1/shares", e.token, req); r.StatusCode != 400 {
		t.Fatal(r.Status)
	}
}

func TestCustomSlugConflict(t *testing.T) {
	e := newTestServer(t)
	req := htmlReq()
	req.Slug = "q3-report"
	e.publish(req, "a")
	req = htmlReq()
	req.Slug = "q3-report"
	req.Files[0].SHA256, req.Files[0].Size = sha("a"), 1
	if r := e.do("POST", "/v1/shares", e.token, req); r.StatusCode != 409 {
		t.Fatal(r.Status)
	}
	req.Slug = "Bad Slug"
	if r := e.do("POST", "/v1/shares", e.token, req); r.StatusCode != 400 {
		t.Fatal(r.Status)
	}
}

func TestNewVersionSameURL(t *testing.T) {
	e := newTestServer(t)
	first := e.publish(htmlReq(), "v1")
	slug := first.Manifest.Slug
	req := htmlReq()
	req.Files[0].SHA256, req.Files[0].Size = sha("v2"), 2
	cr := decode[api.CreateShareResponse](t, e.do("POST", "/v1/shares/"+slug+"/versions", e.token, req))
	if cr.Slug != slug {
		t.Fatal(cr.Slug)
	}
	loc := e.tusCreate(sha("v2"), 2)
	e.tusPatch(loc, 0, []byte("v2"))
	fr := decode[api.FinalizeResponse](t, e.do("POST", "/v1/shares/"+slug+"/finalize", e.token, nil))
	if fr.Manifest.Version != 2 || fr.URL != first.URL || fr.Manifest.Files[0].SHA256 != sha("v2") {
		t.Fatal(fr)
	}
}

func TestPatchExpireRevive(t *testing.T) {
	e := newTestServer(t)
	slug := e.publish(htmlReq(), "x").Manifest.Slug
	ttl := "1h"
	m := decode[api.Manifest](t, e.do("PATCH", "/v1/shares/"+slug, e.token, api.UpdateShareRequest{TTL: &ttl}))
	if m.ExpiresAt == nil {
		t.Fatal("expires_at not set")
	}
	clear := ""
	m = decode[api.Manifest](t, e.do("PATCH", "/v1/shares/"+slug, e.token, api.UpdateShareRequest{TTL: &clear}))
	if m.ExpiresAt != nil {
		t.Fatal("expires_at not cleared")
	}
	if m = decode[api.Manifest](t, e.do("POST", "/v1/shares/"+slug+"/expire", e.token, nil)); m.Status != "expired" {
		t.Fatal(m.Status)
	}
	if m = decode[api.Manifest](t, e.do("POST", "/v1/shares/"+slug+"/revive", e.token, nil)); m.Status != "active" {
		t.Fatal(m.Status)
	}
	if r := e.do("DELETE", "/v1/shares/"+slug, e.token, nil); r.StatusCode != 204 {
		t.Fatal(r.Status)
	}
	if r := e.do("GET", "/v1/shares/"+slug, e.token, nil); r.StatusCode != 404 {
		t.Fatal(r.Status)
	}
}

func TestListStatusFilter(t *testing.T) {
	e := newTestServer(t)
	a := e.publish(htmlReq(), "a").Manifest.Slug
	e.publish(htmlReq(), "b")
	e.do("POST", "/v1/shares/"+a+"/expire", e.token, nil)
	list := decode[[]api.Manifest](t, e.do("GET", "/v1/shares?status=expired", e.token, nil))
	if len(list) != 1 || list[0].Slug != a {
		t.Fatal(list)
	}
	all := decode[[]api.Manifest](t, e.do("GET", "/v1/shares?limit="+strconv.Itoa(10), e.token, nil))
	if len(all) != 2 {
		t.Fatal(len(all))
	}
}
