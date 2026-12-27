package relay

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/multi-share/multi-share/internal/crypto"
	"github.com/multi-share/multi-share/internal/server/config"
	"github.com/multi-share/multi-share/pkg/protocol"
	"golang.org/x/time/rate"
)

// HTTPStreamHeader 为 http_stream 模式下发布端首条文本帧发送的响应头描述。
type HTTPStreamHeader struct {
	Status        int                     `json:"status"`
	ContentType   string                  `json:"content_type"`
	ContentLength int64                   `json:"content_length"`
	ContentRange  string                  `json:"content_range,omitempty"`
	AcceptRanges  string                  `json:"accept_ranges,omitempty"`
	Filename      string                  `json:"filename,omitempty"`
	Error         *protocol.ProtocolError `json:"error,omitempty"`
}

// Session 保存单个一次性中转会话状态。
type Session struct {
	ID              string
	ShareID         string
	ShareToken      string
	PublisherNodeID string
	Mode            string // ws_tunnel | http_stream
	PublisherTicket string
	ReceiverTicket  string
	CreatedAt       time.Time
	ExpiresAt       time.Time

	mu          sync.Mutex
	pubConn     *websocket.Conn
	recvConn    *websocket.Conn
	pubJoined   bool
	recvJoined  bool
	pubReadyCh  chan *websocket.Conn
	doneCh      chan struct{}
	closed      bool
}

// Stats 返回管理后台展示的中转流量统计。
type Stats struct {
	ActiveSessions int   `json:"active_sessions"`
	TotalSessions  int64 `json:"total_sessions"`
	TotalBytes     int64 `json:"total_bytes"`
}

// Manager 管理中转会话配对、限流与零落盘透传。
type Manager struct {
	cfg *config.Config

	mu            sync.Mutex
	sessions      map[string]*Session
	globalLimiter *rate.Limiter
	globalBps     int64

	activeCount   atomic.Int64
	totalSessions atomic.Int64
	totalBytes    atomic.Int64
}

func NewManager(cfg *config.Config) *Manager {
	rc := cfg.SnapshotRelay()
	m := &Manager{
		cfg:      cfg,
		sessions: make(map[string]*Session),
	}
	m.updateGlobalLimiter(rc.RateLimitBps)
	go m.reaper()
	return m
}

func (m *Manager) updateGlobalLimiter(bps int64) {
	if bps == m.globalBps && (bps <= 0 || m.globalLimiter != nil) {
		return
	}
	m.globalBps = bps
	if bps <= 0 {
		m.globalLimiter = nil
		return
	}
	burst := int(bps)
	if burst < 256*1024 {
		burst = 256 * 1024
	}
	if burst > 8*1024*1024 {
		burst = 8 * 1024 * 1024
	}
	m.globalLimiter = rate.NewLimiter(rate.Limit(bps), burst)
}

// RefreshLimits 在管理后台热更新 relay 参数后调用。
func (m *Manager) RefreshLimits() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.updateGlobalLimiter(m.cfg.SnapshotRelay().RateLimitBps)
}

func (m *Manager) Stats() Stats {
	return Stats{
		ActiveSessions: int(m.activeCount.Load()),
		TotalSessions:  m.totalSessions.Load(),
		TotalBytes:     m.totalBytes.Load(),
	}
}

// CreateSession 校验中转开关与并发上限并签发一次性角色票据（TTL 30s）。
func (m *Manager) CreateSession(shareID, shareToken, publisherNodeID, mode string) (*Session, error) {
	rc := m.cfg.SnapshotRelay()
	if !rc.Enabled {
		return nil, protocol.NewError(protocol.ErrP2PFailedRelayDisabled)
	}
	if rc.MaxConcurrentSessions > 0 && int(m.activeCount.Load()) >= rc.MaxConcurrentSessions {
		return nil, protocol.NewError(protocol.ErrRelayRateLimited)
	}
	id, err := crypto.RandomToken(16)
	if err != nil {
		return nil, err
	}
	pubTicket, err := crypto.RandomToken(32)
	if err != nil {
		return nil, err
	}
	recvTicket, err := crypto.RandomToken(32)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	s := &Session{
		ID:              id,
		ShareID:         shareID,
		ShareToken:      shareToken,
		PublisherNodeID: publisherNodeID,
		Mode:            mode,
		PublisherTicket: pubTicket,
		ReceiverTicket:  recvTicket,
		CreatedAt:       now,
		ExpiresAt:       now.Add(protocol.DefaultRelayTicketTTLSec * time.Second),
		pubReadyCh:      make(chan *websocket.Conn, 1),
		doneCh:          make(chan struct{}),
	}
	m.mu.Lock()
	m.sessions[id] = s
	m.mu.Unlock()
	m.totalSessions.Add(1)
	return s, nil
}

