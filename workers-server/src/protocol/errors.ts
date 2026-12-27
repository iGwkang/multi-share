// 统一机器错误码、HTTP 状态码与标准简体中文文案。
// 必须与 pkg/protocol/errors.go 保持严格同步（由 scripts/check-parity.mjs 校验）。

export const ErrP2PFailedRelayDisabled = "ERR_P2P_FAILED_RELAY_DISABLED";
export const ErrBadRequest = "ERR_BAD_REQUEST";
export const ErrUnsupportedVersion = "ERR_UNSUPPORTED_VERSION";
export const ErrUnauthorized = "ERR_UNAUTHORIZED";
export const ErrForbidden = "ERR_FORBIDDEN";
export const ErrRateLimited = "ERR_RATE_LIMITED";
export const ErrAuthSignatureInvalid = "ERR_AUTH_SIGNATURE_INVALID";
export const ErrAuthNonceExpired = "ERR_AUTH_NONCE_EXPIRED";
export const ErrServerTokenInvalid = "ERR_SERVER_TOKEN_INVALID";
export const ErrTicketInvalidOrExpired = "ERR_TICKET_INVALID_OR_EXPIRED";
export const ErrDomainCreateForbidden = "ERR_DOMAIN_CREATE_FORBIDDEN";
export const ErrDomainFull = "ERR_DOMAIN_FULL";
export const ErrDomainNotJoined = "ERR_DOMAIN_NOT_JOINED";
export const ErrDomainRequiresPassword = "ERR_DOMAIN_REQUIRES_PASSWORD";
export const ErrDomainHasNoPassword = "ERR_DOMAIN_HAS_NO_PASSWORD";
export const ErrDomainInvalidPassword = "ERR_DOMAIN_INVALID_PASSWORD";
export const ErrE2EERequiresDomainPwd = "ERR_E2EE_REQUIRES_DOMAIN_PASSWORD";
export const ErrPublicProfileNotAllowed = "ERR_PUBLIC_PROFILE_NOT_ALLOWED";
export const ErrShareIDConflict = "ERR_SHARE_ID_CONFLICT";
export const ErrShareNotFound = "ERR_SHARE_NOT_FOUND";
export const ErrShareExpired = "ERR_SHARE_EXPIRED";
export const ErrPublisherOffline = "ERR_PUBLISHER_OFFLINE";
export const ErrSourceFileMissing = "ERR_SOURCE_FILE_MISSING";
export const ErrPasscodeRequired = "ERR_PASSCODE_REQUIRED";
export const ErrPasscodeInvalid = "ERR_PASSCODE_INVALID";
export const ErrDomainAuthRequired = "ERR_DOMAIN_AUTH_REQUIRED";
export const ErrDownloadLimitReached = "ERR_DOWNLOAD_LIMIT_REACHED";
export const ErrTextTooLarge = "ERR_TEXT_TOO_LARGE";
export const ErrTextCacheQuotaExceeded = "ERR_TEXT_CACHE_QUOTA_EXCEEDED";
export const ErrRelayFileTooLarge = "ERR_RELAY_FILE_TOO_LARGE";
export const ErrRelayRateLimited = "ERR_RELAY_RATE_LIMITED";
export const ErrRelaySessionExpired = "ERR_RELAY_SESSION_EXPIRED";
export const ErrChecksumMismatch = "ERR_CHECKSUM_MISMATCH";

export interface ErrorMeta {
  status: number;
  message: string;
}

