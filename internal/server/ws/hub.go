package ws

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/iGwkang/multi-share/internal/crypto"
	"github.com/iGwkang/multi-share/internal/server/config"
	"github.com/iGwkang/multi-share/internal/server/relay"
	"github.com/iGwkang/multi-share/internal/storage/serverdb"
	"github.com/iGwkang/multi-share/pkg/protocol"
)

// ClientSession 表示一个已通过控制面 WS 接入的在线客户端。
type ClientSession struct {
	conn       *websocket.Conn
	writeMu    sync.Mutex
	mu         sync.RWMutex
	nodeID     string
	nickname   string
	platform   string
	authed     bool
	remoteAddr string
	origin     string
	joinedAt   int64
	lastSeen   time.Time
	domains    map[string]bool

	// 握手挑战（单次消费）
	nonce     string
	nonceExp  time.Time
	nonceUsed bool
}

func (c *ClientSession) sendEnvelope(env *protocol.Envelope) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
	return c.conn.WriteJSON(env)
}

func (c *ClientSession) sendEvent(msgType string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return c.sendEnvelope(&protocol.Envelope{
		V:       protocol.ProtocolVersion,
		Type:    msgType,
		TS:      time.Now().UnixMilli(),
		Payload: raw,
	})
}

func (c *ClientSession) sendOK(id string, payload any) error {
	var raw json.RawMessage
	if payload != nil {
		var err error
		raw, err = json.Marshal(payload)
		if err != nil {
			return err
		}
	}
	ok := true
	return c.sendEnvelope(&protocol.Envelope{
		V:       protocol.ProtocolVersion,
		ID:      id,
		Type:    protocol.MsgResp,
		TS:      time.Now().UnixMilli(),
		OK:      &ok,
		Payload: raw,
	})
}

func (c *ClientSession) sendErr(id string, pe *protocol.ProtocolError) error {
	ok := false
	return c.sendEnvelope(&protocol.Envelope{
		V:     protocol.ProtocolVersion,
		ID:    id,
		Type:  protocol.MsgResp,
		TS:    time.Now().UnixMilli(),
		OK:    &ok,
		Error: pe,
	})
}

func (c *ClientSession) hasDomain(name string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.domains[name]
}

// GuestSink 定义访客 WebRTC 信令 WS 接收回包的回调。
type GuestSink struct {
	Send func(msgType string, payload any) error
}

// OnlineNodeInfo 供管理后台展示的在线节点快照。
type OnlineNodeInfo struct {
	NodeID     string   `json:"node_id"`
	Nickname   string   `json:"nickname"`
	Platform   string   `json:"platform"`
	Domains    []string `json:"domains"`
	JoinedAt   int64    `json:"joined_at"`
	RemoteAddr string   `json:"remote_addr"`
}

// Hub 为控制面 WebSocket 注册、域路由与信令转发中枢。
type Hub struct {
	version string
	cfg     *config.Config
	db      *serverdb.DB
	relay   *relay.Manager

	mu      sync.RWMutex
	nodes   map[string]*ClientSession
	domains map[string]map[string]*ClientSession // domainName -> nodeID -> session
	guests  map[string]*GuestSink                // guestID -> sink

	OnShareRevokeTickets func(shareToken string)
}

func NewHub(version string, cfg *config.Config, db *serverdb.DB, rm *relay.Manager) *Hub {
	return &Hub{
		version: version,
		cfg:     cfg,
		db:      db,
		relay:   rm,
		nodes:   make(map[string]*ClientSession),
		domains: make(map[string]map[string]*ClientSession),
		guests:  make(map[string]*GuestSink),
	}
}

// IsNodeOnline 检查指定节点当前是否在线。
func (h *Hub) IsNodeOnline(nodeID string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	_, ok := h.nodes[nodeID]
	return ok
}

// ActiveDomainsMap 返回当前存在至少一个在线成员的域集合。
func (h *Hub) ActiveDomainsMap() map[string]bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make(map[string]bool, len(h.domains))
	for name, m := range h.domains {
		if len(m) > 0 {
			out[name] = true
		}
	}
	return out
}

// DomainOnlineCount 返回指定域当前在线人数。
func (h *Hub) DomainOnlineCount(name string) int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.domains[name])
}

// OnlineNodes 返回在线节点列表（不含任何私钥或票据）。
func (h *Hub) OnlineNodes() []OnlineNodeInfo {
	h.mu.RLock()
	defer h.mu.RUnlock()
	list := make([]OnlineNodeInfo, 0, len(h.nodes))
	for _, s := range h.nodes {
		s.mu.RLock()
		ds := make([]string, 0, len(s.domains))
		for dn := range s.domains {
			ds = append(ds, dn)
		}
		list = append(list, OnlineNodeInfo{
			NodeID:     s.nodeID,
			Nickname:   s.nickname,
			Platform:   s.platform,
			Domains:    ds,
			JoinedAt:   s.joinedAt,
			RemoteAddr: s.remoteAddr,
		})
		s.mu.RUnlock()
	}
	return list
}

