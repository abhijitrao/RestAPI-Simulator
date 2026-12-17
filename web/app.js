/* RestSim UI: plain JavaScript, no build step, works offline. */
'use strict';

const METHODS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE'];
const DELAY_PRESETS = [[0, 'No delay'], [500, '500 ms'], [2000, '2 s'], [10000, '10 s'], [30000, '30 s'], [60000, '60 s']];
const KINDS = [
  ['http', 'HTTP response (200, 400, 500...)'],
  ['socket_timeout', 'Socket timeout (no reply)'],
  ['reset', 'Connection reset'],
  ['empty', 'Connection closed, empty reply'],
  ['broken', 'Broken JSON body'],
];
const FAIL_INFO = {
  socket_timeout: ['Socket timeout', 'Reads the request, then sends nothing and keeps the connection open for the time set above (0 = until the app gives up).', 'java.net.SocketTimeoutException: timeout'],
  reset: ['Connection reset', 'Reads the request, waits the delay, then drops the connection without a reply.', 'java.net.SocketException: Connection reset'],
  empty: ['Empty reply', 'Waits the delay, then closes the connection cleanly without sending any data.', 'java.io.EOFException / unexpected end of stream'],
  broken: ['Broken JSON', 'Waits the delay, then sends 200 with the first half of the body (or a sample body), so JSON parsing fails.', 'JsonSyntaxException / JSONException'],
};
const SCENARIOS = [
  ['off', 'Off (normal)', 'Every endpoint returns its own saved response.', 'Normal responses'],
  ['conn_timeout', 'Connection timeout', 'Accept the connection but never read or reply.', 'SocketTimeoutException (timeout)'],
  ['abort', 'Abort / connection reset', 'Read the request, then drop the connection.', 'SocketException: Connection reset'],
  ['socket_timeout', 'Socket (read) timeout', 'Read the request but never reply.', 'SocketTimeoutException: timeout'],
  ['delay', 'Slow network', 'Add extra delay to every response.', 'Slow but normal responses'],
  ['error', 'Server error', 'Return an error status (500, 503...) for every call.', 'HTTP 503 with error body'],
  ['empty', 'Empty reply', 'Close the connection without sending data.', 'EOFException: unexpected end of stream'],
  ['broken', 'Broken JSON', 'Send 200 with a cut-off JSON body.', 'JsonSyntaxException'],
  ['offline', 'Server offline', 'Close the port, as if the server is not running.', 'ConnectException: Connection refused'],
];
const COMMON_DELAYS = [[0, 'Off'], [10, '10 sec'], [30, '30 sec'], [60, '60 sec']];
const TABS = [['endpoints', 'Endpoints'], ['scen', 'Test scenarios'], ['log', 'Request log'], ['connect', 'Connect device']];

const S = {
  info: null, views: [], pid: null, tab: 'endpoints', eid: null, rid: null,
  log: [], logVer: 0, logSel: null, cdCustom: false, saving: 0, saveTimer: null,
};
let live = []; // closures that refresh small parts of the page without losing input focus

/* ---------- helpers ---------- */
function h(tag, attrs, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === null || v === undefined || v === false) continue;
    if (k.startsWith('on') && typeof v === 'function') el.addEventListener(k.slice(2).toLowerCase(), v);
    else if (k === 'class') el.className = v;
    else if (k === 'value') el.value = v;
    else if (k === 'html') el.innerHTML = v;
    else el.setAttribute(k, v === true ? '' : v);
  }
  for (const kid of kids.flat(Infinity)) {
    if (kid === null || kid === undefined || kid === false) continue;
    el.append(kid instanceof Node ? kid : document.createTextNode(String(kid)));
  }
  return el;
}
const svg = (d, size = 16, stroke = 'currentColor') => {
  const el = h('span', { 'aria-hidden': 'true', style: 'display:inline-flex' });
  el.innerHTML = `<svg width="${size}" height="${size}" viewBox="0 0 24 24" fill="none" stroke="${stroke}" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">${d}</svg>`;
  return el;
};
const ICON_REFRESH = '<path d="M21 12a9 9 0 1 1-3-6.7L21 8"/><path d="M21 3v5h-5"/>';
const ICON_WIFI = '<path d="M2 9a15 15 0 0 1 20 0M5 12.5a10 10 0 0 1 14 0M8.5 16a5 5 0 0 1 7 0"/><circle cx="12" cy="19.5" r="1"/>';
const ICON_ETH = '<rect x="3" y="3" width="18" height="12" rx="2"/><path d="M7 15v3h10v-3"/><path d="M7 7v3M10 7v3M14 7v3M17 7v3"/><path d="M12 18v3"/>';
const ICON_NONET = '<path d="M2 2l20 20"/><path d="M8.5 16a5 5 0 0 1 7 0"/><circle cx="12" cy="19.5" r="1"/>';
const KIND_LABEL = { wifi: 'Wi-Fi', ethernet: 'Ethernet' };
const ICON_WARN = '<path d="M12 9v4M12 17h.01"/><path d="M10.3 3.9 1.8 18a2 2 0 0 0 1.7 3h17a2 2 0 0 0 1.7-3L13.7 3.9a2 2 0 0 0-3.4 0z"/>';
const ICON_COPY = '<rect x="9" y="9" width="12" height="12" rx="2"/><path d="M5 15V5a2 2 0 0 1 2-2h10"/>';

const rid = () => Math.random().toString(36).slice(2, 10);
const num = (v, d = 0) => { const n = Number(String(v).trim()); return Number.isFinite(n) ? n : d; };

let toastTimer;
function toast(msg, isErr) {
  const t = document.getElementById('toast');
  t.textContent = msg;
  t.className = 'show' + (isErr ? ' error' : '');
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { t.className = ''; }, isErr ? 6000 : 2500);
}

async function api(method, path, body) {
  const opt = { method, headers: {} };
  if (body !== undefined) {
    opt.headers['Content-Type'] = 'application/json';
    opt.body = typeof body === 'string' ? body : JSON.stringify(body);
  }
  const r = await fetch(path, opt);
  if (r.status === 204) return null;
  const data = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(data.error || ('HTTP ' + r.status));
  return data;
}

function copy(text) {
  const done = () => toast('Copied: ' + text);
  if (navigator.clipboard && window.isSecureContext) navigator.clipboard.writeText(text).then(done, () => fallbackCopy(text, done));
  else fallbackCopy(text, done);
}
function fallbackCopy(text, done) {
  const ta = h('textarea', { style: 'position:fixed;opacity:0' }); ta.value = text;
  document.body.append(ta); ta.select();
  try { document.execCommand('copy'); done(); } catch (e) { toast('Copy failed', true); }
  ta.remove();
}

/* ---------- state ---------- */
const view = () => S.views.find(v => v.profile.id === S.pid);
const prof = () => (view() || {}).profile;
const ep = () => { const p = prof(); return p && (p.endpoints.find(e => e.id === S.eid) || p.endpoints[0]); };
const resp = () => { const e = ep(); return e && (e.responses.find(r => r.id === S.rid) || e.responses.find(r => r.id === e.activeResponse) || e.responses[0]); };
const scheme = p => (p.scheme === 'https' ? 'https' : 'http');
const baseUrl = v => `${scheme(v.profile)}://${v.ip}:${v.profile.port}${v.profile.basePath}`;
const running = v => v && v.status && v.status.running;

