package core

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/iGwkang/multi-share/internal/crypto"
	"github.com/iGwkang/multi-share/internal/storage/clientdb"
	"github.com/iGwkang/multi-share/internal/transport/direct"
	"github.com/iGwkang/multi-share/internal/transport/lan"
	trelay "github.com/iGwkang/multi-share/internal/transport/relay"
	"github.com/iGwkang/multi-share/internal/transport/transfer"
	"github.com/iGwkang/multi-share/internal/transport/webrtc"
	"github.com/iGwkang/multi-share/pkg/protocol"
)

const Version = "1.0.0-rc2"

// 默认内置服务端（首次初始化节点身份时自动写入一次；支持编译期 -ldflags -X 覆盖，
// 或通过 Options.DisableDefaultServer / 环境变量 MSHARE_DISABLE_DEFAULT_SERVER=1 禁用）。
var (
	DefaultServerURL  = "https://mshare.gwkang.dpdns.org:8443"
	DefaultServerName = "默认服务"
)

func isDefaultServerDisabledByEnv() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("MSHARE_DISABLE_DEFAULT_SERVER"))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// Options 控制 Engine 的初始化选项。
type Options struct {
	DataDir              string
	Nickname             string
	Platform             string
	DisableLAN           bool
	DisableP2P           bool          // 供集成测试模拟 P2P 失败以验证中转与报错分支
	DisableDefaultServer bool          // 跳过首次初始化时写入默认内置服务端（供隔离测试使用）
	LANDiscovery         lan.Discovery // 可选：自定义 mDNS 发现器（为空时默认使用 ZeroconfDiscovery）
}

// LANPeerView 描述扫描到的局域网对端设备。
type LANPeerView struct {
	Mode          string `json:"mode"` // domain | lan-open
	Host          string `json:"host"`
	Port          int    `json:"port"`
	Nickname      string `json:"nickname,omitempty"`
	MatchedDomain bool   `json:"matched_domain"`
}

// UpdateShareOptions 为编辑既有分享的参数。
type UpdateShareOptions struct {
	ShareID              string    `json:"share_id"`
	Title                string    `json:"title"`
	VisibilityMode       string    `json:"visibility_mode"`
	Domains              []string  `json:"domains,omitempty"`
	ServerIDs            *[]string `json:"server_ids,omitempty"` // 非 nil 时按该列表同步目标服务端集合
	Passcode             *string   `json:"passcode,omitempty"`
	RequireDomainAuth    bool      `json:"require_domain_auth"`
	AuthDomainName       string    `json:"auth_domain_name,omitempty"`
	MaxDownloads         *int      `json:"max_downloads,omitempty"`
	PublicProfileVisible bool      `json:"public_profile_visible"`
}

// RemoveServerOptions 控制移除服务端时对仅关联该服务端的本地分享的处理策略。
type RemoveServerOptions struct {
	DeleteOrphanShares bool `json:"delete_orphan_shares"`
}

// RepublishShareOptions 为将既有本地分享重新发布到指定服务端与可见范围的参数。
type RepublishShareOptions struct {
	ShareID        string   `json:"share_id"`
	VisibilityMode string   `json:"visibility_mode,omitempty"`
	Domains        []string `json:"domains,omitempty"`
	ServerIDs      []string `json:"server_ids,omitempty"`
	TTLPreset      string   `json:"ttl_preset,omitempty"`
}

// BatchRepublishOptions 为批量重新发布多条本地分享的参数。
type BatchRepublishOptions struct {
	ShareIDs       []string `json:"share_ids"`
	VisibilityMode string   `json:"visibility_mode,omitempty"`
	Domains        []string `json:"domains,omitempty"`
	ServerIDs      []string `json:"server_ids,omitempty"`
	TTLPreset      string   `json:"ttl_preset,omitempty"`
}

// BatchRepublishItemResult 记录批量重新发布中单条分享的结果。
type BatchRepublishItemResult struct {
	ShareID  string              `json:"share_id"`
	Title    string              `json:"title"`
	OK       bool                `json:"ok"`
	URLs     []protocol.ShareURL `json:"urls,omitempty"`
	Warnings []string            `json:"warnings,omitempty"`
	Error    string              `json:"error,omitempty"`
}

// BatchRepublishResult 汇总批量重新发布的整体统计与逐项结果。
type BatchRepublishResult struct {
	Succeeded int                        `json:"succeeded"`
	Failed    int                        `json:"failed"`
	Results   []BatchRepublishItemResult `json:"results"`
}

// Event 为向 GUI SSE 或 CLI 推送的内部实时事件。
type Event struct {
	Type string `json:"type"`
	TS   int64  `json:"ts"`
	Data any    `json:"data"`
}

// PublishOptions 为创建分享的完整参数。
type PublishOptions struct {
	Kind                 string   `json:"kind"` // file | multi_file | folder | text
	Paths                []string `json:"paths,omitempty"`
	Text                 string   `json:"text,omitempty"`
	Title                string   `json:"title,omitempty"`
	TTLPreset            string   `json:"ttl_preset"` // 1d | 3d | 7d | 30d | never
	VisibilityMode       string   `json:"visibility_mode"`
	Domains              []string `json:"domains,omitempty"`   // selected_domains 时填写，支持 "domain" 或 "serverID::domain"
	ServerIDs            []string `json:"server_ids,omitempty"` // link_only 时可选限定服务端
	E2EE                 bool     `json:"e2ee"`
	Passcode             string   `json:"passcode,omitempty"`
	RequireDomainAuth    bool     `json:"require_domain_auth"`
	AuthDomainName       string   `json:"auth_domain_name,omitempty"`
	MaxDownloads         *int     `json:"max_downloads,omitempty"`
	PublicProfileVisible bool     `json:"public_profile_visible"`
}

// PublishResult 为发布后的本地分享信息与多服务端 URL 列表。
type PublishResult struct {
	ShareID    string              `json:"share_id"`
	Title      string              `json:"title"`
	Kind       string              `json:"kind"`
	TotalSize  int64               `json:"total_size"`
	TextCached bool                `json:"text_cached"`
	URLs       []protocol.ShareURL `json:"urls"`
	Warnings   []string            `json:"warnings,omitempty"`
}

// LinkInspection 为 InspectLink 的预览结果。
type LinkInspection struct {
	RawURL            string                    `json:"raw_url"`
	ServerBaseURL     string                    `json:"server_base_url"`
	ShareToken        string                    `json:"share_token"`
	HasHashKey        bool                      `json:"has_hash_key"`
	Meta              *protocol.PublicShareResp `json:"meta,omitempty"`
	DecryptedName     string                    `json:"decrypted_name,omitempty"`
	DecryptedManifest *protocol.Manifest        `json:"decrypted_manifest,omitempty"`
	CachedTextPreview string                    `json:"cached_text_preview,omitempty"`
	EstimatedPath     string                    `json:"estimated_path"` // lan | webrtc | relay | text_cache | unavailable
}

type activeTransfer struct {
	cancel    context.CancelFunc
	paused    atomic.Bool
	cancelled atomic.Bool
	speedBps  atomic.Int64
}

// Engine 为 GUI（受管子进程/gomobile）与独立 CLI 共用的核心引擎。
type Engine struct {
	dataDir      string
	platform     string
	nickname     string
	nodeID       string
	profileToken string
	pub          ed25519.PublicKey
	priv         ed25519.PrivateKey
	keyBox       *crypto.LocalKeyBox
	db           *clientdb.DB

	disableLAN   bool
	disableP2P   bool
	lanDiscovery lan.Discovery

	mu                sync.RWMutex
	servers           map[string]*ServerConn
	rtcPeers          map[string]*webrtc.PeerConn // sessionID -> PeerConn
	activeTransfers   map[string]*activeTransfer  // taskID -> runtime controller
	savedDownloadOpts map[string]DownloadLinkOptions
	listeners         []chan Event
	lanSrv            *lan.Server
	directSrv         *direct.Server
	directShareSC     map[string]*ServerConn // shareID -> 签发直连令牌的 ServerConn（用于 MaxDownloads 预扣）
	lanOpen           bool
	lanPin            string
	ctx               context.Context
	cancel            context.CancelFunc
}

type sourceFileMeta struct {
	Path  string `json:"path"`
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"`
}

// New 打开数据目录并初始化/加载节点身份（GUI 与 CLI 使用各自独立目录，互不干扰）。
func New(opts Options) (*Engine, error) {
	if opts.DataDir == "" {
		return nil, errors.New("dataDir 不能为空")
	}
	kb, err := crypto.OpenOrCreateLocalKeyBox(opts.DataDir)
	if err != nil {
		return nil, err
	}
	db, err := clientdb.Open(filepath.Join(opts.DataDir, "client.db"))
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	idRec, err := db.GetIdentity(ctx)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	var pub ed25519.PublicKey
	var priv ed25519.PrivateKey
	var nodeID, profileToken, nick string
	if idRec == nil {
		pub, priv, nodeID, err = crypto.GenerateIdentity()
		if err != nil {
			_ = db.Close()
			return nil, err
		}
		profileToken, err = crypto.RandomToken(18)
		if err != nil {
			_ = db.Close()
			return nil, err
		}
		nick = opts.Nickname
		if nick == "" {
			if hn, e := os.Hostname(); e == nil && hn != "" {
				nick = hn
			} else {
				nick = "device-" + nodeID[:6]
			}
		}
		privEnc, err := kb.Seal(priv)
		if err != nil {
			_ = db.Close()
			return nil, err
		}
		if err := db.SaveIdentity(ctx, &clientdb.IdentityRecord{
			NodeID:             nodeID,
			PublicKey:          base64.RawURLEncoding.EncodeToString(pub),
			PrivateKeyEnc:      privEnc,
			Nickname:           nick,
			PublicProfileToken: profileToken,
			CreatedAt:          time.Now().UnixMilli(),
		}); err != nil {
			_ = db.Close()
			return nil, err
		}
		if !opts.DisableDefaultServer && !isDefaultServerDisabledByEnv() {
			if rawDef := strings.TrimSpace(DefaultServerURL); rawDef != "" {
				if origin, normErr := crypto.CanonicalServerOrigin(rawDef); normErr == nil {
					srvName := strings.TrimSpace(DefaultServerName)
					if srvName == "" {
						if u, uErr := url.Parse(origin); uErr == nil {
							srvName = u.Host
						}
					}
					_ = db.SaveServer(ctx, &clientdb.ServerRecord{
						ServerID:         newID(),
						Name:             srvName,
						BaseURL:          origin,
						Enabled:          true,
						CapabilitiesJSON: "{}",
						CreatedAt:        time.Now().UnixMilli(),
					})
				}
			}
		}
	} else {
		pb, _ := base64.RawURLEncoding.DecodeString(idRec.PublicKey)
		pub = ed25519.PublicKey(pb)
		privRaw, err := kb.Open(idRec.PrivateKeyEnc)
		if err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("解密本地私钥失败: %w", err)
		}
		priv = ed25519.PrivateKey(privRaw)
		nodeID = idRec.NodeID
		profileToken = idRec.PublicProfileToken
		nick = idRec.Nickname
		if opts.Nickname != "" && opts.Nickname != nick {
			nick = opts.Nickname
			idRec.Nickname = nick
			_ = db.SaveIdentity(ctx, idRec)
		}
	}
	platform := opts.Platform
	if platform == "" {
		platform = runtime.GOOS + "/" + runtime.GOARCH
	}
	disc := opts.LANDiscovery
	if disc == nil {
		disc = lan.ZeroconfDiscovery{}
	}
	engCtx, cancel := context.WithCancel(context.Background())
	e := &Engine{
		dataDir:           opts.DataDir,
		platform:          platform,
		nickname:          nick,
		nodeID:            nodeID,
		profileToken:      profileToken,
		pub:               pub,
		priv:              priv,
		keyBox:            kb,
		db:                db,
		disableLAN:        opts.DisableLAN,
		disableP2P:        opts.DisableP2P,
		lanDiscovery:      disc,
		servers:           make(map[string]*ServerConn),
		rtcPeers:          make(map[string]*webrtc.PeerConn),
		directShareSC:     make(map[string]*ServerConn),
		activeTransfers:   make(map[string]*activeTransfer),
		savedDownloadOpts: make(map[string]DownloadLinkOptions),
		ctx:               engCtx,
		cancel:            cancel,
	}
	return e, nil
}

func (e *Engine) NodeID() string             { return e.nodeID }
func (e *Engine) PublicProfileToken() string { return e.profileToken }
func (e *Engine) Nickname() string           { return e.nickname }
func (e *Engine) DB() *clientdb.DB           { return e.db }

// SetNickname 更新设备昵称并持久化至本地 SQLite。
func (e *Engine) SetNickname(ctx context.Context, nick string) error {
	nick = strings.TrimSpace(nick)
	if nick == "" {
		return protocol.NewError(protocol.ErrBadRequest, "设备昵称不能为空")
	}
	idRec, err := e.db.GetIdentity(ctx)
	if err != nil || idRec == nil {
		return err
	}
	idRec.Nickname = nick
	if err := e.db.SaveIdentity(ctx, idRec); err != nil {
		return err
	}
	e.mu.Lock()
	e.nickname = nick
	e.mu.Unlock()
	e.emit("settings.updated", map[string]any{"nickname": nick})
	return nil
}

// Subscribe 订阅实时事件通道（供 SSE / TUI）。
func (e *Engine) Subscribe() chan Event {
	ch := make(chan Event, 64)
	e.mu.Lock()
	e.listeners = append(e.listeners, ch)
	e.mu.Unlock()
	return ch
}

// Unsubscribe 取消事件订阅。
func (e *Engine) Unsubscribe(ch chan Event) {
	e.mu.Lock()
	for i, c := range e.listeners {
		if c == ch {
			e.listeners = append(e.listeners[:i], e.listeners[i+1:]...)
			close(c)
			break
		}
	}
	e.mu.Unlock()
}

func (e *Engine) emit(typ string, data any) {
	evt := Event{Type: typ, TS: time.Now().UnixMilli(), Data: data}
	e.mu.RLock()
	subs := make([]chan Event, len(e.listeners))
	copy(subs, e.listeners)
	e.mu.RUnlock()
	for _, ch := range subs {
		select {
		case ch <- evt:
		default:
		}
	}
}

// Start 加载已保存的服务端并启动重连循环与默认 LAN 匿名加速服务。
func (e *Engine) Start() error {
	srvs, err := e.db.ListServers(e.ctx)
	if err != nil {
		return err
	}
	for _, s := range srvs {
		if !s.Enabled {
			continue
		}
		sc := e.buildServerConn(s)
		e.mu.Lock()
		e.servers[s.ServerID] = sc
		e.mu.Unlock()
		sc.Start(e.ctx)
	}
	if !e.disableLAN {
		_ = e.restartLANServer(false, "", false)
	}
	if !e.disableP2P {
		if ds, err := direct.StartServer(e.nodeID, e.pub, e.priv, func(shareID string, fc *direct.DirectTCPFrameConn) {
			e.mu.RLock()
			sc := e.directShareSC[shareID]
			e.mu.RUnlock()
			provider, _, _, _, perr := e.buildProvider(sc, shareID)
			if perr != nil {
				_ = fc.Close()
				return
			}
			_ = transfer.ServeFrameConn(fc, provider)
		}); err == nil {
			e.mu.Lock()
			e.directSrv = ds
			e.mu.Unlock()
		}
	}
	return nil
}

// Close 优雅退出全部连接、LAN/直连服务与数据库。
func (e *Engine) Close() error {
	e.cancel()
	e.mu.Lock()
	srvs := make([]*ServerConn, 0, len(e.servers))
	for _, sc := range e.servers {
		srvs = append(srvs, sc)
	}
	ls := e.lanSrv
	e.lanSrv = nil
	ds := e.directSrv
	e.directSrv = nil
	e.mu.Unlock()
	for _, sc := range srvs {
		sc.Stop()
	}
	if ls != nil {
		_ = ls.Close()
	}
	if ds != nil {
		_ = ds.Close()
	}
	return e.db.Close()
}

func (e *Engine) buildServerConn(rec clientdb.ServerRecord) *ServerConn {
	tok := ""
	if len(rec.ServerTokenEnc) > 0 {
		if b, err := e.keyBox.Open(rec.ServerTokenEnc); err == nil {
			tok = string(b)
		}
	}
	var caps protocol.ServerCapabilities
	_ = json.Unmarshal([]byte(rec.CapabilitiesJSON), &caps)
	origin, _ := crypto.CanonicalServerOrigin(rec.BaseURL)
	return &ServerConn{
		engine:        e,
		serverID:      rec.ServerID,
		name:          rec.Name,
		baseURL:       strings.TrimRight(rec.BaseURL, "/"),
		serverTok:     tok,
		origin:        origin,
		caps:          caps,
		pending:       make(map[string]chan *protocol.Envelope),
		joinedDomains: make(map[string]*domainRuntime),
	}
}

