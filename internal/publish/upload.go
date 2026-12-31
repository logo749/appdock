// Package publish 提供双通道发布：一次性上传会话（MCP 直传）与网页 multipart，
// 共用同一套校验与落位（FR-008，契约 rest-api.md / mcp-tools.md / app-manifest.md）。
package publish

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/logo749/appdock/internal/apps"
	"github.com/logo749/appdock/internal/audit"
	"github.com/logo749/appdock/internal/store"
	"github.com/logo749/appdock/internal/web"
)

// MaxZipSize 发布包上限（契约：50MB）。
const MaxZipSize = 52428800

// UploadTTL 一次性上传会话有效期（契约：15 分钟）。
const UploadTTL = 15 * time.Minute

func errf(code, message string) *apps.Error { return &apps.Error{Code: code, Message: message} }

// UploadTicket create_upload 出参（契约 mcp-tools.md）。
type UploadTicket struct {
	UploadID    string    `json:"upload_id"`
	UploadURL   string    `json:"upload_url"`
	ExpiresAt   time.Time `json:"expires_at"`
	CurlExample string    `json:"curl_example"`
}

// ReleaseResult 发布落位出参（T021 release.go 提供实现）。
type ReleaseResult struct {
	Version     int    `json:"version"`
	Semver      string `json:"semver"`
	URL         string `json:"url"`
	PublishedAt string `json:"published_at"`
	// DiskWarning 磁盘水位告警（T028）：发布成功但水位超阈值时明示，不静默失败。
	DiskWarning string `json:"disk_warning,omitempty"`
}

// Service 上传与发布服务。release 由 T021 挂接（校验→原子落位→软链切换）。
type Service struct {
	st        *store.Store
	apps      *apps.Service
	audit     *audit.Recorder
	dataDir   string
	publicURL string // 可选：upload_url 绝对前缀（APPDOCK_PUBLIC_URL）
	locks     appLocks
	release   func(ctx context.Context, app store.App, userID int64, zipPath, channel string) (ReleaseResult, error)
	warnPct   float64 // 磁盘告警阈值（T028，默认 DiskWarnPct；测试可注入）
}

// NewService 装配服务。
func NewService(st *store.Store, appSvc *apps.Service, rec *audit.Recorder, dataDir, publicURL string) *Service {
	return &Service{st: st, apps: appSvc, audit: rec, dataDir: dataDir, publicURL: strings.TrimRight(publicURL, "/"), warnPct: DiskWarnPct}
}

// SetReleaser 挂接发布落位（T021）。
func (s *Service) SetReleaser(fn func(ctx context.Context, app store.App, userID int64, zipPath, channel string) (ReleaseResult, error)) {
	s.release = fn
}

func newUUID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40 // v4
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

func newToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func hashToken(t string) string {
	sum := sha256.Sum256([]byte(t))
	return hex.EncodeToString(sum[:])
}

// CreateUpload 创建一次性上传会话（MCP create_upload 与网页预检共用）。
// 门禁：仅本人应用（admin 例外）；size 1..50MB。
func (s *Service) CreateUpload(ctx context.Context, userID int64, slug string, sizeBytes int64) (UploadTicket, error) {
	app, err := s.apps.RequireManage(ctx, userID, slug)
	if err != nil {
		return UploadTicket{}, err
	}
	if sizeBytes <= 0 {
		return UploadTicket{}, errf("VALIDATION", "size_bytes 须为正整数（zip 实际字节数）")
	}
	if sizeBytes > MaxZipSize {
		return UploadTicket{}, errf("PAYLOAD_TOO_LARGE", fmt.Sprintf("发布包超限：%d 字节 > 上限 %d 字节（50MB）", sizeBytes, MaxZipSize))
	}
	id, err := newUUID()
	if err != nil {
		return UploadTicket{}, errf("INTERNAL", "上传会话生成失败")
	}
	token, err := newToken()
	if err != nil {
		return UploadTicket{}, errf("INTERNAL", "上传 token 生成失败")
	}
	expires := time.Now().Add(UploadTTL)
	if err := s.st.CreateUploadSession(ctx, store.UploadSession{
		ID: id, UserID: userID, AppID: app.ID, TokenHash: hashToken(token), SizeBytes: sizeBytes, ExpiresAt: expires,
	}); err != nil {
		return UploadTicket{}, errf("INTERNAL", "上传会话落库失败")
	}
	path := fmt.Sprintf("/api/uploads/%s/raw?token=%s", id, token)
	uploadURL := path
	if s.publicURL != "" {
		uploadURL = s.publicURL + path
	}
	s.audit.Record(ctx, audit.Entry{
		ActorID: audit.ActorPtr(userID), Action: audit.ActionUploadCreate, ObjectType: "app",
		ObjectID: slug, Result: audit.ResultOK, Detail: map[string]any{"upload_id": id, "size_bytes": sizeBytes},
	})
	return UploadTicket{
		UploadID:    id,
		UploadURL:   uploadURL,
		ExpiresAt:   expires,
		CurlExample: fmt.Sprintf(`curl -X PUT --data-binary @dist.zip "%s"`, uploadURL),
	}, nil
}

// stagePath 上传暂存文件路径（dataDir/uploads/<id>.zip）。
func (s *Service) stagePath(id string) string {
	return filepath.Join(s.dataDir, "uploads", id+".zip")
}

func (s *Service) saveStage(id string, r io.Reader) (int64, error) {
	if err := os.MkdirAll(filepath.Join(s.dataDir, "uploads"), 0o755); err != nil {
		return 0, err
	}
	f, err := os.Create(s.stagePath(id))
	if err != nil {
		return 0, err
	}
	defer f.Close()
	return io.Copy(f, r)
}

