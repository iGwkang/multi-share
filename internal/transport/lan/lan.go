package lan

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/grandcat/zeroconf"
	"github.com/iGwkang/multi-share/internal/crypto"
	"github.com/iGwkang/multi-share/pkg/protocol"
)

// PeerEndpoint 描述局域网发现的对端。
type PeerEndpoint struct {
	Mode     string   `json:"mode"` // domain | lan-open
	Host     string   `json:"host"`
	Port     int      `json:"port"`
	NonceHex string   `json:"nonce,omitempty"`
	DTags    []string `json:"dtags,omitempty"`
	Nickname string   `json:"nickname,omitempty"`
}

// Discovery 抽象 mDNS 发现实现（便于单测注入内存发现器）。
type Discovery interface {
	Browse(ctx context.Context) ([]PeerEndpoint, error)
}

// ZeroconfDiscovery 基于真实 mDNS _multishare._tcp.local. 发现。
type ZeroconfDiscovery struct{}

func (ZeroconfDiscovery) Browse(ctx context.Context) ([]PeerEndpoint, error) {
	resolver, err := zeroconf.NewResolver(nil)
	if err != nil {
		return nil, err
	}
	entries := make(chan *zeroconf.ServiceEntry, 16)
	var out []PeerEndpoint
	var mu sync.Mutex
	done := make(chan struct{})
	go func() {
		defer close(done)
		for entry := range entries {
			ep := parseTXT(entry)
			if ep.Port > 0 && ep.Host != "" {
				mu.Lock()
				out = append(out, ep)
				mu.Unlock()
			}
		}
	}()
	if err := resolver.Browse(ctx, protocol.MDNSServiceType, "local.", entries); err != nil {
		return nil, err
	}
	<-ctx.Done()
	<-done
	return out, nil
}

func parseTXT(entry *zeroconf.ServiceEntry) PeerEndpoint {
	ep := PeerEndpoint{Port: entry.Port}
	if len(entry.AddrIPv4) > 0 {
		ep.Host = entry.AddrIPv4[0].String()
	} else if len(entry.AddrIPv6) > 0 {
		ep.Host = entry.AddrIPv6[0].String()
	}
	for _, kv := range entry.Text {
		idx := strings.IndexByte(kv, '=')
		if idx <= 0 {
			continue
		}
		k, v := kv[:idx], kv[idx+1:]
		switch k {
		case "mode":
			ep.Mode = v
		case "nonce":
			ep.NonceHex = v
		case "dtags":
			if v != "" {
				ep.DTags = strings.Split(v, ",")
			}
		case "nick":
			ep.Nickname, _ = url.QueryUnescape(v)
		}
	}
	return ep
}

// MatchDomainTag 判断发现到的匿名 mDNS 记录是否命中本地某域的 domain_auth_key。
func MatchDomainTag(ep PeerEndpoint, domainAuthKeys [][]byte) bool {
	if ep.Mode != "domain" || ep.NonceHex == "" || len(ep.DTags) == 0 {
		return false
	}
	tagSet := make(map[string]bool, len(ep.DTags))
	for _, t := range ep.DTags {
		tagSet[strings.ToLower(t)] = true
	}
	for _, key := range domainAuthKeys {
		if len(key) == 0 {
			continue
		}
		want := crypto.ComputeMDNSDomainTag(key, ep.NonceHex)
		if tagSet[want] {
			return true
		}
	}
	return false
}

// BuildDomainTXT 生成默认匿名同域加速模式的 mDNS TXT 记录。
func BuildDomainTXT(port int, nonceHex string, domainAuthKeys [][]byte) []string {
	tags := make([]string, 0, protocol.MaxDomainTagsInMDNS)
	for _, k := range domainAuthKeys {
		if len(k) == 0 || len(tags) >= protocol.MaxDomainTagsInMDNS {
			continue
		}
		tags = append(tags, crypto.ComputeMDNSDomainTag(k, nonceHex))
	}
	return []string{
		"ver=1",
		"mode=domain",
		fmt.Sprintf("port=%d", port),
		"nonce=" + nonceHex,
		"dtags=" + strings.Join(tags, ","),
	}
}

// BuildOpenTXT 生成显式零服务器局域网模式的 mDNS TXT 记录。
func BuildOpenTXT(port int, nickname string) []string {
	return []string{
		"ver=1",
		"mode=lan-open",
		fmt.Sprintf("port=%d", port),
		"nick=" + url.QueryEscape(nickname),
	}
}

