// Package dataapi 数据管理网页 API（002：US1 浏览 / US2 单条删除）。
// 复用 apps.RequireManage 门禁与 datax PostgREST 通道；浏览不记审计，删除记 data.delete。
package dataapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/logo749/appdock/internal/apps"
	"github.com/logo749/appdock/internal/audit"
	"github.com/logo749/appdock/internal/auth"
	"github.com/logo749/appdock/internal/datax"
	"github.com/logo749/appdock/internal/modeling"
	"github.com/logo749/appdock/internal/store"
)

// Service 数据管理编排。
type Service struct {
	svc    *apps.Service
	eng    *modeling.Engine
	issuer *auth.TokenIssuer
	rec    *audit.Recorder
	base   string
	client *http.Client
}

// NewService 构造（postgrestURL 为内部回环地址）。
func NewService(svc *apps.Service, eng *modeling.Engine, issuer *auth.TokenIssuer, rec *audit.Recorder, postgrestURL string) *Service {
	return &Service{svc: svc, eng: eng, issuer: issuer, rec: rec,
		base: strings.TrimRight(postgrestURL, "/"), client: &http.Client{Timeout: 15 * time.Second}}
}

func errf(code, message string) *apps.Error { return &apps.Error{Code: code, Message: message} }

// AppItem GET /api/data/apps 出参元素。
type AppItem struct {
	Slug        string `json:"slug"`
	DisplayName string `json:"display_name"`
	Status      string `json:"status"`
	OwnerName   string `json:"owner_name"`
}

// ListApps 可管理应用清单：owner 本人全部（含 draft/unpublished）；admin 全部。
// 复用 ListVisible(admin=true 即全量) 与 ListMine，无需新增 store 方法（002 偏差①）。
func (s *Service) ListApps(ctx context.Context, userID int64) ([]AppItem, error) {
	var list []store.App
	if s.svc.IsAdmin(ctx, userID) {
		all, err := s.svc.ListVisible(ctx, userID)
		if err != nil {
			return nil, err
		}
		list = all
	} else {
		mine, err := s.svc.ListMine(ctx, userID)
		if err != nil {
			return nil, err
		}
		for _, m := range mine {
			list = append(list, m.App)
		}
	}
	ids := make([]int64, 0, len(list))
	for _, a := range list {
		ids = append(ids, a.OwnerID)
	}
	names, err := s.svc.OwnerNames(ctx, ids)
	if err != nil {
		names = map[int64]string{} // 负责人名非关键路径，降级为空
	}
	out := make([]AppItem, 0, len(list))
	for _, a := range list {
		out = append(out, AppItem{Slug: a.Slug, DisplayName: a.DisplayName, Status: a.Status, OwnerName: names[a.OwnerID]})
	}
	return out, nil
}

// TableItem GET tables 出参元素。
type TableItem struct {
	Table string `json:"table"`
	Rows  int64  `json:"rows"`
}

// Tables 表清单 + 实时记录数（count=exact，逐表一次回环调用）。
func (s *Service) Tables(ctx context.Context, userID int64, slug string) ([]TableItem, error) {
	app, err := s.svc.RequireManage(ctx, userID, slug)
	if err != nil {
		return nil, err
	}
	infos, err := s.eng.ListTables(ctx, app.ID)
	if err != nil {
		return nil, err
	}
	out := make([]TableItem, 0, len(infos))
	for _, t := range infos {
		q := url.Values{"limit": []string{"1"}}
		status, body, total, err := datax.Call(ctx, s.client, s.base, s.issuer, userID, app.Slug, http.MethodGet, t.Name, q, nil, datax.WithCount())
		if err != nil {
			return nil, err
		}
		if status != http.StatusOK && status != http.StatusPartialContent { // count=exact 时 PostgREST 返回 206
			return nil, datax.PgrstError(status, body)
		}
		if total < 0 {
			return nil, errf("INTERNAL", "记录数解析失败："+t.Name)
		}
		out = append(out, TableItem{Table: t.Name, Rows: total})
	}
	return out, nil
}

// Schema 列结构（平台建模镜像，与 MCP describe_table 同源）。
func (s *Service) Schema(ctx context.Context, userID int64, slug, table string) ([]modeling.Column, error) {
	app, err := s.svc.RequireManage(ctx, userID, slug)
	if err != nil {
		return nil, err
	}
	if !datax.ColRe.MatchString(table) {
		return nil, errf("VALIDATION", "表名非法："+table)
	}
	return s.eng.DescribeTable(ctx, app.ID, table)
}

// RecordsParams records 入参（handler 解析后传入）。
type RecordsParams struct {
	Limit     int
	Offset    int
	FilterCol string
	FilterOp  string
	FilterVal string
	HasFilter bool
}

// RecordsOut records 出参。
type RecordsOut struct {
	Rows   []map[string]any `json:"rows"`
	Total  int64            `json:"total"`
	Limit  int              `json:"limit"`
	Offset int              `json:"offset"`
}

// eqFilterTypes eq 过滤支持的列类型（jsonb 不支持，契约 data-api.md）。
var eqFilterTypes = map[string]bool{
	"text": true, "int": true, "bigint": true, "numeric": true,
	"bool": true, "date": true, "timestamptz": true, "uuid": true,
}