// RegisterREST 挂载上传路由：raw 直传为公开路由（一次性 token 鉴权），multipart 走会话鉴权。
func RegisterREST(rt *web.Router, s *Service) {
	rt.PublicAPI("PUT /api/uploads/{id}/raw", s.handleRaw)
	rt.API("POST /api/uploads", s.handleMultipart)
	rt.API("GET /api/apps/{slug}/versions", s.handleVersions)
	rt.API("POST /api/apps/{slug}/rollback", s.handleRollback)
}

// handleRaw PUT /api/uploads/{id}/raw?token=：一次性 token 直传 zip 字节。
func (s *Service) handleRaw(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	token := r.URL.Query().Get("token")
	if token == "" {
		web.WriteError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "缺少上传 token")
		return
	}
	sess, err := s.st.ClaimUploadSession(r.Context(), id, hashToken(token))
	if err != nil {
		s.classifyClaimError(w, r, id, token)
		return
	}
	// 声明大小即上限：超出即拒（防超量写入磁盘）。
	body := http.MaxBytesReader(w, r.Body, sess.SizeBytes)
	n, err := s.saveStage(id, body)
	if err != nil {
		if strings.Contains(err.Error(), "http: request body too large") {
			web.WriteError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE",
				fmt.Sprintf("上传字节数超过声明的 size_bytes=%d", sess.SizeBytes))
			return
		}
		web.WriteError(w, http.StatusInternalServerError, "INTERNAL", "上传写入失败")
		return
	}
	if n == 0 {
		web.WriteError(w, http.StatusBadRequest, "VALIDATION", "上传内容为空")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{"upload_id": id, "size_bytes": n, "received": true})
}

// classifyClaimError 核销失败分类：不存在 404 / 错 token 401 / 已用 409 / 过期 410。
func (s *Service) classifyClaimError(w http.ResponseWriter, r *http.Request, id, token string) {
	sess, err := s.st.UploadSessionByID(r.Context(), id)
	if err != nil {
		web.WriteError(w, http.StatusNotFound, "NOT_FOUND", "上传会话不存在")
		return
	}
	if sess.TokenHash != hashToken(token) {
		web.WriteError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "上传 token 无效")
		return
	}
	if sess.UsedAt != nil {
		web.WriteError(w, http.StatusConflict, "CONFLICT", "上传 token 已使用（一次性），请重新 create_upload")
		return
	}
	web.WriteError(w, http.StatusGone, "EXPIRED", "上传会话已过期（15 分钟），请重新 create_upload")
}

// handleMultipart POST /api/uploads：网页通道 multipart(file+app)，同步校验→落位→发布（T021 挂接）。
func (s *Service) handleMultipart(w http.ResponseWriter, r *http.Request) {
	uid, _ := web.UserIDFrom(r.Context())
	r.Body = http.MaxBytesReader(w, r.Body, MaxZipSize+1024*1024) // 包体+表单开销
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		web.WriteError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE",
			fmt.Sprintf("发布包超限（上限 %d 字节/50MB）或表单非法", MaxZipSize))
		return
	}
	defer r.MultipartForm.RemoveAll()
	slug := r.FormValue("app")
	app, err := s.apps.RequireManage(r.Context(), uid, slug)
	if err != nil {
		writeAppsError(w, err)
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		web.WriteError(w, http.StatusBadRequest, "VALIDATION", "缺少 file 字段（zip 产物包）")
		return
	}
	defer file.Close()
	if header.Size > MaxZipSize {
		web.WriteError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE",
			fmt.Sprintf("发布包超限：%d 字节 > 上限 %d 字节（50MB）", header.Size, MaxZipSize))
		return
	}
	id, err := newUUID()
	if err != nil {
		web.WriteError(w, http.StatusInternalServerError, "INTERNAL", "上传会话生成失败")
		return
	}
	if _, err := s.saveStage(id, file); err != nil {
		web.WriteError(w, http.StatusInternalServerError, "INTERNAL", "上传写入失败")
		return
	}
	if s.release == nil {
		web.WriteError(w, http.StatusServiceUnavailable, "UNAVAILABLE", "发布服务未就绪")
		return
	}
	res, err := s.release(r.Context(), app, uid, s.stagePath(id), "web")
	if err != nil {
		writeAppsError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(res)
}

// writeAppsError 业务错误 → HTTP 状态映射（两通道一致）。
func writeAppsError(w http.ResponseWriter, err error) {
	if ae, ok := err.(*apps.Error); ok {
		status := http.StatusBadRequest
		switch ae.Code {
		case "NOT_FOUND":
			status = http.StatusNotFound
		case "FORBIDDEN_APP":
			status = http.StatusForbidden
		case "CONFLICT":
			status = http.StatusConflict
		case "PAYLOAD_TOO_LARGE":
			status = http.StatusRequestEntityTooLarge
		case "MANIFEST_INVALID", "MANIFEST_APP_MISMATCH", "ENTRY_MISSING", "TABLE_NOT_OWNED", "ZIP_UNSAFE_ENTRY":
			status = http.StatusUnprocessableEntity
		case "INTERNAL", "UNAVAILABLE":
			status = http.StatusInternalServerError
		}
		web.WriteError(w, status, ae.Code, ae.Message)
		return
	}
	web.WriteError(w, http.StatusInternalServerError, "INTERNAL", "发布失败")
}
