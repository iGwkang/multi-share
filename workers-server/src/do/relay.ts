// 可选零落盘中转协调器（对齐 internal/server/relay/relay.go）。
// 支持 ws_tunnel（双端 WebSocket 透传）与 http_stream（发布端 WS 推流至 HTTP 响应）。
// 默认关闭（relay.enabled=false），仅当管理员显式开启时启用。

import { randomToken } from "../crypto/encoding";
import {
  ErrBadRequest,
  ErrP2PFailedRelayDisabled,
  ErrPublisherOffline,
  ErrRelayFileTooLarge,
  ErrRelayRateLimited,
  ErrRelaySessionExpired,
  ErrUnauthorized,
  newError,
  type ProtocolError,
} from "../protocol/errors";
import {
  DefaultRelayTicketTTLSec,
  MsgRelayAuth,
  RelayModeHTTPStream,
  RelayModeWSTunnel,
  type HTTPStreamHeader,
} from "../protocol/types";
import type { RelaySessionRow } from "../storage/db";
import {
  errorResponse,
  safeSendJSON,
  sanitizeFilename,
  type HubContext,
  type RelayAttachment,
} from "./context";

export interface RelayStats {
  active_sessions: number;
  total_sessions: number;
  total_bytes: number;
}

interface PendingHTTPStream {
  sessionId: string;
  pubSocket: WebSocket | null;
  headerReceived: boolean;
  resolveReady: (resp: Response) => void;
  rejectReady: (err: ProtocolError) => void;
  writer: WritableStreamDefaultWriter<Uint8Array> | null;
  timer: ReturnType<typeof setTimeout> | null;
  bytesStreamed: number;
  settled: boolean;
  finished: boolean;
  onComplete?: () => void;
}

export class RelayCoordinator {
  private totalSessions = 0;
  private totalBytes = 0;
  private readonly activeSessionIds = new Set<string>();
  private readonly httpStreams = new Map<string, PendingHTTPStream>();

  constructor(private readonly hub: HubContext) {}

  stats(): RelayStats {
    return {
      active_sessions: this.activeSessionIds.size,
      total_sessions: this.totalSessions,
      total_bytes: this.totalBytes,
    };
  }

  createSession(shareID: string, shareToken: string, publisherNodeID: string, mode: string): RelaySessionRow {
    const rc = this.hub.cfg.relay;
    if (!rc.enabled) {
      throw newError(ErrP2PFailedRelayDisabled);
    }
    if (rc.max_concurrent_sessions > 0 && this.activeSessionIds.size >= rc.max_concurrent_sessions) {
      throw newError(ErrRelayRateLimited);
    }
    const now = this.hub.now();
    const row: RelaySessionRow = {
      session_id: randomToken(16),
      share_id: shareID,
      share_token: shareToken,
      publisher_node_id: publisherNodeID,
      mode,
      publisher_ticket: randomToken(32),
      receiver_ticket: randomToken(32),
      pub_joined: false,
      recv_joined: false,
      created_at: now,
      expires_at: now + DefaultRelayTicketTTLSec * 1000,
    };
    this.hub.db.createRelaySession(row);
    this.totalSessions += 1;
    void this.hub.scheduleGCAlarm();
    return row;
  }

  deleteSession(sessionID: string): void {
    this.hub.db.deleteRelaySession(sessionID);
    this.activeSessionIds.delete(sessionID);

    const stream = this.httpStreams.get(sessionID);
    if (stream) {
      this.httpStreams.delete(sessionID);
      if (stream.timer !== null) {
        clearTimeout(stream.timer);
        stream.timer = null;
      }
      if (!stream.settled) {
        stream.settled = true;
        stream.rejectReady(newError(ErrPublisherOffline, "发布端中转推流异常断开"));
      }
      if (stream.writer && !stream.finished) {
        stream.finished = true;
        void stream.writer.close().catch(() => {});
      }
    }

    for (const ws of this.hub.getRelaySockets(sessionID)) {
      try {
        ws.close(1000, "relay session closed");
      } catch {
        // 忽略已关闭连接
      }
    }
  }

  // 处理 GET /api/v1/relay/{session_id} WebSocket 升级接入。
  handleWSUpgrade(request: Request, sessionID: string): Response {
    const session = this.hub.db.getRelaySession(sessionID);
    if (!session) {
      return errorResponse(newError(ErrRelaySessionExpired));
    }
    if (this.hub.now() > session.expires_at) {
      this.deleteSession(sessionID);
      return errorResponse(newError(ErrRelaySessionExpired));
    }

    const upgrade = request.headers.get("Upgrade");
    if (!upgrade || upgrade.toLowerCase() !== "websocket") {
      return errorResponse(newError(ErrBadRequest, "需要 WebSocket 升级请求"));
    }

    let ticket = "";
    const auth = request.headers.get("Authorization") ?? "";
    if (auth.startsWith("Bearer ")) {
      ticket = auth.slice(7);
    }

    const pair = new WebSocketPair();
    const client = pair[0];
    const server = pair[1];

    const att: RelayAttachment = {
      kind: "relay",
      sessionId: sessionID,
      role: "",
      mode: session.mode,
      authed: false,
      authDeadlineMs: this.hub.now() + 5_000,
    };
    this.hub.acceptWebSocket(server, ["relay", `relay:${sessionID}`], att);

    if (ticket) {
      this.completeRelayAuth(server, att, ticket);
    }

    return new Response(null, { status: 101, webSocket: client });
  }

