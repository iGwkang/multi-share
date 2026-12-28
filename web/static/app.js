(() => {
  const root = document.getElementById('root');
  const badge = document.getElementById('status-badge');
  const MC = globalThis.MShareCrypto;
  const MF = globalThis.MShareFrames;

  const MSG_META_REQ = MF.MSG_META_REQ;
  const MSG_META_RESP = MF.MSG_META_RESP;
  const MSG_CHUNK_REQ = MF.MSG_CHUNK_REQ;
  const MSG_CHUNK_DATA = MF.MSG_CHUNK_DATA;
  const MSG_ZIP_STREAM_REQ = MF.MSG_ZIP_STREAM_REQ;
  const MSG_TRANSFER_DONE = MF.MSG_TRANSFER_DONE;
  const MSG_TRANSFER_ERR = MF.MSG_TRANSFER_ERR;
  const encodeFrame = MF.encodeFrame;
  const decodeFrame = MF.decodeFrame;
  const BLOB_WARN_LIMIT = 512 * 1024 * 1024;
  const P2P_TIMEOUT_MS = 12000;
  const DEFAULT_CHUNK_SIZE = 65536;
  const LEGACY_MAX_CHUNK_SIZE = 262144;
  const MAX_CHUNK_SIZE = 1024 * 1024;
  const CHUNK_OVERHEAD = 1024;
  const WRITE_BUFFER_BYTES = 4 * 1024 * 1024;

  let accessTicket = '';
  let contentKeyBytes = null;
  let verifiedDomainName = '';
  let verifiedDomainE2EEKey = null;
  let swRegPromise = null;

  function esc(s) {
    return String(s || '').replace(/[&<>"']/g, (c) => ({
      '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
    }[c]));
  }

  function formatBytes(n) {
    if (!n || n <= 0) return '0 B';
    const units = ['B', 'KiB', 'MiB', 'GiB'];
    let i = 0; let v = n;
    while (v >= 1024 && i < units.length - 1) { v /= 1024; i++; }
    return v.toFixed(i === 0 ? 0 : 2) + ' ' + units[i];
  }

  function b64ToBytes(s) {
    const bin = atob(s);
    const out = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
    return out;
  }

  function deepLinkURL() {
    return 'multishare://open?url=' + encodeURIComponent(window.location.href);
  }

  function parseHashKey() {
    const h = window.location.hash || '';
    const m = h.match(/(?:#|&)k=([A-Za-z0-9\-_]+)/);
    if (m) {
      contentKeyBytes = MC.b64UrlToBytes(m[1]);
    }
  }

  function setBadge(text, cls) {
    badge.textContent = text;
    badge.className = 'badge ' + (cls || '');
  }

  async function apiFetch(path, opts = {}) {
    const headers = { ...(opts.headers || {}) };
    if (accessTicket) headers['Authorization'] = 'Bearer ' + accessTicket;
    if (opts.body && !headers['Content-Type']) headers['Content-Type'] = 'application/json';
    const res = await fetch(path, { credentials: 'same-origin', ...opts, headers });
    const data = await res.json().catch(() => ({}));
    return { ok: res.ok, status: res.status, data };
  }

  async function ensureSW() {
    if (!('serviceWorker' in navigator)) return null;
    if (!swRegPromise) {
      swRegPromise = navigator.serviceWorker.register('/sw.js', { scope: '/' })
        .then(() => navigator.serviceWorker.ready)
        .catch(() => null);
    }
    return swRegPromise;
  }

  function createDownloadCancelledError() {
    const err = new Error('用户取消了保存对话框');
    err.code = 'DOWNLOAD_CANCELLED';
    return err;
  }

  function isDownloadCancelledError(err) {
    return Boolean(err && err.code === 'DOWNLOAD_CANCELLED');
  }

  // 三级浏览器写入降级：File System Access API -> Service Worker ReadableStream -> Blob
  async function createStreamSink(filename, totalSize, statusEl) {
    if (window.showSaveFilePicker) {
      let handle = null;
      try {
        handle = await window.showSaveFilePicker({ suggestedName: filename });
      } catch (err) {
        if (err && err.name === 'AbortError') {
          throw createDownloadCancelledError();
        }
      }
      if (handle) {
        try {
          const writable = await handle.createWritable();
          return {
            mode: 'fs-access',
            write: (chunk) => writable.write(chunk),
            close: () => writable.close(),
            abort: () => writable.abort().catch(() => {}),
          };
        } catch (err) {
          if (err && (err.name === 'AbortError' || err.name === 'NotAllowedError')) {
            throw createDownloadCancelledError();
          }
        }
      }
    }

    const reg = await ensureSW();
    if (reg && reg.active) {
      const id = `${Date.now()}-${Math.random().toString(36).slice(2)}`;
      const channel = new MessageChannel();
      const ready = new Promise((resolve) => {
        channel.port1.onmessage = (ev) => {
          if (ev.data && ev.data.type === 'ready') resolve();
        };
      });
      reg.active.postMessage({ type: 'register-stream', id, filename, size: totalSize }, [channel.port2]);
      await ready;

      const iframe = document.createElement('iframe');
      iframe.style.display = 'none';
      iframe.src = `/_mshare_stream/${encodeURIComponent(id)}`;
      document.body.appendChild(iframe);

      return {
        mode: 'sw-stream',
        write: async (chunk) => {
          channel.port1.postMessage({ type: 'chunk', chunk }, [chunk.buffer]);
        },
        close: async () => {
          channel.port1.postMessage({ type: 'end' });
          setTimeout(() => iframe.remove(), 5000);
        },
        abort: async (msg) => {
          channel.port1.postMessage({ type: 'error', message: msg || '下载中止' });
          setTimeout(() => iframe.remove(), 1000);
        },
      };
    }

    if (totalSize > BLOB_WARN_LIMIT) {
      statusEl.innerHTML += `<div class="alert warn">当前浏览器不支持流式写入磁盘且文件超过 512 MiB，建议使用桌面 Chromium 或点击「在 Multi-Share 客户端中打开」。</div>`;
    }
    const chunks = [];
    return {
      mode: 'blob',
      write: async (chunk) => { chunks.push(chunk); },
      close: async () => { saveBlob(new Blob(chunks), filename); },
      abort: async () => { chunks.length = 0; },
    };
  }

  function renderRelayDisabledCard(reasonText) {
    setBadge('无法直连', 'err');
    const el = document.createElement('div');
    el.className = 'alert error';
    el.innerHTML = `
      <strong>${esc(reasonText || '无法建立 P2P 直连，且当前服务端未开启转发选项')}</strong>
      <p style="margin:8px 0 0;font-size:13px;">你可以尝试用客户端 App 打开（可优先走局域网直连或切换其他已开转发的服务端）；自部署管理员可在 <code>config.yaml</code> 设置 <code>relay.enabled: true</code> 或在 <code>/admin</code> 后台热开启转发。</p>
      <div class="actions">
        <a class="btn" href="${esc(deepLinkURL())}">在 Multi-Share 客户端中打开</a>
      </div>
    `;
    return el;
  }

  function renderDirectoryTree(entries) {
    const rows = entries.map((e) => {
      const parts = String(e.path || '').split(/[\\/]/).filter(Boolean);
      const depth = Math.max(0, parts.length - 1);
      const name = parts[parts.length - 1] || e.path;
      const indent = depth * 18;
      const prefix = depth > 0 ? '└ ' : '';
      return `
        <tr>
          <td style="padding-left:${10 + indent}px">${esc(prefix)}${esc(name)}</td>
          <td>${formatBytes(e.size)}</td>
          <td><button class="secondary" data-file-idx="${e.index}">下载</button></td>
        </tr>
      `;
    }).join('');
    return `
      <div class="table-wrap">
        <table><thead><tr><th>目录 / 文件</th><th>大小</th><th>操作</th></tr></thead><tbody>${rows}</tbody></table>
      </div>
      ${entries.length > 1 ? '<div class="actions"><button id="btn-dl-zip">打包下载全部 (ZIP)</button></div>' : ''}
    `;
  }

  async function renderHome() {
    const res = await apiFetch('/api/v1/public/info');
    setBadge('服务在线', 'ok');
    const d = res.data;
    root.innerHTML = `
      <h2>multi-share 自部署节点</h2>
      <div class="meta">
        <span>版本：${esc(d.server_version)}</span>
        <span>中转转发：${d.relay_enabled ? '已开启' : '已关闭（仅 P2P）'}</span>
        <span>文本暂存：${d.text_cache_enabled ? '已开启（上限 ' + formatBytes(d.text_cache_max_bytes) + '）' : '已关闭'}</span>
      </div>
      <p style="color:var(--muted);font-size:14px;">请通过分享链接 <code>/s/&lt;share_token&gt;</code> 或个人分享主页 <code>/u/&lt;public_profile_token&gt;</code> 访问内容。</p>
    `;
  }

  async function renderProfile(profileToken) {
    const res = await apiFetch('/api/v1/public/users/' + encodeURIComponent(profileToken));
    if (!res.ok) {
      setBadge('不存在', 'err');
      root.innerHTML = `<div class="alert error">${esc(res.data?.error?.message || '个人主页不存在')}</div>`;
      return;
    }
    const p = res.data;
    setBadge(p.online ? '在线' : '离线', p.online ? 'ok' : 'warn');
    const rows = (p.items || []).map((it) => `
      <tr>
        <td><a style="color:#93c5fd" href="${esc(it.share_base_url)}">${esc(it.title)}</a></td>
        <td>${esc(it.kind)}</td>
        <td>${formatBytes(it.total_size)}</td>
        <td>${it.has_passcode ? '需提取码' : '公开'}</td>
      </tr>
    `).join('') || '<tr><td colspan="4" style="color:var(--muted)">暂无公开分享条目</td></tr>';
    root.innerHTML = `
      <h2>${esc(p.nickname)} 的公开分享</h2>
      <p style="color:var(--muted);font-size:12px;">仅展示明确公开、未加密、非单独分享且未绑定有密码域的活跃条目。</p>
      <div class="table-wrap">
        <table><thead><tr><th>标题</th><th>类型</th><th>大小</th><th>访问</th></tr></thead><tbody>${rows}</tbody></table>
      </div>
    `;
  }

  function renderVerifyForm(token, meta) {
    setBadge('需要验证', 'warn');
    root.innerHTML = `
      <h2>访问校验</h2>
      <p style="color:var(--muted);font-size:13px;">该分享设置了访问保护，验证通过后将签发 15 分钟有效的访问凭证。</p>
      ${meta.passcode_required ? '<label for="f-passcode">提取码</label><input id="f-passcode" type="text" placeholder="请输入提取码" />' : ''}
      ${meta.domain_auth_required ? '<label for="f-domain">所属域名</label><input id="f-domain" type="text" placeholder="请输入域名" /><label for="f-dpwd">域密码</label><input id="f-dpwd" type="password" placeholder="请输入域密码" />' : ''}
      <div class="actions"><button id="btn-verify">验证并打开</button></div>
      <div id="verify-err" class="alert error hidden"></div>
    `;
    document.getElementById('btn-verify').onclick = async () => {
      const errEl = document.getElementById('verify-err');
      errEl.classList.add('hidden');
      try {
        const payload = {};
        if (meta.passcode_required) payload.passcode = document.getElementById('f-passcode').value;
        let derivedE2EEKey = null;
        if (meta.domain_auth_required) {
          payload.domain_name = document.getElementById('f-domain').value.trim();
          const dpwd = document.getElementById('f-dpwd').value;
          const keys = await MC.deriveDomainKeys(
            globalThis.hashwasm && globalThis.hashwasm.argon2id,
            meta.canonical_server_origin,
            payload.domain_name,
            dpwd,
          );
          payload.domain_auth_key = keys ? MC.bytesToB64Url(keys.authKey) : '';
          derivedE2EEKey = keys ? keys.e2eeKey : null;
        }
        const vr = await apiFetch('/api/v1/public/shares/' + encodeURIComponent(token) + '/verify', {
          method: 'POST',
          body: JSON.stringify(payload),
        });
        if (!vr.ok) {
          errEl.textContent = vr.data?.error?.message || '验证失败';
          errEl.classList.remove('hidden');
          return;
        }
        accessTicket = vr.data.access_ticket;
        if (derivedE2EEKey && payload.domain_name) {
          verifiedDomainName = vr.data.wrapped_domain || payload.domain_name;
          verifiedDomainE2EEKey = derivedE2EEKey;
          if (!contentKeyBytes && vr.data.wrapped_key && vr.data.share_id) {
            contentKeyBytes = await MC.unwrapDomainKey(
              verifiedDomainE2EEKey,
              vr.data.wrapped_key,
              vr.data.share_id,
              verifiedDomainName,
            );
          }
        }
        await renderShare(token);
      } catch (e) {
        errEl.textContent = e.message || String(e);
        errEl.classList.remove('hidden');
      }
    };
  }

  async function renderShare(token) {
    const res = await apiFetch('/api/v1/public/shares/' + encodeURIComponent(token));
    if (!res.ok) {
      setBadge('无法访问', 'err');
      root.innerHTML = `<div class="alert error">${esc(res.data?.error?.message || '分享不存在或已过期')}</div>`;
      return;
    }
    const meta = res.data;
    if (!meta.unlocked) {
      renderVerifyForm(token, meta);
      return;
    }

    let manifest = meta.manifest || { entries: [] };
    let displayTitle = meta.title || '未命名分享';
    if (meta.e2ee_enabled) {
      if (!contentKeyBytes && meta.wrapped_key && verifiedDomainE2EEKey) {
        try {
          contentKeyBytes = await MC.unwrapDomainKey(
            verifiedDomainE2EEKey,
            meta.wrapped_key,
            meta.share_id,
            meta.wrapped_domain || verifiedDomainName,
          );
        } catch (e) {
          setBadge('解包失败', 'err');
          root.innerHTML = `<div class="alert error">域内 E2EE 密钥解包失败：${esc(e.message)}</div>`;
          return;
        }
      }
      if (!contentKeyBytes) {
        if (meta.domain_key_unlock_available) {
          setBadge('需域密码解包', 'warn');
          root.innerHTML = `
            <h2>域内端到端加密（E2EE）解锁</h2>
            <p style="color:var(--muted);font-size:13px;">此分享为有密码域内的端到端加密条目，链接未附带 <code>#k=</code> 明文密钥。请输入所属域名与域密码在浏览器本地解包解密密钥。</p>
            <label for="f-e2ee-domain">所属域名</label>
            <input id="f-e2ee-domain" type="text" placeholder="请输入所属域名" />
            <label for="f-e2ee-dpwd">域密码</label>
            <input id="f-e2ee-dpwd" type="password" placeholder="请输入域密码" />
            <div class="actions"><button id="btn-unlock-domain-e2ee">本地解包并解密</button></div>
            <div id="e2ee-unlock-err" class="alert error hidden"></div>
          `;
          document.getElementById('btn-unlock-domain-e2ee').onclick = async () => {
            const errEl = document.getElementById('e2ee-unlock-err');
            errEl.classList.add('hidden');
            try {
              const dn = document.getElementById('f-e2ee-domain').value.trim();
              const dpwd = document.getElementById('f-e2ee-dpwd').value;
              const keys = await MC.deriveDomainKeys(
                globalThis.hashwasm && globalThis.hashwasm.argon2id,
                meta.canonical_server_origin,
                dn,
                dpwd,
              );
              if (!keys) throw new Error('请输入域密码');
              const vr = await apiFetch('/api/v1/public/shares/' + encodeURIComponent(token) + '/verify', {
                method: 'POST',
                body: JSON.stringify({
                  domain_name: dn,
                  domain_auth_key: MC.bytesToB64Url(keys.authKey),
                }),
              });
              if (!vr.ok) {
                errEl.textContent = vr.data?.error?.message || '域校验失败';
                errEl.classList.remove('hidden');
                return;
              }
              accessTicket = vr.data.access_ticket;
              verifiedDomainName = vr.data.wrapped_domain || dn;
              verifiedDomainE2EEKey = keys.e2eeKey;
              if (!vr.data.wrapped_key) {
                throw new Error('该域未包含此分享的 E2EE 密钥包裹');
              }
              contentKeyBytes = await MC.unwrapDomainKey(
                verifiedDomainE2EEKey,
                vr.data.wrapped_key,
                vr.data.share_id || meta.share_id,
                verifiedDomainName,
              );
              await renderShare(token);
            } catch (e) {
              errEl.textContent = e.message || String(e);
              errEl.classList.remove('hidden');
            }
          };
          return;
        }
        setBadge('缺少密钥', 'err');
        root.innerHTML = `<div class="alert error">此分享已开启严格端到端加密（E2EE），但当前链接缺少 <code>#k=</code> 解密密钥，无法解密查看。</div>`;
        return;
      }
      try {
        manifest = await MC.decryptManifest(contentKeyBytes, meta.share_id, meta.encrypted_manifest);
        displayTitle = manifest.title || '加密分享';
      } catch (e) {
        setBadge('解密失败', 'err');
        root.innerHTML = `<div class="alert error">端到端加密清单解密失败：${esc(e.message)}</div>`;
        return;
      }
    }

    setBadge(meta.publisher_online ? '发布端在线' : (meta.text_cached ? '已暂存' : '发布端离线'),
      meta.publisher_online || meta.text_cached ? 'ok' : 'warn');

    const expStr = meta.expires_at ? new Date(meta.expires_at).toLocaleString() : '永不过期';
    root.innerHTML = `
      <div style="display:flex;align-items:center;gap:10px;flex-wrap:wrap;margin-bottom:4px;">
        <h2 style="margin:0;">${esc(displayTitle)}</h2>
        ${meta.e2ee_enabled ? '<span class="badge e2ee no-dot">E2EE 端到端加密</span>' : ''}
      </div>
      <div class="meta">
        <span>发布者：${esc(meta.publisher_nickname || '-')}</span>
        <span>类型：${esc(meta.kind)}</span>
        <span>大小：${formatBytes(meta.total_size)}</span>
        <span>过期：${esc(expStr)}</span>
        <span>中转：${meta.relay_enabled ? '已开启' : '未开启'}</span>
      </div>
      <div id="content-area"></div>
      <div id="transfer-status"></div>
      <div class="actions">
        <a class="btn secondary" href="${esc(deepLinkURL())}">在 Multi-Share 客户端中打开</a>
      </div>
    `;

    const contentArea = document.getElementById('content-area');
    if (meta.kind === 'text' && meta.text_cached) {
      const tr = await apiFetch('/api/v1/public/shares/' + encodeURIComponent(token) + '/text');
      if (tr.ok) {
        let textBytes = b64ToBytes(tr.data.content_base64);
        if (tr.data.is_encrypted) {
          textBytes = await MC.decryptText(contentKeyBytes, meta.share_id, tr.data.mime_type, textBytes);
        }
        const txt = new TextDecoder().decode(textBytes);
        contentArea.innerHTML = `
          <pre id="cached-text"></pre>
          <div class="actions">
            <button id="btn-copy-text">复制文本</button>
            <button id="btn-save-text" class="secondary">下载为 .txt</button>
          </div>
        `;
        document.getElementById('cached-text').textContent = txt;
        const copyBtn = document.getElementById('btn-copy-text');
        copyBtn.onclick = async () => {
          try {
            await navigator.clipboard.writeText(txt);
            copyBtn.textContent = '已复制';
            setTimeout(() => { copyBtn.textContent = '复制文本'; }, 1400);
          } catch (_) {}
        };
        document.getElementById('btn-save-text').onclick = () => saveBlob(new Blob([txt], { type: 'text/plain;charset=utf-8' }), displayTitle + '.txt');
        return;
      }
    }

    if (!meta.publisher_online) {
      contentArea.innerHTML = `<div class="alert warn">发布端当前离线，请等待对方上线后刷新重试。</div>`;
      return;
    }

    const entries = manifest.entries || [];
    if (entries.length > 0) {
      contentArea.innerHTML = renderDirectoryTree(entries);
      contentArea.querySelectorAll('button[data-file-idx]').forEach((btn) => {
        btn.onclick = () => startDownload(token, meta, manifest, Number(btn.dataset.fileIdx), false);
      });
      const zipBtn = document.getElementById('btn-dl-zip');
      if (zipBtn) {
        zipBtn.onclick = () => startDownload(token, meta, manifest, null, true);
      }
    } else {
      contentArea.innerHTML = `<div class="actions"><button id="btn-dl-main">下载内容</button></div>`;
      document.getElementById('btn-dl-main').onclick = () => startDownload(token, meta, manifest, 0, false);
    }
  }

  function saveBlob(blob, filename) {
    const a = document.createElement('a');
    a.href = URL.createObjectURL(blob);
    a.download = filename || 'download';
    document.body.appendChild(a);
    a.click();
    setTimeout(() => { URL.revokeObjectURL(a.href); a.remove(); }, 3000);
  }

  function wsBaseURL() {
    const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
    return proto + '//' + window.location.host;
  }

  async function tryWebRTC(token, meta) {
    return new Promise((resolve, reject) => {
      let done = false;
      const sessionId = `${Date.now()}-${Math.random().toString(36).slice(2, 10)}`;
      const timer = setTimeout(() => finish(new Error('P2P_TIMEOUT')), P2P_TIMEOUT_MS);
      const ws = new WebSocket(`${wsBaseURL()}/api/v1/public/shares/${encodeURIComponent(token)}/signal`);
      const pc = new RTCPeerConnection({ iceServers: meta.ice_servers || [] });
      const dc = pc.createDataChannel('mshare', { ordered: true });
      dc.binaryType = 'arraybuffer';

      function finish(err, val) {
        if (done) return;
        done = true;
        clearTimeout(timer);
        if (err) {
          try { dc.close(); } catch (_) {}
          try { pc.close(); } catch (_) {}
          try { ws.close(); } catch (_) {}
          reject(err);
        } else {
          resolve(val);
        }
      }

      ws.onopen = async () => {
        if (accessTicket) {
          ws.send(JSON.stringify({ type: 'ws.auth', ticket: accessTicket }));
        }
        const offer = await pc.createOffer();
        await pc.setLocalDescription(offer);
        ws.send(JSON.stringify({
          v: 1, type: 'rtc.offer', ts: Date.now(),
          payload: { session_id: sessionId, share_id: meta.share_id, sdp: offer.sdp },
        }));
      };
      ws.onmessage = async (ev) => {
        const msg = JSON.parse(ev.data);
        if (msg.payload?.session_id && msg.payload.session_id !== sessionId) return;
        if (msg.type === 'rtc.answer') {
          await pc.setRemoteDescription({ type: 'answer', sdp: msg.payload.sdp });
        } else if (msg.type === 'rtc.ice' && msg.payload.candidate) {
          await pc.addIceCandidate(msg.payload.candidate).catch(() => {});
        } else if (msg.type === 'error') {
          finish(new Error(msg.payload?.message || '信令错误'));
        }
      };
      ws.onerror = () => finish(new Error('SIGNAL_ERROR'));
      pc.onicecandidate = (ev) => {
        if (ev.candidate && ws.readyState === WebSocket.OPEN) {
          ws.send(JSON.stringify({
            v: 1, type: 'rtc.ice', ts: Date.now(),
            payload: { session_id: sessionId, share_id: meta.share_id, candidate: ev.candidate.toJSON() },
          }));
        }
      };
      pc.onconnectionstatechange = () => {
        if (pc.connectionState === 'failed' || pc.connectionState === 'disconnected') {
          finish(new Error('ICE_FAILED'));
        }
      };
      dc.onopen = () => finish(null, { dc, pc, ws });
    });
  }

  function negotiateChunkSize(resp, opts) {
    const peerCap = (resp && resp.max_chunk_size > 0) ? resp.max_chunk_size : LEGACY_MAX_CHUNK_SIZE;
    if (opts && opts.isRelay) {
      return Math.max(DEFAULT_CHUNK_SIZE, Math.min(peerCap, LEGACY_MAX_CHUNK_SIZE));
    }
    const msgLimit = (opts && opts.maxMessageSize > 0) ? opts.maxMessageSize : LEGACY_MAX_CHUNK_SIZE;
    if (msgLimit > 0 && msgLimit < DEFAULT_CHUNK_SIZE + CHUNK_OVERHEAD) {
      return 48 * 1024;
    }
    const safeLimit = Math.floor((msgLimit - CHUNK_OVERHEAD) / 16384) * 16384;
    return Math.max(DEFAULT_CHUNK_SIZE, Math.min(peerCap, safeLimit, MAX_CHUNK_SIZE));
  }

  async function receiveViaFrames(sendBytes, setOnMessage, closeFn, meta, manifest, fileIdx, zipMode, statusEl, linkLabel, transportOpts) {
    const entry = (manifest.entries || []).find((e) => e.index === fileIdx) || { path: meta.title || 'download.bin', size: meta.total_size };
    const filename = zipMode ? ((manifest.title || meta.title || 'archive') + '.zip') : entry.path.split(/[\\/]/).pop();

    if (window.showSaveFilePicker) {
      statusEl.innerHTML = `<div class="alert info">已建立 <strong>${esc(linkLabel)}</strong>，请在弹窗中选择保存位置…</div>`;
    }
    let sink;
    try {
      sink = await createStreamSink(filename, zipMode ? 0 : entry.size, statusEl);
    } catch (err) {
      closeFn();
      throw err;
    }
    statusEl.innerHTML = `<div class="alert info">正在通过 <strong>${esc(linkLabel)}</strong>（写入：${esc(sink.mode)}）传输… <span id="dl-pct">0%</span><div class="progress"><div id="dl-bar"></div></div></div>`;
    const pctEl = document.getElementById('dl-pct');
    const barEl = document.getElementById('dl-bar');
    let received = 0;
    let streamPrefix = null;
    let chunkSize = DEFAULT_CHUNK_SIZE;
    let totalChunks = entry.size > 0 ? Math.ceil(entry.size / chunkSize) : 1;
    let writeParts = [];
    let writeBuffered = 0;
    let lastUiTime = (typeof performance !== 'undefined' && performance.now) ? performance.now() : Date.now();
    let lastSpeedTime = lastUiTime;
    let lastSpeedBytes = 0;
    let speedText = '';
    const nowMs = () => (typeof performance !== 'undefined' && performance.now) ? performance.now() : Date.now();

    async function flushWrites() {
      if (writeBuffered === 0) return;
      const parts = writeParts;
      const total = writeBuffered;
      writeParts = [];
      writeBuffered = 0;
      if (parts.length === 1) {
        await sink.write(parts[0]);
        return;
      }
      const merged = new Uint8Array(total);
      let off = 0;
      for (const p of parts) {
        merged.set(p, off);
        off += p.length;
      }
      await sink.write(merged);
    }

    function updateProgress(force) {
      const now = nowMs();
      const speedDt = now - lastSpeedTime;
      if (speedDt >= 300) {
        const bps = ((received - lastSpeedBytes) * 1000) / speedDt;
        speedText = formatBytes(Math.max(0, bps)) + '/s';
        lastSpeedTime = now;
        lastSpeedBytes = received;
      }
      if (!force && now - lastUiTime < 150) return;
      lastUiTime = now;
      if (entry.size > 0) {
        const pct = Math.min(100, Math.round((received / entry.size) * 100));
        pctEl.textContent = `${pct}% (${formatBytes(received)}${speedText ? ' · ' + speedText : ''})`;
        barEl.style.width = pct + '%';
      } else {
        pctEl.textContent = `${formatBytes(received)}${speedText ? ' · ' + speedText : ''}`;
      }
    }

    await new Promise((resolve, reject) => {
      let settled = false;
      const failOnce = async (err) => {
        if (settled) return;
        settled = true;
        writeParts = [];
        writeBuffered = 0;
        await sink.abort(err.message || String(err));
        closeFn();
        reject(err);
      };
      const queue = MF.createSerialQueue(failOnce);

      setOnMessage((rawData) => {
        queue.enqueue(async () => {
          if (settled) return;
          const buf = (typeof Blob !== 'undefined' && rawData instanceof Blob)
            ? await rawData.arrayBuffer()
            : rawData;
          const f = decodeFrame(buf);
          if (f.msgType === MSG_META_RESP) {
            const resp = JSON.parse(new TextDecoder().decode(f.payload));
            if (resp.stream_prefix) streamPrefix = MC.b64UrlToBytes(resp.stream_prefix);
            if (zipMode) {
              sendBytes(encodeFrame(MSG_ZIP_STREAM_REQ, 1, 0, 0, 0, new TextEncoder().encode(JSON.stringify({ share_id: meta.share_id }))));
            } else {
              chunkSize = negotiateChunkSize(resp, transportOpts);
              totalChunks = entry.size > 0 ? Math.ceil(entry.size / chunkSize) : 1;
              sendBytes(encodeFrame(MSG_CHUNK_REQ, 1, fileIdx, 0, 0, new TextEncoder().encode(JSON.stringify({
                share_id: meta.share_id, file_index: fileIdx, chunk_size: chunkSize,
                ranges: [{ start_chunk: 0, end_chunk: totalChunks - 1 }],
              }))));
            }
          } else if (f.msgType === MSG_CHUNK_DATA) {
            let data = f.payload;
            if (meta.e2ee_enabled) {
              const isFinal = zipMode ? false : (f.chunkIndex === totalChunks - 1);
              try {
                data = await MC.decryptChunk(contentKeyBytes, streamPrefix, meta.share_id, f.fileIndex, f.chunkIndex, isFinal, data);
              } catch (e) {
                if (zipMode) {
                  data = await MC.decryptChunk(contentKeyBytes, streamPrefix, meta.share_id, f.fileIndex, f.chunkIndex, true, f.payload);
                } else {
                  throw e;
                }
              }
            }
            writeParts.push(data);
            writeBuffered += data.length;
            if (writeBuffered >= WRITE_BUFFER_BYTES) {
              await flushWrites();
            }
            received += data.length;
            updateProgress(false);
          } else if (f.msgType === MSG_TRANSFER_DONE) {
            await flushWrites();
            await sink.close();
            updateProgress(true);
            pctEl.textContent = '100% 完成' + (entry.size > 0 ? ` (${formatBytes(received)})` : '');
            barEl.style.width = '100%';
            settled = true;
            closeFn();
            resolve();
          } else if (f.msgType === MSG_TRANSFER_ERR) {
            const errObj = JSON.parse(new TextDecoder().decode(f.payload));
            throw new Error(errObj.message || errObj.code);
          }
        });
      });
      try {
        sendBytes(encodeFrame(MSG_META_REQ, 1, 0, 0, 0, new TextEncoder().encode(JSON.stringify({ share_id: meta.share_id }))));
      } catch (err) {
        failOnce(err);
      }
    });
  }

  async function startDownload(token, meta, manifest, fileIdx, zipMode) {
    const statusEl = document.getElementById('transfer-status');
    statusEl.innerHTML = `<div class="alert info">正在尝试 P2P 直连…（最长 12s）</div>`;
    try {
      const rtc = await tryWebRTC(token, meta);
      const closeRTC = () => {
        try { rtc.dc.close(); } catch (_) {}
        try { rtc.pc.close(); } catch (_) {}
        try { rtc.ws.close(); } catch (_) {}
      };
      const maxMsg = (rtc.pc.sctp && rtc.pc.sctp.maxMessageSize) ? rtc.pc.sctp.maxMessageSize : 0;
      await receiveViaFrames(
        (b) => rtc.dc.send(b),
        (fn) => { rtc.dc.onmessage = (ev) => fn(ev.data); },
        closeRTC,
        meta, manifest, fileIdx || 0, zipMode, statusEl, 'WebRTC P2P 直连',
        { maxMessageSize: maxMsg },
      );
      return;
    } catch (err) {
      if (isDownloadCancelledError(err)) {
        statusEl.innerHTML = `<div class="alert info">已取消下载</div>`;
        return;
      }
      // P2P 失败，按服务端转发策略降级
    }

    if (!meta.relay_enabled) {
      statusEl.innerHTML = '';
      statusEl.appendChild(renderRelayDisabledCard('无法建立 P2P 直连，且当前服务端未开启转发选项'));
      return;
    }

    if (!meta.e2ee_enabled) {
      statusEl.innerHTML = `<div class="alert warn">直连未成功，正在切换服务端流式中转下载…</div>`;
      const q = zipMode ? '?zip=1' : `?file_idx=${fileIdx || 0}`;
      window.location.href = `/api/v1/public/shares/${encodeURIComponent(token)}/download${q}`;
      return;
    }

    statusEl.innerHTML = `<div class="alert warn">直连未成功，正在通过服务端中转建立 E2EE 密文隧道…</div>`;
    const sr = await apiFetch(`/api/v1/public/shares/${encodeURIComponent(token)}/relay-sessions`, { method: 'POST' });
    if (!sr.ok) {
      statusEl.innerHTML = '';
      statusEl.appendChild(renderRelayDisabledCard(sr.data?.error?.message));
      return;
    }
    let ws = null;
    const closeWS = () => {
      try { if (ws) ws.close(); } catch (_) {}
    };
    try {
      ws = new WebSocket(`${wsBaseURL()}${sr.data.ws_path}`);
      ws.binaryType = 'arraybuffer';
      let onMsg = null;
      const earlyFrames = [];
      await new Promise((resolve, reject) => {
        ws.onopen = () => ws.send(JSON.stringify({ type: 'relay.auth', ticket: sr.data.receiver_ticket }));
        ws.onmessage = (ev) => {
          if (typeof ev.data === 'string') {
            const ctrl = JSON.parse(ev.data);
            if (ctrl.ok) resolve();
            else reject(new Error(ctrl.error?.message || '中转鉴权失败'));
            return;
          }
          if (onMsg) onMsg(ev.data);
          else earlyFrames.push(ev.data);
        };
        ws.onerror = () => reject(new Error('中转连接失败'));
      });
      await receiveViaFrames(
        (b) => ws.send(b),
        (fn) => {
          onMsg = fn;
          while (earlyFrames.length > 0) fn(earlyFrames.shift());
        },
        closeWS,
        meta, manifest, fileIdx || 0, zipMode, statusEl, '服务端 E2EE 中转',
        { isRelay: true },
      );
    } catch (err) {
      closeWS();
      if (isDownloadCancelledError(err)) {
        statusEl.innerHTML = `<div class="alert info">已取消下载</div>`;
        return;
      }
      statusEl.innerHTML = `<div class="alert error">中转下载失败：${esc(err.message || String(err))}</div>`;
    }
  }

  async function init() {
    parseHashKey();
    const p = window.location.pathname;
    if (p.startsWith('/s/')) {
      await renderShare(decodeURIComponent(p.slice(3)));
    } else if (p.startsWith('/u/')) {
      await renderProfile(decodeURIComponent(p.slice(3)));
    } else {
      await renderHome();
    }
  }

  init().catch((err) => {
    setBadge('错误', 'err');
    root.innerHTML = `<div class="alert error">${esc(err.message || String(err))}</div>`;
  });
})();
