package crypto

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/multi-share/multi-share/pkg/protocol"
)

type cryptoVectorFile struct {
	CanonicalServerOrigin string `json:"canonical_server_origin"`
	DomainName            string `json:"domain_name"`
	DomainPassword        string `json:"domain_password"`
	ExpectedDomainAuthKey string `json:"expected_domain_auth_key"`
	ExpectedDomainE2EEKey string `json:"expected_domain_e2ee_key"`
	ShareID               string `json:"share_id"`
	ContentKeyB64         string `json:"content_key_b64"`
	KeyWrapNonceB64       string `json:"keywrap_nonce_b64"`
	ExpectedWrappedKeyB64 string `json:"expected_wrapped_key_b64"`
	ManifestNonceB64      string `json:"manifest_nonce_b64"`
	ManifestPlain         protocol.Manifest `json:"manifest_plain"`
	ExpectedManifestEnvB64 string `json:"expected_manifest_env_b64"`
	TextMime              string `json:"text_mime"`
	TextNonceB64          string `json:"text_nonce_b64"`
	TextPlain             string `json:"text_plain"`
	ExpectedTextEnvB64    string `json:"expected_text_env_b64"`
	StreamPrefixB64       string `json:"stream_prefix_b64"`
	ChunkFileIndex        uint32 `json:"chunk_file_index"`
	ChunkIndex            uint32 `json:"chunk_index"`
	ChunkIsFinal          bool   `json:"chunk_is_final"`
	ChunkPlain            string `json:"chunk_plain"`
	ExpectedChunkEnvB64   string `json:"expected_chunk_env_b64"`
}

func TestIdentityAndHandshake(t *testing.T) {
	pub, priv, nodeID, err := GenerateIdentity()
	if err != nil {
		t.Fatalf("生成身份失败: %v", err)
	}
	pubB64 := base64.RawURLEncoding.EncodeToString(pub)
	nonce := "nonce-test-123456"
	ts := time.Now().UnixMilli()
	origin := "https://share.example.com"
	sig := SignHandshake(priv, nonce, ts, origin)

	if _, err := VerifyHandshake(pubB64, nodeID, nonce, ts, origin, sig); err != nil {
		t.Fatalf("合法签名校验失败: %v", err)
	}
	if _, err := VerifyHandshake(pubB64, nodeID, "wrong-nonce", ts, origin, sig); err == nil {
		t.Fatalf("篡改 nonce 必须校验失败")
	}
	if _, err := VerifyHandshake(pubB64, nodeID, nonce, ts, "https://evil.example.com", sig); err == nil {
		t.Fatalf("篡改 origin 必须校验失败")
	}
}

func TestDomainKeysOriginIsolationAndPHC(t *testing.T) {
	o1, err := CanonicalServerOrigin("HTTPS://Share.Example.COM:443/path")
	if err != nil || o1 != "https://share.example.com" {
		t.Fatalf("规范化 Origin 失败: %q err=%v", o1, err)
	}
	o2, _ := CanonicalServerOrigin("https://other.example.com")

	auth1, e2ee1, err := DeriveDomainKeys(o1, "设计部", "SuperStrong#123")
	if err != nil {
		t.Fatalf("派生密钥失败: %v", err)
	}
	auth2, e2ee2, err := DeriveDomainKeys(o2, "设计部", "SuperStrong#123")
	if err != nil {
		t.Fatalf("派生密钥失败: %v", err)
	}
	if bytes.Equal(auth1, auth2) || bytes.Equal(e2ee1, e2ee2) {
		t.Fatalf("不同服务端 Origin 必须派生不同的域密钥")
	}
	if bytes.Equal(auth1, e2ee1) {
		t.Fatalf("domain_auth_key 与 domain_e2ee_key 必须隔离")
	}

	phc, err := HashArgon2idPHC(auth1)
	if err != nil {
		t.Fatalf("PHC 哈希失败: %v", err)
	}
	ok, err := VerifyArgon2idPHC(auth1, phc)
	if err != nil || !ok {
		t.Fatalf("PHC 校验应通过: ok=%v err=%v", ok, err)
	}
	ok, err = VerifyArgon2idPHC(auth2, phc)
	if err != nil || ok {
		t.Fatalf("错误密钥不应通过 PHC 校验")
	}
}

