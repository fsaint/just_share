// Package server is jsd's HTTP layer: API, tus uploads, public viewer and the content host.
package server

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"path/filepath"
	"sync"
	"time"

	"github.com/fsaint/justshare/internal/api"
	"github.com/fsaint/justshare/internal/blob"
	"github.com/fsaint/justshare/internal/store"
)

// Config configures the server.
type Config struct {
	Base        string // public main URL, e.g. https://js.btv.pw
	ContentBase string // public content URL, e.g. https://jsu.btv.pw
	DataDir     string
	MaxFile     int64
	Now         func() time.Time
	Secret      []byte // HMAC key for viewer tickets; random if empty
	TrustCF     bool   // trust CF-Connecting-IP from loopback peers (cloudflared on the same box)
	Limits      Limits // per-IP rate limits; zero → DefaultLimits
}

type server struct {
	cfg         Config
	st          *store.Store
	bl          *blob.Store
	contentHost string
	main        *http.ServeMux
	content     http.Handler
	reqLim      *ipLimiter // nil when limiting is disabled
	authLim     *ipLimiter
	writeLim    *ipLimiter // edits and comments from share links
	saveMu      sync.Mutex // one save from a link at a time: a losing save must not leave a blob behind
}

// New builds the jsd handler. Requests whose Host matches ContentBase get the content handler.
func New(cfg Config, st *store.Store, bl *blob.Store) (http.Handler, error) {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if len(cfg.Secret) == 0 {
		cfg.Secret = make([]byte, 32)
		if _, err := rand.Read(cfg.Secret); err != nil {
			return nil, err
		}
	}
	if cfg.MaxFile <= 0 {
		cfg.MaxFile = 5 << 30
	}
	cu, err := url.Parse(cfg.ContentBase)
	if err != nil || cu.Host == "" {
		return nil, errors.New("invalid content base URL")
	}
	s := &server{cfg: cfg, st: st, bl: bl, contentHost: cu.Host, main: http.NewServeMux()}
	s.setupLimits()
	tus, err := s.tusHandler(filepath.Join(cfg.DataDir, "uploads"))
	if err != nil {
		return nil, err
	}
	m := s.main
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	m.Handle("/v1/uploads/", s.auth("shares:write", tusIDGuard(http.StripPrefix("/v1/uploads/", tus))))
	m.Handle("POST /v1/shares", s.authF("shares:write", s.createShare))
	m.Handle("GET /v1/shares", s.authF("shares:read", s.listShares))
	m.Handle("GET /v1/shares/{slug}", s.authF("shares:read", s.getShare))
	m.Handle("PATCH /v1/shares/{slug}", s.authF("shares:write", s.patchShare))
	m.Handle("DELETE /v1/shares/{slug}", s.authF("shares:write", s.deleteShare))
	m.Handle("POST /v1/shares/{slug}/versions", s.authF("shares:write", s.newVersion))
	m.Handle("POST /v1/shares/{slug}/finalize", s.authF("shares:write", s.finalize))
	m.Handle("POST /v1/shares/{slug}/expire", s.authF("shares:write", s.expireShare))
	m.Handle("POST /v1/shares/{slug}/revive", s.authF("shares:write", s.reviveShare))
	m.Handle("POST /v1/shares/{slug}/accept", s.authF("shares:write", s.acceptChanges))
	m.Handle("POST /v1/shares/{slug}/seen", s.authF("shares:write", s.markSeen))
	m.Handle("DELETE /v1/shares/{slug}/comments/{id}", s.authF("shares:write", s.deleteComment))
	s.routePublic(m)
	s.content = s.contentHandler()
	return s, nil
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.reqLim != nil && !s.reqLim.allow(clientIP(r, s.cfg.TrustCF)) {
		tooMany(w, time.Duration(float64(time.Second)/s.cfg.Limits.PerSec))
		return
	}
	if r.Host == s.contentHost {
		s.content.ServeHTTP(w, r)
		return
	}
	s.main.ServeHTTP(w, r)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, api.ErrorResponse{Error: msg})
}
