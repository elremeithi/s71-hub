'use strict';
/* Dashboard web client: plain JS, no build step. */

// ---------------------------------------------------------------- utilities
const $ = (s, el = document) => el.querySelector(s);
const esc = (v) => String(v ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const enc = encodeURIComponent;
function bytes(n, dp = 1) {
  n = Number(n);
  if (!Number.isFinite(n)) return '–';
  const u = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
  let i = 0;
  while (Math.abs(n) >= 1000 && i < u.length - 1) { n /= 1000; i++; }
  return `${n.toFixed(i === 0 ? 0 : dp)} ${u[i]}`;
}
// Memory is sold and shown by Unraid in binary units (64 GB of RAM is 64 × 1024³ bytes).
function mem(n, dp = 1) {
  n = Number(n);
  if (!Number.isFinite(n)) return '–';
  const u = ['B', 'KB', 'MB', 'GB', 'TB'];
  let i = 0;
  while (Math.abs(n) >= 1024 && i < u.length - 1) { n /= 1024; i++; }
  return `${n.toFixed(i === 0 ? 0 : dp)} ${u[i]}`;
}
const rate = (n) => (Number.isFinite(Number(n)) ? bytes(n) + '/s' : '–');
function dur(sec) {
  sec = Math.max(0, Math.floor(Number(sec) || 0));
  const d = Math.floor(sec / 86400), h = Math.floor((sec % 86400) / 3600), m = Math.floor((sec % 3600) / 60);
  if (d) return `${d}d ${h}h`;
  if (h) return `${h}h ${m}m`;
  return `${m}m ${sec % 60}s`;
}
function uptimeSecs(v) {
  if (v == null) return null;
  if (/^\d+(\.\d+)?$/.test(String(v))) return Number(v);
  const t = Date.parse(v);
  return Number.isFinite(t) ? (Date.now() - t) / 1000 : null;
}
const pct = (n) => (Number.isFinite(Number(n)) ? `${Math.round(Number(n))}%` : '–');
const lvl = (p) => (p >= 90 ? 'bad' : p >= 75 ? 'warn' : 'ok');
const cname = (c) => (c.names?.[0] || c.id).replace(/^\//, '');
const when = (iso) => { const t = Date.parse(iso); return Number.isFinite(t) ? new Date(t).toLocaleString() : (iso || '–'); };
const ago = (iso) => { const t = Date.parse(iso); if (!Number.isFinite(t)) return ''; const s = (Date.now() - t) / 1000; return s < 90 ? 'just now' : dur(s) + ' ago'; };

const I = {
  dash: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect x="3" y="3" width="7" height="9" rx="1.5"/><rect x="14" y="3" width="7" height="5" rx="1.5"/><rect x="14" y="12" width="7" height="9" rx="1.5"/><rect x="3" y="16" width="7" height="5" rx="1.5"/></svg>',
  docker: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M21 8 12 3 3 8v8l9 5 9-5z"/><path d="m3 8 9 5 9-5M12 13v8"/></svg>',
  vm: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect x="2" y="4" width="20" height="13" rx="2"/><path d="M8 21h8M12 17v4"/></svg>',
  disk: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><ellipse cx="12" cy="5" rx="8" ry="3"/><path d="M4 5v14c0 1.7 3.6 3 8 3s8-1.3 8-3V5"/><path d="M4 12c0 1.7 3.6 3 8 3s8-1.3 8-3"/></svg>',
  more: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="5" cy="12" r="1.5"/><circle cx="12" cy="12" r="1.5"/><circle cx="19" cy="12" r="1.5"/></svg>',
  bell: '<svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M18 8a6 6 0 1 0-12 0c0 7-3 9-3 9h18s-3-2-3-9M13.7 21a2 2 0 0 1-3.4 0"/></svg>',
  play: '<svg viewBox="0 0 24 24" fill="currentColor"><path d="M7 4v16l13-8z"/></svg>',
  stop: '<svg viewBox="0 0 24 24" fill="currentColor"><rect x="6" y="6" width="12" height="12" rx="1.5"/></svg>',
  pause: '<svg viewBox="0 0 24 24" fill="currentColor"><rect x="6" y="5" width="4" height="14" rx="1"/><rect x="14" y="5" width="4" height="14" rx="1"/></svg>',
  restart: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2"><path d="M3 12a9 9 0 1 0 3-6.7L3 8"/><path d="M3 3v5h5"/></svg>',
  logs: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M14 3H6a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V9z"/><path d="M14 3v6h6M8 13h8M8 17h5"/></svg>',
  web: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3a14 14 0 0 1 0 18M12 3a14 14 0 0 0 0 18"/></svg>',
  update: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2"><path d="M12 3v12M7 10l5 5 5-5"/><path d="M5 21h14"/></svg>',
  power: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2"><path d="M12 3v9"/><path d="M6.3 7.3a8 8 0 1 0 11.4 0"/></svg>',
  bolt: '<svg viewBox="0 0 24 24" fill="currentColor"><path d="M13 2 4 14h7l-1 8 9-12h-7z"/></svg>',
  check: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2"><rect x="3" y="3" width="18" height="18" rx="4"/><path d="m8 12 3 3 5-6"/></svg>',
  archive: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2"><path d="m5 12 5 5L20 7"/></svg>',
  trash: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M4 7h16M10 11v6M14 11v6M6 7l1 13h10l1-13M9 7V4h6v3"/></svg>',
  close: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M6 6l12 12M18 6 6 18"/></svg>',
  chev: '<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="m9 6 6 6-6 6"/></svg>',
};

// ---------------------------------------------------------------- state
const S = {
  session: null, servers: [], sid: localStorage.getItem('rp.sid') || null,
  route: ['dashboard'], data: {}, errors: {}, timer: null,
  dfilter: localStorage.getItem('rp.dfilter') || 'all', dsearch: '', selectMode: false, selected: new Set(), statsOn: localStorage.getItem('rp.stats') === '1', stats: {},
  nType: 'UNREAD', activeJobs: new Set(JSON.parse(sessionStorage.getItem('rp.jobs') || '[]')),
};

function savePrefs() { localStorage.setItem('rp.dfilter', S.dfilter); localStorage.setItem('rp.stats', S.statsOn ? '1' : '0'); }

async function api(path, { method = 'GET', body, code } = {}) {
  const res = await fetch(path, {
    method, credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json', 'X-Requested-With': 'raidpilot', ...(code && { 'X-S71-Code': enc(code) }) },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  let data = null;
  try { data = await res.json(); } catch (_) {}
  if (res.status === 401 && data?.error === 'Not logged in') { S.session = { authed: false }; renderAuth(); throw new Error('Not logged in'); }
  if (!res.ok) throw new Error(data?.error || `HTTP ${res.status}`);
  return data;
}
// Render target of a view: its own section on the one-page view, else the page's #v.
const V = (k) => $('#v-' + k) || $('#v');
const HUB = () => !!S.session?.hub;
const sapi = (p, o) => api(`api/s/${enc(S.sid)}${p}`, o);

// ---------------------------------------------------------------- live updates
// Unraid's API can send CPU, memory, network, container load, notifications and new log lines as
// they come. Dashboard passes them on, and says every few seconds what is live. What isn't, or no
// longer, is asked for on a timer as before: isLive() then turns false by itself.
const Live = {
  es: null, url: '', at: 0, is: {}, again: 0,
  topics() {
    const [a, b] = S.route, t = ['notify'];
    if (a === 'home' || a === 'dashboard') t.push('metrics');
    if ((a === 'home' || a === 'docker') && S.statsOn) t.push('stats');
    if (S.follow) t.push('log');
    return b === 'servers' ? [] : t;
  },
  // Connects for what's on the screen. A hidden page lets go: browsers allow only a few connections.
  sync() {
    const t = S.sid && S.session?.authed && !document.hidden ? Live.topics() : [];
    const url = t.length ? `api/s/${enc(S.sid)}/live?${t.map((x) => 't=' + x).join('&')}${S.follow ? '&path=' + enc(S.follow.path) : ''}` : '';
    if (url === Live.url && (!url || Live.es.readyState !== EventSource.CLOSED || Date.now() < Live.again)) return;
    Live.es?.close();
    Object.assign(Live, { url, es: null, is: {} });
    if (!url) return;
    const es = Live.es = new EventSource(url);
    es.onerror = () => { Live.again = Date.now() + 60000; }; // it tries by itself, unless it was refused
    es.addEventListener('state', (e) => {
      const was = Live.is;
      Object.assign(Live, { is: JSON.parse(e.data), at: Date.now() });
      if (Live.is.log && !was.log) S.follow?.load();
    });
    es.onopen = () => { Live.is = {}; }; // what came in between is missing
    es.addEventListener('metrics', (e) => { if (S.data.overview) { S.data.overview.Metrics = { metrics: JSON.parse(e.data) }; paintMetrics(); } });
    es.addEventListener('stats', (e) => { S.stats = JSON.parse(e.data); paintStats(); });
    es.addEventListener('log', (e) => { const d = JSON.parse(e.data); if (d.reload) S.follow?.load(); else S.follow?.add(d.add); });
    es.addEventListener('notify', (e) => {
      const o = S.data.overview, n = JSON.parse(e.data);
      if (o) { o.NotifyCounts = { notifications: { overview: n } }; paintHeader(); }
      Notes.refresh();
    });
  },
};
const isLive = (topic) => !!Live.is[topic] && Date.now() - Live.at < 15000;
// A round that can be left out: it comes live, and nobody asked for it.
const canWait = (topic, first, at, ms) => !first && !S.asked && isLive(topic) && Date.now() - (at || 0) < ms;

function toast(msg, kind = '') {
  const el = document.createElement('div');
  el.className = kind;
  el.textContent = msg;
  $('#toast').appendChild(el);
  setTimeout(() => el.remove(), kind === 'bad' ? 6000 : 3000);
}

// ---------------------------------------------------------------- sheets
function openSheet(html, { wide = false, onClose } = {}) {
  const root = $('#sheet-root');
  const bd = document.createElement('div');
  bd.className = 'backdrop';
  bd.innerHTML = `<div class="sheet ${wide ? 'wide' : ''}" role="dialog"><div class="grab"></div>${html}</div>`;
  bd.addEventListener('click', (e) => { if (e.target === bd) bd.close(); });
  root.appendChild(bd);
  function close() { bd.remove(); onClose && onClose(); }
  bd.close = close;
  bd.sheet = bd.firstChild;
  // an X at the top right of each; a sheet that draws itself again gets it back
  const x = () => {
    if (bd.sheet.querySelector(':scope > .sheet-x')) return;
    bd.sheet.insertAdjacentHTML('afterbegin', '<div class="sheet-x"><button type="button" aria-label="Close" title="Close">✕</button></div>');
    bd.sheet.firstChild.firstChild.onclick = close;
  };
  x();
  new MutationObserver(x).observe(bd.sheet, { childList: true });
  return bd;
}
function closeTopSheet() { const s = $('#sheet-root').lastElementChild; s && s.close(); }
function confirmSheet({ title, text = '', ok = 'Confirm', danger = false, input = null, check = null }) {
  return new Promise((resolve) => {
    let done = false;
    const s = openSheet(`
      <h2>${esc(title)}</h2>
      ${text ? `<p class="muted">${text}</p>` : ''}
      ${input ? `<label class="field"><span>${esc(input.label)}</span><input id="cf-in" type="${input.type || 'text'}" value="${esc(input.value || '')}" placeholder="${esc(input.placeholder || '')}" ${input.type === 'password' ? 'autocomplete="current-password"' : 'autocomplete="off"'} ${input.digits ? 'inputmode="numeric"' : ''}></label>` : ''}
      ${check ? `<label class="row" style="margin:6px 0 14px"><input id="cf-ck" type="checkbox"> <span>${esc(check)}</span></label>` : ''}
      <div class="btns" style="margin-top:14px"><button class="btn grow" data-x="no">Cancel</button><button class="btn grow ${danger ? 'danger solid' : 'primary'}" data-x="yes">${esc(ok)}</button></div>`,
    { onClose: () => { if (!done) resolve(false); } });
    s.sheet.addEventListener('click', (e) => {
      const x = e.target.closest('[data-x]')?.dataset.x;
      if (!x) return;
      done = true;
      const val = x === 'yes' ? { value: $('#cf-in', s)?.value ?? '', checked: !!$('#cf-ck', s)?.checked } : false;
      s.close();
      resolve(val);
    });
    const field = $('#cf-in', s);
    if (field) { field.focus(); field.onkeydown = (e) => { if (e.key === 'Enter') $('[data-x=yes]', s).click(); }; }
  });
}
// A change that needs your code. In RaidPilot the hub checks it on the way, by the rule of its Server
// page; on its own, Dashboard asks for its password. Gives null when you change your mind.
async function withCode(ask, path, body = {}) {
  const totp = HUB() && S.session.code === 'totp';
  const r = await confirmSheet({ ...ask, input: { label: totp ? 'Code from your authenticator app' : HUB() ? 'Your hub password' : 'Your Dashboard password', type: totp ? 'text' : 'password', digits: totp } });
  if (!r) return null;
  return sapi(path, HUB() ? { method: 'POST', body, code: r.value } : { method: 'POST', body: { ...body, code: r.value } });
}

// ---------------------------------------------------------------- auth screens
async function boot() {
  try { S.session = await api('api/session'); } catch (e) { $('#app').innerHTML = `<div class="auth"><div class="err-box">${esc(e.message)}</div></div>`; return; }
  if (!S.session.authed) return renderAuth();
  await loadServers();
  start();
}
function renderAuth() {
  stopTimer();
  const setup = S.session?.setup;
  $('#app').innerHTML = `
    <div class="auth">
      <div class="logo"><img src="icon.svg" alt=""><div><h1>Dashboard</h1><div class="muted">Unraid, in your pocket</div></div></div>
      <form class="card" id="auth-form">
        <p style="margin-top:0">${setup ? 'Create the password that protects this Dashboard.' : 'Sign in to continue.'}</p>
        <label class="field"><span>Password</span><input type="password" name="password" autocomplete="${setup ? 'new-password' : 'current-password'}" required minlength="${setup ? 8 : 1}" autofocus></label>
        ${setup ? '<label class="field"><span>Repeat password</span><input type="password" name="password2" autocomplete="new-password" required></label>' : ''}
        <div id="auth-err"></div>
        <button class="btn primary block">${setup ? 'Create password' : 'Sign in'}</button>
      </form>
    </div>`;
  $('#auth-form').onsubmit = async (e) => {
    e.preventDefault();
    const f = new FormData(e.target);
    if (setup && f.get('password') !== f.get('password2')) { $('#auth-err').innerHTML = '<div class="err-box">Passwords do not match</div>'; return; }
    try {
      await api(setup ? 'api/setup' : 'api/login', { method: 'POST', body: { password: f.get('password') } });
      S.session = { authed: true };
      await loadServers();
      start();
    } catch (err) { $('#auth-err').innerHTML = `<div class="err-box">${esc(err.message)}</div>`; }
  };
}

async function loadServers() {
  S.servers = await api('api/servers');
  if (!S.servers.some((s) => s.id === S.sid)) S.sid = S.servers[0]?.id || null;
  if (S.sid) localStorage.setItem('rp.sid', S.sid);
}

// ---------------------------------------------------------------- shell & routing
const TABS = [['dashboard', 'Dashboard', I.dash], ['docker', 'Docker', I.docker], ['vms', 'VMs', I.vm], ['storage', 'Storage', I.disk], ['more', 'More', I.more]];

function paintHeader() {
  const o = S.data.overview;
  const dot = $('#conn-dot');
  if (dot) dot.className = `dot ${S.errors.conn ? 'bad' : o ? 'ok' : ''}`;
  const unread = o?.NotifyCounts?.notifications?.overview?.unread?.total || 0;
  const bell = $('header.top [data-to="more/notifications"]');
  if (bell) bell.innerHTML = I.bell + (unread ? `<span class="badge-count">${unread}</span>` : '');
  if (!S.data.containers && o?.Counts) {
    const n = o.Counts.docker.containers.filter((c) => c.isUpdateAvailable).length;
    const tab = $('nav.tabs [data-to=docker]');
    if (tab) { tab.querySelector('.badge-count')?.remove(); if (n) tab.insertAdjacentHTML('beforeend', `<span class="badge-count">${n}</span>`); }
  }
}
// Keep header badges current on every tab (the dashboard refreshes them itself).
async function headerTick() {
  if (!S.sid || document.hidden || S.route[0] === 'dashboard' || S.route[0] === 'home') return;
  try { S.data.overview = await sapi('/overview'); S.errors.conn = null; } catch (e) { S.errors.conn = e.message; }
  paintHeader();
}
function start() {
  setInterval(headerTick, 60000);
  setTimeout(headerTick, 300);
  window.onhashchange = () => route();
  setInterval(Live.sync, 5000);
  document.addEventListener('visibilitychange', Live.sync);
  route();
  resumeJobs();
}
function route() {
  const parts = (location.hash.replace(/^#\/?/, '') || (HUB() ? 'home' : localStorage.getItem('rp.tab') || 'dashboard')).split('/').map(decodeURIComponent);
  if (parts.join('/') === Notes.path && S.sid) { // a panel over the page that's there, not a page of its own
    if (!$('#main')) { S.route = [HUB() ? 'home' : 'dashboard']; renderShell(); showView(); }
    Notes.open();
    return;
  }
  if (Notes.el && $('#main') && parts.join('/') === S.route.join('/')) { // back to the page underneath, as it was
    [...$('#sheet-root').children].forEach((s) => s !== Notes.el && s.close());
    Notes.hide();
    return;
  }
  localStorage.setItem('rp.tab', parts.join('/'));
  S.route = parts;
  [...$('#sheet-root').children].forEach((s) => s.close());
  if (!S.sid) S.route = ['more', 'servers'];
  renderShell();
  showView();
}
const go = (hash) => { if (location.hash === '#/' + hash) route(); else { if (hash === Notes.path) Notes.before = history.length; location.hash = '#/' + hash; } };

function renderShell() {
  const srv = S.servers.find((s) => s.id === S.sid);
  const unread = S.data.overview?.NotifyCounts?.notifications?.overview?.unread?.total || 0;
  const ups = S.data.overview?.Counts?.docker?.containers?.filter((c) => c.isUpdateAvailable).length || 0;
  $('#app').innerHTML = `
    <header class="top">
      ${HUB() && S.route[0] !== 'home' ? `<button class="icon-btn" data-act="nav" data-to="home" title="Back to the start"><svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="m15 18-6-6 6-6"/></svg></button>` : ''}
      <div class="server-pick" data-act="pick-server" title="Switch server">
        <span class="dot ${S.errors.conn ? 'bad' : S.data.overview ? 'ok' : ''}" id="conn-dot"></span>
        <b class="ellipsis">${esc(srv?.name || 'No server')}</b>
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="m6 9 6 6 6-6"/></svg>
      </div>
      <div class="grow"></div>
      <span id="jobs-ind"></span>
      <button class="icon-btn" data-act="nav" data-to="more/notifications" title="Notifications">${I.bell}${unread ? `<span class="badge-count">${unread}</span>` : ''}</button>
    </header>
    <main id="main" class="${HUB() ? 'hub' : ''}"></main>
    ${HUB() ? '' : `<nav class="tabs">${TABS.map(([id, label, icon]) => `<button class="${S.route[0] === id ? 'active' : ''}" data-act="nav" data-to="${id}">${icon}<span>${label}</span>${id === 'docker' && ups ? `<span class="badge-count">${ups}</span>` : ''}</button>`).join('')}</nav>`}`;
  paintJobsIndicator();
}

function stopTimer() { clearInterval(S.timer); S.timer = null; }

function showView() {
  stopTimer();
  S.selectMode = false; S.selected.clear();
  const v = VIEWS[S.route[0] === 'more' && S.route[1] ? 'more/' + S.route[1] : S.route[0]] || VIEWS.dashboard;
  $('#main').innerHTML = v.shell ? v.shell() : '<div id="v"></div>';
  v.mount && v.mount();
  const refresh = async (first) => {
    if (!S.sid && v.needsServer !== false) return;
    try {
      if (v.load) await v.load(first);
      S.errors.view = null;
    } catch (e) {
      S.errors.view = e.message;
      if (e.message === 'Not logged in') return stopTimer();
    }
    if (VIEWS_ACTIVE() === v && (first || !document.querySelector('.armed'))) v.paint();
  };
  const VIEWS_ACTIVE = () => VIEWS[S.route[0] === 'more' && S.route[1] ? 'more/' + S.route[1] : S.route[0]] || VIEWS.dashboard;
  if (v.load && S.sid && $('#v')) $('#v').innerHTML = $('#v').innerHTML || '<div class="empty"><span class="spin"></span></div>';
  S.refresh = refresh;
  refresh(true);
  if (v.every) S.timer = setInterval(() => { if (!document.hidden) refresh(false); }, v.every);
  Live.sync();
}
const softRefresh = async () => {
  if (S.route[0] === 'home') VIEWS.home.last = {};
  if (!S.refresh) return showView();
  S.asked = true;
  try { await S.refresh(false); } finally { S.asked = false; }
};
const errBox = () => (S.errors.view ? `<div class="err-box"><b>Could not reach the server.</b><br>${esc(S.errors.view)}</div>` : '');

// ---------------------------------------------------------------- dashboard
const VIEWS = {};
VIEWS.dashboard = {
  every: 5000,
  async load(first) {
    if (S.data.overview && canWait('metrics', first, S.overviewAt, 15000)) return;
    try {
      const o = S.data.overview, live = isLive('metrics') && o?.Metrics;
      const got = await sapi('/overview' + (live ? '?live=1' : ''));
      S.data.overview = live ? { ...got, Metrics: S.data.overview.Metrics } : got;
      S.overviewAt = Date.now();
      S.errors.conn = null;
    } catch (e) { S.errors.conn = e.message; throw e; }
    paintHeader();
  },
  paint() {
    const o = S.data.overview;
    if (!o) { V('dashboard').innerHTML = errBox() || '<div class="empty"><span class="spin"></span></div>'; return; }
    const info = o.Info?.info, m = o.Metrics?.metrics, arr = o.ArraySummary?.array;
    const conts = o.Counts?.docker?.containers || [];
    const doms = o.VmCounts?.vms?.domains || [];
    const capK = arr?.capacity?.kilobytes;
    const capUsed = Number(capK?.used) * 1024, capTotal = Number(capK?.total) * 1024;
    const capPct = capTotal ? (100 * capUsed) / capTotal : null;
    const pc = arr?.parityCheckStatus;
    const { temps, fans } = readSensors(o.Temps?.metrics?.temperature?.sensors || []);
    const ups = o.Ups?.upsDevices || [];
    const nets = netsOf(m);
    const sectionErrs = Object.entries(o.errors || {}).filter(([k]) => !['Ups', 'Temps'].includes(k));
    V('dashboard').innerHTML = `${errBox()}${attentionCard(o)}
      <div class="grid">
        <div class="card">
          <h3>Server <span class="pill ${arr?.state === 'STARTED' ? 'ok' : 'warn'}">${esc(arr?.state || '–')}</span></h3>
          <div class="stat">${esc(info?.os?.hostname || '–')}</div>
          <dl class="kv" style="margin-top:8px">
            <dt>Unraid</dt><dd>${esc(info?.versions?.core?.unraid || '–')}</dd>
            <dt>API</dt><dd>${esc(info?.versions?.core?.api || '–')}</dd>
            <dt>Uptime</dt><dd>${info?.os?.uptime ? dur(uptimeSecs(info.os.uptime)) : '–'}</dd>
            <dt>CPU</dt><dd class="ellipsis">${esc(info?.cpu?.brand || '–')}${info?.cpu?.threads ? ` · ${info.cpu.cores}C/${info.cpu.threads}T` : ''}</dd>
            ${info?.system?.model ? `<dt>Board</dt><dd class="ellipsis">${esc([info.system.manufacturer, info.system.model].filter(Boolean).join(' '))}</dd>` : ''}
          </dl>
        </div>
        <div class="card" id="m-cpu">${cpuCard(m)}</div>
        <div class="card" id="m-mem">${memCard(m)}</div>
        <div class="card" data-act="nav" data-to="storage" style="cursor:pointer">
          <h3>Array <span>${capPct != null ? pct(capPct) : ''}</span></h3>
          <div class="bar ${lvl(capPct)}"><i style="width:${capPct || 0}%"></i></div>
          <dl class="kv" style="margin-top:10px"><dt>Used</dt><dd>${bytes(capUsed)} of ${bytes(capTotal)}</dd><dt>Free</dt><dd>${bytes(Number(capK?.free) * 1024)}</dd>
          <dt>Parity</dt><dd>${parityLabel(pc)}</dd></dl>
          ${pc?.running ? `<div class="bar info" style="margin-top:8px"><i style="width:${pc.progress || 0}%"></i></div>` : ''}
        </div>
      </div>
      <div class="section-title">At a glance</div>
      <div class="tiles">
        <div class="tile" data-act="nav" data-to="docker"><div class="muted small">Containers</div><div class="n">${conts.filter((c) => c.state === 'RUNNING').length}<span class="muted" style="font-size:15px"> / ${conts.length}</span></div><div class="small">${conts.filter((c) => c.isUpdateAvailable).length ? `<span class="pill accent">${conts.filter((c) => c.isUpdateAvailable).length} updates</span>` : '<span class="muted">running</span>'}</div></div>
        <div class="tile" data-act="nav" data-to="vms"><div class="muted small">VMs</div><div class="n">${doms.filter((d) => d.state === 'RUNNING').length}<span class="muted" style="font-size:15px"> / ${doms.length}</span></div><div class="small muted">running</div></div>
        ${nets.map((n) => `<div class="tile" data-net="${esc(n.name)}">${netTile(n)}</div>`).join('')}
      </div>
      ${temps.length || fans.length || ups.length ? '<div class="section-title">Sensors</div><div class="grid">' : ''}
      ${temps.length ? `<div class="card"><h3>Temperatures</h3><dl class="kv">${temps.map((t) => `<dt class="ellipsis" title="${esc(t.raw)}">${esc(t.name)}</dt><dd class="disk-temp ${t.unsure ? '' : tempCls(t.value, t.warn, t.crit)}" ${t.unsure ? 'title="A spare input on the motherboard chip: often nothing is connected to it, so this reading may mean nothing."' : ''}>${Math.round(t.value)}°C${t.unsure ? ' <span class="muted small">?</span>' : ''}</dd>`).join('')}</dl></div>` : ''}
      ${fans.length ? `<div class="card"><h3>Fans</h3><dl class="kv">${fans.map((f) => `<dt class="ellipsis" title="${esc(f.raw)}">${esc(f.name)}</dt><dd>${Math.round(f.value)} RPM</dd>`).join('')}</dl></div>` : ''}
      ${ups.map((u) => `<div class="card"><h3>UPS <span class="pill ${/online/i.test(u.status) ? 'ok' : 'warn'}">${esc(u.status)}</span></h3><div class="row between"><div><div class="stat">${u.battery?.chargeLevel ?? '–'}%</div><div class="muted small">${esc(u.name)} · ${esc(u.model)}</div></div><div style="text-align:right"><div>${u.power?.loadPercentage ?? '–'}% load</div><div class="muted small">${u.power?.currentPower ? Math.round(u.power.currentPower) + ' W · ' : ''}${dur(u.battery?.estimatedRuntime)} runtime</div></div></div></div>`).join('')}
      ${temps.length || fans.length || ups.length ? '</div>' : ''}
      ${sectionErrs.length ? `<p class="small muted" style="margin-top:16px">Some sections could not load (${sectionErrs.map(([k]) => esc(k)).join(', ')}). The API key may be missing a permission.</p>` : ''}`;
  },
};
// The parts that change every second when they come live: only these are drawn again then.
function cpuCard(m) {
  const cpu = m?.cpu?.percentTotal;
  return `<h3>CPU <span>${pct(cpu)}</span></h3>
    <div class="bar ${lvl(cpu)}"><i style="width:${cpu || 0}%"></i></div>
    <div class="cores">${(m?.cpu?.cpus || []).map((c) => `<i title="${pct(c.percentTotal)}"><b style="height:${c.percentTotal}%"></b></i>`).join('')}</div>`;
}
// Linux's available memory includes reclaimable cache. Unraid's raw "used"
// may count that cache while percentTotal does not. Derive all three values
// from a single snapshot, preferring total - available.
function memoryUsage(x) {
  const numeric = v => v != null && typeof v !== 'boolean' && String(v).trim() !== '' && Number.isFinite(Number(v)) && Number(v) >= 0 ? Number(v) : null;
  const total = numeric(x?.total), reportedAvailable = numeric(x?.available);
  const reportedPercent = numeric(x?.percentTotal);
  if (!(total > 0)) return { total: null, used: null, available: null, percent: null, estimated: false };
  if (reportedAvailable != null && reportedAvailable <= total) {
    const used = total - reportedAvailable;
    return { total, used, available: reportedAvailable, percent: used * 100 / total, estimated: false };
  }
  if (reportedPercent != null && reportedPercent <= 100) {
    const used = total * reportedPercent / 100;
    return { total, used, available: total - used, percent: reportedPercent, estimated: true };
  }
  return { total, used: null, available: null, percent: null, estimated: false };
}
function memCard(m) {
  const x = m?.memory, usage = memoryUsage(x);
  const display = n => n == null ? '–' : (usage.estimated ? '≈' : '') + mem(n);
  return `<h3>Memory <span>${usage.percent == null ? '–' : pct(usage.percent)}</span></h3>
    <div class="bar ${lvl(usage.percent)}"><i style="width:${usage.percent ?? 0}%"></i></div>
    <dl class="kv" style="margin-top:10px"><dt>Used</dt><dd>${display(usage.used)} of ${usage.total == null ? '–' : mem(usage.total)}</dd><dt>Available</dt><dd>${display(usage.available)}</dd>
    ${Number(x?.swapTotal) ? `<dt>Swap</dt><dd>${x.swapUsed == null ? '–' : mem(x.swapUsed)} / ${mem(x.swapTotal)}</dd>` : ''}</dl>`;
}
const netsOf = (m) => (m?.network || []).filter((n) => n.operstate !== 'down' && !/^(lo|veth|docker|virbr|vnet|shim)/.test(n.name)).slice(0, 2);
const netTile = (n) => `<div class="muted small">${esc(n.name)}</div><div style="font-weight:650;margin-top:4px">↓ ${rate(n.rxSec)}</div><div style="font-weight:650">↑ ${rate(n.txSec)}</div>`;
function paintMetrics() {
  const m = S.data.overview?.Metrics?.metrics;
  if (!m || !$('#m-cpu')) return;
  $('#m-cpu').innerHTML = cpuCard(m);
  $('#m-mem').innerHTML = memCard(m);
  for (const n of netsOf(m)) { const el = document.querySelector(`[data-net="${CSS.escape(n.name)}"]`); if (el) el.innerHTML = netTile(n); }
}
function attentionCard(o) {
  const upd = (o.Counts?.docker?.containers || []).filter((c) => c.isUpdateAvailable);
  const pc = o.ArraySummary?.array?.parityCheckStatus;
  const stopped = o.ArraySummary?.array && o.ArraySummary.array.state !== 'STARTED';
  const rows = [];
  if (stopped) rows.push(`<div class="act-row"><span class="pill warn">array</span><div class="grow">Array is ${esc(String(o.ArraySummary.array.state).toLowerCase())}</div><button class="btn sm primary" data-act="array-start">Start</button></div>`);
  if (pc?.errors && !pc.running) rows.push(`<div class="act-row"><span class="pill bad">parity</span><div class="grow">Last check found ${pc.errors} errors</div><button class="btn sm" data-act="nav" data-to="storage">View</button></div>`);
  for (const c of upd.slice(0, 5)) {
    const n = cname(c);
    const job = jobStatusOf(n);
    rows.push(`<div class="act-row"><span class="pill accent">update</span><div class="grow ellipsis">${esc(n)}</div>${job ? '<span class="spin"></span>' : `<button class="btn sm" data-act="c-update" data-name="${esc(n)}" data-confirm="Update?">Update</button>`}</div>`);
  }
  if (upd.length > 5) rows.push(`<div class="act-row"><div class="grow muted">and ${upd.length - 5} more</div><button class="btn sm" data-act="nav" data-to="docker">View all</button></div>`);
  if (!rows.length) return '';
  return `<div class="card attention" style="margin-bottom:12px"><h3>Needs attention ${upd.length > 1 ? `<button class="btn sm primary" data-act="docker-update-all" data-confirm="Update ${upd.length}?">Update all ${upd.length}</button>` : ''}</h3>${rows.join('')}</div>`;
}
function parityLabel(pc) {
  if (!pc) return '–';
  if (pc.running) return `${pc.paused ? 'Paused' : pc.correcting ? 'Correcting' : 'Checking'} ${pc.progress ?? 0}%${pc.speed ? ' · ' + esc(pc.speed) : ''}`;
  const s = { COMPLETED: 'OK', NEVER_RUN: 'Never run', CANCELLED: 'Cancelled', FAILED: 'Failed' }[pc.status] || pc.status;
  return `${s}${pc.date ? ' · ' + ago(pc.date) : ''}${pc.errors ? ` · <span style="color:var(--bad)">${pc.errors} errors</span>` : ''}`;
}
// readSensors sorts what Unraid lists as temperature sensors. The API passes on every reading of
// the motherboard chip, so fan speeds (RPM), voltages, power and alarm flags come through as
// "temperatures" too, and unused inputs read 0 or -128. Each reading is classed by its label:
// fans go to their own card in RPM; voltages, power, current and flags are left out; and a
// temperature is shown only when it is one a running server can have.
const SENSOR_FAN = /(^|[^a-z])(fan|pump|aio|cooler)([^a-z]|\d|$)|_fan|fan_|rpm/i;
const SENSOR_OTHER = /^(in|curr|power|energy|humidity|freq)\d*(_|$)|intrusion|beep|alarm|cpu_vid|^ppt$|watt|amp|volt|vcore|^vin|^avcc|^3vcc|^3vsb|^vbat|^vtt|^vdd|^vsoc|^vnb|^vmem|^vccin|^vccsa|^vccio|^dram|^\+?\d+(\.\d+)?\s*v$|\d(\.\d+)?v\b|^v\d|^[+-]\d+v/i;
const SENSOR_TEMP_TYPE = /temp|cpu|disk|nvme|gpu|motherboard|chipset|ambient|vrm|ssd/i;
function sensorKind(label, type) {
  const t = String(type || '');
  if (/fan|rpm/i.test(t) || SENSOR_FAN.test(label)) return 'fan';
  if (/volt|power|current|watt|amp/i.test(t) || SENSOR_OTHER.test(label)) return 'other';
  return 'temp'; // tempN, SYSTIN, CPUTIN, PECI, PCH_*, Tctl, Tccd, Package id, Core, Composite, edge...
}
function readSensors(list) {
  const temps = [], fans = [], names = {};
  const chip = /^[a-z0-9_]+-(isa|pci|i2c|acpi|virtual|platform|spi|hid|usb|nvme)-[0-9a-f]+\s+/i;
  const nice = (k) => {
    if (/^SYSTIN$/i.test(k)) return 'Motherboard';
    if (/^CPUTIN$/i.test(k)) return 'CPU socket (motherboard sensor)';
    if (/^PECI Agent (\d+)/i.test(k)) { const n = Number(k.match(/\d+/)[0]); return 'CPU' + (n ? ' ' + (n + 1) : ''); }
    if (/^(AUXTIN|TSI\d*_TEMP|SMBUSMASTER)/i.test(k)) return 'Spare input' + (k.match(/\d+/) ? ' ' + k.match(/\d+/)[0] : '');
    if (/^PCH_/i.test(k)) return 'Chipset';
    if (/^(Tctl|Tdie)$/i.test(k)) return 'CPU';
    if (/^Package id (\d+)/i.test(k)) return 'CPU' + (k.match(/\d+/)[0] !== '0' ? ' ' + (Number(k.match(/\d+/)[0]) + 1) : '');
    if (/^Tccd(\d+)/i.test(k)) return 'CPU die ' + k.match(/\d+/)[0];
    if (/^Core (\d+)/i.test(k)) return 'CPU core ' + k.match(/\d+/)[0];
    if (/^(edge|junction|mem)$/i.test(k)) return 'Graphics card' + (/edge/i.test(k) ? '' : ' (' + (/mem/i.test(k) ? 'memory' : 'hotspot') + ')');
    if (/^Composite$/i.test(k)) return 'NVMe drive';
    if (/^temp(\d+)$/i.test(k)) return 'Board sensor ' + k.match(/\d+/)[0];
    return k;
  };
  for (const t of list) {
    const raw = String(t.name || ''), v = Number(t.current?.value), k = raw.replace(chip, '').trim();
    if (!isFinite(v)) continue;
    const kind = SENSOR_TEMP_TYPE.test(t.type || '') && !SENSOR_FAN.test(k) && !SENSOR_OTHER.test(k) ? 'temp' : sensorKind(k, t.type);
    if (kind === 'fan') {
      if (v > 0 && v < 30000) fans.push({ name: /GPU/i.test(t.type || '') || /^(amdgpu|nouveau|nvidia|radeon)/i.test(raw) ? 'Graphics card fan' : /^fan(\d+)$/i.test(k) ? 'Fan ' + k.match(/\d+/)[0] : k, raw, value: v });
      continue;
    }
    if (kind !== 'temp') continue;
    if (v <= 0 || v >= 125) continue; // an unused input, or not a temperature at all
    const cpu = /CPU/i.test(t.type || '') || /^(CPUTIN|PECI|Tctl|Tdie|Tccd|Package|Core)/i.test(k);
    const nvme = /NVME/i.test(t.type || '') || /^Composite|^Sensor \d/i.test(k), disk = /DISK/i.test(t.type || '');
    const warn = t.warning ?? (cpu ? 85 : nvme ? 70 : disk ? 45 : 60);
    const crit = t.critical ?? (cpu ? 95 : nvme ? 80 : disk ? 55 : 75);
    const name = nice(k);
    names[name] = (names[name] || 0) + 1;
    temps.push({ name, raw, value: v, warn, crit, unsure: /^(AUXTIN|TSI\d*_TEMP|SMBUSMASTER)/i.test(k), loc: t.location });
  }
  for (const t of temps) if ((names[t.name] > 1 || t.name === 'NVMe drive') && t.loc) t.name += ' · ' + t.loc; // same-model disks
  // the same name twice even then (CPU cores, several chips): number them
  for (const group of [temps, fans]) {
    const seen = {};
    for (const t of group) { seen[t.name] = (seen[t.name] || 0) + 1; if (seen[t.name] > 1) t.name += ' (' + seen[t.name] + ')'; }
  }
  return { temps, fans };
}

function tempCls(v, warn = 45, crit = 55) { return v == null ? '' : v >= (crit || 55) ? 'hot' : v >= (warn || 45) ? 'warm' : ''; }

// ---------------------------------------------------------------- docker
const sv = (icon, size = 18) => icon.replace('<svg', `<svg width="${size}" height="${size}"`);
VIEWS.docker = {
  every: 15000,
  shell: () => `
    <div class="toolbar">
      <input class="search" id="dsearch" type="search" placeholder="Search containers  ( / )" value="${esc(S.dsearch)}">
      <button class="btn" data-act="docker-check" title="Ask Unraid to check registries for new images">${sv(I.restart, 16)}<span>Check</span></button>
      <button class="btn primary" id="upd-all" data-act="docker-update-all">Update all</button>
      <button class="btn" data-act="select-mode" title="Select several containers (or long-press a row)">${sv(I.check, 16)}<span>Select</span></button>
      <button class="btn" data-act="docker-menu" title="More Docker actions">${sv(I.more, 16)}</button>
    </div>
    <div class="chips" id="dchips"></div>
    <div id="v" style="margin-top:12px"></div><div id="selbar"></div>`,
  mount() {
    $('#dsearch').oninput = (e) => { S.dsearch = e.target.value; VIEWS.docker.paint(); };
  },
  async load() {
    // Without folders there's nothing to ask again.
    const [list, folders] = await Promise.all([sapi('/docker'), S.data.folders && !hasFolders() ? S.data.folders : sapi('/folders').catch(() => ({ entries: null }))]);
    S.data.containers = list; S.data.folders = folders;
    paintDockerBadge();
    if (S.statsOn && !isLive('stats')) loadStats();
  },
  paint() {
    const list = S.data.containers || [];
    const n = { all: list.length, running: list.filter((c) => c.state === 'RUNNING').length, stopped: list.filter((c) => c.state !== 'RUNNING').length, updates: list.filter((c) => c.isUpdateAvailable).length };
    $('#dchips').innerHTML = [['all', 'All'], ['running', 'Running'], ['stopped', 'Stopped'], ['updates', 'Updates']].map(([k, l]) => `<button class="chip ${S.dfilter === k ? 'active' : ''}" data-act="dfilter" data-f="${k}">${l} ${n[k]}</button>`).join('') +
      `<button class="chip ${S.statsOn ? 'active' : ''}" data-act="toggle-stats">Live stats</button>`;
    const ua = $('#upd-all');
    ua.textContent = n.updates ? `Update all (${n.updates})` : 'Update all';
    ua.disabled = !n.updates;
    ua.dataset.confirm = `Update ${n.updates}?`;
    const q = S.dsearch.toLowerCase();
    const shown = list.filter((c) => (S.dfilter === 'running' ? c.state === 'RUNNING' : S.dfilter === 'stopped' ? c.state !== 'RUNNING' : S.dfilter === 'updates' ? c.isUpdateAvailable : true))
      .filter((c) => !q || cname(c).toLowerCase().includes(q) || c.image.toLowerCase().includes(q));
    const rows = hasFolders() && S.dfilter === 'all' && !q ? folderRows(list) : shown.map((c) => containerRow(c));
    V('docker').innerHTML = errBox() + (!S.data.containers ? '' : rows.length ? `<div class="list">${rows.join('')}</div>` : `<div class="empty">No containers match.${S.dfilter !== 'all' || q ? ' <a href="#" data-act="dfilter" data-f="all" data-clear="1">Show all</a>' : ''}</div>`);
    paintSelectBar();
  },
};
function paintDockerBadge() {
  const n = (S.data.containers || []).filter((c) => c.isUpdateAvailable).length;
  const tab = $('nav.tabs [data-to=docker]');
  if (tab) { tab.querySelector('.badge-count')?.remove(); if (n) tab.insertAdjacentHTML('beforeend', `<span class="badge-count">${n}</span>`); }
}
function stateCls(s) { return { RUNNING: 'ok', PAUSED: 'warn', EXITED: 'bad' }[s] || ''; }
function containerIcon(c) {
  const letter = esc(cname(c)[0]?.toUpperCase() || '?');
  return c.iconUrl ? `${letter}<img src="${esc(c.iconUrl)}" alt="" loading="lazy" referrerpolicy="no-referrer" onerror="this.remove()">` : letter;
}
const webOf = (c) => (c.webUiUrl && /^https?:\/\//.test(c.webUiUrl) ? c.webUiUrl : null);
// Names of containers inside a running update job, with their job status.
function jobStatusOf(name) {
  for (const w of watchers.values()) {
    const it = w.job && !w.job.done && w.job.items.find((x) => x.name === name);
    if (it && it.status !== 'done' && it.status !== 'failed') return it.status;
  }
  return null;
}
// Container folders and order, which Unraid's API keeps. A container is known there by its name. Without
// a folder the list stays as it always was.
const hasFolders = () => (S.data.folders?.entries || []).some((e) => e.type === 'folder');
const closedFolders = new Set(JSON.parse(localStorage.getItem('rp.closed') || '[]'));
const folderEntry = (id) => (S.data.folders?.entries || []).find((e) => e.id === id);
const siblings = (e) => S.data.folders.entries.filter((x) => x.parentId === e.parentId);
function folderRows(list) {
  const entries = S.data.folders.entries, left = new Set(list), hidden = new Set(), rows = [];
  const top = Math.min(...entries.map((e) => e.depth));
  for (const e of entries) {
    const c = e.type === 'folder' ? null : list.find((x) => x.names?.[0] === e.id);
    if (c) left.delete(c);
    if (hidden.has(e.parentId)) { if (e.type === 'folder') hidden.add(e.id); continue; }
    if (c) rows.push(containerRow(c, e.depth - top));
    if (e.type !== 'folder') continue;
    const closed = closedFolders.has(e.id), n = entries.filter((x) => x.parentId === e.id).length;
    if (closed) hidden.add(e.id);
    rows.push(`<div class="item frow" style="padding-left:${14 + 18 * (e.depth - top)}px" data-act="folder" data-id="${esc(e.id)}" aria-expanded="${!closed}">
      <span class="fchev ${closed ? '' : 'open'}">${I.chev}</span><div class="grow"><span class="title">${esc(e.name)}</span> <span class="muted small">${n}</span></div>
      <button class="qbtn" data-act="folder-menu" data-id="${esc(e.id)}" title="Folder" aria-label="Change ${esc(e.name)}">${sv(I.more)}</button></div>`);
  }
  return [...rows, ...[...left].map((c) => containerRow(c))];
}
async function folderDo(what, body) {
  try { S.data.folders = await sapi('/folders/' + what, { method: 'POST', body }); } catch (e) { toast(e.message, 'bad'); }
  repaintDocker();
}
async function newFolder(items = []) {
  const r = await confirmSheet({ title: 'New folder', text: items.length ? `With ${items.length} container${items.length > 1 ? 's' : ''}.` : '', ok: 'Create', input: { label: 'Name' } });
  if (r && r.value.trim()) folderDo('create', { name: r.value, items });
}
function containerRow(c, depth = 0) {
  const n = cname(c);
  const sel = S.selected.has(n);
  const running = c.state === 'RUNNING', paused = c.state === 'PAUSED';
  const job = jobStatusOf(n);
  const web = webOf(c);
  const qb = (act, icon, title, extra = '', attrs = '') => `<button class="qbtn ${extra}" data-act="${act}" data-id="${esc(c.id)}" data-name="${esc(n)}" title="${title}" aria-label="${title} ${esc(n)}" ${attrs}>${sv(icon)}</button>`;
  const sub = job ? `<span style="color:var(--info)">${job === 'queued' ? 'Queued for update' : 'Updating…'}</span>`
    : statsOf(c) || esc(c.status || c.state?.toLowerCase());
  return `<div class="item crow ${sel ? 'selected' : ''}" ${depth ? `style="padding-left:${14 + 18 * depth}px"` : ''} data-act="${S.selectMode ? 'dsel' : 'container'}" data-name="${esc(n)}">
    ${S.selectMode ? `<span class="check">${sel ? '✓' : ''}</span>` : ''}
    <div class="ico">${containerIcon(c)}<span class="sdot ${stateCls(c.state)}"></span></div>
    <div class="grow">
      <div class="row"><span class="title ellipsis">${esc(n)}</span>${c.isUpdateAvailable && !job ? '<span class="pill accent">update</span>' : ''}${c.isRebuildReady ? '<span class="pill info">rebuild</span>' : ''}</div>
      <div class="muted small ellipsis" ${job ? '' : `data-stats="${esc(c.id)}"`}>${sub}</div>
    </div>
    ${S.selectMode ? '' : `<div class="qa">
      ${job ? '<span class="spin"></span>' : `
      ${c.isUpdateAvailable ? qb('c-update', I.update, 'Update', 'accent', 'data-confirm="Update?"') : ''}
      ${qb('c-force', I.bolt, 'Force update', 'wide-only', 'data-confirm="Force?"')}
      ${qb('c-logs', I.logs, 'Logs', 'wide-only')}
      ${web ? `<a class="qbtn wide-only" href="${esc(web)}" target="_blank" rel="noopener noreferrer" title="Open WebUI">${sv(I.web)}</a>` : '<span class="qslot wide-only"></span>'}
      ${running ? qb('c-do', I.restart, 'Restart', '', 'data-op="restart"') : '<span class="qslot"></span>'}
      ${paused ? qb('c-do', I.play, 'Resume', 'ok', 'data-op="unpause"') : running ? qb('c-do', I.stop, 'Stop', 'bad', 'data-op="stop" data-confirm="Stop?"') : qb('c-do', I.play, 'Start', 'ok', 'data-op="start"')}`}
    </div>`}
  </div>`;
}
function statsOf(c) {
  const st = S.statsOn && c.state === 'RUNNING' && S.stats[c.id];
  return st ? `CPU ${st.cpuPercent.toFixed(1)}% · RAM ${esc(st.memUsage.split('/')[0].trim())}` : '';
}
function paintStats() {
  for (const el of document.querySelectorAll('[data-stats]')) {
    const c = (S.data.containers || []).find((x) => x.id === el.dataset.stats), text = c && statsOf(c);
    if (text) el.innerHTML = text;
  }
}
function paintSelectBar() {
  const el = $('#selbar');
  if (!el) return;
  const k = S.selected.size;
  const b = (op, label, extra = '', confirm = '') => `<button class="btn sm ${extra}" data-act="bulk" data-op="${op}" ${k ? '' : 'disabled'} ${confirm ? `data-confirm="${confirm}"` : ''}>${label}</button>`;
  el.innerHTML = S.selectMode ? `<div class="select-bar">
    <div class="row between" style="width:100%"><span><b>${k}</b> selected · <a href="#" data-act="dsel-all">${k === (S.data.containers || []).length ? 'None' : 'All'}</a></span><button class="btn sm" data-act="dsel-cancel">Done</button></div>
    <div class="btns" style="width:100%">${b('start', 'Start')}${b('stop', 'Stop', '', 'Stop?')}${b('restart', 'Restart')}${S.data.folders?.entries ? b('folder', 'New folder') : ''}${b('update', 'Update', '', 'Update?')}${b('force', `${sv(I.bolt, 14)} Force`, 'primary', 'Force?')}</div>
  </div>` : '';
}
async function loadStats() {
  try {
    const got = await sapi('/docker/stats');
    if (isLive('stats')) return; // it came live in the meantime
    S.stats = got;
    if (S.route[0] === 'docker') VIEWS.docker.paint();
  } catch (e) { toast(e.message, 'bad'); S.statsOn = false; savePrefs(); }
}
function patchContainer(id, patch) {
  const c = (S.data.containers || []).find((x) => x.id === id);
  if (c && patch) Object.assign(c, patch);
}
function repaintDocker() {
  if (S.route[0] === 'docker') VIEWS.docker.paint();
  if (S.csheet && document.body.contains(S.csheet.el)) containerSheet(S.csheet.name);
}

function containerSheet(name) {
  const c = (S.data.containers || []).find((x) => cname(x) === name);
  if (!c) return;
  const running = c.state === 'RUNNING', paused = c.state === 'PAUSED';
  const ports = (c.ports || []).filter((p) => p.publicPort).map((p) => `${p.publicPort}→${p.privatePort}/${String(p.type).toLowerCase()}`).join(', ');
  const web = webOf(c);
  const job = jobStatusOf(name);
  const a = (act, icon, label, extra = '', attrs = '') => `<button class="btn ${extra}" data-act="${act}" data-id="${esc(c.id)}" data-name="${esc(name)}" ${attrs}>${icon}<span>${label}</span></button>`;
  const html = `
    <div class="row" style="gap:14px">
      <div class="item" style="padding:0;border:0;cursor:default;background:none"><div class="ico" style="width:52px;height:52px">${containerIcon(c)}</div></div>
      <div class="grow"><h2 class="ellipsis">${esc(name)}</h2><div class="muted small ellipsis mono">${esc(c.image)}</div></div>
      <span class="pill ${stateCls(c.state)}">${esc(c.state?.toLowerCase())}</span>
    </div>
    <div class="muted small" style="margin-top:6px">${job ? '<span class="spin" style="width:12px;height:12px"></span> Update in progress' : esc(c.status)}</div>
    <div class="action-grid">
      ${paused ? a('c-do', I.play, 'Resume', '', 'data-op="unpause"') : running ? a('c-do', I.stop, 'Stop', '', 'data-op="stop" data-confirm="Stop it?"') : a('c-do', I.play, 'Start', '', 'data-op="start"')}
      ${running || paused ? a('c-do', I.restart, 'Restart', '', 'data-op="restart"') : ''}
      ${running ? a('c-do', I.pause, 'Pause', '', 'data-op="pause"') : ''}
      ${a('c-logs', I.logs, 'Logs')}
      ${web ? `<a class="btn" href="${esc(web)}" target="_blank" rel="noopener noreferrer">${I.web}<span>WebUI</span></a>` : ''}
      ${c.isUpdateAvailable ? a('c-update', I.update, 'Update', 'primary', 'data-confirm="Update now?"') : ''}
      ${a('c-force', I.bolt, 'Force update', c.isUpdateAvailable ? '' : 'primary', 'data-confirm="Re-pull now?"')}
    </div>
    <div class="act-row"><div class="grow"><b>Autostart</b><div class="muted small">Start with the array</div></div>
      <label class="switch"><input type="checkbox" data-act="c-autostart" data-id="${esc(c.id)}" ${c.autoStart ? 'checked' : ''}><i></i></label></div>
    ${hasFolders() && folderEntry(c.names?.[0]) ? `<div class="act-row"><div class="grow"><b>Folder</b><div class="muted small">And its place in the list</div></div>
      <select class="btn sm" data-act="c-folder" data-id="${esc(c.names[0])}" aria-label="Folder"><option value="${esc(S.data.folders.root)}">None</option>${S.data.folders.entries.filter((e) => e.type === 'folder').map((e) => `<option value="${esc(e.id)}" ${folderEntry(c.names[0]).parentId === e.id ? 'selected' : ''}>${esc(e.name)}</option>`).join('')}</select>
      <button class="btn sm" data-act="entry-move" data-id="${esc(c.names[0])}" data-by="-1" aria-label="Move up">↑</button><button class="btn sm" data-act="entry-move" data-id="${esc(c.names[0])}" data-by="1" aria-label="Move down">↓</button></div>` : ''}
    <dl class="kv small" style="margin:6px 0 12px">
      <dt>Update</dt><dd>${c.isUpdateAvailable ? '<span class="pill accent">available</span>' : c.isUpdateAvailable === false ? 'up to date' : 'unknown'}</dd>
      <dt>Network</dt><dd>${esc(c.hostConfig?.networkMode || '–')}</dd>
      ${ports ? `<dt>Ports</dt><dd class="mono">${esc(ports)}</dd>` : ''}
      ${c.lanIpPorts?.length ? `<dt>LAN</dt><dd class="mono">${esc(c.lanIpPorts.join(', '))}</dd>` : ''}
      <dt>Created</dt><dd>${c.created ? new Date(c.created * 1000).toLocaleString() : '–'}</dd>
      <dt>ID</dt><dd class="mono">${esc(c.id.split(':').pop().slice(0, 12))}</dd>
      <dt>Template</dt><dd class="mono ellipsis">${c.templatePath ? esc(c.templatePath.split('/').pop()) : '<span style="color:var(--warn)">none: updates may fail</span>'}</dd>
    </dl>
    <div class="muted small">Force update re-pulls the image and re-creates the container from its template, even when Unraid says it is current. Appdata is kept.</div>
    <div class="btns" style="margin-top:12px">
      ${c.projectUrl ? `<a class="btn sm" href="${esc(c.projectUrl)}" target="_blank" rel="noopener noreferrer">Project</a>` : ''}
      ${c.supportUrl ? `<a class="btn sm" href="${esc(c.supportUrl)}" target="_blank" rel="noopener noreferrer">Support</a>` : ''}
      <div class="grow"></div>
      ${a('c-remove', '', 'Remove', 'sm danger', 'data-confirm="Remove?"')}
      ${a('c-remove', '', 'Remove + image', 'sm danger', 'data-image="1" data-confirm="Remove both?"')}
    </div>`;
  if (S.csheet && document.body.contains(S.csheet.el)) {
    S.csheet.name = name;
    S.csheet.el.sheet.innerHTML = '<div class="grab"></div>' + html;
    return;
  }
  S.csheet = { name, el: openSheet(html, { onClose: () => { S.csheet = null; } }) };
}

async function logsSheet(id, name) {
  let tail = 300, follow = null;
  const s = openSheet(`<div class="row between wrap"><h2 class="ellipsis">${esc(name)} logs</h2>
    <div class="row"><select id="lt" class="btn sm"><option>100</option><option selected>300</option><option>1000</option><option>3000</option></select>
    <label class="row small"><input type="checkbox" id="lf" checked> Follow</label></div></div>
    <input class="search" id="lq" placeholder="Filter lines" style="width:100%;margin-top:10px">
    <pre class="console mono" id="lo"><span class="spin"></span></pre>`, { wide: true, onClose: () => clearInterval(follow) });
  let lines = [];
  const draw = () => {
    const pre = $('#lo', s);
    const q = $('#lq', s).value.toLowerCase();
    const atBottom = pre.scrollTop + pre.clientHeight >= pre.scrollHeight - 30;
    pre.textContent = lines.filter((l) => !q || l.toLowerCase().includes(q)).join('\n') || '(no output)';
    if (atBottom) pre.scrollTop = pre.scrollHeight;
  };
  const load = async () => {
    try {
      const r = await sapi(`/docker/${enc(id)}/logs?tail=${tail}`);
      lines = r.map((l) => `${l.timestamp ? new Date(l.timestamp).toLocaleTimeString('en-GB') + '  ' : ''}${l.message}`);
      draw();
    } catch (e) { $('#lo', s).textContent = e.message; }
  };
  $('#lt', s).onchange = (e) => { tail = Number(e.target.value); load(); };
  $('#lq', s).oninput = draw;
  $('#lf', s).onchange = (e) => { clearInterval(follow); follow = e.target.checked ? setInterval(load, 4000) : null; };
  follow = setInterval(load, 4000);
  await load();
  const pre = $('#lo', s); pre.scrollTop = pre.scrollHeight;
}

// ---------------------------------------------------------------- jobs (updates) + progress dock
async function runUpdate(body) {
  try {
    const { jobId } = await sapi('/docker/update', { method: 'POST', body });
    S.activeJobs.add(jobId); saveJobs();
    watchJob(jobId);
  } catch (e) { toast(e.message, 'bad'); }
}
function saveJobs() { sessionStorage.setItem('rp.jobs', JSON.stringify([...S.activeJobs])); paintDock(); }
function paintJobsIndicator() { paintDock(); }
const finishedJobs = new Map(); // id -> job, shown briefly in the dock after finishing
function paintDock() {
  let el = $('#dock');
  if (!el) { el = document.createElement('div'); el.id = 'dock'; document.body.appendChild(el); }
  const rows = [];
  for (const w of watchers.values()) {
    const j = w.job;
    if (!j) continue;
    const done = j.items.filter((x) => x.status === 'done' || x.status === 'failed').length;
    const cur = j.items.find((x) => x.status === 'running');
    rows.push(`<div class="dock-item" data-act="job" data-id="${j.id}"><span class="spin"></span><div class="grow"><div class="ellipsis"><b>${esc(j.title)}</b></div>
      <div class="muted small ellipsis">${cur ? 'Now: ' + esc(cur.name) + ' · ' : ''}${done}/${j.items.length} done</div>
      <div class="bar info" style="height:4px;margin-top:5px"><i style="width:${(100 * done) / j.items.length}%"></i></div></div><span class="small muted">Details</span></div>`);
  }
  for (const j of finishedJobs.values()) {
    rows.push(`<div class="dock-item ${j.ok ? 'ok' : 'bad'}" data-act="job" data-id="${j.id}"><span>${j.ok ? '✓' : '✗'}</span><div class="grow ellipsis"><b>${esc(j.title)}</b> ${j.ok ? 'done' : 'finished with errors'}</div><span class="small muted">Log</span></div>`);
  }
  el.innerHTML = rows.join('');
}
function resumeJobs() { for (const id of S.activeJobs) watchJob(id); }
const watchers = new Map();
function watchJob(id, onUpdate) {
  let w = watchers.get(id);
  if (!w) {
    w = { from: 0, output: '', job: null, subs: new Set() };
    watchers.set(id, w);
    const tick = async () => {
      try {
        const j = await api(`api/jobs/${id}?from=${w.from}`);
        const prev = w.job ? w.job.items.map((x) => x.status).join() : '';
        w.output += j.output; w.from = j.length; w.job = j;
        w.subs.forEach((f) => f(w));
        paintDock();
        if (prev !== j.items.map((x) => x.status).join()) repaintDocker();
        if (j.done) {
          S.activeJobs.delete(id); watchers.delete(id);
          finishedJobs.set(id, { ...j, output: w.output });
          setTimeout(() => { finishedJobs.delete(id); paintDock(); }, 10000);
          saveJobs();
          if (S.route[0] === 'docker' || S.route[0] === 'dashboard' || S.route[1] === 'plugins') softRefresh();
          return;
        }
      } catch (e) {
        if (/Unknown job/.test(e.message)) { S.activeJobs.delete(id); saveJobs(); watchers.delete(id); return; }
      }
      setTimeout(tick, 1000);
    };
    tick();
  }
  if (onUpdate) { w.subs.add(onUpdate); if (w.job) onUpdate(w); }
  return () => onUpdate && w.subs.delete(onUpdate);
}
async function jobSheet(id) {
  let unsub = () => {};
  const s = openSheet(`<h2 id="jt">Loading…</h2><div class="progress-list" id="ji" style="margin-top:10px"></div><pre class="console mono" id="jo"></pre>`, { wide: true, onClose: () => unsub() });
  const draw = (j, output) => {
    $('#jt', s).innerHTML = `${j.done ? '' : '<span class="spin"></span> '}${esc(j.title)}`;
    $('#ji', s).innerHTML = j.items.map((it) => `<div class="act-row"><span class="grow">${esc(it.name)}</span><span class="pill ${{ done: 'ok', failed: 'bad', running: 'info' }[it.status] || ''}">${it.status === 'running' ? '<span class="spin" style="width:12px;height:12px"></span> ' : ''}${esc(it.status)}</span></div>`).join('');
    const pre = $('#jo', s);
    pre.textContent = output;
    pre.scrollTop = pre.scrollHeight;
  };
  if (watchers.has(id)) unsub = watchJob(id, (w) => draw(w.job, w.output));
  else {
    try { const j = await api(`api/jobs/${id}`); draw(j, j.output); } catch (e) { $('#jt', s).textContent = e.message; }
  }
}
async function jobsList() {
  const jobs = await api('api/jobs');
  openSheet(`<h2>Recent jobs</h2><div class="list" style="margin-top:10px">${jobs.length ? jobs.map((j) => `<div class="item" data-act="job" data-id="${j.id}"><div class="grow"><div class="title">${esc(j.title)}</div><div class="muted small">${new Date(j.started).toLocaleString()}</div></div><span class="pill ${j.done ? (j.ok ? 'ok' : 'bad') : 'info'}">${j.done ? (j.ok ? 'done' : 'errors') : 'running'}</span></div>`).join('') : '<div class="empty">No jobs yet.</div>'}</div>`);
}

// ---------------------------------------------------------------- what's happening
// Names what keeps the server busy: parity check, mover, file transfers (which computer), containers,
// VMs, anything else. Parity, mover, network and disks come from the Unraid API; who is doing the
// reading and writing comes from RaidPilot, which reads the process list of the server it runs on.
const AI = {
  parity: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M12 3 4 6v6c0 4.5 3.4 8.3 8 9 4.6-.7 8-4.5 8-9V6z"/><path d="m9 12 2 2 4-4"/></svg>',
  mover: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M4 7h13l-3-3M20 17H7l3 3"/></svg>',
  pc: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect x="3" y="4" width="18" height="12" rx="2"/><path d="M8 20h8M12 16v4"/></svg>',
  alert: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M12 3 2 20h20z"/><path d="M12 10v4M12 17.5v.01"/></svg>',
  cog: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.7 1.7 0 0 0 .3 1.8l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.7 1.7 0 0 0-1.8-.3 1.7 1.7 0 0 0-1 1.5V21a2 2 0 1 1-4 0v-.1a1.7 1.7 0 0 0-1.1-1.5 1.7 1.7 0 0 0-1.8.3l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1a1.7 1.7 0 0 0 .3-1.8 1.7 1.7 0 0 0-1.5-1H3a2 2 0 1 1 0-4h.1a1.7 1.7 0 0 0 1.5-1.1 1.7 1.7 0 0 0-.3-1.8l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1a1.7 1.7 0 0 0 1.8.3H9a1.7 1.7 0 0 0 1-1.5V3a2 2 0 1 1 4 0v.1a1.7 1.7 0 0 0 1 1.5 1.7 1.7 0 0 0 1.8-.3l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.7 1.7 0 0 0-.3 1.8V9a1.7 1.7 0 0 0 1.5 1H21a2 2 0 1 1 0 4h-.1a1.7 1.7 0 0 0-1.5 1z"/></svg>',
  net: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M7 4v16M7 20l-3-3M7 20l3-3M17 20V4M17 4l-3 3M17 4l3 3"/></svg>',
};
const MB = 1e6;

VIEWS.activity = {
  async load() {
    const [a, h] = await Promise.allSettled([
      sapi('/activity'),
      HUB() ? fetch('/api/activity', { credentials: 'same-origin', headers: { Accept: 'application/json' } }).then((r) => (r.ok ? r.json() : null)) : Promise.resolve(null),
    ]);
    if (a.status === 'rejected' && !(h.value && h.value.available)) throw a.reason;
    S.data.activity = { api: a.status === 'fulfilled' ? a.value : null, hub: h.status === 'fulfilled' ? h.value : null, at: Date.now() };
  },
  paint() {
    const el = V('activity');
    if (!el || !S.data.activity) return;
    const rows = activityRows(S.data.activity);
    const warn = rows.filter((r) => r.level === 'bad');
    const busy = rows.filter((r) => r.level !== 'bad');
    const disks = activityDisks(S.data.activity);
    const h = S.data.activity.hub;
    const unknown = !S.data.activity.api && !h?.available;
    const idle = disks ? 'Disk activity detected; operation not identified.' : unknown ? 'Activity data is unavailable.' : 'No rebuild, parity check, mover or big transfer detected.';
    const note = HUB() && h && !h.available ? `<div class="act-note">${esc(h.reason || '')} <a href="#" data-act="nav" data-to="more/servers"></a></div>`
      : HUB() && h && h.available && !h.fullIO ? '<div class="act-note">Some programs could not be measured. Add <code>--cap-add=SYS_PTRACE</code> to Extra Parameters in the container settings to see every transfer and which computer it comes from.</div>' : '';
    el.innerHTML = `${warn.map(actRow).join('')}
      <div class="list">${busy.length ? busy.map(actRow).join('') : `<div class="item act-idle"><div class="ico" style="color:var(${disks || unknown ? '--info' : '--ok'})">${sv(disks || unknown ? I.disk : I.check, 20)}</div><div class="grow"><div class="title">${disks ? 'Disks active' : unknown ? 'Status unavailable' : 'Quiet'}</div><div class="muted small">${idle}</div></div></div>`}</div>
      ${disks}${h?.transfers || h?.transfer ? '<div class="act-note"><a href="#" data-act="transfers">Large file transfers</a></div>' : ''}${note}`;
  },
};

// No arbitrary process, VM or container names in shared diagnostics.
const activityNames = new Set(['jellyfin','plex','emby','ffmpeg','ffprobe','rsync','rclone','inotifywait','s71-hub','raidpilot','arraypilot','immich','sonarr','radarr','prowlarr','sabnzbd','qbittorrent','unraid','docker','dockerd','shfs','nginx','smbd','mover','parity','postgres','redis','pihole','pi-hole']);
function activityLabel(kind, name) {
  return typeof name === 'string' && activityNames.has(name.toLowerCase())
    ? kind + ': ' + name : kind;
}

async function copyActivity({ summary }) {
  try {
    await navigator.clipboard.writeText(summary);
  } catch {
    // WebViews and LAN HTTP pages may lack the asynchronous clipboard API.
    const field = document.createElement('textarea');
    field.value = summary;
    field.readOnly = true;
    field.className = 'act-clipboard';
    const previous = document.activeElement;
    document.body.appendChild(field);
    let copied = false;
    try {
      field.focus({ preventScroll: true });
      field.select();
      field.setSelectionRange(0, summary.length);
      copied = document.execCommand('copy');
    } catch {} finally {
      field.remove();
      previous?.focus({ preventScroll: true });
    }
    if (!copied) {
      const sheet = openSheet('<h2>Copy activity manually</h2><textarea readonly aria-label="Activity summary">' + esc(summary) + '</textarea>');
      $('textarea', sheet).select();
      return;
    }
  }
  toast('Activity copied', 'ok');
}

function activityRows({ api, hub }) {
  const out = [];
  const local = S.servers?.find(s => s.id === S.sid)?.local === true;
  const driverKnown = local && hub?.arrayDriverKnown === true;
  const p = driverKnown ? null : api?.parity;
  // Known host status takes precedence for the local server. For a different
  // server, the host's own operation must remain explicitly labelled local.
  const operation = driverKnown ? hub.arrayOperation : api?.arrayOperation;
  const operationRow = (operation, localHost = false) => {
    const diskNames = (operation.disks || []).filter(x => /^disk[1-9]\d{0,2}$/.test(x)).map(x => 'Disk ' + x.slice(4));
    const names = diskNames.join(', ');
    const title = ({
      rebuild: names ? `Rebuilding ${names}` : 'Data rebuild',
      'rebuild-sync': names ? `Rebuilding ${names} and parity` : 'Data rebuild and parity sync',
      'parity-sync': 'Parity sync',
      reconstruct: 'Array reconstruction',
      'parity-check': 'Parity check' + (operation.correcting ? ' (correcting)' : ''),
      clear: 'Clearing disk',
      'array-operation': 'Array operation',
    })[operation.kind] || 'Array operation';
    // A measured write on the identified replacement disk is a useful live
    // speed fallback until two driver position snapshots are available.
    const byDevice = new Map((api?.disks || []).filter(d => operation.disks?.includes(d.name)).map(d => [String(d.device || '').replace(/^\/dev\//, ''), d.name]));
    const measured = (hub?.available ? hub.disks || [] : []).filter(d => byDevice.has(d.dev)).map(d => d.write).filter(n => Number.isFinite(n) && n > 0);
    const speed = !operation.paused ? (operation.speed > 0 ? operation.speed : measured.length ? Math.min(...measured) : null) : null;
    const progress = Number.isFinite(operation.progress) && operation.progress >= 0 && operation.progress <= 100 ? operation.progress : null;
    const detail = [progress != null ? (operation.estimated ? '≈' : '') + progress.toFixed(1) + '% done' : '', speed > 0 ? rate(speed) : '',
      !operation.paused && operation.eta > 0 ? dur(operation.eta) + ' remaining (estimated)' : '',
      operation.paused ? 'Paused' : 'In progress'].filter(Boolean).join(' · ');
    return { icon: AI.parity, level: 'warn', title: (localHost ? 'Local host: ' : '') + (operation.paused ? title + ' (paused)' : title), sub: detail, detail, pct: progress };
  };
  if (operation) out.push(operationRow(operation));
  else if (p && (p.running || p.paused)) {
    out.push({ icon: AI.parity, level: 'warn', title: p.paused ? 'Parity check paused' : (p.correcting ? 'Parity check running (correcting)' : 'Parity check running'),
      sub: `${p.progress ?? 0}% done${p.speed ? ' · ' + p.speed : ''}${p.errors ? ` · ${p.errors} errors` : ''}`, pct: p.progress,
      detail: [Number.isFinite(p.progress) && p.progress + '% done', /^\d+(?:\.\d+)?\s*[KMGT]?B\/s$/i.test(p.speed) && p.speed,
        Number.isInteger(p.errors) && p.errors > 0 && p.errors + ' errors'].filter(Boolean).join(' · ') });
  }
  if (!local && hub?.arrayOperation) out.push(operationRow(hub.arrayOperation, true));
  // Only use I/O-pattern inference when the selected host is known to be
  // local AND the native driver state is unavailable. An invalid disk alone
  // never means it is rebuilding; all parity disks and most surviving data
  // disks must be reading steadily while only the invalid disk is writing.
  if (local && !driverKnown && !operation && !(p?.running || p?.paused) && hub?.available) {
    const disks = api?.disks || [];
    const byDev = new Map((hub.disks || []).map(d => [d.dev,d]));
    const targets = disks.filter(d => /^disk[1-9]\d{0,2}$/.test(d.name) && /^(?:DISK_)?INVALID$/i.test(String(d.status)));
    const data = disks.filter(d => /^disk[1-9]\d{0,2}$/.test(d.name));
    const parity = disks.filter(d => /^parity(?:2)?$/i.test(d.name));
    const io = d => byDev.get(String(d.device || '').replace(/^\/dev\//,''));
    if (targets.length===1 && data.length>=3 && parity.length && io(targets[0])) {
      const target=targets[0], write=Number(io(target).write);
      const similar = d => { const q=io(d); return q && Number(q.read)>=write*0.7 && Number(q.read)<=write*1.4 && Number(q.write)<write*0.15; };
      const survivors=data.filter(d=>d!==target);
      if (write>5*MB && Number(io(target).read)<write*0.25 && parity.every(similar) && survivors.filter(similar).length>=Math.ceil(survivors.length*0.7)) {
        out.push({icon:AI.parity,level:'warn',title:'Likely rebuilding Disk '+target.name.slice(4),sub:'Inferred from array I/O · '+rate(write)+' · Native progress unavailable'});
      }
    }
  }
  const groups = hub?.available ? hub.groups || [] : [];
  const g = (k) => groups.filter((x) => x.kind === k);
  const sum = (list, f) => list.reduce((n, x) => n + (x[f] || 0), 0);
  // The mover: from the Unraid API, or seen in the process list.
  const mover = g('mover');
  if (api?.mover || mover.length) {
    const r = sum(mover, 'read'), w = sum(mover, 'write'), shares = g('shares');
    const speed = Math.max(r, w, sum(shares, 'write'));
    out.push({ icon: AI.mover, level: 'info', title: 'Mover running', sub: `Moving files between cache and array${speed > MB ? ' · ' + rate(speed) : ''}` });
  }
  // A large copy between a computer and the server, recognised by RaidPilot in the background.
  const big = hub?.available ? hub.transfer : null;
  if (big) out.push({ icon: AI.pc, level: 'info', title: 'Large file transfer', detail: transferStats(big), sub: transferText(big), more: transferWhy(big, hub) });
  // File sharing: one row per computer. Disk I/O of user shares lands on shfs, so its direction
  // tells copying to or from the server when SMB is the main thing going on.
  const sharesIO = g('shares')[0];
  const smb = [...g('smb'), ...g('nfs')].filter((x) => x.calls >= MB || x.read + x.write >= MB).sort((a, b) => b.calls - a.calls);
  for (const x of smb) {
    if (big && (!x.ref || big.who.includes(x.ref))) continue;
    const who = x.ref ? `Computer at ${x.ref}` : 'A computer';
    const speed = Math.max(x.read + x.write, x.calls / 2);
    let dir = 'transferring files';
    const r = (sharesIO?.read || 0) + x.read, w = (sharesIO?.write || 0) + x.write;
    if (w > 2 * r && w > MB) dir = 'copying files to the server';
    else if (r > 2 * w && r > MB) dir = 'copying files from the server';
    else if (r > MB && w > MB) dir = 'reading and writing files';
    out.push({ icon: AI.pc, level: 'info', title: 'File transfer', detail: `${dir} (${x.kind === 'nfs' ? 'NFS' : 'SMB'}) · ${rate(speed)}`, sub: `${who} ${dir} (${x.kind === 'nfs' ? 'NFS' : 'SMB'}) · ${rate(speed)}`, });
  }
  for (const x of g('container')) {
    const c = (S.data.containers || []).find((c) => String(c.id).split(':').pop().startsWith(x.ref.slice(0, 12)));
    const name = c ? c.names?.[0]?.replace(/^\//, '') : x.name;
    out.push({ icon: I.docker, level: '', title: `Container: ${name}`, label: activityLabel('Container', name), detail: activitySub(x), sub: activitySub(x, containerDoing(x, name, c?.image)) });
  }
  for (const x of g('vm')) out.push({ icon: I.vm, level: '', title: `VM: ${x.ref || 'virtual machine'}`, label: activityLabel('VM', x.ref), sub: activitySub(x) });
  for (const x of g('array')) if (!operation && !p?.running && x.read + x.write > 5 * MB) out.push({ icon: I.disk, level: '', title: 'Array busy', sub: `Unraid's array driver: ${activitySub(x)}` });
  const other = groups.filter((x) => ['other', 'kernel'].includes(x.kind) && (x.read + x.write >= 2 * MB || x.cpu >= 10));
  for (const x of other.slice(0, 3)) out.push({ icon: AI.cog, level: '', title: `Other: ${x.kind === 'kernel' ? 'Unraid system' : x.name}`, label: x.kind === 'kernel' ? 'Other: Unraid system' : activityLabel('Other', x.name), sub: activitySub(x) + (Number.isInteger(x.count) && x.count > 1 ? ` · ${x.count} processes` : '') });
  // Without the hub's view, say what the network shows.
  if (!hub?.available && api?.metrics?.network) {
    const n = api.metrics.network.filter((i) => /^(eth|bond|br)\d/.test(i.name)).sort((a, b) => b.rxSec + b.txSec - a.rxSec - a.txSec)[0];
    if (n && n.rxSec + n.txSec > 5 * MB) out.push({ icon: AI.net, level: 'info', title: 'Network transfer', detail: `${rate(n.rxSec)} in · ${rate(n.txSec)} out`, sub: `${rate(n.rxSec)} in · ${rate(n.txSec)} out on ${n.name}` });
  }
  // Ransomware-like activity, watched by RaidPilot in the background (it also sends the Unraid
  // notification), so the warning does not depend on this page being open.
  const al = hub?.alert;
  if (al) {
    const who = (al.clients || []).join(', ');
    const lasted = dur((al.last - al.since) / 1000);
    const sent = al.notified ? ` Alert sent to Unraid notifications at ${new Date(al.notified).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}.` : al.error ? ` The Unraid notification could not be sent: ${al.error}` : '';
    const done = al.action ? ` ${al.action}.` : '';
    const stopped = /array stopped/i.test(al.action || '');
    const buttons = `<div class="act-btns">
      ${stopped ? '' : `<button class="btn danger solid" data-act="guard-stop">${sv(I.stop, 16)} Stop the array now</button>`}
      ${al.active ? `<button class="btn" data-act="guard-expected" data-who="${esc(who)}">This is expected</button>` : ''}
      <button class="btn" data-act="guard-help" data-who="${esc(who)}">What to do</button></div>`;
    out.unshift(al.active
      ? { icon: AI.alert, level: 'bad', title: 'Files are being read and rewritten' + (who ? ` by ${who}` : ''),
        label: 'Files are being read and rewritten', detail: `For ${lasted}, at ${rate(al.read)} read and ${rate(al.write)} write.`,
        sub: `For ${lasted}, at ${rate(al.read)} read and ${rate(al.write)} write. Ransomware encrypting files looks like this. If nobody there started a big copy, sync or backup, disconnect that computer from the network now.${sent}${done}`, buttons }
      : { icon: AI.alert, level: 'warn', title: 'Earlier: files were read and rewritten' + (who ? ` by ${who}` : ''),
        detail: `It lasted ${lasted}`, sub: `It lasted ${lasted} and stopped ${ago(new Date(al.last).toISOString())}.${sent}${done}`, buttons });
  }
  return out;
}

// transferText is a large file transfer in a line: "ROCKET (192.168.1.50) → roms/games on disk1 · 84.0 MB/s now · 612.3 GB in 2h 4m".
function transferText(t) {
  const who = t.name && t.who.length === 1 ? `${t.name} (${t.who[0]})` : t.who.length === 1 ? `Computer at ${t.who[0]}` : t.who.length ? `One of ${t.who.join(', ')}` : 'A computer';
  const at = [t.places?.length ? t.places[t.places.length - 1] : '', t.disks?.length ? (t.places?.length ? 'on ' : '') + t.disks.join(', ') : ''].filter(Boolean).join(' ') || 'the server';
  return (t.out ? `${at} → ${who}` : `${who} → ${at}`) + ' · ' + transferStats(t);
}

function transferStats(t) {
  const secs = (t.last - t.from) / 1000;
  return [t.active ? (t.rate >= MB ? `${rate(t.rate)} now` : 'hardly moving right now') : '',
    `${bytes(t.bytes)} in ${dur(secs)}`, t.active ? '' : `${rate(t.bytes / Math.max(secs, 1))} on average`].filter(Boolean).join(' · ');
}

// transferWhy says what it does to the disks, and what sets its pace.
function transferWhy(t, hub) {
  const out = [], disk = (t.disks || []).join(', ') || 'the disk';
  if (t.way === 'all') out.push(`Every disk is busy because Unraid reads the others while it writes ${disk} and parity (“reconstruct write”). That's normal, and its fastest way.`);
  if (t.way === 'twice') out.push(`Unraid reads each spot on ${disk} and parity before it writes it, which takes about twice as long. For big copies, “reconstruct write” is faster, with every disk spinning: Unraid's Settings → Disk Settings → Tunable (md_write_method).`);
  if (t.slow) out.push(`${t.slow} works all the time and sets the pace.`);
  else if (t.rate >= 100 * MB && t.rate <= 122 * MB) out.push('That is about all a 1 Gbit/s network carries.');
  if (t.parity) out.push('A parity check runs at the same time, which slows both.');
  if (t.mover) out.push('The mover runs at the same time, which slows both.');
  if (t.who.length > 1 && hub && !hub.fullIO) out.push('With SYS_PTRACE (below) RaidPilot can tell which computer it is.');
  return out.join(' ');
}

async function transfersSheet() {
  const s = openSheet(`<h2>Large file transfers</h2><p class="muted small">Big copies between a computer and the server that ran for more than two minutes. RaidPilot recognises them by itself.</p><div id="trs"><span class="spin"></span></div>`, { wide: true });
  const at = (ms) => new Date(ms).toLocaleString([], { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
  const get = async () => {
    const r = await fetch('/api/transfers', { credentials: 'same-origin' }).then((x) => (x.ok ? x.json() : null)).catch(() => null);
    const el = $('#trs', s);
    if (!r) { el.innerHTML = '<div class="empty">Could not load them.</div>'; return; }
    const row = (t) => `<div class="item act-row"><div class="ico" style="color:${t.active ? 'var(--info)' : 'var(--muted)'}">${sv(AI.pc, 20)}</div><div class="grow"><div class="title">${t.active ? 'Going on, since ' : ''}${esc(at(t.from))}</div>
      <div class="muted small">${esc(transferText(t))}</div>${t.places?.length > 1 ? `<div class="muted small">Also ${esc(t.places.slice(0, -1).join(', '))}</div>` : ''}</div></div>`;
    const list = [...(r.now ? [r.now] : []), ...r.list];
    el.innerHTML = list.length ? `<div class="list">${list.map(row).join('')}</div>${r.list.length ? '<div class="btns" style="margin-top:14px"><button class="btn" id="trx">Clear the list</button></div>' : ''}` : '<div class="empty">None yet.</div>';
    const x = $('#trx', s);
    if (x) x.onclick = async () => {
      if (!(await confirmSheet({ title: 'Clear the list?', text: 'The earlier transfers are forgotten. Your files stay as they are.', ok: 'Clear' }))) return;
      const d = await fetch('/api/transfers', { method: 'DELETE', credentials: 'same-origin', headers: { 'X-S71': '1' } }).catch(() => null);
      if (!d?.ok) toast('Could not clear the list', 'bad');
      get();
    };
  };
  get();
}

// containerDoing names the busy program inside a container and what that usually means.
function containerDoing(x, name, image) {
  const prog = String(x.name || ''), p = prog.toLowerCase(), app = (String(name || '') + ' ' + String(image || '')).toLowerCase();
  const media = /jellyfin|plex|emby/.test(app);
  let what = '';
  if (/^(ffmpeg|ffprobe|jellyfin-ffmpe|plex transcoder)/.test(p)) what = media ? 'transcoding video, or making previews and chapter images' : 'converting video';
  else if (/plex media scan|media scanner/.test(p)) what = 'scanning libraries';
  else if (media && /^(jellyfin|emby|plex media serv)/.test(p) && x.read + x.write < MB && x.calls >= 4 * MB) what = 'probably a library scan or another scheduled task';
  else if (/^(par2|unrar|7z|7za|unzip)/.test(p)) what = 'checking or unpacking downloads';
  else if (/^(rclone|rsync|restic|borg|duplicacy|kopia)/.test(p)) what = 'syncing or backing up files';
  else if (/^(handbrake|ghb)/.test(p)) what = 'converting video';
  return prog ? (what ? `${what} (${prog})` : prog) : '';
}

function activitySub(x, doing) {
  const bits = doing ? [doing] : [];
  if (x.read >= MB) bits.push(`reading ${rate(x.read)}`);
  if (x.write >= MB) bits.push(`writing ${rate(x.write)}`);
  if (x.read + x.write < MB && x.calls >= 4 * MB) bits.push(`moving about ${rate(x.calls / 2)}, mostly in memory (not the disks)`);
  if (x.cpu >= 1) bits.push(`${x.cpu.toFixed(0)}% CPU`);
  return bits.join(' · ') || 'active';
}

function actRow(r) {
  const label = r.label ?? r.title;
  // Android 3.12 reads .title directly. Keep free-form identifiers outside that element.
  const unnamed = ['Other','Container','VM'].includes(label);
  const caption = unnamed ? label + ': custom' : r.title;
  const summary = [label, r.detail ?? r.sub].filter(Boolean).join('\n');
  const tone = { bad: 'var(--bad)', warn: 'var(--warn)', info: 'var(--info)' }[r.level] || 'var(--muted)';
  return `<div class="item act-row ${r.level === 'bad' ? 'act-bad' : ''}"><div class="ico" style="color:${tone}">${sv(r.icon, 20)}</div>
    <div class="grow"><div class="title">${esc(caption)}</div>${unnamed ? `<div class="muted">${esc(r.title.slice(label.length+2))}</div>` : ''}<div class="muted small">${esc(r.sub)}</div>${r.more ? `<div class="muted small act-more">${esc(r.more)}</div>` : ''}
    ${r.pct != null ? `<div class="bar warn" style="margin-top:6px"><i style="width:${Math.max(0, Math.min(100, r.pct))}%"></i></div>` : ''}${r.buttons || ''}</div>
    <button type="button" class="icon-btn act-copy" data-act="copy-activity" data-summary="${esc(summary)}" aria-label="Copy activity for ${esc(label)}" title="Copy activity">
      <svg aria-hidden="true" width="28" height="28" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><rect x="8" y="8" width="13" height="13" rx="2"/><path d="M15 5V4a1 1 0 0 0-1-1H5a2 2 0 0 0-2 2v9a1 1 0 0 0 1 1h1"/></svg>
    </button></div>`;
}

// The busiest disks, named as in Unraid.
function activityDisks({ api, hub }) {
  const names = {};
  for (const d of api?.disks || []) if (d.device) names[d.device] = d.name;
  let list;
  if (hub?.available) {
    list = (hub.disks || []).filter((d) => names[d.dev] && d.read + d.write >= MB).map((d) => ({ name: names[d.dev], txt: [d.read >= MB ? 'R ' + rate(d.read) : '', d.write >= MB ? 'W ' + rate(d.write) : ''].filter(Boolean).join(' · ') }));
  } else {
    list = (api?.disks || []).filter((d) => (d.readOps || 0) + (d.writeOps || 0) >= 5).map((d) => ({ name: d.name, txt: `${Math.round((d.readOps || 0) + (d.writeOps || 0))} ops/s` }));
  }
  if (!list.length) return '';
  return `<div class="act-disks"><span class="muted small">Busy disks</span>${list.map((d) => `<span class="pill">${esc(d.name)} <b>${esc(d.txt)}</b></span>`).join('')}</div>`;
}

// ---------------------------------------------------------------- home (RaidPilot: everything on one page)
const HOME_PARTS = [
  ['dashboard', 0], ['activity', 0], ['docker', 15000], ['vms', 10000], ['storage', 10000],
];
VIEWS.home = {
  every: 5000,
  last: {},
  shell: () => {
    const sec = (k, title, body, extra = '') => `<section class="home-sec" id="sec-${k}"><div class="home-head"><h2>${title}</h2>${extra}</div>${body}</section>`;
    const tool = (to, title, sub) => `<div class="item" data-act="nav" data-to="${to}"><div class="grow"><div class="title">${title}</div><div class="muted small">${sub}</div></div>${I.chev}</div>`;
    const dockerShell = VIEWS.docker.shell().replace('<div id="v" style="margin-top:12px"></div>', '<div id="v-docker" style="margin-top:12px"></div>');
    return `${sec('activity', "What's happening", '<div id="v-activity"></div>')}
      ${HUB() ? '<div id="arraypilot" hidden></div>' : ''}
      <div id="v-dashboard"></div>
      <div class="home-grid">
        <div class="home-col">
          ${sec('docker', 'Docker', dockerShell)}
        </div>
        <div class="home-col">
          ${sec('storage', 'Storage', '<div id="v-storage"></div>')}
          ${sec('vms', 'Virtual machines', '<div id="v-vms"></div>')}
          ${sec('tools', 'Tools', `<div class="list">
            <div id="unraid-web"></div>
            ${tool('more/logs', 'Logs', 'Syslog, Docker, libvirt and other log files')}
            ${tool('more/plugins', 'Plugins', 'See and install Unraid plugins')}
            ${tool('more/settings', 'Unraid settings', 'SSH, UPS and API keys')}
            ${tool('more/servers', 'Servers', 'Add servers by URL and API key')}
            <div class="item" data-act="jobs"><div class="grow"><div class="title">Jobs</div><div class="muted small">Recent updates and installs, and their output</div></div>${I.chev}</div>
          </div>`)}
        </div>
      </div>`;
  },
  mount() { if (HUB() && typeof mountArrayPilot === "function") mountArrayPilot($("#arraypilot")); VIEWS.home.last = {}; VIEWS.docker.mount(); unraidWeb(); },
  async load(first) {
    const now = Date.now(), L = VIEWS.home.last;
    const due = HOME_PARTS.filter(([k, every]) => first || !L[k] || now - L[k] >= every);
    const res = await Promise.allSettled(due.map(([k]) => VIEWS[k].load(first)));
    due.forEach(([k], i) => { if (res[i].status === 'fulfilled') L[k] = now; });
    const dash = due.findIndex(([k]) => k === 'dashboard');
    if (dash >= 0 && res[dash].status === 'rejected') throw res[dash].reason;
  },
  paint() {
    for (const [k] of HOME_PARTS) {
      const data = { dashboard: 'overview', activity: 'activity', docker: 'containers', vms: 'vms', storage: 'array' }[k];
      if (k !== 'dashboard' && !S.data[data]) continue;
      try { VIEWS[k].paint(); } catch (e) { const el = $('#v-' + k); if (el) el.innerHTML = `<div class="err-box">${esc(e.message)}</div>`; }
    }
  },
};

// Unraid's own pages: RaidPilot knows whether you're at home, and the address behind its sign-in.
async function unraidWeb() {
  let w;
  try { const r = await fetch('/api/unraid/web', { credentials: 'same-origin' }); if (!r.ok) return; w = await r.json(); } catch (_) { return; }
  const el = $('#unraid-web');
  if (!el || !Array.isArray(w.pages)) return;
  el.innerHTML = w.pages.map((p) => { const u = w.local || !p.outside ? p.home : p.outside; return /^https?:\/\//.test(u) ? `<a class="item" href="${esc(u)}" target="_blank" rel="noopener noreferrer"><div class="grow"><div class="title">Open ${esc(p.name)}'s own pages</div><div class="muted small">${u === p.outside ? 'Behind the hub\'s sign-in' : 'At its address at home'}, in a new tab</div></div>${I.chev}</a>` : ''; }).join('');
}

// ---------------------------------------------------------------- VMs
const vmCls = (s) => ({ RUNNING: 'ok', PAUSED: 'warn', PMSUSPENDED: 'warn', SHUTOFF: 'bad', SHUTDOWN: 'bad', CRASHED: 'bad' }[s] || '');
VIEWS.vms = {
  every: 10000,
  async load() { S.data.vms = await sapi('/vms'); },
  paint() {
    const vms = S.data.vms || [];
    V('vms').innerHTML = errBox() + (vms.length ? `<div class="list">${vms.map((v) => {
      const on = v.state === 'RUNNING', paused = v.state === 'PAUSED' || v.state === 'PMSUSPENDED';
      const qb = (op, icon, title, extra = '', attrs = '') => `<button class="qbtn ${extra}" data-act="vm-do" data-op="${op}" data-id="${esc(v.id)}" data-name="${esc(v.name)}" title="${title}" aria-label="${title} ${esc(v.name)}" ${attrs}>${sv(icon)}</button>`;
      return `<div class="item crow" data-act="vm" data-id="${esc(v.id)}">
        <div class="ico">${sv(I.vm, 22)}<span class="sdot ${vmCls(v.state)}"></span></div>
        <div class="grow"><div class="title ellipsis">${esc(v.name)}</div><div class="muted small">${esc(String(v.state).toLowerCase())}</div></div>
        <div class="qa">
          ${paused ? qb('resume', I.play, 'Resume', 'ok') : ''}
          ${on ? qb('pause', I.pause, 'Pause', 'wide-only') + qb('reboot', I.restart, 'Reboot', '', 'data-confirm="Reboot?"') + qb('stop', I.power, 'Shut down', 'bad', 'data-confirm="Shut down?"') : ''}
          ${!on && !paused ? qb('start', I.play, 'Start', 'ok') : ''}
        </div></div>`;
    }).join('')}</div>` : S.data.vms ? '<div class="empty">No virtual machines, or the VM service is off.</div>' : '');
  },
};
function vmSheet(id) {
  const v = (S.data.vms || []).find((x) => x.id === id);
  if (!v) return;
  const on = v.state === 'RUNNING', paused = v.state === 'PAUSED' || v.state === 'PMSUSPENDED';
  const b = (op, label, icon, extra = '', confirm = '') => `<button class="btn ${extra}" data-act="vm-do" data-op="${op}" data-id="${esc(id)}" data-name="${esc(v.name)}" ${confirm ? `data-confirm="${confirm}"` : ''}>${icon}<span>${label}</span></button>`;
  openSheet(`<div class="row between"><h2>${esc(v.name)}</h2><span class="pill ${vmCls(v.state)}">${esc(String(v.state).toLowerCase())}</span></div>
    <div class="action-grid">
      ${on || paused ? b('stop', 'Shut down', I.power, '', 'Shut down?') : b('start', 'Start', I.play, 'primary')}
      ${on ? b('pause', 'Pause', I.pause) : ''}${paused ? b('resume', 'Resume', I.play, 'primary') : ''}
      ${on ? b('reboot', 'Reboot', I.restart, '', 'Reboot?') : ''}
      ${on || paused ? b('force-stop', 'Force stop', I.stop, 'danger', 'Pull plug?') + b('reset', 'Hard reset', I.restart, 'danger', 'Reset?') : ''}
    </div>
    <div class="muted small">Force stop and hard reset give the guest no chance to shut down cleanly.</div>`);
}

// ---------------------------------------------------------------- storage
VIEWS.storage = {
  every: 10000,
  async load(first) {
    const [arr, shares] = await Promise.all([sapi('/array'), sapi('/shares').catch(() => null)]);
    S.data.array = arr; if (shares) S.data.shares = shares;
    if (first || !S.data.pdisks) sapi('/disks').then((d) => { S.data.pdisks = d; }).catch(() => {});
  },
  paint() {
    const a = S.data.array;
    if (!a) { V('storage').innerHTML = errBox(); return; }
    const k = a.capacity?.kilobytes;
    const used = Number(k?.used) * 1024, total = Number(k?.total) * 1024, p = total ? (100 * used) / total : 0;
    const pc = a.parityCheckStatus || {};
    const started = a.state === 'STARTED';
    const group = (title, disks) => (disks && disks.length ? `<div class="section-title">${title}</div><div class="list">${disks.map(diskRow).join('')}</div>` : '');
    V('storage').innerHTML = `${errBox()}
      <div class="grid">
        <div class="card">
          <h3>Array <span class="pill ${started ? 'ok' : 'warn'}">${esc(a.state)}</span></h3>
          <div class="bar ${lvl(p)}"><i style="width:${p}%"></i></div>
          <div class="row between small" style="margin-top:6px"><span>${bytes(used)} used</span><span class="muted">${bytes(Number(k?.free) * 1024)} free of ${bytes(total)}</span></div>
          <div class="btns" style="margin-top:12px">${started ? '<button class="btn danger" data-act="array-stop">Stop array</button>'
            : '<button class="btn primary" data-act="array-start">Start array</button><button class="btn" data-act="array-start-key">With passphrase…</button>'}</div>
        </div>
        <div class="card">
          <h3>Parity <button class="btn sm" data-act="parity-history">History</button></h3>
          <div>${parityLabel(pc)}</div>
          ${pc.running ? `<div class="bar info" style="margin-top:8px"><i style="width:${pc.progress || 0}%"></i></div><div class="muted small" style="margin-top:4px">${pc.duration ? 'Elapsed ' + dur(pc.duration) : ''}${pc.errors ? ` · ${pc.errors} errors` : ''}</div>` : `<div class="muted small">${pc.duration ? 'Last run took ' + dur(pc.duration) : ''}</div>`}
          <div class="btns" style="margin-top:12px">
            ${pc.running ? `${pc.paused ? '<button class="btn primary" data-act="parity" data-op="resume">Resume</button>' : '<button class="btn" data-act="parity" data-op="pause">Pause</button>'}<button class="btn danger" data-act="parity" data-op="cancel" data-confirm="Cancel check?">Cancel</button>`
              : `<button class="btn" data-act="parity-start" data-confirm="Start check?" ${started ? '' : 'disabled'}>Check</button><button class="btn" data-act="parity-start" data-correct="1" data-confirm="Check + fix?" ${started ? '' : 'disabled'}>Check + correct</button>`}
          </div>
        </div>
      </div>
      ${group('Parity', a.parities)}${group('Data disks', a.disks)}${group('Pools', a.caches)}${group('Boot', a.boot ? [a.boot] : [])}
      ${S.data.shares ? `<div class="section-title">Shares</div><div class="list">${S.data.shares.map((s) => {
        const u = Number(s.used), f = Number(s.free);
        return `<div class="item" style="cursor:default"><div class="grow"><div class="row"><span class="title">${esc(s.name)}</span>${s.cache ? '<span class="pill info">pool</span>' : ''}</div><div class="muted small ellipsis">${esc(s.comment || '')}</div></div><div style="text-align:right;min-width:110px"><div class="small">${bytes(u * 1024)}</div><div class="muted small">${bytes(f * 1024)} free</div></div></div>`;
      }).join('')}</div>` : ''}`;
  },
};
function diskRow(d) {
  const p = d.fsSize ? (100 * Number(d.fsUsed)) / Number(d.fsSize) : null;
  const ok = d.status === 'DISK_OK';
  return `<div class="item" data-act="disk" data-id="${esc(d.id)}">
    <div class="ico"><span class="dot ${ok ? (d.isSpinning === false ? '' : 'ok') : 'bad'}"></span></div>
    <div class="grow"><div class="row"><span class="title">${esc(d.name)}</span><span class="muted small mono">${esc(d.device || '')}</span>${d.numErrors > 0 ? `<span class="pill bad">${d.numErrors} err</span>` : ''}${ok ? '' : `<span class="pill bad">${esc(String(d.status).replace('DISK_', ''))}</span>`}</div>
      ${p != null ? `<div class="bar ${lvl(p)}" style="margin-top:6px;height:6px"><i style="width:${p}%"></i></div><div class="muted small" style="margin-top:3px">${bytes(Number(d.fsUsed) * 1024)} / ${bytes(Number(d.fsSize) * 1024)} · ${esc(d.fsType || '')}</div>` : `<div class="muted small">${bytes(Number(d.size) * 1024)}</div>`}
    </div>
    <div class="disk-temp ${tempCls(d.temp, d.warning, d.critical)}" style="min-width:52px;text-align:right">${d.temp != null && d.isSpinning !== false ? d.temp + '°C' : '<span class="muted small">standby</span>'}</div>
  </div>`;
}
function diskSheet(id) {
  const a = S.data.array;
  const d = [...(a.parities || []), ...(a.disks || []), ...(a.caches || []), ...(a.boot ? [a.boot] : [])].find((x) => x.id === id);
  if (!d) return;
  const ph = (S.data.pdisks || []).find((x) => x.device.replace('/dev/', '') === d.device);
  openSheet(`<h2>${esc(d.name)}</h2><div class="muted">${esc(ph ? `${ph.vendor} ${ph.name}` : d.device)}</div>
    <dl class="kv" style="margin-top:12px">
      <dt>Status</dt><dd>${esc(d.status)}</dd><dt>Device</dt><dd class="mono">${esc(d.device)}</dd><dt>Size</dt><dd>${bytes(Number(d.size) * 1024)}</dd>
      ${d.fsSize ? `<dt>Used</dt><dd>${bytes(Number(d.fsUsed) * 1024)} / ${bytes(Number(d.fsSize) * 1024)}</dd><dt>Filesystem</dt><dd>${esc(d.fsType)}</dd>` : ''}
      <dt>Temperature</dt><dd>${d.temp != null ? d.temp + '°C' : 'standby'}</dd><dt>Spinning</dt><dd>${d.isSpinning === false ? 'no' : 'yes'}</dd><dt>Errors</dt><dd>${d.numErrors ?? 0}</dd>
      ${d.transport ? `<dt>Transport</dt><dd>${esc(d.transport)}</dd>` : ''}
      ${ph ? `<dt>SMART</dt><dd><span class="pill ${ph.smartStatus === 'OK' ? 'ok' : 'warn'}">${esc(ph.smartStatus)}</span></dd><dt>Serial</dt><dd class="mono">${esc(ph.serialNum)}</dd><dt>Firmware</dt><dd class="mono">${esc(ph.firmwareRevision)}</dd><dt>Interface</dt><dd>${esc(ph.interfaceType)}</dd>` : ''}
    </dl>`);
}

// ---------------------------------------------------------------- more
VIEWS.more = {
  needsServer: false,
  shell: () => {
    const row = (to, title, sub) => `<div class="item" data-act="nav" data-to="${to}"><div class="grow"><div class="title">${title}</div><div class="muted small">${sub}</div></div>${I.chev}</div>`;
    return `<div class="list">
      ${row('more/logs', 'Logs', 'Syslog, Docker, libvirt and other log files')}
      ${row('more/plugins', 'Plugins', 'See and install Unraid plugins')}
      ${row('more/settings', 'Unraid settings', 'SSH, UPS and API keys')}
      </div>
      <div class="section-title">Dashboard</div>
      <div class="list">
      ${row('more/servers', 'Servers', 'Add servers by URL and API key')}
      <div class="item" data-act="jobs"><div class="grow"><div class="title">Jobs</div><div class="muted small">Recent update jobs and their output</div></div>${I.chev}</div>
      <div class="item wide-only-flex" data-act="shortcuts"><div class="grow"><div class="title">Keyboard shortcuts</div><div class="muted small">Press ? anywhere</div></div>${I.chev}</div>
      <div class="item" data-act="change-password"><div class="grow"><div class="title">Change password</div></div>${I.chev}</div>
      <div class="item" data-act="logout"><div class="grow"><div class="title" style="color:var(--bad)">Sign out</div></div></div>
    </div>
    <p class="muted small" style="text-align:center;margin-top:24px">Dashboard 1.0 · talks to the official Unraid API</p>`;
  },
  paint() {},
};

// ---------------------------------------------------------------- notifications (a panel from the side)
// It slides in over the page from the bell and leaves the page underneath as it was. It has an
// address of its own, so the Back button closes it too.
const Notes = {
  path: 'more/notifications',
  el: null, timer: null, at: 0, err: null, before: 0,
  open() {
    if (Notes.el) return Notes.refresh();
    [...$('#sheet-root').children].forEach((s) => s.close());
    const bd = openSheet('');
    Notes.el = bd;
    bd.classList.add('side');
    bd.close = Notes.close;
    bd.sheet.className = 'side-panel';
    bd.sheet.setAttribute('aria-modal', 'true');
    bd.sheet.setAttribute('aria-label', 'Notifications');
    bd.sheet.innerHTML = `<div class="side-head"><h2>Notifications</h2><div class="grow"></div>
        <button class="icon-btn" data-act="n-close" title="Close" aria-label="Close">${sv(I.close, 22)}</button></div>
      <div class="side-tools"><div class="chips" id="nchips"></div><div class="grow"></div><button class="btn sm primary" id="n-bulk" disabled>Archive all</button></div>
      <div class="side-list" id="n-list"><div class="empty"><span class="spin"></span></div></div>
      <div class="side-foot"><button class="btn sm" data-act="n-test">Send a test notification</button></div>`;
    document.documentElement.classList.add('side-open');
    bd.sheet.querySelector('[data-act=n-close]').focus({ preventScroll: true });
    S.nType = 'UNREAD';
    if (S.data.notifs?.type === S.nType) Notes.paint();
    Notes.refresh();
    Notes.timer = setInterval(() => { if (!document.hidden && !(isLive('notify') && Date.now() - Notes.at < 300000)) Notes.refresh(); }, 30000);
  },
  // Closing goes back to the entry before, unless something else was opened since.
  close() {
    const base = '#/' + S.route.map(enc).join('/');
    if (location.hash !== '#/' + Notes.path) return Notes.hide();
    if (Notes.before && history.length === Notes.before + 1 && history.length < 50) history.back();
    else location.replace(base);
  },
  hide() {
    const bd = Notes.el;
    if (!bd) return;
    clearInterval(Notes.timer);
    Object.assign(Notes, { el: null, before: 0 });
    document.documentElement.classList.remove('side-open');
    bd.classList.add('going');
    setTimeout(() => bd.remove(), 180);
    $('header.top [data-to="more/notifications"]')?.focus({ preventScroll: true });
  },
  async refresh(counts) { // counts: also with the panel closed, for the number on the bell
    if (!Notes.el && !counts || !S.sid) return;
    const type = S.nType, sid = S.sid;
    try {
      const got = await sapi(`/notifications?type=${type}`);
      if (type !== S.nType || sid !== S.sid) return; // another list was picked meanwhile
      S.data.notifs = { ...got, type };
      Notes.at = Date.now(); Notes.err = null;
      if (S.data.overview) { S.data.overview.NotifyCounts = { notifications: { overview: got.overview } }; paintHeader(); }
    } catch (e) { Notes.err = e.message; }
    if (Notes.el && !Notes.el.querySelector('.armed')) Notes.paint();
  },
  paint() {
    const n = S.data.notifs?.type === S.nType ? S.data.notifs : null, unread = S.nType === 'UNREAD', count = S.data.notifs?.overview;
    const err = Notes.err ? `<div class="err-box"><b>Could not get the notifications.</b><br>${esc(Notes.err)}</div>` : '';
    $('#nchips').innerHTML = [['UNREAD', 'Unread', count?.unread.total], ['ARCHIVE', 'Archived', count?.archive.total]].map(([t, label, c]) => `<button class="chip ${S.nType === t ? 'active' : ''}" data-act="ntype" data-t="${t}">${label}${c === undefined ? '' : ' ' + c}</button>`).join('');
    const bulk = $('#n-bulk');
    bulk.textContent = unread ? 'Archive all' : 'Delete all';
    bulk.className = 'btn sm ' + (unread ? 'primary' : 'danger');
    bulk.dataset.act = unread ? 'n-archive-all' : 'n-delete-archived';
    if (unread) delete bulk.dataset.confirm; else bulk.dataset.confirm = 'Delete all?';
    bulk.disabled = !n?.list.length;
    $('#n-list').innerHTML = err + (!n ? (err ? '' : '<div class="empty"><span class="spin"></span></div>') : n.list.length ? `<div class="list">${n.list.map((x) => `<div class="item notif ${esc(x.importance)}">
      <div class="grow"><div class="title">${esc(x.subject || x.title)}</div>
      <div class="muted small">${[x.title, noteTime(x)].filter(Boolean).map(esc).join(' · ')}</div><div class="notif-text">${esc(x.description)}</div></div>
      <div class="qa">${unread ? `<button class="qbtn" data-act="n-archive" data-id="${esc(x.id)}" title="Archive" aria-label="Archive">${sv(I.archive)}</button>` : ''}<button class="qbtn bad" data-act="n-delete" data-id="${esc(x.id)}" data-type="${S.nType}" title="Delete" aria-label="Delete">${sv(I.trash)}</button></div></div>`).join('')}</div>`
      : `<div class="empty">${unread ? 'No unread notifications. All clear.' : 'The archive is empty.'}</div>`);
  },
};
// Short, as the place is narrow: the time today, the day before that.
function noteTime(x) {
  const t = new Date(x.timestamp);
  if (!Number.isFinite(t.getTime())) return x.formattedTimestamp || '';
  const now = new Date(), time = t.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' });
  if (t.toDateString() === now.toDateString()) return time;
  return t.toLocaleDateString([], { day: 'numeric', month: 'short', ...(t.getFullYear() !== now.getFullYear() && { year: 'numeric' }) }) + ', ' + time;
}

VIEWS['more/logs'] = {
  async load() { S.data.logs = await sapi('/logs'); },
  paint() {
    const l = (S.data.logs || []).slice().sort((a, b) => (a.name === 'syslog' ? -1 : b.name === 'syslog' ? 1 : a.path.localeCompare(b.path)));
    V('logs').innerHTML = errBox() + `<div class="list">${l.map((f) => `<div class="item" data-act="log" data-path="${esc(f.path)}"><div class="grow"><div class="title mono">${esc(f.path.replace('/var/log/', ''))}</div><div class="muted small">${bytes(f.size)} · ${ago(f.modifiedAt)}</div></div>${I.chev}</div>`).join('')}</div>`;
  },
};
function logFileSheet(p) {
  let lines = 300, follow = null, fresh = false;
  const s = openSheet(`<div class="row between wrap"><h2 class="mono ellipsis">${esc(p.replace('/var/log/', ''))}</h2>
    <div class="row"><select id="ll" class="btn sm"><option>100</option><option selected>300</option><option>1000</option><option>5000</option></select>
    <label class="row small"><input type="checkbox" id="lf"> Follow</label><button class="btn sm" id="lr">Refresh</button></div></div>
    <pre class="console mono" id="lo"><span class="spin"></span></pre>`, { wide: true, onClose: () => { clearInterval(follow); S.follow = null; Live.sync(); } });
  const draw = (text) => {
    const pre = $('#lo', s);
    const atBottom = pre.scrollTop + pre.clientHeight >= pre.scrollHeight - 30;
    pre.textContent = text || '(empty)';
    if (atBottom || !follow) pre.scrollTop = pre.scrollHeight;
  };
  const load = async () => {
    try { draw((await sapi(`/log?path=${enc(p)}&lines=${lines}`)).content); fresh = true; } catch (e) { $('#lo', s).textContent = e.message; }
  };
  // New lines, live. The first ones after a load can be in it already.
  const add = (more) => {
    let have = $('#lo', s).textContent;
    if (fresh) {
      const all = more.split('\n');
      let n = all.length;
      while (n && !(all[n - 1] && have.trimEnd().endsWith(all.slice(0, n).join('\n')))) n--;
      more = all.slice(n).join('\n');
      have = have.trimEnd() + '\n';
      fresh = false;
    }
    if (more) draw((have + more).split('\n').slice(-lines - 1).join('\n'));
  };
  $('#ll', s).onchange = (e) => { lines = Number(e.target.value); load(); };
  $('#lr', s).onclick = load;
  $('#lf', s).onchange = (e) => {
    clearInterval(follow);
    follow = e.target.checked ? setInterval(() => { if (!isLive('log')) load(); }, 3000) : null;
    S.follow = follow && { path: p, load, add };
    Live.sync();
  };
  load();
}

VIEWS['more/plugins'] = {
  async load() { S.data.plugins = await sapi('/plugins'); },
  paint() {
    const p = S.data.plugins || {};
    const plg = (p.installedUnraidPlugins || []).slice().sort();
    V('plugins').innerHTML = errBox() + `<div class="section-title">Unraid plugins (${plg.length})</div><div class="list">${plg.map((n) => `<div class="item" style="cursor:default"><div class="grow title mono">${esc(n.replace(/\.plg$/, ''))}</div></div>`).join('') || '<div class="empty">None</div>'}</div>
      ${p.plugins?.length ? `<div class="section-title">API modules</div><div class="list">${p.plugins.map((x) => `<div class="item" style="cursor:default"><div class="grow title mono">${esc(x.name)}</div><span class="pill">${esc(x.version)}</span></div>`).join('')}</div>` : ''}
      ${p.canInstall ? `<div class="section-title">Install a plugin</div><div class="card"><label class="field"><span>Address of its .plg file</span><input id="plg-url" type="url" inputmode="url" autocomplete="off" placeholder="https://example.com/some.plugin.plg"></label>
        <button class="btn primary" data-act="plugin-install">Install</button>
        <p class="muted small" style="margin-bottom:0">A plugin that's already there is installed again, or updated. Removing one and checking for updates is only on Unraid's own pages.</p></div>`
      : '<p class="muted small">This Unraid\'s API can\'t install plugins. Use Unraid\'s own pages for that.</p>'}`;
  },
};

// ---------------------------------------------------------------- Unraid's settings
const KEY_CAN = { READ: 'read', CREATE: 'create', UPDATE: 'change', DELETE: 'delete' };
const UPS_CHOICES = {
  service: [['ENABLE', 'On'], ['DISABLE', 'Off']],
  upsCable: [['USB', 'USB'], ['SIMPLE', 'Simple'], ['SMART', 'Smart'], ['ETHER', 'Ethernet'], ['CUSTOM', 'Custom']],
  upsType: [['USB', 'USB'], ['APCSMART', 'APCsmart'], ['NET', 'Net'], ['SNMP', 'SNMP'], ['DUMB', 'Dumb'], ['PCNET', 'PCnet'], ['MODBUS', 'ModBus']],
  killUps: [['NO', 'No'], ['YES', 'Yes']],
};
VIEWS['more/settings'] = {
  async load() { S.data.settings = await sapi('/settings'); },
  paint() {
    const d = S.data.settings || { errors: {} };
    const failed = (k, what) => (d.errors[k] ? `<div class="err-box"><b>Can't show ${what}.</b><br>${esc(d.errors[k])}</div>` : '');
    const words = (s) => String(s).toLowerCase().replace(/_/g, ' ');
    const can = (key) => [...(key.roles || []).map((r) => (r === 'ADMIN' ? 'Everything (role Admin)' : `Role ${words(r)}`)),
      ...(key.permissions || []).map((p) => `${p.resource[0]}${words(p.resource.slice(1))}: ${[...new Set(p.actions.map((a) => KEY_CAN[a.split('_')[0]] || words(a)))].join(', ')}`)];
    const u = d.ups, pick = (k, label) => `<label class="field"><span>${label}</span><select data-ups="${k}">${UPS_CHOICES[k].map(([v, l]) => `<option value="${v}" ${String(u[k]).toUpperCase() === v ? 'selected' : ''}>${l}</option>`).join('')}</select></label>`;
    const num = (k, label) => `<label class="field"><span>${label}</span><input data-ups="${k}" type="number" min="0" inputmode="numeric" value="${esc(u[k] ?? '')}"></label>`;
    const text = (k, label, hint) => `<label class="field"><span>${label}</span><input data-ups="${k}" value="${esc(u[k] ?? '')}" placeholder="${hint}" autocomplete="off"></label>`;
    V('settings').innerHTML = `${errBox()}<div class="grid" style="align-items:start">
      ${d.ssh ? `<div class="card"><h3>SSH</h3>
        <div class="act-row" style="padding-top:0;border:0"><div class="grow"><b>SSH access</b><div class="muted small">A terminal on the server, from another computer</div></div><label class="switch"><input type="checkbox" id="ssh-on" ${d.ssh.enabled ? 'checked' : ''}><i></i></label></div>
        <label class="field"><span>Port</span><input id="ssh-port" type="number" min="1" max="65535" inputmode="numeric" value="${esc(d.ssh.port)}"></label>
        <button class="btn primary" data-act="ssh-save">Save SSH</button></div>` : failed('ssh', 'the SSH settings')}
      ${u ? `<div class="card" id="ups-form"><h3>UPS</h3><div class="two">
        ${pick('service', 'Watch the UPS')}${pick('killUps', 'Turn the UPS off after shutting down')}
        ${pick('upsCable', 'Cable')}${pick('upsType', 'Type')}
        ${text('device', 'Device', 'empty for USB')}${text('customUpsCable', 'Custom cable', 'only with Custom')}
        ${num('batteryLevel', 'Shut down at this battery level (%)')}${num('minutes', 'Or with this many minutes left')}
        ${num('timeout', 'Or after this many seconds on battery (0: no limit)')}${num('overrideUpsCapacity', 'Capacity in watts (empty: what the UPS says)')}</div>
        <button class="btn primary" data-act="ups-save">Save UPS</button></div>` : failed('ups', 'the UPS settings')}
      </div>
      ${d.keys ? `<div class="section-title">API keys (${d.keys.length})</div><div class="list">${d.keys.map((k) => `<div class="item" style="cursor:default;align-items:flex-start"><div class="grow"><div class="row"><span class="title">${esc(k.name)}</span>${k.roles?.includes('ADMIN') ? '<span class="pill warn">full control</span>' : ''}</div>
        ${k.description ? `<div class="muted small">${esc(k.description)}</div>` : ''}<div class="small" style="margin-top:4px">${can(k).map(esc).join('<br>') || 'No rights'}</div></div><span class="muted small" style="white-space:nowrap">${esc(new Date(k.createdAt).toLocaleDateString())}</span></div>`).join('')}</div>
        <p class="muted small">Only names and rights; the keys themselves aren't fetched. Make, change and delete them on Unraid's own pages: Settings → Management Access → API Keys.</p>` : failed('keys', 'the API keys: that takes a key with the right to read them, and the role Viewer leaves it out')}
      ${S.data.settings && !d.ssh && !u && !d.keys && !Object.keys(d.errors).length ? "<div class=\"empty\">This Unraid's API doesn't offer its settings.</div>" : ''}
      <p class="muted small"><b>Backup of the boot device:</b> Unraid's API can't make one yet. Unraid's own pages can: Main → the boot device → Flash backup.</p>`;
  },
};

VIEWS['more/servers'] = {
  needsServer: false,
  async load() { await loadServers(); },
  paint() {
    V('servers').innerHTML = `${S.servers.length ? '' : `<div class="card" style="margin-bottom:12px"><b>Welcome to Dashboard.</b><p class="muted" style="margin-bottom:0">Add your Unraid server to get started. You need its URL and an API key (Unraid: <i>Settings → Management Access → API Keys</i>).</p></div>`}
      <div class="list">${S.servers.map((s) => `<div class="item" data-act="server-edit" data-id="${esc(s.id)}"><span class="dot ${s.id === S.sid ? 'ok' : ''}"></span><div class="grow"><div class="title">${esc(s.name)}</div><div class="muted small mono ellipsis">${esc(s.demo ? 'demo data' : s.url)}</div></div>${s.id === S.sid ? '<span class="pill ok">active</span>' : ''}${I.chev}</div>`).join('')}</div>
      <button class="btn primary block" style="margin-top:12px" data-act="server-edit">Add server</button>`;
  },
};
function serverSheet(id) {
  const s = S.servers.find((x) => x.id === id) || {};
  const sh = openSheet(`<h2>${id ? 'Edit server' : 'Add server'}</h2>
    <form id="sf" autocomplete="off" style="margin-top:12px">
      <label class="field"><span>Name</span><input name="name" required value="${esc(s.name || '')}" placeholder="Tower"></label>
      <label class="field"><span>Server URL</span><input name="url" required ${s.fixed ? 'readonly' : ''} value="${esc(s.url || '')}" placeholder="https://tower.example.com or http://192.168.1.10" inputmode="url"></label>
      ${s.fixed ? '' : `<details class="muted small" style="margin:-4px 0 12px"><summary>What do I write here?</summary>
        <p>The address of Unraid's own page. Open Unraid at home as you always do, and copy what stands at the top of the browser, up to the first single /. It's usually your server's number, such as <span class="mono">http://192.168.1.10</span>. If there's a number behind it, such as <span class="mono">:8008</span>, that belongs to it too.</p>
        <p><span class="mono">localhost</span> doesn't work: to Dashboard that's its own container and not your server.</p>
        <p><b>Next, the key</b>, which lets Dashboard ask Unraid things: in Unraid, <b>Settings → Management Access → API Keys → Create</b>. Name it Dashboard, give it the role <b>Viewer</b>, and copy the long text it shows into the field below. Then press <b>Test connection</b>.</p></details>`}
      ${s.fixed ? '<p class="muted small">The keys come from the container settings: <span class="mono">UNRAID_API_KEY</span> to show things and <span class="mono">UNRAID_ACTION_API_KEY</span> for changes.</p>' : `
      <label class="field"><span>API key${id ? ` <span class="muted">(saved; leave empty to keep)</span>` : ''}</span><input name="apiKey" type="password" ${id ? '' : 'required'} placeholder="Paste the key from Settings → Management Access → API Keys"></label>
      <label class="field"><span>Key for changes, optional${s.hasActionKey ? ` <span class="muted">(saved; leave empty to keep)</span>` : ''}</span><input name="actionKey" type="password" placeholder="Empty: the key above does everything"></label>
      ${s.hasActionKey ? '<label class="row" style="margin:0 0 12px"><input name="oneKey" type="checkbox" value="1"> <span>Remove the key for changes</span></label>' : ''}
      <p class="muted small">With one key, give it read access plus update rights on Docker, VMs, Array and Notifications. With two, the first only needs the role <b>Viewer</b>, and the second those update rights. They are stored on the Dashboard server and never sent to your browser.</p>`}
      <div id="sf-msg"></div>
      <div class="btns"><button type="button" class="btn grow" data-x="test">Test connection</button><button class="btn primary grow">Save</button></div>
      ${id ? '<div class="btns" style="margin-top:10px"><button type="button" class="btn grow" data-x="use">Use this server</button><button type="button" class="btn danger grow" data-x="del">Delete</button></div>' : ''}
    </form>`);
  const f = $('#sf', sh);
  const msg = (html) => { $('#sf-msg', sh).innerHTML = html; };
  const vals = () => Object.fromEntries(new FormData(f));
  f.onsubmit = async (e) => {
    e.preventDefault();
    try {
      const saved = await api('api/servers', { method: 'POST', body: { id, ...vals() } });
      if (!S.sid || !id) S.sid = saved.id;
      localStorage.setItem('rp.sid', S.sid);
      S.data = {};
      await loadServers();
      sh.close();
      toast('Server saved', 'ok');
      go(id ? 'more/servers' : 'dashboard');
    } catch (err) { msg(`<div class="err-box">${esc(err.message)}</div>`); }
  };
  sh.sheet.addEventListener('click', async (e) => {
    const x = e.target.closest('[data-x]')?.dataset.x;
    if (x === 'test') {
      msg('<p><span class="spin"></span> Connecting…</p>');
      try {
        const v = vals();
        const r = await api('api/servers/test', { method: 'POST', body: { id, url: v.url, apiKey: v.apiKey } });
        msg(`<div class="card" style="border-color:var(--ok);margin-bottom:12px">Connected to <b>${esc(r.hostname)}</b> · Unraid ${esc(r.unraid)} · API ${esc(r.api)}</div>`);
      } catch (err) { msg(`<div class="err-box">${esc(err.message)}</div>`); }
    } else if (x === 'use') { switchServer(id); sh.close(); }
    else if (x === 'del') {
      if (!(await confirmSheet({ title: `Delete ${s.name}?`, text: 'Dashboard forgets this server and its API key. Nothing changes on the server.', ok: 'Delete', danger: true }))) return;
      await api(`api/servers/${enc(id)}`, { method: 'DELETE' });
      await loadServers();
      sh.close();
      route();
    }
  });
}
function switchServer(id) {
  S.sid = id; localStorage.setItem('rp.sid', id); S.data = {}; S.errors = {}; S.stats = {};
  go('dashboard');
}

// ---------------------------------------------------------------- actions
function busy(el) { if (el && el.tagName === 'BUTTON') { el.disabled = true; el.innerHTML = '<span class="spin"></span>'; } }
async function containerAction(id, op) {
  const r = await sapi(`/docker/${enc(id)}/action/${op}`, { method: 'POST' });
  patchContainer(id, r && r.state ? { state: r.state, status: r.status } : null);
}
// Panic buttons for the ransomware alert. RaidPilot runs them through the Unraid API.
async function guardPost(what, body = {}) {
  const r = await fetch('/api/guard/' + what, { method: 'POST', credentials: 'same-origin', headers: { 'X-S71': '1', 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  const j = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(j.error || 'HTTP ' + r.status);
  return j;
}
function guardHelp(who) {
  const pc = who ? `the computer at <b>${esc(who)}</b>` : 'the computer doing it';
  openSheet(`<h2>What to do now</h2>
    <ol class="act-steps">
      <li><b>Disconnect ${pc}.</b> Unplug its network cable or turn off its Wi-Fi. The server cannot block one computer by itself.</li>
      <li><b>If the warning goes on, stop the array.</b> That stops all file sharing at once, so nothing more can be changed. Containers and VMs that use the array stop too.</li>
      <li><b>Leave that computer off the network.</b> Do not pay anyone, and do not open files from it.</li>
      <li><b>Check what changed.</b> Look in your shares for renamed files, new odd file extensions or ransom notes (files named like README or DECRYPT).</li>
      <li><b>Restore from backup</b> before you share files again. Start the array again from Storage when it is safe.</li>
    </ol>
    <div class="btns" style="margin-top:14px"><button class="btn danger solid grow" data-act="guard-stop">${sv(I.stop, 16)} Stop the array now</button></div>`);
}
// Starting or stopping the array: in the hub it takes your code, as on its Server page.
async function arrayDo(what, ask, body = {}, asked = false) {
  if (HUB()) return withCode(ask, '/array/' + what, body);
  if (!asked && !(await confirmSheet(ask))) return null;
  toast(what === 'stop' ? 'Stopping array…' : 'Starting array…');
  return sapi('/array/' + what, { method: 'POST', body });
}
const ACTIONS = {
  'guard-stop': async (d, el) => {
    const ok = await confirmSheet({ title: 'Stop the array now?', danger: true, ok: 'Stop the array',
      text: 'All disks are unmounted, so file sharing stops and nothing more can be changed. Containers and VMs that use the array stop too. Start the array again from Storage when it is safe.' });
    if (!ok) return;
    closeTopSheet();
    toast('Stopping the array…');
    try { await guardPost('stop-array'); toast('Array stopped. File sharing is off.', 'ok'); } catch (e) { toast('Could not stop the array: ' + e.message, 'bad'); }
    softRefresh();
  },
  'guard-expected': async (d) => {
    const ok = await confirmSheet({ title: 'Is this expected?', ok: 'Yes, silence it for 4 hours',
      text: `Do this only if you know a big copy, sync or backup is running${d.who ? ' on ' + esc(d.who) : ''}. The warning stays silent for that computer for 4 hours; other computers are still watched.` });
    if (!ok) return;
    try { await guardPost('expected', { hours: 4 }); toast('Marked as expected for 4 hours', 'ok'); } catch (e) { toast(e.message, 'bad'); }
    softRefresh();
  },
  'guard-help': (d) => guardHelp(d.who),
  'copy-activity': copyActivity,
  transfers: () => transfersSheet(),
  nav: (d) => {
    closeTopSheet();
    const sec = S.route[0] === 'home' && $('#sec-' + d.to.replace('more/', ''));
    if (sec) sec.scrollIntoView({ behavior: 'smooth', block: 'start' }); else go(d.to);
  },
  'pick-server': () => {
    const s = openSheet(`<h2>Servers</h2><div class="list" style="margin-top:12px">${S.servers.map((x) => `<div class="item" data-x="${esc(x.id)}"><span class="dot ${x.id === S.sid ? 'ok' : ''}"></span><div class="grow"><div class="title">${esc(x.name)}</div><div class="muted small ellipsis">${esc(x.demo ? 'demo' : x.url)}</div></div></div>`).join('')}</div>
      <button class="btn block" style="margin-top:12px" data-act="nav" data-to="more/servers">Manage servers</button>`);
    s.sheet.addEventListener('click', (e) => { const id = e.target.closest('[data-x]')?.dataset.x; if (id) { s.close(); switchServer(id); } });
  },
  // docker
  dfilter: (d) => { S.dfilter = d.f; if (d.clear) { S.dsearch = ''; const i = $('#dsearch'); if (i) i.value = ''; } savePrefs(); VIEWS.docker.paint(); },
  'toggle-stats': () => { S.statsOn = !S.statsOn; savePrefs(); VIEWS.docker.paint(); Live.sync(); if (S.statsOn) loadStats(); },
  container: (d) => containerSheet(d.name),
  'c-do': async (d, el) => {
    busy(el);
    try { await containerAction(d.id, d.op); toast(`${d.name}: ${{ start: 'started', stop: 'stopped', restart: 'restarted', pause: 'paused', unpause: 'resumed' }[d.op]}`, 'ok'); }
    catch (e) { toast(e.message, 'bad'); }
    repaintDocker();
    VIEWS.docker.load().then(repaintDocker).catch(() => {});
  },
  'c-logs': (d) => logsSheet(d.id, d.name),
  'c-update': (d) => runUpdate({ names: [d.name], force: false }).then(repaintDocker),
  'c-force': (d) => runUpdate({ names: [d.name], force: true }).then(repaintDocker),
  'c-autostart': async (d, el) => {
    try { await sapi(`/docker/${enc(d.id)}/autostart`, { method: 'POST', body: { enable: el.checked } }); patchContainer(d.id, { autoStart: el.checked }); toast(`Autostart ${el.checked ? 'on' : 'off'}`, 'ok'); }
    catch (e) { el.checked = !el.checked; toast(e.message, 'bad'); }
  },
  folder: (d) => { if (!closedFolders.delete(d.id)) closedFolders.add(d.id); localStorage.setItem('rp.closed', JSON.stringify([...closedFolders])); VIEWS.docker.paint(); },
  'folder-menu': (d) => {
    const f = folderEntry(d.id);
    if (!f) return;
    openSheet(`<h2>${esc(f.name)}</h2><div class="btns" style="margin-top:14px">
      <button class="btn grow" data-act="folder-rename" data-id="${esc(f.id)}">Rename</button>
      <button class="btn" data-act="entry-move" data-id="${esc(f.id)}" data-by="-1" aria-label="Move up">↑</button><button class="btn" data-act="entry-move" data-id="${esc(f.id)}" data-by="1" aria-label="Move down">↓</button>
      <button class="btn danger grow" data-act="folder-remove" data-id="${esc(f.id)}" data-confirm="Remove the folder?">Remove folder</button></div>
      <p class="muted small">Removing a folder keeps its containers: they go back to the list.</p>`);
  },
  'folder-rename': async (d) => { const f = folderEntry(d.id); closeTopSheet(); const r = f && await confirmSheet({ title: 'Rename folder', ok: 'Rename', input: { label: 'Name', value: f.name } }); if (r && r.value.trim()) folderDo('rename', { id: f.id, name: r.value }); },
  'folder-remove': (d) => { closeTopSheet(); folderDo('remove', { id: d.id }); },
  'folder-new': () => { closeTopSheet(); newFolder(); },
  'entry-move': (d) => {
    const e = folderEntry(d.id), all = e && siblings(e), to = all ? all.indexOf(e) + Number(d.by) : -1;
    if (to >= 0 && to < all.length) folderDo('move', { id: e.id, to: e.parentId, position: to });
  },
  'c-folder': (d, el) => folderDo('move', { id: d.id, to: el.value, position: S.data.folders.entries.filter((e) => e.parentId === el.value).length }),
  'c-remove': async (d, el) => {
    busy(el);
    try { await sapi(`/docker/${enc(d.id)}/remove`, { method: 'POST', body: { withImage: !!d.image } }); toast(`${d.name} removed`, 'ok'); closeTopSheet(); softRefresh(); }
    catch (e) { toast(e.message, 'bad'); repaintDocker(); }
  },
  'docker-check': async (d, el) => {
    busy(el);
    try { S.data.containers = await sapi('/docker/check-updates', { method: 'POST' }); const n = S.data.containers.filter((c) => c.isUpdateAvailable).length; toast(n ? `${n} update${n > 1 ? 's' : ''} available` : 'Everything is up to date', 'ok'); }
    catch (e) { toast(e.message, 'bad'); }
    softRefresh();
  },
  'docker-update-all': () => runUpdate({ all: true, force: false }),
  'select-mode': () => { S.selectMode = !S.selectMode; S.selected.clear(); VIEWS.docker.paint(); },
  'docker-menu': () => {
    const s = openSheet(`<h2>Docker</h2>
      <div class="list" style="margin-top:12px">
        <div class="item" data-act="force-all" data-confirm="Tap again to force update every container"><div class="grow"><div class="title">Force update all</div><div class="muted small">Re-pull and re-create every templated container, one by one</div></div>${sv(I.bolt)}</div>
        <div class="item" data-act="select-mode-close"><div class="grow"><div class="title">Select containers…</div><div class="muted small">Bulk start, stop, restart, update or force update. Tip: long-press a row.</div></div>${I.chev}</div>
        ${S.data.folders?.entries ? `<div class="item" data-act="folder-new"><div class="grow"><div class="title">New folder…</div><div class="muted small">Group containers, and put them in your own order</div></div>${I.chev}</div>` : ''}
        <div class="item" data-act="jobs"><div class="grow"><div class="title">Update jobs</div><div class="muted small">Output of recent updates</div></div>${I.chev}</div>
      </div>`);
    s.dataset.menu = '1';
  },
  'force-all': () => { closeTopSheet(); runUpdate({ all: true, force: true }); },
  'select-mode-close': () => { closeTopSheet(); S.selectMode = true; S.selected.clear(); VIEWS.docker.paint(); },
  dsel: (d) => { S.selected.has(d.name) ? S.selected.delete(d.name) : S.selected.add(d.name); VIEWS.docker.paint(); },
  'dsel-all': () => { const all = (S.data.containers || []).map(cname); if (S.selected.size === all.length) S.selected.clear(); else all.forEach((n) => S.selected.add(n)); VIEWS.docker.paint(); },
  'dsel-cancel': () => { S.selectMode = false; S.selected.clear(); VIEWS.docker.paint(); },
  bulk: async (d, el) => {
    const names = [...S.selected];
    const list = (S.data.containers || []).filter((c) => S.selected.has(cname(c)));
    S.selectMode = false; S.selected.clear(); VIEWS.docker.paint();
    if (d.op === 'folder') return newFolder(list.map((c) => c.names[0]));
    if (d.op === 'update' || d.op === 'force') return runUpdate({ names, force: d.op === 'force' });
    const targets = list.filter((c) => (d.op === 'start' ? c.state !== 'RUNNING' : c.state !== 'EXITED'));
    toast(`${d.op} ${targets.length} container${targets.length === 1 ? '' : 's'}…`);
    const res = await Promise.allSettled(targets.map((c) => containerAction(c.id, d.op === 'start' && c.state === 'PAUSED' ? 'unpause' : d.op)));
    const bad = res.filter((r) => r.status === 'rejected').length;
    toast(bad ? `${bad} failed: ${res.find((r) => r.status === 'rejected').reason.message}` : 'Done', bad ? 'bad' : 'ok');
    softRefresh();
  },
  jobs: () => jobsList(),
  job: (d) => { closeTopSheet(); jobSheet(d.id); },
  // vms
  vm: (d) => vmSheet(d.id),
  'vm-do': async (d, el) => {
    busy(el);
    try { await sapi(`/vms/${enc(d.id)}/${d.op}`, { method: 'POST' }); toast(`${d.name}: done`, 'ok'); } catch (e) { toast(e.message, 'bad'); }
    closeTopSheet(); softRefresh();
  },
  // storage
  disk: (d) => diskSheet(d.id),
  'array-stop': async () => {
    try { if (await arrayDo('stop', { title: 'Stop the array?', text: 'File sharing stops, and so do the containers and VMs that use the array.', ok: 'Stop the array', danger: true })) toast('Array stopped', 'ok'); } catch (e) { toast(e.message, 'bad'); }
    softRefresh();
  },
  'array-start': async () => {
    try { if (await arrayDo('start', { title: 'Start the array?', ok: 'Start the array' })) toast('Array started', 'ok'); }
    catch (e) { toast(/decrypt|key|passphrase|password/i.test(e.message) ? 'The array is encrypted: use "With passphrase…"' : e.message, 'bad'); }
    softRefresh();
  },
  'array-start-key': async () => {
    const r = await confirmSheet({ title: 'Start encrypted array', ok: HUB() ? 'Next' : 'Start array', input: { label: 'Passphrase', type: 'password' } });
    if (!r) return;
    try { if (await arrayDo('start', { title: 'Start the array?', ok: 'Start the array' }, { password: r.value || undefined }, true)) toast('Array started', 'ok'); } catch (e) { toast(e.message, 'bad'); }
    softRefresh();
  },
  'parity-start': async (d, el) => {
    busy(el);
    try { await sapi('/parity/start', { method: 'POST', body: { correct: !!d.correct } }); toast('Parity check started', 'ok'); } catch (e) { toast(e.message, 'bad'); }
    softRefresh();
  },
  parity: async (d, el) => {
    busy(el);
    try { await sapi(`/parity/${d.op}`, { method: 'POST' }); toast('Done', 'ok'); } catch (e) { toast(e.message, 'bad'); }
    softRefresh();
  },
  'parity-history': async () => {
    try {
      const h = await sapi('/parity-history');
      openSheet(`<h2>Parity history</h2><div style="overflow-x:auto;margin-top:10px"><table class="t"><tr><th>Date</th><th>Duration</th><th>Speed</th><th>Result</th><th>Errors</th></tr>
        ${h.map((r) => `<tr><td>${esc(when(r.date))}</td><td>${dur(r.duration)}</td><td>${esc(r.speed || '–')}</td><td><span class="pill ${r.status === 'COMPLETED' ? 'ok' : 'warn'}">${esc(String(r.status).toLowerCase())}</span></td><td>${r.errors ?? 0}</td></tr>`).join('')}</table></div>`);
    } catch (e) { toast(e.message, 'bad'); }
  },
  'plugin-install': async () => {
    const url = $('#plg-url').value.trim();
    if (!/^https:\/\/.+\.plg(\?|$)/i.test(url)) { toast('The address must start with https:// and end in .plg', 'bad'); return; }
    try {
      const r = await withCode({ title: `Install ${url.split('?')[0].split('/').pop()}?`, danger: true, ok: 'Install', text: 'A plugin runs as root: it can read and change everything on the server. Install only one from someone you trust.' }, '/plugins/install', { url });
      if (!r) return;
      S.activeJobs.add(r.jobId); saveJobs();
      watchJob(r.jobId); jobSheet(r.jobId);
    } catch (e) { toast(e.message, 'bad'); }
  },
  'ssh-save': async (d, el) => {
    const enabled = $('#ssh-on').checked, port = Number($('#ssh-port').value);
    try {
      const r = await withCode({ title: enabled ? `SSH on, on port ${port}?` : 'Turn SSH off?', ok: 'Save', text: enabled ? 'Anyone on your network can then try to sign in there with a password or a key.' : 'You can still open a terminal on Unraid\'s own pages.' }, '/settings/ssh', { enabled, port });
      if (!r) return;
      toast(enabled ? `SSH is on, on port ${port}` : 'SSH is off', 'ok');
    } catch (e) { toast(e.message, 'bad'); }
    softRefresh();
  },
  'ups-save': async () => {
    const was = S.data.settings.ups, body = {};
    for (const el of document.querySelectorAll('[data-ups]')) {
      const k = el.dataset.ups, old = String(was[k] ?? '');
      if (el.value !== (UPS_CHOICES[k] ? old.toUpperCase() : old)) body[k] = el.value;
    }
    if (!Object.keys(body).length) { toast('Nothing changed'); return; }
    try {
      const r = await withCode({ title: 'Change the UPS settings?', ok: 'Save', text: 'With wrong settings the server doesn\'t shut down in time when the power fails, or shuts down when it shouldn\'t.' }, '/settings/ups', body);
      if (!r) return;
      toast('UPS settings saved', 'ok');
    } catch (e) { toast(e.message, 'bad'); }
    softRefresh();
  },
  // notifications
  ntype: (d) => { S.nType = d.t; Notes.paint(); Notes.refresh(); },
  'n-close': () => Notes.close(),
  'n-archive': async (d, el) => {
    el.closest('.item')?.classList.add('leaving');
    try { await sapi('/notifications/archive', { method: 'POST', body: { id: d.id } }); } catch (e) { toast(e.message, 'bad'); }
    refreshAfterNotify();
  },
  'n-delete': async (d, el) => {
    el.closest('.item')?.classList.add('leaving');
    try { await sapi('/notifications/delete', { method: 'POST', body: { id: d.id, type: d.type || S.nType } }); } catch (e) { toast(e.message, 'bad'); }
    refreshAfterNotify();
  },
  'n-archive-all': async (d, el) => { busy(el); try { await sapi('/notifications/archive', { method: 'POST', body: { all: true } }); toast('All archived', 'ok'); } catch (e) { toast(e.message, 'bad'); } refreshAfterNotify(); },
  'n-delete-archived': async (d, el) => { busy(el); try { await sapi('/notifications/delete', { method: 'POST', body: { allArchived: true } }); } catch (e) { toast(e.message, 'bad'); } refreshAfterNotify(); },
  'n-test': async () => { try { await sapi('/notifications/test', { method: 'POST' }); toast('Test notification sent', 'ok'); refreshAfterNotify(); } catch (e) { toast(e.message, 'bad'); } },
  log: (d) => logFileSheet(d.path),
  // settings
  'server-edit': (d) => serverSheet(d.id),
  'change-password': () => {
    const s = openSheet(`<h2>Change password</h2><form id="pf" style="margin-top:12px">
      <label class="field"><span>Current password</span><input type="password" name="current" autocomplete="current-password"></label>
      <label class="field"><span>New password</span><input type="password" name="password" minlength="8" required autocomplete="new-password"></label>
      <div id="pf-msg"></div><button class="btn primary block">Save</button></form>`);
    $('#pf', s).onsubmit = async (e) => {
      e.preventDefault();
      try { await api('api/password', { method: 'POST', body: Object.fromEntries(new FormData(e.target)) }); s.close(); toast('Password changed', 'ok'); }
      catch (err) { $('#pf-msg', s).innerHTML = `<div class="err-box">${esc(err.message)}</div>`; }
    };
  },
  logout: async () => { await api('api/logout', { method: 'POST' }).catch(() => {}); location.hash = ''; location.reload(); },
  shortcuts: () => openSheet(`<h2>Keyboard shortcuts</h2><dl class="kv" style="margin-top:12px">
    <dt><kbd>1</kbd>–<kbd>5</kbd></dt><dd>Dashboard, Docker, VMs, Storage, More</dd><dt><kbd>n</kbd></dt><dd>Notifications</dd>
    <dt><kbd>/</kbd></dt><dd>Search containers</dd><dt><kbd>u</kbd></dt><dd>Update all containers with updates</dd>
    <dt><kbd>s</kbd></dt><dd>Select mode (Docker)</dd><dt><kbd>r</kbd></dt><dd>Refresh</dd><dt><kbd>Esc</kbd></dt><dd>Close / leave select mode</dd></dl>`),
};
function refreshAfterNotify() {
  setTimeout(() => Notes.refresh(true), 250);
}

// Tap-to-confirm: buttons with data-confirm need a second tap within 4 s.
function disarm(el) {
  if (!el.classList.contains('armed')) return;
  clearTimeout(el._armT);
  el.classList.remove('armed');
  if (el.dataset.orig !== undefined) { el.innerHTML = el.dataset.orig; delete el.dataset.orig; }
}
function arm(el) {
  document.querySelectorAll('.armed').forEach(disarm);
  el.dataset.orig = el.innerHTML;
  el.classList.add('armed');
  el.innerHTML = el.classList.contains('qbtn') ? `<span class="qconfirm">${esc(el.dataset.confirm)}</span>` : el.classList.contains('item') ? `<div class="grow"><div class="title">${esc(el.dataset.confirm)}</div></div>` : esc(el.dataset.confirm);
  el._armT = setTimeout(() => disarm(el), 4000);
}

let suppressClick = false;
document.addEventListener('click', (e) => {
  if (suppressClick) { suppressClick = false; e.preventDefault(); return; }
  if (e.target.closest('a[href]:not([data-act])')) return; // plain links (WebUI etc.) never trigger the row
  const el = e.target.closest('[data-act]');
  if (!el) { document.querySelectorAll('.armed').forEach(disarm); return; }
  if (el.tagName === 'INPUT' || el.tagName === 'SELECT') return;
  const fn = ACTIONS[el.dataset.act];
  if (!fn) return;
  e.preventDefault();
  if (el.dataset.confirm && !el.disabled) {
    if (!el.classList.contains('armed')) { arm(el); return; }
    disarm(el);
  } else document.querySelectorAll('.armed').forEach(disarm);
  fn(el.dataset, el);
});
document.addEventListener('change', (e) => {
  const el = e.target.closest('input[data-act], select[data-act]');
  if (el && ACTIONS[el.dataset.act]) ACTIONS[el.dataset.act](el.dataset, el);
});

// Long-press (or right-click) a container row to start selecting.
let pressT = null;
function startSelectFrom(row) {
  if (!row || S.route[0] !== 'docker') return false;
  S.selectMode = true;
  S.selected.add(row.dataset.name);
  if (navigator.vibrate) navigator.vibrate(15);
  VIEWS.docker.paint();
  return true;
}
document.addEventListener('pointerdown', (e) => {
  const row = e.target.closest('.crow[data-act=container]');
  if (!row || e.target.closest('.qa') || e.pointerType === 'mouse') return;
  pressT = setTimeout(() => { if (startSelectFrom(row)) suppressClick = true; }, 500);
});
['pointerup', 'pointercancel', 'pointermove'].forEach((t) => document.addEventListener(t, (e) => { if (t !== 'pointermove' || Math.abs(e.movementX) + Math.abs(e.movementY) > 6) clearTimeout(pressT); }));
document.addEventListener('contextmenu', (e) => {
  const row = e.target.closest('.crow[data-act=container]');
  if (row && startSelectFrom(row)) e.preventDefault();
});

document.addEventListener('keydown', (e) => {
  if (e.key === 'Escape') {
    if ($('#sheet-root').lastElementChild) closeTopSheet();
    else if (S.selectMode) ACTIONS['dsel-cancel']();
    return;
  }
  if (e.target.closest('input, textarea, select') || e.metaKey || e.ctrlKey || e.altKey || $('#sheet-root').lastElementChild) return;
  const tab = { 1: 'dashboard', 2: 'docker', 3: 'vms', 4: 'storage', 5: 'more', n: 'more/notifications' }[e.key];
  if (tab) { e.preventDefault(); go(tab); return; }
  if (e.key === '/') { e.preventDefault(); if (!$('#dsearch')) go('docker'); setTimeout(() => $('#dsearch')?.focus(), 50); }
  else if (e.key === 'r') softRefresh();
  else if (e.key === 's' && S.route[0] === 'docker') ACTIONS['select-mode']();
  else if (e.key === 'u') { const b = $('#upd-all'); if (b && !b.disabled) b.click(); else if (!b) go(HUB() ? 'home' : 'docker'); }
  else if (e.key === '?') ACTIONS.shortcuts();
});

boot();