// SendToNode 向指定在线节点发送控制面事件。
func (h *Hub) SendToNode(nodeID, msgType string, payload any) error {
	h.mu.RLock()
	sess, ok := h.nodes[nodeID]
	h.mu.RUnlock()
	if !ok {
		return protocol.NewError(protocol.ErrPublisherOffline)
	}
	return sess.sendEvent(msgType, payload)
}

// BroadcastCapabilities 向所有在线节点广播最新服务端能力（如热开关转发）。
func (h *Hub) BroadcastCapabilities() {
	caps := h.cfg.BuildCapabilities(h.version, nil)
	h.mu.RLock()
	sessions := make([]*ClientSession, 0, len(h.nodes))
	for _, s := range h.nodes {
		sessions = append(sessions, s)
	}
	h.mu.RUnlock()
	for _, s := range sessions {
		_ = s.sendEvent(protocol.MsgServerCapabilitiesUpdated, caps)
	}
}

// NotifyExpired 向关联域在线节点广播 share.expired。
func (h *Hub) NotifyExpired(items []serverdb.ExpiredShareInfo) {
	for _, it := range items {
		if h.OnShareRevokeTickets != nil {
			h.OnShareRevokeTickets(it.ShareToken)
		}
		evt := protocol.ShareExpiredEvent{ShareID: it.ShareID, Reason: it.Reason}
		for _, dn := range it.Domains {
			h.broadcastDomain(dn, "", protocol.MsgShareExpired, evt)
		}
	}
}

// RegisterGuest / UnregisterGuest 管理访客信令 WS 路由。
func (h *Hub) RegisterGuest(guestID string, sink *GuestSink) {
	h.mu.Lock()
	h.guests[guestID] = sink
	h.mu.Unlock()
}

func (h *Hub) UnregisterGuest(guestID string) {
	h.mu.Lock()
	delete(h.guests, guestID)
	h.mu.Unlock()
}

func (h *Hub) routeRTC(targetID, msgType string, payload any) error {
	h.mu.RLock()
	node, isNode := h.nodes[targetID]
	guest, isGuest := h.guests[targetID]
	h.mu.RUnlock()
	if isNode {
		return node.sendEvent(msgType, payload)
	}
	if isGuest {
		return guest.Send(msgType, payload)
	}
	return protocol.NewError(protocol.ErrPublisherOffline)
}

// HandleWS 处理客户端控制面 WebSocket 接入。
func (h *Hub) HandleWS(w http.ResponseWriter, r *http.Request) {
	if tok := h.cfg.Auth.ServerToken; tok != "" {
		got := r.Header.Get("X-Server-Token")
		if subtle.ConstantTimeCompare([]byte(got), []byte(tok)) != 1 {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": protocol.NewError(protocol.ErrServerTokenInvalid)})
			return
		}
	}
	upgrader := websocket.Upgrader{
		CheckOrigin:     func(r *http.Request) bool { return true },
		ReadBufferSize:  64 * 1024,
		WriteBufferSize: 64 * 1024,
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	sess := &ClientSession{
		conn:       conn,
		remoteAddr: h.cfg.ClientIP(r),
		origin:     h.cfg.CanonicalOrigin(r),
		lastSeen:   time.Now(),
		domains:    make(map[string]bool),
	}
	defer h.cleanupSession(sess)

	conn.SetReadLimit(4 * 1024 * 1024)
	for {
		_ = conn.SetReadDeadline(time.Now().Add(protocol.DefaultHeartbeatTimeout))
		var env protocol.Envelope
		if err := conn.ReadJSON(&env); err != nil {
			return
		}
		sess.lastSeen = time.Now()
		if env.V != protocol.ProtocolVersion {
			_ = sess.sendErr(env.ID, protocol.NewError(protocol.ErrUnsupportedVersion))
			continue
		}
		h.dispatch(r.Context(), sess, &env)
	}
}

func (h *Hub) cleanupSession(s *ClientSession) {
	_ = s.conn.Close()
	if !s.authed {
		return
	}
	h.mu.Lock()
	if cur, ok := h.nodes[s.nodeID]; ok && cur == s {
		delete(h.nodes, s.nodeID)
	}
	s.mu.RLock()
	joined := make([]string, 0, len(s.domains))
	for dn := range s.domains {
		joined = append(joined, dn)
	}
	s.mu.RUnlock()
	removedDomains := make([]string, 0, len(joined))
	for _, dn := range joined {
		if dm, ok := h.domains[dn]; ok {
			if cur, exists := dm[s.nodeID]; exists && cur == s {
				delete(dm, s.nodeID)
				removedDomains = append(removedDomains, dn)
				if len(dm) == 0 {
					delete(h.domains, dn)
				}
			}
		}
	}
	h.mu.Unlock()

	now := time.Now().UnixMilli()
	for _, dn := range removedDomains {
		_ = h.db.TouchDomain(context.Background(), dn, now)
		h.broadcastDomain(dn, s.nodeID, protocol.MsgPeerOffline, protocol.PeerOfflineEvent{
			DomainName: dn,
			NodeID:     s.nodeID,
		})
	}
}

func (h *Hub) broadcastDomain(domainName, excludeNodeID, msgType string, payload any) {
	h.mu.RLock()
	dm := h.domains[domainName]
	targets := make([]*ClientSession, 0, len(dm))
	for nid, s := range dm {
		if nid == excludeNodeID {
			continue
		}
		targets = append(targets, s)
	}
	h.mu.RUnlock()
	for _, s := range targets {
		_ = s.sendEvent(msgType, payload)
	}
}

func (h *Hub) dispatch(ctx context.Context, s *ClientSession, env *protocol.Envelope) {
	switch env.Type {
	case protocol.MsgPing:
		var p protocol.PingPayload
		_ = json.Unmarshal(env.Payload, &p)
		_ = s.sendOK(env.ID, protocol.PongPayload{Seq: p.Seq, ServerTime: time.Now().UnixMilli()})
		return
	case protocol.MsgClientHello:
		h.handleHello(s, env)
		return
	case protocol.MsgClientAuth:
		h.handleAuth(ctx, s, env)
		return
	case protocol.MsgClientGoodbye:
		_ = s.sendOK(env.ID, map[string]bool{"bye": true})
		_ = s.conn.Close()
		return
	}

	if !s.authed {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrUnauthorized))
		return
	}

	switch env.Type {
	case protocol.MsgDomainJoin:
		h.handleDomainJoin(ctx, s, env)
	case protocol.MsgDomainLeave:
		h.handleDomainLeave(ctx, s, env)
	case protocol.MsgSharePublish:
		h.handleSharePublish(ctx, s, env)
	case protocol.MsgShareUpdate:
		h.handleShareUpdate(ctx, s, env)
	case protocol.MsgShareRenew:
		h.handleShareRenew(ctx, s, env)
	case protocol.MsgShareDelete:
		h.handleShareDelete(ctx, s, env)
	case protocol.MsgShareSync:
		h.handleShareSync(ctx, s, env)
	case protocol.MsgShareDownloadAcquire:
		h.handleDownloadAcquire(ctx, s, env)
	case protocol.MsgShareDownloadRelease:
		h.handleDownloadRelease(ctx, s, env)
	case protocol.MsgRTCOffer, protocol.MsgRTCAnswer:
		h.handleRTCSDP(s, env)
	case protocol.MsgRTCICE:
		h.handleRTCICE(s, env)
	case protocol.MsgDirectOffer, protocol.MsgDirectAnswer:
		h.handleDirectSignal(s, env)
	case protocol.MsgRelayRequest:
		h.handleRelayRequest(ctx, s, env)
	default:
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest, "未知消息类型: "+env.Type))
	}
}

