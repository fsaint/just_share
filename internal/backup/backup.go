// Package backup snapshots the database and mirrors the content-addressed blob store.
package backup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/fsaint/justshare/internal/blob"
	"github.com/fsaint/justshare/internal/store"
)

// Report summarizes one run.
type Report struct {
	DB      string // path of the new snapshot
	Copied  int    // blobs copied (new or repaired)
	Removed int    // blobs removed because the source no longer has them
}

func (r Report) String() string {
	return fmt.Sprintf("backup: db %s, %d blobs copied, %d removed", r.DB, r.Copied, r.Removed)
}

// Run writes dest/db/js-YYYYMMDD-HHMMSS.db (keeping the newest `keep`) and mirrors
// blobRoot into dest/blobs. Blobs are immutable, so a destination blob of the right
// size is trusted; a missing or wrong-size one is copied and its sha verified.
// Blobs absent from the source are removed so purged content doesn't outlive the purge.
func Run(ctx context.Context, st *store.Store, blobRoot, dest string, keep int, now time.Time) (Report, error) {
	var r Report
	dbDir := filepath.Join(dest, "db")
	if err := os.MkdirAll(dbDir, 0o750); err != nil {
		return r, err
	}
	r.DB = filepath.Join(dbDir, "js-"+now.UTC().Format("20060102-150405")+".db")
	tmp := r.DB + ".tmp"
	os.Remove(tmp)
	if err := st.SnapshotTo(ctx, tmp); err != nil {
		return r, fmt.Errorf("snapshot: %w", err)
	}
	if err := os.Rename(tmp, r.DB); err != nil {
		return r, err
	}
	if err := prune(dbDir, keep); err != nil {
		return r, err
	}

	destBlobs := filepath.Join(dest, "blobs")
	src := map[string]int64{}
	err := filepath.WalkDir(blobRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !blob.ValidSHA(d.Name()) {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		src[d.Name()] = info.Size()
		target := filepath.Join(destBlobs, d.Name()[:2], d.Name())
		if ti, err := os.Stat(target); err == nil && ti.Size() == info.Size() {
			return nil
		}
		if err := copyVerified(p, target, d.Name()); err != nil {
			return err
		}
		r.Copied++
		return ctx.Err()
	})
	if err != nil {
		return r, err
	}
	var stale []string
	mirrored := 0
	err = filepath.WalkDir(destBlobs, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if d.IsDir() || !blob.ValidSHA(d.Name()) {
			return nil
		}
		mirrored++
		if _, ok := src[d.Name()]; !ok {
			stale = append(stale, p)
		}
		return nil
	})
	if err != nil {
		return r, err
	}
	// Purges remove a few blobs at a time. An empty source or a mass disappearance
	// means a lost disk or a mistake: keep the mirror and fail loudly instead.
	if len(stale) > 0 && (len(src) == 0 || (len(stale) > 5 && len(stale)*2 > mirrored)) {
		return r, fmt.Errorf("refusing to remove %d of %d mirrored blobs (source has %d): check %s",
			len(stale), mirrored, len(src), blobRoot)
	}
	for _, p := range stale {
		if err := os.Remove(p); err != nil {
			return r, err
		}
		r.Removed++
	}
	return r, err
}

// prune keeps the newest `keep` snapshots (names sort chronologically).
func prune(dir string, keep int) error {
	dbs, err := filepath.Glob(filepath.Join(dir, "js-*.db"))
	if err != nil || keep <= 0 || len(dbs) <= keep {
		return err
	}
	sort.Strings(dbs)
	for _, p := range dbs[:len(dbs)-keep] {
		if err := os.Remove(p); err != nil {
			return err
		}
	}
	return nil
}

func copyVerified(src, dst, sha string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.CreateTemp(filepath.Dir(dst), ".copy-*")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(out, h), in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != sha {
		return fmt.Errorf("blob %s is corrupt in the source (sha %s)", sha, got)
	}
	return os.Rename(out.Name(), dst)
}
