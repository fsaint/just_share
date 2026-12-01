package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"html/template"
	"mime"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fsaint/justshare/internal/api"
	"github.com/fsaint/justshare/internal/render"
	"github.com/fsaint/justshare/internal/share"
	"github.com/fsaint/justshare/internal/store"
	"github.com/fsaint/justshare/web"
)

// Limits for collaborative shares. Anyone with the link can write, so everything is bounded.
const (
	maxCollabDoc       = 1 << 20 // bytes of Markdown per save
	maxCommentRunes    = 10000
	maxAuthorRunes     = 60
	maxCollabVersions  = 1000
	maxCollabComments  = 2000
	collabWritesPerMin = 30 // per client IP
)

// collabEligible returns why a share cannot be collaborative, or "" when it can.
func collabEligible(kind share.Kind, files int, viewLimited bool) string {
	switch {
	case kind != share.KindMarkdown || files != 1:
		return "only single-file Markdown shares can be collaborative"
	case viewLimited:
		return "a collaborative share cannot have a view limit"
	}
	return ""
}

func (s *server) routeCollab(m *http.ServeMux) {
	m.HandleFunc("POST /{slug}/edits", s.postEdit)
	m.HandleFunc("POST /{slug}/restore", s.postRestore)
	m.HandleFunc("GET /{slug}/comments", s.getComments)
	m.HandleFunc("POST /{slug}/comments", s.postComment)
	m.HandleFunc("POST /{slug}/comments/{id}/resolve", func(w http.ResponseWriter, r *http.Request) { s.resolveComment(w, r, true) })
	m.HandleFunc("POST /{slug}/comments/{id}/reopen", func(w http.ResponseWriter, r *http.Request) { s.resolveComment(w, r, false) })
	m.HandleFunc("GET /{slug}/versions/{n}/raw", s.versionRaw)
	m.HandleFunc("GET /static/collab.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=300")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Write(web.CollabJS)
	})
}

// collabShare loads {slug} for a public collab route. Reads need a share that is or has been
// collaborative; writes need collab switched on, a JSON body and room in the write limit.
func (s *server) collabShare(w http.ResponseWriter, r *http.Request, write bool) (store.Share, bool) {
	sh, err := s.st.ShareBySlug(r.Context(), r.PathValue("slug"))
	if err == nil && (sh.CollabFloor == nil || sh.CurrentVersion == 0 || (write && !sh.Collab)) {
		err = store.ErrNotFound
	}
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, 404, "not found")
		return sh, false
	} else if err != nil {
		writeErr(w, 500, err.Error())
		return sh, false
	}
	if !store.Active(sh, s.cfg.Now()) {
		writeJSON(w, 410, map[string]string{"status": "expired"})
		return sh, false
	}
	if write {
		// A JSON content type cannot be sent by a cross-site form, and a cross-site fetch with it
		// needs a preflight this server never answers.
		if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
			writeErr(w, http.StatusUnsupportedMediaType, "send application/json")
			return sh, false
		}
		if s.writeLim != nil && !s.writeLim.allow(clientIP(r, s.cfg.TrustCF)) {
			tooMany(w, time.Minute/collabWritesPerMin)
			return sh, false
		}
	}
	return sh, true
}

// decodeLimited decodes a JSON body of at most limit bytes, answering 413 or 400 itself.
func decodeLimited(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(v)
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		writeErr(w, http.StatusRequestEntityTooLarge, "request too large")
	case err != nil:
		writeErr(w, 400, "invalid JSON: "+err.Error())
	}
	return err == nil
}

// cleanAuthor trims a display name; ok is false when it is empty, too long, reserved or has
// control characters.
func cleanAuthor(name string) (string, bool) {
	name = strings.TrimSpace(name)
	// "owner" is how versions published with the token are labelled.
	if n := utf8.RuneCountInString(name); n < 1 || n > maxAuthorRunes || !utf8.ValidString(name) || strings.EqualFold(name, "owner") {
		return "", false
	}
	for _, c := range name {
		if unicode.IsControl(c) {
			return "", false
		}
	}
	return name, true
}

const authorHelp = "a name of 1 to 60 characters is required (not \"owner\")"

// linkEditsHint is the refusal to publish an owner's file over edits it cannot contain.
func linkEditsHint(slug string) string {
	return "this share has edits made from its link that your file does not include. Take them first with `js pull " +
		slug + " FILE`, or publish anyway with --force"
}

