package transfer

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iGwkang/multi-share/internal/crypto"
	"github.com/iGwkang/multi-share/internal/transport/webrtc"
	"github.com/iGwkang/multi-share/pkg/protocol"
)

// ShareProvider 向统一二进制分片帧服务端提供本地文件与权限/计数回调。
type ShareProvider struct {
	ShareID      string
	Kind         string
	E2EEEnabled  bool
	ContentKey   []byte
	ManifestJSON string
	FilePaths    []string
	EntryNames   []string
	ArchiveName  string
	Acquire      func(transferID string) error
	Release      func(transferID string)
}

// ServeFrameConn 在任意 FrameConn（LAN/WebRTC/Relay）上响应元数据、分片与流式 ZIP 请求。
func ServeFrameConn(fc webrtc.FrameConn, provider *ShareProvider) error {
	return ServeFrameConnWithFirst(fc, nil, provider)
}

// ServeFrameConnWithFirst 在已读取首帧（例如 LAN 路由查找 share_id）后继续服务后续帧。
func ServeFrameConnWithFirst(fc webrtc.FrameConn, first *protocol.Frame, provider *ShareProvider) error {
	defer fc.Close()

	var streamPrefix []byte
	if provider.E2EEEnabled {
		var err error
		streamPrefix, err = crypto.RandomBytes(8)
		if err != nil {
			return err
		}
	}

	sendErr := func(streamID uint32, pe *protocol.ProtocolError) {
		if f, err := protocol.NewJSONFrame(protocol.FrameTransferErr, streamID, pe); err == nil {
			_ = fc.SendFrame(f)
		}
	}

	for {
		var frame *protocol.Frame
		var err error
		if first != nil {
			frame = first
			first = nil
		} else {
			frame, err = fc.RecvFrame()
			if err != nil {
				return err
			}
		}
		switch frame.MsgType {
		case protocol.FrameMetaReq:
			resp := protocol.MetaRespPayload{
				ShareID:      provider.ShareID,
				Kind:         provider.Kind,
				E2EEEnabled:  provider.E2EEEnabled,
				ManifestJSON: provider.ManifestJSON,
				MaxChunkSize: protocol.MaxChunkSize,
			}
			if len(streamPrefix) > 0 {
				resp.StreamPrefix = base64.RawURLEncoding.EncodeToString(streamPrefix)
			}
			f, err := protocol.NewJSONFrame(protocol.FrameMetaResp, frame.StreamID, resp)
			if err == nil {
				_ = fc.SendFrame(f)
			}

		case protocol.FrameChunkReq:
			var req protocol.ChunkReqPayload
			if err := json.Unmarshal(frame.Payload, &req); err != nil {
				sendErr(frame.StreamID, protocol.NewError(protocol.ErrBadRequest))
				continue
			}
			if int(req.FileIndex) >= len(provider.FilePaths) {
				sendErr(frame.StreamID, protocol.NewError(protocol.ErrShareNotFound, "文件索引不存在"))
				continue
			}
			if provider.Acquire != nil {
				if err := provider.Acquire(req.TransferID); err != nil {
					if pe, ok := err.(*protocol.ProtocolError); ok {
						sendErr(frame.StreamID, pe)
					} else {
						sendErr(frame.StreamID, protocol.NewError(protocol.ErrForbidden, err.Error()))
					}
					continue
				}
			}
			sentBytes, err := sendFileRanges(fc, frame.StreamID, provider, req, streamPrefix)
			if err != nil {
				if sentBytes == 0 && provider.Release != nil {
					provider.Release(req.TransferID)
				}
				if pe, ok := err.(*protocol.ProtocolError); ok {
					sendErr(frame.StreamID, pe)
				} else {
					sendErr(frame.StreamID, protocol.NewError(protocol.ErrSourceFileMissing, err.Error()))
				}
			}

		case protocol.FrameZipStreamReq:
			var req protocol.ZipStreamReqPayload
			_ = json.Unmarshal(frame.Payload, &req)
			if provider.Acquire != nil {
				if err := provider.Acquire(req.TransferID); err != nil {
					if pe, ok := err.(*protocol.ProtocolError); ok {
						sendErr(frame.StreamID, pe)
					}
					continue
				}
			}
			if err := sendZipStream(fc, frame.StreamID, provider, streamPrefix); err != nil {
				if provider.Release != nil {
					provider.Release(req.TransferID)
				}
				sendErr(frame.StreamID, protocol.NewError(protocol.ErrSourceFileMissing, err.Error()))
			}
		}
	}
}

