package store

import (
	"context"
	"strconv"
	"time"

	"github.com/logo749/appdock/internal/audit"
)

// AuditRecord 对应 platform.audit_logs 一行。
type AuditRecord struct {
	ID         int64          `json:"id"`
	ActorID    *int64         `json:"actor_id"`
	Action     string         `json:"action"`
	ObjectType string         `json:"object_type"`
	ObjectID   string         `json:"object_id"`
	Result     string         `json:"result"`
	Detail     map[string]any `json:"detail"`
	CreatedAt  time.Time      `json:"created_at"`
}

// Write 实现 audit.Writer：落一条审计。
func (s *Store) Write(ctx context.Context, e audit.Entry) error {
	detail := e.Detail
	if detail == nil {
		detail = map[string]any{}
	}
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO platform.audit_logs (actor_id, action, object_type, object_id, result, detail)
		 VALUES ($1, $2, $3, $4, $5, $6)`,
		e.ActorID, e.Action, e.ObjectType, e.ObjectID, e.Result, detail)
	return err
}

// ListAppAudit 按应用取发布类日志（T028 get_logs publish）：object_type='app'、
// action 限发布/回滚/下架/上架（含校验失败 error 记录），新→旧，limit 截断。
func (s *Store) ListAppAudit(ctx context.Context, slugs []string, limit int) ([]AuditRecord, error) {
	if len(slugs) == 0 {
		return []AuditRecord{}, nil
	}
	rows, err := s.Pool.Query(ctx,
		`SELECT id, actor_id, action, object_type, object_id, result, detail, created_at
		 FROM platform.audit_logs
		 WHERE object_type = 'app' AND object_id = ANY($1)
		   AND action IN ('app.publish', 'app.rollback', 'app.unpublish', 'app.republish')
		 ORDER BY id DESC LIMIT $2`, slugs, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AuditRecord, 0)
	for rows.Next() {
		var r AuditRecord
		if err := rows.Scan(&r.ID, &r.ActorID, &r.Action, &r.ObjectType, &r.ObjectID, &r.Result, &r.Detail, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListAudit 分页审计查询（T027 审计页用）：action 精确匹配、actorID 可选过滤；page 从 1 起。
func (s *Store) ListAudit(ctx context.Context, action string, actorID *int64, page, pageSize int) ([]AuditRecord, int, error) {
	itoa := strconv.Itoa
	where := "WHERE TRUE"
	args := []any{}
	if action != "" {
		args = append(args, action)
		where += " AND action = $" + itoa(len(args))
	}
	if actorID != nil {
		args = append(args, *actorID)
		where += " AND actor_id = $" + itoa(len(args))
	}
	var total int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM platform.audit_logs `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, pageSize, (page-1)*pageSize)
	rows, err := s.Pool.Query(ctx,
		`SELECT id, actor_id, action, object_type, object_id, result, detail, created_at
		 FROM platform.audit_logs `+where+` ORDER BY id DESC LIMIT $`+itoa(len(args)-1)+` OFFSET $`+itoa(len(args)),
		args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]AuditRecord, 0)
	for rows.Next() {
		var r AuditRecord
		if err := rows.Scan(&r.ID, &r.ActorID, &r.Action, &r.ObjectType, &r.ObjectID, &r.Result, &r.Detail, &r.CreatedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, r)
	}
	return out, total, rows.Err()
}
