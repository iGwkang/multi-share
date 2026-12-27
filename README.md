# multi-share

> 状态：**阶段一至三核心实现完成（v1.0.0-rc1）**，已通过 Go ↔ Dart ↔ 浏览器 JS/WASM 三端密码学互通校验、服务端与客户端 E2E 集成测试及 Flutter 静态分析与组件测试。

`multi-share` 是一款支持**自部署服务端**、覆盖**全主流操作系统**（Windows / macOS / Linux / Android / iOS）、同时提供 **GUI 与独立 CLI**、并支持 **P2P 直连与服务端可选中转**的跨平台文件与文本分享工具。

---

## 核心特性

- **多服务端 × 多域模型**：客户端可同时连接多个自部署服务端，在每个服务端加入多个「域（Domain）」。域按 `(server_id, domain_name)` 独立管理；首个加入某不存在域的客户端所指定的「名称 + 密码校验值」将创建并锁定该域，**密码可留空**（无密域仅凭域名即可加入）。
- **源端托管 + 文本有限暂存**：文件始终留在发布端本地（服务端零文件落盘），按路径引用不重复拷贝；纯文本允许服务端在过期时间内暂存（默认单条 ≤ `1 MiB`，管理员可配上限、总配额或关闭），确保发布端离线时文本仍可读。
- **个人分享列表与灵活可见范围**：每条分享可独立设定为**全部已加入域**、**指定 `(服务端, 域名)` 列表**或**仅链接可见（单独分享）**。支持单文件、多文件集合、文件夹（目录树浏览 / 流式 ZIP 下载）以及纯文本 / 代码 / 剪贴板。
- **过期墓碑与一键续期**：内置 `1 天` / `3 天` / `7 天` / `30 天` / `永不过期` 预设（可扩展自定义）。过期后服务端立即清理暂存文本并转入墓碑状态（默认保留 `7 天`），宽限期内打开返回已过期提示，发布端支持原地一键续期且保持原链接不变；墓碑清理后客户端自动回退为重新发布生成新链接。
- **多服务端 URL 与双入口打开**：加入多个服务端时可按绑定服务端批量生成多个 `https://<server>/s/<share_token>` 分享链接（单独分享默认覆盖全部已连服务端），并支持可选的个人分享主页 `/u/<public_profile_token>`（仅展示公开、未加密、非 `link_only` 且未绑定有密码域的活跃条目）。链接支持浏览器打开，也支持通过 `multishare://` 唤起客户端或直接粘贴到 App 中打开。
- **P2P 优先与显式转发降级**：
  - App / CLI 寻路顺序：`局域网直连（LAN） → WebRTC P2P → 已开转发的服务端中转（多服务端自动容灾）`。
  - 浏览器寻路顺序：`WebRTC P2P → 当前服务端 HTTP/WS 流式中转`。
  - **显式错误提示**：当无法建立 P2P 直连、且对应服务端未开启转发选项（`relay.enabled: false`）时，浏览器与客户端都会明确提示「无法建立 P2P 直连，且当前服务端未开启转发选项」，并提供引导（如浏览器一键唤起客户端 App）。
- **混合可选安全模型**：默认使用 HTTPS + WebRTC DTLS 传输加密（中转时支持浏览器原生流式下载，大文件零内存压力）；同时支持开启**严格端到端加密（E2EE）**，其中单独分享密钥置于 URL `#k=<content_key>` fragment 中（不发往服务端），域内 E2EE 仅适用于有密码域（由 `domain_e2ee_key` 包裹分发），无密码域如需加密请使用「仅链接可见 + `#k=<content_key>`」。
- **局域网加速与零服务器模式**：默认 mDNS 仅用于同域已认证节点的本地直连加速（不广播明文域名、设备名与分享列表）；显式开启后也可进入「局域网零服务器直连模式」。
- **轻量自部署服务端**：单一纯 Go 静态二进制 + Docker 镜像，内置纯 Go SQLite（`modernc.org/sqlite`，零 CGO）、内置 STUN 服务、同端口 HTTP/WS 流式中转、反代或 ACME 自动 HTTPS，以及默认关闭的轻量管理面板（支持热开关中转转发）。

---

## 组件与命名总览

