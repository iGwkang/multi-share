package config

import (
	"net/http/httptest"
	"testing"
)

func TestDefaultSecurityAndProxyHeaders(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.Server.TrustProxyHeaders {
		t.Fatalf("安全默认项 trust_proxy_headers 必须为 false")
	}
	if cfg.Relay.Enabled {
		t.Fatalf("安全默认项 relay.enabled 必须为 false")
	}
	if cfg.Domain.IdleTTLDays != 7 {
		t.Fatalf("默认 domain.idle_ttl_days 必须为 7，实际: %d", cfg.Domain.IdleTTLDays)
	}
	if cfg.Share.TombstoneTTLDays != 7 {
		t.Fatalf("默认 share.tombstone_ttl_days 必须为 7，实际: %d", cfg.Share.TombstoneTTLDays)
	}

	// 默认情况下伪造 X-Forwarded-For 必须被忽略
	req := httptest.NewRequest("GET", "http://example.com/", nil)
	req.RemoteAddr = "203.0.113.10:55555"
	req.Header.Set("X-Forwarded-For", "10.0.0.1")
	if got := cfg.ClientIP(req); got != "203.0.113.10" {
		t.Fatalf("未信任反代时必须返回直连 IP，实际: %s", got)
	}

	// 开启且命中 trusted_proxies 时采信 X-Forwarded-For
	cfg.Server.TrustProxyHeaders = true
	cfg.Server.TrustedProxies = []string{"127.0.0.1/32"}
	if err := cfg.CompileTrustedProxies(); err != nil {
		t.Fatal(err)
	}
	reqLocal := httptest.NewRequest("GET", "http://example.com/", nil)
	reqLocal.RemoteAddr = "127.0.0.1:44444"
	reqLocal.Header.Set("X-Forwarded-For", "198.51.100.7, 127.0.0.1")
	if got := cfg.ClientIP(reqLocal); got != "198.51.100.7" {
		t.Fatalf("命中可信反代时应采信 XFF，实际: %s", got)
	}
	// 非可信来源即便开了开关也不得采信
	if got := cfg.ClientIP(req); got != "203.0.113.10" {
		t.Fatalf("未命中 CIDR 时不得采信 XFF，实际: %s", got)
	}
}
