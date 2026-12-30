// Package mcpserver 装配平台 MCP 服务（官方 go-sdk，无状态 streamable HTTP，Bearer adk_<key> 鉴权）。
package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// KeyAuthenticator 以 SHA-256 哈希校验 API Key（明文 adk_<key> 仅下发一次，T017 提供存储实现）。
type KeyAuthenticator interface {
	AuthenticateKey(ctx context.Context, keyHash string) (userID int64, err error)
}

type ctxKey int

const ctxUserID ctxKey = iota

// UserIDFrom 取 API Key 鉴权注入的用户 ID（工具 handler 用）。
func UserIDFrom(ctx context.Context) (int64, bool) {
	v, ok := ctx.Value(ctxUserID).(int64)
	return v, ok
}

// Server 持有 MCP 服务实例与鉴权器。
type Server struct {
	mcp  *mcp.Server
	auth KeyAuthenticator
}

// New 装配 MCP 服务并注册基础工具。
func New(auth KeyAuthenticator, version string) *Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "appdock", Version: version}, nil)
	srv := &Server{mcp: s, auth: auth}
	registerGuide(srv)
	return srv
}

// Handler 返回 POST /mcp 处理器：API Key 鉴权 + 无状态 streamable HTTP。
func (s *Server) Handler() http.Handler {
	streamable := mcp.NewStreamableHTTPHandler(
		func(_ *http.Request) *mcp.Server { return s.mcp },
		&mcp.StreamableHTTPOptions{Stateless: true},
	)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := bearer(r)
		if key == "" || !strings.HasPrefix(key, "adk_") {
			writeError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "需要 Bearer adk_<key>")
			return
		}
		if s.auth == nil {
			writeError(w, http.StatusServiceUnavailable, "UNAVAILABLE", "API Key 认证未就绪")
			return
		}
		sum := sha256.Sum256([]byte(key))
		uid, err := s.auth.AuthenticateKey(r.Context(), hex.EncodeToString(sum[:]))
		if err != nil {
			writeError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "API Key 无效或已吊销")
			return
		}
		ctx := context.WithValue(r.Context(), ctxUserID, uid)
		streamable.ServeHTTP(w, r.WithContext(ctx))
	})
}

func bearer(r *http.Request) string {
	return strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]string{"code": code, "message": message},
	})
}
