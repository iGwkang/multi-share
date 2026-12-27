package protocol

import (
	"bytes"
	"testing"
)

func TestFrameMarshalDecodeRoundTrip(t *testing.T) {
	src := &Frame{
		Version:    FrameVersion,
		MsgType:    FrameChunkData,
		StreamID:   7,
		FileIndex:  2,
		ChunkIndex: 15,
		Offset:     15 * 65536,
		Payload:    []byte("hello multi-share 分片数据"),
	}
	raw, err := src.Marshal()
	if err != nil {
		t.Fatalf("编码失败: %v", err)
	}
	if len(raw) != FrameHeaderLen+len(src.Payload) {
		t.Fatalf("编码长度异常: %d", len(raw))
	}
	got, err := DecodeFrame(raw)
	if err != nil {
		t.Fatalf("解码失败: %v", err)
	}
	if got.MsgType != src.MsgType || got.StreamID != src.StreamID ||
		got.FileIndex != src.FileIndex || got.ChunkIndex != src.ChunkIndex ||
		got.Offset != src.Offset || !bytes.Equal(got.Payload, src.Payload) {
		t.Fatalf("解码结果与原始帧不一致: %+v != %+v", got, src)
	}

	// 验证流式读写
	var buf bytes.Buffer
	if err := WriteFrame(&buf, src); err != nil {
		t.Fatalf("流式写入失败: %v", err)
	}
	got2, err := ReadFrame(&buf)
	if err != nil {
		t.Fatalf("流式读取失败: %v", err)
	}
	if !bytes.Equal(got2.Payload, src.Payload) {
		t.Fatalf("流式读取载荷不一致")
	}
}

func TestFrameInvalidCases(t *testing.T) {
	badMagic := make([]byte, FrameHeaderLen)
	badMagic[0] = 'X'
	badMagic[1] = 'Y'
	badMagic[2] = FrameVersion
	if _, err := DecodeFrame(badMagic); err != ErrInvalidFrameMagic {
		t.Fatalf("期望 ErrInvalidFrameMagic，实际: %v", err)
	}

	badVer := make([]byte, FrameHeaderLen)
	badVer[0] = FrameMagic0
	badVer[1] = FrameMagic1
	badVer[2] = 99
	if _, err := DecodeFrame(badVer); err != ErrInvalidFrameVersion {
		t.Fatalf("期望 ErrInvalidFrameVersion，实际: %v", err)
	}

	oversized := &Frame{MsgType: FrameChunkData, Payload: make([]byte, MaxFrameSize+1)}
	if _, err := oversized.Marshal(); err != ErrFramePayloadTooBig {
		t.Fatalf("期望 ErrFramePayloadTooBig，实际: %v", err)
	}
}

func TestValidateDomain(t *testing.T) {
	valid := []struct {
		in   string
		want string
	}{
		{"  设计部-内网  ", "设计部-内网"},
		{"room_01", "room_01"},
		{"a", "a"},
	}
	for _, tc := range valid {
		got, err := NormalizeAndValidateDomain(tc.in)
		if err != nil || got != tc.want {
			t.Fatalf("域名 %q 期望 %q，实际 %q err=%v", tc.in, tc.want, got, err)
		}
	}
	invalid := []string{"", "   ", "a/b", "a\\b", "a?b", "a#b", "bad\x00name"}
	for _, in := range invalid {
		if _, err := NormalizeAndValidateDomain(in); err == nil {
			t.Fatalf("非法域名 %q 应返回错误", in)
		}
	}
}

func TestErrorCatalogStandardMessage(t *testing.T) {
	err := NewError(ErrP2PFailedRelayDisabled)
	if err.Message != "无法建立 P2P 直连，且当前服务端未开启转发选项" {
		t.Fatalf("标准错误文案不一致: %s", err.Message)
	}
	if ErrorHTTPStatus(ErrP2PFailedRelayDisabled) != 503 {
		t.Fatalf("HTTP 状态码应为 503")
	}
}
