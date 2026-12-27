package webrtc

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"

	pionwebrtc "github.com/pion/webrtc/v4"
	"github.com/multi-share/multi-share/pkg/protocol"
)

const (
	// DataChannel 背压阈值（docs/protocol.md 第 5.4 节）
	BufferedAmountLowThreshold = 512 * 1024
	BufferedAmountHighWater    = 2 * 1024 * 1024
)

// SignalSender 定义向上层信令通道发送 SDP/ICE 的回调。
type SignalSender struct {
	SendSDP func(msgType string, sdp string) error
	SendICE func(cand protocol.RTCCandidate) error
}

// FrameConn 为统一二进制分片帧连接接口（供 WebRTC / LAN / Relay 共享）。
type FrameConn interface {
	SendFrame(f *protocol.Frame) error
	RecvFrame() (*protocol.Frame, error)
	Close() error
}

// PeerConn 封装单个 WebRTC DataChannel 连接及帧读写背压控制。
type PeerConn struct {
	pc       *pionwebrtc.PeerConnection
	dc       *pionwebrtc.DataChannel
	recvCh   chan []byte
	closeCh  chan struct{}
	once     sync.Once
	lowCh    chan struct{}
	writeMu  sync.Mutex
	openCh   chan struct{}
	openOnce sync.Once
}

func toPionICE(list []protocol.ICEServer) []pionwebrtc.ICEServer {
	out := make([]pionwebrtc.ICEServer, 0, len(list))
	for _, s := range list {
		out = append(out, pionwebrtc.ICEServer{
			URLs:           s.URLs,
			Username:       s.Username,
			Credential:     s.Credential,
			CredentialType: pionwebrtc.ICECredentialTypePassword,
		})
	}
	return out
}

func newPeerConnBase(iceServers []protocol.ICEServer) (*PeerConn, error) {
	cfg := pionwebrtc.Configuration{
		ICEServers: toPionICE(iceServers),
	}
	pc, err := pionwebrtc.NewPeerConnection(cfg)
	if err != nil {
		return nil, err
	}
	p := &PeerConn{
		pc:      pc,
		recvCh:  make(chan []byte, 256),
		closeCh: make(chan struct{}),
		lowCh:   make(chan struct{}, 1),
		openCh:  make(chan struct{}),
	}
	pc.OnConnectionStateChange(func(state pionwebrtc.PeerConnectionState) {
		if state == pionwebrtc.PeerConnectionStateFailed || state == pionwebrtc.PeerConnectionStateClosed {
			_ = p.Close()
		}
	})
	return p, nil
}

func (p *PeerConn) attachDC(dc *pionwebrtc.DataChannel) {
	p.dc = dc
	dc.SetBufferedAmountLowThreshold(BufferedAmountLowThreshold)
	dc.OnBufferedAmountLow(func() {
		select {
		case p.lowCh <- struct{}{}:
		default:
		}
	})
	dc.OnOpen(func() {
		p.openOnce.Do(func() { close(p.openCh) })
	})
	dc.OnClose(func() {
		_ = p.Close()
	})
	dc.OnMessage(func(msg pionwebrtc.DataChannelMessage) {
		cp := make([]byte, len(msg.Data))
		copy(cp, msg.Data)
		select {
		case p.recvCh <- cp:
		case <-p.closeCh:
		}
	})
}

// NewOfferer 作为发起方创建 PeerConnection 与有序 DataChannel，并发送 Offer。
func NewOfferer(iceServers []protocol.ICEServer, sender SignalSender) (*PeerConn, error) {
	p, err := newPeerConnBase(iceServers)
	if err != nil {
		return nil, err
	}
	ordered := true
	dc, err := p.pc.CreateDataChannel("mshare", &pionwebrtc.DataChannelInit{Ordered: &ordered})
	if err != nil {
		_ = p.Close()
		return nil, err
	}
	p.attachDC(dc)
	p.wireICE(sender)

	offer, err := p.pc.CreateOffer(nil)
	if err != nil {
		_ = p.Close()
		return nil, err
	}
	if err := p.pc.SetLocalDescription(offer); err != nil {
		_ = p.Close()
		return nil, err
	}
	if err := sender.SendSDP(protocol.MsgRTCOffer, offer.SDP); err != nil {
		_ = p.Close()
		return nil, err
	}
	return p, nil
}

