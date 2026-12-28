package direct

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"time"

	"github.com/iGwkang/multi-share/internal/crypto"
	"github.com/iGwkang/multi-share/internal/transport/lan"
	"github.com/iGwkang/multi-share/pkg/protocol"
	"github.com/pion/ice/v4"
	"github.com/pion/stun/v4"
	"github.com/pion/transport/v5"
	"github.com/pion/transport/v5/stdnet"
	"github.com/quic-go/quic-go"
)

const (
	// QUICALPN 为 mshare 客户端间 QUIC 直连协议标识
	QUICALPN = "mshare-quic-v1"

	// QUIC 大带宽模式 UDP 内核缓冲（16 MiB）
	QUICUDPSocketBufferSize = 16 * 1024 * 1024

	// QUIC 大带宽模式默认并发连接数（突破 Windows 无 GSO 单核 UDP 系统调用上限）
	DefaultQUICConns = 16

	// QUIC 大带宽流控窗口（文件传输只追求最大吞吐，不考虑延迟）
	QUICInitialStreamRecvWindow = 32 * 1024 * 1024  // 32 MiB（默认仅 512 KiB）
	QUICMaxStreamRecvWindow     = 128 * 1024 * 1024 // 128 MiB（默认仅 6 MiB）
	QUICInitialConnRecvWindow   = 64 * 1024 * 1024  // 64 MiB（默认仅 512 KiB）
	QUICMaxConnRecvWindow       = 256 * 1024 * 1024 // 256 MiB（默认仅 15 MiB）
)

// udpBufNet 为 pion/ice 注入大 UDP 内核收发缓冲区（解决 Windows 默认 64 KiB 溢出丢包问题）。
type udpBufNet struct {
	*stdnet.Net
	bufSize int
}

// NewUDPBufferNet 创建自动调大 UDP SO_RCVBUF/SO_SNDBUF 的 transport.Net。
func NewUDPBufferNet(bufSize int) (transport.Net, error) {
	base, err := stdnet.NewNet()
	if err != nil {
		return nil, err
	}
	return &udpBufNet{Net: base, bufSize: bufSize}, nil
}

func (n *udpBufNet) tuneUDP(pc net.PacketConn) {
	if uc, ok := pc.(*net.UDPConn); ok {
		_ = uc.SetReadBuffer(n.bufSize)
		_ = uc.SetWriteBuffer(n.bufSize)
	}
}

func (n *udpBufNet) ListenPacket(network, address string) (net.PacketConn, error) {
	pc, err := n.Net.ListenPacket(network, address)
	if err == nil {
		n.tuneUDP(pc)
	}
	return pc, err
}

func (n *udpBufNet) ListenUDP(network string, locAddr *net.UDPAddr) (transport.UDPConn, error) {
	uc, err := n.Net.ListenUDP(network, locAddr)
	if err == nil {
		if c, ok := uc.(*net.UDPConn); ok {
			_ = c.SetReadBuffer(n.bufSize)
			_ = c.SetWriteBuffer(n.bufSize)
		}
	}
	return uc, err
}

func (n *udpBufNet) DialUDP(network string, laddr, raddr *net.UDPAddr) (transport.UDPConn, error) {
	uc, err := n.Net.DialUDP(network, laddr, raddr)
	if err == nil {
		if c, ok := uc.(*net.UDPConn); ok {
			_ = c.SetReadBuffer(n.bufSize)
			_ = c.SetWriteBuffer(n.bufSize)
		}
	}
	return uc, err
}

type udpBufListenConfig struct {
	base    transport.ListenConfig
	bufSize int
}

func (c udpBufListenConfig) Listen(ctx context.Context, network, address string) (net.Listener, error) {
	return c.base.Listen(ctx, network, address)
}

func (c udpBufListenConfig) ListenPacket(ctx context.Context, network, address string) (net.PacketConn, error) {
	pc, err := c.base.ListenPacket(ctx, network, address)
	if err == nil {
		if uc, ok := pc.(*net.UDPConn); ok {
			_ = uc.SetReadBuffer(c.bufSize)
			_ = uc.SetWriteBuffer(c.bufSize)
		}
	}
	return pc, err
}

