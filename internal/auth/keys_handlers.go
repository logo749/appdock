package auth

import (
	"archive/zip"
	"bytes"
	"errors"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/logo749/appdock/internal/audit"
	"github.com/logo749/appdock/internal/store"
)

// KeyHandlers 接入凭据与接入包 REST（契约 rest-api.md，FR-003/004）。
// 一人一 key 以"签发即轮换"实现：新 key 生效同时旧 key 吊销（见 store.IssueAPIKey）。
type KeyHandlers struct {
	Keys     KeyStore
	Users    UserStore
	Audit    *audit.Recorder
	Skill    fs.FS // 接入包文本源（skill/ 子树）
	Template fs.FS // 模板源码子集（template/app 子树）
}

// NewKeyHandlers 装配凭据/接入包处理器。
func NewKeyHandlers(keys KeyStore, users UserStore, rec *audit.Recorder, skillFS, templateFS fs.FS) *KeyHandlers {
	return &KeyHandlers{Keys: keys, Users: users, Audit: rec, Skill: skillFS, Template: templateFS}
}

// Register 挂载路由（会话鉴权由 web.Router.API 套用）。
func (h *KeyHandlers) Register(r Router) {
	r.API("GET /api/keys", h.handleList)
	r.API("POST /api/keys", h.handleCreate)
	r.API("DELETE /api/keys/{id}", h.handleRevoke)
	r.API("GET /api/skillpack", h.handleSkillpack)
}

func (h *KeyHandlers) handleList(w http.ResponseWriter, r *http.Request) {
	uid, _ := UserIDFrom(r.Context())
	keys, err := h.Keys.ListKeysByUser(r.Context(), uid)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "key 列表查询失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
}

func (h *KeyHandlers) handleCreate(w http.ResponseWriter, r *http.Request) {
	uid, _ := UserIDFrom(r.Context())
	var req struct {
		Name string `json:"name"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len([]rune(name)) > 40 {
		writeError(w, http.StatusBadRequest, "VALIDATION_FAILED", "name 须为 1–40 字符")
		return
	}
	plain, hash, err := GenerateAPIKey()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "key 生成失败")
		return
	}
	k, err := h.Keys.IssueAPIKey(r.Context(), uid, name, hash)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "key 签发失败")
		return
	}
	h.Audit.Record(r.Context(), audit.Entry{
		ActorID: audit.ActorPtr(uid), Action: audit.ActionKeyCreate, ObjectType: "key",
		ObjectID: strconv.FormatInt(k.ID, 10), Result: audit.ResultOK, Detail: map[string]any{"name": name},
	})
	// 明文仅此一次返回
	writeJSON(w, http.StatusCreated, map[string]any{"id": k.ID, "name": k.Name, "key": plain})
}

func (h *KeyHandlers) handleRevoke(w http.ResponseWriter, r *http.Request) {
	uid, _ := UserIDFrom(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_FAILED", "key id 非法")
		return
	}
	k, err := h.Keys.KeyByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "key 不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "key 查询失败")
		return
	}
	if k.UserID != uid {
		u, err := h.Users.UserByID(r.Context(), uid)
		if err != nil || u.Role != "admin" {
			h.Audit.Record(r.Context(), audit.Entry{
				ActorID: audit.ActorPtr(uid), Action: audit.ActionAdminDenied, ObjectType: "key",
				ObjectID: strconv.FormatInt(id, 10), Result: audit.ResultDenied,
			})
			writeError(w, http.StatusForbidden, "FORBIDDEN", "只能吊销本人 key（admin 例外）")
			return
		}
	}
	if err := h.Keys.RevokeAPIKey(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "key 吊销失败")
		return
	}
	h.Audit.Record(r.Context(), audit.Entry{
		ActorID: audit.ActorPtr(uid), Action: audit.ActionKeyRevoke, ObjectType: "key",
		ObjectID: strconv.FormatInt(id, 10), Result: audit.ResultOK,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleSkillpack 下载开发接入包 zip：SKILL/conventions/渲染后的 mcp-config/模板源码/README。
// 每次下载签发新 key（轮换，旧 key 立即失效）；明文仅此次出现在包内。
func (h *KeyHandlers) handleSkillpack(w http.ResponseWriter, r *http.Request) {
	uid, _ := UserIDFrom(r.Context())
	plain, hash, err := GenerateAPIKey()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "key 生成失败")
		return
	}
	k, err := h.Keys.IssueAPIKey(r.Context(), uid, "skillpack", hash)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "key 签发失败")
		return
	}

	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	mcpURL := scheme + "://" + r.Host + "/mcp"
	cfgTmpl, err := fs.ReadFile(h.Skill, "skill/mcp-config.json.tmpl")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "接入包源缺失")
		return
	}
	cfg := strings.ReplaceAll(string(cfgTmpl), "{{MCP_URL}}", mcpURL)
	cfg = strings.ReplaceAll(cfg, "{{API_KEY}}", plain)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	addFile := func(name string, content []byte) error {
		fw, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = fw.Write(content)
		return err
	}
	for _, name := range []string{"SKILL.md", "conventions.md"} {
		b, err := fs.ReadFile(h.Skill, "skill/"+name)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "INTERNAL", "接入包源缺失："+name)
			return
		}
		if err := addFile(name, b); err != nil {
			writeError(w, http.StatusInternalServerError, "INTERNAL", "接入包打包失败")
			return
		}
	}
	if err := addFile("mcp-config.json", []byte(cfg)); err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "接入包打包失败")
		return
	}
	readme := "# AppDock 开发接入包\n\n" +
		"1. 将 `mcp-config.json` 的 `mcp` 段合并进 OpenCode 配置（项目 `opencode.json` 或全局配置）。\n" +
		"2. 把 `SKILL.md` 放入 OpenCode 可发现的 Skill 目录（或在会话中引用）。\n" +
		"3. `template/` 为应用起点：复制后改 `app.json` 的 name 为你的应用 slug，`npm install && npm run dev`。\n\n" +
		"注意：包内 API key 明文仅此一次；每次下载接入包会轮换 key（旧 key 立即失效）。\n" +
		"生成时间：" + time.Now().Format(time.RFC3339) + "\n"
	if err := addFile("README.md", []byte(readme)); err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "接入包打包失败")
		return
	}
	err = fs.WalkDir(h.Template, "template/app", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(h.Template, p)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(p, "template/app/")
		return addFile("template/"+rel, b)
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "模板打包失败")
		return
	}
	if err := zw.Close(); err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "接入包打包失败")
		return
	}

	h.Audit.Record(r.Context(), audit.Entry{
		ActorID: audit.ActorPtr(uid), Action: audit.ActionKeyCreate, ObjectType: "key",
		ObjectID: strconv.FormatInt(k.ID, 10), Result: audit.ResultOK, Detail: map[string]any{"name": "skillpack"},
	})
	h.Audit.Record(r.Context(), audit.Entry{
		ActorID: audit.ActorPtr(uid), Action: audit.ActionSkillpack, ObjectType: "skillpack",
		ObjectID: strconv.FormatInt(uid, 10), Result: audit.ResultOK,
	})
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="appdock-skillpack.zip"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}
