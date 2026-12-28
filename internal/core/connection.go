package core

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/rand"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/iGwkang/multi-share/internal/crypto"
	"github.com/iGwkang/multi-share/pkg/protocol"
	"github.com/oklog/ulid/v2"
)

// ServerConn 管理客户端到单个 mshare-server 的控制面 WebSocket 连接。
type ServerConn struct {
	engine     *Engine
	serverID   string
	name       string
	baseURL    string
	serverTok  string
	origin     string
	caps       protocol.ServerCapabilities
	connected  atomic.Bool

	mu           sync.RWMutex
	conn         *websocket.Conn
	writeMu      sync.Mutex
	pending      map[string]chan *protocol.Envelope
	joinedDomains map[string]*domainRuntime
	closed       bool
	cancel       context.CancelFunc
}

type domainRuntime struct {
	domainName  string
	hasPassword bool
	authKey     []byte
	e2eeKey     []byte
	peers       map[string]protocol.PeerInfo
	shares      map[string]protocol.DomainShareView
}

func newID() string {
	return ulid.Make().String()
}

func toWSURL(baseURL, path string) string {
	u := strings.TrimRight(baseURL, "/")
	if strings.HasPrefix(u, "https://") {
		u = "wss://" + strings.TrimPrefix(u, "https://")
	} else if strings.HasPrefix(u, "http://") {
		u = "ws://" + strings.TrimPrefix(u, "http://")
	}
	return u + path
}

func (sc *ServerConn) Start(parentCtx context.Context) {
	ctx, cancel := context.WithCancel(parentCtx)
	sc.cancel = cancel
	go sc.runLoop(ctx)
}

func (sc *ServerConn) Stop() {
	sc.mu.Lock()
	sc.closed = true
	cancel := sc.cancel
	conn := sc.conn
	sc.mu.Unlock()
	if conn != nil {
		_ = sc.sendRaw(&protocol.Envelope{
			V:       protocol.ProtocolVersion,
			ID:      newID(),
			Type:    protocol.MsgClientGoodbye,
			TS:      time.Now().UnixMilli(),
			Payload: []byte(`{"reason":"shutdown"}`),
		})
		_ = conn.Close()
	}
	if cancel != nil {
		cancel()
	}
}

func (sc *ServerConn) IsConnected() bool {
	return sc.connected.Load()
}

func (sc *ServerConn) Capabilities() protocol.ServerCapabilities {
	sc.mu.RLock()
	defer sc.mu.RUnlock()
	return sc.caps
}

func (sc *ServerConn) CanonicalOrigin() string {
	sc.mu.RLock()
	defer sc.mu.RUnlock()
	if sc.origin != "" {
		return sc.origin
	}
	if o, err := crypto.CanonicalServerOrigin(sc.baseURL); err == nil {
		return o
	}
	return sc.baseURL
}

func (sc *ServerConn) runLoop(ctx context.Context) {
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		err := sc.connectAndServe(ctx)
		sc.connected.Store(false)
		sc.failPending(errors.New("连接已断开"))
		sc.engine.emit("server.disconnected", map[string]any{"server_id": sc.serverID, "err": errString(err)})

		sc.mu.RLock()
		closed := sc.closed
		sc.mu.RUnlock()
		if closed || ctx.Err() != nil {
			return
		}
		jitter := 0.8 + rand.Float64()*0.4
		wait := time.Duration(float64(backoff) * jitter)
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return
		}
		backoff *= 2
		if backoff > 30*time.Second {
			backoff = 30 * time.Second
		}
	}
}

