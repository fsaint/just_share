package backup

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fsaint/justshare/internal/blob"
	"github.com/fsaint/justshare/internal/share"
	"github.com/fsaint/justshare/internal/store"
)

type fixture struct {
	st   *store.Store
	bl   *blob.Store
	dest string
	sha  string
	now  time.Time
}

func setup(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "js.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	bl, _ := blob.New(filepath.Join(dir, "blobs"))
	if _, err := st.CreateShare(context.Background(), store.NewShare{UserID: 1, Slug: "backmeup", Kind: share.KindText}); err != nil {
		t.Fatal(err)
	}
	sha, _, err := bl.Put(strings.NewReader("hello backup"))
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{st: st, bl: bl, dest: filepath.Join(t.TempDir(), "bk"), sha: sha,
		now: time.Date(2026, 11, 10, 3, 30, 0, 0, time.UTC)}
}

func (f *fixture) run(t *testing.T) Report {
	t.Helper()
	r, err := Run(context.Background(), f.st, f.bl.Root, f.dest, 7, f.now)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestBackupSnapshotsDBAndCopiesBlobs(t *testing.T) {
	f := setup(t)
	r := f.run(t)
	if r.Copied != 1 || filepath.Base(r.DB) != "js-20261110-033000.db" {
		t.Fatalf("report %+v", r)
	}
	snap, err := store.Open(r.DB)
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	if _, err := snap.ShareBySlug(context.Background(), "backmeup"); err != nil {
		t.Fatal("snapshot lacks the share:", err)
	}
	b, err := os.ReadFile(filepath.Join(f.dest, "blobs", f.sha[:2], f.sha))
	if err != nil || string(b) != "hello backup" {
		t.Fatalf("blob copy: %q %v", b, err)
	}
}

func TestBackupIsIncremental(t *testing.T) {
	f := setup(t)
	f.run(t)
	f.now = f.now.Add(24 * time.Hour)
	if r := f.run(t); r.Copied != 0 {
		t.Fatalf("second run copied %d", r.Copied)
	}
}

func TestBackupMirrorsPurge(t *testing.T) {
	f := setup(t)
	f.bl.Put(strings.NewReader("a blob that stays"))
	f.run(t)
	f.bl.Delete(f.sha)
	f.now = f.now.Add(time.Hour)
	if r := f.run(t); r.Removed != 1 {
		t.Fatalf("removed %d, want 1", r.Removed)
	}
	if _, err := os.Stat(filepath.Join(f.dest, "blobs", f.sha[:2], f.sha)); !os.IsNotExist(err) {
		t.Fatal("purged blob still in backup")
	}
}

func TestBackupKeepsNewestN(t *testing.T) {
	f := setup(t)
	for i := 0; i < 9; i++ {
		f.run(t)
		f.now = f.now.Add(24 * time.Hour)
	}
	dbs, _ := filepath.Glob(filepath.Join(f.dest, "db", "js-*.db"))
	if len(dbs) != 7 {
		t.Fatalf("%d snapshots, want 7", len(dbs))
	}
	if filepath.Base(dbs[0]) != "js-20261112-033000.db" {
		t.Fatalf("oldest kept = %s", filepath.Base(dbs[0]))
	}
}

func TestBackupRecopiesWrongSize(t *testing.T) {
	f := setup(t)
	f.run(t)
	p := filepath.Join(f.dest, "blobs", f.sha[:2], f.sha)
	os.WriteFile(p, []byte("hello"), 0o640)
	f.now = f.now.Add(time.Hour)
	if r := f.run(t); r.Copied != 1 {
		t.Fatalf("copied %d, want 1", r.Copied)
	}
	if b, _ := os.ReadFile(p); string(b) != "hello backup" {
		t.Fatalf("not repaired: %q", b)
	}
}

func TestBackupRefusesToWipeMirrorWhenSourceEmpty(t *testing.T) {
	f := setup(t)
	f.run(t)
	f.bl.Delete(f.sha) // the only blob: source now looks empty (lost disk, rm -rf)
	f.now = f.now.Add(time.Hour)
	r, err := Run(context.Background(), f.st, f.bl.Root, f.dest, 7, f.now)
	if err == nil {
		t.Fatalf("no error; report %+v", r)
	}
	if _, err := os.Stat(filepath.Join(f.dest, "blobs", f.sha[:2], f.sha)); err != nil {
		t.Fatal("mirror was wiped:", err)
	}
}

func TestBackupRefusesMassRemoval(t *testing.T) {
	f := setup(t)
	var shas []string
	for i := 0; i < 20; i++ {
		sha, _, _ := f.bl.Put(strings.NewReader("blob " + strings.Repeat("x", i)))
		shas = append(shas, sha)
	}
	f.run(t)
	for _, s := range shas[:15] { // 15 of 21 vanish at once
		f.bl.Delete(s)
	}
	f.now = f.now.Add(time.Hour)
	if _, err := Run(context.Background(), f.st, f.bl.Root, f.dest, 7, f.now); err == nil {
		t.Fatal("mass removal went through")
	}
	if _, err := os.Stat(filepath.Join(f.dest, "blobs", shas[0][:2], shas[0])); err != nil {
		t.Fatal("mirror lost blobs:", err)
	}
}
