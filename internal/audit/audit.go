// Package audit 提供操作审计（FR-011）：登录、账号管理、建模、发布、回滚、下架。
// 审计写入失败不阻断业务操作，但必须落服务端错误日志。
package audit

import (
	"context"
	"log/slog"
)

// 动作命名（T027 审计页按此过滤）。建模/发布类常量由 T014/T021/T026/T027 使用。
const (
	ActionLogin             = "auth.login"
	ActionChangePassword    = "auth.change_password"
	ActionAdminDenied       = "auth.admin_denied" // 非管理员触碰管理接口的越权拒绝
	ActionUserCreate        = "user.create"
	ActionUserResetPassword = "user.reset_password"
	ActionUserDisable       = "user.disable"
	ActionUserEnable        = "user.enable"
	ActionCreateTable       = "model.create_table"
	ActionAddColumn         = "model.add_column"
	ActionAppCreate         = "app.create"
	ActionUploadCreate      = "upload.create"
	ActionKeyCreate         = "key.create"
	ActionKeyRevoke         = "key.revoke"
	ActionSkillpack         = "skillpack.download"
	ActionPublish           = "app.publish"
	ActionRollback          = "app.rollback"
	ActionUnpublish         = "app.unpublish"
	ActionRepublish         = "app.republish"
	ActionDataDelete        = "data.delete" // 002 US2：网页数据管理单条删除
)

// 结果枚举（与 platform.audit_logs.result CHECK 一致）。
const (
	ResultOK     = "ok"
	ResultDenied = "denied"
	ResultError  = "error"
)

// Entry 一条审计记录。ActorID 为 nil 表示未认证主体（如未知用户名登录失败）。
type Entry struct {
	ActorID    *int64
	Action     string
	ObjectType string // user | app | table | api ...
	ObjectID   string
	Result     string
	Detail     map[string]any // 禁止写入密码/明文 key 等敏感值
}

// Writer 审计落库接口（store.Store 实现）。
type Writer interface {
	Write(ctx context.Context, e Entry) error
}

// Recorder 包装 Writer：写入失败仅记错误日志，不影响业务返回。
type Recorder struct {
	w Writer
}

// NewRecorder 构造记录器；w 为 nil 时 Record 为空操作。
func NewRecorder(w Writer) *Recorder { return &Recorder{w: w} }

// Record 落一条审计。nil 接收者安全（未装配审计时静默跳过）。
func (r *Recorder) Record(ctx context.Context, e Entry) {
	if r == nil || r.w == nil {
		return
	}
	if err := r.w.Write(ctx, e); err != nil {
		slog.ErrorContext(ctx, "审计写入失败", "action", e.Action, "object", e.ObjectType+"/"+e.ObjectID, "error", err)
	}
}

// ActorPtr 便于 handler 取 &uid。
func ActorPtr(id int64) *int64 { return &id }
