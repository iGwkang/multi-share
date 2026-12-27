// 服务端 SQLite 仓储实现（严格对齐 internal/storage/serverdb/db.go）。

import {
  ErrBadRequest,
  ErrDownloadLimitReached,
  ErrForbidden,
  ErrShareExpired,
  ErrShareIDConflict,
  ErrShareNotFound,
  ErrTextCacheQuotaExceeded,
  newError,
} from "../protocol/errors";
import {
  ShareStatusActive,
  ShareStatusExpired,
  VisibilityLinkOnly,
  type ShareRenewReq,
  type ShareSyncItem,
  type ShareSyncResp,
  type ShareUpdateReq,
} from "../protocol/types";
import { ALL_SCHEMA_STATEMENTS } from "./schema";
import { blobToUint8Array, type SqlAdapter } from "./sql";

export interface DomainRecord {
  name: string;
  has_password: boolean;
  password_hash: string;
  created_at: number;
  last_active_at: number;
  idle_ttl_days: number;
}

export interface NodeRecord {
  node_id: string;
  public_key: string;
  nickname: string;
  public_profile_token: string;
  last_seen_at: number;
  created_at: number;
}

export interface ShareRecord {
  share_id: string;
  share_token: string;
  node_id: string;
  nickname: string;
  kind: string;
  title: string;
  total_size: number;
  file_count: number;
  sha256: string;
  manifest_json: string;
  visibility_mode: string;
  public_profile_visible: boolean;
  e2ee_enabled: boolean;
  passcode_hash: string;
  require_domain_auth: boolean;
  auth_domain_name: string;
  max_downloads: number | null;
  download_count: number;
  text_cached: boolean;
  status: string;
  created_at: number;
  updated_at: number;
  expired_at: number | null;
  expires_at: number | null;
  domains: string[];
  domain_wrapped_keys: Record<string, string>;
}

export interface CachedTextRecord {
  share_id: string;
  content_blob: Uint8Array<ArrayBuffer>;
  content_size: number;
  mime_type: string;
  is_encrypted: boolean;
  expires_at: number | null;
}

export interface ExpiredShareInfo {
  share_id: string;
  share_token: string;
  reason: string;
  domains: string[];
}

export interface ServerStats {
  domain_count: number;
  active_share_count: number;
  expired_tombstone_count: number;
  cached_text_bytes: number;
  cached_text_count: number;
}

export interface RelaySessionRow {
  session_id: string;
  share_id: string;
  share_token: string;
  publisher_node_id: string;
  mode: string;
  publisher_ticket: string;
  receiver_ticket: string;
  pub_joined: boolean;
  recv_joined: boolean;
  created_at: number;
  expires_at: number;
}

const DAY_MS = 24 * 3_600_000;

function boolToInt(b: boolean): number {
  return b ? 1 : 0;
}

function asNum(v: unknown, fallback = 0): number {
  return typeof v === "number" && Number.isFinite(v) ? v : fallback;
}

function asNullableNum(v: unknown): number | null {
  return typeof v === "number" && Number.isFinite(v) ? v : null;
}

function asStr(v: unknown, fallback = ""): string {
  return typeof v === "string" ? v : fallback;
}

// 实时校验分享状态（不依赖周期 GC 轮询，严格对齐 serverdb.CheckShareActive）。
export function checkShareActive(rec: ShareRecord | null, nowMs: number): void {
  if (!rec) {
    throw newError(ErrShareNotFound);
  }
  if (rec.status === ShareStatusExpired) {
    if (rec.max_downloads !== null && rec.download_count >= rec.max_downloads) {
      throw newError(ErrDownloadLimitReached);
    }
    throw newError(ErrShareExpired);
  }
  if (rec.expires_at !== null && rec.expires_at <= nowMs) {
    throw newError(ErrShareExpired);
  }
  if (rec.max_downloads !== null && rec.download_count >= rec.max_downloads) {
    throw newError(ErrDownloadLimitReached);
  }
}

export class ServerDB {
  constructor(private readonly sql: SqlAdapter) {}

  initSchema(): void {
    for (const stmt of ALL_SCHEMA_STATEMENTS) {
      this.sql.exec(stmt);
    }
  }

