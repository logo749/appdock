// AppDock 平台入口：装配配置与 HTTP 服务，支持优雅退出（systemd 友好）。
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/logo749/appdock/internal/auth"
	"github.com/logo749/appdock/internal/config"
	"github.com/logo749/appdock/internal/mcpserver"
	"github.com/logo749/appdock/internal/web"
)

// version 由构建注入（-ldflags "-X main.version=..."），默认 dev。
var version = "dev"

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	cfg, err := config.Load()
	if err != nil {
		slog.Error("配置加载失败", "error", err)
		os.Exit(1)
	}

	var issuer *auth.TokenIssuer
	if cfg.JWTSecret != "" {
		issuer, err = auth.NewTokenIssuer(cfg.JWTSecret)
		if err != nil {
			slog.Error("JWT 密钥非法", "error", err)
			os.Exit(1)
		}
	} else {
		slog.Warn("APPDOCK_JWT_SECRET 未配置：受保护接口不可用（仅限冒烟/开发）")
	}

	// MCP：API Key 存储鉴权在 T017 接入；此前 /mcp 鉴权返回 503。
	mcpHandler := mcpserver.New(nil, version).Handler()

	router := web.NewRouter(web.Deps{Config: cfg, Issuer: issuer, Version: version, MCP: mcpHandler})

	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		slog.Info("appdock 启动", "listen", cfg.Listen, "version", version, "data_dir", cfg.DataDir)
		if cfg.TLSCertFile != "" {
			errCh <- srv.ListenAndServeTLS(cfg.TLSCertFile, cfg.TLSKeyFile)
		} else {
			errCh <- srv.ListenAndServe()
		}
	}()

	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("HTTP 服务异常退出", "error", err)
			os.Exit(1)
		}
	case <-ctx.Done():
		slog.Info("收到退出信号，开始优雅关闭")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			slog.Error("优雅关闭超时", "error", err)
			os.Exit(1)
		}
		slog.Info("appdock 已退出")
	}
}
