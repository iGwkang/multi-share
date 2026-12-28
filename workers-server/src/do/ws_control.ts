// 控制面 WebSocket 协议分发与业务处理器（严格对齐 internal/server/ws/hub.go）。

import { buildCapabilities, isDomainAllowed } from "../config";
import { base64DecodeFlexible, base64UrlDecode, randomToken } from "../crypto/encoding";
import { verifyHandshake } from "../crypto/identity";
import { hashSecretPHC, verifySecretPHC } from "../crypto/password";
import {
  ErrAuthNonceExpired,
  ErrAuthSignatureInvalid,
  ErrBadRequest,
  ErrDomainCreateForbidden,
  ErrDomainFull,
  ErrDomainHasNoPassword,
  ErrDomainInvalidPassword,
  ErrDomainNotJoined,
  ErrDomainRequiresPassword,
  ErrE2EERequiresDomainPwd,
  ErrForbidden,
  ErrPublicProfileNotAllowed,
  ErrPublisherOffline,
  ErrShareNotFound,
  ErrTextTooLarge,
  ErrUnauthorized,
  ErrUnsupportedVersion,
  newError,
} from "../protocol/errors";
import {
  DefaultHandshakeNonceTTLSec,
  DefaultRelayTicketTTLSec,
  KindText,
  MaxClockSkewMs,
  MaxSyncBatchSize,
  MsgClientAuth,
  MsgClientGoodbye,
  MsgClientHello,
  MsgDirectAnswer,
  MsgDirectOffer,
  MsgDomainJoin,
  MsgDomainLeave,
  MsgPeerOffline,
  MsgPeerOnline,
  MsgPing,
  MsgRelayOpen,
  MsgRelayRequest,
  MsgRTCAnswer,
  MsgRTCICE,
  MsgRTCOffer,
  MsgShareDelete,
  MsgShareDownloadAcquire,
  MsgShareDownloadRelease,
  MsgSharePublish,
  MsgShareRemove,
  MsgShareRenew,
  MsgShareSync,
  MsgShareUpdate,
  MsgShareUpsert,
  normalizeAndValidateDomain,
  ProtocolVersion,
  RelayModeWSTunnel,
  validateKind,
  validateVisibility,
  VisibilityLinkOnly,
  type ClientAuth,
  type ClientHello,
  type DirectSignalPayload,
  type DomainJoinReq,
  type DomainJoinResp,
  type DomainLeaveReq,
  type Envelope,
  type PeerInfo,
  type PingPayload,
  type RelayOpenEvent,
  type RelayRequestReq,
  type RelaySessionResp,
  type RTCICEPayload,
  type RTCSDPPayload,
  type ServerChallenge,
  type ServerWelcome,
  type ShareDeleteReq,
  type ShareDownloadAcquireReq,
  type ShareDownloadReleaseReq,
  type SharePublishReq,
  type SharePublishResp,
  type ShareRenewReq,
  type ShareSyncReq,
  type ShareUpdateReq,
} from "../protocol/types";
import { checkShareActive, type CachedTextRecord, type DomainRecord, type ShareRecord } from "../storage/db";
import { sendErr, sendOK, toProtocolError, type ControlAttachment, type HubContext } from "./context";

