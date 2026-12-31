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

	"github.com/logo749/appdock"
	"github.com/logo749/appdock/internal/apps"
	"github.com/logo749/appdock/internal/audit"
	"github.com/logo749/appdock/internal/auth"
	"github.com/logo749/appdock/internal/config"
	"github.com/logo749/appdock/internal/dataapi"
	"github.com/logo749/appdock/internal/datatoken"
	"github.com/logo749/appdock/internal/mcpserver"
	"github.com/logo749/appdock/internal/modeling"
	"github.com/logo749/appdock/internal/publish"
	"github.com/logo749/appdock/internal/store"
	"github.com/logo749/appdock/internal/web"
)

// version 由构建注入（-ldflags "-X main.version=..."），默认 dev。
var version = "dev"

func main() {
	// T028：运行日志同时进环形缓冲，供 MCP get_logs kind=server（仅 admin）查询。
	logRing := mcpserver.NewLogRing(500)
	logger := slog.New(mcpserver.NewRingHandler(slog.NewJSONHandler(os.Stdout, nil), logRing))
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

	// 存储层（T010 接线）：配置了数据库则启用账号/审计；未配置仅限冒烟。
	var st *store.Store
	if cfg.DatabaseURL != "" {
		st, err = store.Open(context.Background(), cfg.DatabaseURL)
		if err != nil {
			slog.Error("数据库连接失败", "error", err)
			os.Exit(1)
		}
		defer st.Close()
		if err := st.Migrate(context.Background()); err != nil {
			slog.Error("数据库迁移失败", "error", err)
			os.Exit(1)
		}
		// 初始管理员：仅用户表为空时创建 admin（首登强制改密）；密码由 install.sh 生成传入。
		if pw := os.Getenv("APPDOCK_INITIAL_ADMIN_PASSWORD"); pw != "" {
			if len(pw) < auth.MinPasswordLen {
				slog.Error("APPDOCK_INITIAL_ADMIN_PASSWORD 至少 10 字符")
				os.Exit(1)
			}
			hash, err := auth.HashPassword(pw)
			if err != nil {
				slog.Error("初始管理员密码处理失败", "error", err)
				os.Exit(1)
			}
			created, err := st.EnsureInitialAdmin(context.Background(), hash)
			if err != nil {
				slog.Error("初始管理员创建失败", "error", err)
				os.Exit(1)
			}
			if created {
				slog.Info("初始管理员 admin 已创建（首次登录须改密）")
			}
		}
	} else {
		slog.Warn("APPDOCK_DATABASE_URL 未配置：账号/审计不可用（仅限冒烟/开发）")
	}

	// MCP：API Key 存储鉴权（T017）；未配置数据库时持 key 请求 503。
	var keyAuth mcpserver.KeyAuthenticator
	if st != nil {
		keyAuth = auth.KeyAuth{Keys: st}
	}
	mcpSrv := mcpserver.New(keyAuth, version)

	deps := web.Deps{Config: cfg, Issuer: issuer, Version: version}
	deps.DiskUsage = func() float64 { return publish.DiskUsagePct(cfg.DataDir) }
	if st != nil {
		deps.Users = st
	}
	var appSvc *apps.Service
	var pubSvc *publish.Service
	var eng *modeling.Engine
	if st != nil {
		rec := audit.NewRecorder(st)
		appSvc = apps.NewService(st, rec)
		eng = modeling.NewEngine(st.Pool, rec)
		appSvc.SetProvisioner(eng.Provision)
		pubSvc = publish.NewService(st, appSvc, rec, cfg.DataDir, cfg.PublicURL)
		pubSvc.SetReleaser(pubSvc.Release)
		mcpSrv.RegisterAppTools(appSvc)
		mcpSrv.RegisterSchemaTools(appSvc, eng)
		mcpSrv.RegisterPublishTools(pubSvc)
		mcpSrv.RegisterDebugTools(appSvc, st, logRing)
		if issuer != nil {
			mcpSrv.RegisterDataTools(appSvc, issuer, cfg.PostgRESTURL)
		} else {
			slog.Warn("JWT 密钥未配置：data 组工具不可用")
		}
	}
	deps.MCP = mcpSrv.Handler()
	router := web.NewRouter(deps)
	if st != nil {
		auth.NewHandlers(st, issuer, audit.NewRecorder(st)).Register(router)
		auth.NewKeyHandlers(st, st, audit.NewRecorder(st), appdock.SkillFS, appdock.TemplateFS).Register(router)
		auth.NewAuditHandlers(st, audit.NewRecorder(st)).Register(router)
		apps.RegisterREST(router, appSvc)
		publish.RegisterREST(router, pubSvc)
		if issuer != nil {
			datatoken.RegisterREST(router, appSvc, issuer)
			// 002：数据管理网页 API（US1 浏览 / US2 单条删除）
			dataapi.RegisterREST(router, dataapi.NewService(appSvc, eng, issuer, audit.NewRecorder(st), cfg.PostgRESTURL))
		}
	}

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