func (n *udpBufNet) CreateListenConfig(d *net.ListenConfig) transport.ListenConfig {
	return udpBufListenConfig{base: n.Net.CreateListenConfig(d), bufSize: n.bufSize}
}

// MaxBandwidthQUICConfig 返回面向大文件吞吐调优的 QUIC 配置（牺牲延迟与内存换取最大带宽）。
func MaxBandwidthQUICConfig() *quic.Config {
	return &quic.Config{
		InitialStreamReceiveWindow:     QUICInitialStreamRecvWindow,
		MaxStreamReceiveWindow:         QUICMaxStreamRecvWindow,
		InitialConnectionReceiveWindow: QUICInitialConnRecvWindow,
		MaxConnectionReceiveWindow:     QUICMaxConnRecvWindow,
		MaxIncomingStreams:             64,
		MaxIncomingUniStreams:          64,
		KeepAlivePeriod:                10 * time.Second,
		MaxIdleTimeout:                 45 * time.Second,
		DisablePathMTUDiscovery:        false,
		EnableDatagrams:                false,
		Allow0RTT:                      false,
	}
}

// icePacketConn 将已打通的单对端 *ice.Conn 适配为 quic-go 所需的 net.PacketConn。
type icePacketConn struct {
	conn *ice.Conn
}

func (c *icePacketConn) ReadFrom(p []byte) (int, net.Addr, error) {
	n, err := c.conn.Read(p)
	return n, c.conn.RemoteAddr(), err
}

func (c *icePacketConn) WriteTo(p []byte, _ net.Addr) (int, error) {
	return c.conn.Write(p)
}

func (c *icePacketConn) Close() error                       { return c.conn.Close() }
func (c *icePacketConn) LocalAddr() net.Addr                { return c.conn.LocalAddr() }
func (c *icePacketConn) SetDeadline(t time.Time) error      { return c.conn.SetDeadline(t) }
func (c *icePacketConn) SetReadDeadline(t time.Time) error  { return c.conn.SetReadDeadline(t) }
func (c *icePacketConn) SetWriteDeadline(t time.Time) error { return c.conn.SetWriteDeadline(t) }

// QUICFrameConn 在 ICE 打洞之上的大带宽 QUIC 双向流上承载统一二进制分片帧。
type QUICFrameConn struct {
	stream  *quic.Stream
	qConn   *quic.Conn
	iceConn *ice.Conn
	agent   *ice.Agent
	writeMu sync.Mutex
	once    sync.Once
}

func (c *QUICFrameConn) SendFrame(f *protocol.Frame) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return protocol.WriteFrame(c.stream, f)
}

func (c *QUICFrameConn) RecvFrame() (*protocol.Frame, error) {
	return protocol.ReadFrame(c.stream)
}

func (c *QUICFrameConn) Close() error {
	c.once.Do(func() {
		if c.stream != nil {
			_ = c.stream.Close()
		}
		if c.qConn != nil {
			_ = c.qConn.CloseWithError(0, "closed")
		}
		if c.iceConn != nil {
			_ = c.iceConn.Close()
		}
		if c.agent != nil {
			_ = c.agent.Close()
		}
	})
	return nil
}

// NewQUICICEAgent 创建绑定 16 MiB UDP 内核缓冲区的 ICE Agent。
func NewQUICICEAgent(iceServers []protocol.ICEServer) (*ice.Agent, error) {
	var urls []*stun.URI
	for _, s := range iceServers {
		for _, raw := range s.URLs {
			u, err := stun.ParseURI(raw)
			if err != nil {
				continue
			}
			if s.Username != "" {
				u.Username = s.Username
			}
			if s.Credential != "" {
				u.Password = s.Credential
			}
			urls = append(urls, u)
		}
	}
	netImpl, err := NewUDPBufferNet(QUICUDPSocketBufferSize)
	if err != nil {
		return nil, err
	}
	disc := 5 * time.Second
	fail := 15 * time.Second
	return ice.NewAgent(&ice.AgentConfig{
		NetworkTypes:        []ice.NetworkType{ice.NetworkTypeUDP4, ice.NetworkTypeUDP6},
		Urls:                urls,
		Net:                 netImpl,
		DisconnectedTimeout: &disc,
		FailedTimeout:       &fail,
	})
}

