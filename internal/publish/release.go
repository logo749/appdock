package publish

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/logo749/appdock/internal/audit"
	"github.com/logo749/appdock/internal/store"
	"github.com/logo749/appdock/internal/web"
)

// maxExtractSize 解压总量护栏（zip bomb 防护，契约未列，实现加固）。
const maxExtractSize = 500 << 20

// appLocks 每应用发布互斥（契约 app-manifest.md：同应用并发发布串行）。
type appLocks struct {
	mu sync.Mutex
	m  map[int64]*sync.Mutex
}

func (l *appLocks) lock(id int64) func() {
	l.mu.Lock()
	if l.m == nil {
		l.m = make(map[int64]*sync.Mutex)
	}
	m, ok := l.m[id]
	if !ok {
		m = &sync.Mutex{}
		l.m[id] = m
	}
	l.mu.Unlock()
	m.Lock()
	return m.Unlock
}

// Release 发布落位（两通道共用，FR-008/009）：
// 互斥 → 校验 → 临时目录解压 → 原子 rename versions/<n> → 写 DB（版本+current 同事务）→ 切 current 软链。
// 任一步失败 current 不变（契约 Edge Case：中断无半成品）。
func (s *Service) Release(ctx context.Context, app store.App, userID int64, zipPath, channel string) (ReleaseResult, error) {
	unlock := s.locks.lock(app.ID)
	defer unlock()
	// 暂存包无论成败均消费（upload_id 严格一次性；失败需重新 create_upload，防磁盘残留）。
	defer os.Remove(zipPath)

	owned, err := s.st.ListTableNames(ctx, app.ID)
	if err != nil {
		return ReleaseResult{}, errf("INTERNAL", "读取应用表清单失败")
	}
	m, err := ValidateZip(zipPath, app, owned)
	if err != nil {
		s.audit.Record(ctx, audit.Entry{
			ActorID: audit.ActorPtr(userID), Action: audit.ActionPublish, ObjectType: "app", ObjectID: app.Slug,
			Result: audit.ResultError, Detail: map[string]any{"channel": channel, "error": err.Error()},
		})
		return ReleaseResult{}, err
	}

	appDir := filepath.Join(s.dataDir, "apps", app.Slug)
	versionsDir := filepath.Join(appDir, "versions")
	if err := os.MkdirAll(versionsDir, 0o755); err != nil {
		return ReleaseResult{}, errf("INTERNAL", "版本目录创建失败")
	}
	n, err := s.st.NextVersion(ctx, app.ID)
	if err != nil {
		return ReleaseResult{}, errf("INTERNAL", "版本号分配失败")
	}

	// 临时目录解压（与 versions 同文件系统，保证 rename 原子）。
	tmpDir := filepath.Join(appDir, ".tmp-"+strconv.FormatInt(time.Now().UnixNano(), 10))
	if err := extractZip(zipPath, tmpDir); err != nil {
		_ = os.RemoveAll(tmpDir)
		return ReleaseResult{}, err
	}
	finalDir := filepath.Join(versionsDir, strconv.Itoa(n))
	if err := os.Rename(tmpDir, finalDir); err != nil {
		_ = os.RemoveAll(tmpDir)
		return ReleaseResult{}, errf("INTERNAL", "版本落位失败")
	}

	// 预置新软链（相对目标，目录可迁移），DB 提交后原子 rename 覆盖 current。
	linkTmp := filepath.Join(appDir, ".current-"+strconv.FormatInt(time.Now().UnixNano(), 10))
	if err := os.Symlink(filepath.Join("versions", strconv.Itoa(n)), linkTmp); err != nil {
		_ = os.RemoveAll(finalDir)
		return ReleaseResult{}, errf("INTERNAL", "软链预置失败")
	}
	mb, _ := json.Marshal(m)
	v, err := s.st.PublishVersion(ctx, store.AppVersion{
		AppID: app.ID, Version: n, Semver: m.Version, Channel: channel,
		Manifest: mb, DirPath: finalDir, CreatedBy: userID,
	}, "published")
	if err != nil {
		_ = os.Remove(linkTmp)
		_ = os.RemoveAll(finalDir)
		s.audit.Record(ctx, audit.Entry{
			ActorID: audit.ActorPtr(userID), Action: audit.ActionPublish, ObjectType: "app", ObjectID: app.Slug,
			Result: audit.ResultError, Detail: map[string]any{"channel": channel, "error": "版本落库失败"},
		})
		return ReleaseResult{}, errf("INTERNAL", "版本落库失败，current 未变")
	}
	if err := os.Rename(linkTmp, filepath.Join(appDir, "current")); err != nil {
		// DB 已提交而软链未切：current 仍指旧版（安全），明示需人工介入。
		s.audit.Record(ctx, audit.Entry{
			ActorID: audit.ActorPtr(userID), Action: audit.ActionPublish, ObjectType: "app", ObjectID: app.Slug,
			Result: audit.ResultError, Detail: map[string]any{"version": n, "error": "软链切换失败，需人工介入"},
		})
		return ReleaseResult{}, errf("INTERNAL", "软链切换失败，current 未变，需人工介入")
	}

	// schema 缓存刷新（发布不改 schema，按契约保持一致性通知；失败仅记日志）。
	if _, err := s.st.Pool.Exec(ctx, `NOTIFY pgrst, 'reload schema'`); err != nil {
		slog.WarnContext(ctx, "NOTIFY pgrst 失败", "error", err)
	}

	s.audit.Record(ctx, audit.Entry{
		ActorID: audit.ActorPtr(userID), Action: audit.ActionPublish, ObjectType: "app", ObjectID: app.Slug,
		Result: audit.ResultOK, Detail: map[string]any{"version": n, "semver": m.Version, "channel": channel},
	})
	// 版本 GC（保留最近 10 版，current/最新版永不删）：best-effort，失败不影响发布结果。
	s.gcVersions(ctx, app, n)
	res := ReleaseResult{
		Version: n, Semver: m.Version, URL: "/apps/" + app.Slug + "/",
		PublishedAt: v.CreatedAt.UTC().Format(time.RFC3339),
	}
	// T028 磁盘水位：超阈值时发布结果明示告警（不静默失败），并落审计 detail。
	if w := diskWarning(DiskUsagePct(s.dataDir), s.warnPct); w != "" {
		res.DiskWarning = w
		slog.WarnContext(ctx, "磁盘水位告警", "app", app.Slug, "disk_usage_pct", DiskUsagePct(s.dataDir))
		s.audit.Record(ctx, audit.Entry{
			ActorID: audit.ActorPtr(userID), Action: audit.ActionPublish, ObjectType: "app", ObjectID: app.Slug,
			Result: audit.ResultOK, Detail: map[string]any{"version": n, "disk_warning": w},
		})
	}
	return res, nil
}

