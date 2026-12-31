package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/logo749/appdock/internal/audit"
	"github.com/logo749/appdock/internal/store"
)

// usernameRe 与 platform.users CHECK 一致（DB 兜底）。
var usernameRe = regexp.MustCompile(`^[a-z0-9_.-]{2,32}$`)

// UserStore 账号存取接口（store.Store 实现）。
type UserStore interface {
	CreateUser(ctx context.Context, username, role, passwordHash string) (store.User, error)
	UserByUsername(ctx context.Context, username string) (store.User, error)
	UserByID(ctx context.Context, id int64) (store.User, error)
	ListUsers(ctx context.Context, page, pageSize int) ([]store.User, int, error)
	UpdatePassword(ctx context.Context, id int64, passwordHash string, mustChange bool) error
	SetDisabled(ctx context.Context, id int64, disabled bool) error
}

// Router 路由注册接口（web.Router 结构化满足；避免 auth→web 循环依赖）。
type Router interface {
	API(pattern string, h http.HandlerFunc)
	PublicAPI(pattern string, h http.HandlerFunc)
}

// Handlers 账号与登录 REST（契约 contracts/rest-api.md，FR-001/002）。
type Handlers struct {
	Users   UserStore
	Issuer  *TokenIssuer
	Limiter *RateLimiter
	Audit   *audit.Recorder
	Now     func() time.Time // 可注入时钟（测试用）
}

// NewHandlers 装配默认登录限速器（同用户名或 IP 5 次/分钟）。
func NewHandlers(users UserStore, issuer *TokenIssuer, rec *audit.Recorder) *Handlers {
	return &Handlers{Users: users, Issuer: issuer, Limiter: NewLoginLimiter(), Audit: rec, Now: time.Now}
}

// Register 挂载账号路由。受保护路由经 web.Router.API 自动获得会话鉴权与
// 禁用/强制改密即时检查；admin 门禁在此包内按 DB 角色二次校验。
func (h *Handlers) Register(r Router) {
	r.PublicAPI("POST /api/login", h.handleLogin)
	r.API("POST /api/change-password", h.handleChangePassword)
	r.API("GET /api/me", h.handleMe)
	r.API("GET /api/users", h.requireAdmin(h.handleListUsers))
	r.API("POST /api/users", h.requireAdmin(h.handleCreateUser))
	r.API("POST /api/users/{id}/reset-password", h.requireAdmin(h.handleResetPassword))
	r.API("POST /api/users/{id}/disable", h.requireAdmin(h.handleSetDisabled(true)))
	r.API("POST /api/users/{id}/enable", h.requireAdmin(h.handleSetDisabled(false)))
}

// writeError 与 web.WriteError 同格式（契约统一错误 {"error":{code,message}}）。
func writeError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]string{"code": code, "message": message},
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// decodeBody 限长解码 JSON 请求体。
func decodeBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_FAILED", "请求体不是合法 JSON")
		return false
	}
	return true
}

// clientIP 取直连对端 IP（内网域名直连部署，不信任代理头）。
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// requireAdmin 按 DB 角色做 admin 门禁；越权拒绝落审计（spec 统一原则）。
func (h *Handlers) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		uid, ok := UserIDFrom(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "缺少会话")
			return
		}
		u, err := h.Users.UserByID(r.Context(), uid)
		if err != nil || u.Role != "admin" {
			h.Audit.Record(r.Context(), audit.Entry{
				ActorID: audit.ActorPtr(uid), Action: audit.ActionAdminDenied,
				ObjectType: "api", ObjectID: r.Method + " " + r.URL.Path, Result: audit.ResultDenied,
			})
			writeError(w, http.StatusForbidden, "FORBIDDEN", "需要管理员权限")
			return
		}
		next(w, r)
	}
}

