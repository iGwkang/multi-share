package main

import (
	"bufio"
	"crypto/rand"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/big"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/iGwkang/multi-share/internal/crypto"
)

type initOptions struct {
	Mode          string // direct | cloudflare | proxy
	Domain        string
	Port          int
	Output        string
	DataDir       string
	CertFile      string
	KeyFile       string
	ACMEEmail     string
	AdminEnabled  bool
	AdminPassword string
	RelayEnabled  bool
	KeepSTUN      bool
	Force         bool
	AsJSON        bool
}

type initResult struct {
	Mode                   string `json:"mode"`
	ConfigPath             string `json:"config_path"`
	PublicURL              string `json:"public_url"`
	Listen                 string `json:"listen"`
	TLSMode                string `json:"tls_mode"`
	STUNEnabled            bool   `json:"stun_enabled"`
	AdminEnabled           bool   `json:"admin_enabled"`
	GeneratedAdminPassword string `json:"generated_admin_password,omitempty"`
}

func isCloudflareHTTPSPort(port int) bool {
	switch port {
	case 443, 2053, 2083, 2087, 2096, 8443:
		return true
	default:
		return false
	}
}

func normalizeInitDomain(raw string) (string, int, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", 0, fmt.Errorf("必须提供域名（例如 share.example.com）")
	}
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil || u.Hostname() == "" {
			return "", 0, fmt.Errorf("无效的域名或 URL: %q", raw)
		}
		var p int
		if ps := u.Port(); ps != "" {
			if n, err := strconv.Atoi(ps); err == nil && n > 0 && n <= 65535 {
				p = n
			}
		}
		return strings.ToLower(u.Hostname()), p, nil
	}
	s = strings.TrimSuffix(s, "/")
	if host, ps, ok := strings.Cut(s, ":"); ok && !strings.Contains(ps, ":") {
		n, err := strconv.Atoi(ps)
		if err != nil || n <= 0 || n > 65535 {
			return "", 0, fmt.Errorf("无效端口: %q", ps)
		}
		host = strings.TrimSpace(host)
		if host == "" {
			return "", 0, fmt.Errorf("无效的域名: %q", raw)
		}
		return strings.ToLower(host), n, nil
	}
	return strings.ToLower(s), 0, nil
}

func generateStrongPassword(length int) (string, error) {
	const alphabet = "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	max := big.NewInt(int64(len(alphabet)))
	var b strings.Builder
	b.Grow(length)
	for i := 0; i < length; i++ {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		b.WriteByte(alphabet[n.Int64()])
	}
	return b.String(), nil
}

func runInitSubcommand(args []string, in io.Reader, out io.Writer) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var opts initOptions
	fs.StringVar(&opts.Mode, "mode", "cloudflare", "部署模式：cloudflare | direct | proxy")
	fs.StringVar(&opts.Domain, "domain", "", "公网域名（例如 share.example.com）")
	fs.IntVar(&opts.Port, "port", 0, "监听端口（0 表示按模式选默认：cloudflare=8443, direct=443, proxy=8080）")
	fs.StringVar(&opts.Output, "output", "/etc/multi-share/config.yaml", "输出配置文件路径（传 - 输出到标准输出）")
	fs.StringVar(&opts.DataDir, "data-dir", "/var/lib/multi-share", "数据目录路径")
	fs.StringVar(&opts.CertFile, "cert-file", "/etc/multi-share/certs/fullchain.pem", "manual 模式证书路径")
	fs.StringVar(&opts.KeyFile, "key-file", "/etc/multi-share/certs/privkey.pem", "manual 模式私钥路径")
	fs.StringVar(&opts.ACMEEmail, "acme-email", "", "direct 模式 ACME 通知邮箱（可选）")
	fs.BoolVar(&opts.AdminEnabled, "admin", false, "启用 /admin 管理后台（未指定 -admin-password 时自动生成随机强口令）")
	fs.StringVar(&opts.AdminPassword, "admin-password", "", "自定义管理后台口令（填写时自动启用 /admin）")
	fs.BoolVar(&opts.RelayEnabled, "relay", false, "默认开启服务端中转转发")
	fs.BoolVar(&opts.KeepSTUN, "keep-stun", false, "cloudflare 模式下仍保留内置 UDP :3478 STUN（默认关闭以防暴露源站 IP）")
	fs.BoolVar(&opts.Force, "force", false, "目标配置文件已存在时允许覆盖")
	fs.BoolVar(&opts.AsJSON, "json", false, "以 JSON 格式输出生成摘要")

	if err := fs.Parse(args); err != nil {
		return err
	}

	// 仅在未提供 -domain 且标准输入可读时进入轻量交互问答
	if strings.TrimSpace(opts.Domain) == "" && in != nil {
		if err := promptInitOptions(&opts, in, out); err != nil {
			return err
		}
	}

	res, yamlText, err := buildInitConfig(opts)
	if err != nil {
		return err
	}

	if opts.Output == "-" {
		_, err = io.WriteString(out, yamlText)
		return err
	}

	if !opts.Force {
		if _, statErr := os.Stat(opts.Output); statErr == nil {
			return fmt.Errorf("配置文件已存在: %s（如需覆盖请追加 -force）", opts.Output)
		}
	}
	if err := os.MkdirAll(filepath.Dir(opts.Output), 0o755); err != nil {
		return fmt.Errorf("创建配置目录失败: %w", err)
	}
	if err := os.WriteFile(opts.Output, []byte(yamlText), 0o640); err != nil {
		return fmt.Errorf("写入配置文件失败: %w", err)
	}

	if opts.AsJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(res)
	}

	fmt.Fprintf(out, "已生成服务端配置: %s\n", res.ConfigPath)
	fmt.Fprintf(out, "部署模式:         %s\n", res.Mode)
	fmt.Fprintf(out, "公网访问地址:     %s\n", res.PublicURL)
	fmt.Fprintf(out, "监听地址:         %s (tls=%s)\n", res.Listen, res.TLSMode)
	if res.AdminEnabled {
		fmt.Fprintf(out, "管理后台地址:     %s/admin\n", res.PublicURL)
		if res.GeneratedAdminPassword != "" {
			fmt.Fprintf(out, "随机管理员口令:   %s（请妥善保存，配置中仅存 Argon2id 哈希）\n", res.GeneratedAdminPassword)
		}
	}
	if res.Mode == "cloudflare" && !isCloudflareHTTPSPort(opts.Port) && opts.Port > 0 {
		fmt.Fprintf(out, "提示: 端口 %d 不在 Cloudflare 默认 HTTPS 代理端口列表（443/2053/2083/2087/2096/8443）内\n", opts.Port)
	}
	return nil
}

