package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// AppVersion 对应 platform.app_versions（契约 platform-schema.sql）。
type AppVersion struct {
	ID        int64           `json:"id"`
	AppID     int64           `json:"app_id"`
	Version   int             `json:"version"`
	Semver    string          `json:"semver"`
	Channel   string          `json:"channel"` // mcp | web
	Manifest  json.RawMessage `json:"manifest"`
	DirPath   string          `json:"dir_path"`
	CreatedBy int64           `json:"created_by"`
	CreatedAt time.Time       `json:"created_at"`
}

const versionCols = `id, app_id, version, semver, channel, manifest, dir_path, created_by, created_at`

func scanVersion(row pgx.Row) (AppVersion, error) {
	var v AppVersion
	err := row.Scan(&v.ID, &v.AppID, &v.Version, &v.Semver, &v.Channel, &v.Manifest, &v.DirPath, &v.CreatedBy, &v.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return AppVersion{}, ErrNotFound
	}
	return v, err
}

// NextVersion 下一版本号（调用方须持每应用互斥锁）。
func (s *Store) NextVersion(ctx context.Context, appID int64) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, `SELECT COALESCE(MAX(version), 0) + 1 FROM platform.app_versions WHERE app_id = $1`, appID).Scan(&n)
	return n, err
}

// PublishVersion 同事务落版本记录并切换 apps.current_version/status（原子提交点）。
func (s *Store) PublishVersion(ctx context.Context, v AppVersion, status string) (AppVersion, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return AppVersion{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	row := tx.QueryRow(ctx,
		`INSERT INTO platform.app_versions (app_id, version, semver, channel, manifest, dir_path, created_by)
		 VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING `+versionCols,
		v.AppID, v.Version, v.Semver, v.Channel, v.Manifest, v.DirPath, v.CreatedBy)
	out, err := scanVersion(row)
	if err != nil {
		return AppVersion{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE platform.apps SET current_version = $2, status = $3 WHERE id = $1`, v.AppID, v.Version, status); err != nil {
		return AppVersion{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return AppVersion{}, err
	}
	return out, nil
}

// ListVersions 版本历史（新→旧）。
func (s *Store) ListVersions(ctx context.Context, appID int64) ([]AppVersion, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+versionCols+` FROM platform.app_versions WHERE app_id = $1 ORDER BY version DESC`, appID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AppVersion, 0)
	for rows.Next() {
		v, err := scanVersion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// VersionByNumber 按版本号取记录（回滚用，T026）。
func (s *Store) VersionByNumber(ctx context.Context, appID int64, version int) (AppVersion, error) {
	return scanVersion(s.Pool.QueryRow(ctx,
		`SELECT `+versionCols+` FROM platform.app_versions WHERE app_id = $1 AND version = $2`, appID, version))
}

// SetAppCurrent 仅切换 current_version（回滚软链配套，T026；不改 status）。
func (s *Store) SetAppCurrent(ctx context.Context, appID int64, version int) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE platform.apps SET current_version = $2 WHERE id = $1`, appID, version)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteVersion 删除版本记录（GC 用，T026；调用方负责先删目录并确保护留规则）。
func (s *Store) DeleteVersion(ctx context.Context, appID int64, version int) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM platform.app_versions WHERE app_id = $1 AND version = $2`, appID, version)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