export const ERROR_CATALOG: Record<string, ErrorMeta> = {
  [ErrP2PFailedRelayDisabled]: { status: 503, message: "无法建立 P2P 直连，且当前服务端未开启转发选项" },
  [ErrBadRequest]: { status: 400, message: "请求参数无效" },
  [ErrUnsupportedVersion]: { status: 400, message: "客户端与服务端协议版本不兼容" },
  [ErrUnauthorized]: { status: 401, message: "未登录或认证已失效" },
  [ErrForbidden]: { status: 403, message: "无权操作该分享条目" },
  [ErrRateLimited]: { status: 429, message: "操作过于频繁，请稍后重试" },
  [ErrAuthSignatureInvalid]: { status: 401, message: "节点身份签名校验失败" },
  [ErrAuthNonceExpired]: { status: 401, message: "握手挑战已过期，请检查系统时间后重试" },
  [ErrServerTokenInvalid]: { status: 401, message: "服务端接入密钥无效" },
  [ErrTicketInvalidOrExpired]: { status: 401, message: "访问凭证无效或已过期，请重新验证" },
  [ErrDomainCreateForbidden]: { status: 403, message: "当前服务端不允许创建该域" },
  [ErrDomainFull]: { status: 403, message: "当前域在线人数已满" },
  [ErrDomainNotJoined]: { status: 403, message: "尚未加入目标域，无法发布到该域" },
  [ErrDomainRequiresPassword]: { status: 403, message: "该域已设置密码，请输入密码后加入" },
  [ErrDomainHasNoPassword]: { status: 403, message: "该域未设置密码，请留空密码后加入" },
  [ErrDomainInvalidPassword]: { status: 403, message: "域密码校验失败" },
  [ErrE2EERequiresDomainPwd]: { status: 400, message: "无密码域不支持域内端到端加密，请改用「仅链接可见」分享" },
  [ErrPublicProfileNotAllowed]: { status: 400, message: "该分享不满足个人主页公开条件" },
  [ErrShareIDConflict]: { status: 409, message: "分享标识冲突，请重试" },
  [ErrShareNotFound]: { status: 404, message: "分享不存在或已被清理" },
  [ErrShareExpired]: { status: 410, message: "该分享已过期失效" },
  [ErrPublisherOffline]: { status: 503, message: "发布端当前离线，请等待对方上线后重试" },
  [ErrSourceFileMissing]: { status: 404, message: "发布端源文件缺失或无法读取" },
  [ErrPasscodeRequired]: { status: 401, message: "请输入提取码后再访问" },
  [ErrPasscodeInvalid]: { status: 403, message: "提取码错误" },
  [ErrDomainAuthRequired]: { status: 401, message: "请输入该分享所属域的名称与密码" },
  [ErrDownloadLimitReached]: { status: 410, message: "该分享已达到最大下载次数" },
  [ErrTextTooLarge]: { status: 413, message: "纯文本超过服务端暂存大小上限" },
  [ErrTextCacheQuotaExceeded]: { status: 507, message: "服务端暂存文本空间已满" },
  [ErrRelayFileTooLarge]: { status: 413, message: "文件超过服务端中转大小上限" },
  [ErrRelayRateLimited]: { status: 429, message: "服务端当前中转负载较高，请稍后重试" },
  [ErrRelaySessionExpired]: { status: 410, message: "中转会话已过期，请重新发起下载" },
  [ErrChecksumMismatch]: { status: 500, message: "文件完整性校验失败，请重试断点续传" },
};

export interface ProtocolErrorJSON {
  code: string;
  message: string;
}

export class ProtocolError extends Error {
  readonly code: string;

  constructor(code: string, customMessage?: string) {
    const message = customMessage && customMessage.length > 0 ? customMessage : defaultErrorMessage(code);
    super(message);
    this.name = "ProtocolError";
    this.code = code;
  }

  toJSON(): ProtocolErrorJSON {
    return {
      code: this.code,
      message: this.message,
    };
  }
}

export function newError(code: string, customMessage?: string): ProtocolError {
  return new ProtocolError(code, customMessage);
}

export function defaultErrorMessage(code: string): string {
  return ERROR_CATALOG[code]?.message ?? "未知协议错误";
}

export function errorHTTPStatus(code: string): number {
  return ERROR_CATALOG[code]?.status ?? 500;
}

export function isProtocolError(err: unknown): err is ProtocolError {
  return err instanceof ProtocolError;
}
