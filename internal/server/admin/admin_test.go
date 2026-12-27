package admin_test

import (
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iGwkang/multi-share/internal/crypto"
	"github.com/iGwkang/multi-share/internal/server"
	"github.com/iGwkang/multi-share/internal/server/config"
	"github.com/iGwkang/multi-share/web"
)

func TestAdminOverviewAndPatchJSONContract(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Server.DataDir = t.TempDir()
	cfg.Server.DBPath = filepath.Join(cfg.Server.DataDir, "server.db")
	cfg.STUN.Enabled = false
	cfg.Admin.Enabled = true
	hash, err := crypto.HashArgon2idPHC([]byte("pass-1234"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Admin.PasswordHash = hash

	app, err := server.New(cfg, web.StaticFS())
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	baseURL, err := app.StartTestListener(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	jar, _ := cookiejar.New(nil)
	hc := &http.Client{Jar: jar}

	// 登录管理后台
	resp, err := hc.Post(baseURL+"/api/v1/admin/login", "application/json", strings.NewReader(`{"password":"pass-1234"}`))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("登录失败: status=%v err=%v", resp, err)
	}
	_ = resp.Body.Close()

	// 校验 overview 返回 snake_case 字段及默认配置值
	ovResp, err := hc.Get(baseURL + "/api/v1/admin/overview")
	if err != nil || ovResp.StatusCode != http.StatusOK {
		t.Fatalf("获取 overview 失败: err=%v", err)
	}
	defer ovResp.Body.Close()

	var ov struct {
		Relay struct {
			Enabled               bool  `json:"enabled"`
			MaxFileBytes          int64 `json:"max_file_bytes"`
			RateLimitBps          int64 `json:"rate_limit_bps"`
			PerConnBps            int64 `json:"per_conn_bps"`
			MaxConcurrentSessions int   `json:"max_concurrent_sessions"`
		} `json:"relay"`
		TextCache struct {
			Enabled         bool  `json:"enabled"`
			MaxBytes        int64 `json:"max_bytes"`
			TotalQuotaBytes int64 `json:"total_quota_bytes"`
		} `json:"text_cache"`
	}
	if err := json.NewDecoder(ovResp.Body).Decode(&ov); err != nil {
		t.Fatalf("解码 overview JSON 失败: %v", err)
	}
	if ov.Relay.Enabled {
		t.Fatalf("默认 relay.enabled 应为 false")
	}
	if ov.Relay.MaxFileBytes != 2*1024*1024*1024 || ov.Relay.RateLimitBps != 50*1024*1024 || ov.Relay.PerConnBps != 10*1024*1024 || ov.Relay.MaxConcurrentSessions != 32 {
		t.Fatalf("relay 默认配置 JSON 字段缺失或数值异常: %+v", ov.Relay)
	}
	if !ov.TextCache.Enabled || ov.TextCache.MaxBytes != 1024*1024 || ov.TextCache.TotalQuotaBytes != 256*1024*1024 {
		t.Fatalf("text_cache 默认配置 JSON 字段缺失或数值异常: %+v", ov.TextCache)
	}

	// 热更新中转与文本暂存配置（含 max_concurrent_sessions=0 表示不限）
	patchRelay, _ := http.NewRequest("PATCH", baseURL+"/api/v1/admin/relay", strings.NewReader(`{
		"enabled": true,
		"max_file_bytes": 1073741824,
		"rate_limit_bps": 20971520,
		"per_conn_bps": 5242880,
		"max_concurrent_sessions": 0
	}`))
	patchRelay.Header.Set("Content-Type", "application/json")
	prResp, err := hc.Do(patchRelay)
	if err != nil || prResp.StatusCode != http.StatusOK {
		t.Fatalf("更新 relay 失败: err=%v", err)
	}
	_ = prResp.Body.Close()

	patchTC, _ := http.NewRequest("PATCH", baseURL+"/api/v1/admin/text-cache", strings.NewReader(`{
		"enabled": false,
		"max_bytes": 524288,
		"total_quota_bytes": 67108864
	}`))
	patchTC.Header.Set("Content-Type", "application/json")
	ptResp, err := hc.Do(patchTC)
	if err != nil || ptResp.StatusCode != http.StatusOK {
		t.Fatalf("更新 text-cache 失败: err=%v", err)
	}
	_ = ptResp.Body.Close()

	// 再次读取 overview，校验新状态正确回显
	ovResp2, err := hc.Get(baseURL + "/api/v1/admin/overview")
	if err != nil || ovResp2.StatusCode != http.StatusOK {
		t.Fatalf("二次获取 overview 失败: err=%v", err)
	}
	defer ovResp2.Body.Close()
	if err := json.NewDecoder(ovResp2.Body).Decode(&ov); err != nil {
		t.Fatalf("二次解码 overview 失败: %v", err)
	}
	if !ov.Relay.Enabled || ov.Relay.MaxFileBytes != 1073741824 || ov.Relay.RateLimitBps != 20971520 || ov.Relay.PerConnBps != 5242880 || ov.Relay.MaxConcurrentSessions != 0 {
		t.Fatalf("relay 热更新后回显异常: %+v", ov.Relay)
	}
	if ov.TextCache.Enabled || ov.TextCache.MaxBytes != 524288 || ov.TextCache.TotalQuotaBytes != 67108864 {
		t.Fatalf("text_cache 热更新后回显异常: %+v", ov.TextCache)
	}
}
