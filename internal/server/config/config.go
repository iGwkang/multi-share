package config

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/iGwkang/multi-share/internal/crypto"
	"github.com/iGwkang/multi-share/pkg/protocol"
	"gopkg.in/yaml.v3"
)

// Config 为 mshare-server 的完整运行时配置。
type Config struct {
	mu sync.RWMutex `yaml:"-"`

	Server    ServerConfig    `yaml:"server"`
	TLS       TLSConfig       `yaml:"tls"`
	Auth      AuthConfig      `yaml:"auth"`
	Domain    DomainConfig    `yaml:"domain"`
	Share     ShareConfig     `yaml:"share"`
	TextCache TextCacheConfig `yaml:"text_cache"`
	Relay     RelayConfig     `yaml:"relay"`
	STUN      STUNConfig      `yaml:"stun"`
	Admin     AdminConfig     `yaml:"admin"`
	Log       LogConfig       `yaml:"log"`

	trustedNets []*net.IPNet `yaml:"-"`
}

type ServerConfig struct {
	Listen            string   `yaml:"listen"`
	PublicURL         string   `yaml:"public_url"`
	TrustProxyHeaders bool     `yaml:"trust_proxy_headers"`
	TrustedProxies    []string `yaml:"trusted_proxies"`
	DataDir           string   `yaml:"data_dir"`
	DBPath            string   `yaml:"db_path"`
	GCInterval        string   `yaml:"gc_interval"`
}

type TLSConfig struct {
	Mode        string   `yaml:"mode"` // off | manual | acme
	CertFile    string   `yaml:"cert_file"`
	KeyFile     string   `yaml:"key_file"`
	ACMEEmail   string   `yaml:"acme_email"`
	ACMEDomains []string `yaml:"acme_domains"`
}

type AuthConfig struct {
	ServerToken         string `yaml:"server_token"`
	AuthRateLimitPerMin int    `yaml:"auth_rate_limit_per_min"`
}

type DomainConfig struct {
	AllowPublicCreate bool     `yaml:"allow_public_create"`
	Whitelist         []string `yaml:"whitelist"`
	IdleTTLDays       int      `yaml:"idle_ttl_days"`
	MaxPeersPerDomain int      `yaml:"max_peers_per_domain"`
}

type ShareConfig struct {
	TombstoneTTLDays int `yaml:"tombstone_ttl_days"`
}

type TextCacheConfig struct {
	Enabled         bool  `yaml:"enabled" json:"enabled"`
	MaxBytes        int64 `yaml:"max_bytes" json:"max_bytes"`
	TotalQuotaBytes int64 `yaml:"total_quota_bytes" json:"total_quota_bytes"`
}

type RelayConfig struct {
	Enabled               bool  `yaml:"enabled" json:"enabled"`
	MaxFileBytes          int64 `yaml:"max_file_bytes" json:"max_file_bytes"`
	RateLimitBps          int64 `yaml:"rate_limit_bps" json:"rate_limit_bps"`
	PerConnBps            int64 `yaml:"per_conn_bps" json:"per_conn_bps"`
	MaxConcurrentSessions int   `yaml:"max_concurrent_sessions" json:"max_concurrent_sessions"`
}

type STUNConfig struct {
	Enabled            bool                 `yaml:"enabled"`
	Listen             string               `yaml:"listen"`
	PublicHost         string               `yaml:"public_host"`
	ExternalICEServers []protocol.ICEServer `yaml:"external_ice_servers"`
}

type AdminConfig struct {
	Enabled      bool   `yaml:"enabled"`
	PasswordHash string `yaml:"password_hash"`
	SessionTTL   string `yaml:"session_ttl"`
}

type LogConfig struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
}

// DefaultPublicICEServers 返回服务端默认内置的公开 STUN 列表（兼顾国内低延迟与海外高可用，与 workers-server 严格同步）。
func DefaultPublicICEServers() []protocol.ICEServer {
	return []protocol.ICEServer{
		{URLs: []string{"stun:stun.cloudflare.com:3478"}},
		{URLs: []string{"stun:stun.chat.bilibili.com:3478"}},
		{URLs: []string{"stun:stun.l.google.com:19302"}},
		{URLs: []string{"stun:stun1.l.google.com:19302"}},
		{URLs: []string{"stun:global.stun.twilio.com:3478"}},
	}
}