  private completeRelayAuth(ws: WebSocket, att: RelayAttachment, ticket: string): boolean {
    const session = this.hub.db.getRelaySession(att.sessionId);
    if (!session || this.hub.now() > session.expires_at) {
      safeSendJSON(ws, { ok: false, error: newError(ErrRelaySessionExpired).toJSON() });
      ws.close(1008, "relay expired");
      return false;
    }

    let role: "publisher" | "receiver" | "" = "";
    if (ticket === session.publisher_ticket && this.hub.db.markRelayJoined(session.session_id, "publisher")) {
      role = "publisher";
    } else if (
      ticket === session.receiver_ticket &&
      session.mode === RelayModeWSTunnel &&
      this.hub.db.markRelayJoined(session.session_id, "receiver")
    ) {
      role = "receiver";
    }

    if (!role) {
      safeSendJSON(ws, { ok: false, error: newError(ErrUnauthorized, "无效或已使用的中转角色票据").toJSON() });
      ws.close(1008, "invalid relay ticket");
      return false;
    }

    att.role = role;
    att.authed = true;
    this.hub.setAttachment(ws, att);

    if (session.mode === RelayModeHTTPStream) {
      const pending = this.httpStreams.get(session.session_id);
      if (!pending) {
        ws.close(1000, "no waiting http stream");
        return false;
      }
      pending.pubSocket = ws;
      this.activeSessionIds.add(session.session_id);
      return true;
    }

    // ws_tunnel 模式：确认首帧鉴权成功（浏览器等待 ok:true）
    safeSendJSON(ws, { type: "relay.ready", ok: true, role });
    const latest = this.hub.db.getRelaySession(session.session_id);
    if (latest && latest.pub_joined && latest.recv_joined) {
      this.activeSessionIds.add(session.session_id);
    }
    return true;
  }

  handleWebSocketMessage(ws: WebSocket, att: RelayAttachment, message: string | ArrayBuffer): void {
    if (!att.authed) {
      if (this.hub.now() > att.authDeadlineMs) {
        safeSendJSON(ws, { ok: false, error: newError(ErrRelaySessionExpired).toJSON() });
        ws.close(1008, "relay auth timeout");
        return;
      }
      if (typeof message !== "string") {
        safeSendJSON(ws, { ok: false, error: newError(ErrRelaySessionExpired).toJSON() });
        ws.close(1008, "invalid relay auth frame");
        return;
      }
      let parsed: { type?: string; ticket?: string };
      try {
        parsed = JSON.parse(message) as { type?: string; ticket?: string };
      } catch {
        safeSendJSON(ws, { ok: false, error: newError(ErrRelaySessionExpired).toJSON() });
        ws.close(1008, "invalid relay auth json");
        return;
      }
      if (parsed.type !== MsgRelayAuth || !parsed.ticket) {
        safeSendJSON(ws, { ok: false, error: newError(ErrRelaySessionExpired).toJSON() });
        ws.close(1008, "missing relay ticket");
        return;
      }
      this.completeRelayAuth(ws, att, parsed.ticket);
      return;
    }

    if (att.mode === RelayModeHTTPStream) {
      this.handleHTTPStreamMessage(ws, att, message);
      return;
    }

    // ws_tunnel 双向透传
    const byteLen = typeof message === "string" ? new TextEncoder().encode(message).byteLength : message.byteLength;
    this.totalBytes += byteLen;
    const peers = this.hub.getRelaySockets(att.sessionId);
    for (const peer of peers) {
      if (peer === ws) continue;
      const peerAtt = this.hub.getAttachment(peer);
      if (peerAtt && peerAtt.kind === "relay" && peerAtt.authed) {
        try {
          peer.send(message);
        } catch {
          this.deleteSession(att.sessionId);
        }
      }
    }
  }

  handleWebSocketClose(ws: WebSocket, att: RelayAttachment): void {
    if (att.mode === RelayModeHTTPStream) {
      const pending = this.httpStreams.get(att.sessionId);
      if (pending) {
        if (!pending.settled) {
          pending.settled = true;
          if (pending.timer !== null) {
            clearTimeout(pending.timer);
            pending.timer = null;
          }
          pending.rejectReady(newError(ErrPublisherOffline, "发布端中转推流异常断开"));
        } else if (pending.writer && !pending.finished) {
          pending.finished = true;
          void pending.writer.close().catch(() => {});
          pending.onComplete?.();
        }
        this.httpStreams.delete(att.sessionId);
      }
      this.activeSessionIds.delete(att.sessionId);
      this.hub.db.deleteRelaySession(att.sessionId);
      return;
    }

    // ws_tunnel 任意一端断开即清理整条会话并通知对端关闭
    this.activeSessionIds.delete(att.sessionId);
    this.hub.db.deleteRelaySession(att.sessionId);
    for (const peer of this.hub.getRelaySockets(att.sessionId)) {
      if (peer === ws) continue;
      try {
        peer.close(1000, "peer closed");
      } catch {
        // 忽略
      }
    }
  }

