package direct

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/iGwkang/multi-share/internal/crypto"
	"github.com/iGwkang/multi-share/internal/transport/lan"
	"github.com/iGwkang/multi-share/pkg/protocol"
)

const (
	// DirectHandshakeOrigin 为公网直连 TCP/QUIC 应用层 Ed25519 互验签名域
	DirectHandshakeOrigin = "direct://mshare"

	// TCP 高吞吐内核收发缓冲（面向 1000 Mbps）
	TCPSocketBufferSize = 8 * 1024 * 1024
)

// HandshakeMsg 为公网直连 TCP+TLS / QUIC 建连后的一次性令牌 + Ed25519 双向互验消息。
type HandshakeMsg struct {
	NodeID    string `json:"node_id"`
	PublicKey string `json:"public_key"`
	Nonce     string `json:"nonce"`
	TS        int64  `json:"ts"`
	Signature string `json:"signature"`
	AuthToken string `json:"auth_token,omitempty"`
}

// TokenEntry 保存一次性直连授权令牌对应的目标分享与过期时间。
type TokenEntry struct {
	ShareID   string
	ExpiresAt time.Time
}

// TokenStore 管理一次性 256-bit 直连授权令牌（防公网端口被未授权扫描连接）。
type TokenStore struct {
	mu     sync.Mutex
	tokens map[string]TokenEntry
}

func NewTokenStore() *TokenStore {
	return &TokenStore{tokens: make(map[string]TokenEntry)}
}

// Issue 生成并返回绑定 shareID 的一次性令牌。
func (ts *TokenStore) Issue(shareID string, ttl time.Duration) (string, error) {
	tok, err := crypto.RandomToken(32)
	if err != nil {
		return "", err
	}
	now := time.Now()
	ts.mu.Lock()
	for k, v := range ts.tokens {
		if now.After(v.ExpiresAt) {
			delete(ts.tokens, k)
		}
	}
	ts.tokens[tok] = TokenEntry{ShareID: shareID, ExpiresAt: now.Add(ttl)}
	ts.mu.Unlock()
	return tok, nil
}

// Consume 原子校验并销毁令牌，返回绑定的 shareID。
func (ts *TokenStore) Consume(tok string) (string, bool) {
	if tok == "" {
		return "", false
	}
	ts.mu.Lock()
	entry, ok := ts.tokens[tok]
	if ok {
		delete(ts.tokens, tok)
	}
	ts.mu.Unlock()
	if !ok || time.Now().After(entry.ExpiresAt) {
		return "", false
	}
	return entry.ShareID, true
}

// DirectTCPFrameConn 为大缓冲 TCP+TLS 二进制分片帧连接。
type DirectTCPFrameConn struct {
	conn    net.Conn
	writeMu sync.Mutex
}

func (c *DirectTCPFrameConn) SendFrame(f *protocol.Frame) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return protocol.WriteFrame(c.conn, f)
}

func (c *DirectTCPFrameConn) RecvFrame() (*protocol.Frame, error) {
	return protocol.ReadFrame(c.conn)
}

func (c *DirectTCPFrameConn) Close() error {
	return c.conn.Close()
}

func tuneTCPConn(c net.Conn) {
	if tc, ok := c.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
		_ = tc.SetReadBuffer(TCPSocketBufferSize)
		_ = tc.SetWriteBuffer(TCPSocketBufferSize)
	}
}

// Server 监听双栈 TCP+TLS 公网直连端口（IPv6 直连 + 可选 UPnP IPv4 端口映射）。
type Server struct {
	ln      net.Listener
	cert    tls.Certificate
	nodeID  string
	pubKey  string
	privKey ed25519.PrivateKey
	tokens  *TokenStore
	onConn  func(shareID string, fc *DirectTCPFrameConn)
	upnp    *UPnPMapping
	mu      sync.Mutex
	closed  bool
}

