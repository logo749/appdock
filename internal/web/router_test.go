package web

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/logo749/appdock/internal/auth"
	"github.com/logo749/appdock/internal/config"
)

const testSecret = "0123456789abcdef0123456789abcdef"

type stubUsers struct {
	disabled   bool
	mustChange bool
}

func (s stubUsers) UserStatus(_ context.Context, _ int64) (bool, bool, error) {
	return s.disabled, s.mustChange, nil
}

func testRouter(t *testing.T, users UserLookup, origins ...string) (*Router, *auth.TokenIssuer) {
	t.Helper()
	issuer, err := auth.NewTokenIssuer(testSecret)
	if err != nil {
		t.Fatal(err)
	}
	rt := NewRouter(Deps{
		Config:  &config.Config{PostgRESTURL: "http://127.0.0.1:1", CORSOrigins: origins},
		Issuer:  issuer,
		Users:   users,
		Version: "test",
	})
	rt.API("GET /api/test-protected", func(w http.ResponseWriter, r *http.Request) {
		uid, _ := UserIDFrom(r.Context())
		_ = json.NewEncoder(w).Encode(map[string]any{"uid": uid})
	})
	rt.API("GET /api/me", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	return rt, issuer
}

func do(rt *Router, method, path, token string, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	rt.ServeHTTP(rec, req)
	return rec
}

func errorCode(t *testing.T, body io.Reader) string {
	t.Helper()
	var payload struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(body).Decode(&payload); err != nil {
		t.Fatalf("错误响应非统一格式: %v", err)
	}
	if payload.Error.Code == "" || payload.Error.Message == "" {
		t.Fatal("错误响应缺少 code/message")
	}
	return payload.Error.Code
}

func TestUnauthenticated401UnifiedFormat(t *testing.T) {
	rt, _ := testRouter(t, nil)
	rec := do(rt, "GET", "/api/test-protected", "", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("应 401，实际 %d", rec.Code)
	}
	if code := errorCode(t, rec.Body); code != "UNAUTHENTICATED" {
		t.Fatalf("错误码应为 UNAUTHENTICATED，实际 %s", code)
	}
}

func TestValidPortalTokenPasses(t *testing.T) {
	rt, issuer := testRouter(t, nil)
	tok, err := issuer.IssuePortal(42, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	rec := do(rt, "GET", "/api/test-protected", tok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("合法会话应 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"uid":42`) {
		t.Fatalf("上下文用户 ID 应为 42: %s", rec.Body.String())
	}
}

func TestAppTokenRejectedOnAdminAPI(t *testing.T) {
	rt, issuer := testRouter(t, nil)
	tok, err := issuer.IssueAppToken(42, "demo-app", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	rec := do(rt, "GET", "/api/test-protected", tok, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("数据 token 访问管理接口应 401，实际 %d", rec.Code)
	}
}

func TestDisabledUserRejected(t *testing.T) {
	rt, issuer := testRouter(t, stubUsers{disabled: true})
	tok, _ := issuer.IssuePortal(42, time.Now())
	rec := do(rt, "GET", "/api/test-protected", tok, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("禁用账号应即时 401，实际 %d", rec.Code)
	}
}

func TestMustChangePasswordGate(t *testing.T) {
	rt, issuer := testRouter(t, stubUsers{mustChange: true})
	tok, _ := issuer.IssuePortal(42, time.Now())

	rec := do(rt, "GET", "/api/test-protected", tok, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("强制改密期其他 API 应 403，实际 %d", rec.Code)
	}
	if code := errorCode(t, rec.Body); code != "PASSWORD_CHANGE_REQUIRED" {
		t.Fatalf("错误码应为 PASSWORD_CHANGE_REQUIRED，实际 %s", code)
	}
	if rec := do(rt, "GET", "/api/me", tok, nil); rec.Code != http.StatusOK {
		t.Fatalf("/api/me 应豁免，实际 %d", rec.Code)
	}
}

func TestCORSPreflightWhitelist(t *testing.T) {
	rt, _ := testRouter(t, nil, "http://localhost:5174")
	rec := do(rt, "OPTIONS", "/rest/tasks", "", map[string]string{
		"Origin":                        "http://localhost:5174",
		"Access-Control-Request-Method": "POST",
	})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("白名单预检应 204，实际 %d", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:5174" {
		t.Fatalf("ACAO 不符: %q", got)
	}
	if !strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), "Accept-Profile") {
		t.Fatal("Allow-Headers 应含 Accept-Profile")
	}

	rec = do(rt, "OPTIONS", "/rest/tasks", "", map[string]string{"Origin": "http://evil.example"})
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("非白名单 Origin 不应放行")
	}
}

func TestRestProxyPassthrough(t *testing.T) {
	// 假 PostgREST：回显收到的路径/查询/关键头
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"path":           r.URL.Path,
			"query":          r.URL.RawQuery,
			"authorization":  r.Header.Get("Authorization"),
			"acceptProfile":  r.Header.Get("Accept-Profile"),
			"contentProfile": r.Header.Get("Content-Profile"),
			"prefer":         r.Header.Get("Prefer"),
		})
	}))
	defer fake.Close()

	issuer, _ := auth.NewTokenIssuer(testSecret)
	rt := NewRouter(Deps{
		Config:  &config.Config{PostgRESTURL: fake.URL},
		Issuer:  issuer,
		Version: "test",
	})
	rec := do(rt, "GET", "/rest/tasks?limit=5", "data-token", map[string]string{
		"Accept-Profile":  "app_demo-app",
		"Content-Profile": "app_demo-app",
		"Prefer":          "return=representation",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("反代应 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	var echo map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &echo); err != nil {
		t.Fatal(err)
	}
	if echo["path"] != "/tasks" || echo["query"] != "limit=5" {
		t.Fatalf("前缀剥离/查询透传不符: %v", echo)
	}
	if echo["authorization"] != "Bearer data-token" || echo["acceptProfile"] != "app_demo-app" ||
		echo["contentProfile"] != "app_demo-app" || echo["prefer"] != "return=representation" {
		t.Fatalf("关键头透传不符: %v", echo)
	}
}

func TestHealthAndPortal(t *testing.T) {
	rt, _ := testRouter(t, nil)
	rec := do(rt, "GET", "/api/health", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"ok"`) {
		t.Fatalf("health 异常: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(rt, "GET", "/", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "AppDock") {
		t.Fatalf("门户静态异常: %d", rec.Code)
	}
}
