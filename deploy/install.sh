#!/usr/bin/env bash
# multi-share 服务端一键部署与升级脚本（Linux / systemd）
# 用法示例：
#   交互式安装：curl -fsSL https://raw.githubusercontent.com/iGwkang/multi-share/main/deploy/install.sh | sudo bash
#   仅升级二进制：curl -fsSL https://raw.githubusercontent.com/iGwkang/multi-share/main/deploy/install.sh | sudo bash -s -- --upgrade
#   本地产物安装：sudo bash deploy/install.sh --binary ./mshare-server
set -euo pipefail

REPO="${MSHARE_REPO:-iGwkang/multi-share}"
VERSION="${MSHARE_VERSION:-latest}"
LOCAL_BINARY=""
UPGRADE_ONLY=0
NON_INTERACTIVE=0
FORCE_CONFIG=0

MODE=""
DOMAIN=""
PORT=""
ACME_EMAIL=""
ADMIN_ENABLE=""
ADMIN_PASSWORD=""
RELAY_ENABLE="false"
CERT_METHOD=""
CF_TOKEN="${CF_Token:-}"
CF_FIREWALL=""

BIN_PATH="/usr/local/bin/mshare-server"
CFG_DIR="/etc/multi-share"
CERT_DIR="/etc/multi-share/certs"
CFG_PATH="/etc/multi-share/config.yaml"
DATA_DIR="/var/lib/multi-share"
SERVICE_USER="mshare"

info()  { printf '\033[1;34m[INFO]\033[0m %s\n' "$*"; }
ok()    { printf '\033[1;32m[ OK ]\033[0m %s\n' "$*"; }
warn()  { printf '\033[1;33m[WARN]\033[0m %s\n' "$*"; }
die()   { printf '\033[1;31m[ERR ]\033[0m %s\n' "$*" >&2; exit 1; }

usage() {
  cat <<'EOF'
multi-share 服务端一键部署与升级脚本

常用参数：
  --upgrade                 仅更新 /usr/local/bin/mshare-server 并重启服务（保留配置与数据库）
  --binary <路径>           使用本地已有 mshare-server 二进制，不从 GitHub Release 下载
  --version <版本>          指定 Release 标签（如 v1.0.0），默认 latest
  --repo <owner/repo>       自定义 GitHub 仓库（默认 iGwkang/multi-share）
  --mode <模式>             部署模式：cloudflare | direct | proxy
  --domain <域名>           公网域名（如 share.example.com）
  --port <端口>             监听端口（cloudflare 默认 8443，direct 默认 443，proxy 默认 8080）
  --acme-email <邮箱>       direct 模式 Let's Encrypt 联系邮箱（可选）
  --admin                   启用 /admin 管理后台（未传 --admin-password 时自动生成 20 位随机口令）
  --no-admin                关闭 /admin 管理后台
  --admin-password <口令>   自定义管理后台口令（传入时自动启用 /admin）
  --relay                   默认开启服务端中转转发
  --cert <方式>             cloudflare 模式证书方式：acme | origin-ca | existing | manual
  --cf-token <Token>        acme.sh DNS-01 使用的 Cloudflare API Token
  --cf-firewall             cloudflare 模式配置防火墙仅放行 Cloudflare 回源访问业务端口
  --no-cf-firewall          跳过 Cloudflare 回源防火墙配置
  --force                   覆盖已存在的 /etc/multi-share/config.yaml
  --yes                     非交互模式（缺少必填项时报错退出）
  -h, --help                显示本帮助
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --upgrade)        UPGRADE_ONLY=1; shift ;;
    --binary)         LOCAL_BINARY="${2:-}"; shift 2 ;;
    --version)        VERSION="${2:-}"; shift 2 ;;
    --repo)           REPO="${2:-}"; shift 2 ;;
    --mode)           MODE="${2:-}"; shift 2 ;;
    --domain)         DOMAIN="${2:-}"; shift 2 ;;
    --port)           PORT="${2:-}"; shift 2 ;;
    --acme-email)     ACME_EMAIL="${2:-}"; shift 2 ;;
    --admin)          ADMIN_ENABLE="true"; shift ;;
    --no-admin)       ADMIN_ENABLE="false"; shift ;;
    --admin-password) ADMIN_PASSWORD="${2:-}"; ADMIN_ENABLE="true"; shift 2 ;;
    --relay)          RELAY_ENABLE="true"; shift ;;
    --cert)           CERT_METHOD="${2:-}"; shift 2 ;;
    --cf-token)       CF_TOKEN="${2:-}"; shift 2 ;;
    --cf-firewall)    CF_FIREWALL="true"; shift ;;
    --no-cf-firewall) CF_FIREWALL="false"; shift ;;
    --force)          FORCE_CONFIG=1; shift ;;
    --yes)            NON_INTERACTIVE=1; shift ;;
    -h|--help)        usage; exit 0 ;;
    *)                die "未知参数: $1（使用 --help 查看说明）" ;;
  esac
