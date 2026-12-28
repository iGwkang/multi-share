# 仓库协作与跨端工程规范（AGENTS.md）

本文件为本仓库 AI 编程代理与开发者的强制协作规范。动手修改前请先确认所涉及的同步边界与工程红线。

---

## 1. 仓库架构与权威边界

| 模块 | 路径 | 角色与边界 |
| :--- | :--- | :--- |
| **Go 服务端（权威主实现）** | `cmd/mshare-server/`、`internal/server/`、`internal/storage/serverdb/`、`pkg/protocol/` | 协议、错误码、SQLite Schema 与配置语义的权威源；纯 Go 零 CGO |
| **Cloudflare Workers 服务端（同步镜像）** | `workers-server/` | TypeScript + SQLite Durable Objects + Workers Static Assets，与 Go 服务端保持 100% 协议兼容 |
| **客户端核心与本地 RPC** | `internal/core/`、`internal/crypto/`、`internal/transport/`、`internal/storage/clientdb/`、`internal/localrpc/`、`internal/autostart/` | 由独立 CLI（`cmd/mshare`）、桌面内嵌核心（`cmd/mshare-core`）与移动端绑定（`mobile/`）共享；CLI 与 GUI 本地数据目录严格隔离 |
| **同源静态前端** | `web/static/*`、`web/embed.go` | 访客落地页 SPA 与 `/admin` 后台；Go `go:embed` 与 Workers Static Assets 直接复用同一套文件 |
| **Flutter 5 端 GUI** | `gui/` | 桌面端拉起受管 `mshare-core` 子进程（`127.0.0.1:0`），移动端通过 `gomobile` 静态嵌入核心库 |

---

## 2. 强制同步规则

### 2.1 Go 服务端 ↔ Cloudflare Workers 双端同步

**凡是修改 Go 服务端协议、路由、错误码、配置项、数据库 Schema、权限/策略校验、GC 逻辑或管理后台接口时，必须在同一次变更中同步修改 `workers-server/`，不得遗漏。**

| Go 服务端文件 | Cloudflare Workers 对应文件 | 同步要点 |
| :--- | :--- | :--- |
| `internal/server/server.go` (`Version`) | `workers-server/src/version.ts` | 保持服务端版本号一致 |
| `pkg/protocol/errors.go` | `workers-server/src/protocol/errors.ts` | 错误码、HTTP 状态码与标准简体中文文案严格一致 |
| `pkg/protocol/types.go` | `workers-server/src/protocol/types.ts` | 控制面消息类型、请求/响应 JSON 字段与域名校验严格一致 |
| `internal/crypto/identity.go` / `kdf.go` (`CanonicalServerOrigin`) | `workers-server/src/crypto/identity.ts` / `origin.ts` | Ed25519 握手验签原文、NodeID 派生与 Origin 规范化完全一致 |
| `internal/server/config/config.go` | `workers-server/src/config.ts` / `workers-server/wrangler.jsonc` | 安全默认值、`MSHARE_*` 环境变量、公开 STUN 列表与能力快照一致 |
| `internal/storage/serverdb/schema.go` | `workers-server/src/storage/schema.ts` | 核心 6 张 SQLite 表（`domains`/`nodes`/`shares`/`share_domains`/`cached_texts`/`server_settings`）结构一致 |
| `internal/storage/serverdb/db.go` | `workers-server/src/storage/db.ts` | 分享生命周期、个人主页 SQL 谓词、两阶段对账、下载预扣与两阶段墓碑 GC 逻辑一致 |
| `internal/server/ws/hub.go` | `workers-server/src/do/ws_control.ts` / `hub.ts` | 控制面 WS 握手、域矩阵、分享增删改续、WebRTC 信令与广播一致 |
| `internal/server/api/api.go` | `workers-server/src/do/api_public.ts` / `workers-server/src/router.ts` | 公共 REST、`/verify` 票据与 Cookie、访客信令 WS 与静态 SPA 路由一致 |
| `internal/server/admin/admin.go` | `workers-server/src/do/api_admin.ts` | `/api/v1/admin/*` 接口、持久化热开关与默认关闭行为一致 |
| `internal/server/relay/relay.go` | `workers-server/src/do/relay.ts` | `ws_tunnel` 与 `http_stream` 票据鉴权与透传语义一致 |
| `internal/server/gc/gc.go` | `workers-server/src/do/hub.ts` (`runGCOnce` / `alarm`) | 墓碑转换、过期广播与票据吊销联动一致 |
| `web/static/*` | `workers-server/wrangler.jsonc` (`assets.directory: "../web/static"`) | 直接复用同一套静态前端资源；新增顶层路径须同步 `workers-server/src/router.ts` |

> **自动守门**：`workers-server/scripts/check-parity.mjs` 会在本地和 CI 自动校验版本号、全部错误码、控制面消息类型、6 张核心表、HTTP 路由覆盖、TTL 默认值与内置公开 STUN 三方一致性（`config.go` ↔ `config.ts` ↔ `wrangler.jsonc`）。新增 HTTP 路由时必须同步登记到 `check-parity.mjs` 的 `routeChecks`。

#### 平台差异白名单（保持明确区分，勿强行拉平）

