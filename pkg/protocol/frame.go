package protocol

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// 统一二进制分片帧常量（大端序 28 字节定长头）
const (
	FrameMagic0    byte   = 0x4D // 'M'
	FrameMagic1    byte   = 0x53 // 'S'
	FrameVersion   byte   = 0x01
	FrameHeaderLen        = 28
	MaxFrameSize   uint32 = 2 * 1024 * 1024 // 最大 2 MiB 载荷

	WebRTCChunkSize    = 64 * 1024   // WebRTC DataChannel 兼容默认分片 64 KiB
	WebRTCMaxChunkSize = 240 * 1024  // WebRTC 单帧协商安全上限 240 KiB（预留帧头与 E2EE 开销，兼容 256 KiB maxMessageSize）
	LANChunkSize       = 256 * 1024  // LAN TCP/TLS 直连兼容默认分片 256 KiB
	MaxChunkSize       = 1024 * 1024 // 新版本对端支持的最大单分片 1 MiB
	FrameChunkOverhead = 1024        // SCTP 单消息预留开销（28B 帧头 + 29B EnvelopeV1 + 余量）
)

// 帧类型枚举
const (
	FrameMetaReq      byte = 0x01
	FrameMetaResp     byte = 0x02
	FrameChunkReq     byte = 0x03
	FrameChunkData    byte = 0x04
	FrameChunkAck     byte = 0x05
	FrameZipStreamReq byte = 0x06
	FrameTransferDone byte = 0x07
	FrameTransferErr  byte = 0x08
)

var (
	ErrInvalidFrameMagic   = errors.New("数据帧 Magic 校验失败")
	ErrInvalidFrameVersion = errors.New("不支持的数据帧版本")
	ErrFramePayloadTooBig  = errors.New("数据帧载荷超过 2 MiB 上限")
)

// Frame 表示一条完整的二进制分片帧。
type Frame struct {
	Version    byte
	MsgType    byte
	StreamID   uint32
	FileIndex  uint32
	ChunkIndex uint32
	Offset     uint64
	Payload    []byte
}

// Marshal 将帧编码为大端序字节切片。
func (f *Frame) Marshal() ([]byte, error) {
	if uint32(len(f.Payload)) > MaxFrameSize {
		return nil, ErrFramePayloadTooBig
	}
	ver := f.Version
	if ver == 0 {
		ver = FrameVersion
	}
	buf := make([]byte, FrameHeaderLen+len(f.Payload))
	buf[0] = FrameMagic0
	buf[1] = FrameMagic1
	buf[2] = ver
	buf[3] = f.MsgType
	binary.BigEndian.PutUint32(buf[4:8], f.StreamID)
	binary.BigEndian.PutUint32(buf[8:12], f.FileIndex)
	binary.BigEndian.PutUint32(buf[12:16], f.ChunkIndex)
	binary.BigEndian.PutUint64(buf[16:24], f.Offset)
	binary.BigEndian.PutUint32(buf[24:28], uint32(len(f.Payload)))
	copy(buf[FrameHeaderLen:], f.Payload)
	return buf, nil
}

// DecodeFrame 从完整字节数组中解码单个二进制分片帧。
func DecodeFrame(data []byte) (*Frame, error) {
	if len(data) < FrameHeaderLen {
		return nil, fmt.Errorf("数据帧过短: %d < %d", len(data), FrameHeaderLen)
	}
	if data[0] != FrameMagic0 || data[1] != FrameMagic1 {
		return nil, ErrInvalidFrameMagic
	}
	if data[2] != FrameVersion {
		return nil, ErrInvalidFrameVersion
	}
	plen := binary.BigEndian.Uint32(data[24:28])
	if plen > MaxFrameSize {
		return nil, ErrFramePayloadTooBig
	}
	if len(data) != FrameHeaderLen+int(plen) {
		return nil, fmt.Errorf("数据帧长度不匹配: 实际 %d, 期望 %d", len(data), FrameHeaderLen+int(plen))
	}
	payload := make([]byte, plen)
	copy(payload, data[FrameHeaderLen:])
	return &Frame{
		Version:    data[2],
		MsgType:    data[3],
		StreamID:   binary.BigEndian.Uint32(data[4:8]),
		FileIndex:  binary.BigEndian.Uint32(data[8:12]),
		ChunkIndex: binary.BigEndian.Uint32(data[12:16]),
		Offset:     binary.BigEndian.Uint64(data[16:24]),
		Payload:    payload,
	}, nil
}

