package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const testKey = "adk_test-key-0123456789"

type stubAuth struct{}

func (stubAuth) AuthenticateKey(_ context.Context, keyHash string) (int64, error) {
	sum := sha256.Sum256([]byte(testKey))
	if keyHash == hex.EncodeToString(sum[:]) {
		return 7, nil
	}
	return 0, errors.New("unknown key")
}

// TestInMemoryHandshake 进程内传输：initialize → tools/list → get_guide 调用。
func TestInMemoryHandshake(t *testing.T) {
	ctx := context.Background()
	srv := New(stubAuth{}, "test")
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	if _, err := srv.mcp.Connect(ctx, serverTransport, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "script-client", Version: "0"}, nil)
	cs, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, tool := range tools.Tools {
		if tool.Name == "get_guide" {
			found = true
		}
	}
	if !found {
		t.Fatal("tools/list 应包含 get_guide")
	}

	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "get_guide", Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("get_guide 调用报错: %+v", res.Content)
	}
	if len(res.Content) == 0 {
		t.Fatal("get_guide 应返回内容")
	}
	text, ok := res.Content[0].(*mcp.TextContent)
	if !ok || !strings.Contains(text.Text, "AppDock") {
		t.Fatalf("指南内容不符: %+v", res.Content[0])
	}
}

type authTransport struct {
	token string
	base  http.RoundTripper
}

func (a authTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if a.token != "" {
		r.Header.Set("Authorization", "Bearer "+a.token)
	}
	return a.base.RoundTrip(r)
}

// TestHTTPHandshake 真实 HTTP：无状态 streamable 端点 + API Key 鉴权 + 完整 MCP 会话。
func TestHTTPHandshake(t *testing.T) {
	srv := New(stubAuth{}, "test")
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	ctx := context.Background()
	client := mcp.NewClient(&mcp.Implementation{Name: "script-client", Version: "0"}, nil)
	cs, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             ts.URL,
		HTTPClient:           &http.Client{Transport: authTransport{token: testKey, base: http.DefaultTransport}},
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatalf("HTTP MCP 握手失败: %v", err)
	}
	defer cs.Close()

	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "get_guide", Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Content) == 0 {
		t.Fatal("应返回指南内容")
	}
	if text, ok := res.Content[0].(*mcp.TextContent); !ok || !strings.Contains(text.Text, "create_app") {
		t.Fatalf("指南内容不符: %+v", res.Content[0])
	}
}

// TestHTTPAuthRejection 无 key / 错 key 一律 401 统一格式。
func TestHTTPAuthRejection(t *testing.T) {
	srv := New(stubAuth{}, "test")
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	for _, token := range []string{"", "adk_wrong-key"} {
		client := mcp.NewClient(&mcp.Implementation{Name: "script-client", Version: "0"}, nil)
		_, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
			Endpoint:             ts.URL,
			HTTPClient:           &http.Client{Transport: authTransport{token: token, base: http.DefaultTransport}},
			DisableStandaloneSSE: true,
		}, nil)
		if err == nil {
			t.Fatalf("token=%q 应握手失败", token)
		}
	}
}
