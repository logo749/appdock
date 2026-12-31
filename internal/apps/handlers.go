package apps

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/logo749/appdock/internal/store"
	"github.com/logo749/appdock/internal/web"
)

// httpStatus 平台码 → HTTP 状态映射（契约 rest-api.md）。
func httpStatus(err error) (int, string, string) {
	var be *Error
	if errors.As(err, &be) {
		switch be.Code {
		case "VALIDATION":
			return http.StatusBadRequest, be.Code, be.Message
		case "CONFLICT":
			return http.StatusConflict, be.Code, be.Message
		case "NOT_FOUND":
			return http.StatusNotFound, be.Code, be.Message
		case "FORBIDDEN_APP":
			return http.StatusForbidden, be.Code, be.Message
		}
	}
	return http.StatusInternalServerError, "INTERNAL", "服务内部错误"
}

func writeErr(w http.ResponseWriter, err error) {
	status, code, msg := httpStatus(err)
	web.WriteError(w, status, code, msg)
}

// RegisterREST 挂载应用注册路由（与 MCP 同 Service）。
func RegisterREST(rt *web.Router, svc *Service) {
	rt.API("POST /api/apps", func(w http.ResponseWriter, r *http.Request) { handleCreate(w, r, svc) })
	rt.API("GET /api/apps", func(w http.ResponseWriter, r *http.Request) { handleList(w, r, svc) })
	rt.API("GET /api/apps/{slug}", func(w http.ResponseWriter, r *http.Request) { handleGet(w, r, svc) })
	rt.API("POST /api/apps/{slug}/unpublish", func(w http.ResponseWriter, r *http.Request) { handleUnpublish(w, r, svc) })
	rt.API("POST /api/apps/{slug}/publish", func(w http.ResponseWriter, r *http.Request) { handleRepublish(w, r, svc) })
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// appView 应用出参：元数据 + 数据面接入提示（与 MCP create_app 出参对齐）+ 负责人名（US4）。
func appView(a store.App, ownerName string) map[string]any {
	return map[string]any{
		"slug": a.Slug, "display_name": a.DisplayName, "description": a.Description,
		"icon": a.Icon, "status": a.Status, "owner_id": a.OwnerID, "owner_name": ownerName,
		"current_version": a.CurrentVersion, "created_at": a.CreatedAt,
		"rest_base": "/rest", "profile": "app_" + a.Slug,
	}
}

// ownerNames 尽力取负责人名（元信息非关键路径，失败降级为空不阻断业务）。
func ownerNames(r *http.Request, svc *Service, ids []int64) map[int64]string {
	names, err := svc.OwnerNames(r.Context(), ids)
	if err != nil {
		return map[int64]string{}
	}
	return names
}

func handleCreate(w http.ResponseWriter, r *http.Request, svc *Service) {
	uid, _ := web.UserIDFrom(r.Context())
	var req struct {
		Slug        string `json:"slug"`
		DisplayName string `json:"display_name"`
		Description string `json:"description"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		web.WriteError(w, http.StatusBadRequest, "VALIDATION", "请求体不是合法 JSON")
		return
	}
	a, err := svc.Create(r.Context(), uid, req.Slug, req.DisplayName, req.Description)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, appView(a, ownerNames(r, svc, []int64{uid})[uid]))
}

func handleList(w http.ResponseWriter, r *http.Request, svc *Service) {
	uid, _ := web.UserIDFrom(r.Context())
	list, err := svc.ListVisible(r.Context(), uid)
	if err != nil {
		writeErr(w, err)
		return
	}
	ids := make([]int64, 0, len(list))
	for _, a := range list {
		ids = append(ids, a.OwnerID)
	}
	names := ownerNames(r, svc, ids)
	views := make([]map[string]any, 0, len(list))
	for _, a := range list {
		views = append(views, appView(a, names[a.OwnerID]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"apps": views})
}

func handleGet(w http.ResponseWriter, r *http.Request, svc *Service) {
	uid, _ := web.UserIDFrom(r.Context())
	a, err := svc.Get(r.Context(), uid, r.PathValue("slug"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, appView(a, ownerNames(r, svc, []int64{a.OwnerID})[a.OwnerID]))
}

// handleUnpublish POST /api/apps/{slug}/unpublish（owner/admin，T027）：下架隐藏，数据保留。
func handleUnpublish(w http.ResponseWriter, r *http.Request, svc *Service) {
	uid, _ := web.UserIDFrom(r.Context())
	a, err := svc.Unpublish(r.Context(), uid, r.PathValue("slug"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, appView(a, ownerNames(r, svc, []int64{a.OwnerID})[a.OwnerID]))
}

// handleRepublish POST /api/apps/{slug}/publish（owner/admin，T027）：重新上架。
func handleRepublish(w http.ResponseWriter, r *http.Request, svc *Service) {
	uid, _ := web.UserIDFrom(r.Context())
	a, err := svc.Republish(r.Context(), uid, r.PathValue("slug"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, appView(a, ownerNames(r, svc, []int64{a.OwnerID})[a.OwnerID]))
}