| 组件 / 标识 | 形态 | 说明 |
| :--- | :--- | :--- |
| `mshare-server` | 单静态 Go 二进制 / Docker 镜像 | 自部署服务端：节点注册与发现、域校验、WebRTC 信令、内置 STUN、可选流式中转、文本暂存、内嵌 Web 落地页与管理后台 |
| `workers-server` | Cloudflare Workers + SQLite Durable Objects | 与 `mshare-server` 100% 协议兼容的无服务器版服务端，同源复用 `web/static/`，适合免运维 P2P 信令与文本暂存部署 |
| `mshare` | 单静态 Go 二进制（Win / macOS / Linux） | 独立 CLI 客户端：拥有独立 `NodeID` 与分享列表，提供子命令脚本化操作、`serve` 驻留做种与 `tui` 交互式终端界面 |
| `mshare-core` | Go 核心库（桌面子进程 / 移动 `gomobile`） | GUI 专属内嵌核心：桌面端以受管本地回环子进程运行（托盘保活），移动端编译为 `.aar` / `.xcframework` 嵌入 |
| `gui` | Flutter 5 端统一应用 | 覆盖 Windows / macOS / Linux / Android / iOS 的统一图形客户端 |
| `multishare://` | 自定义 URI Scheme | 系统级深链唤起协议，用于从浏览器或其他应用打开分享链接与域邀请 |

---

## 仓库目录结构

> 以下为当前仓库的实际目录结构；架构设计与演进说明以 [docs/architecture.md](docs/architecture.md) 为权威版本。

```text
multi-share/
├── .github/
│   ├── CODEOWNERS
│   ├── dependabot.yml
│   ├── ISSUE_TEMPLATE/             # Bug 反馈与功能建议表单
│   ├── PULL_REQUEST_TEMPLATE.md    # PR 检查清单模板
│   └── workflows/
│       ├── ci.yml                  # Go / Web 加密向量 / Flutter / Docker CI
│       └── release.yml             # 跨平台二进制、GHCR 镜像与桌面/移动端构建
├── cmd/
│   ├── mshare-server/              # 服务端入口
│   ├── mshare/                     # 独立 CLI（子命令 + serve + tui）入口
│   └── mshare-core/                # 桌面 GUI 内嵌子进程入口（监听 127.0.0.1:0）
├── pkg/
│   └── protocol/                   # 跨组件公共契约、错误码、二进制帧与三端互通测试向量
├── internal/
│   ├── core/                       # 客户端核心状态机：身份、连接池、域同步、分享调度
│   ├── crypto/                     # Ed25519、Argon2id/HKDF 双密钥派生、EnvelopeV1 AES-256-GCM
│   ├── localrpc/                   # GUI 与 mshare-core / mobile 间的本地回环控制面 API
│   ├── transport/
│   │   ├── lan/                    # mDNS 匿名发现、LAN 直连与零服务器模式
│   │   ├── webrtc/                 # pion/webrtc DataChannel 与 ICE/STUN 封装
│   │   ├── relay/                  # 客户端反向中转拨号与流式适配器
│   │   └── transfer/               # 分片传输与断点续传调度
│   ├── storage/
│   │   ├── serverdb/               # 服务端 SQLite 仓储与 schema 迁移（modernc.org/sqlite）
│   │   └── clientdb/               # 客户端 SQLite 仓储与 schema 迁移（modernc.org/sqlite）
│   ├── server/
│   │   ├── admin/                  # 轻量管理后台 API（总览、节点、域、热开关转发）
│   │   ├── api/                    # 公共 HTTP REST、Range 流式下载、Web SPA 路由
│   │   ├── config/                 # 配置加载与环境变量覆盖校验
│   │   ├── gc/                     # 两阶段过期墓碑、暂存文本与无人活跃域回收器
│   │   ├── relay/                  # 会话配对、零落盘流式转发与限速器
│   │   ├── stun/                   # 内置 pion/stun UDP 服务
│   │   ├── tls/                    # manual TLS 与 ACME Let's Encrypt 自动证书
│   │   └── ws/                     # 控制面 WebSocket Hub、心跳与广播调度
│   └── integration/                # 服务端与客户端端到端（E2E）集成测试
├── mobile/                         # gomobile 绑定层（Android .aar / iOS .xcframework）
├── web/                            # 浏览器访客落地页 SPA + /admin 管理后台（go:embed 内嵌）
├── workers-server/                 # Cloudflare Workers + SQLite Durable Objects 服务端（与 Go 服务端同步维护）
├── gui/                            # Flutter 5 端 GUI 工程
├── deploy/                         # Dockerfile、docker-compose.yml、systemd、Nginx/Caddy 示例
├── docs/                           # 架构、通信协议、安全与交互设计、部署运维手册
├── AGENTS.md                       # 仓库协作规范与 Go ↔ Workers 服务端双端同步映射表
├── go.mod                          # 统一 Go Module（纯 Go，零 CGO）
├── go.sum
├── CONTRIBUTING.md                 # 贡献与本地开发规范
├── SECURITY.md                     # 安全策略与漏洞私密上报说明
└── CHANGELOG.md                    # 变更日志
```