// anchorOf identifies a block by its source: what a comment thread is attached to.
func anchorOf(key string) string { return shaOf([]byte(key)) }

func (s *server) postEdit(w http.ResponseWriter, r *http.Request) {
	sh, ok := s.collabShare(w, r, true)
	if !ok {
		return
	}
	var req struct {
		BaseVersion int    `json:"base_version"`
		Author      string `json:"author"`
		Body        string `json:"body"`
	}
	// JSON escaping can inflate a document several times over; the document itself is checked below.
	if !decodeLimited(w, r, &req, 6*maxCollabDoc+4096) {
		return
	}
	author, ok := cleanAuthor(req.Author)
	switch {
	case !ok:
		writeErr(w, 400, authorHelp)
		return
	case len(req.Body) > maxCollabDoc:
		writeErr(w, http.StatusRequestEntityTooLarge, "document too large (1 MB at most)")
		return
	case !utf8.ValidString(req.Body) || strings.TrimSpace(req.Body) == "":
		writeErr(w, 400, "the document is empty or not valid text")
		return
	}
	files, err := s.st.Files(r.Context(), sh.ID, sh.CurrentVersion)
	if err != nil || len(files) != 1 {
		writeErr(w, 500, "share has no single file")
		return
	}
	body := []byte(req.Body)
	s.saveLinkVersion(w, r, sh, req.BaseVersion, author, files[0].SHA256, func() (store.File, error) {
		sum, size, err := s.bl.Put(bytes.NewReader(body))
		return store.File{Path: files[0].Path, MIME: files[0].MIME, SHA256: sum, Size: size}, err
	}, shaOf(body))
}

// saveLinkVersion adds a version saved from the link, whose content hashes to sum and is
// produced by file (which may store a blob). Unchanged content is a no-op. Saves are serialized
// so that one losing the race for base is turned away before it stores anything.
func (s *server) saveLinkVersion(w http.ResponseWriter, r *http.Request, sh store.Share, base int, author, currentSum string,
	file func() (store.File, error), sum string) {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	conflict := func(cur int) {
		writeJSON(w, 409, map[string]any{"error": "someone else saved a newer version", "current_version": cur})
	}
	cur, err := s.st.ShareBySlug(r.Context(), sh.Slug)
	if err != nil {
		writeErr(w, 404, "not found")
		return
	}
	switch {
	case base != cur.CurrentVersion || cur.CurrentVersion != sh.CurrentVersion:
		conflict(cur.CurrentVersion)
		return
	case sum == currentSum:
		writeJSON(w, 200, map[string]int{"version": cur.CurrentVersion})
		return
	case cur.CurrentVersion >= maxCollabVersions:
		writeErr(w, 409, "this share has reached its limit of saved versions")
		return
	}
	f, err := file()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	v, err := s.st.AddLinkVersion(r.Context(), sh.ID, base, []store.File{f}, author)
	if errors.Is(err, store.ErrConflict) {
		conflict(cur.CurrentVersion + 1)
		return
	} else if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 201, map[string]int{"version": v})
}

func (s *server) postRestore(w http.ResponseWriter, r *http.Request) {
	sh, ok := s.collabShare(w, r, true)
	if !ok {
		return
	}
	var req struct {
		Version int    `json:"version"`
		Author  string `json:"author"`
	}
	if !decodeLimited(w, r, &req, 4096) {
		return
	}
	author, ok := cleanAuthor(req.Author)
	if !ok {
		writeErr(w, 400, authorHelp)
		return
	}
	if req.Version < *sh.CollabFloor || req.Version > sh.CurrentVersion {
		writeErr(w, 404, "no such version")
		return
	}
	old, err := s.st.Files(r.Context(), sh.ID, req.Version)
	cur, err2 := s.st.Files(r.Context(), sh.ID, sh.CurrentVersion)
	if err != nil || err2 != nil || len(old) != 1 || len(cur) != 1 {
		writeErr(w, 500, "share has no single file")
		return
	}
	// The restored version points at the old version's stored content: nothing is re-read or copied.
	s.saveLinkVersion(w, r, sh, sh.CurrentVersion, author, cur[0].SHA256, func() (store.File, error) { return old[0], nil }, old[0].SHA256)
}

func (s *server) readVersion(r *http.Request, sh store.Share, v int) ([]byte, store.File, error) {
	files, err := s.st.Files(r.Context(), sh.ID, v)
	if err != nil {
		return nil, store.File{}, err
	}
	if len(files) == 0 {
		return nil, store.File{}, errors.New("version has no file")
	}
	b, err := s.readBlob(files[0].SHA256, maxInlineMarkdown)
	return b, files[0], err
}