func sendFileRanges(fc webrtc.FrameConn, streamID uint32, p *ShareProvider, req protocol.ChunkReqPayload, streamPrefix []byte) (int64, error) {
	fp := p.FilePaths[req.FileIndex]
	f, err := os.Open(fp)
	if err != nil {
		return 0, protocol.NewError(protocol.ErrSourceFileMissing)
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		return 0, protocol.NewError(protocol.ErrSourceFileMissing)
	}
	totalSize := st.Size()
	chunkSize := int64(req.ChunkSize)
	if chunkSize <= 0 || chunkSize > protocol.MaxChunkSize {
		chunkSize = protocol.WebRTCChunkSize
	}

	var sentBytes int64
	totalChunks := uint32(1)
	if totalSize > 0 {
		totalChunks = uint32((totalSize + chunkSize - 1) / chunkSize)
	}

	// 单次完整连续请求时边读边计算 SHA-256，避免结束后再全盘重读一遍
	streamHash := totalSize >= 0 && len(req.Ranges) == 1 &&
		req.Ranges[0].StartChunk == 0 && req.Ranges[0].EndChunk >= totalChunks-1
	var h io.Writer
	hasher := sha256.New()
	if streamHash {
		h = hasher
	}

	curOff := int64(-1)
	for _, rg := range req.Ranges {
		for ci := rg.StartChunk; ci <= rg.EndChunk && ci < totalChunks; ci++ {
			off := int64(ci) * chunkSize
			var payload []byte
			if totalSize > 0 {
				if curOff != off {
					if _, err := f.Seek(off, io.SeekStart); err != nil {
						return sentBytes, err
					}
					curOff = off
				}
				toRead := chunkSize
				if off+toRead > totalSize {
					toRead = totalSize - off
				}
				payload = make([]byte, toRead)
				n, err := io.ReadFull(f, payload)
				if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
					return sentBytes, err
				}
				payload = payload[:n]
				curOff += int64(n)
				if h != nil {
					_, _ = h.Write(payload)
				}
			}
			isFinal := ci == totalChunks-1
			if p.E2EEEnabled {
				enc, err := crypto.EncryptChunk(p.ContentKey, streamPrefix, p.ShareID, req.FileIndex, ci, isFinal, payload)
				if err != nil {
					return sentBytes, err
				}
				payload = enc
			}
			if err := fc.SendFrame(&protocol.Frame{
				Version:    protocol.FrameVersion,
				MsgType:    protocol.FrameChunkData,
				StreamID:   streamID,
				FileIndex:  req.FileIndex,
				ChunkIndex: ci,
				Offset:     uint64(off),
				Payload:    payload,
			}); err != nil {
				return sentBytes, err
			}
			sentBytes += int64(len(payload))
		}
	}

	hashHex := ""
	if streamHash {
		hashHex = hex.EncodeToString(hasher.Sum(nil))
	} else if !req.NoHash {
		if _, err := f.Seek(0, io.SeekStart); err == nil {
			fh := sha256.New()
			_, _ = io.Copy(fh, f)
			hashHex = hex.EncodeToString(fh.Sum(nil))
		}
	}
	done, _ := protocol.NewJSONFrame(protocol.FrameTransferDone, streamID, protocol.TransferDonePayload{
		FileIndex:  req.FileIndex,
		TotalBytes: totalSize,
		SHA256:     hashHex,
	})
	_ = fc.SendFrame(done)
	return sentBytes, nil
}

