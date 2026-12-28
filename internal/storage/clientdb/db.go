package clientdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	_ "modernc.org/sqlite"
)

// ClientSchemaSQL 严格对齐 docs/architecture.md 第 6.3 节客户端 SQLite DDL。
const ClientSchemaSQL = `
CREATE TABLE IF NOT EXISTS node_identity (
    id                   INTEGER PRIMARY KEY CHECK (id = 1),
    node_id              TEXT NOT NULL UNIQUE,
    public_key           TEXT NOT NULL,
    private_key_enc      BLOB NOT NULL,
    nickname             TEXT NOT NULL,
    public_profile_token TEXT NOT NULL,
    created_at           INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS servers (
    server_id          TEXT PRIMARY KEY,
    name               TEXT NOT NULL,
    base_url           TEXT NOT NULL UNIQUE,
    server_token_enc   BLOB,
    enabled            INTEGER NOT NULL DEFAULT 1,
    capabilities_json  TEXT NOT NULL DEFAULT '{}',
    last_connected_at  INTEGER,
    created_at         INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS joined_domains (
    server_id         TEXT NOT NULL REFERENCES servers(server_id) ON DELETE CASCADE,
    domain_name       TEXT NOT NULL,
    has_password      INTEGER NOT NULL DEFAULT 0,
    auth_key_enc      BLOB,
    e2ee_key_enc      BLOB,
    auto_join         INTEGER NOT NULL DEFAULT 1,
    last_joined_at    INTEGER,
    PRIMARY KEY (server_id, domain_name)
);

CREATE TABLE IF NOT EXISTS local_shares (
    share_id               TEXT PRIMARY KEY,
    kind                   TEXT NOT NULL CHECK (kind IN ('file', 'multi_file', 'folder', 'text')),
    title                  TEXT NOT NULL,
    source_paths_json      TEXT NOT NULL DEFAULT '[]',
    text_content           TEXT,
    total_size             INTEGER NOT NULL DEFAULT 0,
    file_count             INTEGER NOT NULL DEFAULT 0,
    sha256                 TEXT NOT NULL DEFAULT '',
    manifest_json          TEXT NOT NULL,
    visibility_mode        TEXT NOT NULL CHECK (visibility_mode IN ('all_domains', 'selected_domains', 'link_only')),
    public_profile_visible INTEGER NOT NULL DEFAULT 0,
    e2ee_enabled           INTEGER NOT NULL DEFAULT 0,
    e2ee_key_enc           BLOB,
    passcode_enc           BLOB,
    require_domain_auth    INTEGER NOT NULL DEFAULT 0,
    auth_domain_name       TEXT NOT NULL DEFAULT '',
    max_downloads          INTEGER,
    ttl_preset             TEXT NOT NULL CHECK (ttl_preset IN ('1d', '3d', '7d', '30d', 'never', 'custom')),
    status                 TEXT NOT NULL CHECK (status IN ('active', 'expired', 'source_missing', 'source_modified')),
    created_at             INTEGER NOT NULL,
    updated_at             INTEGER NOT NULL,
    expires_at             INTEGER
);

CREATE INDEX IF NOT EXISTS idx_local_shares_status ON local_shares(status, expires_at);

CREATE TABLE IF NOT EXISTS local_share_targets (
    share_id       TEXT NOT NULL REFERENCES local_shares(share_id) ON DELETE CASCADE,
    server_id      TEXT NOT NULL REFERENCES servers(server_id) ON DELETE CASCADE,
    domain_name    TEXT NOT NULL DEFAULT '',
    share_token    TEXT NOT NULL DEFAULT '',
    share_base_url TEXT NOT NULL DEFAULT '',
    share_url      TEXT NOT NULL DEFAULT '',
    sync_state     TEXT NOT NULL CHECK (sync_state IN ('pending', 'synced', 'expired', 'error')),
    last_error     TEXT NOT NULL DEFAULT '',
    updated_at     INTEGER NOT NULL,
    PRIMARY KEY (share_id, server_id, domain_name)
);

CREATE TABLE IF NOT EXISTS transfer_tasks (
    task_id            TEXT PRIMARY KEY,
    direction          TEXT NOT NULL CHECK (direction IN ('download', 'upload')),
    share_id           TEXT NOT NULL,
    share_url          TEXT NOT NULL DEFAULT '',
    source_server_id   TEXT,
    peer_node_id       TEXT NOT NULL DEFAULT '',
    title              TEXT NOT NULL,
    save_path          TEXT NOT NULL DEFAULT '',
    total_bytes        INTEGER NOT NULL DEFAULT 0,
    transferred_bytes  INTEGER NOT NULL DEFAULT 0,
    chunk_size         INTEGER NOT NULL DEFAULT 65536,
    bitmap_blob        BLOB,
    transport_mode     TEXT NOT NULL DEFAULT '',
    status             TEXT NOT NULL CHECK (status IN ('queued', 'connecting', 'running', 'paused', 'completed', 'failed', 'cancelled')),
    error_code         TEXT NOT NULL DEFAULT '',
    error_message      TEXT NOT NULL DEFAULT '',
    created_at         INTEGER NOT NULL,
    updated_at         INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_transfer_tasks_status ON transfer_tasks(status, updated_at);
`