// TLSFrameConn 为基于自签名 TLS 的局域网二进制分片帧连接。
type TLSFrameConn struct {
	conn    net.Conn
	writeMu sync.Mutex
}

func (c *TLSFrameConn) SendFrame(f *protocol.Frame) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return protocol.WriteFrame(c.conn, f)
}

func (c *TLSFrameConn) RecvFrame() (*protocol.Frame, error) {
	return protocol.ReadFrame(c.conn)
}

func (c *TLSFrameConn) Close() error {
	return c.conn.Close()
}

// HandshakeMsg 为 LAN TLS 建连后的 Ed25519 应用层互验载荷。
type HandshakeMsg struct {
	NodeID    string `json:"node_id"`
	PublicKey string `json:"public_key"`
	Nonce     string `json:"nonce"`
	TS        int64  `json:"ts"`
	Signature string `json:"signature"`
	PinCode   string `json:"pin_code,omitempty"`
}

// NonceRotateInterval 定义默认匿名同域 mDNS nonce 轮换周期（docs/protocol.md 第 6.1 节）。
const NonceRotateInterval = 5 * time.Minute

// Server 管理局域网 TLS 监听与可选 mDNS 广播。
type Server struct {
	ln             net.Listener
	mdnsSrv        *zeroconf.Server
	nodeID         string
	pubKey         string
	privKey        ed25519.PrivateKey
	openMode       bool
	pinCode        string
	domainAuthKeys [][]byte
	onConn         func(peerNodeID string, fc *TLSFrameConn)
	stopCh         chan struct{}
	closed         bool
	mu             sync.Mutex
}

// GenerateSelfSignedCert 生成临时 ECDSA 自签名 TLS 证书（身份校验交由应用层 Ed25519 互验完成）。
func GenerateSelfSignedCert() (tls.Certificate, error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "multi-share-lan"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(365 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}, nil
}

// StartServer 启动 LAN TLS 服务；当 advertise=true 时同时广播 mDNS。
func StartServer(nodeID string, pub ed25519.PublicKey, priv ed25519.PrivateKey, openMode bool, nickname string, pinCode string, domainAuthKeys [][]byte, advertise bool, onConn func(peerNodeID string, fc *TLSFrameConn)) (*Server, error) {
	cert, err := GenerateSelfSignedCert()
	if err != nil {
		return nil, err
	}
	ln, err := tls.Listen("tcp", ":0", &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	})
	if err != nil {
		return nil, err
	}
	keysCopy := make([][]byte, 0, len(domainAuthKeys))
	for _, k := range domainAuthKeys {
		if len(k) > 0 {
			cp := make([]byte, len(k))
			copy(cp, k)
			keysCopy = append(keysCopy, cp)
		}
	}
	s := &Server{
		ln:             ln,
		nodeID:         nodeID,
		pubKey:         base64.RawURLEncoding.EncodeToString(pub),
		privKey:        priv,
		openMode:       openMode,
		pinCode:        pinCode,
		domainAuthKeys: keysCopy,
		onConn:         onConn,
		stopCh:         make(chan struct{}),
	}
	if advertise {
		s.registerMDNS(nickname)
		if !openMode && len(keysCopy) > 0 {
			go s.rotateNonceLoop()
		}
	}
	go s.acceptLoop()
	return s, nil
}

func (s *Server) registerMDNS(nickname string) {
	port := s.ln.Addr().(*net.TCPAddr).Port
	var txt []string
	instance := "ms-" + s.nodeID[:8]
	if s.openMode {
		txt = BuildOpenTXT(port, nickname)
	} else {
		nb, _ := crypto.RandomBytes(8)
		txt = BuildDomainTXT(port, hex.EncodeToString(nb), s.domainAuthKeys)
	}
	if ms, err := zeroconf.Register(instance, protocol.MDNSServiceType, "local.", port, txt, nil); err == nil {
		s.mu.Lock()
		old := s.mdnsSrv
		if s.closed {
			s.mu.Unlock()
			ms.Shutdown()
			return
		}
		s.mdnsSrv = ms
		s.mu.Unlock()
		if old != nil {
			old.Shutdown()
		}
	}
}

func (s *Server) rotateNonceLoop() {
	ticker := time.NewTicker(NonceRotateInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			s.registerMDNS("")
		}
	}
}