func (h *Hub) handleHello(s *ClientSession, env *protocol.Envelope) {
	var req protocol.ClientHello
	if err := json.Unmarshal(env.Payload, &req); err != nil {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest))
		return
	}
	nonce, err := crypto.RandomToken(24)
	if err != nil {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest))
		return
	}
	now := time.Now()
	s.mu.Lock()
	s.platform = req.Platform
	s.nickname = req.Nickname
	s.nonce = nonce
	s.nonceExp = now.Add(protocol.DefaultHandshakeNonceTTLSec * time.Second)
	s.nonceUsed = false
	s.mu.Unlock()

	_ = s.sendOK(env.ID, protocol.ServerChallenge{
		Nonce:                 nonce,
		ServerTime:            now.UnixMilli(),
		CanonicalServerOrigin: s.origin,
		NonceTTLSec:           protocol.DefaultHandshakeNonceTTLSec,
	})
}

func (h *Hub) handleAuth(ctx context.Context, s *ClientSession, env *protocol.Envelope) {
	var req protocol.ClientAuth
	if err := json.Unmarshal(env.Payload, &req); err != nil {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest))
		return
	}
	now := time.Now()
	s.mu.Lock()
	nonce := s.nonce
	expired := s.nonceUsed || nonce == "" || now.After(s.nonceExp)
	s.nonceUsed = true // 单次消费
	s.mu.Unlock()

	if expired {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrAuthNonceExpired))
		_ = s.conn.Close()
		return
	}
	skew := now.UnixMilli() - req.TS
	if skew < -protocol.MaxClockSkewMs || skew > protocol.MaxClockSkewMs {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrAuthNonceExpired))
		_ = s.conn.Close()
		return
	}
	if _, err := crypto.VerifyHandshake(req.PublicKey, req.NodeID, nonce, req.TS, s.origin, req.Signature); err != nil {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrAuthSignatureInvalid))
		_ = s.conn.Close()
		return
	}

	nick := req.Nickname
	if nick == "" {
		nick = req.NodeID[:8]
	}
	nodeRec, err := h.db.UpsertNode(ctx, req.NodeID, req.PublicKey, nick, req.PublicProfileToken, now.UnixMilli(), func() (string, error) {
		return crypto.RandomToken(18)
	})
	if err != nil {
		if pe, ok := err.(*protocol.ProtocolError); ok {
			_ = s.sendErr(env.ID, pe)
		} else {
			_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest, err.Error()))
		}
		return
	}

	s.mu.Lock()
	s.nodeID = nodeRec.NodeID
	s.nickname = nodeRec.Nickname
	if req.Platform != "" {
		s.platform = req.Platform
	}
	s.authed = true
	s.joinedAt = now.UnixMilli()
	s.mu.Unlock()

	h.mu.Lock()
	if old, ok := h.nodes[nodeRec.NodeID]; ok && old != s {
		_ = old.conn.Close()
	}
	h.nodes[nodeRec.NodeID] = s
	h.mu.Unlock()

	_ = s.sendOK(env.ID, protocol.ServerWelcome{
		NodeID:                nodeRec.NodeID,
		PublicProfileToken:    nodeRec.PublicProfileToken,
		CanonicalServerOrigin: s.origin,
		Capabilities:          h.cfg.BuildCapabilities(h.version, nil),
	})
}

