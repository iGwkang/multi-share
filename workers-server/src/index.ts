// Cloudflare Workers 主入口：导出默认 fetch Handler 与 MultiShareHub SQLite Durable Object。

import { DurableObject } from "cloudflare:workers";
import type { Env } from "./env";
import { MultiShareHubCore } from "./do/hub";
import { routeWorkerFetch } from "./router";
import { createDurableObjectSqlAdapter } from "./storage/sql";

export { routeWorkerFetch };

export class MultiShareHub extends DurableObject<Env> {
  private readonly core: MultiShareHubCore;

  constructor(ctx: DurableObjectState, env: Env) {
    super(ctx, env);
    this.core = new MultiShareHubCore(
      {
        sql: createDurableObjectSqlAdapter(ctx.storage),
        acceptWebSocket: (ws, tags) => ctx.acceptWebSocket(ws, tags),
        getWebSockets: (tag) => ctx.getWebSockets(tag),
        getAlarm: () => ctx.storage.getAlarm(),
        setAlarm: (scheduledTime) => ctx.storage.setAlarm(scheduledTime),
      },
      env,
    );
  }

  override async fetch(request: Request): Promise<Response> {
    return this.core.fetch(request);
  }

  override async webSocketMessage(ws: WebSocket, message: string | ArrayBuffer): Promise<void> {
    await this.core.webSocketMessage(ws, message);
  }

  override async webSocketClose(ws: WebSocket): Promise<void> {
    this.core.webSocketClose(ws);
  }

  override async webSocketError(ws: WebSocket): Promise<void> {
    this.core.webSocketError(ws);
  }

  override async alarm(): Promise<void> {
    await this.core.alarm();
  }
}

export default {
  async fetch(request: Request, env: Env): Promise<Response> {
    return routeWorkerFetch(request, env);
  },
};
