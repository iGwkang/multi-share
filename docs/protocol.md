# 通信协议、信令、传输与接口规范

本文档定义 `multi-share` 协议版本 `v1`（规范候选稿）的统一术语、控制面 WebSocket 消息 Schema、节点握手与域认证密钥派生、两阶段对账、所有权授权、访问票据与中转会话鉴权、二进制分片帧、局域网 mDNS 发现、HTTP/Admin/本地控制接口以及完整错误码矩阵。

---

## 0. 术语与核心字段表

| 规范字段 / 术语 | 类型 / 示例 | 唯一语义定义 |
| :--- | :--- | :--- |
| `public_profile_token` | Base64URL（≥128-bit） | 节点在 `/u/<public_profile_token>` 个人分享主页使用的公开随机标识 |
| `domain_auth_key` | Base64URL（32B） | 由域密码 + `canonical_server_origin` + `domain_name` 派生的域认证密钥，用于建域/加域与校验（服务端落库前再做随机盐 Argon2id） |
| `domain_e2ee_key` | Raw 32B（仅客户端本地） | 同源主密钥经独立 HKDF `info` 派生的域加密密钥，仅用于本地包裹/解包 `content_key`，**绝不上传服务端** |
| `content_key` | Raw 32B（仅客户端本地） | 单条 E2EE 分享随机生成的对称数据密钥；单独分享时放入 URL `#k=<content_key>` fragment |
| `canonical_server_origin` | `https://share.example.com` | 规范化服务端 Origin：`lower(scheme) + "://" + lower(host)`，省略默认端口 `:443` / `:80`；若配置 `server.public_url` 则以其规范化结果为准 |
| `share_base_url` | `https://share.example.com/s/<token>` | **服务端返回**的基础分享 URL，永远不包含 `#k=` fragment |
| `share_url` | `https://share.example.com/s/<token>[#k=...]` | **客户端本地拼接**后的完整分享 URL（仅客户端持久化与展示） |
| `EnvelopeV1` | 二进制字节序列 | 统一 `AES-256-GCM` 密文封包格式，详见 [security-and-ux.md](security-and-ux.md) 第 1.2 节 |
| `access_ticket` | Base64URL（256-bit 不透明令牌） | 通过 `/verify` 校验后签发的短期访问票据（TTL `15 分钟`），强绑定单个 `share_token` |
| `relay_session_id` | ULID / 128-bit Base64URL | 一次性中转会话标识，与 `publisher_ticket` / `receiver_ticket`（TTL `30s`）严格角色绑定 |

> **统一 Argon2id PHC 标准参数**：全系统（域密码落库哈希、提取码 `passcode_hash`、管理后台 `admin.password_hash`）一律使用 PHC 格式：
> `$argon2id$v=19$m=65536,t=2,p=4$<16B-salt-b64nopad>$<32B-hash-b64nopad>`

---

## 1. 协议分层与通用消息封装

`multi-share` 采用**控制面与数据面分离**的设计：

- **控制面**：WebSocket 长连接 `wss://<server-host>/api/v1/ws`（内网明文调试为 `ws://`），承载 UTF-8 JSON 文本帧。
- **数据面**：统一二进制分片帧协议，运行于 **LAN TCP/TLS 直连**、**WebRTC DataChannel** 与 **WebSocket 中转隧道** 之上；针对浏览器非 E2EE 大文件下载，额外提供原生 **HTTP `Range` 流式中转**通道。

### 1.1 控制面 JSON 信封

请求与事件消息格式：

```json
{
  "v": 1,
  "id": "01JGQ9K3X5A7B9C1D2E3F4G5H6",
  "type": "domain.join",
  "ts": 1798354315000,
  "payload": {}
}
```

响应消息格式（与对应请求的 `id` 匹配）：

```json
{
  "v": 1,
  "id": "01JGQ9K3X5A7B9C1D2E3F4G5H6",
  "type": "resp",
  "ts": 1798354315012,
  "ok": false,
  "error": {
    "code": "ERR_DOMAIN_INVALID_PASSWORD",
    "message": "域密码校验失败"
  },
  "payload": null
}
```

字段约定：
- `v`：协议主版本号，固定为 `1`（不兼容版本返回 `ERR_UNSUPPORTED_VERSION`）。
- `id`：请求消息唯一 ID（建议使用 ULID）；服务端主动推送的事件消息可留空或使用新 ULID。
- `type`：点分小写消息类型名；响应固定为 `"resp"`。
- `ts`：发送端 Unix 毫秒时间戳（UTC）。
- `ok`：仅 `resp` 携带，布尔值。
- `error`：仅 `ok == false` 时携带，`code` 为稳定机器错误码，`message` 为简体中文可读说明。

---

## 2. 节点握手、身份认证与能力协商

```mermaid
sequenceDiagram
    participant C as "客户端 (GUI/CLI)"
    participant S as "mshare-server"

    C->>S: "WSS /api/v1/ws (可选头 X-Server-Token)"
    alt "开启了 server_token 且校验失败"
        S-->>C: "HTTP 401 ERR_SERVER_TOKEN_INVALID"
    end
    C->>S: "client.hello { client_version, platform, nickname, public_key }"
    S-->>C: "server.challenge { nonce, server_time, canonical_server_origin, nonce_ttl_sec }"
    Note over C: "Ed25519 签名: Sign(priv, 'mshare-auth-v1|' || nonce || '|' || ts || '|' || canonical_server_origin)"
    C->>S: "client.auth { node_id, public_key, nickname, ts, signature, public_profile_token? }"
    Note over S: "校验 nonce 单次有效且未超 60s、|now-ts|<=300s、node_id 与 Ed25519 签名"
    S-->>C: "server.welcome { node_id, public_profile_token, canonical_server_origin, capabilities }"
    C->>S: "domain.join (逐个自动加入已保存的域)"
    C->>S: "share.sync (两阶段对账本地活跃分享)"
```