// AddServer 添加服务端并立即建立控制面连接。
func (e *Engine) AddServer(ctx context.Context, rawURL, name, token string) (*clientdb.ServerRecord, error) {
	origin, err := crypto.CanonicalServerOrigin(rawURL)
	if err != nil {
		return nil, err
	}
	if name == "" {
		u, _ := url.Parse(origin)
		name = u.Host
	}
	var tokEnc []byte
	if token != "" {
		tokEnc, err = e.keyBox.Seal([]byte(token))
		if err != nil {
			return nil, err
		}
	}
	rec := &clientdb.ServerRecord{
		ServerID:         newID(),
		Name:             name,
		BaseURL:          origin,
		ServerTokenEnc:   tokEnc,
		Enabled:          true,
		CapabilitiesJSON: "{}",
		CreatedAt:        time.Now().UnixMilli(),
	}
	if err := e.db.SaveServer(ctx, rec); err != nil {
		return nil, err
	}
	sc := e.buildServerConn(*rec)
	e.mu.Lock()
	e.servers[rec.ServerID] = sc
	e.mu.Unlock()
	sc.Start(e.ctx)
	return rec, nil
}

// RemoveServer 断开并删除服务端（默认保留本地分享记录以便迁移到新服务端）。
func (e *Engine) RemoveServer(ctx context.Context, idOrName string) error {
	return e.RemoveServerWithOptions(ctx, idOrName, RemoveServerOptions{})
}

// RemoveServerWithOptions 断开并删除服务端，可选同步清理仅关联该服务端的本地分享记录。
func (e *Engine) RemoveServerWithOptions(ctx context.Context, idOrName string, opts RemoveServerOptions) error {
	var matched []*ServerConn
	matchedIDs := make(map[string]bool)
	e.mu.Lock()
	for id, sc := range e.servers {
		if id == idOrName || sc.name == idOrName {
			matched = append(matched, sc)
			matchedIDs[id] = true
			delete(e.servers, id)
		}
	}
	e.mu.Unlock()

	if opts.DeleteOrphanShares {
		// 补充查询数据库，兼容离线或尚未载入内存的服务端记录
		if servers, err := e.db.ListServers(ctx); err == nil {
			for _, s := range servers {
				if s.ServerID == idOrName || s.Name == idOrName {
					matchedIDs[s.ServerID] = true
				}
			}
		}
		scByID := make(map[string]*ServerConn, len(matched))
		for _, sc := range matched {
			scByID[sc.serverID] = sc
		}
		for sid := range matchedIDs {
			orphanIDs, err := e.db.ListShareIDsOnlyOnServer(ctx, sid)
			if err != nil {
				continue
			}
			sc := scByID[sid]
			if sc != nil && sc.IsConnected() {
				for _, shareID := range orphanIDs {
					delCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
					_, _ = sc.Call(delCtx, protocol.MsgShareDelete, protocol.ShareDeleteReq{ShareID: shareID})
					cancel()
				}
			}
			for _, shareID := range orphanIDs {
				_ = e.db.DeleteLocalShare(ctx, shareID)
			}
		}
	}

	for _, sc := range matched {
		sc.Stop()
	}
	if err := e.db.DeleteServer(ctx, idOrName); err != nil {
		return err
	}
	e.emit("server.removed", map[string]any{"server": idOrName, "delete_orphan_shares": opts.DeleteOrphanShares})
	return nil
}

// ResolveServer 根据 ID 或别名查找在线连接；为空时返回唯一/首个已连服务端。
func (e *Engine) ResolveServer(idOrName string) (*ServerConn, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if idOrName == "" {
		for _, sc := range e.servers {
			return sc, nil
		}
		return nil, errors.New("尚未添加任何服务端")
	}
	for id, sc := range e.servers {
		if id == idOrName || sc.name == idOrName || sc.baseURL == strings.TrimRight(idOrName, "/") {
			return sc, nil
		}
	}
	return nil, fmt.Errorf("未找到服务端: %s", idOrName)
}

// ServerStatusView 汇总单个服务端状态。
type ServerStatusView struct {
	ServerID     string                      `json:"server_id"`
	Name         string                      `json:"name"`
	BaseURL      string                      `json:"base_url"`
	Connected    bool                        `json:"connected"`
	Capabilities protocol.ServerCapabilities `json:"capabilities"`
	Domains      []string                    `json:"domains"`
}

func (e *Engine) ListServerStatuses() []ServerStatusView {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make([]ServerStatusView, 0, len(e.servers))
	for _, sc := range e.servers {
		sc.mu.RLock()
		ds := make([]string, 0, len(sc.joinedDomains))
		for dn := range sc.joinedDomains {
			ds = append(ds, dn)
		}
		out = append(out, ServerStatusView{
			ServerID:     sc.serverID,
			Name:         sc.name,
			BaseURL:      sc.baseURL,
			Connected:    sc.IsConnected(),
			Capabilities: sc.caps,
			Domains:      ds,
		})
		sc.mu.RUnlock()
	}
	return out
}

// WaitServerConnected 辅助方法：等待指定服务端完成首次握手。
func (e *Engine) WaitServerConnected(ctx context.Context, serverID string) error {
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	t := time.NewTicker(50 * time.Millisecond)
	defer t.Stop()
	for {
		e.mu.RLock()
		sc := e.servers[serverID]
		e.mu.RUnlock()
		if sc != nil && sc.IsConnected() {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return protocol.NewError(protocol.ErrPublisherOffline, "连接服务端超时")
		case <-t.C:
		}
	}
}

func (e *Engine) onServerReconnected(ctx context.Context, sc *ServerConn) {
	// 1. 自动重放已保存域
	jds, _ := e.db.ListJoinedDomains(ctx, sc.serverID)
	for _, jd := range jds {
		if !jd.AutoJoin {
			continue
		}
		var ak, ek []byte
		if len(jd.AuthKeyEnc) > 0 {
			ak, _ = e.keyBox.Open(jd.AuthKeyEnc)
		}
		if len(jd.E2EEKeyEnc) > 0 {
			ek, _ = e.keyBox.Open(jd.E2EEKeyEnc)
		}
		_, _ = e.sendDomainJoin(ctx, sc, jd.DomainName, jd.HasPassword, ak, ek)
	}
	// 2. 执行两阶段 share.sync 对账
	_ = e.syncSharesForServer(ctx, sc)
}

func (e *Engine) sendDomainJoin(ctx context.Context, sc *ServerConn, domainName string, hasPwd bool, authKey, e2eeKey []byte) (*protocol.DomainJoinResp, error) {
	authB64 := ""
	if hasPwd {
		authB64 = base64.RawURLEncoding.EncodeToString(authKey)
	}
	env, err := sc.Call(ctx, protocol.MsgDomainJoin, protocol.DomainJoinReq{
		DomainName:    domainName,
		HasPassword:   hasPwd,
		DomainAuthKey: authB64,
	})
	if err != nil {
		return nil, err
	}
	var resp protocol.DomainJoinResp
	if err := json.Unmarshal(env.Payload, &resp); err != nil {
		return nil, err
	}
	dr := &domainRuntime{
		domainName:  resp.DomainName,
		hasPassword: resp.HasPassword,
		authKey:     authKey,
		e2eeKey:     e2eeKey,
		peers:       make(map[string]protocol.PeerInfo),
		shares:      make(map[string]protocol.DomainShareView),
	}
	for _, p := range resp.Peers {
		dr.peers[p.NodeID] = p
	}
	for _, sh := range resp.Shares {
		dr.shares[sh.ShareID] = sh
	}
	sc.mu.Lock()
	sc.joinedDomains[resp.DomainName] = dr
	sc.mu.Unlock()
	e.emit("domain.joined", map[string]any{"server_id": sc.serverID, "domain_name": resp.DomainName})
	return &resp, nil
}

// JoinDomain 加入或首次创建域（password 为空表示无密码域）。
func (e *Engine) JoinDomain(ctx context.Context, serverRef, rawDomain, password string) (*protocol.DomainJoinResp, error) {
	sc, err := e.ResolveServer(serverRef)
	if err != nil {
		return nil, err
	}
	name, err := protocol.NormalizeAndValidateDomain(rawDomain)
	if err != nil {
		return nil, err
	}
	hasPwd := password != ""
	var ak, ek []byte
	if hasPwd {
		ak, ek, err = crypto.DeriveDomainKeys(sc.CanonicalOrigin(), name, password)
		if err != nil {
			return nil, err
		}
	}
	resp, err := e.sendDomainJoin(ctx, sc, name, hasPwd, ak, ek)
	if err != nil {
		return nil, err
	}
	var akEnc, ekEnc []byte
	if hasPwd {
		akEnc, _ = e.keyBox.Seal(ak)
		ekEnc, _ = e.keyBox.Seal(ek)
	}
	now := time.Now().UnixMilli()
	_ = e.db.SaveJoinedDomain(ctx, &clientdb.JoinedDomainRecord{
		ServerID:     sc.serverID,
		DomainName:   name,
		HasPassword:  hasPwd,
		AuthKeyEnc:   akEnc,
		E2EEKeyEnc:   ekEnc,
		AutoJoin:     true,
		LastJoinedAt: &now,
	})
	// 加域后同步更新该服务端上所有 all_domains 活跃分享
	e.syncAllDomainsSharesOnServer(ctx, sc)
	if !e.disableLAN && !e.lanOpen {
		_ = e.restartLANServer(false, "", false)
	}
	return resp, nil
}

// LeaveDomain 退出域并更新该服务端上相关分享的绑定集合与本地目标记录。
func (e *Engine) LeaveDomain(ctx context.Context, serverRef, domainName string) error {
	sc, err := e.ResolveServer(serverRef)
	if err != nil {
		return err
	}
	if sc.IsConnected() {
		_, _ = sc.Call(ctx, protocol.MsgDomainLeave, protocol.DomainLeaveReq{DomainName: domainName})
	}
	sc.mu.Lock()
	delete(sc.joinedDomains, domainName)
	sc.mu.Unlock()
	if err := e.db.DeleteJoinedDomain(ctx, sc.serverID, domainName); err != nil {
		return err
	}
	e.syncAllDomainsSharesOnServer(ctx, sc)
	e.cleanupLeftDomainSelectedShares(ctx, sc, domainName)
	e.emit("domain.left", map[string]any{"server_id": sc.serverID, "domain_name": domainName})
	return nil
}

// DomainView 用于 CLI/TUI/GUI 展示已加入域及其在线节点与可见分享。
type DomainView struct {
	ServerID    string                     `json:"server_id"`
	ServerName  string                     `json:"server_name"`
	DomainName  string                     `json:"domain_name"`
	HasPassword bool                       `json:"has_password"`
	Peers       []protocol.PeerInfo        `json:"peers"`
	Shares      []protocol.DomainShareView `json:"shares"`
}

func (e *Engine) ListDomainViews() []DomainView {
	e.mu.RLock()
	defer e.mu.RUnlock()
	var out []DomainView
	for _, sc := range e.servers {
		sc.mu.RLock()
		for _, dr := range sc.joinedDomains {
			peers := make([]protocol.PeerInfo, 0, len(dr.peers))
			for _, p := range dr.peers {
				peers = append(peers, p)
			}
			shares := make([]protocol.DomainShareView, 0, len(dr.shares))
			for _, s := range dr.shares {
				// 域内 E2EE 分享自动用本域 domain_e2ee_key 解包并还原明文标题
				if s.E2EEEnabled && s.Title == "" && len(dr.e2eeKey) == 32 && s.WrappedKey != "" {
					if ck, err := crypto.UnwrapDomainKey(dr.e2eeKey, s.WrappedKey, s.ShareID, dr.domainName); err == nil {
						var wrap protocol.EncryptedManifestWrapper
						if json.Unmarshal([]byte(s.ManifestJSON), &wrap) == nil && wrap.Enc != "" {
							if m, err := crypto.DecryptManifest(ck, s.ShareID, wrap.Enc); err == nil && m.Title != "" {
								s.Title = m.Title
							}
						}
					}
				}
				shares = append(shares, s)
			}
			out = append(out, DomainView{
				ServerID:    sc.serverID,
				ServerName:  sc.name,
				DomainName:  dr.domainName,
				HasPassword: dr.hasPassword,
				Peers:       peers,
				Shares:      shares,
			})
		}
		sc.mu.RUnlock()
	}
	return out
}

// syncAllDomainsSharesOnServer 在加域/退域后自动更新该服务端上已绑定的 all_domains 活跃分享。
// 为防止把已删除/私有服务端上的本地孤儿分享静默泄露到全新服务端，仅同步已绑定当前 server_id 的分享。
func (e *Engine) syncAllDomainsSharesOnServer(ctx context.Context, sc *ServerConn) {
	shares, err := e.db.ListLocalShares(ctx, "active")
	if err != nil {
		return
	}
	for i := range shares {
		sh := shares[i]
		if sh.VisibilityMode != protocol.VisibilityAllDomains {
			continue
		}
		targets, _ := e.db.ListShareTargets(ctx, sh.ShareID)
		boundOnServer := false
		for _, t := range targets {
			if t.ServerID == sc.serverID {
				boundOnServer = true
				break
			}
		}
		if !boundOnServer {
			continue
		}

		domains, wrappedKeys, warnings := e.collectServerDomains(sc, sh.ShareID, sh.E2EEEnabled, sh.E2EEKeyEnc)
		for _, w := range warnings {
			e.emit("share.warning", map[string]any{"share_id": sh.ShareID, "message": w})
		}
		if len(domains) == 0 {
			// 该服务端上已无可用域：撤回远端条目并清理本地目标，避免残留假 URL
			if sc.IsConnected() {
				_, _ = sc.Call(ctx, protocol.MsgShareDelete, protocol.ShareDeleteReq{ShareID: sh.ShareID})
			}
			_ = e.db.DeleteShareTargetsByServer(ctx, sh.ShareID, sc.serverID)
			continue
		}
		if !sc.IsConnected() {
			continue
		}

		var passcodePtr *string
		if len(sh.PasscodeEnc) > 0 {
			if p, err := e.keyBox.Open(sh.PasscodeEnc); err == nil {
				ps := string(p)
				passcodePtr = &ps
			}
		}
		reqTitle := sh.Title
		var contentKey []byte
		if sh.E2EEEnabled {
			reqTitle = ""
			if len(sh.E2EEKeyEnc) > 0 {
				contentKey, _ = e.keyBox.Open(sh.E2EEKeyEnc)
			}
		}
		nowMs := time.Now().UnixMilli()
		env, err := sc.Call(ctx, protocol.MsgShareUpdate, protocol.ShareUpdateReq{
			ShareID:              sh.ShareID,
			Title:                reqTitle,
			VisibilityMode:       sh.VisibilityMode,
			Domains:              domains,
			DomainWrappedKeys:    wrappedKeys,
			PublicProfileVisible: sh.PublicProfileVisible,
			Passcode:             passcodePtr,
			RequireDomainAuth:    sh.RequireDomainAuth,
			AuthDomainName:       sh.AuthDomainName,
			MaxDownloads:         sh.MaxDownloads,
			UpdatedAt:            nowMs,
		})
		if err != nil {
			var pe *protocol.ProtocolError
			if errors.As(err, &pe) && pe.Code == protocol.ErrShareNotFound {
				_, _, _ = e.publishRecordToServer(ctx, sc, &sh, domains)
			}
			continue
		}
		var resp protocol.SharePublishResp
		if json.Unmarshal(env.Payload, &resp) == nil && resp.ShareBaseURL != "" {
			fullURL := resp.ShareBaseURL
			if sh.E2EEEnabled && len(contentKey) == 32 {
				fullURL = fullURL + "#k=" + base64.RawURLEncoding.EncodeToString(contentKey)
			}
			_ = e.db.DeleteShareTargetsByServer(ctx, sh.ShareID, sc.serverID)
			for _, dn := range domains {
				_ = e.db.SaveShareTarget(ctx, &clientdb.ShareTargetRecord{
					ShareID: sh.ShareID, ServerID: sc.serverID, DomainName: dn,
					ShareToken: resp.ShareToken, ShareBaseURL: resp.ShareBaseURL, ShareURL: fullURL,
					SyncState: "synced", UpdatedAt: nowMs,
				})
			}
		}
	}
}