done

[[ "${EUID}" -eq 0 ]] || die "请使用 root 或 sudo 运行本脚本"
[[ "$(uname -s)" == "Linux" ]] || die "本脚本仅支持 Linux（systemd）服务端部署"
command -v systemctl >/dev/null 2>&1 || die "未检测到 systemd，请参考 docs/deployment.md 手动运行或使用 Docker 部署"

can_tty() {
  [[ "${NON_INTERACTIVE}" -eq 0 ]] && [[ -r /dev/tty ]]
}

ask() {
  local prompt="$1" def="${2:-}" ans=""
  if ! can_tty; then
    printf '%s' "$def"
    return 0
  fi
  if [[ -n "$def" ]]; then
    printf '%s [%s]: ' "$prompt" "$def" >/dev/tty
  else
    printf '%s: ' "$prompt" >/dev/tty
  fi
  IFS= read -r ans </dev/tty || true
  if [[ -z "$ans" ]]; then
    printf '%s' "$def"
  else
    printf '%s' "$ans"
  fi
}

ask_yn() {
  local prompt="$1" def="${2:-y}" ans=""
  local hint="Y/n"
  [[ "$def" == "n" ]] && hint="y/N"
  ans="$(ask "${prompt} (${hint})" "$def")"
  case "${ans,,}" in
    y|yes|1|true) return 0 ;;
    *)            return 1 ;;
  esac
}

detect_arch() {
  case "$(uname -m)" in
    x86_64|amd64)  echo "amd64" ;;
    aarch64|arm64) echo "arm64" ;;
    *)             die "不支持的 CPU 架构: $(uname -m)" ;;
  esac
}

install_binary() {
  local tmpdir
  tmpdir="$(mktemp -d)"
  trap 'rm -rf "$tmpdir"' RETURN

  if [[ -n "${LOCAL_BINARY}" ]]; then
    [[ -f "${LOCAL_BINARY}" ]] || die "指定的本地二进制不存在: ${LOCAL_BINARY}"
    info "使用本地二进制安装: ${LOCAL_BINARY}"
    cp -f "${LOCAL_BINARY}" "${tmpdir}/mshare-server"
  else
    command -v curl >/dev/null 2>&1 || die "未找到 curl，请先安装 curl 或使用 --binary 指定本地二进制"
    command -v tar >/dev/null 2>&1 || die "未找到 tar，请先安装 tar"
    local arch url
    arch="$(detect_arch)"
    if [[ "${VERSION}" == "latest" ]]; then
      url="https://github.com/${REPO}/releases/latest/download/multi-share-linux-${arch}.tar.gz"
    else
      url="https://github.com/${REPO}/releases/download/${VERSION}/multi-share-linux-${arch}.tar.gz"
    fi
    info "正在下载 mshare-server (${arch}, ${VERSION})..."
    curl -fL --retry 3 --connect-timeout 15 -o "${tmpdir}/pkg.tar.gz" "${url}" \
      || die "下载失败（请检查网络、版本号或改用 --binary ./mshare-server）：${url}"
    tar -xzf "${tmpdir}/pkg.tar.gz" -C "${tmpdir}"
    local found
    found="$(find "${tmpdir}" -type f -name mshare-server | head -n 1)"
    [[ -n "${found}" ]] || die "压缩包中未找到 mshare-server 二进制"
    cp -f "${found}" "${tmpdir}/mshare-server"
  fi

  chmod 755 "${tmpdir}/mshare-server"
  mv -f "${tmpdir}/mshare-server" "${BIN_PATH}"
  chown root:root "${BIN_PATH}"
  ok "已安装二进制到 ${BIN_PATH}"
}

