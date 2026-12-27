package serverdb

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/multi-share/multi-share/pkg/protocol"
	_ "modernc.org/sqlite"
)

// DB 封装服务端纯 Go SQLite 仓储（写连接串行化避免 SQLITE_BUSY）。
type DB struct {
	sqlDB    *sql.DB
	mu       sync.Mutex
	acquired map[string]string // transferID -> shareID（幂等回退下载预扣）
}

// Open 打开并初始化服务端 SQLite 数据库（自动建父目录与 Schema）。
func Open(dbPath string) (*DB, error) {
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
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
	if _, err := sqldb.Exec(ServerSchemaSQL); err != nil {
		_ = sqldb.Close()
		return nil, fmt.Errorf("初始化服务端数据库失败: %w", err)
	}
	return &DB{
		sqlDB:    sqldb,
		acquired: make(map[string]string),
	}, nil
}

// Close 关闭数据库连接。
func (d *DB) Close() error {
	return d.sqlDB.Close()
}

// 域模型
type DomainRecord struct {
	Name         string
	HasPassword  bool
	PasswordHash string
	CreatedAt    int64
	LastActiveAt int64
	IdleTTLDays  int
}

// 节点模型
type NodeRecord struct {
	NodeID             string
	PublicKey          string
	Nickname           string
	PublicProfileToken string
	LastSeenAt         int64
	CreatedAt          int64
}

// 分享模型
type ShareRecord struct {
	ShareID              string
	ShareToken           string
	NodeID               string
	Nickname             string
	Kind                 string
	Title                string
	TotalSize            int64
	FileCount            int
	SHA256               string
	ManifestJSON         string
	VisibilityMode       string
	PublicProfileVisible bool
	E2EEEnabled          bool
	PasscodeHash         string
	RequireDomainAuth    bool
	AuthDomainName       string
	MaxDownloads         *int
	DownloadCount        int
	TextCached           bool
	Status               string
	CreatedAt            int64
	UpdatedAt            int64
	ExpiredAt            *int64
	ExpiresAt            *int64
	Domains              []string
	DomainWrappedKeys    map[string]string
}

// 暂存文本模型
type CachedTextRecord struct {
	ShareID     string
	ContentBlob []byte
	ContentSize int64
	MimeType    string
	IsEncrypted bool
	ExpiresAt   *int64
}

// 过期条目通知
type ExpiredShareInfo struct {
	ShareID    string
	ShareToken string
	Reason     string
	Domains    []string
}

