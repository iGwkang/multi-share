package direct

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iGwkang/multi-share/internal/crypto"
	"github.com/iGwkang/multi-share/internal/transport/transfer"
	"github.com/iGwkang/multi-share/internal/transport/webrtc"
	"github.com/iGwkang/multi-share/pkg/protocol"
)

func TestIPFilters(t *testing.T) {
	v6Cases := []struct {
		ip   string
		want bool
	}{
		{"240e:3bd:328c:b2e1::1", true},
		{"2606:4700:4700::1111", true},
		{"::1", false},
		{"fe80::1", false},
		{"fd42:b3c4:3a20::1", false},
		{"2001:0000:4136:e378::1", false},
		{"2002:c000:0204::1", false},
	}
	for _, tc := range v6Cases {
		got := isPublicIPv6(net.ParseIP(tc.ip).To16())
		if got != tc.want {
			t.Fatalf("isPublicIPv6(%s) = %v, 期望 %v", tc.ip, got, tc.want)
		}
	}

	v4Cases := []struct {
		ip   string
		want bool
	}{
		{"1.1.1.1", true},
		{"114.114.114.114", true},
		{"10.0.0.1", false},
		{"172.16.0.1", false},
		{"192.168.1.1", false},
		{"100.64.0.1", false},
		{"100.127.255.254", false},
		{"127.0.0.1", false},
		{"169.254.1.1", false},
	}
	for _, tc := range v4Cases {
		got := isPublicIPv4(net.ParseIP(tc.ip))
		if got != tc.want {
			t.Fatalf("isPublicIPv4(%s) = %v, 期望 %v", tc.ip, got, tc.want)
		}
	}
}

func makeTempTestFile(t *testing.T, size int) (string, []byte, string) {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "payload.bin")
	data := make([]byte, size)
	if _, err := rand.Read(data); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return p, data, hex.EncodeToString(sum[:])
}

func TestDirectTCPTLSLoopback(t *testing.T) {
	pubA, privA, idA, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	pubB, privB, idB, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}

	const fileSize = 32 * 1024 * 1024
	srcPath, data, wantSHA := makeTempTestFile(t, fileSize)
	dstPath := filepath.Join(t.TempDir(), "out.bin")

	srv, err := StartServer(idA, pubA, privA, func(shareID string, fc *DirectTCPFrameConn) {
		provider := &transfer.ShareProvider{
			ShareID:      shareID,
			Kind:         "file",
			ManifestJSON: `{"title":"payload.bin"}`,
			FilePaths:    []string{srcPath},
			EntryNames:   []string{"payload.bin"},
		}
		_ = transfer.ServeFrameConn(fc, provider)
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	ep := "127.0.0.1:" + itoa(srv.Port())

	// 无效令牌必须被拒绝
	if fc, err := DialEndpoint(context.Background(), ep, "invalid-token", idA, idB, pubB, privB); err == nil {
		_, rerr := fc.RecvFrame()
		_ = fc.Close()
		if rerr == nil {
			t.Fatal("无效令牌未被服务端拒绝")
		}
	}

	tok, err := srv.Tokens().Issue("share-tcp", 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}

	fc, err := DialRace(context.Background(), []string{ep}, tok, idA, idB, pubB, privB)
	if err != nil {
		t.Fatalf("DialRace 失败: %v", err)
	}
	defer fc.Close()

	// 令牌必须为一次性
	if _, ok := srv.Tokens().Consume(tok); ok {
		t.Fatal("一次性令牌未在首次使用后销毁")
	}

	start := time.Now()
	var negotiated uint32
	_, err = transfer.DownloadViaFrameConn(fc, transfer.DownloadOptions{
		Ctx:                context.Background(),
		ShareID:            "share-tcp",
		FileIndex:          0,
		TotalSize:          fileSize,
		ExpectedSHA:        wantSHA,
		ChunkSize:          protocol.WebRTCChunkSize,
		AutoChunkSize:      true,
		PreferredChunkSize: protocol.MaxChunkSize,
		IsWebRTC:           false,
		OnChunkSize:        func(cs uint32) { negotiated = cs },
		SavePath:           dstPath,
	})
	if err != nil {
		t.Fatalf("Direct TCP 下载失败: %v", err)
	}
	elapsed := time.Since(start)
	t.Logf("Direct TCP+TLS 回环 32 MiB: chunk=%d B, 耗时=%v, 速率=%.2f MiB/s",
		negotiated, elapsed.Round(time.Millisecond), float64(fileSize)/(1024*1024)/elapsed.Seconds())

	got, err := os.ReadFile(dstPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Fatal("Direct TCP 下载内容不一致")
	}
}

func TestDirectICEQUICLoopback(t *testing.T) {
	pubA, privA, idA, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	pubB, privB, idB, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}

	const fileSize = 32 * 1024 * 1024
	srcPath, data, wantSHA := makeTempTestFile(t, fileSize)
	dstPath := filepath.Join(t.TempDir(), "out_quic.bin")

	agentA, err := NewQUICICEAgent(nil)
	if err != nil {
		t.Fatal(err)
	}
	agentB, err := NewQUICICEAgent(nil)
	if err != nil {
		_ = agentA.Close()
		t.Fatal(err)
	}

	uA, pA, cA, err := GatherICECredentials(agentA, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	uB, pB, cB, err := GatherICECredentials(agentB, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}

	qTok, err := crypto.RandomToken(32)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		qfc, aerr := AcceptQUIC(ctx, agentA, uB, pB, cB, qTok, idA, pubA, privA)
		if aerr != nil {
			errCh <- aerr
			return
		}
		provider := &transfer.ShareProvider{
			ShareID:      "share-quic",
			Kind:         "file",
			ManifestJSON: `{"title":"payload.bin"}`,
			FilePaths:    []string{srcPath},
			EntryNames:   []string{"payload.bin"},
		}
		errCh <- transfer.ServeFrameConn(qfc, provider)
	}()

	qfc, err := DialQUIC(ctx, agentB, uA, pA, cA, qTok, idA, idB, pubB, privB)
	if err != nil {
		select {
		case aerr := <-errCh:
			t.Logf("AcceptQUIC err: %v", aerr)
		default:
			t.Logf("AcceptQUIC still running")
		}
		t.Fatalf("DialQUIC 失败: %v", err)
	}
	defer qfc.Close()

	start := time.Now()
	var negotiated uint32
	_, err = transfer.DownloadViaFrameConn(qfc, transfer.DownloadOptions{
		Ctx:                ctx,
		ShareID:            "share-quic",
		FileIndex:          0,
		TotalSize:          fileSize,
		ExpectedSHA:        wantSHA,
		ChunkSize:          protocol.WebRTCChunkSize,
		AutoChunkSize:      true,
		PreferredChunkSize: protocol.MaxChunkSize,
		IsWebRTC:           false,
		OnChunkSize:        func(cs uint32) { negotiated = cs },
		SavePath:           dstPath,
	})
	if err != nil {
		t.Fatalf("QUIC 下载失败: %v", err)
	}
	elapsed := time.Since(start)
	t.Logf("Direct ICE+QUIC 大带宽回环 32 MiB: chunk=%d B, 耗时=%v, 速率=%.2f MiB/s",
		negotiated, elapsed.Round(time.Millisecond), float64(fileSize)/(1024*1024)/elapsed.Seconds())

	got, err := os.ReadFile(dstPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Fatal("QUIC 下载内容不一致")
	}
}