// cleanupLeftDomainSelectedShares 退出指定域后，同步清理 selected_domains 分享在该域的失效目标。
func (e *Engine) cleanupLeftDomainSelectedShares(ctx context.Context, sc *ServerConn, leftDomain string) {
	shares, err := e.db.ListLocalShares(ctx, "active")
	if err != nil {
		return
	}
	for i := range shares {
		sh := shares[i]
		if sh.VisibilityMode != protocol.VisibilitySelectedDomains {
			continue
		}
		targets, _ := e.db.ListShareTargets(ctx, sh.ShareID)
		hadLeftDomain := false
		var remaining []string
		for _, t := range targets {
			if t.ServerID != sc.serverID {
				continue
			}
			if t.DomainName == leftDomain {
				hadLeftDomain = true
			} else if t.DomainName != "" {
				remaining = append(remaining, t.DomainName)
			}
		}
		if !hadLeftDomain {
			continue
		}
		_ = e.db.DeleteShareTarget(ctx, sh.ShareID, sc.serverID, leftDomain)
		if !sc.IsConnected() {
			continue
		}
		if len(remaining) == 0 {
			_, _ = sc.Call(ctx, protocol.MsgShareDelete, protocol.ShareDeleteReq{ShareID: sh.ShareID})
			continue
		}
		var contentKey []byte
		if sh.E2EEEnabled && len(sh.E2EEKeyEnc) > 0 {
			contentKey, _ = e.keyBox.Open(sh.E2EEKeyEnc)
		}
		wrapped := make(map[string]string)
		hasPwdDomain := false
		sc.mu.RLock()
		for _, dn := range remaining {
			dr := sc.joinedDomains[dn]
			if dr == nil {
				continue
			}
			if dr.hasPassword {
				hasPwdDomain = true
			}
			if sh.E2EEEnabled && len(contentKey) == 32 && len(dr.e2eeKey) == 32 {
				if wk, err := crypto.WrapDomainKey(dr.e2eeKey, contentKey, sh.ShareID, dn); err == nil {
					wrapped[dn] = wk
				}
			}
		}
		sc.mu.RUnlock()
		reqDomainAuth := sh.RequireDomainAuth && hasPwdDomain
		authDomainName := sh.AuthDomainName
		if !reqDomainAuth || authDomainName == leftDomain {
			authDomainName = ""
		}
		reqTitle := sh.Title
		if sh.E2EEEnabled {
			reqTitle = ""
		}
		var passcodePtr *string
		if len(sh.PasscodeEnc) > 0 {
			if p, err := e.keyBox.Open(sh.PasscodeEnc); err == nil {
				ps := string(p)
				passcodePtr = &ps
			}
		}
		_, _ = sc.Call(ctx, protocol.MsgShareUpdate, protocol.ShareUpdateReq{
			ShareID:              sh.ShareID,
			Title:                reqTitle,
			VisibilityMode:       sh.VisibilityMode,
			Domains:              remaining,
			DomainWrappedKeys:    wrapped,
			PublicProfileVisible: sh.PublicProfileVisible,
			Passcode:             passcodePtr,
			RequireDomainAuth:    reqDomainAuth,
			AuthDomainName:       authDomainName,
			MaxDownloads:         sh.MaxDownloads,
			UpdatedAt:            time.Now().UnixMilli(),
		})
	}
}

func (e *Engine) collectServerDomains(sc *ServerConn, shareID string, e2ee bool, contentKeyEnc []byte) ([]string, map[string]string, []string) {
	var contentKey []byte
	if e2ee && len(contentKeyEnc) > 0 {
		contentKey, _ = e.keyBox.Open(contentKeyEnc)
	}
	var domains []string
	var warnings []string
	wrapped := make(map[string]string)
	sc.mu.RLock()
	for dn, dr := range sc.joinedDomains {
		if e2ee && !dr.hasPassword {
			warnings = append(warnings, fmt.Sprintf("域「%s」未设置密码，已自动跳过 E2EE 同步", dn))
			continue
		}
		domains = append(domains, dn)
		if e2ee && len(contentKey) == 32 && len(dr.e2eeKey) == 32 {
			if wk, err := crypto.WrapDomainKey(dr.e2eeKey, contentKey, shareID, dn); err == nil {
				wrapped[dn] = wk
			}
		}
	}
	sc.mu.RUnlock()
	return domains, wrapped, warnings
}

// syncSharesForServer 执行两阶段 share.sync 对账。
func (e *Engine) syncSharesForServer(ctx context.Context, sc *ServerConn) error {
	shares, err := e.db.ListLocalShares(ctx, "active")
	if err != nil {
		return err
	}
	items := make([]protocol.ShareSyncItem, 0, len(shares))
	byID := make(map[string]clientdb.LocalShareRecord, len(shares))
	for _, sh := range shares {
		byID[sh.ShareID] = sh
		targets, _ := e.db.ListShareTargets(ctx, sh.ShareID)
		bound := false
		var ds []string
		for _, t := range targets {
			if t.ServerID == sc.serverID {
				bound = true
				if t.DomainName != "" {
					ds = append(ds, t.DomainName)
				}
			}
		}
		if !bound {
			continue
		}
		items = append(items, protocol.ShareSyncItem{ShareID: sh.ShareID, UpdatedAt: sh.UpdatedAt, Domains: ds})
	}
	if len(items) == 0 {
		return nil
	}
	// 按 protocol.MaxSyncBatchSize（500 条）分批提交两阶段对账
	for start := 0; start < len(items); start += protocol.MaxSyncBatchSize {
		end := start + protocol.MaxSyncBatchSize
		if end > len(items) {
			end = len(items)
		}
		batch := items[start:end]
		env, err := sc.Call(ctx, protocol.MsgShareSync, protocol.ShareSyncReq{
			Items:  batch,
			Cursor: strconv.Itoa(start),
			Final:  end == len(items),
		})
		if err != nil {
			return err
		}
		var resp protocol.ShareSyncResp
		if err := json.Unmarshal(env.Payload, &resp); err != nil {
			return err
		}
		for _, id := range resp.MissingShareIDs {
			if sh, ok := byID[id]; ok {
				_, _, _ = e.publishRecordToServer(ctx, sc, &sh, nil)
			}
		}
		for _, id := range resp.OutdatedShareIDs {
			if sh, ok := byID[id]; ok {
				_, _, _ = e.publishRecordToServer(ctx, sc, &sh, nil)
			}
		}
		for _, id := range resp.ReviveShareIDs {
			if sh, ok := byID[id]; ok {
				_, _ = sc.Call(ctx, protocol.MsgShareRenew, protocol.ShareRenewReq{
					ShareID:   sh.ShareID,
					TTLPreset: sh.TTLPreset,
					ExpiresAt: sh.ExpiresAt,
					UpdatedAt: sh.UpdatedAt,
				})
			}
		}
	}
	return nil
}

// PublishShare 扫描本地内容并在多服务端批量发布生成 ShareURL。
func (e *Engine) PublishShare(ctx context.Context, opts PublishOptions) (*PublishResult, error) {
	if !protocol.ValidateKind(opts.Kind) {
		return nil, protocol.NewError(protocol.ErrBadRequest, "无效的分享类型")
	}
	if opts.VisibilityMode == "" {
		opts.VisibilityMode = protocol.VisibilityAllDomains
	}
	if !protocol.ValidateVisibility(opts.VisibilityMode) {
		return nil, protocol.NewError(protocol.ErrBadRequest, "无效的可见范围")
	}

	now := time.Now()
	nowMs := now.UnixMilli()
	shareID := newID()

	var sources []sourceFileMeta
	var manifest protocol.Manifest
	var totalSize int64
	var fileCount int
	var title string
	var plainSHA string
	var textPtr *string

	if opts.Kind == protocol.KindText {
		rawText := []byte(opts.Text)
		totalSize = int64(len(rawText))
		fileCount = 1
		plainSHA = crypto.SHA256Hex(rawText)
		t := opts.Title
		if t == "" {
			t = "文本分享"
		}
		title = t
		textStr := opts.Text
		textPtr = &textStr
		manifest = protocol.Manifest{
			Title:   title,
			SHA256:  plainSHA,
			Entries: []protocol.ManifestEntry{{Index: 0, Path: title + ".txt", Size: totalSize, Mime: "text/plain; charset=utf-8", SHA256: plainSHA}},
		}
	} else {
		var err error
		sources, manifest, totalSize, plainSHA, err = scanLocalPaths(opts.Paths)
		if err != nil {
			return nil, err
		}
		fileCount = len(sources)
		title = opts.Title
		if title == "" {
			if len(opts.Paths) == 1 {
				title = filepath.Base(opts.Paths[0])
			} else {
				title = fmt.Sprintf("%d 个文件", fileCount)
			}
		}
		manifest.Title = title
		if fileCount == 1 {
			manifest.SHA256 = plainSHA
		}
	}

	// 决定目标服务端
	targetServers := e.selectTargetServers(opts.ServerIDs)
	if len(targetServers) == 0 {
		return nil, errors.New("没有可用的已配置服务端")
	}

	// 提前执行跨端前置校验（无密域 E2EE 与个人主页谓词）
	for _, sc := range targetServers {
		if opts.VisibilityMode == protocol.VisibilityLinkOnly {
			if opts.PublicProfileVisible {
				return nil, protocol.NewError(protocol.ErrPublicProfileNotAllowed)
			}
			continue
		}
		domains := e.pickDomainsForServer(sc, opts)
		for _, dn := range domains {
			sc.mu.RLock()
			dr := sc.joinedDomains[dn]
			sc.mu.RUnlock()
			if dr == nil {
				return nil, protocol.NewError(protocol.ErrDomainNotJoined, "尚未加入域: "+dn)
			}
			if opts.E2EE && !dr.hasPassword {
				return nil, protocol.NewError(protocol.ErrE2EERequiresDomainPwd)
			}
			if opts.PublicProfileVisible && (opts.E2EE || opts.RequireDomainAuth || dr.hasPassword) {
				return nil, protocol.NewError(protocol.ErrPublicProfileNotAllowed)
			}
		}
	}

	var contentKey []byte
	var contentKeyEnc []byte
	var err error
	if opts.E2EE {
		contentKey, err = crypto.RandomBytes(32)
		if err != nil {
			return nil, err
		}
		contentKeyEnc, err = e.keyBox.Seal(contentKey)
		if err != nil {
			return nil, err
		}
	}
	var passcodeEnc []byte
	if opts.Passcode != "" {
		passcodeEnc, err = e.keyBox.Seal([]byte(opts.Passcode))
		if err != nil {
			return nil, err
		}
	}
	if opts.TTLPreset == "" {
		opts.TTLPreset = "7d"
	}
	expiresAt := protocol.ComputeExpiresAt(opts.TTLPreset, now)
	srcJSON, _ := json.Marshal(sources)
	manJSON, _ := json.Marshal(manifest)

	rec := &clientdb.LocalShareRecord{
		ShareID:              shareID,
		Kind:                 opts.Kind,
		Title:                title,
		SourcePathsJSON:      string(srcJSON),
		TextContent:          textPtr,
		TotalSize:            totalSize,
		FileCount:            fileCount,
		SHA256:               plainSHA,
		ManifestJSON:         string(manJSON),
		VisibilityMode:       opts.VisibilityMode,
		PublicProfileVisible: opts.PublicProfileVisible,
		E2EEEnabled:          opts.E2EE,
		E2EEKeyEnc:           contentKeyEnc,
		PasscodeEnc:          passcodeEnc,
		RequireDomainAuth:    opts.RequireDomainAuth,
		AuthDomainName:       opts.AuthDomainName,
		MaxDownloads:         opts.MaxDownloads,
		TTLPreset:            opts.TTLPreset,
		Status:               "active",
		CreatedAt:            nowMs,
		UpdatedAt:            nowMs,
		ExpiresAt:            expiresAt,
	}
	if err := e.db.SaveLocalShare(ctx, rec); err != nil {
		return nil, err
	}

	res := &PublishResult{
		ShareID:   shareID,
		Title:     title,
		Kind:      opts.Kind,
		TotalSize: totalSize,
	}
	for _, sc := range targetServers {
		var explicitDomains []string
		if opts.VisibilityMode == protocol.VisibilitySelectedDomains {
			explicitDomains = e.pickDomainsForServer(sc, opts)
		}
		su, cached, err := e.publishRecordToServer(ctx, sc, rec, explicitDomains)
		if err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("服务端「%s」发布失败: %v", sc.name, err))
			continue
		}
		if cached {
			res.TextCached = true
		}
		res.URLs = append(res.URLs, *su)
	}
	return res, nil
}

func (e *Engine) selectTargetServers(ids []string) []*ServerConn {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if len(ids) == 0 {
		out := make([]*ServerConn, 0, len(e.servers))
		for _, sc := range e.servers {
			out = append(out, sc)
		}
		return out
	}
	var out []*ServerConn
	for _, ref := range ids {
		for id, sc := range e.servers {
			if id == ref || sc.name == ref {
				out = append(out, sc)
				break
			}
		}
	}
	return out
}

func (e *Engine) pickDomainsForServer(sc *ServerConn, opts PublishOptions) []string {
	if opts.VisibilityMode == protocol.VisibilityAllDomains {
		sc.mu.RLock()
		defer sc.mu.RUnlock()
		out := make([]string, 0, len(sc.joinedDomains))
		for dn := range sc.joinedDomains {
			out = append(out, dn)
		}
		return out
	}
	var out []string
	for _, d := range opts.Domains {
		if strings.Contains(d, "::") {
			parts := strings.SplitN(d, "::", 2)
			if parts[0] == sc.serverID || parts[0] == sc.name {
				out = append(out, parts[1])
			}
		} else {
			sc.mu.RLock()
			_, ok := sc.joinedDomains[d]
			sc.mu.RUnlock()
			if ok {
				out = append(out, d)
			}
		}
	}
	return out
}

func (e *Engine) publishRecordToServer(ctx context.Context, sc *ServerConn, rec *clientdb.LocalShareRecord, explicitDomains []string) (*protocol.ShareURL, bool, error) {
	var manifest protocol.Manifest
	_ = json.Unmarshal([]byte(rec.ManifestJSON), &manifest)

	var contentKey []byte
	var encManifest string
	wrapped := make(map[string]string)
	var domains []string
	if rec.VisibilityMode != protocol.VisibilityLinkOnly {
		if len(explicitDomains) > 0 {
			domains = explicitDomains
		} else {
			sc.mu.RLock()
			for dn, dr := range sc.joinedDomains {
				if rec.E2EEEnabled && !dr.hasPassword {
					continue
				}
				domains = append(domains, dn)
			}
			sc.mu.RUnlock()
		}
	}

	if rec.E2EEEnabled {
		var err error
		contentKey, err = e.keyBox.Open(rec.E2EEKeyEnc)
		if err != nil {
			return nil, false, err
		}
		encManifest, err = crypto.EncryptManifest(contentKey, rec.ShareID, &manifest)
		if err != nil {
			return nil, false, err
		}
		sc.mu.RLock()
		for _, dn := range domains {
			dr := sc.joinedDomains[dn]
			if dr != nil && len(dr.e2eeKey) == 32 {
				wk, err := crypto.WrapDomainKey(dr.e2eeKey, contentKey, rec.ShareID, dn)
				if err == nil {
					wrapped[dn] = wk
				}
			}
		}
		sc.mu.RUnlock()
	}

	passcode := ""
	if len(rec.PasscodeEnc) > 0 {
		if b, err := e.keyBox.Open(rec.PasscodeEnc); err == nil {
			passcode = string(b)
		}
	}

	var tp *protocol.TextPayload
	if rec.Kind == protocol.KindText && rec.TextContent != nil && sc.Capabilities().TextCacheEnabled {
		plainBytes := []byte(*rec.TextContent)
		mimeType := "text/plain; charset=utf-8"
		isEnc := false
		if rec.E2EEEnabled {
			enc, err := crypto.EncryptText(contentKey, rec.ShareID, mimeType, plainBytes)
			if err != nil {
				return nil, false, err
			}
			plainBytes = enc
			isEnc = true
		}
		if sc.Capabilities().TextCacheMaxBytes == 0 || int64(len(plainBytes)) <= sc.Capabilities().TextCacheMaxBytes {
			tp = &protocol.TextPayload{
				ContentBase64: base64.StdEncoding.EncodeToString(plainBytes),
				MimeType:      mimeType,
				IsEncrypted:   isEnc,
			}
		}
	}

	req := protocol.SharePublishReq{
		ShareID:              rec.ShareID,
		Kind:                 rec.Kind,
		Title:                rec.Title,
		TotalSize:            rec.TotalSize,
		FileCount:            rec.FileCount,
		SHA256:               rec.SHA256,
		Manifest:             &manifest,
		VisibilityMode:       rec.VisibilityMode,
		Domains:              domains,
		PublicProfileVisible: rec.PublicProfileVisible,
		E2EEEnabled:          rec.E2EEEnabled,
		EncryptedManifest:    encManifest,
		DomainWrappedKeys:    wrapped,
		Passcode:             passcode,
		RequireDomainAuth:    rec.RequireDomainAuth,
		AuthDomainName:       rec.AuthDomainName,
		MaxDownloads:         rec.MaxDownloads,
		TTLPreset:            rec.TTLPreset,
		ExpiresAt:            rec.ExpiresAt,
		UpdatedAt:            rec.UpdatedAt,
		TextPayload:          tp,
	}
	if rec.E2EEEnabled {
		req.Title = ""
		req.SHA256 = ""
		req.Manifest = nil
	}
	env, err := sc.Call(ctx, protocol.MsgSharePublish, req)
	if err != nil {
		return nil, false, err
	}
	var resp protocol.SharePublishResp
	if err := json.Unmarshal(env.Payload, &resp); err != nil {
		return nil, false, err
	}
	fullURL := resp.ShareBaseURL
	if rec.E2EEEnabled && len(contentKey) == 32 {
		fullURL = fullURL + "#k=" + base64.RawURLEncoding.EncodeToString(contentKey)
	}
	nowMs := time.Now().UnixMilli()
	_ = e.db.DeleteShareTargetsByServer(ctx, rec.ShareID, sc.serverID)
	if rec.VisibilityMode == protocol.VisibilityLinkOnly || len(domains) == 0 {
		_ = e.db.SaveShareTarget(ctx, &clientdb.ShareTargetRecord{
			ShareID: rec.ShareID, ServerID: sc.serverID, DomainName: "",
			ShareToken: resp.ShareToken, ShareBaseURL: resp.ShareBaseURL, ShareURL: fullURL,
			SyncState: "synced", UpdatedAt: nowMs,
		})
	} else {
		for _, dn := range domains {
			_ = e.db.SaveShareTarget(ctx, &clientdb.ShareTargetRecord{
				ShareID: rec.ShareID, ServerID: sc.serverID, DomainName: dn,
				ShareToken: resp.ShareToken, ShareBaseURL: resp.ShareBaseURL, ShareURL: fullURL,
				SyncState: "synced", UpdatedAt: nowMs,
			})
		}
	}
	e.syncLocalDomainShareView(sc, rec, resp.ShareToken, resp.ShareBaseURL, domains, wrapped, resp.TextCached)
	return &protocol.ShareURL{
		ServerID:     sc.serverID,
		ServerName:   sc.name,
		ShareToken:   resp.ShareToken,
		ShareBaseURL: resp.ShareBaseURL,
		ShareURL:     fullURL,
	}, resp.TextCached, nil
}

