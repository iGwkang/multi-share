package localrpc

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"

	"github.com/iGwkang/multi-share/internal/core"
	"github.com/iGwkang/multi-share/internal/crypto"
	"github.com/iGwkang/multi-share/pkg/protocol"
)

// Handshake 描述桌面子进程与移动端 gomobile 共用的本地控制面握手信息。
type Handshake struct {
	Port    int    `json:"port"`
	Token   string `json:"token"`
	Version string `json:"version"`
	PID     int    `json:"pid"`
}

// Server 封装监听于 127.0.0.1:0 的受保护 /local/v1/* HTTP REST 与 SSE 控制服务。
type Server struct {
	eng      *core.Engine
	httpSrv  *http.Server
	ln       net.Listener
	port     int
	token    string
	shutdown func()
}

// Start 启动本地控制面服务（强制校验 Host、Origin 与一次性 Bearer Token）。
func Start(eng *core.Engine, onShutdown func()) (*Server, error) {
	token, err := crypto.RandomToken(32)
	if err != nil {
		return nil, fmt.Errorf("生成本地会话令牌失败: %w", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("监听本地回环端口失败: %w", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	expectedHost := fmt.Sprintf("127.0.0.1:%d", port)

	s := &Server{
		eng:      eng,
		ln:       ln,
		port:     port,
		token:    token,
		shutdown: onShutdown,
	}
	mux := s.buildMux()
	protected := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != expectedHost {
			http.Error(w, "invalid host", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+expectedHost {
			http.Error(w, "origin denied", http.StatusForbidden)
			return
		}
		auth := r.Header.Get("Authorization")
		got := strings.TrimPrefix(auth, "Bearer ")
		if !strings.HasPrefix(auth, "Bearer ") || subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": protocol.NewError(protocol.ErrUnauthorized)})
			return
		}
		mux.ServeHTTP(w, r)
	})
	s.httpSrv = &http.Server{Handler: protected}
	go func() {
		_ = s.httpSrv.Serve(ln)
	}()
	return s, nil
}

// Handshake 返回结构化握手信息。
func (s *Server) Handshake() Handshake {
	return Handshake{
		Port:    s.port,
		Token:   s.token,
		Version: core.Version,
		PID:     os.Getpid(),
	}
}

// HandshakeJSON 返回单行 JSON 握手信息（供 stdout 或 gomobile 返回）。
func (s *Server) HandshakeJSON() string {
	b, _ := json.Marshal(s.Handshake())
	return string(b)
}

// Close 优雅关闭本地 HTTP 服务。
func (s *Server) Close(ctx context.Context) error {
	if s == nil || s.httpSrv == nil {
		return nil
	}
	return s.httpSrv.Shutdown(ctx)
}

func (s *Server) buildMux() *http.ServeMux {
	eng := s.eng
	mux := http.NewServeMux()
	writeJSON := func(w http.ResponseWriter, status int, v any) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	writeErr := func(w http.ResponseWriter, err error) {
		if pe, ok := err.(*protocol.ProtocolError); ok {
			writeJSON(w, protocol.ErrorHTTPStatus(pe.Code), map[string]any{"ok": false, "error": pe})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": protocol.NewError(protocol.ErrBadRequest, err.Error())})
	}

	mux.HandleFunc("GET /local/v1/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"node_id":              eng.NodeID(),
			"public_profile_token": eng.PublicProfileToken(),
			"nickname":             eng.Nickname(),
			"version":              core.Version,
			"lan_open":             eng.LANOpenEnabled(),
			"servers":              eng.ListServerStatuses(),
		})
	})

	mux.HandleFunc("PATCH /local/v1/settings", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Nickname string `json:"nickname"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, err)
			return
		}
		if err := eng.SetNickname(r.Context(), req.Nickname); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "nickname": eng.Nickname()})
	})

	mux.HandleFunc("GET /local/v1/servers", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"servers": eng.ListServerStatuses()})
	})
	mux.HandleFunc("POST /local/v1/servers", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			URL   string `json:"url"`
			Name  string `json:"name"`
			Token string `json:"token"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, err)
			return
		}
		rec, err := eng.AddServer(r.Context(), req.URL, req.Name, req.Token)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, rec)
	})
	mux.HandleFunc("DELETE /local/v1/servers", func(w http.ResponseWriter, r *http.Request) {
		delOrphans := r.URL.Query().Get("delete_orphan_shares") == "true" || r.URL.Query().Get("delete_orphan_shares") == "1"
		if err := eng.RemoveServerWithOptions(r.Context(), r.URL.Query().Get("id"), core.RemoveServerOptions{
			DeleteOrphanShares: delOrphans,
		}); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("GET /local/v1/domains", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"domains": eng.ListDomainViews()})
	})
	mux.HandleFunc("POST /local/v1/domains", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Server   string `json:"server"`
			Domain   string `json:"domain"`
			Password string `json:"password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, err)
			return
		}
		resp, err := eng.JoinDomain(r.Context(), req.Server, req.Domain, req.Password)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, resp)
	})
	mux.HandleFunc("DELETE /local/v1/domains", func(w http.ResponseWriter, r *http.Request) {
		if err := eng.LeaveDomain(r.Context(), r.URL.Query().Get("server"), r.URL.Query().Get("domain")); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("GET /local/v1/shares", func(w http.ResponseWriter, r *http.Request) {
		eng.RefreshShareSources(r.Context())
		list, err := eng.DB().ListLocalShares(r.Context(), r.URL.Query().Get("status"))
		if err != nil {
			writeErr(w, err)
			return
		}
		for i := range list {
			targets, _ := eng.DB().ListShareTargets(r.Context(), list[i].ShareID)
			list[i].Targets = targets
		}
		writeJSON(w, http.StatusOK, map[string]any{"shares": list})
	})
	mux.HandleFunc("PUT /local/v1/shares", func(w http.ResponseWriter, r *http.Request) {
		var opts core.UpdateShareOptions
		if err := json.NewDecoder(r.Body).Decode(&opts); err != nil {
			writeErr(w, err)
			return
		}
		if err := eng.UpdateShare(r.Context(), opts); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /local/v1/shares", func(w http.ResponseWriter, r *http.Request) {
		var opts core.PublishOptions
		if err := json.NewDecoder(r.Body).Decode(&opts); err != nil {
			writeErr(w, err)
			return
		}
		res, err := eng.PublishShare(r.Context(), opts)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	})
	mux.HandleFunc("PATCH /local/v1/shares", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ShareID        string `json:"share_id"`
			TTLPreset      string `json:"ttl_preset"`
			ResetDownloads bool   `json:"reset_downloads"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, err)
			return
		}
		urls, rebuilt, err := eng.RenewShare(r.Context(), req.ShareID, req.TTLPreset, req.ResetDownloads)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"urls": urls, "rebuilt": rebuilt})
	})
	mux.HandleFunc("DELETE /local/v1/shares", func(w http.ResponseWriter, r *http.Request) {
		if err := eng.DeleteShare(r.Context(), r.URL.Query().Get("share_id")); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /local/v1/shares/rebind", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ShareID string   `json:"share_id"`
			Paths   []string `json:"paths"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, err)
			return
		}
		if err := eng.RebindShareSource(r.Context(), req.ShareID, req.Paths); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /local/v1/shares/republish", func(w http.ResponseWriter, r *http.Request) {
		var opts core.RepublishShareOptions
		if err := json.NewDecoder(r.Body).Decode(&opts); err != nil {
			writeErr(w, err)
			return
		}
		res, err := eng.RepublishShare(r.Context(), opts)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	})
	mux.HandleFunc("POST /local/v1/shares/republish-batch", func(w http.ResponseWriter, r *http.Request) {
		var opts core.BatchRepublishOptions
		if err := json.NewDecoder(r.Body).Decode(&opts); err != nil {
			writeErr(w, err)
			return
		}
		res, err := eng.BatchRepublishShares(r.Context(), opts)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	})

	mux.HandleFunc("POST /local/v1/links/inspect", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			URL            string `json:"url"`
			Passcode       string `json:"passcode"`
			DomainName     string `json:"domain_name"`
			DomainPassword string `json:"domain_password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, err)
			return
		}
		insp, _, err := eng.InspectLink(r.Context(), req.URL, req.Passcode, req.DomainName, req.DomainPassword)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, insp)
	})

	mux.HandleFunc("GET /local/v1/transfers", func(w http.ResponseWriter, r *http.Request) {
		tasks, err := eng.ListTransferTasks(r.Context())
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"transfers": tasks})
	})
	mux.HandleFunc("PATCH /local/v1/transfers", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			TaskID string `json:"task_id"`
			Action string `json:"action"` // pause | resume | cancel
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, err)
			return
		}
		var err error
		switch req.Action {
		case "pause":
			err = eng.PauseTransfer(req.TaskID)
		case "resume":
			err = eng.ResumeTransfer(r.Context(), req.TaskID)
		case "cancel":
			err = eng.CancelTransfer(r.Context(), req.TaskID)
		default:
			err = protocol.NewError(protocol.ErrBadRequest, "action 仅支持 pause|resume|cancel")
		}
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /local/v1/transfers", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			RawURL         string `json:"raw_url"`
			OutputDir      string `json:"output_dir"`
			Passcode       string `json:"passcode"`
			DomainName     string `json:"domain_name"`
			DomainPassword string `json:"domain_password"`
			FileIndex      uint32 `json:"file_index"`
			ZipMode        bool   `json:"zip_mode"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, err)
			return
		}
		savePath, mode, err := eng.DownloadLink(r.Context(), core.DownloadLinkOptions{
			RawURL:         req.RawURL,
			OutputDir:      req.OutputDir,
			Passcode:       req.Passcode,
			DomainName:     req.DomainName,
			DomainPassword: req.DomainPassword,
			FileIndex:      req.FileIndex,
			ZipMode:        req.ZipMode,
		})
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"save_path": savePath, "transport_mode": mode})
	})
	mux.HandleFunc("DELETE /local/v1/transfers", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		deleteFile := q.Get("delete_file") == "true" || q.Get("delete_file") == "1"
		if err := eng.DeleteTransferTask(r.Context(), q.Get("task_id"), deleteFile); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	mux.HandleFunc("GET /local/v1/lan/peers", func(w http.ResponseWriter, r *http.Request) {
		peers, err := eng.BrowseLANPeers(r.Context())
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"lan_open": eng.LANOpenEnabled(),
			"lan_port": eng.LANPort(),
			"peers":    peers,
		})
	})

	mux.HandleFunc("POST /local/v1/lan/toggle", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Enable bool   `json:"enable"`
			Pin    string `json:"pin"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, err)
			return
		}
		port, err := eng.ToggleLANOpenMode(req.Enable, req.Pin)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"enabled": req.Enable, "port": port})
	})

	mux.HandleFunc("GET /local/v1/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		ch := eng.Subscribe()
		defer eng.Unsubscribe(ch)
		_, _ = fmt.Fprintf(w, "event: ready\ndata: {\"node_id\":\"%s\"}\n\n", eng.NodeID())
		flusher.Flush()
		for {
			select {
			case <-r.Context().Done():
				return
			case evt, ok := <-ch:
				if !ok {
					return
				}
				raw, _ := json.Marshal(evt)
				_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", evt.Type, raw)
				flusher.Flush()
			}
		}
	})

	mux.HandleFunc("POST /local/v1/shutdown", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		if s.shutdown != nil {
			go s.shutdown()
		}
	})
	return mux
}
