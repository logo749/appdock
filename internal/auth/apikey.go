package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"

	"github.com/logo749/appdock/internal/store"
)

// APIKeyPrefix MCP API Key 前缀（契约 mcp-tools.md：Bearer adk_<key>）。
const APIKeyPrefix = "adk_"

// GenerateAPIKey 生成新 key：明文 adk_+64hex（32 字节随机），仅下发一次；库存 SHA-256。
func GenerateAPIKey() (plain, hash string, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", err
	}
	plain = APIKeyPrefix + hex.EncodeToString(b)
	return plain, HashAPIKey(plain), nil
}

// HashAPIKey 明文 → SHA-256 hex（与 mcpserver.Handler 的哈希口径一致）。
func HashAPIKey(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

// KeyStore key 存取接口（store.Store 实现）。
type KeyStore interface {
	IssueAPIKey(ctx context.Context, userID int64, name, keyHash string) (store.APIKey, error)
	UserIDByKeyHash(ctx context.Context, keyHash string) (int64, error)
	ListKeysByUser(ctx context.Context, userID int64) ([]store.APIKey, error)
	KeyByID(ctx context.Context, id int64) (store.APIKey, error)
	RevokeAPIKey(ctx context.Context, id int64) error
}

// KeyAuth 实现 mcpserver.KeyAuthenticator：哈希 → 用户身份（吊销/禁用即时生效）。
type KeyAuth struct {
	Keys KeyStore
}

// AuthenticateKey 校验 key 哈希并返回用户 ID。
func (a KeyAuth) AuthenticateKey(ctx context.Context, keyHash string) (int64, error) {
	return a.Keys.UserIDByKeyHash(ctx, keyHash)
}
