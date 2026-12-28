// Cloudflare Workers 运行时环境变量与绑定声明。
export interface Env {
  ASSETS: Fetcher;
  MSHARE_HUB: DurableObjectNamespace;

  // 可选：指定全局 Hub Durable Object 实例名称，默认 "global"
  MSHARE_HUB_NAME?: string;

  // 服务端配置（对齐 internal/server/config/config.go 与 MSHARE_* 环境变量）
  MSHARE_PUBLIC_URL?: string;
  MSHARE_GC_INTERVAL?: string;
  MSHARE_SERVER_TOKEN?: string;
  MSHARE_AUTH_RATE_LIMIT_PER_MIN?: string;

  MSHARE_DOMAIN_ALLOW_PUBLIC_CREATE?: string;
  MSHARE_DOMAIN_WHITELIST?: string;
  MSHARE_DOMAIN_IDLE_TTL_DAYS?: string;
  MSHARE_DOMAIN_MAX_PEERS_PER_DOMAIN?: string;

  MSHARE_SHARE_TOMBSTONE_TTL_DAYS?: string;

  MSHARE_TEXT_CACHE_ENABLED?: string;
  MSHARE_TEXT_CACHE_MAX_BYTES?: string;
  MSHARE_TEXT_CACHE_TOTAL_QUOTA_BYTES?: string;

  MSHARE_RELAY_ENABLED?: string;
  MSHARE_RELAY_MAX_FILE_BYTES?: string;
  MSHARE_RELAY_RATE_LIMIT_BPS?: string;
  MSHARE_RELAY_PER_CONN_BPS?: string;
  MSHARE_RELAY_MAX_CONCURRENT_SESSIONS?: string;

  MSHARE_ADMIN_ENABLED?: string;
  MSHARE_ADMIN_PASSWORD?: string;
  MSHARE_ADMIN_PASSWORD_HASH?: string;
  MSHARE_ADMIN_SESSION_TTL?: string;

  // JSON 格式 ICEServer[]，默认使用内置 5 组公开 STUN（对齐 Go 服务端 DefaultPublicICEServers）
  MSHARE_ICE_SERVERS_JSON?: string;
}
