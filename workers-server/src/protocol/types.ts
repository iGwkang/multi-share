// 控制面与 HTTP REST 协议类型及常量定义。
// 必须与 pkg/protocol/types.go 保持严格同步（由 scripts/check-parity.mjs 校验）。

import { ErrBadRequest, newError, type ProtocolErrorJSON } from "./errors";

export const ProtocolVersion = 1;

// 分享类型常量
export const KindFile = "file";
export const KindMultiFile = "multi_file";
export const KindFolder = "folder";
export const KindText = "text";

// 分享可见范围常量
export const VisibilityAllDomains = "all_domains";
export const VisibilitySelectedDomains = "selected_domains";
export const VisibilityLinkOnly = "link_only";

// 分享生命周期状态常量
export const ShareStatusActive = "active";
export const ShareStatusExpired = "expired";

// 中转模式常量
export const RelayModeHTTPStream = "http_stream";
export const RelayModeWSTunnel = "ws_tunnel";

// 控制面消息类型常量
export const MsgResp = "resp";

export const MsgClientHello = "client.hello";
export const MsgServerChall = "server.challenge";
export const MsgClientAuth = "client.auth";
export const MsgServerWelcome = "server.welcome";
export const MsgPing = "ping";
export const MsgPong = "pong";
export const MsgClientGoodbye = "client.goodbye";

export const MsgDomainJoin = "domain.join";
export const MsgDomainLeave = "domain.leave";
export const MsgDomainPeersSnapshot = "domain.peers.snapshot";
export const MsgPeerOnline = "peer.online";
export const MsgPeerOffline = "peer.offline";

export const MsgSharePublish = "share.publish";
export const MsgShareUpdate = "share.update";
export const MsgShareRenew = "share.renew";
export const MsgShareDelete = "share.delete";
export const MsgShareSync = "share.sync";
export const MsgShareDownloadAcquire = "share.download_acquire";
export const MsgShareDownloadRelease = "share.download_release";
export const MsgShareUpsert = "share.upsert";
export const MsgShareRemove = "share.remove";
export const MsgShareExpired = "share.expired";

export const MsgServerCapabilitiesUpdated = "server.capabilities.updated";

export const MsgRTCOffer = "rtc.offer";
export const MsgRTCAnswer = "rtc.answer";
export const MsgRTCICE = "rtc.ice";
export const MsgDirectOffer = "direct.offer";
export const MsgDirectAnswer = "direct.answer";
export const MsgRelayRequest = "relay.request";
export const MsgRelayOpen = "relay.open";

export const MsgWSAuth = "ws.auth";
export const MsgRelayAuth = "relay.auth";

// 限制常量
export const DefaultHandshakeNonceTTLSec = 60;
export const MaxClockSkewMs = 300_000; // ±5 分钟
export const DefaultAccessTicketTTLSec = 900; // 15 分钟
export const DefaultRelayTicketTTLSec = 30; // 30 秒
export const MaxSyncBatchSize = 500;
export const DefaultTextCacheMaxBytes = 1048576; // 1 MiB
export const MaxDomainNameRunes = 64;
export const DefaultHeartbeatTimeoutMs = 90_000;

export interface Envelope<T = unknown> {
  v: number;
  id?: string;
  type: string;
  ts: number;
  ok?: boolean;
  error?: ProtocolErrorJSON;
  payload?: T;
}

// 去除域名首尾空白并校验长度与禁用字符（按 Unicode 码点计数，与 Go utf8.RuneCountInString 一致）。
export function normalizeAndValidateDomain(raw: string): string {
  const name = raw.trim();
  const chars = [...name];
  if (chars.length < 1 || chars.length > MaxDomainNameRunes) {
    throw newError(ErrBadRequest, "域名长度必须在 1 到 64 个字符之间");
  }
  for (const ch of chars) {
    const cp = ch.codePointAt(0) ?? 0;
    if (cp < 0x20 || cp === 0x7f || ch === "/" || ch === "\\" || ch === "?" || ch === "#") {
      throw newError(ErrBadRequest, "域名包含非法字符（不允许控制字符及 / \\ ? #）");
    }
  }
  return name;
}

export function validateKind(kind: string): boolean {
  return kind === KindFile || kind === KindMultiFile || kind === KindFolder || kind === KindText;
}

export function validateVisibility(mode: string): boolean {
  return mode === VisibilityAllDomains || mode === VisibilitySelectedDomains || mode === VisibilityLinkOnly;
}

