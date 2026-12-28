package transfer

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/iGwkang/multi-share/internal/transport/webrtc"
	"github.com/iGwkang/multi-share/pkg/protocol"
)

type memFrameConn struct {
	in   chan *protocol.Frame
	out  chan *protocol.Frame
	done chan struct{}
	once sync.Once
}

func newMemFramePair(buf int) (*memFrameConn, *memFrameConn) {
	a2b := make(chan *protocol.Frame, buf)
	b2a := make(chan *protocol.Frame, buf)
	return &memFrameConn{in: b2a, out: a2b, done: make(chan struct{})},
		&memFrameConn{in: a2b, out: b2a, done: make(chan struct{})}
}

func (c *memFrameConn) SendFrame(f *protocol.Frame) error {
	select {
	case c.out <- f:
		return nil
	case <-c.done:
		return os.ErrClosed
	}
}

func (c *memFrameConn) RecvFrame() (*protocol.Frame, error) {
	select {
	case f := <-c.in:
		return f, nil
	case <-c.done:
		return nil, os.ErrClosed
	}
}

func (c *memFrameConn) Close() error {
	c.once.Do(func() { close(c.done) })
	return nil
}

func TestNegotiateChunkSize(t *testing.T) {
	cases := []struct {
		name           string
		preferred      uint32
		peerMaxChunk   uint32
		maxMessageSize uint32
		isWebRTC       bool
		want           uint32
	}{
		{"LAN旧发布端封顶256KiB", protocol.MaxChunkSize, 0, 0, false, protocol.LANChunkSize},
		{"LAN新发布端协商1MiB", protocol.MaxChunkSize, protocol.MaxChunkSize, 0, false, protocol.MaxChunkSize},
		{"WebRTC浏览器默认256KiB消息", protocol.MaxChunkSize, protocol.MaxChunkSize, 262144, true, 240 * 1024},
		{"WebRTC旧发布端无字段", protocol.MaxChunkSize, 0, 262144, true, 240 * 1024},
		{"WebRTC新双端1MiB消息", protocol.MaxChunkSize, protocol.MaxChunkSize, 1024 * 1024, true, 1008 * 1024},
		{"WebRTC老对端64KiB消息", protocol.MaxChunkSize, protocol.MaxChunkSize, 65536, true, 48 * 1024},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := NegotiateChunkSize(tc.preferred, tc.peerMaxChunk, tc.maxMessageSize, tc.isWebRTC)
			if got != tc.want {
				t.Fatalf("NegotiateChunkSize(%d,%d,%d,%v) = %d, 期望 %d",
					tc.preferred, tc.peerMaxChunk, tc.maxMessageSize, tc.isWebRTC, got, tc.want)
			}
		})
	}
}

func TestTransfer1MiBChunkAndCoalescedWrite(t *testing.T) {
	for _, e2ee := range []bool{false, true} {
		name := "plain"
		if e2ee {
			name = "e2ee"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			srcPath := filepath.Join(dir, "src.bin")
			dstPath := filepath.Join(dir, "dst.bin")

			data := make([]byte, 5*1024*1024+12345)
			if _, err := rand.Read(data); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(srcPath, data, 0o644); err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256(data)
			wantSHA := hex.EncodeToString(sum[:])

			var key []byte
			if e2ee {
				key = make([]byte, 32)
				if _, err := rand.Read(key); err != nil {
					t.Fatal(err)
				}
			}

			srvConn, cliConn := newMemFramePair(16)
			provider := &ShareProvider{
				ShareID:      "share-1",
				Kind:         "file",
				E2EEEnabled:  e2ee,
				ContentKey:   key,
				ManifestJSON: `{"title":"src.bin"}`,
				FilePaths:    []string{srcPath},
				EntryNames:   []string{"src.bin"},
			}
			go func() { _ = ServeFrameConn(srvConn, provider) }()

			var negotiated uint32
			bm, err := DownloadViaFrameConn(cliConn, DownloadOptions{
				Ctx:                context.Background(),
				ShareID:            "share-1",
				FileIndex:          0,
				TotalSize:          int64(len(data)),
				ExpectedSHA:        wantSHA,
				ChunkSize:          protocol.WebRTCChunkSize,
				AutoChunkSize:      true,
				PreferredChunkSize: protocol.MaxChunkSize,
				IsWebRTC:           false,
				OnChunkSize:        func(cs uint32) { negotiated = cs },
				SavePath:           dstPath,
				E2EEEnabled:        e2ee,
				ContentKey:         key,
			})
			_ = cliConn.Close()
			if err != nil {
				t.Fatalf("下载失败: %v", err)
			}
			if negotiated != protocol.MaxChunkSize {
				t.Fatalf("期望协商分片为 %d，实际 %d", protocol.MaxChunkSize, negotiated)
			}
			got, err := os.ReadFile(dstPath)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, data) {
				t.Fatalf("文件内容不一致")
			}
			if cb := CompletedBytes(bm, int64(len(data)), negotiated); cb != int64(len(data)) {
				t.Fatalf("位图已完成字节不匹配: got %d want %d", cb, len(data))
			}
		})
	}
}

