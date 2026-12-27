// 默认关闭的轻量管理后台 REST API（严格对齐 internal/server/admin/admin.go）。

import { extractClientIP, isAdminEnabled, isSecureRequest, type RuntimeConfig } from "../config";
import { randomToken } from "../crypto/encoding";
import { verifyAdminPassword } from "../crypto/password";
import { ErrRateLimited, ErrUnauthorized, newError } from "../protocol/errors";
import type { ServerDB } from "../storage/db";
import { errorResponse, jsonResponse, parseCookies, readJSONBody, serializeCookie, type HubContext } from "./context";

export const ADMIN_COOKIE_NAME = "mshare_admin_session";

// 启动时将 server_settings 中的热更新配置覆写到运行时配置（对齐 admin.ApplyPersistedSettings）。
export function applyPersistedSettings(db: ServerDB, cfg: RuntimeConfig): void {
  const parseInto = <T>(key: string, apply: (v: T) => void): void => {
    const raw = db.getSetting(key);
    if (raw === null) return;
    try {
      apply(JSON.parse(raw) as T);
    } catch {
      // 忽略损坏配置项
    }
  };

  parseInto<boolean>("relay.enabled", (v) => {
    if (typeof v === "boolean") cfg.relay.enabled = v;
  });
  parseInto<number>("relay.max_file_bytes", (v) => {
    if (typeof v === "number" && v >= 0) cfg.relay.max_file_bytes = v;
  });
  parseInto<number>("relay.rate_limit_bps", (v) => {
    if (typeof v === "number" && v >= 0) cfg.relay.rate_limit_bps = v;
  });
  parseInto<number>("relay.per_conn_bps", (v) => {
    if (typeof v === "number" && v >= 0) cfg.relay.per_conn_bps = v;
  });
  parseInto<number>("relay.max_concurrent_sessions", (v) => {
    if (typeof v === "number" && v >= 0) cfg.relay.max_concurrent_sessions = v;
  });

  parseInto<boolean>("text_cache.enabled", (v) => {
    if (typeof v === "boolean") cfg.text_cache.enabled = v;
  });
  parseInto<number>("text_cache.max_bytes", (v) => {
    if (typeof v === "number" && v >= 0) cfg.text_cache.max_bytes = v;
  });
  parseInto<number>("text_cache.total_quota_bytes", (v) => {
    if (typeof v === "number" && v >= 0) cfg.text_cache.total_quota_bytes = v;
  });
}

function requireAdminAuth(hub: HubContext, request: Request): Response | null {
  const cookies = parseCookies(request);
  const sid = cookies[ADMIN_COOKIE_NAME] ?? "";
  if (!sid || !hub.db.validateAdminSession(sid, hub.now())) {
    return errorResponse(newError(ErrUnauthorized));
  }
  return null;
}

export async function handleAdminRoute(
  hub: HubContext,
  request: Request,
  pathname: string,
): Promise<Response | null> {
  if (!pathname.startsWith("/api/v1/admin/")) {
    return null;
  }
  // 未启用时完全不挂载，返回 404
  if (!isAdminEnabled(hub.cfg)) {
    return new Response("Not Found", { status: 404 });
  }

  const method = request.method.toUpperCase();

  if (method === "POST" && pathname === "/api/v1/admin/login") {
    return handleAdminLogin(hub, request);
  }

  if (method === "POST" && pathname === "/api/v1/admin/logout") {
    const authErr = requireAdminAuth(hub, request);
    if (authErr) return authErr;
    return handleAdminLogout(hub, request);
  }

  if (method === "GET" && pathname === "/api/v1/admin/overview") {
    const authErr = requireAdminAuth(hub, request);
    if (authErr) return authErr;
    return handleAdminOverview(hub);
  }

  if (method === "GET" && pathname === "/api/v1/admin/nodes") {
    const authErr = requireAdminAuth(hub, request);
    if (authErr) return authErr;
    return jsonResponse(200, { nodes: hub.onlineNodes() });
  }

  if (method === "GET" && pathname === "/api/v1/admin/domains") {
    const authErr = requireAdminAuth(hub, request);
    if (authErr) return authErr;
    return handleAdminDomains(hub);
  }

  if (method === "PATCH" && pathname === "/api/v1/admin/relay") {
    const authErr = requireAdminAuth(hub, request);
    if (authErr) return authErr;
    return handlePatchRelay(hub, request);
  }

  if (method === "PATCH" && pathname === "/api/v1/admin/text-cache") {
    const authErr = requireAdminAuth(hub, request);
    if (authErr) return authErr;
    return handlePatchTextCache(hub, request);
  }

  return new Response("Not Found", { status: 404 });
}

