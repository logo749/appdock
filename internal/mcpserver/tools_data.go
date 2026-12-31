package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/logo749/appdock/internal/apps"
	"github.com/logo749/appdock/internal/auth"
	"github.com/logo749/appdock/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// dataColRe 数据工具列名/表名校验（与建模契约一致）。
var dataColRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

// filterArg 结构化过滤元素（契约：禁止字符串拼接；多元素 AND）。
type filterArg struct {
	Col   string `json:"col" jsonschema:"列名"`
	Op    string `json:"op" jsonschema:"eq|neq|gt|gte|lt|lte|like|in|is"`
	Value any    `json:"value" jsonschema:"比较值；in 为数组；is 为 null/true/false"`
}

// renderFilter 渲染 PostgREST 水平过滤参数（值经 URL 编码，无 SQL 拼接）。
func renderFilter(f filterArg) (string, string, error) {
	if !dataColRe.MatchString(f.Col) {
		return "", "", &apps.Error{Code: "VALIDATION", Message: "filter 列名非法：" + f.Col}
	}
	switch f.Op {
	case "eq", "neq", "gt", "gte", "lt", "lte", "like":
		return f.Col, f.Op + "." + fmt.Sprint(f.Value), nil
	case "in":
		vals, ok := f.Value.([]any)
		if !ok || len(vals) == 0 {
			return "", "", &apps.Error{Code: "VALIDATION", Message: "in 操作的 value 须为非空数组"}
		}
		parts := make([]string, 0, len(vals))
		for _, v := range vals {
			s := fmt.Sprint(v)
			if strings.ContainsAny(s, ",.()\"") {
				s = `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
			}
			parts = append(parts, s)
		}
		return f.Col, "in.(" + strings.Join(parts, ",") + ")", nil
	case "is":
		s := fmt.Sprint(f.Value)
		if s != "null" && s != "true" && s != "false" {
			return "", "", &apps.Error{Code: "VALIDATION", Message: "is 操作的 value 须为 null/true/false"}
		}
		return f.Col, "is." + s, nil
	default:
		return "", "", &apps.Error{Code: "VALIDATION", Message: "不支持的过滤操作：" + f.Op}
	}
}

// pgrstCall 内部 PostgREST 通道：以应用数据 token + Profile 头调用（与前端 /rest 同路径语义）。
// PostgREST schema 缓存经 NOTIFY 异步重载：建表/供给后短暂窗口内可能 PGRST205（表不在缓存），
// 对此做短退避重试（真实 Agent"建表后立即写数"序列同样受益）；其余错误不重试。
func pgrstCall(ctx context.Context, client *http.Client, base string, issuer *auth.TokenIssuer,
	uid int64, slug, method, table string, query url.Values, body any) (int, []byte, error) {
	token, err := issuer.IssueAppToken(uid, slug, time.Now())
	if err != nil {
		return 0, nil, &apps.Error{Code: "INTERNAL", Message: "数据 token 签发失败"}
	}
	u := base + "/" + table
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var payload []byte
	if body != nil {
		payload, err = json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
	}
	for attempt := 0; ; attempt++ {
		var rd io.Reader
		if payload != nil {
			rd = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, method, u, rd)
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept-Profile", "app_"+slug)
		req.Header.Set("Content-Profile", "app_"+slug)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Prefer", "return=representation")
		resp, err := client.Do(req)
		if err != nil {
			return 0, nil, &apps.Error{Code: "INTERNAL", Message: "PostgREST 不可达：" + err.Error()}
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		if err != nil {
			return 0, nil, err
		}
		if resp.StatusCode == http.StatusNotFound && bytes.Contains(b, []byte("PGRST205")) && attempt < 15 {
			select {
			case <-ctx.Done():
				return 0, nil, ctx.Err()
			case <-time.After(200 * time.Millisecond):
			}
			continue
		}
		return resp.StatusCode, b, nil
	}
}

// pgrstError 将 PostgREST 非 2xx 响应映射为平台错误（message 可操作）。
func pgrstError(status int, body []byte) error {
	var pe struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Details string `json:"details"`
	}
	_ = json.Unmarshal(body, &pe)
	msg := pe.Message
	if msg == "" {
		msg = string(body)
	}
	if pe.Details != "" {
		msg += "（" + pe.Details + "）"
	}
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return &apps.Error{Code: "FORBIDDEN_APP", Message: "数据访问被拒：" + msg}
	case http.StatusNotFound:
		return &apps.Error{Code: "NOT_FOUND", Message: "表或 schema 不存在：" + msg}
	default:
		return &apps.Error{Code: "VALIDATION", Message: "数据操作被拒：" + msg}
	}
}

type queryArgs struct {
	App    string      `json:"app"`
	Table  string      `json:"table"`
	Select []string    `json:"select,omitempty" jsonschema:"投影列（可选）"`
	Filter []filterArg `json:"filter,omitempty" jsonschema:"结构化过滤，多元素 AND"`
	Order  string      `json:"order,omitempty" jsonschema:"col.asc 或 col.desc"`
	Limit  int         `json:"limit,omitempty" jsonschema:"默认 20，上限 100"`
	Offset int         `json:"offset,omitempty"`
}

type queryOut struct {
	Rows     []map[string]any `json:"rows"`
	Returned int              `json:"returned"`
}

type insertArgs struct {
	App   string           `json:"app"`
	Table string           `json:"table"`
	Rows  []map[string]any `json:"rows" jsonschema:"1–100 行"`
}

type insertOut struct {
	Inserted []map[string]any `json:"inserted"`
	Count    int              `json:"count"`
}

type updateArgs struct {
	App    string         `json:"app"`
	Table  string         `json:"table"`
	Filter []filterArg    `json:"filter" jsonschema:"必填且非空（防全表更新）"`
	Patch  map[string]any `json:"patch" jsonschema:"待更新列值"`
}

type deleteArgs struct {
	App    string      `json:"app"`
	Table  string      `json:"table"`
	Filter []filterArg `json:"filter" jsonschema:"必填且非空（防全表删除）"`
}

type affectedOut struct {
	Affected int `json:"affected"`
}

// dataToolsDeps 数据组工具依赖。
type dataToolsDeps struct {
	svc    *apps.Service
	issuer *auth.TokenIssuer
	base   string
	client *http.Client
}

// RegisterDataTools 注册 data 组工具（query/insert/update/delete_records）。
// 内部经 PostgREST 通道（与前端同路径）；门禁：仅本人应用（admin 例外）。
func (s *Server) RegisterDataTools(svc *apps.Service, issuer *auth.TokenIssuer, postgrestURL string) {
	d := dataToolsDeps{svc: svc, issuer: issuer, base: strings.TrimRight(postgrestURL, "/"), client: &http.Client{Timeout: 15 * time.Second}}

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "query_records",
		Description: "查询本应用表数据（结构化过滤/投影/排序/分页；limit≤100 默认 20）。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in queryArgs) (*mcp.CallToolResult, queryOut, error) {
		uid, app, err := d.gate(ctx, in.App, in.Table)
		if err != nil {
			return nil, queryOut{}, err
		}
		q := url.Values{}
		limit := in.Limit
		if limit == 0 {
			limit = 20
		}
		if limit < 0 || limit > 100 {
			return nil, queryOut{}, &apps.Error{Code: "VALIDATION", Message: "limit 须为 1–100"}
		}
		if in.Offset < 0 {
			return nil, queryOut{}, &apps.Error{Code: "VALIDATION", Message: "offset 不能为负"}
		}
		q.Set("limit", fmt.Sprint(limit))
		q.Set("offset", fmt.Sprint(in.Offset))
		if len(in.Select) > 0 {
			for _, c := range in.Select {
				if !dataColRe.MatchString(c) {
					return nil, queryOut{}, &apps.Error{Code: "VALIDATION", Message: "select 列名非法：" + c}
				}
			}
			q.Set("select", strings.Join(in.Select, ","))
		}
		if in.Order != "" {
			parts := strings.Split(in.Order, ".")
			if len(parts) != 2 || !dataColRe.MatchString(parts[0]) || (parts[1] != "asc" && parts[1] != "desc") {
				return nil, queryOut{}, &apps.Error{Code: "VALIDATION", Message: "order 须为 col.asc 或 col.desc"}
			}
			q.Set("order", in.Order)
		}
		for _, f := range in.Filter {
			k, v, err := renderFilter(f)
			if err != nil {
				return nil, queryOut{}, err
			}
			q.Add(k, v)
		}
		status, body, err := pgrstCall(ctx, d.client, d.base, d.issuer, uid, app.Slug, http.MethodGet, in.Table, q, nil)
		if err != nil {
			return nil, queryOut{}, err
		}
		if status != http.StatusOK {
			return nil, queryOut{}, pgrstError(status, body)
		}
		var rows []map[string]any
		if err := json.Unmarshal(body, &rows); err != nil {
			return nil, queryOut{}, &apps.Error{Code: "INTERNAL", Message: "PostgREST 响应解析失败"}
		}
		return nil, queryOut{Rows: rows, Returned: len(rows)}, nil
	})

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "insert_records",
		Description: "向本应用表插入 1–100 行，返回落库行（含自动 id/created_at）。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in insertArgs) (*mcp.CallToolResult, insertOut, error) {
		uid, app, err := d.gate(ctx, in.App, in.Table)
		if err != nil {
			return nil, insertOut{}, err
		}
		if len(in.Rows) < 1 || len(in.Rows) > 100 {
			return nil, insertOut{}, &apps.Error{Code: "VALIDATION", Message: "rows 须为 1–100 行"}
		}
		status, body, err := pgrstCall(ctx, d.client, d.base, d.issuer, uid, app.Slug, http.MethodPost, in.Table, nil, in.Rows)
		if err != nil {
			return nil, insertOut{}, err
		}
		if status != http.StatusCreated {
			return nil, insertOut{}, pgrstError(status, body)
		}
		var rows []map[string]any
		if err := json.Unmarshal(body, &rows); err != nil {
			return nil, insertOut{}, &apps.Error{Code: "INTERNAL", Message: "PostgREST 响应解析失败"}
		}
		return nil, insertOut{Inserted: rows, Count: len(rows)}, nil
	})

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "update_records",
		Description: "按非空结构化过滤更新本应用表数据（防全表更新）。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in updateArgs) (*mcp.CallToolResult, affectedOut, error) {
		uid, app, err := d.gate(ctx, in.App, in.Table)
		if err != nil {
			return nil, affectedOut{}, err
		}
		if len(in.Filter) == 0 {
			return nil, affectedOut{}, &apps.Error{Code: "VALIDATION", Message: "update 必须带非空 filter（防全表更新）"}
		}
		if len(in.Patch) == 0 {
			return nil, affectedOut{}, &apps.Error{Code: "VALIDATION", Message: "patch 不能为空"}
		}
		q := url.Values{}
		for _, f := range in.Filter {
			k, v, err := renderFilter(f)
			if err != nil {
				return nil, affectedOut{}, err
			}
			q.Add(k, v)
		}
		status, body, err := pgrstCall(ctx, d.client, d.base, d.issuer, uid, app.Slug, http.MethodPatch, in.Table, q, in.Patch)
		if err != nil {
			return nil, affectedOut{}, err
		}
		if status != http.StatusOK {
			return nil, affectedOut{}, pgrstError(status, body)
		}
		var rows []map[string]any
		if err := json.Unmarshal(body, &rows); err != nil {
			return nil, affectedOut{}, &apps.Error{Code: "INTERNAL", Message: "PostgREST 响应解析失败"}
		}
		return nil, affectedOut{Affected: len(rows)}, nil
	})

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "delete_records",
		Description: "按非空结构化过滤删除本应用表数据（防全表删除）。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in deleteArgs) (*mcp.CallToolResult, affectedOut, error) {
		uid, app, err := d.gate(ctx, in.App, in.Table)
		if err != nil {
			return nil, affectedOut{}, err
		}
		if len(in.Filter) == 0 {
			return nil, affectedOut{}, &apps.Error{Code: "VALIDATION", Message: "delete 必须带非空 filter（防全表删除）"}
		}
		q := url.Values{}
		for _, f := range in.Filter {
			k, v, err := renderFilter(f)
			if err != nil {
				return nil, affectedOut{}, err
			}
			q.Add(k, v)
		}
		status, body, err := pgrstCall(ctx, d.client, d.base, d.issuer, uid, app.Slug, http.MethodDelete, in.Table, q, nil)
		if err != nil {
			return nil, affectedOut{}, err
		}
		if status != http.StatusOK {
			return nil, affectedOut{}, pgrstError(status, body)
		}
		var rows []map[string]any
		if err := json.Unmarshal(body, &rows); err != nil {
			return nil, affectedOut{}, &apps.Error{Code: "INTERNAL", Message: "PostgREST 响应解析失败"}
		}
		return nil, affectedOut{Affected: len(rows)}, nil
	})
}

// gate 数据工具公共门禁：身份 + 表名正则 + 应用管理权。
func (d dataToolsDeps) gate(ctx context.Context, slug, table string) (int64, store.App, error) {
	uid, err := toolUser(ctx)
	if err != nil {
		return 0, store.App{}, err
	}
	if !dataColRe.MatchString(table) {
		return 0, store.App{}, &apps.Error{Code: "VALIDATION", Message: "表名非法：" + table}
	}
	app, err := d.svc.RequireManage(ctx, uid, slug)
	if err != nil {
		return 0, store.App{}, err
	}
	return uid, app, nil
}
