const state = { data: null, quota: null, view: 'endpoint' };
let logsSignature = '';

const $ = (selector) => document.querySelector(selector);
const $$ = (selector) => [...document.querySelectorAll(selector)];

async function loadStatus() {
  const response = await fetch('/api/status', { cache: 'no-store' });
  if (!response.ok) throw new Error('Unable to load router status');
  state.data = await response.json();
  await loadQuota();
  render();
}

async function loadQuota() {
  const response = await fetch('/api/quota', { cache: 'no-store' });
  if (!response.ok) throw new Error('Unable to load quota');
  state.quota = await response.json();
}

async function loadLogs() {
  const response = await fetch('/api/logs', { cache: 'no-store' });
  if (!response.ok) throw new Error('Unable to load proxy logs');
  const payload = await response.json();
  const logs = payload.logs || [];
  const signature = JSON.stringify(logs);
  if (signature === logsSignature) return;
  logsSignature = signature;
  if (state.data) state.data.logs = logs;
  renderLogs();
}

function accountStatus(account) {
  if (account.disabled) return ['Disabled', 'danger'];
  if (account.blocked) return ['Blocked this cycle', 'warn'];
  if (account.current) return ['Active', ''];
  return ['Available', ''];
}

function render() {
  if (!state.data) return;
  $('#endpoint-value').textContent = state.data.endpoint;
  $('#current-account').textContent = state.data.current_account || '—';
  $('#current-cycle').textContent = state.data.cycle;
  $('#provider-count').textContent = state.data.accounts.length;
  renderAccounts();
  renderQuota();
  renderLogs();
}

function renderAccounts() {
  const list = $('#accounts-list');
  if (!state.data.accounts.length) {
    list.innerHTML = '<div class="empty">No Codex accounts configured.</div>';
    return;
  }
  list.innerHTML = state.data.accounts.map((account) => {
    const [label, kind] = accountStatus(account);
    const configured = account.token_configured ? 'Token configured' : 'Token missing';
    const identity = account.email ? `${escapeHtml(account.email)} · ` : '';
    const action = account.current ? '<span class="account-current">Current</span>' : `<button class="button secondary force-account" data-account-id="${escapeHtml(account.id)}">Force use</button>`;
    return `<div class="account-row" draggable="true" data-account-id="${escapeHtml(account.id)}"><div class="account-main"><span class="drag-handle" title="Drag to reorder">⋮⋮</span><div class="account-avatar">${escapeHtml(account.id.slice(0, 1).toUpperCase())}</div><div><div class="account-name">${identity}Account ${escapeHtml(account.id)}</div><div class="account-meta">${configured} · Cycle ${state.data.cycle}</div></div></div><div class="account-actions"><button class="button secondary reauth-account" data-account-id="${escapeHtml(account.id)}">Re-authenticate</button>${action}<button class="button remove-account" data-account-id="${escapeHtml(account.id)}">Remove</button><span class="status-pill ${kind}">${label}</span></div></div>`;
  }).join('');
  $$('.reauth-account').forEach((button) => button.addEventListener('click', async () => {
    const response = await fetch(`/api/auth/start?account_id=${encodeURIComponent(button.dataset.accountId)}`, { cache: 'no-store' });
    if (!response.ok) { alert('OAuth re-authentication is unavailable.'); return; }
    const payload = await response.json();
    window.open(payload.authorization_url, '_blank', 'noopener,noreferrer');
  }));
  $$('.force-account').forEach((button) => button.addEventListener('click', async () => {
    const response = await fetch('/api/accounts/force', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ id: button.dataset.accountId }) });
    if (!response.ok) { alert('This account is unavailable. Re-authenticate it first.'); return; }
    await loadStatus();
  }));
  $$('.remove-account').forEach((button) => button.addEventListener('click', async () => {
    const account = state.data.accounts.find((item) => item.id === button.dataset.accountId);
    const name = account?.email || button.dataset.accountId;
    if (!window.confirm(`Remove ${name} from LocalRoute? This also deletes its encrypted token.`)) return;
    button.disabled = true;
    const response = await fetch('/api/accounts/remove', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ id: button.dataset.accountId }) });
    if (!response.ok) { button.disabled = false; alert('Could not remove this account.'); return; }
    await loadStatus();
  }));
  $$('.account-row').forEach((row) => {
    row.addEventListener('dragstart', () => { row.classList.add('dragging'); });
    row.addEventListener('dragend', () => { row.classList.remove('dragging'); });
    row.addEventListener('dragover', (event) => event.preventDefault());
    row.addEventListener('drop', async (event) => {
      event.preventDefault();
      const dragging = $('.account-row.dragging');
      if (!dragging || dragging === row) return;
      const listRows = $$('.account-row');
      const from = listRows.indexOf(dragging);
      const to = listRows.indexOf(row);
      const ids = listRows.map((item) => item.dataset.accountId);
      ids.splice(from, 1);
      ids.splice(to, 0, dragging.dataset.accountId);
      const response = await fetch('/api/accounts/reorder', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ ids }) });
      if (!response.ok) { alert('Could not save account priority.'); return; }
      await loadStatus();
    });
  });
}

