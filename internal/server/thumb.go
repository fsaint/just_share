package server

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fsaint/justshare/internal/blob"
	"github.com/fsaint/justshare/internal/render"
	"github.com/fsaint/justshare/internal/share"
	"github.com/fsaint/justshare/internal/store"
)

const thumbWidth = 1200

// thumbDir holds derived thumbnails, next to the blob store (<data>/thumbs).
// It is not backed up: everything in it can be regenerated.
func thumbDir(bl *blob.Store) string { return filepath.Join(filepath.Dir(bl.Root), "thumbs") }

func thumbFile(bl *blob.Store, sha string) string {
	return filepath.Join(thumbDir(bl), sha+"-1200.jpg")
}

// removeThumbs deletes every derived thumbnail of a blob.
func removeThumbs(bl *blob.Store, sha string) error {
	ms, _ := filepath.Glob(filepath.Join(thumbDir(bl), sha+"-*"))
	for _, m := range ms {
		if err := os.Remove(m); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// thumbEligible: only active, finalized, unlimited image shares get a preview image.
// A view-limited share must not leak its content through link unfurlers.
func thumbEligible(sh store.Share, f store.File, now time.Time) bool {
	return sh.CurrentVersion > 0 && sh.Kind == share.KindImage && sh.MaxViews == nil &&
		store.Active(sh, now) && render.CanThumbnail(fileMIME(f))
}

func (s *server) thumbURL(slug string) string { return s.cfg.Base + "/" + slug + "/thumb.jpg" }

// thumb serves GET /{slug}/thumb.jpg. It never consumes a view.
func (s *server) thumb(w http.ResponseWriter, r *http.Request) {
	sh, err := s.st.ShareBySlug(r.Context(), r.PathValue("slug"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var f store.File
	if sh.CurrentVersion > 0 {
		files, err := s.st.Files(r.Context(), sh.ID, sh.CurrentVersion)
		if err != nil || len(files) == 0 {
			http.NotFound(w, r)
			return
		}
		f = files[0]
	}
	if !thumbEligible(sh, f, s.cfg.Now()) {
		http.NotFound(w, r)
		return
	}
	p, err := s.ensureThumb(f.SHA256)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "image/jpeg")
	// private: Cloudflare's edge must not keep serving it after delete, expiry or --update.
	h.Set("Cache-Control", "private, max-age=300")
	h.Set("X-Robots-Tag", "noindex")
	h.Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(w, r, p)
}

var (
	thumbLocks    sync.Map                 // sha → *sync.Mutex
	thumbSem      = make(chan struct{}, 1) // one decode at a time: peak memory stays ~MaxThumbBytes
	thumbInFlight atomic.Int64
)

func failMarker(bl *blob.Store, sha string) string {
	return filepath.Join(thumbDir(bl), sha+"-1200.fail")
}

// ensureThumb returns the path of sha's thumbnail, generating it once (atomic write).
func (s *server) ensureThumb(sha string) (string, error) {
	p := thumbFile(s.bl, sha)
	if _, err := os.Stat(p); err == nil {
		return p, nil
	}
	mu, _ := thumbLocks.LoadOrStore(sha, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()
	if _, err := os.Stat(p); err == nil {
		return p, nil
	}
	if _, err := os.Stat(failMarker(s.bl, sha)); err == nil {
		return "", errors.New("thumbnail failed before")
	}
	thumbSem <- struct{}{}
	n := thumbInFlight.Add(1)
	for {
		if m := thumbMaxInFlight.Load(); n <= m || thumbMaxInFlight.CompareAndSwap(m, n) {
			break
		}
	}
	defer func() { thumbInFlight.Add(-1); <-thumbSem }()
	src, err := s.bl.Open(sha)
	if err != nil {
		return "", err
	}
	defer src.Close()
	out, _, _, err := render.Thumbnail(src, thumbWidth)
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		return "", err
	}
	if err != nil {
		os.WriteFile(failMarker(s.bl, sha), []byte(err.Error()), 0o640) // don't retry on every request
		return "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".thumb-*")
	if err != nil {
		return "", err
	}
	if _, err := tmp.Write(out); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return "", err
	}
	tmp.Close()
	return p, os.Rename(tmp.Name(), p)
}

// ogDescription is the one-line summary shown under a link preview, e.g. "Image · 2.1 KB".
func ogDescription(k share.Kind, f store.File) string {
	label := map[share.Kind]string{share.KindImage: "Image", share.KindVideo: "Video", share.KindHTML: "Web page",
		share.KindBundle: "Web page", share.KindMarkdown: "Document", share.KindText: "Text", share.KindDocument: "Document"}[k]
	if fileMIME(f) == "application/pdf" {
		label = "PDF"
	}
	if label == "" {
		label = "File"
	}
	return label + " · " + humanSize(f.Size)
}

// thumbMaxInFlight records the peak number of concurrent decodes (observability and tests).
var thumbMaxInFlight atomic.Int64