// GatherICECredentials 在超时预算内收集本端 ICE 凭据与候选字符串列表（避免 trickle 时序复杂性）。
func GatherICECredentials(agent *ice.Agent, timeout time.Duration) (ufrag, pwd string, candidates []string, err error) {
	done := make(chan struct{})
	var once sync.Once
	if err = agent.OnCandidate(func(c ice.Candidate) {
		if c == nil {
			once.Do(func() { close(done) })
		}
	}); err != nil {
		return "", "", nil, err
	}
	if err = agent.GatherCandidates(); err != nil {
		return "", "", nil, err
	}
	select {
	case <-done:
	case <-time.After(timeout):
	}
	ufrag, pwd, err = agent.GetLocalUserCredentials()
	if err != nil {
		return "", "", nil, err
	}
	cands, err := agent.GetLocalCandidates()
	if err != nil {
		return "", "", nil, err
	}
	candidates = make([]string, 0, len(cands))
	for _, c := range cands {
		candidates = append(candidates, c.Marshal())
	}
	return ufrag, pwd, candidates, nil
}

func addRemoteCandidates(agent *ice.Agent, rawCands []string) {
	for _, raw := range rawCands {
		if c, err := ice.UnmarshalCandidate(raw); err == nil {
			_ = agent.AddRemoteCandidate(c)
		}
	}
}

// AcceptQUIC 作为发布端在 ICE UDP 打洞成功后接受大带宽 QUIC 连接并校验一次性令牌 + Ed25519。
func AcceptQUIC(ctx context.Context, agent *ice.Agent, remoteUfrag, remotePwd string, remoteCands []string, expectedAuthToken, myNodeID string, myPub ed25519.PublicKey, myPriv ed25519.PrivateKey) (*QUICFrameConn, error) {
	addRemoteCandidates(agent, remoteCands)
	iceConn, err := agent.Accept(ctx, remoteUfrag, remotePwd)
	if err != nil {
		_ = agent.Close()
		return nil, err
	}
	cert, err := lan.GenerateSelfSignedCert()
	if err != nil {
		_ = iceConn.Close()
		_ = agent.Close()
		return nil, err
	}
	pc := &icePacketConn{conn: iceConn}
	ln, err := quic.Listen(pc, &tls.Config{
		Certificates: []tls.Certificate{cert},
		NextProtos:   []string{QUICALPN},
		MinVersion:   tls.VersionTLS13,
	}, MaxBandwidthQUICConfig())
	if err != nil {
		_ = iceConn.Close()
		_ = agent.Close()
		return nil, err
	}
	defer ln.Close()

	qConn, err := ln.Accept(ctx)
	if err != nil {
		_ = iceConn.Close()
		_ = agent.Close()
		return nil, err
	}
	stream, err := qConn.AcceptStream(ctx)
	if err != nil {
		_ = qConn.CloseWithError(0, "stream err")
		_ = iceConn.Close()
		_ = agent.Close()
		return nil, err
	}

	_ = stream.SetDeadline(time.Now().Add(6 * time.Second))
	srvNonce, err := crypto.RandomToken(16)
	if err != nil {
		_ = qConn.CloseWithError(0, "nonce err")
		_ = iceConn.Close()
		_ = agent.Close()
		return nil, err
	}
	ts := time.Now().UnixMilli()
	dec := json.NewDecoder(stream)
	enc := json.NewEncoder(stream)
	// QUIC 客户端 OpenStreamSync 不会立即发包，先读取客户端首帧以触发流到达服务端
	var hello struct {
		Type string `json:"type"`
	}
	if err := dec.Decode(&hello); err != nil {
		_ = qConn.CloseWithError(0, "hello err")
		_ = iceConn.Close()
		_ = agent.Close()
		return nil, err
	}
	if err := enc.Encode(map[string]any{"nonce": srvNonce, "ts": ts}); err != nil {
		_ = qConn.CloseWithError(0, "auth err")
		_ = iceConn.Close()
		_ = agent.Close()
		return nil, err
	}
	var peerMsg HandshakeMsg
	if err := dec.Decode(&peerMsg); err != nil {
		_ = qConn.CloseWithError(0, "auth err")
		_ = iceConn.Close()
		_ = agent.Close()
		return nil, err
	}
	if expectedAuthToken == "" || peerMsg.AuthToken != expectedAuthToken {
		_ = qConn.CloseWithError(0, "bad token")
		_ = iceConn.Close()
		_ = agent.Close()
		return nil, errors.New("QUIC 直连授权令牌无效")
	}
	if _, err := crypto.VerifyHandshake(peerMsg.PublicKey, peerMsg.NodeID, srvNonce, peerMsg.TS, DirectHandshakeOrigin, peerMsg.Signature); err != nil {
		_ = qConn.CloseWithError(0, "bad sig")
		_ = iceConn.Close()
		_ = agent.Close()
		return nil, err
	}
	if err := enc.Encode(HandshakeMsg{
		NodeID:    myNodeID,
		PublicKey: base64.RawURLEncoding.EncodeToString(myPub),
		Nonce:     peerMsg.Nonce,
		TS:        ts,
		Signature: crypto.SignHandshake(myPriv, peerMsg.Nonce, ts, DirectHandshakeOrigin),
	}); err != nil {
		_ = qConn.CloseWithError(0, "auth err")
		_ = iceConn.Close()
		_ = agent.Close()
		return nil, err
	}
	_ = stream.SetDeadline(time.Time{})
	return &QUICFrameConn{
		stream:  stream,
		qConn:   qConn,
		iceConn: iceConn,
		agent:   agent,
	}, nil
}

