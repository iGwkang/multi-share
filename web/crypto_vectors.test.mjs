import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import vm from 'node:vm';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(__dirname, '..');

// 在 Node 环境加载与浏览器完全相同的 UMD hash-wasm 与 crypto.js
function loadBrowserCrypto() {
  const argonCode = fs.readFileSync(path.join(__dirname, 'static', 'vendor', 'argon2.umd.min.js'), 'utf8');
  const cryptoCode = fs.readFileSync(path.join(__dirname, 'static', 'crypto.js'), 'utf8');

  const sandbox = {
    globalThis: null,
    crypto: globalThis.crypto,
    TextEncoder,
    TextDecoder,
    Uint8Array,
    DataView,
    ArrayBuffer,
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
  return { hashwasm: sandbox.hashwasm, MShareCrypto: sandbox.MShareCrypto };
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
