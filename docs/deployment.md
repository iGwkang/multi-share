# multi-share 服务端部署与运维手册

本文档提供 `mshare-server` 的生产部署、TLS 配置、外部 Coturn TURN 集成、管理后台热开关转发以及故障排查指南。

---

## 1. 单二进制快速部署（推荐搭配 systemd）

`mshare-server` 为纯 Go 无 CGO 单静态二进制（内嵌纯 Go SQLite、STUN、Web 落地页与 `/admin` 管理面板），无需安装外部数据库。

### 1.1 生成管理员口令哈希（可选）

管理后台默认关闭；如需开启，先生成标准 PHC 格式 Argon2id 哈希：

```bash
./mshare-server hash-password
# 输出示例：$argon2id$v=19$m=65536,t=2,p=4$<salt>$<hash>
```

### 1.2 配置并运行

复制 [config.example.yaml](../deploy/config.example.yaml) 为 `/etc/multi-share/config.yaml`，按需修改 `server.public_url`、`relay.enabled` 与 `admin`，然后运行：

```bash
./mshare-server -config /etc/multi-share/config.yaml
```

Linux 服务器建议使用 [mshare-server.service](../deploy/mshare-server.service) 托管：

```bash
sudo cp deploy/mshare-server.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now mshare-server
sudo journalctl -u mshare-server -f
```

---

## 2. Docker 与 Docker Compose 部署

容器需同时暴露 **`8080/tcp`**（HTTP / WebSocket / 流式中转 / Web SPA）与 **`3478/udp`**（内置 STUN 打洞）。

```bash
cd deploy
docker compose up -d --build
```

常用环境变量（完整映射见 [architecture.md](architecture.md) 第 7 节）：
- `MSHARE_PUBLIC_URL`：公网访问地址（作为 `canonical_server_origin` 与链接前缀）。
- `MSHARE_RELAY_ENABLED`：设为 `"true"` 开启中转转发（默认 `"false"`）。
- `MSHARE_TRUST_PROXY_HEADERS`：默认 `"false"`；仅在反代后设为 `"true"` 并配合 `MSHARE_TRUSTED_PROXIES`。
- `MSHARE_ADMIN_ENABLED` + `MSHARE_ADMIN_PASSWORD`：启用 `/admin` 热开关管理面板。

---

## 3. 三种 TLS / HTTPS 方案

1. **反向代理终止 TLS（推荐）**：
   - Nginx 参考 [nginx.conf](../deploy/reverse-proxy/nginx.conf)（关键：`proxy_buffering off;`、`Upgrade`/`Connection` 头与长 `proxy_read_timeout`）。
   - Caddy 参考 [Caddyfile](../deploy/reverse-proxy/Caddyfile)（自动 HTTPS + `flush_interval -1`）。
   - 在 `config.yaml` 中**必须同步限定可信反代来源**：
     ```yaml
     server:
       trust_proxy_headers: true
       trusted_proxies: ["127.0.0.1/32", "::1/128"]
     tls:
       mode: "off"
     ```
2. **内置 ACME 自动 Let's Encrypt**：适用于直连公网 443 端口的单机部署：
   ```yaml
   server:
     listen: ":443"
     public_url: "https://share.example.com"
   tls:
     mode: "acme"
     acme_email: "admin@example.com"
     acme_domains: ["share.example.com"]
   ```
3. **手动自备证书**：
   ```yaml
   tls:
     mode: "manual"
     cert_file: "/etc/ssl/certs/fullchain.pem"
     key_file: "/etc/ssl/private/privkey.pem"
   ```

---

## 4. 公网 NAT 穿透与外部 Coturn TURN 集成

内置 STUN（UDP `:3478`）可解决大多数锥型 NAT 直连；在双方均处于严格对称型 NAT 或企业防火墙后时，可接入外部 Coturn TURN 服务进一步提升连接成功率：

### 4.1 Coturn 最小配置（`turnserver.conf`）

```text
listening-port=3478
realm=share.example.com
lt-cred-mech
user=mshare:请替换为强口令
no-stdout-log
```

### 4.2 在 `mshare-server` 中追加 `external_ice_servers`

```yaml
stun:
  enabled: true
  listen: ":3478"
  external_ice_servers:
    - urls: ["turn:turn.example.com:3478?transport=udp", "turn:turn.example.com:3478?transport=tcp"]
      username: "mshare"
      credential: "请替换为强口令"
```

---

