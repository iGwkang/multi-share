package protocol

import (
	"fmt"
	"net/http"
)

// 统一机器错误码常量（与 docs/protocol.md 第 8 节严格一致）
const (
	ErrP2PFailedRelayDisabled    = "ERR_P2P_FAILED_RELAY_DISABLED"
	ErrBadRequest                = "ERR_BAD_REQUEST"
	ErrUnsupportedVersion        = "ERR_UNSUPPORTED_VERSION"
	ErrUnauthorized              = "ERR_UNAUTHORIZED"
	ErrForbidden                 = "ERR_FORBIDDEN"
	ErrRateLimited               = "ERR_RATE_LIMITED"
	ErrAuthSignatureInvalid      = "ERR_AUTH_SIGNATURE_INVALID"
	ErrAuthNonceExpired          = "ERR_AUTH_NONCE_EXPIRED"
	ErrServerTokenInvalid        = "ERR_SERVER_TOKEN_INVALID"
	ErrTicketInvalidOrExpired    = "ERR_TICKET_INVALID_OR_EXPIRED"
	ErrDomainCreateForbidden     = "ERR_DOMAIN_CREATE_FORBIDDEN"
	ErrDomainFull                = "ERR_DOMAIN_FULL"
	ErrDomainNotJoined           = "ERR_DOMAIN_NOT_JOINED"
	ErrDomainRequiresPassword    = "ERR_DOMAIN_REQUIRES_PASSWORD"
	ErrDomainHasNoPassword       = "ERR_DOMAIN_HAS_NO_PASSWORD"
	ErrDomainInvalidPassword     = "ERR_DOMAIN_INVALID_PASSWORD"
	ErrE2EERequiresDomainPwd     = "ERR_E2EE_REQUIRES_DOMAIN_PASSWORD"
	ErrPublicProfileNotAllowed   = "ERR_PUBLIC_PROFILE_NOT_ALLOWED"
	ErrShareIDConflict           = "ERR_SHARE_ID_CONFLICT"
	ErrShareNotFound             = "ERR_SHARE_NOT_FOUND"
	ErrShareExpired              = "ERR_SHARE_EXPIRED"
	ErrPublisherOffline          = "ERR_PUBLISHER_OFFLINE"
	ErrSourceFileMissing         = "ERR_SOURCE_FILE_MISSING"
	ErrPasscodeRequired          = "ERR_PASSCODE_REQUIRED"
	ErrPasscodeInvalid           = "ERR_PASSCODE_INVALID"
	ErrDomainAuthRequired        = "ERR_DOMAIN_AUTH_REQUIRED"
	ErrDownloadLimitReached      = "ERR_DOWNLOAD_LIMIT_REACHED"
	ErrTextTooLarge              = "ERR_TEXT_TOO_LARGE"
	ErrTextCacheQuotaExceeded    = "ERR_TEXT_CACHE_QUOTA_EXCEEDED"
	ErrRelayFileTooLarge         = "ERR_RELAY_FILE_TOO_LARGE"
	ErrRelayRateLimited          = "ERR_RELAY_RATE_LIMITED"
	ErrRelaySessionExpired       = "ERR_RELAY_SESSION_EXPIRED"
	ErrChecksumMismatch          = "ERR_CHECKSUM_MISMATCH"
)

type errorMeta struct {
	status  int
	message string
}

