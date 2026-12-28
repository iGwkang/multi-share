package protocol

import (
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"
)

// ProtocolVersion 为控制面与数据面当前主协议版本号。
const ProtocolVersion = 1

// 分享类型常量
const (
	KindFile      = "file"
	KindMultiFile = "multi_file"
	KindFolder    = "folder"
	KindText      = "text"
)

// 分享可见范围常量
const (
	VisibilityAllDomains      = "all_domains"
	VisibilitySelectedDomains = "selected_domains"
	VisibilityLinkOnly        = "link_only"
)

// 分享生命周期状态常量
const (
	ShareStatusActive  = "active"
	ShareStatusExpired = "expired"
)

// 中转模式常量
const (
	RelayModeHTTPStream = "http_stream"
	RelayModeWSTunnel   = "ws_tunnel"
)

// 控制面消息类型常量
const (
	MsgResp = "resp"

	MsgClientHello   = "client.hello"
	MsgServerChall   = "server.challenge"
	MsgClientAuth    = "client.auth"
	MsgServerWelcome = "server.welcome"
	MsgPing          = "ping"
	MsgPong          = "pong"
	MsgClientGoodbye = "client.goodbye"

	MsgDomainJoin          = "domain.join"
	MsgDomainLeave         = "domain.leave"
	MsgDomainPeersSnapshot = "domain.peers.snapshot"
	MsgPeerOnline          = "peer.online"
	MsgPeerOffline         = "peer.offline"

	MsgSharePublish         = "share.publish"
	MsgShareUpdate          = "share.update"
	MsgShareRenew           = "share.renew"
	MsgShareDelete          = "share.delete"
	MsgShareSync            = "share.sync"
	MsgShareDownloadAcquire = "share.download_acquire"
	MsgShareDownloadRelease = "share.download_release"
	MsgShareUpsert          = "share.upsert"
	MsgShareRemove          = "share.remove"
	MsgShareExpired         = "share.expired"

	MsgServerCapabilitiesUpdated = "server.capabilities.updated"

	MsgRTCOffer     = "rtc.offer"
	MsgRTCAnswer    = "rtc.answer"
	MsgRTCICE       = "rtc.ice"
	MsgDirectOffer  = "direct.offer"
	MsgDirectAnswer = "direct.answer"
	MsgRelayRequest = "relay.request"
	MsgRelayOpen    = "relay.open"

	MsgWSAuth    = "ws.auth"
	MsgRelayAuth = "relay.auth"
)

// 限制常量
const (
	DefaultHandshakeNonceTTLSec = 60
	MaxClockSkewMs              = 300_000 // ±5 分钟
	DefaultAccessTicketTTLSec   = 900     // 15 分钟
	DefaultRelayTicketTTLSec    = 30      // 30 秒
	MaxSyncBatchSize            = 500
	DefaultTextCacheMaxBytes    = 1048576 // 1 MiB
	MaxDomainNameRunes          = 64
	MaxDomainTagsInMDNS         = 16
	MDNSServiceType             = "_multishare._tcp"
	DefaultHeartbeatInterval    = 30 * time.Second
	DefaultHeartbeatTimeout     = 90 * time.Second
	DefaultWebRTCTimeout        = 12 * time.Second
)

// Envelope 为控制面 WebSocket 通用 JSON 消息信封。
type Envelope struct {
	V       int             `json:"v"`
	ID      string          `json:"id,omitempty"`
	Type    string          `json:"type"`
	TS      int64           `json:"ts"`
	OK      *bool           `json:"ok,omitempty"`
	Error   *ProtocolError  `json:"error,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// NormalizeAndValidateDomain 去除域名首尾空白并校验长度与禁用字符。
func NormalizeAndValidateDomain(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	n := utf8.RuneCountInString(name)
	if n < 1 || n > MaxDomainNameRunes {
		return "", NewError(ErrBadRequest, "域名长度必须在 1 到 64 个字符之间")
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7F || r == '/' || r == '\\' || r == '?' || r == '#' {
			return "", NewError(ErrBadRequest, "域名包含非法字符（不允许控制字符及 / \\ ? #）")
		}
	}
	return name, nil
}

// ValidateKind 校验分享内容类型是否合法。
func ValidateKind(kind string) bool {
	switch kind {
	case KindFile, KindMultiFile, KindFolder, KindText:
		return true
	default:
		return false
	}
}

// ValidateVisibility 校验可见范围模式是否合法。
func ValidateVisibility(mode string) bool {
	switch mode {
	case VisibilityAllDomains, VisibilitySelectedDomains, VisibilityLinkOnly:
		return true
	default:
		return false
	}
}

// ICEServer 描述 STUN/TURN 服务配置。
type ICEServer struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username,omitempty"`
	Credential string   `json:"credential,omitempty"`
}

