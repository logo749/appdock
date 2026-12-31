package publish

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/logo749/appdock/internal/apps"
	"github.com/logo749/appdock/internal/audit"
	"github.com/logo749/appdock/internal/auth"
	"github.com/logo749/appdock/internal/config"
	"github.com/logo749/appdock/internal/store"
	"github.com/logo749/appdock/internal/web"
)

const upSecret = "0123456789abcdef0123456789abcdef"

type upEnv struct {
	st     *store.Store
	pub    *Service
	srv    *httptest.Server
	issuer *auth.TokenIssuer
	alice  int64
	bob    int64
	admin  int64
}

func newUpEnv(t *testing.T) *upEnv {
	t.Helper()
	dsn := os.Getenv("APPDOCK_TEST_DSN")
	if dsn == "" {
		t.Skip("APPDOCK_TEST_DSN 未设置，跳过上传集成测试")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("连接 PG: %v", err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, `TRUNCATE platform.users, platform.audit_logs, platform.apps RESTART IDENTITY CASCADE`); err != nil {
		t.Fatalf("清场: %v", err)
	}
	if _, err := pool.Exec(ctx, `TRUNCATE platform.upload_sessions`); err != nil {
		t.Fatalf("清场 upload_sessions: %v", err)
	}
	rows, err := pool.Query(ctx, `SELECT nspname FROM pg_namespace WHERE nspname LIKE 'app\_%' AND nspname NOT IN ('app_template')`)
	if err != nil {
		t.Fatalf("查 schema: %v", err)
	}
	var schemas []string
	for rows.Next() {
		var n string
		_ = rows.Scan(&n)
		schemas = append(schemas, n)
	}
	rows.Close()
	for _, n := range schemas {
		_, _ = pool.Exec(ctx, fmt.Sprintf(`DROP SCHEMA "%s" CASCADE`, n))
		_, _ = pool.Exec(ctx, fmt.Sprintf(`DROP ROLE IF EXISTS "%s"`, n))
	}

	st := &store.Store{Pool: pool}
	rec := audit.NewRecorder(st)
	appSvc := apps.NewService(st, rec)
	pub := NewService(st, appSvc, rec, t.TempDir(), "")
	issuer, err := auth.NewTokenIssuer(upSecret)
	if err != nil {
		t.Fatalf("issuer: %v", err)
	}
	mkUser := func(name string, role string) int64 {
		u, err := st.CreateUser(ctx, name, role, "$2a$10$dummyhashdummyhashdummyhashdummyhashdummyhashdummyhashdu")
		if err != nil {
			t.Fatalf("建用户 %s: %v", name, err)
		}
		return u.ID
	}
	e := &upEnv{st: st, pub: pub, issuer: issuer}
	e.alice = mkUser("alice", "member")
	e.bob = mkUser("bob", "member")
	e.admin = mkUser("root", "admin")
	if _, err := pool.Exec(ctx, `UPDATE platform.users SET must_change_password = FALSE`); err != nil {
		t.Fatalf("清强制改密位: %v", err)
	}

	if _, err := appSvc.Create(ctx, e.alice, "up-app", "上传应用", ""); err != nil {
		t.Fatalf("建应用: %v", err)
	}

	router := web.NewRouter(web.Deps{Config: &config.Config{PostgRESTURL: "http://127.0.0.1:1"}, Users: st, Issuer: issuer})
	RegisterREST(router, pub)
	e.srv = httptest.NewServer(router)
	t.Cleanup(e.srv.Close)
	return e
}

func (e *upEnv) token(t *testing.T, uid int64) string {
	t.Helper()
	tok, err := e.issuer.IssuePortal(uid, time.Now())
	if err != nil {
		t.Fatalf("签发: %v", err)
	}
	return tok
}

func errCode(t *testing.T, resp *http.Response) string {
	t.Helper()
	defer resp.Body.Close()
	var body struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("错误体解析: %v", err)
	}
	return body.Error.Code
}

