package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// UploadSession 对应 platform.upload_sessions（一次性上传会话，契约 platform-schema.sql）。
type UploadSession struct {
	ID        string     `json:"id"` // UUID
	UserID    int64      `json:"user_id"`
	AppID     int64      `json:"app_id"`
	TokenHash string     `json:"-"` // 不落出参
	SizeBytes int64      `json:"size_bytes"`
	ExpiresAt time.Time  `json:"expires_at"`
	UsedAt    *time.Time `json:"used_at"`
	CreatedAt time.Time  `json:"created_at"`
}

const uploadCols = `id, user_id, app_id, token_hash, size_bytes, expires_at, used_at, created_at`

func scanUpload(row pgx.Row) (UploadSession, error) {
	var u UploadSession
	err := row.Scan(&u.ID, &u.UserID, &u.AppID, &u.TokenHash, &u.SizeBytes, &u.ExpiresAt, &u.UsedAt, &u.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return UploadSession{}, ErrNotFound
	}
	return u, err
}

// CreateUploadSession 落一条上传会话（id/token 由 Service 生成）。
func (s *Store) CreateUploadSession(ctx context.Context, u UploadSession) error {
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO platform.upload_sessions (id, user_id, app_id, token_hash, size_bytes, expires_at)
		 VALUES ($1, $2, $3, $4, $5, $6)`,
		u.ID, u.UserID, u.AppID, u.TokenHash, u.SizeBytes, u.ExpiresAt)
	return err
}

// UploadSessionByID 按 UUID 取会话（错误分类用）。
func (s *Store) UploadSessionByID(ctx context.Context, id string) (UploadSession, error) {
	return scanUpload(s.Pool.QueryRow(ctx, `SELECT `+uploadCols+` FROM platform.upload_sessions WHERE id = $1`, id))
}

// ClaimUploadSession 原子核销：token 匹配 + 未用 + 未过期才置 used_at（一次性/并发安全）。
// 无行返回 ErrNotFound，调用方再按 ID 分类（错 token/已用/过期）。
func (s *Store) ClaimUploadSession(ctx context.Context, id, tokenHash string) (UploadSession, error) {
	return scanUpload(s.Pool.QueryRow(ctx,
		`UPDATE platform.upload_sessions SET used_at = now()
		 WHERE id = $1 AND token_hash = $2 AND used_at IS NULL AND expires_at > now()
		 RETURNING `+uploadCols, id, tokenHash))
}

// ListTableNames 本应用已建表名（发布校验 tables ⊆ 本应用，读 app_tables 镜像）。
func (s *Store) ListTableNames(ctx context.Context, appID int64) ([]string, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT table_name FROM platform.app_tables WHERE app_id = $1 ORDER BY table_name`, appID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
