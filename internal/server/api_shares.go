package server

import (
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"strconv"
	"time"

	"github.com/fsaint/justshare/internal/api"
	"github.com/fsaint/justshare/internal/blob"
	"github.com/fsaint/justshare/internal/share"
	"github.com/fsaint/justshare/internal/store"
)

func (s *server) manifest(r *http.Request, sh store.Share) (api.Manifest, error) {
	files, err := s.st.Files(r.Context(), sh.ID, sh.CurrentVersion)
	if err != nil {
		return api.Manifest{}, err
	}
	m := api.BuildManifest(s.cfg.Base, sh, files, s.cfg.Now())
	if len(files) > 0 && thumbEligible(sh, files[0], s.cfg.Now()) {
		u := s.thumbURL(sh.Slug)
		m.Media.ThumbnailURL = &u
	}
	return m, nil
}

func (s *server) writeManifest(w http.ResponseWriter, r *http.Request, code int, sh store.Share) {
	m, err := s.manifest(r, sh)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, code, m)
}

// validateFiles normalizes paths and checks shas/sizes.
func (s *server) validateFiles(specs []api.FileSpec) ([]store.File, []api.UploadTarget, error) {
	if len(specs) == 0 {
		return nil, nil, errors.New("at least one file is required")
	}
	seen := map[string]bool{}
	var files []store.File
	var ups []api.UploadTarget
	for _, f := range specs {
		p, err := api.CleanPath(f.Path)
		if err != nil {
			return nil, nil, errors.New("invalid path " + strconv.Quote(f.Path))
		}
		if seen[p] {
			return nil, nil, errors.New("duplicate path " + strconv.Quote(p))
		}
		seen[p] = true
		if !blob.ValidSHA(f.SHA256) {
			return nil, nil, errors.New("invalid sha256 for " + p)
		}
		if f.Size < 0 || f.Size > s.cfg.MaxFile {
			return nil, nil, errors.New("file too large: " + p)
		}
		files = append(files, store.File{Path: p, MIME: normalizeMIME(f.MIME), SHA256: f.SHA256, Size: f.Size})
		ups = append(ups, api.UploadTarget{Path: p, SHA256: f.SHA256, Exists: s.bl.Has(f.SHA256)})
	}
	return files, ups, nil
}

func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
		writeErr(w, 400, "invalid JSON: "+err.Error())
		return false
	}
	return true
}

func (s *server) createShare(w http.ResponseWriter, r *http.Request) {
	var req api.CreateShareRequest
	if !decodeBody(w, r, &req) {
		return
	}
	files, ups, err := s.validateFiles(req.Files)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if req.Kind == "" {
		req.Kind = share.DetectKind(files[0].Path, files[0].MIME)
	}
	if !req.Kind.Valid() {
		writeErr(w, 400, "invalid kind")
		return
	}
	if req.Slug != "" && !share.ValidCustomSlug(req.Slug) {
		writeErr(w, 400, "invalid slug: use 3-64 chars of a-z, 0-9 and -")
		return
	}
	if req.Collab {
		if msg := collabEligible(req.Kind, len(files), req.MaxViews != nil); msg != "" {
			writeErr(w, 400, msg)
			return
		}
	}
	ns := store.NewShare{UserID: tokenFrom(r).UserID, Slug: req.Slug, Kind: req.Kind, Title: req.Title, Collab: req.Collab}
	if req.TTL != "" {
		d, err := share.ParseTTL(req.TTL)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		t := s.cfg.Now().Add(d)
		ns.ExpiresAt = &t
	}
	if req.MaxViews != nil {
		if *req.MaxViews < 1 {
			writeErr(w, 400, "max_views must be >= 1")
			return
		}
		ns.MaxViews = req.MaxViews
	}
	sh, err := s.st.CreateShare(r.Context(), ns)
	if errors.Is(err, store.ErrSlugTaken) {
		writeErr(w, 409, err.Error())
		return
	} else if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if err := s.st.SetPending(r.Context(), sh.ID, files); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 201, api.CreateShareResponse{ShareID: sh.ID, Slug: sh.Slug, URL: s.cfg.Base + "/" + sh.Slug, Uploads: ups})
}

// ownShare loads {slug} and checks it belongs to the token's user.
func (s *server) ownShare(w http.ResponseWriter, r *http.Request) (store.Share, bool) {
	sh, err := s.st.ShareBySlug(r.Context(), r.PathValue("slug"))
	if err == nil && sh.UserID != tokenFrom(r).UserID {
		err = store.ErrNotFound
	}
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, 404, "share not found")
		return sh, false
	} else if err != nil {
		writeErr(w, 500, err.Error())
		return sh, false
	}
	return sh, true
}

func (s *server) newVersion(w http.ResponseWriter, r *http.Request) {
	sh, ok := s.ownShare(w, r)
	if !ok {
		return
	}
	var req api.CreateShareRequest
	if !decodeBody(w, r, &req) {
		return
	}
	files, ups, err := s.validateFiles(req.Files)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	var base *int
	if sh.CollabFloor != nil {
		if !req.Force {
			base = &sh.CurrentVersion // finalize refuses if an edit from the link lands in between
		}
		if len(files) != 1 {
			writeErr(w, 400, "a collaborative share holds exactly one Markdown file")
			return
		}
		// Unless the owner pulled the current text, their file cannot contain the edits made
		// from the link, and publishing it would bury them.
		vs, err := s.st.Versions(r.Context(), sh.ID)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		pulled := sh.OwnerSeen != nil && *sh.OwnerSeen >= sh.CurrentVersion
		if len(vs) > 0 && vs[len(vs)-1].Origin == "link" && !req.Force && !pulled {
			writeErr(w, 409, linkEditsHint(sh.Slug))
			return
		}
	}
	if err := s.st.SetPendingBase(r.Context(), sh.ID, base); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if err := s.st.SetPending(r.Context(), sh.ID, files); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 201, api.CreateShareResponse{ShareID: sh.ID, Slug: sh.Slug, URL: s.cfg.Base + "/" + sh.Slug, Uploads: ups})
}