func TestWebRTCLoopbackTransfer(t *testing.T) {
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "big.bin")
	dstPath := filepath.Join(dir, "big_dl.bin")

	const fileSize = 16 * 1024 * 1024
	data := make([]byte, fileSize)
	if _, err := rand.Read(data); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(srcPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	wantSHA := hex.EncodeToString(sum[:])

	var offerer *webrtc.PeerConn
	var answerer *webrtc.PeerConn
	var offerSDP string
	var err error

	offerer, err = webrtc.NewOfferer(nil, webrtc.SignalSender{
		SendSDP: func(msgType, sdp string) error {
			offerSDP = sdp
			return nil
		},
		SendICE: func(cand protocol.RTCCandidate) error {
			go func() {
				for i := 0; i < 50 && answerer == nil; i++ {
					time.Sleep(5 * time.Millisecond)
				}
				if answerer != nil {
					_ = answerer.AddICECandidate(cand)
				}
			}()
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer offerer.Close()

	answerer, err = webrtc.NewAnswerer(nil, offerSDP, webrtc.SignalSender{
		SendSDP: func(msgType, sdp string) error {
			return offerer.SetAnswer(sdp)
		},
		SendICE: func(cand protocol.RTCCandidate) error {
			return offerer.AddICECandidate(cand)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer answerer.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := offerer.WaitOpen(ctx); err != nil {
		t.Fatalf("offerer WaitOpen: %v", err)
	}
	if err := answerer.WaitOpen(ctx); err != nil {
		t.Fatalf("answerer WaitOpen: %v", err)
	}

	provider := &ShareProvider{
		ShareID:      "rtc-share",
		Kind:         "file",
		ManifestJSON: `{"title":"big.bin"}`,
		FilePaths:    []string{srcPath},
		EntryNames:   []string{"big.bin"},
	}
	go func() { _ = ServeFrameConn(answerer, provider) }()

	start := time.Now()
	var negotiated uint32
	_, err = DownloadViaFrameConn(offerer, DownloadOptions{
		Ctx:                ctx,
		ShareID:            "rtc-share",
		FileIndex:          0,
		TotalSize:          fileSize,
		ExpectedSHA:        wantSHA,
		ChunkSize:          protocol.WebRTCChunkSize,
		AutoChunkSize:      true,
		PreferredChunkSize: protocol.MaxChunkSize,
		MaxMessageSize:     offerer.MaxMessageSize(),
		IsWebRTC:           true,
		OnChunkSize:        func(cs uint32) { negotiated = cs },
		SavePath:           dstPath,
	})
	if err != nil {
		t.Fatalf("WebRTC 回环下载失败: %v", err)
	}
	elapsed := time.Since(start)
	mbps := float64(fileSize) / (1024 * 1024) / elapsed.Seconds()
	t.Logf("WebRTC 回环 16 MiB: chunk=%d B, maxMsg=%d B, 耗时=%v, 速率=%.2f MiB/s",
		negotiated, offerer.MaxMessageSize(), elapsed.Round(time.Millisecond), mbps)

	got, err := os.ReadFile(dstPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Fatalf("WebRTC 回环文件内容不一致")
	}
}
