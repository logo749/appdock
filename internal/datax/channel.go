// Package datax 是应用数据的 PostgREST 内部通道（002 D1：自 mcpserver 抽取共享）。
// MCP 数据工具与网页数据管理 API 共用本包：过滤渲染、Profile 头、PGRST205 退避重试、错误映射
// 只维护一份；MCP 路径不启用 WithCount，行为与 M1 完全一致。
package datax

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/logo749/appdock/internal/apps"
	"github.com/logo749/appdock/internal/auth"
)

// ColRe 数据列名/表名校验（与建模契约一致）。
var ColRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

// Filter 结构化过滤元素（契约：禁止字符串拼接；多元素 AND）。
type Filter struct {
	Col   string `json:"col" jsonschema:"列名"`
	Op    string `json:"op" jsonschema:"eq|neq|gt|gte|lt|lte|like|in|is"`
	Value any    `json:"value" jsonschema:"比较值；in 为数组；is 为 null/true/false"`
}

// RenderFilter 渲染 PostgREST 水平过滤参数（值经 URL 编码，无 SQL 拼接）。
func RenderFilter(f Filter) (string, string, error) {
	if !ColRe.MatchString(f.Col) {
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

// Option 通道可选项。
type Option func(*callOpts)

type callOpts struct{ count bool }

// WithCount 追加 Prefer count=exact，并从 Content-Range 解析总数（002 网页浏览用；MCP 不启用）。
func WithCount() Option { return func(o *callOpts) { o.count = true } }

// Call 内部 PostgREST 通道：以应用数据 token + Profile 头调用（与前端 /rest 同路径语义）。
// PostgREST schema 缓存经 NOTIFY 异步重载：建表/供给后短暂窗口内可能 PGRST205（表不在缓存），
// 对此做短退避重试（真实 Agent"建表后立即写数"序列同样受益）；其余错误不重试。
// total 仅在启用 WithCount 且响应带 Content-Range 时有效，否则为 -1。
func Call(ctx context.Context, client *http.Client, base string, issuer *auth.TokenIssuer,
	uid int64, slug, method, table string, query url.Values, body any, opts ...Option) (int, []byte, int64, error) {
	var o callOpts
	for _, fn := range opts {
		fn(&o)
	}
	token, err := issuer.IssueAppToken(uid, slug, time.Now())
	if err != nil {
		return 0, nil, -1, &apps.Error{Code: "INTERNAL", Message: "数据 token 签发失败"}
	}
	u := base + "/" + table
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var payload []byte
	if body != nil {
		payload, err = json.Marshal(body)
		if err != nil {
			return 0, nil, -1, err
		}
	}
	prefer := "return=representation"
	if o.count {
		prefer = "return=representation, count=exact"
	}
	for attempt := 0; ; attempt++ {
		var rd io.Reader
		if payload != nil {
			rd = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, method, u, rd)
		if err != nil {
			return 0, nil, -1, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept-Profile", "app_"+slug)
		req.Header.Set("Content-Profile", "app_"+slug)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Prefer", prefer)
		resp, err := client.Do(req)
		if err != nil {
			return 0, nil, -1, &apps.Error{Code: "INTERNAL", Message: "PostgREST 不可达：" + err.Error()}
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		cr := resp.Header.Get("Content-Range")
		resp.Body.Close()
		if err != nil {
			return 0, nil, -1, err
		}
		if resp.StatusCode == http.StatusNotFound && bytes.Contains(b, []byte("PGRST205")) && attempt < 15 {
			select {
			case <-ctx.Done():
				return 0, nil, -1, ctx.Err()
			case <-time.After(200 * time.Millisecond):
			}
			continue
		}
		total := int64(-1)
		if o.count {
			total = parseContentRangeTotal(cr)
		}
		return resp.StatusCode, b, total, nil
	}
}

// parseContentRangeTotal 解析 Content-Range（如 "0-19/123"、"*/0"）的总数；不可解析返回 -1。
func parseContentRangeTotal(cr string) int64 {
	i := strings.LastIndex(cr, "/")
	if i < 0 || i+1 >= len(cr) {
		return -1
	}
	n, err := strconv.ParseInt(cr[i+1:], 10, 64)
	if err != nil {
		return -1
	}
	return n
}

// PgrstError 将 PostgREST 非 2xx 响应映射为平台错误（message 可操作）。
func PgrstError(status int, body []byte) error {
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