ensure_user_and_dirs() {
  id -u "${SERVICE_USER}" >/dev/null 2>&1 \
    || useradd --system --home-dir "${DATA_DIR}" --shell /usr/sbin/nologin "${SERVICE_USER}"
  mkdir -p "${CFG_DIR}" "${CERT_DIR}" "${DATA_DIR}"
  chown root:"${SERVICE_USER}" "${CFG_DIR}" "${CERT_DIR}"
  chmod 750 "${CFG_DIR}" "${CERT_DIR}"
  chown "${SERVICE_USER}":"${SERVICE_USER}" "${DATA_DIR}"
  chmod 750 "${DATA_DIR}"
}

setup_cloudflare_cert() {
  local domain="$1"
  local fullchain="${CERT_DIR}/fullchain.pem"
  local privkey="${CERT_DIR}/privkey.pem"

  if [[ -z "${CERT_METHOD}" ]]; then
    if [[ -s "${fullchain}" && -s "${privkey}" ]]; then
      if ask_yn "检测到已有证书 (${fullchain})，直接复用？" "y"; then
        CERT_METHOD="existing"
      fi
    fi
  fi

  if [[ -z "${CERT_METHOD}" ]]; then
    if can_tty; then
      printf '\n请选择源站 TLS 证书方案（Cloudflare Full Strict 模式需要源站证书）：\n' >/dev/tty
      printf '  1) 使用 acme.sh + Cloudflare DNS-01 自动签发与续期（通用可信，无需 80/443）\n' >/dev/tty
      printf '  2) 粘贴 Cloudflare Origin CA 源站证书（后台一键生成，15 年免续期，零额外工具）\n' >/dev/tty
      printf '  3) 稍后手动放入证书文件\n' >/dev/tty
      local c
      c="$(ask "证书方案 (1/2/3)" "1")"
      case "$c" in
        1|acme)              CERT_METHOD="acme" ;;
        2|origin-ca|origin)  CERT_METHOD="origin-ca" ;;
        3|manual)            CERT_METHOD="manual" ;;
        *)                   die "无效的证书方案: $c" ;;
      esac
    else
      if [[ -s "${fullchain}" && -s "${privkey}" ]]; then
        CERT_METHOD="existing"
      elif [[ -n "${CF_TOKEN}" ]]; then
        CERT_METHOD="acme"
      else
        CERT_METHOD="manual"
      fi
    fi
  fi

  case "${CERT_METHOD}" in
    existing)
      [[ -s "${fullchain}" && -s "${privkey}" ]] || die "未找到既有证书文件: ${fullchain}"
      chown root:"${SERVICE_USER}" "${fullchain}" "${privkey}"
      chmod 644 "${fullchain}"
      chmod 640 "${privkey}"
      ok "已复用既有证书并校对权限"
      return 0
      ;;
    acme)
      local acme_bin="/root/.acme.sh/acme.sh"
      if [[ ! -x "${acme_bin}" ]]; then
        info "未检测到 acme.sh，正在自动安装..."
        local reg_email="${ACME_EMAIL:-admin@${domain}}"
        curl -fsSL https://get.acme.sh | sh -s "email=${reg_email}"
      fi
      # 若已有保存的 Cloudflare API 凭据则直接复用，否则提示输入 CF_Token
      if [[ -z "${CF_TOKEN}" ]] && ! grep -qE '^SAVED_CF_(Token|Key)=' /root/.acme.sh/account.conf 2>/dev/null; then
        CF_TOKEN="$(ask "请输入具有 Zone:DNS:Edit 权限的 Cloudflare API Token (CF_Token)" "")"
        [[ -n "${CF_TOKEN}" ]] || die "未提供 Cloudflare API Token，无法执行 DNS-01 签发"
      fi
      if [[ -n "${CF_TOKEN}" ]]; then
        export CF_Token="${CF_TOKEN}"
      fi
      info "正在通过 acme.sh (dns_cf) 签发 ${domain} EC-384 证书..."
      "${acme_bin}" --set-default-ca --server letsencrypt >/dev/null 2>&1 || true
      "${acme_bin}" --issue --dns dns_cf -d "${domain}" --keylength ec-384 --dnssleep 20
      "${acme_bin}" --install-cert -d "${domain}" --ecc \
        --fullchain-file "${fullchain}" \
        --key-file "${privkey}" \
        --reloadcmd "chown root:${SERVICE_USER} ${fullchain} ${privkey} && chmod 644 ${fullchain} && chmod 640 ${privkey} && (systemctl is-active --quiet mshare-server && systemctl restart mshare-server || true)"
      ok "已签发并安装自动续期证书: ${fullchain}"
      return 0
      ;;
    origin-ca)
      can_tty || die "--cert origin-ca 需要在交互终端中粘贴证书，或先手动放入 ${CERT_DIR} 后使用 --cert existing"
      printf '\n请粘贴 Cloudflare Origin CA 证书内容（以 -----END CERTIFICATE----- 结束）：\n' >/dev/tty
      local line buf=""
      while IFS= read -r line </dev/tty; do
        buf+="${line}"$'\n'
        [[ "${line}" == *"-----END CERTIFICATE-----"* ]] && break
      done
      [[ "${buf}" == *"BEGIN CERTIFICATE"* ]] || die "未检测到合法的 PEM 证书内容"
      printf '%s' "${buf}" > "${fullchain}"

      printf '\n请粘贴对应私钥内容（以 -----END ... PRIVATE KEY----- 结束）：\n' >/dev/tty
      buf=""
      while IFS= read -r line </dev/tty; do
        buf+="${line}"$'\n'
        [[ "${line}" == *"-----END "*"PRIVATE KEY-----"* ]] && break
      done
      [[ "${buf}" == *"PRIVATE KEY"* ]] || die "未检测到合法的 PEM 私钥内容"
      printf '%s' "${buf}" > "${privkey}"

      chown root:"${SERVICE_USER}" "${fullchain}" "${privkey}"
      chmod 644 "${fullchain}"
      chmod 640 "${privkey}"
      ok "已写入 Cloudflare Origin CA 证书与私钥"
      return 0
      ;;
    manual)
      warn "已跳过证书配置；启动服务前请将证书与私钥放入:"
      warn "  ${fullchain} (chmod 644)"
      warn "  ${privkey} (chown root:${SERVICE_USER}, chmod 640)"
      return 1
      ;;
    *)
      die "不支持的 --cert 参数: ${CERT_METHOD}"
      ;;
  esac
}

