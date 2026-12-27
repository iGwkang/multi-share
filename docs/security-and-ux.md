# 安全加密、全端交互设计与分阶段实施路线

本文档规定 `multi-share` 的威胁模型、诚实 E2EE 边界、`EnvelopeV1` 字节级加密封包格式与互通测试向量、浏览器 WASM Argon2id 与大文件流式写入策略、独立 CLI 命令树与 TUI 交互、Flutter 5 端 GUI 系统集成，以及校准后的分阶段开发与验收标准。

---

## 1. 安全威胁模型与混合加密设计

### 1.1 两种安全模式信任边界对比

| 维度 | 默认模式（标准传输加密） | 严格 E2EE 模式（按域/按条目可选） |
| :--- | :--- | :--- |
| **传输链路加密** | HTTPS（TLS 1.2+）+ WebRTC DTLS | HTTPS（TLS 1.2+）+ WebRTC DTLS + 应用层 `EnvelopeV1`（`AES-256-GCM`） |
| **P2P 直连（LAN/WebRTC）** | 服务端不可见文件与文本内容 | 服务端不可见内容 |
| **服务端中转文件** | 服务端内存中短暂过境（零落盘），信任自部署服务端 | 服务端仅见密文分片，无法还原文件名、目录树、文件内容或明文哈希 |
| **服务端暂存纯文本** | 服务端数据库明文保存至过期 | 服务端仅保存 `EnvelopeV1` 密文封包与密文字节长度 |
| **密钥分发与前置条件** | 无需额外密钥 | `link_only` 置于 URL `#k=<content_key>` fragment（不发往服务端）；域内 E2EE **仅支持有密码域**（由 `domain_e2ee_key` 包裹），无密码域强行开启返回 `ERR_E2EE_REQUIRES_DOMAIN_PASSWORD` |
| **浏览器下载大文件体验** | 原生 HTTP 流式下载（GB 级零内存压力） | 浏览器前端流式解密（优先 File System Access API，降级见第 2.2 节） |

> **域内 E2EE 密码强度与威胁边界说明**：
> - 绑定 `canonical_server_origin` 的 KDF 盐与随机盐 Argon2id 落库可分别防御跨服务端重放和拖库重放。
> - 若遭遇**主动恶意服务端**截获在线 `domain_auth_key`，对方仍可能对弱域密码进行离线字典攻击，从而同时还原 `domain_auth_key` 与 `domain_e2ee_key`。因此：**域内 E2EE 建议使用 ≥12 位高熵域密码；对不可信公网服务端的高敏感分享，优先采用 `link_only` 的 256-bit 随机 `#k=<content_key>` 链接**。

### 1.2 E2EE 模式下服务端可见与不可见字段清单

| 分类 | 字段明细 |
| :--- | :--- |
| **服务端不可见（严格保密）** | 真实分享标题（`shares.title` 置 `""`）、文件名与目录树（藏于 `encrypted_manifest`）、文件内容、明文 SHA-256 指纹（`shares.sha256` 置 `""`）、暂存纯文本明文、URL `#k=<content_key>` 密钥 |
| **服务端可见（路由与配额所需结构元数据）** | `share_id`、`share_token`、`node_id`、`kind`、`total_size`（总字节近似值）、`file_count`、`visibility_mode`、绑定域名与 `wrapped_key` 密文、密文文本大小、`status`、`created_at`、`updated_at`、`expires_at`、`max_downloads`、`download_count` |

### 1.3 `EnvelopeV1` 统一密文封包规范（跨 Go / Dart / WebCrypto 互通）

所有应用层 `AES-256-GCM` 加密对象统一采用如下大端序字节布局：

```text
+-------------+--------------+-----------------------+-------------+
| version(1B) |  nonce(12B)  |   ciphertext(N bytes) |  tag(16B)   |
|    0x01     |  CSPRNG/派生  |      加密载荷密文      | GCM AuthTag |
+-------------+--------------+-----------------------+-------------+
```

