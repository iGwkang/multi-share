<div align="center">

<img src="gui/assets/app_icon.png" alt="multi-share icon" width="96" height="96" />

# multi-share

**跨平台、自托管、P2P 优先的文件与文本分享工具**

![Version](https://img.shields.io/badge/version-v1.0.0--rc1-2563EB?style=flat-square)
![Go](https://img.shields.io/badge/Go-1.26%2B%20%28Zero%20CGO%29-00ADD8?style=flat-square)
![Flutter](https://img.shields.io/badge/Flutter-Win%20%7C%20macOS%20%7C%20Linux%20%7C%20Android%20%7C%20iOS-02569B?style=flat-square)
![Cloudflare Workers](https://img.shields.io/badge/Server-Go%20%7C%20Cloudflare%20Workers-F38020?style=flat-square)
![License](https://img.shields.io/badge/license-AGPL--3.0-DC2626?style=flat-square)

[核心特性](#核心特性) · [架构与寻路](#架构与传输寻路) · [快速部署服务端](#快速部署服务端) · [客户端使用](#客户端使用) · [本地构建与测试](#本地构建与测试) · [文档导航](#文档导航)

</div>

---

`multi-share` 是一套支持**自部署服务端**（单静态 Go 二进制或 Cloudflare Workers 无服务器版）、覆盖 **Windows / macOS / Linux / Android / iOS / Web 浏览器**、同时提供 **跨平台 GUI 与独立 CLI / TUI** 的文件与文本分享方案。

文件始终留在发布端本地（**服务端零文件落盘**），传输优先走 **局域网直连与 WebRTC P2P**，并支持**可选端到端加密（E2EE）**与**管理员免重启热开关流式中转**。

---

## 核心特性

### 传输与网络
- **P2P 优先与显式降级**：服务端默认内置 5 组公开 STUN 并实时下发全端（支持通过配置追加外部 TURN）。
  - **App / CLI 寻路**：`局域网直连（LAN） → WebRTC P2P → 已开启转发的服务端中转（多服务端自动容灾）`
  - **Web 浏览器寻路**：`WebRTC P2P → 当前服务端 HTTP/WS 流式中转`
  - 当无法建立 P2P 且服务端未开启中转（默认 `relay.enabled: false`）时，给出明确错误提示与引导（支持在 `/admin` 面板免重启热开关中转）。
- **局域网加速与零服务器模式**：默认通过匿名 mDNS 为同域已认证节点加速直连（不广播明文域名、设备名与分享列表）；显式开启后亦可进入完全脱离服务端的「局域网零服务器直连模式」。

### 多服务端 × 多域与分享管理
- **多服务端协同与开箱即用**：客户端可同时接入多个自部署服务端（首次初始化自动内置默认服务，可随时切换、移除或通过 `MSHARE_DISABLE_DEFAULT_SERVER=1` 禁用）。
- **轻量域（Domain）模型**：域按 `(服务端, 域名)` 独立管理；首个加入不存在域的节点即创建并锁定该域，**密码可留空**（无密域仅凭域名即可加入）。
- **源端托管 + 文本有限暂存**：支持单文件、多文件集合、文件夹（目录树浏览 / 流式 ZIP 下载）与纯文本/代码/剪贴板。文件仅按本地路径引用不重复拷贝、服务端零落盘；纯文本默认在有效期内暂存于服务端（默认单条 ≤ `1 MiB`，可配置或关闭），发布端离线仍可访问。
- **灵活可见范围与生命周期**：
  - 每条分享可独立设定为 **全部已加入域**、**指定 `(服务端, 域名)` 列表** 或 **仅链接可见（单独分享）**，支持个人分享主页 `/u/<token>`、`multishare://` 系统深链与二维码。
  - 内置 `1 天 / 3 天 / 7 天 / 30 天 / 永不过期`、最大下载次数（`1` = 阅后即焚）、提取码与域鉴权。
  - 过期后转入**墓碑宽限期**（默认 7 天），期间支持原链接一键续期；移除服务端时默认保留本地记录为「未发布」状态，支持单条或批量重新发布迁移。

### 安全与隐私模型
- **传输与存储安全**：默认 HTTPS + WebRTC DTLS 传输加密；中转模式下支持浏览器原生流式下载，大文件零内存堆积。
- **诚实的端到端加密（E2EE）**：支持按条开启严格 E2EE（`EnvelopeV1`：AES-256-GCM + Argon2id/HKDF，已通过 Go ↔ Dart ↔ 浏览器 JS/WASM 三端固化向量互通校验）。
  - **单独分享**：内容密钥仅置于 URL `#k=<content_key>` fragment 中，绝不发往服务端。
  - **域内 E2EE**：仅适用于有密码域（由客户端派生的域密钥包裹分发）；无密码域如需加密请使用「仅链接可见 + `#k=...`」。

### 双端服务端与全端体验
- **双端 100% 协议兼容服务端**：
  - **Go 服务端（`mshare-server`）**：纯 Go 零 CGO 单静态二进制，内置纯 Go SQLite、STUN、ACME 自动 HTTPS、`trusted_proxies: ["cloudflare"]` 反代别名、`init` 配置向导、`autostart` 系统托管与内嵌 Web 落地页 / `/admin` 后台。
  - **Cloudflare Workers 服务端（`workers-server`）**：基于 SQLite Durable Objects + Workers Static Assets，零 VPS 运维，CI 自动校验双端协议、错误码、Schema 与路由一致性。
- **统一桌面 / 移动与终端体验**：Flutter 5 端应用内置深浅双主题、桌面系统托盘保活与开机自启动；独立 CLI `mshare` 同时提供脚本化子命令、`serve` 后台做种（支持开机自启动）与 `tui` 交互式终端界面。

---

## 架构与传输寻路

```mermaid
flowchart LR
  subgraph Sender["发布端 (GUI / CLI / Mobile)"]
    SLocal["本地文件零拷贝引用 / 文本"]
  end

  subgraph Server["信令与发现服务端 (Go mshare-server 或 Cloudflare Workers)"]
    Control["控制面 WS / 域校验 / 文本暂存 / STUN 下发"]
    WebUI["内嵌 Web 访客页 /s/:token 与 /admin 后台"]
    Relay["可选零落盘流式中转 (默认关闭，支持热开关)"]
  end

  subgraph Receiver["接收端 (GUI / CLI / Web 浏览器)"]
    RClient["流式下载 / 文本预览 / E2EE 解密"]
  end

  Sender -- "1. 控制面注册 / 信令 / 文本暂存" --> Control
  Receiver -- "2. 访问分享链接 / 拉取元数据与信令" --> WebUI
  Sender -. "优先通道: 局域网直连 (LAN) / WebRTC P2P" .-> Receiver
  Sender -. "降级通道: 显式开启后流式中转" .-> Relay
  Relay -. "HTTP / WS 流式透传" .-> Receiver
```

### 组件与产物总览

| 组件 / 标识 | 形态 | 说明 |
| :--- | :--- | :--- |
| `mshare-server` | 单静态 Go 二进制 / Docker 镜像 | 自部署服务端：节点发现、域校验、WebRTC 信令、内置 STUN、可选流式中转、文本暂存、内嵌 Web SPA 与 `/admin` 管理面板 |
| `workers-server` | Cloudflare Workers + SQLite DO | 与 `mshare-server` 100% 协议兼容的无服务器版服务端，同源复用 `web/static/`，适合免 VPS 运维部署 |
| `mshare` | 单静态 Go 二进制（Win / macOS / Linux） | 独立 CLI 客户端：数据与 GUI 隔离，支持脚本化子命令、`serve` 后台做种、`autostart` 与 `tui` 终端界面 |
| `mshare-core` | Go 核心库（桌面子进程 / 移动 `gomobile`） | GUI 内嵌核心：桌面端监听 `127.0.0.1:0` 作为受管子进程运行，移动端编译为 `.aar` / `.xcframework` 静态嵌入 |
| `gui` | Flutter 5 端统一应用 | 覆盖 Windows / macOS / Linux / Android / iOS 的统一图形客户端，支持深浅主题、托盘保活与开机自启动 |
| `multishare://` | 自定义 URI Scheme | 系统级深链唤起协议，支持从浏览器或其他应用直接唤起客户端打开分享或加入域 |

---

## 快速部署服务端

| 部署方式 | 适用场景 | 运维成本 | 中转大文件能力 |
| :--- | :--- | :--- | :--- |
| **Linux 一键脚本（推荐）** | 拥有公网 VPS，支持直连 ACME / Cloudflare CDN 隐藏源站 / 已有反代 | 极低（1 分钟向导 + 一键升级） | 强（同端口零落盘流式转发） |
| **Docker Compose** | 已有容器编排环境，偏好环境变量配置 | 低 | 强 |
| **Cloudflare Workers** | 无需 VPS，以 P2P 直连与文本暂存为主（Free 套餐可用） | 零运维 | 适合小文件应急（默认上限 `50 MiB`） |

### 方式 1：Linux 一键部署与升级（推荐）

运行官方脚本 [deploy/install.sh](deploy/install.sh)，按向导回答 3～4 个问题即可自动完成下载、低权限用户创建、生成精简 `config.yaml`、可选开启 `/admin`、证书与 Cloudflare 回源防火墙配置及 `systemd` 启动：

```bash
# 交互式一键安装
curl -fsSL https://raw.githubusercontent.com/iGwkang/multi-share/main/deploy/install.sh | sudo bash

# 后续一键升级二进制（保留配置与数据库并自动重启）
curl -fsSL https://raw.githubusercontent.com/iGwkang/multi-share/main/deploy/install.sh | sudo bash -s -- --upgrade
```

也可直接用二进制内置子命令 3 步手动完成（支持 `direct` / `cloudflare` / `proxy` 三套预设模式）：

```bash
sudo install -m 755 mshare-server /usr/local/bin/mshare-server
sudo /usr/local/bin/mshare-server init -mode direct -domain share.example.com -admin
sudo /usr/local/bin/mshare-server autostart enable -config /etc/multi-share/config.yaml -now
```

### 方式 2：Docker Compose

```bash
cd deploy
# 按需编辑 docker-compose.yml 中的 MSHARE_PUBLIC_URL、MSHARE_ADMIN_ENABLED 等环境变量
docker compose up -d --build
```

### 方式 3：零 VPS 部署（Cloudflare Workers）

要求 Node.js `22+`，详见 [workers-server/README.md](workers-server/README.md)：

```bash
cd workers-server
npm install
# 可选：开启管理后台时生成 PBKDF2 密码哈希并注入 Secret
# npm run hash-password && npx wrangler secret put MSHARE_ADMIN_PASSWORD_HASH
npm run deploy
```

> 更多拓扑方案（Cloudflare 8443 隐藏源站 + Origin CA / `acme.sh`、Nginx/Caddy 反代、外部 Coturn TURN 与 SQLite WAL 在线备份）请参阅 [docs/deployment.md](docs/deployment.md)。

---

## 客户端使用

### 图形客户端（Flutter 5 端 GUI）

- 从仓库 Releases 获取对应平台安装包（Windows ZIP、macOS Universal DMG、Linux `tar.gz`、Android APK/AAB、iOS 未签名 IPA），或参考 [gui/README.md](gui/README.md) 本地运行。
- 首次启动会自动内置默认服务端以便快速体验；在「设置」中可随时添加自部署服务端、移除旧服务端，并在「我的分享」中将未发布记录一键单条或批量重新发布。

### 独立 CLI 与终端界面（`mshare`）

```bash
# 1. 添加自部署服务端并加入域（密码留空则为无密域）
./bin/mshare server add https://share.example.com --name home
./bin/mshare domain join my-team --no-password

# 2. 发布文件、文件夹或纯文本（支持 --e2ee、--passcode、--max-downloads、--qr 等）
./bin/mshare share ./example.txt --ttl 7d --scope all
./bin/mshare share --text "hello multi-share" --detach-if-cached

# 3. 获取分享、查看列表、续期或批量重新发布未发布分享
./bin/mshare get "https://share.example.com/s/<share_token>" -o ./downloads
./bin/mshare list
./bin/mshare republish --all-unpublished --servers home

# 4. 后台驻留做种、开机自启动或进入交互式 TUI
./bin/mshare serve
./bin/mshare autostart enable
./bin/mshare tui
```

---

## 本地构建与测试

### 环境要求

- **Go**：`1.26+`（纯 Go，全程 `CGO_ENABLED=0`）
- **Node.js**：`22+`（用于浏览器加密向量互通测试与 Cloudflare Workers 服务端）
- **Flutter / Dart**：Flutter stable（`gui/pubspec.yaml` 要求 Dart `^3.13.1`）

### 全量校验与构建命令

```bash
# 1. Go 静态检查、全量单测 / E2E 与无 CGO 静态构建
go vet ./...
go test -count=1 ./...
CGO_ENABLED=0 go build -o ./bin/mshare-server ./cmd/mshare-server
CGO_ENABLED=0 go build -o ./bin/mshare ./cmd/mshare
CGO_ENABLED=0 go build -o ./bin/mshare-core ./cmd/mshare-core

# 2. 浏览器 JS/WASM 与 Go/Dart 固化向量密码学互通测试
node --test web/crypto_vectors.test.mjs

# 3. Cloudflare Workers 服务端类型检查、双端一致性校验、测试与打包干跑
cd workers-server && npm test && npm run deploy:dry-run && cd ..

# 4. Flutter 静态分析、互通加密与组件测试
cd gui && flutter analyze && flutter test
```

> **服务端双端同步约束**：修改 Go 服务端协议、错误码、配置项、Schema、GC 或管理接口时，须同步更新 `workers-server/` 并通过 `npm test` 中的一致性检查。详见 [AGENTS.md](AGENTS.md)。

---

## 仓库目录结构

```text
multi-share/
├── cmd/
│   ├── mshare-server/              # Go 服务端入口（含 init 向导、hash-password、autostart）
│   ├── mshare/                     # 独立 CLI 与 TUI 客户端入口
│   └── mshare-core/                # 桌面 GUI 受管内嵌核心子进程入口（127.0.0.1:0）
├── pkg/protocol/                   # 跨端共享协议契约、错误码、二进制帧与三端互通向量
├── internal/
│   ├── core/                       # 客户端状态机：身份、连接池、域同步、分享与迁移调度
│   ├── crypto/                     # Ed25519、Argon2id/HKDF 双密钥派生、EnvelopeV1 AES-256-GCM
│   ├── autostart/                  # Windows / macOS / Linux 跨平台开机自启动封装
│   ├── localrpc/                   # GUI 与 mshare-core / mobile 本地回环控制面 API
│   ├── transport/                  # 局域网 mDNS（lan）、WebRTC、中转拨号与分片传输
│   ├── storage/                    # 服务端（serverdb）与客户端（clientdb）纯 Go SQLite 仓储
│   ├── server/                     # 服务端核心：ws / api / admin / relay / stun / gc / tls / config
│   └── integration/                # 服务端与客户端端到端（E2E）集成测试
├── workers-server/                 # Cloudflare Workers + SQLite Durable Objects 镜像服务端
├── web/                            # 浏览器访客落地页 SPA 与 /admin 管理后台（go:embed 内嵌）
├── gui/                            # Flutter 5 端统一图形客户端工程
├── mobile/                         # gomobile 绑定层（Android .aar / iOS .xcframework）
├── deploy/                         # install.sh 一键脚本、Dockerfile、Compose、systemd 与反代示例
├── docs/                           # 架构、协议、安全与交互规范、部署运维手册
└── .github/workflows/              # ci.yml（全端检查）与 release.yml（多平台构建发布）
```

---

## 文档导航

| 文档 | 内容概要 |
| :--- | :--- |
| [docs/deployment.md](docs/deployment.md) | 一键部署脚本、三模式证书选型（ACME / Cloudflare / 反代）、Docker、STUN/TURN、热开关与 WAL 备份 |
| [workers-server/README.md](workers-server/README.md) | Cloudflare Workers + SQLite Durable Objects 无服务器部署、本地调试与套餐建议 |
| [docs/architecture.md](docs/architecture.md) | 系统总体架构、跨平台进程模型、两阶段墓碑 GC、完整 SQLite DDL 与安全默认配置规范 |
| [docs/protocol.md](docs/protocol.md) | 术语表、控制面 WS 协议与完整 Schema、Ed25519 握手、两阶段对账、鉴权票据与错误码 |
| [docs/security-and-ux.md](docs/security-and-ux.md) | 威胁模型、诚实 E2EE 边界、`EnvelopeV1` 布局与向量、浏览器流式写入及多端交互规范 |
| [gui/README.md](gui/README.md) | Flutter 5 端客户端架构、桌面/移动联调步骤与各平台静态链接策略 |
| [mobile/README.md](mobile/README.md) | Android `.aar` 与 iOS `.xcframework` 的 `gomobile bind` 构建与集成指引 |
| [AGENTS.md](AGENTS.md) | 仓库协作规范与 Go ↔ Cloudflare Workers 双端文件级同步映射表 |
| [CONTRIBUTING.md](CONTRIBUTING.md) | 环境要求、提交规范、跨端校验清单与编码约定 |
| [SECURITY.md](SECURITY.md) | 漏洞私密上报流程、E2EE 安全边界与安全默认配置说明 |
| [CHANGELOG.md](CHANGELOG.md) | 版本演进与变更记录 |

---

## CI 与自动发布

- **[ci.yml](.github/workflows/ci.yml)**：推送 `main` 或发起 PR 时自动运行 Go 静态检查 / 全量测试 / 无 CGO 构建、浏览器密码学向量互通测试、Cloudflare Workers 双端一致性与打包干跑、Flutter 静态分析与测试以及 Docker 镜像构建校验。
- **[release.yml](.github/workflows/release.yml)**：推送 `v*` 标签或手动触发时自动构建多平台 Go 静态二进制、多架构 GHCR Docker 镜像、Windows / macOS Universal DMG / Linux 桌面端 GUI（内嵌 `mshare-core`）、Android APK/AAB、iOS 未签名 IPA，并生成 `SHA256SUMS.txt` 发布 Release。

---

## 开源协议

本项目基于 [GNU Affero General Public License v3.0 (AGPL-3.0)](LICENSE) 开源。若对服务端进行修改并通过网络对外提供服务，须遵守 AGPL-3.0 协议要求开源相应修改代码。