// DialQUIC 作为接收端在 ICE UDP 打洞成功后发起大带宽 QUIC 连接并完成令牌 + Ed25519 互验。
func DialQUIC(ctx context.Context, agent *ice.Agent, remoteUfrag, remotePwd string, remoteCands []string, authToken, expectedNodeID, myNodeID string, myPub ed25519.PublicKey, myPriv ed25519.PrivateKey) (*QUICFrameConn, error) {
	addRemoteCandidates(agent, remoteCands)
	iceConn, err := agent.Dial(ctx, remoteUfrag, remotePwd)
	if err != nil {
		_ = agent.Close()
		return nil, err
	}
	pc := &icePacketConn{conn: iceConn}
	qConn, err := quic.Dial(ctx, pc, iceConn.RemoteAddr(), &tls.Config{
		InsecureSkipVerify: true, // 身份由下方 Ed25519 双向互验与一次性令牌保证
		NextProtos:         []string{QUICALPN},
		MinVersion:         tls.VersionTLS13,
	}, MaxBandwidthQUICConfig())
	if err != nil {
		_ = iceConn.Close()
		_ = agent.Close()
		return nil, err
	}
	stream, err := qConn.OpenStreamSync(ctx)
	if err != nil {
		_ = qConn.CloseWithError(0, "open stream err")
		_ = iceConn.Close()
		_ = agent.Close()
		return nil, err
	}

	_ = stream.SetDeadline(time.Now().Add(6 * time.Second))
	dec := json.NewDecoder(stream)
	enc := json.NewEncoder(stream)
	// QUIC 流在首字节写出前不会发送到对端，先发 hello 触发服务端 AcceptStream 返回
	if err := enc.Encode(map[string]string{"type": "direct.hello"}); err != nil {
		_ = qConn.CloseWithError(0, "hello err")
		_ = iceConn.Close()
		_ = agent.Close()
		return nil, err
	}
	var ch struct {
		Nonce string `json:"nonce"`
		TS    int64  `json:"ts"`
	}
	if err := dec.Decode(&ch); err != nil {
		_ = qConn.CloseWithError(0, "auth err")
		_ = iceConn.Close()
		_ = agent.Close()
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
		_ = qConn.CloseWithError(0, "auth err")
		_ = iceConn.Close()
		_ = agent.Close()
		return nil, err
	}
	var srvMsg HandshakeMsg
	if err := dec.Decode(&srvMsg); err != nil {
		_ = qConn.CloseWithError(0, "auth err")
		_ = iceConn.Close()
		_ = agent.Close()
		return nil, err
	}
	if _, err := crypto.VerifyHandshake(srvMsg.PublicKey, srvMsg.NodeID, cliNonce, srvMsg.TS, DirectHandshakeOrigin, srvMsg.Signature); err != nil {
		_ = qConn.CloseWithError(0, "bad sig")
		_ = iceConn.Close()
		_ = agent.Close()
		return nil, err
	}
	if expectedNodeID != "" && srvMsg.NodeID != expectedNodeID {
		_ = qConn.CloseWithError(0, "node mismatch")
		_ = iceConn.Close()
		_ = agent.Close()
		return nil, errors.New("QUIC 直连对端 NodeID 与预期不符")
	}
	_ = stream.SetDeadline(time.Time{})
	return &QUICFrameConn{
		stream:  stream,
		qConn:   qConn,
		iceConn: iceConn,
		agent:   agent,
	}, nil
}