export async function handleControlMessage(
  hub: HubContext,
  ws: WebSocket,
  att: ControlAttachment,
  rawMessage: string | ArrayBuffer,
): Promise<void> {
  if (typeof rawMessage !== "string") {
    return;
  }
  let env: Envelope;
  try {
    env = JSON.parse(rawMessage) as Envelope;
  } catch {
    ws.close(1008, "invalid json");
    return;
  }

  att.lastSeen = hub.now();
  hub.setAttachment(ws, att);

  if (env.v !== ProtocolVersion) {
    sendErr(ws, env.id, newError(ErrUnsupportedVersion), hub.now());
    return;
  }

  switch (env.type) {
    case MsgPing: {
      const p = (env.payload ?? {}) as PingPayload;
      sendOK(ws, env.id, { seq: p.seq ?? 0, server_time: hub.now() }, hub.now());
      return;
    }
    case MsgClientHello:
      handleHello(hub, ws, att, env);
      return;
    case MsgClientAuth:
      await handleAuth(hub, ws, att, env);
      return;
    case MsgClientGoodbye:
      sendOK(ws, env.id, { bye: true }, hub.now());
      ws.close(1000, "goodbye");
      return;
  }

  if (!att.authed) {
    sendErr(ws, env.id, newError(ErrUnauthorized), hub.now());
    return;
  }

  try {
    switch (env.type) {
      case MsgDomainJoin:
        await handleDomainJoin(hub, ws, att, env);
        return;
      case MsgDomainLeave:
        handleDomainLeave(hub, ws, att, env);
        return;
      case MsgSharePublish:
        await handleSharePublish(hub, ws, att, env);
        return;
      case MsgShareUpdate:
        await handleShareUpdate(hub, ws, att, env);
        return;
      case MsgShareRenew:
        handleShareRenew(hub, ws, att, env);
        return;
      case MsgShareDelete:
        handleShareDelete(hub, ws, att, env);
        return;
      case MsgShareSync:
        handleShareSync(hub, ws, att, env);
        return;
      case MsgShareDownloadAcquire:
        handleDownloadAcquire(hub, ws, att, env);
        return;
      case MsgShareDownloadRelease:
        handleDownloadRelease(hub, ws, att, env);
        return;
      case MsgRTCOffer:
      case MsgRTCAnswer:
        handleRTCSDP(hub, ws, att, env);
        return;
      case MsgRTCICE:
        handleRTCICE(hub, ws, att, env);
        return;
      case MsgDirectOffer:
      case MsgDirectAnswer:
        handleDirectSignal(hub, ws, att, env);
        return;
      case MsgRelayRequest:
        handleRelayRequest(hub, ws, att, env);
        return;
      default:
        sendErr(ws, env.id, newError(ErrBadRequest, `未知消息类型: ${env.type}`), hub.now());
    }
  } catch (err) {
    sendErr(ws, env.id, toProtocolError(err), hub.now());
  }
}

export function cleanupControlSocket(hub: HubContext, ws: WebSocket, att: ControlAttachment): void {
  if (!att.authed || !att.nodeId) {
    return;
  }
  const joined = [...att.domains];
  att.authed = false;
  att.domains = [];
  hub.setAttachment(ws, att);

  // 如果同 nodeId 已有新连接替换在线，则不重复广播离线
  const stillOnline = hub.isNodeOnline(att.nodeId);
  if (stillOnline) {
    return;
  }

  const now = hub.now();
  for (const dn of joined) {
    hub.db.touchDomain(dn, now);
    hub.broadcastDomain(dn, att.nodeId, MsgPeerOffline, {
      domain_name: dn,
      node_id: att.nodeId,
    });
  }
}

function handleHello(hub: HubContext, ws: WebSocket, att: ControlAttachment, env: Envelope): void {
  const req = env.payload as ClientHello | undefined;
  if (!req || typeof req !== "object") {
    sendErr(ws, env.id, newError(ErrBadRequest), hub.now());
    return;
  }
  const nonce = randomToken(24);
  const now = hub.now();
  att.platform = req.platform ?? "";
  att.nickname = req.nickname ?? "";
  att.nonce = nonce;
  att.nonceExp = now + DefaultHandshakeNonceTTLSec * 1000;
  att.nonceUsed = false;
  hub.setAttachment(ws, att);

  const chall: ServerChallenge = {
    nonce,
    server_time: now,
    canonical_server_origin: att.origin,
    nonce_ttl_sec: DefaultHandshakeNonceTTLSec,
  };
  sendOK(ws, env.id, chall, now);
}

