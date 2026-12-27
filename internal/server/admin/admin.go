package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/iGwkang/multi-share/internal/crypto"
	"github.com/iGwkang/multi-share/internal/server/config"
	"github.com/iGwkang/multi-share/internal/server/relay"
	"github.com/iGwkang/multi-share/internal/server/ws"
	"github.com/iGwkang/multi-share/internal/storage/serverdb"
	"github.com/iGwkang/multi-share/pkg/protocol"
)

const adminCookieName = "mshare_admin_session"

// Handler 提供默认关闭的轻量管理后台 REST API（支持热开关转发）。
type Handler struct {
	cfg     *config.Config
	db      *serverdb.DB
	hub     *ws.Hub
	relay   *relay.Manager
	limiter func(ip string) bool

	mu       sync.Mutex
	sessions map[string]time.Time
}

func NewHandler(cfg *config.Config, db *serverdb.DB, hub *ws.Hub, rm *relay.Manager, limiter func(ip string) bool) *Handler {
	return &Handler{
		cfg:      cfg,
		db:       db,
		hub:      hub,
		relay:    rm,
		limiter:  limiter,
		sessions: make(map[string]time.Time),
	}
}

// Enabled 当且仅当配置 enabled=true 且存在 password_hash 时挂载。
func (h *Handler) Enabled() bool {
	return h.cfg.Admin.Enabled && h.cfg.Admin.PasswordHash != ""
}

// RegisterRoutes 注册 /api/v1/admin/* 路由。
func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	if !h.Enabled() {
		return
	}
	mux.HandleFunc("POST /api/v1/admin/login", h.handleLogin)
	mux.HandleFunc("POST /api/v1/admin/logout", h.requireAuth(h.handleLogout))
	mux.HandleFunc("GET /api/v1/admin/overview", h.requireAuth(h.handleOverview))
	mux.HandleFunc("GET /api/v1/admin/nodes", h.requireAuth(h.handleNodes))
	mux.HandleFunc("GET /api/v1/admin/domains", h.requireAuth(h.handleDomains))
	mux.HandleFunc("PATCH /api/v1/admin/relay", h.requireAuth(h.handlePatchRelay))
	mux.HandleFunc("PATCH /api/v1/admin/text-cache", h.requireAuth(h.handlePatchTextCache))
}

func (h *Handler) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ck, err := r.Cookie(adminCookieName)
		if err != nil || ck.Value == "" {
			writeAdminErr(w, protocol.NewError(protocol.ErrUnauthorized))
			return
		}
		h.mu.Lock()
		exp, ok := h.sessions[ck.Value]
		if ok && time.Now().After(exp) {
			delete(h.sessions, ck.Value)
			ok = false
		}
		h.mu.Unlock()
		if !ok {
			writeAdminErr(w, protocol.NewError(protocol.ErrUnauthorized))
			return
		}
		next(w, r)
	}
}

