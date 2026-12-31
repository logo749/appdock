// Package web 装配平台 HTTP 路由：健康检查、门户静态、/rest 反代、CORS、统一错误与鉴权中间件。
package web

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"github.com/logo749/appdock/internal/auth"
	"github.com/logo749/appdock/internal/config"
	"github.com/logo749/appdock/web/portal"
)

// UserLookup 供鉴权中间件即时校验禁用/强制改密位（T010 提供存储实现）。
type UserLookup interface {
	UserStatus(ctx context.Context, userID int64) (disabled, mustChange bool, err error)
}

// Deps 为路由装配依赖。
type Deps struct {
	Config    *config.Config
	Issuer    *auth.TokenIssuer // nil 表示未配置 JWT：受保护路由返回 503
	Users     UserLookup        // nil 时跳过禁用/改密检查（T010 接入前）
	MCP       http.Handler      // /mcp 处理器（nil 则不挂载）
	Version   string
	DiskUsage func() float64 // T028：数据目录磁盘使用率（0–100，-1 不可测）；nil 时 health 省略字段
}

// UserIDFrom 取鉴权中间件注入的用户 ID（实现位于 auth，供 handlers 共用）。
func UserIDFrom(ctx context.Context) (int64, bool) { return auth.UserIDFrom(ctx) }

// RoleFrom 取鉴权中间件注入的角色。
func RoleFrom(ctx context.Context) string { return auth.RoleFrom(ctx) }

// WriteError 统一错误格式：{"error":{"code","message"}}。
func WriteError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]string{"code": code, "message": message},
	})
}

// Router 管理平台路由表。
type Router struct {
	mux  *http.ServeMux
	deps Deps
}

// NewRouter 装配基础路由：/api/health（公开）、/rest/*（反代 PostgREST）、/（门户静态）。
func NewRouter(d Deps) *Router {
	rt := &Router{mux: http.NewServeMux(), deps: d}
	rt.mux.HandleFunc("GET /api/health", rt.handleHealth)
	if target, err := url.Parse(d.Config.PostgRESTURL); err == nil {
		rt.mux.Handle("/rest/", rt.CORS(restProxy(target)))
	}
	if d.MCP != nil {
		rt.mux.Handle("/mcp", rt.CORS(d.MCP))
	}
	// T022：应用静态托管 /apps/<slug>/* → current 软链（发布/回滚即时生效）。
	rt.mux.Handle("GET /apps/", appStatic(d.Config.DataDir))
	rt.mux.Handle("/", portal.Handler())
	return rt
}

func (rt *Router) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rt.mux.ServeHTTP(w, r)
}

// API 注册受保护管理路由：自动套 CORS + 门户会话鉴权。
func (rt *Router) API(pattern string, h http.HandlerFunc) {
	rt.mux.Handle(pattern, rt.CORS(rt.RequireAuth(h)))
}

// PublicAPI 注册公开 /api 路由（如 login）：仅套 CORS。
func (rt *Router) PublicAPI(pattern string, h http.HandlerFunc) {
	rt.mux.Handle(pattern, rt.CORS(h))
}

func (rt *Router) handleHealth(w http.ResponseWriter, _ *http.Request) {
	out := map[string]any{"status": "ok", "version": rt.deps.Version}
	// T028：磁盘水位（契约 rest-api.md GET /api/health）。不可测时省略字段，不影响存活判定。
	if rt.deps.DiskUsage != nil {
		if pct := rt.deps.DiskUsage(); pct >= 0 {
			out["disk_usage_pct"] = math.Round(pct*10) / 10
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(out)
}

// RequireAuth 校验门户会话 JWT，并即时检查禁用/强制改密位（契约 rest-api.md）。
func (rt *Router) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rt.deps.Issuer == nil {
			WriteError(w, http.StatusServiceUnavailable, "UNAVAILABLE", "服务端未配置 JWT 密钥")
			return
		}
		token := bearerToken(r)
		if token == "" {
			WriteError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "缺少 Bearer token")
			return
		}
		claims, err := rt.deps.Issuer.Parse(token)
		if err != nil {
			WriteError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "token 无效或已过期")
			return
		}
		if claims.Role != auth.RolePortal {
			WriteError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "管理接口需要门户会话")
			return
		}
		uid, err := claims.UserID()
		if err != nil {
			WriteError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "token 主体非法")
			return
		}
		if rt.deps.Users != nil {
			disabled, mustChange, err := rt.deps.Users.UserStatus(r.Context(), uid)
			if err != nil {
				WriteError(w, http.StatusInternalServerError, "INTERNAL", "用户状态查询失败")
				return
			}
			if disabled {
				WriteError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "账号已禁用")
				return
			}
			if mustChange && !passwordChangeExempt(r.URL.Path) {
				WriteError(w, http.StatusForbidden, "PASSWORD_CHANGE_REQUIRED", "请先修改初始密码")
				return
			}
		}
		ctx := auth.WithUser(r.Context(), uid, claims.Role)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// passwordChangeExempt：强制改密状态下仍允许的路径（契约）。
func passwordChangeExempt(path string) bool {
	return path == "/api/me" || path == "/api/change-password"
}

// CORS 按配置白名单放行开发机跨域；预检返回 204。
func (rt *Router) CORS(next http.Handler) http.Handler {
	allowed := make(map[string]bool)
	for _, o := range rt.deps.Config.CORSOrigins {
		allowed[o] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && allowed[origin] {
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Add("Vary", "Origin")
			h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Accept-Profile, Content-Profile, Prefer")
			h.Set("Access-Control-Max-Age", "600")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// restProxy 反代 PostgREST：剥离 /rest 前缀，透传 Authorization/Accept-Profile/Content-Profile/Prefer 与查询串。
// 数据面鉴权由 PostgREST 以共享密钥完成；匿名请求由 PostgREST 拒绝（未配 db-anon-role）。
func restProxy(target *url.URL) http.Handler {
	proxy := httputil.NewSingleHostReverseProxy(target)
	base := proxy.Director
	proxy.Director = func(r *http.Request) {
		base(r)
		r.URL.Path = strings.TrimPrefix(r.URL.Path, "/rest")
		if r.URL.Path == "" {
			r.URL.Path = "/"
		}
		r.Host = target.Host
	}
	return proxy
}

func bearerToken(r *http.Request) string {
	v := r.Header.Get("Authorization")
	return strings.TrimSpace(strings.TrimPrefix(v, "Bearer "))
}
