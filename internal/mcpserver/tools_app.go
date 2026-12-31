package mcpserver

import (
	"context"

	"github.com/logo749/appdock/internal/apps"
	"github.com/logo749/appdock/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// WithUser 注入已认证用户 ID（Handler 鉴权后调用；进程内测试亦用）。
func WithUser(ctx context.Context, userID int64) context.Context {
	return context.WithValue(ctx, ctxUserID, userID)
}

func toolUser(ctx context.Context) (int64, error) {
	uid, ok := UserIDFrom(ctx)
	if !ok {
		return 0, &apps.Error{Code: "UNAUTHENTICATED", Message: "缺少认证上下文"}
	}
	return uid, nil
}

type createAppArgs struct {
	Slug        string `json:"slug" jsonschema:"应用标识，全局唯一，^[a-z][a-z0-9-]{1,39}$"`
	DisplayName string `json:"display_name" jsonschema:"展示名，1–40 字符"`
	Description string `json:"description,omitempty" jsonschema:"描述，≤200 字符"`
}

type createAppOut struct {
	Slug        string `json:"slug"`
	DisplayName string `json:"display_name"`
	Status      string `json:"status"`
	RestBase    string `json:"rest_base"`
	Profile     string `json:"profile"`
}

type listMyAppsArgs struct{}

type listMyAppsOut struct {
	Apps []store.MineApp `json:"apps"`
}

// RegisterAppTools 注册 app 组工具（create_app/list_my_apps，与 REST 同 Service）。
// 业务错误以 apps.Error JSON 文本返回（go-sdk 置 IsError），Agent 可解析 code/message。
func (s *Server) RegisterAppTools(svc *apps.Service) {
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "create_app",
		Description: "注册新应用（归属当前用户，status=draft）。slug 全局唯一；随后可用 create_table 建数据表。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in createAppArgs) (*mcp.CallToolResult, createAppOut, error) {
		uid, err := toolUser(ctx)
		if err != nil {
			return nil, createAppOut{}, err
		}
		a, err := svc.Create(ctx, uid, in.Slug, in.DisplayName, in.Description)
		if err != nil {
			return nil, createAppOut{}, err
		}
		return nil, createAppOut{
			Slug: a.Slug, DisplayName: a.DisplayName, Status: a.Status,
			RestBase: "/rest", Profile: "app_" + a.Slug,
		}, nil
	})

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "list_my_apps",
		Description: "列出当前用户创建的应用（含状态、当前版本与建表数）。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ listMyAppsArgs) (*mcp.CallToolResult, listMyAppsOut, error) {
		uid, err := toolUser(ctx)
		if err != nil {
			return nil, listMyAppsOut{}, err
		}
		list, err := svc.ListMine(ctx, uid)
		if err != nil {
			return nil, listMyAppsOut{}, err
		}
		return nil, listMyAppsOut{Apps: list}, nil
	})
}