  // 等待发布端推流并将首帧元数据与后续二进制块零落盘透传为 HTTP Response。
  streamToHTTP(session: RelaySessionRow, onComplete?: () => void): Promise<Response> {
    return new Promise<Response>((resolve, reject) => {
      const pending: PendingHTTPStream = {
        sessionId: session.session_id,
        pubSocket: null,
        headerReceived: false,
        resolveReady: resolve,
        rejectReady: reject,
        writer: null,
        timer: null,
        bytesStreamed: 0,
        settled: false,
        finished: false,
        onComplete,
      };
      pending.timer = setTimeout(() => {
        if (!pending.settled) {
          pending.settled = true;
          this.httpStreams.delete(session.session_id);
          this.deleteSession(session.session_id);
          reject(newError(ErrRelaySessionExpired, "发布端未在规定时间内建立中转推流连接"));
        }
      }, 15_000);
      this.httpStreams.set(session.session_id, pending);
    });
  }

  private handleHTTPStreamMessage(ws: WebSocket, att: RelayAttachment, message: string | ArrayBuffer): void {
    const pending = this.httpStreams.get(att.sessionId);
    if (!pending) {
      ws.close(1000, "stream gone");
      return;
    }

    if (!pending.headerReceived) {
      pending.headerReceived = true;
      if (pending.timer !== null) {
        clearTimeout(pending.timer);
        pending.timer = null;
      }
      if (typeof message !== "string") {
        pending.settled = true;
        this.httpStreams.delete(att.sessionId);
        this.deleteSession(att.sessionId);
        pending.rejectReady(newError(ErrBadRequest, "中转响应头格式无效"));
        return;
      }
      let hdr: HTTPStreamHeader;
      try {
        hdr = JSON.parse(message) as HTTPStreamHeader;
      } catch {
        pending.settled = true;
        this.httpStreams.delete(att.sessionId);
        this.deleteSession(att.sessionId);
        pending.rejectReady(newError(ErrBadRequest, "中转响应头格式无效"));
        return;
      }
      if (hdr.error) {
        pending.settled = true;
        this.httpStreams.delete(att.sessionId);
        this.deleteSession(att.sessionId);
        pending.rejectReady(newError(hdr.error.code, hdr.error.message));
        return;
      }
      const maxBytes = this.hub.cfg.relay.max_file_bytes;
      if (maxBytes > 0 && hdr.content_length > maxBytes) {
        pending.settled = true;
        this.httpStreams.delete(att.sessionId);
        this.deleteSession(att.sessionId);
        pending.rejectReady(newError(ErrRelayFileTooLarge));
        return;
      }

      const headers = new Headers();
      headers.set("Content-Type", hdr.content_type || "application/octet-stream");
      headers.set("X-Accel-Buffering", "no");
      headers.set("Cache-Control", "no-store");
      if (hdr.accept_ranges) headers.set("Accept-Ranges", hdr.accept_ranges);
      if (hdr.content_range) headers.set("Content-Range", hdr.content_range);
      if (hdr.filename) {
        headers.set("Content-Disposition", `attachment; filename="${sanitizeFilename(hdr.filename)}"`);
      }
      if (typeof hdr.content_length === "number" && hdr.content_length >= 0) {
        headers.set("Content-Length", String(hdr.content_length));
      }

      const ts = new TransformStream<Uint8Array, Uint8Array>();
      pending.writer = ts.writable.getWriter();
      pending.settled = true;
      const status = hdr.status && hdr.status > 0 ? hdr.status : 200;
      pending.resolveReady(new Response(ts.readable, { status, headers }));
      return;
    }

    // 文本帧作为结束标记（对齐 Go relay.go 第 446 行）
    if (typeof message === "string") {
      if (pending.writer && !pending.finished) {
        pending.finished = true;
        void pending.writer.close().catch(() => {});
        pending.onComplete?.();
      }
      this.httpStreams.delete(att.sessionId);
      this.activeSessionIds.delete(att.sessionId);
      this.hub.db.deleteRelaySession(att.sessionId);
      ws.close(1000, "stream complete");
      return;
    }

    const chunk = new Uint8Array(message);
    if (chunk.byteLength === 0) return;

    const maxBytes = this.hub.cfg.relay.max_file_bytes;
    pending.bytesStreamed += chunk.byteLength;
    if (maxBytes > 0 && pending.bytesStreamed > maxBytes) {
      if (pending.writer && !pending.finished) {
        pending.finished = true;
        void pending.writer.abort(newError(ErrRelayFileTooLarge)).catch(() => {});
      }
      this.deleteSession(att.sessionId);
      return;
    }

    this.totalBytes += chunk.byteLength;
    if (pending.writer && !pending.finished) {
      void pending.writer.write(chunk).catch(() => {
        this.deleteSession(att.sessionId);
      });
    }
  }
}