// DefaultConfig 返回安全默认配置（trust_proxy_headers=false, relay.enabled=false）。
func DefaultConfig() *Config {
	return &Config{
		Server: ServerConfig{
			Listen:            ":8080",
			PublicURL:         "",
			TrustProxyHeaders: false,
			TrustedProxies:    []string{},
			DataDir:           "./data",
			DBPath:            "./data/mshare-server.db",
			GCInterval:        "60s",
		},
		TLS: TLSConfig{
			Mode: "off",
		},
		Auth: AuthConfig{
			ServerToken:         "",
			AuthRateLimitPerMin: 20,
		},
		Domain: DomainConfig{
			AllowPublicCreate: true,
			Whitelist:         []string{},
			IdleTTLDays:       7,
			MaxPeersPerDomain: 200,
		},
		Share: ShareConfig{
			TombstoneTTLDays: 7,
		},
		TextCache: TextCacheConfig{
			Enabled:         true,
			MaxBytes:        protocol.DefaultTextCacheMaxBytes, // 1 MiB
			TotalQuotaBytes: 256 * 1024 * 1024,                 // 256 MiB
		},
		Relay: RelayConfig{
			Enabled:               false,
			MaxFileBytes:          2 * 1024 * 1024 * 1024, // 2 GiB
			RateLimitBps:          50 * 1024 * 1024,       // 50 MiB/s
			PerConnBps:            10 * 1024 * 1024,       // 10 MiB/s
			MaxConcurrentSessions: 32,
		},
		STUN: STUNConfig{
			Enabled:            true,
			Listen:             ":3478",
			ExternalICEServers: DefaultPublicICEServers(),
		},
		Admin: AdminConfig{
			Enabled:    false,
			SessionTTL: "12h",
		},
		Log: LogConfig{
			Level:  "info",
			Format: "text",
		},
	}
}

// Load 加载 YAML 文件与 MSHARE_* 环境变量并解析 trusted_proxies CIDR。
func Load(yamlPath string) (*Config, error) {
	cfg := DefaultConfig()
	if yamlPath != "" {
		raw, err := os.ReadFile(yamlPath)
		if err != nil {
			return nil, fmt.Errorf("读取配置文件失败: %w", err)
		}
		if err := yaml.Unmarshal(raw, cfg); err != nil {
			return nil, fmt.Errorf("解析配置文件失败: %w", err)
		}
	}
	if err := cfg.ApplyEnv(); err != nil {
		return nil, err
	}
	if err := cfg.CompileTrustedProxies(); err != nil {
		return nil, err
	}
	if cfg.Server.DBPath == "" {
		cfg.Server.DBPath = cfg.Server.DataDir + "/mshare-server.db"
	}
	return cfg, nil
}

// ApplyEnv 按 docs/architecture.md 映射应用 MSHARE_* 环境变量覆盖。
func (c *Config) ApplyEnv() error {
	if v := os.Getenv("MSHARE_LISTEN"); v != "" {
		c.Server.Listen = v
	}
	if v := os.Getenv("MSHARE_PUBLIC_URL"); v != "" {
		c.Server.PublicURL = v
	}
	if v := os.Getenv("MSHARE_TRUST_PROXY_HEADERS"); v != "" {
		c.Server.TrustProxyHeaders = parseBool(v)
	}
	if v := os.Getenv("MSHARE_TRUSTED_PROXIES"); v != "" {
		parts := strings.Split(v, ",")
		c.Server.TrustedProxies = c.Server.TrustedProxies[:0]
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p != "" {
				c.Server.TrustedProxies = append(c.Server.TrustedProxies, p)
			}
		}
	}
	if v := os.Getenv("MSHARE_DATA_DIR"); v != "" {
		c.Server.DataDir = v
		if c.Server.DBPath == "./data/mshare-server.db" {
			c.Server.DBPath = v + "/mshare-server.db"
		}
	}
	if v := os.Getenv("MSHARE_SERVER_TOKEN"); v != "" {
		c.Auth.ServerToken = v
	}
	if v := os.Getenv("MSHARE_SHARE_TOMBSTONE_TTL_DAYS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("MSHARE_SHARE_TOMBSTONE_TTL_DAYS 无效: %w", err)
		}
		c.Share.TombstoneTTLDays = n
	}
	if v := os.Getenv("MSHARE_RELAY_ENABLED"); v != "" {
		c.Relay.Enabled = parseBool(v)
	}
	if v := os.Getenv("MSHARE_RELAY_MAX_FILE_BYTES"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return fmt.Errorf("MSHARE_RELAY_MAX_FILE_BYTES 无效: %w", err)
		}
		c.Relay.MaxFileBytes = n
	}
	if v := os.Getenv("MSHARE_TEXT_CACHE_ENABLED"); v != "" {
		c.TextCache.Enabled = parseBool(v)
	}
	if v := os.Getenv("MSHARE_DOMAIN_IDLE_TTL_DAYS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("MSHARE_DOMAIN_IDLE_TTL_DAYS 无效: %w", err)
		}
		c.Domain.IdleTTLDays = n
	}
	if v := os.Getenv("MSHARE_STUN_ENABLED"); v != "" {
		c.STUN.Enabled = parseBool(v)
	}
	if v := os.Getenv("MSHARE_STUN_LISTEN"); v != "" {
		c.STUN.Listen = v
	}
	if v, ok := os.LookupEnv("MSHARE_ICE_SERVERS_JSON"); ok && strings.TrimSpace(v) != "" {
		var list []protocol.ICEServer
		if err := json.Unmarshal([]byte(v), &list); err != nil {
			return fmt.Errorf("MSHARE_ICE_SERVERS_JSON 无效: %w", err)
		}
		c.STUN.ExternalICEServers = list
	}
	if v := os.Getenv("MSHARE_ADMIN_ENABLED"); v != "" {
		c.Admin.Enabled = parseBool(v)
	}
	if v := os.Getenv("MSHARE_ADMIN_PASSWORD"); v != "" {
		hash, err := crypto.HashArgon2idPHC([]byte(v))
		if err != nil {
			return fmt.Errorf("哈希管理后台口令失败: %w", err)
		}
		c.Admin.PasswordHash = hash
	}
	return nil
}