### 2.1 握手挑战与 Nonce 安全性约束

- `server.challenge` 字段：`{ "nonce": "<>=128-bit Base64URL>", "server_time": 1798354315000, "canonical_server_origin": "https://share.example.com", "nonce_ttl_sec": 60 }`。
- **一次性与有效期**：`nonce` 强绑定当前 WebSocket 连接，TTL 固定 `60s`，在首次收到 `client.auth` 时**立即销毁（单次消费）**；过期或重复使用返回 `ERR_AUTH_NONCE_EXPIRED`。
- **时钟偏移容差**：`|server_now_ms - client_ts_ms|` 必须 `<= 300000`（`±5 分钟`），否则返回 `ERR_AUTH_NONCE_EXPIRED`。
- **身份核验**：服务端校验 `node_id == lower_hex(SHA-256(raw_ed25519_public_key_32B))` 与 Ed25519 签名；任一失败返回 `ERR_AUTH_SIGNATURE_INVALID` 并关闭连接。
- `public_profile_token`：若客户端首次连接未提供，服务端自动生成高熵随机值并持久化至 `nodes` 表；若客户端提供，则须保证全局唯一（冲突时拒绝并让服务端分配或返回 `ERR_BAD_REQUEST`）。

### 2.2 服务端能力对象（`capabilities`）

`server.welcome` 与热更新广播 `server.capabilities.updated` 均携带以下结构：

```json
{
  "server_version": "0.1.0",
  "relay_enabled": false,
  "relay_max_file_bytes": 2147483648,
  "relay_per_conn_bps": 10485760,
  "text_cache_enabled": true,
  "text_cache_max_bytes": 1048576,
  "domain_allow_public_create": true,
  "ice_servers": [
    { "urls": ["stun:share.example.com:3478"] }
  ]
}
```

### 2.3 保活、重连与优雅下线消息

- `ping`（C → S 或 S → C）：`{ "seq": 42 }`（每 `30s` 发送一次）。
- `pong`：`{ "seq": 42, "server_time": 1798354345000 }`。
- 连续 `90s` 无任何入站帧视为掉线，清理在线会话并向所在域广播 `peer.offline`。
- 重连指数退避：`1s → 2s → 4s → 8s → 16s → 30s`（叠加 `±20%` 随机抖动）。完成鉴权后自动重放 `domain.join` 与两阶段 `share.sync`。
- `client.goodbye`（C → S）：`{ "reason": "shutdown" }`（可选），服务端立即广播 `peer.offline` 并关闭连接。

---

## 3. 域（Domain）创建、校验与实时同步协议

### 3.1 域名规范

- 编码：UTF-8（完整支持中文域名），提交前自动去除首尾空白。
- 长度：`1` 至 `64` 个 Unicode 字符（Rune）。
- 禁用字符：`/`、`\`、`?`、`#` 与 ASCII 控制字符（`0x00–0x1F`、`0x7F`）。

### 3.2 密码派生、Origin 隔离与安全边界

- **无密码域**（用户留空密码）：
  - `has_password = false`
  - `domain_auth_key = ""`
  - `domain_e2ee_key = null`
  - **重要限制**：无密码域没有可用于包裹密钥的共享秘密，**禁止启用域内 E2EE**（强行发布返回 `ERR_E2EE_REQUIRES_DOMAIN_PASSWORD`）；无密域内若需 E2EE，请改用 `link_only` 分享配合 URL `#k=<content_key>` fragment。
- **有密码域**（用户填写非空密码，建议 ≥12 位高熵口令）：
  - `salt = UTF8("multi-share:domain:v1:" || canonical_server_origin || "|" || domain_name)`
  - `master = Argon2id(UTF8(password), salt, v=19, m=65536, t=2, p=4, keyLen=32)`
  - `domain_auth_key = HKDF-SHA256(master, salt="", info="multi-share:auth:v1", len=32)`（Base64URL 编码后上传）
  - `domain_e2ee_key = HKDF-SHA256(master, salt="", info="multi-share:e2ee:v1", len=32)`（**仅留本地，绝不上传**）

服务端收到首次建域请求时，若 `has_password == true`，对解码后的 `domain_auth_key` 字节再使用 16 字节随机盐执行统一 PHC 参数的 `Argon2id(domain_auth_key, random_salt)` 后写入 `domains.password_hash`。

> **安全边界诚实说明**：
> - 将 `canonical_server_origin` 纳入 KDF 盐，可彻底防止同一域名+密码在不同服务端之间产生相同的 `domain_auth_key` 而被跨服务端重放。
> - HKDF 域分离防止从 `domain_auth_key` 直接代数反推 `domain_e2ee_key`，服务端随机盐 Argon2id 落库可防拖库重放。
> - **但在主动恶意服务端截获在线 `domain_auth_key` 的威胁模型下，对方仍可针对弱域密码发起离线字典攻击以尝试同时恢复 `domain_auth_key` 与 `domain_e2ee_key`**。因此，域内 E2EE 依赖强域密码；面对不可信公网服务端的高敏感内容，请优先使用 `link_only` 的 256-bit 随机 `#k=<content_key>` 链接。

### 3.3 `domain.join` / `domain.leave` 与严格匹配矩阵

`domain.join` 请求 Payload：

```json
{
  "domain_name": "设计部-内网",
  "has_password": true,
  "domain_auth_key": "Base64URL(32B)"
}
```

服务端处理规则：

