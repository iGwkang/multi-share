// 公共 REST API 与访客 WebRTC 信令 WS 处理器（严格对齐 internal/server/api/api.go）。

import { buildCapabilities, extractClientIP, isSecureRequest, resolveCanonicalOrigin } from "../config";
import { base64StdEncode, base64UrlDecode, randomToken } from "../crypto/encoding";
import { verifySecretPHC } from "../crypto/password";
import {
  ErrBadRequest,
  ErrDomainAuthRequired,
  ErrDomainInvalidPassword,
  ErrP2PFailedRelayDisabled,
  ErrPasscodeInvalid,
  ErrPasscodeRequired,
  ErrPublisherOffline,
  ErrRateLimited,
  ErrRelayFileTooLarge,
  ErrShareNotFound,
  ErrTicketInvalidOrExpired,
  newError,
} from "../protocol/errors";
import {
  DefaultAccessTicketTTLSec,
  DefaultRelayTicketTTLSec,
  MsgDirectAnswer,
  MsgDirectOffer,
  MsgRelayOpen,
  MsgRTCAnswer,
  MsgRTCICE,
  MsgRTCOffer,
  MsgWSAuth,
  RelayModeHTTPStream,
  RelayModeWSTunnel,
  type DirectSignalPayload,
  type EncryptedManifestWrapper,
  type Envelope,
  type Manifest,
  type PublicInfoResp,
  type PublicProfileItem,
  type PublicProfileResp,
  type PublicShareResp,
  type PublicTextResp,
  type PublicVerifyReq,
  type PublicVerifyResp,
  type RelayOpenEvent,
  type RelaySessionResp,
  type RTCICEPayload,
  type RTCSDPPayload,
} from "../protocol/types";
import { checkShareActive, type ShareRecord } from "../storage/db";
import {
  errorResponse,
  jsonResponse,
  parseCookies,
  readJSONBody,
  sendEvent,
  serializeCookie,
  toProtocolError,
  type GuestAttachment,
  type HubContext,
} from "./context";

export const TICKET_COOKIE_NAME = "mshare_ticket";

function extractTicket(request: Request): string {
  const auth = request.headers.get("Authorization") ?? "";
  if (auth.startsWith("Bearer ")) {
    return auth.slice(7).trim();
  }
  const cookies = parseCookies(request);
  return cookies[TICKET_COOKIE_NAME] ?? "";
}

function requiresAuth(rec: ShareRecord): boolean {
  return rec.passcode_hash !== "" || rec.require_domain_auth;
}

export function handlePublicInfo(hub: HubContext, request: Request): Response {
  const caps = buildCapabilities(hub.cfg, hub.version);
  const resp: PublicInfoResp = {
    server_version: caps.server_version,
    canonical_server_origin: resolveCanonicalOrigin(hub.cfg, request),
    relay_enabled: caps.relay_enabled,
    relay_max_file_bytes: caps.relay_max_file_bytes,
    text_cache_enabled: caps.text_cache_enabled,
    text_cache_max_bytes: caps.text_cache_max_bytes,
    requires_server_token: hub.cfg.auth.server_token !== "",
    ice_servers: caps.ice_servers,
  };
  return jsonResponse(200, resp);
}

