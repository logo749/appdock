// Package auth 提供认证核心：bcrypt 密码哈希、HS256 JWT（契约见 contracts/rest-api.md）、令牌桶限速。
package auth

import (
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	// MinSecretLen 为 HS256 密钥最小长度（与 PostgREST 共享）。
	MinSecretLen = 32
	// SessionTTL 门户会话有效期（契约 12h）。
	SessionTTL = 12 * time.Hour
	// DataTokenTTL 应用数据 token 有效期（契约 expires_in=3600）。
	DataTokenTTL = time.Hour
	// RolePortal 门户会话角色；应用数据 token 角色为 "app_<slug>"。
	RolePortal = "portal"
)

var (
	// ErrTokenInvalid 统一表示签名/有效期/结构校验失败。
	ErrTokenInvalid = errors.New("token 无效或已过期")
	// ErrSecretShort 密钥长度不足。
	ErrSecretShort = fmt.Errorf("JWT 密钥至少 %d 字符", MinSecretLen)
)

// Claims 契约：{sub:<user_id>, role:"portal"|"app_<slug>", app_id?:<slug>, exp, iat}。
// sub 按 JWT RFC 7519 用字符串承载 user_id；app_id 承载应用 slug。
type Claims struct {
	Role  string `json:"role"`
	AppID string `json:"app_id,omitempty"`
	jwt.RegisteredClaims
}

// UserID 解析 sub 中的用户 ID。
func (c *Claims) UserID() (int64, error) {
	return strconv.ParseInt(c.Subject, 10, 64)
}

// TokenIssuer 以共享密钥签发/校验 HS256 token。
type TokenIssuer struct {
	secret []byte
}

// NewTokenIssuer 校验密钥长度后构造签发器。
func NewTokenIssuer(secret string) (*TokenIssuer, error) {
	if len(secret) < MinSecretLen {
		return nil, ErrSecretShort
	}
	return &TokenIssuer{secret: []byte(secret)}, nil
}

// IssuePortal 签发门户会话 token（12h）。
func (ti *TokenIssuer) IssuePortal(userID int64, now time.Time) (string, error) {
	return ti.sign(Claims{
		Role: RolePortal,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   strconv.FormatInt(userID, 10),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(SessionTTL)),
		},
	})
}

// IssueAppToken 签发应用数据 token（1h，role=app_<slug>，PostgREST SET ROLE 用）。
func (ti *TokenIssuer) IssueAppToken(userID int64, slug string, now time.Time) (string, error) {
	return ti.sign(Claims{
		Role:  "app_" + slug,
		AppID: slug,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   strconv.FormatInt(userID, 10),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(DataTokenTTL)),
		},
	})
}

func (ti *TokenIssuer) sign(c Claims) (string, error) {
	return jwt.NewWithClaims(jwt.SigningMethodHS256, c).SignedString(ti.secret)
}

// Parse 校验签名（仅允许 HS256，防算法混淆）与有效期，返回 claims。
func (ti *TokenIssuer) Parse(token string) (*Claims, error) {
	c := &Claims{}
	_, err := jwt.ParseWithClaims(token, c, func(_ *jwt.Token) (any, error) {
		return ti.secret, nil
	}, jwt.WithValidMethods([]string{"HS256"}), jwt.WithExpirationRequired())
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrTokenInvalid, err)
	}
	if c.Role == "" {
		return nil, ErrTokenInvalid
	}
	return c, nil
}