| 域当前状态 | 客户端请求 | 服务端动作 / 错误码 |
| :--- | :--- | :--- |
| **域不存在** | 检查 `allow_public_create` 与 `whitelist` 通过 | 创建并持久化域，记录 `has_password` 与 `password_hash`，返回 `created: true` |
| **域不存在** | 禁止公开建域或不在白名单 | 拒绝，返回 `ERR_DOMAIN_CREATE_FORBIDDEN` |
| **域已存在** | 在线节点数已达 `max_peers_per_domain` | 拒绝，返回 `ERR_DOMAIN_FULL` |
| **域已存在（无密）** | `has_password == false` | 校验通过，加入域 |
| **域已存在（无密）** | `has_password == true` | 拒绝，返回 `ERR_DOMAIN_HAS_NO_PASSWORD` |
| **域已存在（有密）** | `has_password == false` | 拒绝，返回 `ERR_DOMAIN_REQUIRES_PASSWORD` |
| **域已存在（有密）** | `has_password == true`，`domain_auth_key` 不匹配 | 拒绝，返回 `ERR_DOMAIN_INVALID_PASSWORD` |
| **域已存在（有密）** | `has_password == true`，`domain_auth_key` 匹配 | 校验通过，加入域 |

`domain.join` 响应 Payload：`{ "domain_name": "...", "has_password": true, "created": false, "peers": [...], "shares": [...] }`（同时推 `domain.peers.snapshot` 或直接内联返回快照）。
`domain.leave` 请求 Payload：`{ "domain_name": "..." }`。退出后服务端从当前会话内存集合移除该域。

### 3.4 域与节点实时事件

| 事件类型 | 方向 | 关键字段说明 |
| :--- | :--- | :--- |
| `domain.peers.snapshot` | S → C | 加入域成功后的全量在线节点与未过期可见分享清单；E2EE 分享附带当前域的 `wrapped_key` |
| `peer.online` | S → C | `{ "domain_name", "node_id", "nickname", "platform" }` |
| `peer.offline` | S → C | `{ "domain_name", "node_id" }` |
| `share.upsert` | S → C | `{ "domain_name", "share": { ..., "wrapped_key": "..." } }`（仅含该域对应的 `wrapped_key`） |
| `share.remove` | S → C | `{ "domain_name", "share_id" }` |
| `share.expired` | S → C | `{ "share_id", "reason": "expired|download_limit_reached" }` |
| `server.capabilities.updated` | S → C | 完整 `capabilities` 对象 |

---

## 4. 分享发布、所有权授权、两阶段对账与 URL 规范

### 4.1 写操作所有权与冲突规则（服务端强制校验）

1. **所有权绑定**：`share.update`、`share.renew`、`share.delete`、`share.download_acquire`、`share.download_release` 必须校验 `shares.node_id == session.node_id`，否则返回 `ERR_FORBIDDEN`。
2. **`share_id` 不可抢占**：`share.publish` 遇到数据库中已存在同 `share_id` 且 `shares.node_id != session.node_id` 时，必须拒绝并返回 `ERR_SHARE_ID_CONFLICT`。
3. **域成员资格校验**：`domains` 数组中的每一项必须是当前会话已通过 `domain.join` 认证的域，否则返回 `ERR_DOMAIN_NOT_JOINED`。
4. **E2EE 与个人主页前置校验**：
   - 若 `e2ee_enabled == true` 且 `visibility_mode != "link_only"`，`domains` 中任何无密域（`has_password == 0`）都将触发 `ERR_E2EE_REQUIRES_DOMAIN_PASSWORD`，且 `domain_wrapped_keys` 必须覆盖全部目标域。
   - 若 `public_profile_visible == true`，必须满足非 `link_only`、非 E2EE、非 `require_domain_auth` 且不含任何有密码域，否则返回 `ERR_PUBLIC_PROFILE_NOT_ALLOWED`。
   - 若 `require_domain_auth == true` 且指定了非空 `auth_domain_name`，该域必须存在于 `domains` 中且为有密码域。

### 4.2 完整控制面分享消息 Schema

#### `share.publish`（C → S）

```json
{
  "share_id": "01JGQ9M8K1Z2X3C4V5B6N7M8Q9",
  "kind": "folder",
  "title": "发布包-v1.0",
  "total_size": 104857600,
  "file_count": 12,
  "sha256": "",
  "manifest": {
    "entries": [
      { "index": 0, "path": "bin/app.exe", "size": 52428800, "mime": "application/octet-stream", "sha256": "..." }
    ]
  },
  "visibility_mode": "selected_domains",
  "domains": ["设计部-内网"],
  "public_profile_visible": false,
  "e2ee_enabled": false,
  "encrypted_manifest": "",
  "domain_wrapped_keys": {},
  "passcode": "",
  "require_domain_auth": false,
  "auth_domain_name": "",
  "max_downloads": null,
  "ttl_preset": "7d",
  "expires_at": 1798959115000,
  "updated_at": 1798354315000,
  "text_payload": null
}
```

- **E2EE 模式下强制约定**：`title` 必须为 `""`，`sha256` 必须为 `""`，`manifest` 必须为 `null`，`encrypted_manifest` 为 `Base64URL(EnvelopeV1)`（内含真实 `title`、明文 `sha256`、`entries`），`domain_wrapped_keys` 为 `{ "<domain_name>": "<Base64URL(EnvelopeV1)>" }`（`link_only` 时为空对象 `{}`）。
- **暂存纯文本** `text_payload`（仅 `kind == "text"` 且 `text_cache_enabled == true`）：`{ "content_base64": "...", "mime_type": "text/plain; charset=utf-8", "is_encrypted": false }`。若单条超限则返回 `ERR_TEXT_TOO_LARGE`（或按客户端降级为 `text_payload: null`、`text_cached: false` 在线托管）；若全服配额不足返回 `ERR_TEXT_CACHE_QUOTA_EXCEEDED`。
- **`share.publish` 响应（S → C）**：
  ```json
  {
    "share_id": "01JGQ9M8K1Z2X3C4V5B6N7M8Q9",
    "share_token": "AbCdEf...",
    "share_base_url": "https://share.example.com/s/AbCdEf...",
    "text_cached": false,
    "status": "active",
    "updated_at": 1798354315000
  }
  ```
  > 服务端**只返回不含 `#k=` 的 `share_base_url`**；客户端本地拼接 `#k=<content_key>` 得到最终展示与落库的 `share_url`。