// UpsertNode 注册或更新节点身份，并返回最终落库的 NodeRecord。
func (d *DB) UpsertNode(ctx context.Context, nodeID, pubKey, nickname, requestedProfileToken string, nowMs int64, genToken func() (string, error)) (*NodeRecord, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	var rec NodeRecord
	err := d.sqlDB.QueryRowContext(ctx, `
		SELECT node_id, public_key, nickname, public_profile_token, last_seen_at, created_at
		FROM nodes WHERE node_id = ?`, nodeID).
		Scan(&rec.NodeID, &rec.PublicKey, &rec.Nickname, &rec.PublicProfileToken, &rec.LastSeenAt, &rec.CreatedAt)
	if err == nil {
		if _, err := d.sqlDB.ExecContext(ctx, `UPDATE nodes SET nickname = ?, last_seen_at = ? WHERE node_id = ?`, nickname, nowMs, nodeID); err != nil {
			return nil, err
		}
		rec.Nickname = nickname
		rec.LastSeenAt = nowMs
		return &rec, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	profileToken := requestedProfileToken
	if profileToken != "" {
		var exists int
		if err := d.sqlDB.QueryRowContext(ctx, `SELECT COUNT(1) FROM nodes WHERE public_profile_token = ?`, profileToken).Scan(&exists); err != nil {
			return nil, err
		}
		if exists > 0 {
			return nil, protocol.NewError(protocol.ErrBadRequest, "public_profile_token 已被占用")
		}
	} else {
		profileToken, err = genToken()
		if err != nil {
			return nil, err
		}
	}
	_, err = d.sqlDB.ExecContext(ctx, `
		INSERT INTO nodes(node_id, public_key, nickname, public_profile_token, last_seen_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`, nodeID, pubKey, nickname, profileToken, nowMs, nowMs)
	if err != nil {
		return nil, err
	}
	return &NodeRecord{
		NodeID:             nodeID,
		PublicKey:          pubKey,
		Nickname:           nickname,
		PublicProfileToken: profileToken,
		LastSeenAt:         nowMs,
		CreatedAt:          nowMs,
	}, nil
}

// GetNodeByProfileToken 按 public_profile_token 查询节点。
func (d *DB) GetNodeByProfileToken(ctx context.Context, token string) (*NodeRecord, error) {
	var rec NodeRecord
	err := d.sqlDB.QueryRowContext(ctx, `
		SELECT node_id, public_key, nickname, public_profile_token, last_seen_at, created_at
		FROM nodes WHERE public_profile_token = ?`, token).
		Scan(&rec.NodeID, &rec.PublicKey, &rec.Nickname, &rec.PublicProfileToken, &rec.LastSeenAt, &rec.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &rec, err
}

// GetDomain 查询域记录，不存在返回 (nil, nil)。
func (d *DB) GetDomain(ctx context.Context, name string) (*DomainRecord, error) {
	var rec DomainRecord
	var hasPwd int
	err := d.sqlDB.QueryRowContext(ctx, `
		SELECT name, has_password, password_hash, created_at, last_active_at, idle_ttl_days
		FROM domains WHERE name = ?`, name).
		Scan(&rec.Name, &hasPwd, &rec.PasswordHash, &rec.CreatedAt, &rec.LastActiveAt, &rec.IdleTTLDays)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rec.HasPassword = hasPwd == 1
	return &rec, nil
}

// CreateDomain 创建新域并锁定密码校验值。
func (d *DB) CreateDomain(ctx context.Context, rec *DomainRecord) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	hasPwd := 0
	if rec.HasPassword {
		hasPwd = 1
	}
	_, err := d.sqlDB.ExecContext(ctx, `
		INSERT INTO domains(name, has_password, password_hash, created_at, last_active_at, idle_ttl_days)
		VALUES (?, ?, ?, ?, ?, ?)`,
		rec.Name, hasPwd, rec.PasswordHash, rec.CreatedAt, rec.LastActiveAt, rec.IdleTTLDays)
	return err
}

// TouchDomain 刷新域最后活跃时间。
func (d *DB) TouchDomain(ctx context.Context, name string, nowMs int64) error {
	_, err := d.sqlDB.ExecContext(ctx, `UPDATE domains SET last_active_at = ? WHERE name = ?`, nowMs, name)
	return err
}

// ListDomains 返回全部域记录（供管理后台查看，上层不输出 password_hash）。
func (d *DB) ListDomains(ctx context.Context) ([]DomainRecord, error) {
	rows, err := d.sqlDB.QueryContext(ctx, `
		SELECT name, has_password, created_at, last_active_at, idle_ttl_days
		FROM domains ORDER BY last_active_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []DomainRecord
	for rows.Next() {
		var r DomainRecord
		var hp int
		if err := rows.Scan(&r.Name, &hp, &r.CreatedAt, &r.LastActiveAt, &r.IdleTTLDays); err != nil {
			return nil, err
		}
		r.HasPassword = hp == 1
		list = append(list, r)
	}
	return list, rows.Err()
}

// PublishShare 创建或同归属覆盖发布分享，并可选写入暂存纯文本。
func (d *DB) PublishShare(ctx context.Context, rec *ShareRecord, text *CachedTextRecord, textQuotaBytes int64) (*ShareRecord, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	tx, err := d.sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var existingOwner, existingToken string
	err = tx.QueryRowContext(ctx, `SELECT node_id, share_token FROM shares WHERE share_id = ?`, rec.ShareID).
		Scan(&existingOwner, &existingToken)
	exists := false
	if err == nil {
		if existingOwner != rec.NodeID {
			return nil, protocol.NewError(protocol.ErrShareIDConflict)
		}
		exists = true
		rec.ShareToken = existingToken
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	// 检查暂存文本总配额
	if text != nil {
		var used int64
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(content_size), 0) FROM cached_texts WHERE share_id != ?`, rec.ShareID).Scan(&used); err != nil {
			return nil, err
		}
		if textQuotaBytes > 0 && used+text.ContentSize > textQuotaBytes {
			return nil, protocol.NewError(protocol.ErrTextCacheQuotaExceeded)
		}
		rec.TextCached = true
	} else {
		rec.TextCached = false
	}

	if exists {
		_, err = tx.ExecContext(ctx, `
			UPDATE shares SET
				kind = ?, title = ?, total_size = ?, file_count = ?, sha256 = ?,
				manifest_json = ?, visibility_mode = ?, public_profile_visible = ?,
				e2ee_enabled = ?, passcode_hash = ?, require_domain_auth = ?, auth_domain_name = ?,
				max_downloads = ?, text_cached = ?, status = 'active',
				updated_at = ?, expired_at = NULL, expires_at = ?
			WHERE share_id = ?`,
			rec.Kind, rec.Title, rec.TotalSize, rec.FileCount, rec.SHA256,
			rec.ManifestJSON, rec.VisibilityMode, boolToInt(rec.PublicProfileVisible),
			boolToInt(rec.E2EEEnabled), rec.PasscodeHash, boolToInt(rec.RequireDomainAuth), rec.AuthDomainName,
			nullableInt(rec.MaxDownloads), boolToInt(rec.TextCached),
			rec.UpdatedAt, nullableInt64(rec.ExpiresAt), rec.ShareID)
	} else {
		_, err = tx.ExecContext(ctx, `
			INSERT INTO shares(
				share_id, share_token, node_id, kind, title, total_size, file_count, sha256,
				manifest_json, visibility_mode, public_profile_visible, e2ee_enabled, passcode_hash,
				require_domain_auth, auth_domain_name, max_downloads, download_count, text_cached,
				status, created_at, updated_at, expired_at, expires_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, 'active', ?, ?, NULL, ?)`,
			rec.ShareID, rec.ShareToken, rec.NodeID, rec.Kind, rec.Title, rec.TotalSize, rec.FileCount, rec.SHA256,
			rec.ManifestJSON, rec.VisibilityMode, boolToInt(rec.PublicProfileVisible), boolToInt(rec.E2EEEnabled), rec.PasscodeHash,
			boolToInt(rec.RequireDomainAuth), rec.AuthDomainName, nullableInt(rec.MaxDownloads), boolToInt(rec.TextCached),
			rec.CreatedAt, rec.UpdatedAt, nullableInt64(rec.ExpiresAt))
	}
	if err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM share_domains WHERE share_id = ?`, rec.ShareID); err != nil {
		return nil, err
	}
	if rec.VisibilityMode != protocol.VisibilityLinkOnly {
		for _, dn := range rec.Domains {
			wk := ""
			if rec.DomainWrappedKeys != nil {
				wk = rec.DomainWrappedKeys[dn]
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO share_domains(share_id, domain_name, wrapped_key) VALUES (?, ?, ?)`, rec.ShareID, dn, wk); err != nil {
				return nil, err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE domains SET last_active_at = ? WHERE name = ?`, rec.UpdatedAt, dn); err != nil {
				return nil, err
			}
		}
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM cached_texts WHERE share_id = ?`, rec.ShareID); err != nil {
		return nil, err
	}
	if text != nil {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO cached_texts(share_id, content_blob, content_size, mime_type, is_encrypted, expires_at)
			VALUES (?, ?, ?, ?, ?, ?)`,
			rec.ShareID, text.ContentBlob, text.ContentSize, text.MimeType, boolToInt(text.IsEncrypted), nullableInt64(text.ExpiresAt)); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	rec.Status = protocol.ShareStatusActive
	return rec, nil
}

// GetShareByID 查询单条分享（含关联域名与包裹密钥）。
func (d *DB) GetShareByID(ctx context.Context, shareID string) (*ShareRecord, error) {
	return d.queryShare(ctx, `WHERE s.share_id = ?`, shareID)
}

// GetShareByToken 按能力链接 share_token 查询单条分享。
func (d *DB) GetShareByToken(ctx context.Context, token string) (*ShareRecord, error) {
	return d.queryShare(ctx, `WHERE s.share_token = ?`, token)
}

func (d *DB) queryShare(ctx context.Context, where string, arg any) (*ShareRecord, error) {
	var rec ShareRecord
	var pubVis, e2ee, reqDomain, textCached int
	var maxDL sql.NullInt64
	var expiredAt, expiresAt sql.NullInt64
	err := d.sqlDB.QueryRowContext(ctx, `
		SELECT s.share_id, s.share_token, s.node_id, n.nickname, s.kind, s.title, s.total_size, s.file_count,
		       s.sha256, s.manifest_json, s.visibility_mode, s.public_profile_visible, s.e2ee_enabled,
		       s.passcode_hash, s.require_domain_auth, s.auth_domain_name, s.max_downloads, s.download_count,
		       s.text_cached, s.status, s.created_at, s.updated_at, s.expired_at, s.expires_at
		FROM shares s
		JOIN nodes n ON n.node_id = s.node_id `+where, arg).
		Scan(&rec.ShareID, &rec.ShareToken, &rec.NodeID, &rec.Nickname, &rec.Kind, &rec.Title, &rec.TotalSize, &rec.FileCount,
			&rec.SHA256, &rec.ManifestJSON, &rec.VisibilityMode, &pubVis, &e2ee,
			&rec.PasscodeHash, &reqDomain, &rec.AuthDomainName, &maxDL, &rec.DownloadCount,
			&textCached, &rec.Status, &rec.CreatedAt, &rec.UpdatedAt, &expiredAt, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rec.PublicProfileVisible = pubVis == 1
	rec.E2EEEnabled = e2ee == 1
	rec.RequireDomainAuth = reqDomain == 1
	rec.TextCached = textCached == 1
	if maxDL.Valid {
		v := int(maxDL.Int64)
		rec.MaxDownloads = &v
	}
	if expiredAt.Valid {
		v := expiredAt.Int64
		rec.ExpiredAt = &v
	}
	if expiresAt.Valid {
		v := expiresAt.Int64
		rec.ExpiresAt = &v
	}
	domains, wrapped, err := d.getShareDomains(ctx, rec.ShareID)
	if err != nil {
		return nil, err
	}
	rec.Domains = domains
	rec.DomainWrappedKeys = wrapped
	return &rec, nil
}

func (d *DB) getShareDomains(ctx context.Context, shareID string) ([]string, map[string]string, error) {
	rows, err := d.sqlDB.QueryContext(ctx, `SELECT domain_name, wrapped_key FROM share_domains WHERE share_id = ?`, shareID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var domains []string
	wrapped := make(map[string]string)
	for rows.Next() {
		var dn, wk string
		if err := rows.Scan(&dn, &wk); err != nil {
			return nil, nil, err
		}
		domains = append(domains, dn)
		if wk != "" {
			wrapped[dn] = wk
		}
	}
	return domains, wrapped, rows.Err()
}

// CheckShareActive 实时校验分享状态（不依赖 60s GC 轮询）。
func CheckShareActive(rec *ShareRecord, nowMs int64) error {
	if rec == nil {
		return protocol.NewError(protocol.ErrShareNotFound)
	}
	if rec.Status == protocol.ShareStatusExpired {
		if rec.MaxDownloads != nil && rec.DownloadCount >= *rec.MaxDownloads {
			return protocol.NewError(protocol.ErrDownloadLimitReached)
		}
		return protocol.NewError(protocol.ErrShareExpired)
	}
	if rec.ExpiresAt != nil && *rec.ExpiresAt <= nowMs {
		return protocol.NewError(protocol.ErrShareExpired)
	}
	if rec.MaxDownloads != nil && rec.DownloadCount >= *rec.MaxDownloads {
		return protocol.NewError(protocol.ErrDownloadLimitReached)
	}
	return nil
}

// UpdateShare 更新分享元数据与域绑定（强制校验所有权）。
func (d *DB) UpdateShare(ctx context.Context, nodeID string, req *protocol.ShareUpdateReq, passcodeHash *string) (oldDomains []string, rec *ShareRecord, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	cur, err := d.queryShare(ctx, `WHERE s.share_id = ?`, req.ShareID)
	if err != nil {
		return nil, nil, err
	}
	if cur == nil {
		return nil, nil, protocol.NewError(protocol.ErrShareNotFound)
	}
	if cur.NodeID != nodeID {
		return nil, nil, protocol.NewError(protocol.ErrForbidden)
	}
	oldDomains = cur.Domains

	tx, err := d.sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	title := req.Title
	manifestJSON := cur.ManifestJSON
	if cur.E2EEEnabled {
		title = ""
		if req.EncryptedManifest != "" {
			raw, _ := json.Marshal(protocol.EncryptedManifestWrapper{V: 1, Enc: req.EncryptedManifest})
			manifestJSON = string(raw)
		}
	}
	ph := cur.PasscodeHash
	if passcodeHash != nil {
		ph = *passcodeHash
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE shares SET
			title = ?, manifest_json = ?, visibility_mode = ?, public_profile_visible = ?,
			passcode_hash = ?, require_domain_auth = ?, auth_domain_name = ?,
			max_downloads = ?, updated_at = ?
		WHERE share_id = ?`,
		title, manifestJSON, req.VisibilityMode, boolToInt(req.PublicProfileVisible),
		ph, boolToInt(req.RequireDomainAuth), req.AuthDomainName,
		nullableInt(req.MaxDownloads), req.UpdatedAt, req.ShareID)
	if err != nil {
		return nil, nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM share_domains WHERE share_id = ?`, req.ShareID); err != nil {
		return nil, nil, err
	}
	if req.VisibilityMode != protocol.VisibilityLinkOnly {
		for _, dn := range req.Domains {
			wk := ""
			if req.DomainWrappedKeys != nil {
				wk = req.DomainWrappedKeys[dn]
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO share_domains(share_id, domain_name, wrapped_key) VALUES (?, ?, ?)`, req.ShareID, dn, wk); err != nil {
				return nil, nil, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	updated, err := d.queryShare(ctx, `WHERE s.share_id = ?`, req.ShareID)
	return oldDomains, updated, err
}

