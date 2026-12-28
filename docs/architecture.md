# 系统总体架构与数据模型

本文档定义 `multi-share` 的总体拓扑、跨平台运行时架构、服务端内部组件、客户端与服务端完整 SQLite Schema 以及服务端配置规范，作为后续 Go 核心、服务端与 Flutter GUI 实现的直接依据。

---

## 1. 设计目标与核心不变量

在任何模块设计、重构或优化中，必须守住以下不变量：

1. **源端托管，文件零服务端落盘**：文件、多文件集合与文件夹内容始终仅保留在发布端本地。桌面端按文件路径引用，不重复拷贝源文件；服务端仅保存元数据与可选的有限暂存文本，绝不把文件内容写入服务端磁盘或数据库。
2. **纯文本有限暂存**：仅纯文本条目允许服务端在有效期内暂存（默认单条上限 `1 MiB` / `1048576` 字节，服务端管理员可调整上限、总配额或关闭）。当发布端离线时，已暂存文本在过期前仍可查看；若开启 E2EE，服务端仅保存密文封包。
3. **多服务端 × 多域严格隔离**：域以 `(server_id, domain_name)` 为唯一标识，允许客户端在不同服务端加入同名域而互不混淆。域成员完全平等，无房主或管理员权限层级；首个加入某不存在域的客户端所提供的「名称 + 密码校验值」锁定该域。域内 E2EE 仅允许绑定有密码域（无密域如需加密，仅可使用 `link_only` 配合 URL `#k=<content_key>` fragment）。
4. **P2P 优先与显式失败契约**：所有传输均优先尝试直连；当 P2P 直连失败且对应服务端 `relay.enabled == false` 时，服务端与客户端不得静默失败或无限重试，必须明确返回并展示 `ERR_P2P_FAILED_RELAY_DISABLED`（标准文案：`无法建立 P2P 直连，且当前服务端未开启转发选项`）。
5. **GUI 与 CLI 完全独立**：桌面端 GUI 内嵌专属 `mshare-core`（托盘保活），CLI `mshare` 为完全独立的单静态二进制，拥有独立的 `NodeID`、密钥、服务端列表与分享列表，两者互不干扰、不共享本地数据库或守护进程。
6. **单二进制零外置依赖部署**：`mshare-server` 与 `mshare` 均以纯 Go 无 CGO 方式编译（使用 `modernc.org/sqlite` 与 `pion/stun` / `pion/webrtc`），开箱即可作为单二进制或容器镜像运行，不强制依赖外部数据库或独立 Coturn 服务。
7. **个人主页最小暴露原则**：可选的个人分享主页 `/u/<public_profile_token>` 必须同时满足以下全部条件才会输出：
   - `status = 'active'` 且未超过 `expires_at`、未达 `max_downloads`；
   - `public_profile_visible = 1`；
   - `visibility_mode != 'link_only'`；
   - `e2ee_enabled = 0` 且 `require_domain_auth = 0`；
   - **未绑定任何有密码域**（即不存在关联的 `domains.has_password = 1`）。
   客户端发布时与服务端落库前均强制校验该谓词，违规返回 `ERR_PUBLIC_PROFILE_NOT_ALLOWED`。
8. **域成员真值源与 `all_domains` 语义**：服务端仅在内存中维护当前在线会话通过 `domain.join` 验证过的域集合，不持久化 `node_domains`（防止脱离密码校验自动恢复成员资格）。客户端作为自身已加入域的真值源，发布或同步 `all_domains` 分享时，必须显式提交在该服务端已加入的 `domains` 列表；后续加入或退出域时由客户端自动发送 `share.update` 更新绑定集合（E2EE 条目自动跳过新加入的无密域并在界面提示）。

---

## 2. 总体架构与网络拓扑

```mermaid
flowchart TB
    subgraph Servers["自部署服务端集群（可独立部署多个）"]
        S1["mshare-server A\n(SQLite / STUN / 信令 / 可选 Relay / Web)"]
        S2["mshare-server B\n(SQLite / STUN / 信令 / 可选 Relay / Web)"]
    end

    subgraph Clients["客户端节点"]
        D1["桌面 GUI（Win/macOS/Linux）\nFlutter + 受管 mshare-core"]
        M1["移动 GUI（Android/iOS）\nFlutter + gomobile Core"]
        C1["独立 CLI（mshare）\n子命令 / serve / tui"]
        D2["同局域网接收端 GUI"]
    end

    B1["浏览器访客（Web SPA）"]

    D1 <-->|"控制面 WSS /api/v1/ws\n注册、域同步、信令"| S1
    D1 <-->|"控制面 WSS"| S2
    M1 <-->|"控制面 WSS"| S1
    C1 <-->|"控制面 WSS"| S1
    D2 <-->|"控制面 WSS"| S1
    B1 <-->|"HTTPS 元信息 / 票据 / 信令 WS"| S1

    D1 <-->|"1. 局域网直连\nmDNS 匿名发现 + LAN TLS"| D2
    D1 <-->|"2. WebRTC DataChannel P2P\n(pion/webrtc + ICE/STUN)"| M1
    D1 <-->|"2. WebRTC DataChannel P2P"| C1
    D1 <-->|"2. 浏览器 WebRTC DataChannel P2P"| B1

    D1 -.->|"3. 可选流式中转（仅 relay.enabled=true）\nWS/HTTP Relay 零落盘透传"| S1
    S1 -.->|"3. 中转下行（支持 HTTP Range）"| B1
    S2 -.->|"3. 多服务端中转容灾"| M1
```

