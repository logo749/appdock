package config

import (
	"testing"
)

func TestLoadDefaults(t *testing.T) {
	t.Setenv("APPDOCK_LISTEN", "")
	t.Setenv("APPDOCK_DATA_DIR", "")
	t.Setenv("APPDOCK_POSTGREST_URL", "")
	t.Setenv("APPDOCK_JWT_SECRET", "")
	t.Setenv("APPDOCK_TLS_CERT", "")
	t.Setenv("APPDOCK_TLS_KEY", "")
	c, err := Load()
	if err != nil {
		t.Fatalf("默认配置加载失败: %v", err)
	}
	if c.Listen != "127.0.0.1:8080" || c.DataDir != "./data" || c.PostgRESTURL != "http://127.0.0.1:3000" {
		t.Fatalf("默认值不符: %+v", c)
	}
}

func TestLoadOverridesAndCORS(t *testing.T) {
	t.Setenv("APPDOCK_LISTEN", "0.0.0.0:9000")
	t.Setenv("APPDOCK_CORS_ORIGINS", "http://localhost:5173, http://127.0.0.1:5173 ,")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != "0.0.0.0:9000" {
		t.Fatalf("Listen 覆盖失败: %s", c.Listen)
	}
	if len(c.CORSOrigins) != 2 || c.CORSOrigins[0] != "http://localhost:5173" {
		t.Fatalf("CORS 解析失败: %v", c.CORSOrigins)
	}
}

func TestValidateJWTSecretTooShort(t *testing.T) {
	t.Setenv("APPDOCK_JWT_SECRET", "short")
	if _, err := Load(); err == nil {
		t.Fatal("短密钥应报错")
	}
}

func TestValidateTLSPair(t *testing.T) {
	t.Setenv("APPDOCK_TLS_CERT", "/tmp/cert.pem")
	t.Setenv("APPDOCK_TLS_KEY", "")
	if _, err := Load(); err == nil {
		t.Fatal("TLS 只配一半应报错")
	}
}

func TestValidatePostgRESTURL(t *testing.T) {
	t.Setenv("APPDOCK_POSTGREST_URL", "not-a-url")
	if _, err := Load(); err == nil {
		t.Fatal("非法 PostgREST URL 应报错")
	}
}