func promptInitOptions(opts *initOptions, in io.Reader, out io.Writer) error {
	r := bufio.NewReader(in)
	ask := func(label, def string) (string, error) {
		if def != "" {
			fmt.Fprintf(out, "%s [%s]: ", label, def)
		} else {
			fmt.Fprintf(out, "%s: ", label)
		}
		line, err := r.ReadString('\n')
		if err != nil && len(line) == 0 {
			return "", err
		}
		v := strings.TrimSpace(line)
		if v == "" {
			return def, nil
		}
		return v, nil
	}

	fmt.Fprintln(out, "选择部署模式：1) cloudflare（CDN 代理 + 隐藏源站）  2) direct（直连 443 自动 HTTPS）  3) proxy（已有 Nginx/Caddy 反代）")
	modeChoice, err := ask("部署模式（1/2/3）", "1")
	if err != nil {
		return err
	}
	switch strings.ToLower(modeChoice) {
	case "1", "cloudflare", "cf":
		opts.Mode = "cloudflare"
	case "2", "direct":
		opts.Mode = "direct"
	case "3", "proxy":
		opts.Mode = "proxy"
	default:
		return fmt.Errorf("无效的模式选择: %s", modeChoice)
	}

	dom, err := ask("公网域名（如 share.example.com）", "")
	if err != nil {
		return err
	}
	opts.Domain = dom

	defPort := "8443"
	if opts.Mode == "direct" {
		defPort = "443"
	} else if opts.Mode == "proxy" {
		defPort = "8080"
	}
	portStr, err := ask("监听端口", defPort)
	if err != nil {
		return err
	}
	p, err := strconv.Atoi(portStr)
	if err != nil || p <= 0 || p > 65535 {
		return fmt.Errorf("无效端口: %s", portStr)
	}
	opts.Port = p

	if opts.Mode == "direct" && opts.ACMEEmail == "" {
		email, err := ask("Let's Encrypt 联系邮箱（可留空）", "")
		if err != nil {
			return err
		}
		opts.ACMEEmail = email
	}

	adm, err := ask("是否启用 /admin 管理后台？(y/N)", "y")
	if err != nil {
		return err
	}
	if strings.EqualFold(adm, "y") || strings.EqualFold(adm, "yes") {
		opts.AdminEnabled = true
	}
	return nil
}