### 平面职责划分

| 平面 | 协议与端口 | 主要职责 |
| :--- | :--- | :--- |
| **控制面** | HTTPS / WSS（默认 `:8080` 或反代 `:443`） | 节点注册与 Ed25519 鉴权、域创建/加入/校验、在线成员快照、分享元数据与暂存文本同步、两阶段对账、下载计数预扣、服务端能力变更广播（如热开关转发） |
| **信令与穿透面** | WSS + 内置 UDP STUN（默认 `:3478`） | `rtc.offer` / `rtc.answer` / `rtc.ice` 转发（支持 App↔App 与 Browser↔Publisher）、公网地址反射；兼容配置外部 STUN / TURN |
| **数据面** | LAN TLS/HTTP、WebRTC DataChannel、WS/HTTP Relay | 承载统一二进制分片帧、断点续传、文件夹流式 ZIP 与端到端密文透传；中转模式与控制面复用同一 HTTP/WS 端口，便于 Nginx/Caddy 反代 |

---

## 3. 跨平台运行时与进程架构

### 3.1 桌面端 GUI（Windows / macOS / Linux）

桌面端采用 **Flutter 渲染层 + 受管 `mshare-core` Go 子进程** 架构，避免跨平台 CGO 与不同系统动态库 ABI 兼容问题：

- **打包方式**：`mshare-core` 编译为纯 Go 静态二进制，随 Flutter 安装包分发到应用内部资源目录。
- **启动与鉴权握手**：
  1. Flutter 启动时以子进程方式拉起 `mshare-core --data-dir <app-data-dir> --parent-pid <pid>`。
  2. `mshare-core` 监听 `127.0.0.1:0` 随机空闲端口，生成一次性随机 32 字节 Bearer Token（`CSPRNG`），通过 `stdout` 向父进程输出单行 JSON 握手信息：`{"port":54321,"token":"<base64url>","version":"0.1.0","pid":12345}`。
  3. 后续所有本地控制请求（HTTP REST 与事件流 SSE）均校验 `Authorization: Bearer <token>` 与 `Host: 127.0.0.1:<port>`，同时校验 `Origin` 防止浏览器跨站本地端口探测（CSRF/DNS Rebinding）。
- **生命周期与托盘保活**：
  - 点击窗口关闭按钮默认隐藏至系统托盘，`mshare-core` 持续在线做种与接收信令。
  - 用户选择「退出应用」时，Flutter 发送优雅关闭请求（`/local/v1/shutdown`）并等待 `mshare-core` 广播 `client.goodbye` 后退出。
  - `mshare-core` 后台监控 `--parent-pid` 与 `stdin` 管道 EOF，防止 Flutter 异常崩溃后残留孤儿进程。
