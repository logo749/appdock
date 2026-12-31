package auth

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
)

const testSecret = "0123456789abcdef0123456789abcdef" // 32 字符

func testIssuer(t *testing.T) *TokenIssuer {
	t.Helper()
	ti, err := NewTokenIssuer(testSecret)
	if err != nil {
		t.Fatal(err)
	}
	return ti
}

func TestShortSecretRejected(t *testing.T) {
	if _, err := NewTokenIssuer("too-short"); !errors.Is(err, ErrSecretShort) {
		t.Fatalf("短密钥应拒绝，实际 %v", err)
	}
}

func TestPortalRoundTrip(t *testing.T) {
	ti := testIssuer(t)
	now := time.Now() // 相对时间：固定日期会随日历翻页导致 token 自然过期（B7 修复）
	tok, err := ti.IssuePortal(42, now)
	if err != nil {
		t.Fatal(err)
	}
	c, err := ti.Parse(tok)
	if err != nil {
		t.Fatalf("合法 token 解析失败: %v", err)
	}
	if c.Role != RolePortal {
		t.Fatalf("role 应为 portal，实际 %q", c.Role)
	}
	uid, err := c.UserID()
	if err != nil || uid != 42 {
		t.Fatalf("sub 应为 42，实际 %d (err=%v)", uid, err)
	}
	if c.AppID != "" {
		t.Fatalf("门户 token 不应含 app_id，实际 %q", c.AppID)
	}
	ttl := c.ExpiresAt.Time.Sub(c.IssuedAt.Time)
	if ttl != SessionTTL {
		t.Fatalf("会话 TTL 应为 12h，实际 %v", ttl)
	}
}

func TestAppTokenRoundTrip(t *testing.T) {
	ti := testIssuer(t)
	now := time.Now()
	tok, err := ti.IssueAppToken(7, "demo-app", now)
	if err != nil {
		t.Fatal(err)
	}
	c, err := ti.Parse(tok)
	if err != nil {
		t.Fatal(err)
	}
	if c.Role != "app_demo-app" || c.AppID != "demo-app" {
		t.Fatalf("应用 token claim 不符: role=%q app_id=%q", c.Role, c.AppID)
	}
	if ttl := c.ExpiresAt.Time.Sub(c.IssuedAt.Time); ttl != DataTokenTTL {
		t.Fatalf("数据 token TTL 应为 1h，实际 %v", ttl)
	}
}

func TestExpiredRejected(t *testing.T) {
	ti := testIssuer(t)
	past := time.Now().Add(-13 * time.Hour)
	tok, err := ti.IssuePortal(1, past)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ti.Parse(tok); !errors.Is(err, ErrTokenInvalid) {
		t.Fatalf("过期 token 应拒绝，实际 %v", err)
	}
}

func TestTamperedRejected(t *testing.T) {
	ti := testIssuer(t)
	tok, err := ti.IssuePortal(1, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(tok, ".")
	payload := []byte(parts[1])
	if payload[0] == 'A' {
		payload[0] = 'B'
	} else {
		payload[0] = 'A'
	}
	tampered := parts[0] + "." + string(payload) + "." + parts[2]
	if _, err := ti.Parse(tampered); !errors.Is(err, ErrTokenInvalid) {
		t.Fatalf("篡改 token 应拒绝，实际 %v", err)
	}
}

func TestWrongSecretRejected(t *testing.T) {
	ti := testIssuer(t)
	tok, err := ti.IssuePortal(1, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	other, err := NewTokenIssuer("another-secret-another-secret-32ch")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Parse(tok); !errors.Is(err, ErrTokenInvalid) {
		t.Fatalf("异密钥解析应拒绝，实际 %v", err)
	}
}

func TestAlgNoneRejected(t *testing.T) {
	ti := testIssuer(t)
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"1","role":"portal","exp":9999999999}`))
	forged := header + "." + payload + "."
	if _, err := ti.Parse(forged); !errors.Is(err, ErrTokenInvalid) {
		t.Fatalf("alg=none 伪造应拒绝，实际 %v", err)
	}
}
