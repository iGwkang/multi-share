/* multi-share 统一 EnvelopeV1 与域密钥派生模块（兼容浏览器 <script> 与 Node 测试环境） */
((global) => {
  const ENVELOPE_V1_VERSION = 0x01;
  const ENVELOPE_V1_NONCE_LEN = 12;
  const ENVELOPE_V1_TAG_LEN = 16;

  function subtleCrypto() {
    if (global.crypto && global.crypto.subtle) return global.crypto.subtle;
    throw new Error('当前运行环境不支持 Web Crypto SubtleCrypto');
  }

  function b64UrlToBytes(s) {
    let norm = String(s).replace(/-/g, '+').replace(/_/g, '/');
    while (norm.length % 4) norm += '=';
    const bin = global.atob(norm);
    const out = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
    return out;
  }

  function bytesToB64Url(bytes) {
    const arr = bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes);
    let bin = '';
    for (let i = 0; i < arr.length; i++) bin += String.fromCharCode(arr[i]);
    return global.btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/g, '');
  }

  function concatBytes(...arrays) {
    let total = 0;
    for (const a of arrays) total += a.length;
    const out = new Uint8Array(total);
    let off = 0;
    for (const a of arrays) {
      out.set(a, off);
      off += a.length;
    }
    return out;
  }

  function u32be(n) {
    const b = new Uint8Array(4);
    new DataView(b.buffer).setUint32(0, n >>> 0, false);
    return b;
  }

  // 与 Go / Dart 完全一致的 Origin 规范化
  function canonicalServerOrigin(rawUrl) {
    const u = new URL(String(rawUrl).trim());
    let scheme = u.protocol.replace(':', '').toLowerCase();
    if (scheme === 'ws') scheme = 'http';
    else if (scheme === 'wss') scheme = 'https';
    if (scheme !== 'http' && scheme !== 'https') {
      throw new Error(`不支持的协议: ${scheme}`);
    }
    const host = u.hostname.toLowerCase();
    const port = u.port;
    if (!port || (scheme === 'http' && port === '80') || (scheme === 'https' && port === '443')) {
      return `${scheme}://${host}`;
    }
    return `${scheme}://${host}:${port}`;
  }

  // 与 Go / Dart 完全一致的域密码双密钥派生（Argon2id + HKDF-SHA256）
  async function deriveDomainKeys(argon2idFn, canonicalOrigin, domainName, password) {
    if (!password) return null;
    if (typeof argon2idFn !== 'function') {
      throw new Error('缺少 Argon2id 实现（hash-wasm argon2id）');
    }
    const enc = new TextEncoder();
    const salt = enc.encode(`multi-share:domain:v1:${canonicalOrigin}|${domainName}`);
    const master = await argon2idFn({
      password,
      salt,
      parallelism: 4,
      iterations: 2,
      memorySize: 65536,
      hashLength: 32,
      outputType: 'binary',
    });
    const subtle = subtleCrypto();
    const baseKey = await subtle.importKey('raw', master, 'HKDF', false, ['deriveBits']);
    const authBits = await subtle.deriveBits(
      { name: 'HKDF', hash: 'SHA-256', salt: new Uint8Array(0), info: enc.encode('multi-share:auth:v1') },
      baseKey,
      256,
    );
    const e2eeBits = await subtle.deriveBits(
      { name: 'HKDF', hash: 'SHA-256', salt: new Uint8Array(0), info: enc.encode('multi-share:e2ee:v1') },
      baseKey,
      256,
    );
    return {
      authKey: new Uint8Array(authBits),
      e2eeKey: new Uint8Array(e2eeBits),
    };
  }

  function aadKeyWrap(shareId, domainName) {
    return new TextEncoder().encode(`mshare-v1|keywrap|${shareId}|${domainName}`);
  }

  function aadManifest(shareId) {
    return new TextEncoder().encode(`mshare-v1|manifest|${shareId}`);
  }

  function aadText(shareId, mimeType) {
    return new TextEncoder().encode(`mshare-v1|text|${shareId}|${mimeType}`);
  }

  function aadChunk(shareId, fileIndex, chunkIndex, isFinal) {
    return concatBytes(
      new TextEncoder().encode(`mshare-v1|chunk|${shareId}|`),
      u32be(fileIndex),
      new Uint8Array([0x7c]),
      u32be(chunkIndex),
      new Uint8Array([0x7c, isFinal ? 1 : 0]),
    );
  }

  function chunkNonce(streamPrefix, chunkIndex) {
    if (!streamPrefix || streamPrefix.length !== 8) {
      throw new Error('stream_prefix 必须为 8 字节');
    }
    return concatBytes(streamPrefix, u32be(chunkIndex));
  }

  async function sealEnvelopeV1(keyBytes, nonceBytes, plaintextBytes, aadBytes) {
    if (!keyBytes || keyBytes.length !== 32) throw new Error('EnvelopeV1 密钥必须为 32 字节');
    if (!nonceBytes || nonceBytes.length !== ENVELOPE_V1_NONCE_LEN) {
      throw new Error('EnvelopeV1 nonce 必须为 12 字节');
    }
    const subtle = subtleCrypto();
    const key = await subtle.importKey('raw', keyBytes, { name: 'AES-GCM' }, false, ['encrypt']);
    const ctAndTag = await subtle.encrypt(
      { name: 'AES-GCM', iv: nonceBytes, additionalData: aadBytes },
      key,
      plaintextBytes,
    );
    return concatBytes(new Uint8Array([ENVELOPE_V1_VERSION]), nonceBytes, new Uint8Array(ctAndTag));
  }

  async function openEnvelopeV1(keyBytes, envelopeBytes, aadBytes) {
    if (!keyBytes || keyBytes.length !== 32) throw new Error('EnvelopeV1 密钥必须为 32 字节');
    if (!envelopeBytes || envelopeBytes.length < 1 + ENVELOPE_V1_NONCE_LEN + ENVELOPE_V1_TAG_LEN) {
      throw new Error('EnvelopeV1 数据过短');
    }
    if (envelopeBytes[0] !== ENVELOPE_V1_VERSION) {
      throw new Error(`不支持的 Envelope 版本: 0x${envelopeBytes[0].toString(16)}`);
    }
    const nonce = envelopeBytes.slice(1, 1 + ENVELOPE_V1_NONCE_LEN);
    const ctAndTag = envelopeBytes.slice(1 + ENVELOPE_V1_NONCE_LEN);
    const subtle = subtleCrypto();
    const key = await subtle.importKey('raw', keyBytes, { name: 'AES-GCM' }, false, ['decrypt']);
    const plain = await subtle.decrypt(
      { name: 'AES-GCM', iv: nonce, additionalData: aadBytes },
      key,
      ctAndTag,
    );
    return new Uint8Array(plain);
  }

  async function wrapDomainKey(domainE2eeKey, contentKey, nonce, shareId, domainName) {
    const env = await sealEnvelopeV1(domainE2eeKey, nonce, contentKey, aadKeyWrap(shareId, domainName));
    return bytesToB64Url(env);
  }

  async function unwrapDomainKey(domainE2eeKey, wrappedB64, shareId, domainName) {
    return openEnvelopeV1(domainE2eeKey, b64UrlToBytes(wrappedB64), aadKeyWrap(shareId, domainName));
  }

  async function decryptManifest(contentKey, shareId, encB64) {
    const raw = await openEnvelopeV1(contentKey, b64UrlToBytes(encB64), aadManifest(shareId));
    return JSON.parse(new TextDecoder().decode(raw));
  }

  async function decryptText(contentKey, shareId, mimeType, envelopeBytes) {
    return openEnvelopeV1(contentKey, envelopeBytes, aadText(shareId, mimeType));
  }

  // 严格校验 Nonce 前 8 字节 stream_prefix 与 BE32(chunkIndex) 匹配
  async function decryptChunk(contentKey, streamPrefix, shareId, fileIndex, chunkIndex, isFinal, envelopeBytes) {
    if (!envelopeBytes || envelopeBytes.length < 1 + ENVELOPE_V1_NONCE_LEN + ENVELOPE_V1_TAG_LEN) {
      throw new Error('分片密文过短');
    }
    const expectedNonce = chunkNonce(streamPrefix, chunkIndex);
    for (let i = 0; i < ENVELOPE_V1_NONCE_LEN; i++) {
      if (envelopeBytes[1 + i] !== expectedNonce[i]) {
        throw new Error('分片 Nonce 与预期流序号不一致，可能发生重排或篡改');
      }
    }
    return openEnvelopeV1(contentKey, envelopeBytes, aadChunk(shareId, fileIndex, chunkIndex, isFinal));
  }

  global.MShareCrypto = {
    b64UrlToBytes,
    bytesToB64Url,
    canonicalServerOrigin,
    deriveDomainKeys,
    aadKeyWrap,
    aadManifest,
    aadText,
    aadChunk,
    chunkNonce,
    sealEnvelopeV1,
    openEnvelopeV1,
    wrapDomainKey,
    unwrapDomainKey,
    decryptManifest,
    decryptText,
    decryptChunk,
  };
})(globalThis);