// WriteFrame 将帧流式写入 io.Writer。
func WriteFrame(w io.Writer, f *Frame) error {
	raw, err := f.Marshal()
	if err != nil {
		return err
	}
	_, err = w.Write(raw)
	return err
}

// ReadFrame 从 io.Reader 流式读取完整的一帧。
func ReadFrame(r io.Reader) (*Frame, error) {
	var hdr [FrameHeaderLen]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	if hdr[0] != FrameMagic0 || hdr[1] != FrameMagic1 {
		return nil, ErrInvalidFrameMagic
	}
	if hdr[2] != FrameVersion {
		return nil, ErrInvalidFrameVersion
	}
	plen := binary.BigEndian.Uint32(hdr[24:28])
	if plen > MaxFrameSize {
		return nil, ErrFramePayloadTooBig
	}
	payload := make([]byte, plen)
	if plen > 0 {
		if _, err := io.ReadFull(r, payload); err != nil {
			return nil, err
		}
	}
	return &Frame{
		Version:    hdr[2],
		MsgType:    hdr[3],
		StreamID:   binary.BigEndian.Uint32(hdr[4:8]),
		FileIndex:  binary.BigEndian.Uint32(hdr[8:12]),
		ChunkIndex: binary.BigEndian.Uint32(hdr[12:16]),
		Offset:     binary.BigEndian.Uint64(hdr[16:24]),
		Payload:    payload,
	}, nil
}

// 控制帧 JSON 辅助结构体
type MetaReqPayload struct {
	ShareToken string `json:"share_token,omitempty"`
	ShareID    string `json:"share_id,omitempty"`
	Passcode   string `json:"passcode,omitempty"`
	TransferID string `json:"transfer_id,omitempty"`
}

type MetaRespPayload struct {
	ShareID      string `json:"share_id"`
	Kind         string `json:"kind"`
	E2EEEnabled  bool   `json:"e2ee_enabled"`
	StreamPrefix string `json:"stream_prefix,omitempty"`
	ManifestJSON string `json:"manifest_json"`
	MaxChunkSize uint32 `json:"max_chunk_size,omitempty"`
}

type ChunkRange struct {
	StartChunk uint32 `json:"start_chunk"`
	EndChunk   uint32 `json:"end_chunk"` // 闭区间
}

type ChunkReqPayload struct {
	ShareToken string       `json:"share_token,omitempty"`
	ShareID    string       `json:"share_id,omitempty"`
	TransferID string       `json:"transfer_id,omitempty"`
	FileIndex  uint32       `json:"file_index"`
	ChunkSize  uint32       `json:"chunk_size"`
	Ranges     []ChunkRange `json:"ranges"`
	NoHash     bool         `json:"no_hash,omitempty"`
}

type ChunkAckPayload struct {
	LastChunk uint32 `json:"last_chunk"`
}

type ZipStreamReqPayload struct {
	ShareToken string `json:"share_token,omitempty"`
	ShareID    string `json:"share_id,omitempty"`
	TransferID string `json:"transfer_id,omitempty"`
}

type TransferDonePayload struct {
	FileIndex  uint32 `json:"file_index"`
	TotalBytes int64  `json:"total_bytes"`
	SHA256     string `json:"sha256,omitempty"`
}

// NewJSONFrame 构造载荷为 JSON 的控制帧。
func NewJSONFrame(msgType byte, streamID uint32, v any) (*Frame, error) {
	var data []byte
	var err error
	if v != nil {
		data, err = json.Marshal(v)
		if err != nil {
			return nil, err
		}
	}
	return &Frame{
		Version:  FrameVersion,
		MsgType:  msgType,
		StreamID: streamID,
		Payload:  data,
	}, nil
}