async function handleAdminLogin(hub: HubContext, request: Request): Promise<Response> {
  const now = hub.now();
  const ip = extractClientIP(request);
  if (!hub.db.allowRateLimit(ip, hub.cfg.auth.auth_rate_limit_per_min, now)) {
    return errorResponse(newError(ErrRateLimited));
  }
  const req = await readJSONBody<{ password?: string }>(request);
  const ok = await verifyAdminPassword(req.password ?? "", hub.cfg.admin.password, hub.cfg.admin.password_hash);
  if (!ok) {
    return errorResponse(newError(ErrUnauthorized, "管理后台口令错误"));
  }
  const sid = randomToken(32);
  const ttlMs = hub.cfg.admin.session_ttl_ms;
  hub.db.createAdminSession(sid, now + ttlMs);
  void hub.scheduleGCAlarm();

  const cookie = serializeCookie(ADMIN_COOKIE_NAME, sid, {
    path: "/",
    httpOnly: true,
    sameSite: "Strict",
    secure: isSecureRequest(request, hub.cfg),
    maxAge: Math.floor(ttlMs / 1000),
  });
  return jsonResponse(200, { ok: true }, { "Set-Cookie": cookie });
}

function handleAdminLogout(hub: HubContext, request: Request): Response {
  const sid = parseCookies(request)[ADMIN_COOKIE_NAME] ?? "";
  if (sid) {
    hub.db.deleteAdminSession(sid);
  }
  const cookie = serializeCookie(ADMIN_COOKIE_NAME, "", {
    path: "/",
    httpOnly: true,
    sameSite: "Strict",
    maxAge: 0,
  });
  return jsonResponse(200, { ok: true }, { "Set-Cookie": cookie });
}

function handleAdminOverview(hub: HubContext): Response {
  return jsonResponse(200, {
    online_nodes: hub.onlineNodes().length,
    db: hub.db.getStats(),
    relay: { ...hub.cfg.relay },
    relay_stats: hub.relay.stats(),
    text_cache: { ...hub.cfg.text_cache },
    stun_enabled: hub.cfg.stun.enabled,
    domain_allow_public_create: hub.cfg.domain.allow_public_create,
  });
}

function handleAdminDomains(hub: HubContext): Response {
  const list = hub.db.listDomains().map((d) => ({
    name: d.name,
    has_password: d.has_password,
    online_peers: hub.domainOnlineCount(d.name),
    created_at: d.created_at,
    last_active_at: d.last_active_at,
    idle_ttl_days: d.idle_ttl_days,
  }));
  return jsonResponse(200, { domains: list });
}

async function handlePatchRelay(hub: HubContext, request: Request): Promise<Response> {
  const req = await readJSONBody<{
    enabled?: boolean;
    max_file_bytes?: number;
    rate_limit_bps?: number;
    per_conn_bps?: number;
    max_concurrent_sessions?: number;
  }>(request);

  const now = hub.now();
  const rc = hub.cfg.relay;
  if (typeof req.enabled === "boolean") {
    rc.enabled = req.enabled;
    hub.db.setSetting("relay.enabled", JSON.stringify(rc.enabled), now);
  }
  if (typeof req.max_file_bytes === "number" && req.max_file_bytes >= 0) {
    rc.max_file_bytes = req.max_file_bytes;
    hub.db.setSetting("relay.max_file_bytes", JSON.stringify(rc.max_file_bytes), now);
  }
  if (typeof req.rate_limit_bps === "number" && req.rate_limit_bps >= 0) {
    rc.rate_limit_bps = req.rate_limit_bps;
    hub.db.setSetting("relay.rate_limit_bps", JSON.stringify(rc.rate_limit_bps), now);
  }
  if (typeof req.per_conn_bps === "number" && req.per_conn_bps >= 0) {
    rc.per_conn_bps = req.per_conn_bps;
    hub.db.setSetting("relay.per_conn_bps", JSON.stringify(rc.per_conn_bps), now);
  }
  if (typeof req.max_concurrent_sessions === "number" && req.max_concurrent_sessions >= 0) {
    rc.max_concurrent_sessions = req.max_concurrent_sessions;
    hub.db.setSetting("relay.max_concurrent_sessions", JSON.stringify(rc.max_concurrent_sessions), now);
  }

  hub.broadcastCapabilities();
  return jsonResponse(200, { ok: true, relay: { ...rc } });
}

async function handlePatchTextCache(hub: HubContext, request: Request): Promise<Response> {
  const req = await readJSONBody<{
    enabled?: boolean;
    max_bytes?: number;
    total_quota_bytes?: number;
  }>(request);

  const now = hub.now();
  const tc = hub.cfg.text_cache;
  if (typeof req.enabled === "boolean") {
    tc.enabled = req.enabled;
    hub.db.setSetting("text_cache.enabled", JSON.stringify(tc.enabled), now);
  }
  if (typeof req.max_bytes === "number" && req.max_bytes >= 0) {
    tc.max_bytes = req.max_bytes;
    hub.db.setSetting("text_cache.max_bytes", JSON.stringify(tc.max_bytes), now);
  }
  if (typeof req.total_quota_bytes === "number" && req.total_quota_bytes >= 0) {
    tc.total_quota_bytes = req.total_quota_bytes;
    hub.db.setSetting("text_cache.total_quota_bytes", JSON.stringify(tc.total_quota_bytes), now);
  }

  hub.broadcastCapabilities();
  return jsonResponse(200, { ok: true, text_cache: { ...tc } });
}