func (sc *ServerConn) ConnectOnce(ctx context.Context) error {
	headers := http.Header{}
	if sc.serverTok != "" {
		headers.Set("X-Server-Token", sc.serverTok)
	}
	dialer := websocket.Dialer{HandshakeTimeout: 10 * time.Second}
	conn, resp, err := dialer.DialContext(ctx, toWSURL(sc.baseURL, "/api/v1/ws"), headers)
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusUnauthorized {
			return protocol.NewError(protocol.ErrServerTokenInvalid)
		}
		return err
	}
	sc.mu.Lock()
	sc.conn = conn
	sc.mu.Unlock()

	if err := sc.handshake(conn); err != nil {
		_ = conn.Close()
		return err
	}
	sc.connected.Store(true)
	sc.engine.emit("server.connected", map[string]any{"server_id": sc.serverID, "capabilities": sc.Capabilities()})
	return nil
}

func (sc *ServerConn) connectAndServe(ctx context.Context) error {
	if err := sc.ConnectOnce(ctx); err != nil {
		return err
	}
	sc.mu.RLock()
	conn := sc.conn
	sc.mu.RUnlock()

	// 后台自动重放域加入与两阶段对账
	go func() {
		sc.engine.onServerReconnected(ctx, sc)
	}()

	// 心跳保活
	hbCtx, hbCancel := context.WithCancel(ctx)
	defer hbCancel()
	go func() {
		var seq uint64
		ticker := time.NewTicker(protocol.DefaultHeartbeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-hbCtx.Done():
				return
			case <-ticker.C:
				seq++
				_ = sc.sendRaw(&protocol.Envelope{
					V:       protocol.ProtocolVersion,
					ID:      newID(),
					Type:    protocol.MsgPing,
					TS:      time.Now().UnixMilli(),
					Payload: mustJSON(protocol.PingPayload{Seq: seq}),
				})
			}
		}
	}()

	for {
		var env protocol.Envelope
		if err := conn.ReadJSON(&env); err != nil {
			return err
		}
		if env.Type == protocol.MsgResp && env.ID != "" {
			sc.mu.Lock()
			ch, ok := sc.pending[env.ID]
			if ok {
				delete(sc.pending, env.ID)
			}
			sc.mu.Unlock()
			if ok {
				cp := env
				ch <- &cp
			}
			continue
		}
		sc.handleEvent(&env)
	}
}

func (sc *ServerConn) handshake(conn *websocket.Conn) error {
	pubB64 := base64.RawURLEncoding.EncodeToString(sc.engine.pub)
	// 1. client.hello
	helloEnv := &protocol.Envelope{
		V:    protocol.ProtocolVersion,
		ID:   newID(),
		Type: protocol.MsgClientHello,
		TS:   time.Now().UnixMilli(),
		Payload: mustJSON(protocol.ClientHello{
			ClientVersion: Version,
			Platform:      sc.engine.platform,
			Nickname:      sc.engine.nickname,
			PublicKey:     pubB64,
		}),
	}
	if err := conn.WriteJSON(helloEnv); err != nil {
		return err
	}
	var chResp protocol.Envelope
	if err := conn.ReadJSON(&chResp); err != nil {
		return err
	}
	if chResp.OK != nil && !*chResp.OK {
		if chResp.Error != nil {
			return chResp.Error
		}
		return protocol.NewError(protocol.ErrUnauthorized)
	}
	var ch protocol.ServerChallenge
	if err := json.Unmarshal(chResp.Payload, &ch); err != nil {
		return err
	}

	// 2. Ed25519 签名并发送 client.auth
	ts := time.Now().UnixMilli()
	sig := crypto.SignHandshake(sc.engine.priv, ch.Nonce, ts, ch.CanonicalServerOrigin)
	authEnv := &protocol.Envelope{
		V:    protocol.ProtocolVersion,
		ID:   newID(),
		Type: protocol.MsgClientAuth,
		TS:   ts,
		Payload: mustJSON(protocol.ClientAuth{
			NodeID:             sc.engine.nodeID,
			PublicKey:          pubB64,
			Nickname:           sc.engine.nickname,
			Platform:           sc.engine.platform,
			TS:                 ts,
			Signature:          sig,
			PublicProfileToken: sc.engine.profileToken,
		}),
	}
	if err := conn.WriteJSON(authEnv); err != nil {
		return err
	}
	var wResp protocol.Envelope
	if err := conn.ReadJSON(&wResp); err != nil {
		return err
	}
	if wResp.OK != nil && !*wResp.OK {
		if wResp.Error != nil {
			return wResp.Error
		}
		return protocol.NewError(protocol.ErrAuthSignatureInvalid)
	}
	var welcome protocol.ServerWelcome
	if err := json.Unmarshal(wResp.Payload, &welcome); err != nil {
		return err
	}

	sc.mu.Lock()
	sc.origin = welcome.CanonicalServerOrigin
	sc.caps = welcome.Capabilities
	sc.mu.Unlock()

	capsJSON, _ := json.Marshal(welcome.Capabilities)
	_ = sc.engine.db.UpdateServerStatus(context.Background(), sc.serverID, string(capsJSON), time.Now().UnixMilli())
	return nil
}

