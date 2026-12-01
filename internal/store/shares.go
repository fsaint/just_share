package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/fsaint/justshare/internal/share"
)

// Share is a row of the shares table.
type Share struct {
	ID             int64
	Slug           string
	UserID         int64
	Kind           share.Kind
	Title          string
	Visibility     string
	ExpiresAt      *time.Time
	MaxViews       *int
	ViewCount      int
	CurrentVersion int
	CreatedAt      time.Time
	UpdatedAt      time.Time
	ExpiredAt      *time.Time
	DeletedAt      *time.Time
	PurgedAt       *time.Time
	// Collab: anyone with the link may edit and comment. CollabFloor is the oldest version the
	// public history may show; it is set the first time collab is turned on and never cleared.
	Collab          bool
	BaselineVersion *int
	CollabFloor     *int
	// OwnerSeen is the newest version the owner has pulled to their own copy (js pull).
	OwnerSeen *int
}

// File is one file of a share version.
type File struct {
	Path   string `json:"path"`
	MIME   string `json:"mime"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// NewShare describes a share to create. Slug "" means random.
type NewShare struct {
	UserID    int64
	Slug      string
	Kind      share.Kind
	Title     string
	ExpiresAt *time.Time
	MaxViews  *int
	Collab    bool
}

// ListFilter narrows ListShares. Status is "", "active" or "expired".
type ListFilter struct {
	Kind     share.Kind
	Status   string
	Q        string
	Limit    int
	BeforeID int64
}

// Active reports whether a share can currently be viewed.
func Active(s Share, now time.Time) bool {
	return s.DeletedAt == nil && s.ExpiredAt == nil &&
		(s.ExpiresAt == nil || s.ExpiresAt.After(now)) &&
		(s.MaxViews == nil || s.ViewCount < *s.MaxViews)
}

const shareCols = `id, slug, user_id, kind, title, visibility, expires_at, max_views, view_count, current_version, created_at, updated_at, expired_at, deleted_at, purged_at, collab, baseline_version, collab_floor, owner_seen`

type scanner interface{ Scan(...any) error }

func scanShare(r scanner) (Share, error) {
	var s Share
	var kind string
	var exp, expd, del, pur sql.NullInt64
	var maxv, base, floor, seen sql.NullInt64
	var created, updated int64
	err := r.Scan(&s.ID, &s.Slug, &s.UserID, &kind, &s.Title, &s.Visibility, &exp, &maxv, &s.ViewCount, &s.CurrentVersion, &created, &updated, &expd, &del, &pur,
		&s.Collab, &base, &floor, &seen)
	if errors.Is(err, sql.ErrNoRows) {
		return s, ErrNotFound
	}
	if err != nil {
		return s, err
	}
	s.Kind = share.Kind(kind)
	s.ExpiresAt, s.ExpiredAt, s.DeletedAt, s.PurgedAt = fromMS(exp), fromMS(expd), fromMS(del), fromMS(pur)
	if maxv.Valid {
		n := int(maxv.Int64)
		s.MaxViews = &n
	}
	s.BaselineVersion, s.CollabFloor, s.OwnerSeen = intPtr(base), intPtr(floor), intPtr(seen)
	s.CreatedAt = time.UnixMilli(created).UTC()
	s.UpdatedAt = time.UnixMilli(updated).UTC()
	return s, nil
}

func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

// CreateShare inserts a share (not yet finalized: CurrentVersion 0).
func (s *Store) CreateShare(ctx context.Context, n NewShare) (Share, error) {
	now := ms(time.Now())
	var maxv any
	if n.MaxViews != nil {
		maxv = *n.MaxViews
	}
	var floor any
	if n.Collab {
		floor = 1
	}
	for attempt := 0; attempt < 5; attempt++ {
		slug := n.Slug
		if slug == "" {
			slug = share.NewSlug()
		}
		row := s.db.QueryRowContext(ctx, `INSERT INTO shares(slug, user_id, kind, title, expires_at, max_views, created_at, updated_at, collab, collab_floor)
			VALUES (?,?,?,?,?,?,?,?,?,?) RETURNING `+shareCols,
			slug, n.UserID, string(n.Kind), n.Title, msPtr(n.ExpiresAt), maxv, now, now, n.Collab, floor)
		sh, err := scanShare(row)
		if isUnique(err) {
			if n.Slug != "" {
				return Share{}, ErrSlugTaken
			}
			continue
		}
		return sh, err
	}
	return Share{}, errors.New("could not allocate a unique slug")
}

// ShareBySlug returns a non-deleted share (including expired and unfinalized ones).
func (s *Store) ShareBySlug(ctx context.Context, slug string) (Share, error) {
	return scanShare(s.db.QueryRowContext(ctx, `SELECT `+shareCols+` FROM shares WHERE slug = ? AND deleted_at IS NULL`, slug))
}

// SetPending stores the declared file list until finalize.
func (s *Store) SetPending(ctx context.Context, shareID int64, files []File) error {
	b, err := json.Marshal(files)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE shares SET pending_files = ? WHERE id = ?`, string(b), shareID)
	return err
}