export function handlePublicShareMeta(hub: HubContext, request: Request, token: string): Response {
  const rec = hub.db.getShareByToken(token);
  const now = hub.now();
  checkShareActive(rec, now);
  const share = rec!;

  const caps = buildCapabilities(hub.cfg, hub.version);
  const lookup = hub.db.lookupTicket(extractTicket(request), token, now);
  const unlocked = !requiresAuth(share) || lookup.ok;

  const resp: PublicShareResp = {
    share_token: share.share_token,
    publisher_online: hub.isNodeOnline(share.node_id),
    kind: share.kind,
    title: "",
    total_size: share.total_size,
    file_count: share.file_count,
    e2ee_enabled: share.e2ee_enabled,
    ...(share.e2ee_enabled && Object.keys(share.domain_wrapped_keys).length > 0
      ? { domain_key_unlock_available: true }
      : {}),
    text_cached: share.text_cached,
    passcode_required: share.passcode_hash !== "",
    domain_auth_required: share.require_domain_auth,
    unlocked,
    ...(share.max_downloads !== null ? { max_downloads: share.max_downloads } : {}),
    download_count: share.download_count,
    created_at: share.created_at,
    ...(share.expires_at !== null ? { expires_at: share.expires_at } : {}),
    relay_enabled: caps.relay_enabled,
    relay_max_file_bytes: caps.relay_max_file_bytes,
    canonical_server_origin: resolveCanonicalOrigin(hub.cfg, request),
    ice_servers: caps.ice_servers,
  };

  // 仅在解锁后才暴露分享 ID、发布者信息、标题与清单（未鉴权绝不泄露私有域名列表）
  if (unlocked) {
    resp.share_id = share.share_id;
    resp.publisher_node_id = share.node_id;
    resp.publisher_nickname = share.nickname;
    resp.title = share.title;
    if (share.sha256) {
      resp.sha256 = share.sha256;
    }
    if (share.e2ee_enabled) {
      try {
        const wrap = JSON.parse(share.manifest_json) as EncryptedManifestWrapper;
        if (wrap && typeof wrap.enc === "string" && wrap.enc) {
          resp.encrypted_manifest = wrap.enc;
        }
      } catch {
        // 忽略非法 JSON
      }
      if (lookup.verifiedDomain && share.domain_wrapped_keys[lookup.verifiedDomain]) {
        resp.wrapped_key = share.domain_wrapped_keys[lookup.verifiedDomain];
        resp.wrapped_domain = lookup.verifiedDomain;
      }
    } else {
      try {
        const m = JSON.parse(share.manifest_json) as Manifest;
        resp.manifest = m;
      } catch {
        // 忽略非法 JSON
      }
    }
  }
  return jsonResponse(200, resp);
}

export async function handlePublicShareVerify(hub: HubContext, request: Request, token: string): Promise<Response> {
  const now = hub.now();
  const ip = extractClientIP(request);
  if (!hub.db.allowRateLimit(ip, hub.cfg.auth.auth_rate_limit_per_min, now)) {
    return errorResponse(newError(ErrRateLimited));
  }

  const rec = hub.db.getShareByToken(token);
  checkShareActive(rec, now);
  const share = rec!;

  const req = await readJSONBody<PublicVerifyReq>(request);
  if (share.passcode_hash !== "") {
    if (!req.passcode) {
      return errorResponse(newError(ErrPasscodeRequired));
    }
    const ok = await verifySecretPHC(req.passcode, share.passcode_hash);
    if (!ok) {
      return errorResponse(newError(ErrPasscodeInvalid));
    }
  }

  let verifiedDomain = "";
  let wrappedKey = "";
  const needDomainVerify =
    share.require_domain_auth ||
    (share.e2ee_enabled && Object.keys(share.domain_wrapped_keys).length > 0 && Boolean(req.domain_name));
  if (needDomainVerify) {
    if (!req.domain_name || !req.domain_auth_key) {
      return errorResponse(newError(ErrDomainAuthRequired));
    }
    const allowed =
      share.require_domain_auth && share.auth_domain_name !== ""
        ? req.domain_name === share.auth_domain_name
        : share.domains.includes(req.domain_name);
    if (!allowed) {
      return errorResponse(newError(ErrDomainInvalidPassword));
    }
    const dom = hub.db.getDomain(req.domain_name);
    if (!dom || !dom.has_password) {
      return errorResponse(newError(ErrDomainInvalidPassword));
    }
    let rawKey: Uint8Array;
    try {
      rawKey = base64UrlDecode(req.domain_auth_key);
    } catch {
      return errorResponse(newError(ErrDomainInvalidPassword));
    }
    if (rawKey.length !== 32 || !(await verifySecretPHC(rawKey, dom.password_hash))) {
      return errorResponse(newError(ErrDomainInvalidPassword));
    }
    verifiedDomain = req.domain_name;
    if (share.e2ee_enabled && share.domain_wrapped_keys[verifiedDomain]) {
      wrappedKey = share.domain_wrapped_keys[verifiedDomain];
    }
  }

  const ticket = randomToken(32);
  const expMs = now + DefaultAccessTicketTTLSec * 1000;
  hub.db.issueTicket(ticket, token, verifiedDomain, expMs);
  void hub.scheduleGCAlarm();

  const setCookie = serializeCookie(TICKET_COOKIE_NAME, ticket, {
    path: `/api/v1/public/shares/${token}`,
    httpOnly: true,
    sameSite: "Strict",
    secure: isSecureRequest(request, hub.cfg),
    maxAge: DefaultAccessTicketTTLSec,
  });

  const resp: PublicVerifyResp = {
    access_ticket: ticket,
    expires_at: expMs,
    scope: ["meta", "text", "signal", "download", "relay"],
    ...(wrappedKey
      ? {
          share_id: share.share_id,
          wrapped_key: wrappedKey,
          wrapped_domain: verifiedDomain,
        }
      : {}),
  };
  return jsonResponse(200, resp, { "Set-Cookie": setCookie });
}

