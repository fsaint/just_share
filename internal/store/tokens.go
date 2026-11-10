package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"math/big"
	"strings"
	"time"
)

// Token is an API token (never includes the plaintext).
type Token struct {
	ID         int64
	UserID     int64
	Name       string
	Scopes     []string
	CreatedAt  time.Time
	LastUsedAt *time.Time
}

const tokenAlphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

func hashToken(pt string) string {
	h := sha256.Sum256([]byte(pt))
	return hex.EncodeToString(h[:])
}

// CreateToken mints a token "js_" + 32 base62 chars, storing only its sha256.
func (s *Store) CreateToken(ctx context.Context, userID int64, name string, scopes []string) (string, Token, error) {
	b := make([]byte, 32)
	max := big.NewInt(int64(len(tokenAlphabet)))
	for i := range b {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", Token{}, err
		}
		b[i] = tokenAlphabet[n.Int64()]
	}
	pt := "js_" + string(b)
	now := time.Now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO api_tokens(user_id, name, hash, scopes, created_at) VALUES (?,?,?,?,?)`,
		userID, name, hashToken(pt), strings.Join(scopes, ","), ms(now))
	if err != nil {
		return "", Token{}, err
	}
	id, _ := res.LastInsertId()
	return pt, Token{ID: id, UserID: userID, Name: name, Scopes: scopes, CreatedAt: now.UTC()}, nil
}

func scanToken(r scanner) (Token, error) {
	var t Token
	var scopes string
	var created int64
	var used sql.NullInt64
	err := r.Scan(&t.ID, &t.UserID, &t.Name, &scopes, &created, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	if scopes != "" {
		t.Scopes = strings.Split(scopes, ",")
	}
	t.CreatedAt = time.UnixMilli(created).UTC()
	t.LastUsedAt = fromMS(used)
	return t, err
}

// TokenByPlaintext looks up a non-revoked token and records its use.
func (s *Store) TokenByPlaintext(ctx context.Context, pt string) (Token, error) {
	return scanToken(s.db.QueryRowContext(ctx, `UPDATE api_tokens SET last_used_at = ? WHERE hash = ? AND revoked_at IS NULL
		RETURNING id, user_id, name, scopes, created_at, last_used_at`, ms(time.Now()), hashToken(pt)))
}

// RevokeToken revokes a token by id.
func (s *Store) RevokeToken(ctx context.Context, id int64) error {
	return s.execOne(ctx, `UPDATE api_tokens SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`, ms(time.Now()), id)
}

// ListTokens lists a user's non-revoked tokens.
func (s *Store) ListTokens(ctx context.Context, userID int64) ([]Token, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, user_id, name, scopes, created_at, last_used_at FROM api_tokens
		WHERE user_id = ? AND revoked_at IS NULL ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Token
	for rows.Next() {
		t, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
