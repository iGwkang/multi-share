# multi-share 服务端部署与运维手册

`mshare-server` 为纯 Go 无 CGO 单静态二进制（内嵌纯 Go SQLite、STUN、Web 落地页与 `/admin` 管理面板），无需外部数据库，常驻内存仅数 MB。同时仓库内置协议 100% 兼容的 Cloudflare Workers 无服务器版本。

---

## 1. 一键部署与升级（推荐，1 分钟上线）

Linux（`systemd`）VPS 直接运行官方安装脚本 [deploy/install.sh](../deploy/install.sh)：

```bash
curl -fsSL https://raw.githubusercontent.com/iGwkang/multi-share/main/deploy/install.sh | sudo bash
```

脚本按向导仅需回答 3～4 个问题，自动完成：下载对应架构二进制 → 创建低权限用户 `mshare` → 生成精简 `config.yaml` →（可选）自动开启 `/admin` 并生成随机强口令 →（可选）签发/导入 TLS 证书与配置 Cloudflare 回源防火墙 → 启动 `systemd` 并自检。

### 常用快捷参数

```bash
# 1) 后续一键升级二进制（保留现有配置与数据库并自动重启）
curl -fsSL https://raw.githubusercontent.com/iGwkang/multi-share/main/deploy/install.sh | sudo bash -s -- --upgrade

# 2) 使用本地二进制（如 GitHub Actions 产物）离线/免等 Release 安装
sudo bash deploy/install.sh --binary ./mshare-server

# 3) 非交互一键部署：Cloudflare CDN（8443 端口 + 隐藏源站 + 自动签证书 + 防火墙 + 开启 /admin）
CF_Token="你的Cloudflare_DNS_Token" sudo -E bash deploy/install.sh \
  --mode cloudflare --domain share.example.com --port 8443 --admin --cert acme --cf-firewall --yes

# 4) 非交互一键部署：直连公网 443 端口，内置 ACME 自动 HTTPS（无需装 acme.sh / Nginx）
sudo bash deploy/install.sh \
  --mode direct --domain share.example.com --acme-email admin@example.com --admin --yes
```

---

## 2. 极简手动部署（3 条命令）

如果不想运行安装脚本，也可直接用二进制内置的 `init` + `autostart` 子命令完成配置与托管：

```bash
# 1. 安装二进制
sudo install -m 755 mshare-server /usr/local/bin/mshare-server

# 2. 按场景生成精简配置（可选模式：cloudflare | direct | proxy；不传 -domain 进入交互问答）
sudo /usr/local/bin/mshare-server init -mode direct -domain share.example.com -admin

# 3. 注册并立即启动 systemd 开机自启服务
sudo /usr/local/bin/mshare-server autostart enable -config /etc/multi-share/config.yaml -now
```

- 随时查看日志：`sudo journalctl -u mshare-server -f`
- 单独修改管理员口令：运行 `/usr/local/bin/mshare-server hash-password` 生成 Argon2id 哈希，替换 `/etc/multi-share/config.yaml` 中的 `admin.password_hash` 后 `sudo systemctl restart mshare-server`。

---

## 3. 三种部署模式与证书选型

Web 端 E2EE（`crypto.subtle`）、WebRTC 与安全 Cookie 均要求 HTTPS。按网络拓扑任选一种即可：

| 模式 | 适用场景 | 证书方案 | 所需端口 |
| :--- | :--- | :--- | :--- |
| **`direct`**（最简直连） | VPS 有公网 IP 且 80/443 空闲 | **内置 ACME**（`tls.mode: "acme"`，无需装 `acme.sh`） | `80/tcp`、`443/tcp`、`3478/udp` |
| **`cloudflare`**（CDN 隐藏源站） | 挂 Cloudflare 代理、443 被占用或需隐藏源站 IP | **Cloudflare Origin CA**（15 年免续期、零工具）或 **`acme.sh` DNS-01** | 任选 CF 支持的 HTTPS 端口（推荐 `8443/tcp`），**无需 80/443/3478** |
| **`proxy`**（已有反代） | 机上已有 Nginx / Caddy 统一管理 HTTPS | 由 Nginx（[nginx.conf](../deploy/reverse-proxy/nginx.conf)）或 Caddy（[Caddyfile](../deploy/reverse-proxy/Caddyfile)）终止 TLS | 本机 `127.0.0.1:8080` + 可选 `3478/udp` |

### 3.1 Cloudflare CDN 极简配置示例（仅 ~15 行）

服务端已内置 **`trusted_proxies: ["cloudflare"]`** 别名（自动展开全部 Cloudflare 官方 IPv4/IPv6 网段，且优先采信不可伪造的 `CF-Connecting-IP`）以及 **5 组公开 STUN**，手写或由 `mshare-server init -mode cloudflare` 生成的配置非常精简：

```yaml
server:
  listen: ":8443"
  public_url: "https://share.example.com:8443"
  trust_proxy_headers: true
  trusted_proxies: ["cloudflare", "127.0.0.1/32", "::1/128"]
  data_dir: "/var/lib/multi-share"
  db_path: "/var/lib/multi-share/mshare-server.db"
tls:
  mode: "manual"
  cert_file: "/etc/multi-share/certs/fullchain.pem"
  key_file: "/etc/multi-share/certs/privkey.pem"
stun:
  enabled: false # 关闭源站 UDP :3478，自动下发内置 5 组公开 STUN，不暴露源站 IP
admin:
  enabled: true
  password_hash: "$argon2id$v=19$m=65536,t=2,p=4$<salt>$<hash>"
```