func (s *Server) Port() int {
	return s.ln.Addr().(*net.TCPAddr).Port
}

func (s *Server) acceptLoop() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.handleConn(conn)
	}
}

func (s *Server) handleConn(conn net.Conn) {
	_ = conn.SetDeadline(time.Now().Add(8 * time.Second))
	srvNonce, err := crypto.RandomToken(16)
	if err != nil {
		_ = conn.Close()
		return
	}
	ts := time.Now().UnixMilli()
	dec := json.NewDecoder(conn)
	enc := json.NewEncoder(conn)

	// 先发服务端挑战，再收客户端签名与回发服务端签名
	if err := enc.Encode(map[string]any{"nonce": srvNonce, "ts": ts}); err != nil {
		_ = conn.Close()
		return
	}
	var peerMsg HandshakeMsg
	if err := dec.Decode(&peerMsg); err != nil {
		_ = conn.Close()
		return
	}
	if _, err := crypto.VerifyHandshake(peerMsg.PublicKey, peerMsg.NodeID, srvNonce, peerMsg.TS, "lan://local", peerMsg.Signature); err != nil {
		_ = conn.Close()
		return
	}
	if s.openMode && s.pinCode != "" && peerMsg.PinCode != s.pinCode {
		_ = conn.Close()
		return
	}
	resp := HandshakeMsg{
		NodeID:    s.nodeID,
		PublicKey: s.pubKey,
		Nonce:     peerMsg.Nonce,
		TS:        ts,
		Signature: crypto.SignHandshake(s.privKey, peerMsg.Nonce, ts, "lan://local"),
	}
	if err := enc.Encode(resp); err != nil {
		_ = conn.Close()
		return
	}
	_ = conn.SetDeadline(time.Time{})
	if s.onConn != nil {
		s.onConn(peerMsg.NodeID, &TLSFrameConn{conn: conn})
	} else {
		_ = conn.Close()
	}
}

func (s *Server) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	close(s.stopCh)
	ms := s.mdnsSrv
	s.mdnsSrv = nil
	s.mu.Unlock()
	if ms != nil {
		ms.Shutdown()
	}
	return s.ln.Close()
}

// DialPeer 连接局域网对端并完成双向 Ed25519 应用层互验。
func DialPeer(ctx context.Context, addr, expectedNodeID string, myNodeID string, myPub ed25519.PublicKey, myPriv ed25519.PrivateKey, pinCode string) (*TLSFrameConn, string, error) {
	dialer := &tls.Dialer{
		Config: &tls.Config{
			InsecureSkipVerify: true, // 自签名 TLS 传输加密，身份由下方 Ed25519 互验保证
			MinVersion:         tls.VersionTLS12,
		},
	}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, "", err
	}
	_ = conn.SetDeadline(time.Now().Add(8 * time.Second))
	dec := json.NewDecoder(conn)
	enc := json.NewEncoder(conn)

	var ch struct {
		Nonce string `json:"nonce"`
		TS    int64  `json:"ts"`
	}
	if err := dec.Decode(&ch); err != nil {
		_ = conn.Close()
		return nil, "", err
	}
	cliNonce, _ := crypto.RandomToken(16)
	ts := time.Now().UnixMilli()
	if err := enc.Encode(HandshakeMsg{
		NodeID:    myNodeID,
		PublicKey: base64.RawURLEncoding.EncodeToString(myPub),
		Nonce:     cliNonce,
		TS:        ts,
		Signature: crypto.SignHandshake(myPriv, ch.Nonce, ts, "lan://local"),
		PinCode:   pinCode,
	}); err != nil {
		_ = conn.Close()
		return nil, "", err
	}
	var srvMsg HandshakeMsg
	if err := dec.Decode(&srvMsg); err != nil {
		_ = conn.Close()
		return nil, "", err
	}
	if _, err := crypto.VerifyHandshake(srvMsg.PublicKey, srvMsg.NodeID, cliNonce, srvMsg.TS, "lan://local", srvMsg.Signature); err != nil {
		_ = conn.Close()
		return nil, "", err
	}
	if expectedNodeID != "" && srvMsg.NodeID != expectedNodeID {
		_ = conn.Close()
		return nil, "", errors.New("局域网对端 NodeID 与预期不符")
	}
	_ = conn.SetDeadline(time.Time{})
	return &TLSFrameConn{conn: conn}, srvMsg.NodeID, nil
}