install_cf_firewall() {
  local port="$1"
  if ! command -v iptables >/dev/null 2>&1; then
    warn "系统未安装 iptables，跳过 Cloudflare 回源防火墙配置"
    return 0
  fi

  local fw_script="/usr/local/sbin/mshare-cf-firewall.sh"
  local fw_unit="/etc/systemd/system/mshare-cf-firewall.service"

  cat > "${fw_script}" <<EOF
#!/usr/bin/env bash
set -euo pipefail

PORT=${port}
CHAIN="MSHARE_CF_${port}"

FALLBACK_V4=(
  173.245.48.0/20 103.21.244.0/22 103.22.200.0/22 103.31.4.0/22
  141.101.64.0/18 108.162.192.0/18 190.93.240.0/20 188.114.96.0/20
  197.234.240.0/22 198.41.128.0/17 162.158.0.0/15 104.16.0.0/13
  104.24.0.0/14 172.64.0.0/13 131.0.72.0/22
)
FALLBACK_V6=(
  2400:cb00::/32 2606:4700::/32 2803:f800::/32 2405:b500::/32
  2405:8100::/32 2a06:98c0::/29 2c0f:f248::/32
)

load_cidrs() {
  local url="\$1"; shift
  local fetched=""
  if command -v curl >/dev/null 2>&1; then
    fetched="\$(curl -fsSL --max-time 8 "\$url" 2>/dev/null | grep -E '^[0-9a-fA-F:.]+/[0-9]+$' || true)"
  fi
  if [[ -n "\$fetched" ]]; then
    printf '%s\n' "\$fetched"
  else
    printf '%s\n' "\$@"
  fi
}

remove_rules() {
  while iptables -C INPUT -p tcp --dport "\$PORT" -j "\$CHAIN" 2>/dev/null; do
    iptables -D INPUT -p tcp --dport "\$PORT" -j "\$CHAIN"
  done
  iptables -F "\$CHAIN" 2>/dev/null || true
  iptables -X "\$CHAIN" 2>/dev/null || true

  if command -v ip6tables >/dev/null 2>&1; then
    while ip6tables -C INPUT -p tcp --dport "\$PORT" -j "\$CHAIN" 2>/dev/null; do
      ip6tables -D INPUT -p tcp --dport "\$PORT" -j "\$CHAIN"
    done
    ip6tables -F "\$CHAIN" 2>/dev/null || true
    ip6tables -X "\$CHAIN" 2>/dev/null || true
  fi
}

apply_rules() {
  remove_rules

  iptables -N "\$CHAIN"
  iptables -A "\$CHAIN" -i lo -j ACCEPT
  iptables -A "\$CHAIN" -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT
  while IFS= read -r cidr; do
    [[ -n "\$cidr" ]] && iptables -A "\$CHAIN" -s "\$cidr" -j ACCEPT
  done < <(load_cidrs "https://www.cloudflare.com/ips-v4" "\${FALLBACK_V4[@]}")
  iptables -A "\$CHAIN" -j DROP
  iptables -I INPUT 1 -p tcp --dport "\$PORT" -j "\$CHAIN"

  if command -v ip6tables >/dev/null 2>&1; then
    ip6tables -N "\$CHAIN"
    ip6tables -A "\$CHAIN" -i lo -j ACCEPT
    ip6tables -A "\$CHAIN" -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT
    while IFS= read -r cidr; do
      [[ -n "\$cidr" ]] && ip6tables -A "\$CHAIN" -s "\$cidr" -j ACCEPT
    done < <(load_cidrs "https://www.cloudflare.com/ips-v6" "\${FALLBACK_V6[@]}")
    ip6tables -A "\$CHAIN" -j DROP
    ip6tables -I INPUT 1 -p tcp --dport "\$PORT" -j "\$CHAIN"
  fi
}

case "\${1:-start}" in
  start|reload) apply_rules ;;
  stop)         remove_rules ;;
  *) echo "Usage: \$0 {start|stop|reload}" >&2; exit 2 ;;