// versionRaw downloads one version as a Markdown file.
func (s *server) versionRaw(w http.ResponseWriter, r *http.Request) {
	sh, ok := s.collabShare(w, r, false)
	if !ok {
		return
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < *sh.CollabFloor || n > sh.CurrentVersion {
		writeErr(w, 404, "no such version")
		return
	}
	files, err := s.st.Files(r.Context(), sh.ID, n)
	if err != nil || len(files) == 0 {
		writeErr(w, 404, "no such version")
		return
	}
	name := path.Base(files[0].Path)
	if ext := path.Ext(name); n != sh.CurrentVersion {
		name = strings.TrimSuffix(name, ext) + "-v" + strconv.Itoa(n) + ext
	}
	w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(name))
	w.Header().Set("X-Robots-Tag", "noindex")
	w.Header().Set("Content-Security-Policy", rawSandboxCSP)
	s.serveBlob(w, r, files[0], "text/markdown; charset=utf-8", sh.UpdatedAt)
}

func toAPIComment(c store.Comment) api.Comment {
	return api.Comment{ID: c.ID, ParentID: c.ParentID, Version: c.Version, Author: c.Author, Body: c.Body, Quote: c.Quote,
		Anchor: c.Anchor, CreatedAt: c.CreatedAt, ResolvedAt: c.ResolvedAt, ResolvedBy: c.ResolvedBy}
}

func (s *server) getComments(w http.ResponseWriter, r *http.Request) {
	sh, ok := s.collabShare(w, r, false)
	if !ok {
		return
	}
	cs, err := s.st.Comments(r.Context(), sh.ID)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	out := make([]api.Comment, len(cs))
	for i, c := range cs {
		out[i] = toAPIComment(c)
	}
	writeJSON(w, 200, out)
}

func (s *server) postComment(w http.ResponseWriter, r *http.Request) {
	sh, ok := s.collabShare(w, r, true)
	if !ok {
		return
	}
	var req struct {
		Author   string `json:"author"`
		Body     string `json:"body"`
		Quote    string `json:"quote"`
		ParentID *int64 `json:"parent_id"`
	}
	if !decodeLimited(w, r, &req, 1<<20) {
		return
	}
	author, ok := cleanAuthor(req.Author)
	body := strings.TrimSpace(req.Body)
	quote := render.Key(req.Quote)
	switch n := utf8.RuneCountInString(body); {
	case !ok:
		writeErr(w, 400, authorHelp)
		return
	case n < 1 || n > maxCommentRunes || !utf8.ValidString(body):
		writeErr(w, 400, "a comment of 1 to 10,000 characters is required")
		return
	}
	// A thread attaches to a paragraph of the current text. Only its hash and a short excerpt
	// are kept, so a comment cannot be used to store a copy of the document.
	anchor := ""
	if quote != "" && req.ParentID == nil {
		cur, _, err := s.readVersion(r, sh, sh.CurrentVersion)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		blocks, err := render.Blocks(cur)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		found := false
		for _, b := range blocks {
			found = found || render.Key(b.Source) == quote
		}
		if !found {
			writeErr(w, 409, "that paragraph is not in the current version; reload the page")
			return
		}
		anchor = anchorOf(quote)
	}
	if n, err := s.st.CountComments(r.Context(), sh.ID); err != nil {
		writeErr(w, 500, err.Error())
		return
	} else if n >= maxCollabComments {
		writeErr(w, 409, "this share has reached its limit of comments")
		return
	}
	c, err := s.st.AddComment(r.Context(), sh.ID, store.Comment{ParentID: req.ParentID, Version: sh.CurrentVersion,
		Author: author, Body: body, Anchor: anchor, Quote: snippet(quote), CreatedAt: s.cfg.Now()})
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, 400, "parent_id is not a comment thread of this share")
		return
	} else if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 201, toAPIComment(c))
}

func (s *server) resolveComment(w http.ResponseWriter, r *http.Request, resolve bool) {
	sh, ok := s.collabShare(w, r, true)
	if !ok {
		return
	}
	var req struct {
		Author string `json:"author"`
	}
	if !decodeLimited(w, r, &req, 4096) {
		return
	}
	author, ok := cleanAuthor(req.Author)
	if !ok {
		writeErr(w, 400, authorHelp)
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var at *time.Time
	if resolve {
		now := s.cfg.Now()
		at = &now
	}
	if err := s.st.ResolveComment(r.Context(), sh.ID, id, author, at); errors.Is(err, store.ErrNotFound) {
		writeErr(w, 404, "no such comment thread")
		return
	} else if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]bool{"resolved": resolve})
}

