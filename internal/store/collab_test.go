package store

import (
	"errors"
	"testing"
	"time"
)

const shaB = "486ea46224d1bb4fb680f34f7c9ad96a8f24ec88be73ea8e5a6c65260e9cb8a7"

func mdFile(sha string) []File {
	return []File{{Path: "a.md", MIME: "text/markdown", SHA256: sha, Size: 5}}
}

func TestLinkVersionConflictAndBaseline(t *testing.T) {
	s := open(t)
	sh := published(t, s, NewShare{Collab: true}, shaA)
	if !sh.Collab || sh.CollabFloor == nil || *sh.CollabFloor != 1 {
		t.Fatalf("collab share: %+v", sh)
	}
	v, err := s.AddLinkVersion(ctx, sh.ID, 1, mdFile(shaB), "Ana")
	if err != nil || v != 2 {
		t.Fatalf("link version: %d %v", v, err)
	}
	if _, err := s.AddLinkVersion(ctx, sh.ID, 1, mdFile(shaA), "Bob"); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale base: %v", err)
	}
	vs, _ := s.Versions(ctx, sh.ID)
	if len(vs) != 2 || vs[0].Origin != "owner" || vs[1].Origin != "link" || vs[1].Author != "Ana" {
		t.Fatalf("versions: %+v", vs)
	}
	two := 2
	if err := s.SetBaseline(ctx, sh.ID, &two); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ShareBySlug(ctx, sh.Slug); got.BaselineVersion == nil || *got.BaselineVersion != 2 {
		t.Fatalf("baseline: %+v", got.BaselineVersion)
	}
	// An owner version resets the baseline.
	if _, err := s.AddVersion(ctx, sh.ID, mdFile(shaA)); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ShareBySlug(ctx, sh.Slug); got.BaselineVersion != nil || got.CurrentVersion != 3 {
		t.Fatalf("after owner version: %+v", got)
	}
}

func TestCollabFloorIsSetOnce(t *testing.T) {
	s := open(t)
	sh := published(t, s, NewShare{}, shaA)
	s.AddVersion(ctx, sh.ID, mdFile(shaB))
	if sh.Collab || sh.CollabFloor != nil {
		t.Fatal("collab on by default")
	}
	if err := s.SetCollab(ctx, sh.ID, true); err != nil {
		t.Fatal(err)
	}
	s.AddLinkVersion(ctx, sh.ID, 2, mdFile(shaA), "Ana")
	s.SetCollab(ctx, sh.ID, false)
	s.SetCollab(ctx, sh.ID, true)
	got, _ := s.ShareBySlug(ctx, sh.Slug)
	if !got.Collab || got.CollabFloor == nil || *got.CollabFloor != 2 {
		t.Fatalf("floor: %+v", got.CollabFloor)
	}
}

func TestComments(t *testing.T) {
	s := open(t)
	sh := published(t, s, NewShare{Collab: true}, shaA)
	other := published(t, s, NewShare{Collab: true}, shaA)
	now := time.Now()
	root, err := s.AddComment(ctx, sh.ID, Comment{Version: 1, Author: "Ana", Body: "why?", Anchor: "h1", Quote: "para", CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	reply, err := s.AddComment(ctx, sh.ID, Comment{ParentID: &root.ID, Version: 1, Author: "Bob", Body: "because", CreatedAt: now})
	if err != nil || reply.Quote != "para" || reply.Anchor != "h1" || reply.ParentID == nil {
		t.Fatalf("reply: %+v %v", reply, err)
	}
	// No replies to replies, none across shares.
	if _, err := s.AddComment(ctx, sh.ID, Comment{ParentID: &reply.ID, Author: "x", Body: "y", CreatedAt: now}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("nested reply: %v", err)
	}
	if _, err := s.AddComment(ctx, other.ID, Comment{ParentID: &root.ID, Author: "x", Body: "y", CreatedAt: now}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-share reply: %v", err)
	}
	if err := s.ResolveComment(ctx, sh.ID, reply.ID, "Bob", &now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("resolving a reply: %v", err)
	}
	if err := s.ResolveComment(ctx, other.ID, root.ID, "Bob", &now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("resolving across shares: %v", err)
	}
	if err := s.ResolveComment(ctx, sh.ID, root.ID, "Bob", &now); err != nil {
		t.Fatal(err)
	}
	cs, _ := s.Comments(ctx, sh.ID)
	if len(cs) != 2 || cs[0].ResolvedAt == nil || cs[0].ResolvedBy != "Bob" {
		t.Fatalf("resolved: %+v", cs)
	}
	s.ResolveComment(ctx, sh.ID, root.ID, "Ana", nil)
	cs, _ = s.Comments(ctx, sh.ID)
	if cs[0].ResolvedAt != nil || cs[0].ResolvedBy != "" {
		t.Fatalf("reopened: %+v", cs[0])
	}
	if n, _ := s.CountComments(ctx, sh.ID); n != 2 {
		t.Fatalf("count %d", n)
	}
	if err := s.DeleteComment(ctx, other.ID, root.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete across shares: %v", err)
	}
	if err := s.DeleteComment(ctx, sh.ID, root.ID); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.CountComments(ctx, sh.ID); n != 0 {
		t.Fatalf("replies left behind: %d", n)
	}
}

func TestPendingBaseGuardsOwnerVersion(t *testing.T) {
	s := open(t)
	sh := published(t, s, NewShare{Collab: true}, shaA)
	one := 1
	if err := s.SetPendingBase(ctx, sh.ID, &one); err != nil {
		t.Fatal(err)
	}
	s.AddLinkVersion(ctx, sh.ID, 1, mdFile(shaB), "Ana")
	if _, err := s.AddVersion(ctx, sh.ID, mdFile(shaA)); !errors.Is(err, ErrConflict) {
		t.Fatalf("owner version over an unseen link edit: %v", err)
	}
	s.SetPendingBase(ctx, sh.ID, nil)
	if v, err := s.AddVersion(ctx, sh.ID, mdFile(shaA)); err != nil || v != 3 {
		t.Fatalf("unchecked owner version: %d %v", v, err)
	}
	if _, err := s.AddVersion(ctx, 9999, mdFile(shaA)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing share: %v", err)
	}
}

func TestPurgeRemovesComments(t *testing.T) {
	s := open(t)
	sh := published(t, s, NewShare{Collab: true}, shaA)
	now := time.Now()
	root, _ := s.AddComment(ctx, sh.ID, Comment{Author: "Ana", Body: "a", CreatedAt: now})
	s.AddComment(ctx, sh.ID, Comment{ParentID: &root.ID, Author: "Bob", Body: "b", CreatedAt: now})
	s.Delete(ctx, sh.ID, now.Add(-48*time.Hour))
	if _, err := s.PurgeCandidates(ctx, now); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.CountComments(ctx, sh.ID); n != 0 {
		t.Fatalf("%d comments survive the purge", n)
	}
}