function renderQuota() {
  const accounts = state.data.accounts;
  const quotas = new Map((state.quota?.quotas || []).map((quota) => [quota.id, quota]));
  $('#quota-notice').textContent = state.quota?.telemetry_available
    ? 'Live 5h and 7d quota telemetry from the Codex usage endpoint.'
    : (state.quota?.message || 'Quota telemetry is unavailable.');
  $('#quota-total').textContent = accounts.length;
  $('#quota-available').textContent = accounts.filter((account) => !account.disabled && !account.blocked).length;
  $('#quota-blocked').textContent = accounts.filter((account) => account.blocked).length;
  $('#quota-disabled').textContent = accounts.filter((account) => account.disabled).length;
  $('#quota-list').innerHTML = accounts.map((account) => {
    const [label, kind] = accountStatus(account);
    const quota = quotas.get(account.id);
    const identity = quota?.email ? `${escapeHtml(quota.email)} · ` : '';
    if (!quota || quota.error) {
      return `<article class="quota-card"><header><div><h3>${identity}Account ${escapeHtml(account.id)}</h3><div class="account-meta">Router signal · Cycle ${state.data.cycle}</div></div><span class="status-pill ${kind}">${label}</span></header><div class="quota-line"><span>Upstream quota</span><strong>Unavailable</strong></div><div class="quota-unavailable"><span>${escapeHtml(quota?.error || 'No quota response')}</span><span>Router state is shown above</span></div><div class="quota-foot">The usage endpoint did not return quota data for this account.</div></article>`;
    }
    const primary = quota.primary_window;
    const secondary = quota.secondary_window;
    const primaryUsed = primary ? Math.min(100, Math.max(0, primary.used_percent)) : null;
    const secondaryUsed = secondary ? Math.min(100, Math.max(0, secondary.used_percent)) : null;
    const primaryLeft = primaryUsed === null ? null : 100 - primaryUsed;
    const secondaryLeft = secondaryUsed === null ? null : 100 - secondaryUsed;
    return `<article class="quota-card"><header><div><h3>${identity}Account ${escapeHtml(account.id)}</h3><div class="account-meta">${quota.plan_type ? escapeHtml(quota.plan_type) + ' · ' : ''}Router cycle ${state.data.cycle}</div></div><span class="status-pill ${kind}">${quota.limit_reached ? 'Limit reached' : label}</span></header><div class="quota-line"><span>5h window</span><strong>${primaryLeft === null ? '—' : `${formatPercent(primaryLeft)} left`}</strong></div>${primary ? `<div class="quota-track"><div class="quota-fill ${primaryLeft <= 20 ? 'warn' : ''}" style="width:${primaryLeft}%"></div></div><div class="quota-reset">${formatReset(primary.reset_at)}</div>` : '<div class="quota-unavailable">No 5h window</div>'}<div class="quota-line"><span>7d window</span><strong>${secondaryLeft === null ? '—' : `${formatPercent(secondaryLeft)} left`}</strong></div>${secondary ? `<div class="quota-track"><div class="quota-fill ${secondaryLeft <= 20 ? 'warn' : ''}" style="width:${secondaryLeft}%"></div></div><div class="quota-reset">${formatReset(secondary.reset_at)}</div>` : '<div class="quota-unavailable">No 7d window</div>'}<div class="quota-foot">Live from <code>/backend-api/wham/usage</code></div></article>`;
  }).join('');
}

