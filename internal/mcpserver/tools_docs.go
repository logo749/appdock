package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// guideText 为 get_guide 返回的开发指南摘要（完整 SKILL 随接入包下发，T017）。
const guideText = `# AppDock 应用开发指南（摘要）

## 工作流
1. create_app：注册应用（slug 全局唯一，^[a-z][a-z0-9-]{1,39}$）。
2. create_table / add_column：为本应用建数据表（类型白名单：text/int/bigint/numeric/bool/date/timestamptz/jsonb/uuid；自动补 id/created_at）。
3. 基于模板开发前端（React + Tailwind + shadcn/ui）；数据访问用模板 lib/platform.ts（postMessage 取 token，经 /rest 访问本应用表）。
4. npm run check 通过后打包 zip（含 app.json，entry 指向构建产物入口）。
5. create_upload 获取一次性上传 URL → curl PUT 直传 zip（字节不经 LLM 上下文）→ publish_app(upload_id) 发布。
6. 发布后门户 /apps/<slug>/ 可访问；rollback_app 可回滚历史版本。

## 约束
- 只能操作本人应用（admin 例外）；数据表隔离在 app_<slug> schema。
- zip ≤ 50MB；app.json.tables 必须是本应用已建表。
- update/delete_records 必须带非空 filter；query limit ≤ 100。
`

type guideArgs struct{}

type guideOutput struct {
	Guide string `json:"guide"`
}

func registerGuide(s *Server) {
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "get_guide",
		Description: "获取 AppDock 应用开发指南：工作流、模板约定、发布流程与约束。开发应用前先调用本工具。",
	}, func(_ context.Context, _ *mcp.CallToolRequest, _ guideArgs) (*mcp.CallToolResult, guideOutput, error) {
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: guideText}},
		}, guideOutput{Guide: guideText}, nil
	})
}