// resolveServersByDomains 根据 "serverID::domain" 或纯域名推断关联的服务端列表。
func (e *Engine) resolveServersByDomains(domains []string) []*ServerConn {
	e.mu.RLock()
	defer e.mu.RUnlock()
	seen := make(map[string]bool)
	var out []*ServerConn
	for _, raw := range domains {
		if strings.Contains(raw, "::") {
			parts := strings.SplitN(raw, "::", 2)
			for id, sc := range e.servers {
				if (id == parts[0] || sc.name == parts[0]) && !seen[id] {
					seen[id] = true
					out = append(out, sc)
				}
			}
			continue
		}
		for id, sc := range e.servers {
			if seen[id] {
				continue
			}
			sc.mu.RLock()
			_, ok := sc.joinedDomains[raw]
			sc.mu.RUnlock()
			if ok {
				seen[id] = true
				out = append(out, sc)
			}
		}
	}
	return out
}

// RepublishShare 复用既有本地分享元数据与密钥，重新发布到指定服务端/域并生成新链接。
func (e *Engine) RepublishShare(ctx context.Context, opts RepublishShareOptions) (*PublishResult, error) {
	rec, err := e.db.GetLocalShare(ctx, opts.ShareID)
	if err != nil || rec == nil {
		return nil, protocol.NewError(protocol.ErrShareNotFound)
	}
	if rec.Kind != protocol.KindText {
		if status := checkSourceFilesStatus(rec.SourcePathsJSON); status != "active" {
			rec.Status = status
			rec.UpdatedAt = time.Now().UnixMilli()
			_ = e.db.SaveLocalShare(ctx, rec)
			e.emit("share.source_changed", map[string]any{"share_id": rec.ShareID, "status": status})
			return nil, protocol.NewError(protocol.ErrSourceFileMissing, "源文件缺失或已变更，请先重选源文件后再重新发布")
		}
	}

	vis := opts.VisibilityMode
	if vis == "" {
		vis = rec.VisibilityMode
	}
	if !protocol.ValidateVisibility(vis) {
		return nil, protocol.NewError(protocol.ErrBadRequest, "无效的可见范围")
	}

	now := time.Now()
	nowMs := now.UnixMilli()
	nextRec := *rec
	nextRec.VisibilityMode = vis
	nextRec.UpdatedAt = nowMs
	if opts.TTLPreset != "" {
		nextRec.TTLPreset = opts.TTLPreset
		nextRec.ExpiresAt = protocol.ComputeExpiresAt(opts.TTLPreset, now)
	} else if nextRec.Status == "expired" || (nextRec.ExpiresAt != nil && *nextRec.ExpiresAt <= nowMs) {
		preset := nextRec.TTLPreset
		if preset == "" || preset == "custom" {
			preset = "7d"
		}
		nextRec.TTLPreset = preset
		nextRec.ExpiresAt = protocol.ComputeExpiresAt(preset, now)
	}
	nextRec.Status = "active"

	var targetServers []*ServerConn
	switch {
	case len(opts.ServerIDs) > 0:
		targetServers = e.selectTargetServers(opts.ServerIDs)
		if len(targetServers) == 0 {
			return nil, protocol.NewError(protocol.ErrBadRequest, "未找到指定的目标服务端")
		}
	case vis == protocol.VisibilitySelectedDomains && len(opts.Domains) > 0:
		targetServers = e.resolveServersByDomains(opts.Domains)
		if len(targetServers) == 0 {
			return nil, protocol.NewError(protocol.ErrDomainNotJoined, "未找到已加入所选域的服务端")
		}
	default:
		allServers := e.selectTargetServers(nil)
		if len(allServers) == 0 {
			return nil, protocol.NewError(protocol.ErrBadRequest, "没有可用的已配置服务端")
		}
		for _, sc := range allServers {
			if sc.IsConnected() {
				targetServers = append(targetServers, sc)
			}
		}
		if len(targetServers) == 0 {
			return nil, protocol.NewError(protocol.ErrPublisherOffline, "当前没有已连接的在线服务端")
		}
	}

	var warnings []string
	if vis == protocol.VisibilityLinkOnly {
		nextRec.PublicProfileVisible = false
		nextRec.RequireDomainAuth = false
		nextRec.AuthDomainName = ""
	}

	type publishTask struct {
		sc      *ServerConn
		domains []string
	}
	var tasks []publishTask
	skippedPasswordlessForE2EE := false
	hasAnyJoinedDomain := false

	for _, sc := range targetServers {
		if !sc.IsConnected() {
			warnings = append(warnings, fmt.Sprintf("服务端「%s」当前离线，已跳过", sc.name))
			continue
		}
		if vis == protocol.VisibilityLinkOnly {
			tasks = append(tasks, publishTask{sc: sc})
			continue
		}

		picked := e.pickDomainsForServer(sc, PublishOptions{VisibilityMode: vis, Domains: opts.Domains})
		if len(picked) == 0 {
			if vis == protocol.VisibilityAllDomains {
				warnings = append(warnings, fmt.Sprintf("服务端「%s」尚未加入任何域，已跳过", sc.name))
			}
			continue
		}
		hasAnyJoinedDomain = true

		var eligible []string
		hasPwdDomain := false
		authDomMatched := false
		for _, dn := range picked {
			sc.mu.RLock()
			dr := sc.joinedDomains[dn]
			sc.mu.RUnlock()
			if dr == nil {
				if vis == protocol.VisibilitySelectedDomains {
					return nil, protocol.NewError(protocol.ErrDomainNotJoined, "尚未加入域: "+dn)
				}
				continue
			}
			if nextRec.E2EEEnabled && !dr.hasPassword {
				if vis == protocol.VisibilitySelectedDomains {
					return nil, protocol.NewError(protocol.ErrE2EERequiresDomainPwd)
				}
				skippedPasswordlessForE2EE = true
				warnings = append(warnings, fmt.Sprintf("域「%s/%s」未设置密码，已自动跳过 E2EE 发布", sc.name, dn))
				continue
			}
			eligible = append(eligible, dn)
			if dr.hasPassword {
				hasPwdDomain = true
			}
			if dn == nextRec.AuthDomainName {
				authDomMatched = true
			}
		}
		if len(eligible) == 0 {
			continue
		}
		if nextRec.PublicProfileVisible && (nextRec.E2EEEnabled || nextRec.RequireDomainAuth || hasPwdDomain) {
			nextRec.PublicProfileVisible = false
			warnings = append(warnings, "目标域包含密码域，已自动关闭个人主页公开显示")
		}
		if nextRec.RequireDomainAuth {
			if !hasPwdDomain {
				nextRec.RequireDomainAuth = false
				nextRec.AuthDomainName = ""
				warnings = append(warnings, "目标域均未设置密码，已自动关闭域密码校验")
			} else if nextRec.AuthDomainName != "" && !authDomMatched {
				nextRec.AuthDomainName = ""
			}
		}
		tasks = append(tasks, publishTask{sc: sc, domains: eligible})
	}

	if len(tasks) == 0 {
		if skippedPasswordlessForE2EE {
			return nil, protocol.NewError(protocol.ErrE2EERequiresDomainPwd, "E2EE 加密分享无法发布到无密码域，请加入带密码的域或选择「仅链接可见」")
		}
		if vis == protocol.VisibilitySelectedDomains {
			return nil, protocol.NewError(protocol.ErrDomainNotJoined, "请至少选择一个在线服务端上已加入的目标域")
		}
		if vis == protocol.VisibilityAllDomains && !hasAnyJoinedDomain {
			return nil, protocol.NewError(protocol.ErrDomainNotJoined, "目标服务端尚未加入任何域，请先加入域或选择「仅链接可见」")
		}
		if len(warnings) > 0 {
			return nil, protocol.NewError(protocol.ErrBadRequest, strings.Join(warnings, "；"))
		}
		return nil, protocol.NewError(protocol.ErrPublisherOffline, "没有可用的在线服务端")
	}

	res := &PublishResult{
		ShareID:   nextRec.ShareID,
		Title:     nextRec.Title,
		Kind:      nextRec.Kind,
		TotalSize: nextRec.TotalSize,
		Warnings:  warnings,
	}
	var lastErr error
	for _, task := range tasks {
		su, cached, pubErr := e.publishRecordToServer(ctx, task.sc, &nextRec, task.domains)
		if pubErr != nil {
			lastErr = pubErr
			res.Warnings = append(res.Warnings, fmt.Sprintf("服务端「%s」重新发布失败: %v", task.sc.name, pubErr))
			continue
		}
		if cached {
			res.TextCached = true
		}
		res.URLs = append(res.URLs, *su)
	}
	if len(res.URLs) == 0 {
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, protocol.NewError(protocol.ErrBadRequest, "重新发布未能生成任何有效链接")
	}

	if err := e.db.SaveLocalShare(ctx, &nextRec); err != nil {
		return nil, err
	}
	e.emit("share.republished", map[string]any{"share_id": nextRec.ShareID, "url_count": len(res.URLs)})
	return res, nil
}

// BatchRepublishShares 批量重新发布多条本地分享并返回逐项成功/失败汇总。
func (e *Engine) BatchRepublishShares(ctx context.Context, opts BatchRepublishOptions) (*BatchRepublishResult, error) {
	if len(opts.ShareIDs) == 0 {
		return nil, protocol.NewError(protocol.ErrBadRequest, "请至少选择一条要重新发布的分享")
	}
	out := &BatchRepublishResult{
		Results: make([]BatchRepublishItemResult, 0, len(opts.ShareIDs)),
	}
	for _, id := range opts.ShareIDs {
		title := id
		if rec, err := e.db.GetLocalShare(ctx, id); err == nil && rec != nil && rec.Title != "" {
			title = rec.Title
		}
		res, err := e.RepublishShare(ctx, RepublishShareOptions{
			ShareID:        id,
			VisibilityMode: opts.VisibilityMode,
			Domains:        opts.Domains,
			ServerIDs:      opts.ServerIDs,
			TTLPreset:      opts.TTLPreset,
		})
		if err != nil {
			out.Failed++
			out.Results = append(out.Results, BatchRepublishItemResult{
				ShareID: id,
				Title:   title,
				OK:      false,
				Error:   err.Error(),
			})
			continue
		}
		out.Succeeded++
		out.Results = append(out.Results, BatchRepublishItemResult{
			ShareID:  id,
			Title:    res.Title,
			OK:       true,
			URLs:     res.URLs,
			Warnings: res.Warnings,
		})
	}
	return out, nil
}

// RenewShare 原地续期墓碑（保留原 share_token）；若服务端墓碑已清理则自动回退完整发布。
func (e *Engine) RenewShare(ctx context.Context, shareID, ttlPreset string, resetDownloads bool) ([]protocol.ShareURL, bool, error) {
	rec, err := e.db.GetLocalShare(ctx, shareID)
	if err != nil || rec == nil {
		return nil, false, protocol.NewError(protocol.ErrShareNotFound)
	}
	targets, _ := e.db.ListShareTargets(ctx, shareID)
	if len(targets) == 0 {
		return nil, false, protocol.NewError(protocol.ErrBadRequest, "该分享暂无已发布的服务端链接，请使用「重新发布」选择服务端生成新链接")
	}
	now := time.Now()
	rec.TTLPreset = ttlPreset
	rec.ExpiresAt = protocol.ComputeExpiresAt(ttlPreset, now)
	rec.Status = "active"
	rec.UpdatedAt = now.UnixMilli()
	if err := e.db.SaveLocalShare(ctx, rec); err != nil {
		return nil, false, err
	}

	seen := make(map[string]bool)
	rebuilt := false
	var urls []protocol.ShareURL

	for _, t := range targets {
		if seen[t.ServerID] {
			continue
		}
		seen[t.ServerID] = true
		e.mu.RLock()
		sc := e.servers[t.ServerID]
		e.mu.RUnlock()
		if sc == nil || !sc.IsConnected() {
			continue
		}
		var tp *protocol.TextPayload
		if rec.Kind == protocol.KindText && rec.TextContent != nil && sc.Capabilities().TextCacheEnabled {
			b := []byte(*rec.TextContent)
			isEnc := false
			if rec.E2EEEnabled {
				ck, _ := e.keyBox.Open(rec.E2EEKeyEnc)
				b, _ = crypto.EncryptText(ck, rec.ShareID, "text/plain; charset=utf-8", b)
				isEnc = true
			}
			tp = &protocol.TextPayload{ContentBase64: base64.StdEncoding.EncodeToString(b), MimeType: "text/plain; charset=utf-8", IsEncrypted: isEnc}
		}
		env, err := sc.Call(ctx, protocol.MsgShareRenew, protocol.ShareRenewReq{
			ShareID:            shareID,
			TTLPreset:          ttlPreset,
			ExpiresAt:          rec.ExpiresAt,
			ResetDownloadCount: resetDownloads,
			UpdatedAt:          rec.UpdatedAt,
			TextPayload:        tp,
		})
		if err != nil {
			var pe *protocol.ProtocolError
			if errors.As(err, &pe) && pe.Code == protocol.ErrShareNotFound {
				// 墓碑已清理，自动回退完整发布生成新链接
				su, _, pubErr := e.publishRecordToServer(ctx, sc, rec, nil)
				if pubErr != nil {
					return urls, rebuilt, pubErr
				}
				rebuilt = true
				urls = append(urls, *su)
				continue
			}
			return urls, rebuilt, err
		}
		var resp protocol.SharePublishResp
		_ = json.Unmarshal(env.Payload, &resp)
		fullURL := resp.ShareBaseURL
		if rec.E2EEEnabled && len(rec.E2EEKeyEnc) > 0 {
			if ck, err := e.keyBox.Open(rec.E2EEKeyEnc); err == nil {
				fullURL = fullURL + "#k=" + base64.RawURLEncoding.EncodeToString(ck)
			}
		}
		urls = append(urls, protocol.ShareURL{
			ServerID: sc.serverID, ServerName: sc.name,
			ShareToken: resp.ShareToken, ShareBaseURL: resp.ShareBaseURL, ShareURL: fullURL,
		})
		var boundDomains []string
		for _, dt := range targets {
			if dt.ServerID == sc.serverID && dt.DomainName != "" {
				boundDomains = append(boundDomains, dt.DomainName)
			}
		}
		e.syncLocalDomainShareView(sc, rec, resp.ShareToken, resp.ShareBaseURL, boundDomains, nil, resp.TextCached)
	}
	return urls, rebuilt, nil
}

// DeleteShare 删除本地及各服务端上的分享。
func (e *Engine) DeleteShare(ctx context.Context, shareID string) error {
	targets, _ := e.db.ListShareTargets(ctx, shareID)
	seen := make(map[string]bool)
	for _, t := range targets {
		if seen[t.ServerID] {
			continue
		}
		seen[t.ServerID] = true
		e.mu.RLock()
		sc := e.servers[t.ServerID]
		e.mu.RUnlock()
		if sc != nil && sc.IsConnected() {
			_, _ = sc.Call(ctx, protocol.MsgShareDelete, protocol.ShareDeleteReq{ShareID: shareID})
		}
		if sc != nil {
			e.removeLocalDomainShareView(sc, shareID)
		}
	}
	return e.db.DeleteLocalShare(ctx, shareID)
}