- 除 `CHUNK_DATA` 流式帧外，序列化至 JSON 或 `share_domains.wrapped_key` 时采用无填充 `Base64URL`（RFC 4648 `RawURLEncoding`）。
- 四类对象的密钥、Nonce 与附加认证数据（AAD）精确定义如下：

| 对象类型 | 加密密钥（32B） | `nonce(12B)` 构造 | 精确 AAD 字节串（`UTF8` + 大端序整数） |
| :--- | :--- | :--- | :--- |
| **`keywrap`**（`share_domains.wrapped_key`） | `domain_e2ee_key` | 随机 `12B` CSPRNG | `"mshare-v1\|keywrap\|" \|\| share_id \|\| "\|" \|\| domain_name` |
| **`manifest`**（`encrypted_manifest`，内含 `{"title","sha256","entries"}`） | `content_key` | 随机 `12B` CSPRNG | `"mshare-v1\|manifest\|" \|\| share_id` |
| **`text`**（`cached_texts.content_blob`） | `content_key` | 随机 `12B` CSPRNG | `"mshare-v1\|text\|" \|\| share_id \|\| "\|" \|\| mime_type` |
| **`chunk`**（`CHUNK_DATA` 载荷） | `content_key` | `stream_prefix(8B) \|\| BE32(chunk_index)` | `"mshare-v1\|chunk\|" \|\| share_id \|\| "\|" \|\| BE32(file_index) \|\| "\|" \|\| BE32(chunk_index) \|\| "\|" \|\| is_final(1B)` |

- `stream_prefix(8B)` 由发送端在每次发起加密传输流时用 `CSPRNG` 生成，置于加密后的 `META_RESP` 或首帧流控元数据中；严禁在同一 `content_key` 下复用相同的 `stream_prefix` 重写分片。
- 跨端互通要求：阶段一在 `pkg/protocol/testdata/crypto_vectors.json` 固化一组确定性测试向量（包含 `canonical_server_origin`、`domain_name`、域密码、预期 `domain_auth_key`/`domain_e2ee_key`、`content_key`、`EnvelopeV1` 的 `keywrap`/`manifest`/`text`/`chunk` 密文与 AAD 篡改负例）；Go、Flutter 与 Web 前端测试套件均须校验同一份向量文件 100% 字节一致。

### 1.4 服务端与客户端防滥用措施

- **接入控制**：默认开放免注册连接，支持按需启用 `auth.server_token`、`domain.allow_public_create: false` 与 `domain.whitelist`。
- **反代与 IP 限频安全**：`server.trust_proxy_headers` 默认 `false`；仅在配置为 `true` 且直连来源命中 `server.trusted_proxies` CIDR 时采信 `X-Forwarded-*`，防止伪造请求头绕过每 IP 限频（默认 `20 次/分钟`）。
- **资源与带宽防护**：中转默认关闭（`relay.enabled: false`）；开启后受 `max_file_bytes`、全局 `rate_limit_bps`、单连接 `per_conn_bps` 与 `max_concurrent_sessions` 四重保护；暂存文本受单条 `1 MiB` 与总配额 `256 MiB` 约束。
- **管理后台隔离**：`/admin` 与 `/api/v1/admin/*` 在未配置统一 Argon2id PHC 口令时完全不挂载；登录后采用 `HttpOnly`、`SameSite=Strict`、`Secure`（HTTPS 下）Cookie。
- **本地控制面安全**：桌面子进程与移动 `gomobile` 暴露的 `127.0.0.1:<port>` 强制校验一次性随机 Bearer Token、`Host` 与 `Origin`。
- **个人主页隐私**：`/u/<public_profile_token>` 严格执行 `protocol.md` 第 4.4 节 SQL 谓词，绝不暴露 `link_only`、E2EE、域鉴权或绑定了有密码域的分享。

---

## 2. 浏览器 Web 落地页（SPA）交互与大文件策略