// ServerCapabilities 为服务端向客户端通告的动态能力快照。
type ServerCapabilities struct {
	ServerVersion           string      `json:"server_version"`
	RelayEnabled            bool        `json:"relay_enabled"`
	RelayMaxFileBytes       int64       `json:"relay_max_file_bytes"`
	RelayPerConnBps         int64       `json:"relay_per_conn_bps"`
	TextCacheEnabled        bool        `json:"text_cache_enabled"`
	TextCacheMaxBytes       int64       `json:"text_cache_max_bytes"`
	DomainAllowPublicCreate bool        `json:"domain_allow_public_create"`
	ICEServers              []ICEServer `json:"ice_servers"`
}

// ClientHello 为客户端握手首包。
type ClientHello struct {
	ClientVersion string `json:"client_version"`
	Platform      string `json:"platform"`
	Nickname      string `json:"nickname"`
	PublicKey     string `json:"public_key"`
}

// ServerChallenge 为服务端下发的一次性挑战。
type ServerChallenge struct {
	Nonce                 string `json:"nonce"`
	ServerTime            int64  `json:"server_time"`
	CanonicalServerOrigin string `json:"canonical_server_origin"`
	NonceTTLSec           int    `json:"nonce_ttl_sec"`
}

// ClientAuth 为客户端对挑战签名的鉴权消息。
type ClientAuth struct {
	NodeID             string `json:"node_id"`
	PublicKey          string `json:"public_key"`
	Nickname           string `json:"nickname"`
	Platform           string `json:"platform,omitempty"`
	TS                 int64  `json:"ts"`
	Signature          string `json:"signature"`
	PublicProfileToken string `json:"public_profile_token,omitempty"`
}

// ServerWelcome 为鉴权成功后的欢迎响应。
type ServerWelcome struct {
	NodeID                string             `json:"node_id"`
	PublicProfileToken    string             `json:"public_profile_token"`
	CanonicalServerOrigin string             `json:"canonical_server_origin"`
	Capabilities          ServerCapabilities `json:"capabilities"`
}

// PingPayload 与 PongPayload 用于控制面心跳保活。
type PingPayload struct {
	Seq uint64 `json:"seq"`
}

type PongPayload struct {
	Seq        uint64 `json:"seq"`
	ServerTime int64  `json:"server_time"`
}

// ClientGoodbye 表示客户端优雅下线。
type ClientGoodbye struct {
	Reason string `json:"reason,omitempty"`
}

// DomainJoinReq 与 DomainJoinResp 用于创建或加入域。
type DomainJoinReq struct {
	DomainName    string `json:"domain_name"`
	HasPassword   bool   `json:"has_password"`
	DomainAuthKey string `json:"domain_auth_key"`
}

type DomainJoinResp struct {
	DomainName  string            `json:"domain_name"`
	HasPassword bool              `json:"has_password"`
	Created     bool              `json:"created"`
	Peers       []PeerInfo        `json:"peers"`
	Shares      []DomainShareView `json:"shares"`
}

type DomainLeaveReq struct {
	DomainName string `json:"domain_name"`
}

// PeerInfo 描述域内在线节点摘要。
type PeerInfo struct {
	NodeID   string `json:"node_id"`
	Nickname string `json:"nickname"`
	Platform string `json:"platform"`
}