#### `share.update`（C → S）

```json
{
  "share_id": "01JGQ9M8K1Z2X3C4V5B6N7M8Q9",
  "title": "发布包-v1.0.1",
  "visibility_mode": "all_domains",
  "domains": ["设计部-内网", "研发部"],
  "domain_wrapped_keys": {},
  "public_profile_visible": false,
  "passcode": "",
  "require_domain_auth": false,
  "auth_domain_name": "",
  "max_downloads": null,
  "updated_at": 1798354999000
}
```
响应与 `share.publish` 相同（`share_token` 保持不变）；若移除了某域，服务端向该域广播 `share.remove`。

#### `share.renew`（C → S）

```json
{
  "share_id": "01JGQ9M8K1Z2X3C4V5B6N7M8Q9",
  "ttl_preset": "7d",
  "expires_at": 1798959115000,
  "reset_download_count": true,
  "updated_at": 1798355000000,
  "text_payload": null
}
```
- **墓碑保留期内**：原地将 `status` 恢复为 `'active'`、清空 `expired_at`、刷新 `expires_at`（可选重置 `download_count = 0`），**保持原 `share_token` 不变**；若为文本且需离线可读，客户端重传 `text_payload`。
- **墓碑已被清理**：返回 `ERR_SHARE_NOT_FOUND`，客户端收到后自动回退为完整 `share.publish` 生成新链接并提示用户 URL 已变更。

#### `share.delete`（C → S）

请求：`{ "share_id": "01JGQ9M8K1Z2X3C4V5B6N7M8Q9" }`。服务端物理删除 `cached_texts`、`shares` 与 `share_domains`，向关联域推送 `share.remove`。

#### 两阶段 `share.sync`（C → S，重连对账，单批上限 `500` 条）

1. **阶段 1（清单上报）**：客户端发送
   ```json
   {
     "items": [
       { "share_id": "01JGQ...", "updated_at": 1798354315000, "domains": ["设计部-内网"] }
     ],
     "cursor": "",
     "final": true
   }
   ```
2. 服务端对比当前 `session.node_id` 的所有服务端活跃记录，清理本地已不存在的远端条目，并返回差异集合（冲突裁决以客户端本地状态为准）：
   ```json
   {
     "missing_share_ids": ["01JGQ_NEW..."],
     "outdated_share_ids": ["01JGQ_MOD..."],
     "revive_share_ids": ["01JGQ_EXPIRED_TOMBSTONE..."],
     "removed_share_ids": ["01JGQ_DELETED..."]
   }
   ```
3. **阶段 2（差量补齐）**：客户端仅针对 `missing_share_ids` 重发 `share.publish`、针对 `outdated_share_ids` 重发 `share.update`、针对 `revive_share_ids` 重发 `share.renew`。

#### `share.download_acquire` / `share.download_release`（P2P 下载次数原子预扣）

- 当分享设置了 `max_downloads IS NOT NULL`（如阅后即焚 `max_downloads = 1`）时，P2P（WebRTC/LAN）数据流不经服务端，因此**发布端在发送首片 `CHUNK_DATA` 前必须向服务端原子预扣**：
  - `share.download_acquire`：`{ "share_id": "...", "transfer_id": "..." }`
    - 服务端在事务内校验 `status='active'` 且 `download_count < max_downloads`，然后 `download_count += 1`；若达上限返回 `ERR_DOWNLOAD_LIMIT_REACHED`（并立即触发转墓碑）。
  - `share.download_release`：`{ "share_id": "...", "transfer_id": "..." }`
    - 仅当发布端确认在发送任何有效字节前连接中止时调用，服务端幂等回退该 `transfer_id` 对应的预扣计数（`max(0, download_count - 1)`）。
- 中转下载由服务端直接执行同一原子预扣逻辑。零服务器局域网模式下由发布端本地原子计数。

### 4.3 `all_domains` 成员变化同步规则

- 发布或对账时，客户端将 `visibility_mode = "all_domains"` 展开为该服务端上当前全部已加入的 `domains` 列表提交。
- 客户端后续在该服务端新加入域或退出域时，核心引擎自动遍历该服务端下所有 `visibility_mode = "all_domains"` 的活跃分享，发送 `share.update` 更新 `domains`（若分享开启了 E2EE 且新加入的是无密码域，则自动跳过该无密域并在界面提示）。

### 4.4 URL、多服务端 `ShareURL` 与个人主页 SQL 过滤谓词

| 链接类型 | 格式 | 说明 |
| :--- | :--- | :--- |
| **单条分享 URL** | `https://<server-host>/s/<share_token>[#k=<base64url-content-key>]` | `#k=<content_key>` 由客户端拼接；请求服务端时浏览器不会发送 fragment |
| **个人分享主页 URL** | `https://<server-host>/u/<public_profile_token>` | 严格公开过滤，见下方 SQL 谓词 |
| **App 唤起打开链接** | `multishare://open?url=<url-encoded-https-url>` | 保留原始 `#k=...`（在编码后的 `url` 值内）；App 弹窗预览后下载 |
| **App 唤起加入域** | `multishare://join?server=<url-encoded-server>&domain=<url-encoded-name>` | 若该域需密码，唤起后在客户端弹窗输入 |

