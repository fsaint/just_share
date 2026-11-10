package server

import (
	"bytes"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/fsaint/justshare/internal/store"
)

const (
	contentSandboxCSP = "sandbox allow-scripts allow-popups allow-forms"
	contentPDFCSP     = "default-src 'none'; object-src 'self'"
)

// contentHandler serves user bytes on the content host. Every response carries the
// sandbox CSP (opaque origin: no cookies, no storage) except verified PDFs.
func (s *server) contentHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentSandboxCSP)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Robots-Tag", "noindex")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		// Path: /{slug}/{version}/{path...}. Parsed by hand so nothing ever redirects.
		parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 3)
		if len(parts) != 3 || parts[2] == "" {
			http.NotFound(w, r)
			return
		}
		s.contentFile(w, r, parts[0], parts[1], parts[2])
	})
}

func (s *server) contentFile(w http.ResponseWriter, r *http.Request, slug, ver, p string) {
	version, err := strconv.Atoi(ver)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	sh, err := s.st.ShareBySlug(r.Context(), slug)
	if errors.Is(err, store.ErrNotFound) || (err == nil && (sh.CurrentVersion == 0 || sh.PurgedAt != nil)) {
		http.NotFound(w, r)
		return
	} else if err != nil {
		http.Error(w, "error", 500)
		return
	}
	if !s.validTicket(slug, version, r.URL.Query().Get("t")) {
		http.Error(w, "this link must be opened from its share page", http.StatusForbidden)
		return
	}
	if !s.ticketAccess(sh, s.cfg.Now()) {
		http.Error(w, "this share is no longer available", http.StatusGone)
		return
	}
	files, err := s.st.Files(r.Context(), sh.ID, version)
	if err != nil {
		http.Error(w, "error", 500)
		return
	}
	for _, f := range files {
		if f.Path != p {
			continue
		}
		ctype := fileMIME(f)
		if ctype == "application/pdf" {
			head, _ := s.readBlob(f.SHA256, 5)
			if bytes.Equal(head, []byte("%PDF-")) {
				w.Header().Set("Content-Security-Policy", contentPDFCSP)
			} else {
				ctype = "text/plain; charset=utf-8"
			}
		} else if ctype == "text/html" {
			ctype = "text/html; charset=utf-8"
		}
		s.serveBlob(w, r, f, ctype, sh.UpdatedAt)
		return
	}
	http.NotFound(w, r)
}
