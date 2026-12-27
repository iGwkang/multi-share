package relay

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	srelay "github.com/multi-share/multi-share/internal/server/relay"
	"github.com/multi-share/multi-share/pkg/protocol"
)

// WSFrameConn 将 WebSocket 二进制消息适配为统一 FrameConn。
type WSFrameConn struct {
	conn    *websocket.Conn
	writeMu sync.Mutex
}

func NewWSFrameConn(conn *websocket.Conn) *WSFrameConn {
	return &WSFrameConn{conn: conn}
}

func (c *WSFrameConn) SendFrame(f *protocol.Frame) error {
	raw, err := f.Marshal()
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
	return c.conn.WriteMessage(websocket.BinaryMessage, raw)
}

func (c *WSFrameConn) RecvFrame() (*protocol.Frame, error) {
	for {
		mt, data, err := c.conn.ReadMessage()
		if err != nil {
			return nil, err
		}
		if mt == websocket.BinaryMessage {
			return protocol.DecodeFrame(data)
		}
	}
}

func (c *WSFrameConn) Close() error {
	return c.conn.Close()
}

// toWSURL 将 http/https 基地址转换为 ws/wss 地址。
func toWSURL(serverBaseURL, path string) string {
	u := strings.TrimRight(serverBaseURL, "/")
	if strings.HasPrefix(u, "https://") {
		u = "wss://" + strings.TrimPrefix(u, "https://")
	} else if strings.HasPrefix(u, "http://") {
		u = "ws://" + strings.TrimPrefix(u, "http://")
	}
	return u + path
}

// DialRelayWS 携带角色票据连接服务端 /api/v1/relay/{id}。
func DialRelayWS(ctx context.Context, serverBaseURL, wsPath, ticket string) (*websocket.Conn, error) {
	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+ticket)
	dialer := websocket.Dialer{HandshakeTimeout: 15 * time.Second}
	conn, _, err := dialer.DialContext(ctx, toWSURL(serverBaseURL, wsPath), headers)
	if err != nil {
		return nil, err
	}
	return conn, nil
}

// DialWSTunnel 接收端拨号并等待 relay.ready 确认。
func DialWSTunnel(ctx context.Context, serverBaseURL, wsPath, receiverTicket string) (*WSFrameConn, error) {
	conn, err := DialRelayWS(ctx, serverBaseURL, wsPath, receiverTicket)
	if err != nil {
		return nil, err
	}
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	mt, raw, err := conn.ReadMessage()
	_ = conn.SetReadDeadline(time.Time{})
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if mt == websocket.TextMessage {
		var ack struct {
			OK    bool                    `json:"ok"`
			Error *protocol.ProtocolError `json:"error"`
		}
		if err := json.Unmarshal(raw, &ack); err == nil && !ack.OK {
			_ = conn.Close()
			if ack.Error != nil {
				return nil, ack.Error
			}
			return nil, protocol.NewError(protocol.ErrRelaySessionExpired)
		}
	}
	return NewWSFrameConn(conn), nil
}