访客页面与 `/admin` 管理面板经 `go:embed` 内嵌于 `mshare-server` 单二进制中，**零外部 CDN 依赖**。
- **浏览器端域密码派生**：由于浏览器原生 Web Crypto 不提供 Argon2id，SPA 本地打包轻量纯 WASM Argon2id 实现（如 `hash-wasm`，约 `20 KiB` gzipped），与原生 `Web Crypto` 的 `HKDF-SHA256`、`AES-256-GCM` 组合实现与 Go/Dart 完全一致的密钥派生与解密。

### 2.1 打开分享 URL 完整交互状态机

1. **读取元信息**：请求 `GET /api/v1/public/shares/{token}`，同时从 `window.location.hash` 本地提取 `#k=<content_key>`（仅留存浏览器内存，绝不发往服务端）。
   - 若返回 `ERR_SHARE_EXPIRED`：提示「该分享已过期失效」。
   - 若返回 `ERR_DOWNLOAD_LIMIT_REACHED`：提示「该分享已达到最大下载次数」。
2. **权限校验与票据获取（按需）**：
   - 若返回 `passcode_required` 或 `domain_auth_required`，展示校验表单（开启域鉴权时访客需手动输入**域名与密码**，服务端不会提前泄漏私有域名）。
   - 域密码由浏览器内置 Argon2id WASM 结合 `canonical_server_origin` 本地计算 `domain_auth_key`，提交 `POST /api/v1/public/shares/{token}/verify`。
   - 验证通过后，服务端返回 `access_ticket`（TTL `15 分钟`）并同步种下严格 Path 限定的 `HttpOnly; SameSite=Strict` Cookie；后续 Fetch 请求带 `Authorization: Bearer <access_ticket>`，原生 `/download` 与同源 `/signal` 自动携带 Path Cookie（或首帧 `ws.auth`）。
3. **内容呈现与下载分支**：
   - **纯文本（已暂存）**：拉取 `/text`（E2EE 在浏览器内存解密 `EnvelopeV1`），支持语法高亮、一键复制与下载 `.txt`。
   - **纯文本（未暂存）/ 单文件 / 多文件 / 文件夹**：
     - 展示标题（E2EE 在本地解密 `encrypted_manifest` 后展示真实标题与目录树）、发布者昵称、总大小、过期时间；支持单文件下载或流式 ZIP。
     - 若发布端离线且无暂存文本：显示「发布端当前离线，请等待对方上线后刷新重试」。
     - 若发布端在线：点击下载后立即进入 **WebRTC P2P 寻路**（实时提示「正在尝试 P2P 直连…（最长 12s）」）。
       - **P2P 成功**：通过 DataChannel 传输（E2EE 边收边解），展示速率、进度条与 `P2P 直连` 徽标。
       - **P2P 失败且 `relay_enabled == true`**：提示「直连未成功，正在切换服务端中转…」：
         - 非 E2EE：触发浏览器原生 `GET /api/v1/public/shares/{token}/download`（携带 Path Cookie）。
         - E2EE：调用 `POST /api/v1/public/shares/{token}/relay-sessions` 获取 `{ relay_session_id, receiver_ticket, ws_path }`，连接 WS 后 `5s` 内发送首帧 `{ "type": "relay.auth", "ticket": "<receiver_ticket>" }` 接收密文分片并前端流式解密。
       - **P2P 失败且 `relay_enabled == false`**：弹出醒目报错卡片，显示标准提示 **`无法建立 P2P 直连，且当前服务端未开启转发选项`**，并附带主按钮 **「在 Multi-Share 客户端中打开」**（跳转 `multishare://open?url=<encoded>`）及管理员开启 `relay.enabled` 指引。

### 2.2 浏览器端大文件写入降级策略

