package mcpserver

import (
	"context"
	"time"

	"github.com/logo749/appdock/internal/publish"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type createUploadArgs struct {
	App       string `json:"app" jsonschema:"应用 slug（须为本人应用，admin 例外）"`
	SizeBytes int64  `json:"size_bytes" jsonschema:"zip 实际字节数，1–52428800（50MB）"`
}

type createUploadOut struct {
	UploadID    string `json:"upload_id"`
	UploadURL   string `json:"upload_url"`
	ExpiresAt   string `json:"expires_at"`
	CurlExample string `json:"curl_example"`
}

// RegisterPublishTools 注册 publish 组工具（T019 create_upload；T021 publish_app/list_versions；T026 rollback_app）。
// upload_url 默认相对路径（以平台地址为基）；配置 APPDOCK_PUBLIC_URL 时为绝对 URL。
func (s *Server) RegisterPublishTools(pub *publish.Service) {
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "create_upload",
		Description: "创建一次性上传会话（15 分钟有效），返回 upload_url；随后 curl -X PUT --data-binary @dist.zip 直传，再 publish_app。仅本人应用，admin 例外。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in createUploadArgs) (*mcp.CallToolResult, createUploadOut, error) {
		uid, err := toolUser(ctx)
		if err != nil {
			return nil, createUploadOut{}, err
		}
		ticket, err := pub.CreateUpload(ctx, uid, in.App, in.SizeBytes)
		if err != nil {
			return nil, createUploadOut{}, err
		}
		return nil, createUploadOut{
			UploadID:    ticket.UploadID,
			UploadURL:   ticket.UploadURL,
			ExpiresAt:   ticket.ExpiresAt.UTC().Format(time.RFC3339),
			CurlExample: ticket.CurlExample,
		}, nil
	})

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "publish_app",
		Description: "发布已直传的应用包：执行 app.json/安全/表归属全量校验→原子落位→切 current。upload_id 来自 create_upload 且已完成 PUT 直传。仅本人应用，admin 例外。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in publishAppArgs) (*mcp.CallToolResult, publish.ReleaseResult, error) {
		uid, err := toolUser(ctx)
		if err != nil {
			return nil, publish.ReleaseResult{}, err
		}
		res, err := pub.Publish(ctx, uid, in.App, in.UploadID)
		if err != nil {
			return nil, publish.ReleaseResult{}, err
		}
		return nil, res, nil
	})

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "list_versions",
		Description: "列出应用版本历史（新→旧，含 is_current）。仅本人应用，admin 例外。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in listVersionsArgs) (*mcp.CallToolResult, listVersionsOut, error) {
		uid, err := toolUser(ctx)
		if err != nil {
			return nil, listVersionsOut{}, err
		}
		vs, err := pub.Versions(ctx, uid, in.App)
		if err != nil {
			return nil, listVersionsOut{}, err
		}
		return nil, listVersionsOut{Versions: vs}, nil
	})

	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "rollback_app",
		Description: "回滚应用到任一保留版本（软链原子切换，秒级生效）；版本已被 GC 时返回 NOT_FOUND。仅本人应用，admin 例外。",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in rollbackAppArgs) (*mcp.CallToolResult, publish.RollbackResult, error) {
		uid, err := toolUser(ctx)
		if err != nil {
			return nil, publish.RollbackResult{}, err
		}
		res, err := pub.Rollback(ctx, uid, in.App, in.Version)
		if err != nil {
			return nil, publish.RollbackResult{}, err
		}
		return nil, res, nil
	})
}

type publishAppArgs struct {
	App      string `json:"app" jsonschema:"应用 slug（须为本人应用，admin 例外）"`
	UploadID string `json:"upload_id" jsonschema:"create_upload 返回的 upload_id（须已完成 PUT 直传）"`
}

type listVersionsArgs struct {
	App string `json:"app" jsonschema:"应用 slug（须为本人应用，admin 例外）"`
}

type listVersionsOut struct {
	Versions []publish.VersionInfo `json:"versions"`
}

type rollbackAppArgs struct {
	App     string `json:"app" jsonschema:"应用 slug（须为本人应用，admin 例外）"`
	Version int    `json:"version" jsonschema:"目标版本号（须为保留版本，已被 GC 则 NOT_FOUND）"`
}