// Pending returns the declared-but-not-finalized files.
func (s *Store) Pending(ctx context.Context, shareID int64) ([]File, error) {
	var raw sql.NullString
	if err := s.db.QueryRowContext(ctx, `SELECT pending_files FROM shares WHERE id = ?`, shareID).Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if !raw.Valid || raw.String == "" {
		return nil, nil
	}
	var files []File
	return files, json.Unmarshal([]byte(raw.String), &files)
}

// AddVersion records a new version published by the owner: bumps blob refcounts, clears pending
// and resets the Changes baseline to this version. It returns ErrConflict when a pending base was
// recorded (SetPendingBase) and the share has moved past it.
func (s *Store) AddVersion(ctx context.Context, shareID int64, files []File) (int, error) {
	return s.addVersion(ctx, shareID, -1, files, "", "owner")
}

// AddLinkVersion records a version saved from the share page by author. It returns ErrConflict
// when base is no longer the current version.
func (s *Store) AddLinkVersion(ctx context.Context, shareID int64, base int, files []File, author string) (int, error) {
	return s.addVersion(ctx, shareID, base, files, author, "link")
}

func (s *Store) addVersion(ctx context.Context, shareID int64, base int, files []File, author, origin string) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	now := ms(time.Now())
	var v int
	q := `UPDATE shares SET current_version = current_version + 1, updated_at = ?, pending_files = NULL, pending_base = NULL, baseline_version = NULL
		WHERE id = ? AND deleted_at IS NULL AND (pending_base IS NULL OR pending_base = current_version) RETURNING current_version`
	args := []any{now, shareID}
	if origin == "link" {
		q = `UPDATE shares SET current_version = current_version + 1, updated_at = ?
			WHERE id = ? AND deleted_at IS NULL AND current_version = ? RETURNING current_version`
		args = append(args, base)
	}
	if err := tx.QueryRowContext(ctx, q, args...).Scan(&v); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			var n int
			if origin == "link" || tx.QueryRowContext(ctx, `SELECT 1 FROM shares WHERE id = ? AND deleted_at IS NULL`, shareID).Scan(&n) == nil {
				return 0, ErrConflict // the share moved on since base (or since the owner's upload was checked)
			}
			return 0, ErrNotFound
		}
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO share_versions(share_id, version, created_at, author, origin) VALUES (?,?,?,?,?)`, shareID, v, now, author, origin)
	if err != nil {
		return 0, err
	}
	vid, _ := res.LastInsertId()
	for _, f := range files {
		if _, err := tx.ExecContext(ctx, `INSERT INTO files(share_version_id, path, mime, size, sha256) VALUES (?,?,?,?,?)`, vid, f.Path, f.MIME, f.Size, f.SHA256); err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO blobs(sha256, size, refcount, created_at) VALUES (?,?,1,?)
			ON CONFLICT(sha256) DO UPDATE SET refcount = refcount + 1`, f.SHA256, f.Size, now); err != nil {
			return 0, err
		}
	}
	return v, tx.Commit()
}