| 场景 | 写入策略 | 内存占用与上限提示 |
| :--- | :--- | :--- |
| **非 E2EE + 服务端中转** | 原生 HTTP 下载（`/download` + Path Cookie） | 浏览器底层直写磁盘，支持 GB 级文件与原生断点续传，零 JS 内存压力 |
| **WebRTC P2P 或 E2EE 解密流（Chrome / Edge 等桌面 Chromium）** | File System Access API（`showSaveFilePicker`）流式写入 | 边收边解边落盘，支持 GB 级大文件 |
| **WebRTC P2P 或 E2EE 解密流（Firefox / Safari 等）** | 优先 Service Worker 流式下载（StreamSaver 模式），不支持时降级为内存 `Blob` | 内存 `Blob` 模式下文件超过 `512 MiB` 时，界面主动预警并推荐点击「在 Multi-Share 客户端中打开」 |

---

## 3. 独立 CLI（`mshare`）命令树与 TUI 规范

CLI 拥有独立的配置目录与 `NodeID`，与桌面 GUI 完全隔离。支持纯表格、`--json` 与终端二维码（`--qr`）。

### 3.1 命令树与常用示例

```text
# 服务端管理
mshare server add <url> [--name <alias>] [--token <server-token>]
mshare server ls [--json]
mshare server rm <name-or-id>
mshare server status [name-or-id]

# 域管理（按服务端 + 域名隔离；省略 --server 时使用默认/唯一服务端）
mshare domain join <domain-name> [--server <name>] [--password-stdin | --no-password]
mshare domain ls [--server <name>] [--json]
mshare domain leave <domain-name> [--server <name>]

# 发布分享（默认前台保持做种；--scope 默认为 all）
mshare share <path...|-> [--text "..."] [--title "..."]
             [--ttl 1d|3d|7d|30d|never]
             [--scope all|domains|link]
             [--domains d1,d2] [--servers s1,s2]
             [--e2ee] [--passcode <code|ask>] [--require-domain-auth] [--auth-domain <name>]
             [--max-downloads <N>] [--public-profile]
             [--qr] [--json] [--detach-if-cached]

# 我的分享管理
mshare list [--status active|expired|all] [--json]
mshare renew <share-id> --ttl 7d [--reset-downloads]
mshare rm <share-id>

# 下载 / 打开分享链接
mshare get <url|share-id> [-o <output-dir>] [--passcode <code>] [--domain <name>] [--domain-pass <pwd>] [--file-idx <N>] [--zip]

# 显式开启局域网零服务器直连模式
mshare lan start [--nick <name>] [--pin]
mshare lan discover

# 多条目驻留做种 & 交互式终端面板
mshare serve
mshare tui
```

### 3.2 CLI 关键体验与约束

- 发布完成立即打印各个服务端生成的 `share_url`（由客户端将 `share_base_url` 与可选 `#k=<content_key>` 拼接得到）；`--json` 输出完整 `[]ShareURL` 数组；`--qr` 在终端渲染 ASCII 二维码。
- 发布参数校验：若对无密码域指定 `--e2ee`（且非 `--scope link`），立即拒绝并提示 `ERR_E2EE_REQUIRES_DOMAIN_PASSWORD`；若 `--public-profile` 与 `--scope link` / `--e2ee` / `--require-domain-auth` / 有密码域组合使用，立即拒绝并提示 `ERR_PUBLIC_PROFILE_NOT_ALLOWED`。
- `mshare renew` 若命中服务端墓碑则原地复活并保持 `share_token` 不变；若服务端墓碑已被清理则返回说明并自动回退为 `share.publish` 输出新链接。
- 若无法直连且对应服务端均未开启转发，以非零退出码结束，并在 stderr 输出：`错误 [ERR_P2P_FAILED_RELAY_DISABLED]: 无法建立 P2P 直连，且当前服务端未开启转发选项`。

### 3.3 交互式 TUI（`mshare tui`）布局

四区域键盘驱动面板（`Tab` 切区、`j/k` 导航、`/` 搜索、`y` 复制 `share_url`、`r` 续期、`q` 退出）：左侧栏（已连服务端及 `[中转开]`/`[仅P2P]` 徽标与下属域）、主视图（域内在线节点与可见分享）、我的分享页（活跃/墓碑过期/源文件异常、批量复制多服务端 URL、一键续期/删除）、底部状态栏（活跃传输任务速率与链路）。