// DB 封装客户端本地 SQLite 仓储（GUI 与 CLI 各自独立库）。
type DB struct {
	sqlDB *sql.DB
	mu    sync.Mutex
}

// Open 打开并初始化客户端 SQLite 数据库。
func Open(dbPath string) (*DB, error) {
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
			return nil, err
		}
	}
	dsn := dbPath
	if dbPath != ":memory:" {
		dsn = dbPath + "?_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&_pragma=busy_timeout(5000)"
	}
	sqldb, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	sqldb.SetMaxOpenConns(1)
	if dbPath == ":memory:" {
		if _, err := sqldb.Exec("PRAGMA foreign_keys = ON;"); err != nil {
			_ = sqldb.Close()
			return nil, err
		}
	}
	if _, err := sqldb.Exec(ClientSchemaSQL); err != nil {
		_ = sqldb.Close()
		return nil, fmt.Errorf("初始化客户端数据库失败: %w", err)
	}
	return &DB{sqlDB: sqldb}, nil
}

func (d *DB) Close() error {
	return d.sqlDB.Close()
}

type IdentityRecord struct {
	NodeID             string `json:"node_id"`
	PublicKey          string `json:"public_key"`
	PrivateKeyEnc      []byte `json:"-"`
	Nickname           string `json:"nickname"`
	PublicProfileToken string `json:"public_profile_token"`
	CreatedAt          int64  `json:"created_at"`
}

type ServerRecord struct {
	ServerID         string `json:"server_id"`
	Name             string `json:"name"`
	BaseURL          string `json:"base_url"`
	ServerTokenEnc   []byte `json:"-"`
	Enabled          bool   `json:"enabled"`
	CapabilitiesJSON string `json:"capabilities_json"`
	LastConnectedAt  *int64 `json:"last_connected_at,omitempty"`
	CreatedAt        int64  `json:"created_at"`
}

type JoinedDomainRecord struct {
	ServerID     string `json:"server_id"`
	DomainName   string `json:"domain_name"`
	HasPassword  bool   `json:"has_password"`
	AuthKeyEnc   []byte `json:"-"`
	E2EEKeyEnc   []byte `json:"-"`
	AutoJoin     bool   `json:"auto_join"`
	LastJoinedAt *int64 `json:"last_joined_at,omitempty"`
}

