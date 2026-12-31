package dataapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/logo749/appdock/internal/apps"
	"github.com/logo749/appdock/internal/web"
)

// writeErr 平台码 → HTTP（与 apps/web 契约一致：rest-api.md 统一错误格式）。
func writeErr(w http.ResponseWriter, err error) {
	var be *apps.Error
	if errors.As(err, &be) {
		switch be.Code {
		case "VALIDATION":
			web.WriteError(w, http.StatusBadRequest, be.Code, be.Message)
			return
		case "NOT_FOUND":
			web.WriteError(w, http.StatusNotFound, be.Code, be.Message)
			return
		case "FORBIDDEN_APP":
			web.WriteError(w, http.StatusForbidden, be.Code, be.Message)
			return
		}
	}
	web.WriteError(w, http.StatusInternalServerError, "INTERNAL", "服务内部错误")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", applicationJSON)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

const applicationJSON = "application/json; charset=utf-8"

// RegisterREST 挂载数据管理路由（会话鉴权由 rt.API 统一套用；契约 contracts/data-api.md）。
func RegisterREST(rt *web.Router, s *Service) {
	rt.API("GET /api/data/apps", func(w http.ResponseWriter, r *http.Request) {
		uid, ok := web.UserIDFrom(r.Context())
		if !ok {
			web.WriteError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "未认证")
			return
		}
		items, err := s.ListApps(r.Context(), uid)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	})

	rt.API("GET /api/data/{slug}/tables", func(w http.ResponseWriter, r *http.Request) {
		uid, ok := web.UserIDFrom(r.Context())
		if !ok {
			web.WriteError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "未认证")
			return
		}
		items, err := s.Tables(r.Context(), uid, r.PathValue("slug"))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	})

	rt.API("GET /api/data/{slug}/tables/{table}/schema", func(w http.ResponseWriter, r *http.Request) {
		uid, ok := web.UserIDFrom(r.Context())
		if !ok {
			web.WriteError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "未认证")
			return
		}
		cols, err := s.Schema(r.Context(), uid, r.PathValue("slug"), r.PathValue("table"))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"columns": cols})
	})

	rt.API("GET /api/data/{slug}/tables/{table}/records", func(w http.ResponseWriter, r *http.Request) {
		uid, ok := web.UserIDFrom(r.Context())
		if !ok {
			web.WriteError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "未认证")
			return
		}
		q := r.URL.Query()
		p := RecordsParams{}
		if v := q.Get("limit"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil {
				writeErr(w, errf("VALIDATION", "limit 须为整数"))
				return
			}
			p.Limit = n
		}
		if v := q.Get("offset"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil {
				writeErr(w, errf("VALIDATION", "offset 须为整数"))
				return
			}
			p.Offset = n
		}
		hasCol, hasOp, hasVal := q.Has("filter_col"), q.Has("filter_op"), q.Has("filter_value")
		if hasCol || hasOp || hasVal {
			if !(hasCol && hasOp && hasVal) {
				writeErr(w, errf("VALIDATION", "filter_col/filter_op/filter_value 须同时提供"))
				return
			}
			p.HasFilter = true
			p.FilterCol, p.FilterOp, p.FilterVal = q.Get("filter_col"), q.Get("filter_op"), q.Get("filter_value")
		}
		out, err := s.Records(r.Context(), uid, r.PathValue("slug"), r.PathValue("table"), p)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	})

	rt.API("DELETE /api/data/{slug}/tables/{table}/records/{id}", func(w http.ResponseWriter, r *http.Request) {
		uid, ok := web.UserIDFrom(r.Context())
		if !ok {
			web.WriteError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "未认证")
			return
		}
		n, err := s.Delete(r.Context(), uid, r.PathValue("slug"), r.PathValue("table"), r.PathValue("id"))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"affected": n})
	})
}