var errorCatalog = map[string]errorMeta{
	ErrP2PFailedRelayDisabled:  {http.StatusServiceUnavailable, "无法建立 P2P 直连，且当前服务端未开启转发选项"},
	ErrBadRequest:              {http.StatusBadRequest, "请求参数无效"},
	ErrUnsupportedVersion:      {http.StatusBadRequest, "客户端与服务端协议版本不兼容"},
	ErrUnauthorized:            {http.StatusUnauthorized, "未登录或认证已失效"},
	ErrForbidden:               {http.StatusForbidden, "无权操作该分享条目"},
	ErrRateLimited:             {http.StatusTooManyRequests, "操作过于频繁，请稍后重试"},
	ErrAuthSignatureInvalid:    {http.StatusUnauthorized, "节点身份签名校验失败"},
	ErrAuthNonceExpired:        {http.StatusUnauthorized, "握手挑战已过期，请检查系统时间后重试"},
	ErrServerTokenInvalid:      {http.StatusUnauthorized, "服务端接入密钥无效"},
	ErrTicketInvalidOrExpired:  {http.StatusUnauthorized, "访问凭证无效或已过期，请重新验证"},
	ErrDomainCreateForbidden:   {http.StatusForbidden, "当前服务端不允许创建该域"},
	ErrDomainFull:              {http.StatusForbidden, "当前域在线人数已满"},
	ErrDomainNotJoined:         {http.StatusForbidden, "尚未加入目标域，无法发布到该域"},
	ErrDomainRequiresPassword:  {http.StatusForbidden, "该域已设置密码，请输入密码后加入"},
	ErrDomainHasNoPassword:     {http.StatusForbidden, "该域未设置密码，请留空密码后加入"},
	ErrDomainInvalidPassword:   {http.StatusForbidden, "域密码校验失败"},
	ErrE2EERequiresDomainPwd:   {http.StatusBadRequest, "无密码域不支持域内端到端加密，请改用「仅链接可见」分享"},
	ErrPublicProfileNotAllowed: {http.StatusBadRequest, "该分享不满足个人主页公开条件"},
	ErrShareIDConflict:         {http.StatusConflict, "分享标识冲突，请重试"},
	ErrShareNotFound:           {http.StatusNotFound, "分享不存在或已被清理"},
	ErrShareExpired:            {http.StatusGone, "该分享已过期失效"},
	ErrPublisherOffline:        {http.StatusServiceUnavailable, "发布端当前离线，请等待对方上线后重试"},
	ErrSourceFileMissing:       {http.StatusNotFound, "发布端源文件缺失或无法读取"},
	ErrPasscodeRequired:        {http.StatusUnauthorized, "请输入提取码后再访问"},
	ErrPasscodeInvalid:         {http.StatusForbidden, "提取码错误"},
	ErrDomainAuthRequired:      {http.StatusUnauthorized, "请输入该分享所属域的名称与密码"},
	ErrDownloadLimitReached:    {http.StatusGone, "该分享已达到最大下载次数"},
	ErrTextTooLarge:            {http.StatusRequestEntityTooLarge, "纯文本超过服务端暂存大小上限"},
	ErrTextCacheQuotaExceeded:  {http.StatusInsufficientStorage, "服务端暂存文本空间已满"},
	ErrRelayFileTooLarge:       {http.StatusRequestEntityTooLarge, "文件超过服务端中转大小上限"},
	ErrRelayRateLimited:        {http.StatusTooManyRequests, "服务端当前中转负载较高，请稍后重试"},
	ErrRelaySessionExpired:     {http.StatusGone, "中转会话已过期，请重新发起下载"},
	ErrChecksumMismatch:        {http.StatusInternalServerError, "文件完整性校验失败，请重试断点续传"},
}

// ProtocolError 表示带稳定机器错误码与标准中文提示的协议错误。
type ProtocolError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *ProtocolError) Error() string {
	return fmt.Sprintf("错误 [%s]: %s", e.Code, e.Message)
}

// NewError 根据错误码创建协议错误；若未传入自定义说明则使用标准中文文案。
func NewError(code string, customMsg ...string) *ProtocolError {
	msg := DefaultErrorMessage(code)
	if len(customMsg) > 0 && customMsg[0] != "" {
		msg = customMsg[0]
	}
	return &ProtocolError{Code: code, Message: msg}
}

// DefaultErrorMessage 返回错误码对应的标准简体中文文案。
func DefaultErrorMessage(code string) string {
	if meta, ok := errorCatalog[code]; ok {
		return meta.message
	}
	return "未知协议错误"
}

// ErrorHTTPStatus 返回错误码对应的参考 HTTP 状态码。
func ErrorHTTPStatus(code string) int {
	if meta, ok := errorCatalog[code]; ok {
		return meta.status
	}
	return http.StatusInternalServerError
}