// RenewShare 原地续期墓碑或活跃分享并保持原 share_token 不变。
func (d *DB) RenewShare(ctx context.Context, nodeID string, req *protocol.ShareRenewReq, text *CachedTextRecord, textQuotaBytes int64) (*ShareRecord, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	cur, err := d.queryShare(ctx, `WHERE s.share_id = ?`, req.ShareID)
	if err != nil {
		return nil, err
	}
	if cur == nil {
		return nil, protocol.NewError(protocol.ErrShareNotFound)
	}
	if cur.NodeID != nodeID {
		return nil, protocol.NewError(protocol.ErrForbidden)
	}

	tx, err := d.sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	textCached := cur.TextCached
	if text != nil {
		var used int64
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(content_size), 0) FROM cached_texts WHERE share_id != ?`, req.ShareID).Scan(&used); err != nil {
			return nil, err
		}
		if textQuotaBytes > 0 && used+text.ContentSize > textQuotaBytes {
			return nil, protocol.NewError(protocol.ErrTextCacheQuotaExceeded)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM cached_texts WHERE share_id = ?`, req.ShareID); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO cached_texts(share_id, content_blob, content_size, mime_type, is_encrypted, expires_at)
			VALUES (?, ?, ?, ?, ?, ?)`,
			req.ShareID, text.ContentBlob, text.ContentSize, text.MimeType, boolToInt(text.IsEncrypted), nullableInt64(req.ExpiresAt)); err != nil {
			return nil, err
		}
		textCached = true
	} else if cur.TextCached {
		_, _ = tx.ExecContext(ctx, `UPDATE cached_texts SET expires_at = ? WHERE share_id = ?`, nullableInt64(req.ExpiresAt), req.ShareID)
	}

	dlSQL := `download_count`
	if req.ResetDownloadCount {
		dlSQL = `0`
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE shares SET
			status = 'active', expired_at = NULL, expires_at = ?, updated_at = ?,
			text_cached = ?, download_count = `+dlSQL+`
		WHERE share_id = ?`,
		nullableInt64(req.ExpiresAt), req.UpdatedAt, boolToInt(textCached), req.ShareID)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.queryShare(ctx, `WHERE s.share_id = ?`, req.ShareID)
}

