package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iGwkang/multi-share/internal/crypto"
	"github.com/iGwkang/multi-share/internal/server/config"
)

func TestInitCloudflareModeGeneratesValidConfig(t *testing.T) {
	outPath := filepath.Join(t.TempDir(), "config.yaml")
	var out bytes.Buffer
	err := runInitSubcommand([]string{
		"-mode", "cloudflare",
		"-domain", "mshare.example.com",
		"-port", "8443",
		"-admin",
		"-output", outPath,
		"-json",
	}, nil, &out)
	if err != nil {
		t.Fatalf("init 失败: %v", err)
	}

	var res initResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("解析 JSON 输出失败: %v\n%s", err, out.String())
	}
	if res.PublicURL != "https://mshare.example.com:8443" || res.Listen != ":8443" || res.TLSMode != "manual" {
		t.Fatalf("返回摘要异常: %+v", res)
	}
	if res.STUNEnabled {
		t.Fatalf("cloudflare 模式默认应关闭内置 STUN 以防暴露源站 IP")
	}
	if !res.AdminEnabled || len(res.GeneratedAdminPassword) != 20 {
		t.Fatalf("开启 -admin 应自动生成 20 位随机口令: %+v", res)
	}

	cfg, err := config.Load(outPath)
	if err != nil {
		t.Fatalf("生成的配置无法被 config.Load 加载: %v", err)
	}
	if !cfg.Server.TrustProxyHeaders || len(cfg.Server.TrustedProxies) != 3 || cfg.Server.TrustedProxies[0] != "cloudflare" {
		t.Fatalf("反代配置不符合预期: trust=%v proxies=%v", cfg.Server.TrustProxyHeaders, cfg.Server.TrustedProxies)
	}
	if len(cfg.STUN.ExternalICEServers) != 5 {
		t.Fatalf("未显式覆盖 external_ice_servers 时应保留 5 组内置公开 STUN，实际: %d", len(cfg.STUN.ExternalICEServers))
	}
	ok, err := crypto.VerifyArgon2idPHC([]byte(res.GeneratedAdminPassword), cfg.Admin.PasswordHash)
	if err != nil || !ok {
		t.Fatalf("生成的管理员随机口令与配置中哈希不匹配: ok=%v err=%v", ok, err)
	}

	// 未带 -force 不应覆盖既有配置
	if err := runInitSubcommand([]string{"-mode", "cloudflare", "-domain", "mshare.example.com", "-output", outPath}, nil, &bytes.Buffer{}); err == nil {
		t.Fatalf("配置文件已存在且未传 -force 时应拒绝覆盖")
	}
}

func TestInitDirectAndProxyModes(t *testing.T) {
	dir := t.TempDir()

	directPath := filepath.Join(dir, "direct.yaml")
	if err := runInitSubcommand([]string{
		"-mode", "direct",
		"-domain", "https://share.example.com",
		"-acme-email", "ops@example.com",
		"-output", directPath,
	}, nil, &bytes.Buffer{}); err != nil {
		t.Fatalf("direct 模式失败: %v", err)
	}
	cfgDirect, err := config.Load(directPath)
	if err != nil {
		t.Fatalf("加载 direct 配置失败: %v", err)
	}
	if cfgDirect.Server.Listen != ":443" || cfgDirect.TLS.Mode != "acme" || !cfgDirect.STUN.Enabled {
		t.Fatalf("direct 配置异常: %+v", cfgDirect)
	}

	proxyPath := filepath.Join(dir, "proxy.yaml")
	if err := runInitSubcommand([]string{
		"-mode", "proxy",
		"-domain", "share.example.com",
		"-admin-password", "MyCustomPass123",
		"-output", proxyPath,
	}, nil, &bytes.Buffer{}); err != nil {
		t.Fatalf("proxy 模式失败: %v", err)
	}
	cfgProxy, err := config.Load(proxyPath)
	if err != nil {
		t.Fatalf("加载 proxy 配置失败: %v", err)
	}
	if cfgProxy.Server.Listen != "127.0.0.1:8080" || cfgProxy.TLS.Mode != "off" || !cfgProxy.Server.TrustProxyHeaders {
		t.Fatalf("proxy 配置异常: %+v", cfgProxy)
	}
	if ok, _ := crypto.VerifyArgon2idPHC([]byte("MyCustomPass123"), cfgProxy.Admin.PasswordHash); !ok {
		t.Fatalf("自定义管理员口令哈希校验失败")
	}
}

func TestInitInteractivePrompt(t *testing.T) {
	outPath := filepath.Join(t.TempDir(), "interactive.yaml")
	in := strings.NewReader("1\nshare.example.com\n8443\ny\n")
	var out bytes.Buffer
	if err := runInitSubcommand([]string{"-output", outPath}, in, &out); err != nil {
		t.Fatalf("交互式 init 失败: %v", err)
	}
	cfg, err := config.Load(outPath)
	if err != nil {
		t.Fatalf("加载交互式生成的配置失败: %v", err)
	}
	if cfg.Server.PublicURL != "https://share.example.com:8443" || !cfg.Admin.Enabled || cfg.STUN.Enabled {
		t.Fatalf("交互式配置内容不符预期: %+v", cfg)
	}
}
