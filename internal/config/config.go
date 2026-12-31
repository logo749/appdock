// Package config 加载 AppDock 运行配置（环境变量优先，含默认值与校验）。
package config

import (
	"fmt"
	"net/url"
	"os"
	"strings"
)

// Config 为平台运行配置。T001 仅承载启动所需字段，后续任务按需扩展。
type Config struct {
	Listen       string   // HTTP 监听地址，默认 127.0.0.1:8080
	DataDir      string   // 应用产物/版本数据目录
	DatabaseURL  string   // PostgreSQL 管理连接串（T005 起使用）
	PostgRESTURL string   // PostgREST 内部地址
	JWTSecret    string   // HS256 密钥，与 PostgREST 共享；设置时须 ≥32 字符
	CORSOrigins  []string // 开发机跨域白名单
	PublicURL    string   // 平台对外基址（可选）：upload_url 等出参用绝对 URL
	TLSCertFile  string   // 内网证书（可选，成对出现）
	TLSKeyFile   string
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// Load 从环境变量加载配置并校验。
func Load() (*Config, error) {
	c := &Config{
		Listen:       env("APPDOCK_LISTEN", "127.0.0.1:8080"),
		DataDir:      env("APPDOCK_DATA_DIR", "./data"),
		DatabaseURL:  os.Getenv("APPDOCK_DATABASE_URL"),
		PostgRESTURL: env("APPDOCK_POSTGREST_URL", "http://127.0.0.1:3000"),
		JWTSecret:    os.Getenv("APPDOCK_JWT_SECRET"),
		PublicURL:    strings.TrimRight(os.Getenv("APPDOCK_PUBLIC_URL"), "/"),
		TLSCertFile:  os.Getenv("APPDOCK_TLS_CERT"),
		TLSKeyFile:   os.Getenv("APPDOCK_TLS_KEY"),
	}
	if v := os.Getenv("APPDOCK_CORS_ORIGINS"); v != "" {
		for _, o := range strings.Split(v, ",") {
			if o = strings.TrimSpace(o); o != "" {
				c.CORSOrigins = append(c.CORSOrigins, o)
			}
		}
	}
	if err := c.validate(); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Config) validate() error {
	if c.Listen == "" {
		return fmt.Errorf("APPDOCK_LISTEN 不能为空")
	}
	if c.JWTSecret != "" && len(c.JWTSecret) < 32 {
		return fmt.Errorf("APPDOCK_JWT_SECRET 至少 32 字符（当前 %d）", len(c.JWTSecret))
	}
	u, err := url.Parse(c.PostgRESTURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("APPDOCK_POSTGREST_URL 非法: %q", c.PostgRESTURL)
	}
	if (c.TLSCertFile == "") != (c.TLSKeyFile == "") {
		return fmt.Errorf("APPDOCK_TLS_CERT 与 APPDOCK_TLS_KEY 必须成对配置")
	}
	if c.PublicURL != "" {
		u, err := url.Parse(c.PublicURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("APPDOCK_PUBLIC_URL 非法: %q", c.PublicURL)
		}
	}
	return nil
}
