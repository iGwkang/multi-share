package api

import (
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/iGwkang/multi-share/internal/crypto"
	"github.com/iGwkang/multi-share/internal/server/admin"
	"github.com/iGwkang/multi-share/internal/server/config"
	"github.com/iGwkang/multi-share/internal/server/relay"
	"github.com/iGwkang/multi-share/internal/server/ws"
	"github.com/iGwkang/multi-share/internal/storage/serverdb"
	"github.com/iGwkang/multi-share/pkg/protocol"
)

const ticketCookieName = "mshare_ticket"

// ticketStore 管理绑定单个 share_token 的短期 access_ticket（TTL 15 分钟）。
type ticketStore struct {
	mu      sync.Mutex
	tickets map[string]ticketEntry
}

type ticketEntry struct {
	shareToken     string
	verifiedDomain string
	expiresAt      time.Time
}

func newTicketStore() *ticketStore {
	return &ticketStore{tickets: make(map[string]ticketEntry)}
}

func (ts *ticketStore) issue(shareToken, verifiedDomain string) (string, int64, error) {
	tok, err := crypto.RandomToken(32)
	if err != nil {
		return "", 0, err
	}
	exp := time.Now().Add(protocol.DefaultAccessTicketTTLSec * time.Second)
	ts.mu.Lock()
	ts.tickets[tok] = ticketEntry{shareToken: shareToken, verifiedDomain: verifiedDomain, expiresAt: exp}
	ts.mu.Unlock()
	return tok, exp.UnixMilli(), nil
}

func (ts *ticketStore) lookup(ticket, shareToken string) (string, bool) {
	if ticket == "" {
		return "", false
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	e, ok := ts.tickets[ticket]
	if !ok {
		return "", false
	}
	if time.Now().After(e.expiresAt) {
		delete(ts.tickets, ticket)
		return "", false
	}
	if e.shareToken != shareToken {
		return "", false
	}
	return e.verifiedDomain, true
}

func (ts *ticketStore) valid(ticket, shareToken string) bool {
	_, ok := ts.lookup(ticket, shareToken)
	return ok
}

func (ts *ticketStore) revokeByShareToken(shareToken string) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	for k, e := range ts.tickets {
		if e.shareToken == shareToken {
			delete(ts.tickets, k)
		}
	}
}

// ipRateLimiter 实现按 IP 滑动窗口限频（防提取码/域密码/管理口令爆破）。
type ipRateLimiter struct {
	mu       sync.Mutex
	limit    int
	window   time.Duration
	attempts map[string][]time.Time
}

func newIPRateLimiter(limitPerMin int) *ipRateLimiter {
	if limitPerMin <= 0 {
		limitPerMin = 20
	}
	return &ipRateLimiter{
		limit:    limitPerMin,
		window:   time.Minute,
		attempts: make(map[string][]time.Time),
	}
}