// Records 分页浏览 + 单列过滤；排序固定 id.desc；total 为过滤后总数。
func (s *Service) Records(ctx context.Context, userID int64, slug, table string, p RecordsParams) (RecordsOut, error) {
	app, err := s.svc.RequireManage(ctx, userID, slug)
	if err != nil {
		return RecordsOut{}, err
	}
	if !datax.ColRe.MatchString(table) {
		return RecordsOut{}, errf("VALIDATION", "表名非法："+table)
	}
	limit := p.Limit
	if limit == 0 {
		limit = 20
	}
	if limit != 20 && limit != 50 && limit != 100 {
		return RecordsOut{}, errf("VALIDATION", "limit 须为 20/50/100")
	}
	if p.Offset < 0 {
		return RecordsOut{}, errf("VALIDATION", "offset 不能为负")
	}
	q := url.Values{}
	q.Set("limit", strconv.Itoa(limit))
	q.Set("offset", strconv.Itoa(p.Offset))
	q.Set("order", "id.desc")
	if p.HasFilter {
		cols, err := s.eng.DescribeTable(ctx, app.ID, table)
		if err != nil {
			return RecordsOut{}, err
		}
		var col *modeling.Column
		for i := range cols {
			if cols[i].Name == p.FilterCol {
				col = &cols[i]
				break
			}
		}
		if col == nil {
			return RecordsOut{}, errf("VALIDATION", "过滤列不存在："+p.FilterCol)
		}
		value := p.FilterVal
		switch p.FilterOp {
		case "like":
			if col.Type != "text" {
				return RecordsOut{}, errf("VALIDATION", "like 仅支持 text 列（当前列类型："+col.Type+"）")
			}
			value = "*" + value + "*"
		case "eq":
			if !eqFilterTypes[col.Type] {
				return RecordsOut{}, errf("VALIDATION", "该列类型不支持过滤："+col.Type)
			}
			switch col.Type {
			case "bool":
				if value != "true" && value != "false" {
					return RecordsOut{}, errf("VALIDATION", "bool 列过滤值须为 true/false")
				}
			case "int", "bigint":
				if _, err := strconv.ParseInt(value, 10, 64); err != nil {
					return RecordsOut{}, errf("VALIDATION", "整数列过滤值须为整数："+value)
				}
			case "numeric":
				if _, err := strconv.ParseFloat(value, 64); err != nil {
					return RecordsOut{}, errf("VALIDATION", "numeric 列过滤值须为数值："+value)
				}
			}
		default:
			return RecordsOut{}, errf("VALIDATION", "filter_op 须为 eq 或 like")
		}
		k, v, err := datax.RenderFilter(datax.Filter{Col: p.FilterCol, Op: p.FilterOp, Value: value})
		if err != nil {
			return RecordsOut{}, err
		}
		q.Add(k, v)
	}
	status, body, total, err := datax.Call(ctx, s.client, s.base, s.issuer, userID, app.Slug, http.MethodGet, table, q, nil, datax.WithCount())
	if err != nil {
		return RecordsOut{}, err
	}
	if status != http.StatusOK && status != http.StatusPartialContent { // count=exact 时 PostgREST 返回 206
		return RecordsOut{}, datax.PgrstError(status, body)
	}
	var rows []map[string]any
	if err := json.Unmarshal(body, &rows); err != nil {
		return RecordsOut{}, errf("INTERNAL", "PostgREST 响应解析失败")
	}
	if total < 0 {
		return RecordsOut{}, errf("INTERNAL", "记录总数解析失败")
	}
	return RecordsOut{Rows: rows, Total: total, Limit: limit, Offset: p.Offset}, nil
}

// Delete 按主键删单行（US2）。成功/失败均写审计 data.delete；门禁拒绝另记 denied。
func (s *Service) Delete(ctx context.Context, userID int64, slug, table, idStr string) (int, error) {
	detail := map[string]any{"app": slug, "table": table, "id": idStr}
	fail := func(err *apps.Error, reason string) (int, error) {
		detail["reason"] = reason
		s.rec.Record(ctx, audit.Entry{
			ActorID: audit.ActorPtr(userID), Action: audit.ActionDataDelete,
			ObjectType: "table", ObjectID: slug + "/" + table, Result: audit.ResultError, Detail: detail,
		})
		return 0, err
	}
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || id <= 0 {
		return fail(errf("VALIDATION", "记录 id 须为正整数："+idStr), "validation")
	}
	detail["id"] = id
	if !datax.ColRe.MatchString(table) {
		return fail(errf("VALIDATION", "表名非法："+table), "validation")
	}
	app, err := s.svc.RequireManage(ctx, userID, slug)
	if err != nil {
		detail["reason"] = "forbidden"
		s.rec.Record(ctx, audit.Entry{
			ActorID: audit.ActorPtr(userID), Action: audit.ActionDataDelete,
			ObjectType: "table", ObjectID: slug + "/" + table, Result: audit.ResultDenied, Detail: detail,
		})
		return 0, err
	}
	q := url.Values{"id": []string{fmt.Sprintf("eq.%d", id)}}
	status, body, _, err := datax.Call(ctx, s.client, s.base, s.issuer, userID, app.Slug, http.MethodDelete, table, q, nil)
	if err != nil {
		return fail(errf("INTERNAL", err.Error()), "internal")
	}
	if status != http.StatusOK {
		return fail(errf("VALIDATION", "删除被拒"), "postgrest")
	}
	var rows []map[string]any
	if err := json.Unmarshal(body, &rows); err != nil {
		return fail(errf("INTERNAL", "PostgREST 响应解析失败"), "internal")
	}
	if len(rows) == 0 {
		return fail(errf("NOT_FOUND", "记录不存在"), "not_found")
	}
	s.rec.Record(ctx, audit.Entry{
		ActorID: audit.ActorPtr(userID), Action: audit.ActionDataDelete,
		ObjectType: "table", ObjectID: slug + "/" + table, Result: audit.ResultOK, Detail: detail,
	})
	return len(rows), nil
}
