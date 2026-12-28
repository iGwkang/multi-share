# 变更日志

本文件遵循 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/) 格式，版本号遵循语义化版本规范。

## [v1.0.0-rc1] - 2026-12-28（非正式预览版）

### 新增

- **服务端 `mshare-server`**：纯 Go 零 CGO 单静态二进制，内置纯 Go SQLite（`modernc.org/sqlite`）、控制面 WebSocket Hub、内置 STUN 与 5 组公开 STUN 自动下发、可选零落盘 HTTP/WS 流式中转、两阶段过期墓碑 GC、ACME/手动 TLS、`trusted_proxies: ["cloudflare"]` 反代别名、`init` 配置向导、`autostart` 系统服务托管、内嵌 Web 访客落地页 SPA 与默认关闭的 `/admin` 管理面板（支持中转热开关）。
- **Cloudflare Workers 镜像服务端 `workers-server`**：基于 TypeScript + SQLite Durable Objects + Workers Static Assets，与 Go 服务端保持 100% 协议兼容，配套自动一致性校验脚本 `scripts/check-parity.mjs`。
- **独立 CLI / TUI `mshare`**：支持 `server`、`domain`、`share`、`list`、`republish`（单条/批量未发布迁移）、`renew`、`rm`、`get`、`lan`、`serve`、`autostart` 与 `tui` 交互式终端界面，数据与 GUI 隔离。
- **核心库与移动端绑定 `mshare-core` / `mobile`**：提供本地回环控制面 `internal/localrpc` 及 `gomobile` 导出接口（Android `.aar` / iOS `.xcframework`），首次初始化自动内置默认服务端并支持一键切换与未发布分享迁移。
- **跨平台 Flutter GUI `gui`**：覆盖 Windows / macOS / Linux / Android / iOS 统一图形界面，内置应用与托盘图标、深浅双主题、托盘保活、跨平台开机自启动、系统深链 `multishare://`、发布策略与链接预览弹窗。
- **密码学与协议互通**：完成 Go ↔ Dart ↔ 浏览器 JS/WASM ↔ Workers 四端 `EnvelopeV1`（AES-256-GCM / Argon2id）固化向量互通校验、端到端集成测试及文档规范（`docs/`）。
- **部署与开源工程化**：提供 Linux 一键安装与升级脚本 `deploy/install.sh`、Docker / Docker Compose、systemd、Nginx/Caddy 反代示例、GitHub Actions CI/Release 工作流与 AGPL-3.0 开源协议。