func (e *Engine) syncLocalDomainShareView(sc *ServerConn, rec *clientdb.LocalShareRecord, shareToken, shareBaseURL string, domains []string, wrapped map[string]string, textCached bool) {
	if sc == nil || rec == nil {
		return
	}
	activeSet := make(map[string]bool, len(domains))
	if rec.VisibilityMode != protocol.VisibilityLinkOnly {
		for _, dn := range domains {
			activeSet[dn] = true
		}
	}
	view := protocol.DomainShareView{
		ShareID:           rec.ShareID,
		ShareToken:        shareToken,
		ShareBaseURL:      shareBaseURL,
		NodeID:            e.nodeID,
		Nickname:          e.nickname,
		PublisherOnline:   sc.IsConnected(),
		Kind:              rec.Kind,
		Title:             rec.Title,
		TotalSize:         rec.TotalSize,
		FileCount:         rec.FileCount,
		SHA256:            rec.SHA256,
		ManifestJSON:      rec.ManifestJSON,
		E2EEEnabled:       rec.E2EEEnabled,
		HasPasscode:       len(rec.PasscodeEnc) > 0,
		RequireDomainAuth: rec.RequireDomainAuth,
		MaxDownloads:      rec.MaxDownloads,
		TextCached:        textCached,
		CreatedAt:         rec.CreatedAt,
		UpdatedAt:         rec.UpdatedAt,
		ExpiresAt:         rec.ExpiresAt,
	}
	var upserted []protocol.ShareUpsertEvent
	var removed []protocol.ShareRemoveEvent
	sc.mu.Lock()
	for dn, dr := range sc.joinedDomains {
		if activeSet[dn] {
			sv := view
			if wrapped != nil {
				sv.WrappedKey = wrapped[dn]
			} else if prev, ok := dr.shares[rec.ShareID]; ok {
				sv.WrappedKey = prev.WrappedKey
			}
			dr.shares[rec.ShareID] = sv
			upserted = append(upserted, protocol.ShareUpsertEvent{DomainName: dn, Share: sv})
		} else if _, ok := dr.shares[rec.ShareID]; ok {
			delete(dr.shares, rec.ShareID)
			removed = append(removed, protocol.ShareRemoveEvent{DomainName: dn, ShareID: rec.ShareID})
		}
	}
	sc.mu.Unlock()
	for _, evt := range upserted {
		e.emit("share.upsert", map[string]any{"server_id": sc.serverID, "event": evt})
	}
	for _, evt := range removed {
		e.emit("share.remove", map[string]any{"server_id": sc.serverID, "event": evt})
	}
}

func (e *Engine) removeLocalDomainShareView(sc *ServerConn, shareID string) {
	if sc == nil {
		return
	}
	var removed []protocol.ShareRemoveEvent
	sc.mu.Lock()
	for dn, dr := range sc.joinedDomains {
		if _, ok := dr.shares[shareID]; ok {
			delete(dr.shares, shareID)
			removed = append(removed, protocol.ShareRemoveEvent{DomainName: dn, ShareID: shareID})
		}
	}
	sc.mu.Unlock()
	for _, evt := range removed {
		e.emit("share.remove", map[string]any{"server_id": sc.serverID, "event": evt})
	}
}

// UpdateShare 编辑既有分享的标题、可见范围、提取码、域鉴权、下载上限与主页公开设置并同步各服务端。
func (e *Engine) UpdateShare(ctx context.Context, opts UpdateShareOptions) error {
	rec, err := e.db.GetLocalShare(ctx, opts.ShareID)
	if err != nil || rec == nil {
		return protocol.NewError(protocol.ErrShareNotFound)
	}
	vis := opts.VisibilityMode
	if vis == "" {
		vis = rec.VisibilityMode
	}
	if !protocol.ValidateVisibility(vis) {
		return protocol.NewError(protocol.ErrBadRequest, "无效的可见范围")
	}
	if vis == protocol.VisibilityLinkOnly && opts.PublicProfileVisible {
		return protocol.NewError(protocol.ErrPublicProfileNotAllowed)
	}
	if vis == protocol.VisibilitySelectedDomains && len(opts.Domains) == 0 {
		return protocol.NewError(protocol.ErrBadRequest, "指定域模式下请至少选择一个目标域")
	}
	if opts.ServerIDs != nil && len(*opts.ServerIDs) == 0 && (vis != protocol.VisibilitySelectedDomains || len(opts.Domains) == 0) {
		return protocol.NewError(protocol.ErrBadRequest, "请至少选择一个目标服务端")
	}
	if opts.Title != "" {
		rec.Title = opts.Title
	}
	rec.VisibilityMode = vis
	rec.PublicProfileVisible = opts.PublicProfileVisible
	rec.RequireDomainAuth = opts.RequireDomainAuth
	rec.AuthDomainName = opts.AuthDomainName
	rec.MaxDownloads = opts.MaxDownloads
	if opts.Passcode != nil {
		if *opts.Passcode == "" {
			rec.PasscodeEnc = nil
		} else {
			enc, err := e.keyBox.Seal([]byte(*opts.Passcode))
			if err != nil {
				return err
			}
			rec.PasscodeEnc = enc
		}
	}
	var manifest protocol.Manifest
	_ = json.Unmarshal([]byte(rec.ManifestJSON), &manifest)
	manifest.Title = rec.Title
	if manRaw, err := json.Marshal(manifest); err == nil {
		rec.ManifestJSON = string(manRaw)
	}
	rec.UpdatedAt = time.Now().UnixMilli()

	var contentKey []byte
	var encManifest string
	if rec.E2EEEnabled && len(rec.E2EEKeyEnc) > 0 {
		contentKey, err = e.keyBox.Open(rec.E2EEKeyEnc)
		if err != nil {
			return err
		}
		encManifest, err = crypto.EncryptManifest(contentKey, rec.ShareID, &manifest)
		if err != nil {
			return err
		}
	}

	targets, _ := e.db.ListShareTargets(ctx, rec.ShareID)
	existingServers := make(map[string]bool)
	for _, t := range targets {
		existingServers[t.ServerID] = true
	}

	// 计算本次期望同步的目标服务端集合：
	// 1. 显式传入 opts.ServerIDs 时以之为准（并合并 selected_domains 指向的服务端）；
	// 2. 未传入 opts.ServerIDs 时保留既有目标，并兼容合并 selected_domains 新选中的服务端；
	// 3. 若既有目标已清空（原服务端被删除导致的孤儿分享），自动选择当前在线服务端补发。
	desiredMap := make(map[string]*ServerConn)
	var desiredOrder []*ServerConn
	addDesired := func(sc *ServerConn) {
		if sc == nil || desiredMap[sc.serverID] != nil {
			return
		}
		desiredMap[sc.serverID] = sc
		desiredOrder = append(desiredOrder, sc)
	}

	if opts.ServerIDs != nil {
		for _, sc := range e.selectTargetServers(*opts.ServerIDs) {
			addDesired(sc)
		}
		if vis == protocol.VisibilitySelectedDomains {
			for _, sc := range e.resolveServersByDomains(opts.Domains) {
				addDesired(sc)
			}
		}
	} else {
		for sid := range existingServers {
			e.mu.RLock()
			sc := e.servers[sid]
			e.mu.RUnlock()
			addDesired(sc)
		}
		if vis == protocol.VisibilitySelectedDomains {
			for _, sc := range e.resolveServersByDomains(opts.Domains) {
				addDesired(sc)
			}
		}
		if len(desiredOrder) == 0 {
			for _, sc := range e.selectTargetServers(nil) {
				if !sc.IsConnected() {
					continue
				}
				if vis == protocol.VisibilityAllDomains {
					sc.mu.RLock()
					hasDom := len(sc.joinedDomains) > 0
					sc.mu.RUnlock()
					if !hasDom {
						continue
					}
				}
				addDesired(sc)
			}
		}
	}

	// 若明确移除了旧目标服务端，先撤回远端条目并清理本地目标
	if opts.ServerIDs != nil {
		for oldSID := range existingServers {
			if desiredMap[oldSID] != nil {
				continue
			}
			e.mu.RLock()
			oldSC := e.servers[oldSID]
			e.mu.RUnlock()
			if oldSC != nil && oldSC.IsConnected() {
				_, _ = oldSC.Call(ctx, protocol.MsgShareDelete, protocol.ShareDeleteReq{ShareID: rec.ShareID})
			}
			_ = e.db.DeleteShareTargetsByServer(ctx, rec.ShareID, oldSID)
			delete(existingServers, oldSID)
		}
	}

	for _, sc := range desiredOrder {
		if !sc.IsConnected() {
			continue
		}
		var domains []string
		wrapped := make(map[string]string)
		if vis != protocol.VisibilityLinkOnly {
			domains = e.pickDomainsForServer(sc, PublishOptions{VisibilityMode: vis, Domains: opts.Domains})
			if len(domains) == 0 {
				if existingServers[sc.serverID] {
					_, _ = sc.Call(ctx, protocol.MsgShareDelete, protocol.ShareDeleteReq{ShareID: rec.ShareID})
					_ = e.db.DeleteShareTargetsByServer(ctx, rec.ShareID, sc.serverID)
				}
				continue
			}
			for _, dn := range domains {
				sc.mu.RLock()
				dr := sc.joinedDomains[dn]
				sc.mu.RUnlock()
				if dr == nil {
					return protocol.NewError(protocol.ErrDomainNotJoined, "尚未加入域: "+dn)
				}
				if rec.E2EEEnabled && !dr.hasPassword {
					return protocol.NewError(protocol.ErrE2EERequiresDomainPwd)
				}
				if opts.PublicProfileVisible && (rec.E2EEEnabled || opts.RequireDomainAuth || dr.hasPassword) {
					return protocol.NewError(protocol.ErrPublicProfileNotAllowed)
				}
				if rec.E2EEEnabled && len(contentKey) == 32 && len(dr.e2eeKey) == 32 {
					if wk, err := crypto.WrapDomainKey(dr.e2eeKey, contentKey, rec.ShareID, dn); err == nil {
						wrapped[dn] = wk
					}
				}
			}
		}

		// 新追加的目标服务端直接执行完整发布
		if !existingServers[sc.serverID] {
			if _, _, err := e.publishRecordToServer(ctx, sc, rec, domains); err != nil {
				return err
			}
			continue
		}

		reqTitle := rec.Title
		if rec.E2EEEnabled {
			reqTitle = ""
		}
		env, err := sc.Call(ctx, protocol.MsgShareUpdate, protocol.ShareUpdateReq{
			ShareID:              rec.ShareID,
			Title:                reqTitle,
			VisibilityMode:       vis,
			Domains:              domains,
			DomainWrappedKeys:    wrapped,
			EncryptedManifest:    encManifest,
			PublicProfileVisible: opts.PublicProfileVisible,
			Passcode:             opts.Passcode,
			RequireDomainAuth:    opts.RequireDomainAuth,
			AuthDomainName:       opts.AuthDomainName,
			MaxDownloads:         opts.MaxDownloads,
			UpdatedAt:            rec.UpdatedAt,
		})
		if err != nil {
			var pe *protocol.ProtocolError
			if errors.As(err, &pe) && pe.Code == protocol.ErrShareNotFound {
				if _, _, pubErr := e.publishRecordToServer(ctx, sc, rec, domains); pubErr != nil {
					return pubErr
				}
				continue
			}
			return err
		}
		var resp protocol.SharePublishResp
		_ = json.Unmarshal(env.Payload, &resp)
		fullURL := resp.ShareBaseURL
		if rec.E2EEEnabled && len(contentKey) == 32 {
			fullURL = fullURL + "#k=" + base64.RawURLEncoding.EncodeToString(contentKey)
		}
		_ = e.db.DeleteShareTargetsByServer(ctx, rec.ShareID, sc.serverID)
		if vis == protocol.VisibilityLinkOnly || len(domains) == 0 {
			_ = e.db.SaveShareTarget(ctx, &clientdb.ShareTargetRecord{
				ShareID: rec.ShareID, ServerID: sc.serverID, DomainName: "",
				ShareToken: resp.ShareToken, ShareBaseURL: resp.ShareBaseURL, ShareURL: fullURL,
				SyncState: "synced", UpdatedAt: rec.UpdatedAt,
			})
		} else {
			for _, dn := range domains {
				_ = e.db.SaveShareTarget(ctx, &clientdb.ShareTargetRecord{
					ShareID: rec.ShareID, ServerID: sc.serverID, DomainName: dn,
					ShareToken: resp.ShareToken, ShareBaseURL: resp.ShareBaseURL, ShareURL: fullURL,
					SyncState: "synced", UpdatedAt: rec.UpdatedAt,
				})
			}
		}
		e.syncLocalDomainShareView(sc, rec, resp.ShareToken, resp.ShareBaseURL, domains, wrapped, resp.TextCached)
	}
	if err := e.db.SaveLocalShare(ctx, rec); err != nil {
		return err
	}
	e.emit("share.updated", map[string]any{"share_id": rec.ShareID})
	return nil
}

// RefreshShareSources 巡检本地活跃文件分享，识别源文件缺失（source_missing）与变更（source_modified）。
func (e *Engine) RefreshShareSources(ctx context.Context) {
	list, err := e.db.ListLocalShares(ctx, "active")
	if err != nil {
		return
	}
	for i := range list {
		rec := &list[i]
		if rec.Kind == protocol.KindText {
			continue
		}
		if status := checkSourceFilesStatus(rec.SourcePathsJSON); status != "active" && status != rec.Status {
			rec.Status = status
			rec.UpdatedAt = time.Now().UnixMilli()
			_ = e.db.SaveLocalShare(ctx, rec)
			e.emit("share.source_changed", map[string]any{"share_id": rec.ShareID, "status": status})
		}
	}
}

func checkSourceFilesStatus(sourcePathsJSON string) string {
	var sources []sourceFileMeta
	if err := json.Unmarshal([]byte(sourcePathsJSON), &sources); err != nil || len(sources) == 0 {
		return "active"
	}
	for _, s := range sources {
		st, err := os.Stat(s.Path)
		if err != nil {
			return "source_missing"
		}
		if st.Size() != s.Size || (s.MTime != 0 && st.ModTime().UnixMilli() != s.MTime) {
			return "source_modified"
		}
	}
	return "active"
}

// RebindShareSource 为 source_missing / source_modified 条目重新绑定源文件并同步各服务端。
func (e *Engine) RebindShareSource(ctx context.Context, shareID string, newPaths []string) error {
	rec, err := e.db.GetLocalShare(ctx, shareID)
	if err != nil || rec == nil {
		return protocol.NewError(protocol.ErrShareNotFound)
	}
	sources, manifest, totalSize, plainSHA, err := scanLocalPaths(newPaths)
	if err != nil {
		return err
	}
	manifest.Title = rec.Title
	if len(sources) == 1 {
		manifest.SHA256 = plainSHA
	}
	srcJSON, _ := json.Marshal(sources)
	manJSON, _ := json.Marshal(manifest)
	rec.SourcePathsJSON = string(srcJSON)
	rec.ManifestJSON = string(manJSON)
	rec.TotalSize = totalSize
	rec.FileCount = len(sources)
	rec.SHA256 = plainSHA
	rec.Status = "active"
	rec.UpdatedAt = time.Now().UnixMilli()
	if err := e.db.SaveLocalShare(ctx, rec); err != nil {
		return err
	}
	targets, _ := e.db.ListShareTargets(ctx, shareID)
	seen := make(map[string]bool)
	for _, t := range targets {
		if seen[t.ServerID] {
			continue
		}
		seen[t.ServerID] = true
		e.mu.RLock()
		sc := e.servers[t.ServerID]
		e.mu.RUnlock()
		if sc != nil && sc.IsConnected() {
			_, _, _ = e.publishRecordToServer(ctx, sc, rec, nil)
		}
	}
	e.emit("share.rebound", map[string]any{"share_id": shareID})
	return nil
}

// buildProvider 为发布端构建某条本地分享的 Frame/HTTP 数据提供器（检测源文件缺失/变更并挂接原子预扣）。
func (e *Engine) buildProvider(sc *ServerConn, shareID string) (*transfer.ShareProvider, []string, []string, string, error) {
	rec, err := e.db.GetLocalShare(e.ctx, shareID)
	if err != nil || rec == nil {
		return nil, nil, nil, "", protocol.NewError(protocol.ErrShareNotFound)
	}
	var sources []sourceFileMeta
	_ = json.Unmarshal([]byte(rec.SourcePathsJSON), &sources)
	paths := make([]string, len(sources))
	names := make([]string, len(sources))
	for i, s := range sources {
		st, err := os.Stat(s.Path)
		if err != nil {
			rec.Status = "source_missing"
			_ = e.db.SaveLocalShare(e.ctx, rec)
			e.emit("share.source_changed", map[string]any{"share_id": rec.ShareID, "status": "source_missing"})
			return nil, nil, nil, "", protocol.NewError(protocol.ErrSourceFileMissing)
		}
		if st.Size() != s.Size || (s.MTime != 0 && st.ModTime().UnixMilli() != s.MTime) {
			rec.Status = "source_modified"
			_ = e.db.SaveLocalShare(e.ctx, rec)
			e.emit("share.source_changed", map[string]any{"share_id": rec.ShareID, "status": "source_modified"})
			return nil, nil, nil, "", protocol.NewError(protocol.ErrSourceFileMissing, "发布端源文件已变更，请重新绑定")
		}
		paths[i] = s.Path
		names[i] = s.Name
	}
	var ck []byte
	if rec.E2EEEnabled && len(rec.E2EEKeyEnc) > 0 {
		ck, _ = e.keyBox.Open(rec.E2EEKeyEnc)
	}
	var acquireFn func(string) error
	var releaseFn func(string)
	if rec.MaxDownloads != nil && sc != nil {
		acquireFn = func(transferID string) error {
			_, err := sc.Call(e.ctx, protocol.MsgShareDownloadAcquire, protocol.ShareDownloadAcquireReq{
				ShareID:    shareID,
				TransferID: transferID,
			})
			return err
		}
		releaseFn = func(transferID string) {
			_, _ = sc.Call(e.ctx, protocol.MsgShareDownloadRelease, protocol.ShareDownloadReleaseReq{
				ShareID:    shareID,
				TransferID: transferID,
			})
		}
	}
	return &transfer.ShareProvider{
		ShareID:      rec.ShareID,
		Kind:         rec.Kind,
		E2EEEnabled:  rec.E2EEEnabled,
		ContentKey:   ck,
		ManifestJSON: rec.ManifestJSON,
		FilePaths:    paths,
		EntryNames:   names,
		ArchiveName:  rec.Title,
		Acquire:      acquireFn,
		Release:      releaseFn,
	}, paths, names, rec.Title, nil
}

