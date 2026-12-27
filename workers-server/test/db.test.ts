// ServerDB SQLite 仓储单元测试：公开主页过滤谓词、配额限制、下载预扣幂等回退与两阶段墓碑 GC。

import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { utf8Encode } from "../src/crypto/encoding";
import {
  ErrDownloadLimitReached,
  ErrShareExpired,
  ErrShareIDConflict,
  ErrTextCacheQuotaExceeded,
  ProtocolError,
} from "../src/protocol/errors";
import { KindFile, KindText, VisibilityAllDomains, VisibilityLinkOnly, VisibilitySelectedDomains } from "../src/protocol/types";
import { checkShareActive, ServerDB, type ShareRecord } from "../src/storage/db";
import { MockSqlStorage } from "./mock_sqlite";

function makeShare(partial: Partial<ShareRecord> & { share_id: string; share_token: string; node_id: string }): ShareRecord {
  return {
    nickname: "Alice",
    kind: KindFile,
    title: "demo.txt",
    total_size: 100,
    file_count: 1,
    sha256: "abc",
    manifest_json: `{"entries":[]}`,
    visibility_mode: VisibilityAllDomains,
    public_profile_visible: false,
    e2ee_enabled: false,
    passcode_hash: "",
    require_domain_auth: false,
    auth_domain_name: "",
    max_downloads: null,
    download_count: 0,
    text_cached: false,
    status: "active",
    created_at: 1000,
    updated_at: 1000,
    expired_at: null,
    expires_at: null,
    domains: [],
    domain_wrapped_keys: {},
    ...partial,
  };
}