async function handleAuth(hub: HubContext, ws: WebSocket, att: ControlAttachment, env: Envelope): Promise<void> {
  const req = env.payload as ClientAuth | undefined;
  if (!req || typeof req !== "object") {
    sendErr(ws, env.id, newError(ErrBadRequest), hub.now());
    return;
  }
  const now = hub.now();
  const nonce = att.nonce ?? "";
  const expired = Boolean(att.nonceUsed) || !nonce || !att.nonceExp || now > att.nonceExp;
  att.nonceUsed = true;
  hub.setAttachment(ws, att);

  if (expired) {
    sendErr(ws, env.id, newError(ErrAuthNonceExpired), now);
    ws.close(1008, "nonce expired");
    return;
  }
  const skew = now - req.ts;
  if (skew < -MaxClockSkewMs || skew > MaxClockSkewMs) {
    sendErr(ws, env.id, newError(ErrAuthNonceExpired), now);
    ws.close(1008, "clock skew");
    return;
  }
  try {
    await verifyHandshake(req.public_key, req.node_id, nonce, req.ts, att.origin, req.signature);
  } catch {
    sendErr(ws, env.id, newError(ErrAuthSignatureInvalid), now);
    ws.close(1008, "invalid signature");
    return;
  }

  const nick = req.nickname || req.node_id.slice(0, 8);
  let nodeRec;
  try {
    nodeRec = hub.db.upsertNode(req.node_id, req.public_key, nick, req.public_profile_token ?? "", now, () =>
      randomToken(18),
    );
  } catch (err) {
    sendErr(ws, env.id, toProtocolError(err), now);
    return;
  }

  // 若该节点存在旧连接，先踢下线
  for (const existing of hub.getControlSockets()) {
    if (existing === ws) continue;
    const eAtt = hub.getAttachment(existing);
    if (eAtt && eAtt.kind === "control" && eAtt.authed && eAtt.nodeId === nodeRec.node_id) {
      eAtt.authed = false;
      eAtt.domains = [];
      hub.setAttachment(existing, eAtt);
      try {
        existing.close(1000, "replaced by new session");
      } catch {
        // 忽略
      }
    }
  }

  att.nodeId = nodeRec.node_id;
  att.nickname = nodeRec.nickname;
  if (req.platform) {
    att.platform = req.platform;
  }
  att.authed = true;
  att.joinedAt = now;
  att.nonce = undefined;
  att.nonceExp = undefined;
  hub.setAttachment(ws, att);

  const welcome: ServerWelcome = {
    node_id: nodeRec.node_id,
    public_profile_token: nodeRec.public_profile_token,
    canonical_server_origin: att.origin,
    capabilities: buildCapabilities(hub.cfg, hub.version),
  };
  sendOK(ws, env.id, welcome, now);
  void hub.scheduleGCAlarm();
}

