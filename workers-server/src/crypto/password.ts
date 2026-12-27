// Workers 服务端内部口令/提取码/域认证密钥哈希与校验。
// 说明：Go 服务端使用 64 MiB Argon2id 仅用于服务端本地落库与自校验，客户端协议从不暴露该哈希值。
// Cloudflare Workers 单 Isolate 内存上限 128 MiB 且有 CPU 限制，因此本实现使用 Web Crypto 原生
// PBKDF2-SHA256（100,000 次迭代，Cloudflare Workers 原生上限），与所有客户端 100% 协议兼容。

import { base64UrlDecode, base64UrlEncode, constantTimeEqual, randomBytes, sha256Bytes, toArrayBufferView, utf8Encode } from "./encoding";

export const PBKDF2_ITERATIONS = 100_000;
export const PBKDF2_SALT_LEN = 16;
export const PBKDF2_KEY_LEN = 32;

async function derivePBKDF2(secret: Uint8Array, salt: Uint8Array, iterations: number, keyLen: number): Promise<Uint8Array<ArrayBuffer>> {
  const keyMaterial = await crypto.subtle.importKey("raw", toArrayBufferView(secret), { name: "PBKDF2" }, false, ["deriveBits"]);
  const bits = await crypto.subtle.deriveBits(
    {
      name: "PBKDF2",
      salt: toArrayBufferView(salt),
      iterations,
      hash: "SHA-256",
    },
    keyMaterial,
    keyLen * 8,
  );
  return new Uint8Array(bits);
}

function normalizeSecret(secret: Uint8Array | string): Uint8Array<ArrayBuffer> {
  return typeof secret === "string" ? utf8Encode(secret) : toArrayBufferView(secret);
}

// 生成标准 PHC 格式 PBKDF2-SHA256 哈希：$pbkdf2-sha256$i=100000$<salt>$<hash>
export async function hashSecretPHC(secret: Uint8Array | string): Promise<string> {
  const salt = randomBytes(PBKDF2_SALT_LEN);
  const dk = await derivePBKDF2(normalizeSecret(secret), salt, PBKDF2_ITERATIONS, PBKDF2_KEY_LEN);
  return `$pbkdf2-sha256$i=${PBKDF2_ITERATIONS}$${base64UrlEncode(salt)}$${base64UrlEncode(dk)}`;
}

// 恒定时间校验秘密与 PHC 格式 PBKDF2-SHA256 哈希是否匹配。
export async function verifySecretPHC(secret: Uint8Array | string, encoded: string): Promise<boolean> {
  const parts = encoded.split("$");
  if (parts.length !== 5 || parts[0] !== "" || parts[1] !== "pbkdf2-sha256") {
    return false;
  }
  const iterMatch = /^i=(\d+)$/.exec(parts[2]);
  if (!iterMatch) {
    return false;
  }
  const iterations = Number(iterMatch[1]);
  if (!Number.isInteger(iterations) || iterations < 1 || iterations > PBKDF2_ITERATIONS) {
    return false;
  }
  let salt: Uint8Array<ArrayBuffer>;
  let expected: Uint8Array<ArrayBuffer>;
  try {
    salt = base64UrlDecode(parts[3]);
    expected = base64UrlDecode(parts[4]);
  } catch {
    return false;
  }
  if (salt.length < 8 || expected.length < 16) {
    return false;
  }
  const actual = await derivePBKDF2(normalizeSecret(secret), salt, iterations, expected.length);
  return constantTimeEqual(actual, expected);
}

// 校验管理后台口令：优先匹配 PHC 哈希，其次以 SHA-256 常量时间比对明文 Secret。
export async function verifyAdminPassword(inputPassword: string, configuredPlain: string, configuredHash: string): Promise<boolean> {
  if (configuredHash) {
    return verifySecretPHC(inputPassword, configuredHash);
  }
  if (configuredPlain) {
    const [a, b] = await Promise.all([sha256Bytes(utf8Encode(inputPassword)), sha256Bytes(utf8Encode(configuredPlain))]);
    return constantTimeEqual(a, b);
  }
  return false;
}
