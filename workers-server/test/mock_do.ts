// 模拟 Cloudflare Workers WebSocketPair、Response(101)、Durable Object Hibernation 与 Alarm。

import type { Env } from "../src/env";
import { MultiShareHubCore, type HubRuntimeHost } from "../src/do/hub";
import { MockSqlStorage } from "./mock_sqlite";

export class MockWebSocket {
  readyState = 1; // OPEN
  peer: MockWebSocket | null = null;
  private attachment: unknown = null;
  private readonly messageListeners: Array<(ev: { data: string | ArrayBuffer }) => void> = [];
  private readonly closeListeners: Array<(ev: { code: number; reason: string }) => void> = [];
  readonly received: Array<string | ArrayBuffer> = [];

  // 由宿主（DO）注入的回调：当客户端侧发消息或关闭时直接触发服务端 DO 事件
  onServerMessage?: (data: string | ArrayBuffer) => void;
  onServerClose?: (code: number, reason: string) => void;

  accept(): void {
    // 兼容标准 Cloudflare WebSocket.accept()
  }

  serializeAttachment(v: unknown): void {
    // 通过 JSON 深拷贝模拟真实 DO 休眠反序列化边界
    this.attachment = v === undefined ? undefined : JSON.parse(JSON.stringify(v));
  }

  deserializeAttachment(): unknown {
    return this.attachment === undefined ? undefined : JSON.parse(JSON.stringify(this.attachment));
  }

  addEventListener(type: string, fn: (ev: any) => void): void {
    if (type === "message") this.messageListeners.push(fn);
    if (type === "close") this.closeListeners.push(fn);
  }

  send(data: string | ArrayBuffer | ArrayBufferView): void {
    if (this.readyState !== 1) {
      throw new Error("WebSocket is not open");
    }
    let normalized: string | ArrayBuffer;
    if (typeof data === "string") {
      normalized = data;
    } else if (data instanceof ArrayBuffer) {
      normalized = data.slice(0);
    } else {
      const copy = new Uint8Array(data.byteLength);
      copy.set(new Uint8Array(data.buffer, data.byteOffset, data.byteLength));
      normalized = copy.buffer;
    }

    const peer = this.peer;
    if (!peer || peer.readyState !== 1) return;
    if (peer.onServerMessage) {
      peer.onServerMessage(normalized);
    } else {
      peer.received.push(normalized);
      for (const fn of peer.messageListeners) {
        fn({ data: normalized });
      }
    }
  }

  close(code = 1000, reason = ""): void {
    if (this.readyState === 3) return;
    this.readyState = 3;
    const peer = this.peer;
    if (peer && peer.readyState !== 3) {
      peer.readyState = 3;
      if (peer.onServerClose) {
        peer.onServerClose(code, reason);
      }
      for (const fn of peer.closeListeners) {
        fn({ code, reason });
      }
    }
  }
}

export class MockWebSocketPair {
  0: MockWebSocket;
  1: MockWebSocket;

  constructor() {
    const client = new MockWebSocket();
    const server = new MockWebSocket();
    client.peer = server;
    server.peer = client;
    this[0] = client;
    this[1] = server;
  }
}

let globalsInstalled = false;

export function installCloudflareTestGlobals(): void {
  if (globalsInstalled) return;
  globalsInstalled = true;

  (globalThis as unknown as Record<string, unknown>).WebSocketPair = MockWebSocketPair;

  const OriginalResponse = globalThis.Response;
  class CFTestResponse extends OriginalResponse {
    readonly webSocket?: WebSocket;

    constructor(body?: BodyInit | null, init?: ResponseInit & { webSocket?: WebSocket }) {
      if (init && init.status === 101 && init.webSocket) {
        super(null, { status: 200 });
        Object.defineProperty(this, "status", { value: 101 });
        this.webSocket = init.webSocket;
        return;
      }
      super(body, init);
    }
  }
  (globalThis as unknown as Record<string, unknown>).Response = CFTestResponse;
}

export class TestHubHarness {
  readonly sql: MockSqlStorage;
  private readonly env: Partial<Env>;
  private readonly sockets = new Map<MockWebSocket, Set<string>>();
  private alarmTime: number | null = null;
  private currentNow: number;
  hub: MultiShareHubCore;

  constructor(env: Partial<Env> = {}, startNow = Date.now()) {
    installCloudflareTestGlobals();
    this.sql = new MockSqlStorage();
    this.env = env;
    this.currentNow = startNow;
    this.hub = this.createHubInstance();
  }

  private createHubInstance(): MultiShareHubCore {
    const host: HubRuntimeHost = {
      sql: this.sql,
      acceptWebSocket: (ws, tags = []) => {
        const mws = ws as unknown as MockWebSocket;
        this.sockets.set(mws, new Set(tags));
        mws.onServerMessage = (data) => {
          void this.hub.webSocketMessage(ws, data);
        };
        mws.onServerClose = () => {
          this.sockets.delete(mws);
          this.hub.webSocketClose(ws);
        };
      },
      getWebSockets: (tag) => {
        const out: WebSocket[] = [];
        for (const [sock, tagSet] of this.sockets.entries()) {
          if (sock.readyState !== 1) continue;
          if (!tag || tagSet.has(tag)) {
            out.push(sock as unknown as WebSocket);
          }
        }
        return out;
      },
      getAlarm: async () => this.alarmTime,
      setAlarm: async (ts) => {
        this.alarmTime = ts;
      },
      now: () => this.currentNow,
    };
    return new MultiShareHubCore(host, this.env);
  }

  // 模拟 Cloudflare Durable Object 休眠后重新唤醒：保留 SQLite 与边缘 WebSocket 连接及附件，丢弃全部 JS 内存态。
  simulateHibernationWake(): void {
    this.hub = this.createHubInstance();
  }

  setNow(ts: number): void {
    this.currentNow = ts;
  }

  advanceNow(ms: number): void {
    this.currentNow += ms;
  }

  getScheduledAlarm(): number | null {
    return this.alarmTime;
  }

  async triggerAlarm(): Promise<void> {
    this.alarmTime = null;
    await this.hub.alarm();
  }

  async fetch(pathOrUrl: string, init?: RequestInit): Promise<Response & { webSocket?: MockWebSocket }> {
    const url = pathOrUrl.startsWith("http") ? pathOrUrl : `https://share.example.com${pathOrUrl}`;
    const res = await this.hub.fetch(new Request(url, init));
    return res as Response & { webSocket?: MockWebSocket };
  }

  async openWS(path: string, headers: Record<string, string> = {}): Promise<{ res: Response; ws: MockWebSocket }> {
    const res = await this.fetch(path, {
      method: "GET",
      headers: { Upgrade: "websocket", ...headers },
    });
    if (res.status !== 101 || !res.webSocket) {
      throw new Error(`WebSocket 握手失败: status=${res.status}, body=${await res.text()}`);
    }
    return { res, ws: res.webSocket };
  }

  close(): void {
    this.sql.close();
  }
}