func (sc *ServerConn) sendRaw(env *protocol.Envelope) error {
	sc.mu.RLock()
	conn := sc.conn
	sc.mu.RUnlock()
	if conn == nil {
		return protocol.NewError(protocol.ErrPublisherOffline, "未连接到服务端")
	}
	sc.writeMu.Lock()
	defer sc.writeMu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
	return conn.WriteJSON(env)
}

// Call 发送请求并等待匹配的 resp 响应。
func (sc *ServerConn) Call(ctx context.Context, msgType string, payload any) (*protocol.Envelope, error) {
	if !sc.connected.Load() {
		return nil, protocol.NewError(protocol.ErrPublisherOffline, "尚未连接到服务端: "+sc.name)
	}
	id := newID()
	ch := make(chan *protocol.Envelope, 1)
	sc.mu.Lock()
	sc.pending[id] = ch
	sc.mu.Unlock()

	env := &protocol.Envelope{
		V:       protocol.ProtocolVersion,
		ID:      id,
		Type:    msgType,
		TS:      time.Now().UnixMilli(),
		Payload: mustJSON(payload),
	}
	if err := sc.sendRaw(env); err != nil {
		sc.mu.Lock()
		delete(sc.pending, id)
		sc.mu.Unlock()
		return nil, err
	}
	select {
	case resp := <-ch:
		if resp.OK != nil && !*resp.OK {
			if resp.Error != nil {
				return nil, resp.Error
			}
			return nil, protocol.NewError(protocol.ErrBadRequest)
		}
		return resp, nil
	case <-ctx.Done():
		sc.mu.Lock()
		delete(sc.pending, id)
		sc.mu.Unlock()
		return nil, ctx.Err()
	}
}

func (sc *ServerConn) SendEvent(msgType string, payload any) error {
	return sc.sendRaw(&protocol.Envelope{
		V:       protocol.ProtocolVersion,
		ID:      newID(),
		Type:    msgType,
		TS:      time.Now().UnixMilli(),
		Payload: mustJSON(payload),
	})
}

func (sc *ServerConn) failPending(err error) {
	sc.mu.Lock()
	pending := sc.pending
	sc.pending = make(map[string]chan *protocol.Envelope)
	sc.mu.Unlock()
	ok := false
	for _, ch := range pending {
		ch <- &protocol.Envelope{OK: &ok, Error: protocol.NewError(protocol.ErrPublisherOffline, err.Error())}
	}
}

