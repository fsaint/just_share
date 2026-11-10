package server

import (
	"context"
	"testing"
	"time"

	"github.com/fsaint/justshare/internal/share"
)

func TestPurgeDeletesAfterGrace(t *testing.T) {
	e := newTestServer(t)
	ctx := context.Background()
	old := e.publish(req(share.KindText, "a.txt", "text/plain"), "old").Manifest
	recent := e.publish(req(share.KindText, "b.txt", "text/plain"), "recent").Manifest
	now := time.Now()
	so, _ := e.st.ShareBySlug(ctx, old.Slug)
	sr, _ := e.st.ShareBySlug(ctx, recent.Slug)
	e.st.Expire(ctx, so.ID, now.Add(-8*24*time.Hour))
	e.st.Expire(ctx, sr.ID, now.Add(-6*24*time.Hour))
	n, err := Purge(ctx, e.st, e.bl, now)
	if err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if e.bl.Has(sha("old")) {
		t.Fatal("old blob not deleted")
	}
	if !e.bl.Has(sha("recent")) {
		t.Fatal("recent blob deleted inside grace")
	}
}