---

## 文档导航

| 文档 | 内容概要 |
| :--- | :--- |
| [architecture.md](docs/architecture.md) | 系统总体架构、跨平台运行时进程模型、服务端组件、两阶段墓碑 GC、完整 SQLite DDL（服务端 + 客户端）及安全默认 `config.yaml` 规范 |
| [protocol.md](docs/protocol.md) | 统一术语表、控制面 WebSocket 协议与完整消息 Schema、Ed25519 握手与域密码隔离派生、两阶段 `share.sync`、P2P 下载次数预扣、`/verify` 与 `access_ticket`/中转会话鉴权、二进制帧/mDNS/REST/Admin/本地 API 与完整错误码 |
| [security-and-ux.md](docs/security-and-ux.md) | 威胁模型、诚实 E2EE 边界、`EnvelopeV1` 字节布局与互通测试向量、浏览器 WASM Argon2id 与大文件流式写入策略、独立 CLI 命令树与 TUI、Flutter 5 端交互与系统集成、分阶段实施路线与验收标准 |
| [deployment.md](docs/deployment.md) | 单二进制/systemd 与 Docker 部署、Nginx/Caddy 反代、ACME HTTPS、外部 Coturn TURN 集成、热开关转发与 SQLite WAL 备份手册 |
| [mobile/README.md](mobile/README.md) | Android `.aar` 与 iOS `.xcframework` 的 `gomobile bind` 构建与集成指引 |
| [gui/README.md](gui/README.md) | Flutter 5 端客户端开发、内嵌核心衔接与本地运行说明 |
| [CONTRIBUTING.md](CONTRIBUTING.md) | 环境要求、提交规范、跨端校验清单与编码约定 |
| [SECURITY.md](SECURITY.md) | 漏洞私密上报流程、E2EE 安全边界与安全默认配置说明 |
| [CHANGELOG.md](CHANGELOG.md) | 版本演进与变更记录 |

## 快速开始

### 部署服务端（Docker Compose）

```bash
cd deploy
# 按需编辑 docker-compose.yml 中的 MSHARE_PUBLIC_URL 等环境变量
docker compose up -d --build
```

详见 [docs/deployment.md](docs/deployment.md)（含单二进制/systemd、Nginx/Caddy 反代、ACME HTTPS、Coturn TURN 与 SQLite 在线备份）。

### 使用独立 CLI（`mshare`）

```bash
# 添加自部署服务端并加入域（密码留空则为无密域）
./bin/mshare server add https://share.example.com --name home
./bin/mshare domain join my-team --no-password

# 发布文件、文件夹或文本（默认前台保持做种）
./bin/mshare share ./example.txt --ttl 7d --scope all
./bin/mshare share --text "hello multi-share" --detach-if-cached

# 下载分享链接、查看列表或进入交互式 TUI
./bin/mshare get "https://share.example.com/s/<share_token>" -o ./downloads
./bin/mshare list
./bin/mshare tui
```

## 本地快速构建与测试

```bash
# Go 静态检查、全量单测与端到端测试（纯 Go 无 CGO）
go vet ./...
go test -count=1 ./...
CGO_ENABLED=0 go build -o ./bin/mshare-server ./cmd/mshare-server
CGO_ENABLED=0 go build -o ./bin/mshare ./cmd/mshare
CGO_ENABLED=0 go build -o ./bin/mshare-core ./cmd/mshare-core

# 浏览器 JS/WASM 与 Go/Dart 固化向量互通测试
node --test web/crypto_vectors.test.mjs

# Cloudflare Workers 服务端类型检查、双端一致性校验、测试与打包干跑
cd workers-server && npm test && npm run deploy:dry-run && cd ..

# Flutter 静态分析、互通加密与策略组件测试
cd gui && flutter analyze && flutter test
```

## CI 与发布

- `.github/workflows/ci.yml`：每次推送到 `main` 或发起 PR 时自动执行 Go 静态检查/测试/无 CGO 构建、Web 密码学向量互通测试、Flutter 静态分析与测试以及 Docker 镜像构建校验。
- `.github/workflows/release.yml`：推送 `v*` 标签或手动触发 `workflow_dispatch` 时自动构建多平台 Go 静态二进制、多架构 Docker 镜像（GHCR）、桌面端 GUI（内嵌 `mshare-core`）、Android APK/AAB、iOS 无签名校验并生成 `SHA256SUMS.txt` 发布 Release。

## 版权说明

本仓库当前为私有仓库，未授予开源许可证，保留所有权利（All rights reserved）。