// handleLogin POST /api/login：限速→验密→签发 12h 会话；失败原因统一不泄露账号是否存在。
func (h *Handlers) handleLogin(w http.ResponseWriter, r *http.Request) {
	if h.Issuer == nil {
		writeError(w, http.StatusServiceUnavailable, "UNAVAILABLE", "服务端未配置 JWT 密钥")
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if req.Username == "" || req.Password == "" {
		writeError(w, http.StatusBadRequest, "VALIDATION_FAILED", "username 与 password 必填")
		return
	}
	// 契约：同用户名或 IP 5 次/分钟，超出 429（先于密码校验，防暴力探测）。
	if !h.Limiter.Allow("u:"+req.Username) || !h.Limiter.Allow("ip:"+clientIP(r)) {
		writeError(w, http.StatusTooManyRequests, "RATE_LIMITED", "尝试过于频繁，请约 1 分钟后再试")
		return
	}

	u, err := h.Users.UserByUsername(r.Context(), req.Username)
	if err != nil || !CheckPassword(u.PasswordHash, req.Password) {
		entry := audit.Entry{
			Action: audit.ActionLogin, ObjectType: "user", ObjectID: req.Username,
			Result: audit.ResultDenied, Detail: map[string]any{"reason": "bad_credentials"},
		}
		if err == nil {
			entry.ActorID = audit.ActorPtr(u.ID)
		}
		h.Audit.Record(r.Context(), entry)
		writeError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "用户名或密码错误")
		return
	}
	if u.Disabled {
		h.Audit.Record(r.Context(), audit.Entry{
			ActorID: audit.ActorPtr(u.ID), Action: audit.ActionLogin, ObjectType: "user",
			ObjectID: u.Username, Result: audit.ResultDenied, Detail: map[string]any{"reason": "disabled"},
		})
		writeError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "账号已禁用，请联系管理员")
		return
	}
	token, err := h.Issuer.IssuePortal(u.ID, h.Now())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "会话签发失败")
		return
	}
	h.Audit.Record(r.Context(), audit.Entry{
		ActorID: audit.ActorPtr(u.ID), Action: audit.ActionLogin, ObjectType: "user",
		ObjectID: u.Username, Result: audit.ResultOK,
	})
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "must_change_password": u.MustChangePassword})
}

// handleChangePassword POST /api/change-password：验旧密→新密≥10→清除强制改密位。
func (h *Handlers) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	uid, _ := UserIDFrom(r.Context())
	var req struct {
		OldPassword string `json:"old_password"`
		NewPassword string `json:"new_password"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if len(req.NewPassword) < MinPasswordLen {
		writeError(w, http.StatusBadRequest, "VALIDATION_FAILED", "新密码至少 "+strconv.Itoa(MinPasswordLen)+" 字符")
		return
	}
	u, err := h.Users.UserByID(r.Context(), uid)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "账号不存在")
		return
	}
	if !CheckPassword(u.PasswordHash, req.OldPassword) {
		writeError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "原密码错误")
		return
	}
	hash, err := HashPassword(req.NewPassword)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "密码处理失败")
		return
	}
	if err := h.Users.UpdatePassword(r.Context(), uid, hash, false); err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "密码更新失败")
		return
	}
	h.Audit.Record(r.Context(), audit.Entry{
		ActorID: audit.ActorPtr(uid), Action: audit.ActionChangePassword, ObjectType: "user",
		ObjectID: u.Username, Result: audit.ResultOK,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleMe GET /api/me。
func (h *Handlers) handleMe(w http.ResponseWriter, r *http.Request) {
	uid, _ := UserIDFrom(r.Context())
	u, err := h.Users.UserByID(r.Context(), uid)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "账号不存在")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id": u.ID, "username": u.Username, "role": u.Role, "must_change_password": u.MustChangePassword,
	})
}

// handleListUsers GET /api/users?page（admin）。
func (h *Handlers) handleListUsers(w http.ResponseWriter, r *http.Request) {
	page, pageSize := pageParams(r)
	users, total, err := h.Users.ListUsers(r.Context(), page, pageSize)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "用户列表查询失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": users, "page": page, "page_size": pageSize, "total": total,
	})
}

// handleCreateUser POST /api/users（admin）：建号即强制改密。
func (h *Handlers) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	uid, _ := UserIDFrom(r.Context())
	var req struct {
		Username        string `json:"username"`
		Role            string `json:"role"`
		InitialPassword string `json:"initial_password"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	switch {
	case !usernameRe.MatchString(req.Username):
		writeError(w, http.StatusBadRequest, "VALIDATION_FAILED", "用户名须为 2–32 位小写字母/数字/_.-")
		return
	case req.Role != "admin" && req.Role != "member":
		writeError(w, http.StatusBadRequest, "VALIDATION_FAILED", "role 仅支持 admin 或 member")
		return
	case len(req.InitialPassword) < MinPasswordLen:
		writeError(w, http.StatusBadRequest, "VALIDATION_FAILED", "初始密码至少 "+strconv.Itoa(MinPasswordLen)+" 字符")
		return
	}
	hash, err := HashPassword(req.InitialPassword)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "密码处理失败")
		return
	}
	u, err := h.Users.CreateUser(r.Context(), req.Username, req.Role, hash)
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "CONFLICT", "用户名已存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "建号失败")
		return
	}
	h.Audit.Record(r.Context(), audit.Entry{
		ActorID: audit.ActorPtr(uid), Action: audit.ActionUserCreate, ObjectType: "user",
		ObjectID: u.Username, Result: audit.ResultOK, Detail: map[string]any{"role": u.Role},
	})
	writeJSON(w, http.StatusCreated, u)
}

