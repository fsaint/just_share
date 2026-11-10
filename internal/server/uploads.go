package server

import (
	"golang.org/x/exp/slog"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"

	"github.com/fsaint/justshare/internal/blob"
	"github.com/tus/tusd/v2/pkg/filelocker"
	"github.com/tus/tusd/v2/pkg/filestore"
	tusd "github.com/tus/tusd/v2/pkg/handler"
)

// tusHandler serves resumable uploads. Each upload declares its sha256 in metadata;
// on completion the bytes are verified and moved into the blob store.
func (s *server) tusHandler(dir string) (http.Handler, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	composer := tusd.NewStoreComposer()
	filestore.New(dir).UseIn(composer)
	filelocker.New(dir).UseIn(composer)
	h, err := tusd.NewHandler(tusd.Config{
		BasePath:                "/v1/uploads/",
		StoreComposer:           composer,
		MaxSize:                 s.cfg.MaxFile,
		DisableDownload:         true,
		RespectForwardedHeaders: true,
		Logger:                  slog.New(slog.NewTextHandler(io.Discard, nil)),
		PreUploadCreateCallback: func(hook tusd.HookEvent) (tusd.HTTPResponse, tusd.FileInfoChanges, error) {
			if !blob.ValidSHA(hook.Upload.MetaData["sha256"]) {
				return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, tusd.NewError("ERR_SHA_REQUIRED", "Upload-Metadata must include a lower-case hex sha256", http.StatusBadRequest)
			}
			return tusd.HTTPResponse{}, tusd.FileInfoChanges{}, nil
		},
		PreFinishResponseCallback: func(hook tusd.HookEvent) (tusd.HTTPResponse, error) {
			want := hook.Upload.MetaData["sha256"]
			path := hook.Upload.Storage[filestore.StorageKeyPath]
			if path == "" {
				return tusd.HTTPResponse{}, tusd.NewError("ERR_INTERNAL", "upload path unknown", http.StatusInternalServerError)
			}
			defer os.Remove(path + ".info")
			// Verify in place: nothing enters (or leaves) the blob store unless the bytes match.
			got, _, err := blob.HashFile(path)
			if err != nil {
				return tusd.HTTPResponse{}, err
			}
			if got != want {
				os.Remove(path)
				return tusd.HTTPResponse{}, tusd.NewError("ERR_SHA_MISMATCH", "uploaded bytes do not match sha256 "+want, http.StatusConflict)
			}
			if s.bl.Has(want) {
				os.Remove(path)
				return tusd.HTTPResponse{}, nil
			}
			if _, _, err := s.bl.Adopt(path); err != nil {
				return tusd.HTTPResponse{}, err
			}
			return tusd.HTTPResponse{}, nil
		},
	})
	if err != nil {
		return nil, err
	}
	return h, nil
}

var tusIDRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// tusIDGuard only lets well-formed upload ids reach tusd, judged on the escaped path,
// so encoded separators like %2F..%2F can never become filesystem paths.
func tusIDGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.EscapedPath(), "/v1/uploads/")
		ok := tusIDRe.MatchString(id) || (id == "" && (r.Method == http.MethodPost || r.Method == http.MethodOptions))
		if !ok {
			writeErr(w, http.StatusNotFound, "upload not found")
			return
		}
		next.ServeHTTP(w, r)
	})
}