// 发布端处理入站 WebRTC Offer / ICE / RelayOpen
func (e *Engine) handleIncomingRTCOffer(sc *ServerConn, offer protocol.RTCSDPPayload) {
	if e.disableP2P {
		return
	}
	provider, _, _, _, err := e.buildProvider(sc, offer.ShareID)
	if err != nil {
		return
	}
	pc, err := webrtc.NewAnswerer(sc.Capabilities().ICEServers, offer.SDP, webrtc.SignalSender{
		SendSDP: func(msgType, sdp string) error {
			return sc.SendEvent(msgType, protocol.RTCSDPPayload{
				SessionID:    offer.SessionID,
				ShareID:      offer.ShareID,
				TargetNodeID: offer.FromID,
				SDP:          sdp,
			})
		},
		SendICE: func(cand protocol.RTCCandidate) error {
			return sc.SendEvent(protocol.MsgRTCICE, protocol.RTCICEPayload{
				SessionID:    offer.SessionID,
				ShareID:      offer.ShareID,
				TargetNodeID: offer.FromID,
				Candidate:    cand,
			})
		},
	})
	if err != nil {
		return
	}
	e.mu.Lock()
	e.rtcPeers[offer.SessionID] = pc
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		delete(e.rtcPeers, offer.SessionID)
		e.mu.Unlock()
		_ = pc.Close()
	}()
	waitCtx, cancel := context.WithTimeout(e.ctx, protocol.DefaultWebRTCTimeout)
	defer cancel()
	if err := pc.WaitOpen(waitCtx); err != nil {
		return
	}
	_ = transfer.ServeFrameConn(pc, provider)
}

func (e *Engine) handleIncomingRTCAnswer(p protocol.RTCSDPPayload) {
	e.mu.RLock()
	pc := e.rtcPeers[p.SessionID]
	e.mu.RUnlock()
	if pc != nil {
		_ = pc.SetAnswer(p.SDP)
	}
}

func (e *Engine) handleIncomingRTCICE(p protocol.RTCICEPayload) {
	e.mu.RLock()
	pc := e.rtcPeers[p.SessionID]
	e.mu.RUnlock()
	if pc != nil {
		_ = pc.AddICECandidate(p.Candidate)
	}
}

// 发布端处理客户端间 direct.offer：返回公网 IPv6/UPnP TCP+TLS 端点并按需启动 ICE+QUIC 大带宽接收。
func (e *Engine) handleIncomingDirectOffer(sc *ServerConn, offer protocol.DirectSignalPayload) {
	if e.disableP2P {
		return
	}
	provider, _, _, _, err := e.buildProvider(sc, offer.ShareID)
	if err != nil {
		return
	}
	ans := protocol.DirectSignalPayload{
		SessionID:    offer.SessionID,
		ShareID:      offer.ShareID,
		TargetNodeID: offer.FromID,
	}

	e.mu.Lock()
	ds := e.directSrv
	e.directShareSC[offer.ShareID] = sc
	e.mu.Unlock()
	if ds != nil {
		if eps := ds.AdvertisedEndpoints(); len(eps) > 0 {
			if tok, err := ds.Tokens().Issue(offer.ShareID, 30*time.Second); err == nil {
				ans.TCPEndpoints = eps
				ans.AuthToken = tok
			}
		}
	}

	// 并行多通道（优先使用 quic_lanes；兼容旧单通道字段）
	remoteLanes := offer.QUICLanes
	if len(remoteLanes) == 0 && offer.ICEUfrag != "" && offer.ICEPwd != "" {
		remoteLanes = []protocol.QUICLane{{
			ICEUfrag:      offer.ICEUfrag,
			ICEPwd:        offer.ICEPwd,
			ICECandidates: offer.ICECandidates,
		}}
	}
	if offer.QUICSupported && len(remoteLanes) > 0 {
		laneCount := len(remoteLanes)
		if laneCount > direct.DefaultQUICConns {
			laneCount = direct.DefaultQUICConns
		}
		if agents, localLanes, err := direct.GatherQUICPool(sc.Capabilities().ICEServers, laneCount, 2500*time.Millisecond); err == nil {
			if qTok, terr := crypto.RandomToken(32); terr == nil {
				ans.QUICSupported = true
				ans.QUICAuthToken = qTok
				ans.QUICLanes = localLanes
				ans.ICEUfrag = localLanes[0].ICEUfrag
				ans.ICEPwd = localLanes[0].ICEPwd
				ans.ICECandidates = localLanes[0].ICECandidates
				for i := 0; i < len(agents) && i < len(remoteLanes); i++ {
					ag := agents[i]
					rl := remoteLanes[i]
					go func() {
						qCtx, qCancel := context.WithTimeout(e.ctx, 20*time.Second)
						defer qCancel()
						qfc, aerr := direct.AcceptQUIC(qCtx, ag, rl.ICEUfrag, rl.ICEPwd, rl.ICECandidates, qTok, e.nodeID, e.pub, e.priv)
						if aerr != nil {
							return
						}
						_ = transfer.ServeFrameConn(qfc, provider)
					}()
				}
			} else {
				for _, ag := range agents {
					_ = ag.Close()
				}
			}
		}
	}

	if len(ans.TCPEndpoints) == 0 && !ans.QUICSupported {
		return
	}
	_ = sc.SendEvent(protocol.MsgDirectAnswer, ans)
}

func (e *Engine) tryDialDirectOrQUIC(ctx context.Context, srvURL, token, ticket string, meta *protocol.PublicShareResp) ([]webrtc.FrameConn, string, error) {
	wsHeaders := http.Header{}
	if ticket != "" {
		wsHeaders.Set("Authorization", "Bearer "+ticket)
	}
	dialer := websocket.Dialer{HandshakeTimeout: 8 * time.Second}
	conn, _, err := dialer.DialContext(ctx, toWSURL(srvURL, "/api/v1/public/shares/"+url.PathEscape(token)+"/signal"), wsHeaders)
	if err != nil {
		return nil, "", err
	}
	defer conn.Close()

	sessionID := newID()
	offer := protocol.DirectSignalPayload{
		SessionID: sessionID,
		ShareID:   meta.ShareID,
	}

	agents, localLanes, poolErr := direct.GatherQUICPool(meta.ICEServers, direct.DefaultQUICConns, 2500*time.Millisecond)
	if poolErr == nil && len(localLanes) > 0 {
		offer.QUICSupported = true
		offer.QUICLanes = localLanes
		offer.ICEUfrag = localLanes[0].ICEUfrag
		offer.ICEPwd = localLanes[0].ICEPwd
		offer.ICECandidates = localLanes[0].ICECandidates
	}
	closeAgents := func() {
		for _, ag := range agents {
			if ag != nil {
				_ = ag.Close()
			}
		}
		agents = nil
	}

	if err := conn.WriteJSON(&protocol.Envelope{
		V:       protocol.ProtocolVersion,
		Type:    protocol.MsgDirectOffer,
		TS:      time.Now().UnixMilli(),
		Payload: mustJSON(offer),
	}); err != nil {
		closeAgents()
		return nil, "", err
	}

	_ = conn.SetReadDeadline(time.Now().Add(4 * time.Second))
	var ans protocol.DirectSignalPayload
	gotAns := false
	for {
		var env protocol.Envelope
		if err := conn.ReadJSON(&env); err != nil {
			break
		}
		if env.Type == protocol.MsgDirectAnswer {
			var p protocol.DirectSignalPayload
			if json.Unmarshal(env.Payload, &p) == nil && p.SessionID == sessionID {
				ans = p
				gotAns = true
				break
			}
		}
	}
	_ = conn.SetReadDeadline(time.Time{})
	if !gotAns {
		closeAgents()
		return nil, "", errors.New("对端不支持直连 TCP/QUIC 协商")
	}

	// 1. 优先尝试公网 IPv6 / UPnP 直连 TCP+TLS（完全绕开 UDP QoS 与 SCTP）
	if len(ans.TCPEndpoints) > 0 && ans.AuthToken != "" {
		if fc, derr := direct.DialRace(ctx, ans.TCPEndpoints, ans.AuthToken, meta.PublisherNodeID, e.nodeID, e.pub, e.priv); derr == nil {
			closeAgents()
			return []webrtc.FrameConn{fc}, "direct_tcp", nil
		}
	}

	// 2. IPv6 / UPnP TCP 不可直连时，回退至多通道并行 ICE 打洞 + 大带宽模式 QUIC
	remoteLanes := ans.QUICLanes
	if len(remoteLanes) == 0 && ans.ICEUfrag != "" && ans.ICEPwd != "" {
		remoteLanes = []protocol.QUICLane{{
			ICEUfrag:      ans.ICEUfrag,
			ICEPwd:        ans.ICEPwd,
			ICECandidates: ans.ICECandidates,
		}}
	}
	if len(agents) > 0 && ans.QUICSupported && ans.QUICAuthToken != "" && len(remoteLanes) > 0 {
		qCtx, qCancel := context.WithTimeout(ctx, 12*time.Second)
		defer qCancel()
		qfcs, qerr := direct.DialQUICPool(qCtx, agents, remoteLanes, ans.QUICAuthToken, meta.PublisherNodeID, e.nodeID, e.pub, e.priv)
		agents = nil // 所有权已转移给 DialQUICPool（失败时内部已关闭全部 agent）
		if qerr == nil && len(qfcs) > 0 {
			out := make([]webrtc.FrameConn, len(qfcs))
			for i, c := range qfcs {
				out[i] = c
			}
			return out, "quic", nil
		}
		return nil, "", qerr
	}

	closeAgents()
	return nil, "", errors.New("公网直连 TCP 与 QUIC 均不可用")
}

func (e *Engine) handleIncomingRelayOpen(sc *ServerConn, evt protocol.RelayOpenEvent) {
	provider, paths, names, archName, err := e.buildProvider(sc, evt.ShareID)
	if err != nil {
		return
	}
	if evt.Mode == protocol.RelayModeHTTPStream {
		_ = trelay.ServeHTTPStream(e.ctx, sc.baseURL, evt, paths, names, archName)
		return
	}
	conn, err := trelay.DialRelayWS(e.ctx, sc.baseURL, "/api/v1/relay/"+evt.RelaySessionID, evt.PublisherTicket)
	if err != nil {
		return
	}
	_ = transfer.ServeFrameConn(trelay.NewWSFrameConn(conn), provider)
}

// ParseShareLink 解析 https://.../s/<token>[#k=...] 或 multishare://open?url=...。
func ParseShareLink(raw string) (serverBaseURL, shareToken string, hashKey []byte, err error) {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "multishare://") {
		u, err := url.Parse(raw)
		if err != nil {
			return "", "", nil, err
		}
		if u.Host == "open" {
			target := u.Query().Get("url")
			if target == "" {
				return "", "", nil, protocol.NewError(protocol.ErrBadRequest, "深链缺少 url 参数")
			}
			raw = target
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", "", nil, protocol.NewError(protocol.ErrBadRequest, "无效的分享链接")
	}
	if !strings.HasPrefix(u.Path, "/s/") {
		return "", "", nil, protocol.NewError(protocol.ErrBadRequest, "链接格式不是 /s/<share_token>")
	}
	shareToken = strings.TrimPrefix(u.Path, "/s/")
	serverBaseURL = strings.ToLower(u.Scheme) + "://" + u.Host
	if u.Fragment != "" {
		for _, part := range strings.Split(u.Fragment, "&") {
			if strings.HasPrefix(part, "k=") {
				hashKey, _ = base64.RawURLEncoding.DecodeString(strings.TrimPrefix(part, "k="))
			}
		}
	}
	return serverBaseURL, shareToken, hashKey, nil
}

// resolveLinkInput 允许输入 https://.../s/<token>、multishare://open?url=... 或域内/本地已知的 share_id。
func (e *Engine) resolveLinkInput(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.Contains(raw, "://") {
		return raw
	}
	for _, dv := range e.ListDomainViews() {
		for _, sh := range dv.Shares {
			if sh.ShareID == raw || sh.ShareToken == raw {
				return sh.ShareBaseURL
			}
		}
	}
	if targets, err := e.db.ListShareTargets(e.ctx, raw); err == nil && len(targets) > 0 {
		if targets[0].ShareURL != "" {
			return targets[0].ShareURL
		}
		if targets[0].ShareBaseURL != "" {
			return targets[0].ShareBaseURL
		}
	}
	return raw
}

