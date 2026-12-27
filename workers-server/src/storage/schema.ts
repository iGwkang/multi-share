// 服务端 SQLite Schema（核心 6 表严格对齐 internal/storage/serverdb/schema.go）。
// 额外 _cf_* 内部辅助表用于在 Durable Object 休眠/重启后保持票据、会话、限频与幂等预扣状态不丢失。

export const CORE_SERVER_SCHEMA_STATEMENTS: readonly string[] = [
  `CREATE TABLE IF NOT EXISTS domains (
    name           TEXT PRIMARY KEY,
    has_password   INTEGER NOT NULL DEFAULT 0,
    password_hash  TEXT NOT NULL DEFAULT '',
    created_at     INTEGER NOT NULL,
    last_active_at INTEGER NOT NULL,
    idle_ttl_days  INTEGER NOT NULL DEFAULT 7
  )`,
  `CREATE INDEX IF NOT EXISTS idx_domains_last_active ON domains(last_active_at)`,

  `CREATE TABLE IF NOT EXISTS nodes (
    node_id              TEXT PRIMARY KEY,
    public_key           TEXT NOT NULL UNIQUE,
    nickname             TEXT NOT NULL DEFAULT '',
    public_profile_token TEXT NOT NULL UNIQUE,
    last_seen_at         INTEGER NOT NULL,
    created_at           INTEGER NOT NULL
  )`,
  `CREATE INDEX IF NOT EXISTS idx_nodes_last_seen ON nodes(last_seen_at)`,

  `CREATE TABLE IF NOT EXISTS shares (
    share_id               TEXT PRIMARY KEY,
    share_token            TEXT NOT NULL UNIQUE,
    node_id                TEXT NOT NULL REFERENCES nodes(node_id) ON DELETE CASCADE,
    kind                   TEXT NOT NULL CHECK (kind IN ('file', 'multi_file', 'folder', 'text')),
    title                  TEXT NOT NULL DEFAULT '',
    total_size             INTEGER NOT NULL DEFAULT 0,
    file_count             INTEGER NOT NULL DEFAULT 0,
    sha256                 TEXT NOT NULL DEFAULT '',
    manifest_json          TEXT NOT NULL,
    visibility_mode        TEXT NOT NULL CHECK (visibility_mode IN ('all_domains', 'selected_domains', 'link_only')),
    public_profile_visible INTEGER NOT NULL DEFAULT 0,
    e2ee_enabled           INTEGER NOT NULL DEFAULT 0,
    passcode_hash          TEXT NOT NULL DEFAULT '',
    require_domain_auth    INTEGER NOT NULL DEFAULT 0,
    auth_domain_name       TEXT NOT NULL DEFAULT '',
    max_downloads          INTEGER,
    download_count         INTEGER NOT NULL DEFAULT 0,
    text_cached            INTEGER NOT NULL DEFAULT 0,
    status                 TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'expired')),
    created_at             INTEGER NOT NULL,
    updated_at             INTEGER NOT NULL,
    expired_at             INTEGER,
    expires_at             INTEGER
  )`,
  `CREATE INDEX IF NOT EXISTS idx_shares_node_id ON shares(node_id)`,
  `CREATE INDEX IF NOT EXISTS idx_shares_status_expires ON shares(status, expires_at)`,
  `CREATE INDEX IF NOT EXISTS idx_shares_expired_at ON shares(expired_at) WHERE status = 'expired'`,
  `CREATE INDEX IF NOT EXISTS idx_shares_profile ON shares(node_id, status, public_profile_visible, expires_at)`,

  `CREATE TABLE IF NOT EXISTS share_domains (
    share_id    TEXT NOT NULL REFERENCES shares(share_id) ON DELETE CASCADE,
    domain_name TEXT NOT NULL REFERENCES domains(name) ON DELETE CASCADE,
    wrapped_key TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (share_id, domain_name)
  )`,
  `CREATE INDEX IF NOT EXISTS idx_share_domains_domain ON share_domains(domain_name)`,

  `CREATE TABLE IF NOT EXISTS cached_texts (
    share_id     TEXT PRIMARY KEY REFERENCES shares(share_id) ON DELETE CASCADE,
    content_blob BLOB NOT NULL,
    content_size INTEGER NOT NULL,
    mime_type    TEXT NOT NULL DEFAULT 'text/plain; charset=utf-8',
    is_encrypted INTEGER NOT NULL DEFAULT 0,
    expires_at   INTEGER
  )`,
  `CREATE INDEX IF NOT EXISTS idx_cached_texts_expires ON cached_texts(expires_at) WHERE expires_at IS NOT NULL`,

  `CREATE TABLE IF NOT EXISTS server_settings (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at INTEGER NOT NULL
  )`,
];

export const CF_INTERNAL_SCHEMA_STATEMENTS: readonly string[] = [
  `CREATE TABLE IF NOT EXISTS _cf_access_tickets (
    ticket          TEXT PRIMARY KEY,
    share_token     TEXT NOT NULL,
    verified_domain TEXT NOT NULL DEFAULT '',
    expires_at      INTEGER NOT NULL
  )`,
  `CREATE INDEX IF NOT EXISTS idx_cf_tickets_token ON _cf_access_tickets(share_token)`,
  `CREATE INDEX IF NOT EXISTS idx_cf_tickets_expires ON _cf_access_tickets(expires_at)`,

  `CREATE TABLE IF NOT EXISTS _cf_admin_sessions (
    session_id TEXT PRIMARY KEY,
    expires_at INTEGER NOT NULL
  )`,

  `CREATE TABLE IF NOT EXISTS _cf_download_acquisitions (
    transfer_id TEXT PRIMARY KEY,
    share_id    TEXT NOT NULL,
    created_at  INTEGER NOT NULL
  )`,

  `CREATE TABLE IF NOT EXISTS _cf_rate_limits (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    ip TEXT NOT NULL,
    ts INTEGER NOT NULL
  )`,
  `CREATE INDEX IF NOT EXISTS idx_cf_rate_limits_ip_ts ON _cf_rate_limits(ip, ts)`,

  `CREATE TABLE IF NOT EXISTS _cf_relay_sessions (
    session_id        TEXT PRIMARY KEY,
    share_id          TEXT NOT NULL,
    share_token       TEXT NOT NULL,
    publisher_node_id TEXT NOT NULL,
    mode              TEXT NOT NULL,
    publisher_ticket  TEXT NOT NULL,
    receiver_ticket   TEXT NOT NULL,
    pub_joined        INTEGER NOT NULL DEFAULT 0,
    recv_joined       INTEGER NOT NULL DEFAULT 0,
    created_at        INTEGER NOT NULL,
    expires_at        INTEGER NOT NULL
  )`,
];

export const ALL_SCHEMA_STATEMENTS: readonly string[] = [
  ...CORE_SERVER_SCHEMA_STATEMENTS,
  ...CF_INTERNAL_SCHEMA_STATEMENTS,
];
