package server

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"

	"github.com/iGwkang/multi-share/internal/server/admin"
	"github.com/iGwkang/multi-share/internal/server/api"
	"github.com/iGwkang/multi-share/internal/server/config"
	"github.com/iGwkang/multi-share/internal/server/gc"
	"github.com/iGwkang/multi-share/internal/server/relay"
	"github.com/iGwkang/multi-share/internal/server/stun"
	tlsutil "github.com/iGwkang/multi-share/internal/server/tls"
	"github.com/iGwkang/multi-share/internal/server/ws"
	"github.com/iGwkang/multi-share/internal/storage/serverdb"
)

// 同步说明：修改 Go 服务端协议、路由、错误码、Schema 或 Version 时，
// 必须同步更新 workers-server/（映射表与校验规则见根目录 AGENTS.md）。
const Version = "1.0.0-rc1"

// App 聚合 mshare-server 所有运行组件，便于主程序与端到端测试共同复用。
type App struct {
	Cfg      *config.Config
	DB       *serverdb.DB
	Relay    *relay.Manager
	Hub      *ws.Hub
	Router   *api.ServerRouter
	GCRunner *gc.Runner
	STUN     *stun.Server
	HTTP     *http.Server
}

// New 组装服务端全部组件但不阻塞监听。
func New(cfg *config.Config, webFS fs.FS) (*App, error) {
	db, err := serverdb.Open(cfg.Server.DBPath)
	if err != nil {
		return nil, err
	}
	admin.ApplyPersistedSettings(db, cfg)

	rm := relay.NewManager(cfg)
	hub := ws.NewHub(Version, cfg, db, rm)
	router := api.NewServerRouter(Version, cfg, db, hub, rm, webFS)
	gcRunner := gc.NewRunner(db, cfg.GCIntervalDuration(), cfg.Share.TombstoneTTLDays, gc.Callbacks{
		ActiveDomains: hub.ActiveDomainsMap,
		OnExpired:     hub.NotifyExpired,
	})
	return &App{
		Cfg:      cfg,
		DB:       db,
		Relay:    rm,
		Hub:      hub,
		Router:   router,
		GCRunner: gcRunner,
	}, nil
}

// StartSTUN 启动内置 UDP STUN（若已启用）。
func (a *App) StartSTUN() error {
	if !a.Cfg.STUN.Enabled {
		return nil
	}
	s, err := stun.Start(a.Cfg.STUN.Listen)
	if err != nil {
		return fmt.Errorf("启动内置 STUN 失败: %w", err)
	}
	a.STUN = s
	slog.Info("内置 STUN 服务已启动", "addr", s.Addr())
	return nil
}

// StartTestListener 在随机本机端口启动明文 HTTP 服务（用于集成测试）。
func (a *App) StartTestListener(ctx context.Context) (string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	baseURL := "http://" + ln.Addr().String()
	if a.Cfg.Server.PublicURL == "" {
		a.Cfg.Server.PublicURL = baseURL
	}
	a.HTTP = &http.Server{Handler: a.Router.Handler()}
	go a.GCRunner.Start(ctx)
	go func() {
		_ = a.HTTP.Serve(ln)
	}()
	return baseURL, nil
}

// Run 阻塞运行完整服务端（HTTP/HTTPS + STUN + GC）。
func (a *App) Run(ctx context.Context) error {
	if err := a.StartSTUN(); err != nil {
		return err
	}
	defer func() { _ = a.Close() }()

	go a.GCRunner.Start(ctx)
	httpSrv, serveFn, err := tlsutil.BuildServer(a.Cfg, a.Router.Handler())
	if err != nil {
		return err
	}
	a.HTTP = httpSrv
	slog.Info("mshare-server 已启动", "listen", a.Cfg.Server.Listen, "tls_mode", a.Cfg.TLS.Mode, "relay_enabled", a.Cfg.SnapshotRelay().Enabled)

	errCh := make(chan error, 1)
	go func() {
		err := serveFn()
		if err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		return a.HTTP.Shutdown(context.Background())
	case err := <-errCh:
		return err
	}
}

// Close 优雅关闭所有资源。
func (a *App) Close() error {
	if a.HTTP != nil {
		_ = a.HTTP.Close()
	}
	if a.STUN != nil {
		_ = a.STUN.Close()
	}
	if a.DB != nil {
		_ = a.DB.Close()
	}
	return nil
}