func (h *Hub) handleDomainJoin(ctx context.Context, s *ClientSession, env *protocol.Envelope) {
	var req protocol.DomainJoinReq
	if err := json.Unmarshal(env.Payload, &req); err != nil {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest))
		return
	}
	name, err := protocol.NormalizeAndValidateDomain(req.DomainName)
	if err != nil {
		_ = s.sendErr(env.ID, err.(*protocol.ProtocolError))
		return
	}
	now := time.Now().UnixMilli()
	dom, err := h.db.GetDomain(ctx, name)
	if err != nil {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest, err.Error()))
		return
	}
	if !h.cfg.IsDomainAllowed(name, dom != nil) {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrDomainCreateForbidden))
		return
	}
	created := false
	if dom == nil {
		ph := ""
		if req.HasPassword {
			rawKey, err := base64.RawURLEncoding.DecodeString(req.DomainAuthKey)
			if err != nil || len(rawKey) != 32 {
				_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest, "domain_auth_key 格式无效"))
				return
			}
			ph, err = crypto.HashArgon2idPHC(rawKey)
			if err != nil {
				_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest, err.Error()))
				return
			}
		}
		dom = &serverdb.DomainRecord{
			Name:         name,
			HasPassword:  req.HasPassword,
			PasswordHash: ph,
			CreatedAt:    now,
			LastActiveAt: now,
			IdleTTLDays:  h.cfg.Domain.IdleTTLDays,
		}
		if err := h.db.CreateDomain(ctx, dom); err != nil {
			_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest, err.Error()))
			return
		}
		created = true
	} else {
		if h.cfg.Domain.MaxPeersPerDomain > 0 && h.DomainOnlineCount(name) >= h.cfg.Domain.MaxPeersPerDomain {
			_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrDomainFull))
			return
		}
		if !dom.HasPassword && req.HasPassword {
			_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrDomainHasNoPassword))
			return
		}
		if dom.HasPassword && !req.HasPassword {
			_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrDomainRequiresPassword))
			return
		}
		if dom.HasPassword {
			rawKey, err := base64.RawURLEncoding.DecodeString(req.DomainAuthKey)
			if err != nil || len(rawKey) != 32 {
				_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrDomainInvalidPassword))
				return
			}
			ok, err := crypto.VerifyArgon2idPHC(rawKey, dom.PasswordHash)
			if err != nil || !ok {
				_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrDomainInvalidPassword))
				return
			}
		}
		_ = h.db.TouchDomain(ctx, name, now)
	}

	// 登记内存域成员
	s.mu.Lock()
	s.domains[name] = true
	s.mu.Unlock()
	h.mu.Lock()
	if h.domains[name] == nil {
		h.domains[name] = make(map[string]*ClientSession)
	}
	h.domains[name][s.nodeID] = s
	peers := make([]protocol.PeerInfo, 0, len(h.domains[name]))
	for _, peer := range h.domains[name] {
		peers = append(peers, protocol.PeerInfo{
			NodeID:   peer.nodeID,
			Nickname: peer.nickname,
			Platform: peer.platform,
		})
	}
	h.mu.Unlock()

	shares, err := h.db.ListDomainShares(ctx, name, now)
	if err != nil {
		slog.Warn("查询域内分享失败", "domain", name, "err", err)
	}
	views := make([]protocol.DomainShareView, 0, len(shares))
	for i := range shares {
		views = append(views, h.toDomainShareView(&shares[i], name, s.origin))
	}

	_ = s.sendOK(env.ID, protocol.DomainJoinResp{
		DomainName:  name,
		HasPassword: dom.HasPassword,
		Created:     created,
		Peers:       peers,
		Shares:      views,
	})
	// 通知域内其他成员
	h.broadcastDomain(name, s.nodeID, protocol.MsgPeerOnline, protocol.PeerOnlineEvent{
		DomainName: name,
		NodeID:     s.nodeID,
		Nickname:   s.nickname,
		Platform:   s.platform,
	})
}