---

## 4. 跨平台 Flutter GUI 交互与系统集成

### 4.1 信息架构与核心页面

1. **域与发现**：按服务端树状展开已加入域；展示在线节点、设备类型与分享列表，支持过滤。
2. **我的分享**：统一展示个人全部分享、可见范围标签（全部域 / 指定域 / 仅链接）、过期倒计时、`已过期` 一键续期（提示是否保留原链接或已重建新链接）、`源文件缺失` / `源文件已变更` 红标与重绑。
3. **传输队列**：显示进行中/暂停/已完成/失败任务、实际链路（`局域网直连` / `WebRTC P2P` / `服务端中转`）、实时速率与断点续传。
4. **局域网直连**：查看默认同域 mDNS 加速状态；提供「局域网零服务器直连模式」显式开关。
5. **设置**：昵称、默认下载目录、服务端管理、托盘保活、个人分享主页 `/u/<public_profile_token>` 入口与复制。

**发布分享弹窗互斥校验**：
- 选择的目标域包含**无密码域**时，禁用「严格 E2EE」开关并提示「无密码域不支持域内 E2EE，请切换为『仅链接可见』以启用 `#k=` 加密」。
- 勾选「显示在个人分享主页」时，自动互斥禁用「仅链接可见」「严格 E2EE」「要求域密码校验」与有密码域选项，并明确提示「该分享将在个人主页对任何拿到主页链接的人公开可见」。
- 发布完成后弹出 **URL 汇总面板**：逐行展示每个服务端 `share_url`（支持一键复制全部链接与二维码）。

### 4.2 系统深链注册与打开确认流程

| 平台 | `multishare://` 协议注册方式 |
| :--- | :--- |
| Windows | 安装器写入注册表 `HKCU\Software\Classes\multishare` |
| macOS | `Info.plist` 配置 `CFBundleURLTypes` |
| Linux | `.desktop` 文件注册 `MimeType=x-scheme-handler/multishare;` 并执行 `xdg-mime` |
| Android | `AndroidManifest.xml` 配置 `intent-filter`（`scheme="multishare"`） |
| iOS | `Info.plist` 配置 `CFBundleURLTypes` |

无论是点击浏览器按钮触发 `multishare://open?url=...`，还是 App 内粘贴 `https://.../s/...`，都统一弹出「分享预览与下载确认窗」（展示标题、发送者、目录树/大小、预计链路、按需提取码或域名+域密码框、保存目录）。

### 4.3 桌面与移动端专项体验

- **桌面端托盘保活**：关闭主窗口默认最小化至系统托盘保活做种。
- **Android**：Foreground Service 保活在线分享与进行中传输；注册 `ACTION_SEND` / `ACTION_SEND_MULTIPLE` 接入系统 Share Sheet。
- **iOS**：文件分享期间展示「请保持前台运行」横幅与屏幕常亮开关；通过 Security-Scoped Bookmark 持久化已选文件权限，失效时在列表显式标记。

---

## 5. 分阶段实施路线与验收标准

### 阶段一：Go 协议层、服务端、Web 落地页与独立 CLI 闭环

**目标产物**：
- `pkg/protocol`（含 `testdata/crypto_vectors.json`）、`internal/crypto`、`internal/storage/{serverdb,clientdb}`、`internal/transport/{lan,webrtc,relay}`、`internal/core`
- `cmd/mshare-server`（纯 Go SQLite、两阶段墓碑 GC、内置 STUN、信令、可选流式中转、Web SPA 含 `hash-wasm` Argon2id、默认关闭的 `/admin` 热开关后台）
- `cmd/mshare`（完整子命令、`serve`、`tui`）与 `cmd/mshare-core`（本地受管子进程 RPC 接口）
- `deploy/`（`Dockerfile`、`docker-compose.yml`、`config.example.yaml`、Nginx/Caddy 示例）