客户端多服务端批量注册结果结构 `ShareURL`：
```json
{
  "server_id": "uuid-a",
  "server_name": "家庭NAS",
  "share_token": "AbCdEf...",
  "share_base_url": "https://nas.example.com/s/AbCdEf...",
  "share_url": "https://nas.example.com/s/AbCdEf...#k=..."
}
```

`/api/v1/public/users/{public_profile_token}` 精确过滤谓词：
```sql
SELECT s.*
FROM shares s
JOIN nodes n ON n.node_id = s.node_id
WHERE n.public_profile_token = ?
  AND s.status = 'active'
  AND (s.expires_at IS NULL OR s.expires_at > ?)
  AND (s.max_downloads IS NULL OR s.download_count < s.max_downloads)
  AND s.public_profile_visible = 1
  AND s.visibility_mode != 'link_only'
  AND s.e2ee_enabled = 0
  AND s.require_domain_auth = 0
  AND NOT EXISTS (
      SELECT 1 FROM share_domains sd
      JOIN domains d ON d.name = sd.domain_name
      WHERE sd.share_id = s.share_id AND d.has_password = 1
  )
ORDER BY s.created_at DESC;
```

---

## 5. 寻路状态机、WebRTC 信令与流式中转协议

### 5.1 寻路优先级与容灾策略

- **App / CLI 下载端**：
  1. `LAN 直连`：若 mDNS 已匹配到发布端且完成同域身份互验，优先走局域网直连。
  2. `WebRTC P2P`：经当前服务端信令交换 SDP / ICE（超时预算 `12s`）。
  3. `服务端流式中转`：检查该 `share_id` 所属的所有已连服务端中是否存在 `relay_enabled == true` 的服务端；若有则依次容灾中转；**若全部可用服务端均未开启转发，立即终止并返回 `ERR_P2P_FAILED_RELAY_DISABLED`**。
- **浏览器访客端**：
  1. 经 `/api/v1/public/shares/{token}/signal` 尝试 `WebRTC DataChannel P2P`（超时预算 `12s`）。
  2. P2P 失败后检查 `relay_enabled`：
     - `true`：非 E2EE 走原生 `GET /download`；E2EE 调用 `POST /relay-sessions` 建立 WS 中转隧道流式解密。
     - `false`：**立即展示 `ERR_P2P_FAILED_RELAY_DISABLED` 报错卡片**（「无法建立 P2P 直连，且当前服务端未开启转发选项」），并提供「在 Multi-Share 客户端中打开」按钮。

### 5.2 WebRTC P2P 与中转降级时序图

```mermaid
sequenceDiagram
    participant R as "接收端 (浏览器 / App)"
    participant S as "mshare-server"
    participant P as "发布端 (GUI / CLI)"

    R->>S: "GET /api/v1/public/shares/{token}"
    opt "需要提取码或域密码"
        R->>S: "POST /api/v1/public/shares/{token}/verify"
        S-->>R: "access_ticket + Path Cookie (TTL 15m)"
    end
    R->>S: "连接信令 WS (/signal，Cookie 或首帧 ws.auth)"
    R->>S: "rtc.offer { session_id, share_id, sdp }"
    S->>P: "rtc.offer { session_id, share_id, from_id, sdp }"
    P-->>S: "rtc.answer { session_id, share_id, sdp }"
    S-->>R: "rtc.answer { session_id, share_id, sdp }"
    R<<-->>P: "经 S 双向转发 rtc.ice"
    alt "WebRTC ICE 连接成功 (<= 12s)"
        R<<-->>P: "DataChannel 直连传输二进制分片帧"
    else "WebRTC P2P 失败"
        alt "服务端 relay_enabled == true"
            R->>S: "POST /relay-sessions (或非 E2EE GET /download)"
            S->>P: "relay.open { relay_session_id, publisher_ticket, mode }"
            P->>S: "WS /api/v1/relay/{relay_session_id} (Bearer publisher_ticket)"
            R->>S: "WS /api/v1/relay/{relay_session_id} (首帧 relay.auth)"
            S-->>R: "零落盘流式透传 + 令牌桶限速"
        else "服务端 relay_enabled == false"
            S-->>R: "HTTP 503 / ERR_P2P_FAILED_RELAY_DISABLED"
            Note over R: "提示: 无法建立 P2P 直连，且当前服务端未开启转发选项"
        end
    end
```

### 5.3 信令与中转控制消息 Schema

- `rtc.offer` / `rtc.answer`：
  ```json
  {
    "session_id": "01JGQ_RTC_SESSION",
    "share_id": "01JGQ9M8...",
    "target_node_id": "hex-sha256-pubkey",
    "from_id": "node_id_or_guest_id",
    "sdp": "v=0\r\n..."
  }
  ```
- `rtc.ice`：
  ```json
  {
    "session_id": "01JGQ_RTC_SESSION",
    "share_id": "01JGQ9M8...",
    "target_node_id": "hex-sha256-pubkey",
    "from_id": "node_id_or_guest_id",
    "candidate": { "candidate": "candidate:...", "sdpMid": "0", "sdpMLineIndex": 0 }
  }
  ```
- `relay.request`（App↔App 控制面申请中转会话，C → S）：
  ```json
  { "share_id": "01JGQ9M8...", "target_node_id": "hex-sha256-pubkey" }
  ```
  服务端校验 `relay.enabled == true`（否则返回 `ERR_P2P_FAILED_RELAY_DISABLED`），响应 `{ "relay_session_id": "...", "receiver_ticket": "...", "ws_path": "/api/v1/relay/...", "expires_in_sec": 30 }`，并同时向发布端推送 `relay.open`。