  // 注册或更新节点身份，并返回最终落库的 NodeRecord。
  upsertNode(
    nodeID: string,
    pubKey: string,
    nickname: string,
    requestedProfileToken: string,
    nowMs: number,
    genToken: () => string,
  ): NodeRecord {
    return this.sql.transactionSync(() => {
      const existing = this.sql
        .exec(
          `SELECT node_id, public_key, nickname, public_profile_token, last_seen_at, created_at
           FROM nodes WHERE node_id = ?`,
          nodeID,
        )
        .toArray();
      if (existing.length > 0) {
        const row = existing[0];
        this.sql.exec(`UPDATE nodes SET nickname = ?, last_seen_at = ? WHERE node_id = ?`, nickname, nowMs, nodeID);
        return {
          node_id: asStr(row.node_id),
          public_key: asStr(row.public_key),
          nickname,
          public_profile_token: asStr(row.public_profile_token),
          last_seen_at: nowMs,
          created_at: asNum(row.created_at),
        };
      }

      let profileToken = requestedProfileToken;
      if (profileToken) {
        const dup = this.sql
          .exec(`SELECT COUNT(1) AS cnt FROM nodes WHERE public_profile_token = ?`, profileToken)
          .toArray();
        if (asNum(dup[0]?.cnt) > 0) {
          throw newError(ErrBadRequest, "public_profile_token 已被占用");
        }
      } else {
        profileToken = genToken();
      }

      this.sql.exec(
        `INSERT INTO nodes(node_id, public_key, nickname, public_profile_token, last_seen_at, created_at)
         VALUES (?, ?, ?, ?, ?, ?)`,
        nodeID,
        pubKey,
        nickname,
        profileToken,
        nowMs,
        nowMs,
      );
      return {
        node_id: nodeID,
        public_key: pubKey,
        nickname,
        public_profile_token: profileToken,
        last_seen_at: nowMs,
        created_at: nowMs,
      };
    });
  }

  getNodeByProfileToken(token: string): NodeRecord | null {
    const rows = this.sql
      .exec(
        `SELECT node_id, public_key, nickname, public_profile_token, last_seen_at, created_at
         FROM nodes WHERE public_profile_token = ?`,
        token,
      )
      .toArray();
    if (rows.length === 0) return null;
    const r = rows[0];
    return {
      node_id: asStr(r.node_id),
      public_key: asStr(r.public_key),
      nickname: asStr(r.nickname),
      public_profile_token: asStr(r.public_profile_token),
      last_seen_at: asNum(r.last_seen_at),
      created_at: asNum(r.created_at),
    };
  }

  getDomain(name: string): DomainRecord | null {
    const rows = this.sql
      .exec(
        `SELECT name, has_password, password_hash, created_at, last_active_at, idle_ttl_days
         FROM domains WHERE name = ?`,
        name,
      )
      .toArray();
    if (rows.length === 0) return null;
    const r = rows[0];
    return {
      name: asStr(r.name),
      has_password: asNum(r.has_password) === 1,
      password_hash: asStr(r.password_hash),
      created_at: asNum(r.created_at),
      last_active_at: asNum(r.last_active_at),
      idle_ttl_days: asNum(r.idle_ttl_days),
    };
  }

  createDomain(rec: DomainRecord): void {
    this.sql.exec(
      `INSERT INTO domains(name, has_password, password_hash, created_at, last_active_at, idle_ttl_days)
       VALUES (?, ?, ?, ?, ?, ?)`,
      rec.name,
      boolToInt(rec.has_password),
      rec.password_hash,
      rec.created_at,
      rec.last_active_at,
      rec.idle_ttl_days,
    );
  }

  touchDomain(name: string, nowMs: number): void {
    this.sql.exec(`UPDATE domains SET last_active_at = ? WHERE name = ?`, nowMs, name);
  }

  listDomains(): DomainRecord[] {
    const rows = this.sql
      .exec(
        `SELECT name, has_password, created_at, last_active_at, idle_ttl_days
         FROM domains ORDER BY last_active_at DESC`,
      )
      .toArray();
    return rows.map((r) => ({
      name: asStr(r.name),
      has_password: asNum(r.has_password) === 1,
      password_hash: "",
      created_at: asNum(r.created_at),
      last_active_at: asNum(r.last_active_at),
      idle_ttl_days: asNum(r.idle_ttl_days),
    }));
  }

