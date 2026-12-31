package modeling

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/logo749/appdock/internal/audit"
	"github.com/logo749/appdock/internal/store"
)

// 表名/列名契约正则（防 DDL 注入的第一道闸）。
var nameRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

// typeWhitelist 契约类型白名单 → PG 实际类型。
var typeWhitelist = map[string]string{
	"text": "TEXT", "int": "INTEGER", "bigint": "BIGINT", "numeric": "NUMERIC",
	"bool": "BOOLEAN", "date": "DATE", "timestamptz": "TIMESTAMPTZ",
	"jsonb": "JSONB", "uuid": "UUID",
}

// Column 建模列定义（契约 create_table/add_column 入参元素）。
type Column struct {
	Name     string  `json:"name"`
	Type     string  `json:"type"`
	Nullable bool    `json:"nullable"`
	Default  *string `json:"default,omitempty"`
	Unique   bool    `json:"unique,omitempty"`
}

// TableInfo list_tables 出参元素。
type TableInfo struct {
	Name         string `json:"name"`
	ColumnsCount int    `json:"columns_count"`
}

// validateColumn 校验单列：名称正则、类型白名单、default 按类型安全渲染。
func validateColumn(c Column) error {
	if !nameRe.MatchString(c.Name) {
		return errf("VALIDATION", "列名须匹配 ^[a-z][a-z0-9_]{0,62}$："+c.Name)
	}
	if _, ok := typeWhitelist[c.Type]; !ok {
		return errf("VALIDATION", "类型不在白名单（text/int/bigint/numeric/bool/date/timestamptz/jsonb/uuid）："+c.Type)
	}
	return nil
}