func sendZipStream(fc webrtc.FrameConn, streamID uint32, p *ShareProvider, streamPrefix []byte) error {
	pr, pw := io.Pipe()
	go func() {
		zw := zip.NewWriter(pw)
		for i, fp := range p.FilePaths {
			f, err := os.Open(fp)
			if err != nil {
				continue
			}
			name := filepath.Base(fp)
			if i < len(p.EntryNames) && p.EntryNames[i] != "" {
				name = p.EntryNames[i]
			}
			w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
			if err == nil {
				_, _ = io.CopyBuffer(w, f, make([]byte, 256*1024))
			}
			_ = f.Close()
		}
		_ = zw.Close()
		_ = pw.Close()
	}()

	buf := make([]byte, protocol.WebRTCChunkSize)
	var ci uint32
	var off uint64
	var total int64
	for {
		n, err := pr.Read(buf)
		isFinal := err == io.EOF
		if n > 0 || (isFinal && ci == 0) {
			payload := make([]byte, n)
			copy(payload, buf[:n])
			if p.E2EEEnabled {
				payload, err = crypto.EncryptChunk(p.ContentKey, streamPrefix, p.ShareID, 0xFFFFFFFE, ci, isFinal, payload)
				if err != nil {
					_ = pr.Close()
					return err
				}
			}
			if werr := fc.SendFrame(&protocol.Frame{
				Version:    protocol.FrameVersion,
				MsgType:    protocol.FrameChunkData,
				StreamID:   streamID,
				FileIndex:  0xFFFFFFFE,
				ChunkIndex: ci,
				Offset:     off,
				Payload:    payload,
			}); werr != nil {
				_ = pr.Close()
				return werr
			}
			off += uint64(n)
			total += int64(n)
			ci++
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			_ = pr.Close()
			return err
		}
	}
	done, _ := protocol.NewJSONFrame(protocol.FrameTransferDone, streamID, protocol.TransferDonePayload{
		FileIndex:  0xFFFFFFFE,
		TotalBytes: total,
	})
	_ = fc.SendFrame(done)
	return nil
}

// Bitmap 工具用于断点续传记录已完成分片。
func NewBitmap(numChunks uint32) []byte {
	return make([]byte, (numChunks+7)/8)
}

func SetBit(bm []byte, idx uint32) {
	b := idx / 8
	if int(b) < len(bm) {
		bm[b] |= 1 << (idx % 8)
	}
}

func HasBit(bm []byte, idx uint32) bool {
	b := idx / 8
	if int(b) >= len(bm) {
		return false
	}
	return (bm[b] & (1 << (idx % 8))) != 0
}

// MissingRanges 将位图中未完成的分片合并为连续闭区间。
func MissingRanges(bm []byte, totalChunks uint32) []protocol.ChunkRange {
	var ranges []protocol.ChunkRange
	inRange := false
	var start uint32
	for i := uint32(0); i < totalChunks; i++ {
		if !HasBit(bm, i) {
			if !inRange {
				start = i
				inRange = true
			}
		} else if inRange {
			ranges = append(ranges, protocol.ChunkRange{StartChunk: start, EndChunk: i - 1})
			inRange = false
		}
	}
	if inRange {
		ranges = append(ranges, protocol.ChunkRange{StartChunk: start, EndChunk: totalChunks - 1})
	}
	return ranges
}

const coalesceWriteBufferSize = 4 * 1024 * 1024

// NegotiateChunkSize 根据对端声明的 max_chunk_size 与传输层限制计算向后兼容的分片大小。
func NegotiateChunkSize(preferred, peerMaxChunk, maxMessageSize uint32, isWebRTC bool) uint32 {
	peerCap := peerMaxChunk
	if peerCap == 0 {
		peerCap = protocol.LANChunkSize
	}
	if peerCap > protocol.MaxChunkSize {
		peerCap = protocol.MaxChunkSize
	}
	if !isWebRTC {
		target := preferred
		if target == 0 || target > peerCap {
			target = peerCap
		}
		if target < protocol.WebRTCChunkSize {
			target = protocol.WebRTCChunkSize
		}
		return target
	}
	msgLimit := maxMessageSize
	if msgLimit == 0 {
		msgLimit = protocol.LANChunkSize
	}
	if msgLimit < protocol.WebRTCChunkSize+protocol.FrameChunkOverhead {
		return 48 * 1024
	}
	safeLimit := ((msgLimit - protocol.FrameChunkOverhead) / (16 * 1024)) * (16 * 1024)
	limit := peerCap
	if safeLimit < limit {
		limit = safeLimit
	}
	if preferred > 0 && preferred < limit {
		limit = preferred
	}
	if limit < protocol.WebRTCChunkSize {
		return protocol.WebRTCChunkSize
	}
	return limit
}