func (h *Hub) handleDomainLeave(ctx context.Context, s *ClientSession, env *protocol.Envelope) {
	var req protocol.DomainLeaveReq
	if err := json.Unmarshal(env.Payload, &req); err != nil {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest))
		return
	}
	name := req.DomainName
	s.mu.Lock()
	delete(s.domains, name)
	s.mu.Unlock()
	h.mu.Lock()
	if dm, ok := h.domains[name]; ok {
		delete(dm, s.nodeID)
		if len(dm) == 0 {
			delete(h.domains, name)
		}
	}
	h.mu.Unlock()
	_ = h.db.TouchDomain(ctx, name, time.Now().UnixMilli())
	h.broadcastDomain(name, s.nodeID, protocol.MsgPeerOffline, protocol.PeerOfflineEvent{
		DomainName: name,
		NodeID:     s.nodeID,
	})
	_ = s.sendOK(env.ID, map[string]string{"domain_name": name})
}

func (h *Hub) validateSharePolicies(ctx context.Context, s *ClientSession, visibility string, domains []string, e2ee bool, wrappedKeys map[string]string, publicProfile bool, requireDomainAuth bool, authDomainName string) error {
	if !protocol.ValidateVisibility(visibility) {
		return protocol.NewError(protocol.ErrBadRequest, "无效的可见范围")
	}
	if visibility == protocol.VisibilityLinkOnly {
		if publicProfile {
			return protocol.NewError(protocol.ErrPublicProfileNotAllowed)
		}
		if requireDomainAuth {
			return protocol.NewError(protocol.ErrBadRequest, "仅链接可见分享无法要求域密码校验")
		}
		return nil
	}
	hasPasswordDomain := false
	authDomainValid := authDomainName == ""
	for _, dn := range domains {
		if !s.hasDomain(dn) {
			return protocol.NewError(protocol.ErrDomainNotJoined)
		}
		dom, err := h.db.GetDomain(ctx, dn)
		if err != nil || dom == nil {
			return protocol.NewError(protocol.ErrDomainNotJoined)
		}
		if dom.HasPassword {
			hasPasswordDomain = true
			if dn == authDomainName {
				authDomainValid = true
			}
		} else if e2ee {
			return protocol.NewError(protocol.ErrE2EERequiresDomainPwd)
		}
		if e2ee && (wrappedKeys == nil || wrappedKeys[dn] == "") {
			return protocol.NewError(protocol.ErrBadRequest, "E2EE 域内分享缺少 wrapped_key: "+dn)
		}
	}
	if publicProfile && (e2ee || requireDomainAuth || hasPasswordDomain) {
		return protocol.NewError(protocol.ErrPublicProfileNotAllowed)
	}
	if requireDomainAuth && (!hasPasswordDomain || !authDomainValid) {
		return protocol.NewError(protocol.ErrBadRequest, "指定的校验域必须是已绑定且有密码的域")
	}
	return nil
}

func (h *Hub) handleSharePublish(ctx context.Context, s *ClientSession, env *protocol.Envelope) {
	var req protocol.SharePublishReq
	if err := json.Unmarshal(env.Payload, &req); err != nil {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest))
		return
	}
	if req.ShareID == "" || !protocol.ValidateKind(req.Kind) {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest, "share_id 或 kind 无效"))
		return
	}
	if err := h.validateSharePolicies(ctx, s, req.VisibilityMode, req.Domains, req.E2EEEnabled, req.DomainWrappedKeys, req.PublicProfileVisible, req.RequireDomainAuth, req.AuthDomainName); err != nil {
		_ = s.sendErr(env.ID, err.(*protocol.ProtocolError))
		return
	}

	now := time.Now().UnixMilli()
	updatedAt := req.UpdatedAt
	if updatedAt == 0 {
		updatedAt = now
	}

	// E2EE 强制清空明文 title 与 sha256
	title := req.Title
	sha := req.SHA256
	manifestJSON := `{"entries":[]}`
	if req.E2EEEnabled {
		title = ""
		sha = ""
		if req.EncryptedManifest == "" {
			_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest, "E2EE 分享必须提供 encrypted_manifest"))
			return
		}
		raw, _ := json.Marshal(protocol.EncryptedManifestWrapper{V: 1, Enc: req.EncryptedManifest})
		manifestJSON = string(raw)
	} else if req.Manifest != nil {
		raw, _ := json.Marshal(req.Manifest)
		manifestJSON = string(raw)
	}

	passcodeHash := ""
	if req.Passcode != "" {
		var err error
		passcodeHash, err = crypto.HashArgon2idPHC([]byte(req.Passcode))
		if err != nil {
			_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest, err.Error()))
			return
		}
	}

	var cachedText *serverdb.CachedTextRecord
	if req.Kind == protocol.KindText && req.TextPayload != nil {
		tc := h.cfg.SnapshotTextCache()
		if tc.Enabled {
			blob, err := base64.StdEncoding.DecodeString(req.TextPayload.ContentBase64)
			if err != nil {
				blob, err = base64.RawURLEncoding.DecodeString(req.TextPayload.ContentBase64)
			}
			if err != nil {
				_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest, "text_payload base64 无效"))
				return
			}
			if tc.MaxBytes > 0 && int64(len(blob)) > tc.MaxBytes {
				_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrTextTooLarge))
				return
			}
			mime := req.TextPayload.MimeType
			if mime == "" {
				mime = "text/plain; charset=utf-8"
			}
			cachedText = &serverdb.CachedTextRecord{
				ShareID:     req.ShareID,
				ContentBlob: blob,
				ContentSize: int64(len(blob)),
				MimeType:    mime,
				IsEncrypted: req.TextPayload.IsEncrypted || req.E2EEEnabled,
				ExpiresAt:   req.ExpiresAt,
			}
		}
	}

	tok, err := crypto.RandomToken(18)
	if err != nil {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest))
		return
	}
	rec := &serverdb.ShareRecord{
		ShareID:              req.ShareID,
		ShareToken:           tok,
		NodeID:               s.nodeID,
		Nickname:             s.nickname,
		Kind:                 req.Kind,
		Title:                title,
		TotalSize:            req.TotalSize,
		FileCount:            req.FileCount,
		SHA256:               sha,
		ManifestJSON:         manifestJSON,
		VisibilityMode:       req.VisibilityMode,
		PublicProfileVisible: req.PublicProfileVisible,
		E2EEEnabled:          req.E2EEEnabled,
		PasscodeHash:         passcodeHash,
		RequireDomainAuth:    req.RequireDomainAuth,
		AuthDomainName:       req.AuthDomainName,
		MaxDownloads:         req.MaxDownloads,
		CreatedAt:            now,
		UpdatedAt:            updatedAt,
		ExpiresAt:            req.ExpiresAt,
		Domains:              req.Domains,
		DomainWrappedKeys:    req.DomainWrappedKeys,
	}
	saved, err := h.db.PublishShare(ctx, rec, cachedText, h.cfg.SnapshotTextCache().TotalQuotaBytes)
	if err != nil {
		if pe, ok := err.(*protocol.ProtocolError); ok {
			_ = s.sendErr(env.ID, pe)
		} else {
			_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest, err.Error()))
		}
		return
	}

	baseURL := s.origin + "/s/" + saved.ShareToken
	_ = s.sendOK(env.ID, protocol.SharePublishResp{
		ShareID:      saved.ShareID,
		ShareToken:   saved.ShareToken,
		ShareBaseURL: baseURL,
		TextCached:   saved.TextCached,
		Status:       saved.Status,
		UpdatedAt:    saved.UpdatedAt,
	})
	// 向绑定域广播 upsert
	if saved.VisibilityMode != protocol.VisibilityLinkOnly {
		for _, dn := range saved.Domains {
			h.broadcastDomain(dn, s.nodeID, protocol.MsgShareUpsert, protocol.ShareUpsertEvent{
				DomainName: dn,
				Share:      h.toDomainShareView(saved, dn, s.origin),
			})
		}
	}
}