// StartServer 启动公网直连 TCP+TLS 监听（优先 [::]:0 双栈，不支持时回退 tcp4 :0）。
func StartServer(nodeID string, pub ed25519.PublicKey, priv ed25519.PrivateKey, onConn func(shareID string, fc *DirectTCPFrameConn)) (*Server, error) {
	cert, err := lan.GenerateSelfSignedCert()
	if err != nil {
		return nil, err
	}
	tlsCfg := &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	}
	rawLn, err := net.Listen("tcp", ":0")
	if err != nil {
		rawLn, err = net.Listen("tcp4", ":0")
		if err != nil {
			return nil, err
		}
	}
	s := &Server{
		ln:      rawLn,
		cert:    cert,
		nodeID:  nodeID,
		pubKey:  base64.RawURLEncoding.EncodeToString(pub),
		privKey: priv,
		tokens:  NewTokenStore(),
		onConn:  onConn,
	}
	go s.acceptLoop(tlsCfg)
	// 异步尝试 UPnP 映射（不阻塞启动流程）
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		m, err := MapTCPPort(ctx, s.Port())
		if err != nil {
			return
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			_ = m.Close()
			return
		}
		s.upnp = m
		s.mu.Unlock()
	}()
	return s, nil
}

// Port 返回实际监听的 TCP 端口。
func (s *Server) Port() int {
	return s.ln.Addr().(*net.TCPAddr).Port
}

// Tokens 返回一次性令牌管理器。
func (s *Server) Tokens() *TokenStore {
	return s.tokens
}

// AdvertisedEndpoints 返回当前可宣告给已鉴权下载端的公网直连地址（IPv6 + UPnP IPv4）。
func (s *Server) AdvertisedEndpoints() []string {
	port := strconv.Itoa(s.Port())
	var eps []string
	for _, ip6 := range DiscoverPublicIPv6() {
		eps = append(eps, net.JoinHostPort(ip6, port))
	}
	s.mu.Lock()
	upnpAddr := s.upnp.ExternalAddr()
	s.mu.Unlock()
	if upnpAddr != "" {
		eps = append(eps, upnpAddr)
	}
	return eps
}

func (s *Server) acceptLoop(tlsCfg *tls.Config) {
	for {
		rawConn, err := s.ln.Accept()
		if err != nil {
			return
		}
		tuneTCPConn(rawConn)
		go s.handleConn(tls.Server(rawConn, tlsCfg))
	}
}

func (s *Server) handleConn(conn *tls.Conn) {
	_ = conn.SetDeadline(time.Now().Add(6 * time.Second))
	if err := conn.Handshake(); err != nil {
		_ = conn.Close()
		return
	}
	srvNonce, err := crypto.RandomToken(16)
	if err != nil {
		_ = conn.Close()
		return
	}
	ts := time.Now().UnixMilli()
	dec := json.NewDecoder(conn)
	enc := json.NewEncoder(conn)

	if err := enc.Encode(map[string]any{"nonce": srvNonce, "ts": ts}); err != nil {
		_ = conn.Close()
		return
	}
	var peerMsg HandshakeMsg
	if err := dec.Decode(&peerMsg); err != nil {
		_ = conn.Close()
		return
	}
	shareID, ok := s.tokens.Consume(peerMsg.AuthToken)
	if !ok {
		_ = conn.Close()
		return
	}
	if _, err := crypto.VerifyHandshake(peerMsg.PublicKey, peerMsg.NodeID, srvNonce, peerMsg.TS, DirectHandshakeOrigin, peerMsg.Signature); err != nil {
		_ = conn.Close()
		return
	}
	resp := HandshakeMsg{
		NodeID:    s.nodeID,
		PublicKey: s.pubKey,
		Nonce:     peerMsg.Nonce,
		TS:        ts,
		Signature: crypto.SignHandshake(s.privKey, peerMsg.Nonce, ts, DirectHandshakeOrigin),
	}
	if err := enc.Encode(resp); err != nil {
		_ = conn.Close()
		return
	}
	_ = conn.SetDeadline(time.Time{})
	if s.onConn != nil {
		s.onConn(shareID, &DirectTCPFrameConn{conn: conn})
	} else {
		_ = conn.Close()
	}
}