export function handlePublicShareText(hub: HubContext, request: Request, token: string): Response {
  const rec = hub.db.getShareByToken(token);
  const now = hub.now();
  checkShareActive(rec, now);
  const share = rec!;

  if (requiresAuth(share) && !hub.db.lookupTicket(extractTicket(request), token, now).ok) {
    return errorResponse(newError(ErrTicketInvalidOrExpired));
  }
  const ct = hub.db.getCachedText(share.share_id);
  if (!ct) {
    if (!hub.isNodeOnline(share.node_id)) {
      return errorResponse(newError(ErrPublisherOffline));
    }
    return errorResponse(newError(ErrShareNotFound, "该文本未在服务端暂存，请通过 P2P 获取"));
  }
  const resp: PublicTextResp = {
    content_base64: base64StdEncode(ct.content_blob),
    mime_type: ct.mime_type,
    is_encrypted: ct.is_encrypted,
    content_size: ct.content_size,
  };
  return jsonResponse(200, resp);
}

export async function handlePublicShareDownload(hub: HubContext, request: Request, token: string): Promise<Response> {
  const rec = hub.db.getShareByToken(token);
  const now = hub.now();
  checkShareActive(rec, now);
  const share = rec!;

  if (requiresAuth(share) && !hub.db.lookupTicket(extractTicket(request), token, now).ok) {
    return errorResponse(newError(ErrTicketInvalidOrExpired));
  }
  const rc = hub.cfg.relay;
  if (!rc.enabled) {
    return errorResponse(newError(ErrP2PFailedRelayDisabled));
  }
  if (share.e2ee_enabled) {
    return errorResponse(newError(ErrBadRequest, "E2EE 分享请通过 /relay-sessions 进行密文流式下载"));
  }
  if (!hub.isNodeOnline(share.node_id)) {
    return errorResponse(newError(ErrPublisherOffline));
  }

  const url = new URL(request.url);
  const fileIdxRaw = url.searchParams.get("file_idx") ?? "";
  if (rc.max_file_bytes > 0 && share.total_size > rc.max_file_bytes && !fileIdxRaw) {
    return errorResponse(newError(ErrRelayFileTooLarge));
  }

  let fileIdx: number | null = null;
  if (fileIdxRaw !== "") {
    if (!/^\d+$/.test(fileIdxRaw)) {
      return errorResponse(newError(ErrBadRequest, "file_idx 无效"));
    }
    fileIdx = Number.parseInt(fileIdxRaw, 10);
  }
  const zipMode = url.searchParams.get("zip") === "1";

  let transferID = "";
  let exhausted = false;
  let expDomains: string[] = [];
  if (share.max_downloads !== null) {
    transferID = randomToken(12);
    const acq = hub.db.acquireDownload(share.node_id, share.share_id, transferID, now);
    exhausted = acq.exhausted;
    expDomains = acq.domains;
  }

  let rs;
  try {
    rs = hub.relay.createSession(share.share_id, share.share_token, share.node_id, RelayModeHTTPStream);
  } catch (err) {
    if (transferID) {
      hub.db.releaseDownload(share.node_id, share.share_id, transferID);
    }
    return errorResponse(toProtocolError(err));
  }

  const openEvt: RelayOpenEvent = {
    relay_session_id: rs.session_id,
    publisher_ticket: rs.publisher_ticket,
    share_id: share.share_id,
    share_token: share.share_token,
    mode: RelayModeHTTPStream,
    file_idx: fileIdx,
    zip: zipMode,
    range: request.headers.get("Range") ?? "",
    expires_in_sec: DefaultRelayTicketTTLSec,
  };
  try {
    hub.sendToNode(share.node_id, MsgRelayOpen, openEvt);
  } catch (err) {
    hub.relay.deleteSession(rs.session_id);
    if (transferID) {
      hub.db.releaseDownload(share.node_id, share.share_id, transferID);
    }
    return errorResponse(toProtocolError(err));
  }

  try {
    const response = await hub.relay.streamToHTTP(rs, () => {
      if (exhausted) {
        hub.notifyExpired([
          {
            share_id: share.share_id,
            share_token: share.share_token,
            reason: "download_limit_reached",
            domains: expDomains,
          },
        ]);
      }
    });
    return response;
  } catch (err) {
    if (transferID) {
      hub.db.releaseDownload(share.node_id, share.share_id, transferID);
    }
    return errorResponse(toProtocolError(err));
  }
}