// DownloadOptions 定义接收端下载与断点续传参数。
type DownloadOptions struct {
	Ctx                context.Context
	ShareID            string
	TransferID         string
	FileIndex          uint32
	TotalSize          int64
	ExpectedSHA        string
	ChunkSize          uint32
	AutoChunkSize      bool   // 为新传输按 META_RESP 与传输上限自动协商分片大小（断点续传时忽略）
	PreferredChunkSize uint32 // AutoChunkSize 开启时的期望上限
	MaxMessageSize     uint32 // WebRTC SCTP 协商的单消息上限
	IsWebRTC           bool
	OnChunkSize        func(chunkSize uint32)
	SavePath           string
	E2EEEnabled        bool
	ContentKey         []byte
	ExistingBM         []byte
	OnProgress         func(transferred int64, bm []byte)
	ZipMode            bool
}

// CompletedBytes 根据已完成分片位图计算已落盘字节数（用于断点续传进度展示）。
func CompletedBytes(bm []byte, totalSize int64, chunkSize uint32) int64 {
	if len(bm) == 0 || totalSize <= 0 || chunkSize == 0 {
		return 0
	}
	cs := int64(chunkSize)
	totalChunks := uint32((totalSize + cs - 1) / cs)
	var sum int64
	for i := uint32(0); i < totalChunks; i++ {
		if HasBit(bm, i) {
			off := int64(i) * cs
			rem := totalSize - off
			if rem > cs {
				sum += cs
			} else if rem > 0 {
				sum += rem
			}
		}
	}
	return sum
}