async function handleDomainJoin(hub: HubContext, ws: WebSocket, att: ControlAttachment, env: Envelope): Promise<void> {
  const req = env.payload as DomainJoinReq | undefined;
  if (!req || typeof req !== "object" || typeof req.domain_name !== "string") {
    sendErr(ws, env.id, newError(ErrBadRequest), hub.now());
    return;
  }
  const name = normalizeAndValidateDomain(req.domain_name);
  const now = hub.now();
  let dom = hub.db.getDomain(name);
  if (!isDomainAllowed(hub.cfg, name, dom !== null)) {
    sendErr(ws, env.id, newError(ErrDomainCreateForbidden), now);
    return;
  }

  let created = false;
  const reqHasPwd = Boolean(req.has_password);
  if (!dom) {
    let ph = "";
    if (reqHasPwd) {
      let rawKey: Uint8Array;
      try {
        rawKey = base64UrlDecode(req.domain_auth_key ?? "");
      } catch {
        sendErr(ws, env.id, newError(ErrBadRequest, "domain_auth_key 格式无效"), now);
        return;
      }
      if (rawKey.length !== 32) {
        sendErr(ws, env.id, newError(ErrBadRequest, "domain_auth_key 格式无效"), now);
        return;
      }
      ph = await hashSecretPHC(rawKey);
    }
    const newDom: DomainRecord = {
      name,
      has_password: reqHasPwd,
      password_hash: ph,
      created_at: now,
      last_active_at: now,
      idle_ttl_days: hub.cfg.domain.idle_ttl_days,
    };
    hub.db.createDomain(newDom);
    dom = newDom;
    created = true;
  } else {
    const alreadyInDomain = att.domains.includes(name);
    if (
      !alreadyInDomain &&
      hub.cfg.domain.max_peers_per_domain > 0 &&
      hub.domainOnlineCount(name) >= hub.cfg.domain.max_peers_per_domain
    ) {
      sendErr(ws, env.id, newError(ErrDomainFull), now);
      return;
    }
    if (!dom.has_password && reqHasPwd) {
      sendErr(ws, env.id, newError(ErrDomainHasNoPassword), now);
      return;
    }
    if (dom.has_password && !reqHasPwd) {
      sendErr(ws, env.id, newError(ErrDomainRequiresPassword), now);
      return;
    }
    if (dom.has_password) {
      let rawKey: Uint8Array;
      try {
        rawKey = base64UrlDecode(req.domain_auth_key ?? "");
      } catch {
        sendErr(ws, env.id, newError(ErrDomainInvalidPassword), now);
        return;
      }
      if (rawKey.length !== 32 || !(await verifySecretPHC(rawKey, dom.password_hash))) {
        sendErr(ws, env.id, newError(ErrDomainInvalidPassword), now);
        return;
      }
    }
    hub.db.touchDomain(name, now);
  }

  if (!att.domains.includes(name)) {
    att.domains = [...att.domains, name];
    hub.setAttachment(ws, att);
  }

  const peers: PeerInfo[] = [];
  for (const sock of hub.getControlSockets()) {
    const a = hub.getAttachment(sock);
    if (a && a.kind === "control" && a.authed && a.domains.includes(name)) {
      peers.push({ node_id: a.nodeId, nickname: a.nickname, platform: a.platform });
    }
  }

  const shares = hub.db.listDomainShares(name, now);
  const views = shares.map((sh) => hub.toDomainShareView(sh, name, att.origin));

  const resp: DomainJoinResp = {
    domain_name: name,
    has_password: dom.has_password,
    created,
    peers,
    shares: views,
  };
  sendOK(ws, env.id, resp, now);

  hub.broadcastDomain(name, att.nodeId, MsgPeerOnline, {
    domain_name: name,
    node_id: att.nodeId,
    nickname: att.nickname,
    platform: att.platform,
  });
  void hub.scheduleGCAlarm();
}

function handleDomainLeave(hub: HubContext, ws: WebSocket, att: ControlAttachment, env: Envelope): void {
  const req = env.payload as DomainLeaveReq | undefined;
  if (!req || typeof req !== "object" || typeof req.domain_name !== "string") {
    sendErr(ws, env.id, newError(ErrBadRequest), hub.now());
    return;
  }
  const name = req.domain_name;
  att.domains = att.domains.filter((d) => d !== name);
  hub.setAttachment(ws, att);

  const now = hub.now();
  hub.db.touchDomain(name, now);
  hub.broadcastDomain(name, att.nodeId, MsgPeerOffline, {
    domain_name: name,
    node_id: att.nodeId,
  });
  sendOK(ws, env.id, { domain_name: name }, now);
}

function validateSharePolicies(
  hub: HubContext,
  att: ControlAttachment,
  visibility: string,
  domains: string[],
  e2ee: boolean,
  wrappedKeys: Record<string, string> | undefined,
  publicProfile: boolean,
  requireDomainAuth: boolean,
  authDomainName: string,
): void {
  if (!validateVisibility(visibility)) {
    throw newError(ErrBadRequest, "无效的可见范围");
  }
  if (visibility === VisibilityLinkOnly) {
    if (publicProfile) {
      throw newError(ErrPublicProfileNotAllowed);
    }
    if (requireDomainAuth) {
      throw newError(ErrBadRequest, "仅链接可见分享无法要求域密码校验");
    }
    return;
  }

  let hasPasswordDomain = false;
  let authDomainValid = authDomainName === "";
  for (const dn of domains) {
    if (!att.domains.includes(dn)) {
      throw newError(ErrDomainNotJoined);
    }
    const dom = hub.db.getDomain(dn);
    if (!dom) {
      throw newError(ErrDomainNotJoined);
    }
    if (dom.has_password) {
      hasPasswordDomain = true;
      if (dn === authDomainName) {
        authDomainValid = true;
      }
    } else if (e2ee) {
      throw newError(ErrE2EERequiresDomainPwd);
    }
    if (e2ee && (!wrappedKeys || !wrappedKeys[dn])) {
      throw newError(ErrBadRequest, `E2EE 域内分享缺少 wrapped_key: ${dn}`);
    }
  }
  if (publicProfile && (e2ee || requireDomainAuth || hasPasswordDomain)) {
    throw newError(ErrPublicProfileNotAllowed);
  }
  if (requireDomainAuth && (!hasPasswordDomain || !authDomainValid)) {
    throw newError(ErrBadRequest, "指定的校验域必须是已绑定且有密码的域");
  }
}