  publishShare(rec: ShareRecord, text: CachedTextRecord | null, textQuotaBytes: number): ShareRecord {
    return this.sql.transactionSync(() => {
      const existingRows = this.sql
        .exec(`SELECT node_id, share_token FROM shares WHERE share_id = ?`, rec.share_id)
        .toArray();
      let exists = false;
      if (existingRows.length > 0) {
        const existingOwner = asStr(existingRows[0].node_id);
        if (existingOwner !== rec.node_id) {
          throw newError(ErrShareIDConflict);
        }
        exists = true;
        rec.share_token = asStr(existingRows[0].share_token);
      }

      if (text !== null) {
        const quotaRows = this.sql
          .exec(`SELECT COALESCE(SUM(content_size), 0) AS used FROM cached_texts WHERE share_id != ?`, rec.share_id)
          .toArray();
        const used = asNum(quotaRows[0]?.used);
        if (textQuotaBytes > 0 && used + text.content_size > textQuotaBytes) {
          throw newError(ErrTextCacheQuotaExceeded);
        }
        rec.text_cached = true;
      } else {
        rec.text_cached = false;
      }

      if (exists) {
        this.sql.exec(
          `UPDATE shares SET
             kind = ?, title = ?, total_size = ?, file_count = ?, sha256 = ?,
             manifest_json = ?, visibility_mode = ?, public_profile_visible = ?,
             e2ee_enabled = ?, passcode_hash = ?, require_domain_auth = ?, auth_domain_name = ?,
             max_downloads = ?, text_cached = ?, status = 'active',
             updated_at = ?, expired_at = NULL, expires_at = ?
           WHERE share_id = ?`,
          rec.kind,
          rec.title,
          rec.total_size,
          rec.file_count,
          rec.sha256,
          rec.manifest_json,
          rec.visibility_mode,
          boolToInt(rec.public_profile_visible),
          boolToInt(rec.e2ee_enabled),
          rec.passcode_hash,
          boolToInt(rec.require_domain_auth),
          rec.auth_domain_name,
          rec.max_downloads,
          boolToInt(rec.text_cached),
          rec.updated_at,
          rec.expires_at,
          rec.share_id,
        );
      } else {
        this.sql.exec(
          `INSERT INTO shares(
             share_id, share_token, node_id, kind, title, total_size, file_count, sha256,
             manifest_json, visibility_mode, public_profile_visible, e2ee_enabled, passcode_hash,
             require_domain_auth, auth_domain_name, max_downloads, download_count, text_cached,
             status, created_at, updated_at, expired_at, expires_at
           ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, 'active', ?, ?, NULL, ?)`,
          rec.share_id,
          rec.share_token,
          rec.node_id,
          rec.kind,
          rec.title,
          rec.total_size,
          rec.file_count,
          rec.sha256,
          rec.manifest_json,
          rec.visibility_mode,
          boolToInt(rec.public_profile_visible),
          boolToInt(rec.e2ee_enabled),
          rec.passcode_hash,
          boolToInt(rec.require_domain_auth),
          rec.auth_domain_name,
          rec.max_downloads,
          boolToInt(rec.text_cached),
          rec.created_at,
          rec.updated_at,
          rec.expires_at,
        );
      }

      this.sql.exec(`DELETE FROM share_domains WHERE share_id = ?`, rec.share_id);
      if (rec.visibility_mode !== VisibilityLinkOnly) {
        const uniqueDomains = [...new Set(rec.domains)];
        rec.domains = uniqueDomains;
        for (const dn of uniqueDomains) {
          const wk = rec.domain_wrapped_keys[dn] ?? "";
          this.sql.exec(
            `INSERT INTO share_domains(share_id, domain_name, wrapped_key) VALUES (?, ?, ?)`,
            rec.share_id,
            dn,
            wk,
          );
          this.sql.exec(`UPDATE domains SET last_active_at = ? WHERE name = ?`, rec.updated_at, dn);
        }
      } else {
        rec.domains = [];
      }

      this.sql.exec(`DELETE FROM cached_texts WHERE share_id = ?`, rec.share_id);
      if (text !== null) {
        this.sql.exec(
          `INSERT INTO cached_texts(share_id, content_blob, content_size, mime_type, is_encrypted, expires_at)
           VALUES (?, ?, ?, ?, ?, ?)`,
          rec.share_id,
          text.content_blob,
          text.content_size,
          text.mime_type,
          boolToInt(text.is_encrypted),
          text.expires_at,
        );
      }

      rec.status = ShareStatusActive;
      return rec;
    });
  }

  getShareByID(shareID: string): ShareRecord | null {
    return this.queryShare(`WHERE s.share_id = ?`, shareID);
  }

  getShareByToken(token: string): ShareRecord | null {
    return this.queryShare(`WHERE s.share_token = ?`, token);
  }

  private queryShare(where: string, arg: string): ShareRecord | null {
    const rows = this.sql
      .exec(
        `SELECT s.share_id, s.share_token, s.node_id, n.nickname, s.kind, s.title, s.total_size, s.file_count,
                s.sha256, s.manifest_json, s.visibility_mode, s.public_profile_visible, s.e2ee_enabled,
                s.passcode_hash, s.require_domain_auth, s.auth_domain_name, s.max_downloads, s.download_count,
                s.text_cached, s.status, s.created_at, s.updated_at, s.expired_at, s.expires_at
         FROM shares s
         JOIN nodes n ON n.node_id = s.node_id ${where}`,
        arg,
      )
      .toArray();
    if (rows.length === 0) return null;
    const r = rows[0];
    const shareID = asStr(r.share_id);
    const { domains, wrapped } = this.getShareDomains(shareID);
    return {
      share_id: shareID,
      share_token: asStr(r.share_token),
      node_id: asStr(r.node_id),
      nickname: asStr(r.nickname),
      kind: asStr(r.kind),
      title: asStr(r.title),
      total_size: asNum(r.total_size),
      file_count: asNum(r.file_count),
      sha256: asStr(r.sha256),
      manifest_json: asStr(r.manifest_json),
      visibility_mode: asStr(r.visibility_mode),
      public_profile_visible: asNum(r.public_profile_visible) === 1,
      e2ee_enabled: asNum(r.e2ee_enabled) === 1,
      passcode_hash: asStr(r.passcode_hash),
      require_domain_auth: asNum(r.require_domain_auth) === 1,
      auth_domain_name: asStr(r.auth_domain_name),
      max_downloads: asNullableNum(r.max_downloads),
      download_count: asNum(r.download_count),
      text_cached: asNum(r.text_cached) === 1,
      status: asStr(r.status),
      created_at: asNum(r.created_at),
      updated_at: asNum(r.updated_at),
      expired_at: asNullableNum(r.expired_at),
      expires_at: asNullableNum(r.expires_at),
      domains,
      domain_wrapped_keys: wrapped,
    };
  }