// DeleteShare 物理删除指定分享（校验所有权）并返回其原绑定域。
func (d *DB) DeleteShare(ctx context.Context, nodeID, shareID string) ([]string, string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	cur, err := d.queryShare(ctx, `WHERE s.share_id = ?`, shareID)
	if err != nil {
		return nil, "", err
	}
	if cur == nil {
		return nil, "", protocol.NewError(protocol.ErrShareNotFound)
	}
	if cur.NodeID != nodeID {
		return nil, "", protocol.NewError(protocol.ErrForbidden)
	}
	if _, err := d.sqlDB.ExecContext(ctx, `DELETE FROM shares WHERE share_id = ?`, shareID); err != nil {
		return nil, "", err
	}
	return cur.Domains, cur.ShareToken, nil
}

// SyncShares 执行两阶段对账第 1 阶段：删除客户端未上报的远端活跃条目并返回差异 ID 列表。
func (d *DB) SyncShares(ctx context.Context, nodeID string, items []protocol.ShareSyncItem) (*protocol.ShareSyncResp, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	rows, err := d.sqlDB.QueryContext(ctx, `SELECT share_id, status, updated_at FROM shares WHERE node_id = ?`, nodeID)
	if err != nil {
		return nil, err
	}
	type remoteRow struct {
		status    string
		updatedAt int64
	}
	remote := make(map[string]remoteRow)
	for rows.Next() {
		var id, st string
		var ua int64
		if err := rows.Scan(&id, &st, &ua); err != nil {
			_ = rows.Close()
			return nil, err
		}
		remote[id] = remoteRow{status: st, updatedAt: ua}
	}
	_ = rows.Close()

	resp := &protocol.ShareSyncResp{
		MissingShareIDs:  []string{},
		OutdatedShareIDs: []string{},
		ReviveShareIDs:   []string{},
		RemovedShareIDs:  []string{},
	}
	clientSet := make(map[string]struct{}, len(items))
	for _, it := range items {
		clientSet[it.ShareID] = struct{}{}
		rr, ok := remote[it.ShareID]
		if !ok {
			resp.MissingShareIDs = append(resp.MissingShareIDs, it.ShareID)
			continue
		}
		if rr.status == protocol.ShareStatusExpired {
			resp.ReviveShareIDs = append(resp.ReviveShareIDs, it.ShareID)
			continue
		}
		if it.UpdatedAt > rr.updatedAt {
			resp.OutdatedShareIDs = append(resp.OutdatedShareIDs, it.ShareID)
		}
	}

	// 删除本地已不存在的远端活跃条目（保留墓碑等待 GC 或手动续期）
	for id, rr := range remote {
		if _, keep := clientSet[id]; !keep && rr.status == protocol.ShareStatusActive {
			if _, err := d.sqlDB.ExecContext(ctx, `DELETE FROM shares WHERE share_id = ? AND node_id = ?`, id, nodeID); err != nil {
				return nil, err
			}
			resp.RemovedShareIDs = append(resp.RemovedShareIDs, id)
		}
	}
	return resp, nil
}

