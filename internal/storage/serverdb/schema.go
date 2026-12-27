package serverdb

// ServerSchemaSQL 严格对齐 docs/architecture.md 第 6.2 节服务端 SQLite DDL。
const ServerSchemaSQL = `
CREATE TABLE IF NOT EXISTS domains (
    name           TEXT PRIMARY KEY,
    has_password   INTEGER NOT NULL DEFAULT 0,
    password_hash  TEXT NOT NULL DEFAULT '',
    created_at     INTEGER NOT NULL,
    last_active_at INTEGER NOT NULL,
    idle_ttl_days  INTEGER NOT NULL DEFAULT 30
);

CREATE INDEX IF NOT EXISTS idx_domains_last_active ON domains(last_active_at);

CREATE TABLE IF NOT EXISTS nodes (
    node_id              TEXT PRIMARY KEY,
    public_key           TEXT NOT NULL UNIQUE,
    nickname             TEXT NOT NULL DEFAULT '',
    public_profile_token TEXT NOT NULL UNIQUE,
    last_seen_at         INTEGER NOT NULL,
    created_at           INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_nodes_last_seen ON nodes(last_seen_at);

CREATE TABLE IF NOT EXISTS shares (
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
);

CREATE INDEX IF NOT EXISTS idx_shares_node_id ON shares(node_id);
CREATE INDEX IF NOT EXISTS idx_shares_status_expires ON shares(status, expires_at);
CREATE INDEX IF NOT EXISTS idx_shares_expired_at ON shares(expired_at) WHERE status = 'expired';
CREATE INDEX IF NOT EXISTS idx_shares_profile ON shares(node_id, status, public_profile_visible, expires_at);

CREATE TABLE IF NOT EXISTS share_domains (
    share_id    TEXT NOT NULL REFERENCES shares(share_id) ON DELETE CASCADE,
    domain_name TEXT NOT NULL REFERENCES domains(name) ON DELETE CASCADE,
    wrapped_key TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (share_id, domain_name)
);

CREATE INDEX IF NOT EXISTS idx_share_domains_domain ON share_domains(domain_name);

CREATE TABLE IF NOT EXISTS cached_texts (
    share_id     TEXT PRIMARY KEY REFERENCES shares(share_id) ON DELETE CASCADE,
    content_blob BLOB NOT NULL,
    content_size INTEGER NOT NULL,
    mime_type    TEXT NOT NULL DEFAULT 'text/plain; charset=utf-8',
    is_encrypted INTEGER NOT NULL DEFAULT 0,
    expires_at   INTEGER
);

CREATE INDEX IF NOT EXISTS idx_cached_texts_expires ON cached_texts(expires_at) WHERE expires_at IS NOT NULL;

CREATE TABLE IF NOT EXISTS server_settings (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at INTEGER NOT NULL
);
`