async function handleSharePublish(hub: HubContext, ws: WebSocket, att: ControlAttachment, env: Envelope): Promise<void> {
  const req = env.payload as SharePublishReq | undefined;
  if (!req || typeof req !== "object") {
    sendErr(ws, env.id, newError(ErrBadRequest), hub.now());
    return;
  }
  if (!req.share_id || !validateKind(req.kind)) {
    sendErr(ws, env.id, newError(ErrBadRequest, "share_id 或 kind 无效"), hub.now());
    return;
  }

  const domains = req.domains ?? [];
  const e2ee = Boolean(req.e2ee_enabled);
  const publicProfile = Boolean(req.public_profile_visible);
  const requireDomainAuth = Boolean(req.require_domain_auth);
  const authDomainName = req.auth_domain_name ?? "";
  validateSharePolicies(
    hub,
    att,
    req.visibility_mode,
    domains,
    e2ee,
    req.domain_wrapped_keys,
    publicProfile,
    requireDomainAuth,
    authDomainName,
  );

  const now = hub.now();
  const updatedAt = req.updated_at && req.updated_at > 0 ? req.updated_at : now;

  // E2EE 强制清空明文 title 与 sha256
  let title = req.title ?? "";
  let sha = req.sha256 ?? "";
  let manifestJSON = `{"entries":[]}`;
  if (e2ee) {
    title = "";
    sha = "";
    if (!req.encrypted_manifest) {
      sendErr(ws, env.id, newError(ErrBadRequest, "E2EE 分享必须提供 encrypted_manifest"), now);
      return;
    }
    manifestJSON = JSON.stringify({ v: 1, enc: req.encrypted_manifest });
  } else if (req.manifest) {
    manifestJSON = JSON.stringify(req.manifest);
  }

  let passcodeHash = "";
  if (req.passcode) {
    passcodeHash = await hashSecretPHC(req.passcode);
  }

  let cachedText: CachedTextRecord | null = null;
  if (req.kind === KindText && req.text_payload) {
    const tc = hub.cfg.text_cache;
    if (tc.enabled) {
      let blob: Uint8Array<ArrayBuffer>;
      try {
        blob = base64DecodeFlexible(req.text_payload.content_base64 ?? "");
      } catch {
        sendErr(ws, env.id, newError(ErrBadRequest, "text_payload base64 无效"), now);
        return;
      }
      if (tc.max_bytes > 0 && blob.byteLength > tc.max_bytes) {
        sendErr(ws, env.id, newError(ErrTextTooLarge), now);
        return;
      }
      cachedText = {
        share_id: req.share_id,
        content_blob: blob,
        content_size: blob.byteLength,
        mime_type: req.text_payload.mime_type || "text/plain; charset=utf-8",
        is_encrypted: Boolean(req.text_payload.is_encrypted) || e2ee,
        expires_at: req.expires_at ?? null,
      };
    }
  }

  const rec: ShareRecord = {
    share_id: req.share_id,
    share_token: randomToken(18),
    node_id: att.nodeId,
    nickname: att.nickname,
    kind: req.kind,
    title,
    total_size: req.total_size ?? 0,
    file_count: req.file_count ?? 0,
    sha256: sha,
    manifest_json: manifestJSON,
    visibility_mode: req.visibility_mode,
    public_profile_visible: publicProfile,
    e2ee_enabled: e2ee,
    passcode_hash: passcodeHash,
    require_domain_auth: requireDomainAuth,
    auth_domain_name: authDomainName,
    max_downloads: req.max_downloads ?? null,
    download_count: 0,
    text_cached: false,
    status: "active",
    created_at: now,
    updated_at: updatedAt,
    expired_at: null,
    expires_at: req.expires_at ?? null,
    domains,
    domain_wrapped_keys: req.domain_wrapped_keys ?? {},
  };

  const saved = hub.db.publishShare(rec, cachedText, hub.cfg.text_cache.total_quota_bytes);
  const resp: SharePublishResp = {
    share_id: saved.share_id,
    share_token: saved.share_token,
    share_base_url: `${att.origin}/s/${saved.share_token}`,
    text_cached: saved.text_cached,
    status: saved.status,
    updated_at: saved.updated_at,
  };
  sendOK(ws, env.id, resp, now);

  if (saved.visibility_mode !== VisibilityLinkOnly) {
    for (const dn of saved.domains) {
      hub.broadcastDomain(dn, att.nodeId, MsgShareUpsert, {
        domain_name: dn,
        share: hub.toDomainShareView(saved, dn, att.origin),
      });
    }
  }
  void hub.scheduleGCAlarm();
}