func (h *Hub) handleShareUpdate(ctx context.Context, s *ClientSession, env *protocol.Envelope) {
	var req protocol.ShareUpdateReq
	if err := json.Unmarshal(env.Payload, &req); err != nil {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest))
		return
	}
	cur, err := h.db.GetShareByID(ctx, req.ShareID)
	if err != nil || cur == nil {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrShareNotFound))
		return
	}
	if cur.NodeID != s.nodeID {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrForbidden))
		return
	}
	if err := h.validateSharePolicies(ctx, s, req.VisibilityMode, req.Domains, cur.E2EEEnabled, req.DomainWrappedKeys, req.PublicProfileVisible, req.RequireDomainAuth, req.AuthDomainName); err != nil {
		_ = s.sendErr(env.ID, err.(*protocol.ProtocolError))
		return
	}
	var passcodeHash *string
	if req.Passcode != nil {
		ph := ""
		if *req.Passcode != "" {
			ph, err = crypto.HashArgon2idPHC([]byte(*req.Passcode))
			if err != nil {
				_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest))
				return
			}
		}
		passcodeHash = &ph
	}
	if req.UpdatedAt == 0 {
		req.UpdatedAt = time.Now().UnixMilli()
	}
	oldDomains, updated, err := h.db.UpdateShare(ctx, s.nodeID, &req, passcodeHash)
	if err != nil {
		if pe, ok := err.(*protocol.ProtocolError); ok {
			_ = s.sendErr(env.ID, pe)
		} else {
			_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest, err.Error()))
		}
		return
	}
	_ = s.sendOK(env.ID, protocol.SharePublishResp{
		ShareID:      updated.ShareID,
		ShareToken:   updated.ShareToken,
		ShareBaseURL: s.origin + "/s/" + updated.ShareToken,
		TextCached:   updated.TextCached,
		Status:       updated.Status,
		UpdatedAt:    updated.UpdatedAt,
	})
	// 通知移除域和当前域
	newSet := make(map[string]bool)
	for _, dn := range updated.Domains {
		newSet[dn] = true
		h.broadcastDomain(dn, s.nodeID, protocol.MsgShareUpsert, protocol.ShareUpsertEvent{
			DomainName: dn,
			Share:      h.toDomainShareView(updated, dn, s.origin),
		})
	}
	for _, dn := range oldDomains {
		if !newSet[dn] {
			h.broadcastDomain(dn, s.nodeID, protocol.MsgShareRemove, protocol.ShareRemoveEvent{
				DomainName: dn,
				ShareID:    updated.ShareID,
			})
		}
	}
}