function scheduleSave() {
  clearTimeout(S.saveTimer);
  const id = S.pid;
  S.saveTimer = setTimeout(() => save(id), 400);
  updateLive();
}

async function save(id) {
  const v = S.views.find(x => x.profile.id === id);
  S.saveTimer = null;
  if (!v) return;
  S.saving++;
  try {
    const out = await api('PUT', '/api/profiles/' + encodeURIComponent(id), v.profile);
    v.status = out.status; v.ip = out.ip; v.portNote = out.portNote; v.portOk = out.portOk;
    // keep the server's cleaned-up base path so URLs show what really works
    v.profile.basePath = out.profile.basePath;
  } catch (e) {
    toast('Not saved: ' + e.message, true);
  } finally {
    S.saving--;
  }
  updateLive();
}

async function loadProfiles() {
  const list = await api('GET', '/api/profiles');
  S.views = list;
  if (!view()) S.pid = list.length ? list[0].profile.id : null;
  pickDefaults();
}

function pickDefaults() {
  const p = prof();
  if (!p) return;
  if (!p.endpoints.find(e => e.id === S.eid)) S.eid = p.endpoints[0] ? p.endpoints[0].id : null;
  const e = ep();
  if (e && !e.responses.find(r => r.id === S.rid)) S.rid = e.activeResponse || (e.responses[0] && e.responses[0].id);
}

// Pull runtime status for all profiles without touching local edits.
async function pollStatus() {
  if (S.saving || S.saveTimer) return;
  try {
    const list = await api('GET', '/api/profiles');
    let structural = list.length !== S.views.length;
    for (const n of list) {
      const v = S.views.find(x => x.profile.id === n.profile.id);
      if (!v) { structural = true; continue; }
      v.status = n.status; v.ip = n.ip; v.portNote = n.portNote; v.portOk = n.portOk;
      // a "next N" scenario turns itself off on the server
      if (n.profile.scenario.mode !== v.profile.scenario.mode && n.profile.scenario.mode === 'off') {
        v.profile.scenario = n.profile.scenario;
        if (S.tab === 'scen' && v.profile.id === S.pid) structural = true;
      }
    }
    if (structural) { await loadProfiles(); render(); } else updateLive();
  } catch (e) { /* app closed; ignore */ }
}

async function pollLog() {
  if (S.tab !== 'log' || !S.pid) return;
  try {
    const out = await api('GET', `/api/profiles/${encodeURIComponent(S.pid)}/log?since=${S.logVer}`);
    if (out.unchanged) return;
    S.log = out.entries || []; S.logVer = out.version;
    renderLogTable();
  } catch (e) { /* ignore */ }
}

/* ---------- actions ---------- */
async function refreshNet() {
  try {
    S.info = await api('POST', '/api/refresh');
    await loadProfiles();
    render();
    toast((KIND_LABEL[S.info.kind] || 'No network') + ' IP: ' + S.info.ip + ' (ports checked)');
  } catch (e) { toast(e.message, true); }
}

async function toggleRun() {
  const v = view();
  try {
    const out = await api('POST', `/api/profiles/${encodeURIComponent(v.profile.id)}/${running(v) ? 'stop' : 'start'}`);
    Object.assign(v, { status: out.status, ip: out.ip, portNote: out.portNote, portOk: out.portOk });
    render();
  } catch (e) { toast(e.message, true); }
}

async function addProfile() {
  try {
    const out = await api('POST', '/api/profiles', { name: 'New profile', basePath: '/v1/' });
    S.views.push(out); S.pid = out.profile.id; S.tab = 'endpoints'; S.eid = null; pickDefaults(); render();
    const n = document.getElementById('pname'); if (n) { n.focus(); n.select(); }
  } catch (e) { toast(e.message, true); }
}

async function cloneProfile() {
  try {
    const out = await api('POST', `/api/profiles/${encodeURIComponent(S.pid)}/clone`);
    await loadProfiles(); S.pid = out.profile.id; pickDefaults(); render();
    toast('Copied to ' + out.profile.name + ' on port ' + out.profile.port);
  } catch (e) { toast(e.message, true); }
}

async function deleteProfile() {
  const p = prof();
  if (!confirm(`Delete profile "${p.name}" and all its endpoints? This cannot be undone. Export it first if you may need it.`)) return;
  try {
    await api('DELETE', '/api/profiles/' + encodeURIComponent(p.id));
    S.pid = null; await loadProfiles(); render();
  } catch (e) { toast(e.message, true); }
}

function exportProfile() {
  if (!S.pid) return;
  const a = h('a', { href: `/api/profiles/${encodeURIComponent(S.pid)}/export`, download: S.pid + '.json' });
  document.body.append(a); a.click(); a.remove();
}

async function importProfile(file) {
  try {
    const text = await file.text();
    const out = await api('POST', '/api/import', text);
    await loadProfiles(); S.pid = out.profile.id; pickDefaults(); render();
    toast('Imported ' + out.profile.name);
  } catch (e) { toast('Import failed: ' + e.message, true); }
}

function addEndpoint() {
  const p = prof();
  let name = 'new-endpoint', i = 1;
  while (p.endpoints.some(e => e.method === 'GET' && e.path === name)) name = 'new-endpoint-' + (++i);
  const r = { id: rid(), name: 'Success', kind: 'http', status: 200, delayMs: 0, headers: { 'Content-Type': 'application/json' }, body: '{\n  "ok": true\n}' };
  const e = { id: rid(), method: 'GET', path: name, activeResponse: r.id, responses: [r] };
  p.endpoints.push(e); S.eid = e.id; S.rid = r.id;
  render(); scheduleSave();
  const n = document.getElementById('ename'); if (n) { n.focus(); n.select(); }
}

function deleteEndpoint() {
  const p = prof(), e = ep();
  if (!confirm(`Delete endpoint ${e.method} ${e.path}?`)) return;
  p.endpoints = p.endpoints.filter(x => x.id !== e.id);
  p.scenario.endpoints = p.scenario.endpoints.filter(x => x !== e.id);
  S.eid = null; pickDefaults(); render(); scheduleSave();
}

const J_HEAD = () => ({ 'Content-Type': 'application/json' });
const RESP_TEMPLATES = [
  ['ok', 'Success (200)', () => ({ name: 'Success', kind: 'http', status: 200, delayMs: 0, headers: J_HEAD(), body: '{\n  "status": "OK"\n}' })],
  ['bad', 'Bad request (400)', () => ({ name: 'Bad request', kind: 'http', status: 400, delayMs: 0, headers: J_HEAD(), body: '{\n  "error": "BAD_REQUEST"\n}' })],
  ['unauth', 'Unauthorized (401)', () => ({ name: 'Unauthorized', kind: 'http', status: 401, delayMs: 0, headers: J_HEAD(), body: '{\n  "error": "UNAUTHORIZED"\n}' })],
  ['notfound', 'Not found (404)', () => ({ name: 'Not found', kind: 'http', status: 404, delayMs: 0, headers: J_HEAD(), body: '{\n  "error": "NOT_FOUND"\n}' })],
  ['err', 'Server error (500)', () => ({ name: 'Server error', kind: 'http', status: 500, delayMs: 0, headers: J_HEAD(), body: '{\n  "error": "SERVER_ERROR"\n}' })],
  ['down', 'Service unavailable (503)', () => ({ name: 'Service unavailable', kind: 'http', status: 503, delayMs: 0, headers: J_HEAD(), body: '{\n  "error": "SERVICE_UNAVAILABLE"\n}' })],
  ['timeout', 'Socket timeout', () => ({ name: 'Socket timeout', kind: 'socket_timeout', status: 0, delayMs: 60000, headers: {}, body: '' })],
  ['reset', 'Connection reset', () => ({ name: 'Connection reset', kind: 'reset', status: 0, delayMs: 0, headers: {}, body: '' })],
  ['empty', 'Empty reply', () => ({ name: 'Empty reply', kind: 'empty', status: 0, delayMs: 0, headers: {}, body: '' })],
  ['broken', 'Broken JSON', () => ({ name: 'Broken JSON', kind: 'broken', status: 0, delayMs: 0, headers: {}, body: '' })],
];

