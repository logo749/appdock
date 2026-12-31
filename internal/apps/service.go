// Package apps 提供应用注册与归属/可见性规则（FR-005/010，契约 rest-api.md 与 mcp-tools.md）。
// REST 与 MCP 共用本 Service，保证两通道行为一致。
package apps

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"

	"github.com/logo749/appdock/internal/audit"
	"github.com/logo749/appdock/internal/store"
)

// slugRe 契约：^[a-z][a-z0-9-]{1,39}$（DB CHECK 兜底）。
var slugRe = regexp.MustCompile(`^[a-z][a-z0-9-]{1,39}$`)

// Error 业务错误：Code 取平台码（VALIDATION/CONFLICT/NOT_FOUND/FORBIDDEN_APP）。
// Error() 输出统一 JSON——MCP 工具错误经 go-sdk 转为 IsError 结果文本，Agent 可直接解析 code/message。
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string {
	b, _ := json.Marshal(map[string]any{"error": map[string]string{"code": e.Code, "message": e.Message}})
	return string(b)
}

func errf(code, message string) *Error { return &Error{Code: code, Message: message} }

// Service 应用注册服务。
type Service struct {
	st        *store.Store
	audit     *audit.Recorder
	provision func(ctx context.Context, slug string) error // T014 建模引擎供给（回调注入避免循环依赖）
}

// NewService 装配服务（audit 可为 nil）。
func NewService(st *store.Store, rec *audit.Recorder) *Service {
	return &Service{st: st, audit: rec}
}

// SetProvisioner 挂接 schema/角色供给（main 装配 modeling.Engine.Provision）。
func (s *Service) SetProvisioner(fn func(ctx context.Context, slug string) error) {
	s.provision = fn
}

// IsAdmin 按 DB 角色判定管理员（JWT role 仅承载 portal/app_<slug> 语义）。
func (s *Service) IsAdmin(ctx context.Context, userID int64) bool {
	u, err := s.st.UserByID(ctx, userID)
	return err == nil && u.Role == "admin"
}

// Create 注册应用（归属创建者，status=draft），随后供给 app_<slug> schema+角色（T014 挂接）。
func (s *Service) Create(ctx context.Context, userID int64, slug, displayName, description string) (store.App, error) {
	switch {
	case !slugRe.MatchString(slug):
		return store.App{}, errf("VALIDATION", "slug 须匹配 ^[a-z][a-z0-9-]{1,39}$（2–40 位小写字母/数字/连字符，字母开头）")
	case len([]rune(displayName)) < 1 || len([]rune(displayName)) > 40:
		return store.App{}, errf("VALIDATION", "display_name 长度须为 1–40 字符")
	case len([]rune(description)) > 200:
		return store.App{}, errf("VALIDATION", "description 最长 200 字符")
	}
	a, err := s.st.CreateApp(ctx, slug, displayName, description, userID)
	if errors.Is(err, store.ErrConflict) {
		return store.App{}, errf("CONFLICT", "slug 已被占用（全局唯一），请换一个标识")
	}
	if errors.Is(err, store.ErrValidation) {
		return store.App{}, errf("VALIDATION", "字段不合法（DB 约束拒绝）")
	}
	if err != nil {
		return store.App{}, err
	}
	if s.provision != nil {
		if err := s.provision(ctx, slug); err != nil {
			// 注册已成功但供给失败：明示错误，slug 已占用需管理员介入（M1 不做自动回收）
			return store.App{}, errf("INTERNAL", "应用已注册但数据 schema 供给失败，请联系管理员："+err.Error())
		}
	}
	s.audit.Record(ctx, audit.Entry{
		ActorID: audit.ActorPtr(userID), Action: audit.ActionAppCreate, ObjectType: "app",
		ObjectID: slug, Result: audit.ResultOK,
	})
	return a, nil
}

// Get 应用详情：published 全员可见；draft/unpublished 仅创建者与 admin（他人视同不存在，不泄露存在性）。
func (s *Service) Get(ctx context.Context, userID int64, slug string) (store.App, error) {
	a, err := s.st.AppBySlug(ctx, slug)
	if errors.Is(err, store.ErrNotFound) {
		return store.App{}, errf("NOT_FOUND", "应用不存在："+slug)
	}
	if err != nil {
		return store.App{}, err
	}
	if a.Status != "published" && a.OwnerID != userID && !s.IsAdmin(ctx, userID) {
		return store.App{}, errf("NOT_FOUND", "应用不存在："+slug)
	}
	return a, nil
}

