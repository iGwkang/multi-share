// Durable Object SqlStorage 抽象适配器，便于生产使用 ctx.storage.sql 与单测使用 node:sqlite。

export type SqlValue = string | number | null | Uint8Array | ArrayBuffer;

export interface SqlCursorLike<T extends Record<string, unknown> = Record<string, unknown>> {
  toArray(): T[];
  rowsWritten?: number;
}

export interface SqlAdapter {
  exec<T extends Record<string, unknown> = Record<string, unknown>>(query: string, ...bindings: SqlValue[]): SqlCursorLike<T>;
  transactionSync<T>(fn: () => T): T;
}

// 将 Cloudflare DurableObjectStorage 包装为 SqlAdapter。
export function createDurableObjectSqlAdapter(storage: DurableObjectStorage): SqlAdapter {
  return {
    exec<T extends Record<string, unknown> = Record<string, unknown>>(query: string, ...bindings: SqlValue[]): SqlCursorLike<T> {
      const cursor = storage.sql.exec(query, ...bindings);
      return {
        toArray: () => cursor.toArray() as T[],
        rowsWritten: cursor.rowsWritten,
      };
    },
    transactionSync<T>(fn: () => T): T {
      return storage.transactionSync(fn);
    },
  };
}

export function blobToUint8Array(value: unknown): Uint8Array<ArrayBuffer> {
  if (value instanceof Uint8Array) {
    const out = new Uint8Array(value.byteLength);
    out.set(value);
    return out;
  }
  if (value instanceof ArrayBuffer) {
    const out = new Uint8Array(value.byteLength);
    out.set(new Uint8Array(value));
    return out;
  }
  if (ArrayBuffer.isView(value)) {
    const view = new Uint8Array(value.buffer, value.byteOffset, value.byteLength);
    const out = new Uint8Array(view.byteLength);
    out.set(view);
    return out;
  }
  return new Uint8Array(0);
}
