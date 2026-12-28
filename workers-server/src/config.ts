// Workers 服务端配置解析与运行时热更新快照（对齐 internal/server/config/config.go）。

import type { Env } from "./env";
import { canonicalServerOrigin } from "./crypto/origin";
import { DefaultTextCacheMaxBytes, type ICEServer, type ServerCapabilities } from "./protocol/types";

export interface TextCacheConfig {
  enabled: boolean;
  max_bytes: number;
  total_quota_bytes: number;
}

export interface RelayConfig {
  enabled: boolean;
  max_file_bytes: number;
  rate_limit_bps: number;
  per_conn_bps: number;
  max_concurrent_sessions: number;
}

export interface RuntimeConfig {
  server: {
    public_url: string;
    gc_interval_ms: number;
  };
  auth: {
    server_token: string;
    auth_rate_limit_per_min: number;
  };
  domain: {
    allow_public_create: boolean;
    whitelist: string[];
    idle_ttl_days: number;
    max_peers_per_domain: number;
  };
  share: {
    tombstone_ttl_days: number;
  };
  text_cache: TextCacheConfig;
  relay: RelayConfig;
  stun: {
    // Cloudflare Workers 无内置 UDP STUN 监听，默认下发外部 STUN
    enabled: false;
    external_ice_servers: ICEServer[];
  };
  admin: {
    enabled: boolean;
    password: string;
    password_hash: string;
    session_ttl_ms: number;
  };
}

const DEFAULT_PUBLIC_ICE_SERVERS: ICEServer[] = [
  { urls: ["stun:stun.cloudflare.com:3478"] },
  { urls: ["stun:stun.chat.bilibili.com:3478"] },
  { urls: ["stun:stun.l.google.com:19302"] },
  { urls: ["stun:stun1.l.google.com:19302"] },
  { urls: ["stun:global.stun.twilio.com:3478"] },
];

function parseBool(raw: string | undefined, fallback: boolean): boolean {
  if (raw === undefined || raw.trim() === "") {
    return fallback;
  }
  switch (raw.trim().toLowerCase()) {
    case "1":
    case "true":
    case "yes":
    case "on":
      return true;
    case "0":
    case "false":
    case "no":
    case "off":
      return false;
    default:
      return fallback;
  }
}

function parseIntOr(raw: string | undefined, fallback: number): number {
  if (raw === undefined || raw.trim() === "") {
    return fallback;
  }
  const n = Number.parseInt(raw.trim(), 10);
  return Number.isFinite(n) ? n : fallback;
}

// 解析 Go 风格时长字符串（如 "60s"、"12h"、"5m30s"、"500ms"）。
export function parseDurationMs(raw: string | undefined, fallbackMs: number): number {
  if (!raw || !raw.trim()) {
    return fallbackMs;
  }
  const s = raw.trim();
  const re = /(\d+)(ms|s|m|h|d)/g;
  let total = 0;
  let matched = 0;
  let m: RegExpExecArray | null;
  while ((m = re.exec(s)) !== null) {
    const val = Number(m[1]);
    matched += m[0].length;
    switch (m[2]) {
      case "ms":
        total += val;
        break;
      case "s":
        total += val * 1000;
        break;
      case "m":
        total += val * 60_000;
        break;
      case "h":
        total += val * 3_600_000;
        break;
      case "d":
        total += val * 86_400_000;
        break;
    }
  }
  if (matched !== s.length || total <= 0) {
    return fallbackMs;
  }
  return total;
}

function parseICEServers(raw: string | undefined): ICEServer[] {
  if (raw === undefined || raw.trim() === "") {
    return DEFAULT_PUBLIC_ICE_SERVERS.map((item) => ({ urls: [...item.urls] }));
  }
  try {
    const parsed = JSON.parse(raw) as unknown;
    if (!Array.isArray(parsed)) {
      return DEFAULT_PUBLIC_ICE_SERVERS.map((item) => ({ urls: [...item.urls] }));
    }
    const out: ICEServer[] = [];
    for (const item of parsed) {
      if (!item || typeof item !== "object") continue;
      const rec = item as Record<string, unknown>;
      if (!Array.isArray(rec.urls)) continue;
      const urls = rec.urls.filter((u): u is string => typeof u === "string" && u.trim().length > 0);
      if (urls.length === 0) continue;
      const entry: ICEServer = { urls };
      if (typeof rec.username === "string" && rec.username) {
        entry.username = rec.username;
      }
      if (typeof rec.credential === "string" && rec.credential) {
        entry.credential = rec.credential;
      }
      out.push(entry);
    }
    return out;
  } catch {
    return DEFAULT_PUBLIC_ICE_SERVERS.map((item) => ({ urls: [...item.urls] }));
  }
}