  private getShareDomains(shareID: string): { domains: string[]; wrapped: Record<string, string> } {
    const rows = this.sql
      .exec(`SELECT domain_name, wrapped_key FROM share_domains WHERE share_id = ?`, shareID)
      .toArray();
    const domains: string[] = [];
    const wrapped: Record<string, string> = {};
    for (const r of rows) {
      const dn = asStr(r.domain_name);
      const wk = asStr(r.wrapped_key);
      domains.push(dn);
      if (wk) {
        wrapped[dn] = wk;
      }
    }
    return { domains, wrapped };
  }

  updateShare(
    nodeID: string,
    req: ShareUpdateReq,
    passcodeHash: string | null,
  ): { oldDomains: string[]; updated: ShareRecord } {
    return this.sql.transactionSync(() => {
      const cur = this.queryShare(`WHERE s.share_id = ?`, req.share_id);
      if (!cur) {
        throw newError(ErrShareNotFound);
      }
      if (cur.node_id !== nodeID) {
        throw newError(ErrForbidden);
      }
      const oldDomains = [...cur.domains];

      let title = req.title ?? "";
      let manifestJSON = cur.manifest_json;
      if (cur.e2ee_enabled) {
        title = "";
        if (req.encrypted_manifest) {
          manifestJSON = JSON.stringify({ v: 1, enc: req.encrypted_manifest });
        }
      }
      const ph = passcodeHash !== null ? passcodeHash : cur.passcode_hash;
      const maxDL = req.max_downloads ?? null;

      this.sql.exec(
        `UPDATE shares SET
           title = ?, manifest_json = ?, visibility_mode = ?, public_profile_visible = ?,
           passcode_hash = ?, require_domain_auth = ?, auth_domain_name = ?,
           max_downloads = ?, updated_at = ?
         WHERE share_id = ?`,
        title,
        manifestJSON,
        req.visibility_mode,
        boolToInt(Boolean(req.public_profile_visible)),
        ph,
        boolToInt(Boolean(req.require_domain_auth)),
        req.auth_domain_name ?? "",
        maxDL,
        req.updated_at ?? Date.now(),
        req.share_id,
      );

      this.sql.exec(`DELETE FROM share_domains WHERE share_id = ?`, req.share_id);
      if (req.visibility_mode !== VisibilityLinkOnly) {
        const uniqueDomains = [...new Set(req.domains ?? [])];
        for (const dn of uniqueDomains) {
          const wk = req.domain_wrapped_keys?.[dn] ?? "";
          this.sql.exec(
            `INSERT INTO share_domains(share_id, domain_name, wrapped_key) VALUES (?, ?, ?)`,
            req.share_id,
            dn,
            wk,
          );
        }
      }

      const updated = this.queryShare(`WHERE s.share_id = ?`, req.share_id);
      if (!updated) {
        throw newError(ErrShareNotFound);
      }
      return { oldDomains, updated };
    });
  }

  renewShare(
    nodeID: string,
    req: ShareRenewReq,
    text: CachedTextRecord | null,
    textQuotaBytes: number,
  ): ShareRecord {
    return this.sql.transactionSync(() => {
      const cur = this.queryShare(`WHERE s.share_id = ?`, req.share_id);
      if (!cur) {
        throw newError(ErrShareNotFound);
      }
      if (cur.node_id !== nodeID) {
        throw newError(ErrForbidden);
      }

      let textCached = cur.text_cached;
      const expiresAt = req.expires_at ?? null;
      if (text !== null) {
        const quotaRows = this.sql
          .exec(`SELECT COALESCE(SUM(content_size), 0) AS used FROM cached_texts WHERE share_id != ?`, req.share_id)
          .toArray();
        const used = asNum(quotaRows[0]?.used);
        if (textQuotaBytes > 0 && used + text.content_size > textQuotaBytes) {
          throw newError(ErrTextCacheQuotaExceeded);
        }
        this.sql.exec(`DELETE FROM cached_texts WHERE share_id = ?`, req.share_id);
        this.sql.exec(
          `INSERT INTO cached_texts(share_id, content_blob, content_size, mime_type, is_encrypted, expires_at)
           VALUES (?, ?, ?, ?, ?, ?)`,
          req.share_id,
          text.content_blob,
          text.content_size,
          text.mime_type,
          boolToInt(text.is_encrypted),
          expiresAt,
        );
        textCached = true;
      } else if (cur.text_cached) {
        this.sql.exec(`UPDATE cached_texts SET expires_at = ? WHERE share_id = ?`, expiresAt, req.share_id);
      }

      const dlExpr = req.reset_download_count ? "0" : "download_count";
      this.sql.exec(
        `UPDATE shares SET
           status = 'active', expired_at = NULL, expires_at = ?, updated_at = ?,
           text_cached = ?, download_count = ${dlExpr}
         WHERE share_id = ?`,
        expiresAt,
        req.updated_at ?? Date.now(),
        boolToInt(textCached),
        req.share_id,
      );

      const renewed = this.queryShare(`WHERE s.share_id = ?`, req.share_id);
      if (!renewed) {
        throw newError(ErrShareNotFound);
      }
      return renewed;
    });
  }