// DeleteSession 清理会话。
func (m *Manager) DeleteSession(id string) {
	m.mu.Lock()
	s, ok := m.sessions[id]
	if ok {
		delete(m.sessions, id)
	}
	m.mu.Unlock()
	if ok {
		s.closeAll()
	}
}

func (s *Session) closeAll() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	pub := s.pubConn
	recv := s.recvConn
	close(s.doneCh)
	s.mu.Unlock()
	if pub != nil {
		_ = pub.Close()
	}
	if recv != nil {
		_ = recv.Close()
	}
}

func (m *Manager) reaper() {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for range t.C {
		now := time.Now()
		var expired []string
		m.mu.Lock()
		for id, s := range m.sessions {
			s.mu.Lock()
			idle := !s.pubJoined || (s.Mode == protocol.RelayModeWSTunnel && !s.recvJoined)
			s.mu.Unlock()
			if idle && now.After(s.ExpiresAt) {
				expired = append(expired, id)
			}
		}
		m.mu.Unlock()
		for _, id := range expired {
			m.DeleteSession(id)
		}
	}
}

func (m *Manager) waitRateLimit(ctx context.Context, connLimiter *rate.Limiter, n int) error {
	if n <= 0 {
		return nil
	}
	if connLimiter != nil {
		if err := connLimiter.WaitN(ctx, n); err != nil {
			return err
		}
	}
	m.mu.Lock()
	gl := m.globalLimiter
	m.mu.Unlock()
	if gl != nil {
		return gl.WaitN(ctx, n)
	}
	return nil
}

func newConnLimiter(bps int64) *rate.Limiter {
	if bps <= 0 {
		return nil
	}
	burst := int(bps)
	if burst < 128*1024 {
		burst = 128 * 1024
	}
	if burst > 4*1024*1024 {
		burst = 4 * 1024 * 1024
	}
	return rate.NewLimiter(rate.Limit(bps), burst)
}

// HandleWS 接入 /api/v1/relay/{relay_session_id}。
// 发布端与 App 接收端在握手头携带 Authorization: Bearer <role_ticket>；
// 浏览器接收端可在建连后 5s 内发送首帧 {"type":"relay.auth","ticket":"..."}。
func (m *Manager) HandleWS(w http.ResponseWriter, r *http.Request, sessionID string) {
	m.mu.Lock()
	s, ok := m.sessions[sessionID]
	m.mu.Unlock()
	if !ok {
		writeRelayHTTPError(w, protocol.NewError(protocol.ErrRelaySessionExpired))
		return
	}
	if time.Now().After(s.ExpiresAt) {
		m.DeleteSession(sessionID)
		writeRelayHTTPError(w, protocol.NewError(protocol.ErrRelaySessionExpired))
		return
	}

	ticket := ""
	if auth := r.Header.Get("Authorization"); len(auth) > 7 && auth[:7] == "Bearer " {
		ticket = auth[7:]
	}

	upgrader := websocket.Upgrader{
		CheckOrigin:     func(r *http.Request) bool { return true },
		ReadBufferSize:  64 * 1024,
		WriteBufferSize: 64 * 1024,
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}

	if ticket == "" {
		// 浏览器首帧鉴权（5 秒超时）
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, raw, err := conn.ReadMessage()
		_ = conn.SetReadDeadline(time.Time{})
		if err != nil {
			_ = conn.Close()
			return
		}
		var authMsg struct {
			Type   string `json:"type"`
			Ticket string `json:"ticket"`
		}
		if err := json.Unmarshal(raw, &authMsg); err != nil || authMsg.Type != protocol.MsgRelayAuth || authMsg.Ticket == "" {
			_ = conn.WriteJSON(map[string]any{"ok": false, "error": protocol.NewError(protocol.ErrRelaySessionExpired)})
			_ = conn.Close()
			return
		}
		ticket = authMsg.Ticket
	}

	role := ""
	s.mu.Lock()
	if ticket == s.PublisherTicket && !s.pubJoined {
		role = "publisher"
		s.pubJoined = true
		s.pubConn = conn
	} else if ticket == s.ReceiverTicket && !s.recvJoined && s.Mode == protocol.RelayModeWSTunnel {
		role = "receiver"
		s.recvJoined = true
		s.recvConn = conn
	}
	bothJoined := s.pubJoined && s.recvJoined
	pub := s.pubConn
	recv := s.recvConn
	s.mu.Unlock()

	if role == "" {
		_ = conn.WriteJSON(map[string]any{"ok": false, "error": protocol.NewError(protocol.ErrUnauthorized, "无效或已使用的中转角色票据")})
		_ = conn.Close()
		return
	}

	// http_stream 模式：仅需发布端接入并交付给 StreamToHTTP
	if s.Mode == protocol.RelayModeHTTPStream {
		select {
		case s.pubReadyCh <- conn:
		default:
			_ = conn.Close()
		}
		return
	}

	// ws_tunnel 模式：确认首帧鉴权成功（浏览器等待 ok:true）
	_ = conn.WriteJSON(map[string]any{"type": "relay.ready", "ok": true, "role": role})

	if bothJoined {
		go m.bridgePair(s, pub, recv)
	}
}