func TestCryptoVectorsRoundTripAndTamper(t *testing.T) {
	vecPath := filepath.Join("..", "..", "pkg", "protocol", "testdata", "crypto_vectors.json")
	origin := "https://share.example.com"
	domain := "测试域-alpha"
	password := "CorrectHorseBatteryStaple!99"
	shareID := "01JGQ9M8K1Z2X3C4V5B6N7M8Q9"

	authKey, e2eeKey, err := DeriveDomainKeys(origin, domain, password)
	if err != nil {
		t.Fatalf("派生失败: %v", err)
	}
	contentKey := bytes.Repeat([]byte{0x42}, 32)
	keyWrapNonce := bytes.Repeat([]byte{0x11}, 12)
	manifestNonce := bytes.Repeat([]byte{0x22}, 12)
	textNonce := bytes.Repeat([]byte{0x33}, 12)
	streamPrefix := []byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08}

	wrapped, err := WrapDomainKeyWithNonce(e2eeKey, contentKey, keyWrapNonce, shareID, domain)
	if err != nil {
		t.Fatalf("包裹密钥失败: %v", err)
	}
	manifest := protocol.Manifest{
		Title:  "机密文档.pdf",
		SHA256: SHA256Hex([]byte("demo")),
		Entries: []protocol.ManifestEntry{
			{Index: 0, Path: "机密文档.pdf", Size: 4, Mime: "application/pdf", SHA256: SHA256Hex([]byte("demo"))},
		},
	}
	encManifest, err := EncryptManifestWithNonce(contentKey, manifestNonce, shareID, &manifest)
	if err != nil {
		t.Fatalf("加密 manifest 失败: %v", err)
	}
	textMime := "text/plain; charset=utf-8"
	textPlain := "你好，multi-share 端到端加密测试！"
	textEnv, err := SealEnvelopeV1(contentKey, textNonce, []byte(textPlain), AADText(shareID, textMime))
	if err != nil {
		t.Fatalf("加密文本失败: %v", err)
	}
	chunkPlain := "chunk-0-payload-测试分片"
	chunkEnv, err := EncryptChunk(contentKey, streamPrefix, shareID, 0, 3, true, []byte(chunkPlain))
	if err != nil {
		t.Fatalf("加密分片失败: %v", err)
	}

	vec := cryptoVectorFile{
		CanonicalServerOrigin:  origin,
		DomainName:             domain,
		DomainPassword:         password,
		ExpectedDomainAuthKey:  base64.RawURLEncoding.EncodeToString(authKey),
		ExpectedDomainE2EEKey:  base64.RawURLEncoding.EncodeToString(e2eeKey),
		ShareID:                shareID,
		ContentKeyB64:          base64.RawURLEncoding.EncodeToString(contentKey),
		KeyWrapNonceB64:        base64.RawURLEncoding.EncodeToString(keyWrapNonce),
		ExpectedWrappedKeyB64:  wrapped,
		ManifestNonceB64:       base64.RawURLEncoding.EncodeToString(manifestNonce),
		ManifestPlain:          manifest,
		ExpectedManifestEnvB64: encManifest,
		TextMime:               textMime,
		TextNonceB64:           base64.RawURLEncoding.EncodeToString(textNonce),
		TextPlain:              textPlain,
		ExpectedTextEnvB64:     base64.RawURLEncoding.EncodeToString(textEnv),
		StreamPrefixB64:        base64.RawURLEncoding.EncodeToString(streamPrefix),
		ChunkFileIndex:         0,
		ChunkIndex:             3,
		ChunkIsFinal:           true,
		ChunkPlain:             chunkPlain,
		ExpectedChunkEnvB64:    base64.RawURLEncoding.EncodeToString(chunkEnv),
	}

	if existing, err := os.ReadFile(vecPath); err == nil {
		var saved cryptoVectorFile
		if err := json.Unmarshal(existing, &saved); err != nil {
			t.Fatalf("解析既有测试向量失败: %v", err)
		}
		if saved.ExpectedDomainAuthKey != vec.ExpectedDomainAuthKey ||
			saved.ExpectedDomainE2EEKey != vec.ExpectedDomainE2EEKey ||
			saved.ExpectedWrappedKeyB64 != vec.ExpectedWrappedKeyB64 ||
			saved.ExpectedManifestEnvB64 != vec.ExpectedManifestEnvB64 ||
			saved.ExpectedTextEnvB64 != vec.ExpectedTextEnvB64 ||
			saved.ExpectedChunkEnvB64 != vec.ExpectedChunkEnvB64 {
			t.Fatalf("加解密结果与固化向量文件不一致！")
		}
	} else {
		if err := os.MkdirAll(filepath.Dir(vecPath), 0o755); err != nil {
			t.Fatalf("创建向量目录失败: %v", err)
		}
		raw, _ := json.MarshalIndent(vec, "", "  ")
		raw = append(raw, '\n')
		if err := os.WriteFile(vecPath, raw, 0o644); err != nil {
			t.Fatalf("写入测试向量失败: %v", err)
		}
	}

	// 正向解包与 AAD 篡改负例
	gotCK, err := UnwrapDomainKey(e2eeKey, wrapped, shareID, domain)
	if err != nil || !bytes.Equal(gotCK, contentKey) {
		t.Fatalf("解包 content_key 失败: %v", err)
	}
	if _, err := UnwrapDomainKey(e2eeKey, wrapped, shareID, "other-domain"); err == nil {
		t.Fatalf("篡改域名 AAD 必须解包失败")
	}
	gotM, err := DecryptManifest(contentKey, shareID, encManifest)
	if err != nil || gotM.Title != manifest.Title {
		t.Fatalf("解密 manifest 失败: %v", err)
	}
	if _, err := DecryptManifest(contentKey, "other-share", encManifest); err == nil {
		t.Fatalf("篡改 shareID AAD 必须解密失败")
	}
	gotT, err := DecryptText(contentKey, shareID, textMime, textEnv)
	if err != nil || string(gotT) != textPlain {
		t.Fatalf("解密 text 失败: %v", err)
	}
	if _, err := DecryptText(contentKey, shareID, "text/html", textEnv); err == nil {
		t.Fatalf("篡改 mime AAD 必须解密失败")
	}
	gotC, err := DecryptChunk(contentKey, streamPrefix, shareID, 0, 3, true, chunkEnv)
	if err != nil || string(gotC) != chunkPlain {
		t.Fatalf("解密 chunk 失败: %v", err)
	}
	if _, err := DecryptChunk(contentKey, streamPrefix, shareID, 0, 3, false, chunkEnv); err == nil {
		t.Fatalf("篡改 isFinal AAD 必须解密失败")
	}
	if _, err := DecryptChunk(contentKey, streamPrefix, shareID, 0, 2, true, chunkEnv); err == nil {
		t.Fatalf("篡改 chunkIndex 必须解密失败")
	}
}