type LocalShareRecord struct {
	ShareID              string              `json:"share_id"`
	Kind                 string              `json:"kind"`
	Title                string              `json:"title"`
	SourcePathsJSON      string              `json:"source_paths_json"`
	TextContent          *string             `json:"text_content,omitempty"`
	TotalSize            int64               `json:"total_size"`
	FileCount            int                 `json:"file_count"`
	SHA256               string              `json:"sha256"`
	ManifestJSON         string              `json:"manifest_json"`
	VisibilityMode       string              `json:"visibility_mode"`
	PublicProfileVisible bool                `json:"public_profile_visible"`
	E2EEEnabled          bool                `json:"e2ee_enabled"`
	E2EEKeyEnc           []byte              `json:"-"`
	PasscodeEnc          []byte              `json:"-"`
	HasPasscode          bool                `json:"has_passcode"`
	RequireDomainAuth    bool                `json:"require_domain_auth"`
	AuthDomainName       string              `json:"auth_domain_name"`
	MaxDownloads         *int                `json:"max_downloads,omitempty"`
	TTLPreset            string              `json:"ttl_preset"`
	Status               string              `json:"status"`
	CreatedAt            int64               `json:"created_at"`
	UpdatedAt            int64               `json:"updated_at"`
	ExpiresAt            *int64              `json:"expires_at,omitempty"`
	Targets              []ShareTargetRecord `json:"targets,omitempty"`
}

type ShareTargetRecord struct {
	ShareID      string `json:"share_id"`
	ServerID     string `json:"server_id"`
	DomainName   string `json:"domain_name"`
	ShareToken   string `json:"share_token"`
	ShareBaseURL string `json:"share_base_url"`
	ShareURL     string `json:"share_url"`
	SyncState    string `json:"sync_state"`
	LastError    string `json:"last_error"`
	UpdatedAt    int64  `json:"updated_at"`
}

type TransferTaskRecord struct {
	TaskID           string `json:"task_id"`
	Direction        string `json:"direction"`
	ShareID          string `json:"share_id"`
	ShareURL         string `json:"share_url"`
	SourceServerID   string `json:"source_server_id,omitempty"`
	PeerNodeID       string `json:"peer_node_id,omitempty"`
	Title            string `json:"title"`
	SavePath         string `json:"save_path"`
	TotalBytes       int64  `json:"total_bytes"`
	TransferredBytes int64  `json:"transferred_bytes"`
	SpeedBps         int64  `json:"speed_bps,omitempty"`
	ChunkSize        int    `json:"chunk_size"`
	BitmapBlob       []byte `json:"-"`
	TransportMode    string `json:"transport_mode"`
	Status           string `json:"status"`
	HasPartFile      bool   `json:"has_part_file"`
	ErrorCode        string `json:"error_code"`
	ErrorMessage     string `json:"error_message"`
	CreatedAt        int64  `json:"created_at"`
	UpdatedAt        int64  `json:"updated_at"`
}

// GetIdentity / SaveIdentity
func (d *DB) GetIdentity(ctx context.Context) (*IdentityRecord, error) {
	var r IdentityRecord
	err := d.sqlDB.QueryRowContext(ctx, `
		SELECT node_id, public_key, private_key_enc, nickname, public_profile_token, created_at
		FROM node_identity WHERE id = 1`).
		Scan(&r.NodeID, &r.PublicKey, &r.PrivateKeyEnc, &r.Nickname, &r.PublicProfileToken, &r.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &r, err
}

func (d *DB) SaveIdentity(ctx context.Context, r *IdentityRecord) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sqlDB.ExecContext(ctx, `
		INSERT INTO node_identity(id, node_id, public_key, private_key_enc, nickname, public_profile_token, created_at)
		VALUES (1, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET nickname = excluded.nickname, public_profile_token = excluded.public_profile_token`,
		r.NodeID, r.PublicKey, r.PrivateKeyEnc, r.Nickname, r.PublicProfileToken, r.CreatedAt)
	return err
}

