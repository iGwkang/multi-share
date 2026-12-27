package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/multi-share/multi-share/pkg/protocol"
)

// EnvelopeV1 字节格式常量：version(1B=0x01) || nonce(12B) || ciphertext(N) || tag(16B)
const (
	EnvelopeV1Version   byte = 0x01
	EnvelopeV1NonceLen       = 12
	EnvelopeV1TagLen         = 16
	EnvelopeV1HeaderLen      = 1 + EnvelopeV1NonceLen
)

// SealEnvelopeV1 使用指定 32B 密钥、12B nonce 与 AAD 加密生成 EnvelopeV1 字节切片。
func SealEnvelopeV1(key, nonce, plaintext, aad []byte) ([]byte, error) {
	if len(key) != 32 {
		return nil, errors.New("EnvelopeV1 密钥必须为 32 字节")
	}
	if len(nonce) != EnvelopeV1NonceLen {
		return nil, errors.New("EnvelopeV1 nonce 必须为 12 字节")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	out := make([]byte, EnvelopeV1HeaderLen, EnvelopeV1HeaderLen+len(plaintext)+EnvelopeV1TagLen)
	out[0] = EnvelopeV1Version
	copy(out[1:EnvelopeV1HeaderLen], nonce)
	return gcm.Seal(out, nonce, plaintext, aad), nil
}

// OpenEnvelopeV1 使用指定 32B 密钥与 AAD 解密并校验 EnvelopeV1 字节切片。
func OpenEnvelopeV1(key, envelope, aad []byte) ([]byte, error) {
	if len(key) != 32 {
		return nil, errors.New("EnvelopeV1 密钥必须为 32 字节")
	}
	if len(envelope) < EnvelopeV1HeaderLen+EnvelopeV1TagLen {
		return nil, errors.New("EnvelopeV1 数据过短")
	}
	if envelope[0] != EnvelopeV1Version {
		return nil, fmt.Errorf("不支持的 Envelope 版本: 0x%02x", envelope[0])
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := envelope[1:EnvelopeV1HeaderLen]
	ct := envelope[EnvelopeV1HeaderLen:]
	return gcm.Open(nil, nonce, ct, aad)
}

// AADKeyWrap 返回 keywrap 对象精确 AAD。
func AADKeyWrap(shareID, domainName string) []byte {
	return []byte("mshare-v1|keywrap|" + shareID + "|" + domainName)
}

// AADManifest 返回 manifest 对象精确 AAD。
func AADManifest(shareID string) []byte {
	return []byte("mshare-v1|manifest|" + shareID)
}

// AADText 返回 text 对象精确 AAD。
func AADText(shareID, mimeType string) []byte {
	return []byte("mshare-v1|text|" + shareID + "|" + mimeType)
}

// AADChunk 返回 chunk 对象精确 AAD（与 docs/security-and-ux.md 第 1.3 节逐字节一致）。
func AADChunk(shareID string, fileIndex, chunkIndex uint32, isFinal bool) []byte {
	prefix := "mshare-v1|chunk|" + shareID + "|"
	buf := make([]byte, len(prefix)+4+1+4+1+1)
	pos := copy(buf, prefix)
	binary.BigEndian.PutUint32(buf[pos:pos+4], fileIndex)
	pos += 4
	buf[pos] = '|'
	pos++
	binary.BigEndian.PutUint32(buf[pos:pos+4], chunkIndex)
	pos += 4
	buf[pos] = '|'
	pos++
	if isFinal {
		buf[pos] = 1
	} else {
		buf[pos] = 0
	}
	return buf
}

// ChunkNonce 构造分片确定性 Nonce：stream_prefix(8B) || BE32(chunk_index)。
func ChunkNonce(streamPrefix []byte, chunkIndex uint32) ([]byte, error) {
	if len(streamPrefix) != 8 {
		return nil, errors.New("stream_prefix 必须为 8 字节")
	}
	nonce := make([]byte, EnvelopeV1NonceLen)
	copy(nonce[:8], streamPrefix)
	binary.BigEndian.PutUint32(nonce[8:12], chunkIndex)
	return nonce, nil
}

// WrapDomainKey 用 domain_e2ee_key 包裹 content_key，返回无填充 Base64URL。
func WrapDomainKey(domainE2EEKey, contentKey []byte, shareID, domainName string) (string, error) {
	nonce, err := RandomBytes(EnvelopeV1NonceLen)
	if err != nil {
		return "", err
	}
	return WrapDomainKeyWithNonce(domainE2EEKey, contentKey, nonce, shareID, domainName)
}

// WrapDomainKeyWithNonce 使用指定 nonce 包裹密钥（供确定性测试向量使用）。
func WrapDomainKeyWithNonce(domainE2EEKey, contentKey, nonce []byte, shareID, domainName string) (string, error) {
	env, err := SealEnvelopeV1(domainE2EEKey, nonce, contentKey, AADKeyWrap(shareID, domainName))
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(env), nil
}

// UnwrapDomainKey 用 domain_e2ee_key 解包 wrapped_key 得到 content_key。
func UnwrapDomainKey(domainE2EEKey []byte, wrappedB64, shareID, domainName string) ([]byte, error) {
	env, err := base64.RawURLEncoding.DecodeString(wrappedB64)
	if err != nil {
		return nil, err
	}
	return OpenEnvelopeV1(domainE2EEKey, env, AADKeyWrap(shareID, domainName))
}

// EncryptManifest 将明文 Manifest（含 title、sha256、entries）加密为 Base64URL(EnvelopeV1)。
func EncryptManifest(contentKey []byte, shareID string, m *protocol.Manifest) (string, error) {
	nonce, err := RandomBytes(EnvelopeV1NonceLen)
	if err != nil {
		return "", err
	}
	return EncryptManifestWithNonce(contentKey, nonce, shareID, m)
}

// EncryptManifestWithNonce 使用指定 nonce 加密 Manifest。
func EncryptManifestWithNonce(contentKey, nonce []byte, shareID string, m *protocol.Manifest) (string, error) {
	raw, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	env, err := SealEnvelopeV1(contentKey, nonce, raw, AADManifest(shareID))
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(env), nil
}

// DecryptManifest 解密 Base64URL(EnvelopeV1) 得到明文 Manifest。
func DecryptManifest(contentKey []byte, shareID, encB64 string) (*protocol.Manifest, error) {
	env, err := base64.RawURLEncoding.DecodeString(encB64)
	if err != nil {
		return nil, err
	}
	raw, err := OpenEnvelopeV1(contentKey, env, AADManifest(shareID))
	if err != nil {
		return nil, err
	}
	var m protocol.Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// EncryptText 加密暂存纯文本并返回 EnvelopeV1 原始字节。
func EncryptText(contentKey []byte, shareID, mimeType string, plaintext []byte) ([]byte, error) {
	nonce, err := RandomBytes(EnvelopeV1NonceLen)
	if err != nil {
		return nil, err
	}
	return SealEnvelopeV1(contentKey, nonce, plaintext, AADText(shareID, mimeType))
}

// DecryptText 解密 EnvelopeV1 文本字节。
func DecryptText(contentKey []byte, shareID, mimeType string, envelope []byte) ([]byte, error) {
	return OpenEnvelopeV1(contentKey, envelope, AADText(shareID, mimeType))
}

// EncryptChunk 加密单个文件分片。
func EncryptChunk(contentKey, streamPrefix []byte, shareID string, fileIndex, chunkIndex uint32, isFinal bool, plaintext []byte) ([]byte, error) {
	nonce, err := ChunkNonce(streamPrefix, chunkIndex)
	if err != nil {
		return nil, err
	}
	return SealEnvelopeV1(contentKey, nonce, plaintext, AADChunk(shareID, fileIndex, chunkIndex, isFinal))
}

// DecryptChunk 解密单个文件分片（同时校验 streamPrefix 与分片索引匹配）。
func DecryptChunk(contentKey, streamPrefix []byte, shareID string, fileIndex, chunkIndex uint32, isFinal bool, envelope []byte) ([]byte, error) {
	if len(envelope) < EnvelopeV1HeaderLen+EnvelopeV1TagLen {
		return nil, errors.New("分片密文过短")
	}
	expectedNonce, err := ChunkNonce(streamPrefix, chunkIndex)
	if err != nil {
		return nil, err
	}
	for i := 0; i < EnvelopeV1NonceLen; i++ {
		if envelope[1+i] != expectedNonce[i] {
			return nil, errors.New("分片 Nonce 与预期流序号不一致，可能发生重排或篡改")
		}
	}
	return OpenEnvelopeV1(contentKey, envelope, AADChunk(shareID, fileIndex, chunkIndex, isFinal))
}