- `relay.open`（S → P）：
  ```json
  {
    "relay_session_id": "01JGQ_RELAY",
    "publisher_ticket": "Base64URL(256-bit)",
    "share_id": "01JGQ9M8...",
    "share_token": "AbCdEf...",
    "mode": "ws_tunnel",
    "file_idx": null,
    "zip": false,
    "range": "",
    "expires_in_sec": 30
  }
  ```
  其中 `mode` 为 `"http_stream"`（浏览器非 E2EE 原生 `GET /download`）或 `"ws_tunnel"`（App↔App 及浏览器 E2EE 双向密文隧道）。

### 5.4 统一二进制分片帧协议

数据通道统一采用大端序（Big-Endian）定长 28 字节帧头 + 变长载荷：

| 偏移 | 长度 | 字段 | 说明 |
| :--- | :--- | :--- | :--- |
| `0` | `2B` | `Magic` | 固定 `0x4D 0x53`（`"MS"`） |
| `2` | `1B` | `Version` | 固定 `0x01` |
| `3` | `1B` | `MsgType` | 帧类型枚举 |
| `4` | `4B` | `StreamID` | 并发流 ID |
| `8` | `4B` | `FileIndex` | 清单中文件索引（从 `0` 开始） |
| `12` | `4B` | `ChunkIndex` | 分片序号（从 `0` 开始） |
| `16` | `8B` | `Offset` | 文件字节偏移量 |
| `24` | `4B` | `PayloadLen` | 载荷字节长度（最大 `2 MiB`） |
| `28` | `PayloadLen` | `Payload` | JSON 控制体或原始 / `EnvelopeV1` 密文分片字节 |

帧类型 `MsgType`：`0x01 META_REQ`、`0x02 META_RESP`（可选字段 `max_chunk_size` 声明发布端支持的最大分片字节数，新版本默认 `1 MiB`）、`0x03 CHUNK_REQ`（含 `{ "ranges": [{ "start_chunk", "end_chunk" }], "chunk_size": <negotiated> }`）、`0x04 CHUNK_DATA`、`0x05 CHUNK_ACK`、`0x06 ZIP_STREAM_REQ`（`STORE` 零压缩流式 ZIP）、`0x07 TRANSFER_DONE`（`{ "file_index", "total_bytes", "sha256" }`）、`0x08 TRANSFER_ERR`（`{ "code", "message" }`）。

分片大小与控流（向后兼容协商）：
- WebRTC DataChannel：按 `META_RESP.max_chunk_size` 与 SCTP 协商的 `maxMessageSize` 动态选择分片（预留帧头与 `EnvelopeV1` 开销，旧发布端未返回 `max_chunk_size` 时封顶 `240 KiB`，常规 Chromium 默认协商 `240 KiB`，双端支持更大 `maxMessageSize` 时最高可协商至 `1 MiB`）。SCTP 接收缓冲 `16 MiB`、开启 RFC 9653 Zero-Checksum 协商、`RTO min = 200 ms`、`BufferedAmountLowThreshold = 4 MiB`、高水位暂停 `16 MiB`。
- LAN TCP/TLS 直连：新发布端默认协商 `1 MiB` 分片（兼容旧发布端 `256 KiB`），接收端聚合写盘缓冲 `4 MiB`；浏览器端同样使用 `4 MiB` 写入聚合缓冲减少落盘 IPC 调用。

---

## 6. 局域网 mDNS 发现与加速协议

服务类型：`_multishare._tcp.local.`

### 6.1 默认模式：同域已认证节点加速
TXT 记录仅含匿名轮换摘要：`ver=1`、`mode=domain`、`port=<lan-tls-port>`、`nonce=<8B-random-hex>`（每 `5` 分钟或网络切换轮换）、`dtags=<hex1>,<hex2>,...`（最多 16 个，`Trunc64(HMAC-SHA256(domain_auth_key, nonce))`）。命中后经自签名 TLS + Ed25519 挑战-应答核验对方确属同域在线成员，再直连传输分片帧。

### 6.2 可选模式：局域网零服务器直连
仅在用户显式开启时广播：`ver=1`、`mode=lan-open`、`port=<port>`、`nick=<url-encoded-nickname>`，免服务端同网直传，接收方默认弹出确认框（可选 6 位一次性配对确认码）。

---

## 7. HTTP REST API、票据鉴权、管理后台与本地控制 API

### 7.1 访问票据（`access_ticket`）与中转鉴权规范

- **严禁将票据放入 URL query 参数**，防止泄露至反向代理访问日志。
- `POST /api/v1/public/shares/{token}/verify` 校验成功时：
  - 返回 JSON：`{ "access_ticket": "<256-bit Base64URL>", "expires_at": 1798355215000, "scope": ["meta", "text", "signal", "download", "relay"] }`（TTL `15 分钟`，绑定单个 `share_token`，分享过期/删除时立即吊销）。
  - 同步下发严格路径限定 Cookie（供浏览器原生 `GET /download` 与同源 `/signal` 使用）：
    `Set-Cookie: mshare_ticket=<access_ticket>; Path=/api/v1/public/shares/{token}; HttpOnly; SameSite=Strict; Secure; Max-Age=900`（仅 `tls.mode == "off"` 且非 HTTPS 本地调试时省去 `Secure`）。
- **后续各端点携带方式**：
  - Fetch / App HTTP 请求（`/text`、`/relay-sessions`、解锁后的元数据）：`Authorization: Bearer <access_ticket>`。
  - 浏览器原生下载 `GET /download`：自动携带 Path Cookie；App/CLI 可用 `Authorization: Bearer`。
  - 访客 WebSocket `/signal`：浏览器依赖同源 Path Cookie，或在建连后 `5s` 内发送首帧 `{ "type": "ws.auth", "ticket": "<access_ticket>" }`；App/CLI 可用握手头 `Authorization: Bearer`。
  - 中转隧道 `/api/v1/relay/{relay_session_id}`：发布端与 App 接收端在握手头带 `Authorization: Bearer <role_ticket>`；浏览器在建连后 `5s` 内发送首帧 `{ "type": "relay.auth", "ticket": "<receiver_ticket>" }`。服务端严格校验 `1 publisher + 1 receiver` 配对后桥接透传，票据 TTL `30s`，超时自动销毁。