export function handleCreateRelaySession(hub: HubContext, request: Request, token: string): Response {
  const rec = hub.db.getShareByToken(token);
  const now = hub.now();
  checkShareActive(rec, now);
  const share = rec!;

  if (requiresAuth(share) && !hub.db.lookupTicket(extractTicket(request), token, now).ok) {
    return errorResponse(newError(ErrTicketInvalidOrExpired));
  }
  if (!hub.cfg.relay.enabled) {
    return errorResponse(newError(ErrP2PFailedRelayDisabled));
  }
  if (!hub.isNodeOnline(share.node_id)) {
    return errorResponse(newError(ErrPublisherOffline));
  }

  const rs = hub.relay.createSession(share.share_id, share.share_token, share.node_id, RelayModeWSTunnel);
  const openEvt: RelayOpenEvent = {
    relay_session_id: rs.session_id,
    publisher_ticket: rs.publisher_ticket,
    share_id: share.share_id,
    share_token: share.share_token,
    mode: RelayModeWSTunnel,
    file_idx: null,
    zip: false,
    range: "",
    expires_in_sec: DefaultRelayTicketTTLSec,
  };
  try {
    hub.sendToNode(share.node_id, MsgRelayOpen, openEvt);
  } catch (err) {
    hub.relay.deleteSession(rs.session_id);
    return errorResponse(toProtocolError(err));
  }

  const resp: RelaySessionResp = {
    relay_session_id: rs.session_id,
    receiver_ticket: rs.receiver_ticket,
    ws_path: `/api/v1/relay/${rs.session_id}`,
    expires_in_sec: DefaultRelayTicketTTLSec,
  };
  return jsonResponse(200, resp);
}

export function handleGuestSignalUpgrade(hub: HubContext, request: Request, token: string): Response {
  const rec = hub.db.getShareByToken(token);
  const now = hub.now();
  try {
    checkShareActive(rec, now);
  } catch {
    return errorResponse(newError(ErrShareNotFound));
  }
  const share = rec!;

  const upgrade = request.headers.get("Upgrade");
  if (!upgrade || upgrade.toLowerCase() !== "websocket") {
    return errorResponse(newError(ErrBadRequest, "需要 WebSocket 升级请求"));
  }

  const ticket = extractTicket(request);
  const preAuthed = !requiresAuth(share) || hub.db.lookupTicket(ticket, token, now).ok;

  const guestId = `guest_${randomToken(12)}`;
  const pair = new WebSocketPair();
  const client = pair[0];
  const server = pair[1];

  const att: GuestAttachment = {
    kind: "guest",
    guestId,
    shareId: share.share_id,
    shareToken: token,
    publisherNodeId: share.node_id,
    authed: preAuthed,
    authDeadlineMs: now + 5_000,
  };
  hub.acceptWebSocket(server, ["guest", `guest:${guestId}`], att);
  return new Response(null, { status: 101, webSocket: client });
}