type PeerOnlineEvent struct {
	DomainName string `json:"domain_name"`
	NodeID     string `json:"node_id"`
	Nickname   string `json:"nickname"`
	Platform   string `json:"platform"`
}

type PeerOfflineEvent struct {
	DomainName string `json:"domain_name"`
	NodeID     string `json:"node_id"`
}

// DomainPeersSnapshot 为域快照推送。
type DomainPeersSnapshot struct {
	DomainName string            `json:"domain_name"`
	Peers      []PeerInfo        `json:"peers"`
	Shares     []DomainShareView `json:"shares"`
}

// ManifestEntry 与 Manifest 描述分享文件清单（明文结构）。
type ManifestEntry struct {
	Index  uint32 `json:"index"`
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	Mime   string `json:"mime,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
}

type Manifest struct {
	Title        string          `json:"title,omitempty"`
	SHA256       string          `json:"sha256,omitempty"`
	StreamPrefix string          `json:"stream_prefix,omitempty"`
	Entries      []ManifestEntry `json:"entries"`
}

// EncryptedManifestWrapper 是写入 shares.manifest_json 的密文封装格式。
type EncryptedManifestWrapper struct {
	V   int    `json:"v"`
	Enc string `json:"enc"`
}

// TextPayload 为暂存纯文本上报载体。
type TextPayload struct {
	ContentBase64 string `json:"content_base64"`
	MimeType      string `json:"mime_type"`
	IsEncrypted   bool   `json:"is_encrypted"`
}

// DomainShareView 为域内成员可见的分享视图（E2EE 条目包含对应域的 wrapped_key）。
type DomainShareView struct {
	ShareID           string `json:"share_id"`
	ShareToken        string `json:"share_token"`
	ShareBaseURL      string `json:"share_base_url"`
	NodeID            string `json:"node_id"`
	Nickname          string `json:"nickname"`
	PublisherOnline   bool   `json:"publisher_online"`
	Kind              string `json:"kind"`
	Title             string `json:"title"`
	TotalSize         int64  `json:"total_size"`
	FileCount         int    `json:"file_count"`
	SHA256            string `json:"sha256,omitempty"`
	ManifestJSON      string `json:"manifest_json"`
	E2EEEnabled       bool   `json:"e2ee_enabled"`
	WrappedKey        string `json:"wrapped_key,omitempty"`
	HasPasscode       bool   `json:"has_passcode"`
	RequireDomainAuth bool   `json:"require_domain_auth"`
	MaxDownloads      *int   `json:"max_downloads,omitempty"`
	DownloadCount     int    `json:"download_count"`
	TextCached        bool   `json:"text_cached"`
	CreatedAt         int64  `json:"created_at"`
	UpdatedAt         int64  `json:"updated_at"`
	ExpiresAt         *int64 `json:"expires_at,omitempty"`
}

// SharePublishReq 为客户端发布分享的控制面请求。
type SharePublishReq struct {
	ShareID              string            `json:"share_id"`
	Kind                 string            `json:"kind"`
	Title                string            `json:"title"`
	TotalSize            int64             `json:"total_size"`
	FileCount            int               `json:"file_count"`
	SHA256               string            `json:"sha256"`
	Manifest             *Manifest         `json:"manifest"`
	VisibilityMode       string            `json:"visibility_mode"`
	Domains              []string          `json:"domains"`
	PublicProfileVisible bool              `json:"public_profile_visible"`
	E2EEEnabled          bool              `json:"e2ee_enabled"`
	EncryptedManifest    string            `json:"encrypted_manifest"`
	DomainWrappedKeys    map[string]string `json:"domain_wrapped_keys"`
	Passcode             string            `json:"passcode"`
	RequireDomainAuth    bool              `json:"require_domain_auth"`
	AuthDomainName       string            `json:"auth_domain_name"`
	MaxDownloads         *int              `json:"max_downloads"`
	TTLPreset            string            `json:"ttl_preset"`
	ExpiresAt            *int64            `json:"expires_at"`
	UpdatedAt            int64             `json:"updated_at"`
	TextPayload          *TextPayload      `json:"text_payload"`
}

// SharePublishResp 为服务端发布/更新/续期响应（绝不包含 #k=）。
type SharePublishResp struct {
	ShareID      string `json:"share_id"`
	ShareToken   string `json:"share_token"`
	ShareBaseURL string `json:"share_base_url"`
	TextCached   bool   `json:"text_cached"`
	Status       string `json:"status"`
	UpdatedAt    int64  `json:"updated_at"`
}

// ShareUpdateReq 用于更新既有分享的可见范围、标题、校验等属性。
type ShareUpdateReq struct {
	ShareID              string            `json:"share_id"`
	Title                string            `json:"title"`
	VisibilityMode       string            `json:"visibility_mode"`
	Domains              []string          `json:"domains"`
	DomainWrappedKeys    map[string]string `json:"domain_wrapped_keys"`
	EncryptedManifest    string            `json:"encrypted_manifest,omitempty"`
	PublicProfileVisible bool              `json:"public_profile_visible"`
	Passcode             *string           `json:"passcode,omitempty"`
	RequireDomainAuth    bool              `json:"require_domain_auth"`
	AuthDomainName       string            `json:"auth_domain_name"`
	MaxDownloads         *int              `json:"max_downloads"`
	UpdatedAt            int64             `json:"updated_at"`
}

// ShareRenewReq 用于原地续期过期墓碑或延长活跃分享有效期。
type ShareRenewReq struct {
	ShareID            string       `json:"share_id"`
	TTLPreset          string       `json:"ttl_preset"`
	ExpiresAt          *int64       `json:"expires_at"`
	ResetDownloadCount bool         `json:"reset_download_count"`
	UpdatedAt          int64        `json:"updated_at"`
	TextPayload        *TextPayload `json:"text_payload"`
}

// ShareDeleteReq 删除分享。
type ShareDeleteReq struct {
	ShareID string `json:"share_id"`
}

// ShareSyncItem 与 ShareSyncReq/Resp 构成两阶段对账协议。
type ShareSyncItem struct {
	ShareID   string   `json:"share_id"`
	UpdatedAt int64    `json:"updated_at"`
	Domains   []string `json:"domains"`
}

type ShareSyncReq struct {
	Items  []ShareSyncItem `json:"items"`
	Cursor string          `json:"cursor"`
	Final  bool            `json:"final"`
}

type ShareSyncResp struct {
	MissingShareIDs  []string `json:"missing_share_ids"`
	OutdatedShareIDs []string `json:"outdated_share_ids"`
	ReviveShareIDs   []string `json:"revive_share_ids"`
	RemovedShareIDs  []string `json:"removed_share_ids"`
}

// ShareDownloadAcquireReq / ReleaseReq 用于 P2P 限次下载原子预扣与回退。
type ShareDownloadAcquireReq struct {
	ShareID    string `json:"share_id"`
	TransferID string `json:"transfer_id"`
}

type ShareDownloadReleaseReq struct {
	ShareID    string `json:"share_id"`
	TransferID string `json:"transfer_id"`
}

// 域内分享事件推送
type ShareUpsertEvent struct {
	DomainName string          `json:"domain_name"`
	Share      DomainShareView `json:"share"`
}

type ShareRemoveEvent struct {
	DomainName string `json:"domain_name"`
	ShareID    string `json:"share_id"`
}

type ShareExpiredEvent struct {
	ShareID string `json:"share_id"`
	Reason  string `json:"reason"`
}

// ShareURL 为客户端多服务端批量注册后返回的完整链接对象。
type ShareURL struct {
	ServerID     string `json:"server_id"`
	ServerName   string `json:"server_name"`
	ShareToken   string `json:"share_token"`
	ShareBaseURL string `json:"share_base_url"`
	ShareURL     string `json:"share_url"`
}

// RTCSDPPayload 与 RTCICEPayload 为 WebRTC 信令结构。
type RTCSDPPayload struct {
	SessionID    string `json:"session_id"`
	ShareID      string `json:"share_id"`
	TargetNodeID string `json:"target_node_id,omitempty"`
	FromID       string `json:"from_id,omitempty"`
	SDP          string `json:"sdp"`
}

type RTCCandidate struct {
	Candidate        string  `json:"candidate"`
	SDPMid           *string `json:"sdpMid,omitempty"`
	SDPMLineIndex    *uint16 `json:"sdpMLineIndex,omitempty"`
	UsernameFragment *string `json:"usernameFragment,omitempty"`
}

type RTCICEPayload struct {
	SessionID    string       `json:"session_id"`
	ShareID      string       `json:"share_id"`
	TargetNodeID string       `json:"target_node_id,omitempty"`
	FromID       string       `json:"from_id,omitempty"`
	Candidate    RTCCandidate `json:"candidate"`
}

// QUICLane 描述单条并行 ICE+QUIC 通道的候选凭据。
type QUICLane struct {
	ICEUfrag      string   `json:"ice_ufrag"`
	ICEPwd        string   `json:"ice_pwd"`
	ICECandidates []string `json:"ice_candidates"`
}

// DirectSignalPayload 为客户端间公网 IPv6/UPnP TCP+TLS 与 ICE+QUIC 直连协商信令（仅在已鉴权会话间点对点转发，严禁落库或写入公开响应）。
type DirectSignalPayload struct {
	SessionID     string     `json:"session_id"`
	ShareID       string     `json:"share_id"`
	TargetNodeID  string     `json:"target_node_id,omitempty"`
	FromID        string     `json:"from_id,omitempty"`
	TCPEndpoints  []string   `json:"tcp_endpoints,omitempty"`
	AuthToken     string     `json:"auth_token,omitempty"`
	QUICSupported bool       `json:"quic_supported,omitempty"`
	QUICAuthToken string     `json:"quic_auth_token,omitempty"`
	ICEUfrag      string     `json:"ice_ufrag,omitempty"`
	ICEPwd        string     `json:"ice_pwd,omitempty"`
	ICECandidates []string   `json:"ice_candidates,omitempty"`
	QUICLanes     []QUICLane `json:"quic_lanes,omitempty"`
}

// RelayRequestReq / RelaySessionResp / RelayOpenEvent 为中转会话申请与通知。
type RelayRequestReq struct {
	ShareID      string `json:"share_id"`
	TargetNodeID string `json:"target_node_id"`
}

type RelaySessionResp struct {
	RelaySessionID string `json:"relay_session_id"`
	ReceiverTicket string `json:"receiver_ticket"`
	WSPath         string `json:"ws_path"`
	ExpiresInSec   int    `json:"expires_in_sec"`
}

type RelayOpenEvent struct {
	RelaySessionID  string `json:"relay_session_id"`
	PublisherTicket string `json:"publisher_ticket"`
	ShareID         string `json:"share_id"`
	ShareToken      string `json:"share_token"`
	Mode            string `json:"mode"`
	FileIdx         *int   `json:"file_idx"`
	Zip             bool   `json:"zip"`
	Range           string `json:"range"`
	ExpiresInSec    int    `json:"expires_in_sec"`
}

// 公共 HTTP REST 响应结构体
type PublicInfoResp struct {
	ServerVersion         string      `json:"server_version"`
	CanonicalServerOrigin string      `json:"canonical_server_origin"`
	RelayEnabled          bool        `json:"relay_enabled"`
	RelayMaxFileBytes     int64       `json:"relay_max_file_bytes"`
	TextCacheEnabled      bool        `json:"text_cache_enabled"`
	TextCacheMaxBytes     int64       `json:"text_cache_max_bytes"`
	RequiresServerToken   bool        `json:"requires_server_token"`
	ICEServers            []ICEServer `json:"ice_servers"`
}

type PublicShareResp struct {
	ShareID               string      `json:"share_id,omitempty"`
	ShareToken            string      `json:"share_token"`
	PublisherNodeID       string      `json:"publisher_node_id,omitempty"`
	PublisherNickname     string      `json:"publisher_nickname,omitempty"`
	PublisherOnline       bool        `json:"publisher_online"`
	Kind                  string      `json:"kind"`
	Title                 string      `json:"title"`
	TotalSize             int64       `json:"total_size"`
	FileCount             int         `json:"file_count"`
	SHA256                string      `json:"sha256,omitempty"`
	Manifest                 *Manifest   `json:"manifest,omitempty"`
	EncryptedManifest        string      `json:"encrypted_manifest,omitempty"`
	WrappedKey               string      `json:"wrapped_key,omitempty"`
	WrappedDomain            string      `json:"wrapped_domain,omitempty"`
	DomainKeyUnlockAvailable bool        `json:"domain_key_unlock_available,omitempty"`
	E2EEEnabled              bool        `json:"e2ee_enabled"`
	TextCached            bool        `json:"text_cached"`
	PasscodeRequired      bool        `json:"passcode_required"`
	DomainAuthRequired    bool        `json:"domain_auth_required"`
	Unlocked              bool        `json:"unlocked"`
	MaxDownloads          *int        `json:"max_downloads,omitempty"`
	DownloadCount         int         `json:"download_count"`
	CreatedAt             int64       `json:"created_at"`
	ExpiresAt             *int64      `json:"expires_at,omitempty"`
	RelayEnabled          bool        `json:"relay_enabled"`
	RelayMaxFileBytes     int64       `json:"relay_max_file_bytes"`
	CanonicalServerOrigin string      `json:"canonical_server_origin"`
	ICEServers            []ICEServer `json:"ice_servers"`
}

type PublicVerifyReq struct {
	Passcode      string `json:"passcode,omitempty"`
	DomainName    string `json:"domain_name,omitempty"`
	DomainAuthKey string `json:"domain_auth_key,omitempty"`
}

type PublicVerifyResp struct {
	AccessTicket  string   `json:"access_ticket"`
	ExpiresAt     int64    `json:"expires_at"`
	Scope         []string `json:"scope"`
	ShareID       string   `json:"share_id,omitempty"`
	WrappedKey    string   `json:"wrapped_key,omitempty"`
	WrappedDomain string   `json:"wrapped_domain,omitempty"`
}

type PublicTextResp struct {
	ContentBase64 string `json:"content_base64"`
	MimeType      string `json:"mime_type"`
	IsEncrypted   bool   `json:"is_encrypted"`
	ContentSize   int64  `json:"content_size"`
}

type PublicProfileItem struct {
	ShareToken   string `json:"share_token"`
	ShareBaseURL string `json:"share_base_url"`
	Kind         string `json:"kind"`
	Title        string `json:"title"`
	TotalSize    int64  `json:"total_size"`
	FileCount    int    `json:"file_count"`
	TextCached   bool   `json:"text_cached"`
	HasPasscode  bool   `json:"has_passcode"`
	Online       bool   `json:"online"`
	CreatedAt    int64  `json:"created_at"`
	ExpiresAt    *int64 `json:"expires_at,omitempty"`
}

type PublicProfileResp struct {
	PublicProfileToken string              `json:"public_profile_token"`
	Nickname           string              `json:"nickname"`
	Online             bool                `json:"online"`
	Items              []PublicProfileItem `json:"items"`
}

// ComputeExpiresAt 根据预设与当前时间计算绝对过期毫秒时间戳；never 返回 nil。
func ComputeExpiresAt(preset string, now time.Time) *int64 {
	var d time.Duration
	switch preset {
	case "1d":
		d = 24 * time.Hour
	case "3d":
		d = 3 * 24 * time.Hour
	case "7d":
		d = 7 * 24 * time.Hour
	case "30d":
		d = 30 * 24 * time.Hour
	case "never", "":
		return nil
	default:
		parsed, err := time.ParseDuration(preset)
		if err != nil || parsed <= 0 {
			return nil
		}
		d = parsed
	}
	v := now.Add(d).UnixMilli()
	return &v
}
