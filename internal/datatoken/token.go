// Package datatoken 提供应用数据 token 换发（契约 rest-api.md，FR-007，plan D7）。
// 门户会话 → 短时效数据 token（role=app_<slug>），PostgREST 据此 SET ROLE 到应用角色。
package datatoken

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/logo749/appdock/internal/apps"
	"github.com/logo749/appdock/internal/auth"
	"github.com/logo749/appdock/internal/web"
)

// RegisterREST 挂载 POST /api/apps/{slug}/token（RequireAuth 由 router.API 套用）。
// 门禁（B11 契约修订）：published 全员可换发；draft/unpublished 仅 owner/admin（他人视同不存在）。
func RegisterREST(rt *web.Router, svc *apps.Service, issuer *auth.TokenIssuer) {
	rt.API("POST /api/apps/{slug}/token", func(w http.ResponseWriter, r *http.Request) {
		uid, _ := web.UserIDFrom(r.Context())
		slug := r.PathValue("slug")
		a, err := svc.Get(r.Context(), uid, slug) // Get 已实现可见性门禁：published 全员；draft/unpublished 仅 owner/admin，他人 NOT_FOUND
		if err != nil {
			writeSvcError(w, err)
			return
		}
		token, err := issuer.IssueAppToken(uid, a.Slug, time.Now())
		if err != nil {
			web.WriteError(w, http.StatusInternalServerError, "INTERNAL", "数据 token 签发失败")
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"token":      token,
			"expires_in": int(auth.DataTokenTTL.Seconds()),
		})
	})
}

func writeSvcError(w http.ResponseWriter, err error) {
	var be *apps.Error
	if errors.As(err, &be) {
		switch be.Code {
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
