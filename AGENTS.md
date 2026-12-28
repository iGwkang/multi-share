# 仓库协作与双端服务端同步规范（AGENTS.md）

本仓库同时维护两套协议完全兼容的服务端实现：
1. **Go 服务端（权威主实现）**：`cmd/mshare-server/`、`internal/server/`、`internal/storage/serverdb/`、`pkg/protocol/`
2. **Cloudflare Workers 服务端（同步镜像实现）**：`workers-server/`（TypeScript + SQLite-backed Durable Objects + Workers Static Assets）

## 强制同步规则

**凡是修改 Go 服务端协议、路由、错误码、配置项、数据库 Schema、权限/策略校验、GC 逻辑或管理后台接口时，必须在同一次变更中同步修改 `workers-server/`，不得遗漏。**

### 文件级同步映射表

| Go 服务端文件 | Cloudflare Workers 对应文件 | 同步要点 |
| :--- | :--- | :--- |
| `internal/server/server.go` (`Version`) | `workers-server/src/version.ts` | 保持服务端版本号一致 |
| `pkg/protocol/errors.go` | `workers-server/src/protocol/errors.ts` | 错误码、HTTP 状态码与标准中文文案严格一致 |
| `pkg/protocol/types.go` | `workers-server/src/protocol/types.ts` | 控制面消息类型、请求/响应 JSON 字段与域名校验严格一致 |
| `internal/crypto/identity.go` / `kdf.go` (`CanonicalServerOrigin`) | `workers-server/src/crypto/identity.ts` / `origin.ts` | Ed25519 握手验签原文、NodeID 派生与 Origin 规范化完全一致 |
| `internal/server/config/config.go` | `workers-server/src/config.ts` / `workers-server/wrangler.jsonc` | 安全默认值、`MSHARE_*` 环境变量与能力快照一致 |
| `internal/storage/serverdb/schema.go` | `workers-server/src/storage/schema.ts` | 核心 6 张 SQLite 表（`domains`/`nodes`/`shares`/`share_domains`/`cached_texts`/`server_settings`）结构一致 |
| `internal/storage/serverdb/db.go` | `workers-server/src/storage/db.ts` | 分享生命周期、个人主页 SQL 谓词、两阶段对账、下载预扣与两阶段墓碑 GC 逻辑一致 |
| `internal/server/ws/hub.go` | `workers-server/src/do/ws_control.ts` / `hub.ts` | 控制面 WS 握手、域矩阵、分享增删改续、WebRTC 信令与广播一致 |
| `internal/server/api/api.go` | `workers-server/src/do/api_public.ts` / `workers-server/src/router.ts` | 公共 REST、`/verify` 票据与 Cookie、访客信令 WS 与静态 SPA 路由一致 |
| `internal/server/admin/admin.go` | `workers-server/src/do/api_admin.ts` | `/api/v1/admin/*` 接口、持久化热开关与默认关闭行为一致 |
| `internal/server/relay/relay.go` | `workers-server/src/do/relay.ts` | `ws_tunnel` 与 `http_stream` 票据鉴权与透传语义一致 |
| `internal/server/gc/gc.go` | `workers-server/src/do/hub.ts` (`runGCOnce` / `alarm`) | 墓碑转换、过期广播与票据吊销联动一致 |
| `web/static/*` | `workers-server/wrangler.jsonc` (`assets.directory: "../web/static"`) | 直接复用同一套静态前端资源，新增顶层路径需同步 `workers-server/src/router.ts` |

### 平台差异白名单（保持明确区分，勿强行拉平）

1. **服务端内部口令哈希**：Go 服务端使用 Argon2id（64 MiB）；Cloudflare Workers 单 Isolate 内存上限 128 MiB，因此 `workers-server/src/crypto/password.ts` 对服务端内部落库哈希（`domains.password_hash`、`shares.passcode_hash`、`admin.password_hash`）使用 Web Crypto 原生 `PBKDF2-SHA256`（`100,000` 次迭代）。该哈希仅服务端自存自验，不出现在网络协议中，与 Go / Flutter / Web 客户端 100% 互通。
2. **STUN 服务**：Workers 不支持监听 UDP `:3478`，固定 `stun.enabled = false`，与 Go 服务端同步默认内置 5 组公开 STUN（`stun.cloudflare.com:3478`、`stun.chat.bilibili.com:3478`、`stun.l.google.com:19302`、`stun1.l.google.com:19302`、`global.stun.twilio.com:3478`，可通过 `MSHARE_ICE_SERVERS_JSON` 按需覆盖或追加外部 TURN）。
3. **休眠状态持久化**：`workers-server` 在 DO SQLite 中额外维护 `_cf_*` 前缀内部辅助表，确保 Durable Object 休眠唤醒后不丢失票据、管理会话、限频与幂等预扣记录。

## 改动服务端后的必跑校验

```bash
# 1. Go 服务端检查与测试
go vet ./...
go test -count=1 ./...

# 2. Cloudflare Workers 服务端类型检查、双端一致性校验、全量测试与打包干跑
cd workers-server
npm test
npm run deploy:dry-run
```

> 若在 Go 服务端新增了错误码、消息类型、SQLite 核心表或 HTTP 路由，`workers-server/scripts/check-parity.mjs` 会在本地和 CI 自动拦截并报告缺失项。