1. **服务端内部口令哈希**：Go 服务端使用 Argon2id（64 MiB）；Cloudflare Workers 单 Isolate 内存上限 128 MiB，因此 `workers-server/src/crypto/password.ts` 对服务端内部落库哈希（`domains.password_hash`、`shares.passcode_hash`、`admin.password_hash`）使用 Web Crypto 原生 `PBKDF2-SHA256`（`100,000` 次迭代）。该哈希仅服务端自存自验，不出现在网络协议中，与全端客户端 100% 互通。
2. **STUN、TLS 与反代能力**：Workers 不支持监听 UDP `:3478`（固定 `stun.enabled = false`）且由边缘层终止 TLS 与传递 `CF-Connecting-IP`；Go 服务端支持内置 STUN、ACME/manual TLS、`init` 向导与 `trusted_proxies: ["cloudflare"]` 别名。两端共享同一套默认内置 5 组公开 STUN（`MSHARE_ICE_SERVERS_JSON` 可覆盖或追加外部 TURN）。
3. **休眠状态持久化**：`workers-server` 在 DO SQLite 中额外维护 `_cf_*` 前缀内部辅助表，确保 Durable Object 休眠唤醒后不丢失票据、管理会话、限频与幂等预扣记录。新增非核心表必须使用 `_cf_` 前缀。
4. **中转单文件默认上限**：Workers 默认将 `MSHARE_RELAY_MAX_FILE_BYTES` 收紧为 `50 MiB`（应急小文件转发）；Go 服务端面向大文件流式中转，无需强行拉齐此数值。

### 2.2 四端密码学与二进制协议互通

改动 `pkg/protocol/`、`internal/crypto/`、`gui/lib/crypto/`、`web/static/crypto.js`、`web/static/frames.js` 或 `workers-server/src/crypto/` 时：
- 必须同步维护固化向量 `pkg/protocol/testdata/crypto_vectors.json` 及 `docs/protocol.md` / `docs/security-and-ux.md`。
- 必须确保 **Go**（`internal/crypto`）、**浏览器 JS/WASM**（`web/crypto_vectors.test.mjs`）、**Flutter Dart**（`gui/test/crypto_vectors_test.dart`）与 **Workers**（`workers-server/test/crypto.test.ts`）四端测试全部通过。

### 2.3 客户端核心、Local RPC、CLI、GUI 与 Mobile 同步

- 改动 `internal/core/` 公开方法、状态字段或分享生命周期语义时，按影响范围同步：
  - **Local RPC 与 GUI**：`internal/localrpc/server.go` ↔ `gui/lib/services/local_api_client.dart` + `gui/lib/models/models.dart`
  - **独立 CLI / TUI**：`cmd/mshare/main.go`、`cmd/mshare/tui.go`
  - **移动端绑定**：`mobile/mobile.go`（严格遵守 `gomobile bind` 导出类型限制，避免暴露切片/复杂 struct/泛型）
- **测试隔离默认服务端**：`internal/core` 首次初始化会自动写入内置默认服务端（`DefaultServerURL`）；编写离线单测/E2E 时必须显式传入 `Options{DisableDefaultServer: true}` 或设置环境变量 `MSHARE_DISABLE_DEFAULT_SERVER=1`，禁止测试访问公网默认服务。

### 2.4 配置、部署与文档同步

新增或变更配置项、环境变量、CLI 参数、部署流程或静态资源顶层路由时，同步更新：
- 服务端配置示例与脚本：`deploy/config.example.yaml`、`cmd/mshare-server/init_cmd.go`、`deploy/install.sh`、`workers-server/wrangler.jsonc`、`workers-server/.dev.vars.example`
- 配套文档：`README.md`、`docs/architecture.md`、`docs/deployment.md`、`workers-server/README.md`

---

## 3. 安全与工程红线

1. **安全默认值不可放宽**：服务端默认保持 `relay.enabled: false`、`trust_proxy_headers: false`、`admin.enabled: false`。
2. **诚实 E2EE 与隐私边界**：
   - 禁止将 URL `#k=<content_key>` 片段、明文口令、私钥、访问票据或 `X-Server-Token` 写入日志、服务端持久化表或公开响应。
   - 个人分享主页 `/u/<public_profile_token>` 仅可返回公开、未加密、非 `link_only` 且未绑定有密码域的活跃分享。
   - 移除服务端默认保留本地分享为「未发布」状态，重新发布到新服务端时须保持原有可见范围与隐私边界。
3. **纯 Go 零 CGO 与静态链接**：所有 Go 包保持 `CGO_ENABLED=0`（数据库固定使用纯 Go `modernc.org/sqlite`），禁止引入需要 CGO 的依赖；切勿破坏 `gui/` 下 Windows MSVC `/MT`、Linux `-static-libgcc -static-libstdc++` 与 Android `c++_static` 静态链接策略。
4. **编码、中文与行尾规范**：
   - 用户可见提示、错误文案、注释与文档使用简体中文，文件统一 **UTF-8 无 BOM**（禁止在代码或文案中用 `\uXXXX` 转义中文）。
   - 行尾遵循 `.gitattributes`：代码/文档/YAML 使用 `LF`，仅 `.bat`/`.cmd`/`.ps1`/`.rc`/`.vcxproj` 保留 `CRLF`。
5. **禁止提交构建与运行产物**：勿提交 `bin/`、`data/`、`*.db`、`config.yaml`、`.wrangler/`、`.dev.vars`、`gui/mshare-core*`、`msharecore.aar`、`MshareCore.xcframework`。

---

## 4. 改动后的必跑校验

按本次改动涉及的模块运行对应命令（与 `.github/workflows/ci.yml` 保持一致）：

```bash
# 1. Go 服务端 / 核心 / CLI / Mobile（改动任意 Go 代码必跑）
go vet ./...
go test -count=1 ./...

# 2. Cloudflare Workers 服务端与双端一致性（改动 Go 服务端、pkg/protocol 或 workers-server 必跑）
cd workers-server && npm test && npm run deploy:dry-run && cd ..

# 3. 浏览器密码学向量互通（改动 crypto、pkg/protocol 或 web/static/crypto.js 必跑）
node --test web/crypto_vectors.test.mjs

# 4. Flutter GUI（改动 gui/、localrpc 契约或密码学向量必跑）
cd gui && flutter analyze && flutter test
```
