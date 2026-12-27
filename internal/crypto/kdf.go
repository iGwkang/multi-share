package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/hkdf"
)

// 统一 Argon2id PHC 标准参数（与 docs/protocol.md 第 0 节与第 3.2 节严格一致）
const (
	Argon2Version = 19
	Argon2Memory  = 65536 // 64 MiB
	Argon2Time    = 2
	Argon2Threads = 4
	Argon2SaltLen = 16
	Argon2KeyLen  = 32
)

// CanonicalServerOrigin 将服务端 URL 规范化为 lower(scheme)://lower(host)（省略默认 :80/:443）。
func CanonicalServerOrigin(rawURL string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("无效的服务端 URL: %q", rawURL)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" && scheme != "ws" && scheme != "wss" {
		return "", fmt.Errorf("不支持的协议: %s", scheme)
	}
	// WebSocket 与 HTTP 共享同一规范化 Origin
	if scheme == "ws" {
		scheme = "http"
	} else if scheme == "wss" {
		scheme = "https"
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") || port == "" {
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		return scheme + "://" + host, nil
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return scheme + "://" + host + ":" + port, nil
}

// DeriveDomainKeys 从域密码、规范化服务端 Origin 与域名派生双密钥。
// domainAuthKey 可 Base64URL 编码后上传服务端；domainE2EEKey 仅留本地。
func DeriveDomainKeys(canonicalOrigin, domainName, password string) (domainAuthKey []byte, domainE2EEKey []byte, err error) {
	if password == "" {
		return nil, nil, nil
	}
	salt := []byte("multi-share:domain:v1:" + canonicalOrigin + "|" + domainName)
	master := argon2.IDKey([]byte(password), salt, Argon2Time, Argon2Memory, Argon2Threads, Argon2KeyLen)

	authKey := make([]byte, 32)
	r1 := hkdf.New(sha256.New, master, nil, []byte("multi-share:auth:v1"))
	if _, err := io.ReadFull(r1, authKey); err != nil {
		return nil, nil, err
	}
	e2eeKey := make([]byte, 32)
	r2 := hkdf.New(sha256.New, master, nil, []byte("multi-share:e2ee:v1"))
	if _, err := io.ReadFull(r2, e2eeKey); err != nil {
		return nil, nil, err
	}
	return authKey, e2eeKey, nil
}

// ComputeMDNSDomainTag 计算 mDNS 匿名轮换摘要 Trunc64(HMAC-SHA256(domain_auth_key, nonce))。
func ComputeMDNSDomainTag(domainAuthKey []byte, nonceHex string) string {
	mac := hmac.New(sha256.New, domainAuthKey)
	mac.Write([]byte(nonceHex))
	sum := mac.Sum(nil)
	return hex.EncodeToString(sum[:8])
}

// HashArgon2idPHC 生成标准 PHC 格式 Argon2id 哈希字符串。
func HashArgon2idPHC(secret []byte) (string, error) {
	salt, err := RandomBytes(Argon2SaltLen)
	if err != nil {
		return "", err
	}
	hash := argon2.IDKey(secret, salt, Argon2Time, Argon2Memory, Argon2Threads, Argon2KeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		Argon2Version, Argon2Memory, Argon2Time, Argon2Threads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(hash),
	), nil
}

// VerifyArgon2idPHC 以恒定时间校验秘密与 PHC 格式 Argon2id 哈希是否匹配。
func VerifyArgon2idPHC(secret []byte, encoded string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errors.New("无效的 Argon2id PHC 哈希格式")
	}
	var ver int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &ver); err != nil || ver != Argon2Version {
		return false, errors.New("不支持的 Argon2id 版本")
	}
	var mem uint32
	var t uint32
	var p uint8
	for _, kv := range strings.Split(parts[3], ",") {
		switch {
		case strings.HasPrefix(kv, "m="):
			v, err := strconv.ParseUint(strings.TrimPrefix(kv, "m="), 10, 32)
			if err != nil {
				return false, err
			}
			mem = uint32(v)
		case strings.HasPrefix(kv, "t="):
			v, err := strconv.ParseUint(strings.TrimPrefix(kv, "t="), 10, 32)
			if err != nil {
				return false, err
			}
			t = uint32(v)
		case strings.HasPrefix(kv, "p="):
			v, err := strconv.ParseUint(strings.TrimPrefix(kv, "p="), 10, 8)
			if err != nil {
				return false, err
			}
			p = uint8(v)
		}
	}
	if mem == 0 || t == 0 || p == 0 {
		return false, errors.New("Argon2id 参数非法")
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, err
	}
	expected, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(expected) == 0 {
		return false, err
	}
	actual := argon2.IDKey(secret, salt, t, mem, p, uint32(len(expected)))
	return subtle.ConstantTimeCompare(actual, expected) == 1, nil
}

// LocalKeyBox 使用数据目录内 0600 权限主密钥文件保护本地 SQLite 中的敏感字段。
type LocalKeyBox struct {
	key []byte
}

// OpenOrCreateLocalKeyBox 加载或创建本地 32 字节主密钥。
func OpenOrCreateLocalKeyBox(dataDir string) (*LocalKeyBox, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	keyPath := filepath.Join(dataDir, ".master.key")
	raw, err := os.ReadFile(keyPath)
	if err == nil && len(raw) == 32 {
		return &LocalKeyBox{key: raw}, nil
	}
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	key, err := RandomBytes(32)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(keyPath, key, 0o600); err != nil {
		return nil, err
	}
	return &LocalKeyBox{key: key}, nil
}

// NewLocalKeyBoxFromBytes 用于单元测试或内存场景构造 LocalKeyBox。
func NewLocalKeyBoxFromBytes(key []byte) (*LocalKeyBox, error) {
	if len(key) != 32 {
		return nil, errors.New("LocalKeyBox 密钥长度必须为 32 字节")
	}
	cp := make([]byte, 32)
	copy(cp, key)
	return &LocalKeyBox{key: cp}, nil
}

// Seal 加密本地敏感字段（格式：nonce(12B) || ciphertext || tag(16B)）。
func (b *LocalKeyBox) Seal(plaintext []byte) ([]byte, error) {
	if len(plaintext) == 0 {
		return nil, nil
	}
	block, err := aes.NewCipher(b.key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, plaintext, []byte("mshare-local-box-v1")), nil
}

// Open 解密本地敏感字段。
func (b *LocalKeyBox) Open(sealed []byte) ([]byte, error) {
	if len(sealed) == 0 {
		return nil, nil
	}
	block, err := aes.NewCipher(b.key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	ns := gcm.NonceSize()
	if len(sealed) < ns+gcm.Overhead() {
		return nil, errors.New("本地密文格式无效")
	}
	return gcm.Open(nil, sealed[:ns], sealed[ns:], []byte("mshare-local-box-v1"))
}
