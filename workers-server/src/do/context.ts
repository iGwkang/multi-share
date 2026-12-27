// MultiShareHub 内部上下文契约、WebSocket Hibernation 附件类型与 HTTP 工具函数。

import type { RuntimeConfig } from "../config";
import { errorHTTPStatus, isProtocolError, newError, ErrBadRequest, type ProtocolError } from "../protocol/errors";
import { MsgResp, ProtocolVersion, type DomainShareView, type Envelope, type OnlineNodeInfo } from "../protocol/types";
import type { ExpiredShareInfo, ServerDB, ShareRecord } from "../storage/db";
import type { RelayCoordinator } from "./relay";

export interface ControlAttachment {
  kind: "control";
  authed: boolean;
  nodeId: string;
  nickname: string;
  platform: string;
  remoteAddr: string;
  origin: string;
  joinedAt: number;
  lastSeen: number;
  domains: string[];
  nonce?: string;
  nonceExp?: number;
  nonceUsed?: boolean;
}

export interface GuestAttachment {
  kind: "guest";
  guestId: string;
  shareId: string;
  shareToken: string;
  publisherNodeId: string;
  authed: boolean;
  authDeadlineMs: number;
}

export interface RelayAttachment {
  kind: "relay";
  sessionId: string;
  role: "publisher" | "receiver" | "";
  mode: string;
  authed: boolean;
  authDeadlineMs: number;
}

export type SocketAttachment = ControlAttachment | GuestAttachment | RelayAttachment;

export interface HubContext {
  readonly db: ServerDB;
  readonly cfg: RuntimeConfig;
  readonly version: string;
  readonly relay: RelayCoordinator;

  now(): number;
  acceptWebSocket(ws: WebSocket, tags: string[], attachment: SocketAttachment): void;
  getAttachment(ws: WebSocket): SocketAttachment | null;
  setAttachment(ws: WebSocket, attachment: SocketAttachment): void;
  getControlSockets(): WebSocket[];
  getGuestSocket(guestId: string): WebSocket | null;
  getRelaySockets(sessionId: string): WebSocket[];
  scheduleGCAlarm(): Promise<void>;

  isNodeOnline(nodeId: string): boolean;
  findNodeSocket(nodeId: string): { ws: WebSocket; att: ControlAttachment } | null;
  activeDomainsSet(): Set<string>;
  domainOnlineCount(domainName: string): number;
  onlineNodes(): OnlineNodeInfo[];
  sendToNode(nodeId: string, msgType: string, payload: unknown): void;
  broadcastDomain(domainName: string, excludeNodeId: string, msgType: string, payload: unknown): void;
  broadcastCapabilities(): void;
  notifyExpired(items: ExpiredShareInfo[]): void;
  routeRTC(targetId: string, msgType: string, payload: unknown): void;
  toDomainShareView(rec: ShareRecord, domainName: string, origin: string): DomainShareView;
}

export function safeSendJSON(ws: WebSocket, obj: unknown): boolean {
  try {
    ws.send(JSON.stringify(obj));
    return true;
  } catch {
    return false;
  }
}

export function sendEnvelope(ws: WebSocket, env: Envelope): boolean {
  return safeSendJSON(ws, env);
}

export function sendEvent(ws: WebSocket, msgType: string, payload: unknown, nowMs: number): boolean {
  return sendEnvelope(ws, {
    v: ProtocolVersion,
    type: msgType,
    ts: nowMs,
    payload,
  });
}

export function sendOK(ws: WebSocket, id: string | undefined, payload: unknown, nowMs: number): boolean {
  return sendEnvelope(ws, {
    v: ProtocolVersion,
    ...(id ? { id } : {}),
    type: MsgResp,
    ts: nowMs,
    ok: true,
    ...(payload !== undefined ? { payload } : {}),
  });
}

export function sendErr(ws: WebSocket, id: string | undefined, err: ProtocolError, nowMs: number): boolean {
  return sendEnvelope(ws, {
    v: ProtocolVersion,
    ...(id ? { id } : {}),
    type: MsgResp,
    ts: nowMs,
    ok: false,
    error: err.toJSON(),
  });
}

export function toProtocolError(err: unknown): ProtocolError {
  if (isProtocolError(err)) {
    return err;
  }
  const msg = err instanceof Error ? err.message : String(err);
  return newError(ErrBadRequest, msg);
}

export function jsonResponse(status: number, body: unknown, extraHeaders?: Record<string, string>): Response {
  const headers = new Headers({
    "Content-Type": "application/json; charset=utf-8",
    ...extraHeaders,
  });
  return new Response(JSON.stringify(body), { status, headers });
}

export function errorResponse(err: ProtocolError, extraHeaders?: Record<string, string>): Response {
  return jsonResponse(
    errorHTTPStatus(err.code),
    { ok: false, error: err.toJSON() },
    extraHeaders,
  );
}

export function parseCookies(request: Request): Record<string, string> {
  const header = request.headers.get("Cookie");
  if (!header) return {};
  const out: Record<string, string> = {};
  for (const part of header.split(";")) {
    const idx = part.indexOf("=");
    if (idx <= 0) continue;
    const k = part.slice(0, idx).trim();
    const v = part.slice(idx + 1).trim();
    if (k) {
      out[k] = v;
    }
  }
  return out;
}

export interface CookieOptions {
  path: string;
  httpOnly?: boolean;
  sameSite?: "Strict" | "Lax" | "None";
  secure?: boolean;
  maxAge?: number;
}

export function serializeCookie(name: string, value: string, opts: CookieOptions): string {
  const segs = [`${name}=${value}`, `Path=${opts.path}`];
  if (opts.httpOnly) segs.push("HttpOnly");
  if (opts.sameSite) segs.push(`SameSite=${opts.sameSite}`);
  if (opts.secure) segs.push("Secure");
  if (opts.maxAge !== undefined) segs.push(`Max-Age=${Math.floor(opts.maxAge)}`);
  return segs.join("; ");
}

export function sanitizeFilename(name: string): string {
  return name.replace(/["\r\n\\]/g, "_");
}

export async function readJSONBody<T>(request: Request): Promise<T> {
  try {
    return (await request.json()) as T;
  } catch {
    throw newError(ErrBadRequest);
  }
}