async function handleShareUpdate(hub: HubContext, ws: WebSocket, att: ControlAttachment, env: Envelope): Promise<void> {
  const req = env.payload as ShareUpdateReq | undefined;
  if (!req || typeof req !== "object") {
    sendErr(ws, env.id, newError(ErrBadRequest), hub.now());
    return;
  }
  const cur = hub.db.getShareByID(req.share_id);
  if (!cur) {
    sendErr(ws, env.id, newError(ErrShareNotFound), hub.now());
    return;
  }
  if (cur.node_id !== att.nodeId) {
    sendErr(ws, env.id, newError(ErrForbidden), hub.now());
    return;
  }

  validateSharePolicies(
    hub,
    att,
    req.visibility_mode,
    req.domains ?? [],
    cur.e2ee_enabled,
    req.domain_wrapped_keys,
    Boolean(req.public_profile_visible),
    Boolean(req.require_domain_auth),
    req.auth_domain_name ?? "",
  );

  let passcodeHash: string | null = null;
  if (req.passcode !== undefined && req.passcode !== null) {
    passcodeHash = req.passcode === "" ? "" : await hashSecretPHC(req.passcode);
  }
  const now = hub.now();
  const updateReq: ShareUpdateReq = {
    ...req,
    updated_at: req.updated_at && req.updated_at > 0 ? req.updated_at : now,
  };
  const { oldDomains, updated } = hub.db.updateShare(att.nodeId, updateReq, passcodeHash);

  const resp: SharePublishResp = {
    share_id: updated.share_id,
    share_token: updated.share_token,
    share_base_url: `${att.origin}/s/${updated.share_token}`,
    text_cached: updated.text_cached,
    status: updated.status,
    updated_at: updated.updated_at,
  };
  sendOK(ws, env.id, resp, now);

  const newSet = new Set(updated.domains);
  for (const dn of updated.domains) {
    hub.broadcastDomain(dn, att.nodeId, MsgShareUpsert, {
      domain_name: dn,
      share: hub.toDomainShareView(updated, dn, att.origin),
    });
  }
  for (const dn of oldDomains) {
    if (!newSet.has(dn)) {
      hub.broadcastDomain(dn, att.nodeId, MsgShareRemove, {
        domain_name: dn,
        share_id: updated.share_id,
      });
    }
  }
}