- **数据目录**：
  - Windows：`%APPDATA%\multi-share\gui\`
  - macOS：`~/Library/Application Support/multi-share/gui/`
  - Linux：`${XDG_DATA_HOME:-~/.local/share}/multi-share/gui/`

### 3.2 移动端 GUI（Android / iOS）

受限于 iOS 禁止应用拉起外部子进程，移动端通过 **`gomobile` 将同一 Go 核心编译为原生库**嵌入进程内：

- **绑定产物**：Android 输出 `msharecore.aar`，iOS 输出 `MshareCore.xcframework`。
- **统一接口契约**：`mobile/` 暴露极简生命周期入口：`Start(dataDir string, configJSON string) (handleJSON string, err error)` 与 `Stop()`。Go Core 在应用进程内启动同样监听 `127.0.0.1:0` 的本地控制面服务（带随机一次性 Bearer Token），使 Flutter 上层的 Dart API 客户端在桌面与移动 5 端完全复用同一套代码。
- **Android 后台保活**：
  - 存在活跃的在线文件分享或传输任务时，启动 Android Foreground Service（声明 `dataSync` 类型与持久化通知栏，显示分享数、实时速率与「停止分享」操作）。
  - 集成系统 Share Sheet（`ACTION_SEND` / `ACTION_SEND_MULTIPLE`）快捷发布外部文件与文本。
- **iOS 运行策略**：
  - 系统通常在切入后台约 30 秒后挂起网络套接字。因此，当用户在 iOS 端发布文件分享时，界面提示「文件分享期间请保持应用在前台」，并提供「保持屏幕常亮（Wakelock）」开关。
  - 纯文本分享因服务端支持暂存，切入后台或离线不影响他人读取。
  - 外部选取的文件通过 Security-Scoped Bookmark 持久化访问授权；失效时在列表标注「需要重新授权访问」。
  - 接收端在发送端被系统挂起导致中断时，保留已下载分片，待发布端回到前台恢复在线后断点续传。

### 3.3 独立 CLI（Windows / macOS / Linux）

- **单静态二进制**：`mshare` 直接静态链接 `internal/core`，无需启动 GUI 或常驻系统服务。
- **完全隔离的数据目录**（与桌面 GUI 互不影响）：
  - Windows：`%APPDATA%\multi-share\cli\`
  - macOS：`~/Library/Application Support/multi-share/cli/`
  - Linux：`${XDG_DATA_HOME:-~/.local/share}/multi-share/cli/`
- **驻留语义**：执行 `mshare share`（默认前台保持做种，除非纯文本已暂存并显式传 `--detach-if-cached`）、`mshare serve` 或 `mshare tui` 时维持进程运行与 WebSocket 长连接；退出进程后，未暂存的文件分享在服务端自然标记为发布端离线，下次重启同一 CLI 并连接时通过两阶段 `share.sync` 自动恢复在线状态。

---

## 4. 规划中的 Monorepo 目录结构

本目录结构为仓库权威定义：

```text
multi-share/
├── go.mod                          # 统一 Go Module（纯 Go，零 CGO）
├── go.sum
├── pkg/
│   └── protocol/                   # 跨组件公共契约：信封、Payload 结构体、错误码、二进制分片帧
├── internal/
│   ├── core/                       # 客户端核心状态机：身份、连接池、域同步、分享调度、断点续传
│   ├── crypto/                     # Ed25519、Argon2id/HKDF 双密钥派生、EnvelopeV1 AES-256-GCM 加解密
│   ├── transport/
│   │   ├── lan/                    # mDNS 匿名发现、自签名 TLS 互验、LAN 直连与零服务器模式
│   │   ├── webrtc/                 # pion/webrtc DataChannel 封装、ICE/STUN 竞速与 SCTP 控流
│   │   └── relay/                  # 客户端反向中转拨号与 WS/HTTP 流式适配器
│   ├── storage/
│   │   ├── serverdb/               # 服务端 SQLite 仓储与 schema 迁移（modernc.org/sqlite）
│   │   └── clientdb/               # 客户端 SQLite 仓储与 schema 迁移（modernc.org/sqlite）
│   └── server/
│       ├── api/                    # 公共 HTTP REST、票据校验、Range 流式下载、Web SPA 路由
│       ├── ws/                     # 控制面 WebSocket Hub、心跳与广播调度
│       ├── stun/                   # 内置 pion/stun UDP 服务
│       ├── relay/                  # 会话配对、零落盘流式转发、令牌桶限速器
│       ├── admin/                  # 轻量管理后台 API（总览、节点、域、热开关转发）
│       ├── gc/                     # 两阶段过期墓碑、暂存文本与长期无人活跃域回收器
│       └── tls/                    # manual TLS 与 ACME Let's Encrypt 自动证书
├── cmd/
│   ├── mshare-server/              # 服务端入口
│   ├── mshare/                     # 独立 CLI（子命令 + serve + tui）入口
│   └── mshare-core/                # 桌面 GUI 内嵌子进程入口
├── mobile/                         # gomobile 封装（export Start/Stop 供 Android/iOS 调用）
├── web/                            # 浏览器访客落地页 SPA + /admin 管理面板（go:embed 打包）
├── gui/                            # Flutter 5 端工程
├── deploy/
│   ├── Dockerfile                  # 多阶段构建（前端静态产物 + 纯 Go 静态二进制）
│   ├── docker-compose.yml
│   ├── config.example.yaml
│   ├── mshare-server.service       # systemd 服务模板
│   └── reverse-proxy/              # Nginx 与 Caddy 反代配置示例
└── docs/
    ├── architecture.md             # 本文档
    ├── protocol.md
    └── security-and-ux.md
