// MultiShareHub 核心逻辑（运行于 SQLite-backed Durable Object，同时支持 Node 单测环境直接驱动）。
// 聚合：控制面 WS Hibernation、公共 REST、管理后台 REST、可选中转协调与 DO Alarm 周期 GC。

import { buildCapabilities, extractClientIP, loadConfig, resolveCanonicalOrigin, type RuntimeConfig } from "../config";
import { constantTimeEqualString } from "../crypto/encoding";
import type { Env } from "../env";
import {
  ErrBadRequest,
  ErrPublisherOffline,
  ErrServerTokenInvalid,
  newError,
} from "../protocol/errors";
import {
  DefaultHeartbeatTimeoutMs,
  MsgServerCapabilitiesUpdated,
  MsgShareExpired,
  type DomainShareView,
  type OnlineNodeInfo,
} from "../protocol/types";
import { ServerDB, type ExpiredShareInfo, type ShareRecord } from "../storage/db";
import type { SqlAdapter } from "../storage/sql";
import { SERVER_VERSION } from "../version";
import { applyPersistedSettings, handleAdminRoute } from "./api_admin";
import {
  handleCreateRelaySession,
  handleGuestSignalMessage,
  handleGuestSignalUpgrade,
  handlePublicInfo,
  handlePublicProfile,
  handlePublicShareDownload,
  handlePublicShareMeta,
  handlePublicShareText,
  handlePublicShareVerify,
} from "./api_public";
import {
  errorResponse,
  sendEvent,
  toProtocolError,
  type ControlAttachment,
  type HubContext,
  type SocketAttachment,
} from "./context";
import { RelayCoordinator } from "./relay";
import { cleanupControlSocket, handleControlMessage } from "./ws_control";

export interface HubRuntimeHost {
  sql: SqlAdapter;
  acceptWebSocket(ws: WebSocket, tags?: string[]): void;
  getWebSockets(tag?: string): WebSocket[];
  getAlarm(): Promise<number | null>;
  setAlarm(scheduledTime: number): Promise<void>;
  now?(): number;
}

export class MultiShareHubCore implements HubContext {
  readonly db: ServerDB;
  readonly cfg: RuntimeConfig;
  readonly version = SERVER_VERSION;
  readonly relay: RelayCoordinator;

  private readonly host: HubRuntimeHost;

  constructor(host: HubRuntimeHost, env: Partial<Env>) {
    this.host = host;
    this.cfg = loadConfig(env);
    this.db = new ServerDB(host.sql);
    this.db.initSchema();
    applyPersistedSettings(this.db, this.cfg);
    this.relay = new RelayCoordinator(this);
  }

  now(): number {
    return this.host.now ? this.host.now() : Date.now();
  }

  acceptWebSocket(ws: WebSocket, tags: string[], attachment: SocketAttachment): void {
    this.host.acceptWebSocket(ws, tags);
    this.setAttachment(ws, attachment);
  }

  getAttachment(ws: WebSocket): SocketAttachment | null {
    const fn = (ws as unknown as { deserializeAttachment?: () => unknown }).deserializeAttachment;
    if (typeof fn !== "function") return null;
    const raw = fn.call(ws);
    if (!raw || typeof raw !== "object") return null;
    return raw as SocketAttachment;
  }

  setAttachment(ws: WebSocket, attachment: SocketAttachment): void {
    const fn = (ws as unknown as { serializeAttachment?: (v: unknown) => void }).serializeAttachment;
    if (typeof fn === "function") {
      fn.call(ws, attachment);
    }
  }

  getControlSockets(): WebSocket[] {
    return this.host.getWebSockets("control");
  }

  getGuestSocket(guestId: string): WebSocket | null {
    return this.host.getWebSockets(`guest:${guestId}`)[0] ?? null;
  }

  getRelaySockets(sessionId: string): WebSocket[] {
    return this.host.getWebSockets(`relay:${sessionId}`);
  }

  async scheduleGCAlarm(): Promise<void> {
    const existing = await this.host.getAlarm();
    const now = this.now();
    if (existing !== null && existing > now) {
      return;
    }
    await this.host.setAlarm(now + this.cfg.server.gc_interval_ms);
  }

  isNodeOnline(nodeId: string): boolean {
    return this.findNodeSocket(nodeId) !== null;
  }

  findNodeSocket(nodeId: string): { ws: WebSocket; att: ControlAttachment } | null {
    for (const ws of this.getControlSockets()) {
      const att = this.getAttachment(ws);
      if (att && att.kind === "control" && att.authed && att.nodeId === nodeId) {
        return { ws, att };
      }
    }
    return null;
  }

  activeDomainsSet(): Set<string> {
    const active = new Set<string>();
    for (const ws of this.getControlSockets()) {
      const att = this.getAttachment(ws);
      if (att && att.kind === "control" && att.authed) {
        for (const dn of att.domains) {
          active.add(dn);
        }
      }
    }
    return active;
  }