function handleShareRenew(hub: HubContext, ws: WebSocket, att: ControlAttachment, env: Envelope): void {
  const req = env.payload as ShareRenewReq | undefined;
  if (!req || typeof req !== "object") {
    sendErr(ws, env.id, newError(ErrBadRequest), hub.now());
    return;
  }
  const now = hub.now();
  const renewReq: ShareRenewReq = {
    ...req,
    updated_at: req.updated_at && req.updated_at > 0 ? req.updated_at : now,
  };

  let cachedText: CachedTextRecord | null = null;
  if (renewReq.text_payload) {
    const tc = hub.cfg.text_cache;
    if (tc.enabled) {
      let blob: Uint8Array<ArrayBuffer> | null = null;
      try {
        blob = base64DecodeFlexible(renewReq.text_payload.content_base64 ?? "");
      } catch {
        blob = null;
      }
      if (blob !== null) {
        if (tc.max_bytes > 0 && blob.byteLength > tc.max_bytes) {
          sendErr(ws, env.id, newError(ErrTextTooLarge), now);
          return;
        }
        cachedText = {
          share_id: renewReq.share_id,
          content_blob: blob,
          content_size: blob.byteLength,
          mime_type: renewReq.text_payload.mime_type || "text/plain; charset=utf-8",
          is_encrypted: Boolean(renewReq.text_payload.is_encrypted),
          expires_at: renewReq.expires_at ?? null,
        };
      }
    }
  }

  const renewed = hub.db.renewShare(att.nodeId, renewReq, cachedText, hub.cfg.text_cache.total_quota_bytes);
  const resp: SharePublishResp = {
    share_id: renewed.share_id,
    share_token: renewed.share_token,
    share_base_url: `${att.origin}/s/${renewed.share_token}`,
    text_cached: renewed.text_cached,
    status: renewed.status,
    updated_at: renewed.updated_at,
  };
  sendOK(ws, env.id, resp, now);

  for (const dn of renewed.domains) {
    hub.broadcastDomain(dn, att.nodeId, MsgShareUpsert, {
      domain_name: dn,
      share: hub.toDomainShareView(renewed, dn, att.origin),
    });
  }
  void hub.scheduleGCAlarm();
}

function handleShareDelete(hub: HubContext, ws: WebSocket, att: ControlAttachment, env: Envelope): void {
  const req = env.payload as ShareDeleteReq | undefined;
  if (!req || typeof req !== "object" || !req.share_id) {
    sendErr(ws, env.id, newError(ErrBadRequest), hub.now());
    return;
  }
  const { domains, shareToken } = hub.db.deleteShare(att.nodeId, req.share_id);
  if (shareToken) {
    hub.db.revokeTicketsByShareToken(shareToken);
  }
  for (const dn of domains) {
    hub.broadcastDomain(dn, att.nodeId, MsgShareRemove, {
      domain_name: dn,
      share_id: req.share_id,
    });
  }
  sendOK(ws, env.id, { share_id: req.share_id }, hub.now());
}

function handleShareSync(hub: HubContext, ws: WebSocket, att: ControlAttachment, env: Envelope): void {
  const req = env.payload as ShareSyncReq | undefined;
  if (!req || typeof req !== "object") {
    sendErr(ws, env.id, newError(ErrBadRequest), hub.now());
    return;
  }
  const items = req.items ?? [];
  if (items.length > MaxSyncBatchSize) {
    sendErr(ws, env.id, newError(ErrBadRequest, "单批 share.sync 最多 500 条"), hub.now());
    return;
  }
  const resp = hub.db.syncShares(att.nodeId, items);
  sendOK(ws, env.id, resp, hub.now());
}

function handleDownloadAcquire(hub: HubContext, ws: WebSocket, att: ControlAttachment, env: Envelope): void {
  const req = env.payload as ShareDownloadAcquireReq | undefined;
  if (!req || typeof req !== "object" || !req.share_id) {
    sendErr(ws, env.id, newError(ErrBadRequest), hub.now());
    return;
  }
  const { exhausted, shareToken, domains } = hub.db.acquireDownload(
    att.nodeId,
    req.share_id,
    req.transfer_id ?? "",
    hub.now(),
  );
  sendOK(ws, env.id, { acquired: true, exhausted }, hub.now());
  if (exhausted) {
    hub.notifyExpired([
      {
        share_id: req.share_id,
        share_token: shareToken,
        reason: "download_limit_reached",
        domains,
      },
    ]);
  }
}