  deleteShare(nodeID: string, shareID: string): { domains: string[]; shareToken: string } {
    return this.sql.transactionSync(() => {
      const cur = this.queryShare(`WHERE s.share_id = ?`, shareID);
      if (!cur) {
        throw newError(ErrShareNotFound);
      }
      if (cur.node_id !== nodeID) {
        throw newError(ErrForbidden);
      }
      this.sql.exec(`DELETE FROM shares WHERE share_id = ?`, shareID);
      return { domains: cur.domains, shareToken: cur.share_token };
    });
  }

  syncShares(nodeID: string, items: ShareSyncItem[]): ShareSyncResp {
    return this.sql.transactionSync(() => {
      const rows = this.sql
        .exec(`SELECT share_id, status, updated_at FROM shares WHERE node_id = ?`, nodeID)
        .toArray();
      const remote = new Map<string, { status: string; updated_at: number }>();
      for (const r of rows) {
        remote.set(asStr(r.share_id), {
          status: asStr(r.status),
          updated_at: asNum(r.updated_at),
        });
      }

      const resp: ShareSyncResp = {
        missing_share_ids: [],
        outdated_share_ids: [],
        revive_share_ids: [],
        removed_share_ids: [],
      };
      const clientSet = new Set<string>();
      for (const it of items) {
        clientSet.add(it.share_id);
        const rr = remote.get(it.share_id);
        if (!rr) {
          resp.missing_share_ids.push(it.share_id);
          continue;
        }
        if (rr.status === ShareStatusExpired) {
          resp.revive_share_ids.push(it.share_id);
          continue;
        }
        if (it.updated_at > rr.updated_at) {
          resp.outdated_share_ids.push(it.share_id);
        }
      }

      for (const [id, rr] of remote.entries()) {
        if (!clientSet.has(id) && rr.status === ShareStatusActive) {
          this.sql.exec(`DELETE FROM shares WHERE share_id = ? AND node_id = ?`, id, nodeID);
          resp.removed_share_ids.push(id);
        }
      }
      return resp;
    });
  }

  acquireDownload(
    ownerNodeID: string,
    shareID: string,
    transferID: string,
    nowMs: number,
  ): { exhausted: boolean; shareToken: string; domains: string[] } {
    return this.sql.transactionSync(() => {
      if (transferID) {
        const existing = this.sql
          .exec(`SELECT share_id FROM _cf_download_acquisitions WHERE transfer_id = ?`, transferID)
          .toArray();
        if (existing.length > 0 && asStr(existing[0].share_id) === shareID) {
          return { exhausted: false, shareToken: "", domains: [] };
        }
      }

      const rows = this.sql
        .exec(
          `SELECT node_id, share_token, status, max_downloads, download_count, expires_at
           FROM shares WHERE share_id = ?`,
          shareID,
        )
        .toArray();
      if (rows.length === 0) {
        throw newError(ErrShareNotFound);
      }
      const r = rows[0];
      const nodeID = asStr(r.node_id);
      const shareToken = asStr(r.share_token);
      const status = asStr(r.status);
      const maxDL = asNullableNum(r.max_downloads);
      let dlCount = asNum(r.download_count);
      const expiresAt = asNullableNum(r.expires_at);

      if (ownerNodeID && nodeID !== ownerNodeID) {
        throw newError(ErrForbidden);
      }
      if (status === ShareStatusExpired || (expiresAt !== null && expiresAt <= nowMs)) {
        throw newError(ErrShareExpired);
      }
      if (maxDL !== null && dlCount >= maxDL) {
        throw newError(ErrDownloadLimitReached);
      }

      dlCount += 1;
      const exhausted = maxDL !== null && dlCount >= maxDL;
      this.sql.exec(`UPDATE shares SET download_count = ? WHERE share_id = ?`, dlCount, shareID);

      if (transferID) {
        this.sql.exec(
          `INSERT OR REPLACE INTO _cf_download_acquisitions(transfer_id, share_id, created_at) VALUES (?, ?, ?)`,
          transferID,
          shareID,
          nowMs,
        );
      }

      const domains = exhausted ? this.getShareDomains(shareID).domains : [];
      return { exhausted, shareToken, domains };
    });
  }

  releaseDownload(ownerNodeID: string, shareID: string, transferID: string): void {
    this.sql.transactionSync(() => {
      if (transferID) {
        const rows = this.sql
          .exec(`SELECT share_id FROM _cf_download_acquisitions WHERE transfer_id = ?`, transferID)
          .toArray();
        if (rows.length === 0 || asStr(rows[0].share_id) !== shareID) {
          return;
        }
        this.sql.exec(`DELETE FROM _cf_download_acquisitions WHERE transfer_id = ?`, transferID);
      }
      if (ownerNodeID) {
        this.sql.exec(
          `UPDATE shares SET download_count = CASE WHEN download_count > 0 THEN download_count - 1 ELSE 0 END
           WHERE share_id = ? AND node_id = ?`,
          shareID,
          ownerNodeID,
        );
      } else {
        this.sql.exec(
          `UPDATE shares SET download_count = CASE WHEN download_count > 0 THEN download_count - 1 ELSE 0 END
           WHERE share_id = ?`,
          shareID,
        );
      }
    });
  }