// CloudflareProxyCIDRs 返回 Cloudflare 官方 IPv4/IPv6 回源网段，供 trusted_proxies: ["cloudflare"] 自动展开。
func CloudflareProxyCIDRs() []string {
	return []string{
		// Cloudflare IPv4
		"173.245.48.0/20",
		"103.21.244.0/22",
		"103.22.200.0/22",
		"103.31.4.0/22",
		"141.101.64.0/18",
		"108.162.192.0/18",
		"190.93.240.0/20",
		"188.114.96.0/20",
		"197.234.240.0/22",
		"198.41.128.0/17",
		"162.158.0.0/15",
		"104.16.0.0/13",
		"104.24.0.0/14",
		"172.64.0.0/13",
		"131.0.72.0/22",
		// Cloudflare IPv6
		"2400:cb00::/32",
		"2606:4700::/32",
		"2803:f800::/32",
		"2405:b500::/32",
		"2405:8100::/32",
		"2a06:98c0::/29",
		"2c0f:f248::/32",
	}
}

// CompileTrustedProxies 解析 CIDR 白名单（支持内置别名 "cloudflare" / "cf" 自动展开）。
func (c *Config) CompileTrustedProxies() error {
	c.trustedNets = nil
	expanded := make([]string, 0, len(c.Server.TrustedProxies))
	for _, raw := range c.Server.TrustedProxies {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if strings.EqualFold(raw, "cloudflare") || strings.EqualFold(raw, "cf") {
			expanded = append(expanded, CloudflareProxyCIDRs()...)
			continue
		}
		expanded = append(expanded, raw)
	}
	for _, raw := range expanded {
		if !strings.Contains(raw, "/") {
			ip := net.ParseIP(raw)
			if ip == nil {
				return fmt.Errorf("无效的 trusted_proxies IP: %q", raw)
			}
			bits := 32
			if ip.To4() == nil {
				bits = 128
			}
			c.trustedNets = append(c.trustedNets, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
			continue
		}
		_, n, err := net.ParseCIDR(raw)
		if err != nil {
			return fmt.Errorf("无效的 trusted_proxies CIDR %q: %w", raw, err)
		}
		c.trustedNets = append(c.trustedNets, n)
	}
	return nil
}

func (c *Config) isTrustedProxy(remoteAddr string) bool {
	if !c.Server.TrustProxyHeaders || len(c.trustedNets) == 0 {
		return false
	}
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(strings.TrimSpace(host))
	if ip == nil {
		return false
	}
	for _, n := range c.trustedNets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// ClientIP 返回用于限频与审计的真实客户端 IP（默认忽略转发头，仅信任白名单反代；命中时优先采信 CF-Connecting-IP）。
func (c *Config) ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if c.isTrustedProxy(r.RemoteAddr) {
		if cfIP := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); net.ParseIP(cfIP) != nil {
			return cfIP
		}
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			first := strings.TrimSpace(strings.Split(xff, ",")[0])
			if net.ParseIP(first) != nil {
				return first
			}
		}
		if xrip := strings.TrimSpace(r.Header.Get("X-Real-IP")); net.ParseIP(xrip) != nil {
			return xrip
		}
	}
	return host
}

