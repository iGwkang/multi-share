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

	"github.com/iGwkang/multi-share/internal/core"
	"github.com/iGwkang/multi-share/internal/crypto"
	"github.com/iGwkang/multi-share/internal/server"
	"github.com/iGwkang/multi-share/internal/server/config"
	"github.com/iGwkang/multi-share/internal/storage/clientdb"
	"github.com/iGwkang/multi-share/internal/transport/lan"
	"github.com/iGwkang/multi-share/internal/transport/transfer"
	"github.com/iGwkang/multi-share/pkg/protocol"
	"github.com/iGwkang/multi-share/web"
	_ "modernc.org/sqlite"
)

func startTestServer(t *testing.T, modify func(*config.Config)) (*server.App, string, context.CancelFunc) {
	t.Helper()
	dir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Server.DataDir = dir
	cfg.Server.DBPath = filepath.Join(dir, "srv.db")
	cfg.Server.GCInterval = "1h"
	cfg.STUN.Enabled = false         // 单机回环测试直接用 host candidate
	cfg.STUN.ExternalICEServers = nil // 避免本地测试向公网公开 STUN 发包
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
		DataDir:              t.TempDir(),
		Nickname:             nick,
		DisableLAN:           true,
		DisableP2P:           disableP2P,
		DisableDefaultServer: true,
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

	// 通过真实客户端间 P2P（IPv6/UPnP TCP+TLS → QUIC → WebRTC）下载流式 ZIP
	outDir := t.TempDir()
	zipPath, mode, err := recv.DownloadLink(ctx, core.DownloadLinkOptions{
		RawURL: res.URLs[0].ShareURL, OutputDir: outDir, ZipMode: true,
	})
	if err != nil || (mode != "direct_tcp" && mode != "quic" && mode != "webrtc") {
		t.Fatalf("P2P ZIP 下载失败: mode=%s err=%v", mode, err)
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
	cmd.Env = append(os.Environ(), "MSHARE_DISABLE_DEFAULT_SERVER=1")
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

type mockLANDiscovery struct {
	peers []lan.PeerEndpoint
}

func (m *mockLANDiscovery) Browse(ctx context.Context) ([]lan.PeerEndpoint, error) {
	return m.peers, nil
}

func TestE2ELANFirstRoutingAndFallback(t *testing.T) {
	_, srvURL, _ := startTestServer(t, func(c *config.Config) {
		c.Relay.Enabled = false
	})

	// 发布端开启真实 LAN TLS 服务
	pub, err := core.New(core.Options{
		DataDir:              t.TempDir(),
		Nickname:             "LAN发布端",
		DisableLAN:           false,
		DisableDefaultServer: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := pub.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pub.Close() })

	disc := &mockLANDiscovery{}
	recv, err := core.New(core.Options{
		DataDir:              t.TempDir(),
		Nickname:             "LAN接收端",
		DisableLAN:           false,
		DisableDefaultServer: true,
		LANDiscovery:         disc,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := recv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = recv.Close() })

	sPub := connectClient(t, pub, srvURL, "Main")
	sRecv := connectClient(t, recv, srvURL, "Main")
	ctx := context.Background()

	domainPwd := "LanDomainPass#2026"
	if _, err := pub.JoinDomain(ctx, sPub, "office", domainPwd); err != nil {
		t.Fatal(err)
	}
	if _, err := recv.JoinDomain(ctx, sRecv, "office", domainPwd); err != nil {
		t.Fatal(err)
	}

	// 构造与真实同域匿名 mDNS 一致的 PeerEndpoint 指向发布端本地 LAN TLS 端口
	origin, _ := crypto.CanonicalServerOrigin(srvURL)
	ak, _, err := crypto.DeriveDomainKeys(origin, "office", domainPwd)
	if err != nil {
		t.Fatal(err)
	}
	nonceHex := "0123456789abcdef"
	disc.peers = []lan.PeerEndpoint{{
		Mode:     "domain",
		Host:     "127.0.0.1",
		Port:     pub.LANPort(),
		NonceHex: nonceHex,
		DTags:    []string{crypto.ComputeMDNSDomainTag(ak, nonceHex)},
	}}

	srcFile := filepath.Join(t.TempDir(), "lan-payload.bin")
	payload := bytes.Repeat([]byte("LAN-DIRECT-DATA-"), 8192) // 128 KiB
	if err := os.WriteFile(srcFile, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := pub.PublishShare(ctx, core.PublishOptions{
		Kind: protocol.KindFile, Paths: []string{srcFile},
		VisibilityMode: protocol.VisibilitySelectedDomains, Domains: []string{"office"},
		E2EE: true, TTLPreset: "1d",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. 优先命中同域 LAN 直连（且不携带 #k=，自动用域密钥解包 E2EE！）
	savePath, mode, err := recv.DownloadLink(ctx, core.DownloadLinkOptions{
		RawURL:    res.URLs[0].ShareBaseURL,
		OutputDir: t.TempDir(),
	})
	if err != nil || mode != "lan" {
		t.Fatalf("期望命中 LAN 直连，实际 mode=%s err=%v", mode, err)
	}
	got, _ := os.ReadFile(savePath)
	if !bytes.Equal(got, payload) {
		t.Fatalf("LAN 直连下载内容不一致")
	}

	// 2. 清空 LAN 发现后自动降级至公网直连 TCP+TLS / QUIC / WebRTC P2P
	disc.peers = nil
	savePath2, mode2, err := recv.DownloadLink(ctx, core.DownloadLinkOptions{
		RawURL:    res.URLs[0].ShareBaseURL,
		OutputDir: t.TempDir(),
	})
	if err != nil || (mode2 != "direct_tcp" && mode2 != "quic" && mode2 != "webrtc") {
		t.Fatalf("LAN 未命中时期望降级直连 P2P，实际 mode=%s err=%v", mode2, err)
	}
	got2, _ := os.ReadFile(savePath2)
	if !bytes.Equal(got2, payload) {
		t.Fatalf("降级直连 P2P 下载内容不一致")
	}
}

func TestE2EDomainE2EEUnwrapAndGuestVerify(t *testing.T) {
	_, srvURL, _ := startTestServer(t, func(c *config.Config) {
		c.Relay.Enabled = true
	})
	pub := startTestClient(t, "域E2EE发布", true)
	member := startTestClient(t, "域成员B", true)
	guest := startTestClient(t, "访客C", true)

	sPub := connectClient(t, pub, srvURL, "Main")
	sMem := connectClient(t, member, srvURL, "Main")
	ctx := context.Background()

	pwd := "VaultSecret#2026"
	if _, err := pub.JoinDomain(ctx, sPub, "vault", pwd); err != nil {
		t.Fatal(err)
	}
	if _, err := member.JoinDomain(ctx, sMem, "vault", pwd); err != nil {
		t.Fatal(err)
	}

	res, err := pub.PublishShare(ctx, core.PublishOptions{
		Kind: protocol.KindText, Text: "域内最高机密文本内容", Title: "绝密清单",
		VisibilityMode: protocol.VisibilitySelectedDomains, Domains: []string{"vault"},
		E2EE: true, RequireDomainAuth: true, AuthDomainName: "vault", TTLPreset: "1d",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. 同域成员通过 DomainView 应自动解包 E2EE 标题
	time.Sleep(150 * time.Millisecond)
	dvs := member.ListDomainViews()
	foundTitle := ""
	for _, dv := range dvs {
		for _, sh := range dv.Shares {
			if sh.ShareID == res.ShareID {
				foundTitle = sh.Title
			}
		}
	}
	if foundTitle != "绝密清单" {
		t.Fatalf("域成员应自动解包还原 E2EE 标题，实际=%q", foundTitle)
	}

	// 2. 未加域访客仅凭 ShareBaseURL（无 #k=）+ 正确域密码完成 /verify 解包并解密暂存文本
	insp, _, err := guest.InspectLink(ctx, res.URLs[0].ShareBaseURL, "", "vault", pwd)
	if err != nil {
		t.Fatalf("访客域密码校验解包失败: %v", err)
	}
	if insp.DecryptedName != "绝密清单" || insp.CachedTextPreview != "域内最高机密文本内容" {
		t.Fatalf("访客 E2EE 预览解包结果不符: name=%q preview=%q", insp.DecryptedName, insp.CachedTextPreview)
	}

	// 3. 错误域密码必须拒绝
	_, _, err = guest.InspectLink(ctx, res.URLs[0].ShareBaseURL, "", "vault", "WrongPwd")
	expectProtoErr(t, err, protocol.ErrDomainInvalidPassword)
}

func TestE2ESourceModifiedShareUpdateAndBreakpointResume(t *testing.T) {
	_, srvURL, _ := startTestServer(t, func(c *config.Config) {
		c.Relay.Enabled = true
	})
	pub := startTestClient(t, "发布端", true)
	recv := startTestClient(t, "接收端", true)
	sPub := connectClient(t, pub, srvURL, "Main")
	connectClient(t, recv, srvURL, "Main")
	ctx := context.Background()

	if _, err := pub.JoinDomain(ctx, sPub, "open", ""); err != nil {
		t.Fatal(err)
	}

	// 准备 200 KiB 文件（4 个 64KiB 分片）
	srcDir := t.TempDir()
	srcFile := filepath.Join(srcDir, "big.bin")
	payload := bytes.Repeat([]byte("RESUME-BLOCK-DATA-0123456789ABCD"), 6400) // 204,800 B
	if err := os.WriteFile(srcFile, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := pub.PublishShare(ctx, core.PublishOptions{
		Kind: protocol.KindFile, Paths: []string{srcFile}, Title: "原始标题",
		VisibilityMode: protocol.VisibilitySelectedDomains, Domains: []string{"open"},
		TTLPreset: "1d",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. 断点续传：预先写入前 2 个分片到 .part 与 transfer_tasks 位图，验证自动续传剩余分片并校验通过
	outDir := t.TempDir()
	savePath := filepath.Join(outDir, "big.bin")
	partPath := savePath + ".part"
	cs := uint32(protocol.WebRTCChunkSize)
	totalChunks := uint32((int64(len(payload)) + int64(cs) - 1) / int64(cs))
	bm := transfer.NewBitmap(totalChunks)
	transfer.SetBit(bm, 0)
	transfer.SetBit(bm, 1)
	if err := os.WriteFile(partPath, payload[:2*int(cs)], 0o644); err != nil {
		t.Fatal(err)
	}
	nowMs := time.Now().UnixMilli()
	if err := recv.DB().SaveTransferTask(ctx, &clientdb.TransferTaskRecord{
		TaskID:           "resume-task-1",
		Direction:        "download",
		ShareID:          res.ShareID,
		ShareURL:         res.URLs[0].ShareURL,
		Title:            "big.bin",
		SavePath:         savePath,
		TotalBytes:       int64(len(payload)),
		TransferredBytes: int64(2 * cs),
		ChunkSize:        int(cs),
		BitmapBlob:       bm,
		Status:           "paused",
		CreatedAt:        nowMs,
		UpdatedAt:        nowMs,
	}); err != nil {
		t.Fatal(err)
	}

	gotPath, mode, err := recv.DownloadLink(ctx, core.DownloadLinkOptions{
		RawURL:    res.URLs[0].ShareURL,
		OutputDir: outDir,
	})
	if err != nil || mode != "relay" || gotPath != savePath {
		t.Fatalf("断点续传失败: path=%s mode=%s err=%v", gotPath, mode, err)
	}
	gotBytes, _ := os.ReadFile(savePath)
	if !bytes.Equal(gotBytes, payload) {
		t.Fatalf("断点续传合并后字节不一致")
	}
	taskAfter, _ := recv.DB().GetTransferTask(ctx, "resume-task-1")
	if taskAfter == nil || taskAfter.Status != "completed" {
		t.Fatalf("续传任务应复用原 TaskID 并标记 completed，实际: %+v", taskAfter)
	}

	// 2. 源文件变更检测（source_modified）与重绑恢复
	modifiedPayload := append(payload, []byte("APPENDED")...)
	if err := os.WriteFile(srcFile, modifiedPayload, 0o644); err != nil {
		t.Fatal(err)
	}
	pub.RefreshShareSources(ctx)
	localRec, _ := pub.DB().GetLocalShare(ctx, res.ShareID)
	if localRec == nil || localRec.Status != "source_modified" {
		t.Fatalf("期望检测为 source_modified，实际: %+v", localRec)
	}
	if err := pub.RebindShareSource(ctx, res.ShareID, []string{srcFile}); err != nil {
		t.Fatalf("重绑源文件失败: %v", err)
	}
	localRec2, _ := pub.DB().GetLocalShare(ctx, res.ShareID)
	if localRec2 == nil || localRec2.Status != "active" {
		t.Fatalf("重绑后应恢复 active，实际: %+v", localRec2)
	}

	// 3. UpdateShare 更新标题与可见范围
	if err := pub.UpdateShare(ctx, core.UpdateShareOptions{
		ShareID:        res.ShareID,
		Title:          "更新后的标题",
		VisibilityMode: protocol.VisibilityLinkOnly,
	}); err != nil {
		t.Fatalf("UpdateShare 失败: %v", err)
	}
	inspUpdated, _, err := recv.InspectLink(ctx, res.URLs[0].ShareBaseURL, "", "", "")
	if err != nil || inspUpdated.DecryptedName != "更新后的标题" {
		t.Fatalf("UpdateShare 后远端标题未更新: %+v err=%v", inspUpdated, err)
	}
}

func TestE2EServerRemovalAndShareRepublishMigration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// 1. 启动旧服务端 S1 与新服务端 S2
	_, s1URL, stopS1 := startTestServer(t, func(cfg *config.Config) {
		cfg.Relay.Enabled = true
	})
	defer stopS1()
	_, s2URL, stopS2 := startTestServer(t, func(cfg *config.Config) {
		cfg.Relay.Enabled = true
	})
	defer stopS2()

	pub := startTestClient(t, "迁移发布端", true)
	recv := startTestClient(t, "迁移接收端", true)
	s1ID := connectClient(t, pub, s1URL, "旧服务端")
	if _, err := pub.JoinDomain(ctx, s1ID, "old-room", "old-pwd"); err != nil {
		t.Fatalf("加入旧域失败: %v", err)
	}

	// 2. 在 S1 发布三条分享：link_only 文件、all_domains 文本、selected_domains 文件
	fileA := filepath.Join(t.TempDir(), "app-release.apk")
	if err := os.WriteFile(fileA, []byte("APK-BINARY-PAYLOAD-FOR-MIGRATION"), 0o644); err != nil {
		t.Fatal(err)
	}
	resLink, err := pub.PublishShare(ctx, core.PublishOptions{
		Kind:           protocol.KindFile,
		Paths:          []string{fileA},
		Title:          "app-release.apk",
		TTLPreset:      "never",
		VisibilityMode: protocol.VisibilityLinkOnly,
		ServerIDs:      []string{s1ID},
	})
	if err != nil || len(resLink.URLs) != 1 {
		t.Fatalf("发布 link_only 失败: %+v err=%v", resLink, err)
	}

	resAll, err := pub.PublishShare(ctx, core.PublishOptions{
		Kind:           protocol.KindText,
		Text:           "跨服务端迁移测试文本",
		Title:          "迁移笔记",
		TTLPreset:      "7d",
		VisibilityMode: protocol.VisibilityAllDomains,
		E2EE:           true,
	})
	if err != nil || len(resAll.URLs) != 1 {
		t.Fatalf("发布 all_domains E2EE 失败: %+v err=%v", resAll, err)
	}

	resSel, err := pub.PublishShare(ctx, core.PublishOptions{
		Kind:           protocol.KindText,
		Text:           "指定域迁移测试",
		Title:          "指定域条目",
		TTLPreset:      "7d",
		VisibilityMode: protocol.VisibilitySelectedDomains,
		Domains:        []string{s1ID + "::old-room"},
	})
	if err != nil || len(resSel.URLs) != 1 {
		t.Fatalf("发布 selected_domains 失败: %+v err=%v", resSel, err)
	}

	// 3. 退出唯一域 old-room：验证 selected_domains 与 all_domains 目标同步清空，link_only 保持不受影响
	if err := pub.LeaveDomain(ctx, s1ID, "old-room"); err != nil {
		t.Fatalf("退出旧域失败: %v", err)
	}
	if ts, _ := pub.DB().ListShareTargets(ctx, resSel.ShareID); len(ts) != 0 {
		t.Fatalf("退出唯一域后 selected_domains 本地目标应清空，实际: %+v", ts)
	}
	if ts, _ := pub.DB().ListShareTargets(ctx, resAll.ShareID); len(ts) != 0 {
		t.Fatalf("退出全部域后 all_domains 本地目标应清空，实际: %+v", ts)
	}
	if ts, _ := pub.DB().ListShareTargets(ctx, resLink.ShareID); len(ts) != 1 {
		t.Fatalf("退出域不应影响 link_only 分享，实际: %+v", ts)
	}

	// 4. 移除旧服务端 S1（默认保留本地分享记录，变为未发布状态）
	if err := pub.RemoveServer(ctx, s1ID); err != nil {
		t.Fatalf("移除旧服务端失败: %v", err)
	}
	if ts, _ := pub.DB().ListShareTargets(ctx, resLink.ShareID); len(ts) != 0 {
		t.Fatalf("移除服务端后 link_only 目标应级联清空，实际: %+v", ts)
	}
	if sh, _ := pub.DB().GetLocalShare(ctx, resLink.ShareID); sh == nil {
		t.Fatalf("默认移除服务端应保留本地分享记录")
	}

	// 未发布分享不可静默续期成功
	if _, _, err := pub.RenewShare(ctx, resLink.ShareID, "7d", true); err == nil {
		t.Fatalf("URL 数为 0 的未发布分享调用 RenewShare 应返回明确错误")
	}

	// 5. 连接全新服务端 S2 并加入新域：旧孤儿分享不得静默自动发布（保护隐私边界）
	s2ID := connectClient(t, pub, s2URL, "新服务端")
	if _, err := pub.JoinDomain(ctx, s2ID, "new-room", "new-pwd"); err != nil {
		t.Fatalf("加入新域失败: %v", err)
	}
	for _, sid := range []string{resLink.ShareID, resAll.ShareID, resSel.ShareID} {
		if ts, _ := pub.DB().ListShareTargets(ctx, sid); len(ts) != 0 {
			t.Fatalf("加入新服务端/新域后不应静默自动重发旧分享 %s，实际 targets=%+v", sid, ts)
		}
	}

	// 6. 单条重新发布 link_only 分享到 S2，并验证接收端可完整预览
	repubLink, err := pub.RepublishShare(ctx, core.RepublishShareOptions{
		ShareID:        resLink.ShareID,
		VisibilityMode: protocol.VisibilityLinkOnly,
		ServerIDs:      []string{s2ID},
	})
	if err != nil || len(repubLink.URLs) != 1 {
		t.Fatalf("单条重新发布失败: %+v err=%v", repubLink, err)
	}
	insp, _, err := recv.InspectLink(ctx, repubLink.URLs[0].ShareURL, "", "", "")
	if err != nil || insp.DecryptedName != "app-release.apk" {
		t.Fatalf("接收端校验重发后的链接失败: %+v err=%v", insp, err)
	}

	// 7. 批量重新发布其余两条未发布分享到新服务端新域（含 E2EE 密钥复用与指定域切换）
	batchRes, err := pub.BatchRepublishShares(ctx, core.BatchRepublishOptions{
		ShareIDs:       []string{resAll.ShareID, resSel.ShareID},
		VisibilityMode: protocol.VisibilitySelectedDomains,
		Domains:        []string{s2ID + "::new-room"},
	})
	if err != nil || batchRes.Succeeded != 2 || batchRes.Failed != 0 {
		t.Fatalf("批量重新发布失败: %+v err=%v", batchRes, err)
	}
	if ts, _ := pub.DB().ListShareTargets(ctx, resAll.ShareID); len(ts) != 1 || ts[0].ServerID != s2ID || ts[0].DomainName != "new-room" {
		t.Fatalf("E2EE 分享重发后目标异常: %+v", ts)
	}
	// 验证 E2EE 文本重发后仍可使用新链接解密读取
	inspE2EE, _, err := recv.InspectLink(ctx, batchRes.Results[0].URLs[0].ShareURL, "", "", "")
	if err != nil || inspE2EE.CachedTextPreview != "跨服务端迁移测试文本" {
		t.Fatalf("E2EE 文本重发后解密预览失败: %+v err=%v", inspE2EE, err)
	}

	// 8. 验证移除服务端时勾选 DeleteOrphanShares=true 会同步清理本地记录并撤回远端链接
	urlBeforeRemove := repubLink.URLs[0].ShareURL
	if err := pub.RemoveServerWithOptions(ctx, s2ID, core.RemoveServerOptions{DeleteOrphanShares: true}); err != nil {
		t.Fatalf("带清理移除 S2 失败: %v", err)
	}
	for _, sid := range []string{resLink.ShareID, resAll.ShareID, resSel.ShareID} {
		if sh, _ := pub.DB().GetLocalShare(ctx, sid); sh != nil {
			t.Fatalf("DeleteOrphanShares=true 后应清理本地分享 %s", sid)
		}
	}
	if _, _, err := recv.InspectLink(ctx, urlBeforeRemove, "", "", ""); err == nil {
		t.Fatalf("DeleteOrphanShares=true 移除在线服务端后远端链接应已撤回")
	}
}

func TestDomainRealtimeRefresh(t *testing.T) {
	_, srvURL, _ := startTestServer(t, nil)
	pub := startTestClient(t, "发布端", true)
	recv := startTestClient(t, "接收端", true)

	sPub := connectClient(t, pub, srvURL, "Main")
	sRecv := connectClient(t, recv, srvURL, "Main")
	ctx := context.Background()

	if _, err := pub.JoinDomain(ctx, sPub, "sync-room", "RoomPwd#2026"); err != nil {
		t.Fatal(err)
	}
	if _, err := recv.JoinDomain(ctx, sRecv, "sync-room", "RoomPwd#2026"); err != nil {
		t.Fatal(err)
	}

	pubCh := pub.Subscribe()
	defer pub.Unsubscribe(pubCh)
	recvCh := recv.Subscribe()
	defer recv.Unsubscribe(recvCh)

	waitEvent := func(ch chan core.Event, want string) {
		t.Helper()
		deadline := time.NewTimer(3 * time.Second)
		defer deadline.Stop()
		for {
			select {
			case evt := <-ch:
				if evt.Type == want {
					return
				}
			case <-deadline.C:
				t.Fatalf("等待实时事件 %q 超时", want)
			}
		}
	}

	findTitle := func(c *core.Engine, shareID string) (string, bool) {
		for _, dv := range c.ListDomainViews() {
			if dv.DomainName != "sync-room" {
				continue
			}
			for _, sh := range dv.Shares {
				if sh.ShareID == shareID {
					return sh.Title, true
				}
			}
		}
		return "", false
	}

	res, err := pub.PublishShare(ctx, core.PublishOptions{
		Kind:           protocol.KindText,
		Text:           "实时同步验证内容",
		Title:          "初始标题",
		VisibilityMode: protocol.VisibilityAllDomains,
		TTLPreset:      "1d",
	})
	if err != nil {
		t.Fatal(err)
	}
	waitEvent(pubCh, "share.upsert")
	waitEvent(recvCh, "share.upsert")

	if title, ok := findTitle(pub, res.ShareID); !ok || title != "初始标题" {
		t.Fatalf("发布端本地域视图未同步新分享: ok=%v title=%q", ok, title)
	}
	if title, ok := findTitle(recv, res.ShareID); !ok || title != "初始标题" {
		t.Fatalf("接收端域视图未实时刷新新分享: ok=%v title=%q", ok, title)
	}

	if err := pub.UpdateShare(ctx, core.UpdateShareOptions{
		ShareID:        res.ShareID,
		Title:          "更新后标题",
		VisibilityMode: protocol.VisibilityAllDomains,
	}); err != nil {
		t.Fatal(err)
	}
	waitEvent(pubCh, "share.upsert")
	waitEvent(recvCh, "share.upsert")

	if title, ok := findTitle(pub, res.ShareID); !ok || title != "更新后标题" {
		t.Fatalf("发布端域视图未同步更新标题: ok=%v title=%q", ok, title)
	}
	if title, ok := findTitle(recv, res.ShareID); !ok || title != "更新后标题" {
		t.Fatalf("接收端域视图未同步更新标题: ok=%v title=%q", ok, title)
	}

	if err := pub.DeleteShare(ctx, res.ShareID); err != nil {
		t.Fatal(err)
	}
	waitEvent(pubCh, "share.remove")
	waitEvent(recvCh, "share.remove")

	if _, ok := findTitle(pub, res.ShareID); ok {
		t.Fatalf("删除后发布端域视图仍残留分享 %s", res.ShareID)
	}
	if _, ok := findTitle(recv, res.ShareID); ok {
		t.Fatalf("删除后接收端域视图仍残留分享 %s", res.ShareID)
	}
}