func (s *server) finalize(w http.ResponseWriter, r *http.Request) {
	sh, ok := s.ownShare(w, r)
	if !ok {
		return
	}
	files, err := s.st.Pending(r.Context(), sh.ID)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if len(files) == 0 {
		writeErr(w, 409, "nothing pending to finalize")
		return
	}
	for _, f := range files {
		if !s.bl.Has(f.SHA256) {
			writeErr(w, 409, "file not uploaded yet: "+f.Path)
			return
		}
	}
	if _, err := s.st.AddVersion(r.Context(), sh.ID, files); errors.Is(err, store.ErrConflict) {
		writeErr(w, 409, linkEditsHint(sh.Slug))
		return
	} else if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	sh, _ = s.st.ShareBySlug(r.Context(), sh.Slug)
	m, err := s.manifest(r, sh)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, api.FinalizeResponse{URL: m.URL, Manifest: m})
}

func (s *server) listShares(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.ListFilter{Kind: share.Kind(q.Get("kind")), Status: q.Get("status"), Q: q.Get("q")}
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	f.BeforeID, _ = strconv.ParseInt(q.Get("before"), 10, 64)
	list, err := s.st.ListShares(r.Context(), tokenFrom(r).UserID, f, s.cfg.Now())
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	out := []api.Manifest{}
	for _, sh := range list {
		m, err := s.manifest(r, sh)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		out = append(out, m)
	}
	writeJSON(w, 200, out)
}

func (s *server) getShare(w http.ResponseWriter, r *http.Request) {
	if sh, ok := s.ownShare(w, r); ok {
		s.writeManifest(w, r, 200, sh)
	}
}

func (s *server) patchShare(w http.ResponseWriter, r *http.Request) {
	sh, ok := s.ownShare(w, r)
	if !ok {
		return
	}
	var req api.UpdateShareRequest
	if !decodeBody(w, r, &req) {
		return
	}
	var exp **time.Time
	if req.TTL != nil {
		var t *time.Time
		if *req.TTL != "" {
			d, err := share.ParseTTL(*req.TTL)
			if err != nil {
				writeErr(w, 400, err.Error())
				return
			}
			v := s.cfg.Now().Add(d)
			t = &v
		}
		exp = &t
	}
	if req.MaxViews != nil && *req.MaxViews > 0 && (sh.CollabFloor != nil || (req.Collab != nil && *req.Collab)) {
		writeErr(w, 400, "a collaborative share cannot have a view limit")
		return
	}
	if req.Collab != nil && *req.Collab != sh.Collab {
		if *req.Collab {
			files, err := s.st.Files(r.Context(), sh.ID, sh.CurrentVersion)
			if err != nil {
				writeErr(w, 500, err.Error())
				return
			}
			if msg := collabEligible(sh.Kind, len(files), sh.MaxViews != nil); msg != "" {
				writeErr(w, 400, msg)
				return
			}
		}
		if err := s.st.SetCollab(r.Context(), sh.ID, *req.Collab); err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	}
	var mv **int
	if req.MaxViews != nil {
		var p *int
		if *req.MaxViews > 0 {
			p = req.MaxViews
		}
		mv = &p
	}
	if err := s.st.Update(r.Context(), sh.ID, req.Title, exp, mv); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	sh, _ = s.st.ShareBySlug(r.Context(), sh.Slug)
	s.writeManifest(w, r, 200, sh)
}

func (s *server) expireShare(w http.ResponseWriter, r *http.Request) {
	sh, ok := s.ownShare(w, r)
	if !ok {
		return
	}
	if err := s.st.Expire(r.Context(), sh.ID, s.cfg.Now()); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	sh, _ = s.st.ShareBySlug(r.Context(), sh.Slug)
	s.writeManifest(w, r, 200, sh)
}

func (s *server) reviveShare(w http.ResponseWriter, r *http.Request) {
	sh, ok := s.ownShare(w, r)
	if !ok {
		return
	}
	if err := s.st.Revive(r.Context(), sh.ID); errors.Is(err, store.ErrGone) {
		writeErr(w, 410, "share content was already purged")
		return
	} else if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	sh, _ = s.st.ShareBySlug(r.Context(), sh.Slug)
	s.writeManifest(w, r, 200, sh)
}

func (s *server) deleteShare(w http.ResponseWriter, r *http.Request) {
	sh, ok := s.ownShare(w, r)
	if !ok {
		return
	}
	if err := s.st.Delete(r.Context(), sh.ID, s.cfg.Now()); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	w.WriteHeader(204)
}

// normalizeMIME lower-cases and re-serializes a declared MIME type; unparseable values become octet-stream.
func normalizeMIME(m string) string {
	if m == "" {
		return ""
	}
	mt, params, err := mime.ParseMediaType(m)
	if err != nil {
		return "application/octet-stream"
	}
	if out := mime.FormatMediaType(mt, params); out != "" {
		return out
	}
	return "application/octet-stream"
}