  getCachedText(shareID: string): CachedTextRecord | null {
    const rows = this.sql
      .exec(
        `SELECT share_id, content_blob, content_size, mime_type, is_encrypted, expires_at
         FROM cached_texts WHERE share_id = ?`,
        shareID,
      )
      .toArray();
    if (rows.length === 0) return null;
    const r = rows[0];
    return {
      share_id: asStr(r.share_id),
      content_blob: blobToUint8Array(r.content_blob),
      content_size: asNum(r.content_size),
      mime_type: asStr(r.mime_type, "text/plain; charset=utf-8"),
      is_encrypted: asNum(r.is_encrypted) === 1,
      expires_at: asNullableNum(r.expires_at),
    };
  }

  listDomainShares(domainName: string, nowMs: number): ShareRecord[] {
    const rows = this.sql
      .exec(
        `SELECT s.share_id, s.share_token, s.node_id, n.nickname, s.kind, s.title, s.total_size, s.file_count,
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
         ORDER BY s.created_at DESC`,
        domainName,
        nowMs,
      )
      .toArray();

    return rows.map((r) => {
      const wk = asStr(r.wrapped_key);
      return {
        share_id: asStr(r.share_id),
        share_token: asStr(r.share_token),
        node_id: asStr(r.node_id),
        nickname: asStr(r.nickname),
        kind: asStr(r.kind),
        title: asStr(r.title),
        total_size: asNum(r.total_size),
        file_count: asNum(r.file_count),
        sha256: asStr(r.sha256),
        manifest_json: asStr(r.manifest_json),
        visibility_mode: asStr(r.visibility_mode),
        public_profile_visible: asNum(r.public_profile_visible) === 1,
        e2ee_enabled: asNum(r.e2ee_enabled) === 1,
        passcode_hash: asStr(r.passcode_hash),
        require_domain_auth: asNum(r.require_domain_auth) === 1,
        auth_domain_name: asStr(r.auth_domain_name),
        max_downloads: asNullableNum(r.max_downloads),
        download_count: asNum(r.download_count),
        text_cached: asNum(r.text_cached) === 1,
        status: asStr(r.status),
        created_at: asNum(r.created_at),
        updated_at: asNum(r.updated_at),
        expired_at: asNullableNum(r.expired_at),
        expires_at: asNullableNum(r.expires_at),
        domains: [domainName],
        domain_wrapped_keys: wk ? { [domainName]: wk } : {},
      };
    });
  }

  // 严格执行 docs/protocol.md 第 4.4 节个人主页 SQL 过滤谓词。
  listPublicProfileShares(publicProfileToken: string, nowMs: number): ShareRecord[] {
    const rows = this.sql
      .exec(
        `SELECT s.share_id, s.share_token, s.node_id, n.nickname, s.kind, s.title, s.total_size, s.file_count,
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
         ORDER BY s.created_at DESC`,
        publicProfileToken,
        nowMs,
      )
      .toArray();

    return rows.map((r) => ({
      share_id: asStr(r.share_id),
      share_token: asStr(r.share_token),
      node_id: asStr(r.node_id),
      nickname: asStr(r.nickname),
      kind: asStr(r.kind),
      title: asStr(r.title),
      total_size: asNum(r.total_size),
      file_count: asNum(r.file_count),
      sha256: "",
      manifest_json: "",
      visibility_mode: "",
      public_profile_visible: true,
      e2ee_enabled: false,
      passcode_hash: asStr(r.passcode_hash),
      require_domain_auth: false,
      auth_domain_name: "",
      max_downloads: null,
      download_count: 0,
      text_cached: asNum(r.text_cached) === 1,
      status: ShareStatusActive,
      created_at: asNum(r.created_at),
      updated_at: asNum(r.created_at),
      expired_at: null,
      expires_at: asNullableNum(r.expires_at),
      domains: [],
      domain_wrapped_keys: {},
    }));
  }

