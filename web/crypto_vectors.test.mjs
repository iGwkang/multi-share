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

async function runAppDownloadScenario({
  meta,
  hash = '',
  p2pConnected = true,
  showSaveFilePicker,
  swAvailable = true,
  autoFinishTransfer = false,
}) {
  const { MShareCrypto, MShareFrames } = loadBrowserCrypto();
  const appCode = fs.readFileSync(path.join(__dirname, 'static', 'app.js'), 'utf8');

  const downloadBtn = { dataset: { fileIdx: '0' }, onclick: null };
  const elements = {
    root: { innerHTML: '' },
    'status-badge': { textContent: '', className: '' },
    'content-area': {
      innerHTML: '',
      querySelectorAll(sel) {
        return sel === 'button[data-file-idx]' ? [downloadBtn] : [];
      },
    },
    'transfer-status': {
      innerHTML: '',
      appended: [],
      appendChild(el) {
        this.appended.push(el);
      },
    },
    'dl-pct': { textContent: '' },
    'dl-bar': { style: { width: '' } },
  };

  let swRegisterCalls = 0;
  let objectURLCalls = 0;
  let anchorClicks = 0;
  const swPostMessages = [];
  const appendedToBody = [];
  const wsInstances = [];
  const pcInstances = [];
  const dcInstances = [];

  class MockMessageChannel {
    constructor() {
      this.port1 = {
        onmessage: null,
        postMessage: (data) => {
          if (this.port2.onmessage) this.port2.onmessage({ data });
        },
      };
      this.port2 = {
        onmessage: null,
        postMessage: (data) => {
          if (this.port1.onmessage) this.port1.onmessage({ data });
        },
      };
    }
  }

  class MockWebSocket {
    static OPEN = 1;
    constructor(url) {
      this.url = url;
      this.readyState = 1;
      this.binaryType = '';
      this.closed = false;
      this.sent = [];
      wsInstances.push(this);
      queueMicrotask(() => {
        if (!this.closed && this.onopen) this.onopen();
      });
    }
    send(data) {
      this.sent.push(data);
      if (this.url.includes('/ws/relay/') && typeof data === 'string') {
        queueMicrotask(() => {
          if (!this.closed && this.onmessage) {
            this.onmessage({ data: JSON.stringify({ ok: true }) });
          }
        });
      }
    }
    close() {
      this.closed = true;
    }
  }

  class MockRTCPeerConnection {
    constructor() {
      this.connectionState = 'new';
      this.closed = false;
      this.dc = null;
      pcInstances.push(this);
    }
    createDataChannel() {
      const dc = {
        binaryType: '',
        closed: false,
        sent: [],
        onmessage: null,
        onopen: null,
        send: (data) => {
          dc.sent.push(data);
          if (autoFinishTransfer) {
            const frame = MShareFrames.decodeFrame(data);
            if (frame.msgType === MShareFrames.MSG_META_REQ) {
              queueMicrotask(() => {
                if (!dc.closed && dc.onmessage) {
                  const done = MShareFrames.encodeFrame(MShareFrames.MSG_TRANSFER_DONE, 1, 0, 0, 0);
                  dc.onmessage({ data: done.buffer });
                }
              });
            }
          }
        },
        close: () => {
          dc.closed = true;
        },
      };
      this.dc = dc;
      dcInstances.push(dc);
      return dc;
    }
    async createOffer() {
      return { sdp: 'v=0-offer' };
    }
    async setLocalDescription() {
      queueMicrotask(() => {
        if (this.closed) return;
        if (p2pConnected) {
          if (this.dc && this.dc.onopen) this.dc.onopen();
        } else {
          this.connectionState = 'failed';
          if (this.onconnectionstatechange) this.onconnectionstatechange();
        }
      });
    }
    close() {
      this.closed = true;
    }
  }

  const locationObj = {
    pathname: '/s/test-token',
    hash,
    protocol: 'https:',
    host: 'share.example.com',
    href: 'https://share.example.com/s/test-token' + hash,
  };

  const sandbox = {
    globalThis: null,
    MShareCrypto,
    MShareFrames,
    TextEncoder,
    TextDecoder,
    Uint8Array,
    DataView,
    ArrayBuffer,
    BigInt,
    Blob,
    DOMException,
    Error,
    URL: {
      createObjectURL() {
        objectURLCalls++;
        return 'blob:mock';
      },
      revokeObjectURL() {},
    },
    MessageChannel: MockMessageChannel,
    WebSocket: MockWebSocket,
    RTCPeerConnection: MockRTCPeerConnection,
    setTimeout: (fn) => {
      void fn;
      return 1;
    },
    clearTimeout: () => {},
    atob: globalThis.atob,
    btoa: globalThis.btoa,
    navigator: swAvailable
      ? {
          serviceWorker: {
            register() {
              swRegisterCalls++;
              return Promise.resolve();
            },
            ready: Promise.resolve({
              active: {
                postMessage(msg, ports) {
                  swPostMessages.push(msg);
                  if (ports && ports[0]) ports[0].postMessage({ type: 'ready' });
                },
              },
            }),
          },
        }
      : {},
    document: {
      getElementById(id) {
        return elements[id] || null;
      },
      createElement(tag) {
        return {
          tagName: tag,
          style: {},
          src: '',
          href: '',
          download: '',
          click() {
            anchorClicks++;
          },
          remove() {},
        };
      },
      body: {
        appendChild(el) {
          appendedToBody.push(el);
        },
      },
    },
    fetch: async (url) => {
      if (url === '/api/v1/public/shares/test-token') {
        return { ok: true, status: 200, json: async () => meta };
      }
      if (url === '/api/v1/public/shares/test-token/relay-sessions') {
        return {
          ok: true,
          status: 200,
          json: async () => ({ ws_path: '/ws/relay/1', receiver_ticket: 'rt-1' }),
        };
      }
      throw new Error('unexpected fetch: ' + url);
    },
  };
  sandbox.window = {
    location: locationObj,
    showSaveFilePicker,
  };
  sandbox.globalThis = sandbox;
  sandbox.self = sandbox;

  vm.createContext(sandbox);
  vm.runInContext(appCode, sandbox);

  // 等待 init() -> renderShare() 绑定下载按钮事件
  for (let i = 0; i < 20 && !downloadBtn.onclick; i++) {
    await new Promise((r) => setTimeout(r, 5));
  }
  assert.ok(downloadBtn.onclick, '页面应绑定文件下载按钮');

  await downloadBtn.onclick();

  return {
    locationObj,
    statusEl: elements['transfer-status'],
    swRegisterCalls,
    swPostMessages,
    appendedToBody,
    objectURLCalls,
    anchorClicks,
    wsInstances,
    pcInstances,
    dcInstances,
  };
}