- **Cloudflare 后台设置**：DNS 开启橙色云「已代理」，SSL/TLS 加密模式选 **完全（严格）/ Full (strict)**。
- **Cloudflare 支持代理的 HTTPS 端口**：`443`、`2053`、`2083`、`2087`、`2096`、`8443`（推荐 `8443`）。
- **源站证书二选一**：
  - **Cloudflare Origin CA（最省心）**：在 CF 后台 `SSL/TLS -> 源服务器` 创建 15 年证书并粘贴到 `fullchain.pem` / `privkey.pem`（无需安装任何外部工具）。
  - **`acme.sh` DNS-01（通用可信）**：`deploy/install.sh` 可自动检测/安装 `acme.sh` 并绑定续期重载钩子；手动安装时 `mshare-server` 不会自动调用 `acme.sh`。
- **防止外网直连暴露源站**：在 `deploy/install.sh` 中启用 `--cf-firewall`，自动仅对业务端口（如 `8443/tcp`）放行回环与 Cloudflare 官方回源段，不影响 SSH 或机上其他服务。

---

## 4. Docker 与 Docker Compose 部署

```bash
cd deploy
docker compose up -d --build
```

常用环境变量（完整列表见 [architecture.md](architecture.md) 第 7 节）：
- `MSHARE_PUBLIC_URL`：公网访问地址（含非默认端口）。
- `MSHARE_TRUST_PROXY_HEADERS` / `MSHARE_TRUSTED_PROXIES`：反代或 CDN 场景设为 `"true"` 与 `"cloudflare,127.0.0.1/32,::1/128"`。
- `MSHARE_STUN_ENABLED`：置于 CDN 后不希望暴露源站 IP 时设为 `"false"`。
- `MSHARE_ICE_SERVERS_JSON`：JSON 格式覆盖默认公开 STUN 或追加外部 TURN。
- `MSHARE_RELAY_ENABLED`：设为 `"true"` 开启中转（默认 `"false"`）。
- `MSHARE_ADMIN_ENABLED` + `MSHARE_ADMIN_PASSWORD`：开启 `/admin` 管理后台。

---

## 5. STUN 穿透与外部 Coturn TURN 集成

Go 服务端与 `workers-server` **默认均已内置 5 组公开 STUN**（`stun.cloudflare.com:3478`、`stun.chat.bilibili.com:3478`、`stun.l.google.com:19302`、`stun1.l.google.com:19302`、`global.stun.twilio.com:3478`），并由服务端实时下发给桌面/移动端/CLI/Web 全端客户端（修改服务端配置后客户端重连即生效，**无需升级客户端**）。

- 省略 `stun.external_ice_servers` 即自动生效；纯内网部署如需禁用外部 STUN，显式写 `external_ice_servers: []`。
- 若双方均处于严格对称型 NAT 需额外接入 Coturn TURN，在 `config.yaml` 中配置 `external_ice_servers`（显式配置会替换默认列表，建议一并保留公开 STUN）：

```yaml
stun:
  enabled: true
  listen: ":3478"
  external_ice_servers:
    - urls: ["stun:stun.cloudflare.com:3478"]
    - urls: ["stun:stun.chat.bilibili.com:3478"]
    - urls: ["stun:stun.l.google.com:19302"]
    - urls: ["turn:turn.example.com:3478?transport=udp", "turn:turn.example.com:3478?transport=tcp"]
      username: "mshare"
      credential: "请替换为强口令"
```

---

## 6. 中转热开关、备份与升级

- **免重启开启中转**：遇到 `ERR_P2P_FAILED_RELAY_DISABLED`（双方 P2P 失败且服务端默认关闭转发）时，登录 `https://<server>/admin` 切换「服务端中转转发（热开关）」并保存即可即时生效并广播所有在线客户端，无需重启。
- **SQLite WAL 在线安全备份**（切勿运行中直接 `cp` 忽略 `-wal`）：
  ```bash
  sqlite3 /var/lib/multi-share/mshare-server.db ".backup '/backup/mshare-server-$(date +%F).db'"
  ```
- **升级**：运行 `install.sh --upgrade` 或备份后替换 `/usr/local/bin/mshare-server` 并 `systemctl restart mshare-server`（Schema 迁移启动时幂等自动完成）。

---

## 7. 零 VPS 方案：Cloudflare Workers 无服务器部署

若无需自建 VPS（以 P2P 直连 + 文本暂存为主），可直接部署仓库内置的 Cloudflare Workers + SQLite Durable Objects 服务端（详见 [workers-server/README.md](../workers-server/README.md)）：

```bash
cd workers-server
npm install
# （可选）配置接入密钥或管理后台密码哈希：npm run hash-password && npx wrangler secret put MSHARE_ADMIN_PASSWORD_HASH
npm run deploy
```

> Free / Paid 套餐均可运行，默认已内置同一套 5 组公开 STUN；如需高频 GB 级大文件中转，请使用 Go 版 `mshare-server` 或外部 Coturn TURN。