describe("ServerDB (SQLite)", () => {
  let sql: MockSqlStorage;
  let db: ServerDB;

  beforeEach(() => {
    sql = new MockSqlStorage();
    db = new ServerDB(sql);
    db.initSchema();
  });

  afterEach(() => {
    sql.close();
  });

  it("节点注册、同归属覆盖保留 share_token、跨节点 share_id 冲突与文本配额校验", () => {
    const n1 = db.upsertNode("node1", "pub1", "Alice", "", 1000, () => "prof1");
    expect(n1.public_profile_token).toBe("prof1");
    db.upsertNode("node2", "pub2", "Bob", "", 1000, () => "prof2");

    const s1 = db.publishShare(
      makeShare({ share_id: "sh1", share_token: "tok1", node_id: "node1", kind: KindText, visibility_mode: VisibilityLinkOnly }),
      {
        share_id: "sh1",
        content_blob: utf8Encode("hello"),
        content_size: 5,
        mime_type: "text/plain; charset=utf-8",
        is_encrypted: false,
        expires_at: null,
      },
      10,
    );
    expect(s1.share_token).toBe("tok1");
    expect(s1.text_cached).toBe(true);

    // 同归属重复发布保留原 share_token
    const s1Updated = db.publishShare(
      makeShare({ share_id: "sh1", share_token: "new_tok_ignored", node_id: "node1", visibility_mode: VisibilityLinkOnly }),
      null,
      10,
    );
    expect(s1Updated.share_token).toBe("tok1");
    expect(s1Updated.text_cached).toBe(false);

    // 跨节点占用同一 share_id 必须拒绝
    expect(() =>
      db.publishShare(
        makeShare({ share_id: "sh1", share_token: "tok2", node_id: "node2", visibility_mode: VisibilityLinkOnly }),
        null,
        10,
      ),
    ).toThrowError(ProtocolError);
    try {
      db.publishShare(
        makeShare({ share_id: "sh1", share_token: "tok2", node_id: "node2", visibility_mode: VisibilityLinkOnly }),
        null,
        10,
      );
    } catch (e) {
      expect((e as ProtocolError).code).toBe(ErrShareIDConflict);
    }

    // 超出总文本暂存配额必须拒绝
    try {
      db.publishShare(
        makeShare({ share_id: "sh2", share_token: "tok2", node_id: "node1", kind: KindText, visibility_mode: VisibilityLinkOnly }),
        {
          share_id: "sh2",
          content_blob: utf8Encode("01234567890"),
          content_size: 11,
          mime_type: "text/plain; charset=utf-8",
          is_encrypted: false,
          expires_at: null,
        },
        10,
      );
      expect.unreachable();
    } catch (e) {
      expect((e as ProtocolError).code).toBe(ErrTextCacheQuotaExceeded);
    }
  });

  it("个人主页严格执行 SQL 过滤谓词（排除 link_only / e2ee / 有密域 / 过期）", () => {
    db.upsertNode("node1", "pub1", "Alice", "prof-alice", 1000, () => "unused");
    db.createDomain({ name: "public-dom", has_password: false, password_hash: "", created_at: 1000, last_active_at: 1000, idle_ttl_days: 30 });
    db.createDomain({ name: "secret-dom", has_password: true, password_hash: "ph", created_at: 1000, last_active_at: 1000, idle_ttl_days: 30 });

    // 允许展示：公开无密域、未加密、未过期
    db.publishShare(
      makeShare({
        share_id: "ok1",
        share_token: "tok-ok1",
        node_id: "node1",
        visibility_mode: VisibilitySelectedDomains,
        public_profile_visible: true,
        domains: ["public-dom"],
      }),
      null,
      0,
    );
    // 排除：同时绑定了有密码域
    db.publishShare(
      makeShare({
        share_id: "bad-pwd-dom",
        share_token: "tok-bad1",
        node_id: "node1",
        visibility_mode: VisibilitySelectedDomains,
        public_profile_visible: true,
        domains: ["public-dom", "secret-dom"],
      }),
      null,
      0,
    );
    // 排除：link_only
    db.publishShare(
      makeShare({
        share_id: "bad-link",
        share_token: "tok-bad2",
        node_id: "node1",
        visibility_mode: VisibilityLinkOnly,
        public_profile_visible: true,
      }),
      null,
      0,
    );
    // 排除：e2ee
    db.publishShare(
      makeShare({
        share_id: "bad-e2ee",
        share_token: "tok-bad3",
        node_id: "node1",
        visibility_mode: VisibilitySelectedDomains,
        public_profile_visible: true,
        e2ee_enabled: true,
        domains: ["public-dom"],
      }),
      null,
      0,
    );

    const list = db.listPublicProfileShares("prof-alice", 2000);
    expect(list.map((s) => s.share_id)).toEqual(["ok1"]);
  });

  it("限次下载原子预扣、幂等回退与两阶段墓碑 GC + 无人活跃域回收", () => {
    db.upsertNode("node1", "pub1", "Alice", "", 1000, () => "prof1");
    db.createDomain({ name: "idle-dom", has_password: false, password_hash: "", created_at: 1000, last_active_at: 1000, idle_ttl_days: 1 });
    db.createDomain({ name: "active-dom", has_password: false, password_hash: "", created_at: 1000, last_active_at: 1000, idle_ttl_days: 1 });

    db.publishShare(
      makeShare({
        share_id: "once",
        share_token: "tok-once",
        node_id: "node1",
        max_downloads: 1,
        visibility_mode: VisibilitySelectedDomains,
        domains: ["active-dom"],
        expires_at: 5000,
      }),
      {
        share_id: "once",
        content_blob: utf8Encode("secret-text"),
        content_size: 11,
        mime_type: "text/plain; charset=utf-8",
        is_encrypted: false,
        expires_at: 5000,
      },
      0,
    );

    // 预扣 1 次达到上限，再回退应恢复可用
    const acq1 = db.acquireDownload("node1", "once", "tx1", 2000);
    expect(acq1.exhausted).toBe(true);
    expect(() => checkShareActive(db.getShareByID("once"), 2000)).toThrowError(ProtocolError);
    try {
      checkShareActive(db.getShareByID("once"), 2000);
    } catch (e) {
      expect((e as ProtocolError).code).toBe(ErrDownloadLimitReached);
    }

    // 幂等回退（重复调用不会扣成负数）
    db.releaseDownload("node1", "once", "tx1");
    db.releaseDownload("node1", "once", "tx1");
    expect(db.getShareByID("once")?.download_count).toBe(0);

    // 阶段 A GC：超过 expires_at=5000 后立即清理暂存文本并转为墓碑
    const dayMs = 86_400_000;
    const gc1 = db.runGC(1000 + dayMs + 1, 7, new Set(["active-dom"]));
    expect(gc1.expired).toHaveLength(1);
    expect(gc1.expired[0].share_id).toBe("once");
    expect(gc1.expired[0].reason).toBe("expired");
    expect(gc1.droppedDomains).toBe(1); // idle-dom 被回收，active-dom 保留
    expect(db.getDomain("idle-dom")).toBeNull();
    expect(db.getDomain("active-dom")).not.toBeNull();
    expect(db.getCachedText("once")).toBeNull();

    const tomb = db.getShareByID("once");
    expect(tomb?.status).toBe("expired");
    try {
      checkShareActive(tomb, 1000 + dayMs + 2);
    } catch (e) {
      expect((e as ProtocolError).code).toBe(ErrShareExpired);
    }

    // 两阶段对账应将该墓碑归入 revive_share_ids
    const sync = db.syncShares("node1", [{ share_id: "once", updated_at: 9999 }]);
    expect(sync.revive_share_ids).toEqual(["once"]);

    // 阶段 B GC：超过 tombstoneTTLDays=7 后物理删除墓碑
    db.runGC(1000 + 9 * dayMs, 7, new Set(["active-dom"]));
    expect(db.getShareByID("once")).toBeNull();
  });
});