```

---

## 5. 服务端组件设计（`mshare-server`）

### 5.1 存储与运行依赖
- **嵌入式数据库**：采用纯 Go SQLite 驱动 `modernc.org/sqlite`（零 CGO），默认开启 `WAL` 日志模式、`PRAGMA foreign_keys = ON`、`PRAGMA busy_timeout = 5000` 与写连接串行化（`SetMaxOpenConns(1)` 或独立写通道，避免 `SQLITE_BUSY`）。
- **内置 STUN 与外部 ICE**：默认在 UDP `:3478` 启动轻量 `pion/stun` 服务辅助公网打洞；配置允许关闭内置 STUN 或追加外部 `STUN` / `TURN` 服务器列表（支持带 `username`/`credential` 的标准 ICE 配置）。
- **同端口 HTTP/WS 流式中转**：控制面 WS、访客信令 WS、HTTP 下载与 WS 中转数据隧道全部挂载于主 HTTP 监听端口，并附带 `X-Accel-Buffering: no` 响应头，避免 Nginx 缓冲导致实时流阻塞。
- **TLS 与反代兼容**：支持 `tls.mode`:
  - `off`：监听明文 HTTP，内网直连或前置 Nginx / Caddy / Cloudflare 等反向代理终止 TLS。**默认不信任代理头**（`server.trust_proxy_headers: false`），仅在配置为 `true` 且直连 TCP 来源 IP 命中 `server.trusted_proxies` CIDR 白名单时，才采信 `X-Forwarded-For` / `X-Forwarded-Proto`。
  - `manual`：加载本地 `cert_file` / `key_file`。
  - `acme`：基于 `autocert` 自动签发与续期 Let's Encrypt 证书。

### 5.2 两阶段过期墓碑与后台回收协程（GC）

> **实时生效原则**：所有公共查询、票据校验、下载与信令端点在读取 `shares` 时**必须实时校验 `status = 'active'`、`expires_at` 与 `max_downloads`**，不依赖 GC 轮询周期才使过期条目失效。

后台 GC 默认每 `60s`（可配置）执行一次轻量扫描，采用**两阶段回收**以同时满足「立即失效」与「一键续期保留原链接」：

1. **阶段 A（立即失效并转墓碑）**：
   - 扫描 `status = 'active'` 且满足 `expires_at <= now` 或 `download_count >= max_downloads` 的条目。
   - 物理删除 `cached_texts` 对应记录（立即释放文本配额），吊销与该 `share_token` 绑定的全部 `access_ticket`。
   - 向绑定域内的在线节点推送 `share.expired`。
   - 若 `share.tombstone_ttl_days > 0`（默认 `7` 天）：将 `shares.status` 置为 `'expired'`、`text_cached = 0`、`expired_at = now`、`updated_at = now`，保留 `shares` 与 `share_domains` 墓碑行（其中 `wrapped_key` 在墓碑期内可保留或清空，建议保留以支撑原地续期后免重传）。
   - 若 `share.tombstone_ttl_days == 0`：直接物理删除 `shares` 行（级联清理 `share_domains`）。
2. **阶段 B（墓碑到期物理清理）**：
   - 扫描 `status = 'expired'` 且 `expired_at + tombstone_ttl_days <= now` 的墓碑行，物理删除 `shares`（级联清理 `share_domains`）。
3. **长期无人活跃域回收**：
   - 对于当前无任何在线节点的域，若 `idle_ttl_days > 0`（默认 `7` 天）且 `last_active_at + idle_ttl_days <= now`，回收该域及其密码校验值（后续首个加入者可重新建域并设定密码）；`idle_ttl_days == 0` 表示永不回收。

**生命周期语义总结**：
- 墓碑保留期内：访客打开链接返回 `ERR_SHARE_EXPIRED`（若因下载次数耗尽则由客户端/服务端提示 `ERR_DOWNLOAD_LIMIT_REACHED`）；发布端调用 `share.renew` 可**原地复活并保持原 `share_token` 不变**。
- 墓碑被清理后：访客打开链接返回 `ERR_SHARE_NOT_FOUND`；发布端调用 `share.renew` 收到 `ERR_SHARE_NOT_FOUND` 后，客户端自动回退为完整 `share.publish` 并生成新 `share_token`。

### 5.3 轻量管理后台（`/admin`）与热开关转发
- **安全默认关闭**：只有当配置中显式设置了 `admin.password_hash`（统一 Argon2id PHC 格式，见 `protocol.md` 第 3.2 节）或启动环境变量 `MSHARE_ADMIN_PASSWORD`，且 `admin.enabled: true` 时，管理后台路由 `/admin` 与 `/api/v1/admin/*` 才会挂载；否则一律返回 `404`。
- **核心能力**：
  - 查看服务状态、在线节点列表、活跃域列表（含在线人数、最后活跃时间、是否加密域，不暴露密码校验值）。
  - 查看暂存文本占用配额、实时中转会话数与累计/瞬时上下行流量。
  - **热开关转发（`relay.enabled`）**：管理员在面板或通过 `PATCH /api/v1/admin/relay` 动态切换转发开关、单文件上限与限速阈值；服务端将变更写入 `server_settings` 表持久化（重启后保留），并立即向所有在线客户端广播 `server.capabilities.updated` 事件，无需重启服务。

---

## 6. 数据模型与完整 SQLite DDL

### 6.1 服务端实体关系图

```mermaid
erDiagram
    DOMAINS ||--o{ SHARE_DOMAINS : "contains"
    SHARES ||--o{ SHARE_DOMAINS : "visible_in"
    NODES ||--o{ SHARES : "publishes"
    SHARES ||--o| CACHED_TEXTS : "caches_text"

    DOMAINS {
        TEXT name PK
        INTEGER has_password
        TEXT password_hash
        INTEGER created_at
        INTEGER last_active_at
        INTEGER idle_ttl_days
    }
    NODES {
        TEXT node_id PK
        TEXT public_key
        TEXT nickname
        TEXT public_profile_token UK
        INTEGER last_seen_at
        INTEGER created_at
    }
    SHARES {
        TEXT share_id PK
        TEXT share_token UK
        TEXT node_id FK
        TEXT kind
        TEXT title
        INTEGER total_size
        INTEGER file_count
        TEXT sha256
        TEXT manifest_json
        TEXT visibility_mode
        INTEGER public_profile_visible
        INTEGER e2ee_enabled
        TEXT passcode_hash
        INTEGER require_domain_auth
        TEXT auth_domain_name
        INTEGER max_downloads
        INTEGER download_count
        INTEGER text_cached
        TEXT status
        INTEGER created_at
        INTEGER updated_at
        INTEGER expired_at
        INTEGER expires_at
    }
    SHARE_DOMAINS {
        TEXT share_id PK
        TEXT domain_name PK
        TEXT wrapped_key
    }
    CACHED_TEXTS {
        TEXT share_id PK
        BLOB content_blob
        INTEGER content_size
        TEXT mime_type
        INTEGER is_encrypted
        INTEGER expires_at
    }
    SERVER_SETTINGS {
        TEXT key PK
        TEXT value
        INTEGER updated_at
    }
```

### 6.2 服务端 SQLite DDL

所有时间戳统一使用 **Unix 毫秒（UTC `INTEGER`）**；布尔字段使用 `0 / 1`。
所有 Argon2id 哈希字段统一采用 PHC 格式：`$argon2id$v=19$m=65536,t=2,p=4$<16B-salt-b64nopad>$<32B-hash-b64nopad>`。

```sql
PRAGMA journal_mode = WAL;
PRAGMA foreign_keys = ON;
PRAGMA busy_timeout = 5000;

-- 域（房间）表：首个加入者创建并锁定密码校验状态，成员完全平等
CREATE TABLE IF NOT EXISTS domains (
    name           TEXT PRIMARY KEY,              -- UTF-8 域名，去首尾空白，1..64 字符
    has_password   INTEGER NOT NULL DEFAULT 0,    -- 0=无密域, 1=有密域
    password_hash  TEXT NOT NULL DEFAULT '',      -- PHC 格式 Argon2id(domain_auth_key, 16B random_salt)；无密域为空
    created_at     INTEGER NOT NULL,
    last_active_at INTEGER NOT NULL,              -- 任一成员加入/断开/发布或更新时刷新
    idle_ttl_days  INTEGER NOT NULL DEFAULT 7    -- 0=永不自动回收；默认沿用服务端配置
);

CREATE INDEX IF NOT EXISTS idx_domains_last_active ON domains(last_active_at);

-- 已注册节点表：无账号体系，以 Ed25519 公钥派生 NodeID
CREATE TABLE IF NOT EXISTS nodes (
    node_id              TEXT PRIMARY KEY,        -- hex(SHA-256(ed25519_public_key))
    public_key           TEXT NOT NULL UNIQUE,    -- Base64URL Ed25519 公钥（32B）
    nickname             TEXT NOT NULL DEFAULT '',
    public_profile_token TEXT NOT NULL UNIQUE,    -- 高熵随机 Token，用于 /u/<public_profile_token>
    last_seen_at         INTEGER NOT NULL,
    created_at           INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_nodes_last_seen ON nodes(last_seen_at);

-- 分享元数据表：文件实体永不落盘，仅记录清单、访问策略与过期墓碑状态
CREATE TABLE IF NOT EXISTS shares (
    share_id               TEXT PRIMARY KEY,      -- 客户端生成的 UUIDv7 / ULID（跨服务端统一；归属 node_id 不可抢占）
    share_token            TEXT NOT NULL UNIQUE,  -- 服务端生成的 128-bit+ Base64URL 能力链接 Token
    node_id                TEXT NOT NULL REFERENCES nodes(node_id) ON DELETE CASCADE,
    kind                   TEXT NOT NULL CHECK (kind IN ('file', 'multi_file', 'folder', 'text')),
    title                  TEXT NOT NULL DEFAULT '', -- 非 E2EE 为可读标题；e2ee_enabled=1 时必须为空串 ""
    total_size             INTEGER NOT NULL DEFAULT 0, -- E2EE 时记录总内容/密文近似大小（明文结构元数据）
    file_count             INTEGER NOT NULL DEFAULT 0,
    sha256                 TEXT NOT NULL DEFAULT '', -- 非 E2EE 时为单文件/文本明文 SHA-256；e2ee_enabled=1 时必须为空串 ""
    manifest_json          TEXT NOT NULL,         -- e2ee=0: {"entries":[...]}；e2ee=1: {"v":1,"enc":"<Base64URL(EnvelopeV1)>"}
    visibility_mode        TEXT NOT NULL CHECK (visibility_mode IN ('all_domains', 'selected_domains', 'link_only')),
    public_profile_visible INTEGER NOT NULL DEFAULT 0, -- 仅非 link_only/非 E2EE/非域鉴权/未绑定有密域时允许为 1
    e2ee_enabled           INTEGER NOT NULL DEFAULT 0, -- 1=严格端到端加密
    passcode_hash          TEXT NOT NULL DEFAULT '',   -- 可选提取码哈希（统一 PHC 格式 Argon2id）
    require_domain_auth    INTEGER NOT NULL DEFAULT 0, -- 1=打开 URL 时要求校验所属域密码
    auth_domain_name       TEXT NOT NULL DEFAULT '',   -- require_domain_auth=1 时可选指定单一校验域；空=允许任一绑定加密域
    max_downloads          INTEGER,                    -- NULL=不限次数；1=阅后即焚
    download_count         INTEGER NOT NULL DEFAULT 0,
    text_cached            INTEGER NOT NULL DEFAULT 0, -- 1=cached_texts 中有暂存副本
    status                 TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'expired')),
    created_at             INTEGER NOT NULL,
    updated_at             INTEGER NOT NULL,      -- 用于两阶段 share.sync 对账
    expired_at             INTEGER,               -- status='expired' 时记录转墓碑时间，NULL=未过期
    expires_at             INTEGER                -- NULL=永不过期
);

CREATE INDEX IF NOT EXISTS idx_shares_node_id ON shares(node_id);
CREATE INDEX IF NOT EXISTS idx_shares_status_expires ON shares(status, expires_at);
CREATE INDEX IF NOT EXISTS idx_shares_expired_at ON shares(expired_at) WHERE status = 'expired';
CREATE INDEX IF NOT EXISTS idx_shares_profile ON shares(node_id, status, public_profile_visible, expires_at);

-- 分享可见域映射表（仅当 visibility_mode IN ('all_domains','selected_domains') 时写入）
CREATE TABLE IF NOT EXISTS share_domains (
    share_id    TEXT NOT NULL REFERENCES shares(share_id) ON DELETE CASCADE,
    domain_name TEXT NOT NULL REFERENCES domains(name) ON DELETE CASCADE,
    wrapped_key TEXT NOT NULL DEFAULT '',         -- e2ee_enabled=1 时存 Base64URL(EnvelopeV1(content_key))；非 E2EE 为空
    PRIMARY KEY (share_id, domain_name)
);

CREATE INDEX IF NOT EXISTS idx_share_domains_domain ON share_domains(domain_name);

-- 服务端暂存纯文本表：仅 text 类型且未超上限时写入；过期转墓碑时立即物理删除
CREATE TABLE IF NOT EXISTS cached_texts (
    share_id     TEXT PRIMARY KEY REFERENCES shares(share_id) ON DELETE CASCADE,
    content_blob BLOB NOT NULL,                   -- 明文 UTF-8 字节或 EnvelopeV1 加密封包字节
    content_size INTEGER NOT NULL,
    mime_type    TEXT NOT NULL DEFAULT 'text/plain; charset=utf-8',
    is_encrypted INTEGER NOT NULL DEFAULT 0,
    expires_at   INTEGER                          -- 与 shares.expires_at 对齐，NULL=永不过期
);

CREATE INDEX IF NOT EXISTS idx_cached_texts_expires ON cached_texts(expires_at) WHERE expires_at IS NOT NULL;

-- 运行时动态配置表（用于持久化管理后台热更新的配置项）
CREATE TABLE IF NOT EXISTS server_settings (
    key        TEXT PRIMARY KEY,                  -- 如 relay.enabled、relay.max_file_bytes
    value      TEXT NOT NULL,                     -- JSON 编码值
    updated_at INTEGER NOT NULL
);
```

### 6.3 客户端本地 SQLite DDL（GUI 与 CLI 各自独立库）

GUI 与 CLI 分别在各自数据目录下维护独立的 `client.db`，两者 Schema 完全相同，数据完全隔离：

```sql
PRAGMA journal_mode = WAL;
PRAGMA foreign_keys = ON;
PRAGMA busy_timeout = 5000;

-- 节点本地身份（单行表，id 固定为 1）
CREATE TABLE IF NOT EXISTS node_identity (
    id                   INTEGER PRIMARY KEY CHECK (id = 1),
    node_id              TEXT NOT NULL UNIQUE,
    public_key           TEXT NOT NULL,           -- Base64URL Ed25519 公钥
    private_key_enc      BLOB NOT NULL,           -- 系统安全存储/主密钥保护的 Ed25519 私钥
    nickname             TEXT NOT NULL,
    public_profile_token TEXT NOT NULL,           -- 跨服务端可识别的个人主页标识
    created_at           INTEGER NOT NULL
);

-- 已配置的服务端列表
CREATE TABLE IF NOT EXISTS servers (
    server_id          TEXT PRIMARY KEY,          -- UUID
    name               TEXT NOT NULL,             -- 用户可读别名
    base_url           TEXT NOT NULL UNIQUE,      -- 如 https://share.example.com
    server_token_enc   BLOB,                      -- 可选接入令牌（本地加密存储）
    enabled            INTEGER NOT NULL DEFAULT 1,
    capabilities_json  TEXT NOT NULL DEFAULT '{}',-- 最近一次协商的服务端能力快照
    last_connected_at  INTEGER,
    created_at         INTEGER NOT NULL
);

-- 已加入的域（按 (server_id, domain_name) 严格唯一；客户端作为域成员真值源）
CREATE TABLE IF NOT EXISTS joined_domains (
    server_id         TEXT NOT NULL REFERENCES servers(server_id) ON DELETE CASCADE,
    domain_name       TEXT NOT NULL,
    has_password      INTEGER NOT NULL DEFAULT 0,
    auth_key_enc      BLOB,                       -- 派生的 domain_auth_key（绑定 canonical_server_origin，用于自动重连）
    e2ee_key_enc      BLOB,                       -- 派生的 domain_e2ee_key（永不上传服务端）
    auto_join         INTEGER NOT NULL DEFAULT 1,
    last_joined_at    INTEGER,
    PRIMARY KEY (server_id, domain_name)
);

-- 本地个人分享列表（保留已过期条目以支持一键续期）
CREATE TABLE IF NOT EXISTS local_shares (
    share_id               TEXT PRIMARY KEY,      -- UUIDv7 / ULID
    kind                   TEXT NOT NULL CHECK (kind IN ('file', 'multi_file', 'folder', 'text')),
    title                  TEXT NOT NULL,         -- 本地始终保留可读标题（E2EE 发布时不上报明文标题）
    source_paths_json      TEXT NOT NULL DEFAULT '[]', -- 桌面端引用原文件路径及 (size, mtime) 指纹
    text_content           TEXT,                  -- 纯文本本地副本（E2EE 时本地加密保存或引用密文）
    total_size             INTEGER NOT NULL DEFAULT 0,
    file_count             INTEGER NOT NULL DEFAULT 0,
    sha256                 TEXT NOT NULL DEFAULT '', -- 本地计算的明文 SHA-256（E2EE 时仅入加密清单）
    manifest_json          TEXT NOT NULL,         -- 本地明文清单 JSON
    visibility_mode        TEXT NOT NULL CHECK (visibility_mode IN ('all_domains', 'selected_domains', 'link_only')),
    public_profile_visible INTEGER NOT NULL DEFAULT 0,
    e2ee_enabled           INTEGER NOT NULL DEFAULT 0,
    e2ee_key_enc           BLOB,                  -- 256-bit content_key（本地拼 URL 时填入 #k=...）
    passcode_enc           BLOB,                  -- 本地密钥加密保存以供查看/重发；发布时经 TLS 发往服务端并由服务端 Argon2id 哈希落库，服务端不存明文
    require_domain_auth    INTEGER NOT NULL DEFAULT 0,
    auth_domain_name       TEXT NOT NULL DEFAULT '', -- require_domain_auth=1 时可选指定单一校验域
    max_downloads          INTEGER,
    ttl_preset             TEXT NOT NULL CHECK (ttl_preset IN ('1d', '3d', '7d', '30d', 'never', 'custom')),
    status                 TEXT NOT NULL CHECK (status IN ('active', 'expired', 'source_missing', 'source_modified')),
    created_at             INTEGER NOT NULL,
    updated_at             INTEGER NOT NULL,      -- 用于两阶段 share.sync 对账
    expires_at             INTEGER              -- NULL=永不过期
);

CREATE INDEX IF NOT EXISTS idx_local_shares_status ON local_shares(status, expires_at);

-- 分享在各个服务端与域上的发布目标及生成 URL 记录
CREATE TABLE IF NOT EXISTS local_share_targets (
    share_id       TEXT NOT NULL REFERENCES local_shares(share_id) ON DELETE CASCADE,
    server_id      TEXT NOT NULL REFERENCES servers(server_id) ON DELETE CASCADE,
    domain_name    TEXT NOT NULL DEFAULT '',      -- '' 表示 link_only 单独分享到该服务端
    share_token    TEXT NOT NULL DEFAULT '',      -- 该服务端返回的能力链接 Token
    share_base_url TEXT NOT NULL DEFAULT '',      -- 服务端返回的基础 URL（绝不含 #k=）
    share_url      TEXT NOT NULL DEFAULT '',      -- 客户端本地拼接后的完整 URL（E2EE 时含 #k=<content_key>）
    sync_state     TEXT NOT NULL CHECK (sync_state IN ('pending', 'synced', 'expired', 'error')),
    last_error     TEXT NOT NULL DEFAULT '',
    updated_at     INTEGER NOT NULL,
    PRIMARY KEY (share_id, server_id, domain_name)
);

-- 传输任务表（支撑断点续传、速率显示与历史记录）
CREATE TABLE IF NOT EXISTS transfer_tasks (
    task_id            TEXT PRIMARY KEY,
    direction          TEXT NOT NULL CHECK (direction IN ('download', 'upload')),
    share_id           TEXT NOT NULL,
    share_url          TEXT NOT NULL DEFAULT '',
    source_server_id   TEXT,
    peer_node_id       TEXT NOT NULL DEFAULT '',
    title              TEXT NOT NULL,
    save_path          TEXT NOT NULL DEFAULT '',
    total_bytes        INTEGER NOT NULL DEFAULT 0,
    transferred_bytes  INTEGER NOT NULL DEFAULT 0,
    chunk_size         INTEGER NOT NULL DEFAULT 65536,
    bitmap_blob        BLOB,                      -- 已完成分片位图，用于断点续传
    transport_mode     TEXT NOT NULL DEFAULT '',  -- 'lan' | 'webrtc' | 'relay'
    status             TEXT NOT NULL CHECK (status IN ('queued', 'connecting', 'running', 'paused', 'completed', 'failed', 'cancelled')),
    error_code         TEXT NOT NULL DEFAULT '',
    error_message      TEXT NOT NULL DEFAULT '',
    created_at         INTEGER NOT NULL,
    updated_at         INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_transfer_tasks_status ON transfer_tasks(status, updated_at);
```

---

## 7. 服务端完整配置规范（`config.yaml`）

配置加载优先级：**管理后台持久化覆盖（`server_settings`，仅限支持热更新的键） > 环境变量（`MSHARE_*`） > YAML 配置文件 > 内置默认值**。

```yaml
# mshare-server 默认配置文件示例（安全默认）

server:
  # 主 HTTP / WebSocket / Relay 监听地址
  listen: ":8080"
  # 对外公网访问基地址（同时作为 canonical_server_origin 与 share_base_url 前缀）
  # 留空时根据请求 Host 与协议推导
  public_url: "https://share.example.com"
  # 默认不信任反向代理头，防止直连暴露端口时伪造转发头绕过限频
  # 仅在置于 Nginx / Caddy / Cloudflare CDN 后且配置 trusted_proxies 时改为 true（命中后优先采信 CF-Connecting-IP，再回退 X-Forwarded-For / X-Real-IP）
  trust_proxy_headers: false
  # 允许采信转发头的反向代理来源 CIDR 白名单（支持内置别名 "cloudflare" 自动展开官方 IPv4/IPv6 网段；示例：["cloudflare", "127.0.0.1/32", "::1/128"]）
  trusted_proxies: []
  # SQLite 数据库文件路径（自动创建父目录）
  data_dir: "./data"
  db_path: "./data/mshare-server.db"
  # 后台回收协程执行间隔（Go duration 格式）
  gc_interval: "60s"

tls:
  # 可选值：off（反代或内网明文）、manual（自备证书）、acme（自动 Let's Encrypt）
  mode: "off"
  cert_file: ""
  key_file: ""
  acme_email: ""
  acme_domains: []

auth:
  # 可选服务端接入密钥；留空表示默认免注册开放连接，设置后客户端必须携带 X-Server-Token
  server_token: ""
  # 提取码 / 域密码校验失败与管理台登录的每 IP 限频阈值（次/分钟）
  auth_rate_limit_per_min: 20

domain:
  # 是否允许客户端公开创建新域；设为 false 时仅允许 whitelist 中的域
  allow_public_create: true
  # 域名白名单（非空时仅允许加入列表内域名）
  whitelist: []
  # 长期无人活跃域自动回收天数；0 表示永不回收
  idle_ttl_days: 7
  # 单域最大同时在线节点数（防滥用）
  max_peers_per_domain: 200

share:
  # 分享过期或下载次数耗尽后，保留墓碑元数据行以支持原地续期的天数；0 表示立即物理删除
  tombstone_ttl_days: 7

text_cache:
  # 是否允许服务端在过期时间内暂存纯文本（保证发布端离线可读）
  enabled: true
  # 单条纯文本最大字节数（默认 1 MiB）
  max_bytes: 1048576
  # 全服暂存文本总配额字节数（默认 256 MiB）
  total_quota_bytes: 268435456

relay:
  # 默认关闭中转转发，以保护自部署服务端带宽；也可在管理后台热开关
  enabled: false
  # 允许通过中转传输的单文件/单次下载最大字节数（默认 2 GiB，0 表示不限）
  max_file_bytes: 2147483648
  # 全服中转总带宽上限（字节/秒，默认 50 MiB/s，0 表示不限）
  rate_limit_bps: 52428800
  # 单条中转连接带宽上限（字节/秒，默认 10 MiB/s，0 表示不限）
  per_conn_bps: 10485760
  # 最大并发中转会话数
  max_concurrent_sessions: 32

stun:
  # 默认内置轻量 STUN 服务（基于 pion/stun，零外部依赖）
  enabled: true
  # UDP 监听地址；容器部署需同时映射 UDP 3478
  listen: ":3478"
  # 对外公告的 STUN 地址（留空时根据 server.public_url 主机名推导）
  public_host: ""
  # 默认内置 5 组公开 STUN（兼顾国内低延迟与海外高可用；显式设为 [] 可关闭外部 STUN）
  external_ice_servers:
    - urls: ["stun:stun.cloudflare.com:3478"]
    - urls: ["stun:stun.chat.bilibili.com:3478"]
    - urls: ["stun:stun.l.google.com:19302"]
    - urls: ["stun:stun1.l.google.com:19302"]
    - urls: ["stun:global.stun.twilio.com:3478"]
  # 追加 TURN 示例：
  # - urls: ["turn:turn.example.com:3478"]
  #   username: "mshare"
  #   credential: "secret"

admin:
  # 仅当 enabled=true 且已配置 password_hash（或 MSHARE_ADMIN_PASSWORD）时挂载 /admin
  enabled: false
  # 统一 PHC 格式 Argon2id：$argon2id$v=19$m=65536,t=2,p=4$<salt>$<hash>
  # 可通过 `mshare-server hash-password` 生成
  password_hash: ""
  # 管理会话 Cookie 有效期
  session_ttl: "12h"

log:
  level: "info"   # debug | info | warn | error
  format: "text"  # text | json
```

### 常用环境变量映射

| 环境变量 | 对应配置键 |
| :--- | :--- |
| `MSHARE_LISTEN` | `server.listen` |
| `MSHARE_PUBLIC_URL` | `server.public_url` |
| `MSHARE_TRUST_PROXY_HEADERS` | `server.trust_proxy_headers` |
| `MSHARE_TRUSTED_PROXIES` | `server.trusted_proxies`（逗号分隔 CIDR 列表） |
| `MSHARE_DATA_DIR` | `server.data_dir` |
| `MSHARE_SERVER_TOKEN` | `auth.server_token` |
| `MSHARE_SHARE_TOMBSTONE_TTL_DAYS` | `share.tombstone_ttl_days` |
| `MSHARE_RELAY_ENABLED` | `relay.enabled` |
| `MSHARE_RELAY_MAX_FILE_BYTES` | `relay.max_file_bytes` |
| `MSHARE_TEXT_CACHE_ENABLED` | `text_cache.enabled` |
| `MSHARE_DOMAIN_IDLE_TTL_DAYS` | `domain.idle_ttl_days` |
| `MSHARE_STUN_ENABLED` | `stun.enabled` |
| `MSHARE_STUN_LISTEN` | `stun.listen` |
| `MSHARE_ICE_SERVERS_JSON` | `stun.external_ice_servers`（JSON 数组，覆盖默认内置公开 STUN） |
| `MSHARE_ADMIN_ENABLED` | `admin.enabled` |
| `MSHARE_ADMIN_PASSWORD` | 管理后台明文口令（仅启动时内存哈希化，不落盘日志） |
