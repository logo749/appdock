package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// App 对应 platform.apps（契约 platform-schema.sql）。
type App struct {
	ID             int64     `json:"id"`
	Slug           string    `json:"slug"`
	DisplayName    string    `json:"display_name"`
	Description    string    `json:"description"`
	Icon           string    `json:"icon"`
	OwnerID        int64     `json:"owner_id"`
	Status         string    `json:"status"` // draft | published | unpublished
	CurrentVersion *int      `json:"current_version"`
	CreatedAt      time.Time `json:"created_at"`
}

// MineApp 本人应用摘要（MCP list_my_apps 用，含建表数）。
type MineApp struct {
	App
	TablesCount int `json:"tables_count"`
}

const appCols = `id, slug, display_name, description, icon, owner_id, status, current_version, created_at`

func scanApp(row pgx.Row) (App, error) {
	var a App
	err := row.Scan(&a.ID, &a.Slug, &a.DisplayName, &a.Description, &a.Icon, &a.OwnerID, &a.Status, &a.CurrentVersion, &a.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return App{}, ErrNotFound
	}
	if err != nil {
		return App{}, err
	}
	return a, nil
}

// CreateApp 注册应用（status 走表默认 draft）。slug/display/desc 合法性由 Service 先校验，DB CHECK 兜底。
func (s *Store) CreateApp(ctx context.Context, slug, displayName, description string, ownerID int64) (App, error) {
	row := s.Pool.QueryRow(ctx,
		`INSERT INTO platform.apps (slug, display_name, description, owner_id) VALUES ($1, $2, $3, $4) RETURNING `+appCols,
		slug, displayName, description, ownerID)
	a, err := scanApp(row)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505":
			return App{}, ErrConflict
		case "23514":
			return App{}, ErrValidation
		}
	}
	return a, err
}

// AppBySlug 按 slug 精确查找。
func (s *Store) AppBySlug(ctx context.Context, slug string) (App, error) {
	return scanApp(s.Pool.QueryRow(ctx, `SELECT `+appCols+` FROM platform.apps WHERE slug = $1`, slug))
}

// SetAppStatus 切换应用状态（T027 下架/重新上架；数据与版本不动）。
func (s *Store) SetAppStatus(ctx context.Context, appID int64, status string) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE platform.apps SET status = $2 WHERE id = $1`, appID, status)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListVisibleApps 门户可见应用：已上架（全员）+ 本人 draft/unpublished；admin 可见全部。
func (s *Store) ListVisibleApps(ctx context.Context, userID int64, isAdmin bool) ([]App, error) {
	var rows pgx.Rows
	var err error
	if isAdmin {
		rows, err = s.Pool.Query(ctx, `SELECT `+appCols+` FROM platform.apps ORDER BY id`)
	} else {
		rows, err = s.Pool.Query(ctx,
			`SELECT `+appCols+` FROM platform.apps WHERE status = 'published' OR owner_id = $1 ORDER BY id`, userID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]App, 0)
	for rows.Next() {
		a, err := scanApp(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ListMyApps 本人应用（含建表数，MCP list_my_apps）。
func (s *Store) ListMyApps(ctx context.Context, userID int64) ([]MineApp, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT a.id, a.slug, a.display_name, a.description, a.icon, a.owner_id, a.status, a.current_version, a.created_at,
		        count(t.id) AS tables_count
		 FROM platform.apps a LEFT JOIN platform.app_tables t ON t.app_id = a.id
		 WHERE a.owner_id = $1 GROUP BY a.id ORDER BY a.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]MineApp, 0)
	for rows.Next() {
		var m MineApp
		if err := rows.Scan(&m.ID, &m.Slug, &m.DisplayName, &m.Description, &m.Icon, &m.OwnerID, &m.Status, &m.CurrentVersion, &m.CreatedAt, &m.TablesCount); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