// AcquireDownload 原子预扣下载次数（用于 max_downloads 限次与阅后即焚）。
func (d *DB) AcquireDownload(ctx context.Context, ownerNodeID, shareID, transferID string, nowMs int64) (exhausted bool, shareToken string, domains []string, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if transferID != "" {
		if existing, ok := d.acquired[transferID]; ok && existing == shareID {
			return false, "", nil, nil
		}
	}
	tx, err := d.sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return false, "", nil, err
	}
	defer tx.Rollback()

	var nodeID, st string
	var maxDL sql.NullInt64
	var dlCount int
	var expiresAt sql.NullInt64
	err = tx.QueryRowContext(ctx, `
		SELECT node_id, share_token, status, max_downloads, download_count, expires_at
		FROM shares WHERE share_id = ?`, shareID).
		Scan(&nodeID, &shareToken, &st, &maxDL, &dlCount, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return false, "", nil, protocol.NewError(protocol.ErrShareNotFound)
	}
	if err != nil {
		return false, "", nil, err
	}
	if ownerNodeID != "" && nodeID != ownerNodeID {
		return false, "", nil, protocol.NewError(protocol.ErrForbidden)
	}
	if st == protocol.ShareStatusExpired || (expiresAt.Valid && expiresAt.Int64 <= nowMs) {
		return false, "", nil, protocol.NewError(protocol.ErrShareExpired)
	}
	if maxDL.Valid && dlCount >= int(maxDL.Int64) {
		return false, "", nil, protocol.NewError(protocol.ErrDownloadLimitReached)
	}

	dlCount++
	if maxDL.Valid && dlCount >= int(maxDL.Int64) {
		exhausted = true
	}
	if _, err := tx.ExecContext(ctx, `UPDATE shares SET download_count = ? WHERE share_id = ?`, dlCount, shareID); err != nil {
		return false, "", nil, err
	}
	if err := tx.Commit(); err != nil {
		return false, "", nil, err
	}
	if transferID != "" {
		d.acquired[transferID] = shareID
	}
	if exhausted {
		domains, _, _ = d.getShareDomains(ctx, shareID)
	}
	return exhausted, shareToken, domains, nil
}