func buildInitConfig(opts initOptions) (*initResult, string, error) {
	mode := strings.ToLower(strings.TrimSpace(opts.Mode))
	if mode == "cf" {
		mode = "cloudflare"
	}
	switch mode {
	case "cloudflare", "direct", "proxy":
	default:
		return nil, "", fmt.Errorf("不支持的部署模式 %q（可选：cloudflare | direct | proxy）", opts.Mode)
	}

	domain, parsedPort, err := normalizeInitDomain(opts.Domain)
	if err != nil {
		return nil, "", err
	}
	port := opts.Port
	if port == 0 && parsedPort > 0 {
		port = parsedPort
	}
	if port == 0 {
		switch mode {
		case "cloudflare":
			port = 8443
		case "direct":
			port = 443
		case "proxy":
			port = 8080
		}
	}
	if port <= 0 || port > 65535 {
		return nil, "", fmt.Errorf("端口号超出有效范围 (1-65535): %d", port)
	}

	dataDir := strings.TrimSpace(opts.DataDir)
	if dataDir == "" {
		dataDir = "/var/lib/multi-share"
	}
	dbPath := strings.TrimRight(dataDir, "/") + "/mshare-server.db"

	var listen, publicURL, tlsMode string
	var trustProxy bool
	var trustedProxies []string
	var stunEnabled bool

	switch mode {
	case "cloudflare":
		listen = fmt.Sprintf(":%d", port)
		if port == 443 {
			publicURL = "https://" + domain
		} else {
			publicURL = fmt.Sprintf("https://%s:%d", domain, port)
		}
		tlsMode = "manual"
		trustProxy = true
		trustedProxies = []string{"cloudflare", "127.0.0.1/32", "::1/128"}
		stunEnabled = opts.KeepSTUN
	case "direct":
		listen = fmt.Sprintf(":%d", port)
		if port == 443 {
			publicURL = "https://" + domain
		} else {
			publicURL = fmt.Sprintf("https://%s:%d", domain, port)
		}
		tlsMode = "acme"
		trustProxy = false
		stunEnabled = true
	case "proxy":
		listen = fmt.Sprintf("127.0.0.1:%d", port)
		publicURL = "https://" + domain
		tlsMode = "off"
		trustProxy = true
		trustedProxies = []string{"127.0.0.1/32", "::1/128"}
		stunEnabled = true
	}

	adminEnabled := opts.AdminEnabled || strings.TrimSpace(opts.AdminPassword) != ""
	var adminHash, generatedPwd string
	if adminEnabled {
		pwd := opts.AdminPassword
		if pwd == "" {
			pwd, err = generateStrongPassword(20)
			if err != nil {
				return nil, "", fmt.Errorf("生成随机管理员口令失败: %w", err)
			}
			generatedPwd = pwd
		}
		adminHash, err = crypto.HashArgon2idPHC([]byte(pwd))
		if err != nil {
			return nil, "", fmt.Errorf("计算管理员口令哈希失败: %w", err)
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# multi-share 服务端配置（由 `mshare-server init -mode %s` 生成）\n", mode)
	fmt.Fprintf(&b, "# 未显式列出的字段自动使用安全默认值（含内置 5 组公开 STUN）\n\n")

	fmt.Fprintf(&b, "server:\n")
	fmt.Fprintf(&b, "  listen: %q\n", listen)
	fmt.Fprintf(&b, "  public_url: %q\n", publicURL)
	fmt.Fprintf(&b, "  trust_proxy_headers: %t\n", trustProxy)
	if len(trustedProxies) > 0 {
		quoted := make([]string, len(trustedProxies))
		for i, p := range trustedProxies {
			quoted[i] = strconv.Quote(p)
		}
		fmt.Fprintf(&b, "  trusted_proxies: [%s]\n", strings.Join(quoted, ", "))
	} else {
		fmt.Fprintf(&b, "  trusted_proxies: []\n")
	}
	fmt.Fprintf(&b, "  data_dir: %q\n", dataDir)
	fmt.Fprintf(&b, "  db_path: %q\n\n", dbPath)

	fmt.Fprintf(&b, "tls:\n")
	fmt.Fprintf(&b, "  mode: %q\n", tlsMode)
	switch tlsMode {
	case "manual":
		fmt.Fprintf(&b, "  cert_file: %q\n", opts.CertFile)
		fmt.Fprintf(&b, "  key_file: %q\n\n", opts.KeyFile)
	case "acme":
		fmt.Fprintf(&b, "  acme_email: %q\n", opts.ACMEEmail)
		fmt.Fprintf(&b, "  acme_domains: [%q]\n\n", domain)
	default:
		fmt.Fprintf(&b, "\n")
	}

	fmt.Fprintf(&b, "relay:\n")
	fmt.Fprintf(&b, "  enabled: %t\n\n", opts.RelayEnabled)

	fmt.Fprintf(&b, "stun:\n")
	if !stunEnabled {
		fmt.Fprintf(&b, "  # 关闭内置 UDP STUN 以避免暴露源站公网 IP，自动下发默认内置 5 组公开 STUN\n")
	}
	fmt.Fprintf(&b, "  enabled: %t\n", stunEnabled)
	if stunEnabled {
		fmt.Fprintf(&b, "  listen: \":3478\"\n")
	}
	fmt.Fprintf(&b, "  public_host: \"\"\n\n")

	fmt.Fprintf(&b, "admin:\n")
	fmt.Fprintf(&b, "  enabled: %t\n", adminEnabled)
	if adminEnabled {
		fmt.Fprintf(&b, "  password_hash: %q\n", adminHash)
	} else {
		fmt.Fprintf(&b, "  password_hash: \"\"\n")
	}
	fmt.Fprintf(&b, "  session_ttl: \"12h\"\n")

	res := &initResult{
		Mode:                   mode,
		ConfigPath:             opts.Output,
		PublicURL:              publicURL,
		Listen:                 listen,
		TLSMode:                tlsMode,
		STUNEnabled:            stunEnabled,
		AdminEnabled:           adminEnabled,
		GeneratedAdminPassword: generatedPwd,
	}
	return res, b.String(), nil
}