### 7.2 服务端公共 API

| 方法 | 路径 | 鉴权 / 说明 |
| :--- | :--- | :--- |
| `GET` | `/api/v1/public/info` | 公开；返回服务端版本、能力摘要、`canonical_server_origin` 与是否需要 `server_token` |
| `GET` | `/api/v1/public/shares/{token}` | 实时校验过期与下载上限。若开启 `passcode` 或 `require_domain_auth` 且无有效 `access_ticket`，仅返回脱敏摘要与校验标记（**绝不暴露私有域名列表**）；E2EE 模式下 `title`/`sha256` 为空 |
| `POST` | `/api/v1/public/shares/{token}/verify` | 请求体 `{ "passcode?": "...", "domain_name?": "...", "domain_auth_key?": "Base64URL(32B)" }`；若未指定 `auth_domain_name` 则允许任一绑定加密域匹配；受每 IP 限频保护，成功签发 `access_ticket` 与 Path Cookie |
| `GET` | `/api/v1/public/shares/{token}/text` | 若需鉴权则校验 `access_ticket`；返回服务端暂存纯文本（E2EE 返回 `EnvelopeV1`） |
| `GET` | `/api/v1/public/shares/{token}/download` | 校验 `access_ticket`（如需）与 `relay.enabled`；非 E2EE 中转流式下载（支持 `?file_idx=N`、`?zip=1` 与 HTTP `Range`）；未开转发返回 `503 ERR_P2P_FAILED_RELAY_DISABLED` |
| `POST` | `/api/v1/public/shares/{token}/relay-sessions` | 校验 `access_ticket`（如需）与 `relay.enabled`；为 App/浏览器 E2EE 申请一次性中转会话，返回 `{ "relay_session_id", "receiver_ticket", "ws_path", "expires_in_sec": 30 }` 并向发布端发 `relay.open` |
| `WS` | `/api/v1/public/shares/{token}/signal` | 校验 `access_ticket`（如需）；访客 WebRTC 信令通道 |
| `GET` | `/api/v1/public/users/{public_profile_token}` | 按第 4.4 节 SQL 谓词返回个人公开分享列表 |
| `WS` | `/api/v1/ws` | 客户端控制面 WebSocket |
| `WS` | `/api/v1/relay/{relay_session_id}` | 反向中转数据隧道（凭一次性角色票据配对） |

### 7.3 管理后台 API（`/api/v1/admin/...`，默认关闭）

| 方法 | 路径 | 说明 |
| :--- | :--- | :--- |
| `POST` | `/api/v1/admin/login` | 校验管理员口令（统一 Argon2id PHC），签发 `HttpOnly` + `SameSite=Strict` Cookie |
| `POST` | `/api/v1/admin/logout` | 销毁管理会话 |
| `GET` | `/api/v1/admin/overview` | 在线节点数、域数、活跃/墓碑分享数、暂存文本占用、实时/累计中转流量、`relay` 状态 |
| `GET` | `/api/v1/admin/nodes` | 在线节点列表（不暴露密钥与票据） |
| `GET` | `/api/v1/admin/domains` | 域列表（不返回密码哈希） |
| `PATCH` | `/api/v1/admin/relay` | 热开关转发并持久化至 `server_settings`，广播 `server.capabilities.updated` |
| `PATCH` | `/api/v1/admin/text-cache` | 热更新暂存文本开关与上限配置 |

### 7.4 本地 GUI ↔ `mshare-core` 控制 API（`http://127.0.0.1:<port>/local/v1/...`）

全部请求须带启动握手返回的 `Authorization: Bearer <token>`：

| 方法 | 路径 | 说明 |
| :--- | :--- | :--- |
| `GET` | `/local/v1/status` | 节点身份、昵称、各服务端连接状态、LAN 模式状态 |
| `GET/POST/DELETE` | `/local/v1/servers` | 管理已连接服务端 |
| `GET/POST/DELETE` | `/local/v1/domains` | 加入/列出/退出 `(server_id, domain_name)` |
| `GET/POST/PATCH/DELETE` | `/local/v1/shares` | 管理个人分享列表、续期、重绑源文件、批量返回 `[]ShareURL` |
| `POST` | `/local/v1/links/inspect` | 解析 `https://` 或 `multishare://` 链接并拉取预览信息与预计链路 |
| `GET/POST/PATCH/DELETE` | `/local/v1/transfers` | 任务队列、暂停/断点续传、取消 |
| `POST` | `/local/v1/lan/toggle` | 显式开关零服务器局域网直连模式 |
| `GET` | `/local/v1/events` | Server-Sent Events（SSE）实时状态与进度推送 |
| `POST` | `/local/v1/shutdown` | 优雅关闭核心并通知服务端下线 |

---

## 8. 统一错误码矩阵

