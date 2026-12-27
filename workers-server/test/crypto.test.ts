// 密码学工具单测：Ed25519 握手签名、CanonicalServerOrigin、PBKDF2-SHA256 PHC 与官方互通向量校验。

import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";
import { base64UrlEncode, randomToken } from "../src/crypto/encoding";
import { deriveNodeID, handshakeSigningMessage, verifyHandshake } from "../src/crypto/identity";
import { canonicalServerOrigin } from "../src/crypto/origin";
import { hashSecretPHC, verifyAdminPassword, verifySecretPHC } from "../src/crypto/password";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(__dirname, "..", "..");

describe("crypto / identity / origin / password", () => {
  it("CanonicalServerOrigin 规范化与 Go 规则及官方测试向量一致", () => {
    const vec = JSON.parse(
      fs.readFileSync(path.join(repoRoot, "pkg/protocol/testdata/crypto_vectors.json"), "utf8"),
    ) as { canonical_server_origin: string };

    expect(canonicalServerOrigin("HTTPS://SHARE.EXAMPLE.COM:443/api/v1/ws")).toBe(vec.canonical_server_origin);
    expect(canonicalServerOrigin("wss://Share.Example.com:443/api/v1/ws")).toBe("https://share.example.com");
    expect(canonicalServerOrigin("ws://Example.COM:80/")).toBe("http://example.com");
    expect(canonicalServerOrigin("https://Example.COM:8443/s/abc")).toBe("https://example.com:8443");
    expect(canonicalServerOrigin("http://[::1]:8080/api")).toBe("http://[::1]:8080");
    expect(canonicalServerOrigin("https://[::1]:443/api")).toBe("https://[::1]");
    expect(() => canonicalServerOrigin("ftp://example.com")).toThrow();
  });

  it("Ed25519 握手签名校验与 NodeID 派生正确，防 Origin 替换与篡改", async () => {
    const kp = (await crypto.subtle.generateKey({ name: "Ed25519" }, true, ["sign", "verify"])) as CryptoKeyPair;
    const rawPub = new Uint8Array(await crypto.subtle.exportKey("raw", kp.publicKey));
    const pubB64 = base64UrlEncode(rawPub);
    const nodeID = await deriveNodeID(rawPub);
    const nonce = randomToken(24);
    const ts = Date.now();
    const origin = "https://share.example.com";

    const msg = handshakeSigningMessage(nonce, ts, origin);
    const sigBuf = await crypto.subtle.sign("Ed25519", kp.privateKey, msg);
    const sigB64 = base64UrlEncode(new Uint8Array(sigBuf));

    const verified = await verifyHandshake(pubB64, nodeID, nonce, ts, origin, sigB64);
    expect(verified).toEqual(rawPub);

    await expect(verifyHandshake(pubB64, nodeID, "wrong-nonce", ts, origin, sigB64)).rejects.toThrow();
    await expect(verifyHandshake(pubB64, nodeID, nonce, ts, "https://evil.example.com", sigB64)).rejects.toThrow();
    await expect(verifyHandshake(pubB64, "deadbeef", nonce, ts, origin, sigB64)).rejects.toThrow();
  });

  it("PBKDF2-SHA256 PHC 哈希生成与常量时间校验正常", async () => {
    const secret = "Passcode-2026!";
    const phc = await hashSecretPHC(secret);
    expect(phc.startsWith("$pbkdf2-sha256$i=100000$")).toBe(true);
    expect(await verifySecretPHC(secret, phc)).toBe(true);
    expect(await verifySecretPHC("wrong-passcode", phc)).toBe(false);
    expect(await verifySecretPHC(secret, "$argon2id$v=19$m=65536,t=2,p=4$a$b")).toBe(false);

    // 管理员口令同时支持 PHC 哈希与明文 Secret 校验
    expect(await verifyAdminPassword(secret, "", phc)).toBe(true);
    expect(await verifyAdminPassword("bad", "", phc)).toBe(false);
    expect(await verifyAdminPassword("plain-secret", "plain-secret", "")).toBe(true);
    expect(await verifyAdminPassword("wrong-plain", "plain-secret", "")).toBe(false);
  });
});