// uniqueName returns base, or "base 2", "base 3"... so no two responses share a name.
function uniqueName(base, list, exceptId) {
  base = (base || 'Response').trim() || 'Response';
  const taken = new Set(list.filter(x => x.id !== exceptId).map(x => x.name.trim().toLowerCase()));
  if (!taken.has(base.toLowerCase())) return base;
  const stem = base.replace(/ \d+$/, '');
  for (let i = 2; ; i++) { const n = stem + ' ' + i; if (!taken.has(n.toLowerCase())) return n; }
}

function addResponse(copyFrom, templateId) {
  const e = ep();
  let r;
  if (copyFrom) r = { ...JSON.parse(JSON.stringify(copyFrom)), id: rid(), name: uniqueName(copyFrom.name + ' copy', e.responses) };
  else {
    const t = RESP_TEMPLATES.find(x => x[0] === templateId) || RESP_TEMPLATES[0];
    r = { id: rid(), ...t[2]() };
    r.name = uniqueName(r.name, e.responses);
  }
  e.responses.push(r); S.rid = r.id; render(); scheduleSave();
  toast('Added "' + r.name + '". Click "Send" on it to make the app get it.');
  const n = document.getElementById('rlabel'); if (n) { n.focus(); n.select(); }
}

function setActive(id) {
  const e = ep();
  e.activeResponse = id; S.rid = id; render(); scheduleSave();
  const r = e.responses.find(x => x.id === id);
  if (r) toast('Now sending "' + r.name + '" for ' + e.method + ' ' + e.path);
}

function respSummary(x) {
  const kind = KINDS.find(k => k[0] === x.kind);
  const what = x.kind === 'http' ? 'HTTP ' + x.status : (kind ? kind[1] : x.kind);
  const delay = x.delayMs > 0 ? (x.delayMs >= 1000 ? (x.delayMs / 1000) + ' s' : x.delayMs + ' ms') : 'no delay';
  return what + ', ' + (x.kind === 'socket_timeout' ? 'hold ' : '') + delay;
}

function deleteResponse(id) {
  const e = ep(), r = e.responses.find(x => x.id === id) || resp();
  if (e.responses.length <= 1) { toast('An endpoint needs at least one response', true); return; }
  if (!confirm(`Delete response "${r.name}"?`)) return;
  e.responses = e.responses.filter(x => x.id !== r.id);
  if (e.activeResponse === r.id) e.activeResponse = e.responses[0].id;
  if (S.rid === r.id) S.rid = e.activeResponse;
  render(); scheduleSave();
}

/* ---------- live (no-focus-loss) updates ---------- */
function updateLive() {
  for (const fn of live) fn();
  renderSidebar();
}
function liveText(fn, tag = 'span', attrs = {}) {
  const el = h(tag, attrs);
  const upd = () => { el.textContent = fn(); };
  upd(); live.push(upd);
  return el;
}

/* ---------- render ---------- */
function render() {
  live = [];
  const app = document.getElementById('app');
  app.replaceChildren(renderTop(), h('div', { class: 'layout' }, h('aside', { id: 'aside' }), renderMain()));
  updateLive();
  if (S.tab === 'log') { S.logVer = 0; pollLog(); }
}

function renderTop() {
  const ip = S.info ? S.info.ip : '...';
  return h('header', { class: 'top' },
    h('div', { class: 'brand' }, svg('<path d="M4 7h16M4 12h10M4 17h6"/><circle cx="18" cy="16" r="3"/>', 26, '#93c5fd'), h('b', {}, 'RestSim'), h('span', {}, 'Offline REST API simulator')),
    h('div', { class: 'grow' }),
    renderNetPill(ip),
    h('button', { class: 'btn ghost', onclick: () => document.getElementById('importFile').click() }, 'Import'),
    h('button', { class: 'btn ghost', onclick: exportProfile, disabled: !S.pid }, 'Export'));
}

function renderNetPill(ip) {
  const kind = S.info && S.info.kind;
  const icon = kind === 'wifi' ? svg(ICON_WIFI, 16, '#86efac') : kind === 'ethernet' ? svg(ICON_ETH, 16, '#86efac') : svg(ICON_NONET, 16, '#fca5a5');
  const label = kind ? KIND_LABEL[kind] + ' IP' : 'No network found';
  const title = kind ? `Connected by ${KIND_LABEL[kind]} (${S.info.interface})` : 'No Wi-Fi or Ethernet connection found. Only this laptop can reach the mock APIs.';
  return h('div', { class: 'ippill', title },
    icon, h('span', {}, label), h('strong', { class: 'mono' }, ip),
    kind ? h('span', { style: 'color:#9ca3af' }, S.info.interface) : null,
    h('button', { onclick: refreshNet, 'aria-label': 'Refresh IP and ports', title: 'Detect the network and IP again and check ports' }, svg(ICON_REFRESH), 'Refresh'));
}

function renderSidebar() {
  const aside = document.getElementById('aside');
  if (!aside) return;
  aside.replaceChildren(...[
    h('div', { class: 'row', style: 'justify-content:space-between;margin-bottom:4px' },
      h('h2', {}, 'App profiles'), h('button', { class: 'btn sm', onclick: addProfile }, '+ New')),
    S.views.map(v => {
      const p = v.profile, st = v.status || {};
      const test = p.scenario.mode !== 'off' || p.commonDelay.seconds > 0;
      const text = st.error ? 'Error' : st.running ? (st.listening ? 'Running' : 'Running (offline)') : 'Stopped';
      return h('button', { class: 'pitem' + (p.id === S.pid ? ' sel' : ''), onclick: () => { S.pid = p.id; S.eid = null; S.log = []; S.logSel = null; pickDefaults(); render(); } },
        h('span', { class: 'row', style: 'gap:8px;font-weight:600' }, h('span', { class: 'dot' + (st.running ? (test ? ' warn' : ' on') : '') }), p.name),
        h('span', { class: 'mono small muted' }, ':' + p.port + p.basePath),
        h('span', { class: 'small', style: 'font-weight:500;color:' + (st.error ? '#b91c1c' : st.running ? '#15803d' : '#4b5563') }, text + (test ? ' - test mode on' : '')));
    }),
    S.info ? h('p', { class: 'hint', style: 'margin-top:auto' }, 'Profiles are saved in ', h('span', { class: 'mono', style: 'overflow-wrap:anywhere' }, S.info.dataDir)) : null].flat().filter(Boolean));
}

