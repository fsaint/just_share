package server

import (
	"context"
	"log"
	"time"

	"github.com/fsaint/justshare/internal/blob"
	"github.com/fsaint/justshare/internal/store"
)

// PurgeGrace is how long expired or deleted content is kept so it can be revived.
const PurgeGrace = 7 * 24 * time.Hour

// Purge deletes blobs of shares that expired or were deleted more than PurgeGrace ago.
func Purge(ctx context.Context, st *store.Store, bl *blob.Store, now time.Time) (int, error) {
	shas, err := st.PurgeCandidates(ctx, now.Add(-PurgeGrace))
	if err != nil {
		return 0, err
	}
	for _, sha := range shas {
		if err := bl.Delete(sha); err != nil {
			return 0, err
		}
		if err := removeThumbs(bl, sha); err != nil {
			return 0, err
		}
	}
	return len(shas), nil
}

// RunPurgeLoop runs Purge every `every` until ctx is done.
func RunPurgeLoop(ctx context.Context, st *store.Store, bl *blob.Store, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if n, err := Purge(ctx, st, bl, time.Now()); err != nil {
			log.Printf("purge: %v", err)
		} else if n > 0 {
			log.Printf("purge: deleted %d blobs", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