func (m *Manager) bridgePair(s *Session, pub, recv *websocket.Conn) {
	m.activeCount.Add(1)
	defer func() {
		m.activeCount.Add(-1)
		m.DeleteSession(s.ID)
	}()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	perConn := newConnLimiter(m.cfg.SnapshotRelay().PerConnBps)

	var wg sync.WaitGroup
	wg.Add(2)
	pipe := func(dst, src *websocket.Conn) {
		defer wg.Done()
		defer cancel()
		for {
			msgType, data, err := src.ReadMessage()
			if err != nil {
				return
			}
			if err := m.waitRateLimit(ctx, perConn, len(data)); err != nil {
				return
			}
			m.totalBytes.Add(int64(len(data)))
			if err := dst.WriteMessage(msgType, data); err != nil {
				return
			}
		}
	}
	go pipe(recv, pub)
	go pipe(pub, recv)
	wg.Wait()
}

// StreamToHTTP 在 http_stream 模式下等待发布端推流并零落盘透传到 HTTP 响应。
func (m *Manager) StreamToHTTP(w http.ResponseWriter, r *http.Request, s *Session) error {
	defer m.DeleteSession(s.ID)

	var pubConn *websocket.Conn
	select {
	case pubConn = <-s.pubReadyCh:
	case <-time.After(15 * time.Second):
		return protocol.NewError(protocol.ErrRelaySessionExpired, "发布端未在规定时间内建立中转推流连接")
	case <-r.Context().Done():
		return r.Context().Err()
	}
	defer pubConn.Close()

	m.activeCount.Add(1)
	defer m.activeCount.Add(-1)

	// 读取发布端首条 JSON 响应头
	_ = pubConn.SetReadDeadline(time.Now().Add(15 * time.Second))
	mt, hdrRaw, err := pubConn.ReadMessage()
	_ = pubConn.SetReadDeadline(time.Time{})
	if err != nil || mt != websocket.TextMessage {
		return protocol.NewError(protocol.ErrPublisherOffline, "发布端中转推流异常断开")
	}
	var hdr HTTPStreamHeader
	if err := json.Unmarshal(hdrRaw, &hdr); err != nil {
		return protocol.NewError(protocol.ErrBadRequest, "中转响应头格式无效")
	}
	if hdr.Error != nil {
		return hdr.Error
	}

	maxBytes := m.cfg.SnapshotRelay().MaxFileBytes
	if maxBytes > 0 && hdr.ContentLength > maxBytes {
		return protocol.NewError(protocol.ErrRelayFileTooLarge)
	}

	if hdr.ContentType != "" {
		w.Header().Set("Content-Type", hdr.ContentType)
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	w.Header().Set("X-Accel-Buffering", "no")
	w.Header().Set("Cache-Control", "no-store")
	if hdr.AcceptRanges != "" {
		w.Header().Set("Accept-Ranges", hdr.AcceptRanges)
	}
	if hdr.ContentRange != "" {
		w.Header().Set("Content-Range", hdr.ContentRange)
	}
	if hdr.Filename != "" {
		w.Header().Set("Content-Disposition", `attachment; filename="`+sanitizeFilename(hdr.Filename)+`"`)
	}
	if hdr.ContentLength >= 0 {
		w.Header().Set("Content-Length", itoa64(hdr.ContentLength))
	}
	status := hdr.Status
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)

	flusher, _ := w.(http.Flusher)
	perConn := newConnLimiter(m.cfg.SnapshotRelay().PerConnBps)

	for {
		msgType, data, err := pubConn.ReadMessage()
		if err != nil {
			break
		}
		if msgType == websocket.TextMessage {
			// 空文本或结束标记
			break
		}
		if len(data) == 0 {
			continue
		}
		if err := m.waitRateLimit(r.Context(), perConn, len(data)); err != nil {
			break
		}
		if _, err := w.Write(data); err != nil {
			break
		}
		m.totalBytes.Add(int64(len(data)))
		if flusher != nil {
			flusher.Flush()
		}
	}
	return nil
}

func writeRelayHTTPError(w http.ResponseWriter, pe *protocol.ProtocolError) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(protocol.ErrorHTTPStatus(pe.Code))
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": pe})
}

func sanitizeFilename(name string) string {
	out := make([]byte, 0, len(name))
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c == '"' || c == '\r' || c == '\n' || c == '\\' {
			out = append(out, '_')
		} else {
			out = append(out, c)
		}
	}
	return string(out)
}

func itoa64(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