| 错误码 | HTTP 参考 | 触发条件 | 标准中文提示文案 |
| :--- | :--- | :--- | :--- |
| **`ERR_P2P_FAILED_RELAY_DISABLED`** | `503` | 浏览器 P2P 失败且服务端 `relay.enabled == false`；或 App/CLI 端 LAN 与 P2P 均失败且所有可用服务端均未开转发 | **无法建立 P2P 直连，且当前服务端未开启转发选项** |
| `ERR_BAD_REQUEST` | `400` | 请求格式非法、缺少必填字段或域名格式不合规 | 请求参数无效 |
| `ERR_UNSUPPORTED_VERSION` | `400` | 协议信封版本号 `v` 不受支持 | 客户端与服务端协议版本不兼容 |
| `ERR_UNAUTHORIZED` | `401` | 未认证调用受保护接口（含管理后台未登录） | 未登录或认证已失效 |
| `ERR_FORBIDDEN` | `403` | 试图修改/删除/续期/预扣他人 `node_id` 归属的分享 | 无权操作该分享条目 |
| `ERR_RATE_LIMITED` | `429` | 超过每 IP 提取码/域密码/管理登录限频阈值 | 操作过于频繁，请稍后重试 |
| `ERR_AUTH_SIGNATURE_INVALID` | `401` | Ed25519 握手签名或 `node_id` 派生校验失败 | 节点身份签名校验失败 |
| `ERR_AUTH_NONCE_EXPIRED` | `401` | 握手 `nonce` 过期、重复使用或客户端时钟偏移超 ±5 分钟 | 握手挑战已过期，请检查系统时间后重试 |
| `ERR_SERVER_TOKEN_INVALID` | `401` | 服务端开启 `server_token` 且未携带或错误 | 服务端接入密钥无效 |
| `ERR_TICKET_INVALID_OR_EXPIRED` | `401` | `access_ticket` 缺失、无效、不匹配或已过期/吊销 | 访问凭证无效或已过期，请重新验证 |
| `ERR_DOMAIN_CREATE_FORBIDDEN` | `403` | 禁止公开建域或域名不在白名单 | 当前服务端不允许创建该域 |
| `ERR_DOMAIN_FULL` | `403` | 域内在线节点达到 `max_peers_per_domain` | 当前域在线人数已满 |
| `ERR_DOMAIN_NOT_JOINED` | `403` | 发布或更新时引用了当前会话尚未加入的域 | 尚未加入目标域，无法发布到该域 |
| `ERR_DOMAIN_REQUIRES_PASSWORD` | `403` | 加入已存在加密域时未提供密码 | 该域已设置密码，请输入密码后加入 |
| `ERR_DOMAIN_HAS_NO_PASSWORD` | `403` | 加入已存在无密域时错误提供了密码 | 该域未设置密码，请留空密码后加入 |
| `ERR_DOMAIN_INVALID_PASSWORD` | `403` | 加入已存在加密域时 `domain_auth_key` 不匹配 | 域密码校验失败 |
| `ERR_E2EE_REQUIRES_DOMAIN_PASSWORD` | `400` | 对无密码域启用域内 E2EE 分享 | 无密码域不支持域内端到端加密，请改用「仅链接可见」分享 |
| `ERR_PUBLIC_PROFILE_NOT_ALLOWED` | `400` | 试图将 `link_only`、E2EE、域鉴权或有密域条目设为个人主页公开 | 该分享不满足个人主页公开条件 |
| `ERR_SHARE_ID_CONFLICT` | `409` | 发布时 `share_id` 已被其他 `node_id` 占用 | 分享标识冲突，请重试 |
| `ERR_SHARE_NOT_FOUND` | `404` | `share_token` / `share_id` 不存在，或过期墓碑已被清理 | 分享不存在或已被清理 |
| `ERR_SHARE_EXPIRED` | `410` | 分享处于过期墓碑保留期内（或实时判定已过 `expires_at`） | 该分享已过期失效 |
| `ERR_PUBLISHER_OFFLINE` | `503` | 未暂存内容（或文件类）且发布端当前离线 | 发布端当前离线，请等待对方上线后重试 |
| `ERR_SOURCE_FILE_MISSING` | `404` | 发布端本地源文件已移动、删除或权限失效 | 发布端源文件缺失或无法读取 |
| `ERR_PASSCODE_REQUIRED` | `401` | 分享设置了提取码且尚未校验 | 请输入提取码后再访问 |
| `ERR_PASSCODE_INVALID` | `403` | 提取码不匹配 | 提取码错误 |
| `ERR_DOMAIN_AUTH_REQUIRED` | `401` | 分享开启了 `require_domain_auth` 且尚未校验 | 请输入该分享所属域的名称与密码 |
| `ERR_DOWNLOAD_LIMIT_REACHED` | `410` | 已达到 `max_downloads` 下载次数上限 | 该分享已达到最大下载次数 |
| `ERR_TEXT_TOO_LARGE` | `413` | 暂存纯文本超过服务端 `text_cache.max_bytes` | 纯文本超过服务端暂存大小上限 |
| `ERR_TEXT_CACHE_QUOTA_EXCEEDED` | `507` | 服务端暂存文本总配额已满 | 服务端暂存文本空间已满 |
| `ERR_RELAY_FILE_TOO_LARGE` | `413` | 需走中转的文件超过 `relay.max_file_bytes` | 文件超过服务端中转大小上限 |
| `ERR_RELAY_RATE_LIMITED` | `429` | 服务端中转并发会话已满或触发限流 | 服务端当前中转负载较高，请稍后重试 |
| `ERR_RELAY_SESSION_EXPIRED` | `410` | 中转会话或一次性角色票据已过期（超 30s） | 中转会话已过期，请重新发起下载 |
| `ERR_CHECKSUM_MISMATCH` | `500` | 传输完成后的 SHA-256 校验与清单不一致 | 文件完整性校验失败，请重试断点续传 |

> **实现要求**：对于 `ERR_P2P_FAILED_RELAY_DISABLED`，服务端与客户端必须保持错误码与标准中文文案严格一致。浏览器端必须同时展示「在 Multi-Share 客户端中打开」按钮，并提示管理员可在 `config.yaml` 或 `/admin` 后台开启 `relay.enabled`。
