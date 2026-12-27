# 变更日志

本文件遵循 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/) 格式，版本号遵循语义化版本规范。

## [v1.0.0-rc1] - 2026-12-28

### 新增

- **服务端 `mshare-server`**：纯 Go 零 CGO 单静态二进制，内置纯 Go SQLite（`modernc.org/sqlite`）、控制面 WebSocket Hub、内置 STUN 服务、可选零落盘 HTTP/WS 流式中转、两阶段过期墓碑 GC、ACME/手动 TLS 支持、内嵌 Web 访客落地页 SPA 与默认关闭的 `/admin` 管理面板（支持中转热开关）。
- **独立 CLI / TUI `mshare`**：支持 `server`、`domain`、`share`、`list`、`renew`、`rm`、`get`、`lan`、`serve` 与 `tui` 交互式终端界面，数据与 GUI 隔离。
- **核心库与移动端绑定 `mshare-core` / `mobile`**：提供本地回环控制面 `internal/localrpc` 及 `gomobile` 导出接口（Android `.aar` / iOS `.xcframework`）。
- **跨平台 Flutter GUI `gui`**：覆盖 Windows / macOS / Linux / Android / iOS 统一图形界面，内置托盘保活、系统深链 `multishare://`、发布策略与链接预览弹窗。
- **密码学与协议互通**：完成 Go ↔ Dart ↔ 浏览器 JS/WASM 三端 `EnvelopeV1`（AES-256-GCM / Argon2id）固化向量互通校验、端到端集成测试及文档规范（`docs/`）。
- **部署与工程化**：提供 Docker / Docker Compose、systemd、Nginx/Caddy 反代示例、GitHub Actions CI/Release 工作流、Dependabot、Issue/PR 模板、贡献指南与安全策略文档。