// deleteComment is the owner's moderation: it removes a comment and its replies.
func (s *server) deleteComment(w http.ResponseWriter, r *http.Request) {
	sh, ok := s.ownShare(w, r)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := s.st.DeleteComment(r.Context(), sh.ID, id); errors.Is(err, store.ErrNotFound) {
		writeErr(w, 404, "no such comment")
		return
	} else if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	w.WriteHeader(204)
}

// markSeen records that the owner's copy holds the text of a version (js pull), which lets
// them publish over edits made from the link without force.
func (s *server) markSeen(w http.ResponseWriter, r *http.Request) {
	sh, ok := s.ownShare(w, r)
	if !ok {
		return
	}
	var req struct {
		Version int `json:"version"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if req.Version < 1 || req.Version > sh.CurrentVersion {
		writeErr(w, 400, "no such version")
		return
	}
	if err := s.st.SetOwnerSeen(r.Context(), sh.ID, req.Version); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	s.writeManifest(w, r, 200, sh)
}

// acceptChanges makes the current version the one the Changes view compares against.
func (s *server) acceptChanges(w http.ResponseWriter, r *http.Request) {
	sh, ok := s.ownShare(w, r)
	if !ok {
		return
	}
	if sh.CollabFloor == nil || sh.CurrentVersion == 0 {
		writeErr(w, 400, "not a collaborative share")
		return
	}
	if err := s.st.SetBaseline(r.Context(), sh.ID, &sh.CurrentVersion); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	sh, _ = s.st.ShareBySlug(r.Context(), sh.Slug)
	s.writeManifest(w, r, 200, sh)
}

// baselineVersion is what the Changes view compares the current text with: the version the
// owner accepted, else the owner's latest published version, never below the history floor.
func baselineVersion(sh store.Share, vs []store.Version) int {
	b := 0
	if sh.BaselineVersion != nil {
		b = *sh.BaselineVersion
	} else {
		for _, v := range vs {
			if v.Origin == "owner" {
				b = v.N
			}
		}
	}
	if sh.CollabFloor != nil && b < *sh.CollabFloor {
		b = *sh.CollabFloor
	}
	return b
}

// collabView is what the collab template renders.
type collabView struct {
	Writable       bool // collab is on: show the editor and comment forms, load the script
	Slug           string
	View           string // "final" or "changes"
	Version        int
	From, To       int
	FinalURL       string
	ChangesURL     string
	LastAuthor     string
	LastWhen       string
	Source         string
	Blocks         []collabBlock
	Diff           []render.DiffBlock
	NoChanges      bool
	Versions       []collabVersion
	Open, Resolved []collabThread
}

type collabBlock struct {
	Index   int
	HTML    template.HTML
	Quote   string
	Threads int
	Thread  int64 // first open thread on this block
}

type collabVersion struct {
	N               int
	Who, When       string
	Current         bool
	DiffURL, RawURL string
	Baseline        bool
	ShowDiff, Shown bool
}

type collabComment struct {
	Author, Body, When string
}

type collabThread struct {
	ID         int64
	Root       collabComment
	Replies    []collabComment
	Block      int    // index of the block it is attached to, -1 when that text is gone
	Where      string // label for threads not attached to a block on screen
	Snippet    string
	ResolvedBy string
}

func when(t time.Time) string { return t.UTC().Format("Jan 2 2006, 15:04 UTC") }

func snippet(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 90 {
		return string(r[:90]) + "…"
	}
	return s
}

// collabPage renders the page of a share that is, or has been, collaborative.
func (s *server) collabPage(w http.ResponseWriter, r *http.Request, sh store.Share, p page) {
	fail := func(err error) { http.Error(w, err.Error(), 500) }
	vs, err := s.st.Versions(r.Context(), sh.ID)
	if err != nil {
		fail(err)
		return
	}
	floor, base := *sh.CollabFloor, baselineVersion(sh, vs)
	q := r.URL.Query()
	cv := &collabView{Writable: sh.Collab, Slug: sh.Slug, View: "final", Version: sh.CurrentVersion, From: base, To: sh.CurrentVersion,
		FinalURL: "/" + sh.Slug, ChangesURL: "/" + sh.Slug + "?view=changes"}
	if q.Get("view") == "changes" || q.Has("from") || q.Has("to") {
		cv.View = "changes"
		if v := q.Get("from"); v != "" {
			cv.From, _ = strconv.Atoi(v)
		}
		if v := q.Get("to"); v != "" {
			cv.To, _ = strconv.Atoi(v)
		}
		if cv.From < floor || cv.To > sh.CurrentVersion || cv.From > cv.To {
			s.renderPage(w, 404, "gone", page{Title: "Not found", Slug: sh.Slug, Text: "There is no such version of this share."})
			return
		}
	}
	cur, _, err := s.readVersion(r, sh, sh.CurrentVersion)
	if err != nil {
		fail(err)
		return
	}
	cv.Source = string(cur)

	comments, err := s.st.Comments(r.Context(), sh.ID)
	if err != nil {
		fail(err)
		return
	}
	blockOf := map[string]int{}
	if cv.View == "final" {
		blocks, err := render.Blocks(cur)
		if err != nil {
			fail(err)
			return
		}
		for i, b := range blocks {
			k := render.Key(b.Source)
			if a := anchorOf(k); k != "" {
				if _, seen := blockOf[a]; !seen {
					blockOf[a] = i
				}
			}
			cv.Blocks = append(cv.Blocks, collabBlock{Index: i, HTML: b.HTML, Quote: k})
		}
	} else {
		from, _, err := s.readVersion(r, sh, cv.From)
		if err != nil {
			fail(err)
			return
		}
		to := cur
		if cv.To != sh.CurrentVersion {
			if to, _, err = s.readVersion(r, sh, cv.To); err != nil {
				fail(err)
				return
			}
		}
		if cv.Diff, err = render.Diff(from, to); err != nil {
			fail(err)
			return
		}
		cv.NoChanges = !render.Changed(cv.Diff)
	}

	threads := map[int64]*collabThread{}
	var order []*collabThread
	for _, c := range comments {
		cc := collabComment{Author: c.Author, Body: c.Body, When: when(c.CreatedAt)}
		if c.ParentID != nil {
			if t := threads[*c.ParentID]; t != nil {
				t.Replies = append(t.Replies, cc)
			}
			continue
		}
		t := &collabThread{ID: c.ID, Root: cc, Block: -1, Snippet: c.Quote, ResolvedBy: c.ResolvedBy}
		if c.ResolvedAt != nil && t.ResolvedBy == "" {
			t.ResolvedBy = "someone"
		}
		switch i, found := blockOf[c.Anchor]; {
		case c.Anchor == "":
			t.Where = "On the whole document"
		case found:
			t.Block = i
		case cv.View == "final":
			t.Where = "On earlier text"
		default:
			t.Where = "On this text"
		}
		threads[c.ID] = t
		order = append(order, t)
	}
	// Threads on text that is on screen come first, in document order.
	sort.SliceStable(order, func(a, b int) bool {
		x, y := order[a].Block, order[b].Block
		return x >= 0 && (y < 0 || x < y)
	})
	for _, t := range order {
		if t.ResolvedBy != "" {
			cv.Resolved = append(cv.Resolved, *t)
			continue
		}
		cv.Open = append(cv.Open, *t)
		if t.Block >= 0 {
			b := &cv.Blocks[t.Block]
			if b.Threads++; b.Threads == 1 {
				b.Thread = t.ID
			}
		}
	}

	for i := len(vs) - 1; i >= 0; i-- {
		v := vs[i]
		if v.N < floor {
			break
		}
		who := v.Author
		if v.Origin == "owner" {
			who = "owner"
		}
		row := collabVersion{N: v.N, Who: who, When: when(v.CreatedAt), Current: v.N == sh.CurrentVersion, Baseline: v.N == base,
			RawURL: "/" + sh.Slug + "/versions/" + strconv.Itoa(v.N) + "/raw", ShowDiff: v.N > floor,
			DiffURL: "/" + sh.Slug + "?from=" + strconv.Itoa(v.N-1) + "&to=" + strconv.Itoa(v.N),
			Shown:   cv.View == "changes" && cv.To == v.N && cv.From == v.N-1}
		if row.Current {
			cv.LastAuthor, cv.LastWhen = who, row.When
		}
		cv.Versions = append(cv.Versions, row)
	}
	p.Collab, p.CSS = cv, template.CSS(render.ChromaCSS())
	s.renderPage(w, 200, "collab", p)
}
