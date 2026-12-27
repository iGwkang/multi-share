import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import vm from 'node:vm';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(__dirname, '..');

// 在 Node 环境加载与浏览器完全相同的 UMD hash-wasm、crypto.js 与 frames.js
function loadBrowserCrypto() {
  const argonCode = fs.readFileSync(path.join(__dirname, 'static', 'vendor', 'argon2.umd.min.js'), 'utf8');
  const cryptoCode = fs.readFileSync(path.join(__dirname, 'static', 'crypto.js'), 'utf8');
  const framesCode = fs.readFileSync(path.join(__dirname, 'static', 'frames.js'), 'utf8');

  const sandbox = {
    globalThis: null,
    crypto: globalThis.crypto,
    TextEncoder,
    TextDecoder,
    Uint8Array,
    DataView,
    ArrayBuffer,
    BigInt,
    URL,
    atob: globalThis.atob,
    btoa: globalThis.btoa,
    Error,
  };
  sandbox.globalThis = sandbox;
  sandbox.self = sandbox;
  sandbox.window = sandbox;
  vm.createContext(sandbox);
  vm.runInContext(argonCode, sandbox);
  vm.runInContext(cryptoCode, sandbox);
  vm.runInContext(framesCode, sandbox);
  return {
    hashwasm: sandbox.hashwasm,
    MShareCrypto: sandbox.MShareCrypto,
    MShareFrames: sandbox.MShareFrames,
  };
}

test('浏览器 JS/WASM 与 Go/Dart 固化测试向量逐字节一致', async () => {
  const vecPath = path.join(repoRoot, 'pkg', 'protocol', 'testdata', 'crypto_vectors.json');
  const v = JSON.parse(fs.readFileSync(vecPath, 'utf8'));
  const { hashwasm, MShareCrypto } = loadBrowserCrypto();

  assert.equal(
    MShareCrypto.canonicalServerOrigin('HTTPS://Share.Example.COM:443/abc'),
    v.canonical_server_origin,
  );

  // 1. 验证 Argon2id WASM + WebCrypto HKDF-SHA256 双密钥派生
  const keys = await MShareCrypto.deriveDomainKeys(
    hashwasm.argon2id,
    v.canonical_server_origin,
    v.domain_name,
    v.domain_password,
  );
  assert.ok(keys);
  assert.equal(MShareCrypto.bytesToB64Url(keys.authKey), v.expected_domain_auth_key);
  assert.equal(MShareCrypto.bytesToB64Url(keys.e2eeKey), v.expected_domain_e2ee_key);

  // 2. 验证 keywrap 包裹与解包
  const contentKey = MShareCrypto.b64UrlToBytes(v.content_key_b64);
  const kwNonce = MShareCrypto.b64UrlToBytes(v.keywrap_nonce_b64);
  const wrapped = await MShareCrypto.wrapDomainKey(
    keys.e2eeKey,
    contentKey,
    kwNonce,
    v.share_id,
    v.domain_name,
  );
  assert.equal(wrapped, v.expected_wrapped_key_b64);

  const unwrapped = await MShareCrypto.unwrapDomainKey(
    keys.e2eeKey,
    wrapped,
    v.share_id,
    v.domain_name,
  );
  assert.deepEqual(unwrapped, contentKey);

  // 3. 验证 manifest 解密
  const manifest = await MShareCrypto.decryptManifest(
    contentKey,
    v.share_id,
    v.expected_manifest_env_b64,
  );
  assert.equal(manifest.title, v.manifest_plain.title);

  // 4. 验证 text 解密
  const textEnv = MShareCrypto.b64UrlToBytes(v.expected_text_env_b64);
  const plainTextBytes = await MShareCrypto.decryptText(contentKey, v.share_id, v.text_mime, textEnv);
  assert.equal(new TextDecoder().decode(plainTextBytes), v.text_plain);

  // 5. 验证 chunk 解密（含 stream_prefix Nonce 严格校验）
  const streamPrefix = MShareCrypto.b64UrlToBytes(v.stream_prefix_b64);
  const chunkEnv = MShareCrypto.b64UrlToBytes(v.expected_chunk_env_b64);
  const plainChunkBytes = await MShareCrypto.decryptChunk(
    contentKey,
    streamPrefix,
    v.share_id,
    v.chunk_file_index,
    v.chunk_index,
    v.chunk_is_final,
    chunkEnv,
  );
  assert.equal(new TextDecoder().decode(plainChunkBytes), v.chunk_plain);

  // 6. AAD 篡改、chunkIndex 篡改与 stream_prefix 篡改负例必须失败
  await assert.rejects(() =>
    MShareCrypto.unwrapDomainKey(keys.e2eeKey, wrapped, v.share_id, 'tampered-domain'),
  );
  await assert.rejects(() =>
    MShareCrypto.decryptText(contentKey, v.share_id, 'text/html', textEnv),
  );
  await assert.rejects(() =>
    MShareCrypto.decryptChunk(
      contentKey,
      streamPrefix,
      v.share_id,
      v.chunk_file_index,
      v.chunk_index,
      !v.chunk_is_final,
      chunkEnv,
    ),
  );
  await assert.rejects(() =>
    MShareCrypto.decryptChunk(
      contentKey,
      streamPrefix,
      v.share_id,
      v.chunk_file_index,
      v.chunk_index + 1,
      v.chunk_is_final,
      chunkEnv,
    ),
  );
  const wrongPrefix = new Uint8Array(streamPrefix);
  wrongPrefix[0] ^= 0xff;
  await assert.rejects(() =>
    MShareCrypto.decryptChunk(
      contentKey,
      wrongPrefix,
      v.share_id,
      v.chunk_file_index,
      v.chunk_index,
      v.chunk_is_final,
      chunkEnv,
    ),
  );
});