// handleResetPassword POST /api/users/{id}/reset-password（admin）：重置+强制改密。
func (h *Handlers) handleResetPassword(w http.ResponseWriter, r *http.Request) {
	uid, _ := UserIDFrom(r.Context())
	target, ok := pathID(w, r)
	if !ok {
		return
	}
	var req struct {
		NewPassword string `json:"new_password"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if len(req.NewPassword) < MinPasswordLen {
		writeError(w, http.StatusBadRequest, "VALIDATION_FAILED", "新密码至少 "+strconv.Itoa(MinPasswordLen)+" 字符")
		return
	}
	hash, err := HashPassword(req.NewPassword)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "密码处理失败")
		return
	}
	if err := h.Users.UpdatePassword(r.Context(), target, hash, true); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "NOT_FOUND", "用户不存在")
			return
		}
		writeError(w, http.StatusInternalServerError, "INTERNAL", "重置失败")
		return
	}
	h.Audit.Record(r.Context(), audit.Entry{
		ActorID: audit.ActorPtr(uid), Action: audit.ActionUserResetPassword, ObjectType: "user",
		ObjectID: strconv.FormatInt(target, 10), Result: audit.ResultOK,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleSetDisabled POST /api/users/{id}/disable|enable（admin）。
// 安全护栏：禁止禁用当前登录账号，避免唯一管理员自锁（实现注记，已记录 tasks.md）。
func (h *Handlers) handleSetDisabled(disabled bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		uid, _ := UserIDFrom(r.Context())
		target, ok := pathID(w, r)
		if !ok {
			return
		}
		if disabled && target == uid {
			writeError(w, http.StatusBadRequest, "VALIDATION_FAILED", "不能禁用当前登录账号")
			return
		}
		if err := h.Users.SetDisabled(r.Context(), target, disabled); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				writeError(w, http.StatusNotFound, "NOT_FOUND", "用户不存在")
				return
			}
			writeError(w, http.StatusInternalServerError, "INTERNAL", "状态更新失败")
			return
		}
		action := audit.ActionUserEnable
		if disabled {
			action = audit.ActionUserDisable
		}
		h.Audit.Record(r.Context(), audit.Entry{
			ActorID: audit.ActorPtr(uid), Action: action, ObjectType: "user",
			ObjectID: strconv.FormatInt(target, 10), Result: audit.ResultOK,
		})
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "VALIDATION_FAILED", "路径中的用户 ID 非法")
		return 0, false
	}
	return id, true
}

func pageParams(r *http.Request) (page, pageSize int) {
	page, pageSize = 1, 20
	if v, err := strconv.Atoi(r.URL.Query().Get("page")); err == nil && v > 0 {
		page = v
	}
	if v, err := strconv.Atoi(r.URL.Query().Get("page_size")); err == nil && v > 0 && v <= 100 {
		pageSize = v
	}
	return page, pageSize
}
