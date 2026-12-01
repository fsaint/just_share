package server

import (
	"errors"
	"html/template"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/fsaint/justshare/internal/api"
	"github.com/fsaint/justshare/internal/render"
	"github.com/fsaint/justshare/internal/share"
	"github.com/fsaint/justshare/internal/store"
	"github.com/fsaint/justshare/web"
)

const (
	maxInlineMarkdown = 5 << 20
	maxInlineText     = 2 << 20
)

func (s *server) routePublic(m *http.ServeMux) {
	m.HandleFunc("GET /{slug}", s.viewer)
	m.HandleFunc("GET /{slug}/raw", s.raw)
	m.HandleFunc("GET /{slug}/thumb.jpg", s.thumb)
	m.HandleFunc("GET /{slug}/raw/{path...}", s.raw)
	s.routeCollab(m)
	m.HandleFunc("GET /static/viewer.css", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Write(web.ViewerCSS)
	})
}

type page struct {
	Title, Slug, Kind      string
	V                      string // asset version for cache busting
	ManifestPath, AssetURL string
	DownloadURL, FileName  string
	MIME, Size             string
	IsPDF                  bool
	HTML                   template.HTML
	CSS                    template.CSS
	Text                   string
	OGImage, OGDescription string
	CanonicalURL           string
	Collab                 *collabView // set on shares that are, or have been, collaborative
}

func (s *server) renderPage(w http.ResponseWriter, code int, name string, p page) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	// Never in a shared cache: pages carry per-view tickets, and the video player lives on a .mp4
	// URL that Cloudflare caches by extension while ignoring Vary.
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	scripts := ""
	if p.Collab != nil && p.Collab.Writable {
		// The only pages that run a script: one same-origin file that posts edits and comments.
		scripts = "script-src 'self'; connect-src 'self'; "
	}
	h.Set("Content-Security-Policy", "default-src 'none'; "+scripts+"style-src 'self' 'unsafe-inline'; img-src * data:; media-src 'self'; frame-src "+s.cfg.ContentBase+"; base-uri 'none'; form-action 'none'")
	if p.Slug != "" {
		h.Set("Link", `</`+p.Slug+`.json>; rel="alternate"; type="application/json"`)
		p.ManifestPath = "/" + p.Slug + ".json"
	}
	p.V = web.AssetV
	w.WriteHeader(code)
	if err := web.Templates[name].ExecuteTemplate(w, "layout", p); err != nil {
		io.WriteString(w, "<!-- template error -->")
	}
}

func isAgent(r *http.Request) bool { return !strings.Contains(r.UserAgent(), "Mozilla") }

func (s *server) viewer(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if base, ok := strings.CutSuffix(slug, ".json"); ok {
		s.publicManifest(w, r, base)
		return
	}
	if strings.Contains(r.Header.Get("Accept"), "application/json") {
		s.publicManifest(w, r, slug)
		return
	}
	sh, err := s.st.ShareBySlug(r.Context(), slug)
	if errors.Is(err, store.ErrNotFound) {
		s.renderPage(w, 404, "gone", page{Title: "Not found", Text: "There is no share at this link."})
		return
	} else if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	if sh.CurrentVersion == 0 {
		s.renderPage(w, 200, "uploading", page{Title: "Uploading…", Slug: slug})
		return
	}
	// HEAD and link-preview bots on view-limited shares must not burn a view.
	if r.Method == http.MethodHead || (sh.MaxViews != nil && isPreviewBot(r)) {
		if !store.Active(sh, s.cfg.Now()) {
			s.renderPage(w, 410, "gone", page{Title: "Expired", Slug: slug, Text: "This share is no longer available."})
			return
		}
		pv := page{Title: sh.Title, Slug: slug, CanonicalURL: s.cfg.Base + "/" + slug}
		if files, err := s.st.Files(r.Context(), sh.ID, sh.CurrentVersion); err == nil && len(files) > 0 {
			pv.OGDescription = ogDescription(sh.Kind, files[0])
			if thumbEligible(sh, files[0], s.cfg.Now()) {
				pv.OGImage = s.thumbURL(slug)
			}
		}
		s.renderPage(w, 200, "preview", pv)
		return
	}
	sh, err = s.st.ConsumeView(r.Context(), slug, isAgent(r), r.Referer(), s.cfg.Now())
	if errors.Is(err, store.ErrGone) {
		s.renderPage(w, 410, "gone", page{Title: "Expired", Slug: slug, Text: "This share is no longer available."})
		return
	} else if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	files, err := s.st.Files(r.Context(), sh.ID, sh.CurrentVersion)
	if err != nil || len(files) == 0 {
		http.Error(w, "share has no files", 500)
		return
	}
	f := files[0]
	t := s.ticket(sh.Slug, sh.CurrentVersion)
	p := page{Title: sh.Title, Slug: sh.Slug, Kind: string(sh.Kind), FileName: path.Base(f.Path), MIME: f.MIME, Size: humanSize(f.Size),
		AssetURL:    s.cfg.Base + "/" + sh.Slug + "/raw/" + api.EscapePath(f.Path) + "?t=" + url.QueryEscape(t),
		DownloadURL: s.cfg.Base + "/" + sh.Slug + "/raw/" + api.EscapePath(f.Path) + "?dl=1&t=" + url.QueryEscape(t)}
	if p.Title == "" {
		p.Title = p.FileName
	}
	p.CanonicalURL, p.OGDescription = s.cfg.Base+"/"+sh.Slug, ogDescription(sh.Kind, f)
	if thumbEligible(sh, f, s.cfg.Now()) {
		p.OGImage = s.thumbURL(sh.Slug)
	}
	contentURL := s.cfg.ContentBase + "/" + sh.Slug + "/" + itoa(sh.CurrentVersion) + "/" + api.EscapePath(f.Path) + "?t=" + url.QueryEscape(t)
	switch sh.Kind {
	case share.KindHTML, share.KindBundle:
		p.AssetURL = contentURL
		s.renderPage(w, 200, "html", p)
	case share.KindMarkdown:
		if sh.CollabFloor != nil {
			s.collabPage(w, r, sh, p)
			return
		}
		b, err := s.readBlob(f.SHA256, maxInlineMarkdown)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		h, err := render.Markdown(b)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		p.HTML, p.CSS = h, template.CSS(render.ChromaCSS())
		s.renderPage(w, 200, "markdown", p)
	case share.KindText:
		b, err := s.readBlob(f.SHA256, maxInlineText)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		p.Text = string(b)
		s.renderPage(w, 200, "text", p)
	case share.KindImage:
		s.renderPage(w, 200, "image", p)
	case share.KindVideo:
		s.renderPage(w, 200, "video", p)
	case share.KindDocument:
		if fileMIME(f) == "application/pdf" {
			p.IsPDF, p.AssetURL = true, contentURL
		}
		s.renderPage(w, 200, "document", p)
	default:
		s.renderPage(w, 200, "file", p)
	}
}

