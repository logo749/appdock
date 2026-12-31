package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// APIKey 对应 platform.api_keys（明文不落库，仅 SHA-256 哈希；契约 platform-schema.sql）。
type APIKey struct {
	ID         int64      `json:"id"`
	UserID     int64      `json:"user_id"`
	Name       string     `json:"name"`
	RevokedAt  *time.Time `json:"revoked_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	CreatedAt  time.Time  `json:"created_at"`
}

const keyCols = `id, user_id, name, revoked_at, last_used_at, created_at`

func scanKey(row pgx.Row) (APIKey, error) {
	var k APIKey
	err := row.Scan(&k.ID, &k.UserID, &k.Name, &k.RevokedAt, &k.LastUsedAt, &k.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return APIKey{}, ErrNotFound
	}
	return k, err
}

// IssueAPIKey 签发新 key（一人一 key：同事务吊销该用户全部有效旧 key，即"签发即轮换"）。
func (s *Store) IssueAPIKey(ctx context.Context, userID int64, name, keyHash string) (APIKey, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return APIKey{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx,
		`UPDATE platform.api_keys SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`, userID); err != nil {
		return APIKey{}, err
	}
	k, err := scanKey(tx.QueryRow(ctx,
		`INSERT INTO platform.api_keys (user_id, name, key_hash) VALUES ($1, $2, $3) RETURNING `+keyCols,
		userID, name, keyHash))
	if err != nil {
		return APIKey{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return APIKey{}, err
	}
	return k, nil
}

// UserIDByKeyHash 以哈希查有效 key 映射用户（吊销/禁用即时生效）；顺带更新 last_used_at（容错）。
func (s *Store) UserIDByKeyHash(ctx context.Context, keyHash string) (int64, error) {
	var uid int64
	err := s.Pool.QueryRow(ctx, `
		SELECT k.user_id FROM platform.api_keys k
		JOIN platform.users u ON u.id = k.user_id
		WHERE k.key_hash = $1 AND k.revoked_at IS NULL AND u.disabled = FALSE`, keyHash).Scan(&uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	_, _ = s.Pool.Exec(ctx, `UPDATE platform.api_keys SET last_used_at = now() WHERE key_hash = $1`, keyHash)
	return uid, nil
}

// ListKeysByUser 本人 key 列表（含已吊销历史；无明文/哈希）。
func (s *Store) ListKeysByUser(ctx context.Context, userID int64) ([]APIKey, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT `+keyCols+` FROM platform.api_keys WHERE user_id = $1 ORDER BY id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]APIKey, 0)
	for rows.Next() {
		k, err := scanKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// KeyByID 按 ID 取 key（吊销操作用）。
func (s *Store) KeyByID(ctx context.Context, id int64) (APIKey, error) {
	return scanKey(s.Pool.QueryRow(ctx, `SELECT `+keyCols+` FROM platform.api_keys WHERE id = $1`, id))
}

// RevokeAPIKey 吊销（幂等：已吊销再吊销不报错）。
func (s *Store) RevokeAPIKey(ctx context.Context, id int64) error {
	tag, err := s.Pool.Exec(ctx,
		`UPDATE platform.api_keys SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		if _, err := s.KeyByID(ctx, id); err != nil {
			return err
		}
	}
	return nil
}
