package config

import (
	"net/http/httptest"
	"os"
	"path/filepath"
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

	// 支持 trusted_proxies 内置 "cloudflare" 别名并优先采信 CF-Connecting-IP 防伪造
	cfgCF := DefaultConfig()
	cfgCF.Server.TrustProxyHeaders = true
	cfgCF.Server.TrustedProxies = []string{"cloudflare"}
	if err := cfgCF.CompileTrustedProxies(); err != nil {
		t.Fatalf("展开 cloudflare 别名失败: %v", err)
	}
	reqCF := httptest.NewRequest("GET", "https://share.example.com/", nil)
	reqCF.RemoteAddr = "104.21.19.226:44321"
	reqCF.Header.Set("X-Forwarded-For", "1.2.3.4, 198.51.100.88")
	reqCF.Header.Set("CF-Connecting-IP", "198.51.100.88")
	if got := cfgCF.ClientIP(reqCF); got != "198.51.100.88" {
		t.Fatalf("Cloudflare 回源应优先采信 CF-Connecting-IP，实际: %s", got)
	}
	reqCFv6 := httptest.NewRequest("GET", "https://share.example.com/", nil)
	reqCFv6.RemoteAddr = "[2606:4700:3031::6815:13e2]:51234"
	reqCFv6.Header.Set("CF-Connecting-IP", "2001:db8::9")
	if got := cfgCF.ClientIP(reqCFv6); got != "2001:db8::9" {
		t.Fatalf("Cloudflare IPv6 回源应采信 CF-Connecting-IP，实际: %s", got)
	}
	reqUntrustedCF := httptest.NewRequest("GET", "https://share.example.com/", nil)
	reqUntrustedCF.RemoteAddr = "203.0.113.10:55555"
	reqUntrustedCF.Header.Set("CF-Connecting-IP", "198.51.100.88")
	if got := cfgCF.ClientIP(reqUntrustedCF); got != "203.0.113.10" {
		t.Fatalf("非 Cloudflare 源站直连不得采信伪造 CF-Connecting-IP，实际: %s", got)
	}
}

func TestDefaultPublicICEServersAndOverrides(t *testing.T) {
	want := []string{
		"stun:stun.cloudflare.com:3478",
		"stun:stun.chat.bilibili.com:3478",
		"stun:stun.l.google.com:19302",
		"stun:stun1.l.google.com:19302",
		"stun:global.stun.twilio.com:3478",
	}
	cfg := DefaultConfig()
	if len(cfg.STUN.ExternalICEServers) != len(want) {
		t.Fatalf("默认内置 STUN 数量期望 %d，实际 %d", len(want), len(cfg.STUN.ExternalICEServers))
	}
	for i, u := range want {
		if len(cfg.STUN.ExternalICEServers[i].URLs) != 1 || cfg.STUN.ExternalICEServers[i].URLs[0] != u {
			t.Fatalf("默认内置 STUN[%d] 期望 %s，实际 %+v", i, u, cfg.STUN.ExternalICEServers[i])
		}
	}

	// 关闭内置 UDP STUN 时，仍应下发内置的 5 组公开 STUN
	cfg.STUN.Enabled = false
	caps := cfg.BuildCapabilities("1.0.0-test", nil)
	if len(caps.ICEServers) != len(want) {
		t.Fatalf("关闭内置 STUN 后应下发 %d 组公开 STUN，实际 %d", len(want), len(caps.ICEServers))
	}

	// YAML 未指定 external_ice_servers 时应保留内置列表
	dir := t.TempDir()
	keepPath := filepath.Join(dir, "keep.yaml")
	if err := os.WriteFile(keepPath, []byte("stun:\n  enabled: false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	loadedKeep, err := Load(keepPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(loadedKeep.STUN.ExternalICEServers) != len(want) {
		t.Fatalf("YAML 未显式覆盖时应保留 %d 组默认 STUN，实际 %d", len(want), len(loadedKeep.STUN.ExternalICEServers))
	}

	// YAML 显式置空 external_ice_servers: [] 时应允许清空
	clearPath := filepath.Join(dir, "clear.yaml")
	if err := os.WriteFile(clearPath, []byte("stun:\n  enabled: false\n  external_ice_servers: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	loadedClear, err := Load(clearPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(loadedClear.STUN.ExternalICEServers) != 0 {
		t.Fatalf("YAML 显式置空 external_ice_servers 时应为 0，实际 %d", len(loadedClear.STUN.ExternalICEServers))
	}

	// 环境变量 MSHARE_ICE_SERVERS_JSON 可覆盖列表
	t.Setenv("MSHARE_ICE_SERVERS_JSON", `[{"urls":["stun:custom.example.com:3478"]}]`)
	loadedEnv, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if len(loadedEnv.STUN.ExternalICEServers) != 1 || loadedEnv.STUN.ExternalICEServers[0].URLs[0] != "stun:custom.example.com:3478" {
		t.Fatalf("MSHARE_ICE_SERVERS_JSON 覆盖未生效: %+v", loadedEnv.STUN.ExternalICEServers)
	}
}
