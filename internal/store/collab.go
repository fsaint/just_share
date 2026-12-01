package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Version is one saved version of a share.
type Version struct {
	N         int
	Author    string
	Origin    string // "owner" (published with a token) or "link" (saved from the share page)
	CreatedAt time.Time
}

// Comment is a comment on a collab share. ParentID is set on replies; only roots carry resolution.
// Anchor identifies the block the thread is attached to (a hash of its source; "" for the whole
// document) and Quote is a short excerpt of that block for display.

type Comment struct {
	ID         int64
	ParentID   *int64
	Version    int
	Author     string
	Body       string
	Anchor     string
	Quote      string
	CreatedAt  time.Time
	ResolvedAt *time.Time
	ResolvedBy string
}

// Versions lists a share's versions, oldest first.
func (s *Store) Versions(ctx context.Context, shareID int64) ([]Version, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT version, author, origin, created_at FROM share_versions WHERE share_id = ? ORDER BY version`, shareID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Version
	for rows.Next() {
		var v Version
		var created int64
		if err := rows.Scan(&v.N, &v.Author, &v.Origin, &created); err != nil {
			return nil, err
		}
		v.CreatedAt = time.UnixMilli(created).UTC()
		out = append(out, v)
	}
	return out, rows.Err()
}

// SetCollab turns link editing on or off. The first time it is turned on, the history floor
// is fixed at the current version: earlier versions were never public.
func (s *Store) SetCollab(ctx context.Context, shareID int64, on bool) error {
	if !on {
		return s.execOne(ctx, `UPDATE shares SET collab = 0, updated_at = ? WHERE id = ? AND deleted_at IS NULL`, ms(time.Now()), shareID)
	}
	return s.execOne(ctx, `UPDATE shares SET collab = 1, collab_floor = COALESCE(collab_floor, MAX(current_version, 1)), updated_at = ?
		WHERE id = ? AND deleted_at IS NULL`, ms(time.Now()), shareID)
}

// SetBaseline sets (or with nil clears) the version the Changes view compares against.
func (s *Store) SetBaseline(ctx context.Context, shareID int64, v *int) error {
	var arg any
	if v != nil {
		arg = *v
	}
	return s.execOne(ctx, `UPDATE shares SET baseline_version = ? WHERE id = ? AND deleted_at IS NULL`, arg, shareID)
}

const commentCols = `id, parent_id, version, author, body, anchor, quote, created_at, resolved_at, resolved_by`

func scanComment(r scanner) (Comment, error) {
	var c Comment
	var parent, resolved sql.NullInt64
	var created int64
	err := r.Scan(&c.ID, &parent, &c.Version, &c.Author, &c.Body, &c.Anchor, &c.Quote, &created, &resolved, &c.ResolvedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	if parent.Valid {
		c.ParentID = &parent.Int64
	}
	c.CreatedAt, c.ResolvedAt = time.UnixMilli(created).UTC(), fromMS(resolved)
	return c, nil
}

// AddComment stores a comment. A reply's parent must be a root comment of the same share
// (ErrNotFound otherwise); a reply takes its parent's anchor and quote.
func (s *Store) AddComment(ctx context.Context, shareID int64, c Comment) (Comment, error) {
	var parent any
	if c.ParentID != nil {
		err := s.db.QueryRowContext(ctx, `SELECT anchor, quote FROM comments WHERE id = ? AND share_id = ? AND parent_id IS NULL`, *c.ParentID, shareID).Scan(&c.Anchor, &c.Quote)
		if errors.Is(err, sql.ErrNoRows) {
			return Comment{}, ErrNotFound
		} else if err != nil {
			return Comment{}, err
		}
		parent = *c.ParentID
	}
	return scanComment(s.db.QueryRowContext(ctx, `INSERT INTO comments(share_id, parent_id, version, author, body, anchor, quote, created_at)
		VALUES (?,?,?,?,?,?,?,?) RETURNING `+commentCols, shareID, parent, c.Version, c.Author, c.Body, c.Anchor, c.Quote, ms(c.CreatedAt)))
}

// Comments lists a share's comments, oldest first.
func (s *Store) Comments(ctx context.Context, shareID int64) ([]Comment, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+commentCols+` FROM comments WHERE share_id = ? ORDER BY id`, shareID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Comment{}
	for rows.Next() {
		c, err := scanComment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// CountComments counts a share's comments, replies included.
func (s *Store) CountComments(ctx context.Context, shareID int64) (int, error) {
	var n int
	return n, s.db.QueryRowContext(ctx, `SELECT count(*) FROM comments WHERE share_id = ?`, shareID).Scan(&n)
}

// ResolveComment resolves a root comment at the given time, or reopens it when at is nil.
func (s *Store) ResolveComment(ctx context.Context, shareID, id int64, by string, at *time.Time) error {
	if at == nil {
		by = ""
	}
	return s.execOne(ctx, `UPDATE comments SET resolved_at = ?, resolved_by = ? WHERE id = ? AND share_id = ? AND parent_id IS NULL`, msPtr(at), by, id, shareID)
}

// DeleteComment removes a comment and, for a root, its replies.
func (s *Store) DeleteComment(ctx context.Context, shareID, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM comments WHERE parent_id = ? AND share_id = ?`, id, shareID); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM comments WHERE id = ? AND share_id = ?`, id, shareID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

// SetPendingBase records the version an owner's pending upload was checked against, so that
// finalize can refuse it if an edit from the link landed in between. nil means no check.
func (s *Store) SetPendingBase(ctx context.Context, shareID int64, base *int) error {
	var arg any
	if base != nil {
		arg = *base
	}
	return s.execOne(ctx, `UPDATE shares SET pending_base = ? WHERE id = ? AND deleted_at IS NULL`, arg, shareID)
}

// SetOwnerSeen records that the owner's own copy includes everything up to version v.
func (s *Store) SetOwnerSeen(ctx context.Context, shareID int64, v int) error {
	return s.execOne(ctx, `UPDATE shares SET owner_seen = MAX(COALESCE(owner_seen, 0), ?) WHERE id = ? AND deleted_at IS NULL`, v, shareID)
}
