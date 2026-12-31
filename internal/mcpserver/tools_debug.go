package mcpserver

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/logo749/appdock/internal/apps"
	"github.com/logo749/appdock/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// logEntry get_logs 出参条目（契约 mcp-tools.md debug 组）。
type logEntry struct {
	Ts     string         `json:"ts"`
	Level  string         `json:"level"`
	Event  string         `json:"event"`
	Detail map[string]any `json:"detail"`
}

// LogRing 平台运行日志环形缓冲（T028 get_logs kind=server）：容量固定，新→旧快照。
type LogRing struct {
	mu  sync.Mutex
	cap int
	buf []logEntry
}

// NewLogRing 创建容量 capacity 的环形缓冲。
func NewLogRing(capacity int) *LogRing {
	if capacity < 1 {
		capacity = 1
	}
	return &LogRing{cap: capacity}
}

// Push 追加一条日志（超容量淘汰最旧）。
func (r *LogRing) Push(e logEntry) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.buf = append(r.buf, e)
	if len(r.buf) > r.cap {
		r.buf = r.buf[len(r.buf)-r.cap:]
	}
}

// Snapshot 返回最新 limit 条（新→旧）。
func (r *LogRing) Snapshot(limit int) []logEntry {
	r.mu.Lock()
	defer r.mu.Unlock()
	if limit <= 0 || limit > len(r.buf) {
		limit = len(r.buf)
	}
	out := make([]logEntry, 0, limit)
	for i := len(r.buf) - 1; i >= len(r.buf)-limit; i-- {
		out = append(out, r.buf[i])
	}
	return out
}

// RingHandler slog.Handler 包装：日志同时写入环形缓冲与下游 handler（main 装配）。
type RingHandler struct {
	next slog.Handler
	ring *LogRing
}

// NewRingHandler 包装下游 handler，使运行日志可经 get_logs kind=server 查询。
func NewRingHandler(next slog.Handler, ring *LogRing) *RingHandler {
	return &RingHandler{next: next, ring: ring}
}

func (h *RingHandler) Enabled(ctx context.Context, l slog.Level) bool { return h.next.Enabled(ctx, l) }

func (h *RingHandler) Handle(ctx context.Context, r slog.Record) error {
	detail := map[string]any{}
	r.Attrs(func(a slog.Attr) bool { detail[a.Key] = a.Value.String(); return true })
	h.ring.Push(logEntry{
		Ts: r.Time.UTC().Format(time.RFC3339), Level: strings.ToLower(r.Level.String()),
		Event: r.Message, Detail: detail,
	})
	return h.next.Handle(ctx, r)
}

func (h *RingHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &RingHandler{next: h.next.WithAttrs(attrs), ring: h.ring}
}

func (h *RingHandler) WithGroup(name string) slog.Handler {
	return &RingHandler{next: h.next.WithGroup(name), ring: h.ring}
}

type getLogsArgs struct {
	App   string `json:"app,omitempty" jsonschema:"应用 slug（可选；kind 为 publish 且省略时聚合本人全部应用，admin 为全部可见应用）"`
	Kind  string `json:"kind" jsonschema:"日志类型：publish（发布/校验/回滚/下架日志，本人应用，admin 例外）或 server（平台运行日志，仅 admin）"`
	Limit int    `json:"limit,omitempty" jsonschema:"返回条数，默认 50，上限 200"`
}

type getLogsOut struct {
	Entries []logEntry `json:"entries"`
}

// RegisterDebugTools 注册 debug 组工具（T028 get_logs）。
// publish 日志取自审计（发布失败/校验失败均以 app.publish result=error 落库）；server 日志取自运行环形缓冲。
func (s *Server) RegisterDebugTools(appSvc *apps.Service, st *store.Store, ring *LogRing) {
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "get_logs",
		Description: "查日志排障：kind=publish 查应用发布/校验/回滚/下架日志（默认本人应用，可用 app 指定单个）；kind=server 查平台运行日志（仅 admin）。新→旧，默认 50 条，上限 200。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in getLogsArgs) (*mcp.CallToolResult, getLogsOut, error) {
		uid, err := toolUser(ctx)
		if err != nil {
			return nil, getLogsOut{}, err
		}
		limit := in.Limit
		if limit == 0 {
			limit = 50
		}
		if limit < 0 || limit > 200 {
			return nil, getLogsOut{}, &apps.Error{Code: "VALIDATION", Message: "limit 须在 1–200 之间"}
		}
		switch in.Kind {
		case "server":
			if !appSvc.IsAdmin(ctx, uid) {
				return nil, getLogsOut{}, &apps.Error{Code: "FORBIDDEN", Message: "server 日志仅管理员可查"}
			}
			return nil, getLogsOut{Entries: ring.Snapshot(limit)}, nil
		case "publish":
			slugs, err := s.publishLogSlugs(ctx, appSvc, uid, in.App)
			if err != nil {
				return nil, getLogsOut{}, err
			}
			recs, err := st.ListAppAudit(ctx, slugs, limit)
			if err != nil {
				return nil, getLogsOut{}, err
			}
			entries := make([]logEntry, 0, len(recs))
			for _, r := range recs {
				detail := map[string]any{"app": r.ObjectID}
				for k, v := range r.Detail {
					detail[k] = v
				}
				entries = append(entries, logEntry{
					Ts: r.CreatedAt.UTC().Format(time.RFC3339), Level: auditLevel(r.Result),
					Event: r.Action, Detail: detail,
				})
			}
			return nil, getLogsOut{Entries: entries}, nil
		default:
			return nil, getLogsOut{}, &apps.Error{Code: "VALIDATION", Message: "kind 须为 publish 或 server"}
		}
	})
}

// publishLogSlugs 解析 publish 日志的应用范围：指定 app 走管理权限校验；省略时本人应用（admin 为全部可见）。
func (s *Server) publishLogSlugs(ctx context.Context, appSvc *apps.Service, uid int64, slug string) ([]string, error) {
	if slug != "" {
		if _, err := appSvc.RequireManage(ctx, uid, slug); err != nil {
			return nil, err
		}
		return []string{slug}, nil
	}
	if appSvc.IsAdmin(ctx, uid) {
		list, err := appSvc.ListVisible(ctx, uid)
		if err != nil {
			return nil, err
		}
		slugs := make([]string, 0, len(list))
		for _, a := range list {
			slugs = append(slugs, a.Slug)
		}
		return slugs, nil
	}
	mine, err := appSvc.ListMine(ctx, uid)
	if err != nil {
		return nil, err
	}
	slugs := make([]string, 0, len(mine))
	for _, a := range mine {
		slugs = append(slugs, a.Slug)
	}
	return slugs, nil
}

// auditLevel 审计结果→日志级别映射。
func auditLevel(result string) string {
	switch result {
	case "error":
		return "error"
	case "denied":
		return "warn"
	default:
		return "info"
	}
}