func (h *Hub) handleShareRenew(ctx context.Context, s *ClientSession, env *protocol.Envelope) {
	var req protocol.ShareRenewReq
	if err := json.Unmarshal(env.Payload, &req); err != nil {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest))
		return
	}
	if req.UpdatedAt == 0 {
		req.UpdatedAt = time.Now().UnixMilli()
	}
	var cachedText *serverdb.CachedTextRecord
	if req.TextPayload != nil {
		tc := h.cfg.SnapshotTextCache()
		if tc.Enabled {
			blob, err := base64.StdEncoding.DecodeString(req.TextPayload.ContentBase64)
			if err != nil {
				blob, err = base64.RawURLEncoding.DecodeString(req.TextPayload.ContentBase64)
			}
			if err == nil {
				if tc.MaxBytes > 0 && int64(len(blob)) > tc.MaxBytes {
					_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrTextTooLarge))
					return
				}
				mime := req.TextPayload.MimeType
				if mime == "" {
					mime = "text/plain; charset=utf-8"
				}
				cachedText = &serverdb.CachedTextRecord{
					ShareID:     req.ShareID,
					ContentBlob: blob,
					ContentSize: int64(len(blob)),
					MimeType:    mime,
					IsEncrypted: req.TextPayload.IsEncrypted,
					ExpiresAt:   req.ExpiresAt,
				}
			}
		}
	}
	renewed, err := h.db.RenewShare(ctx, s.nodeID, &req, cachedText, h.cfg.SnapshotTextCache().TotalQuotaBytes)
	if err != nil {
		if pe, ok := err.(*protocol.ProtocolError); ok {
			_ = s.sendErr(env.ID, pe)
		} else {
			_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest, err.Error()))
		}
		return
	}
	_ = s.sendOK(env.ID, protocol.SharePublishResp{
		ShareID:      renewed.ShareID,
		ShareToken:   renewed.ShareToken,
		ShareBaseURL: s.origin + "/s/" + renewed.ShareToken,
		TextCached:   renewed.TextCached,
		Status:       renewed.Status,
		UpdatedAt:    renewed.UpdatedAt,
	})
	for _, dn := range renewed.Domains {
		h.broadcastDomain(dn, s.nodeID, protocol.MsgShareUpsert, protocol.ShareUpsertEvent{
			DomainName: dn,
			Share:      h.toDomainShareView(renewed, dn, s.origin),
		})
	}
}

func (h *Hub) handleShareDelete(ctx context.Context, s *ClientSession, env *protocol.Envelope) {
	var req protocol.ShareDeleteReq
	if err := json.Unmarshal(env.Payload, &req); err != nil {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest))
		return
	}
	domains, token, err := h.db.DeleteShare(ctx, s.nodeID, req.ShareID)
	if err != nil {
		if pe, ok := err.(*protocol.ProtocolError); ok {
			_ = s.sendErr(env.ID, pe)
		} else {
			_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest, err.Error()))
		}
		return
	}
	if h.OnShareRevokeTickets != nil && token != "" {
		h.OnShareRevokeTickets(token)
	}
	for _, dn := range domains {
		h.broadcastDomain(dn, s.nodeID, protocol.MsgShareRemove, protocol.ShareRemoveEvent{
			DomainName: dn,
			ShareID:    req.ShareID,
		})
	}
	_ = s.sendOK(env.ID, map[string]string{"share_id": req.ShareID})
}

func (h *Hub) handleShareSync(ctx context.Context, s *ClientSession, env *protocol.Envelope) {
	var req protocol.ShareSyncReq
	if err := json.Unmarshal(env.Payload, &req); err != nil {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest))
		return
	}
	if len(req.Items) > protocol.MaxSyncBatchSize {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest, "单批 share.sync 最多 500 条"))
		return
	}
	resp, err := h.db.SyncShares(ctx, s.nodeID, req.Items)
	if err != nil {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest, err.Error()))
		return
	}
	_ = s.sendOK(env.ID, resp)
}

func (h *Hub) handleDownloadAcquire(ctx context.Context, s *ClientSession, env *protocol.Envelope) {
	var req protocol.ShareDownloadAcquireReq
	if err := json.Unmarshal(env.Payload, &req); err != nil {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest))
		return
	}
	exhausted, shareToken, domains, err := h.db.AcquireDownload(ctx, s.nodeID, req.ShareID, req.TransferID, time.Now().UnixMilli())
	if err != nil {
		if pe, ok := err.(*protocol.ProtocolError); ok {
			_ = s.sendErr(env.ID, pe)
		} else {
			_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest, err.Error()))
		}
		return
	}
	_ = s.sendOK(env.ID, map[string]any{"acquired": true, "exhausted": exhausted})
	if exhausted {
		h.NotifyExpired([]serverdb.ExpiredShareInfo{{
			ShareID:    req.ShareID,
			ShareToken: shareToken,
			Reason:     "download_limit_reached",
			Domains:    domains,
		}})
	}
}

