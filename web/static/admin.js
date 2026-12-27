(() => {
  const loginCard = document.getElementById('login-card');
  const panel = document.getElementById('panel');
  const btnLogout = document.getElementById('btn-logout');
  const loginErr = document.getElementById('login-err');

  function formatBytes(n) {
    if (!n || n <= 0) return '0 B';
    const units = ['B', 'KiB', 'MiB', 'GiB'];
    let i = 0;
    let v = n;
    while (v >= 1024 && i < units.length - 1) { v /= 1024; i++; }
    return v.toFixed(i === 0 ? 0 : 2) + ' ' + units[i];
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

  async function loadAll() {
    const ov = await api('/api/v1/admin/overview');
    if (ov.status === 401) {
      loginCard.classList.remove('hidden');
      panel.classList.add('hidden');
      btnLogout.classList.add('hidden');
      return;
    }
    loginCard.classList.add('hidden');
    panel.classList.remove('hidden');
    btnLogout.classList.remove('hidden');

    const d = ov.data;
    document.getElementById('stats-grid').innerHTML = `
      <div class="stat"><div class="label">在线节点</div><div class="val">${d.online_nodes}</div></div>
      <div class="stat"><div class="label">域数量</div><div class="val">${d.db.domain_count}</div></div>
      <div class="stat"><div class="label">活跃分享</div><div class="val">${d.db.active_share_count}</div></div>
      <div class="stat"><div class="label">过期墓碑</div><div class="val">${d.db.expired_tombstone_count}</div></div>
      <div class="stat"><div class="label">暂存文本占用</div><div class="val">${formatBytes(d.db.cached_text_bytes)}</div></div>
      <div class="stat"><div class="label">累计中转流量</div><div class="val">${formatBytes(d.relay_stats.total_bytes)}</div></div>
    `;
    document.getElementById('relay-enabled').value = String(!!d.relay.enabled);
    document.getElementById('relay-max-bytes').value = d.relay.max_file_bytes;
    document.getElementById('relay-rate-bps').value = d.relay.rate_limit_bps;
    document.getElementById('relay-conn-bps').value = d.relay.per_conn_bps;
    if (d.text_cache) {
      document.getElementById('tc-enabled').value = String(!!d.text_cache.enabled);
      document.getElementById('tc-max-bytes').value = d.text_cache.max_bytes;
      document.getElementById('tc-total-quota').value = d.text_cache.total_quota_bytes;
    }

    const nodesRes = await api('/api/v1/admin/nodes');
    document.getElementById('nodes-body').innerHTML = (nodesRes.data.nodes || []).map((n) => `
      <tr>
        <td><code>${n.node_id.slice(0, 12)}</code></td>
        <td>${escapeHtml(n.nickname)}</td>
        <td>${escapeHtml(n.platform || '-')}</td>
        <td>${escapeHtml((n.domains || []).join(', ') || '-')}</td>
        <td>${escapeHtml(n.remote_addr || '-')}</td>
      </tr>
    `).join('') || '<tr><td colspan="5" style="color:var(--muted)">暂无在线节点</td></tr>';

    const domRes = await api('/api/v1/admin/domains');
    document.getElementById('domains-body').innerHTML = (domRes.data.domains || []).map((dm) => `
      <tr>
        <td>${escapeHtml(dm.name)}</td>
        <td>${dm.has_password ? '加密域' : '无密域'}</td>
        <td>${dm.online_peers}</td>
        <td>${dm.idle_ttl_days === 0 ? '永不回收' : dm.idle_ttl_days}</td>
      </tr>
    `).join('') || '<tr><td colspan="4" style="color:var(--muted)">暂无域</td></tr>';
  }

  function escapeHtml(s) {
    return String(s || '').replace(/[&<>"']/g, (c) => ({
      '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
    }[c]));
  }

  document.getElementById('btn-login').onclick = async () => {
    loginErr.classList.add('hidden');
    const pwd = document.getElementById('admin-pwd').value;
    const res = await api('/api/v1/admin/login', {
      method: 'POST',
      body: JSON.stringify({ password: pwd }),
    });
    if (res.status !== 200) {
      loginErr.textContent = res.data?.error?.message || '登录失败';
      loginErr.classList.remove('hidden');
      return;
    }
    await loadAll();
  };

  btnLogout.onclick = async () => {
    await api('/api/v1/admin/logout', { method: 'POST' });
    await loadAll();
  };

  document.getElementById('btn-save-relay').onclick = async () => {
    const msg = document.getElementById('relay-msg');
    const res = await api('/api/v1/admin/relay', {
      method: 'PATCH',
      body: JSON.stringify({
        enabled: document.getElementById('relay-enabled').value === 'true',
        max_file_bytes: Number(document.getElementById('relay-max-bytes').value || 0),
        rate_limit_bps: Number(document.getElementById('relay-rate-bps').value || 0),
        per_conn_bps: Number(document.getElementById('relay-conn-bps').value || 0),
      }),
    });
    msg.classList.remove('hidden');
    if (res.status === 200) {
      msg.className = 'alert info';
      msg.textContent = '已保存并向在线客户端广播最新中转能力。';
      await loadAll();
    } else {
      msg.className = 'alert error';
      msg.textContent = res.data?.error?.message || '保存失败';
    }
  };

  document.getElementById('btn-save-tc').onclick = async () => {
    const msg = document.getElementById('tc-msg');
    const res = await api('/api/v1/admin/text-cache', {
      method: 'PATCH',
      body: JSON.stringify({
        enabled: document.getElementById('tc-enabled').value === 'true',
        max_bytes: Number(document.getElementById('tc-max-bytes').value || 0),
        total_quota_bytes: Number(document.getElementById('tc-total-quota').value || 0),
      }),
    });
    msg.classList.remove('hidden');
    if (res.status === 200) {
      msg.className = 'alert info';
      msg.textContent = '已保存文本暂存策略并广播最新能力。';
      await loadAll();
    } else {
      msg.className = 'alert error';
      msg.textContent = res.data?.error?.message || '保存失败';
    }
  };

  loadAll();
})();