func TestUpload(t *testing.T) {
	e := newUpEnv(t)
	ctx := context.Background()

	// —— create_upload 出参与门禁 ——
	ticket, err := e.pub.CreateUpload(ctx, e.alice, "up-app", 1024)
	if err != nil {
		t.Fatalf("CreateUpload: %v", err)
	}
	if ticket.UploadID == "" || !strings.Contains(ticket.UploadURL, "/api/uploads/"+ticket.UploadID+"/raw?token=") {
		t.Fatalf("ticket 结构不符: %+v", ticket)
	}
	if d := time.Until(ticket.ExpiresAt); d < 14*time.Minute || d > 15*time.Minute+time.Second {
		t.Fatalf("有效期应约 15 分钟: %v", d)
	}
	if !strings.Contains(ticket.CurlExample, ticket.UploadURL) || !strings.Contains(ticket.CurlExample, "--data-binary") {
		t.Fatalf("curl_example 不符: %s", ticket.CurlExample)
	}
	if _, err := e.pub.CreateUpload(ctx, e.alice, "up-app", 0); err == nil || err.(*apps.Error).Code != "VALIDATION" {
		t.Fatalf("size=0 应 VALIDATION: %v", err)
	}
	if _, err := e.pub.CreateUpload(ctx, e.alice, "up-app", MaxZipSize+1); err == nil || err.(*apps.Error).Code != "PAYLOAD_TOO_LARGE" {
		t.Fatalf("size 超限应 PAYLOAD_TOO_LARGE: %v", err)
	}
	if _, err := e.pub.CreateUpload(ctx, e.bob, "up-app", 10); err == nil || err.(*apps.Error).Code != "FORBIDDEN_APP" {
		t.Fatalf("非 owner 应 FORBIDDEN_APP: %v", err)
	}
	if _, err := e.pub.CreateUpload(ctx, e.alice, "no-such", 10); err == nil || err.(*apps.Error).Code != "NOT_FOUND" {
		t.Fatalf("未知应用应 NOT_FOUND: %v", err)
	}
	if _, err := e.pub.CreateUpload(ctx, e.admin, "up-app", 10); err != nil {
		t.Fatalf("admin 应可代传: %v", err)
	}

	// —— raw 直传：成功 / 一次性 / 错 token / 过期 / 超量 ——
	put := func(url string, body []byte) *http.Response {
		req, _ := http.NewRequest(http.MethodPut, e.srv.URL+url, bytes.NewReader(body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("PUT: %v", err)
		}
		return resp
	}
	payload := bytes.Repeat([]byte("PK\x03\x04test"), 128) // 1024 字节
	tk, _ := e.pub.CreateUpload(ctx, e.alice, "up-app", int64(len(payload)))
	resp := put(tk.UploadURL, payload)
	if resp.StatusCode != 200 {
		t.Fatalf("raw 直传应 200: %d %s", resp.StatusCode, errCode(t, resp))
	}
	var got struct {
		UploadID  string `json:"upload_id"`
		SizeBytes int64  `json:"size_bytes"`
		Received  bool   `json:"received"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&got)
	resp.Body.Close()
	if !got.Received || got.SizeBytes != int64(len(payload)) {
		t.Fatalf("直传出参不符: %+v", got)
	}
	if fi, err := os.Stat(e.pub.stagePath(tk.UploadID)); err != nil || fi.Size() != int64(len(payload)) {
		t.Fatalf("暂存文件不符: %v", err)
	}
	if resp := put(tk.UploadURL, payload); resp.StatusCode != 409 || errCode(t, resp) != "CONFLICT" {
		t.Fatalf("token 复用应 409 CONFLICT: %d", resp.StatusCode)
	}
	badURL := strings.Replace(tk.UploadURL, "token=", "token=ff", 1)
	if resp := put(badURL, payload); resp.StatusCode != 401 {
		t.Fatalf("错 token 应 401: %d", resp.StatusCode)
	}
	resp.Body.Close()
	if resp := put("/api/uploads/00000000-0000-4000-8000-000000000000/raw?token=aa", payload); resp.StatusCode != 404 {
		t.Fatalf("未知会话应 404: %d", resp.StatusCode)
	}
	resp.Body.Close()
	noTok := strings.Split(tk.UploadURL, "?")[0]
	if resp := put(noTok, payload); resp.StatusCode != 401 {
		t.Fatalf("缺 token 应 401: %d", resp.StatusCode)
	}
	resp.Body.Close()

	expTk, _ := e.pub.CreateUpload(ctx, e.alice, "up-app", 16)
	if _, err := e.st.Pool.Exec(ctx, `UPDATE platform.upload_sessions SET expires_at = now() - interval '1 minute' WHERE id = $1`, expTk.UploadID); err != nil {
		t.Fatalf("置过期: %v", err)
	}
	if resp := put(expTk.UploadURL, []byte("0123456789abcdef")); resp.StatusCode != 410 || errCode(t, resp) != "EXPIRED" {
		t.Fatalf("过期应 410 EXPIRED: %d", resp.StatusCode)
	}
	smallTk, _ := e.pub.CreateUpload(ctx, e.alice, "up-app", 8)
	if resp := put(smallTk.UploadURL, bytes.Repeat([]byte("x"), 64)); resp.StatusCode != 413 || errCode(t, resp) != "PAYLOAD_TOO_LARGE" {
		t.Fatalf("超声明大小应 413: %d", resp.StatusCode)
	}

	// —— multipart：未挂 release 时 503（暂存成功）；门禁与缺字段 ——
	mp := func(uid int64, slug string, file []byte, withFile bool) *http.Response {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		_ = mw.WriteField("app", slug)
		if withFile {
			fw, _ := mw.CreateFormFile("file", "dist.zip")
			_, _ = fw.Write(file)
		}
		mw.Close()
		req, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/api/uploads", &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		if uid > 0 {
			req.Header.Set("Authorization", "Bearer "+e.token(t, uid))
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("multipart: %v", err)
		}
		return resp
	}
	if resp := mp(0, "up-app", payload, true); resp.StatusCode != 401 {
		t.Fatalf("匿名 multipart 应 401: %d", resp.StatusCode)
	}
	resp.Body.Close()
	if resp := mp(e.bob, "up-app", payload, true); resp.StatusCode != 403 || errCode(t, resp) != "FORBIDDEN_APP" {
		t.Fatalf("非 owner multipart 应 403: %d", resp.StatusCode)
	}
	if resp := mp(e.alice, "up-app", nil, false); resp.StatusCode != 400 || errCode(t, resp) != "VALIDATION" {
		t.Fatalf("缺 file 应 400: %d", resp.StatusCode)
	}
	if resp := mp(e.alice, "up-app", payload, true); resp.StatusCode != 503 || errCode(t, resp) != "UNAVAILABLE" {
		t.Fatalf("release 未挂接应 503: %d", resp.StatusCode)
	}
	// 暂存目录应有 web 通道落盘文件
	ents, _ := os.ReadDir(e.pub.dataDir + "/uploads")
	if len(ents) == 0 {
		t.Fatalf("multipart 应已暂存文件")
	}
}