  domainOnlineCount(domainName: string): number {
    let count = 0;
    for (const ws of this.getControlSockets()) {
      const att = this.getAttachment(ws);
      if (att && att.kind === "control" && att.authed && att.domains.includes(domainName)) {
        count += 1;
      }
    }
    return count;
  }

  onlineNodes(): OnlineNodeInfo[] {
    const out: OnlineNodeInfo[] = [];
    for (const ws of this.getControlSockets()) {
      const att = this.getAttachment(ws);
      if (att && att.kind === "control" && att.authed) {
        out.push({
          node_id: att.nodeId,
          nickname: att.nickname,
          platform: att.platform,
          domains: [...att.domains],
          joined_at: att.joinedAt,
          remote_addr: att.remoteAddr,
        });
      }
    }
    return out;
  }

  sendToNode(nodeId: string, msgType: string, payload: unknown): void {
    const found = this.findNodeSocket(nodeId);
    if (!found) {
      throw newError(ErrPublisherOffline);
    }
    sendEvent(found.ws, msgType, payload, this.now());
  }

  broadcastDomain(domainName: string, excludeNodeId: string, msgType: string, payload: unknown): void {
    const now = this.now();
    for (const ws of this.getControlSockets()) {
      const att = this.getAttachment(ws);
      if (
        att &&
        att.kind === "control" &&
        att.authed &&
        att.nodeId !== excludeNodeId &&
        att.domains.includes(domainName)
      ) {
        sendEvent(ws, msgType, payload, now);
      }
    }
  }

  broadcastCapabilities(): void {
    const caps = buildCapabilities(this.cfg, this.version);
    const now = this.now();
    for (const ws of this.getControlSockets()) {
      const att = this.getAttachment(ws);
      if (att && att.kind === "control" && att.authed) {
        sendEvent(ws, MsgServerCapabilitiesUpdated, caps, now);
      }
    }
  }

  notifyExpired(items: ExpiredShareInfo[]): void {
    for (const it of items) {
      this.db.revokeTicketsByShareToken(it.share_token);
      const evt = { share_id: it.share_id, reason: it.reason };
      for (const dn of it.domains) {
        this.broadcastDomain(dn, "", MsgShareExpired, evt);
      }
    }
  }

  routeRTC(targetId: string, msgType: string, payload: unknown): void {
    const node = this.findNodeSocket(targetId);
    if (node) {
      sendEvent(node.ws, msgType, payload, this.now());
      return;
    }
    const guest = this.getGuestSocket(targetId);
    if (guest) {
      const att = this.getAttachment(guest);
      if (att && att.kind === "guest" && att.authed) {
        sendEvent(guest, msgType, payload, this.now());
        return;
      }
    }
    throw newError(ErrPublisherOffline);
  }

  toDomainShareView(rec: ShareRecord, domainName: string, origin: string): DomainShareView {
    const wk = rec.domain_wrapped_keys[domainName] ?? "";
    return {
      share_id: rec.share_id,
      share_token: rec.share_token,
      share_base_url: `${origin}/s/${rec.share_token}`,
      node_id: rec.node_id,
      nickname: rec.nickname,
      publisher_online: this.isNodeOnline(rec.node_id),
      kind: rec.kind,
      title: rec.title,
      total_size: rec.total_size,
      file_count: rec.file_count,
      ...(rec.sha256 ? { sha256: rec.sha256 } : {}),
      manifest_json: rec.manifest_json,
      e2ee_enabled: rec.e2ee_enabled,
      ...(wk ? { wrapped_key: wk } : {}),
      has_passcode: rec.passcode_hash !== "",
      require_domain_auth: rec.require_domain_auth,
      ...(rec.max_downloads !== null ? { max_downloads: rec.max_downloads } : {}),
      download_count: rec.download_count,
      text_cached: rec.text_cached,
      created_at: rec.created_at,
      updated_at: rec.updated_at,
      ...(rec.expires_at !== null ? { expires_at: rec.expires_at } : {}),
    };
  }

