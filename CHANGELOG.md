# 变更日志

本文件遵循 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/) 格式，版本号遵循语义化版本规范。

## [v1.0.0-rc2] - 2026-12-28（非正式预览版）

### 新增

- **公网直连 TCP+TLS 与多通道并行 ICE+QUIC 传输**：新增 `internal/transport/direct` 包，支持双栈公网 IPv6 直连、纯 Go SSDP+SOAP UPnP IPv4 TCP 端口映射、一次性 256-bit 授权令牌与 Ed25519 双向互验，并在无法 TCP 直连时自动回退至多通道并行大带宽 ICE+QUIC（引入间接依赖 `github.com/quic-go/quic-go` v0.67.0）。
- **双端直连信令同步**：Go 服务端（`pkg/protocol`、`internal/server/ws`、`internal/server/api`）与 Cloudflare Workers 镜像服务端（`workers-server/`）同步新增 `direct.offer` / `direct.answer` 点对点透传信令（含 `QUICLane`、`DirectSignalPayload`），不落库、不暴露于公开响应。
- **多连接分段并行下载与传输优化**：`internal/transport/transfer` 新增 `DownloadParallel` 并发拉取与位图断点续传合并，`CHUNK_REQ` 支持可选 `no_hash` 字段跳过发送端重复校验；调大 WebRTC UDP 内核收发缓冲区至 8 MiB 并移除强制抬高的 `SCTPMinCwnd`。
- **传输任务移除保护与未完成文件清理**：`GET /local/v1/transfers` 增加 `has_part_file` 探测，`DELETE /local/v1/transfers` 支持 `delete_file=true` 同步清理未完成的 `.part` 文件并拒绝移除运行中的任务；GUI 移除带 `.part` 文件的任务时弹窗确认并默认勾选删除本地未完成文件及断点位图，补齐核心与 localrpc 单测。

### 优化

- **后台下载交互**：Flutter GUI `LinkPreviewDialog` 新增 `closeOnConfirm` 模式，确认下载后立即关闭弹窗并切换至「传输队列」页面后台执行下载，完成后弹出链路提示；`transportLabel` 新增 `direct_tcp`（公网直连 TCP）与 `quic`（QUIC P2P）标签。
- **状态文案修正**：修正 `transfers_screen.dart` 中 `cancelled` 状态映射，移除按钮仅对非运行中任务展示，取消按钮仅对运行中任务展示。

## [v1.0.0-rc1] - 2026-12-28（非正式预览版）

### 新增

- **服务端 `mshare-server`**：纯 Go 零 CGO 单静态二进制，内置纯 Go SQLite（`modernc.org/sqlite`）、控制面 WebSocket Hub、内置 STUN 与 5 组公开 STUN 自动下发、可选零落盘 HTTP/WS 流式中转、两阶段过期墓碑 GC、ACME/手动 TLS、`trusted_proxies: ["cloudflare"]` 反代别名、`init` 配置向导、`autostart` 系统服务托管、内嵌 Web 访客落地页 SPA 与默认关闭的 `/admin` 管理面板（支持中转热开关）。
- **Cloudflare Workers 镜像服务端 `workers-server`**：基于 TypeScript + SQLite Durable Objects + Workers Static Assets，与 Go 服务端保持 100% 协议兼容，配套自动一致性校验脚本 `scripts/check-parity.mjs`。
- **独立 CLI / TUI `mshare`**：支持 `server`、`domain`、`share`、`list`、`republish`（单条/批量未发布迁移）、`renew`、`rm`、`get`、`lan`、`serve`、`autostart` 与 `tui` 交互式终端界面，数据与 GUI 隔离。
- **核心库与移动端绑定 `mshare-core` / `mobile`**：提供本地回环控制面 `internal/localrpc` 及 `gomobile` 导出接口（Android `.aar` / iOS `.xcframework`），首次初始化自动内置默认服务端并支持一键切换与未发布分享迁移。
- **跨平台 Flutter GUI `gui`**：覆盖 Windows / macOS / Linux / Android / iOS 统一图形界面，内置应用与托盘图标、深浅双主题、托盘保活、跨平台开机自启动、系统深链 `multishare://`、发布策略与链接预览弹窗。
- **密码学与协议互通**：完成 Go ↔ Dart ↔ 浏览器 JS/WASM ↔ Workers 四端 `EnvelopeV1`（AES-256-GCM / Argon2id）固化向量互通校验、端到端集成测试及文档规范（`docs/`）。
- **部署与开源工程化**：提供 Linux 一键安装与升级脚本 `deploy/install.sh`、Docker / Docker Compose、systemd、Nginx/Caddy 反代示例、GitHub Actions CI/Release 工作流与 AGPL-3.0 开源协议。
