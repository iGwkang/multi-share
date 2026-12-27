// 编码、随机令牌、SHA-256 与常量时间比较工具（Web Crypto 标准实现）。

const textEncoder = new TextEncoder();

export function utf8Encode(str: string): Uint8Array<ArrayBuffer> {
  const encoded = textEncoder.encode(str);
  const copy = new Uint8Array(encoded.byteLength);
  copy.set(encoded);
  return copy;
}

export function toArrayBufferView(bytes: Uint8Array): Uint8Array<ArrayBuffer> {
  if (bytes.buffer instanceof ArrayBuffer && bytes.byteOffset === 0 && bytes.byteLength === bytes.buffer.byteLength) {
    return bytes as Uint8Array<ArrayBuffer>;
  }
  const copy = new Uint8Array(bytes.byteLength);
  copy.set(bytes);
  return copy;
}

function bytesToBinaryString(bytes: Uint8Array): string {
  const chunkSize = 0x8000;
  let out = "";
  for (let i = 0; i < bytes.length; i += chunkSize) {
    const sub = bytes.subarray(i, Math.min(i + chunkSize, bytes.length));
    out += String.fromCharCode(...sub);
  }
  return out;
}

function binaryStringToBytes(bin: string): Uint8Array<ArrayBuffer> {
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) {
    out[i] = bin.charCodeAt(i);
  }
  return out;
}

// 标准 Base64 编码（含填充）。
export function base64StdEncode(bytes: Uint8Array): string {
  return btoa(bytesToBinaryString(bytes));
}

// 标准 Base64 解码。
export function base64StdDecode(str: string): Uint8Array<ArrayBuffer> {
  const clean = str.trim();
  if (!/^[A-Za-z0-9+/]*={0,2}$/.test(clean) || clean.length % 4 !== 0) {
    throw new Error("无效的标准 Base64 编码");
  }
  return binaryStringToBytes(atob(clean));
}

// 无填充 Base64URL 编码（对齐 Go base64.RawURLEncoding）。
export function base64UrlEncode(bytes: Uint8Array): string {
  return base64StdEncode(bytes).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/g, "");
}

// 无填充 Base64URL 解码（对齐 Go base64.RawURLEncoding）。
export function base64UrlDecode(str: string): Uint8Array<ArrayBuffer> {
  if (!/^[A-Za-z0-9_-]*$/.test(str) || str.length % 4 === 1) {
    throw new Error("无效的 Base64URL 编码");
  }
  const padLen = (4 - (str.length % 4)) % 4;
  const std = str.replace(/-/g, "+").replace(/_/g, "/") + "=".repeat(padLen);
  return binaryStringToBytes(atob(std));
}

// 兼容标准 Base64 与 RawURLEncoding（对齐 Go text_payload 解码逻辑）。
export function base64DecodeFlexible(str: string): Uint8Array<ArrayBuffer> {
  try {
    return base64StdDecode(str);
  } catch {
    return base64UrlDecode(str);
  }
}

export function bytesToHex(bytes: Uint8Array): string {
  let out = "";
  for (let i = 0; i < bytes.length; i++) {
    out += bytes[i].toString(16).padStart(2, "0");
  }
  return out;
}

export function randomBytes(n: number): Uint8Array<ArrayBuffer> {
  const buf = new Uint8Array(n);
  crypto.getRandomValues(buf);
  return buf;
}

// 生成指定字节熵的无填充 Base64URL 随机令牌（对齐 Go crypto.RandomToken）。
export function randomToken(numBytes: number): string {
  return base64UrlEncode(randomBytes(numBytes));
}

export async function sha256Bytes(data: Uint8Array): Promise<Uint8Array<ArrayBuffer>> {
  const digest = await crypto.subtle.digest("SHA-256", toArrayBufferView(data));
  return new Uint8Array(digest);
}

export async function sha256Hex(data: Uint8Array): Promise<string> {
  return bytesToHex(await sha256Bytes(data));
}

export function constantTimeEqual(a: Uint8Array, b: Uint8Array): boolean {
  if (a.length !== b.length) {
    return false;
  }
  let diff = 0;
  for (let i = 0; i < a.length; i++) {
    diff |= a[i] ^ b[i];
  }
  return diff === 0;
}

export function constantTimeEqualString(a: string, b: string): boolean {
  const ab = utf8Encode(a);
  const bb = utf8Encode(b);
  return constantTimeEqual(ab, bb);
}
