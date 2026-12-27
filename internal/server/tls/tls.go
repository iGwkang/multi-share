package tlsutil

import (
	"crypto/tls"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/iGwkang/multi-share/internal/server/config"
	"golang.org/x/crypto/acme/autocert"
)

// BuildServer 根据 tls.mode 配置 HTTP/HTTPS 服务（支持 off / manual / acme）。
func BuildServer(cfg *config.Config, handler http.Handler) (*http.Server, func() error, error) {
	srv := &http.Server{
		Addr:    cfg.Server.Listen,
		Handler: handler,
	}
	switch strings.ToLower(cfg.TLS.Mode) {
	case "", "off":
		return srv, srv.ListenAndServe, nil
	case "manual":
		if cfg.TLS.CertFile == "" || cfg.TLS.KeyFile == "" {
			return nil, nil, fmt.Errorf("tls.mode=manual 必须提供 cert_file 与 key_file")
		}
		srv.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		return srv, func() error {
			return srv.ListenAndServeTLS(cfg.TLS.CertFile, cfg.TLS.KeyFile)
		}, nil
	case "acme":
		if len(cfg.TLS.ACMEDomains) == 0 {
			return nil, nil, fmt.Errorf("tls.mode=acme 必须至少配置一个 acme_domains")
		}
		mgr := &autocert.Manager{
			Prompt:     autocert.AcceptTOS,
			Email:      cfg.TLS.ACMEEmail,
			HostPolicy: autocert.HostWhitelist(cfg.TLS.ACMEDomains...),
			Cache:      autocert.DirCache(filepath.Join(cfg.Server.DataDir, "acme-certs")),
		}
		srv.TLSConfig = mgr.TLSConfig()
		srv.TLSConfig.MinVersion = tls.VersionTLS12
		return srv, func() error {
			// 同时监听 :80 提供 HTTP-01 挑战与 HTTP -> HTTPS 自动跳转
			var challengeSrv *http.Server
			if ln80, err := net.Listen("tcp", ":80"); err == nil {
				challengeSrv = &http.Server{Handler: mgr.HTTPHandler(nil)}
				go func() {
					_ = challengeSrv.Serve(ln80)
				}()
				defer challengeSrv.Close()
			} else {
				slog.Warn("ACME :80 监听失败，将仅通过 TLS-ALPN-01 完成证书签发", "err", err)
			}
			return srv.ListenAndServeTLS("", "")
		}, nil
	default:
		return nil, nil, fmt.Errorf("不支持的 tls.mode: %s", cfg.TLS.Mode)
	}
}
