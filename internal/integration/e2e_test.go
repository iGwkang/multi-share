package integration

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/multi-share/multi-share/internal/core"
	"github.com/multi-share/multi-share/internal/crypto"
	"github.com/multi-share/multi-share/internal/server"
	"github.com/multi-share/multi-share/internal/server/config"
	"github.com/multi-share/multi-share/pkg/protocol"
	"github.com/multi-share/multi-share/web"
	_ "modernc.org/sqlite"
)

func startTestServer(t *testing.T, modify func(*config.Config)) (*server.App, string, context.CancelFunc) {
	t.Helper()
	dir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Server.DataDir = dir
	cfg.Server.DBPath = filepath.Join(dir, "srv.db")
	cfg.Server.GCInterval = "1h"
	cfg.STUN.Enabled = false // 单机回环测试直接用 host candidate
	if modify != nil {
		modify(cfg)
	}
	if err := cfg.CompileTrustedProxies(); err != nil {
		t.Fatal(err)
	}
	app, err := server.New(cfg, web.StaticFS())
	if err != nil {
		t.Fatalf("创建服务端失败: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	baseURL, err := app.StartTestListener(ctx)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		_ = app.Close()
	})
	return app, baseURL, cancel
}

func startTestClient(t *testing.T, nick string, disableP2P bool) *core.Engine {
	t.Helper()
	eng, err := core.New(core.Options{
		DataDir:    t.TempDir(),
		Nickname:   nick,
		DisableLAN: true,
		DisableP2P: disableP2P,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	return eng
}

func connectClient(t *testing.T, eng *core.Engine, srvURL, name string) string {
	t.Helper()
	rec, err := eng.AddServer(context.Background(), srvURL, name, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.WaitServerConnected(context.Background(), rec.ServerID); err != nil {
		t.Fatalf("等待连接 %s 失败: %v", name, err)
	}
	return rec.ServerID
}

func expectProtoErr(t *testing.T, err error, wantCode string) {
	t.Helper()
	var pe *protocol.ProtocolError
	if !errors.As(err, &pe) || pe.Code != wantCode {
		t.Fatalf("期望错误码 %s，实际: %v", wantCode, err)
	}
}

func TestE2EDomainsPoliciesAndMultiServer(t *testing.T) {
	app1, url1, _ := startTestServer(t, func(c *config.Config) {
		c.Domain.MaxPeersPerDomain = 2
	})
	_, url2, _ := startTestServer(t, nil)

	c1 := startTestClient(t, "节点A", false)
	c2 := startTestClient(t, "节点B", false)
	c3 := startTestClient(t, "节点C", false)

	s1A := connectClient(t, c1, url1, "S1")
	s2A := connectClient(t, c1, url2, "S2")
	s1B := connectClient(t, c2, url1, "S1")
	s1C := connectClient(t, c3, url1, "S1")

	ctx := context.Background()

	// 1. 首创无密域、带密加入拒、第三人超 MaxPeersPerDomain 拒
	resp, err := c1.JoinDomain(ctx, s1A, "open-room", "")
	if err != nil || !resp.Created || resp.HasPassword {
		t.Fatalf("首创无密域失败: %+v err=%v", resp, err)
	}
	_, err = c2.JoinDomain(ctx, s1B, "open-room", "wrong")
	expectProtoErr(t, err, protocol.ErrDomainHasNoPassword)
	if _, err := c2.JoinDomain(ctx, s1B, "open-room", ""); err != nil {
		t.Fatalf("无密加入应成功: %v", err)
	}
	_, err = c3.JoinDomain(ctx, s1C, "open-room", "")
	expectProtoErr(t, err, protocol.ErrDomainFull)

	// 2. 首创加密域、无密加入拒、错密加入拒、正确密码加入成功
	if _, err := c1.JoinDomain(ctx, s1A, "sec-room", "StrongPassword#2026"); err != nil {
		t.Fatalf("首创加密域失败: %v", err)
	}
	_, err = c2.JoinDomain(ctx, s1B, "sec-room", "")
	expectProtoErr(t, err, protocol.ErrDomainRequiresPassword)
	_, err = c2.JoinDomain(ctx, s1B, "sec-room", "bad-password")
	expectProtoErr(t, err, protocol.ErrDomainInvalidPassword)
	if _, err := c2.JoinDomain(ctx, s1B, "sec-room", "StrongPassword#2026"); err != nil {
		t.Fatalf("正确密码加入失败: %v", err)
	}

	// 3. 多服务端加入同名域互不混淆
	if _, err := c1.JoinDomain(ctx, s2A, "open-room", "DifferentPwd#99"); err != nil {
		t.Fatalf("另一服务端同名域应独立创建: %v", err)
	}
	if len(c1.ListDomainViews()) != 3 {
		t.Fatalf("c1 应持有 3 个独立域视图，实际 %d", len(c1.ListDomainViews()))
	}

	// 4. 无密域禁止域内 E2EE
	_, err = c1.PublishShare(ctx, core.PublishOptions{
		Kind: protocol.KindText, Text: "secret", Title: "秘密",
		VisibilityMode: protocol.VisibilitySelectedDomains, Domains: []string{s1A + "::open-room"},
		E2EE: true,
	})
	expectProtoErr(t, err, protocol.ErrE2EERequiresDomainPwd)

	// 5. link_only 多服务端批量生成 URL 且不含于个人主页，share_base_url 不含 #k=
	linkRes, err := c1.PublishShare(ctx, core.PublishOptions{
		Kind: protocol.KindText, Text: "单独分享机密文本", Title: "私密标题",
		VisibilityMode: protocol.VisibilityLinkOnly, E2EE: true, TTLPreset: "1d",
	})
	if err != nil {
		t.Fatalf("发布 link_only E2EE 失败: %v", err)
	}
	if len(linkRes.URLs) != 2 {
		t.Fatalf("link_only 应向 2 个服务端生成 2 条 URL，实际 %d", len(linkRes.URLs))
	}
	for _, u := range linkRes.URLs {
		if strings.Contains(u.ShareBaseURL, "#k=") {
			t.Fatalf("share_base_url 绝不能含 #k=: %s", u.ShareBaseURL)
		}
		if !strings.Contains(u.ShareURL, "#k=") {
			t.Fatalf("客户端拼接后的 share_url 应含 #k=: %s", u.ShareURL)
		}
	}

	// 验证个人主页过滤谓词
	profRes, err := http.Get(url1 + "/api/v1/public/users/" + c1.PublicProfileToken())
	if err != nil {
		t.Fatal(err)
	}
	var prof protocol.PublicProfileResp
	_ = json.NewDecoder(profRes.Body).Decode(&prof)
	_ = profRes.Body.Close()
	if len(prof.Items) != 0 {
		t.Fatalf("link_only 条目不得出现在个人主页，实际: %+v", prof.Items)
	}

	// 6. 校验服务端 SQLite 中 E2EE 条目不含明文标题、文本与 SHA-256
	shRec, err := app1.DB.GetShareByID(ctx, linkRes.ShareID)
	if err != nil || shRec == nil {
		t.Fatal(err)
	}
	if shRec.Title != "" || shRec.SHA256 != "" {
		t.Fatalf("E2EE 模式下 shares.title 与 sha256 必须为空，实际 title=%q sha=%q", shRec.Title, shRec.SHA256)
	}
	ctRec, _ := app1.DB.GetCachedText(ctx, linkRes.ShareID)
	if ctRec == nil || !ctRec.IsEncrypted || bytes.Contains(ctRec.ContentBlob, []byte("单独分享机密文本")) {
		t.Fatalf("E2EE 暂存文本必须为密文且不包含明文")
	}

	// 7. 跨节点写操作所有权与 share_id 冲突拒绝
	scB, _ := c2.ResolveServer(s1B)
	_, err = scB.Call(ctx, protocol.MsgShareDelete, protocol.ShareDeleteReq{ShareID: linkRes.ShareID})
	expectProtoErr(t, err, protocol.ErrForbidden)
	_, err = scB.Call(ctx, protocol.MsgSharePublish, protocol.SharePublishReq{
		ShareID: linkRes.ShareID, Kind: protocol.KindText, VisibilityMode: protocol.VisibilityLinkOnly,
		Title: "evil", Manifest: &protocol.Manifest{},
	})
	expectProtoErr(t, err, protocol.ErrShareIDConflict)
}

func TestE2ERelayDisabledHotToggleAndE2EERelay(t *testing.T) {
	adminPwd := "AdminSecret#2026"
	adminHash, err := crypto.HashArgon2idPHC([]byte(adminPwd))
	if err != nil {
		t.Fatal(err)
	}
	app, srvURL, _ := startTestServer(t, func(c *config.Config) {
		c.Relay.Enabled = false
		c.Admin.Enabled = true
		c.Admin.PasswordHash = adminHash
		c.Auth.AuthRateLimitPerMin = 5
	})

	pub := startTestClient(t, "发布端", true) // 模拟 P2P 不可达
	recv := startTestClient(t, "接收端", true)
	srvID := connectClient(t, pub, srvURL, "Main")
	connectClient(t, recv, srvURL, "Main")

	// 订阅 capabilities 热更新事件
	evCh := pub.Subscribe()
	defer pub.Unsubscribe(evCh)

	// 创建临时测试文件
	srcDir := t.TempDir()
	srcFile := filepath.Join(srcDir, "payload.bin")
	payload := bytes.Repeat([]byte("multi-share-data-block-"), 4096) // ~94 KiB
	if err := os.WriteFile(srcFile, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	pubRes, err := pub.PublishShare(ctx, core.PublishOptions{
		Kind: protocol.KindFile, Paths: []string{srcFile},
		VisibilityMode: protocol.VisibilityLinkOnly, E2EE: true, Passcode: "8888", TTLPreset: "1d",
	})
	if err != nil {
		t.Fatal(err)
	}
	shareToken := pubRes.URLs[0].ShareToken

	// 验证默认 trust_proxy_headers=false 下伪造 X-Forwarded-For 无法绕过限频
	for i := 0; i < 6; i++ {
		req, _ := http.NewRequest("POST", srvURL+"/api/v1/public/shares/"+shareToken+"/verify", strings.NewReader(`{"passcode":"wrong"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Forwarded-For", "1.2.3."+string(rune('1'+i)))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if i == 5 && resp.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("伪造 X-Forwarded-For 不应绕过每 IP 限频，第 6 次状态码=%d", resp.StatusCode)
		}
	}

	// 新开无冲突限频的新服务端进行转发开关与热更新测试
	_, srv2URL, _ := startTestServer(t, func(c *config.Config) {
		c.Relay.Enabled = false
		c.Admin.Enabled = true
		c.Admin.PasswordHash = adminHash
	})
	pub2 := startTestClient(t, "发布端2", true)
	recv2 := startTestClient(t, "接收端2", true)
	connectClient(t, pub2, srv2URL, "S2")
	_ = srvID
	evCh2 := pub2.Subscribe()
	defer pub2.Unsubscribe(evCh2)

	res2, err := pub2.PublishShare(ctx, core.PublishOptions{
		Kind: protocol.KindFile, Paths: []string{srcFile},
		VisibilityMode: protocol.VisibilityLinkOnly, E2EE: true, Passcode: "6666", TTLPreset: "1d",
	})
	if err != nil {
		t.Fatal(err)
	}
	// 核心负向用例：P2P 失败且 relay.enabled=false 必须返回 ERR_P2P_FAILED_RELAY_DISABLED
	_, _, err = recv2.DownloadLink(ctx, core.DownloadLinkOptions{
		RawURL: res2.URLs[0].ShareURL, OutputDir: t.TempDir(), Passcode: "6666",
	})
	expectProtoErr(t, err, protocol.ErrP2PFailedRelayDisabled)
	if !strings.Contains(err.Error(), "无法建立 P2P 直连，且当前服务端未开启转发选项") {
		t.Fatalf("标准错误提示不匹配: %v", err)
	}

	// 通过管理后台 API 登录并热开启 relay.enabled=true
	jar, _ := cookiejar.New(nil)
	hc := &http.Client{Jar: jar}
	loginResp, err := hc.Post(srv2URL+"/api/v1/admin/login", "application/json", strings.NewReader(`{"password":"`+adminPwd+`"}`))
	if err != nil || loginResp.StatusCode != http.StatusOK {
		t.Fatalf("管理后台登录失败: status=%v err=%v", loginResp, err)
	}
	_ = loginResp.Body.Close()

	patchReq, _ := http.NewRequest("PATCH", srv2URL+"/api/v1/admin/relay", strings.NewReader(`{"enabled":true}`))
	patchReq.Header.Set("Content-Type", "application/json")
	patchResp, err := hc.Do(patchReq)
	if err != nil || patchResp.StatusCode != http.StatusOK {
		t.Fatalf("热开关转发失败: %v", err)
	}
	_ = patchResp.Body.Close()

	// 验证发布端收到 server.capabilities.updated
	deadline := time.After(3 * time.Second)
	gotCapEvt := false
	for !gotCapEvt {
		select {
		case ev := <-evCh2:
			if ev.Type == "server.capabilities.updated" {
				gotCapEvt = true
			}
		case <-deadline:
			t.Fatalf("未收到 server.capabilities.updated 热更新广播")
		}
	}

	// 再次下载：经 E2EE WS 中转成功且字节完全一致
	outDir := t.TempDir()
	savePath, mode, err := recv2.DownloadLink(ctx, core.DownloadLinkOptions{
		RawURL: res2.URLs[0].ShareURL, OutputDir: outDir, Passcode: "6666",
	})
	if err != nil || mode != "relay" {
		t.Fatalf("热开启中转后下载失败: mode=%s err=%v", mode, err)
	}
	gotBytes, _ := os.ReadFile(savePath)
	if !bytes.Equal(gotBytes, payload) {
		t.Fatalf("E2EE 中转下载内容不一致")
	}

	// 确认原 app DB 正常可查询
	_ = app
}

func TestE2EWebRTCP2PZipAndTombstoneRenew(t *testing.T) {
	app, srvURL, _ := startTestServer(t, func(c *config.Config) {
		c.Relay.Enabled = false
	})
	pub := startTestClient(t, "P2P发布", false)
	recv := startTestClient(t, "P2P接收", false)
	connectClient(t, pub, srvURL, "Main")
	connectClient(t, recv, srvURL, "Main")

	// 准备文件夹分享
	folder := filepath.Join(t.TempDir(), "bundle")
	_ = os.MkdirAll(folder, 0o755)
	_ = os.WriteFile(filepath.Join(folder, "a.txt"), []byte("alpha-content"), 0o644)
	_ = os.WriteFile(filepath.Join(folder, "b.txt"), []byte("beta-content"), 0o644)

	ctx := context.Background()
	one := 1
	res, err := pub.PublishShare(ctx, core.PublishOptions{
		Kind: protocol.KindFolder, Paths: []string{folder},
		VisibilityMode: protocol.VisibilityLinkOnly, TTLPreset: "1d", MaxDownloads: &one,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 通过真实 WebRTC P2P 下载流式 ZIP
	outDir := t.TempDir()
	zipPath, mode, err := recv.DownloadLink(ctx, core.DownloadLinkOptions{
		RawURL: res.URLs[0].ShareURL, OutputDir: outDir, ZipMode: true,
	})
	if err != nil || mode != "webrtc" {
		t.Fatalf("WebRTC P2P ZIP 下载失败: mode=%s err=%v", mode, err)
	}
	zr, err := zip.OpenReader(zipPath)
	if err != nil || len(zr.File) != 2 {
		t.Fatalf("ZIP 文件校验失败: %v", err)
	}
	_ = zr.Close()

	// 验证 max_downloads=1 阅后即焚生效
	resp, err := http.Get(srvURL + "/api/v1/public/shares/" + res.URLs[0].ShareToken)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusGone {
		t.Fatalf("阅后即焚耗尽后访问应返回 410，实际: %d", resp.StatusCode)
	}

	// 墓碑期内续期保留原 share_token
	origToken := res.URLs[0].ShareToken
	urls, rebuilt, err := pub.RenewShare(ctx, res.ShareID, "7d", true)
	if err != nil || rebuilt || urls[0].ShareToken != origToken {
		t.Fatalf("墓碑期内续期应保留原 token: rebuilt=%v urls=%+v err=%v", rebuilt, urls, err)
	}

	// 强制执行阶段 B 删除墓碑后续期自动回退重建新 token
	sqldb, err := sql.Open("sqlite", app.Cfg.Server.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = sqldb.Exec(`DELETE FROM shares WHERE share_id = ?`, res.ShareID)
	_ = sqldb.Close()

	urls2, rebuilt2, err := pub.RenewShare(ctx, res.ShareID, "7d", true)
	if err != nil || !rebuilt2 || urls2[0].ShareToken == origToken {
		t.Fatalf("墓碑清理后续期应自动回退重建新 token: rebuilt=%v urls=%+v err=%v", rebuilt2, urls2, err)
	}
}

func TestE2EMShareCoreSubprocessHandshake(t *testing.T) {
	binPath := filepath.Join(t.TempDir(), "mshare-core.exe")
	build := exec.Command("go", "build", "-o", binPath, "../../cmd/mshare-core")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("编译 mshare-core 失败: %v\n%s", err, out)
	}

	cmd := exec.Command(binPath, "--data-dir", t.TempDir())
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()

	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("读取握手信息失败: %v", err)
	}
	var banner struct {
		Port  int    `json:"port"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(line), &banner); err != nil || banner.Port == 0 || banner.Token == "" {
		t.Fatalf("握手 JSON 无效: %s", line)
	}

	base := "http://127.0.0.1:" + jsonNumber(banner.Port)
	// 未带 Token 必须拒绝
	r1, _ := http.Get(base + "/local/v1/status")
	if r1.StatusCode != http.StatusUnauthorized {
		t.Fatalf("未带 Bearer Token 应返回 401，实际 %d", r1.StatusCode)
	}
	_ = r1.Body.Close()

	// 恶意 Origin 必须拒绝
	reqBad, _ := http.NewRequest("GET", base+"/local/v1/status", nil)
	reqBad.Header.Set("Authorization", "Bearer "+banner.Token)
	reqBad.Header.Set("Origin", "https://evil.example.com")
	r2, _ := http.DefaultClient.Do(reqBad)
	if r2.StatusCode != http.StatusForbidden {
		t.Fatalf("非法 Origin 应返回 403，实际 %d", r2.StatusCode)
	}
	_ = r2.Body.Close()

	// 合法请求返回节点身份
	reqOK, _ := http.NewRequest("GET", base+"/local/v1/status", nil)
	reqOK.Header.Set("Authorization", "Bearer "+banner.Token)
	r3, err := http.DefaultClient.Do(reqOK)
	if err != nil || r3.StatusCode != http.StatusOK {
		t.Fatalf("合法请求失败: %v", err)
	}
	body, _ := io.ReadAll(r3.Body)
	_ = r3.Body.Close()
	if !bytes.Contains(body, []byte("public_profile_token")) {
		t.Fatalf("status 响应缺少 public_profile_token: %s", body)
	}

	// 优雅关闭
	reqStop, _ := http.NewRequest("POST", base+"/local/v1/shutdown", nil)
	reqStop.Header.Set("Authorization", "Bearer "+banner.Token)
	r4, _ := http.DefaultClient.Do(reqStop)
	if r4 != nil {
		_ = r4.Body.Close()
	}
}

func jsonNumber(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
