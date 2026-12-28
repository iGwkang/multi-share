// MultiShareHub 端到端全链路测试：覆盖握手、域矩阵、E2EE、公开访问、访客信令、管理后台热开关、
// ws_tunnel / http_stream 中转、DO 休眠恢复、Alarm GC 与顶层静态/SPA 路由。

import { describe, expect, it } from "vitest";
import { base64StdEncode, base64UrlEncode, randomBytes, utf8Encode } from "../src/crypto/encoding";
import { deriveNodeID, handshakeSigningMessage } from "../src/crypto/identity";
import { hashSecretPHC } from "../src/crypto/password";
import {
  ErrAuthNonceExpired,
  ErrAuthSignatureInvalid,
  ErrDomainHasNoPassword,
  ErrDomainInvalidPassword,
  ErrDomainRequiresPassword,
  ErrE2EERequiresDomainPwd,
  ErrP2PFailedRelayDisabled,
  ErrPasscodeInvalid,
  ErrPasscodeRequired,
  ErrRateLimited,
  ErrServerTokenInvalid,
  ErrShareExpired,
  ErrTicketInvalidOrExpired,
} from "../src/protocol/errors";
import {
  KindFile,
  KindText,
  MsgClientAuth,
  MsgClientHello,
  MsgDomainJoin,
  MsgPeerOnline,
  MsgPing,
  MsgRelayAuth,
  MsgRelayOpen,
  MsgResp,
  MsgRTCAnswer,
  MsgRTCOffer,
  MsgServerCapabilitiesUpdated,
  MsgShareExpired,
  MsgSharePublish,
  MsgShareRenew,
  MsgShareUpsert,
  MsgWSAuth,
  ProtocolVersion,
  RelayModeHTTPStream,
  RelayModeWSTunnel,
  VisibilityLinkOnly,
  VisibilitySelectedDomains,
  type Envelope,
  type PublicShareResp,
  type PublicVerifyResp,
  type RelayOpenEvent,
  type RelaySessionResp,
  type ServerChallenge,
  type ServerWelcome,
  type SharePublishResp,
} from "../src/protocol/types";
import { routeWorkerFetch } from "../src/router";
import { MockWebSocket, TestHubHarness } from "./mock_do";

interface TestNodeClient {
  ws: MockWebSocket;
  nodeID: string;
  publicProfileToken: string;
  welcome: ServerWelcome;
  rpc<T = any>(type: string, payload?: unknown): Promise<Envelope<T>>;
  popEvents(type?: string): Envelope[];
}

function flushMicrotasks(): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, 15));
}

async function connectNode(
  harness: TestHubHarness,
  nickname: string,
  extraHeaders: Record<string, string> = {},
): Promise<TestNodeClient> {
  const kp = (await crypto.subtle.generateKey({ name: "Ed25519" }, true, ["sign", "verify"])) as CryptoKeyPair;
  const rawPub = new Uint8Array(await crypto.subtle.exportKey("raw", kp.publicKey));
  const pubB64 = base64UrlEncode(rawPub);
  const nodeID = await deriveNodeID(rawPub);

  const { ws } = await harness.openWS("/api/v1/ws", extraHeaders);

  let reqSeq = 0;
  const events: Envelope[] = [];
  const pending = new Map<string, (env: Envelope) => void>();

  ws.addEventListener("message", (ev: { data: string | ArrayBuffer }) => {
    if (typeof ev.data !== "string") return;
    const env = JSON.parse(ev.data) as Envelope;
    if (env.type === MsgResp && env.id && pending.has(env.id)) {
      const fn = pending.get(env.id)!;
      pending.delete(env.id);
      fn(env);
    } else {
      events.push(env);
    }
  });

  const rpc = async <T = any>(type: string, payload?: unknown): Promise<Envelope<T>> => {
    const id = `req_${++reqSeq}`;
    const p = new Promise<Envelope<T>>((resolve) => {
      pending.set(id, resolve as (env: Envelope) => void);
    });
    ws.send(JSON.stringify({ v: ProtocolVersion, id, type, ts: Date.now(), payload }));
    return p;
  };

  const helloResp = await rpc<ServerChallenge>(MsgClientHello, {
    client_version: "1.0.0",
    platform: "linux",
    nickname,
    public_key: pubB64,
  });
  expect(helloResp.ok).toBe(true);
  const chall = helloResp.payload!;

  const ts = harness.hub.now();
  const sigBuf = await crypto.subtle.sign(
    "Ed25519",
    kp.privateKey,
    handshakeSigningMessage(chall.nonce, ts, chall.canonical_server_origin),
  );
  const authResp = await rpc<ServerWelcome>(MsgClientAuth, {
    node_id: nodeID,
    public_key: pubB64,
    nickname,
    platform: "linux",
    ts,
    signature: base64UrlEncode(new Uint8Array(sigBuf)),
  });
  expect(authResp.ok).toBe(true);

  return {
    ws,
    nodeID,
    publicProfileToken: authResp.payload!.public_profile_token,
    welcome: authResp.payload!,
    rpc,
    popEvents(type?: string) {
      if (!type) {
        return events.splice(0, events.length);
      }
      const matched: Envelope[] = [];
      for (let i = events.length - 1; i >= 0; i--) {
        if (events[i].type === type) {
          matched.unshift(events.splice(i, 1)[0]);
        }
      }
      return matched;
    },
  };
}