// CanonicalOrigin 返回规范化的服务端 Origin（配置了 public_url 则优先使用）。
func (c *Config) CanonicalOrigin(r *http.Request) string {
	c.mu.RLock()
	pub := c.Server.PublicURL
	c.mu.RUnlock()
	if pub != "" {
		if norm, err := crypto.CanonicalServerOrigin(pub); err == nil {
			return norm
		}
	}
	scheme := "http"
	if r != nil {
		if r.TLS != nil {
			scheme = "https"
		} else if c.isTrustedProxy(r.RemoteAddr) {
			if strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
				scheme = "https"
			}
		}
		if norm, err := crypto.CanonicalServerOrigin(scheme + "://" + r.Host); err == nil {
			return norm
		}
	}
	return "http://127.0.0.1:8080"
}

// SnapshotRelay 线程安全读取中转配置。
func (c *Config) SnapshotRelay() RelayConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.Relay
}

// UpdateRelay 热更新中转配置。
func (c *Config) UpdateRelay(rc RelayConfig) {
	c.mu.Lock()
	c.Relay = rc
	c.mu.Unlock()
}

// SnapshotTextCache 线程安全读取文本暂存配置。
func (c *Config) SnapshotTextCache() TextCacheConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.TextCache
}

// UpdateTextCache 热更新文本暂存配置。
func (c *Config) UpdateTextCache(tc TextCacheConfig) {
	c.mu.Lock()
	c.TextCache = tc
	c.mu.Unlock()
}

// IsDomainAllowed 检查域是否允许创建或加入。
func (c *Config) IsDomainAllowed(domainName string, exists bool) bool {
	if len(c.Domain.Whitelist) > 0 {
		found := false
		for _, w := range c.Domain.Whitelist {
			if w == domainName {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	if !exists && !c.Domain.AllowPublicCreate {
		return false
	}
	return true
}

// GCIntervalDuration 返回 GC 执行周期。
func (c *Config) GCIntervalDuration() time.Duration {
	d, err := time.ParseDuration(c.Server.GCInterval)
	if err != nil || d <= 0 {
		return 60 * time.Second
	}
	return d
}

// AdminSessionTTLDuration 返回管理会话 TTL。
func (c *Config) AdminSessionTTLDuration() time.Duration {
	d, err := time.ParseDuration(c.Admin.SessionTTL)
	if err != nil || d <= 0 {
		return 12 * time.Hour
	}
	return d
}

// BuildCapabilities 构造当前服务端能力快照。
func (c *Config) BuildCapabilities(version string, r *http.Request) protocol.ServerCapabilities {
	rc := c.SnapshotRelay()
	tc := c.SnapshotTextCache()
	ices := make([]protocol.ICEServer, 0, len(c.STUN.ExternalICEServers)+1)
	if c.STUN.Enabled {
		host := c.STUN.PublicHost
		if host == "" {
			origin := c.CanonicalOrigin(r)
			if u, err := parseHost(origin); err == nil {
				host = u
			}
		}
		port := "3478"
		if _, p, err := net.SplitHostPort(c.STUN.Listen); err == nil && p != "" {
			port = p
		}
		if host != "" {
			ices = append(ices, protocol.ICEServer{URLs: []string{"stun:" + net.JoinHostPort(host, port)}})
		}
	}
	ices = append(ices, c.STUN.ExternalICEServers...)
	return protocol.ServerCapabilities{
		ServerVersion:           version,
		RelayEnabled:            rc.Enabled,
		RelayMaxFileBytes:       rc.MaxFileBytes,
		RelayPerConnBps:         rc.PerConnBps,
		TextCacheEnabled:        tc.Enabled,
		TextCacheMaxBytes:       tc.MaxBytes,
		DomainAllowPublicCreate: c.Domain.AllowPublicCreate,
		ICEServers:              ices,
	}
}

func parseHost(origin string) (string, error) {
	u := strings.TrimPrefix(strings.TrimPrefix(origin, "https://"), "http://")
	if h, _, err := net.SplitHostPort(u); err == nil {
		return h, nil
	}
	return u, nil
}

func parseBool(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}
