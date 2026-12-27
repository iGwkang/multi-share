package crypto

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strconv"
)

// GenerateIdentity 生成新的 Ed25519 节点身份及派生的 NodeID。
func GenerateIdentity() (pub ed25519.PublicKey, priv ed25519.PrivateKey, nodeID string, err error) {
	pub, priv, err = ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, "", err
	}
	return pub, priv, DeriveNodeID(pub), nil
}

// DeriveNodeID 按 lower_hex(SHA-256(ed25519_public_key)) 计算节点 ID。
func DeriveNodeID(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:])
}

// HandshakeSigningMessage 构造握手签名原文：mshare-auth-v1|<nonce>|<ts>|<canonical_server_origin>。
func HandshakeSigningMessage(nonce string, ts int64, canonicalOrigin string) []byte {
	msg := "mshare-auth-v1|" + nonce + "|" + strconv.FormatInt(ts, 10) + "|" + canonicalOrigin
	return []byte(msg)
}

// SignHandshake 使用私钥签署服务端握手挑战。
func SignHandshake(priv ed25519.PrivateKey, nonce string, ts int64, canonicalOrigin string) string {
	sig := ed25519.Sign(priv, HandshakeSigningMessage(nonce, ts, canonicalOrigin))
	return base64.RawURLEncoding.EncodeToString(sig)
}

// VerifyHandshake 核验节点公钥、NodeID 与握手挑战签名。
func VerifyHandshake(pubB64, nodeID, nonce string, ts int64, canonicalOrigin, sigB64 string) (ed25519.PublicKey, error) {
	pubBytes, err := base64.RawURLEncoding.DecodeString(pubB64)
	if err != nil || len(pubBytes) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("无效的 Ed25519 公钥")
	}
	pub := ed25519.PublicKey(pubBytes)
	if DeriveNodeID(pub) != nodeID {
		return nil, fmt.Errorf("NodeID 与公钥哈希不匹配")
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return nil, fmt.Errorf("无效的签名编码")
	}
	if !ed25519.Verify(pub, HandshakeSigningMessage(nonce, ts, canonicalOrigin), sig) {
		return nil, fmt.Errorf("Ed25519 签名校验失败")
	}
	return pub, nil
}

// RandomBytes 生成指定长度的密码学安全随机字节。
func RandomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}

// RandomToken 生成指定字节熵的无填充 Base64URL 随机令牌。
func RandomToken(numBytes int) (string, error) {
	b, err := RandomBytes(numBytes)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// SHA256Hex 计算字节切片的小写十六进制 SHA-256。
func SHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