func (s *server) publicManifest(w http.ResponseWriter, r *http.Request, slug string) {
	sh, err := s.st.ShareBySlug(r.Context(), slug)
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, 404, api.ErrorResponse{Error: "share not found", Status: "not_found"})
		return
	} else if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	switch {
	case sh.CurrentVersion == 0:
		writeJSON(w, 202, map[string]string{"status": "uploading"})
	case !store.Active(sh, s.cfg.Now()):
		writeJSON(w, 410, map[string]string{"status": "expired"})
	default:
		s.writeManifest(w, r, 200, sh)
	}
}

// activeDoc reports MIME types a browser would execute as a document; they are only served from the content host.
func activeDoc(m string) bool {
	mt, _, err := mime.ParseMediaType(m)
	if err != nil {
		return true // unparseable: browsers may still sniff it as HTML
	}
	switch {
	case mt == "text/html", mt == "application/xhtml+xml", mt == "image/svg+xml",
		strings.HasSuffix(mt, "/xml"), strings.HasSuffix(mt, "+xml"), strings.HasPrefix(mt, "text/xsl"):
		return true
	}
	return false
}

// fileMIME returns the declared MIME type, falling back to the extension, then octet-stream.
func fileMIME(f store.File) string {
	if f.MIME != "" {
		return f.MIME
	}
	if m := mime.TypeByExtension(path.Ext(f.Path)); m != "" {
		return m
	}
	return "application/octet-stream"
}