// Servers CRUD
func (d *DB) SaveServer(ctx context.Context, s *ServerRecord) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	caps := s.CapabilitiesJSON
	if caps == "" {
		caps = "{}"
	}
	_, err := d.sqlDB.ExecContext(ctx, `
		INSERT INTO servers(server_id, name, base_url, server_token_enc, enabled, capabilities_json, last_connected_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(server_id) DO UPDATE SET
			name = excluded.name, base_url = excluded.base_url, server_token_enc = excluded.server_token_enc,
			enabled = excluded.enabled, capabilities_json = excluded.capabilities_json, last_connected_at = excluded.last_connected_at`,
		s.ServerID, s.Name, s.BaseURL, s.ServerTokenEnc, b2i(s.Enabled), caps, nullI64(s.LastConnectedAt), s.CreatedAt)
	return err
}

func (d *DB) UpdateServerStatus(ctx context.Context, serverID, capsJSON string, lastConnMs int64) error {
	_, err := d.sqlDB.ExecContext(ctx, `UPDATE servers SET capabilities_json = ?, last_connected_at = ? WHERE server_id = ?`, capsJSON, lastConnMs, serverID)
	return err
}

func (d *DB) ListServers(ctx context.Context) ([]ServerRecord, error) {
	rows, err := d.sqlDB.QueryContext(ctx, `
		SELECT server_id, name, base_url, server_token_enc, enabled, capabilities_json, last_connected_at, created_at
		FROM servers ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []ServerRecord
	for rows.Next() {
		var r ServerRecord
		var en int
		var lc sql.NullInt64
		if err := rows.Scan(&r.ServerID, &r.Name, &r.BaseURL, &r.ServerTokenEnc, &en, &r.CapabilitiesJSON, &lc, &r.CreatedAt); err != nil {
			return nil, err
		}
		r.Enabled = en == 1
		if lc.Valid {
			v := lc.Int64
			r.LastConnectedAt = &v
		}
		list = append(list, r)
	}
	return list, rows.Err()
}

func (d *DB) DeleteServer(ctx context.Context, idOrName string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sqlDB.ExecContext(ctx, `DELETE FROM servers WHERE server_id = ? OR name = ?`, idOrName, idOrName)
	return err
}

// JoinedDomains CRUD
func (d *DB) SaveJoinedDomain(ctx context.Context, j *JoinedDomainRecord) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sqlDB.ExecContext(ctx, `
		INSERT INTO joined_domains(server_id, domain_name, has_password, auth_key_enc, e2ee_key_enc, auto_join, last_joined_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(server_id, domain_name) DO UPDATE SET
			has_password = excluded.has_password, auth_key_enc = excluded.auth_key_enc,
			e2ee_key_enc = excluded.e2ee_key_enc, auto_join = excluded.auto_join, last_joined_at = excluded.last_joined_at`,
		j.ServerID, j.DomainName, b2i(j.HasPassword), j.AuthKeyEnc, j.E2EEKeyEnc, b2i(j.AutoJoin), nullI64(j.LastJoinedAt))
	return err
}

func (d *DB) ListJoinedDomains(ctx context.Context, serverID string) ([]JoinedDomainRecord, error) {
	query := `SELECT server_id, domain_name, has_password, auth_key_enc, e2ee_key_enc, auto_join, last_joined_at FROM joined_domains`
	var args []any
	if serverID != "" {
		query += ` WHERE server_id = ?`
		args = append(args, serverID)
	}
	query += ` ORDER BY server_id, domain_name`
	rows, err := d.sqlDB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []JoinedDomainRecord
	for rows.Next() {
		var r JoinedDomainRecord
		var hp, aj int
		var lj sql.NullInt64
		if err := rows.Scan(&r.ServerID, &r.DomainName, &hp, &r.AuthKeyEnc, &r.E2EEKeyEnc, &aj, &lj); err != nil {
			return nil, err
		}
		r.HasPassword = hp == 1
		r.AutoJoin = aj == 1
		if lj.Valid {
			v := lj.Int64
			r.LastJoinedAt = &v
		}
		list = append(list, r)
	}
	return list, rows.Err()
}

func (d *DB) DeleteJoinedDomain(ctx context.Context, serverID, domainName string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sqlDB.ExecContext(ctx, `DELETE FROM joined_domains WHERE server_id = ? AND domain_name = ?`, serverID, domainName)
	return err
}

// LocalShares CRUD
func (d *DB) SaveLocalShare(ctx context.Context, s *LocalShareRecord) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	var tc sql.NullString
	if s.TextContent != nil {
		tc = sql.NullString{String: *s.TextContent, Valid: true}
	}
	_, err := d.sqlDB.ExecContext(ctx, `
		INSERT INTO local_shares(
			share_id, kind, title, source_paths_json, text_content, total_size, file_count, sha256,
			manifest_json, visibility_mode, public_profile_visible, e2ee_enabled, e2ee_key_enc,
			passcode_enc, require_domain_auth, auth_domain_name, max_downloads, ttl_preset,
			status, created_at, updated_at, expires_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(share_id) DO UPDATE SET
			title = excluded.title, source_paths_json = excluded.source_paths_json,
			text_content = excluded.text_content, visibility_mode = excluded.visibility_mode,
			public_profile_visible = excluded.public_profile_visible, passcode_enc = excluded.passcode_enc,
			require_domain_auth = excluded.require_domain_auth, auth_domain_name = excluded.auth_domain_name,
			max_downloads = excluded.max_downloads, ttl_preset = excluded.ttl_preset,
			status = excluded.status, updated_at = excluded.updated_at, expires_at = excluded.expires_at`,
		s.ShareID, s.Kind, s.Title, s.SourcePathsJSON, tc, s.TotalSize, s.FileCount, s.SHA256,
		s.ManifestJSON, s.VisibilityMode, b2i(s.PublicProfileVisible), b2i(s.E2EEEnabled), s.E2EEKeyEnc,
		s.PasscodeEnc, b2i(s.RequireDomainAuth), s.AuthDomainName, nullInt(s.MaxDownloads), s.TTLPreset,
		s.Status, s.CreatedAt, s.UpdatedAt, nullI64(s.ExpiresAt))
	return err
}

func (d *DB) GetLocalShare(ctx context.Context, shareID string) (*LocalShareRecord, error) {
	rows, err := d.queryLocalShares(ctx, `WHERE share_id = ?`, shareID)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

func (d *DB) ListLocalShares(ctx context.Context, statusFilter string) ([]LocalShareRecord, error) {
	if statusFilter != "" && statusFilter != "all" {
		return d.queryLocalShares(ctx, `WHERE status = ? ORDER BY created_at DESC`, statusFilter)
	}
	return d.queryLocalShares(ctx, `ORDER BY created_at DESC`)
}

func (d *DB) queryLocalShares(ctx context.Context, clause string, args ...any) ([]LocalShareRecord, error) {
	rows, err := d.sqlDB.QueryContext(ctx, `
		SELECT share_id, kind, title, source_paths_json, text_content, total_size, file_count, sha256,
		       manifest_json, visibility_mode, public_profile_visible, e2ee_enabled, e2ee_key_enc,
		       passcode_enc, require_domain_auth, auth_domain_name, max_downloads, ttl_preset,
		       status, created_at, updated_at, expires_at
		FROM local_shares `+clause, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []LocalShareRecord
	for rows.Next() {
		var r LocalShareRecord
		var tc sql.NullString
		var pv, e2ee, rda int
		var md, exp sql.NullInt64
		if err := rows.Scan(&r.ShareID, &r.Kind, &r.Title, &r.SourcePathsJSON, &tc, &r.TotalSize, &r.FileCount, &r.SHA256,
			&r.ManifestJSON, &r.VisibilityMode, &pv, &e2ee, &r.E2EEKeyEnc,
			&r.PasscodeEnc, &rda, &r.AuthDomainName, &md, &r.TTLPreset,
			&r.Status, &r.CreatedAt, &r.UpdatedAt, &exp); err != nil {
			return nil, err
		}
		if tc.Valid {
			v := tc.String
			r.TextContent = &v
		}
		r.PublicProfileVisible = pv == 1
		r.E2EEEnabled = e2ee == 1
		r.HasPasscode = len(r.PasscodeEnc) > 0
		r.RequireDomainAuth = rda == 1
		if md.Valid {
			v := int(md.Int64)
			r.MaxDownloads = &v
		}
		if exp.Valid {
			v := exp.Int64
			r.ExpiresAt = &v
		}
		list = append(list, r)
	}
	return list, rows.Err()
}

func (d *DB) DeleteLocalShare(ctx context.Context, shareID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sqlDB.ExecContext(ctx, `DELETE FROM local_shares WHERE share_id = ?`, shareID)
	return err
}

func (d *DB) SaveShareTarget(ctx context.Context, t *ShareTargetRecord) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sqlDB.ExecContext(ctx, `
		INSERT INTO local_share_targets(share_id, server_id, domain_name, share_token, share_base_url, share_url, sync_state, last_error, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(share_id, server_id, domain_name) DO UPDATE SET
			share_token = excluded.share_token, share_base_url = excluded.share_base_url,
			share_url = excluded.share_url, sync_state = excluded.sync_state,
			last_error = excluded.last_error, updated_at = excluded.updated_at`,
		t.ShareID, t.ServerID, t.DomainName, t.ShareToken, t.ShareBaseURL, t.ShareURL, t.SyncState, t.LastError, t.UpdatedAt)
	return err
}

func (d *DB) DeleteShareTargetsByServer(ctx context.Context, shareID, serverID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sqlDB.ExecContext(ctx, `DELETE FROM local_share_targets WHERE share_id = ? AND server_id = ?`, shareID, serverID)
	return err
}

func (d *DB) DeleteShareTarget(ctx context.Context, shareID, serverID, domainName string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sqlDB.ExecContext(ctx, `DELETE FROM local_share_targets WHERE share_id = ? AND server_id = ? AND domain_name = ?`, shareID, serverID, domainName)
	return err
}

// ListShareIDsOnlyOnServer 查询仅发布在指定服务端（移除该服务端后将变为 0 目标）的本地分享 ID 列表。
func (d *DB) ListShareIDsOnlyOnServer(ctx context.Context, serverID string) ([]string, error) {
	rows, err := d.sqlDB.QueryContext(ctx, `
		SELECT DISTINCT t1.share_id
		FROM local_share_targets t1
		WHERE t1.server_id = ?
		  AND NOT EXISTS (
			SELECT 1 FROM local_share_targets t2
			WHERE t2.share_id = t1.share_id AND t2.server_id != ?
		  )`, serverID, serverID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (d *DB) ListShareTargets(ctx context.Context, shareID string) ([]ShareTargetRecord, error) {
	rows, err := d.sqlDB.QueryContext(ctx, `
		SELECT share_id, server_id, domain_name, share_token, share_base_url, share_url, sync_state, last_error, updated_at
		FROM local_share_targets WHERE share_id = ? ORDER BY server_id, domain_name`, shareID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []ShareTargetRecord
	for rows.Next() {
		var r ShareTargetRecord
		if err := rows.Scan(&r.ShareID, &r.ServerID, &r.DomainName, &r.ShareToken, &r.ShareBaseURL, &r.ShareURL, &r.SyncState, &r.LastError, &r.UpdatedAt); err != nil {
			return nil, err
		}
		list = append(list, r)
	}
	return list, rows.Err()
}

// TransferTasks CRUD
func (d *DB) SaveTransferTask(ctx context.Context, t *TransferTaskRecord) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	var src sql.NullString
	if t.SourceServerID != "" {
		src = sql.NullString{String: t.SourceServerID, Valid: true}
	}
	_, err := d.sqlDB.ExecContext(ctx, `
		INSERT INTO transfer_tasks(
			task_id, direction, share_id, share_url, source_server_id, peer_node_id, title, save_path,
			total_bytes, transferred_bytes, chunk_size, bitmap_blob, transport_mode, status,
			error_code, error_message, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(task_id) DO UPDATE SET
			transferred_bytes = excluded.transferred_bytes, bitmap_blob = excluded.bitmap_blob,
			transport_mode = excluded.transport_mode, status = excluded.status,
			error_code = excluded.error_code, error_message = excluded.error_message,
			updated_at = excluded.updated_at`,
		t.TaskID, t.Direction, t.ShareID, t.ShareURL, src, t.PeerNodeID, t.Title, t.SavePath,
		t.TotalBytes, t.TransferredBytes, t.ChunkSize, t.BitmapBlob, t.TransportMode, t.Status,
		t.ErrorCode, t.ErrorMessage, t.CreatedAt, t.UpdatedAt)
	return err
}

func (d *DB) ListTransferTasks(ctx context.Context) ([]TransferTaskRecord, error) {
	rows, err := d.sqlDB.QueryContext(ctx, `
		SELECT task_id, direction, share_id, share_url, COALESCE(source_server_id, ''), peer_node_id,
		       title, save_path, total_bytes, transferred_bytes, chunk_size, bitmap_blob,
		       transport_mode, status, error_code, error_message, created_at, updated_at
		FROM transfer_tasks ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []TransferTaskRecord
	for rows.Next() {
		var r TransferTaskRecord
		if err := rows.Scan(&r.TaskID, &r.Direction, &r.ShareID, &r.ShareURL, &r.SourceServerID, &r.PeerNodeID,
			&r.Title, &r.SavePath, &r.TotalBytes, &r.TransferredBytes, &r.ChunkSize, &r.BitmapBlob,
			&r.TransportMode, &r.Status, &r.ErrorCode, &r.ErrorMessage, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		list = append(list, r)
	}
	return list, rows.Err()
}

func (d *DB) GetTransferTask(ctx context.Context, taskID string) (*TransferTaskRecord, error) {
	var r TransferTaskRecord
	err := d.sqlDB.QueryRowContext(ctx, `
		SELECT task_id, direction, share_id, share_url, COALESCE(source_server_id, ''), peer_node_id,
		       title, save_path, total_bytes, transferred_bytes, chunk_size, bitmap_blob,
		       transport_mode, status, error_code, error_message, created_at, updated_at
		FROM transfer_tasks WHERE task_id = ?`, taskID).
		Scan(&r.TaskID, &r.Direction, &r.ShareID, &r.ShareURL, &r.SourceServerID, &r.PeerNodeID,
			&r.Title, &r.SavePath, &r.TotalBytes, &r.TransferredBytes, &r.ChunkSize, &r.BitmapBlob,
			&r.TransportMode, &r.Status, &r.ErrorCode, &r.ErrorMessage, &r.CreatedAt, &r.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (d *DB) FindResumableTransfer(ctx context.Context, shareID, savePath string) (*TransferTaskRecord, error) {
	var r TransferTaskRecord
	err := d.sqlDB.QueryRowContext(ctx, `
		SELECT task_id, direction, share_id, share_url, COALESCE(source_server_id, ''), peer_node_id,
		       title, save_path, total_bytes, transferred_bytes, chunk_size, bitmap_blob,
		       transport_mode, status, error_code, error_message, created_at, updated_at
		FROM transfer_tasks
		WHERE share_id = ? AND save_path = ? AND status IN ('paused', 'failed')
		ORDER BY updated_at DESC LIMIT 1`, shareID, savePath).
		Scan(&r.TaskID, &r.Direction, &r.ShareID, &r.ShareURL, &r.SourceServerID, &r.PeerNodeID,
			&r.Title, &r.SavePath, &r.TotalBytes, &r.TransferredBytes, &r.ChunkSize, &r.BitmapBlob,
			&r.TransportMode, &r.Status, &r.ErrorCode, &r.ErrorMessage, &r.CreatedAt, &r.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (d *DB) DeleteTransferTask(ctx context.Context, taskID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sqlDB.ExecContext(ctx, `DELETE FROM transfer_tasks WHERE task_id = ?`, taskID)
	return err
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func nullInt(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func nullI64(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}