esac
EOF

  chmod 750 "${fw_script}"

  cat > "${fw_unit}" <<'EOF'
[Unit]
Description=Restrict mshare-server port to Cloudflare IPs only
After=network-online.target
Before=mshare-server.service

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/usr/local/sbin/mshare-cf-firewall.sh start
ExecReload=/usr/local/sbin/mshare-cf-firewall.sh reload
ExecStop=/usr/local/sbin/mshare-cf-firewall.sh stop

[Install]
WantedBy=multi-user.target
EOF

  chmod 644 "${fw_unit}"
  systemctl daemon-reload
  systemctl enable --now mshare-cf-firewall.service
  ok "已启用 Cloudflare 回源白名单防火墙（仅限制 ${port}/tcp，不影响其他端口）"
}

install_systemd_service() {
  local need_low_port="$1"
  local cap_line=""
  if [[ "${need_low_port}" == "1" ]]; then
    cap_line="AmbientCapabilities=CAP_NET_BIND_SERVICE"$'\n'"CapabilityBoundingSet=CAP_NET_BIND_SERVICE"
  fi

  cat > /etc/systemd/system/mshare-server.service <<EOF
[Unit]
Description=multi-share 自部署服务端
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=${SERVICE_USER}
Group=${SERVICE_USER}
WorkingDirectory=${DATA_DIR}
ExecStart=${BIN_PATH} -config ${CFG_PATH}
Restart=on-failure
RestartSec=3
NoNewPrivileges=true
ProtectSystem=strict
ReadWritePaths=${DATA_DIR}
${cap_line}

[Install]
WantedBy=multi-user.target
EOF
  chmod 644 /etc/systemd/system/mshare-server.service
  systemctl daemon-reload
}

# === 主流程 ===

info "=== multi-share 服务端一键部署 / 升级 ==="
install_binary

# 仅升级模式，或检测到已有配置且用户选择仅升级
if [[ "${UPGRADE_ONLY}" -eq 1 ]]; then
  systemctl daemon-reload
  systemctl restart mshare-server
  sleep 1
  systemctl is-active --quiet mshare-server || die "服务重启失败，请执行 journalctl -u mshare-server -n 30 排查"
  ok "升级完成，mshare-server 已正常运行"
  exit 0