// NewAnswerer 作为应答方处理远端 Offer，发送 Answer 并等待 DataChannel 开启。
func NewAnswerer(iceServers []protocol.ICEServer, offerSDP string, sender SignalSender) (*PeerConn, error) {
	p, err := newPeerConnBase(iceServers)
	if err != nil {
		return nil, err
	}
	p.wireICE(sender)
	p.pc.OnDataChannel(func(dc *pionwebrtc.DataChannel) {
		p.attachDC(dc)
	})
	if err := p.pc.SetRemoteDescription(pionwebrtc.SessionDescription{
		Type: pionwebrtc.SDPTypeOffer,
		SDP:  offerSDP,
	}); err != nil {
		_ = p.Close()
		return nil, err
	}
	answer, err := p.pc.CreateAnswer(nil)
	if err != nil {
		_ = p.Close()
		return nil, err
	}
	if err := p.pc.SetLocalDescription(answer); err != nil {
		_ = p.Close()
		return nil, err
	}
	if err := sender.SendSDP(protocol.MsgRTCAnswer, answer.SDP); err != nil {
		_ = p.Close()
		return nil, err
	}
	return p, nil
}

func (p *PeerConn) wireICE(sender SignalSender) {
	p.pc.OnICECandidate(func(c *pionwebrtc.ICECandidate) {
		if c == nil || sender.SendICE == nil {
			return
		}
		init := c.ToJSON()
		_ = sender.SendICE(protocol.RTCCandidate{
			Candidate:        init.Candidate,
			SDPMid:           init.SDPMid,
			SDPMLineIndex:    init.SDPMLineIndex,
			UsernameFragment: init.UsernameFragment,
		})
	})
}

// SetAnswer 设置远端 Answer SDP（Offerer 调用）。
func (p *PeerConn) SetAnswer(answerSDP string) error {
	return p.pc.SetRemoteDescription(pionwebrtc.SessionDescription{
		Type: pionwebrtc.SDPTypeAnswer,
		SDP:  answerSDP,
	})
}

// AddICECandidate 添加远端 ICE 候选。
func (p *PeerConn) AddICECandidate(cand protocol.RTCCandidate) error {
	return p.pc.AddICECandidate(pionwebrtc.ICECandidateInit{
		Candidate:        cand.Candidate,
		SDPMid:           cand.SDPMid,
		SDPMLineIndex:    cand.SDPMLineIndex,
		UsernameFragment: cand.UsernameFragment,
	})
}

// WaitOpen 在超时预算内等待 DataChannel 建立完毕。
func (p *PeerConn) WaitOpen(ctx context.Context) error {
	select {
	case <-p.openCh:
		return nil
	case <-p.closeCh:
		return errors.New("WebRTC 连接已关闭")
	case <-ctx.Done():
		return ctx.Err()
	}
}

// SendFrame 发送单个二进制分片帧，并在超过高水位时等待背压释放。
func (p *PeerConn) SendFrame(f *protocol.Frame) error {
	if p.dc == nil {
		return errors.New("DataChannel 尚未就绪")
	}
	raw, err := f.Marshal()
	if err != nil {
		return err
	}
	p.writeMu.Lock()
	defer p.writeMu.Unlock()

	for p.dc.BufferedAmount() > BufferedAmountHighWater {
		select {
		case <-p.lowCh:
		case <-p.closeCh:
			return io.EOF
		case <-time.After(100 * time.Millisecond):
		}
	}
	return p.dc.Send(raw)
}

// RecvFrame 阻塞接收下一帧。
func (p *PeerConn) RecvFrame() (*protocol.Frame, error) {
	select {
	case raw := <-p.recvCh:
		return protocol.DecodeFrame(raw)
	case <-p.closeCh:
		return nil, io.EOF
	}
}

// Close 关闭 DataChannel 与 PeerConnection。
func (p *PeerConn) Close() error {
	var err error
	p.once.Do(func() {
		close(p.closeCh)
		if p.dc != nil {
			_ = p.dc.Close()
		}
		err = p.pc.Close()
	})
	return err
}
