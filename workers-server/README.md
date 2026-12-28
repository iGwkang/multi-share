# multi-share Cloudflare Workers 服务端（`workers-server`）

本目录是 `mshare-server` 的 **Cloudflare Workers + Durable Objects（SQLite）+ Workers Static Assets** 服务端实现，与 Go 版 `mshare-server` 保持 **100% 客户端网络协议兼容**（支持 Go CLI、Flutter 全端 GUI 与浏览器 Web SPA）。

> **双端同步说明**：本实现与 Go 服务端（`internal/server/`、`internal/storage/serverdb/`、`pkg/protocol/`）同步维护，CI 会运行 `scripts/check-parity.mjs` 自动校验版本号、33 项错误码、控制面消息类型、核心 SQLite 表与全部 HTTP 路由的一致性。详见根目录 [AGENTS.md](../AGENTS.md)。

---

## 架构特点

- **同源静态前端（Workers Static Assets）**：`wrangler.jsonc` 直接挂载仓库根目录 `../web/static`，由 Worker 先行路由 `/static/*`、`/sw.js`、`/`、`/s/{token}`、`/u/{public_profile_token}` 与受控 `/admin`，完整兼容 `same-origin` Cookie 与 Service Worker。
- **SQLite-backed Durable Object + WebSocket Hibernation**：全局 `MultiShareHub` Durable Object 使用内置 SQLite 存储（严格对齐 6 张核心表）与 WebSocket Hibernation API，空闲连接不产生持续内存占用计费；同时通过 `_cf_*` 内部表保证 DO 休眠唤醒后不丢失 `access_ticket`、管理会话、限频窗口与下载预扣幂等记录。
- **Web Crypto 原生密码学**：
  - 节点握手采用原生 Web Crypto `Ed25519` 验签，与 Go/Dart 客户端完全互通。
  - 服务端内部口令/提取码/域认证密钥落库哈希使用原生 `PBKDF2-SHA256`（`100,000` 次迭代，避免 64 MiB Argon2id 触碰 Workers 128 MiB 内存上限），客户端协议零感知。
- **外部 STUN / 可选轻量中转**：内置 UDP STUN 关闭，默认下发内置 5 组公开 STUN（`stun.cloudflare.com:3478`、`stun.chat.bilibili.com:3478`、`stun.l.google.com:19302`、`stun1.l.google.com:19302`、`global.stun.twilio.com:3478`，可通过 `MSHARE_ICE_SERVERS_JSON` 覆盖或追加自定义 TURN）；中转默认关闭（`MSHARE_RELAY_ENABLED=false`），管理后台可热开关并实时广播 `server.capabilities.updated`。

---

## 快速开始

### 1. 安装依赖

要求 Node.js `22+`：

```bash
cd workers-server
npm install
```

### 2. 本地开发运行

```bash
cp .dev.vars.example .dev.vars
# 按需编辑 .dev.vars 配置 MSHARE_SERVER_TOKEN / MSHARE_ADMIN_PASSWORD_HASH 等敏感变量
npm run dev
```

### 3. 生成管理后台口令哈希（可选）

管理后台默认关闭。如需开启：

```bash
npm run hash-password
# 输出示例：$pbkdf2-sha256$i=100000$<salt>$<hash>
```

将 `wrangler.jsonc` 中 `MSHARE_ADMIN_ENABLED` 改为 `"true"`，并通过 Wrangler Secret 注入哈希（或明文 `MSHARE_ADMIN_PASSWORD`）：

```bash
npx wrangler secret put MSHARE_ADMIN_PASSWORD_HASH
```

### 4. 部署到 Cloudflare

```bash
# 如需设置服务端接入密钥（可选）
npx wrangler secret put MSHARE_SERVER_TOKEN

# 发布 Worker、Static Assets 与 SQLite Durable Object 迁移
npm run deploy
```

> 建议绑定自定义域名并在 `wrangler.jsonc` 中配置 `MSHARE_PUBLIC_URL`（如 `"https://share.example.com"`），以保持 `canonical_server_origin` 与分享链接前缀稳定。

---

## 本地测试与一致性校验

```bash
# 依次执行 TypeScript 严格检查、Go ↔ Workers 一致性校验、全部单测与端到端测试
npm test

# 单独运行 Go ↔ Workers 协议/路由/表结构一致性校验
npm run test:parity

# 验证 Wrangler 打包与配置合法性（不实际上传）
npm run deploy:dry-run
```

---

## 套餐与使用建议

- **推荐模式（纯 P2P 信令 + 文本暂存）**：保持 `MSHARE_RELAY_ENABLED="false"`，Cloudflare Free / Paid 套餐均可低成本稳定运行（SQLite Durable Objects 已支持 Free 套餐，含 5 GB 存储；Paid 套餐每 DO 上限 10 GB）。
- **如需开启服务端中转（Relay）**：仅建议用于小文件应急转发（默认 `MSHARE_RELAY_MAX_FILE_BYTES` 已收紧为 `50 MiB`）；大文件高频中转请使用 Go 版 `mshare-server` 自建部署或搭配外部 TURN 服务（配置到 `MSHARE_ICE_SERVERS_JSON`）。