  // 两阶段过期墓碑 GC、长期无人活跃域回收及 Workers 内部辅助表清理。
  runGC(nowMs: number, tombstoneTTLDays: number, activeDomains: Set<string>): { expired: ExpiredShareInfo[]; droppedDomains: number } {
    return this.sql.transactionSync(() => {
      const expired: ExpiredShareInfo[] = [];

      const rows = this.sql
        .exec(
          `SELECT share_id, share_token, max_downloads, download_count
           FROM shares
           WHERE status = 'active'
             AND (
               (expires_at IS NOT NULL AND expires_at <= ?)
               OR (max_downloads IS NOT NULL AND download_count >= max_downloads)
             )`,
          nowMs,
        )
        .toArray();

      for (const r of rows) {
        const shareID = asStr(r.share_id);
        const shareToken = asStr(r.share_token);
        const maxDL = asNullableNum(r.max_downloads);
        const dlCount = asNum(r.download_count);
        const reason = maxDL !== null && dlCount >= maxDL ? "download_limit_reached" : "expired";
        const { domains } = this.getShareDomains(shareID);
        expired.push({ share_id: shareID, share_token: shareToken, reason, domains });

        this.sql.exec(`DELETE FROM cached_texts WHERE share_id = ?`, shareID);
        if (tombstoneTTLDays > 0) {
          this.sql.exec(
            `UPDATE shares SET status = 'expired', text_cached = 0, expired_at = ?, updated_at = ? WHERE share_id = ?`,
            nowMs,
            nowMs,
            shareID,
          );
        } else {
          this.sql.exec(`DELETE FROM shares WHERE share_id = ?`, shareID);
        }
      }

      if (tombstoneTTLDays > 0) {
        const cutoff = nowMs - tombstoneTTLDays * DAY_MS;
        this.sql.exec(
          `DELETE FROM shares WHERE status = 'expired' AND expired_at IS NOT NULL AND expired_at <= ?`,
          cutoff,
        );
      }

      const dRows = this.sql
        .exec(`SELECT name, last_active_at, idle_ttl_days FROM domains WHERE idle_ttl_days > 0`)
        .toArray();
      let droppedDomains = 0;
      for (const r of dRows) {
        const name = asStr(r.name);
        if (activeDomains.has(name)) {
          continue;
        }
        const lastActive = asNum(r.last_active_at);
        const ttlDays = asNum(r.idle_ttl_days);
        if (lastActive + ttlDays * DAY_MS <= nowMs) {
          this.sql.exec(`DELETE FROM domains WHERE name = ?`, name);
          droppedDomains += 1;
        }
      }

      // 清理过期辅助状态
      this.sql.exec(`DELETE FROM _cf_access_tickets WHERE expires_at <= ?`, nowMs);
      this.sql.exec(`DELETE FROM _cf_admin_sessions WHERE expires_at <= ?`, nowMs);
      this.sql.exec(`DELETE FROM _cf_rate_limits WHERE ts <= ?`, nowMs - 300_000);
      this.sql.exec(`DELETE FROM _cf_download_acquisitions WHERE created_at <= ?`, nowMs - DAY_MS);
      this.sql.exec(
        `DELETE FROM _cf_relay_sessions WHERE expires_at <= ? AND (pub_joined = 0 OR (mode = 'ws_tunnel' AND recv_joined = 0))`,
        nowMs,
      );

      return { expired, droppedDomains };
    });
  }

  getStats(): ServerStats {
    const dCount = asNum(this.sql.exec(`SELECT COUNT(1) AS cnt FROM domains`).toArray()[0]?.cnt);
    const activeCount = asNum(
      this.sql.exec(`SELECT COUNT(1) AS cnt FROM shares WHERE status = 'active'`).toArray()[0]?.cnt,
    );
    const expiredCount = asNum(
      this.sql.exec(`SELECT COUNT(1) AS cnt FROM shares WHERE status = 'expired'`).toArray()[0]?.cnt,
    );
    const ctRow = this.sql
      .exec(`SELECT COUNT(1) AS cnt, COALESCE(SUM(content_size), 0) AS total FROM cached_texts`)
      .toArray()[0];
    return {
      domain_count: dCount,
      active_share_count: activeCount,
      expired_tombstone_count: expiredCount,
      cached_text_count: asNum(ctRow?.cnt),
      cached_text_bytes: asNum(ctRow?.total),
    };
  }

  getSetting(key: string): string | null {
    const rows = this.sql.exec(`SELECT value FROM server_settings WHERE key = ?`, key).toArray();
    if (rows.length === 0) return null;
    return asStr(rows[0].value);
  }