// quoteLiteral 字符串字面量安全渲染（standard_conforming_strings=on，单引号翻倍即安全）。
func quoteLiteral(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

var numericRe = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

// defaultExpr 按类型渲染 DEFAULT 表达式：数值/布尔严格字面量校验，其余加引号并显式转型。
func defaultExpr(c Column) (string, error) {
	if c.Default == nil {
		return "", nil
	}
	v := *c.Default
	switch c.Type {
	case "int", "bigint", "numeric":
		if !numericRe.MatchString(v) {
			return "", errf("VALIDATION", "数值默认值非法："+v)
		}
		return "DEFAULT " + v, nil
	case "bool":
		if v != "true" && v != "false" {
			return "", errf("VALIDATION", "布尔默认值须为 true/false："+v)
		}
		return "DEFAULT " + v, nil
	case "jsonb":
		if !json.Valid([]byte(v)) {
			return "", errf("VALIDATION", "jsonb 默认值不是合法 JSON")
		}
		return "DEFAULT " + quoteLiteral(v) + "::jsonb", nil
	default: // text/date/timestamptz/uuid：字面量 + 显式转型（非法值由 PG 拒绝）
		return "DEFAULT " + quoteLiteral(v) + "::" + typeWhitelist[c.Type], nil
	}
}

// columnDDL 渲染单列 DDL 片段。
func columnDDL(c Column) (string, error) {
	def, err := defaultExpr(c)
	if err != nil {
		return "", err
	}
	parts := []string{pgx.Identifier{c.Name}.Sanitize(), typeWhitelist[c.Type]}
	if !c.Nullable {
		parts = append(parts, "NOT NULL")
	}
	if def != "" {
		parts = append(parts, def)
	}
	if c.Unique {
		parts = append(parts, "UNIQUE")
	}
	return strings.Join(parts, " "), nil
}

// effectiveColumns 自动补 id/created_at（除非显式定义同名列，契约 create_table）。
func effectiveColumns(cols []Column) []Column {
	out := make([]Column, 0, len(cols)+2)
	hasID, hasCreated := false, false
	for _, c := range cols {
		if c.Name == "id" {
			hasID = true
		}
		if c.Name == "created_at" {
			hasCreated = true
		}
	}
	if !hasID {
		out = append(out, Column{Name: "id", Type: "bigint"})
	}
	out = append(out, cols...)
	if !hasCreated {
		now := "now()"
		out = append(out, Column{Name: "created_at", Type: "timestamptz", Default: &now})
	}
	return out
}

// CreateTable 建表（DDL + 元数据镜像同事务；失败整体回滚）。
func (e *Engine) CreateTable(ctx context.Context, app store.App, table string, cols []Column) ([]Column, error) {
	if !nameRe.MatchString(table) {
		return nil, errf("VALIDATION", "表名须匹配 ^[a-z][a-z0-9_]{0,62}$："+table)
	}
	if len(cols) < 1 || len(cols) > 30 {
		return nil, errf("VALIDATION", "列数须为 1–30")
	}
	seen := map[string]bool{}
	for _, c := range cols {
		if err := validateColumn(c); err != nil {
			return nil, err
		}
		if seen[c.Name] {
			return nil, errf("VALIDATION", "列名重复："+c.Name)
		}
		seen[c.Name] = true
	}
	eff := effectiveColumns(cols)

	schema := "app_" + app.Slug
	var defs []string
	for _, c := range eff {
		if c.Name == "id" && !seen["id"] {
			defs = append(defs, `id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY`)
			continue
		}
		d, err := columnDDL(c)
		if err != nil {
			return nil, err
		}
		defs = append(defs, d)
	}
	ddl := fmt.Sprintf("CREATE TABLE %s.%s (%s)",
		pgx.Identifier{schema}.Sanitize(), pgx.Identifier{table}.Sanitize(), strings.Join(defs, ", "))

	colsJSON, err := json.Marshal(eff)
	if err != nil {
		return nil, err
	}
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := tx.Exec(ctx, ddl); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "42P07" {
			return nil, errf("CONFLICT", "表已存在："+table)
		}
		return nil, errf("VALIDATION", "建表被数据库拒绝："+err.Error())
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO platform.app_tables (app_id, table_name, columns) VALUES ($1, $2, $3)`,
		app.ID, table, colsJSON); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, errf("CONFLICT", "表已存在："+table)
		}
		return nil, err
	}
	if _, err := tx.Exec(ctx, `NOTIFY pgrst, 'reload schema'`); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	e.audit.Record(ctx, audit.Entry{
		ActorID: audit.ActorPtr(app.OwnerID), Action: audit.ActionCreateTable, ObjectType: "table",
		ObjectID: app.Slug + "/" + table, Result: audit.ResultOK,
	})
	return eff, nil
}

// AddColumn 增列（M1 不支持改列/删列/删表）。nullable 语义由调用层设定（契约默认 true）。
func (e *Engine) AddColumn(ctx context.Context, app store.App, table string, col Column) ([]Column, error) {
	if !nameRe.MatchString(table) {
		return nil, errf("VALIDATION", "表名须匹配 ^[a-z][a-z0-9_]{0,62}$："+table)
	}
	if err := validateColumn(col); err != nil {
		return nil, err
	}
	cols, err := e.mirrorColumns(ctx, app.ID, table)
	if err != nil {
		return nil, err
	}
	for _, c := range cols {
		if c.Name == col.Name {
			return nil, errf("CONFLICT", "列已存在："+col.Name)
		}
	}
	d, err := columnDDL(col)
	if err != nil {
		return nil, err
	}
	ddl := fmt.Sprintf("ALTER TABLE %s.%s ADD COLUMN %s",
		pgx.Identifier{"app_" + app.Slug}.Sanitize(), pgx.Identifier{table}.Sanitize(), d)

	cols = append(cols, col)
	colsJSON, err := json.Marshal(cols)
	if err != nil {
		return nil, err
	}
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := tx.Exec(ctx, ddl); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			switch pgErr.Code {
			case "42701":
				return nil, errf("CONFLICT", "列已存在："+col.Name)
			case "42P01":
				return nil, errf("NOT_FOUND", "表不存在："+table)
			}
		}
		return nil, errf("VALIDATION", "增列被数据库拒绝："+err.Error())
	}
	if _, err := tx.Exec(ctx,
		`UPDATE platform.app_tables SET columns = $3 WHERE app_id = $1 AND table_name = $2`,
		app.ID, table, colsJSON); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `NOTIFY pgrst, 'reload schema'`); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	e.audit.Record(ctx, audit.Entry{
		ActorID: audit.ActorPtr(app.OwnerID), Action: audit.ActionAddColumn, ObjectType: "table",
		ObjectID: app.Slug + "/" + table + "/" + col.Name, Result: audit.ResultOK,
	})
	return cols, nil
}

// mirrorColumns 读元数据镜像（真实结构以 information_schema 为准，镜像供 Agent 上下文与发布校验）。
func (e *Engine) mirrorColumns(ctx context.Context, appID int64, table string) ([]Column, error) {
	var raw []byte
	err := e.pool.QueryRow(ctx,
		`SELECT columns FROM platform.app_tables WHERE app_id = $1 AND table_name = $2`, appID, table).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errf("NOT_FOUND", "表不存在："+table)
	}
	if err != nil {
		return nil, err
	}
	var cols []Column
	if err := json.Unmarshal(raw, &cols); err != nil {
		return nil, err
	}
	return cols, nil
}

// ListTables 本应用已建表（含列数）。
func (e *Engine) ListTables(ctx context.Context, appID int64) ([]TableInfo, error) {
	rows, err := e.pool.Query(ctx,
		`SELECT table_name, jsonb_array_length(columns) FROM platform.app_tables WHERE app_id = $1 ORDER BY table_name`, appID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]TableInfo, 0)
	for rows.Next() {
		var t TableInfo
		if err := rows.Scan(&t.Name, &t.ColumnsCount); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// DescribeTable 表结构（镜像列定义）。
func (e *Engine) DescribeTable(ctx context.Context, appID int64, table string) ([]Column, error) {
	return e.mirrorColumns(ctx, appID, table)
}

// RestExample 数据面访问示例（契约 rest_example 出参）。
func RestExample(slug, table string) string {
	return fmt.Sprintf(`curl -H 'Authorization: Bearer <data-token>' -H 'Accept-Profile: app_%s' '<base>/rest/%s?limit=20'`, slug, table)
}
