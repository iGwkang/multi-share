// Ed25519 节点身份派生与握手挑战签名校验（对齐 internal/crypto/identity.go）。

import { base64UrlDecode, sha256Hex, toArrayBufferView, utf8Encode } from "./encoding";

const ED25519_PUBLIC_KEY_SIZE = 32;
const ED25519_SIGNATURE_SIZE = 64;

// 按 lower_hex(SHA-256(ed25519_public_key)) 计算节点 ID。
export async function deriveNodeID(pubBytes: Uint8Array): Promise<string> {
  return sha256Hex(pubBytes);
}

// 构造握手签名原文：mshare-auth-v1|<nonce>|<ts>|<canonical_server_origin>。
export function handshakeSigningMessage(nonce: string, ts: number, canonicalOrigin: string): Uint8Array<ArrayBuffer> {
  return utf8Encode(`mshare-auth-v1|${nonce}|${ts}|${canonicalOrigin}`);
}

// 核验节点公钥、NodeID 与 Ed25519 握手挑战签名。
export async function verifyHandshake(
  pubB64: string,
  nodeID: string,
  nonce: string,
  ts: number,
  canonicalOrigin: string,
  sigB64: string,
): Promise<Uint8Array<ArrayBuffer>> {
  let pubBytes: Uint8Array<ArrayBuffer>;
  try {
    pubBytes = base64UrlDecode(pubB64);
  } catch {
    throw new Error("无效的 Ed25519 公钥");
  }
  if (pubBytes.length !== ED25519_PUBLIC_KEY_SIZE) {
    throw new Error("无效的 Ed25519 公钥");
  }
  const expectedNodeID = await deriveNodeID(pubBytes);
  if (expectedNodeID !== nodeID) {
    throw new Error("NodeID 与公钥哈希不匹配");
  }

  let sigBytes: Uint8Array<ArrayBuffer>;
  try {
    sigBytes = base64UrlDecode(sigB64);
  } catch {
    throw new Error("无效的签名编码");
  }
  if (sigBytes.length !== ED25519_SIGNATURE_SIZE) {
    throw new Error("无效的签名编码");
  }

  const key = await crypto.subtle.importKey("raw", toArrayBufferView(pubBytes), { name: "Ed25519" }, false, ["verify"]);
  const message = handshakeSigningMessage(nonce, ts, canonicalOrigin);
  const ok = await crypto.subtle.verify("Ed25519", key, toArrayBufferView(sigBytes), toArrayBufferView(message));
  if (!ok) {
    throw new Error("Ed25519 签名校验失败");
  }
  return pubBytes;
}
