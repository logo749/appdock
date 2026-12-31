package auth

import "context"

// 请求上下文中的鉴权主体。web 中间件与 auth handlers 共用，避免包间循环依赖。
type ctxKey int

const (
	ctxUserID ctxKey = iota
	ctxRole
)

// WithUser 注入已认证的用户 ID 与 JWT 角色。
func WithUser(ctx context.Context, userID int64, role string) context.Context {
	ctx = context.WithValue(ctx, ctxUserID, userID)
	return context.WithValue(ctx, ctxRole, role)
}

// UserIDFrom 取已认证用户 ID。
func UserIDFrom(ctx context.Context) (int64, bool) {
	v, ok := ctx.Value(ctxUserID).(int64)
	return v, ok
}

// RoleFrom 取 JWT 角色（"portal" 或 "app_<slug>"）。
func RoleFrom(ctx context.Context) string {
	v, _ := ctx.Value(ctxRole).(string)
	return v
}