test('点击下载后在保存目录弹窗点取消时应中止下载，不降级触发浏览器默认下载', async () => {
  const baseMeta = {
    unlocked: true,
    share_id: 'share-1',
    title: 'demo.apk',
    kind: 'file',
    total_size: 1024,
    publisher_online: true,
    relay_enabled: true,
    e2ee_enabled: false,
    manifest: { entries: [{ index: 0, path: 'demo.apk', size: 1024 }] },
  };

  // 1. P2P 直连下用户在 showSaveFilePicker 点击取消（AbortError）
  const resAbort = await runAppDownloadScenario({
    meta: baseMeta,
    p2pConnected: true,
    showSaveFilePicker: async () => {
      throw new DOMException('The user aborted a request.', 'AbortError');
    },
  });
  assert.equal(resAbort.swRegisterCalls, 0, '取消保存弹窗后不得降级到 Service Worker 流式下载');
  assert.equal(resAbort.swPostMessages.length, 0);
  assert.equal(resAbort.appendedToBody.length, 0, '取消保存弹窗后不得插入隐藏下载 iframe 或 a 标签');
  assert.equal(resAbort.objectURLCalls, 0, '取消保存弹窗后不得降级到 Blob 下载');
  assert.equal(resAbort.anchorClicks, 0);
  assert.equal(
    resAbort.locationObj.href,
    'https://share.example.com/s/test-token',
    '取消保存弹窗后不得误判 P2P 失败并跳转到服务端 HTTP 下载',
  );
  assert.equal(resAbort.dcInstances[0].closed, true, '取消后应关闭 DataChannel');
  assert.equal(resAbort.pcInstances[0].closed, true, '取消后应关闭 PeerConnection');
  assert.equal(resAbort.wsInstances[0].closed, true, '取消后应关闭信令 WebSocket');
  assert.equal(resAbort.dcInstances[0].sent.length, 0, '取消后不应向发布端请求文件数据');
  assert.ok(resAbort.statusEl.innerHTML.includes('已取消下载'));

  // 2. 选中文件后在 createWritable 阶段拒绝/取消权限，同样不得降级触发浏览器默认下载
  const resWritableDenied = await runAppDownloadScenario({
    meta: baseMeta,
    p2pConnected: true,
    showSaveFilePicker: async () => ({
      createWritable: async () => {
        throw new DOMException('Permission denied', 'NotAllowedError');
      },
    }),
  });
  assert.equal(resWritableDenied.swRegisterCalls, 0);
  assert.equal(resWritableDenied.appendedToBody.length, 0);
  assert.equal(resWritableDenied.locationObj.href, 'https://share.example.com/s/test-token');
  assert.equal(resWritableDenied.dcInstances[0].closed, true);
  assert.ok(resWritableDenied.statusEl.innerHTML.includes('已取消下载'));

  // 3. E2EE 中转模式下取消保存弹窗，同样应中止下载并关闭中转 WebSocket
  const vecPath = path.join(repoRoot, 'pkg', 'protocol', 'testdata', 'crypto_vectors.json');
  const v = JSON.parse(fs.readFileSync(vecPath, 'utf8'));
  const e2eeMeta = {
    unlocked: true,
    share_id: v.share_id,
    title: 'encrypted',
    kind: 'file',
    total_size: 1024,
    publisher_online: true,
    relay_enabled: true,
    e2ee_enabled: true,
    encrypted_manifest: v.expected_manifest_env_b64,
  };
  const resE2EEAbort = await runAppDownloadScenario({
    meta: e2eeMeta,
    hash: `#k=${v.content_key_b64}`,
    p2pConnected: false,
    showSaveFilePicker: async () => {
      throw new DOMException('The user aborted a request.', 'AbortError');
    },
  });
  assert.equal(resE2EEAbort.swRegisterCalls, 0);
  assert.equal(resE2EEAbort.appendedToBody.length, 0);
  assert.equal(resE2EEAbort.wsInstances.length, 2, '应建立信令 WS 与中转 WS');
  assert.equal(resE2EEAbort.wsInstances[1].closed, true, '取消后应关闭 E2EE 中转 WebSocket');
  assert.ok(resE2EEAbort.statusEl.innerHTML.includes('已取消下载'));

  // 4. 非用户取消错误（如用户手势过期触发 SecurityError）仍应正常降级到 Service Worker 流式下载
  const resSecurityFallback = await runAppDownloadScenario({
    meta: baseMeta,
    p2pConnected: true,
    autoFinishTransfer: true,
    showSaveFilePicker: async () => {
      throw new DOMException('Must be handling a user gesture to show a file picker.', 'SecurityError');
    },
  });
  assert.equal(resSecurityFallback.swRegisterCalls, 1, 'SecurityError 应允许降级到 Service Worker');
  assert.equal(resSecurityFallback.swPostMessages.length, 1);
  assert.equal(resSecurityFallback.swPostMessages[0].type, 'register-stream');
  assert.equal(resSecurityFallback.appendedToBody.length, 1);
  assert.ok(resSecurityFallback.appendedToBody[0].src.startsWith('/_mshare_stream/'));
  assert.ok(resSecurityFallback.statusEl.innerHTML.includes('sw-stream'));
});