function renderMain() {
  const v = view();
  if (!v) return h('main', {}, h('div', { class: 'card empty' }, 'No profiles yet. Click ', h('b', {}, '+ New'), ' to add one, or Import a profile file.'));
  return h('main', {}, renderProfileCard(v), renderTabs(), renderTabBody(v));
}

function renderProfileCard(v) {
  const p = v.profile;
  const ipOptions = [h('option', { value: 'auto' }, 'Auto: ' + (S.info ? S.info.ip : v.ip))]
    .concat((S.info ? S.info.ips : []).map(a => h('option', { value: a.ip }, `${a.ip} (${KIND_LABEL[a.kind] || ''}: ${a.interface})`)));
  if (p.ip !== 'auto' && !(S.info && S.info.ips.some(a => a.ip === p.ip))) ipOptions.push(h('option', { value: p.ip }, p.ip + ' (not found now)'));
  const ipSel = h('select', { id: 'pip', class: 'in mono', onchange: ev => { p.ip = ev.target.value; scheduleSave(); } }, ipOptions);
  ipSel.value = p.ip;

  const st = () => v.status || {};
  const badge = h('span', { class: 'badge' });
  const runBtn = h('button', { class: 'btn', onclick: toggleRun });
  live.push(() => {
    const s = st();
    badge.textContent = s.running ? (s.listening ? 'Running' : 'Running, port closed (offline scenario)') : 'Stopped';
    badge.className = 'badge' + (s.running ? (s.listening ? ' on' : ' warn') : '');
    runBtn.textContent = s.running ? 'Stop server' : 'Start server';
    runBtn.className = 'btn' + (s.running ? '' : ' pri');
  });

  const netDot = h('span', { class: 'dot' });
  const net = h('span', { class: 'net' }, netDot, liveText(() => v.portNote || ''));
  live.push(() => { const ok = v.portOk; net.style.color = ok ? '#15803d' : '#b91c1c'; netDot.style.background = ok ? '#15803d' : '#b91c1c'; });

  const banner = h('div', { class: 'banner' }, svg(ICON_WARN, 18, '#c2410c'), h('span', {}, h('strong', {}, 'Test mode on: '), liveText(() => bannerText(p))),
    h('div', { class: 'grow' }), h('button', { class: 'btn sm', onclick: () => { p.scenario.mode = 'off'; p.commonDelay.seconds = 0; S.cdCustom = false; render(); scheduleSave(); } }, 'Turn off'));
  live.push(() => { banner.style.display = (p.scenario.mode !== 'off' || p.commonDelay.seconds > 0) ? '' : 'none'; });

  const card = h('section', { class: 'card col' },
    h('div', { class: 'row' },
      h('input', { id: 'pname', class: 'pname', value: p.name, size: Math.max(8, p.name.length + 1), 'aria-label': 'Profile name', oninput: ev => { p.name = ev.target.value; ev.target.size = Math.max(8, p.name.length + 1); scheduleSave(); } }),
      badge, h('div', { class: 'grow' }),
      h('button', { class: 'btn sm', onclick: cloneProfile, title: 'Copy this profile to a new port' }, 'Clone'),
      h('button', { class: 'btn sm danger', onclick: deleteProfile }, 'Delete'),
      runBtn),
    h('div', { class: 'pgrid' },
      h('div', {}, h('span', { class: 'lb', id: 'proto-lb' }, 'Protocol'),
        h('div', { class: 'seg', role: 'radiogroup', 'aria-labelledby': 'proto-lb' }, ['http', 'https'].map(x =>
          h('button', { class: scheme(p) === x ? 'on' : '', role: 'radio', 'aria-checked': scheme(p) === x ? 'true' : 'false', disabled: x === 'https' && S.info && !S.info.https,
            onclick: () => { if (scheme(p) === x) return; p.scheme = x; render(); scheduleSave(); } }, x.toUpperCase())))),
      h('div', {}, h('label', { class: 'lb', for: 'pip' }, 'IP address'),
        h('div', { style: 'display:flex;gap:6px' }, ipSel, h('button', { class: 'btn', onclick: refreshNet, 'aria-label': 'Refresh IP and port', title: 'Refresh IP and port', style: 'padding:0 10px' }, svg(ICON_REFRESH)))),
      h('div', {}, h('label', { class: 'lb', for: 'pport' }, 'Port'),
        h('input', { id: 'pport', class: 'in mono', value: p.port, inputmode: 'numeric', oninput: ev => { const n = parseInt(ev.target.value, 10); ev.target.classList.toggle('bad', !(n >= 1 && n <= 65535)); if (n >= 1 && n <= 65535) { p.port = n; scheduleSave(); } } })),
      h('div', {}, h('label', { class: 'lb', for: 'pbase' }, 'Base path'),
        h('input', { id: 'pbase', class: 'in mono', value: p.basePath, placeholder: '/v1/devices/', oninput: ev => { p.basePath = ev.target.value; scheduleSave(); } }))),
    h('div', { class: 'urlbox' }, h('span', {}, 'Base URL for the Android app'), liveText(() => baseUrl(v), 'code', { class: 'mono' }),
      h('button', { class: 'btn sm', onclick: () => copy(baseUrl(v)), 'aria-label': 'Copy base URL' }, svg(ICON_COPY, 14), 'Copy')),
    scheme(p) === 'https' ? h('div', { class: 'note' }, h('strong', {}, 'HTTPS: '),
      'no cleartext setting is needed, but the app must trust the RestSim certificate once. ',
      h('a', { href: '/api/ca.crt', download: 'restsim-ca.crt' }, 'Download certificate'), ' and see the ',
      h('a', { href: '#', onclick: ev => { ev.preventDefault(); S.tab = 'connect'; render(); } }, 'Connect device'), ' tab for the steps.') : null,
    net, banner);
  return card;
}

function scName(mode) { const s = SCENARIOS.find(x => x[0] === mode); return s ? s[1] : mode; }

function bannerText(p) {
  const sc = p.scenario, parts = [];
  if (sc.mode !== 'off') {
    let t = scName(sc.mode) + (sc.mode === 'error' ? ' ' + sc.status : '');
    if (sc.mode !== 'offline') {
      const names = sc.endpoints.map(id => { const e = p.endpoints.find(x => x.id === id); return e ? e.method + ' ' + e.path : null; }).filter(Boolean);
      if (sc.mode !== 'conn_timeout') t += ', ' + (names.length ? names.join(', ') : 'all endpoints');
      if (sc.percent < 100) t += ', ' + sc.percent + '% of requests';
      if (sc.nextN > 0) {
        const v = view(); const left = v && v.status ? v.status.remaining : sc.nextN;
        t += ', next ' + sc.nextN + ' requests (' + left + ' left)';
      }
    }
    parts.push(t);
  }
  if (p.commonDelay.seconds > 0) parts.push('common delay ' + p.commonDelay.seconds + ' s on all requests');
  return parts.join(' + ');
}

function renderTabs() {
  return h('nav', { class: 'tabs', 'aria-label': 'Profile sections' }, TABS.map(([id, label]) =>
    h('button', { class: S.tab === id ? 'sel' : '', 'aria-current': S.tab === id ? 'page' : null, onclick: () => { S.tab = id; S.logSel = null; render(); } }, label)));
}