// extractZip 解压到目标目录（条目已经 ValidateZip 安全校验，此处再兜底一次）。
func extractZip(zipPath, dest string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return errf("MANIFEST_INVALID", "zip 无法解析："+err.Error())
	}
	defer zr.Close()
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return errf("INTERNAL", "解压目录创建失败")
	}
	var budget int64 = maxExtractSize
	for _, f := range zr.File {
		if unsafeEntry(f.Name, f.Mode()) {
			return errf("ZIP_UNSAFE_ENTRY", "拒绝危险条目："+f.Name)
		}
		target := filepath.Join(dest, filepath.FromSlash(f.Name))
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return errf("INTERNAL", "解压目录创建失败")
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return errf("INTERNAL", "解压目录创建失败")
		}
		rc, err := f.Open()
		if err != nil {
			return errf("INTERNAL", "zip 条目读取失败")
		}
		out, err := os.Create(target)
		if err != nil {
			rc.Close()
			return errf("INTERNAL", "解压写入失败")
		}
		written, err := io.Copy(out, io.LimitReader(rc, budget+1))
		rc.Close()
		out.Close()
		if err != nil {
			return errf("INTERNAL", "解压写入失败")
		}
		budget -= written
		if budget < 0 {
			return errf("PAYLOAD_TOO_LARGE", "解压总量超过 500MB 护栏")
		}
	}
	return nil
}

// Publish MCP publish_app 入口：会话归属校验 + 暂存文件存在性（已上传未发布）→ Release。
func (s *Service) Publish(ctx context.Context, userID int64, slug, uploadID string) (ReleaseResult, error) {
	app, err := s.apps.RequireManage(ctx, userID, slug)
	if err != nil {
		return ReleaseResult{}, err
	}
	sess, err := s.st.UploadSessionByID(ctx, uploadID)
	if err != nil || sess.AppID != app.ID {
		return ReleaseResult{}, errf("NOT_FOUND", "上传会话不存在或不属于该应用")
	}
	if _, err := os.Stat(s.stagePath(uploadID)); err != nil {
		return ReleaseResult{}, errf("NOT_FOUND", "upload 未上传、已过期或已发布，请重新 create_upload")
	}
	return s.Release(ctx, app, userID, s.stagePath(uploadID), "mcp")
}

// VersionInfo 版本列表出参（契约 mcp-tools.md list_versions / rest-api.md versions）。
type VersionInfo struct {
	Version   int    `json:"version"`
	Semver    string `json:"semver"`
	Channel   string `json:"channel"`
	CreatedAt string `json:"created_at"`
	IsCurrent bool   `json:"is_current"`
}

// Versions 版本历史（owner/admin）。
func (s *Service) Versions(ctx context.Context, userID int64, slug string) ([]VersionInfo, error) {
	app, err := s.apps.RequireManage(ctx, userID, slug)
	if err != nil {
		return nil, err
	}
	vs, err := s.st.ListVersions(ctx, app.ID)
	if err != nil {
		return nil, errf("INTERNAL", "版本列表读取失败")
	}
	out := make([]VersionInfo, 0, len(vs))
	for _, v := range vs {
		out = append(out, VersionInfo{
			Version: v.Version, Semver: v.Semver, Channel: v.Channel,
			CreatedAt: v.CreatedAt.UTC().Format(time.RFC3339),
			IsCurrent: app.CurrentVersion != nil && *app.CurrentVersion == v.Version,
		})
	}
	return out, nil
}