test('浏览器帧编解码往返一致且异步帧队列严格串行保序', async () => {
  const { MShareFrames } = loadBrowserCrypto();

  const payload = new TextEncoder().encode('hello-frame-payload');
  const encoded = MShareFrames.encodeFrame(
    MShareFrames.MSG_CHUNK_DATA,
    7,
    2,
    15,
    983040,
    payload,
  );
  const decoded = MShareFrames.decodeFrame(encoded);
  assert.equal(decoded.msgType, MShareFrames.MSG_CHUNK_DATA);
  assert.equal(decoded.streamID, 7);
  assert.equal(decoded.fileIndex, 2);
  assert.equal(decoded.chunkIndex, 15);
  assert.equal(decoded.offset, 983040);
  assert.deepEqual(decoded.payload, payload);

  // 模拟前片耗时远长于后片，验证串行队列绝不发生乱序落盘
  const order = [];
  const errors = [];
  const q = MShareFrames.createSerialQueue((e) => errors.push(e));
  const delays = [40, 15, 2, 1];
  delays.forEach((ms, idx) => {
    q.enqueue(async () => {
      await new Promise((r) => setTimeout(r, ms));
      order.push(idx);
    });
  });
  q.enqueue(async () => {
    order.push('done');
  });
  await q.drain();
  assert.deepEqual(errors, []);
  assert.deepEqual(order, [0, 1, 2, 3, 'done']);

  // 回归检查：app.js 已修复写死 session_id、接入串行队列与域内 E2EE unwrapDomainKey
  const appCode = fs.readFileSync(path.join(__dirname, 'static', 'app.js'), 'utf8');
  assert.ok(!appCode.includes("session_id: 's'"), 'app.js 不得包含硬编码 session_id');
  assert.ok(appCode.includes('createSerialQueue'), 'app.js 必须使用串行帧队列');
  assert.ok(appCode.includes('unwrapDomainKey'), 'app.js 必须支持域内 E2EE 解包');
});