function renderTabBody(v) {
  switch (S.tab) {
    case 'scen': return renderScenarios(v);
    case 'log': return renderLog();
    case 'connect': return renderConnect(v);
    default: return renderEndpoints(v);
  }
}

/* ---------- endpoints tab ---------- */
function renderEndpoints(v) {
  const p = v.profile;
  const list = h('div', { class: 'col', style: 'gap:6px' });
  const fillList = () => {
    list.replaceChildren(...(p.endpoints.length ? p.endpoints.map(e => {
      const a = e.responses.find(r => r.id === e.activeResponse) || e.responses[0];
      const act = a ? (a.kind === 'http' ? a.status + ' ' : '') + a.name : '-';
      return h('button', { class: 'epitem' + (e.id === (ep() || {}).id ? ' sel' : ''), onclick: () => { S.eid = e.id; S.rid = e.activeResponse; render(); } },
        h('span', { class: 'm mono m-' + e.method }, e.method),
        h('span', { style: 'display:flex;flex-direction:column;gap:2px;min-width:0' }, h('span', { class: 'epname mono' }, e.path || '(base path)'), h('span', { class: 'small muted' }, 'Active: ' + act)));
    }) : [h('p', { class: 'muted small', style: 'padding:4px' }, 'No endpoints yet.')]));
  };
  fillList(); live.push(fillList);

  return h('div', { class: 'row', style: 'align-items:flex-start;gap:20px' },
    h('section', { class: 'card eplist' },
      h('div', { class: 'row', style: 'justify-content:space-between;padding:4px 4px 8px' }, h('h2', { style: 'font-size:15px' }, 'Endpoints'), h('button', { class: 'btn sm', onclick: addEndpoint }, '+ Add')),
      list),
    ep() ? renderEndpointEditor(v) : h('section', { class: 'card epeditor empty' }, 'Add an endpoint to start.'));
}

function headersToText(hd) { return Object.entries(hd || {}).map(([k, v]) => k + ': ' + v).join('\n'); }
function textToHeaders(t) {
  const out = {};
  for (const line of t.split('\n')) {
    const i = line.indexOf(':');
    if (i > 0) { const k = line.slice(0, i).trim(); if (k) out[k] = line.slice(i + 1).trim(); }
  }
  return out;
}
function jsonState(body) {
  const t = (body || '').trim();
  if (!t) return ['', ''];
  if (!(t.startsWith('{') || t.startsWith('['))) return ['Plain text body', ''];
  try { JSON.parse(t); return ['Valid JSON', 'ok']; } catch (e) { return ['JSON error: ' + e.message, 'bad']; }
}

function renderEndpointEditor(v) {
  const e = ep(), r = resp();
  const methodSel = h('select', { id: 'emeth', class: 'in', onchange: ev => { e.method = ev.target.value; scheduleSave(); } }, METHODS.map(m => h('option', {}, m)));
  methodSel.value = e.method;

  const respList = h('div', { class: 'rlist', role: 'list' },
    e.responses.map(x => {
      const sending = x.id === e.activeResponse, editing = x.id === r.id;
      const nameEl = h('span', { class: 'rname' }, x.name || '(no name)');
      const sumEl = h('span', { class: 'small muted' }, respSummary(x));
      if (editing) live.push(() => { nameEl.textContent = x.name || '(no name)'; sumEl.textContent = respSummary(x); });
      return h('div', { class: 'rrow' + (editing ? ' editing' : '') + (sending ? ' sending' : ''), role: 'listitem' },
        h('label', { class: 'rsend', title: 'Send this response to the app' },
          h('input', { type: 'radio', name: 'active-' + e.id, checked: sending, onchange: () => setActive(x.id), 'aria-label': 'Send ' + x.name }),
          h('span', {}, sending ? 'Sending' : 'Send')),
        h('button', { class: 'rmain', onclick: () => { S.rid = x.id; render(); }, 'aria-pressed': editing ? 'true' : 'false', title: 'Edit this response' },
          h('span', { class: 'rcode mono ' + (x.kind === 'http' ? statusClass(x.status) : 'serr') }, x.kind === 'http' ? x.status : 'ERR'),
          h('span', { style: 'display:flex;flex-direction:column;min-width:0' }, nameEl, sumEl),
          editing ? h('span', { class: 'tag' }, 'Editing below') : null),
        h('button', { class: 'btn sm', onclick: () => addResponse(x), title: 'Make a copy of this response' }, 'Duplicate'),
        h('button', { class: 'btn sm danger', onclick: () => deleteResponse(x.id), disabled: e.responses.length <= 1, title: 'Delete this response' }, 'Delete'));
    }));
  const addSel = h('select', { class: 'in', style: 'width:auto;min-height:36px', 'aria-label': 'Add a response', onchange: ev => { const v = ev.target.value; ev.target.value = ''; if (v) addResponse(null, v); } },
    h('option', { value: '' }, '+ Add response...'), RESP_TEMPLATES.map(([id, label]) => h('option', { value: id }, label)));

  const kindSel = h('select', { id: 'rkind', class: 'in', onchange: ev => { r.kind = ev.target.value; if (r.kind === 'http' && !r.status) r.status = 200; render(); scheduleSave(); } }, KINDS.map(([k, l]) => h('option', { value: k }, l)));
  kindSel.value = r.kind;

  const delayIn = h('input', { id: 'rdelay', class: 'in mono', value: r.delayMs, inputmode: 'numeric', oninput: ev => { r.delayMs = Math.max(0, Math.round(num(ev.target.value))); markPresets(); scheduleSave(); } });
  const presets = DELAY_PRESETS.map(([ms, label]) => h('button', { class: 'preset mono', 'data-ms': ms, onclick: () => { r.delayMs = ms; delayIn.value = ms; markPresets(); scheduleSave(); } }, label));
  const markPresets = () => presets.forEach(b => b.classList.toggle('on', Number(b.dataset.ms) === r.delayMs));
  markPresets();

  let body;
  if (r.kind === 'http') {
    const jsonMsg = h('span', { class: 'hint' });
    const bodyTa = h('textarea', { id: 'rbody', class: 'in mono code', rows: 12, spellcheck: 'false', oninput: ev => { r.body = ev.target.value; showJson(); scheduleSave(); } });
    bodyTa.value = r.body || '';
    const showJson = () => { const [t, c] = jsonState(r.body); jsonMsg.textContent = t; jsonMsg.className = 'hint' + (c === 'bad' ? ' err-text' : ''); };
    showJson();
    const hdTa = h('textarea', { id: 'rhead', class: 'in mono', rows: 2, spellcheck: 'false', placeholder: 'Content-Type: application/json', oninput: ev => { r.headers = textToHeaders(ev.target.value); scheduleSave(); } });
    hdTa.value = headersToText(r.headers);
    body = h('div', { class: 'col' },
      h('div', { style: 'width:160px' }, h('label', { class: 'lb', for: 'rstatus' }, 'Status code'),
        h('input', { id: 'rstatus', class: 'in mono', value: r.status, inputmode: 'numeric', oninput: ev => { const n = parseInt(ev.target.value, 10); const ok = n >= 100 && n <= 999; ev.target.classList.toggle('bad', !ok); if (ok) { r.status = n; scheduleSave(); } } })),
      h('div', {}, h('label', { class: 'lb', for: 'rhead' }, 'Headers (one per line, Name: value)'), hdTa),
      h('div', {}, h('div', { class: 'row', style: 'justify-content:space-between;margin-bottom:6px' }, h('label', { class: 'lb', for: 'rbody', style: 'margin:0' }, 'Response body'),
        h('button', { class: 'btn sm', onclick: () => { try { r.body = JSON.stringify(JSON.parse(r.body), null, 2); bodyTa.value = r.body; showJson(); scheduleSave(); } catch (err) { toast('Body is not valid JSON: ' + err.message, true); } } }, 'Format JSON')),
        bodyTa, jsonMsg));
  } else {
    const f = FAIL_INFO[r.kind];
    body = h('div', { class: 'failbox' }, h('strong', {}, f[0]), h('span', {}, f[1]), h('span', {}, 'Android sees: ', h('code', { class: 'mono small' }, f[2])),
      r.kind === 'broken' ? h('span', { class: 'small muted' }, 'The cut body comes from this response\'s body if it has one; switch the type to HTTP to edit it.') : null);
  }

  const isActive = r.id === e.activeResponse;
  const nameHint = h('div', { class: 'hint err-text' });
  return h('section', { class: 'card epeditor col' },
    h('div', { class: 'grid4' },
      h('div', {}, h('label', { class: 'lb', for: 'emeth' }, 'Method'), methodSel),
      h('div', { class: 'span3' }, h('label', { class: 'lb', for: 'ename' }, 'Endpoint (after the base path, :name for a path param)'),
        h('input', { id: 'ename', class: 'in mono', value: e.path, placeholder: 'activate', oninput: ev => { e.path = ev.target.value.replace(/^\/+/, ''); scheduleSave(); } }))),
    h('div', { class: 'small muted' }, 'Full URL: ', liveText(() => e.method + ' ' + baseUrl(v) + e.path, 'code', { class: 'mono', style: 'color:#111827;overflow-wrap:anywhere' })),
    h('div', { class: 'col', style: 'gap:8px' },
      h('div', { class: 'row', style: 'justify-content:space-between' }, h('span', { class: 'lb', style: 'margin:0' }, 'Saved responses: pick "Send" for the one the app gets, click a row to edit it'), addSel),
      respList),
    h('h3', { style: 'font-size:14px;border-top:1px solid #e5e7eb;padding-top:16px' }, liveText(() => 'Editing: ' + (r.name || '(no name)') + (r.id === e.activeResponse ? ' (being sent)' : ' (not being sent)'))),
    h('div', { class: 'grid4' },
      h('div', { class: 'span2' }, h('label', { class: 'lb', for: 'rlabel' }, 'Response name'),
        h('input', { id: 'rlabel', class: 'in', value: r.name, oninput: ev => {
          r.name = ev.target.value;
          const dup = e.responses.some(x => x.id !== r.id && x.name.trim().toLowerCase() === r.name.trim().toLowerCase());
          ev.target.classList.toggle('bad', dup);
          nameHint.textContent = dup ? 'Another response already has this name. It will get a number when you leave this field.' : '';
          scheduleSave();
        }, onchange: ev => {
          const u = uniqueName(ev.target.value, e.responses, r.id);
          if (u !== r.name) { r.name = u; ev.target.value = u; ev.target.classList.remove('bad'); nameHint.textContent = ''; scheduleSave(); }
        } }), nameHint),
      h('div', { class: 'span2' }, h('label', { class: 'lb', for: 'rkind' }, 'Response type'), kindSel)),
    h('div', { class: 'row', style: 'align-items:flex-end' },
      h('div', { style: 'width:170px' }, h('label', { class: 'lb', for: 'rdelay' }, r.kind === 'socket_timeout' ? 'Hold open for (ms)' : 'Delay before reply (ms)'), delayIn),
      h('div', { class: 'row', style: 'gap:6px;padding-bottom:2px' }, presets)),
    body,
    h('div', { class: 'row', style: 'gap:10px' },
      h('button', { class: 'btn pri', disabled: isActive, onclick: () => setActive(r.id) }, isActive ? 'This response is being sent' : 'Send this response'),
      h('div', { class: 'grow' }),
      h('button', { class: 'btn danger', onclick: deleteEndpoint }, 'Delete endpoint')));
}