func (s *server) raw(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	sh, err := s.st.ShareBySlug(r.Context(), slug)
	if errors.Is(err, store.ErrNotFound) || (err == nil && sh.CurrentVersion == 0) {
		writeErr(w, 404, "share not found")
		return
	} else if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	files, err := s.st.Files(r.Context(), sh.ID, sh.CurrentVersion)
	if err != nil || len(files) == 0 {
		writeErr(w, 404, "no files")
		return
	}
	f, ok := files[0], true
	if p := r.PathValue("path"); p != "" {
		ok = false
		for _, c := range files {
			if c.Path == p {
				f, ok = c, true
			}
		}
	}
	if !ok {
		writeErr(w, 404, "file not found")
		return
	}
	now := s.cfg.Now()
	tk := r.URL.Query().Get("t")
	ticketed := s.validTicket(sh.Slug, sh.CurrentVersion, tk)
	switch {
	case ticketed:
		// A ticket from a viewer page that already consumed its view (covers <video> seeking).
		if !s.ticketAccess(sh, now) {
			writeJSON(w, 410, map[string]string{"status": "expired"})
			return
		}
	case r.Method == http.MethodHead:
		// HEAD never counts as a view (link unfurlers probe with it).
		if !store.Active(sh, now) {
			writeJSON(w, 410, map[string]string{"status": "expired"})
			return
		}
	default:
		if _, err := s.st.ConsumeView(r.Context(), slug, isAgent(r), r.Referer(), now); errors.Is(err, store.ErrGone) {
			writeJSON(w, 410, map[string]string{"status": "expired"})
			return
		} else if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	}
	if activeDoc(fileMIME(f)) {
		if !ticketed {
			tk = s.ticket(sh.Slug, sh.CurrentVersion) // a view was just consumed; never renew an existing ticket
		}
		u := s.cfg.ContentBase + "/" + sh.Slug + "/" + itoa(sh.CurrentVersion) + "/" + api.EscapePath(f.Path) + "?t=" + url.QueryEscape(tk)
		http.Redirect(w, r, u, http.StatusFound)
		return
	}
	ctype := fileMIME(f)
	q := r.URL.Query()
	download := q.Get("dl") == "1" || q.Get("download") == "1"
	if strings.HasPrefix(ctype, "video/") {
		w.Header().Add("Vary", "Sec-Fetch-Dest")
		// A browser opening the link itself gets a phone-sized player; media elements, curl and
		// unfurlers (any other Sec-Fetch-Dest, or none) get the bytes.
		if !download && r.Method == http.MethodGet && r.Header.Get("Sec-Fetch-Dest") == "document" {
			if !ticketed {
				tk = s.ticket(sh.Slug, sh.CurrentVersion) // the view was just consumed above
			}
			s.player(w, sh, f, tk)
			return
		}
	}
	disp := "inline"
	if download {
		disp = "attachment"
	}
	w.Header().Set("Content-Disposition", disp+"; filename*=UTF-8''"+url.PathEscape(path.Base(f.Path)))
	w.Header().Set("X-Robots-Tag", "noindex")
	w.Header().Set("Content-Security-Policy", rawSandboxCSP)
	if ctype == "application/pdf" {
		if head, _ := s.readBlob(f.SHA256, 5); string(head) == "%PDF-" {
			w.Header().Set("Content-Security-Policy", contentPDFCSP)
		} else {
			ctype = "application/octet-stream"
		}
	}
	s.serveBlob(w, r, f, ctype, sh.UpdatedAt)
}

// player renders the video page for a raw video URL opened in a browser. The <video> src is the
// same raw URL with a ticket, so loading and seeking never consume further views.
func (s *server) player(w http.ResponseWriter, sh store.Share, f store.File, tk string) {
	raw := s.cfg.Base + "/" + sh.Slug + "/raw/" + api.EscapePath(f.Path)
	p := page{Title: sh.Title, Slug: sh.Slug, Kind: string(share.KindVideo), FileName: path.Base(f.Path), MIME: f.MIME,
		Size: humanSize(f.Size), AssetURL: raw + "?t=" + url.QueryEscape(tk), DownloadURL: raw + "?download=1&t=" + url.QueryEscape(tk),
		CanonicalURL: s.cfg.Base + "/" + sh.Slug, OGDescription: ogDescription(sh.Kind, f)}
	if p.Title == "" {
		p.Title = p.FileName
	}
	s.renderPage(w, 200, "video", p)
}

// rawSandboxCSP neutralizes anything opened directly from a main-host raw URL.
const rawSandboxCSP = "sandbox; default-src 'none'; img-src 'self' data:; media-src 'self'; style-src 'unsafe-inline'"

// ticketAccess: a valid ticket works while the share is active, or briefly after it ran out of
// views (so a burn-after-read page can finish loading). Never after TTL/manual expiry or delete.
func (s *server) ticketAccess(sh store.Share, now time.Time) bool {
	if store.Active(sh, now) {
		return true
	}
	viewsUsed := sh.MaxViews != nil && sh.ViewCount >= *sh.MaxViews
	recently := sh.ExpiredAt != nil && now.Sub(*sh.ExpiredAt) < ticketTTL
	notTimedOut := sh.ExpiresAt == nil || sh.ExpiresAt.After(now)
	return viewsUsed && recently && notTimedOut && sh.DeletedAt == nil
}

var previewBotRe = regexp.MustCompile(`(?i)(slackbot|slack-imgproxy|facebookexternalhit|facebookcatalog|whatsapp|twitterbot|telegrambot|discordbot|linkedinbot|skypeuripreview|pinterest|redditbot|embedly|iframely|googlebot|bingbot|applebot|mastodon|vkshare|bitlybot|outlook|teams|preview)`)

// isPreviewBot reports link-unfurling crawlers that fetch a URL when it is pasted.
func isPreviewBot(r *http.Request) bool { return previewBotRe.MatchString(r.UserAgent()) }

func (s *server) serveBlob(w http.ResponseWriter, r *http.Request, f store.File, ctype string, mod time.Time) {
	fh, err := s.bl.Open(f.SHA256)
	if err != nil {
		writeErr(w, 404, "content missing")
		return
	}
	defer fh.Close()
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=300")
	http.ServeContent(w, r, "", mod, fh)
}

func (s *server) readBlob(sha string, max int64) ([]byte, error) {
	fh, err := s.bl.Open(sha)
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	return io.ReadAll(io.LimitReader(fh, max))
}