func (h *Handler) handleLogin(w http.ResponseWriter, r *http.Request) {
	if h.limiter != nil && !h.limiter(h.cfg.ClientIP(r)) {
		writeAdminErr(w, protocol.NewError(protocol.ErrRateLimited))
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAdminErr(w, protocol.NewError(protocol.ErrBadRequest))
		return
	}
	ok, err := crypto.VerifyArgon2idPHC([]byte(req.Password), h.cfg.Admin.PasswordHash)
	if err != nil || !ok {
		writeAdminErr(w, protocol.NewError(protocol.ErrUnauthorized, "管理后台口令错误"))
		return
	}
	sid, err := crypto.RandomToken(32)
	if err != nil {
		writeAdminErr(w, protocol.NewError(protocol.ErrBadRequest))
		return
	}
	ttl := h.cfg.AdminSessionTTLDuration()
	h.mu.Lock()
	h.sessions[sid] = time.Now().Add(ttl)
	h.mu.Unlock()

	secure := r.TLS != nil || h.cfg.TLS.Mode != "off"
	http.SetCookie(w, &http.Cookie{
		Name:     adminCookieName,
		Value:    sid,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   secure,
		MaxAge:   int(ttl.Seconds()),
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) handleLogout(w http.ResponseWriter, r *http.Request) {
	if ck, err := r.Cookie(adminCookieName); err == nil {
		h.mu.Lock()
		delete(h.sessions, ck.Value)
		h.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{
		Name:     adminCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *Handler) handleOverview(w http.ResponseWriter, r *http.Request) {
	stats, _ := h.db.GetStats(r.Context())
	if stats == nil {
		stats = &serverdb.ServerStats{}
	}
	rc := h.cfg.SnapshotRelay()
	tc := h.cfg.SnapshotTextCache()
	rs := h.relay.Stats()
	writeJSON(w, http.StatusOK, map[string]any{
		"online_nodes":               len(h.hub.OnlineNodes()),
		"db":                         stats,
		"relay":                      rc,
		"relay_stats":                rs,
		"text_cache":                 tc,
		"stun_enabled":               h.cfg.STUN.Enabled,
		"domain_allow_public_create": h.cfg.Domain.AllowPublicCreate,
	})
}

func (h *Handler) handleNodes(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"nodes": h.hub.OnlineNodes()})
}

func (h *Handler) handleDomains(w http.ResponseWriter, r *http.Request) {
	list, err := h.db.ListDomains(r.Context())
	if err != nil {
		writeAdminErr(w, protocol.NewError(protocol.ErrBadRequest, err.Error()))
		return
	}
	type domainView struct {
		Name         string `json:"name"`
		HasPassword  bool   `json:"has_password"`
		OnlinePeers  int    `json:"online_peers"`
		CreatedAt    int64  `json:"created_at"`
		LastActiveAt int64  `json:"last_active_at"`
		IdleTTLDays  int    `json:"idle_ttl_days"`
	}
	out := make([]domainView, 0, len(list))
	for _, d := range list {
		out = append(out, domainView{
			Name:         d.Name,
			HasPassword:  d.HasPassword,
			OnlinePeers:  h.hub.DomainOnlineCount(d.Name),
			CreatedAt:    d.CreatedAt,
			LastActiveAt: d.LastActiveAt,
			IdleTTLDays:  d.IdleTTLDays,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"domains": out})
}

func (h *Handler) handlePatchRelay(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled               *bool  `json:"enabled"`
		MaxFileBytes          *int64 `json:"max_file_bytes"`
		RateLimitBps          *int64 `json:"rate_limit_bps"`
		PerConnBps            *int64 `json:"per_conn_bps"`
		MaxConcurrentSessions *int   `json:"max_concurrent_sessions"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAdminErr(w, protocol.NewError(protocol.ErrBadRequest))
		return
	}
	rc := h.cfg.SnapshotRelay()
	now := time.Now().UnixMilli()
	if req.Enabled != nil {
		rc.Enabled = *req.Enabled
		b, _ := json.Marshal(rc.Enabled)
		_ = h.db.SetSetting(r.Context(), "relay.enabled", string(b), now)
	}
	if req.MaxFileBytes != nil && *req.MaxFileBytes >= 0 {
		rc.MaxFileBytes = *req.MaxFileBytes
		b, _ := json.Marshal(rc.MaxFileBytes)
		_ = h.db.SetSetting(r.Context(), "relay.max_file_bytes", string(b), now)
	}
	if req.RateLimitBps != nil && *req.RateLimitBps >= 0 {
		rc.RateLimitBps = *req.RateLimitBps
		b, _ := json.Marshal(rc.RateLimitBps)
		_ = h.db.SetSetting(r.Context(), "relay.rate_limit_bps", string(b), now)
	}
	if req.PerConnBps != nil && *req.PerConnBps >= 0 {
		rc.PerConnBps = *req.PerConnBps
		b, _ := json.Marshal(rc.PerConnBps)
		_ = h.db.SetSetting(r.Context(), "relay.per_conn_bps", string(b), now)
	}
	if req.MaxConcurrentSessions != nil && *req.MaxConcurrentSessions >= 0 {
		rc.MaxConcurrentSessions = *req.MaxConcurrentSessions
		b, _ := json.Marshal(rc.MaxConcurrentSessions)
		_ = h.db.SetSetting(r.Context(), "relay.max_concurrent_sessions", string(b), now)
	}
	h.cfg.UpdateRelay(rc)
	h.relay.RefreshLimits()
	h.hub.BroadcastCapabilities()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "relay": rc})
}

func (h *Handler) handlePatchTextCache(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled         *bool  `json:"enabled"`
		MaxBytes        *int64 `json:"max_bytes"`
		TotalQuotaBytes *int64 `json:"total_quota_bytes"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAdminErr(w, protocol.NewError(protocol.ErrBadRequest))
		return
	}
	tc := h.cfg.SnapshotTextCache()
	now := time.Now().UnixMilli()
	if req.Enabled != nil {
		tc.Enabled = *req.Enabled
		b, _ := json.Marshal(tc.Enabled)
		_ = h.db.SetSetting(r.Context(), "text_cache.enabled", string(b), now)
	}
	if req.MaxBytes != nil && *req.MaxBytes >= 0 {
		tc.MaxBytes = *req.MaxBytes
		b, _ := json.Marshal(tc.MaxBytes)
		_ = h.db.SetSetting(r.Context(), "text_cache.max_bytes", string(b), now)
	}
	if req.TotalQuotaBytes != nil && *req.TotalQuotaBytes >= 0 {
		tc.TotalQuotaBytes = *req.TotalQuotaBytes
		b, _ := json.Marshal(tc.TotalQuotaBytes)
		_ = h.db.SetSetting(r.Context(), "text_cache.total_quota_bytes", string(b), now)
	}
	h.cfg.UpdateTextCache(tc)
	h.hub.BroadcastCapabilities()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "text_cache": tc})
}

