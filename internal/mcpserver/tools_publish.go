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

// RegisterPublishTools 注册 publish 组工具（T019：create_upload；publish_app/list_versions 由 T021 扩展）。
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
}