/* ---------- test scenarios tab ---------- */
function renderScenarios(v) {
  const p = v.profile, sc = p.scenario, cd = p.commonDelay;
  const isPreset = COMMON_DELAYS.some(([s]) => s === cd.seconds);
  const custom = S.cdCustom || !isPreset;
  const cdButtons = COMMON_DELAYS.map(([s, label]) => h('button', { class: 'cdbtn' + (!custom && cd.seconds === s ? ' on' : ''), onclick: () => { cd.seconds = s; S.cdCustom = false; render(); scheduleSave(); } }, label));
  cdButtons.push(h('button', { class: 'cdbtn' + (custom ? ' on' : ''), onclick: () => { S.cdCustom = true; if (!cd.seconds) cd.seconds = 5; render(); scheduleSave(); document.getElementById('cdval').focus(); } }, 'Custom'));

  const settings = [];
  if (sc.mode !== 'off') {
    const delayLabel = sc.mode === 'socket_timeout' || sc.mode === 'conn_timeout' ? 'Hold for (ms, 0 = until app gives up)' : sc.mode === 'delay' ? 'Extra delay (ms)' : 'Wait before failing (ms)';
    const dIn = h('input', { id: 'scdelay', class: 'in mono', value: sc.delayMs, inputmode: 'numeric', oninput: ev => { sc.delayMs = Math.max(0, Math.round(num(ev.target.value))); mark(); scheduleSave(); } });
    const pr = DELAY_PRESETS.map(([ms, label]) => h('button', { class: 'preset mono', 'data-ms': ms, onclick: () => { sc.delayMs = ms; dIn.value = ms; mark(); scheduleSave(); } }, label));
    const mark = () => pr.forEach(b => b.classList.toggle('on', Number(b.dataset.ms) === sc.delayMs));
    mark();
    const scoped = sc.mode !== 'offline' && sc.mode !== 'conn_timeout';
    settings.push(h('div', { class: 'col', style: 'border-top:1px solid #e5e7eb;padding-top:18px' },
      h('h3', { style: 'font-size:14px' }, 'Scenario settings'),
      sc.mode === 'offline' ? h('div', { class: 'note' }, 'The port is closed while this is on, so every call fails with "connection refused". The % and next N settings do not apply. Turn it off to open the port again.') :
      [sc.mode === 'conn_timeout' ? h('div', { class: 'note' }, 'The connection is accepted but no request is read, so it applies to all endpoints. Most Android HTTP clients report it as a read timeout, because a true "connect timed out" needs packets to be dropped by a firewall.') : null,
      h('div', { class: 'row', style: 'align-items:flex-end' }, h('div', { style: 'width:230px' }, h('label', { class: 'lb', for: 'scdelay' }, delayLabel), dIn), h('div', { class: 'row', style: 'gap:6px;padding-bottom:2px' }, pr)),
      h('div', { class: 'row' },
        sc.mode === 'error' ? h('div', { style: 'width:170px' }, h('label', { class: 'lb', for: 'scstatus' }, 'Error status code'),
          h('input', { id: 'scstatus', class: 'in mono', value: sc.status, inputmode: 'numeric', oninput: ev => { const n = parseInt(ev.target.value, 10); const ok = n >= 100 && n <= 999; ev.target.classList.toggle('bad', !ok); if (ok) { sc.status = n; scheduleSave(); } } })) : null,
        h('div', { style: 'width:170px' }, h('label', { class: 'lb', for: 'scpct' }, 'Apply to % of requests'),
          h('input', { id: 'scpct', class: 'in mono', value: sc.percent, inputmode: 'numeric', oninput: ev => { const n = parseInt(ev.target.value, 10); const ok = n >= 1 && n <= 100; ev.target.classList.toggle('bad', !ok); if (ok) { sc.percent = n; scheduleSave(); } } })),
        h('div', { style: 'width:200px' }, h('label', { class: 'lb', for: 'scnext' }, 'Only next N requests'),
          h('input', { id: 'scnext', class: 'in mono', value: sc.nextN || '', placeholder: 'All', inputmode: 'numeric', oninput: ev => { sc.nextN = Math.max(0, parseInt(ev.target.value, 10) || 0); scheduleSave(); } }),
          h('div', { class: 'hint' }, 'Turns off by itself after N requests'))),
      scoped ? h('div', { class: 'col', style: 'gap:8px' }, h('span', { class: 'lb', style: 'margin:0' }, 'Apply to endpoints'),
        h('div', { class: 'row', style: 'gap:8px' },
          h('button', { class: 'chip warn' + (!sc.endpoints.length ? ' on' : ''), onclick: () => { sc.endpoints = []; render(); scheduleSave(); } }, 'All endpoints'),
          p.endpoints.map(e => h('button', { class: 'chip warn mono' + (sc.endpoints.includes(e.id) ? ' on' : ''), onclick: () => {
            const i = sc.endpoints.indexOf(e.id); if (i >= 0) sc.endpoints.splice(i, 1); else sc.endpoints.push(e.id); render(); scheduleSave();
          } }, e.method + ' ' + e.path)))) : null]));
  }

  return h('section', { class: 'card col', style: 'gap:20px' },
    h('div', { class: 'col', style: 'gap:4px' }, h('h2', { style: 'font-size:16px' }, 'Test scenarios'),
      h('p', { class: 'muted', style: 'margin:0' }, 'One switch for every request from the device. While a scenario is on, it overrides the endpoint responses, so you can test how the app handles each failure.')),
    h('div', { class: 'cdbox' },
      h('div', { class: 'col', style: 'gap:2px' }, h('h3', { style: 'font-size:14px' }, 'Common delay'),
        h('span', { class: 'small muted' }, 'Added to every request from the device, on top of each endpoint\'s own delay. Works with or without a scenario.')),
      h('div', { class: 'row', style: 'gap:8px' }, cdButtons,
        custom ? h('div', { class: 'row', style: 'gap:8px' }, h('label', { for: 'cdval', class: 'small' }, 'Seconds'),
          h('input', { id: 'cdval', class: 'in mono', style: 'width:110px', value: cd.seconds, inputmode: 'decimal', oninput: ev => { cd.seconds = Math.max(0, num(ev.target.value)); scheduleSave(); } })) : null)),
    h('h3', { style: 'font-size:14px' }, 'Failure scenario'),
    h('div', { class: 'scgrid', role: 'radiogroup', 'aria-label': 'Failure scenario' }, SCENARIOS.map(([id, title, text, android]) =>
      h('button', { class: 'sccard' + (sc.mode === id ? ' on' : ''), role: 'radio', 'aria-checked': sc.mode === id ? 'true' : 'false', onclick: () => { sc.mode = id; render(); scheduleSave(); } },
        h('span', { class: 't' }, h('span', { class: 'radio' }), title), h('span', { class: 'd' }, text), h('span', { class: 'a mono' }, android)))),
    settings);
}