// ListVisible 门户列表：published（全员）+ 本人 draft/unpublished；admin 全部。
func (s *Service) ListVisible(ctx context.Context, userID int64) ([]store.App, error) {
	return s.st.ListVisibleApps(ctx, userID, s.IsAdmin(ctx, userID))
}

// ListMine 本人应用（MCP list_my_apps，含建表数）。
func (s *Service) ListMine(ctx context.Context, userID int64) ([]store.MineApp, error) {
	return s.st.ListMyApps(ctx, userID)
}

// OwnerNames 批量取负责人用户名（US4 门户元信息；查询失败由调用方降级为空）。
func (s *Service) OwnerNames(ctx context.Context, ids []int64) (map[int64]string, error) {
	return s.st.UsernamesByIDs(ctx, ids)
}

// RequireManage 管理权限门禁（发布/回滚/建模/下架用）：仅创建者与 admin。
func (s *Service) RequireManage(ctx context.Context, userID int64, slug string) (store.App, error) {
	a, err := s.st.AppBySlug(ctx, slug)
	if errors.Is(err, store.ErrNotFound) {
		return store.App{}, errf("NOT_FOUND", "应用不存在："+slug)
	}
	if err != nil {
		return store.App{}, err
	}
	if a.OwnerID != userID && !s.IsAdmin(ctx, userID) {
		s.audit.Record(ctx, audit.Entry{
			ActorID: audit.ActorPtr(userID), Action: audit.ActionAdminDenied, ObjectType: "app",
			ObjectID: slug, Result: audit.ResultDenied, Detail: map[string]any{"reason": "not_owner"},
		})
		return store.App{}, errf("FORBIDDEN_APP", "只能管理自己创建的应用（管理员除外）")
	}
	return a, nil
}

// Unpublish 下架（T027，US6）：仅 published 可下架；门户列表对非 owner/admin 隐藏，
// 数据（schema/表/行）与版本全部保留；数据 token 门禁随 status 自动收紧为 owner/admin。
func (s *Service) Unpublish(ctx context.Context, userID int64, slug string) (store.App, error) {
	a, err := s.RequireManage(ctx, userID, slug)
	if err != nil {
		return store.App{}, err
	}
	if a.Status != "published" {
		return store.App{}, errf("VALIDATION", "仅已上架应用可下架（当前状态："+a.Status+"）")
	}
	if err := s.st.SetAppStatus(ctx, a.ID, "unpublished"); err != nil {
		return store.App{}, errf("INTERNAL", "下架落库失败")
	}
	s.audit.Record(ctx, audit.Entry{
		ActorID: audit.ActorPtr(userID), Action: audit.ActionUnpublish, ObjectType: "app", ObjectID: slug,
		Result: audit.ResultOK, Detail: map[string]any{"from": "published"},
	})
	a.Status = "unpublished"
	return a, nil
}

// Republish 重新上架（T027，US6）：仅 unpublished 且存在 current 版本可恢复；数据不变。
func (s *Service) Republish(ctx context.Context, userID int64, slug string) (store.App, error) {
	a, err := s.RequireManage(ctx, userID, slug)
	if err != nil {
		return store.App{}, err
	}
	if a.Status != "unpublished" {
		return store.App{}, errf("VALIDATION", "仅已下架应用可重新上架（当前状态："+a.Status+"；草稿请先发布版本）")
	}
	if a.CurrentVersion == nil {
		return store.App{}, errf("VALIDATION", "应用无已发布版本，无法重新上架")
	}
	if err := s.st.SetAppStatus(ctx, a.ID, "published"); err != nil {
		return store.App{}, errf("INTERNAL", "重新上架落库失败")
	}
	s.audit.Record(ctx, audit.Entry{
		ActorID: audit.ActorPtr(userID), Action: audit.ActionRepublish, ObjectType: "app", ObjectID: slug,
		Result: audit.ResultOK, Detail: map[string]any{"version": *a.CurrentVersion},
	})
	a.Status = "published"
	return a, nil
}