// handleVersions GET /api/apps/{slug}/versions（owner/admin）。
func (s *Service) handleVersions(w http.ResponseWriter, r *http.Request) {
	uid, _ := web.UserIDFrom(r.Context())
	vs, err := s.Versions(r.Context(), uid, r.PathValue("slug"))
	if err != nil {
		writeAppsError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{"versions": vs})
}

// keepVersions 版本 GC 保留数（plan：最近 10 版，current 与最新版永不清理）。
const keepVersions = 10

// RollbackResult 回滚出参（契约 mcp-tools.md rollback_app / rest-api.md rollback）。
type RollbackResult struct {
	CurrentVersion int `json:"current_version"`
}

// Rollback 回滚到任一保留版本（T026，US5）：互斥 → 版本存在性 → 软链预置 → DB 切换 → 软链原子覆盖 → 审计。
// 与发布同序（DB 先于软链）：DB 已切而软链失败时磁盘 current 仍指旧版，明示人工介入。
func (s *Service) Rollback(ctx context.Context, userID int64, slug string, version int) (RollbackResult, error) {
	app, err := s.apps.RequireManage(ctx, userID, slug)
	if err != nil {
		return RollbackResult{}, err
	}
	unlock := s.locks.lock(app.ID)
	defer unlock()

	v, err := s.st.VersionByNumber(ctx, app.ID, version)
	if errors.Is(err, store.ErrNotFound) {
		return RollbackResult{}, errf("NOT_FOUND", "版本不存在或已被 GC："+strconv.Itoa(version))
	}
	if err != nil {
		return RollbackResult{}, errf("INTERNAL", "版本读取失败")
	}
	if _, err := os.Stat(v.DirPath); err != nil {
		return RollbackResult{}, errf("NOT_FOUND", "版本目录缺失（可能已被 GC），无法回滚："+strconv.Itoa(version))
	}

	appDir := filepath.Join(s.dataDir, "apps", app.Slug)
	linkTmp := filepath.Join(appDir, ".current-"+strconv.FormatInt(time.Now().UnixNano(), 10))
	if err := os.Symlink(filepath.Join("versions", strconv.Itoa(version)), linkTmp); err != nil {
		return RollbackResult{}, errf("INTERNAL", "软链预置失败，current 未变")
	}
	from := 0
	if app.CurrentVersion != nil {
		from = *app.CurrentVersion
	}
	if err := s.st.SetAppCurrent(ctx, app.ID, version); err != nil {
		_ = os.Remove(linkTmp)
		return RollbackResult{}, errf("INTERNAL", "回滚落库失败，current 未变")
	}
	if err := os.Rename(linkTmp, filepath.Join(appDir, "current")); err != nil {
		s.audit.Record(ctx, audit.Entry{
			ActorID: audit.ActorPtr(userID), Action: audit.ActionRollback, ObjectType: "app", ObjectID: app.Slug,
			Result: audit.ResultError, Detail: map[string]any{"version": version, "error": "软链切换失败，需人工介入"},
		})
		return RollbackResult{}, errf("INTERNAL", "软链切换失败，磁盘 current 未变，需人工介入")
	}
	s.audit.Record(ctx, audit.Entry{
		ActorID: audit.ActorPtr(userID), Action: audit.ActionRollback, ObjectType: "app", ObjectID: app.Slug,
		Result: audit.ResultOK, Detail: map[string]any{"version": version, "from": from},
	})
	return RollbackResult{CurrentVersion: version}, nil
}

// gcVersions 清理超出保留数的旧版本（目录+DB 记录）。current 与最新版永不删；失败仅记日志不阻断发布。
func (s *Service) gcVersions(ctx context.Context, app store.App, current int) {
	vs, err := s.st.ListVersions(ctx, app.ID) // 新→旧
	if err != nil {
		slog.WarnContext(ctx, "GC 版本列表读取失败", "app", app.Slug, "error", err)
		return
	}
	latest := 0
	if len(vs) > 0 {
		latest = vs[0].Version
	}
	for i, v := range vs {
		if i < keepVersions || v.Version == current || v.Version == latest {
			continue
		}
		if err := os.RemoveAll(v.DirPath); err != nil {
			slog.WarnContext(ctx, "GC 版本目录删除失败", "app", app.Slug, "version", v.Version, "error", err)
			continue
		}
		if err := s.st.DeleteVersion(ctx, app.ID, v.Version); err != nil {
			slog.WarnContext(ctx, "GC 版本记录删除失败", "app", app.Slug, "version", v.Version, "error", err)
		}
	}
}

// handleRollback POST /api/apps/{slug}/rollback（owner/admin，契约 rest-api.md）。
func (s *Service) handleRollback(w http.ResponseWriter, r *http.Request) {
	uid, _ := web.UserIDFrom(r.Context())
	var req struct {
		Version int `json:"version"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<10)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Version < 1 {
		writeAppsError(w, errf("VALIDATION", "请求体须为 {\"version\": 正整数}"))
		return
	}
	res, err := s.Rollback(r.Context(), uid, r.PathValue("slug"), req.Version)
	if err != nil {
		writeAppsError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(res)
}