// Close 关闭监听并清理 UPnP 映射。
func (s *Server) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	m := s.upnp
	s.upnp = nil
	s.mu.Unlock()
	if m != nil {
		_ = m.Close()
	}
	return s.ln.Close()
}

// DialEndpoint 向单个公网直连地址发起大缓冲 TCP+TLS 连接并完成一次性令牌 + Ed25519 互验。
func DialEndpoint(ctx context.Context, addr, authToken, expectedNodeID, myNodeID string, myPub ed25519.PublicKey, myPriv ed25519.PrivateKey) (*DirectTCPFrameConn, error) {
	d := &net.Dialer{}
	rawConn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	tuneTCPConn(rawConn)
	tlsConn := tls.Client(rawConn, &tls.Config{
		InsecureSkipVerify: true, // 身份由下方 Ed25519 双向互验与一次性令牌保证
		MinVersion:         tls.VersionTLS12,
	})
	_ = tlsConn.SetDeadline(time.Now().Add(6 * time.Second))
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		_ = tlsConn.Close()
		return nil, err
	}
	dec := json.NewDecoder(tlsConn)
	enc := json.NewEncoder(tlsConn)

	var ch struct {
		Nonce string `json:"nonce"`
		TS    int64  `json:"ts"`
	}
	if err := dec.Decode(&ch); err != nil {
		_ = tlsConn.Close()
		return nil, err
	}
	cliNonce, _ := crypto.RandomToken(16)
	ts := time.Now().UnixMilli()
	if err := enc.Encode(HandshakeMsg{
		NodeID:    myNodeID,
		PublicKey: base64.RawURLEncoding.EncodeToString(myPub),
		Nonce:     cliNonce,
		TS:        ts,
		Signature: crypto.SignHandshake(myPriv, ch.Nonce, ts, DirectHandshakeOrigin),
		AuthToken: authToken,
	}); err != nil {
		_ = tlsConn.Close()
		return nil, err
	}
	var srvMsg HandshakeMsg
	if err := dec.Decode(&srvMsg); err != nil {
		_ = tlsConn.Close()
		return nil, err
	}
	if _, err := crypto.VerifyHandshake(srvMsg.PublicKey, srvMsg.NodeID, cliNonce, srvMsg.TS, DirectHandshakeOrigin, srvMsg.Signature); err != nil {
		_ = tlsConn.Close()
		return nil, err
	}
	if expectedNodeID != "" && srvMsg.NodeID != expectedNodeID {
		_ = tlsConn.Close()
		return nil, errors.New("公网直连对端 NodeID 与预期不符")
	}
	_ = tlsConn.SetDeadline(time.Time{})
	return &DirectTCPFrameConn{conn: tlsConn}, nil
}

// DialRace 并发竞速拨号全部公网直连地址，返回最快完成鉴权的连接并关闭其余连接。
func DialRace(ctx context.Context, endpoints []string, authToken, expectedNodeID, myNodeID string, myPub ed25519.PublicKey, myPriv ed25519.PrivateKey) (*DirectTCPFrameConn, error) {
	if len(endpoints) == 0 || authToken == "" {
		return nil, errors.New("无可用公网直连地址")
	}
	raceCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	type result struct {
		fc  *DirectTCPFrameConn
		err error
	}
	ch := make(chan result, len(endpoints))
	for _, ep := range endpoints {
		go func(addr string) {
			fc, err := DialEndpoint(raceCtx, addr, authToken, expectedNodeID, myNodeID, myPub, myPriv)
			ch <- result{fc: fc, err: err}
		}(ep)
	}

	var winner *DirectTCPFrameConn
	var lastErr error
	for i := 0; i < len(endpoints); i++ {
		r := <-ch
		if r.err == nil && winner == nil {
			winner = r.fc
			cancel()
			continue
		}
		if r.fc != nil {
			_ = r.fc.Close()
		}
		if r.err != nil {
			lastErr = r.err
		}
	}
	if winner != nil {
		return winner, nil
	}
	if lastErr == nil {
		lastErr = errors.New("公网 IPv6/UPnP TCP 直连失败")
	}
	return nil, lastErr
}