// resolveDomainContentKey 尝试使用已加入加密域的 domain_e2ee_key 解包域内 E2EE 分享的 wrapped_key。
func (e *Engine) resolveDomainContentKey(srvURL, shareToken, shareID string) []byte {
	wantOrigin, err := crypto.CanonicalServerOrigin(srvURL)
	if err != nil {
		return nil
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, sc := range e.servers {
		if sc.CanonicalOrigin() != wantOrigin {
			continue
		}
		sc.mu.RLock()
		for _, dr := range sc.joinedDomains {
			if !dr.hasPassword || len(dr.e2eeKey) != 32 {
				continue
			}
			for _, sh := range dr.shares {
				if (shareID != "" && sh.ShareID == shareID) || (shareToken != "" && sh.ShareToken == shareToken) {
					if sh.WrappedKey != "" {
						if ck, err := crypto.UnwrapDomainKey(dr.e2eeKey, sh.WrappedKey, sh.ShareID, dr.domainName); err == nil {
							sc.mu.RUnlock()
							return ck
						}
					}
				}
			}
		}
		sc.mu.RUnlock()
	}
	return nil
}

// InspectLink 拉取远端分享元信息并返回预览结果（供 GUI 弹窗确认）。
func (e *Engine) InspectLink(ctx context.Context, rawURL, passcode, domainName, domainPassword string) (*LinkInspection, string, error) {
	resolved := e.resolveLinkInput(rawURL)
	srvURL, token, hk, err := ParseShareLink(resolved)
	if err != nil {
		return nil, "", err
	}
	meta, ticket, verifiedKey, err := fetchShareMetaWithOptionalVerify(ctx, srvURL, token, passcode, domainName, domainPassword)
	if err != nil {
		return nil, "", err
	}
	ck := hk
	if len(ck) != 32 && len(verifiedKey) == 32 {
		ck = verifiedKey
	}
	if len(ck) != 32 {
		ck = e.resolveDomainContentKey(srvURL, token, meta.ShareID)
	}
	insp := &LinkInspection{
		RawURL:        resolved,
		ServerBaseURL: srvURL,
		ShareToken:    token,
		HasHashKey:    len(ck) == 32,
		Meta:          meta,
		EstimatedPath: "unavailable",
	}
	if meta.Kind == protocol.KindText && meta.TextCached {
		insp.EstimatedPath = "text_cache"
	} else if meta.PublisherOnline {
		if !e.disableP2P {
			insp.EstimatedPath = "webrtc"
		} else if meta.RelayEnabled {
			insp.EstimatedPath = "relay"
		}
	}
	if meta.E2EEEnabled && len(ck) == 32 && meta.EncryptedManifest != "" {
		if m, err := crypto.DecryptManifest(ck, meta.ShareID, meta.EncryptedManifest); err == nil {
			insp.DecryptedName = m.Title
			insp.DecryptedManifest = m
		}
	} else {
		insp.DecryptedName = meta.Title
		if meta.Manifest != nil {
			insp.DecryptedManifest = meta.Manifest
		}
	}
	if meta.Unlocked && meta.Kind == protocol.KindText && meta.TextCached {
		if !meta.E2EEEnabled || len(ck) == 32 {
			if rawText, err := fetchCachedText(ctx, srvURL, token, ticket, meta.ShareID, ck); err == nil && len(rawText) <= 64*1024 {
				insp.CachedTextPreview = string(rawText)
			}
		}
	}
	return insp, ticket, nil
}

// DownloadLinkOptions 描述客户端下载与断点续传选项。
type DownloadLinkOptions struct {
	RawURL         string
	OutputDir      string
	Passcode       string
	DomainName     string
	DomainPassword string
	FileIndex      uint32
	ZipMode        bool
	ContentKey     []byte // 可选：域内 E2EE 解包后的 content_key
	ResumeTaskID   string // 可选：指定恢复的已有任务 ID
}

// DownloadLink 执行完整寻路（局域网直连 LAN → WebRTC P2P → 已开转发的服务端中转），均失败且未开转发返回 ERR_P2P_FAILED_RELAY_DISABLED。
func (e *Engine) DownloadLink(ctx context.Context, opts DownloadLinkOptions) (string, string, error) {
	resolved := e.resolveLinkInput(opts.RawURL)
	srvURL, token, hk, err := ParseShareLink(resolved)
	if err != nil {
		return "", "", err
	}
	meta, ticket, verifiedKey, err := fetchShareMetaWithOptionalVerify(ctx, srvURL, token, opts.Passcode, opts.DomainName, opts.DomainPassword)
	if err != nil {
		return "", "", err
	}
	if !meta.Unlocked {
		if meta.PasscodeRequired {
			return "", "", protocol.NewError(protocol.ErrPasscodeRequired)
		}
		return "", "", protocol.NewError(protocol.ErrDomainAuthRequired)
	}
	ck := opts.ContentKey
	if len(ck) != 32 {
		ck = hk
	}
	if len(ck) != 32 && len(verifiedKey) == 32 {
		ck = verifiedKey
	}
	if len(ck) != 32 {
		ck = e.resolveDomainContentKey(srvURL, token, meta.ShareID)
	}

	// 纯文本已暂存：直接 HTTP 获取（发布端离线仍可读）
	if meta.Kind == protocol.KindText && meta.TextCached {
		rawText, err := fetchCachedText(ctx, srvURL, token, ticket, meta.ShareID, ck)
		if err != nil {
			return "", "", err
		}
		name := meta.Title
		if meta.E2EEEnabled && len(ck) == 32 && meta.EncryptedManifest != "" {
			if m, err := crypto.DecryptManifest(ck, meta.ShareID, meta.EncryptedManifest); err == nil && m.Title != "" {
				name = m.Title
			}
		}
		if name == "" {
			name = "text"
		}
		if err := os.MkdirAll(opts.OutputDir, 0o755); err != nil {
			return "", "", err
		}
		savePath := filepath.Join(opts.OutputDir, name+".txt")
		if err := os.WriteFile(savePath, rawText, 0o644); err != nil {
			return "", "", err
		}
		return savePath, "text_cache", nil
	}

	if !meta.PublisherOnline {
		return "", "", protocol.NewError(protocol.ErrPublisherOffline)
	}

	var manifest protocol.Manifest
	if meta.E2EEEnabled {
		if len(ck) != 32 {
			return "", "", protocol.NewError(protocol.ErrBadRequest, "缺少 E2EE 解密密钥（请提供 #k= 链接、先加入对应加密域或输入域密码）")
		}
		m, err := crypto.DecryptManifest(ck, meta.ShareID, meta.EncryptedManifest)
		if err != nil {
			return "", "", err
		}
		manifest = *m
	} else if meta.Manifest != nil {
		manifest = *meta.Manifest
	}

	entry := protocol.ManifestEntry{Index: opts.FileIndex, Path: meta.Title, Size: meta.TotalSize}
	for _, it := range manifest.Entries {
		if it.Index == opts.FileIndex {
			entry = it
			break
		}
	}
	saveName := filepath.Base(entry.Path)
	if opts.ZipMode {
		base := manifest.Title
		if base == "" {
			base = meta.Title
		}
		if base == "" {
			base = "archive"
		}
		saveName = base + ".zip"
	}
	if saveName == "" || saveName == "." {
		saveName = "download.bin"
	}
	savePath := filepath.Join(opts.OutputDir, saveName)

	// 检查是否存在可断点续传的历史任务及 .part 文件
	var existingBM []byte
	var transferID string
	chunkSize := uint32(protocol.WebRTCChunkSize)
	resuming := false
	if opts.ResumeTaskID != "" {
		if prev, err := e.db.GetTransferTask(ctx, opts.ResumeTaskID); err == nil && prev != nil {
			transferID = prev.TaskID
			if prev.SavePath != "" {
				savePath = prev.SavePath
			}
			if !opts.ZipMode && len(prev.BitmapBlob) > 0 {
				if _, statErr := os.Stat(savePath + ".part"); statErr == nil {
					existingBM = prev.BitmapBlob
					if prev.ChunkSize > 0 {
						chunkSize = uint32(prev.ChunkSize)
					}
					resuming = true
				}
			}
		}
	} else if !opts.ZipMode {
		if prev, err := e.db.FindResumableTransfer(ctx, meta.ShareID, savePath); err == nil && prev != nil && len(prev.BitmapBlob) > 0 {
			if _, statErr := os.Stat(savePath + ".part"); statErr == nil {
				transferID = prev.TaskID
				existingBM = prev.BitmapBlob
				if prev.ChunkSize > 0 {
					chunkSize = uint32(prev.ChunkSize)
				}
				resuming = true
			}
		}
	}
	if transferID == "" {
		transferID = newID()
	}

	nowMs := time.Now().UnixMilli()
	initTransferred := int64(0)
	if resuming {
		initTransferred = transfer.CompletedBytes(existingBM, entry.Size, chunkSize)
	}
	task := &clientdb.TransferTaskRecord{
		TaskID:           transferID,
		Direction:        "download",
		ShareID:          meta.ShareID,
		ShareURL:         resolved,
		PeerNodeID:       meta.PublisherNodeID,
		Title:            saveName,
		SavePath:         savePath,
		TotalBytes:       entry.Size,
		TransferredBytes: initTransferred,
		ChunkSize:        int(chunkSize),
		BitmapBlob:       existingBM,
		Status:           "connecting",
		CreatedAt:        nowMs,
		UpdatedAt:        nowMs,
	}

	dlCtx, dlCancel := context.WithCancel(ctx)
	ctrl := &activeTransfer{cancel: dlCancel}
	optsCopy := opts
	optsCopy.RawURL = resolved
	optsCopy.OutputDir = filepath.Dir(savePath)
	optsCopy.ResumeTaskID = transferID
	e.mu.Lock()
	e.activeTransfers[transferID] = ctrl
	e.savedDownloadOpts[transferID] = optsCopy
	e.mu.Unlock()
	defer func() {
		dlCancel()
		e.mu.Lock()
		if cur, ok := e.activeTransfers[transferID]; ok && cur == ctrl {
			delete(e.activeTransfers, transferID)
		}
		e.mu.Unlock()
	}()

	saveTask := func(status, mode string, transferred int64, bm []byte, err error) {
		task.Status = status
		if mode != "" {
			task.TransportMode = mode
		}
		if transferred >= 0 {
			task.TransferredBytes = transferred
		}
		if bm != nil {
			task.BitmapBlob = bm
		}
		task.SpeedBps = ctrl.speedBps.Load()
		if status != "running" {
			task.SpeedBps = 0
		}
		if err != nil {
			var pe *protocol.ProtocolError
			if errors.As(err, &pe) {
				task.ErrorCode = pe.Code
				task.ErrorMessage = pe.Message
			} else {
				task.ErrorCode = protocol.ErrBadRequest
				task.ErrorMessage = err.Error()
			}
		} else {
			task.ErrorCode = ""
			task.ErrorMessage = ""
		}
		task.UpdatedAt = time.Now().UnixMilli()
		_ = e.db.SaveTransferTask(context.Background(), task)
		e.emit("transfer.updated", task)
	}
	saveTask("connecting", "", initTransferred, existingBM, nil)

	var lastEmit int64
	lastSampleTime := time.Now()
	lastSampleBytes := initTransferred
	makeDLOpts := func(cs uint32, autoChunk bool, maxMsgSize uint32, isWebRTC bool) transfer.DownloadOptions {
		task.ChunkSize = int(cs)
		return transfer.DownloadOptions{
			Ctx:                dlCtx,
			ShareID:            meta.ShareID,
			TransferID:         transferID,
			FileIndex:          opts.FileIndex,
			TotalSize:          entry.Size,
			ExpectedSHA:        entry.SHA256,
			ChunkSize:          cs,
			AutoChunkSize:      autoChunk,
			PreferredChunkSize: protocol.MaxChunkSize,
			MaxMessageSize:     maxMsgSize,
			IsWebRTC:           isWebRTC,
			OnChunkSize: func(negotiated uint32) {
				chunkSize = negotiated
				task.ChunkSize = int(negotiated)
			},
			SavePath:    savePath,
			E2EEEnabled: meta.E2EEEnabled,
			ContentKey:  ck,
			ExistingBM:  existingBM,
			ZipMode:     opts.ZipMode,
			OnProgress: func(transferred int64, bm []byte) {
				nowT := time.Now()
				cur := nowT.UnixMilli()
				if dt := nowT.Sub(lastSampleTime); dt >= 200*time.Millisecond {
					delta := transferred - lastSampleBytes
					if delta < 0 {
						delta = 0
					}
					ctrl.speedBps.Store(int64(float64(delta) / dt.Seconds()))
					lastSampleTime = nowT
					lastSampleBytes = transferred
				}
				if cur-lastEmit >= 200 || (entry.Size > 0 && transferred >= entry.Size) {
					lastEmit = cur
					saveTask("running", task.TransportMode, transferred, bm, nil)
				}
			},
		}
	}

	checkPausedOrCancelled := func(bm []byte) (bool, error) {
		if ctrl.paused.Load() {
			saveTask("paused", task.TransportMode, transfer.CompletedBytes(bm, entry.Size, uint32(task.ChunkSize)), bm, nil)
			return true, context.Canceled
		}
		if ctrl.cancelled.Load() {
			_ = os.Remove(savePath + ".part")
			saveTask("cancelled", task.TransportMode, -1, nil, nil)
			return true, context.Canceled
		}
		return false, nil
	}

	// 0. 优先尝试局域网直连（LAN：同域匿名 mDNS 加速 / 显式零服务器模式）
	if !e.disableLAN && !e.disableP2P && meta.PublisherNodeID != "" {
		if fc, err := e.tryDialLAN(dlCtx, meta); err == nil {
			defer fc.Close()
			lanCS := chunkSize
			if !resuming {
				lanCS = protocol.LANChunkSize
			}
			task.TransportMode = "lan"
			saveTask("running", "lan", initTransferred, existingBM, nil)
			bm, err := transfer.DownloadViaFrameConn(fc, makeDLOpts(lanCS, !resuming, 0, false))
			if err == nil {
				saveTask("completed", "lan", entry.Size, bm, nil)
				return savePath, "lan", nil
			}
			if handled, cerr := checkPausedOrCancelled(bm); handled {
				return "", "lan", cerr
			}
			if len(bm) > 0 && !opts.ZipMode && transfer.CompletedBytes(bm, entry.Size, chunkSize) > 0 {
				existingBM = bm
				resuming = true
			}
		}
	}

	// 1. 尝试客户端间公网 IPv6 / UPnP 直连 TCP+TLS，失败后自动回退至 16 通道并行大带宽 QUIC
	if !e.disableP2P {
		if fcs, mode, err := e.tryDialDirectOrQUIC(dlCtx, srvURL, token, ticket, meta); err == nil {
			defer func() {
				for _, c := range fcs {
					_ = c.Close()
				}
			}()
			task.TransportMode = mode
			saveTask("running", mode, -1, existingBM, nil)
			bm, derr := transfer.DownloadParallel(fcs, makeDLOpts(chunkSize, !resuming, 0, false))
			if derr == nil {
				saveTask("completed", mode, entry.Size, bm, nil)
				return savePath, mode, nil
			}
			if handled, cerr := checkPausedOrCancelled(bm); handled {
				return "", mode, cerr
			}
			if len(bm) > 0 && !opts.ZipMode && transfer.CompletedBytes(bm, entry.Size, chunkSize) > 0 {
				existingBM = bm
				resuming = true
			}
		}
	}

	// 2. 尝试 WebRTC P2P（兼容旧版发布端）
	if !e.disableP2P {
		if pc, err := e.dialWebRTCGuest(dlCtx, srvURL, token, ticket, meta); err == nil {
			defer pc.Close()
			task.TransportMode = "webrtc"
			saveTask("running", "webrtc", -1, existingBM, nil)
			bm, err := transfer.DownloadViaFrameConn(pc, makeDLOpts(chunkSize, !resuming, pc.MaxMessageSize(), true))
			if err == nil {
				saveTask("completed", "webrtc", entry.Size, bm, nil)
				return savePath, "webrtc", nil
			}
			if handled, cerr := checkPausedOrCancelled(bm); handled {
				return "", "webrtc", cerr
			}
			if len(bm) > 0 && !opts.ZipMode && transfer.CompletedBytes(bm, entry.Size, chunkSize) > 0 {
				existingBM = bm
				resuming = true
			}
		}
	}

	// 2. P2P 失败：尝试当前服务端或已连且开启转发的其他服务端容灾中转
	if meta.RelayEnabled {
		fc, err := dialRelayGuest(dlCtx, srvURL, token, ticket)
		if err != nil {
			if handled, cerr := checkPausedOrCancelled(existingBM); handled {
				return "", "relay", cerr
			}
			saveTask("failed", "relay", -1, existingBM, err)
			return "", "", err
		}
		defer fc.Close()
		saveTask("running", "relay", -1, existingBM, nil)
		bm, err := transfer.DownloadViaFrameConn(fc, makeDLOpts(chunkSize, false, 0, false))
		if err != nil {
			if handled, cerr := checkPausedOrCancelled(bm); handled {
				return "", "relay", cerr
			}
			saveTask("failed", "relay", -1, bm, err)
			return "", "", err
		}
		saveTask("completed", "relay", entry.Size, bm, nil)
		return savePath, "relay", nil
	}

	// 多服务端容灾：检查其他已连服务端是否同时托管该 share_id 且开启转发
	e.mu.RLock()
	candidates := make([]*ServerConn, 0, len(e.servers))
	for _, sc := range e.servers {
		if sc.IsConnected() && sc.Capabilities().RelayEnabled {
			candidates = append(candidates, sc)
		}
	}
	e.mu.RUnlock()
	for _, sc := range candidates {
		env, err := sc.Call(dlCtx, protocol.MsgRelayRequest, protocol.RelayRequestReq{
			ShareID:      meta.ShareID,
			TargetNodeID: meta.PublisherNodeID,
		})
		if err != nil {
			continue
		}
		var rs protocol.RelaySessionResp
		if json.Unmarshal(env.Payload, &rs) != nil {
			continue
		}
		fc, err := trelay.DialWSTunnel(dlCtx, sc.baseURL, rs.WSPath, rs.ReceiverTicket)
		if err != nil {
			continue
		}
		saveTask("running", "relay", -1, existingBM, nil)
		bm, err := transfer.DownloadViaFrameConn(fc, makeDLOpts(chunkSize, false, 0, false))
		_ = fc.Close()
		if err == nil {
			saveTask("completed", "relay", entry.Size, bm, nil)
			return savePath, "relay", nil
		}
		if handled, cerr := checkPausedOrCancelled(bm); handled {
			return "", "relay", cerr
		}
	}

	pe := protocol.NewError(protocol.ErrP2PFailedRelayDisabled)
	saveTask("failed", "", -1, existingBM, pe)
	return "", "", pe
}

// ListTransferTasks 返回全部传输任务，注入活跃任务的实时速率（speed_bps）并探测本地 .part 文件。
func (e *Engine) ListTransferTasks(ctx context.Context) ([]clientdb.TransferTaskRecord, error) {
	tasks, err := e.db.ListTransferTasks(ctx)
	if err != nil {
		return nil, err
	}
	e.mu.RLock()
	for i := range tasks {
		if at, ok := e.activeTransfers[tasks[i].TaskID]; ok {
			tasks[i].SpeedBps = at.speedBps.Load()
		}
	}
	e.mu.RUnlock()
	for i := range tasks {
		if tasks[i].Status != "completed" && tasks[i].SavePath != "" {
			if info, statErr := os.Stat(tasks[i].SavePath + ".part"); statErr == nil && !info.IsDir() {
				tasks[i].HasPartFile = true
			}
		}
	}
	return tasks, nil
}

// DeleteTransferTask 移除传输任务记录；若任务仍在运行则拒绝，deleteFile=true 时同步删除未完成的 .part 文件。
func (e *Engine) DeleteTransferTask(ctx context.Context, taskID string, deleteFile bool) error {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return protocol.NewError(protocol.ErrBadRequest, "task_id 不能为空")
	}
	e.mu.RLock()
	_, active := e.activeTransfers[taskID]
	e.mu.RUnlock()
	if active {
		return protocol.NewError(protocol.ErrBadRequest, "任务正在传输中，请先暂停或取消后再移除")
	}
	rec, err := e.db.GetTransferTask(ctx, taskID)
	if err != nil {
		return err
	}
	if rec == nil {
		return nil
	}
	if deleteFile && rec.SavePath != "" {
		if err := os.Remove(rec.SavePath + ".part"); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("删除本地未完成文件失败: %w", err)
		}
	}
	if err := e.db.DeleteTransferTask(ctx, taskID); err != nil {
		return err
	}
	e.mu.Lock()
	delete(e.savedDownloadOpts, taskID)
	e.mu.Unlock()
	return nil
}

// PauseTransfer 暂停正在进行的下载任务（保留 .part 文件与分片位图以供断点续传）。
func (e *Engine) PauseTransfer(taskID string) error {
	e.mu.RLock()
	at, ok := e.activeTransfers[taskID]
	e.mu.RUnlock()
	if !ok {
		return protocol.NewError(protocol.ErrBadRequest, "任务当前未在运行中")
	}
	at.paused.Store(true)
	at.cancel()
	return nil
}

// CancelTransfer 取消传输任务并清理未完成的 .part 文件。
func (e *Engine) CancelTransfer(ctx context.Context, taskID string) error {
	e.mu.RLock()
	at, ok := e.activeTransfers[taskID]
	e.mu.RUnlock()
	if ok {
		at.cancelled.Store(true)
		at.cancel()
		return nil
	}
	rec, err := e.db.GetTransferTask(ctx, taskID)
	if err != nil || rec == nil {
		return protocol.NewError(protocol.ErrBadRequest, "未找到传输任务")
	}
	if rec.SavePath != "" {
		_ = os.Remove(rec.SavePath + ".part")
	}
	rec.Status = "cancelled"
	rec.UpdatedAt = time.Now().UnixMilli()
	_ = e.db.SaveTransferTask(ctx, rec)
	e.emit("transfer.updated", rec)
	return nil
}