  setSetting(key: string, jsonVal: string, nowMs: number): void {
    this.sql.exec(
      `INSERT INTO server_settings(key, value, updated_at) VALUES (?, ?, ?)
       ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
      key,
      jsonVal,
      nowMs,
    );
  }

  // ---- Workers DO 休眠安全辅助仓储 ----

  issueTicket(ticket: string, shareToken: string, verifiedDomain: string, expiresAt: number): void {
    this.sql.exec(
      `INSERT INTO _cf_access_tickets(ticket, share_token, verified_domain, expires_at) VALUES (?, ?, ?, ?)`,
      ticket,
      shareToken,
      verifiedDomain,
      expiresAt,
    );
  }

  lookupTicket(ticket: string, shareToken: string, nowMs: number): { ok: boolean; verifiedDomain: string } {
    if (!ticket) return { ok: false, verifiedDomain: "" };
    const rows = this.sql
      .exec(
        `SELECT share_token, verified_domain, expires_at FROM _cf_access_tickets WHERE ticket = ?`,
        ticket,
      )
      .toArray();
    if (rows.length === 0) return { ok: false, verifiedDomain: "" };
    const row = rows[0];
    if (asNum(row.expires_at) <= nowMs) {
      this.sql.exec(`DELETE FROM _cf_access_tickets WHERE ticket = ?`, ticket);
      return { ok: false, verifiedDomain: "" };
    }
    if (asStr(row.share_token) !== shareToken) {
      return { ok: false, verifiedDomain: "" };
    }
    return { ok: true, verifiedDomain: asStr(row.verified_domain) };
  }

  revokeTicketsByShareToken(shareToken: string): void {
    if (!shareToken) return;
    this.sql.exec(`DELETE FROM _cf_access_tickets WHERE share_token = ?`, shareToken);
  }

  createAdminSession(sessionID: string, expiresAt: number): void {
    this.sql.exec(
      `INSERT INTO _cf_admin_sessions(session_id, expires_at) VALUES (?, ?)`,
      sessionID,
      expiresAt,
    );
  }

  validateAdminSession(sessionID: string, nowMs: number): boolean {
    if (!sessionID) return false;
    const rows = this.sql
      .exec(`SELECT expires_at FROM _cf_admin_sessions WHERE session_id = ?`, sessionID)
      .toArray();
    if (rows.length === 0) return false;
    if (asNum(rows[0].expires_at) <= nowMs) {
      this.sql.exec(`DELETE FROM _cf_admin_sessions WHERE session_id = ?`, sessionID);
      return false;
    }
    return true;
  }

  deleteAdminSession(sessionID: string): void {
    if (!sessionID) return;
    this.sql.exec(`DELETE FROM _cf_admin_sessions WHERE session_id = ?`, sessionID);
  }

  allowRateLimit(ip: string, limitPerMin: number, nowMs: number): boolean {
    const limit = limitPerMin > 0 ? limitPerMin : 20;
    const cutoff = nowMs - 60_000;
    return this.sql.transactionSync(() => {
      this.sql.exec(`DELETE FROM _cf_rate_limits WHERE ip = ? AND ts <= ?`, ip, cutoff);
      const cnt = asNum(
        this.sql.exec(`SELECT COUNT(1) AS cnt FROM _cf_rate_limits WHERE ip = ?`, ip).toArray()[0]?.cnt,
      );
      if (cnt >= limit) {
        return false;
      }
      this.sql.exec(`INSERT INTO _cf_rate_limits(ip, ts) VALUES (?, ?)`, ip, nowMs);
      return true;
    });
  }

  createRelaySession(row: RelaySessionRow): void {
    this.sql.exec(
      `INSERT INTO _cf_relay_sessions(
         session_id, share_id, share_token, publisher_node_id, mode,
         publisher_ticket, receiver_ticket, pub_joined, recv_joined, created_at, expires_at
       ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
      row.session_id,
      row.share_id,
      row.share_token,
      row.publisher_node_id,
      row.mode,
      row.publisher_ticket,
      row.receiver_ticket,
      boolToInt(row.pub_joined),
      boolToInt(row.recv_joined),
      row.created_at,
      row.expires_at,
    );
  }

  getRelaySession(sessionID: string): RelaySessionRow | null {
    const rows = this.sql
      .exec(
        `SELECT session_id, share_id, share_token, publisher_node_id, mode,
                publisher_ticket, receiver_ticket, pub_joined, recv_joined, created_at, expires_at
         FROM _cf_relay_sessions WHERE session_id = ?`,
        sessionID,
      )
      .toArray();
    if (rows.length === 0) return null;
    const r = rows[0];
    return {
      session_id: asStr(r.session_id),
      share_id: asStr(r.share_id),
      share_token: asStr(r.share_token),
      publisher_node_id: asStr(r.publisher_node_id),
      mode: asStr(r.mode),
      publisher_ticket: asStr(r.publisher_ticket),
      receiver_ticket: asStr(r.receiver_ticket),
      pub_joined: asNum(r.pub_joined) === 1,
      recv_joined: asNum(r.recv_joined) === 1,
      created_at: asNum(r.created_at),
      expires_at: asNum(r.expires_at),
    };
  }

  markRelayJoined(sessionID: string, role: "publisher" | "receiver"): boolean {
    return this.sql.transactionSync(() => {
      const s = this.getRelaySession(sessionID);
      if (!s) return false;
      if (role === "publisher") {
        if (s.pub_joined) return false;
        this.sql.exec(`UPDATE _cf_relay_sessions SET pub_joined = 1 WHERE session_id = ?`, sessionID);
        return true;
      }
      if (s.recv_joined) return false;
      this.sql.exec(`UPDATE _cf_relay_sessions SET recv_joined = 1 WHERE session_id = ?`, sessionID);
      return true;
    });
  }

  deleteRelaySession(sessionID: string): void {
    this.sql.exec(`DELETE FROM _cf_relay_sessions WHERE session_id = ?`, sessionID);
  }

  hasPendingGCWork(): boolean {
    const checks = [
      `SELECT 1 FROM shares LIMIT 1`,
      `SELECT 1 FROM domains WHERE idle_ttl_days > 0 LIMIT 1`,
      `SELECT 1 FROM _cf_access_tickets LIMIT 1`,
      `SELECT 1 FROM _cf_admin_sessions LIMIT 1`,
      `SELECT 1 FROM _cf_relay_sessions LIMIT 1`,
    ];
    for (const q of checks) {
      if (this.sql.exec(q).toArray().length > 0) {
        return true;
      }
    }
    return false;
  }
}
