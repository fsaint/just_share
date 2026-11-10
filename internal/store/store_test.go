package store

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fsaint/justshare/internal/share"
)

var ctx = context.Background()

const shaA = "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// published creates a finalized share with one file.
func published(t *testing.T, s *Store, ns NewShare, sha string) Share {
	t.Helper()
	if ns.UserID == 0 {
		ns.UserID = 1
	}
	if ns.Kind == "" {
		ns.Kind = share.KindMarkdown
	}
	sh, err := s.CreateShare(ctx, ns)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddVersion(ctx, sh.ID, []File{{Path: "a.md", MIME: "text/markdown", SHA256: sha, Size: 5}}); err != nil {
		t.Fatal(err)
	}
	sh, err = s.ShareBySlug(ctx, sh.Slug)
	if err != nil {
		t.Fatal(err)
	}
	return sh
}

func TestCreateShareDefaultsNeverExpire(t *testing.T) {
	s := open(t)
	sh := published(t, s, NewShare{Title: "x"}, shaA)
	if sh.ExpiresAt != nil || sh.MaxViews != nil {
		t.Fatal("expiry set by default")
	}
	if !Active(sh, time.Now().Add(100*365*24*time.Hour)) {
		t.Fatal("not active in 100 years")
	}
	if len(sh.Slug) != 8 {
		t.Fatal(sh.Slug)
	}
}

