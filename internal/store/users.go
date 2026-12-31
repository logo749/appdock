package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// 存储层哨兵错误：handler 据此映射 404/409/400。
var (
	ErrNotFound   = errors.New("记录不存在")
	ErrConflict   = errors.New("唯一约束冲突")
	ErrValidation = errors.New("字段不合法（DB 约束拒绝）")
)

// User 对应 platform.users（契约 platform-schema.sql）。
type User struct {
	ID                 int64     `json:"id"`
	Username           string    `json:"username"`
	PasswordHash       string    `json:"-"`
	Role               string    `json:"role"` // admin | member
	Disabled           bool      `json:"disabled"`
	MustChangePassword bool      `json:"must_change_password"`
	CreatedAt          time.Time `json:"created_at"`
}

const userCols = `id, username, password_hash, role, disabled, must_change_password, created_at`

func scanUser(row pgx.Row) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.Disabled, &u.MustChangePassword, &u.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, err
	}
	return u, nil
}

// CreateUser 建号（must_change_password 走表默认 TRUE）。
// username/role 合法性由 handler 先校验，DB CHECK 兜底（23514 → 参数错误）。
func (s *Store) CreateUser(ctx context.Context, username, role, passwordHash string) (User, error) {
	row := s.Pool.QueryRow(ctx,
		`INSERT INTO platform.users (username, role, password_hash) VALUES ($1, $2, $3) RETURNING `+userCols,
		username, role, passwordHash)
	u, err := scanUser(row)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505":
			return User{}, ErrConflict
		case "23514":
			return User{}, fmt.Errorf("字段不合法（DB 约束拒绝）: %w", err)
		}
	}
	return u, err
}

// UserByUsername 按用户名精确查找。
func (s *Store) UserByUsername(ctx context.Context, username string) (User, error) {
	return scanUser(s.Pool.QueryRow(ctx, `SELECT `+userCols+` FROM platform.users WHERE username = $1`, username))
}

// UserByID 按主键查找。
func (s *Store) UserByID(ctx context.Context, id int64) (User, error) {
	return scanUser(s.Pool.QueryRow(ctx, `SELECT `+userCols+` FROM platform.users WHERE id = $1`, id))
}

// UserStatus 实现 web.UserLookup：鉴权中间件即时校验禁用/强制改密位。
func (s *Store) UserStatus(ctx context.Context, userID int64) (disabled, mustChange bool, err error) {
	err = s.Pool.QueryRow(ctx,
		`SELECT disabled, must_change_password FROM platform.users WHERE id = $1`, userID).
		Scan(&disabled, &mustChange)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, ErrNotFound
	}
	return disabled, mustChange, err
}

// ListUsers 分页列出用户（page 从 1 起），返回当页与总数。
func (s *Store) ListUsers(ctx context.Context, page, pageSize int) ([]User, int, error) {
	var total int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM platform.users`).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.Pool.Query(ctx,
		`SELECT `+userCols+` FROM platform.users ORDER BY id LIMIT $1 OFFSET $2`,
		pageSize, (page-1)*pageSize)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	users := make([]User, 0)
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, 0, err
		}
		users = append(users, u)
	}
	return users, total, rows.Err()
}

// UpdatePassword 更新密码哈希并设置强制改密位。
func (s *Store) UpdatePassword(ctx context.Context, id int64, passwordHash string, mustChange bool) error {
	tag, err := s.Pool.Exec(ctx,
		`UPDATE platform.users SET password_hash = $2, must_change_password = $3 WHERE id = $1`,
		id, passwordHash, mustChange)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SetDisabled 禁用/启用账号（已签 JWT 由中间件查 disabled 位即时生效）。
func (s *Store) SetDisabled(ctx context.Context, id int64, disabled bool) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE platform.users SET disabled = $2 WHERE id = $1`, id, disabled)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// EnsureInitialAdmin 仅在用户表为空时创建初始管理员 admin（首登强制改密）。
// 由部署入口以 APPDOCK_INITIAL_ADMIN_PASSWORD 触发（install.sh T029 生成并传入）；幂等。
func (s *Store) EnsureInitialAdmin(ctx context.Context, passwordHash string) (bool, error) {
	var count int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM platform.users`).Scan(&count); err != nil {
		return false, err
	}
	if count > 0 {
		return false, nil
	}
	if _, err := s.CreateUser(ctx, "admin", "admin", passwordHash); err != nil {
		if errors.Is(err, ErrConflict) { // 并发初始化竞争：视为已存在
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// UsernamesByIDs 批量取用户名（US4 门户元信息负责人展示）。
func (s *Store) UsernamesByIDs(ctx context.Context, ids []int64) (map[int64]string, error) {
	out := make(map[int64]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.Pool.Query(ctx, `SELECT id, username FROM platform.users WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = name
	}
	return out, rows.Err()
}