func (l *ipRateLimiter) Allow(ip string) bool {
	now := time.Now()
	cutoff := now.Add(-l.window)
	l.mu.Lock()
	defer l.mu.Unlock()
	prev := l.attempts[ip]
	kept := prev[:0]
	for _, t := range prev {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= l.limit {
		l.attempts[ip] = kept
		return false
	}
	kept = append(kept, now)
	l.attempts[ip] = kept
	return true
}

// ServerRouter 组装公共 API、控制面 WS、中转隧道、管理后台与内嵌 Web SPA。
type ServerRouter struct {
	version string
	cfg     *config.Config
	db      *serverdb.DB
	hub     *ws.Hub
	relay   *relay.Manager
	tickets *ticketStore
	limiter *ipRateLimiter
	admin   *admin.Handler
	webFS   fs.FS
}

func NewServerRouter(version string, cfg *config.Config, db *serverdb.DB, hub *ws.Hub, rm *relay.Manager, webFS fs.FS) *ServerRouter {
	ts := newTicketStore()
	hub.OnShareRevokeTickets = ts.revokeByShareToken
	lim := newIPRateLimiter(cfg.Auth.AuthRateLimitPerMin)
	adm := admin.NewHandler(cfg, db, hub, rm, lim.Allow)
	return &ServerRouter{
		version: version,
		cfg:     cfg,
		db:      db,
		hub:     hub,
		relay:   rm,
		tickets: ts,
		limiter: lim,
		admin:   adm,
		webFS:   webFS,
	}
}

// RevokeTickets 供 GC 过期清理回调调用。
func (sr *ServerRouter) RevokeTickets(shareToken string) {
	sr.tickets.revokeByShareToken(shareToken)
}

// Handler 构建完整的 http.Handler。
func (sr *ServerRouter) Handler() http.Handler {
	mux := http.NewServeMux()

	// 控制面与中转 WS
	mux.HandleFunc("GET /api/v1/ws", sr.hub.HandleWS)
	mux.HandleFunc("GET /api/v1/relay/{session_id}", func(w http.ResponseWriter, r *http.Request) {
		sr.relay.HandleWS(w, r, r.PathValue("session_id"))
	})

	// 公共 REST 与信令 API
	mux.HandleFunc("GET /api/v1/public/info", sr.handlePublicInfo)
	mux.HandleFunc("GET /api/v1/public/shares/{token}", sr.handlePublicShareMeta)
	mux.HandleFunc("POST /api/v1/public/shares/{token}/verify", sr.handlePublicShareVerify)
	mux.HandleFunc("GET /api/v1/public/shares/{token}/text", sr.handlePublicShareText)
	mux.HandleFunc("GET /api/v1/public/shares/{token}/download", sr.handlePublicShareDownload)
	mux.HandleFunc("POST /api/v1/public/shares/{token}/relay-sessions", sr.handleCreateRelaySession)
	mux.HandleFunc("GET /api/v1/public/shares/{token}/signal", sr.handleGuestSignalWS)
	mux.HandleFunc("GET /api/v1/public/users/{public_profile_token}", sr.handlePublicProfile)

	// 可选管理后台（未启用时完全不挂载，返回 404）
	sr.admin.RegisterRoutes(mux)

	// 内嵌 Web 静态资源与 SPA 入口
	if sr.webFS != nil {
		fileSrv := http.FileServer(http.FS(sr.webFS))
		mux.Handle("GET /static/", http.StripPrefix("/static/", fileSrv))
		mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
			data, err := fs.ReadFile(sr.webFS, "favicon.ico")
			if err != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "image/x-icon")
			w.Header().Set("Cache-Control", "public, max-age=86400")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		})
		mux.HandleFunc("GET /sw.js", func(w http.ResponseWriter, r *http.Request) {
			data, err := fs.ReadFile(sr.webFS, "sw.js")
			if err != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
			w.Header().Set("Service-Worker-Allowed", "/")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		})
		mux.HandleFunc("GET /s/{token}", sr.serveWebFile("index.html"))
		mux.HandleFunc("GET /u/{public_profile_token}", sr.serveWebFile("index.html"))
		mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/" {
				http.NotFound(w, r)
				return
			}
			sr.serveWebFile("index.html")(w, r)
		})
		if sr.admin.Enabled() {
			mux.HandleFunc("GET /admin", sr.serveWebFile("admin.html"))
			mux.HandleFunc("GET /admin/", sr.serveWebFile("admin.html"))
		}
	}

	return mux
}

func (sr *ServerRouter) serveWebFile(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := fs.ReadFile(sr.webFS, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	}
}

func (sr *ServerRouter) extractTicket(r *http.Request) string {
	if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
	}
	if ck, err := r.Cookie(ticketCookieName); err == nil && ck.Value != "" {
		return ck.Value
	}
	return ""
}

func (sr *ServerRouter) requiresAuth(rec *serverdb.ShareRecord) bool {
	return rec.PasscodeHash != "" || rec.RequireDomainAuth
}