func TestCustomSlugTaken(t *testing.T) {
	s := open(t)
	if _, err := s.CreateShare(ctx, NewShare{UserID: 1, Slug: "q3-report", Kind: share.KindHTML}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateShare(ctx, NewShare{UserID: 1, Slug: "q3-report", Kind: share.KindHTML}); !errors.Is(err, ErrSlugTaken) {
		t.Fatal(err)
	}
}

func TestAddVersionSetsCurrent(t *testing.T) {
	s := open(t)
	sh := published(t, s, NewShare{}, shaA)
	shaB := strings.Repeat("b", 64)
	if v, err := s.AddVersion(ctx, sh.ID, []File{{Path: "b.md", SHA256: shaB, Size: 1}}); err != nil || v != 2 {
		t.Fatal(v, err)
	}
	sh, _ = s.ShareBySlug(ctx, sh.Slug)
	if sh.CurrentVersion != 2 {
		t.Fatal(sh.CurrentVersion)
	}
	f1, _ := s.Files(ctx, sh.ID, 1)
	if len(f1) != 1 || f1[0].Path != "a.md" || f1[0].SHA256 != shaA {
		t.Fatal(f1)
	}
	f2, _ := s.Files(ctx, sh.ID, 2)
	if len(f2) != 1 || f2[0].Path != "b.md" {
		t.Fatal(f2)
	}
}

func TestUnfinalizedNotViewable(t *testing.T) {
	s := open(t)
	sh, _ := s.CreateShare(ctx, NewShare{UserID: 1, Kind: share.KindHTML})
	if _, err := s.ConsumeView(ctx, sh.Slug, false, "", time.Now()); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestPending(t *testing.T) {
	s := open(t)
	sh, _ := s.CreateShare(ctx, NewShare{UserID: 1, Kind: share.KindHTML})
	files := []File{{Path: "r.html", MIME: "text/html", SHA256: shaA, Size: 5}}
	if err := s.SetPending(ctx, sh.ID, files); err != nil {
		t.Fatal(err)
	}
	got, err := s.Pending(ctx, sh.ID)
	if err != nil || len(got) != 1 || got[0] != files[0] {
		t.Fatal(got, err)
	}
	s.AddVersion(ctx, sh.ID, got)
	if got, _ := s.Pending(ctx, sh.ID); len(got) != 0 {
		t.Fatal("pending not cleared")
	}
}

func TestConsumeViewOnceConcurrent(t *testing.T) {
	s := open(t)
	one := 1
	sh := published(t, s, NewShare{MaxViews: &one}, shaA)
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, gone := 0, 0
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.ConsumeView(ctx, sh.Slug, false, "", time.Now())
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				ok++
			case errors.Is(err, ErrGone):
				gone++
			default:
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if ok != 1 || gone != 9 {
		t.Fatalf("ok=%d gone=%d", ok, gone)
	}
	sh, _ = s.ShareBySlug(ctx, sh.Slug)
	if sh.ExpiredAt == nil || sh.ViewCount != 1 {
		t.Fatal("not expired after once", sh.ViewCount)
	}
}

func TestExpiresAtPast(t *testing.T) {
	s := open(t)
	past := time.Now().Add(-time.Second)
	sh := published(t, s, NewShare{ExpiresAt: &past}, shaA)
	if _, err := s.ConsumeView(ctx, sh.Slug, false, "", time.Now()); !errors.Is(err, ErrGone) {
		t.Fatal(err)
	}
}

func TestExpireRevive(t *testing.T) {
	s := open(t)
	sh := published(t, s, NewShare{}, shaA)
	now := time.Now()
	s.Expire(ctx, sh.ID, now)
	sh, _ = s.ShareBySlug(ctx, sh.Slug)
	if Active(sh, now) {
		t.Fatal("active after expire")
	}
	if err := s.Revive(ctx, sh.ID); err != nil {
		t.Fatal(err)
	}
	sh, _ = s.ShareBySlug(ctx, sh.Slug)
	if !Active(sh, now) {
		t.Fatal("inactive after revive")
	}
}

func TestDeleteHides(t *testing.T) {
	s := open(t)
	sh := published(t, s, NewShare{}, shaA)
	s.Delete(ctx, sh.ID, time.Now())
	if _, err := s.ShareBySlug(ctx, sh.Slug); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestPurge(t *testing.T) {
	s := open(t)
	now := time.Now()
	a := published(t, s, NewShare{}, shaA)
	b := published(t, s, NewShare{}, shaA)
	s.Expire(ctx, a.ID, now.Add(-8*24*time.Hour))
	shas, err := s.PurgeCandidates(ctx, now.Add(-7*24*time.Hour))
	if err != nil || len(shas) != 0 {
		t.Fatal(shas, err)
	}
	s.Expire(ctx, b.ID, now.Add(-8*24*time.Hour))
	shas, _ = s.PurgeCandidates(ctx, now.Add(-7*24*time.Hour))
	if len(shas) != 1 || shas[0] != shaA {
		t.Fatal(shas)
	}
	if err := s.Revive(ctx, a.ID); !errors.Is(err, ErrGone) {
		t.Fatal(err)
	}
	// purging again is a no-op
	if shas, _ := s.PurgeCandidates(ctx, now); len(shas) != 0 {
		t.Fatal(shas)
	}
}

func TestPurgeDeletedAfterGrace(t *testing.T) {
	s := open(t)
	now := time.Now()
	a := published(t, s, NewShare{}, shaA)
	s.Delete(ctx, a.ID, now.Add(-8*24*time.Hour))
	if shas, _ := s.PurgeCandidates(ctx, now.Add(-7*24*time.Hour)); len(shas) != 1 {
		t.Fatal(shas)
	}
}

func TestListFilter(t *testing.T) {
	s := open(t)
	a := published(t, s, NewShare{Title: "Quarterly report"}, shaA)
	published(t, s, NewShare{Title: "notes"}, shaA)
	s.Expire(ctx, a.ID, time.Now())
	exp, _ := s.ListShares(ctx, 1, ListFilter{Status: "expired"}, time.Now())
	if len(exp) != 1 || exp[0].ID != a.ID {
		t.Fatal(exp)
	}
	act, _ := s.ListShares(ctx, 1, ListFilter{Status: "active"}, time.Now())
	if len(act) != 1 || act[0].Title != "notes" {
		t.Fatal(act)
	}
	q, _ := s.ListShares(ctx, 1, ListFilter{Q: "quarter"}, time.Now())
	if len(q) != 1 || q[0].ID != a.ID {
		t.Fatal(q)
	}
	all, _ := s.ListShares(ctx, 1, ListFilter{}, time.Now())
	if len(all) != 2 || all[0].ID < all[1].ID {
		t.Fatal("order", all)
	}
}

func TestUpdate(t *testing.T) {
	s := open(t)
	sh := published(t, s, NewShare{Title: "a"}, shaA)
	title := "b"
	exp := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	pexp := &exp
	if err := s.Update(ctx, sh.ID, &title, &pexp, nil); err != nil {
		t.Fatal(err)
	}
	sh, _ = s.ShareBySlug(ctx, sh.Slug)
	if sh.Title != "b" || sh.ExpiresAt == nil || !sh.ExpiresAt.Equal(exp) {
		t.Fatal(sh)
	}
	var clear *time.Time
	s.Update(ctx, sh.ID, nil, &clear, nil)
	sh, _ = s.ShareBySlug(ctx, sh.Slug)
	if sh.ExpiresAt != nil || sh.Title != "b" {
		t.Fatal("not cleared")
	}
}

func TestTokens(t *testing.T) {
	s := open(t)
	pt, tok, err := s.CreateToken(ctx, 1, "laptop", []string{"shares:read", "shares:write"})
	if err != nil || !strings.HasPrefix(pt, "js_") || len(pt) != 35 {
		t.Fatal(pt, err)
	}
	got, err := s.TokenByPlaintext(ctx, pt)
	if err != nil || got.ID != tok.ID || len(got.Scopes) != 2 || got.Scopes[1] != "shares:write" {
		t.Fatal(got, err)
	}
	var n int
	s.db.QueryRow(`SELECT count(*) FROM api_tokens WHERE hash = ?`, pt).Scan(&n)
	if n != 0 {
		t.Fatal("plaintext stored")
	}
	list, _ := s.ListTokens(ctx, 1)
	if len(list) != 1 {
		t.Fatal(list)
	}
	s.RevokeToken(ctx, tok.ID)
	if _, err := s.TokenByPlaintext(ctx, pt); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}
