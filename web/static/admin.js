(() => {
  const loginWrap = document.getElementById('login-wrap');
  const panel = document.getElementById('panel');
  const syncBar = document.getElementById('sync-bar');
  const liveDot = document.getElementById('live-dot');
  const lastUpdatedEl = document.getElementById('last-updated');
  const btnAutoRefresh = document.getElementById('btn-auto-refresh');
  const btnRefresh = document.getElementById('btn-refresh');
  const btnLogout = document.getElementById('btn-logout');
  const versionPill = document.getElementById('server-version-pill');
  const loginForm = document.getElementById('login-form');
  const pwdInput = document.getElementById('admin-pwd');
  const btnTogglePwd = document.getElementById('btn-toggle-pwd');
  const btnLogin = document.getElementById('btn-login');
  const loginErr = document.getElementById('login-err');

  const relayEnabledEl = document.getElementById('relay-enabled');
  const relayMaxEl = document.getElementById('relay-max-bytes');
  const relayMaxUnitEl = document.getElementById('relay-max-bytes-unit');
  const relayRateEl = document.getElementById('relay-rate-bps');
  const relayRateUnitEl = document.getElementById('relay-rate-bps-unit');
  const relayConnEl = document.getElementById('relay-conn-bps');
  const relayConnUnitEl = document.getElementById('relay-conn-bps-unit');
  const relaySessEl = document.getElementById('relay-max-sessions');
  const btnSaveRelay = document.getElementById('btn-save-relay');
  const btnResetRelay = document.getElementById('btn-reset-relay');
  const relayDirtyEl = document.getElementById('relay-dirty');
  const relayMsg = document.getElementById('relay-msg');

  const tcEnabledEl = document.getElementById('tc-enabled');
  const tcMaxEl = document.getElementById('tc-max-bytes');
  const tcMaxUnitEl = document.getElementById('tc-max-bytes-unit');
  const tcQuotaEl = document.getElementById('tc-total-quota');
  const tcQuotaUnitEl = document.getElementById('tc-total-quota-unit');
  const btnSaveTc = document.getElementById('btn-save-tc');
  const btnResetTc = document.getElementById('btn-reset-tc');
  const tcDirtyEl = document.getElementById('tc-dirty');
  const tcMsg = document.getElementById('tc-msg');

  const nodesFilterEl = document.getElementById('nodes-filter');
  const domainsFilterEl = document.getElementById('domains-filter');

  let serverRelayState = null;
  let serverTcState = null;
  let relayDirty = false;
  let tcDirty = false;
  let cachedNodes = [];
  let cachedDomains = [];
  let autoRefresh = true;
  let pollTimer = null;

  const BYTE_UNITS = [1073741824, 1048576, 1024, 1];
  const SPEED_UNITS = [1048576, 1024, 1];

  function escapeHtml(s) {
    return String(s ?? '').replace(/[&<>"']/g, (c) => ({
      '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
    }[c]));
  }

  function formatBytes(n) {
    if (!n || n <= 0) return '0 B';
    const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
    let i = 0;
    let v = Number(n);
    while (v >= 1024 && i < units.length - 1) { v /= 1024; i++; }
    const formatted = i === 0 ? String(Math.round(v)) : Number(v.toFixed(2)).toString();
    return `${formatted} ${units[i]}`;
  }

  function formatTime(ms) {
    if (!ms || ms <= 0) return '-';
    try {
      return new Date(ms).toLocaleString('zh-CN', {
        month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit',
        hour12: false,
      });
    } catch (_) {
      return '-';
    }
  }

  // 智能挑选最整洁的单位回显字节数，不丢失任何精度
  function setScaledValue(inputEl, unitEl, rawBytes, allowedUnits, defaultUnit) {
    const n = Number(rawBytes || 0);
    if (!Number.isFinite(n) || n <= 0) {
      inputEl.value = '0';
      unitEl.value = String(defaultUnit);
      return;
    }
    let chosen = 1;
    for (const u of allowedUnits) {
      if (n >= u && n % u === 0) {
        chosen = u;
        break;
      }
    }
    unitEl.value = String(chosen);
    inputEl.value = String(n / chosen);
  }

  function readScaledBytes(inputEl, unitEl) {
    const raw = Number(inputEl.value);
    const mult = Number(unitEl.value || 1);
    if (!Number.isFinite(raw) || raw <= 0) return 0;
    return Math.round(raw * mult);
  }

  function updateByteHint(hintId, bytes, suffix = '') {
    const el = document.getElementById(hintId);
    if (!el) return;
    if (!bytes || bytes <= 0) {
      el.textContent = '当前：不限制（0）';
      return;
    }
    el.textContent = `= ${formatBytes(bytes)}${suffix}（${bytes.toLocaleString('zh-CN')} B${suffix}）`;
  }

  function syncRelayUI() {
    const enabled = relayEnabledEl.checked;
    const banner = document.getElementById('relay-toggle-banner');
    const title = document.getElementById('relay-toggle-title');
    const desc = document.getElementById('relay-toggle-desc');
    const badge = document.getElementById('relay-status-badge');
    const fields = document.getElementById('relay-fields');

    banner.classList.toggle('is-on', enabled);
    fields.classList.toggle('is-dimmed', !enabled);
    badge.className = enabled ? 'badge ok' : 'badge';
    badge.textContent = enabled ? '已开启' : '已关闭';
    title.textContent = enabled ? '已开启服务端中转兜底' : '已关闭（仅允许 P2P 直连）';
    desc.textContent = enabled
      ? 'P2P 直连失败时将自动降级经由服务端零落盘中转（受下方配额与限速保护）。'
      : '关闭状态下不消耗服务端转发带宽，P2P 失败时将直接提示客户端。';

    updateByteHint('relay-max-bytes-hint', readScaledBytes(relayMaxEl, relayMaxUnitEl));
    updateByteHint('relay-rate-bps-hint', readScaledBytes(relayRateEl, relayRateUnitEl), '/s');
    updateByteHint('relay-conn-bps-hint', readScaledBytes(relayConnEl, relayConnUnitEl), '/s');

    const sess = Math.max(0, Math.floor(Number(relaySessEl.value || 0)));
    document.getElementById('relay-max-sessions-hint').textContent =
      sess === 0 ? '当前：不限制并发会话数（0）' : `同时最多允许 ${sess} 路中转连接`;
  }

  function syncTcUI() {
    const enabled = tcEnabledEl.checked;
    const banner = document.getElementById('tc-toggle-banner');
    const title = document.getElementById('tc-toggle-title');
    const desc = document.getElementById('tc-toggle-desc');
    const badge = document.getElementById('tc-status-badge');
    const fields = document.getElementById('tc-fields');

    banner.classList.toggle('is-on', enabled);
    fields.classList.toggle('is-dimmed', !enabled);
    badge.className = enabled ? 'badge ok' : 'badge';
    badge.textContent = enabled ? '已开启' : '已关闭';
    title.textContent = enabled ? '已开启（发布端离线仍可读）' : '已关闭（仅 P2P / 中转获取）';
    desc.textContent = enabled
      ? '符合单条上限的纯文本分享将在有效期内暂存于服务端，离线也可随时查看。'
      : '服务端不再缓存纯文本内容，接收端仅在发布端在线时可拉取文本。';

    updateByteHint('tc-max-bytes-hint', readScaledBytes(tcMaxEl, tcMaxUnitEl));
    updateByteHint('tc-total-quota-hint', readScaledBytes(tcQuotaEl, tcQuotaUnitEl));
  }

  function setRelayDirty(dirty) {
    relayDirty = dirty;
    relayDirtyEl.classList.toggle('hidden', !dirty);
    btnResetRelay.disabled = !dirty;
  }

  function setTcDirty(dirty) {
    tcDirty = dirty;
    tcDirtyEl.classList.toggle('hidden', !dirty);
    btnResetTc.disabled = !dirty;
  }

  function hydrateRelayForm(r) {
    serverRelayState = {
      enabled: Boolean(r?.enabled),
      max_file_bytes: Number(r?.max_file_bytes ?? 0),
      rate_limit_bps: Number(r?.rate_limit_bps ?? 0),
      per_conn_bps: Number(r?.per_conn_bps ?? 0),
      max_concurrent_sessions: Number(r?.max_concurrent_sessions ?? 0),
    };
    relayEnabledEl.checked = serverRelayState.enabled;
    setScaledValue(relayMaxEl, relayMaxUnitEl, serverRelayState.max_file_bytes, BYTE_UNITS, 1073741824);
    setScaledValue(relayRateEl, relayRateUnitEl, serverRelayState.rate_limit_bps, SPEED_UNITS, 1048576);
    setScaledValue(relayConnEl, relayConnUnitEl, serverRelayState.per_conn_bps, SPEED_UNITS, 1048576);
    relaySessEl.value = String(serverRelayState.max_concurrent_sessions);
    setRelayDirty(false);
    syncRelayUI();
  }

  function hydrateTcForm(tc) {
    serverTcState = {
      enabled: Boolean(tc?.enabled),
      max_bytes: Number(tc?.max_bytes ?? 0),
      total_quota_bytes: Number(tc?.total_quota_bytes ?? 0),
    };
    tcEnabledEl.checked = serverTcState.enabled;
    setScaledValue(tcMaxEl, tcMaxUnitEl, serverTcState.max_bytes, SPEED_UNITS, 1048576);
    setScaledValue(tcQuotaEl, tcQuotaUnitEl, serverTcState.total_quota_bytes, BYTE_UNITS, 1048576);
    setTcDirty(false);
    syncTcUI();
  }

  function renderQuotaMeter(usedBytes, itemCount, totalQuotaBytes) {
    const textEl = document.getElementById('tc-quota-text');
    const fillEl = document.getElementById('tc-quota-fill');
    if (!totalQuotaBytes || totalQuotaBytes <= 0) {
      textEl.textContent = `${formatBytes(usedBytes)}（${itemCount} 条）/ 不限配额`;
      fillEl.style.width = usedBytes > 0 ? '8%' : '0%';
      return;
    }
    const pct = Math.min(100, Math.round((usedBytes / totalQuotaBytes) * 100));
    textEl.textContent = `${formatBytes(usedBytes)} / ${formatBytes(totalQuotaBytes)}（${pct}% · ${itemCount} 条）`;
    fillEl.style.width = `${pct}%`;
  }

  function renderNodesTable() {
    const q = (nodesFilterEl.value || '').trim().toLowerCase();
    const list = cachedNodes.filter((n) => {
      if (!q) return true;
      const hay = `${n.node_id} ${n.nickname} ${n.platform} ${(n.domains || []).join(' ')} ${n.remote_addr}`.toLowerCase();
      return hay.includes(q);
    });
    document.getElementById('nodes-count').textContent = String(cachedNodes.length);
    const tbody = document.getElementById('nodes-body');
    if (list.length === 0) {
      tbody.innerHTML = `<tr><td colspan="6"><div class="empty-state">${cachedNodes.length === 0 ? '当前暂无在线客户端节点' : '没有匹配筛选条件的在线节点'}</div></td></tr>`;
      return;
    }
    tbody.innerHTML = list.map((n) => {
      const domainsHtml = (n.domains || []).length > 0
        ? `<div class="chip-list">${n.domains.map((dn) => `<span class="mini-chip">${escapeHtml(dn)}</span>`).join('')}</div>`
        : '<span style="color:var(--muted)">未加入域</span>';
      return `
        <tr>
          <td>
            <button type="button" class="mono-btn" data-copy-id="${escapeHtml(n.node_id)}" title="点击复制完整 NodeID">
              ${escapeHtml((n.node_id || '').slice(0, 14))}…
            </button>
          </td>
          <td><strong>${escapeHtml(n.nickname || '-')}</strong></td>
          <td><span class="mini-chip">${escapeHtml(n.platform || '-')}</span></td>
          <td>${domainsHtml}</td>
          <td style="font-family:var(--font-mono);font-size:12px;color:var(--text-secondary)">${escapeHtml(n.remote_addr || '-')}</td>
          <td style="color:var(--text-secondary);font-variant-numeric:tabular-nums">${escapeHtml(formatTime(n.joined_at))}</td>
        </tr>
      `;
    }).join('');

    tbody.querySelectorAll('button[data-copy-id]').forEach((btn) => {
      btn.onclick = async () => {
        const fullId = btn.dataset.copyId || '';
        try {
          await navigator.clipboard.writeText(fullId);
          const orig = btn.textContent;
          btn.textContent = '已复制';
          setTimeout(() => { btn.textContent = orig; }, 1200);
        } catch (_) {}
      };
    });
  }

  function renderDomainsTable() {
    const q = (domainsFilterEl.value || '').trim().toLowerCase();
    const list = cachedDomains.filter((dm) => !q || String(dm.name || '').toLowerCase().includes(q));
    document.getElementById('domains-count').textContent = String(cachedDomains.length);
    const tbody = document.getElementById('domains-body');
    if (list.length === 0) {
      tbody.innerHTML = `<tr><td colspan="5"><div class="empty-state">${cachedDomains.length === 0 ? '当前服务端暂无已注册域' : '没有匹配筛选条件的域'}</div></td></tr>`;
      return;
    }
    tbody.innerHTML = list.map((dm) => `
      <tr>
        <td><strong>${escapeHtml(dm.name)}</strong></td>
        <td><span class="badge ${dm.has_password ? 'e2ee' : ''} no-dot">${dm.has_password ? '加密域（需密码）' : '公开无密域'}</span></td>
        <td style="font-variant-numeric:tabular-nums">${dm.online_peers > 0 ? `<span class="badge ok">${dm.online_peers} 人在线</span>` : '<span style="color:var(--muted)">0</span>'}</td>
        <td style="color:var(--text-secondary);font-variant-numeric:tabular-nums">${dm.idle_ttl_days === 0 ? '永不回收' : `${dm.idle_ttl_days} 天空闲回收`}</td>
        <td style="color:var(--text-secondary);font-variant-numeric:tabular-nums">${escapeHtml(formatTime(dm.last_active_at))}</td>
      </tr>
    `).join('');
  }

  async function api(path, opts = {}) {
    const res = await fetch(path, {
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', ...(opts.headers || {}) },
      ...opts,
    });
    const data = await res.json().catch(() => ({}));
    return { status: res.status, data };
  }

  function setLoggedOutView() {
    stopPolling();
    loginWrap.classList.remove('hidden');
    panel.classList.add('hidden');
    syncBar.classList.add('hidden');
    btnLogout.classList.add('hidden');
    pwdInput.focus();
  }

  function setLoggedInView() {
    loginWrap.classList.add('hidden');
    panel.classList.remove('hidden');
    syncBar.classList.remove('hidden');
    btnLogout.classList.remove('hidden');
    startPolling();
  }

  function renderKPIs(d) {
    const db = d.db || {};
    const rs = d.relay_stats || {};
    const activeSessions = Number(rs.active_sessions || 0);
    const totalSessions = Number(rs.total_sessions || 0);
    const cachedCount = Number(db.cached_text_count || 0);

    document.getElementById('stats-grid').innerHTML = `
      <div class="kpi-card">
        <div class="kpi-top">
          <span class="kpi-label">在线节点</span>
          <span class="kpi-icon green" aria-hidden="true">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="12" cy="12" r="3"/><path d="M19.4 15a8 8 0 0 0 0-6"/><path d="M4.6 9a8 8 0 0 0 0 6"/></svg>
          </span>
        </div>
        <div class="kpi-val">${Number(d.online_nodes || 0)}</div>
        <div class="kpi-sub">已认证控制面长连接</div>
      </div>

      <div class="kpi-card">
        <div class="kpi-top">
          <span class="kpi-label">域数量</span>
          <span class="kpi-icon" aria-hidden="true">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect x="3" y="3" width="7" height="7" rx="1"/><rect x="14" y="3" width="7" height="7" rx="1"/><rect x="14" y="14" width="7" height="7" rx="1"/><rect x="3" y="14" width="7" height="7" rx="1"/></svg>
          </span>
        </div>
        <div class="kpi-val">${Number(db.domain_count || 0)}</div>
        <div class="kpi-sub">${d.domain_allow_public_create === false ? '仅允许白名单域' : '允许自由创建域'}</div>
      </div>

      <div class="kpi-card">
        <div class="kpi-top">
          <span class="kpi-label">活跃分享</span>
          <span class="kpi-icon indigo" aria-hidden="true">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M4 12v8a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-8"/><polyline points="16 6 12 2 8 6"/><line x1="12" y1="2" x2="12" y2="15"/></svg>
          </span>
        </div>
        <div class="kpi-val">${Number(db.active_share_count || 0)}</div>
        <div class="kpi-sub">当前可访问有效条目</div>
      </div>

      <div class="kpi-card">
        <div class="kpi-top">
          <span class="kpi-label">过期墓碑</span>
          <span class="kpi-icon amber" aria-hidden="true">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="12" cy="12" r="10"/><polyline points="12 6 12 12 16 14"/></svg>
          </span>
        </div>
        <div class="kpi-val">${Number(db.expired_tombstone_count || 0)}</div>
        <div class="kpi-sub">支持原链接一键续期</div>
      </div>

      <div class="kpi-card">
        <div class="kpi-top">
          <span class="kpi-label">暂存文本占用</span>
          <span class="kpi-icon" aria-hidden="true">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/><polyline points="14 2 14 8 20 8"/></svg>
          </span>
        </div>
        <div class="kpi-val">${formatBytes(db.cached_text_bytes)}</div>
        <div class="kpi-sub">共 ${cachedCount} 条已暂存文本</div>
      </div>

      <div class="kpi-card">
        <div class="kpi-top">
          <span class="kpi-label">累计中转流量</span>
          <span class="kpi-icon green" aria-hidden="true">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><polyline points="17 1 21 5 17 9"/><path d="M3 11V9a4 4 0 0 1 4-4h14"/><polyline points="7 23 3 19 7 15"/><path d="M21 13v2a4 4 0 0 1-4 4H3"/></svg>
          </span>
        </div>
        <div class="kpi-val">${formatBytes(rs.total_bytes)}</div>
        <div class="kpi-sub">活跃 ${activeSessions} 路 · 累计 ${totalSessions} 次会话</div>
      </div>
    `;

    const capsEl = document.getElementById('server-caps-pills');
    const pills = [];
    if (typeof d.stun_enabled === 'boolean') {
      pills.push(`<span class="badge ${d.stun_enabled ? 'ok' : ''}">内置 STUN：${d.stun_enabled ? '已启用' : '已关闭'}</span>`);
    }
    pills.push(`<span class="badge ${d.relay?.enabled ? 'ok' : ''}">中转：${d.relay?.enabled ? '开启' : '仅 P2P'}</span>`);
    pills.push(`<span class="badge ${d.text_cache?.enabled ? 'ok' : ''}">文本暂存：${d.text_cache?.enabled ? '开启' : '关闭'}</span>`);
    capsEl.innerHTML = pills.join('');
  }

  async function loadAll(forceHydrateForms = false) {
    const [ov, pub] = await Promise.all([
      api('/api/v1/admin/overview'),
      api('/api/v1/public/info'),
    ]);
    if (pub.status === 200 && pub.data?.server_version) {
      versionPill.textContent = `v${pub.data.server_version}`;
      versionPill.classList.remove('hidden');
    }
    if (ov.status === 401) {
      setLoggedOutView();
      return;
    }
    setLoggedInView();

    const d = ov.data || {};
    renderKPIs(d);
    if (forceHydrateForms || !relayDirty) {
      hydrateRelayForm(d.relay || {});
    }
    if (forceHydrateForms || !tcDirty) {
      hydrateTcForm(d.text_cache || {});
    }
    renderQuotaMeter(
      Number(d.db?.cached_text_bytes || 0),
      Number(d.db?.cached_text_count || 0),
      Number(d.text_cache?.total_quota_bytes || 0),
    );

    const [nodesRes, domRes] = await Promise.all([
      api('/api/v1/admin/nodes'),
      api('/api/v1/admin/domains'),
    ]);
    cachedNodes = nodesRes.data?.nodes || [];
    cachedDomains = domRes.data?.domains || [];
    renderNodesTable();
    renderDomainsTable();

    const now = new Date();
    lastUpdatedEl.textContent = `更新于 ${now.toLocaleTimeString('zh-CN', { hour12: false })}`;
  }

  function startPolling() {
    stopPolling();
    if (!autoRefresh) return;
    pollTimer = setInterval(() => {
      if (document.visibilityState === 'visible') {
        loadAll(false).catch(() => {});
      }
    }, 10000);
  }

  function stopPolling() {
    if (pollTimer) {
      clearInterval(pollTimer);
      pollTimer = null;
    }
  }

  // 登录表单提交（支持 Enter 键与密码管理器）
  loginForm.onsubmit = async (ev) => {
    ev.preventDefault();
    loginErr.classList.add('hidden');
    btnLogin.disabled = true;
    btnLogin.textContent = '登录中…';
    try {
      const res = await api('/api/v1/admin/login', {
        method: 'POST',
        body: JSON.stringify({ password: pwdInput.value }),
      });
      if (res.status !== 200) {
        loginErr.textContent = res.data?.error?.message || '口令验证失败，请检查后重试';
        loginErr.classList.remove('hidden');
        return;
      }
      pwdInput.value = '';
      await loadAll(true);
    } finally {
      btnLogin.disabled = false;
      btnLogin.textContent = '登录管理后台';
    }
  };

  btnTogglePwd.onclick = () => {
    pwdInput.type = pwdInput.type === 'password' ? 'text' : 'password';
    pwdInput.focus();
  };

  btnLogout.onclick = async () => {
    await api('/api/v1/admin/logout', { method: 'POST' });
    setLoggedOutView();
  };

  btnRefresh.onclick = async () => {
    btnRefresh.disabled = true;
    btnRefresh.textContent = '刷新中…';
    try {
      await loadAll(false);
    } finally {
      btnRefresh.disabled = false;
      btnRefresh.textContent = '刷新';
    }
  };

  btnAutoRefresh.onclick = () => {
    autoRefresh = !autoRefresh;
    btnAutoRefresh.textContent = autoRefresh ? '自动刷新：开' : '自动刷新：关';
    liveDot.classList.toggle('paused', !autoRefresh);
    if (autoRefresh) startPolling();
    else stopPolling();
  };

  // 中转策略交互绑定
  for (const el of [relayEnabledEl, relayMaxEl, relayMaxUnitEl, relayRateEl, relayRateUnitEl, relayConnEl, relayConnUnitEl, relaySessEl]) {
    el.addEventListener('input', () => {
      syncRelayUI();
      setRelayDirty(true);
    });
    el.addEventListener('change', () => {
      syncRelayUI();
      setRelayDirty(true);
    });
  }

  btnResetRelay.onclick = () => {
    if (serverRelayState) hydrateRelayForm(serverRelayState);
    relayMsg.classList.add('hidden');
  };

  btnSaveRelay.onclick = async () => {
    btnSaveRelay.disabled = true;
    btnSaveRelay.textContent = '保存中…';
    relayMsg.classList.add('hidden');
    try {
      const payload = {
        enabled: relayEnabledEl.checked,
        max_file_bytes: readScaledBytes(relayMaxEl, relayMaxUnitEl),
        rate_limit_bps: readScaledBytes(relayRateEl, relayRateUnitEl),
        per_conn_bps: readScaledBytes(relayConnEl, relayConnUnitEl),
        max_concurrent_sessions: Math.max(0, Math.floor(Number(relaySessEl.value || 0))),
      };
      const res = await api('/api/v1/admin/relay', {
        method: 'PATCH',
        body: JSON.stringify(payload),
      });
      relayMsg.classList.remove('hidden');
      if (res.status === 200) {
        relayMsg.className = 'alert success';
        relayMsg.textContent = '中转转发策略已保存并即时广播至所有在线客户端。';
        await loadAll(true);
      } else {
        relayMsg.className = 'alert error';
        relayMsg.textContent = res.data?.error?.message || '保存失败，请检查参数后重试。';
      }
    } finally {
      btnSaveRelay.disabled = false;
      btnSaveRelay.textContent = '保存并生效';
    }
  };

  // 纯文本暂存策略交互绑定
  for (const el of [tcEnabledEl, tcMaxEl, tcMaxUnitEl, tcQuotaEl, tcQuotaUnitEl]) {
    el.addEventListener('input', () => {
      syncTcUI();
      setTcDirty(true);
    });
    el.addEventListener('change', () => {
      syncTcUI();
      setTcDirty(true);
    });
  }

  btnResetTc.onclick = () => {
    if (serverTcState) hydrateTcForm(serverTcState);
    tcMsg.classList.add('hidden');
  };

  btnSaveTc.onclick = async () => {
    btnSaveTc.disabled = true;
    btnSaveTc.textContent = '保存中…';
    tcMsg.classList.add('hidden');
    try {
      const payload = {
        enabled: tcEnabledEl.checked,
        max_bytes: readScaledBytes(tcMaxEl, tcMaxUnitEl),
        total_quota_bytes: readScaledBytes(tcQuotaEl, tcQuotaUnitEl),
      };
      const res = await api('/api/v1/admin/text-cache', {
        method: 'PATCH',
        body: JSON.stringify(payload),
      });
      tcMsg.classList.remove('hidden');
      if (res.status === 200) {
        tcMsg.className = 'alert success';
        tcMsg.textContent = '纯文本暂存策略已保存并即时广播至所有在线客户端。';
        await loadAll(true);
      } else {
        tcMsg.className = 'alert error';
        tcMsg.textContent = res.data?.error?.message || '保存失败，请检查参数后重试。';
      }
    } finally {
      btnSaveTc.disabled = false;
      btnSaveTc.textContent = '保存文本暂存策略';
    }
  };

  nodesFilterEl.addEventListener('input', renderNodesTable);
  domainsFilterEl.addEventListener('input', renderDomainsTable);

  loadAll(true).catch(() => {});
})();