// ReleaseDownload 幂等回退一次未发送任何字节的下载预扣。
func (d *DB) ReleaseDownload(ctx context.Context, ownerNodeID, shareID, transferID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if transferID != "" {
		mapped, ok := d.acquired[transferID]
		if !ok || mapped != shareID {
			return nil
		}
		delete(d.acquired, transferID)
	}
	if ownerNodeID != "" {
		_, err := d.sqlDB.ExecContext(ctx, `
			UPDATE shares SET download_count = CASE WHEN download_count > 0 THEN download_count - 1 ELSE 0 END
			WHERE share_id = ? AND node_id = ?`, shareID, ownerNodeID)
		return err
	}
	_, err := d.sqlDB.ExecContext(ctx, `
		UPDATE shares SET download_count = CASE WHEN download_count > 0 THEN download_count - 1 ELSE 0 END
		WHERE share_id = ?`, shareID)
	return err
}

// GetCachedText 查询暂存纯文本。
func (d *DB) GetCachedText(ctx context.Context, shareID string) (*CachedTextRecord, error) {
	var rec CachedTextRecord
	var isEnc int
	var exp sql.NullInt64
	err := d.sqlDB.QueryRowContext(ctx, `
		SELECT share_id, content_blob, content_size, mime_type, is_encrypted, expires_at
		FROM cached_texts WHERE share_id = ?`, shareID).
		Scan(&rec.ShareID, &rec.ContentBlob, &rec.ContentSize, &rec.MimeType, &isEnc, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rec.IsEncrypted = isEnc == 1
	if exp.Valid {
		v := exp.Int64
		rec.ExpiresAt = &v
	}
	return &rec, nil
}

// ListDomainShares 查询指定域内未过期活跃分享（含该域对应的 wrapped_key）。
func (d *DB) ListDomainShares(ctx context.Context, domainName string, nowMs int64) ([]ShareRecord, error) {
	rows, err := d.sqlDB.QueryContext(ctx, `
		SELECT s.share_id, s.share_token, s.node_id, n.nickname, s.kind, s.title, s.total_size, s.file_count,
		       s.sha256, s.manifest_json, s.visibility_mode, s.public_profile_visible, s.e2ee_enabled,
		       s.passcode_hash, s.require_domain_auth, s.auth_domain_name, s.max_downloads, s.download_count,
		       s.text_cached, s.status, s.created_at, s.updated_at, s.expired_at, s.expires_at, sd.wrapped_key
		FROM share_domains sd
		JOIN shares s ON s.share_id = sd.share_id
		JOIN nodes n ON n.node_id = s.node_id
		WHERE sd.domain_name = ?
		  AND s.status = 'active'
		  AND (s.expires_at IS NULL OR s.expires_at > ?)
		  AND (s.max_downloads IS NULL OR s.download_count < s.max_downloads)
		ORDER BY s.created_at DESC`, domainName, nowMs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []ShareRecord
	for rows.Next() {
		var rec ShareRecord
		var pubVis, e2ee, reqDomain, textCached int
		var maxDL, expiredAt, expiresAt sql.NullInt64
		var wk string
		if err := rows.Scan(&rec.ShareID, &rec.ShareToken, &rec.NodeID, &rec.Nickname, &rec.Kind, &rec.Title,
			&rec.TotalSize, &rec.FileCount, &rec.SHA256, &rec.ManifestJSON, &rec.VisibilityMode,
			&pubVis, &e2ee, &rec.PasscodeHash, &reqDomain, &rec.AuthDomainName, &maxDL, &rec.DownloadCount,
			&textCached, &rec.Status, &rec.CreatedAt, &rec.UpdatedAt, &expiredAt, &expiresAt, &wk); err != nil {
			return nil, err
		}
		rec.PublicProfileVisible = pubVis == 1
		rec.E2EEEnabled = e2ee == 1
		rec.RequireDomainAuth = reqDomain == 1
		rec.TextCached = textCached == 1
		if maxDL.Valid {
			v := int(maxDL.Int64)
			rec.MaxDownloads = &v
		}
		if expiresAt.Valid {
			v := expiresAt.Int64
			rec.ExpiresAt = &v
		}
		if wk != "" {
			rec.DomainWrappedKeys = map[string]string{domainName: wk}
		}
		list = append(list, rec)
	}
	return list, rows.Err()
}

// ListPublicProfileShares 严格执行 docs/protocol.md 第 4.4 节个人主页 SQL 过滤谓词。
func (d *DB) ListPublicProfileShares(ctx context.Context, publicProfileToken string, nowMs int64) ([]ShareRecord, error) {
	rows, err := d.sqlDB.QueryContext(ctx, `
		SELECT s.share_id, s.share_token, s.node_id, n.nickname, s.kind, s.title, s.total_size, s.file_count,
		       s.passcode_hash, s.text_cached, s.created_at, s.expires_at
		FROM shares s
		JOIN nodes n ON n.node_id = s.node_id
		WHERE n.public_profile_token = ?
		  AND s.status = 'active'
		  AND (s.expires_at IS NULL OR s.expires_at > ?)
		  AND (s.max_downloads IS NULL OR s.download_count < s.max_downloads)
		  AND s.public_profile_visible = 1
		  AND s.visibility_mode != 'link_only'
		  AND s.e2ee_enabled = 0
		  AND s.require_domain_auth = 0
		  AND NOT EXISTS (
		      SELECT 1 FROM share_domains sd
		      JOIN domains d ON d.name = sd.domain_name
		      WHERE sd.share_id = s.share_id AND d.has_password = 1
		  )
		ORDER BY s.created_at DESC`, publicProfileToken, nowMs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []ShareRecord
	for rows.Next() {
		var rec ShareRecord
		var tc int
		var exp sql.NullInt64
		if err := rows.Scan(&rec.ShareID, &rec.ShareToken, &rec.NodeID, &rec.Nickname, &rec.Kind, &rec.Title,
			&rec.TotalSize, &rec.FileCount, &rec.PasscodeHash, &tc, &rec.CreatedAt, &exp); err != nil {
			return nil, err
		}
		rec.TextCached = tc == 1
		if exp.Valid {
			v := exp.Int64
			rec.ExpiresAt = &v
		}
		list = append(list, rec)
	}
	return list, rows.Err()
}

// RunGC 执行两阶段过期墓碑清理与长期无人活跃域回收。
func (d *DB) RunGC(ctx context.Context, nowMs int64, tombstoneTTLDays int, activeDomains map[string]bool) ([]ExpiredShareInfo, int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	var expired []ExpiredShareInfo
	// 阶段 A：筛选过期或下载次数耗尽的活跃分享
	rows, err := d.sqlDB.QueryContext(ctx, `
		SELECT share_id, share_token, max_downloads, download_count
		FROM shares
		WHERE status = 'active'
		  AND (
		      (expires_at IS NOT NULL AND expires_at <= ?)
		      OR (max_downloads IS NOT NULL AND download_count >= max_downloads)
		  )`, nowMs)
	if err != nil {
		return nil, 0, err
	}
	for rows.Next() {
		var info ExpiredShareInfo
		var maxDL sql.NullInt64
		var dlCount int
		if err := rows.Scan(&info.ShareID, &info.ShareToken, &maxDL, &dlCount); err != nil {
			_ = rows.Close()
			return nil, 0, err
		}
		if maxDL.Valid && dlCount >= int(maxDL.Int64) {
			info.Reason = "download_limit_reached"
		} else {
			info.Reason = "expired"
		}
		expired = append(expired, info)
	}
	_ = rows.Close()

	for i := range expired {
		domains, _, _ := d.getShareDomains(ctx, expired[i].ShareID)
		expired[i].Domains = domains
		// 立即物理删除暂存文本
		_, _ = d.sqlDB.ExecContext(ctx, `DELETE FROM cached_texts WHERE share_id = ?`, expired[i].ShareID)
		if tombstoneTTLDays > 0 {
			_, _ = d.sqlDB.ExecContext(ctx, `
				UPDATE shares SET status = 'expired', text_cached = 0, expired_at = ?, updated_at = ?
				WHERE share_id = ?`, nowMs, nowMs, expired[i].ShareID)
		} else {
			_, _ = d.sqlDB.ExecContext(ctx, `DELETE FROM shares WHERE share_id = ?`, expired[i].ShareID)
		}
	}

	// 阶段 B：清理超期墓碑
	if tombstoneTTLDays > 0 {
		cutoff := nowMs - int64(tombstoneTTLDays)*int64(24*time.Hour/time.Millisecond)
		_, _ = d.sqlDB.ExecContext(ctx, `DELETE FROM shares WHERE status = 'expired' AND expired_at IS NOT NULL AND expired_at <= ?`, cutoff)
	}

	// 回收长期无人活跃域
	dRows, err := d.sqlDB.QueryContext(ctx, `SELECT name, last_active_at, idle_ttl_days FROM domains WHERE idle_ttl_days > 0`)
	if err != nil {
		return expired, 0, err
	}
	var toDrop []string
	for dRows.Next() {
		var name string
		var lastActive int64
		var ttlDays int
		if err := dRows.Scan(&name, &lastActive, &ttlDays); err != nil {
			_ = dRows.Close()
			return expired, 0, err
		}
		if activeDomains != nil && activeDomains[name] {
			continue
		}
		if lastActive+int64(ttlDays)*int64(24*time.Hour/time.Millisecond) <= nowMs {
			toDrop = append(toDrop, name)
		}
	}
	_ = dRows.Close()
	var dropped int64
	for _, name := range toDrop {
		res, err := d.sqlDB.ExecContext(ctx, `DELETE FROM domains WHERE name = ?`, name)
		if err == nil {
			n, _ := res.RowsAffected()
			dropped += n
		}
	}
	return expired, dropped, nil
}

// Stats 返回管理后台总览统计。
type ServerStats struct {
	DomainCount      int   `json:"domain_count"`
	ActiveShareCount int   `json:"active_share_count"`
	ExpiredTombstone int   `json:"expired_tombstone_count"`
	CachedTextBytes  int64 `json:"cached_text_bytes"`
	CachedTextCount  int   `json:"cached_text_count"`
}

func (d *DB) GetStats(ctx context.Context) (*ServerStats, error) {
	var s ServerStats
	_ = d.sqlDB.QueryRowContext(ctx, `SELECT COUNT(1) FROM domains`).Scan(&s.DomainCount)
	_ = d.sqlDB.QueryRowContext(ctx, `SELECT COUNT(1) FROM shares WHERE status = 'active'`).Scan(&s.ActiveShareCount)
	_ = d.sqlDB.QueryRowContext(ctx, `SELECT COUNT(1) FROM shares WHERE status = 'expired'`).Scan(&s.ExpiredTombstone)
	_ = d.sqlDB.QueryRowContext(ctx, `SELECT COUNT(1), COALESCE(SUM(content_size), 0) FROM cached_texts`).Scan(&s.CachedTextCount, &s.CachedTextBytes)
	return &s, nil
}

// GetSetting / SetSetting 读写 server_settings 热更新持久化键值。
func (d *DB) GetSetting(ctx context.Context, key string) (string, bool, error) {
	var val string
	err := d.sqlDB.QueryRowContext(ctx, `SELECT value FROM server_settings WHERE key = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return val, err == nil, err
}

func (d *DB) SetSetting(ctx context.Context, key, jsonVal string, nowMs int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.sqlDB.ExecContext(ctx, `
		INSERT INTO server_settings(key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, jsonVal, nowMs)
	return err
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func nullableInt(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func nullableInt64(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}