/* ---------- request log tab ---------- */
function renderLog() {
  return h('section', { class: 'card col', style: 'gap:12px;padding:16px' },
    h('div', { class: 'row' }, h('h2', { style: 'font-size:15px' }, 'Live request log'),
      h('span', { class: 'small muted' }, 'Every call from the Android app shows here, newest first'), h('div', { class: 'grow' }),
      h('button', { class: 'btn sm', onclick: async () => { await api('DELETE', `/api/profiles/${encodeURIComponent(S.pid)}/log`); S.log = []; S.logSel = null; S.logVer = 0; renderLogTable(); } }, 'Clear')),
    h('div', { id: 'logtable', class: 'tablewrap' }),
    h('div', { id: 'logdetail' }));
}

function fmtTime(t) { const d = new Date(t); return d.toTimeString().slice(0, 8); }
function statusClass(s) { return s ? 's' + String(s)[0] : 'serr'; }

function renderLogTable() {
  const box = document.getElementById('logtable');
  if (!box) return;
  if (!S.log.length) {
    box.replaceChildren(h('p', { class: 'muted small', style: 'margin:8px 0' }, running(view()) ? 'No calls yet. Open ' : 'The server is stopped. Start it, then open ', h('code', { class: 'mono' }, baseUrl(view()) + ((ep() || {}).path || '')), ' from the device.'));
    renderLogDetail(); return;
  }
  box.replaceChildren(h('table', { class: 't' },
    h('thead', {}, h('tr', {}, ['Time', 'Device IP', 'Method', 'Path', 'Status', 'Response sent'].map((c, i) => h('th', { scope: 'col', style: 'width:' + [11, 14, 9, 32, 8, 26][i] + '%' }, c)))),
    h('tbody', {}, S.log.map(e => h('tr', { class: S.logSel === e.seq ? 'sel' : '', tabindex: '0', onclick: () => { S.logSel = e.seq; renderLogTable(); }, onkeydown: ev => { if (ev.key === 'Enter') { S.logSel = e.seq; renderLogTable(); } } },
      h('td', { class: 'mono' }, fmtTime(e.time)), h('td', { class: 'mono' }, e.remoteIp), h('td', { class: 'mono' }, e.method),
      h('td', { class: 'mono', style: 'overflow-wrap:anywhere' }, e.path),
      h('td', { class: 'mono ' + statusClass(e.status) }, e.pending ? '...' : e.status || 'ERR'),
      h('td', {}, e.pending ? 'Waiting... ' + (e.outcome || '') : (e.scenario ? '\u26a0 ' : '') + e.outcome))))));
  renderLogDetail();
}

function renderLogDetail() {
  const box = document.getElementById('logdetail');
  if (!box) return;
  const e = S.log.find(x => x.seq === S.logSel);
  if (!e) { box.replaceChildren(S.log.length ? h('p', { class: 'small muted', style: 'margin:0' }, 'Click a row to see the full request and the response that was sent.') : ''); return; }
  const pretty = s => { try { return JSON.stringify(JSON.parse(s), null, 2); } catch (err) { return s; } };
  box.replaceChildren(h('div', { class: 'detail' },
    h('div', { class: 'col', style: 'gap:6px' }, h('h3', { style: 'font-size:14px' }, 'Request: ' + e.method + ' ' + e.path),
      h('pre', {}, headersToText(e.reqHeaders) || '(no headers)'), h('pre', {}, e.reqBody ? pretty(e.reqBody) : '(no body)')),
    h('div', { class: 'col', style: 'gap:6px' }, h('h3', { style: 'font-size:14px' }, 'Response: ' + (e.status || 'no HTTP response') + ', ' + e.outcome + ' (took ' + e.durationMs + ' ms)'),
      h('pre', {}, headersToText(e.respHeaders) || '(no headers)'), h('pre', {}, e.respBody ? pretty(e.respBody) : '(no body)'))));
}