**验收标准**：
1. 单元测试覆盖：Ed25519 握手与 nonce 一次性/过期/时钟偏移校验、绑定 Origin 的域密码双密钥派生与匹配矩阵、二进制分片帧编解码、`EnvelopeV1`（`keywrap`/`manifest`/`text`/`chunk`）跨向量一致与 AAD 防篡改负例。
2. 端到端集成测试：
   - 首个无密/有密建域、错误密码与异构密码拒绝、`ERR_DOMAIN_FULL` 与白名单拒绝。
   - 多服务端加入同名域互不混淆；`link_only` 批量产出多个 `share_url` 且服务端返回 `share_base_url` 不含 `#k=`。
   - `all_domains` 加退域自动触发 `share.update` 同步；两阶段 `share.sync` 在重连后精准补齐缺失/过期差异项。
   - 写操作跨节点所有权拒绝（`ERR_FORBIDDEN`）与 `share_id` 冲突拒绝（`ERR_SHARE_ID_CONFLICT`）。
   - 墓碑生命周期：过期后立即清理暂存文本并返回 `ERR_SHARE_EXPIRED`；墓碑期内 `share.renew` 原地复活并保持 `share_token`；墓碑清理后 `share.renew` 回退完整 `share.publish`。
   - 无密域开启域内 E2EE 返回 `ERR_E2EE_REQUIRES_DOMAIN_PASSWORD`；个人主页过滤谓词严格拦截 `link_only`、E2EE、域鉴权与有密域条目。
   - P2P `max_downloads=1`（阅后即焚）原子预扣防止并发超发；`/verify` 签发 `access_ticket`（Path Cookie/Bearer）与 `/relay-sessions` 一次性角色票据鉴权通过。
   - **关键负向用例**：模拟 P2P 失败且服务端 `relay.enabled: false`，浏览器与 CLI 均精准返回 `ERR_P2P_FAILED_RELAY_DISABLED` 与标准中文提示；随后经 `/api/v1/admin/relay` 热开启转发，客户端立即收到 `server.capabilities.updated` 并可成功中转下载。
3. `trust_proxy_headers: false` 默认情况下，伪造 `X-Forwarded-For` 无法绕过限频。
4. `CGO_ENABLED=0` 可成功编译 `mshare-server`、`mshare` 与 `mshare-core`。

### 阶段二：Flutter 5 端 GUI 与系统集成

**目标产物**：桌面三端（受管 `mshare-core` 子进程 + 托盘保活 + 深链）与移动双端（`gomobile` `.aar` / `.xcframework` + Android 前台服务/Share Sheet + iOS 前台常亮/Bookmark），以及跨端复用 `crypto_vectors.json` 的 Dart 加解密单测。

**验收标准**：桌面 GUI 与独立 `mshare` CLI 完全隔离并可互通传输；关闭窗口托盘保活；浏览器唤起 `multishare://open?url=...` 弹出预览确认窗；发布弹窗正确执行无密域 E2EE 与个人主页互斥校验。

### 阶段三：严格 E2EE 浏览器流式解密完善与自动化发布

**目标产物**：SPA 完整接入 `hash-wasm` Argon2id + Web Crypto `EnvelopeV1` 流式解密 + File System Access API / StreamSaver 降级；GitHub Actions 跨平台构建与多架构 Docker 镜像；完整运维部署手册。

**验收标准**：
1. 严格 E2EE 模式下，服务端抓包与 SQLite 文件中均**不可见任何明文标题、文件名、目录树、文件内容、明文 SHA-256 指纹、暂存文本明文或 `#k=` 密钥**（仅保留第 1.2 节所列的路由与配额结构字段）。
2. Web 前端通过同一份 `crypto_vectors.json` 互通测试向量校验，并在 Chrome / Edge / Firefox / Safari 上按降级矩阵完成下载。