// ApplyPersistedSettings 在服务端启动时把 server_settings 热覆盖加载进内存配置。
func ApplyPersistedSettings(db *serverdb.DB, cfg *config.Config) {
	ctx := context.Background()
	rc := cfg.SnapshotRelay()
	if v, ok, _ := db.GetSetting(ctx, "relay.enabled"); ok {
		_ = json.Unmarshal([]byte(v), &rc.Enabled)
	}
	if v, ok, _ := db.GetSetting(ctx, "relay.max_file_bytes"); ok {
		_ = json.Unmarshal([]byte(v), &rc.MaxFileBytes)
	}
	if v, ok, _ := db.GetSetting(ctx, "relay.rate_limit_bps"); ok {
		_ = json.Unmarshal([]byte(v), &rc.RateLimitBps)
	}
	if v, ok, _ := db.GetSetting(ctx, "relay.per_conn_bps"); ok {
		_ = json.Unmarshal([]byte(v), &rc.PerConnBps)
	}
	if v, ok, _ := db.GetSetting(ctx, "relay.max_concurrent_sessions"); ok {
		_ = json.Unmarshal([]byte(v), &rc.MaxConcurrentSessions)
	}
	cfg.UpdateRelay(rc)

	tc := cfg.SnapshotTextCache()
	if v, ok, _ := db.GetSetting(ctx, "text_cache.enabled"); ok {
		_ = json.Unmarshal([]byte(v), &tc.Enabled)
	}
	if v, ok, _ := db.GetSetting(ctx, "text_cache.max_bytes"); ok {
		_ = json.Unmarshal([]byte(v), &tc.MaxBytes)
	}
	if v, ok, _ := db.GetSetting(ctx, "text_cache.total_quota_bytes"); ok {
		_ = json.Unmarshal([]byte(v), &tc.TotalQuotaBytes)
	}
	cfg.UpdateTextCache(tc)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeAdminErr(w http.ResponseWriter, pe *protocol.ProtocolError) {
	writeJSON(w, protocol.ErrorHTTPStatus(pe.Code), map[string]any{"ok": false, "error": pe})
}
