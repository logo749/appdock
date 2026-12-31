package mcpserver

import (
	"context"

	"github.com/logo749/appdock/internal/apps"
	"github.com/logo749/appdock/internal/modeling"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type columnArg struct {
	Name     string  `json:"name" jsonschema:"列名，^[a-z][a-z0-9_]{0,62}$"`
	Type     string  `json:"type" jsonschema:"类型白名单：text/int/bigint/numeric/bool/date/timestamptz/jsonb/uuid"`
	Nullable *bool   `json:"nullable,omitempty" jsonschema:"可空；create_table 默认 false，add_column 默认 true"`
	Default  *string `json:"default,omitempty" jsonschema:"默认值（按类型渲染）"`
	Unique   bool    `json:"unique,omitempty" jsonschema:"唯一约束"`
}

func toColumn(a columnArg, nullableDefault bool) modeling.Column {
	n := nullableDefault
	if a.Nullable != nil {
		n = *a.Nullable
	}
	return modeling.Column{Name: a.Name, Type: a.Type, Nullable: n, Default: a.Default, Unique: a.Unique}
}

type createTableArgs struct {
	App     string      `json:"app" jsonschema:"应用 slug（须为本人应用，admin 例外）"`
	Table   string      `json:"table" jsonschema:"表名，^[a-z][a-z0-9_]{0,62}$"`
	Columns []columnArg `json:"columns" jsonschema:"1–30 列；自动补 id/created_at（显式同名除外）"`
}

type createTableOut struct {
	Table       string            `json:"table"`
	Columns     []modeling.Column `json:"columns"`
	RestExample string            `json:"rest_example"`
}

type addColumnArgs struct {
	App    string    `json:"app"`
	Table  string    `json:"table"`
	Column columnArg `json:"column"`
}

type addColumnOut struct {
	Table   string            `json:"table"`
	Columns []modeling.Column `json:"columns"`
}

type appArg struct {
	App string `json:"app"`
}

type listTablesOut struct {
	Tables []modeling.TableInfo `json:"tables"`
}

type describeTableArgs struct {
	App   string `json:"app"`
	Table string `json:"table"`
}

type describeTableOut struct {
	Columns     []modeling.Column `json:"columns"`
	RestExample string            `json:"rest_example"`
}

// RegisterSchemaTools 注册 schema 组工具（create_table/add_column/list_tables/describe_table）。
// 门禁：仅本人应用（admin 例外），经 apps.Service.RequireManage。
func (s *Server) RegisterSchemaTools(svc *apps.Service, eng *modeling.Engine) {
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "create_table",
		Description: "为本应用建数据表（类型白名单；自动补 id/created_at）。仅本人应用，admin 例外。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in createTableArgs) (*mcp.CallToolResult, createTableOut, error) {
		uid, err := toolUser(ctx)
		if err != nil {
			return nil, createTableOut{}, err
		}
		app, err := svc.RequireManage(ctx, uid, in.App)
		if err != nil {
			return nil, createTableOut{}, err
		}
		cols := make([]modeling.Column, 0, len(in.Columns))
		for _, c := range in.Columns {
			cols = append(cols, toColumn(c, false))
		}
		eff, err := eng.CreateTable(ctx, app, in.Table, cols)
		if err != nil {
			return nil, createTableOut{}, err
		}
		return nil, createTableOut{Table: in.Table, Columns: eff, RestExample: modeling.RestExample(app.Slug, in.Table)}, nil
	})

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "add_column",
		Description: "为本应用已有表增列（M1 不支持改列/删列/删表）。nullable 默认 true。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in addColumnArgs) (*mcp.CallToolResult, addColumnOut, error) {
		uid, err := toolUser(ctx)
		if err != nil {
			return nil, addColumnOut{}, err
		}
		app, err := svc.RequireManage(ctx, uid, in.App)
		if err != nil {
			return nil, addColumnOut{}, err
		}
		cols, err := eng.AddColumn(ctx, app, in.Table, toColumn(in.Column, true))
		if err != nil {
			return nil, addColumnOut{}, err
		}
		return nil, addColumnOut{Table: in.Table, Columns: cols}, nil
	})

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "list_tables",
		Description: "列出本应用已建数据表（含列数）。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in appArg) (*mcp.CallToolResult, listTablesOut, error) {
		uid, err := toolUser(ctx)
		if err != nil {
			return nil, listTablesOut{}, err
		}
		app, err := svc.RequireManage(ctx, uid, in.App)
		if err != nil {
			return nil, listTablesOut{}, err
		}
		tables, err := eng.ListTables(ctx, app.ID)
		if err != nil {
			return nil, listTablesOut{}, err
		}
		return nil, listTablesOut{Tables: tables}, nil
	})

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "describe_table",
		Description: "查看本应用表结构（列定义）与数据面访问示例。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in describeTableArgs) (*mcp.CallToolResult, describeTableOut, error) {
		uid, err := toolUser(ctx)
		if err != nil {
			return nil, describeTableOut{}, err
		}
		app, err := svc.RequireManage(ctx, uid, in.App)
		if err != nil {
			return nil, describeTableOut{}, err
		}
		cols, err := eng.DescribeTable(ctx, app.ID, in.Table)
		if err != nil {
			return nil, describeTableOut{}, err
		}
		return nil, describeTableOut{Columns: cols, RestExample: modeling.RestExample(app.Slug, in.Table)}, nil
	})
}
