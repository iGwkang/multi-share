# 安全策略

## 支持版本

| 版本 | 安全修复支持 |
| :--- | :--- |
| `v1.0.0-rc1`（`main`） | 支持 |

## 漏洞私密上报

本仓库为私有仓库，**请勿在公开 Issue 或讨论中披露未修复的安全漏洞细节**。

如发现潜在安全问题（例如鉴权绕过、中转滥用、XSS/CSRF、密钥泄露、跨端加解密不一致或 DoS 风险），请通过以下方式私密反馈：

1. 通过仓库维护者（`@iGwkang`）的私密渠道或 GitHub **Private Vulnerability Reporting**（若已启用）提交报告；
2. 报告内容建议包含：受影响版本/Commit、涉及组件（服务端/CLI/GUI/Web/协议）、复现步骤或最小 PoC、潜在影响及建议修复方案（如有）。

## 安全边界与部署提醒

- **混合加密边界**：详见 [docs/security-and-ux.md](docs/security-and-ux.md)。默认传输层使用 HTTPS + WebRTC DTLS；严格端到端加密（E2EE）的单独分享密钥位于 URL `#k=<content_key>` fragment 中，无密码域无法提供基于域密码的 E2EE。
- **服务端安全默认**：
  - `relay.enabled` 默认 `false`（仅在需要兜底中转时显式开启，并配置带宽与并发上限）。
  - `server.trust_proxy_headers` 默认 `false`（仅当位于可信反代后且配置 `server.trusted_proxies` 时开启）。
  - `admin.enabled` 默认 `false`（开启前请使用 `mshare-server hash-password` 生成标准 PHC Argon2id 哈希）。
- **敏感信息防护**：请勿将 `config.yaml`、TLS 私钥、数据库文件、管理员口令或含 `#k=` 的私密链接提交至 Git 或粘贴至工单日志中。