// Files returns the files of a share version, ordered by path.
func (s *Store) Files(ctx context.Context, shareID int64, version int) ([]File, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT f.path, f.mime, f.sha256, f.size FROM files f
		JOIN share_versions v ON v.id = f.share_version_id WHERE v.share_id = ? AND v.version = ? ORDER BY f.path`, shareID, version)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []File
	for rows.Next() {
		var f File
		if err := rows.Scan(&f.Path, &f.MIME, &f.SHA256, &f.Size); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// ListShares lists a user's finalized, non-deleted shares, newest first.
func (s *Store) ListShares(ctx context.Context, userID int64, f ListFilter, now time.Time) ([]Share, error) {
	q := `SELECT ` + shareCols + ` FROM shares WHERE user_id = ? AND deleted_at IS NULL AND current_version >= 1`
	args := []any{userID}
	active := `(expired_at IS NULL AND (expires_at IS NULL OR expires_at > ?) AND (max_views IS NULL OR view_count < max_views))`
	switch f.Status {
	case "active":
		q += ` AND ` + active
		args = append(args, ms(now))
	case "expired":
		q += ` AND NOT ` + active
		args = append(args, ms(now))
	}
	if f.Kind != "" {
		q += ` AND kind = ?`
		args = append(args, string(f.Kind))
	}
	if f.Q != "" {
		q += ` AND (title LIKE ? OR slug LIKE ?)`
		like := "%" + f.Q + "%"
		args = append(args, like, like)
	}
	if f.BeforeID > 0 {
		q += ` AND id < ?`
		args = append(args, f.BeforeID)
	}
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Share
	for rows.Next() {
		sh, err := scanShare(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sh)
	}
	return out, rows.Err()
}

func (s *Store) execOne(ctx context.Context, q string, args ...any) error {
	res, err := s.db.ExecContext(ctx, q, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Expire marks a share expired now.
func (s *Store) Expire(ctx context.Context, shareID int64, now time.Time) error {
	return s.execOne(ctx, `UPDATE shares SET expired_at = COALESCE(expired_at, ?), updated_at = ? WHERE id = ? AND deleted_at IS NULL`, ms(now), ms(now), shareID)
}

// Revive clears all expiry. Returns ErrGone if the blobs were purged.
func (s *Store) Revive(ctx context.Context, shareID int64) error {
	var purged sql.NullInt64
	if err := s.db.QueryRowContext(ctx, `SELECT purged_at FROM shares WHERE id = ? AND deleted_at IS NULL`, shareID).Scan(&purged); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if purged.Valid {
		return ErrGone
	}
	return s.execOne(ctx, `UPDATE shares SET expired_at = NULL, expires_at = NULL, max_views = NULL, updated_at = ? WHERE id = ?`, ms(time.Now()), shareID)
}

// Delete soft-deletes a share; blobs are purged after the grace period.
func (s *Store) Delete(ctx context.Context, shareID int64, now time.Time) error {
	return s.execOne(ctx, `UPDATE shares SET deleted_at = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`, ms(now), ms(now), shareID)
}

// Update changes title and/or expiry. A nil outer pointer leaves the field unchanged;
// a non-nil outer pointer to a nil inner pointer clears it.
func (s *Store) Update(ctx context.Context, shareID int64, title *string, expiresAt **time.Time, maxViews **int) error {
	sets := []string{"updated_at = ?"}
	args := []any{ms(time.Now())}
	if title != nil {
		sets = append(sets, "title = ?")
		args = append(args, *title)
	}
	if expiresAt != nil {
		sets = append(sets, "expires_at = ?")
		args = append(args, msPtr(*expiresAt))
	}
	if maxViews != nil {
		sets = append(sets, "max_views = ?")
		if *maxViews == nil {
			args = append(args, nil)
		} else {
			args = append(args, **maxViews)
		}
	}
	args = append(args, shareID)
	return s.execOne(ctx, `UPDATE shares SET `+strings.Join(sets, ", ")+` WHERE id = ? AND deleted_at IS NULL`, args...)
}

// ConsumeView atomically counts a view on an active, finalized share.
func (s *Store) ConsumeView(ctx context.Context, slug string, isAgent bool, referrer string, now time.Time) (Share, error) {
	t := ms(now)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Share{}, err
	}
	defer tx.Rollback()
	sh, err := scanShare(tx.QueryRowContext(ctx, `UPDATE shares SET view_count = view_count + 1,
		expired_at = CASE WHEN max_views IS NOT NULL AND view_count + 1 >= max_views THEN ? ELSE expired_at END
		WHERE slug = ? AND deleted_at IS NULL AND current_version >= 1 AND expired_at IS NULL
		  AND (expires_at IS NULL OR expires_at > ?) AND (max_views IS NULL OR view_count < max_views)
		RETURNING `+shareCols, t, slug, t))
	if errors.Is(err, ErrNotFound) {
		tx.Rollback()
		cur, err := s.ShareBySlug(ctx, slug)
		if err != nil {
			return Share{}, err
		}
		if cur.CurrentVersion < 1 {
			return Share{}, ErrNotFound
		}
		return cur, ErrGone
	}
	if err != nil {
		return Share{}, err
	}
	agent := 0
	if isAgent {
		agent = 1
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO views(share_id, ts, referrer, is_agent) VALUES (?,?,?,?)`, sh.ID, t, referrer, agent); err != nil {
		return Share{}, err
	}
	return sh, tx.Commit()
}

// PurgeCandidates marks shares that expired or were deleted before `before` as purged,
// decrements their blob refcounts, and returns shas no longer referenced.
func (s *Store) PurgeCandidates(ctx context.Context, before time.Time) ([]string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	b := ms(before)
	rows, err := tx.QueryContext(ctx, `SELECT id FROM shares WHERE purged_at IS NULL AND current_version >= 1 AND
		(expired_at < ? OR deleted_at < ? OR expires_at < ?)`, b, b, b)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	now := ms(time.Now())
	for _, id := range ids {
		// Decrement once per file row that references the blob.
		if _, err := tx.ExecContext(ctx, `UPDATE blobs SET refcount = refcount - (
			SELECT count(*) FROM files f JOIN share_versions v ON v.id = f.share_version_id WHERE v.share_id = ? AND f.sha256 = blobs.sha256)
			WHERE sha256 IN (SELECT f.sha256 FROM files f JOIN share_versions v ON v.id = f.share_version_id WHERE v.share_id = ?)`, id, id); err != nil {
			return nil, err
		}
		for _, q := range []string{`DELETE FROM comments WHERE share_id = ? AND parent_id IS NOT NULL`, `DELETE FROM comments WHERE share_id = ?`} {
			if _, err := tx.ExecContext(ctx, q, id); err != nil {
				return nil, err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE shares SET purged_at = ? WHERE id = ?`, now, id); err != nil {
			return nil, err
		}
	}
	rows, err = tx.QueryContext(ctx, `DELETE FROM blobs WHERE refcount <= 0 RETURNING sha256`)
	if err != nil {
		return nil, err
	}
	var shas []string
	for rows.Next() {
		var sha string
		rows.Scan(&sha)
		shas = append(shas, sha)
	}
	rows.Close()
	return shas, tx.Commit()
}