func (sc *ServerConn) handleEvent(env *protocol.Envelope) {
	switch env.Type {
	case protocol.MsgServerCapabilitiesUpdated:
		var caps protocol.ServerCapabilities
		if err := json.Unmarshal(env.Payload, &caps); err == nil {
			sc.mu.Lock()
			sc.caps = caps
			sc.mu.Unlock()
			raw, _ := json.Marshal(caps)
			_ = sc.engine.db.UpdateServerStatus(context.Background(), sc.serverID, string(raw), time.Now().UnixMilli())
			sc.engine.emit("server.capabilities.updated", map[string]any{"server_id": sc.serverID, "capabilities": caps})
		}
	case protocol.MsgPeerOnline:
		var evt protocol.PeerOnlineEvent
		if json.Unmarshal(env.Payload, &evt) == nil {
			sc.mu.Lock()
			if dr := sc.joinedDomains[evt.DomainName]; dr != nil {
				dr.peers[evt.NodeID] = protocol.PeerInfo{NodeID: evt.NodeID, Nickname: evt.Nickname, Platform: evt.Platform}
				for sid, sh := range dr.shares {
					if sh.NodeID == evt.NodeID && !sh.PublisherOnline {
						sh.PublisherOnline = true
						dr.shares[sid] = sh
					}
				}
			}
			sc.mu.Unlock()
			sc.engine.emit("peer.online", map[string]any{"server_id": sc.serverID, "event": evt})
		}
	case protocol.MsgPeerOffline:
		var evt protocol.PeerOfflineEvent
		if json.Unmarshal(env.Payload, &evt) == nil {
			sc.mu.Lock()
			if dr := sc.joinedDomains[evt.DomainName]; dr != nil {
				delete(dr.peers, evt.NodeID)
				for sid, sh := range dr.shares {
					if sh.NodeID == evt.NodeID && sh.PublisherOnline {
						sh.PublisherOnline = false
						dr.shares[sid] = sh
					}
				}
			}
			sc.mu.Unlock()
			sc.engine.emit("peer.offline", map[string]any{"server_id": sc.serverID, "event": evt})
		}
	case protocol.MsgShareUpsert:
		var evt protocol.ShareUpsertEvent
		if json.Unmarshal(env.Payload, &evt) == nil {
			sc.mu.Lock()
			if dr := sc.joinedDomains[evt.DomainName]; dr != nil {
				dr.shares[evt.Share.ShareID] = evt.Share
			}
			sc.mu.Unlock()
			sc.engine.emit("share.upsert", map[string]any{"server_id": sc.serverID, "event": evt})
		}
	case protocol.MsgShareRemove:
		var evt protocol.ShareRemoveEvent
		if json.Unmarshal(env.Payload, &evt) == nil {
			sc.mu.Lock()
			if dr := sc.joinedDomains[evt.DomainName]; dr != nil {
				delete(dr.shares, evt.ShareID)
			}
			sc.mu.Unlock()
			sc.engine.emit("share.remove", map[string]any{"server_id": sc.serverID, "event": evt})
		}
	case protocol.MsgShareExpired:
		var evt protocol.ShareExpiredEvent
		if json.Unmarshal(env.Payload, &evt) == nil {
			sc.mu.Lock()
			for _, dr := range sc.joinedDomains {
				delete(dr.shares, evt.ShareID)
			}
			sc.mu.Unlock()
			sc.engine.emit("share.expired", map[string]any{"server_id": sc.serverID, "event": evt})
		}
	case protocol.MsgRTCOffer:
		var p protocol.RTCSDPPayload
		if json.Unmarshal(env.Payload, &p) == nil {
			go sc.engine.handleIncomingRTCOffer(sc, p)
		}
	case protocol.MsgRTCAnswer:
		var p protocol.RTCSDPPayload
		if json.Unmarshal(env.Payload, &p) == nil {
			sc.engine.handleIncomingRTCAnswer(p)
		}
	case protocol.MsgRTCICE:
		var p protocol.RTCICEPayload
		if json.Unmarshal(env.Payload, &p) == nil {
			sc.engine.handleIncomingRTCICE(p)
		}
	case protocol.MsgDirectOffer:
		var p protocol.DirectSignalPayload
		if json.Unmarshal(env.Payload, &p) == nil {
			go sc.engine.handleIncomingDirectOffer(sc, p)
		}
	case protocol.MsgRelayOpen:
		var evt protocol.RelayOpenEvent
		if json.Unmarshal(env.Payload, &evt) == nil {
			go sc.engine.handleIncomingRelayOpen(sc, evt)
		}
	}
}

func mustJSON(v any) json.RawMessage {
	if v == nil {
		return nil
	}
	b, _ := json.Marshal(v)
	return b
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