  // 处理所有 /api/v1/* HTTP 与 WebSocket 请求。
  async fetch(request: Request): Promise<Response> {
    const url = new URL(request.url);
    const pathname = url.pathname;
    const method = request.method.toUpperCase();

    try {
      // 1. 控制面 WebSocket: GET /api/v1/ws
      if (method === "GET" && pathname === "/api/v1/ws") {
        return this.handleControlWSUpgrade(request);
      }

      // 2. 中转 WebSocket: GET /api/v1/relay/{session_id}
      const relayMatch = /^\/api\/v1\/relay\/([^/]+)$/.exec(pathname);
      if (method === "GET" && relayMatch) {
        return this.relay.handleWSUpgrade(request, decodeURIComponent(relayMatch[1]));
      }

      // 3. 公共信息: GET /api/v1/public/info
      if (method === "GET" && pathname === "/api/v1/public/info") {
        return handlePublicInfo(this, request);
      }

      // 4. 公开个人主页: GET /api/v1/public/users/{public_profile_token}
      const userMatch = /^\/api\/v1\/public\/users\/([^/]+)$/.exec(pathname);
      if (method === "GET" && userMatch) {
        return handlePublicProfile(this, request, decodeURIComponent(userMatch[1]));
      }

      // 5. 公开分享子路由: /api/v1/public/shares/{token}[/verify|/text|/download|/relay-sessions|/signal]
      const shareMatch = /^\/api\/v1\/public\/shares\/([^/]+)(?:\/([^/]+))?$/.exec(pathname);
      if (shareMatch) {
        const token = decodeURIComponent(shareMatch[1]);
        const action = shareMatch[2] ?? "";
        if (!action && method === "GET") {
          return handlePublicShareMeta(this, request, token);
        }
        if (action === "verify" && method === "POST") {
          return await handlePublicShareVerify(this, request, token);
        }
        if (action === "text" && method === "GET") {
          return handlePublicShareText(this, request, token);
        }
        if (action === "download" && method === "GET") {
          return await handlePublicShareDownload(this, request, token);
        }
        if (action === "relay-sessions" && method === "POST") {
          return handleCreateRelaySession(this, request, token);
        }
        if (action === "signal" && method === "GET") {
          return handleGuestSignalUpgrade(this, request, token);
        }
      }

      // 6. 可选管理后台 API: /api/v1/admin/*
      const adminResp = await handleAdminRoute(this, request, pathname);
      if (adminResp) {
        return adminResp;
      }

      return new Response("Not Found", { status: 404 });
    } catch (err) {
      return errorResponse(toProtocolError(err));
    }
  }

  private handleControlWSUpgrade(request: Request): Response {
    const serverToken = this.cfg.auth.server_token;
    if (serverToken !== "") {
      const got = request.headers.get("X-Server-Token") ?? "";
      if (!constantTimeEqualString(got, serverToken)) {
        return errorResponse(newError(ErrServerTokenInvalid));
      }
    }
    const upgrade = request.headers.get("Upgrade");
    if (!upgrade || upgrade.toLowerCase() !== "websocket") {
      return errorResponse(newError(ErrBadRequest, "需要 WebSocket 升级请求"));
    }

    const pair = new WebSocketPair();
    const client = pair[0];
    const server = pair[1];
    const now = this.now();
    const att: ControlAttachment = {
      kind: "control",
      authed: false,
      nodeId: "",
      nickname: "",
      platform: "",
      remoteAddr: extractClientIP(request),
      origin: resolveCanonicalOrigin(this.cfg, request),
      joinedAt: 0,
      lastSeen: now,
      domains: [],
    };
    this.acceptWebSocket(server, ["control"], att);
    void this.scheduleGCAlarm();
    return new Response(null, { status: 101, webSocket: client });
  }

  async webSocketMessage(ws: WebSocket, message: string | ArrayBuffer): Promise<void> {
    const att = this.getAttachment(ws);
    if (!att) {
      ws.close(1008, "unknown socket");
      return;
    }
    switch (att.kind) {
      case "control":
        await handleControlMessage(this, ws, att, message);
        return;
      case "guest":
        handleGuestSignalMessage(this, ws, att, message);
        return;
      case "relay":
        this.relay.handleWebSocketMessage(ws, att, message);
        return;
    }
  }

  webSocketClose(ws: WebSocket): void {
    const att = this.getAttachment(ws);
    if (!att) return;
    switch (att.kind) {
      case "control":
        cleanupControlSocket(this, ws, att);
        return;
      case "relay":
        this.relay.handleWebSocketClose(ws, att);
        return;
      case "guest":
        return;
    }
  }

  webSocketError(ws: WebSocket): void {
    this.webSocketClose(ws);
  }

  // 执行一次 GC（可供 Durable Object alarm() 或测试直接触发）。
  runGCOnce(nowMs = this.now()): { expired: ExpiredShareInfo[]; droppedDomains: number } {
    // 先清理心跳超时的僵死控制面连接（对齐 Go 90s ReadDeadline）
    for (const ws of this.getControlSockets()) {
      const att = this.getAttachment(ws);
      if (att && att.kind === "control" && nowMs - att.lastSeen > DefaultHeartbeatTimeoutMs) {
        cleanupControlSocket(this, ws, att);
        try {
          ws.close(1001, "heartbeat timeout");
        } catch {
          // 忽略
        }
      }
    }

    const res = this.db.runGC(nowMs, this.cfg.share.tombstone_ttl_days, this.activeDomainsSet());
    if (res.expired.length > 0) {
      this.notifyExpired(res.expired);
    }
    return res;
  }

  async alarm(): Promise<void> {
    const now = this.now();
    this.runGCOnce(now);

    const hasActiveSockets = this.host.getWebSockets().length > 0;
    if (hasActiveSockets || this.db.hasPendingGCWork()) {
      await this.host.setAlarm(now + this.cfg.server.gc_interval_ms);
    }
  }
}