func TestDirectICEQUICParallelPoolLoopback(t *testing.T) {
	pubA, privA, idA, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	pubB, privB, idB, err := crypto.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}

	const fileSize = 128 * 1024 * 1024
	srcPath, data, wantSHA := makeTempTestFile(t, fileSize)
	dstPath := filepath.Join(t.TempDir(), "out_quic_par.bin")

	agentsA, lanesA, err := GatherQUICPool(nil, DefaultQUICConns, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	agentsB, lanesB, err := GatherQUICPool(nil, DefaultQUICConns, 2*time.Second)
	if err != nil {
		for _, a := range agentsA {
			_ = a.Close()
		}
		t.Fatal(err)
	}

	qTok, err := crypto.RandomToken(32)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	for i := range agentsA {
		ag := agentsA[i]
		rl := lanesB[i]
		go func() {
			qfc, aerr := AcceptQUIC(ctx, ag, rl.ICEUfrag, rl.ICEPwd, rl.ICECandidates, qTok, idA, pubA, privA)
			if aerr != nil {
				return
			}
			provider := &transfer.ShareProvider{
				ShareID:      "share-quic-par",
				Kind:         "file",
				ManifestJSON: `{"title":"payload.bin"}`,
				FilePaths:    []string{srcPath},
				EntryNames:   []string{"payload.bin"},
			}
			_ = transfer.ServeFrameConn(qfc, provider)
		}()
	}

	qfcs, err := DialQUICPool(ctx, agentsB, lanesA, qTok, idA, idB, pubB, privB)
	if err != nil {
		t.Fatalf("DialQUICPool 失败: %v", err)
	}
	fcs := make([]webrtc.FrameConn, len(qfcs))
	for i, c := range qfcs {
		fcs[i] = c
	}

	start := time.Now()
	var negotiated uint32
	_, err = transfer.DownloadParallel(fcs, transfer.DownloadOptions{
		Ctx:                ctx,
		ShareID:            "share-quic-par",
		FileIndex:          0,
		TotalSize:          fileSize,
		ExpectedSHA:        wantSHA,
		ChunkSize:          protocol.WebRTCChunkSize,
		AutoChunkSize:      true,
		PreferredChunkSize: protocol.MaxChunkSize,
		IsWebRTC:           false,
		OnChunkSize:        func(cs uint32) { negotiated = cs },
		SavePath:           dstPath,
	})
	if err != nil {
		t.Fatalf("并发 QUIC 下载失败: %v", err)
	}
	elapsed := time.Since(start)
	t.Logf("Direct ICE+QUIC %d通道并行回环 128 MiB: chunk=%d B, 耗时=%v, 速率=%.2f MiB/s (%.0f Mbps)",
		len(qfcs), negotiated, elapsed.Round(time.Millisecond),
		float64(fileSize)/(1024*1024)/elapsed.Seconds(),
		float64(fileSize)*8/(1024*1024)/elapsed.Seconds())

	got, err := os.ReadFile(dstPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Fatal("并发 QUIC 下载内容不一致")
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [12]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