describe("MultiShareHub E2E", () => {
  it("服务端接入密钥、握手防重放/篡改、心跳与域密码严格矩阵", async () => {
    const harness = new TestHubHarness({ MSHARE_SERVER_TOKEN: "secret-srv-tok" });
    try {
      // 未携带 X-Server-Token 拒绝升级
      const badRes = await harness.fetch("/api/v1/ws", { headers: { Upgrade: "websocket" } });
      expect(badRes.status).toBe(401);
      expect((await badRes.json()).error.code).toBe(ErrServerTokenInvalid);

      // 错误签名拒绝并关闭连接
      const { ws: badWS } = await harness.openWS("/api/v1/ws", { "X-Server-Token": "secret-srv-tok" });
      badWS.send(JSON.stringify({ v: 1, id: "h1", type: MsgClientHello, ts: Date.now(), payload: { nickname: "bad" } }));
      await flushMicrotasks();
      const chall = (JSON.parse(badWS.received.shift() as string) as Envelope<ServerChallenge>).payload!;
      badWS.send(
        JSON.stringify({
          v: 1,
          id: "a1",
          type: MsgClientAuth,
          ts: Date.now(),
          payload: {
            node_id: "00".repeat(32),
            public_key: base64UrlEncode(randomBytes(32)),
            ts: harness.hub.now(),
            signature: base64UrlEncode(randomBytes(64)),
          },
        }),
      );
      await flushMicrotasks();
      const authErr = JSON.parse(badWS.received.shift() as string) as Envelope;
      expect(authErr.ok).toBe(false);
      expect(authErr.error?.code).toBe(ErrAuthSignatureInvalid);
      expect(chall.nonce.length).toBeGreaterThan(10);

      // 时钟偏差过大拒绝
      const { ws: skewWS } = await harness.openWS("/api/v1/ws", { "X-Server-Token": "secret-srv-tok" });
      skewWS.send(JSON.stringify({ v: 1, id: "h2", type: MsgClientHello, ts: Date.now(), payload: {} }));
      await flushMicrotasks();
      skewWS.received.shift();
      skewWS.send(
        JSON.stringify({
          v: 1,
          id: "a2",
          type: MsgClientAuth,
          ts: Date.now(),
          payload: { node_id: "x", public_key: "x", ts: harness.hub.now() - 400_000, signature: "x" },
        }),
      );
      await flushMicrotasks();
      expect((JSON.parse(skewWS.received.shift() as string) as Envelope).error?.code).toBe(ErrAuthNonceExpired);

      // 正常握手 + Ping + 域矩阵校验
      const alice = await connectNode(harness, "Alice", { "X-Server-Token": "secret-srv-tok" });
      const bob = await connectNode(harness, "Bob", { "X-Server-Token": "secret-srv-tok" });

      const pong = await alice.rpc(MsgPing, { seq: 7 });
      expect(pong.ok).toBe(true);
      expect(pong.payload.seq).toBe(7);

      // 无密域创建与严格拒绝传密码
      const openJoin = await alice.rpc(MsgDomainJoin, { domain_name: "open-room", has_password: false });
      expect(openJoin.ok).toBe(true);
      expect(openJoin.payload.created).toBe(true);

      const bobWrongPwd = await bob.rpc(MsgDomainJoin, {
        domain_name: "open-room",
        has_password: true,
        domain_auth_key: base64UrlEncode(randomBytes(32)),
      });
      expect(bobWrongPwd.ok).toBe(false);
      expect(bobWrongPwd.error?.code).toBe(ErrDomainHasNoPassword);

      // 有密域创建、缺密拒绝、错密拒绝、正确加入与上线广播
      const domKey = base64UrlEncode(randomBytes(32));
      const secCreate = await alice.rpc(MsgDomainJoin, {
        domain_name: "vault",
        has_password: true,
        domain_auth_key: domKey,
      });
      expect(secCreate.ok).toBe(true);

      const bobNoPwd = await bob.rpc(MsgDomainJoin, { domain_name: "vault", has_password: false });
      expect(bobNoPwd.error?.code).toBe(ErrDomainRequiresPassword);

      const bobBadKey = await bob.rpc(MsgDomainJoin, {
        domain_name: "vault",
        has_password: true,
        domain_auth_key: base64UrlEncode(randomBytes(32)),
      });
      expect(bobBadKey.error?.code).toBe(ErrDomainInvalidPassword);

      const bobOk = await bob.rpc(MsgDomainJoin, {
        domain_name: "vault",
        has_password: true,
        domain_auth_key: domKey,
      });
      expect(bobOk.ok).toBe(true);
      expect(bobOk.payload.peers).toHaveLength(2);
      await flushMicrotasks();
      const onlineEvents = alice.popEvents(MsgPeerOnline);
      expect(onlineEvents.some((e: any) => e.payload.domain_name === "vault" && e.payload.node_id === bob.nodeID)).toBe(
        true,
      );

      // 无密码域严禁域内 E2EE
      const e2eeFail = await alice.rpc(MsgSharePublish, {
        share_id: "sh-bad-e2ee",
        kind: KindText,
        visibility_mode: VisibilitySelectedDomains,
        domains: ["open-room"],
        e2ee_enabled: true,
        encrypted_manifest: "cipher",
        domain_wrapped_keys: { "open-room": "wk" },
      });
      expect(e2eeFail.ok).toBe(false);
      expect(e2eeFail.error?.code).toBe(ErrE2EERequiresDomainPwd);
    } finally {
      harness.close();
    }
  });

  it("域内 E2EE 分享、公开鉴权票据、访客 WebRTC 信令、墓碑 GC 与原地续期及 DO 休眠恢复", async () => {
    const startNow = 1_700_000_000_000;
    const harness = new TestHubHarness({ MSHARE_AUTH_RATE_LIMIT_PER_MIN: "5" }, startNow);
    try {
      const alice = await connectNode(harness, "Alice");
      const bob = await connectNode(harness, "Bob");
      const domKey = base64UrlEncode(randomBytes(32));

      await alice.rpc(MsgDomainJoin, { domain_name: "team", has_password: true, domain_auth_key: domKey });
      await bob.rpc(MsgDomainJoin, { domain_name: "team", has_password: true, domain_auth_key: domKey });

      // 发布带提取码 + 域鉴权 + E2EE + 文本暂存的分享
      const pubResp = await alice.rpc<SharePublishResp>(MsgSharePublish, {
        share_id: "sh-e2ee-1",
        kind: KindText,
        title: "绝不能落库的明文标题",
        total_size: 16,
        file_count: 1,
        visibility_mode: VisibilitySelectedDomains,
        domains: ["team"],
        e2ee_enabled: true,
        encrypted_manifest: "ENC_MANIFEST_B64",
        domain_wrapped_keys: { team: "WRAPPED_KEY_FOR_TEAM" },
        passcode: "2468",
        require_domain_auth: true,
        auth_domain_name: "team",
        expires_at: startNow + 60_000,
        text_payload: {
          content_base64: base64StdEncode(utf8Encode("CIPHER_TEXT_BLOB")),
          mime_type: "text/plain; charset=utf-8",
          is_encrypted: true,
        },
      });
      expect(pubResp.ok).toBe(true);
      const token = pubResp.payload!.share_token;
      expect(pubResp.payload!.text_cached).toBe(true);

      // Bob 收到域内 upsert 且携带 team 对应的 wrapped_key，且明文 title 已清空
      await flushMicrotasks();
      const upserts = bob.popEvents(MsgShareUpsert);
      expect(upserts).toHaveLength(1);
      expect((upserts[0].payload as any).share.title).toBe("");
      expect((upserts[0].payload as any).share.wrapped_key).toBe("WRAPPED_KEY_FOR_TEAM");

      // 未解锁访客查看元数据：不得泄露 share_id、title、manifest 或 wrapped_key
      const metaLocked = (await (await harness.fetch(`/api/v1/public/shares/${token}`)).json()) as PublicShareResp;
      expect(metaLocked.unlocked).toBe(false);
      expect(metaLocked.share_id).toBeUndefined();
      expect(metaLocked.encrypted_manifest).toBeUndefined();
      expect(metaLocked.passcode_required).toBe(true);
      expect(metaLocked.domain_auth_required).toBe(true);
      expect(metaLocked.domain_key_unlock_available).toBe(true);

      // 未携带票据访问 /text 拒绝
      const noTicketText = await harness.fetch(`/api/v1/public/shares/${token}/text`);
      expect(noTicketText.status).toBe(401);
      expect((await noTicketText.json()).error.code).toBe(ErrTicketInvalidOrExpired);

      // 缺少提取码 / 错误提取码
      const missingPass = await harness.fetch(`/api/v1/public/shares/${token}/verify`, {
        method: "POST",
        body: JSON.stringify({}),
      });
      expect((await missingPass.json()).error.code).toBe(ErrPasscodeRequired);

      const wrongPass = await harness.fetch(`/api/v1/public/shares/${token}/verify`, {
        method: "POST",
        body: JSON.stringify({ passcode: "0000" }),
      });
      expect((await wrongPass.json()).error.code).toBe(ErrPasscodeInvalid);

      // 正确提取码 + 域认证解锁，签发 access_ticket 与 wrapped_key
      const okVerifyRes = await harness.fetch(`/api/v1/public/shares/${token}/verify`, {
        method: "POST",
        body: JSON.stringify({ passcode: "2468", domain_name: "team", domain_auth_key: domKey }),
      });
      expect(okVerifyRes.status).toBe(200);
      expect(okVerifyRes.headers.get("Set-Cookie")).toContain("mshare_ticket=");
      const verifyBody = (await okVerifyRes.json()) as PublicVerifyResp;
      expect(verifyBody.wrapped_key).toBe("WRAPPED_KEY_FOR_TEAM");
      expect(verifyBody.wrapped_domain).toBe("team");

      // 模拟 Cloudflare Durable Object 休眠后重新唤醒：票据、在线节点与数据库状态必须全部存活！
      harness.simulateHibernationWake();

      const metaUnlocked = (await (
        await harness.fetch(`/api/v1/public/shares/${token}`, {
          headers: { Authorization: `Bearer ${verifyBody.access_ticket}` },
        })
      ).json()) as PublicShareResp;
      expect(metaUnlocked.unlocked).toBe(true);
      expect(metaUnlocked.publisher_online).toBe(true);
      expect(metaUnlocked.encrypted_manifest).toBe("ENC_MANIFEST_B64");
      expect(metaUnlocked.wrapped_key).toBe("WRAPPED_KEY_FOR_TEAM");

      const textRes = await harness.fetch(`/api/v1/public/shares/${token}/text`, {
        headers: { Authorization: `Bearer ${verifyBody.access_ticket}` },
      });
      expect(textRes.status).toBe(200);
      const textBody = await textRes.json();
      expect(textBody.is_encrypted).toBe(true);
      expect(Buffer.from(textBody.content_base64, "base64").toString("utf8")).toBe("CIPHER_TEXT_BLOB");

      // 访客 WebRTC 信令首帧 ws.auth 鉴权与双向转发
      const { ws: guestWS } = await harness.openWS(`/api/v1/public/shares/${token}/signal`);
      guestWS.send(JSON.stringify({ type: MsgWSAuth, ticket: verifyBody.access_ticket }));
      guestWS.send(
        JSON.stringify({
          v: 1,
          type: MsgRTCOffer,
          ts: harness.hub.now(),
          payload: { session_id: "rtc1", sdp: "v=0-offer" },
        }),
      );
      await flushMicrotasks();
      const offers = alice.popEvents(MsgRTCOffer);
      expect(offers).toHaveLength(1);
      const guestID = (offers[0].payload as any).from_id as string;
      expect(guestID.startsWith("guest_")).toBe(true);

      // 发布端回传 rtc.answer 给访客
      const ansResp = await alice.rpc(MsgRTCAnswer, {
        session_id: "rtc1",
        share_id: "sh-e2ee-1",
        target_node_id: guestID,
        sdp: "v=0-answer",
      });
      expect(ansResp.ok).toBe(true);
      await flushMicrotasks();
      const guestMsg = JSON.parse(guestWS.received.shift() as string) as Envelope;
      expect(guestMsg.type).toBe(MsgRTCAnswer);
      expect((guestMsg.payload as any).sdp).toBe("v=0-answer");

      // 触发 IP 限频
      for (let i = 0; i < 3; i++) {
        await harness.fetch(`/api/v1/public/shares/${token}/verify`, {
          method: "POST",
          body: JSON.stringify({ passcode: "wrong" }),
        });
      }
      const rateLimited = await harness.fetch(`/api/v1/public/shares/${token}/verify`, {
        method: "POST",
        body: JSON.stringify({ passcode: "wrong" }),
      });
      expect(rateLimited.status).toBe(429);
      expect((await rateLimited.json()).error.code).toBe(ErrRateLimited);

      // 推进时间超过过期时刻 -> Alarm GC 清理暂存文本、转墓碑、吊销票据、广播 share.expired
      harness.advanceNow(70_000);
      await harness.triggerAlarm();
      await flushMicrotasks();
      const expiredEvents = bob.popEvents(MsgShareExpired);
      expect(expiredEvents.some((e: any) => e.payload.share_id === "sh-e2ee-1")).toBe(true);

      const expiredMeta = await harness.fetch(`/api/v1/public/shares/${token}`);
      expect(expiredMeta.status).toBe(410);
      expect((await expiredMeta.json()).error.code).toBe(ErrShareExpired);

      // 原地续期保持原 share_token 不变
      const renewResp = await alice.rpc<SharePublishResp>(MsgShareRenew, {
        share_id: "sh-e2ee-1",
        expires_at: harness.hub.now() + 120_000,
        reset_download_count: true,
      });
      expect(renewResp.ok).toBe(true);
      expect(renewResp.payload!.share_token).toBe(token);
      expect(renewResp.payload!.status).toBe("active");
    } finally {
      harness.close();
    }
  });

  it("默认关闭转发 -> 管理后台热开关 -> ws_tunnel 与 http_stream 中转全链路", async () => {
    const adminHash = await hashSecretPHC("AdminSecret#2026");
    const harness = new TestHubHarness({
      MSHARE_ADMIN_ENABLED: "true",
      MSHARE_ADMIN_PASSWORD_HASH: adminHash,
      MSHARE_RELAY_ENABLED: "false",
    });
    try {
      const alice = await connectNode(harness, "Alice");
      const pubResp = await alice.rpc<SharePublishResp>(MsgSharePublish, {
        share_id: "sh-file-1",
        kind: KindFile,
        title: "hello.bin",
        total_size: 11,
        file_count: 1,
        visibility_mode: VisibilityLinkOnly,
        max_downloads: 1,
      });
      const token = pubResp.payload!.share_token;

      // 默认关闭转发时返回 ERR_P2P_FAILED_RELAY_DISABLED
      const relayBlocked = await harness.fetch(`/api/v1/public/shares/${token}/relay-sessions`, { method: "POST" });
      expect(relayBlocked.status).toBe(503);
      expect((await relayBlocked.json()).error.code).toBe(ErrP2PFailedRelayDisabled);

      // 管理员登录并热开启转发
      const loginRes = await harness.fetch("/api/v1/admin/login", {
        method: "POST",
        body: JSON.stringify({ password: "AdminSecret#2026" }),
      });
      expect(loginRes.status).toBe(200);
      const adminCookie = (loginRes.headers.get("Set-Cookie") ?? "").split(";")[0];
      expect(adminCookie).toContain("mshare_admin_session=");

      const patchRes = await harness.fetch("/api/v1/admin/relay", {
        method: "PATCH",
        headers: { Cookie: adminCookie },
        body: JSON.stringify({ enabled: true, max_file_bytes: 1024 * 1024 }),
      });
      expect(patchRes.status).toBe(200);
      await flushMicrotasks();

      // 在线客户端应收到 server.capabilities.updated 广播
      const capEvents = alice.popEvents(MsgServerCapabilitiesUpdated);
      expect(capEvents).toHaveLength(1);
      expect((capEvents[0].payload as any).relay_enabled).toBe(true);

      // 验证管理后台重启/休眠持久化生效
      harness.simulateHibernationWake();
      const ovRes = await harness.fetch("/api/v1/admin/overview", { headers: { Cookie: adminCookie } });
      expect(ovRes.status).toBe(200);
      const ov = await ovRes.json();
      expect(ov.relay.enabled).toBe(true);
      expect(ov.online_nodes).toBe(1);

      // 1) ws_tunnel 中转双端桥接测试
      const sessRes = await harness.fetch(`/api/v1/public/shares/${token}/relay-sessions`, { method: "POST" });
      expect(sessRes.status).toBe(200);
      const sess = (await sessRes.json()) as RelaySessionResp;
      await flushMicrotasks();
      const openEvents = alice.popEvents(MsgRelayOpen);
      expect(openEvents).toHaveLength(1);
      const openEvt = openEvents[0].payload as RelayOpenEvent;
      expect(openEvt.mode).toBe(RelayModeWSTunnel);

      const { ws: pubRelay } = await harness.openWS(sess.ws_path, {
        Authorization: `Bearer ${openEvt.publisher_ticket}`,
      });
      const { ws: recvRelay } = await harness.openWS(sess.ws_path);
      recvRelay.send(JSON.stringify({ type: MsgRelayAuth, ticket: sess.receiver_ticket }));
      await flushMicrotasks();

      const recvReady = JSON.parse(recvRelay.received.shift() as string);
      expect(recvReady).toEqual({ type: "relay.ready", ok: true, role: "receiver" });
      pubRelay.received.shift(); // publisher ready

      pubRelay.send(utf8Encode("chunk-hello"));
      await flushMicrotasks();
      const got = recvRelay.received.shift() as ArrayBuffer;
      expect(Buffer.from(got).toString("utf8")).toBe("chunk-hello");
      pubRelay.close();

      // 2) http_stream (/download) 流式透传与限次下载扣减测试
      const downloadPromise = harness.fetch(`/api/v1/public/shares/${token}/download`);
      await flushMicrotasks();
      const dlOpenEvents = alice.popEvents(MsgRelayOpen);
      expect(dlOpenEvents).toHaveLength(1);
      const dlEvt = dlOpenEvents[0].payload as RelayOpenEvent;
      expect(dlEvt.mode).toBe(RelayModeHTTPStream);

      const { ws: streamPub } = await harness.openWS(`/api/v1/relay/${dlEvt.relay_session_id}`, {
        Authorization: `Bearer ${dlEvt.publisher_ticket}`,
      });
      streamPub.send(
        JSON.stringify({
          status: 200,
          content_type: "application/octet-stream",
          content_length: 11,
          filename: "hello.bin",
        }),
      );
      const dlResp = await downloadPromise;
      expect(dlResp.status).toBe(200);
      expect(dlResp.headers.get("Content-Disposition")).toContain('filename="hello.bin"');

      streamPub.send(utf8Encode("hello "));
      streamPub.send(utf8Encode("world"));
      streamPub.send("EOF");
      const downloaded = await dlResp.text();
      expect(downloaded).toBe("hello world");

      // 已达到 max_downloads=1，再次下载必须返回 410
      const secondDL = await harness.fetch(`/api/v1/public/shares/${token}/download`);
      expect(secondDL.status).toBe(410);
    } finally {
      harness.close();
    }
  });

  it("Worker 顶层静态资源路由、SPA 落地页与未启用 /admin 严格返回 404", async () => {
    const fakeAssets: Fetcher = {
      fetch: async (input: RequestInfo | URL) => {
        const u = new URL(typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url);
        const map: Record<string, string> = {
          "/index.html": "<html>SPA</html>",
          "/admin.html": "<html>ADMIN</html>",
          "/sw.js": "// sw",
          "/app.js": "// app",
        };
        if (map[u.pathname]) {
          return new Response(map[u.pathname], { status: 200 });
        }
        return new Response("Not Found", { status: 404 });
      },
    } as unknown as Fetcher;

    const rHome = await routeWorkerFetch(new Request("https://share.example.com/"), { ASSETS: fakeAssets });
    expect(rHome.status).toBe(200);
    expect(await rHome.text()).toBe("<html>SPA</html>");

    const rShare = await routeWorkerFetch(new Request("https://share.example.com/s/abc123"), { ASSETS: fakeAssets });
    expect(rShare.status).toBe(200);
    expect(rShare.headers.get("Cache-Control")).toBe("no-store");

    const rSW = await routeWorkerFetch(new Request("https://share.example.com/sw.js"), { ASSETS: fakeAssets });
    expect(rSW.status).toBe(200);
    expect(rSW.headers.get("Service-Worker-Allowed")).toBe("/");

    const rStatic = await routeWorkerFetch(new Request("https://share.example.com/static/app.js"), {
      ASSETS: fakeAssets,
    });
    expect(rStatic.status).toBe(200);
    expect(await rStatic.text()).toBe("// app");

    // 默认未开启 admin 时 /admin 返回 404
    const rAdminOff = await routeWorkerFetch(new Request("https://share.example.com/admin"), { ASSETS: fakeAssets });
    expect(rAdminOff.status).toBe(404);

    // 开启 admin 且设置口令后 /admin 返回 200
    const rAdminOn = await routeWorkerFetch(new Request("https://share.example.com/admin"), {
      ASSETS: fakeAssets,
      MSHARE_ADMIN_ENABLED: "true",
      MSHARE_ADMIN_PASSWORD: "pw",
    });
    expect(rAdminOn.status).toBe(200);
    expect(await rAdminOn.text()).toBe("<html>ADMIN</html>");
  });

  it("默认公共信息接口应下发内置的 5 组公开 STUN 服务", async () => {
    const harness = new TestHubHarness({});
    try {
      const res = await harness.fetch("/api/v1/public/info");
      expect(res.status).toBe(200);
      const body = await res.json();
      expect(body.ice_servers).toEqual([
        { urls: ["stun:stun.cloudflare.com:3478"] },
        { urls: ["stun:stun.chat.bilibili.com:3478"] },
        { urls: ["stun:stun.l.google.com:19302"] },
        { urls: ["stun:stun1.l.google.com:19302"] },
        { urls: ["stun:global.stun.twilio.com:3478"] },
      ]);
    } finally {
      harness.close();
    }
  });
});
