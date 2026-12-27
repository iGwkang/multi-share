// 使用 Node 内置 node:sqlite 模拟 Cloudflare Durable Object SqlStorage（完整真实 SQLite 行为）。

import { DatabaseSync } from "node:sqlite";
import type { SqlAdapter, SqlCursorLike, SqlValue } from "../src/storage/sql";

export class MockSqlStorage implements SqlAdapter {
  readonly db: DatabaseSync;
  private txDepth = 0;

  constructor() {
    this.db = new DatabaseSync(":memory:");
    this.db.exec("PRAGMA foreign_keys = ON;");
  }

  exec<T extends Record<string, unknown> = Record<string, unknown>>(
    query: string,
    ...bindings: SqlValue[]
  ): SqlCursorLike<T> {
    const normalized = bindings.map((b) => (b instanceof ArrayBuffer ? new Uint8Array(b) : b));
    const stmt = this.db.prepare(query);
    if (/^\s*(SELECT|WITH|EXPLAIN)\b/i.test(query)) {
      const rows = stmt.all(...normalized) as unknown as T[];
      return {
        toArray: () => rows,
        rowsWritten: 0,
      };
    }
    const res = stmt.run(...normalized);
    return {
      toArray: () => [],
      rowsWritten: Number(res.changes ?? 0),
    };
  }

  transactionSync<T>(fn: () => T): T {
    const depth = this.txDepth;
    this.txDepth += 1;
    const sp = `sp_${depth}`;
    if (depth === 0) {
      this.db.exec("BEGIN");
    } else {
      this.db.exec(`SAVEPOINT ${sp}`);
    }
    try {
      const out = fn();
      if (depth === 0) {
        this.db.exec("COMMIT");
      } else {
        this.db.exec(`RELEASE SAVEPOINT ${sp}`);
      }
      return out;
    } catch (err) {
      if (depth === 0) {
        this.db.exec("ROLLBACK");
      } else {
        this.db.exec(`ROLLBACK TO SAVEPOINT ${sp}`);
        this.db.exec(`RELEASE SAVEPOINT ${sp}`);
      }
      throw err;
    } finally {
      this.txDepth -= 1;
    }
  }

  close(): void {
    this.db.close();
  }
}