func (sr *ServerRouter) handlePublicInfo(w http.ResponseWriter, r *http.Request) {
	caps := sr.cfg.BuildCapabilities(sr.version, r)
	writeJSON(w, http.StatusOK, protocol.PublicInfoResp{
		ServerVersion:         caps.ServerVersion,
		CanonicalServerOrigin: sr.cfg.CanonicalOrigin(r),
		RelayEnabled:          caps.RelayEnabled,
		RelayMaxFileBytes:     caps.RelayMaxFileBytes,
		TextCacheEnabled:      caps.TextCacheEnabled,
		TextCacheMaxBytes:     caps.TextCacheMaxBytes,
		RequiresServerToken:   sr.cfg.Auth.ServerToken != "",
		ICEServers:            caps.ICEServers,
	})
}

func (sr *ServerRouter) handlePublicShareMeta(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	rec, err := sr.db.GetShareByToken(r.Context(), token)
	if err != nil {
		writeErr(w, protocol.NewError(protocol.ErrBadRequest, err.Error()))
		return
	}
	if err := serverdb.CheckShareActive(rec, time.Now().UnixMilli()); err != nil {
		writeErr(w, err.(*protocol.ProtocolError))
		return
	}

	caps := sr.cfg.BuildCapabilities(sr.version, r)
	verifiedDomain, ticketOK := sr.tickets.lookup(sr.extractTicket(r), token)
	unlocked := !sr.requiresAuth(rec) || ticketOK

	resp := protocol.PublicShareResp{
		ShareToken:               rec.ShareToken,
		PublisherOnline:          sr.hub.IsNodeOnline(rec.NodeID),
		Kind:                     rec.Kind,
		TotalSize:                rec.TotalSize,
		FileCount:                rec.FileCount,
		E2EEEnabled:              rec.E2EEEnabled,
		DomainKeyUnlockAvailable: rec.E2EEEnabled && len(rec.DomainWrappedKeys) > 0,
		TextCached:               rec.TextCached,
		PasscodeRequired:         rec.PasscodeHash != "",
		DomainAuthRequired:       rec.RequireDomainAuth,
		Unlocked:                 unlocked,
		MaxDownloads:             rec.MaxDownloads,
		DownloadCount:            rec.DownloadCount,
		CreatedAt:                rec.CreatedAt,
		ExpiresAt:                rec.ExpiresAt,
		RelayEnabled:             caps.RelayEnabled,
		RelayMaxFileBytes:        caps.RelayMaxFileBytes,
		CanonicalServerOrigin:    sr.cfg.CanonicalOrigin(r),
		ICEServers:               caps.ICEServers,
	}
	// 仅在解锁后才暴露分享 ID、发布者信息、标题与清单（未鉴权绝不泄露私有域名列表）
	if unlocked {
		resp.ShareID = rec.ShareID
		resp.PublisherNodeID = rec.NodeID
		resp.PublisherNickname = rec.Nickname
		resp.Title = rec.Title
		resp.SHA256 = rec.SHA256
		if rec.E2EEEnabled {
			var wrap protocol.EncryptedManifestWrapper
			if err := json.Unmarshal([]byte(rec.ManifestJSON), &wrap); err == nil {
				resp.EncryptedManifest = wrap.Enc
			}
			if verifiedDomain != "" && rec.DomainWrappedKeys != nil {
				if wk := rec.DomainWrappedKeys[verifiedDomain]; wk != "" {
					resp.WrappedKey = wk
					resp.WrappedDomain = verifiedDomain
				}
			}
		} else {
			var m protocol.Manifest
			if err := json.Unmarshal([]byte(rec.ManifestJSON), &m); err == nil {
				resp.Manifest = &m
			}
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (sr *ServerRouter) handlePublicShareVerify(w http.ResponseWriter, r *http.Request) {
	ip := sr.cfg.ClientIP(r)
	if !sr.limiter.Allow(ip) {
		writeErr(w, protocol.NewError(protocol.ErrRateLimited))
		return
	}
	token := r.PathValue("token")
	rec, err := sr.db.GetShareByToken(r.Context(), token)
	if err != nil {
		writeErr(w, protocol.NewError(protocol.ErrBadRequest, err.Error()))
		return
	}
	if err := serverdb.CheckShareActive(rec, time.Now().UnixMilli()); err != nil {
		writeErr(w, err.(*protocol.ProtocolError))
		return
	}
	var req protocol.PublicVerifyReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, protocol.NewError(protocol.ErrBadRequest))
		return
	}
	if rec.PasscodeHash != "" {
		if req.Passcode == "" {
			writeErr(w, protocol.NewError(protocol.ErrPasscodeRequired))
			return
		}
		ok, err := crypto.VerifyArgon2idPHC([]byte(req.Passcode), rec.PasscodeHash)
		if err != nil || !ok {
			writeErr(w, protocol.NewError(protocol.ErrPasscodeInvalid))
			return
		}
	}
	verifiedDomain := ""
	wrappedKey := ""
	needDomainVerify := rec.RequireDomainAuth || (rec.E2EEEnabled && len(rec.DomainWrappedKeys) > 0 && req.DomainName != "")
	if needDomainVerify {
		if req.DomainName == "" || req.DomainAuthKey == "" {
			writeErr(w, protocol.NewError(protocol.ErrDomainAuthRequired))
			return
		}
		allowed := false
		if rec.RequireDomainAuth && rec.AuthDomainName != "" {
			allowed = req.DomainName == rec.AuthDomainName
		} else {
			for _, dn := range rec.Domains {
				if dn == req.DomainName {
					allowed = true
					break
				}
			}
		}
		if !allowed {
			writeErr(w, protocol.NewError(protocol.ErrDomainInvalidPassword))
			return
		}
		dom, err := sr.db.GetDomain(r.Context(), req.DomainName)
		if err != nil || dom == nil || !dom.HasPassword {
			writeErr(w, protocol.NewError(protocol.ErrDomainInvalidPassword))
			return
		}
		rawKey, err := base64.RawURLEncoding.DecodeString(req.DomainAuthKey)
		if err != nil || len(rawKey) != 32 {
			writeErr(w, protocol.NewError(protocol.ErrDomainInvalidPassword))
			return
		}
		ok, err := crypto.VerifyArgon2idPHC(rawKey, dom.PasswordHash)
		if err != nil || !ok {
			writeErr(w, protocol.NewError(protocol.ErrDomainInvalidPassword))
			return
		}
		verifiedDomain = req.DomainName
		if rec.E2EEEnabled && rec.DomainWrappedKeys != nil {
			wrappedKey = rec.DomainWrappedKeys[verifiedDomain]
		}
	}

	ticket, expMs, err := sr.tickets.issue(token, verifiedDomain)
	if err != nil {
		writeErr(w, protocol.NewError(protocol.ErrBadRequest))
		return
	}
	secure := r.TLS != nil || sr.cfg.TLS.Mode != "off"
	http.SetCookie(w, &http.Cookie{
		Name:     ticketCookieName,
		Value:    ticket,
		Path:     "/api/v1/public/shares/" + token,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   secure,
		MaxAge:   protocol.DefaultAccessTicketTTLSec,
	})
	resp := protocol.PublicVerifyResp{
		AccessTicket: ticket,
		ExpiresAt:    expMs,
		Scope:        []string{"meta", "text", "signal", "download", "relay"},
	}
	if wrappedKey != "" {
		resp.ShareID = rec.ShareID
		resp.WrappedKey = wrappedKey
		resp.WrappedDomain = verifiedDomain
	}
	writeJSON(w, http.StatusOK, resp)
}

func (sr *ServerRouter) handlePublicShareText(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	rec, err := sr.db.GetShareByToken(r.Context(), token)
	if err != nil {
		writeErr(w, protocol.NewError(protocol.ErrBadRequest, err.Error()))
		return
	}
	if err := serverdb.CheckShareActive(rec, time.Now().UnixMilli()); err != nil {
		writeErr(w, err.(*protocol.ProtocolError))
		return
	}
	if sr.requiresAuth(rec) && !sr.tickets.valid(sr.extractTicket(r), token) {
		writeErr(w, protocol.NewError(protocol.ErrTicketInvalidOrExpired))
		return
	}
	ct, err := sr.db.GetCachedText(r.Context(), rec.ShareID)
	if err != nil || ct == nil {
		if !sr.hub.IsNodeOnline(rec.NodeID) {
			writeErr(w, protocol.NewError(protocol.ErrPublisherOffline))
			return
		}
		writeErr(w, protocol.NewError(protocol.ErrShareNotFound, "该文本未在服务端暂存，请通过 P2P 获取"))
		return
	}
	writeJSON(w, http.StatusOK, protocol.PublicTextResp{
		ContentBase64: base64.StdEncoding.EncodeToString(ct.ContentBlob),
		MimeType:      ct.MimeType,
		IsEncrypted:   ct.IsEncrypted,
		ContentSize:   ct.ContentSize,
	})
}

func (sr *ServerRouter) handlePublicShareDownload(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	rec, err := sr.db.GetShareByToken(r.Context(), token)
	if err != nil {
		writeErr(w, protocol.NewError(protocol.ErrBadRequest, err.Error()))
		return
	}
	nowMs := time.Now().UnixMilli()
	if err := serverdb.CheckShareActive(rec, nowMs); err != nil {
		writeErr(w, err.(*protocol.ProtocolError))
		return
	}
	if sr.requiresAuth(rec) && !sr.tickets.valid(sr.extractTicket(r), token) {
		writeErr(w, protocol.NewError(protocol.ErrTicketInvalidOrExpired))
		return
	}
	rc := sr.cfg.SnapshotRelay()
	if !rc.Enabled {
		writeErr(w, protocol.NewError(protocol.ErrP2PFailedRelayDisabled))
		return
	}
	if rec.E2EEEnabled {
		writeErr(w, protocol.NewError(protocol.ErrBadRequest, "E2EE 分享请通过 /relay-sessions 进行密文流式下载"))
		return
	}
	if !sr.hub.IsNodeOnline(rec.NodeID) {
		writeErr(w, protocol.NewError(protocol.ErrPublisherOffline))
		return
	}
	if rc.MaxFileBytes > 0 && rec.TotalSize > rc.MaxFileBytes && r.URL.Query().Get("file_idx") == "" {
		writeErr(w, protocol.NewError(protocol.ErrRelayFileTooLarge))
		return
	}

	var fileIdx *int
	if raw := r.URL.Query().Get("file_idx"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 0 {
			writeErr(w, protocol.NewError(protocol.ErrBadRequest, "file_idx 无效"))
			return
		}
		fileIdx = &v
	}
	zipMode := r.URL.Query().Get("zip") == "1"

	// 原子预扣（如果开启 max_downloads）
	transferID := ""
	exhausted := false
	var expDomains []string
	if rec.MaxDownloads != nil {
		transferID, _ = crypto.RandomToken(12)
		exhausted, _, expDomains, err = sr.db.AcquireDownload(r.Context(), rec.NodeID, rec.ShareID, transferID, nowMs)
		if err != nil {
			writeErr(w, err.(*protocol.ProtocolError))
			return
		}
	}

	rs, err := sr.relay.CreateSession(rec.ShareID, rec.ShareToken, rec.NodeID, protocol.RelayModeHTTPStream)
	if err != nil {
		if transferID != "" {
			_ = sr.db.ReleaseDownload(r.Context(), rec.NodeID, rec.ShareID, transferID)
		}
		writeErr(w, err.(*protocol.ProtocolError))
		return
	}
	if err := sr.hub.SendToNode(rec.NodeID, protocol.MsgRelayOpen, protocol.RelayOpenEvent{
		RelaySessionID:  rs.ID,
		PublisherTicket: rs.PublisherTicket,
		ShareID:         rec.ShareID,
		ShareToken:      rec.ShareToken,
		Mode:            protocol.RelayModeHTTPStream,
		FileIdx:         fileIdx,
		Zip:             zipMode,
		Range:           r.Header.Get("Range"),
		ExpiresInSec:    protocol.DefaultRelayTicketTTLSec,
	}); err != nil {
		sr.relay.DeleteSession(rs.ID)
		if transferID != "" {
			_ = sr.db.ReleaseDownload(r.Context(), rec.NodeID, rec.ShareID, transferID)
		}
		writeErr(w, err.(*protocol.ProtocolError))
		return
	}

	if err := sr.relay.StreamToHTTP(w, r, rs); err != nil {
		if transferID != "" {
			_ = sr.db.ReleaseDownload(r.Context(), rec.NodeID, rec.ShareID, transferID)
		}
		if pe, ok := err.(*protocol.ProtocolError); ok {
			writeErr(w, pe)
		}
		return
	}
	if exhausted {
		sr.hub.NotifyExpired([]serverdb.ExpiredShareInfo{{
			ShareID:    rec.ShareID,
			ShareToken: rec.ShareToken,
			Reason:     "download_limit_reached",
			Domains:    expDomains,
		}})
	}
}

func (sr *ServerRouter) handleCreateRelaySession(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	rec, err := sr.db.GetShareByToken(r.Context(), token)
	if err != nil {
		writeErr(w, protocol.NewError(protocol.ErrBadRequest, err.Error()))
		return
	}
	if err := serverdb.CheckShareActive(rec, time.Now().UnixMilli()); err != nil {
		writeErr(w, err.(*protocol.ProtocolError))
		return
	}
	if sr.requiresAuth(rec) && !sr.tickets.valid(sr.extractTicket(r), token) {
		writeErr(w, protocol.NewError(protocol.ErrTicketInvalidOrExpired))
		return
	}
	if !sr.cfg.SnapshotRelay().Enabled {
		writeErr(w, protocol.NewError(protocol.ErrP2PFailedRelayDisabled))
		return
	}
	if !sr.hub.IsNodeOnline(rec.NodeID) {
		writeErr(w, protocol.NewError(protocol.ErrPublisherOffline))
		return
	}
	rs, err := sr.relay.CreateSession(rec.ShareID, rec.ShareToken, rec.NodeID, protocol.RelayModeWSTunnel)
	if err != nil {
		writeErr(w, err.(*protocol.ProtocolError))
		return
	}
	if err := sr.hub.SendToNode(rec.NodeID, protocol.MsgRelayOpen, protocol.RelayOpenEvent{
		RelaySessionID:  rs.ID,
		PublisherTicket: rs.PublisherTicket,
		ShareID:         rec.ShareID,
		ShareToken:      rec.ShareToken,
		Mode:            protocol.RelayModeWSTunnel,
		ExpiresInSec:    protocol.DefaultRelayTicketTTLSec,
	}); err != nil {
		sr.relay.DeleteSession(rs.ID)
		writeErr(w, err.(*protocol.ProtocolError))
		return
	}
	writeJSON(w, http.StatusOK, protocol.RelaySessionResp{
		RelaySessionID: rs.ID,
		ReceiverTicket: rs.ReceiverTicket,
		WSPath:         "/api/v1/relay/" + rs.ID,
		ExpiresInSec:   protocol.DefaultRelayTicketTTLSec,
	})
}

func (sr *ServerRouter) handleGuestSignalWS(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	rec, err := sr.db.GetShareByToken(r.Context(), token)
	if err != nil || serverdb.CheckShareActive(rec, time.Now().UnixMilli()) != nil {
		writeErr(w, protocol.NewError(protocol.ErrShareNotFound))
		return
	}
	ticket := sr.extractTicket(r)
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	var writeMu sync.Mutex
	sendEnv := func(msgType string, payload any) error {
		raw, _ := json.Marshal(payload)
		writeMu.Lock()
		defer writeMu.Unlock()
		return conn.WriteJSON(&protocol.Envelope{
			V:       protocol.ProtocolVersion,
			Type:    msgType,
			TS:      time.Now().UnixMilli(),
			Payload: raw,
		})
	}

	if sr.requiresAuth(rec) && !sr.tickets.valid(ticket, token) {
		// 等待 5s 首帧 ws.auth
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, raw, err := conn.ReadMessage()
		_ = conn.SetReadDeadline(time.Time{})
		if err != nil {
			return
		}
		var auth struct {
			Type   string `json:"type"`
			Ticket string `json:"ticket"`
		}
		if err := json.Unmarshal(raw, &auth); err != nil || auth.Type != protocol.MsgWSAuth || !sr.tickets.valid(auth.Ticket, token) {
			_ = sendEnv("error", protocol.NewError(protocol.ErrTicketInvalidOrExpired))
			return
		}
	}

	guestID, _ := crypto.RandomToken(12)
	guestID = "guest_" + guestID
	sr.hub.RegisterGuest(guestID, &ws.GuestSink{Send: sendEnv})
	defer sr.hub.UnregisterGuest(guestID)

	for {
		var env protocol.Envelope
		if err := conn.ReadJSON(&env); err != nil {
			return
		}
		switch env.Type {
		case protocol.MsgRTCOffer, protocol.MsgRTCAnswer:
			var p protocol.RTCSDPPayload
			if err := json.Unmarshal(env.Payload, &p); err != nil {
				continue
			}
			p.ShareID = rec.ShareID
			p.FromID = guestID
			p.TargetNodeID = rec.NodeID
			if err := sr.hub.SendToNode(rec.NodeID, env.Type, p); err != nil {
				_ = sendEnv("error", err.(*protocol.ProtocolError))
			}
		case protocol.MsgRTCICE:
			var p protocol.RTCICEPayload
			if err := json.Unmarshal(env.Payload, &p); err != nil {
				continue
			}
			p.ShareID = rec.ShareID
			p.FromID = guestID
			p.TargetNodeID = rec.NodeID
			_ = sr.hub.SendToNode(rec.NodeID, env.Type, p)
		case protocol.MsgDirectOffer, protocol.MsgDirectAnswer:
			var p protocol.DirectSignalPayload
			if err := json.Unmarshal(env.Payload, &p); err != nil {
				continue
			}
			p.ShareID = rec.ShareID
			p.FromID = guestID
			p.TargetNodeID = rec.NodeID
			if err := sr.hub.SendToNode(rec.NodeID, env.Type, p); err != nil {
				_ = sendEnv("error", err.(*protocol.ProtocolError))
			}
		}
	}
}

func (sr *ServerRouter) handlePublicProfile(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("public_profile_token")
	node, err := sr.db.GetNodeByProfileToken(r.Context(), token)
	if err != nil || node == nil {
		writeErr(w, protocol.NewError(protocol.ErrShareNotFound, "个人主页不存在"))
		return
	}
	now := time.Now().UnixMilli()
	list, err := sr.db.ListPublicProfileShares(r.Context(), token, now)
	if err != nil {
		writeErr(w, protocol.NewError(protocol.ErrBadRequest, err.Error()))
		return
	}
	origin := sr.cfg.CanonicalOrigin(r)
	online := sr.hub.IsNodeOnline(node.NodeID)
	items := make([]protocol.PublicProfileItem, 0, len(list))
	for _, s := range list {
		items = append(items, protocol.PublicProfileItem{
			ShareToken:   s.ShareToken,
			ShareBaseURL: origin + "/s/" + s.ShareToken,
			Kind:         s.Kind,
			Title:        s.Title,
			TotalSize:    s.TotalSize,
			FileCount:    s.FileCount,
			TextCached:   s.TextCached,
			HasPasscode:  s.PasscodeHash != "",
			Online:       online,
			CreatedAt:    s.CreatedAt,
			ExpiresAt:    s.ExpiresAt,
		})
	}
	writeJSON(w, http.StatusOK, protocol.PublicProfileResp{
		PublicProfileToken: node.PublicProfileToken,
		Nickname:           node.Nickname,
		Online:             online,
		Items:              items,
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, pe *protocol.ProtocolError) {
	writeJSON(w, protocol.ErrorHTTPStatus(pe.Code), map[string]any{"ok": false, "error": pe})
}