fi

if [[ -f "${CFG_PATH}" && "${FORCE_CONFIG}" -eq 0 ]]; then
  if can_tty && ask_yn "检测到已有配置 ${CFG_PATH}，是否仅升级二进制并重启（保留现有配置）？" "y"; then
    systemctl restart mshare-server
    sleep 1
    systemctl is-active --quiet mshare-server || die "服务重启失败，请执行 journalctl -u mshare-server -n 30 排查"
    ok "升级完成，已保留现有配置并重启服务"
    exit 0
  fi
  FORCE_CONFIG=1
fi

ensure_user_and_dirs

# 1. 收集最少必要参数
if [[ -z "${MODE}" ]]; then
  if can_tty; then
    printf '\n请选择部署模式：\n' >/dev/tty
    printf '  1) cloudflare — 挂 Cloudflare CDN 代理 + 非 443 端口（默认 8443）+ 隐藏源站 IP（推荐）\n' >/dev/tty
    printf '  2) direct     — 直连公网 443 端口，内置 ACME 自动签发与续期 HTTPS 证书\n' >/dev/tty
    printf '  3) proxy      — 已有本机 Nginx / Caddy 反向代理，监听 127.0.0.1:8080\n' >/dev/tty
    m_choice="$(ask "部署模式 (1/2/3)" "1")"
    case "${m_choice,,}" in
      1|cloudflare|cf) MODE="cloudflare" ;;
      2|direct)        MODE="direct" ;;
      3|proxy)         MODE="proxy" ;;
      *)               die "无效的部署模式: ${m_choice}" ;;
    esac
  else
    MODE="cloudflare"
  fi
fi

if [[ -z "${DOMAIN}" ]]; then
  DOMAIN="$(ask "请输入公网域名（例如 share.example.com）" "")"
  [[ -n "${DOMAIN}" ]] || die "必须提供公网域名（可通过 --domain 指定）"
fi

if [[ -z "${PORT}" ]]; then
  case "${MODE}" in
    cloudflare) PORT="$(ask "请输入监听端口（CF 支持 HTTPS 端口：443/2053/2083/2087/2096/8443）" "8443")" ;;
    direct)     PORT="$(ask "请输入 HTTPS 监听端口" "443")" ;;
    proxy)      PORT="$(ask "请输入本机回环监听端口" "8080")" ;;
    *)          die "不支持的部署模式: ${MODE}" ;;
  esac
fi

if [[ "${MODE}" == "direct" && -z "${ACME_EMAIL}" ]] && can_tty; then
  ACME_EMAIL="$(ask "Let's Encrypt 联系邮箱（可留空）" "")"
fi

if [[ -z "${ADMIN_ENABLE}" ]]; then
  if can_tty && ask_yn "是否开启 /admin 管理后台（用于查看在线节点与免重启热开关转发）？" "y"; then
    ADMIN_ENABLE="true"
  else
    ADMIN_ENABLE="false"
  fi
fi

# 2. 调用 mshare-server init 生成精简配置
init_args=(
  init
  -mode "${MODE}"
  -domain "${DOMAIN}"
  -port "${PORT}"
  -output "${CFG_PATH}"
  -data-dir "${DATA_DIR}"
  -cert-file "${CERT_DIR}/fullchain.pem"
  -key-file "${CERT_DIR}/privkey.pem"
  -json
)
[[ "${FORCE_CONFIG}" -eq 1 ]] && init_args+=(-force)
[[ -n "${ACME_EMAIL}" ]] && init_args+=(-acme-email "${ACME_EMAIL}")
[[ "${ADMIN_ENABLE}" == "true" ]] && init_args+=(-admin)
[[ -n "${ADMIN_PASSWORD}" ]] && init_args+=(-admin-password "${ADMIN_PASSWORD}")
[[ "${RELAY_ENABLE}" == "true" ]] && init_args+=(-relay)

init_json="$("${BIN_PATH}" "${init_args[@]}")"
chown root:"${SERVICE_USER}" "${CFG_PATH}"
chmod 640 "${CFG_PATH}"
ok "已生成配置文件: ${CFG_PATH}"