// GatherQUICPool 并发创建 count 个独立的 ICE Agent 并收集凭据，用于多连接并行大带宽 QUIC。
func GatherQUICPool(iceServers []protocol.ICEServer, count int, timeout time.Duration) ([]*ice.Agent, []protocol.QUICLane, error) {
	if count <= 0 {
		count = DefaultQUICConns
	}
	agents := make([]*ice.Agent, count)
	lanes := make([]protocol.QUICLane, count)
	errs := make([]error, count)
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			ag, err := NewQUICICEAgent(iceServers)
			if err != nil {
				errs[idx] = err
				return
			}
			u, p, c, gerr := GatherICECredentials(ag, timeout)
			if gerr != nil {
				_ = ag.Close()
				errs[idx] = gerr
				return
			}
			agents[idx] = ag
			lanes[idx] = protocol.QUICLane{
				ICEUfrag:      u,
				ICEPwd:        p,
				ICECandidates: c,
			}
		}(i)
	}
	wg.Wait()

	var okAgents []*ice.Agent
	var okLanes []protocol.QUICLane
	for i := 0; i < count; i++ {
		if agents[i] != nil {
			okAgents = append(okAgents, agents[i])
			okLanes = append(okLanes, lanes[i])
		}
	}
	if len(okAgents) == 0 {
		for _, err := range errs {
			if err != nil {
				return nil, nil, err
			}
		}
		return nil, nil, errors.New("无法创建任何 ICE+QUIC 通道")
	}
	return okAgents, okLanes, nil
}

// DialQUICPool 并发拨号多条独立的 ICE+QUIC 连接，返回全部成功建连的通道列表。
func DialQUICPool(ctx context.Context, agents []*ice.Agent, remoteLanes []protocol.QUICLane, authToken, expectedNodeID, myNodeID string, myPub ed25519.PublicKey, myPriv ed25519.PrivateKey) ([]*QUICFrameConn, error) {
	n := len(agents)
	if len(remoteLanes) < n {
		n = len(remoteLanes)
	}
	for i := n; i < len(agents); i++ {
		if agents[i] != nil {
			_ = agents[i].Close()
		}
	}
	if n == 0 {
		return nil, errors.New("无可用 QUIC 通道")
	}

	conns := make([]*QUICFrameConn, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			rl := remoteLanes[idx]
			c, err := DialQUIC(ctx, agents[idx], rl.ICEUfrag, rl.ICEPwd, rl.ICECandidates, authToken, expectedNodeID, myNodeID, myPub, myPriv)
			if err != nil {
				errs[idx] = err
				return
			}
			conns[idx] = c
		}(i)
	}
	wg.Wait()

	var okConns []*QUICFrameConn
	for _, c := range conns {
		if c != nil {
			okConns = append(okConns, c)
		}
	}
	if len(okConns) == 0 {
		for _, err := range errs {
			if err != nil {
				return nil, err
			}
		}
		return nil, errors.New("全部并行 QUIC 通道建连失败")
	}
	return okConns, nil
}