/* ---------- connect device tab ---------- */
function renderConnect(v) {
  const p = v.profile, url = baseUrl(v);
  const first = p.endpoints.find(e => e.method === 'GET');
  return h('section', { class: 'card col', style: 'gap:18px;max-width:900px' },
    h('h2', { style: 'font-size:15px' }, 'Connect an Android device over the network'),
    h('ol', { class: 'steps' },
      h('li', {}, S.info && S.info.kind === 'ethernet'
        ? 'The laptop is on Ethernet. Connect the Android device to the Wi-Fi of the same router, so both are on one network. '
        : 'Connect the laptop and the Android device to the same Wi-Fi network. ',
        'The laptop\'s IP is ', h('strong', { class: 'mono' }, v.ip), '. If it changed, click Refresh at the top.'),
      h('li', {}, 'Click ', h('strong', {}, 'Start server'), ' on this profile. Allow port ', h('span', { class: 'mono' }, p.port), ' in the firewall once:',
        h('div', { class: 'small', style: 'margin-top:8px' }, 'Windows (run as Administrator):'),
        h('pre', { class: 'codeblock mono' }, `netsh advfirewall firewall add rule name="RestSim ${p.port}" dir=in action=allow protocol=TCP localport=${p.port}`),
        h('div', { class: 'small', style: 'margin-top:8px' }, 'Linux with ufw:'),
        h('pre', { class: 'codeblock mono' }, `sudo ufw allow ${p.port}/tcp`),
        h('div', { class: 'hint' }, 'Windows also asks "Allow access?" the first time restsim.exe opens a port. Tick Private networks and click Allow.')),
      h('li', {}, 'Set the base URL in the Android app:', h('div', { class: 'plain mono' }, url),
        h('button', { class: 'btn sm', style: 'margin-top:8px', onclick: () => copy(url) }, svg(ICON_COPY, 14), 'Copy')),
      scheme(p) === 'https' ? httpsSteps(v) : h('li', {}, 'Allow plain HTTP in the debug build only, in ', h('span', { class: 'mono' }, 'src/debug/res/xml/network_security_config.xml'), ':',
        h('pre', { class: 'codeblock mono' }, `<network-security-config>
  <domain-config cleartextTrafficPermitted="true">
    <domain includeSubdomains="false">${v.ip}</domain>
    <domain includeSubdomains="false">10.0.2.2</domain>
    <domain includeSubdomains="false">localhost</domain>
  </domain-config>
</network-security-config>`),
        h('div', { class: 'hint' }, 'Point to it from the debug AndroidManifest.xml: android:networkSecurityConfig="@xml/network_security_config". Release builds keep HTTP blocked. Or switch this profile to HTTPS to skip this step.')),
      h('li', {}, 'Test it: open ', h('span', { class: 'mono', style: 'overflow-wrap:anywhere' }, url + (first ? first.path : '')), ' in the device\'s browser', first ? '' : ' (add a GET endpoint first)', '. You should see the configured response, and the call appears in Request log.')),
    h('div', { class: 'note' }, h('strong', {}, 'Other ways to connect: '),
      'Android Studio emulator: ', h('span', { class: 'mono' }, `${scheme(p)}://10.0.2.2:${p.port}${p.basePath}`), '. ',
      'Genymotion: ', h('span', { class: 'mono' }, `${scheme(p)}://10.0.3.2:${p.port}${p.basePath}`), '. ',
      'USB cable with no Wi-Fi: run ', h('span', { class: 'mono' }, `adb reverse tcp:${p.port} tcp:${p.port}`), ' and use ', h('span', { class: 'mono' }, `${scheme(p)}://localhost:${p.port}${p.basePath}`), '.',
      scheme(p) === 'https' ? ' The HTTPS certificate covers all of these addresses.' : ''));
}

function httpsSteps(v) {
  const p = v.profile;
  const devUrl = `${scheme(p)}://${v.ip}:${p.port}${S.info.caPath}`;
  return h('li', {}, 'Make the debug app trust the RestSim certificate. You don\'t need cleartextTrafficPermitted. Pick one option:',
    h('div', { class: 'small', style: 'margin-top:10px' }, h('strong', {}, 'Option A (recommended, works on POS terminals too): '), 'ship the certificate inside the debug build.'),
    h('ol', { style: 'margin:6px 0 0;padding-left:20px', type: 'a' },
      h('li', {}, h('a', { href: '/api/ca.crt', download: 'restsim-ca.crt' }, 'Download restsim-ca.crt'), ' and save it as ', h('span', { class: 'mono' }, 'src/debug/res/raw/restsim_ca.crt')),
      h('li', {}, 'Add ', h('span', { class: 'mono' }, 'src/debug/res/xml/network_security_config.xml'), ':',
        h('pre', { class: 'codeblock mono' }, `<network-security-config>
  <debug-overrides>
    <trust-anchors>
      <certificates src="@raw/restsim_ca"/>
      <certificates src="system"/>
    </trust-anchors>
  </debug-overrides>
</network-security-config>`)),
      h('li', {}, 'Point to it from the debug AndroidManifest.xml: ', h('span', { class: 'mono' }, 'android:networkSecurityConfig="@xml/network_security_config"'), '. Release builds are not affected.')),
    h('div', { class: 'small', style: 'margin-top:10px' }, h('strong', {}, 'Option B: '), 'install the certificate on the device. Open ', h('span', { class: 'mono', style: 'overflow-wrap:anywhere' }, devUrl),
      ' in the device browser (accept the warning once), then go to Settings > Security > Encryption & credentials > Install a certificate > CA certificate. The app still needs ',
      h('span', { class: 'mono' }, '<certificates src="user"/>'), ' in its debug-overrides, because Android 7+ apps ignore user certificates by default.'),
    h('div', { class: 'hint' }, 'The certificate stays the same across restarts and IP changes, so you do this once per laptop. Fingerprint (SHA-256): ', h('span', { class: 'mono', style: 'overflow-wrap:anywhere' }, S.info.caFingerprint)));
}

/* ---------- start ---------- */
async function boot() {
  document.getElementById('importFile').addEventListener('change', ev => {
    const f = ev.target.files[0]; ev.target.value = '';
    if (f) importProfile(f);
  });
  try {
    S.info = await api('GET', '/api/info');
    await loadProfiles();
    render();
  } catch (e) {
    document.getElementById('app').replaceChildren(h('p', { style: 'padding:24px' }, 'Cannot reach RestSim: ' + e.message + '. Is restsim still running?'));
    return;
  }
  setInterval(pollLog, 1000);
  setInterval(pollStatus, 3000);
  window.addEventListener('beforeunload', ev => { if (S.saveTimer || S.saving) ev.preventDefault(); });
}
boot();