function formatPercent(value) {
  return `${Math.round(value)}%`;
}

function formatReset(value) {
  if (!value) return 'Reset time unavailable';
  return `Resets ${new Date(value).toLocaleString()}`;
}

function renderLogs() {
  const logs = [...(state.data.logs || [])].reverse();
  $('#log-total').textContent = `${logs.length} total`;
  $('#log-success').textContent = `${logs.filter((log) => log.status >= 200 && log.status < 400).length} streamed`;
  $('#log-errors').textContent = `${logs.filter((log) => log.status >= 400).length} errors`;
  $('#logs-body').innerHTML = logs.length ? logs.map((log) => {
    const error = log.status >= 400;
    const time = new Date(log.time).toLocaleTimeString();
    return `<tr><td><span class="status-code ${error ? 'error' : ''}">${log.status || '—'}</span></td><td>${escapeHtml(log.account || '—')}</td><td>${escapeHtml(log.outcome || '—')}</td><td class="target">${escapeHtml(log.target || '—')}</td><td>${log.attempts || 1}</td><td>${log.latency_ms || 0} ms</td><td>${time}</td></tr>`;
  }).join('') : '<tr><td colspan="7" class="empty">No proxy requests yet.</td></tr>';
}

function setView(view) {
  state.view = view;
  $$('.view').forEach((element) => element.classList.toggle('active-view', element.id === `view-${view}`));
  $$('.nav-item').forEach((element) => element.classList.toggle('active', element.dataset.view === view));
  const titles = { endpoint: 'Endpoint', providers: 'Providers', quota: 'Quota monitoring', logs: 'Proxy logs' };
  $('#page-title').textContent = titles[view] || 'Endpoint';
  if (view === 'logs') loadLogs().catch(() => {});
}

function escapeHtml(value) {
  return String(value).replace(/[&<>'"]/g, (character) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', "'": '&#039;', '"': '&quot;' })[character]);
}

$$('.nav-item').forEach((button) => button.addEventListener('click', () => setView(button.dataset.view)));
$('#codex-provider').addEventListener('click', () => setView('providers'));
$('#add-account').addEventListener('click', async () => {
  const response = await fetch('/api/auth/start', { cache: 'no-store' });
  if (!response.ok) {
    alert('OAuth login is unavailable. Make sure localroute is running.');
    return;
  }
  const payload = await response.json();
  window.open(payload.authorization_url, '_blank', 'noopener,noreferrer');
});
$('#copy-endpoint').addEventListener('click', async () => {
  await navigator.clipboard.writeText($('#endpoint-value').textContent);
  $('#copy-endpoint').textContent = 'Copied';
  setTimeout(() => { $('#copy-endpoint').textContent = 'Copy'; }, 1200);
});
$('#refresh').addEventListener('click', loadStatus);
$('#refresh-quota').addEventListener('click', async () => { await loadQuota(); render(); });
$('#refresh-logs').addEventListener('click', loadLogs);

loadStatus().catch((error) => {
  $('#endpoint-value').textContent = error.message;
});
setInterval(() => loadStatus().catch(() => {}), 30000);
setInterval(() => {
  if (state.view === 'logs') loadLogs().catch(() => {});
}, 500);