export interface ICEServer {
  urls: string[];
  username?: string;
  credential?: string;
}

export interface ServerCapabilities {
  server_version: string;
  relay_enabled: boolean;
  relay_max_file_bytes: number;
  relay_per_conn_bps: number;
  text_cache_enabled: boolean;
  text_cache_max_bytes: number;
  domain_allow_public_create: boolean;
  ice_servers: ICEServer[];
}

export interface ClientHello {
  client_version?: string;
  platform?: string;
  nickname?: string;
  public_key?: string;
}

export interface ServerChallenge {
  nonce: string;
  server_time: number;
  canonical_server_origin: string;
  nonce_ttl_sec: number;
}

export interface ClientAuth {
  node_id: string;
  public_key: string;
  nickname?: string;
  platform?: string;
  ts: number;
  signature: string;
  public_profile_token?: string;
}

export interface ServerWelcome {
  node_id: string;
  public_profile_token: string;
  canonical_server_origin: string;
  capabilities: ServerCapabilities;
}

export interface PingPayload {
  seq?: number;
}

export interface PongPayload {
  seq: number;
  server_time: number;
}

export interface DomainJoinReq {
  domain_name: string;
  has_password?: boolean;
  domain_auth_key?: string;
}

export interface PeerInfo {
  node_id: string;
  nickname: string;
  platform: string;
}

export interface DomainJoinResp {
  domain_name: string;
  has_password: boolean;
  created: boolean;
  peers: PeerInfo[];
  shares: DomainShareView[];
}

export interface DomainLeaveReq {
  domain_name: string;
}

export interface PeerOnlineEvent {
  domain_name: string;
  node_id: string;
  nickname: string;
  platform: string;
}

export interface PeerOfflineEvent {
  domain_name: string;
  node_id: string;
}

export interface ManifestEntry {
  index: number;
  path: string;
  size: number;
  mime?: string;
  sha256?: string;
}

export interface Manifest {
  title?: string;
  sha256?: string;
  stream_prefix?: string;
  entries: ManifestEntry[];
}

export interface EncryptedManifestWrapper {
  v: number;
  enc: string;
}

export interface TextPayload {
  content_base64: string;
  mime_type?: string;
  is_encrypted?: boolean;
}

export interface DomainShareView {
  share_id: string;
  share_token: string;
  share_base_url: string;
  node_id: string;
  nickname: string;
  publisher_online: boolean;
  kind: string;
  title: string;
  total_size: number;
  file_count: number;
  sha256?: string;
  manifest_json: string;
  e2ee_enabled: boolean;
  wrapped_key?: string;
  has_passcode: boolean;
  require_domain_auth: boolean;
  max_downloads?: number;
  download_count: number;
  text_cached: boolean;
  created_at: number;
  updated_at: number;
  expires_at?: number;
}

export interface SharePublishReq {
  share_id: string;
  kind: string;
  title?: string;
  total_size?: number;
  file_count?: number;
  sha256?: string;
  manifest?: Manifest | null;
  visibility_mode: string;
  domains?: string[];
  public_profile_visible?: boolean;
  e2ee_enabled?: boolean;
  encrypted_manifest?: string;
  domain_wrapped_keys?: Record<string, string>;
  passcode?: string;
  require_domain_auth?: boolean;
  auth_domain_name?: string;
  max_downloads?: number | null;
  ttl_preset?: string;
  expires_at?: number | null;
  updated_at?: number;
  text_payload?: TextPayload | null;
}

export interface SharePublishResp {
  share_id: string;
  share_token: string;
  share_base_url: string;
  text_cached: boolean;
  status: string;
  updated_at: number;
}

export interface ShareUpdateReq {
  share_id: string;
  title?: string;
  visibility_mode: string;
  domains?: string[];
  domain_wrapped_keys?: Record<string, string>;
  encrypted_manifest?: string;
  public_profile_visible?: boolean;
  passcode?: string | null;
  require_domain_auth?: boolean;
  auth_domain_name?: string;
  max_downloads?: number | null;
  updated_at?: number;
}

export interface ShareRenewReq {
  share_id: string;
  ttl_preset?: string;
  expires_at?: number | null;
  reset_download_count?: boolean;
  updated_at?: number;
  text_payload?: TextPayload | null;
}

export interface ShareDeleteReq {
  share_id: string;
}

export interface ShareSyncItem {
  share_id: string;
  updated_at: number;
  domains?: string[];
}

export interface ShareSyncReq {
  items?: ShareSyncItem[];
  cursor?: string;
  final?: boolean;
}