export function handleGuestSignalMessage(
  hub: HubContext,
  ws: WebSocket,
  att: GuestAttachment,
  rawMessage: string | ArrayBuffer,
): void {
  if (typeof rawMessage !== "string") return;
  const now = hub.now();

  if (!att.authed) {
    if (now > att.authDeadlineMs) {
      sendEvent(ws, "error", newError(ErrTicketInvalidOrExpired).toJSON(), now);
      ws.close(1008, "auth timeout");
      return;
    }
    let authMsg: { type?: string; ticket?: string };
    try {
      authMsg = JSON.parse(rawMessage) as { type?: string; ticket?: string };
    } catch {
      sendEvent(ws, "error", newError(ErrTicketInvalidOrExpired).toJSON(), now);
      ws.close(1008, "invalid auth frame");
      return;
    }
    if (
      authMsg.type !== MsgWSAuth ||
      !authMsg.ticket ||
      !hub.db.lookupTicket(authMsg.ticket, att.shareToken, now).ok
    ) {
      sendEvent(ws, "error", newError(ErrTicketInvalidOrExpired).toJSON(), now);
      ws.close(1008, "invalid ticket");
      return;
    }
    att.authed = true;
    hub.setAttachment(ws, att);
    return;
  }

  let env: Envelope;
  try {
    env = JSON.parse(rawMessage) as Envelope;
  } catch {
    ws.close(1008, "invalid json");
    return;
  }

  switch (env.type) {
    case MsgRTCOffer:
    case MsgRTCAnswer: {
      const p = env.payload as RTCSDPPayload | undefined;
      if (!p || typeof p !== "object") return;
      const out: RTCSDPPayload = {
        ...p,
        share_id: att.shareId,
        from_id: att.guestId,
        target_node_id: att.publisherNodeId,
      };
      try {
        hub.sendToNode(att.publisherNodeId, env.type, out);
      } catch (err) {
        sendEvent(ws, "error", toProtocolError(err).toJSON(), now);
      }
      return;
    }
    case MsgRTCICE: {
      const p = env.payload as RTCICEPayload | undefined;
      if (!p || typeof p !== "object") return;
      const out: RTCICEPayload = {
        ...p,
        share_id: att.shareId,
        from_id: att.guestId,
        target_node_id: att.publisherNodeId,
      };
      try {
        hub.sendToNode(att.publisherNodeId, env.type, out);
      } catch {
        // 对齐 Go api.go 行为
      }
      return;
    }
    case MsgDirectOffer:
    case MsgDirectAnswer: {
      const p = env.payload as DirectSignalPayload | undefined;
      if (!p || typeof p !== "object") return;
      const out: DirectSignalPayload = {
        ...p,
        share_id: att.shareId,
        from_id: att.guestId,
        target_node_id: att.publisherNodeId,
      };
      try {
        hub.sendToNode(att.publisherNodeId, env.type, out);
      } catch (err) {
        sendEvent(ws, "error", toProtocolError(err).toJSON(), now);
      }
      return;
    }
  }
}

export function handlePublicProfile(hub: HubContext, request: Request, profileToken: string): Response {
  const node = hub.db.getNodeByProfileToken(profileToken);
  if (!node) {
    return errorResponse(newError(ErrShareNotFound, "个人主页不存在"));
  }
  const now = hub.now();
  const list = hub.db.listPublicProfileShares(profileToken, now);
  const origin = resolveCanonicalOrigin(hub.cfg, request);
  const online = hub.isNodeOnline(node.node_id);

  const items: PublicProfileItem[] = list.map((s) => ({
    share_token: s.share_token,
    share_base_url: `${origin}/s/${s.share_token}`,
    kind: s.kind,
    title: s.title,
    total_size: s.total_size,
    file_count: s.file_count,
    text_cached: s.text_cached,
    has_passcode: s.passcode_hash !== "",
    online,
    created_at: s.created_at,
    ...(s.expires_at !== null ? { expires_at: s.expires_at } : {}),
  }));

  const resp: PublicProfileResp = {
    public_profile_token: node.public_profile_token,
    nickname: node.nickname,
    online,
    items,
  };
  return jsonResponse(200, resp);
}
