package auth

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/logo749/appdock/internal/audit"
	"github.com/logo749/appdock/internal/store"
)

// AuditHandlers 审计查询 REST（T027，契约 GET /api/audit，admin）。
// 置于 auth 包复用 admin 门禁范式；audit 包本身不依赖 store（store→audit 单向）。
type AuditHandlers struct {
	St    *store.Store
	Audit *audit.Recorder
}

// NewAuditHandlers 装配审计查询处理器。
func NewAuditHandlers(st *store.Store, rec *audit.Recorder) *AuditHandlers {
	return &AuditHandlers{St: st, Audit: rec}
}

// Register 挂载审计路由。
func (h *AuditHandlers) Register(r Router) {
	r.API("GET /api/audit", h.requireAdmin(h.handleList))
}

// requireAdmin 按 DB 角色门禁；越权拒绝落审计（与 Handlers.requireAdmin 同范式）。
func (h *AuditHandlers) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		uid, ok := UserIDFrom(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "缺少会话")
			return
		}
		u, err := h.St.UserByID(r.Context(), uid)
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

// auditPageSize 审计分页固定页大小（契约仅约定 page 参数）。
const auditPageSize = 20

// handleList GET /api/audit?action&actor&page（admin）：action 精确匹配、actor 按用户名过滤。
// 出参 {items:[{id,actor_id,actor_name,action,object_type,object_id,result,detail,created_at}],page,page_size,total}。
func (h *AuditHandlers) handleList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	action := q.Get("action")
	page := 1
	if p := q.Get("page"); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 {
			writeError(w, http.StatusBadRequest, "VALIDATION_FAILED", "page 须为正整数")
			return
		}
		page = n
	}
	var actorID *int64
	if actor := q.Get("actor"); actor != "" {
		u, err := h.St.UserByUsername(r.Context(), actor)
		if errors.Is(err, store.ErrNotFound) {
			// 未知用户名：空结果（不泄露账号存在性，也不报错）
			writeJSON(w, http.StatusOK, map[string]any{"items": []any{}, "page": page, "page_size": auditPageSize, "total": 0})
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "INTERNAL", "操作人查询失败")
			return
		}
		actorID = &u.ID
	}
	recs, total, err := h.St.ListAudit(r.Context(), action, actorID, page, auditPageSize)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "审计查询失败")
		return
	}
	// 操作人名尽力补全（失败降级空，不阻断）。
	ids := make([]int64, 0, len(recs))
	for _, rec := range recs {
		if rec.ActorID != nil {
			ids = append(ids, *rec.ActorID)
		}
	}
	names, err := h.St.UsernamesByIDs(r.Context(), ids)
	if err != nil {
		names = map[int64]string{}
	}
	items := make([]map[string]any, 0, len(recs))
	for _, rec := range recs {
		name := ""
		if rec.ActorID != nil {
			name = names[*rec.ActorID]
		}
		items = append(items, map[string]any{
			"id": rec.ID, "actor_id": rec.ActorID, "actor_name": name,
			"action": rec.Action, "object_type": rec.ObjectType, "object_id": rec.ObjectID,
			"result": rec.Result, "detail": rec.Detail,
			"created_at": rec.CreatedAt.UTC().Format(time.RFC3339),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "page": page, "page_size": auditPageSize, "total": total})
}