extract_json_str() {
  local key="$1"
  printf '%s' "${init_json}" | sed -n "s/.*\"${key}\"[[:space:]]*:[[:space:]]*\"\([^\"]*\)\".*/\1/p" | head -n 1
}

PUBLIC_URL="$(extract_json_str public_url)"
GEN_ADMIN_PWD="$(extract_json_str generated_admin_password)"
# 提取规范化域名（去掉可能携带的 scheme / port）
CLEAN_DOMAIN="$(printf '%s' "${PUBLIC_URL}" | sed -E 's#^https?://##; s#:[0-9]+$##')"

# 3. 证书与防火墙（仅 cloudflare 模式）
READY_TO_START=1
if [[ "${MODE}" == "cloudflare" ]]; then
  if ! setup_cloudflare_cert "${CLEAN_DOMAIN}"; then
    READY_TO_START=0
  fi
  if [[ -z "${CF_FIREWALL}" ]]; then
    if can_tty && ask_yn "是否配置防火墙仅放行 Cloudflare 回源访问 ${PORT}/tcp（隐藏源站防止直连扫描）？" "y"; then
      CF_FIREWALL="true"
    else
      CF_FIREWALL="false"
    fi
  fi
  if [[ "${CF_FIREWALL}" == "true" ]]; then
    install_cf_firewall "${PORT}"
  fi
fi

# 4. 安装并启动 systemd 服务
NEED_LOW_PORT=0
if [[ "${PORT}" -le 1024 || "${MODE}" == "direct" ]]; then
  NEED_LOW_PORT=1
fi
install_systemd_service "${NEED_LOW_PORT}"

if [[ "${READY_TO_START}" -eq 1 ]]; then
  systemctl enable mshare-server
  systemctl restart mshare-server
  sleep 2
  if systemctl is-active --quiet mshare-server; then
    ok "mshare-server.service 已启动并设为开机自启"
  else
    journalctl -u mshare-server --no-pager -n 25 || true
    die "mshare-server 启动失败，请查看上方日志"
  fi
else
  systemctl enable mshare-server >/dev/null 2>&1 || true
  warn "已注册 systemd 服务但暂未启动，放置证书后请执行: systemctl start mshare-server"
fi

# 5. 自检并输出汇总
if [[ "${READY_TO_START}" -eq 1 ]] && command -v curl >/dev/null 2>&1; then
  if [[ "${MODE}" == "proxy" ]]; then
    curl -fsS --max-time 5 "http://127.0.0.1:${PORT}/api/v1/public/info" >/dev/null \
      && ok "本机健康检查通过 (http://127.0.0.1:${PORT}/api/v1/public/info)" \
      || warn "本机健康检查未返回 200，请检查服务日志"
  else
    if curl -fsS --max-time 8 "${PUBLIC_URL}/api/v1/public/info" >/dev/null 2>&1; then
      ok "公网 HTTPS 自检通过 (${PUBLIC_URL}/api/v1/public/info)"
    else
      warn "公网自检暂未连通（若 DNS / Cloudflare 代理或首次 ACME 证书刚配置，可稍等数秒重试）"
    fi
  fi
fi

printf '\n========================================================\n'
printf '  multi-share 服务端部署完成\n'
printf '========================================================\n'
printf '  部署模式:       %s\n' "${MODE}"
printf '  客户端接入地址: %s\n' "${PUBLIC_URL}"
if [[ "${ADMIN_ENABLE}" == "true" ]]; then
  printf '  管理后台地址:   %s/admin\n' "${PUBLIC_URL}"
  if [[ -n "${GEN_ADMIN_PWD}" ]]; then
    printf '  管理员口令:     %s  (请妥善保存)\n' "${GEN_ADMIN_PWD}"
  fi
fi
printf '  配置文件:       %s\n' "${CFG_PATH}"
printf '  数据目录:       %s\n' "${DATA_DIR}"
printf '  查看日志:       journalctl -u mshare-server -f\n'
printf '  后续一键升级:   curl -fsSL https://raw.githubusercontent.com/%s/main/deploy/install.sh | sudo bash -s -- --upgrade\n' "${REPO}"
printf '========================================================\n'