// ResumeTransfer 恢复已暂停或失败的下载任务（自动复用历史分片位图断点续传）。
func (e *Engine) ResumeTransfer(ctx context.Context, taskID string) error {
	rec, err := e.db.GetTransferTask(ctx, taskID)
	if err != nil || rec == nil {
		return protocol.NewError(protocol.ErrBadRequest, "未找到传输任务")
	}
	if rec.Status != "paused" && rec.Status != "failed" {
		return protocol.NewError(protocol.ErrBadRequest, "仅支持恢复已暂停或失败的传输任务")
	}
	e.mu.RLock()
	savedOpts, hasSaved := e.savedDownloadOpts[taskID]
	e.mu.RUnlock()
	if !hasSaved {
		savedOpts = DownloadLinkOptions{
			RawURL:       rec.ShareURL,
			OutputDir:    filepath.Dir(rec.SavePath),
			ResumeTaskID: taskID,
		}
	} else {
		savedOpts.ResumeTaskID = taskID
	}
	go func() {
		_, _, _ = e.DownloadLink(e.ctx, savedOpts)
	}()
	return nil
}

// tryDialLAN 按同域匿名 mDNS 摘要匹配（或显式零服务器模式）尝试局域网直连发布端。
func (e *Engine) tryDialLAN(ctx context.Context, meta *protocol.PublicShareResp) (*lan.TLSFrameConn, error) {
	if e.lanDiscovery == nil {
		return nil, errors.New("未配置局域网发现器")
	}
	browseCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	endpoints, err := e.lanDiscovery.Browse(browseCtx)
	if err != nil || len(endpoints) == 0 {
		return nil, errors.New("未发现局域网对端")
	}
	authKeys := e.collectDomainAuthKeys()
	e.mu.RLock()
	openMode := e.lanOpen
	pin := e.lanPin
	selfPort := 0
	if e.lanSrv != nil {
		selfPort = e.lanSrv.Port()
	}
	e.mu.RUnlock()

	for _, ep := range endpoints {
		if ep.Port <= 0 || ep.Host == "" {
			continue
		}
		if selfPort > 0 && ep.Port == selfPort && (ep.Host == "127.0.0.1" || ep.Host == "::1" || ep.Host == "localhost") {
			continue
		}
		matched := false
		if ep.Mode == "domain" && lan.MatchDomainTag(ep, authKeys) {
			matched = true
		} else if ep.Mode == "lan-open" && openMode {
			matched = true
		}
		if !matched {
			continue
		}
		dialCtx, dCancel := context.WithTimeout(ctx, 2*time.Second)
		addr := net.JoinHostPort(ep.Host, strconv.Itoa(ep.Port))
		fc, _, derr := lan.DialPeer(dialCtx, addr, meta.PublisherNodeID, e.nodeID, e.pub, e.priv, pin)
		dCancel()
		if derr == nil {
			return fc, nil
		}
	}
	return nil, errors.New("局域网直连未命中目标发布端")
}

func (e *Engine) collectDomainAuthKeys() [][]byte {
	e.mu.RLock()
	defer e.mu.RUnlock()
	var keys [][]byte
	for _, sc := range e.servers {
		sc.mu.RLock()
		for _, dr := range sc.joinedDomains {
			if len(dr.authKey) > 0 {
				keys = append(keys, dr.authKey)
			}
		}
		sc.mu.RUnlock()
	}
	return keys
}

// LANPort 返回当前本地局域网 TLS 监听端口（未启动返回 0）。
func (e *Engine) LANPort() int {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.lanSrv == nil {
		return 0
	}
	return e.lanSrv.Port()
}

// BrowseLANPeers 扫描局域网内的同域加速节点与零服务器直连节点。
func (e *Engine) BrowseLANPeers(ctx context.Context) ([]LANPeerView, error) {
	if e.lanDiscovery == nil {
		return nil, nil
	}
	bCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	endpoints, err := e.lanDiscovery.Browse(bCtx)
	if err != nil {
		return nil, err
	}
	authKeys := e.collectDomainAuthKeys()
	selfPort := e.LANPort()
	out := make([]LANPeerView, 0, len(endpoints))
	for _, ep := range endpoints {
		if selfPort > 0 && ep.Port == selfPort && (ep.Host == "127.0.0.1" || ep.Host == "::1" || ep.Host == "localhost") {
			continue
		}
		matched := ep.Mode == "domain" && lan.MatchDomainTag(ep, authKeys)
		if ep.Mode == "domain" && !matched {
			continue
		}
		out = append(out, LANPeerView{
			Mode:          ep.Mode,
			Host:          ep.Host,
			Port:          ep.Port,
			Nickname:      ep.Nickname,
			MatchedDomain: matched,
		})
	}
	return out, nil
}

func (e *Engine) dialWebRTCGuest(ctx context.Context, srvURL, token, ticket string, meta *protocol.PublicShareResp) (*webrtc.PeerConn, error) {
	wsHeaders := http.Header{}
	if ticket != "" {
		wsHeaders.Set("Authorization", "Bearer "+ticket)
	}
	dialer := websocket.Dialer{HandshakeTimeout: 8 * time.Second}
	conn, _, err := dialer.DialContext(ctx, toWSURL(srvURL, "/api/v1/public/shares/"+url.PathEscape(token)+"/signal"), wsHeaders)
	if err != nil {
		return nil, err
	}
	sessionID := newID()
	var writeMu sync.Mutex
	sendEnv := func(msgType string, payload any) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return conn.WriteJSON(&protocol.Envelope{V: 1, Type: msgType, TS: time.Now().UnixMilli(), Payload: mustJSON(payload)})
	}
	pc, err := webrtc.NewOfferer(meta.ICEServers, webrtc.SignalSender{
		SendSDP: func(msgType, sdp string) error {
			return sendEnv(msgType, protocol.RTCSDPPayload{SessionID: sessionID, ShareID: meta.ShareID, SDP: sdp})
		},
		SendICE: func(cand protocol.RTCCandidate) error {
			return sendEnv(protocol.MsgRTCICE, protocol.RTCICEPayload{SessionID: sessionID, ShareID: meta.ShareID, Candidate: cand})
		},
	})
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	go func() {
		defer conn.Close()
		for {
			var env protocol.Envelope
			if err := conn.ReadJSON(&env); err != nil {
				return
			}
			switch env.Type {
			case protocol.MsgRTCAnswer:
				var p protocol.RTCSDPPayload
				if json.Unmarshal(env.Payload, &p) == nil {
					_ = pc.SetAnswer(p.SDP)
				}
			case protocol.MsgRTCICE:
				var p protocol.RTCICEPayload
				if json.Unmarshal(env.Payload, &p) == nil {
					_ = pc.AddICECandidate(p.Candidate)
				}
			}
		}
	}()
	waitCtx, cancel := context.WithTimeout(ctx, protocol.DefaultWebRTCTimeout)
	defer cancel()
	if err := pc.WaitOpen(waitCtx); err != nil {
		_ = pc.Close()
		return nil, err
	}
	return pc, nil
}

func dialRelayGuest(ctx context.Context, srvURL, token, ticket string) (*trelay.WSFrameConn, error) {
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(srvURL, "/")+"/api/v1/public/shares/"+url.PathEscape(token)+"/relay-sessions", nil)
	if err != nil {
		return nil, err
	}
	if ticket != "" {
		req.Header.Set("Authorization", "Bearer "+ticket)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, parseHTTPError(resp.Body, resp.StatusCode)
	}
	var rs protocol.RelaySessionResp
	if err := json.NewDecoder(resp.Body).Decode(&rs); err != nil {
		return nil, err
	}
	return trelay.DialWSTunnel(ctx, srvURL, rs.WSPath, rs.ReceiverTicket)
}

func fetchShareMetaWithOptionalVerify(ctx context.Context, srvURL, token, passcode, domainName, domainPassword string) (*protocol.PublicShareResp, string, []byte, error) {
	meta, err := fetchMeta(ctx, srvURL, token, "")
	if err != nil {
		return nil, "", nil, err
	}
	needVerify := !meta.Unlocked || (meta.E2EEEnabled && meta.DomainKeyUnlockAvailable && domainName != "" && domainPassword != "")
	if !needVerify {
		return meta, "", nil, nil
	}
	if passcode == "" && domainPassword == "" {
		return meta, "", nil, nil
	}
	vreq := protocol.PublicVerifyReq{Passcode: passcode}
	var domainE2EEKey []byte
	if (meta.DomainAuthRequired || meta.DomainKeyUnlockAvailable) && domainName != "" && domainPassword != "" {
		ak, ek, err := crypto.DeriveDomainKeys(meta.CanonicalServerOrigin, domainName, domainPassword)
		if err != nil {
			return nil, "", nil, err
		}
		vreq.DomainName = domainName
		vreq.DomainAuthKey = base64.RawURLEncoding.EncodeToString(ak)
		domainE2EEKey = ek
	}
	body, _ := json.Marshal(vreq)
	req, _ := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(srvURL, "/")+"/api/v1/public/shares/"+url.PathEscape(token)+"/verify", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", nil, parseHTTPError(resp.Body, resp.StatusCode)
	}
	var vr protocol.PublicVerifyResp
	if err := json.NewDecoder(resp.Body).Decode(&vr); err != nil {
		return nil, "", nil, err
	}
	meta2, err := fetchMeta(ctx, srvURL, token, vr.AccessTicket)
	if err != nil {
		return nil, "", nil, err
	}
	var unwrappedKey []byte
	if len(domainE2EEKey) == 32 {
		wk := vr.WrappedKey
		wd := vr.WrappedDomain
		sid := vr.ShareID
		if wk == "" {
			wk = meta2.WrappedKey
		}
		if wd == "" {
			wd = meta2.WrappedDomain
		}
		if wd == "" {
			wd = domainName
		}
		if sid == "" {
			sid = meta2.ShareID
		}
		if wk != "" && sid != "" {
			if ck, uerr := crypto.UnwrapDomainKey(domainE2EEKey, wk, sid, wd); uerr == nil {
				unwrappedKey = ck
			}
		}
	}
	return meta2, vr.AccessTicket, unwrappedKey, nil
}

func fetchMeta(ctx context.Context, srvURL, token, ticket string) (*protocol.PublicShareResp, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(srvURL, "/")+"/api/v1/public/shares/"+url.PathEscape(token), nil)
	if ticket != "" {
		req.Header.Set("Authorization", "Bearer "+ticket)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, parseHTTPError(resp.Body, resp.StatusCode)
	}
	var meta protocol.PublicShareResp
	if err := json.NewDecoder(resp.Body).Decode(&meta); err != nil {
		return nil, err
	}
	return &meta, nil
}

func fetchCachedText(ctx context.Context, srvURL, token, ticket, shareID string, ck []byte) ([]byte, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(srvURL, "/")+"/api/v1/public/shares/"+url.PathEscape(token)+"/text", nil)
	if ticket != "" {
		req.Header.Set("Authorization", "Bearer "+ticket)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, parseHTTPError(resp.Body, resp.StatusCode)
	}
	var tr protocol.PublicTextResp
	if err := json.NewDecoder(resp.Body).Decode(&tr); err != nil {
		return nil, err
	}
	raw, err := base64.StdEncoding.DecodeString(tr.ContentBase64)
	if err != nil {
		return nil, err
	}
	if tr.IsEncrypted {
		if len(ck) != 32 {
			return nil, protocol.NewError(protocol.ErrBadRequest, "缺少 E2EE 解密密钥（#k=）")
		}
		return crypto.DecryptText(ck, shareID, tr.MimeType, raw)
	}
	return raw, nil
}

func parseHTTPError(r io.Reader, status int) error {
	var body struct {
		Error *protocol.ProtocolError `json:"error"`
	}
	_ = json.NewDecoder(r).Decode(&body)
	if body.Error != nil && body.Error.Code != "" {
		return body.Error
	}
	return fmt.Errorf("服务端返回 HTTP %d", status)
}

// ToggleLANOpenMode 显式开关零服务器局域网直连模式。
func (e *Engine) ToggleLANOpenMode(enable bool, pin string) (int, error) {
	if err := e.restartLANServer(enable, pin, enable); err != nil {
		return 0, err
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.lanSrv != nil {
		return e.lanSrv.Port(), nil
	}
	return 0, nil
}

func (e *Engine) LANOpenEnabled() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.lanOpen
}

func (e *Engine) restartLANServer(openMode bool, pin string, forceAdvertise bool) error {
	e.mu.Lock()
	old := e.lanSrv
	e.lanOpen = openMode
	e.lanPin = pin
	var authKeys [][]byte
	for _, sc := range e.servers {
		sc.mu.RLock()
		for _, dr := range sc.joinedDomains {
			if len(dr.authKey) > 0 {
				authKeys = append(authKeys, dr.authKey)
			}
		}
		sc.mu.RUnlock()
	}
	e.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	adv := forceAdvertise || len(authKeys) > 0
	srv, err := lan.StartServer(e.nodeID, e.pub, e.priv, openMode, e.nickname, pin, authKeys, adv, func(peerNodeID string, fc *lan.TLSFrameConn) {
		defer fc.Close()
		// 局域网入站帧处理器：按首帧 META_REQ 的 share_id 查找分享
		mf, err := fc.RecvFrame()
		if err != nil || mf.MsgType != protocol.FrameMetaReq {
			return
		}
		var req protocol.MetaReqPayload
		_ = json.Unmarshal(mf.Payload, &req)
		prov, _, _, _, err := e.buildProvider(nil, req.ShareID)
		if err != nil {
			if pe, ok := err.(*protocol.ProtocolError); ok {
				if f, ferr := protocol.NewJSONFrame(protocol.FrameTransferErr, mf.StreamID, pe); ferr == nil {
					_ = fc.SendFrame(f)
				}
			}
			return
		}
		_ = transfer.ServeFrameConnWithFirst(fc, mf, prov)
	})
	if err != nil {
		return err
	}
	e.mu.Lock()
	e.lanSrv = srv
	e.mu.Unlock()
	return nil
}

func scanLocalPaths(paths []string) ([]sourceFileMeta, protocol.Manifest, int64, string, error) {
	if len(paths) == 0 {
		return nil, protocol.Manifest{}, 0, "", protocol.NewError(protocol.ErrBadRequest, "请至少指定一个文件或文件夹")
	}
	var sources []sourceFileMeta
	var entries []protocol.ManifestEntry
	var total int64
	var idx uint32
	for _, p := range paths {
		abs, err := filepath.Abs(p)
		if err != nil {
			return nil, protocol.Manifest{}, 0, "", err
		}
		st, err := os.Stat(abs)
		if err != nil {
			return nil, protocol.Manifest{}, 0, "", protocol.NewError(protocol.ErrSourceFileMissing)
		}
		if st.IsDir() {
			base := filepath.Base(abs)
			err = filepath.WalkDir(abs, func(cur string, d fs.DirEntry, werr error) error {
				if werr != nil || d.IsDir() {
					return werr
				}
				info, err := d.Info()
				if err != nil {
					return err
				}
				rel, _ := filepath.Rel(abs, cur)
				rel = filepath.ToSlash(filepath.Join(base, rel))
				h, _ := hashFile(cur)
				sources = append(sources, sourceFileMeta{Path: cur, Name: rel, Size: info.Size(), MTime: info.ModTime().UnixMilli()})
				entries = append(entries, protocol.ManifestEntry{Index: idx, Path: rel, Size: info.Size(), Mime: mime.TypeByExtension(filepath.Ext(cur)), SHA256: h})
				total += info.Size()
				idx++
				return nil
			})
			if err != nil {
				return nil, protocol.Manifest{}, 0, "", err
			}
		} else {
			h, _ := hashFile(abs)
			name := filepath.Base(abs)
			sources = append(sources, sourceFileMeta{Path: abs, Name: name, Size: st.Size(), MTime: st.ModTime().UnixMilli()})
			entries = append(entries, protocol.ManifestEntry{Index: idx, Path: name, Size: st.Size(), Mime: mime.TypeByExtension(filepath.Ext(abs)), SHA256: h})
			total += st.Size()
			idx++
		}
	}
	singleSHA := ""
	if len(entries) == 1 {
		singleSHA = entries[0].SHA256
	}
	return sources, protocol.Manifest{Entries: entries}, total, singleSHA, nil
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// DefaultCLIDataDir 与 DefaultGUIDataDir 确保 GUI 与 CLI 默认数据目录完全隔离。
func DefaultCLIDataDir() string {
	return defaultRoleDir("cli")
}

func DefaultGUIDataDir() string {
	return defaultRoleDir("gui")
}

func defaultRoleDir(role string) string {
	if runtime.GOOS == "windows" {
		if app := os.Getenv("APPDATA"); app != "" {
			return filepath.Join(app, "multi-share", role)
		}
	}
	if runtime.GOOS == "darwin" {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, "Library", "Application Support", "multi-share", role)
		}
	}
	if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
		return filepath.Join(xdg, "multi-share", role)
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "share", "multi-share", role)
}