export interface ShareSyncResp {
  missing_share_ids: string[];
  outdated_share_ids: string[];
  revive_share_ids: string[];
  removed_share_ids: string[];
}

export interface ShareDownloadAcquireReq {
  share_id: string;
  transfer_id?: string;
}

export interface ShareDownloadReleaseReq {
  share_id: string;
  transfer_id?: string;
}

export interface ShareUpsertEvent {
  domain_name: string;
  share: DomainShareView;
}

export interface ShareRemoveEvent {
  domain_name: string;
  share_id: string;
}

export interface ShareExpiredEvent {
  share_id: string;
  reason: string;
}

export interface RTCSDPPayload {
  session_id: string;
  share_id: string;
  target_node_id?: string;
  from_id?: string;
  sdp: string;
}

export interface RTCCandidate {
  candidate: string;
  sdpMid?: string;
  sdpMLineIndex?: number;
  usernameFragment?: string;
}

export interface RTCICEPayload {
  session_id: string;
  share_id: string;
  target_node_id?: string;
  from_id?: string;
  candidate: RTCCandidate;
}

export interface QUICLane {
  ice_ufrag: string;
  ice_pwd: string;
  ice_candidates: string[];
}

export interface DirectSignalPayload {
  session_id: string;
  share_id: string;
  target_node_id?: string;
  from_id?: string;
  tcp_endpoints?: string[];
  auth_token?: string;
  quic_supported?: boolean;
  quic_auth_token?: string;
  ice_ufrag?: string;
  ice_pwd?: string;
  ice_candidates?: string[];
  quic_lanes?: QUICLane[];
}

export interface RelayRequestReq {
  share_id: string;
  target_node_id?: string;
}

export interface RelaySessionResp {
  relay_session_id: string;
  receiver_ticket: string;
  ws_path: string;
  expires_in_sec: number;
}

export interface RelayOpenEvent {
  relay_session_id: string;
  publisher_ticket: string;
  share_id: string;
  share_token: string;
  mode: string;
  file_idx: number | null;
  zip: boolean;
  range: string;
  expires_in_sec: number;
}

export interface HTTPStreamHeader {
  status: number;
  content_type: string;
  content_length: number;
  content_range?: string;
  accept_ranges?: string;
  filename?: string;
  error?: ProtocolErrorJSON;
}

export interface PublicInfoResp {
  server_version: string;
  canonical_server_origin: string;
  relay_enabled: boolean;
  relay_max_file_bytes: number;
  text_cache_enabled: boolean;
  text_cache_max_bytes: number;
  requires_server_token: boolean;
  ice_servers: ICEServer[];
}

export interface PublicShareResp {
  share_id?: string;
  share_token: string;
  publisher_node_id?: string;
  publisher_nickname?: string;
  publisher_online: boolean;
  kind: string;
  title: string;
  total_size: number;
  file_count: number;
  sha256?: string;
  manifest?: Manifest;
  encrypted_manifest?: string;
  wrapped_key?: string;
  wrapped_domain?: string;
  domain_key_unlock_available?: boolean;
  e2ee_enabled: boolean;
  text_cached: boolean;
  passcode_required: boolean;
  domain_auth_required: boolean;
  unlocked: boolean;
  max_downloads?: number;
  download_count: number;
  created_at: number;
  expires_at?: number;
  relay_enabled: boolean;
  relay_max_file_bytes: number;
  canonical_server_origin: string;
  ice_servers: ICEServer[];
}

export interface PublicVerifyReq {
  passcode?: string;
  domain_name?: string;
  domain_auth_key?: string;
}

export interface PublicVerifyResp {
  access_ticket: string;
  expires_at: number;
  scope: string[];
  share_id?: string;
  wrapped_key?: string;
  wrapped_domain?: string;
}

export interface PublicTextResp {
  content_base64: string;
  mime_type: string;
  is_encrypted: boolean;
  content_size: number;
}

export interface PublicProfileItem {
  share_token: string;
  share_base_url: string;
  kind: string;
  title: string;
  total_size: number;
  file_count: number;
  text_cached: boolean;
  has_passcode: boolean;
  online: boolean;
  created_at: number;
  expires_at?: number;
}

export interface PublicProfileResp {
  public_profile_token: string;
  nickname: string;
  online: boolean;
  items: PublicProfileItem[];
}

export interface OnlineNodeInfo {
  node_id: string;
  nickname: string;
  platform: string;
  domains: string[];
  joined_at: number;
  remote_addr: string;
}