func (h *Hub) handleDownloadRelease(ctx context.Context, s *ClientSession, env *protocol.Envelope) {
	var req protocol.ShareDownloadReleaseReq
	if err := json.Unmarshal(env.Payload, &req); err != nil {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest))
		return
	}
	if err := h.db.ReleaseDownload(ctx, s.nodeID, req.ShareID, req.TransferID); err != nil {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest, err.Error()))
		return
	}
	_ = s.sendOK(env.ID, map[string]bool{"released": true})
}

func (h *Hub) handleRTCSDP(s *ClientSession, env *protocol.Envelope) {
	var p protocol.RTCSDPPayload
	if err := json.Unmarshal(env.Payload, &p); err != nil || p.TargetNodeID == "" {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest))
		return
	}
	p.FromID = s.nodeID
	if err := h.routeRTC(p.TargetNodeID, env.Type, p); err != nil {
		_ = s.sendErr(env.ID, err.(*protocol.ProtocolError))
		return
	}
	_ = s.sendOK(env.ID, map[string]bool{"forwarded": true})
}

func (h *Hub) handleRTCICE(s *ClientSession, env *protocol.Envelope) {
	var p protocol.RTCICEPayload
	if err := json.Unmarshal(env.Payload, &p); err != nil || p.TargetNodeID == "" {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest))
		return
	}
	p.FromID = s.nodeID
	_ = h.routeRTC(p.TargetNodeID, env.Type, p)
	_ = s.sendOK(env.ID, map[string]bool{"forwarded": true})
}

func (h *Hub) handleDirectSignal(s *ClientSession, env *protocol.Envelope) {
	var p protocol.DirectSignalPayload
	if err := json.Unmarshal(env.Payload, &p); err != nil || p.TargetNodeID == "" {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest))
		return
	}
	p.FromID = s.nodeID
	if err := h.routeRTC(p.TargetNodeID, env.Type, p); err != nil {
		_ = s.sendErr(env.ID, err.(*protocol.ProtocolError))
		return
	}
	_ = s.sendOK(env.ID, map[string]bool{"forwarded": true})
}

func (h *Hub) handleRelayRequest(ctx context.Context, s *ClientSession, env *protocol.Envelope) {
	var req protocol.RelayRequestReq
	if err := json.Unmarshal(env.Payload, &req); err != nil {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrBadRequest))
		return
	}
	sh, err := h.db.GetShareByID(ctx, req.ShareID)
	if err != nil || sh == nil {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrShareNotFound))
		return
	}
	if err := serverdb.CheckShareActive(sh, time.Now().UnixMilli()); err != nil {
		_ = s.sendErr(env.ID, err.(*protocol.ProtocolError))
		return
	}
	if !h.IsNodeOnline(sh.NodeID) {
		_ = s.sendErr(env.ID, protocol.NewError(protocol.ErrPublisherOffline))
		return
	}
	rs, err := h.relay.CreateSession(sh.ShareID, sh.ShareToken, sh.NodeID, protocol.RelayModeWSTunnel)
	if err != nil {
		_ = s.sendErr(env.ID, err.(*protocol.ProtocolError))
		return
	}
	_ = h.SendToNode(sh.NodeID, protocol.MsgRelayOpen, protocol.RelayOpenEvent{
		RelaySessionID:  rs.ID,
		PublisherTicket: rs.PublisherTicket,
		ShareID:         sh.ShareID,
		ShareToken:      sh.ShareToken,
		Mode:            protocol.RelayModeWSTunnel,
		ExpiresInSec:    protocol.DefaultRelayTicketTTLSec,
	})
	_ = s.sendOK(env.ID, protocol.RelaySessionResp{
		RelaySessionID: rs.ID,
		ReceiverTicket: rs.ReceiverTicket,
		WSPath:         "/api/v1/relay/" + rs.ID,
		ExpiresInSec:   protocol.DefaultRelayTicketTTLSec,
	})
}

func (h *Hub) toDomainShareView(rec *serverdb.ShareRecord, domainName, origin string) protocol.DomainShareView {
	wk := ""
	if rec.DomainWrappedKeys != nil {
		wk = rec.DomainWrappedKeys[domainName]
	}
	return protocol.DomainShareView{
		ShareID:           rec.ShareID,
		ShareToken:        rec.ShareToken,
		ShareBaseURL:      origin + "/s/" + rec.ShareToken,
		NodeID:            rec.NodeID,
		Nickname:          rec.Nickname,
		PublisherOnline:   h.IsNodeOnline(rec.NodeID),
		Kind:              rec.Kind,
		Title:             rec.Title,
		TotalSize:         rec.TotalSize,
		FileCount:         rec.FileCount,
		SHA256:            rec.SHA256,
		ManifestJSON:      rec.ManifestJSON,
		E2EEEnabled:       rec.E2EEEnabled,
		WrappedKey:        wk,
		HasPasscode:       rec.PasscodeHash != "",
		RequireDomainAuth: rec.RequireDomainAuth,
		MaxDownloads:      rec.MaxDownloads,
		DownloadCount:     rec.DownloadCount,
		TextCached:        rec.TextCached,
		CreatedAt:         rec.CreatedAt,
		UpdatedAt:         rec.UpdatedAt,
		ExpiresAt:         rec.ExpiresAt,
	}
}