function handleDownloadRelease(hub: HubContext, ws: WebSocket, att: ControlAttachment, env: Envelope): void {
  const req = env.payload as ShareDownloadReleaseReq | undefined;
  if (!req || typeof req !== "object" || !req.share_id) {
    sendErr(ws, env.id, newError(ErrBadRequest), hub.now());
    return;
  }
  hub.db.releaseDownload(att.nodeId, req.share_id, req.transfer_id ?? "");
  sendOK(ws, env.id, { released: true }, hub.now());
}

function handleRTCSDP(hub: HubContext, ws: WebSocket, att: ControlAttachment, env: Envelope): void {
  const p = env.payload as RTCSDPPayload | undefined;
  if (!p || typeof p !== "object" || !p.target_node_id) {
    sendErr(ws, env.id, newError(ErrBadRequest), hub.now());
    return;
  }
  const forwarded: RTCSDPPayload = { ...p, from_id: att.nodeId };
  hub.routeRTC(p.target_node_id, env.type, forwarded);
  sendOK(ws, env.id, { forwarded: true }, hub.now());
}

function handleDirectSignal(hub: HubContext, ws: WebSocket, att: ControlAttachment, env: Envelope): void {
  const p = env.payload as DirectSignalPayload | undefined;
  if (!p || typeof p !== "object" || !p.target_node_id) {
    sendErr(ws, env.id, newError(ErrBadRequest), hub.now());
    return;
  }
  const forwarded: DirectSignalPayload = { ...p, from_id: att.nodeId };
  hub.routeRTC(p.target_node_id, env.type, forwarded);
  sendOK(ws, env.id, { forwarded: true }, hub.now());
}

function handleRTCICE(hub: HubContext, ws: WebSocket, att: ControlAttachment, env: Envelope): void {
  const p = env.payload as RTCICEPayload | undefined;
  if (!p || typeof p !== "object" || !p.target_node_id) {
    sendErr(ws, env.id, newError(ErrBadRequest), hub.now());
    return;
  }
  const forwarded: RTCICEPayload = { ...p, from_id: att.nodeId };
  try {
    hub.routeRTC(p.target_node_id, env.type, forwarded);
  } catch {
    // 对齐 Go hub.go：ICE 转发失败不中断控制面响应
  }
  sendOK(ws, env.id, { forwarded: true }, hub.now());
}

function handleRelayRequest(hub: HubContext, ws: WebSocket, _att: ControlAttachment, env: Envelope): void {
  const req = env.payload as RelayRequestReq | undefined;
  if (!req || typeof req !== "object" || !req.share_id) {
    sendErr(ws, env.id, newError(ErrBadRequest), hub.now());
    return;
  }
  const sh = hub.db.getShareByID(req.share_id);
  if (!sh) {
    sendErr(ws, env.id, newError(ErrShareNotFound), hub.now());
    return;
  }
  checkShareActive(sh, hub.now());
  if (!hub.isNodeOnline(sh.node_id)) {
    sendErr(ws, env.id, newError(ErrPublisherOffline), hub.now());
    return;
  }
  const rs = hub.relay.createSession(sh.share_id, sh.share_token, sh.node_id, RelayModeWSTunnel);
  const openEvt: RelayOpenEvent = {
    relay_session_id: rs.session_id,
    publisher_ticket: rs.publisher_ticket,
    share_id: sh.share_id,
    share_token: sh.share_token,
    mode: RelayModeWSTunnel,
    file_idx: null,
    zip: false,
    range: "",
    expires_in_sec: DefaultRelayTicketTTLSec,
  };
  try {
    hub.sendToNode(sh.node_id, MsgRelayOpen, openEvt);
  } catch {
    // 对齐 Go hub.go 行为
  }
  const resp: RelaySessionResp = {
    relay_session_id: rs.session_id,
    receiver_ticket: rs.receiver_ticket,
    ws_path: `/api/v1/relay/${rs.session_id}`,
    expires_in_sec: DefaultRelayTicketTTLSec,
  };
  sendOK(ws, env.id, resp, hub.now());
}