## 5. 中转限流、热开关与 `ERR_P2P_FAILED_RELAY_DISABLED` 排查

当用户下载时看到提示 **`无法建立 P2P 直连，且当前服务端未开启转发选项`**（`ERR_P2P_FAILED_RELAY_DISABLED`）：
1. **原因**：接收端与发布端之间局域网直连和 WebRTC P2P 打洞均未成功，且所有可用服务端均保持默认 `relay.enabled: false`。
2. **即时解决（无需重启服务）**：
   - 登录 `https://<server>/admin` 管理后台，在「服务端中转转发（热开关）」卡片切换为 **开启** 并点击「保存并生效」。
   - 服务端会自动持久化到 SQLite `server_settings` 表，并向所有在线客户端广播 `server.capabilities.updated`。
3. **配置带宽保护**：推荐按服务器带宽设置 `relay.max_file_bytes`、`relay.rate_limit_bps`、`relay.per_conn_bps` 与 `relay.max_concurrent_sessions`。

---

## 6. SQLite WAL 安全备份与升级

切勿在服务运行中直接复制主 `.db` 文件而忽略 `-wal`；请使用 SQLite 在线备份命令：

```bash
sqlite3 /data/mshare-server.db ".backup '/backup/mshare-server-$(date +%F).db'"
```

升级步骤：
1. 按上述命令备份数据库。
2. 替换新版本 `mshare-server` 二进制（或拉取新镜像）。
3. 重启服务（Schema 迁移会在启动时以 `CREATE TABLE IF NOT EXISTS` 幂等执行）。

---

## 7. Cloudflare Workers + Durable Objects（SQLite）无服务器部署

仓库内置与 Go 服务端 100% 协议兼容的 Cloudflare Workers 服务端实现（目录 [`workers-server/`](../workers-server/README.md)），适合**无需自建 VPS、以 P2P 直连 + 文本暂存为主**的轻量部署场景：

- **技术架构**：Workers Static Assets（直接同源复用 `web/static/`）+ SQLite-backed Durable Objects（`MultiShareHub` + WebSocket Hibernation API）+ 原生 Web Crypto（`Ed25519` 握手验签 + `PBKDF2-SHA256` 服务端内部口令哈希）。
- **默认安全策略**：默认关闭中转（`MSHARE_RELAY_ENABLED="false"`）与管理后台（`MSHARE_ADMIN_ENABLED="false"`），内置 UDP STUN 关闭并默认下发内置 5 组公开 STUN（`stun.cloudflare.com:3478`、`stun.chat.bilibili.com:3478`、`stun.l.google.com:19302`、`stun1.l.google.com:19302`、`global.stun.twilio.com:3478`，可通过 `MSHARE_ICE_SERVERS_JSON` 覆盖或追加自定义 TURN，例如 Cloudflare Realtime TURN 或自建 Coturn）。

### 7.1 快速部署步骤

```bash
cd workers-server
npm install

# （可选）配置服务端接入密钥
npx wrangler secret put MSHARE_SERVER_TOKEN

# （可选）开启管理后台：先将 wrangler.jsonc 中 MSHARE_ADMIN_ENABLED 改为 "true"
npm run hash-password
npx wrangler secret put MSHARE_ADMIN_PASSWORD_HASH

# 发布 Worker、静态前端资源与 SQLite Durable Object 迁移
npm run deploy
```

> 建议为 Worker 绑定自定义域名并在 `workers-server/wrangler.jsonc` 中设置 `MSHARE_PUBLIC_URL`（例如 `"https://share.example.com"`），以保证 `canonical_server_origin` 稳定不变。

### 7.2 适用边界说明

1. **纯 P2P + 文本暂存场景**：Free / Paid 套餐均可稳定运行（SQLite Durable Objects 支持 Free 套餐，带 5 GB 存储；Paid 套餐单 DO 上限 10 GB）。
2. **中转转发场景**：`workers-server` 已实现 `ws_tunnel` 与 `http_stream` 中转及 `/admin` 热开关，但默认单文件上限收紧至 `50 MiB`；如需高频或 GB 级大文件中转，推荐使用 Go 版 `mshare-server` 或外部 Coturn TURN。
3. **双端同步维护**：修改 Go 服务端协议、错误码、路由或核心表时必须同步更新 `workers-server/`，详见根目录 [AGENTS.md](../AGENTS.md) 与自动化校验脚本 `workers-server/scripts/check-parity.mjs`。