export function loadConfig(env: Partial<Env>): RuntimeConfig {
  const whitelist = (env.MSHARE_DOMAIN_WHITELIST ?? "")
    .split(",")
    .map((s) => s.trim())
    .filter((s) => s.length > 0);

  return {
    server: {
      public_url: (env.MSHARE_PUBLIC_URL ?? "").trim(),
      gc_interval_ms: parseDurationMs(env.MSHARE_GC_INTERVAL, 60_000),
    },
    auth: {
      server_token: env.MSHARE_SERVER_TOKEN ?? "",
      auth_rate_limit_per_min: parseIntOr(env.MSHARE_AUTH_RATE_LIMIT_PER_MIN, 20),
    },
    domain: {
      allow_public_create: parseBool(env.MSHARE_DOMAIN_ALLOW_PUBLIC_CREATE, true),
      whitelist,
      idle_ttl_days: parseIntOr(env.MSHARE_DOMAIN_IDLE_TTL_DAYS, 7),
      max_peers_per_domain: parseIntOr(env.MSHARE_DOMAIN_MAX_PEERS_PER_DOMAIN, 200),
    },
    share: {
      tombstone_ttl_days: parseIntOr(env.MSHARE_SHARE_TOMBSTONE_TTL_DAYS, 7),
    },
    text_cache: {
      enabled: parseBool(env.MSHARE_TEXT_CACHE_ENABLED, true),
      max_bytes: parseIntOr(env.MSHARE_TEXT_CACHE_MAX_BYTES, DefaultTextCacheMaxBytes),
      total_quota_bytes: parseIntOr(env.MSHARE_TEXT_CACHE_TOTAL_QUOTA_BYTES, 256 * 1024 * 1024),
    },
    relay: {
      enabled: parseBool(env.MSHARE_RELAY_ENABLED, false),
      max_file_bytes: parseIntOr(env.MSHARE_RELAY_MAX_FILE_BYTES, 50 * 1024 * 1024),
      rate_limit_bps: parseIntOr(env.MSHARE_RELAY_RATE_LIMIT_BPS, 50 * 1024 * 1024),
      per_conn_bps: parseIntOr(env.MSHARE_RELAY_PER_CONN_BPS, 10 * 1024 * 1024),
      max_concurrent_sessions: parseIntOr(env.MSHARE_RELAY_MAX_CONCURRENT_SESSIONS, 32),
    },
    stun: {
      enabled: false,
      external_ice_servers: parseICEServers(env.MSHARE_ICE_SERVERS_JSON),
    },
    admin: {
      enabled: parseBool(env.MSHARE_ADMIN_ENABLED, false),
      password: env.MSHARE_ADMIN_PASSWORD ?? "",
      password_hash: (env.MSHARE_ADMIN_PASSWORD_HASH ?? "").trim(),
      session_ttl_ms: parseDurationMs(env.MSHARE_ADMIN_SESSION_TTL, 12 * 3_600_000),
    },
  };
}

export function isAdminEnabled(cfg: RuntimeConfig): boolean {
  return cfg.admin.enabled && (cfg.admin.password_hash.length > 0 || cfg.admin.password.length > 0);
}

export function isDomainAllowed(cfg: RuntimeConfig, domainName: string, exists: boolean): boolean {
  if (cfg.domain.whitelist.length > 0 && !cfg.domain.whitelist.includes(domainName)) {
    return false;
  }
  if (!exists && !cfg.domain.allow_public_create) {
    return false;
  }
  return true;
}

// 获取边缘真实客户端 IP（Cloudflare 自动注入不可伪造的 CF-Connecting-IP）。
export function extractClientIP(request: Request): string {
  const cfIP = request.headers.get("CF-Connecting-IP")?.trim();
  if (cfIP) {
    return cfIP;
  }
  const xff = request.headers.get("X-Forwarded-For");
  if (xff) {
    const first = xff.split(",")[0]?.trim();
    if (first) {
      return first;
    }
  }
  return "127.0.0.1";
}

export function resolveCanonicalOrigin(cfg: RuntimeConfig, request?: Request): string {
  if (cfg.server.public_url) {
    try {
      return canonicalServerOrigin(cfg.server.public_url);
    } catch {
      // 回退至请求来源
    }
  }
  if (request) {
    try {
      return canonicalServerOrigin(request.url);
    } catch {
      // 忽略异常回退默认值
    }
  }
  return "http://127.0.0.1:8787";
}

export function isSecureRequest(request: Request, cfg: RuntimeConfig): boolean {
  if (cfg.server.public_url.toLowerCase().startsWith("https://")) {
    return true;
  }
  try {
    return new URL(request.url).protocol === "https:";
  } catch {
    return false;
  }
}

export function buildCapabilities(cfg: RuntimeConfig, version: string): ServerCapabilities {
  return {
    server_version: version,
    relay_enabled: cfg.relay.enabled,
    relay_max_file_bytes: cfg.relay.max_file_bytes,
    relay_per_conn_bps: cfg.relay.per_conn_bps,
    text_cache_enabled: cfg.text_cache.enabled,
    text_cache_max_bytes: cfg.text_cache.max_bytes,
    domain_allow_public_create: cfg.domain.allow_public_create,
    ice_servers: cfg.stun.external_ice_servers.map((s) => ({
      urls: [...s.urls],
      ...(s.username ? { username: s.username } : {}),
      ...(s.credential ? { credential: s.credential } : {}),
    })),
  };
}
