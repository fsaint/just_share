package server

import (
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/fsaint/justshare/internal/api"
)

func TestClientIPTrustsCFFromLoopback(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "127.0.0.1:5555"
	r.Header.Set("CF-Connecting-IP", "203.0.113.9")
	if got := clientIP(r, true); got != "203.0.113.9" {
		t.Fatalf("got %q", got)
	}
	if got := clientIP(r, false); got != "127.0.0.1" {
		t.Fatalf("trustCF=false: got %q", got)
	}
}

func TestClientIPIgnoresHeaderFromNonLoopback(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "198.51.100.7:1"
	r.Header.Set("CF-Connecting-IP", "203.0.113.9")
	if got := clientIP(r, true); got != "198.51.100.7" {
		t.Fatalf("got %q", got)
	}
}

func TestRateLimitReturns429(t *testing.T) {
	e := newTestServerWith(t, func(c *Config) { c.Limits = Limits{PerSec: 1, Burst: 3} })
	for i := 1; i <= 4; i++ {
		r := e.do("GET", "/healthz", "", nil)
		readBody(r)
		if i < 4 && r.StatusCode != 200 {
			t.Fatalf("request %d: %s", i, r.Status)
		}
		if i == 4 {
			if r.StatusCode != 429 {
				t.Fatalf("4th request: %s, want 429", r.Status)
			}
			if r.Header.Get("Retry-After") == "" {
				t.Fatal("missing Retry-After")
			}
		}
	}
}

func TestRateLimitAllowsVideoScrubBurst(t *testing.T) {
	e := newTestServerWith(t, func(c *Config) { c.Limits = Limits{} }) // zero → DefaultLimits
	fr := e.publish(api.CreateShareRequest{Kind: "video", Files: []api.FileSpec{{Path: "v.mp4", MIME: "video/mp4"}}}, "fake mp4 bytes")
	for i := 0; i < 60; i++ {
		r := e.do("GET", "/"+fr.Manifest.Slug+"/raw", "", nil, "Range", "bytes="+strconv.Itoa(i%10)+"-")
		readBody(r)
		if r.StatusCode == 429 {
			t.Fatalf("request %d rate limited", i)
		}
	}
}

func TestAuthFailuresLimited(t *testing.T) {
	e := newTestServerWith(t, func(c *Config) { c.Limits = Limits{}; c.TrustCF = true })
	for i := 1; i <= 10; i++ {
		r := e.do("GET", "/v1/shares", "js_wrongwrongwrong", nil, "CF-Connecting-IP", "203.0.113.5")
		readBody(r)
		if r.StatusCode != 401 {
			t.Fatalf("bad token %d: %s, want 401", i, r.Status)
		}
	}
	r := e.do("GET", "/v1/shares", "js_wrongwrongwrong", nil, "CF-Connecting-IP", "203.0.113.5")
	readBody(r)
	if r.StatusCode != 429 {
		t.Fatalf("11th bad token: %s, want 429", r.Status)
	}
	r = e.do("GET", "/v1/shares", e.token, nil, "CF-Connecting-IP", "203.0.113.5")
	readBody(r)
	if r.StatusCode != 429 {
		t.Fatalf("valid token from locked-out IP: %s, want 429", r.Status)
	}
	r = e.do("GET", "/v1/shares", e.token, nil, "CF-Connecting-IP", "203.0.113.6")
	readBody(r)
	if r.StatusCode != 200 {
		t.Fatalf("valid token from other IP: %s, want 200", r.Status)
	}
}