// DownloadViaFrameConn 从任意 FrameConn 下载文件或流式 ZIP，支持断点续传、取消暂停与 SHA-256 校验。
func DownloadViaFrameConn(fc webrtc.FrameConn, opts DownloadOptions) ([]byte, error) {
	if opts.ChunkSize == 0 {
		opts.ChunkSize = protocol.WebRTCChunkSize
	}
	if opts.Ctx != nil {
		stopCancel := make(chan struct{})
		defer close(stopCancel)
		go func() {
			select {
			case <-opts.Ctx.Done():
				_ = fc.Close()
			case <-stopCancel:
			}
		}()
	}
	if err := os.MkdirAll(filepath.Dir(opts.SavePath), 0o755); err != nil {
		return nil, err
	}
	metaReq, _ := protocol.NewJSONFrame(protocol.FrameMetaReq, 1, protocol.MetaReqPayload{
		ShareID:    opts.ShareID,
		TransferID: opts.TransferID,
	})
	if err := fc.SendFrame(metaReq); err != nil {
		return nil, err
	}
	mf, err := fc.RecvFrame()
	if err != nil {
		return nil, err
	}
	if mf.MsgType == protocol.FrameTransferErr {
		var pe protocol.ProtocolError
		_ = json.Unmarshal(mf.Payload, &pe)
		return nil, &pe
	}
	if mf.MsgType != protocol.FrameMetaResp {
		return nil, fmt.Errorf("期望 META_RESP，实际 0x%02x", mf.MsgType)
	}
	var metaResp protocol.MetaRespPayload
	_ = json.Unmarshal(mf.Payload, &metaResp)
	var streamPrefix []byte
	if metaResp.StreamPrefix != "" {
		streamPrefix, _ = base64.RawURLEncoding.DecodeString(metaResp.StreamPrefix)
	}

	partPath := opts.SavePath + ".part"
	f, err := os.OpenFile(partPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	if opts.ZipMode {
		if err := f.Truncate(0); err != nil {
			return nil, err
		}
		zr, _ := protocol.NewJSONFrame(protocol.FrameZipStreamReq, 1, protocol.ZipStreamReqPayload{
			ShareID:    opts.ShareID,
			TransferID: opts.TransferID,
		})
		if err := fc.SendFrame(zr); err != nil {
			return nil, err
		}
	} else {
		if opts.AutoChunkSize && len(opts.ExistingBM) == 0 {
			negotiated := NegotiateChunkSize(opts.PreferredChunkSize, metaResp.MaxChunkSize, opts.MaxMessageSize, opts.IsWebRTC)
			opts.ChunkSize = negotiated
			if opts.OnChunkSize != nil {
				opts.OnChunkSize(negotiated)
			}
		}
		totalChunks := uint32(1)
		if opts.TotalSize > 0 {
			totalChunks = uint32((opts.TotalSize + int64(opts.ChunkSize) - 1) / int64(opts.ChunkSize))
		}
		bm := opts.ExistingBM
		if len(bm) != len(NewBitmap(totalChunks)) {
			bm = NewBitmap(totalChunks)
		}
		ranges := MissingRanges(bm, totalChunks)
		if len(ranges) == 0 {
			_ = f.Close()
			if err := os.Rename(partPath, opts.SavePath); err != nil {
				return nil, err
			}
			return bm, nil
		}
		cr, _ := protocol.NewJSONFrame(protocol.FrameChunkReq, 1, protocol.ChunkReqPayload{
			ShareID:    opts.ShareID,
			TransferID: opts.TransferID,
			FileIndex:  opts.FileIndex,
			ChunkSize:  opts.ChunkSize,
			Ranges:     ranges,
		})
		if err := fc.SendFrame(cr); err != nil {
			return nil, err
		}
		opts.ExistingBM = bm
	}

	bm := opts.ExistingBM
	totalChunks := uint32(1)
	if !opts.ZipMode && opts.TotalSize > 0 {
		totalChunks = uint32((opts.TotalSize + int64(opts.ChunkSize) - 1) / int64(opts.ChunkSize))
	}
	transferred := int64(0)
	if !opts.ZipMode && len(bm) > 0 {
		transferred = CompletedBytes(bm, opts.TotalSize, opts.ChunkSize)
	}

	// 聚合连续顺序分片后再批量 WriteAt，且仅在真正落盘成功后更新位图以保证断点续传安全
	var writeBuf []byte
	var writeStartOff int64
	var pendingChunks []uint32
	lastFlush := time.Now()
	flush := func() error {
		if len(writeBuf) == 0 {
			return nil
		}
		if _, err := f.WriteAt(writeBuf, writeStartOff); err != nil {
			return err
		}
		if !opts.ZipMode && bm != nil {
			for _, ci := range pendingChunks {
				SetBit(bm, ci)
			}
		}
		writeBuf = writeBuf[:0]
		pendingChunks = pendingChunks[:0]
		lastFlush = time.Now()
		return nil
	}

	for {
		fr, err := fc.RecvFrame()
		if err != nil {
			_ = flush()
			if opts.Ctx != nil && opts.Ctx.Err() != nil {
				return bm, opts.Ctx.Err()
			}
			return bm, err
		}
		switch fr.MsgType {
		case protocol.FrameChunkData:
			data := fr.Payload
			if opts.E2EEEnabled {
				isFinal := opts.ZipMode && false
				if !opts.ZipMode {
					isFinal = fr.ChunkIndex == totalChunks-1
				}
				var derr error
				data, derr = crypto.DecryptChunk(opts.ContentKey, streamPrefix, opts.ShareID, fr.FileIndex, fr.ChunkIndex, isFinal, data)
				if derr != nil {
					if opts.ZipMode {
						// 流式 ZIP 无法预知总分片数，尝试 isFinal=true
						data, derr = crypto.DecryptChunk(opts.ContentKey, streamPrefix, opts.ShareID, fr.FileIndex, fr.ChunkIndex, true, fr.Payload)
					}
					if derr != nil {
						_ = flush()
						return bm, derr
					}
				}
			}
			frOff := int64(fr.Offset)
			if len(writeBuf) > 0 && writeStartOff+int64(len(writeBuf)) != frOff {
				if err := flush(); err != nil {
					return bm, err
				}
			}
			if len(writeBuf) == 0 {
				writeStartOff = frOff
			}
			writeBuf = append(writeBuf, data...)
			if !opts.ZipMode && bm != nil {
				pendingChunks = append(pendingChunks, fr.ChunkIndex)
			}
			transferred += int64(len(data))
			if len(writeBuf) >= coalesceWriteBufferSize || time.Since(lastFlush) >= 200*time.Millisecond {
				if err := flush(); err != nil {
					return bm, err
				}
			}
			if opts.OnProgress != nil {
				opts.OnProgress(transferred, bm)
			}
		case protocol.FrameTransferDone:
			if err := flush(); err != nil {
				return bm, err
			}
			var done protocol.TransferDonePayload
			_ = json.Unmarshal(fr.Payload, &done)
			_ = f.Close()
			if !opts.ZipMode {
				wantSHA := opts.ExpectedSHA
				if wantSHA == "" {
					wantSHA = done.SHA256
				}
				if wantSHA != "" {
					gotSHA, err := fileSHA256(partPath)
					if err != nil || gotSHA != wantSHA {
						return bm, protocol.NewError(protocol.ErrChecksumMismatch)
					}
				}
			}
			if err := os.Rename(partPath, opts.SavePath); err != nil {
				return nil, err
			}
			return bm, nil
		case protocol.FrameTransferErr:
			_ = flush()
			var pe protocol.ProtocolError
			_ = json.Unmarshal(fr.Payload, &pe)
			return bm, &pe
		}
	}
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// splitMissingRanges 将待下载的缺失区间按分片数量均匀切分为最多 parts 组连续区间（供多连接并发拉取）。
func splitMissingRanges(ranges []protocol.ChunkRange, parts int) [][]protocol.ChunkRange {
	if parts <= 1 || len(ranges) == 0 {
		return [][]protocol.ChunkRange{ranges}
	}
	var total uint64
	for _, rg := range ranges {
		if rg.EndChunk >= rg.StartChunk {
			total += uint64(rg.EndChunk-rg.StartChunk) + 1
		}
	}
	if total == 0 {
		return nil
	}
	if uint64(parts) > total {
		parts = int(total)
	}
	buckets := make([][]protocol.ChunkRange, parts)
	base := total / uint64(parts)
	rem := total % uint64(parts)
	bucketIdx := 0
	bucketLeft := base
	if rem > 0 {
		bucketLeft++
		rem--
	}
	for _, rg := range ranges {
		cur := rg.StartChunk
		end := rg.EndChunk
		for cur <= end && bucketIdx < parts {
			avail := uint64(end-cur) + 1
			take := avail
			if take > bucketLeft {
				take = bucketLeft
			}
			subEnd := cur + uint32(take-1)
			buckets[bucketIdx] = append(buckets[bucketIdx], protocol.ChunkRange{
				StartChunk: cur,
				EndChunk:   subEnd,
			})
			cur = subEnd + 1
			bucketLeft -= take
			if bucketLeft == 0 {
				bucketIdx++
				if bucketIdx < parts {
					bucketLeft = base
					if rem > 0 {
						bucketLeft++
						rem--
					}
				}
			}
		}
	}
	return buckets
}

// DownloadParallel 使用多条并发 FrameConn（如 4 条并行 ICE+QUIC 连接）分段并行拉取同一文件，
// 突破 Windows/单核 userspace UDP 吞吐上限，同时保持位图断点续传与 SHA-256 完整校验。
func DownloadParallel(conns []webrtc.FrameConn, opts DownloadOptions) ([]byte, error) {
	if len(conns) == 0 {
		return opts.ExistingBM, fmt.Errorf("无可用并发连接")
	}
	if opts.ZipMode || len(conns) == 1 || opts.TotalSize < 4*1024*1024 {
		// 小文件或 ZIP 流式下载退回单连接（关闭多余连接）
		for i := 1; i < len(conns); i++ {
			_ = conns[i].Close()
		}
		return DownloadViaFrameConn(conns[0], opts)
	}

	if opts.ChunkSize == 0 {
		opts.ChunkSize = protocol.WebRTCChunkSize
	}
	if err := os.MkdirAll(filepath.Dir(opts.SavePath), 0o755); err != nil {
		for _, fc := range conns {
			_ = fc.Close()
		}
		return nil, err
	}

	// 先在主连接完成 META_RESP 协商，确定统一 chunkSize（确保全部并发连接使用同一分片网格）
	ctx := opts.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	pCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	stopCancel := make(chan struct{})
	defer close(stopCancel)
	go func() {
		select {
		case <-pCtx.Done():
			for _, fc := range conns {
				_ = fc.Close()
			}
		case <-stopCancel:
		}
	}()

	type metaInit struct {
		streamPrefix []byte
		resp         protocol.MetaRespPayload
	}
	metas := make([]metaInit, len(conns))
	var metaWG sync.WaitGroup
	metaErrs := make([]error, len(conns))
	for i, fc := range conns {
		metaWG.Add(1)
		go func(idx int, c webrtc.FrameConn) {
			defer metaWG.Done()
			req, _ := protocol.NewJSONFrame(protocol.FrameMetaReq, 1, protocol.MetaReqPayload{
				ShareID:    opts.ShareID,
				TransferID: opts.TransferID,
			})
			if err := c.SendFrame(req); err != nil {
				metaErrs[idx] = err
				return
			}
			mf, err := c.RecvFrame()
			if err != nil {
				metaErrs[idx] = err
				return
			}
			if mf.MsgType == protocol.FrameTransferErr {
				var pe protocol.ProtocolError
				_ = json.Unmarshal(mf.Payload, &pe)
				metaErrs[idx] = &pe
				return
			}
			if mf.MsgType != protocol.FrameMetaResp {
				metaErrs[idx] = fmt.Errorf("期望 META_RESP，实际 0x%02x", mf.MsgType)
				return
			}
			var mr protocol.MetaRespPayload
			_ = json.Unmarshal(mf.Payload, &mr)
			var sp []byte
			if mr.StreamPrefix != "" {
				sp, _ = base64.RawURLEncoding.DecodeString(mr.StreamPrefix)
			}
			metas[idx] = metaInit{streamPrefix: sp, resp: mr}
		}(i, fc)
	}
	metaWG.Wait()
	for _, err := range metaErrs {
		if err != nil {
			cancel()
			return opts.ExistingBM, err
		}
	}

	if opts.AutoChunkSize && len(opts.ExistingBM) == 0 {
		negotiated := NegotiateChunkSize(opts.PreferredChunkSize, metas[0].resp.MaxChunkSize, opts.MaxMessageSize, opts.IsWebRTC)
		opts.ChunkSize = negotiated
		if opts.OnChunkSize != nil {
			opts.OnChunkSize(negotiated)
		}
	}

	totalChunks := uint32(1)
	if opts.TotalSize > 0 {
		totalChunks = uint32((opts.TotalSize + int64(opts.ChunkSize) - 1) / int64(opts.ChunkSize))
	}
	bm := opts.ExistingBM
	if len(bm) != len(NewBitmap(totalChunks)) {
		bm = NewBitmap(totalChunks)
	}
	ranges := MissingRanges(bm, totalChunks)
	partPath := opts.SavePath + ".part"
	if len(ranges) == 0 {
		for _, fc := range conns {
			_ = fc.Close()
		}
		if err := os.Rename(partPath, opts.SavePath); err != nil {
			return bm, err
		}
		return bm, nil
	}

	stripes := splitMissingRanges(ranges, len(conns))
	for i := len(stripes); i < len(conns); i++ {
		_ = conns[i].Close()
	}

	f, err := os.OpenFile(partPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		cancel()
		return bm, err
	}
	defer f.Close()

	var bmMu sync.Mutex
	var transferred atomic.Int64
	transferred.Store(CompletedBytes(bm, opts.TotalSize, opts.ChunkSize))

	var firstErr error
	var errOnce sync.Once
	setErr := func(e error) {
		errOnce.Do(func() {
			firstErr = e
			cancel()
		})
	}

	var wg sync.WaitGroup
	for i, rg := range stripes {
		wg.Add(1)
		go func(idx int, stripeRanges []protocol.ChunkRange) {
			defer wg.Done()
			fc := conns[idx]
			defer fc.Close()
			sp := metas[idx].streamPrefix

			cr, _ := protocol.NewJSONFrame(protocol.FrameChunkReq, 1, protocol.ChunkReqPayload{
				ShareID:    opts.ShareID,
				TransferID: opts.TransferID,
				FileIndex:  opts.FileIndex,
				ChunkSize:  opts.ChunkSize,
				Ranges:     stripeRanges,
				NoHash:     true, // 并发分段模式下跳过发送端重复全盘哈希，统一由接收端完结时校验
			})
			if err := fc.SendFrame(cr); err != nil {
				setErr(err)
				return
			}

			var writeBuf []byte
			var writeStartOff int64
			var pendingChunks []uint32
			lastFlush := time.Now()
			flush := func() error {
				if len(writeBuf) == 0 {
					return nil
				}
				if _, werr := f.WriteAt(writeBuf, writeStartOff); werr != nil {
					return werr
				}
				bmMu.Lock()
				for _, ci := range pendingChunks {
					SetBit(bm, ci)
				}
				bmMu.Unlock()
				writeBuf = writeBuf[:0]
				pendingChunks = pendingChunks[:0]
				lastFlush = time.Now()
				return nil
			}

			for {
				fr, rerr := fc.RecvFrame()
				if rerr != nil {
					_ = flush()
					if pCtx.Err() != nil {
						setErr(pCtx.Err())
					} else {
						setErr(rerr)
					}
					return
				}
				switch fr.MsgType {
				case protocol.FrameChunkData:
					data := fr.Payload
					if opts.E2EEEnabled {
						isFinal := fr.ChunkIndex == totalChunks-1
						var derr error
						data, derr = crypto.DecryptChunk(opts.ContentKey, sp, opts.ShareID, fr.FileIndex, fr.ChunkIndex, isFinal, data)
						if derr != nil {
							_ = flush()
							setErr(derr)
							return
						}
					}
					frOff := int64(fr.Offset)
					if len(writeBuf) > 0 && writeStartOff+int64(len(writeBuf)) != frOff {
						if ferr := flush(); ferr != nil {
							setErr(ferr)
							return
						}
					}
					if len(writeBuf) == 0 {
						writeStartOff = frOff
					}
					writeBuf = append(writeBuf, data...)
					pendingChunks = append(pendingChunks, fr.ChunkIndex)
					curTotal := transferred.Add(int64(len(data)))
					if len(writeBuf) >= coalesceWriteBufferSize || time.Since(lastFlush) >= 200*time.Millisecond {
						if ferr := flush(); ferr != nil {
							setErr(ferr)
							return
						}
					}
					if opts.OnProgress != nil {
						bmMu.Lock()
						opts.OnProgress(curTotal, bm)
						bmMu.Unlock()
					}
				case protocol.FrameTransferDone:
					if ferr := flush(); ferr != nil {
						setErr(ferr)
					}
					return
				case protocol.FrameTransferErr:
					_ = flush()
					var pe protocol.ProtocolError
					_ = json.Unmarshal(fr.Payload, &pe)
					setErr(&pe)
					return
				}
			}
		}(i, rg)
	}
	wg.Wait()

	if firstErr != nil {
		return bm, firstErr
	}
	_ = f.Close()
	if opts.ExpectedSHA != "" {
		gotSHA, err := fileSHA256(partPath)
		if err != nil || gotSHA != opts.ExpectedSHA {
			return bm, protocol.NewError(protocol.ErrChecksumMismatch)
		}
	}
	if err := os.Rename(partPath, opts.SavePath); err != nil {
		return bm, err
	}
	return bm, nil
}