// ServeHTTPStream 发布端处理 http_stream 反向推流（支持 HTTP Range 与 STORE 零压缩流式 ZIP）。
func ServeHTTPStream(ctx context.Context, serverBaseURL string, evt protocol.RelayOpenEvent, filePaths []string, entryNames []string, archiveName string) error {
	conn, err := DialRelayWS(ctx, serverBaseURL, "/api/v1/relay/"+evt.RelaySessionID, evt.PublisherTicket)
	if err != nil {
		return err
	}
	defer conn.Close()

	sendErr := func(pe *protocol.ProtocolError) error {
		return conn.WriteJSON(srelay.HTTPStreamHeader{Error: pe})
	}

	if evt.Zip {
		if archiveName == "" {
			archiveName = "multi-share"
		}
		hdr := srelay.HTTPStreamHeader{
			Status:        http.StatusOK,
			ContentType:   "application/zip",
			ContentLength: -1,
			Filename:      archiveName + ".zip",
		}
		if err := conn.WriteJSON(hdr); err != nil {
			return err
		}
		wsWriter := &wsBinaryWriter{conn: conn}
		zw := zip.NewWriter(wsWriter)
		for i, fp := range filePaths {
			f, err := os.Open(fp)
			if err != nil {
				continue
			}
			name := filepath.Base(fp)
			if i < len(entryNames) && entryNames[i] != "" {
				name = entryNames[i]
			}
			w, err := zw.CreateHeader(&zip.FileHeader{
				Name:   name,
				Method: zip.Store, // 零压缩流式 ZIP，低 CPU 占用
			})
			if err == nil {
				_, _ = io.CopyBuffer(w, f, make([]byte, 64*1024))
			}
			_ = f.Close()
		}
		_ = zw.Close()
		_ = conn.WriteMessage(websocket.TextMessage, []byte("EOF"))
		return nil
	}

	idx := 0
	if evt.FileIdx != nil {
		idx = *evt.FileIdx
	}
	if idx < 0 || idx >= len(filePaths) {
		return sendErr(protocol.NewError(protocol.ErrShareNotFound, "文件索引超出范围"))
	}
	fp := filePaths[idx]
	f, err := os.Open(fp)
	if err != nil {
		return sendErr(protocol.NewError(protocol.ErrSourceFileMissing))
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		return sendErr(protocol.NewError(protocol.ErrSourceFileMissing))
	}
	total := st.Size()
	start, end := int64(0), total-1
	status := http.StatusOK
	contentRange := ""

	if evt.Range != "" && total > 0 {
		s, e, ok := parseSingleRange(evt.Range, total)
		if ok {
			start, end = s, e
			status = http.StatusPartialContent
			contentRange = fmt.Sprintf("bytes %d-%d/%d", start, end, total)
			if _, err := f.Seek(start, io.SeekStart); err != nil {
				return sendErr(protocol.NewError(protocol.ErrBadRequest, "Range 定位失败"))
			}
		}
	}
	length := int64(0)
	if total > 0 {
		length = end - start + 1
	}
	filename := filepath.Base(fp)
	if idx < len(entryNames) && entryNames[idx] != "" {
		filename = filepath.Base(entryNames[idx])
	}
	if err := conn.WriteJSON(srelay.HTTPStreamHeader{
		Status:        status,
		ContentType:   "application/octet-stream",
		ContentLength: length,
		ContentRange:  contentRange,
		AcceptRanges:  "bytes",
		Filename:      filename,
	}); err != nil {
		return err
	}

	buf := make([]byte, 64*1024)
	remain := length
	for remain > 0 {
		toRead := int64(len(buf))
		if remain < toRead {
			toRead = remain
		}
		n, err := f.Read(buf[:toRead])
		if n > 0 {
			if werr := conn.WriteMessage(websocket.BinaryMessage, buf[:n]); werr != nil {
				return werr
			}
			remain -= int64(n)
		}
		if err != nil {
			break
		}
	}
	_ = conn.WriteMessage(websocket.TextMessage, []byte("EOF"))
	return nil
}

type wsBinaryWriter struct {
	conn *websocket.Conn
}

func (w *wsBinaryWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	const step = 64 * 1024
	for i := 0; i < len(p); i += step {
		end := i + step
		if end > len(p) {
			end = len(p)
		}
		if err := w.conn.WriteMessage(websocket.BinaryMessage, p[i:end]); err != nil {
			return i, err
		}
	}
	return len(p), nil
}

func parseSingleRange(hdr string, total int64) (int64, int64, bool) {
	if !strings.HasPrefix(hdr, "bytes=") {
		return 0, 0, false
	}
	spec := strings.TrimSpace(strings.TrimPrefix(hdr, "bytes="))
	if strings.Contains(spec, ",") {
		return 0, 0, false
	}
	parts := strings.SplitN(spec, "-", 2)
	if len(parts) != 2 {
		return 0, 0, false
	}
	if parts[0] == "" {
		suffix, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || suffix <= 0 {
			return 0, 0, false
		}
		if suffix >= total {
			return 0, total - 1, true
		}
		return total - suffix, total - 1, true
	}
	start, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || start < 0 || start >= total {
		return 0, 0, false
	}
	end := total - 1
	if parts[1] != "" {
		e, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || e < start {
			return 0, 0, false
		}
		if e < end {
			end = e
		}
	}
	return start, end, true
}
