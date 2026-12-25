/* Syncking web UI — no framework, no build step. */
'use strict';
const $ = (s, el = document) => el.querySelector(s);
const $$ = (s, el = document) => [...el.querySelectorAll(s)];
const esc = s => String(s ?? '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
const Android = window.SynckingAndroid || null;

const S = { status: {}, folders: [], view: 'folders', lastEvent: 0, browse: null, settings: null };

// ---------- helpers ----------
async function api(method, path, body) {
  const r = await fetch('api/' + path, {
    method, headers: { 'Content-Type': 'application/json', 'X-Syncking': '1' },
    body: body === undefined ? undefined : JSON.stringify(body), credentials: 'same-origin'
  });
  if (r.status === 401) { showLogin(); throw new Error('login required'); }
  const data = await r.json().catch(() => ({}));
  if (!r.ok) {
    const e = new Error(data.error || r.statusText); e.status = r.status;
    throw e;
  }
  return data;
}
const get = p => api('GET', p);
const post = (p, b = {}) => api('POST', p, b);

function bytes(n) {
  n = +n || 0;
  const u = ['B', 'KB', 'MB', 'GB', 'TB']; let i = 0;
  while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
  return (i ? n.toFixed(n < 10 ? 1 : 0) : n) + ' ' + u[i];
}
function ago(t) {
  if (!t || t < 0) return 'never';
  const s = Math.floor(Date.now() / 1000 - t);
  if (s < 60) return 'just now';
  if (s < 3600) return Math.floor(s / 60) + ' min ago';
  if (s < 86400) return Math.floor(s / 3600) + ' h ago';
  return new Date(t * 1000).toLocaleDateString();
}
function toast(msg, ms = 2600) {
  const t = $('#toast'); t.textContent = msg; t.classList.remove('hidden');
  clearTimeout(toast.t); toast.t = setTimeout(() => t.classList.add('hidden'), ms);
}
function copy(text) {
  if (Android && Android.copy) { Android.copy(text); toast('Copied'); return; }
  navigator.clipboard?.writeText(text).then(() => toast('Copied'), () => prompt('Copy:', text));
}
function levelName(l) { return { rw: 'Read & write', ro: 'Read only', enc: 'Encrypted' }[l] || l; }

// ---------- modal ----------
function modal(html, onMount) {
  $('#dialog').innerHTML = html;
  $('#modal').classList.remove('hidden');
  $$('[data-close]', $('#dialog')).forEach(b => b.onclick = closeModal);
  onMount && onMount($('#dialog'));
}
function closeModal() { $('#modal').classList.add('hidden'); $('#dialog').innerHTML = ''; }
$('#modal').addEventListener('mousedown', e => { if (e.target.id === 'modal') closeModal(); });
document.addEventListener('keydown', e => { if (e.key === 'Escape') closeModal(); });

function tabs(el, onChange) {
  $$('.tabs a', el).forEach(a => a.onclick = () => {
    $$('.tabs a', el).forEach(x => x.classList.toggle('active', x === a));
    $$('[data-tab]', el).forEach(p => p.classList.toggle('hidden', p.dataset.tab !== a.dataset.t));
    onChange && onChange(a.dataset.t);
  });
}

// ---------- login ----------
function showLogin() { $('#app').classList.add('hidden'); $('#login').classList.remove('hidden'); }
$('#loginForm').onsubmit = async e => {
  e.preventDefault();
  const f = new FormData(e.target);
  const r = await fetch('api/login', { method: 'POST', body: JSON.stringify({ user: f.get('user'), password: f.get('password') }) });
  if (r.ok) { $('#login').classList.add('hidden'); start(); }
  else $('#loginErr').textContent = (await r.json()).error;
};

// ---------- navigation ----------
$$('nav a').forEach(a => a.onclick = () => go(a.dataset.view));
$('#menuBtn').onclick = () => $('#side').classList.toggle('open');
function go(v) {
  S.view = v; S.browse = null;
  $$('nav a').forEach(a => a.classList.toggle('active', a.dataset.view === v));
  $('#title').textContent = $(`nav a[data-view="${v}"]`).firstChild.textContent.trim();
  $('#side').classList.remove('open');
  S.settings = null;
  render();
}

$('#addBtn').onclick = () => addFolderDialog();
$('#pauseAll').onclick = async () => { await post('suspend', { suspended: !S.status.suspended }); refresh(); };
$('#approvalsBtn').onclick = () => approvalsDialog();

// ---------- refresh loop ----------
// Don't redraw the view under the user's hands: a field has focus or holds typed text.
function typing() {
  return $$('#view input, #view textarea').some(i =>
    i === document.activeElement || ((i.type === 'checkbox' || i.type === 'radio') ? i.checked !== i.defaultChecked : i.value !== i.defaultValue));
}

async function refresh() {
  try {
    const [st, fs] = await Promise.all([get('status'), get('folders')]);
    S.status = st; S.folders = fs;
    $('#up').textContent = bytes(st.upRate) + '/s';
    $('#down').textContent = bytes(st.downRate) + '/s';
    $('#devName').textContent = st.deviceName;
    $('#devId').textContent = st.device.slice(0, 20) + '…';
    $('#pauseAll').textContent = st.suspended ? 'Resume all' : 'Pause all';
    $('#approvalsBtn').classList.toggle('hidden', !st.approvals);
    $('#approvalsN').textContent = st.approvals;
    if (!$('#modal').classList.contains('hidden') && S.view === 'settings') return;
    if (S.view !== 'settings' && !typing()) render();
  } catch (e) { /* offline */ }
}

async function eventLoop() {
  for (;;) {
    try {
      const evs = await get(`events?since=${S.lastEvent}&timeout=25`);
      for (const e of evs) {
        S.lastEvent = Math.max(S.lastEvent, e.seq);
        notify(e);
      }
      if (evs.length && S.view === 'history') render();
      if (evs.some(e => e.type === 'approval-needed' || e.type.startsWith('join') || e.type.startsWith('folder'))) refresh();
    } catch (e) { await new Promise(r => setTimeout(r, 3000)); }
  }
}
let firstEvents = true;
function notify(e) {
  if (firstEvents) return;
  const msgs = {
    'remote-added': `New file ${e.path} in ${e.folderName}`, 'approval-needed': `${e.deviceName} requests access to ${e.folderName}`,
    'joined': `Joined folder ${e.folderName}`, 'conflict': `Conflict in ${e.folderName}: ${e.msg}`,
    'join-denied': `Access to ${e.folderName} was denied`
  };
  const m = msgs[e.type];
  if (!m) return;
  if (Android && Android.notify) Android.notify('Syncking', m);
  else if (window.Notification && Notification.permission === 'granted' && document.hidden) new Notification('Syncking', { body: m, icon: 'icon.svg' });
}

// ---------- views ----------
function render() {
  const v = $('#view');
  return ({ folders: viewFolders, peers: viewPeers, transfers: viewTransfers, history: viewHistory, devices: viewDevices, settings: viewSettings })[S.view](v);
}

function folderState(f) {
  if (f.pending || f.config?.pending) {
    const st = f.state;
    if (st === 'pending-approval') return '<span class="chip warn">Waiting for approval</span>';
    if (st === 'denied') return '<span class="chip bad">Access denied</span>';
    if (st === 'expired') return '<span class="chip bad">Link expired</span>';
    return '<span class="chip warn">Connecting to folder owner…</span>';
  }
  if (f.paused) return '<span class="chip">Paused</span>';
  if (f.state === 'suspended') return '<span class="chip">Suspended</span>';
  if (f.state === 'error') return `<span class="chip bad" title="${esc(f.error)}">Error</span>`;
  if (f.needFiles > 0) return `<span class="chip warn">Syncing · ${bytes(f.needBytes)} left</span>`;
  if (f.state === 'scanning') return '<span class="chip">Indexing…</span>';
  if (!f.peers || !f.peers.length) return '<span class="chip">No peers online</span>';
  return '<span class="chip ok">Up to date</span>';
}

function viewFolders(v) {
  if (S.browse) return viewBrowse(v);
  if (!S.folders.length) {
    v.innerHTML = `<div class="empty"><h2>No folders yet</h2><p>Add a folder to start syncing, or paste a link or key you received.</p>
      <button class="primary" id="e1">+ Add folder</button> <button id="e2">Enter a key or link</button></div>`;
    $('#e1').onclick = () => addFolderDialog();
    $('#e2').onclick = () => addFolderDialog('key');
    return;
  }
  v.innerHTML = '<div class="list">' + S.folders.map(f => {
    const prog = f.needBytes > 0 ? Math.max(2, Math.min(100, 100 * (1 - f.needBytes / Math.max(f.needBytes + f.bytes, 1)))) : 0;
    const icon = f.level === 'enc' ? '🔒' : f.cameraBackup || f.config.cameraBackup ? '📷' : f.level === 'ro' ? '📖' : '📁';
    const err = f.error ? `<div class="err small">${esc(f.error)}</div>` : '';
    return `<div class="row" data-id="${f.id}">
      <div class="ficon">${icon}</div>
      <div class="grow">
        <div class="name">${esc(f.name)}</div>
        <div class="sub">${esc(f.path)}</div>
        <div class="sub">${folderState(f)} <span class="chip">${levelName(f.level) || '—'}</span>
          ${f.selective ? '<span class="chip">Selective</span>' : ''}${f.sendOnly ? '<span class="chip">Send only</span>' : ''}
          ${f.modified ? `<span class="chip warn">${f.modified} changed locally</span>` : ''}
          ${f.files} file${f.files === 1 ? "" : "s"} · ${bytes(f.bytes)} · ${(f.peers || []).length} peer${(f.peers || []).length === 1 ? '' : 's'}</div>
        ${prog ? `<div class="bar"><i style="width:${prog}%"></i></div>` : ''}${err}
      </div>
      <div class="actions">
        ${f.level && f.level !== 'enc' ? '<button data-a="browse">Files</button>' : ''}
        ${f.level ? '<button data-a="share">Share</button>' : ''}
        <button data-a="more" class="icon" title="Settings">⋯</button>
      </div></div>`;
  }).join('') + '</div>';
  $$('.row', v).forEach(row => {
    const f = S.folders.find(x => x.id === row.dataset.id);
    $$('[data-a]', row).forEach(b => b.onclick = () => {
      if (b.dataset.a === 'share') shareDialog(f);
      if (b.dataset.a === 'more') folderDialog(f);
      if (b.dataset.a === 'browse') { S.browse = { id: f.id, path: '' }; render(); }
    });
  });
}

async function viewBrowse(v) {
  const b = S.browse;
  const f = S.folders.find(x => x.id === b.id);
  if (!f) { S.browse = null; return render(); }
  let items;
  try { items = await get(`folders/${f.id}/browse?path=${encodeURIComponent(b.path)}`); } catch (e) { return; }
  if (S.browse !== b) return;
  const parts = b.path ? b.path.split('/') : [];
  const crumbs = [`<a data-p="">${esc(f.name)}</a>`].concat(parts.map((p, i) => `<a data-p="${esc(parts.slice(0, i + 1).join('/'))}">${esc(p)}</a>`)).join(' / ');
  const sel = f.selective;
  v.innerHTML = `<div class="card">
    <div style="display:flex;gap:8px;align-items:center;margin-bottom:8px"><button id="back">← Back</button><div class="crumbs grow">${crumbs}</div></div>
    ${sel ? '<p class="muted small">Selective sync: ☁ files exist on other devices only. Click “Download” to sync them here, “Free up space” to make them online-only again.</p>' : ''}
    ${items.length ? '' : '<div class="empty">Empty folder</div>'}
    ${items.map(e => `<div class="fileitem" data-path="${esc(e.path)}" data-dir="${e.dir ? 1 : ''}">
      <span>${e.dir ? '📁' : e.placeholder ? '☁️' : '📄'}</span>
      <div class="grow">${e.dir ? `<a data-open>${esc(e.name)}</a>` : esc(e.name)}
        ${e.modified ? '<span class="chip warn">changed locally</span>' : ''}</div>
      <span class="muted small">${e.dir ? '' : bytes(e.size)}</span>
      ${sel ? (e.placeholder || (e.dir && !e.selected) ? '<button data-sel="1">Download</button>' : '<button data-sel="0">Free up space</button>') : ''}
      ${!e.dir && !e.placeholder ? '<button data-file>Open</button>' : ''}
    </div>`).join('')}</div>`;
  $('#back').onclick = () => { S.browse = null; render(); };
  $$('.crumbs a', v).forEach(a => a.onclick = () => { S.browse = { id: f.id, path: a.dataset.p }; render(); });
  $$('.fileitem', v).forEach(row => {
    const p = row.dataset.path;
    const open = $('[data-open]', row); if (open) open.onclick = () => { S.browse = { id: f.id, path: p }; render(); };
    const s = $('[data-sel]', row);
    if (s) s.onclick = async () => { await post(`folders/${f.id}/select`, { path: p, selected: s.dataset.sel === '1' }); toast(s.dataset.sel === '1' ? 'Downloading…' : 'Space freed'); setTimeout(render, 800); };
    const fb = $('[data-file]', row);
    if (fb) fb.onclick = async () => {
      if (Android && Android.openFile) { const r = await get(`folders/${f.id}/localpath?path=${encodeURIComponent(p)}`); Android.openFile(r.path); }
      else window.open(`api/folders/${f.id}/file?path=${encodeURIComponent(p)}&download=1`);
    };
  });
}

async function viewPeers(v) {
  const peers = await get('peers');
  if (S.view !== 'peers') return;
  if (!peers.length) { v.innerHTML = '<div class="empty"><h2>No peers connected</h2><p>Devices you share folders with appear here when online.</p></div>'; return; }
  v.innerHTML = `<table><tr><th>Device</th><th>Folders</th><th>Connection</th><th>↓</th><th>↑</th><th>Total</th></tr>` + peers.map(p => `
    <tr><td><b>${esc(p.name)}</b><div class="muted small">${esc(p.os)} · ${esc(p.device.slice(0, 12))}</div></td>
    <td>${p.folders.map(esc).join(', ')}</td>
    <td>${p.via === 'relay' ? 'Relay' : p.lan ? 'LAN' : 'Direct'}<div class="muted small">${esc(p.addr)}</div></td>
    <td>${bytes(p.rateIn)}/s</td><td>${bytes(p.rateOut)}/s</td>
    <td class="small">↓${bytes(p.bytesIn)} ↑${bytes(p.bytesOut)}</td></tr>`).join('') + '</table>';
}

async function viewTransfers(v) {
  const ts = await get('transfers');
  if (S.view !== 'transfers') return;
  if (!ts.length) { v.innerHTML = '<div class="empty"><h2>Nothing transferring</h2><p>Files being downloaded appear here.</p></div>'; return; }
  v.innerHTML = '<div class="list">' + ts.map(t => `<div class="row"><div class="ficon">⬇</div><div class="grow">
    <div class="name">${esc(t.path)}</div><div class="sub">${esc(t.folderName)} · ${bytes(t.done)} of ${bytes(t.size)}</div>
    <div class="bar"><i style="width:${t.size ? 100 * t.done / t.size : 0}%"></i></div></div></div>`).join('') + '</div>';
}

const EV_TEXT = {
  'local-added': 'Added', 'local-updated': 'Updated', 'local-deleted': 'Deleted',
  'remote-added': 'Received', 'remote-updated': 'Updated', 'remote-deleted': 'Deleted', 'restored': 'Restored',
  'conflict': 'Conflict', 'peer-connected': 'Connected', 'peer-disconnected': 'Disconnected',
  'folder-added': 'Folder added', 'folder-removed': 'Folder removed', 'approval-needed': 'Access request',
  'access-granted': 'Access granted', 'joined': 'Joined', 'join-pending': 'Waiting for approval', 'join-denied': 'Access denied',
  'join-requested': 'Join requested', 'local-modified': 'Changed locally', 'auth-failed': 'Authentication failed', 'started': 'Started',
  'folder-auto-added': 'Added from my devices', 'folder-unshared': 'Made private on another device', 'identity-removed': 'Removed from my devices', 'servers-updated': 'Servers updated'
};
async function viewHistory(v) {
  const evs = await get('events?since=0&timeout=0');
  if (S.view !== 'history') return;
  const rows = evs.filter(e => EV_TEXT[e.type]).reverse().slice(0, 500);
  if (!rows.length) { v.innerHTML = '<div class="empty"><h2>No history yet</h2></div>'; return; }
  v.innerHTML = `<table><tr><th>Time</th><th>Event</th><th>Folder</th><th>Item</th><th>Device</th></tr>` + rows.map(e => `
    <tr><td class="small">${new Date(e.time * 1000).toLocaleString()}</td><td>${EV_TEXT[e.type]}</td>
    <td>${esc(e.folderName)}</td><td>${esc(e.path || e.msg)}</td><td>${esc(e.deviceName)}</td></tr>`).join('') + '</table>';
}

async function viewDevices(v) {
  const id = await get('identity');
  if (S.view !== 'devices') return;
  if (!id.exists) {
    v.innerHTML = `<div class="card section"><h3>Create your identity</h3>
      <p class="muted">An identity links all your devices. Linked devices see every folder you have on any of them and can connect to it with one click.</p>
      <label>Your name<input id="idName" value="${esc(S.status.deviceName)}"></label>
      <button class="primary" id="mk">Create identity</button></div>
      <div class="card"><h3>Link this device to an existing identity</h3>
      <p class="muted">On a device that's already linked, open My devices → Link a device, then paste the link here.</p>
      <label>Link<input id="idLink" placeholder="syncking://link#…"></label>
      <button id="join">Link device</button> ${Android ? '<button id="scan">Scan QR</button>' : ''}</div>`;
    $('#mk').onclick = async () => { await post('identity', { name: $('#idName').value }); render(); };
    $('#join').onclick = async () => { await post('identity/join', { link: $('#idLink').value }); toast('Waiting for approval on your other device…'); render(); };
    if ($('#scan')) $('#scan').onclick = () => scanQR(t => $('#idLink').value = t);
    return;
  }
  if (id.pending) {
    v.innerHTML = `<div class="empty"><h2>Linking…</h2><p>Approve this device on your other device (Requests button).</p>
      <p class="muted">The other device must be online. Wrong or expired link? Cancel and use a new one.</p>
      <p><button id="cancelLink">Cancel</button></p></div>`;
    $('#cancelLink').onclick = async () => { await api('DELETE', 'identity'); toast('Linking cancelled'); render(); };
    return;
  }
  v.innerHTML = `<div class="section"><h3>${esc(id.name)} — devices</h3><div class="list">${id.devices.map(d => `
    <div class="row"><div class="ficon">${/android|ios/.test(d.os) ? '📱' : '💻'}</div><div class="grow"><div class="name">${esc(d.name)} ${d.this ? '<span class="chip">this device</span>' : ''}</div>
    <div class="sub">${esc(d.os)} · v${esc(d.version)} · ${d.online ? '<span class="chip ok">online</span>' : 'last seen ' + ago(d.lastSeen)}</div></div>
    ${d.this ? '' : `<div class="actions"><button class="danger" data-rmdev="${esc(d.device)}" data-name="${esc(d.name)}">Remove</button></div>`}</div>`).join('')}</div>
    <p><button class="primary" id="link">Link a device</button></p></div>
    <div class="card section"><h3>Link this device to another identity</h3>
    <p class="muted">Got a link from another device? Paste it here.${id.devices.length > 1 ? ' First leave this identity.' : ' This device then joins that identity instead of its own.'}</p>
    <label>Link<input id="idLink" placeholder="syncking://link#…"></label>
    <button id="join"${id.devices.length > 1 ? ' disabled' : ''}>Link device</button> ${Android ? '<button id="scan">Scan QR</button>' : ''}
    <button id="leave" class="danger">Leave identity</button></div>
    <div class="section"><h3>All folders across your devices</h3>
    <p class="muted small">${S.status.autoAdd === 'off' ? 'Automatic adding is off on this device (Preferences → General): connect folders here.' : 'Folders from your devices are added here automatically. To keep one off your other devices, untick “Share with my devices” in its settings.'}</p>
    <div class="list">${id.folders.map(f => `
    <div class="row"><div class="ficon">📁</div><div class="grow"><div class="name">${esc(f.name)}</div>
    <div class="sub">${levelName(f.level)} · ${f.files} file${f.files === 1 ? "" : "s"} · ${bytes(f.bytes)}</div>
    <div class="devchips">${f.on.map(d => d.device === S.status.device ? `<span class="chip">${esc(d.name)} (this device)</span>`
      : `<span class="chip">${esc(d.name)}<button class="x" title="Delete from ${esc(d.name)}" data-evict="${esc(d.device)}" data-dname="${esc(d.name)}" data-ffid="${f.fid}" data-fname="${esc(f.name)}">✕</button></span>`).join('')}
      ${f.removedFrom.map(d => `<span class="chip bad">removed from ${esc(d.name)}<button class="x" title="Let ${esc(d.name)} have it again" data-unevict="${esc(d.device)}" data-ffid="${f.fid}">Undo</button></span>`).join('')}</div></div>
    <div class="actions">${f.local ? '<span class="chip ok">synced here</span>' : f.removedHere ? '<span class="chip bad">removed from this device</span>' : `<button data-fid="${f.fid}" data-name="${esc(f.name)}">Connect</button>`}</div></div>`).join('') || '<div class="muted">No folders yet.</div>'}</div></div>`;
  $$('[data-evict]', v).forEach(b => b.onclick = async () => {
    if (!confirm(`Delete “${b.dataset.fname}” from ${b.dataset.dname}? Its copy there is deleted and that device can no longer get this folder. Your other devices keep it.`)) return;
    await post(`identity/folders/${b.dataset.ffid}/devices/${b.dataset.evict}`, {}); toast('Removed from ' + b.dataset.dname); render();
  });
  $$('[data-unevict]', v).forEach(b => b.onclick = async () => {
    await post(`identity/folders/${b.dataset.ffid}/devices/${b.dataset.unevict}`, { undo: true }); toast('It will be added back there'); render();
  });
  $('#link').onclick = async () => {
    const inv = await post('identity/link');
    linkDialog('Link a device', 'On your other device, open My devices and paste this link under “Link this device”, or just open the link there. It works once, for 24 hours. Then approve the device here (Requests). After that it gets all your folders automatically.', inv.link);
  };
  $$('[data-rmdev]', v).forEach(b => b.onclick = async () => {
    if (!confirm(`Remove “${b.dataset.name}” from your devices? Your devices stop syncing with it and it no longer gets your folders. Files already on it stay there.`)) return;
    await api('DELETE', 'identity/devices/' + b.dataset.rmdev); toast('Device removed'); render();
  });
  $('#join').onclick = async () => { await post('identity/join', { link: $('#idLink').value }); toast('Waiting for approval on your other device…'); render(); };
  if ($('#scan')) $('#scan').onclick = () => scanQR(t => $('#idLink').value = t);
  $('#leave').onclick = async () => {
    if (!confirm('Unlink this device from “' + id.name + '”? Your folders keep syncing; this device just leaves My devices.')) return;
    await api('DELETE', 'identity'); render();
  };
  $$('[data-fid]', v).forEach(b => b.onclick = () => pickPath(S.status.defaultFolderPath + sep() + b.dataset.name, async p => {
    await post('identity/folders/' + b.dataset.fid, { path: p }); toast('Folder connected'); refresh(); render();
  }));
}

function sep() { return S.status.os === 'windows' ? '\\' : '/'; }

// ---------- settings ----------
async function viewSettings(v) {
  const s = S.settings = await get('settings');
  v.innerHTML = `<div class="card"><div class="tabs"><a data-t="general" class="active">General</a><a data-t="conn">Connection</a><a data-t="bw">Bandwidth</a><a data-t="adv">Advanced</a></div>
  <div data-tab="general">
    <label>Device name<input id="deviceName" value="${esc(s.deviceName)}"></label>
    <label>Default folder location<input id="defaultFolderPath" value="${esc(s.defaultFolderPath)}"></label>
    <label>Folders from my devices<select id="autoAdd">
      <option value="all" ${s.autoAdd === 'all' ? 'selected' : ''}>Add and sync everything</option>
      <option value="ondemand" ${s.autoAdd === 'ondemand' ? 'selected' : ''}>Add, download files when opened (saves space)</option>
      <option value="off" ${s.autoAdd === 'off' ? 'selected' : ''}>Don't add automatically</option></select></label>
    <label>Keep deleted and replaced files in Archive for (days)<input id="archiveDays" type="number" min="1" value="${s.archiveDays}"></label>
    <label class="check"><input type="checkbox" id="notify" ${s.notify ? 'checked' : ''}> Show notifications</label>
    ${Android ? '<div id="andro" class="section"></div>' : ''}
    <div class="muted small">Device ID: ${esc(S.status.device)}<br>Version ${esc(S.status.version)} · ${esc(S.status.os)}</div>
  </div>
  <div data-tab="conn" class="hidden">
    <div class="card section"><h3>Syncking server</h3>
      <p class="muted small">Lets your devices find and reach each other over the internet, for example phones on mobile data. In RaidPilot, switch on <b>Syncking server</b> under Settings → Services, then paste the address it shows here. Or run <b>Syncking-Server</b> (on Unraid: Apps → Private Apps) and forward TCP ports 38380 and 38390 to it. It never sees your files. ${S.status.identity ? 'Your linked devices get this setting automatically.' : ''}</p>
      <label>Server address<div class="keybox"><input id="srvHost" placeholder="http://sync.example.com:38401/key-…, or sync.example.com"><button id="srvTest">Test</button><button class="primary" id="srvUse">Use this server</button></div></label>
      <div id="srvRes" class="small"></div></div>
    <label>Listening port (restart required)<input id="listenPort" type="number" value="${s.listenPort}"></label>
    <label class="check"><input type="checkbox" id="lan" ${s.lan ? 'checked' : ''}> Search the local network (LAN)</label>
    <label class="check"><input type="checkbox" id="useTracker" ${s.useTracker ? 'checked' : ''}> Use tracker servers</label>
    <label class="check"><input type="checkbox" id="useRelay" ${s.useRelay ? 'checked' : ''}> Use relay servers when direct connection fails</label>
    <label>Tracker servers (one per line, e.g. https://tracker.example.com)<textarea id="trackers" style="min-height:60px">${esc(s.trackers.join('\n'))}</textarea></label>
    <label>Relay servers (host:port, one per line)<textarea id="relays" style="min-height:60px">${esc(s.relays.join('\n'))}</textarea></label>
  </div>
  <div data-tab="bw" class="hidden">
    <div class="grid2"><label>Download limit (KB/s, 0 = unlimited)<input id="downloadLimit" type="number" min="0" value="${s.downloadLimit}"></label>
    <label>Upload limit (KB/s, 0 = unlimited)<input id="uploadLimit" type="number" min="0" value="${s.uploadLimit}"></label></div>
    <label class="check"><input type="checkbox" id="limitLan" ${s.limitLan ? 'checked' : ''}> Apply limits on the local network too</label>
    <h3>Schedule</h3>
    <label class="check"><input type="checkbox" id="scheduleEnabled" ${s.scheduleEnabled ? 'checked' : ''}> Use different limits at certain times</label>
    <div class="muted small">Days: comma separated 0=Sun … 6=Sat (empty = every day). Limit −1 pauses transfers.</div>
    <div class="sched muted small"><span>Days</span><span>From h</span><span>To h</span><span>↓ KB/s</span><span>↑ KB/s</span><span></span></div>
    <div id="sched"></div><button id="addRule">+ Add rule</button>
  </div>
  <div data-tab="adv" class="hidden">
    <h3>Web UI access</h3>
    <label>Listen address (restart required). Use 0.0.0.0:8888 to manage a headless server remotely — set a password first.<input id="guiAddr" value="${esc(s.guiAddr)}"></label>
    <div class="grid2"><label>Username<input id="guiUser" value="${esc(s.guiUser)}" autocomplete="off"></label>
    <label>Password<input id="guiPassword" type="password" placeholder="${s.guiUser ? '(unchanged)' : ''}" autocomplete="new-password"></label></div>
    <label>API key (X-API-Key header)<div class="keybox"><code>${esc(s.apiKey)}</code><button id="cpKey">Copy</button></div></label>
    <p><button class="danger" id="quit">Quit Syncking</button> ${S.status.passwordSet ? '<button id="logout">Sign out</button>' : ''}</p>
  </div>
  <div class="foot"><span class="err grow" id="setErr"></span><button class="primary" id="save">Save</button></div></div>`;
  tabs(v);
  if (Android && $('#andro', v)) {
    const ap = JSON.parse(Android.getPrefs());
    $('#andro', v).innerHTML = `<h3>This phone</h3>
      <label class="check"><input type="checkbox" data-ap="wifiOnly" ${ap.wifiOnly ? 'checked' : ''}> Sync only on Wi-Fi (not mobile data)</label>
      <label class="check"><input type="checkbox" data-ap="chargingOnly" ${ap.chargingOnly ? 'checked' : ''}> Sync only while charging</label>
      <label class="check"><input type="checkbox" data-ap="boot" ${ap.boot ? 'checked' : ''}> Start when the phone starts</label>
      ${ap.unrestricted ? '' : '<p><button id="unres">Allow running in background</button></p>'}
      <p><button class="danger" id="aexit">Exit Syncking</button></p>`;
    $$('[data-ap]', v).forEach(c => c.onchange = () => Android.setPref(c.dataset.ap, c.checked));
    if ($('#unres', v)) $('#unres', v).onclick = () => Android.requestUnrestricted();
    $('#aexit', v).onclick = () => Android.exit();
  }
  const sched = $('#sched', v);
  const rule = r => {
    const d = document.createElement('div'); d.className = 'sched';
    d.innerHTML = `<input data-k="days" value="${(r.days || []).join(',')}"><input data-k="fromHour" type="number" min="0" max="23" value="${r.fromHour}">
      <input data-k="toHour" type="number" min="1" max="24" value="${r.toHour}"><input data-k="down" type="number" value="${r.down}"><input data-k="up" type="number" value="${r.up}"><button class="icon">✕</button>`;
    $('button', d).onclick = () => d.remove(); sched.appendChild(d);
  };
  (s.schedule || []).forEach(rule);
  $('#addRule', v).onclick = () => rule({ days: [1, 2, 3, 4, 5], fromHour: 9, toHour: 17, down: 500, up: 100 });
  $('#cpKey', v).onclick = () => copy(s.apiKey);
  $('#quit', v).onclick = async () => { if (confirm('Stop Syncking? Syncing stops until you start it again.')) { await post('shutdown'); document.body.innerHTML = '<div class="empty"><h2>Syncking has stopped.</h2></div>'; } };
  if ($('#logout', v)) $('#logout', v).onclick = async () => { await post('logout'); location.reload(); };
  const srvCheck = async () => {
    const out = $('#srvRes', v); out.textContent = 'Testing…';
    try {
      const r = await post('server-check', { host: $('#srvHost', v).value });
      const line = (name, okv, err) => `<div>${okv ? '<span class="chip ok">OK</span>' : '<span class="chip bad">Failed</span>'} ${name}${err ? ' — ' + esc(err) : ''}</div>`;
      out.innerHTML = line(`Lookup (${esc(r.tracker)})`, r.trackerOk, r.trackerError) + line(`Relay (${esc(r.relay)})`, r.relayOk, r.relayError)
        + (r.serverVersion ? `<div class="muted">Server version ${esc(r.serverVersion)}</div>` : '');
      return r;
    } catch (e) { out.textContent = e.message; return null; }
  };
  $('#srvTest', v).onclick = srvCheck;
  $('#srvUse', v).onclick = async () => {
    const r = await srvCheck();
    if (!r) return;
    if (!(r.trackerOk && r.relayOk) && !confirm('The server did not answer on every port from this device. Use it anyway? (Fine if this device is on the same network and the address only works from outside.)')) return;
    await api('PATCH', 'settings', { trackers: [r.tracker], relays: [r.relay], useTracker: true, useRelay: true });
    toast('Server saved' + (S.status.identity ? ' and shared with your devices' : ''));
    S.settings = null; render();
  };
  $('#save', v).onclick = async () => {
    const val = id => $('#' + id, v).value, chk = id => $('#' + id, v).checked, num = id => +$('#' + id, v).value;
    const body = {
      deviceName: val('deviceName'), defaultFolderPath: val('defaultFolderPath'), archiveDays: num('archiveDays'), notify: chk('notify'), autoAdd: val('autoAdd'),
      listenPort: num('listenPort'), lan: chk('lan'), useTracker: chk('useTracker'), useRelay: chk('useRelay'),
      trackers: val('trackers').split('\n'), relays: val('relays').split('\n'),
      downloadLimit: num('downloadLimit'), uploadLimit: num('uploadLimit'), limitLan: chk('limitLan'),
      guiAddr: val('guiAddr'), guiUser: val('guiUser')
    };
    if (val('guiPassword')) body.guiPassword = val('guiPassword');
    {
      body.scheduleEnabled = chk('scheduleEnabled');
      body.schedule = $$('.sched', sched).map(d => {
        const g = k => $(`[data-k="${k}"]`, d).value;
        return { days: g('days').split(',').map(x => x.trim()).filter(x => x !== '').map(Number), fromHour: +g('fromHour'), toHour: +g('toHour'), down: +g('down'), up: +g('up') };
      });
    }
    try { await api('PATCH', 'settings', body); toast('Preferences saved'); refresh(); } catch (e) { $('#setErr', v).textContent = e.message; }
  };
}

// ---------- dialogs ----------
function scanQR(cb) {
  if (!Android || !Android.scanQR) return;
  window.onQRScanned = t => { if (t) cb(t); };
  Android.scanQR();
}

function addFolderDialog(tab = 'new') {
  modal(`<h2>Add folder</h2>
    <div class="tabs"><a data-t="new" class="${tab === 'new' ? 'active' : ''}">Standard folder</a><a data-t="key" class="${tab === 'key' ? 'active' : ''}">Enter a key or link</a>
    ${Android ? '<a data-t="camera">Camera backup</a>' : ''}</div>
    <div data-tab="new" class="${tab === 'new' ? '' : 'hidden'}">
      <p class="muted">Pick a folder on this device to share. You'll get links and keys to share it with others.</p>
      <label>Folder<div class="keybox"><input id="np" value="${esc(S.status.defaultFolderPath + sep() + 'My Folder')}"><button id="npPick">Browse…</button></div></label>
    </div>
    <div data-tab="key" class="${tab === 'key' ? '' : 'hidden'}">
      <label>Link or key<div class="keybox"><input id="kl" placeholder="syncking://link#… or W…/R…/E… key">${Android ? '<button id="scan">Scan QR</button>' : ''}</div></label>
      <div id="klInfo" class="muted small"></div>
      <label>Save to<div class="keybox"><input id="kp"><button id="kpPick">Browse…</button></div></label>
      <label class="check"><input type="checkbox" id="ksel"> Selective sync — only download files I choose</label>
    </div>
    <div data-tab="camera" class="hidden">
      <p class="muted">Back up new photos and videos from this phone. Deleting a photo on the phone keeps it on your other devices.</p>
      <label>Camera folder<input id="cp" value="/storage/emulated/0/DCIM/Camera"></label>
    </div>
    <div class="err" id="addErr"></div>
    <div class="foot"><button data-close>Cancel</button><button class="primary" id="addOk">Add</button></div>`, d => {
    let cur = tab;
    tabs(d, t => cur = t);
    $('#npPick', d).onclick = () => pickPath($('#np', d).value, p => $('#np', d).value = p, true);
    $('#kpPick', d).onclick = () => pickPath($('#kp', d).value || S.status.defaultFolderPath, p => $('#kp', d).value = p, true);
    if ($('#scan', d)) $('#scan', d).onclick = () => scanQR(t => { $('#kl', d).value = t; $('#kl', d).dispatchEvent(new Event('input')); });
    $('#kl', d).oninput = async () => {
      try {
        const info = await post('parse-link', { link: $('#kl', d).value });
        $('#klInfo', d).textContent = info.exists ? 'You already sync this folder.' : `Folder “${info.name || info.fid.slice(0, 8)}”${info.approval ? ' — the owner may need to approve you' : ''}${info.server ? '. This link also lets this device use the owner’s private server.' : ''}`;
        if (!$('#kp', d).value) $('#kp', d).value = S.status.defaultFolderPath + sep() + (info.name || 'Folder-' + info.fid.slice(0, 6));
      } catch (e) { $('#klInfo', d).textContent = ''; }
    };
    $('#addOk', d).onclick = async () => {
      try {
        if (cur === 'new') await post('folders', { path: $('#np', d).value });
        else if (cur === 'camera') await post('folders', { path: $('#cp', d).value, name: 'Camera backup', sendOnly: true, keepDeletes: true, cameraBackup: true });
        else await post('folders/link', { link: $('#kl', d).value, path: $('#kp', d).value, selective: $('#ksel', d).checked });
        closeModal(); refresh();
        if (cur === 'new') setTimeout(() => { const f = S.folders[S.folders.length - 1]; f && shareDialog(f); }, 600);
      } catch (e) { $('#addErr', d).textContent = e.message; }
    };
  });
}

async function pickPath(start, cb, allowNew) {
  let cur = start;
  const show = async path => {
    let r;
    try { r = await get('fs?path=' + encodeURIComponent(path)); }
    catch (e) { const parent = path.replace(/[\\/][^\\/]*$/, ''); if (parent && parent !== path) return show(parent); return; }
    cur = r.path;
    modal(`<h2>Choose folder</h2><div class="keybox"><input id="pp" value="${esc(cur)}"><button id="ppGo">Go</button></div>
      <div style="max-height:320px;overflow:auto;margin-top:8px"><div class="fileitem"><a id="up">⬆ ..</a></div>
      ${r.dirs.map(x => `<div class="fileitem"><span>📁</span><a class="grow" data-p="${esc(x.path)}">${esc(x.name)}</a></div>`).join('')}</div>
      <div class="foot">${allowNew ? '<button id="mk">New folder</button>' : ''}<button data-close>Cancel</button><button class="primary" id="ppOk">Select</button></div>`, d => {
      $('#up', d).onclick = () => show(r.parent);
      $$('[data-p]', d).forEach(a => a.onclick = () => show(a.dataset.p));
      $('#ppGo', d).onclick = () => show($('#pp', d).value);
      if ($('#mk', d)) $('#mk', d).onclick = async () => { const n = prompt('Folder name'); if (n) { const p = cur + r.sep + n; await post('fs/mkdir', { path: p }); show(p); } };
      $('#ppOk', d).onclick = () => { closeModal(); cb($('#pp', d).value); };
    });
  };
  show(start);
}

function qrImg(text) {
  try {
    const q = qrcode(0, 'M'); q.addData(text); q.make();
    return q.createDataURL(6, 2);
  } catch (e) { return ''; }
}

function linkDialog(title, text, link) {
  modal(`<h2>${esc(title)}</h2><p class="muted">${esc(text)}</p><div class="qr"><img src="${qrImg(link)}" alt="QR code"></div>
    <div class="keybox"><code>${esc(link)}</code><button id="cp">Copy</button></div>
    <div class="foot">${Android ? '<button id="sh">Share…</button>' : ''}<button data-close class="primary">Done</button></div>`, d => {
    $('#cp', d).onclick = () => copy(link);
    if ($('#sh', d)) $('#sh', d).onclick = () => Android.share(link);
  });
}

async function shareDialog(f) {
  const full = await get('folders/' + f.id);
  const keys = full.keys;
  const canRW = !!keys.rw, canRO = !!keys.ro;
  const priv = (await get('settings')).trackers.some(t => /:\d+\/key-\w+$/.test(t));
  modal(`<h2>Share “${esc(f.name)}”</h2>
    <div class="tabs"><a data-t="link" class="active">Link</a><a data-t="key">Key</a><a data-t="active">Active links</a></div>
    <div data-tab="link">
      <div class="grid2">
        <label>Permission<select id="lvl">${canRW ? '<option value="rw">Read & write</option>' : ''}${canRO ? '<option value="ro">Read only</option>' : ''}<option value="enc">Encrypted (storage only)</option></select></label>
        <label>Expires<select id="exp"><option value="72">in 3 days</option><option value="24">in 1 day</option><option value="168">in 7 days</option><option value="0">never</option></select></label>
        <label>Number of uses<select id="uses"><option value="1">1 use</option><option value="5">5 uses</option><option value="0">unlimited</option></select></label>
        <label class="check" style="margin-top:28px"><input type="checkbox" id="appr" checked> Require my approval</label>
      </div>
      ${priv ? '<label class="check"><input type="checkbox" id="srv"> It’s for a device of mine: let it use my private Syncking server</label>' : ''}
      <button class="primary" id="mk">Create link</button>
      <div id="out"></div>
    </div>
    <div data-tab="key" class="hidden">
      <p class="muted">Anyone with a key gets that access immediately — treat keys like passwords.</p>
      ${['rw', 'ro', 'enc'].filter(l => keys[l]).map(l => `<label>${levelName(l)}<div class="keybox"><code>${esc(keys[l])}</code><button data-k="${l}">Copy</button><button data-q="${l}">QR</button></div></label>`).join('')}
      <div class="qr" id="kqr"></div>
    </div>
    <div data-tab="active" class="hidden"><div id="links" class="muted">Loading…</div></div>
    <div class="foot"><button data-close>Close</button></div>`, d => {
    tabs(d, async t => {
      if (t !== 'active') return;
      const ls = await get(`folders/${f.id}/links`);
      $('#links', d).innerHTML = ls.length ? ls.map(l => `<div class="fileitem"><div class="grow">${levelName(l.level)} · created ${ago(l.created)}
        ${l.expires ? ' · expires ' + new Date(l.expires * 1000).toLocaleString() : ''} · ${l.usesLeft < 0 ? 'unlimited' : l.usesLeft + ' uses left'}${l.approval ? ' · approval' : ''}</div>
        <button data-copy="${esc(l.link)}">Copy</button><button class="danger" data-rev="${l.token}">Revoke</button></div>`).join('') : 'No active links.';
      $$('[data-copy]', d).forEach(b => b.onclick = () => copy(b.dataset.copy));
      $$('[data-rev]', d).forEach(b => b.onclick = async () => { await api('DELETE', 'links/' + b.dataset.rev); b.closest('.fileitem').remove(); });
    });
    $('#mk', d).onclick = async () => {
      const inv = await post(`folders/${f.id}/links`, { level: $('#lvl', d).value, expireHours: +$('#exp', d).value, maxUses: +$('#uses', d).value, approval: $('#appr', d).checked, server: !!$('#srv', d)?.checked });
      $('#out', d).innerHTML = `<div class="qr"><img src="${qrImg(inv.link)}" alt="QR"></div><div class="keybox"><code>${esc(inv.link)}</code><button id="cp">Copy</button>${Android ? '<button id="sh">Share…</button>' : ''}</div>
        <p class="muted small">The recipient opens this link in Syncking (Add folder → Enter a key or link, or scan the QR code).</p>`;
      $('#cp', d).onclick = () => copy(inv.link);
      if ($('#sh', d)) $('#sh', d).onclick = () => Android.share(inv.link);
    };
    $$('[data-k]', d).forEach(b => b.onclick = () => copy(keys[b.dataset.k]));
    $$('[data-q]', d).forEach(b => b.onclick = () => $('#kqr', d).innerHTML = `<img src="${qrImg(keys[b.dataset.q])}" alt="QR">`);
  });
}

async function folderDialog(f) {
  const full = await get('folders/' + f.id);
  const c = full.config;
  const ign = f.level && f.level !== 'enc' ? (await get(`folders/${f.id}/ignore`)).text : null;
  modal(`<h2>${esc(f.name)}</h2>
    <div class="tabs"><a data-t="gen" class="active">General</a><a data-t="peers">Peers</a>${ign !== null ? '<a data-t="ign">Ignore list</a>' : ''}<a data-t="adv">Advanced</a></div>
    <div data-tab="gen">
      <label>Name<input id="nm" value="${esc(c.name)}"></label>
      <div class="muted small">${esc(c.path)}<br>Access: ${levelName(f.level) || 'pending'} · last scan ${ago(f.lastScan)} · last sync ${ago(f.lastSync)}</div>
      ${f.error ? `<div class="err">${esc(f.error)}</div>` : ''}
      ${S.status.identity && !c.identity ? `<label class="check"><input type="checkbox" id="shareMine" ${c.private ? '' : 'checked'}> Share with my devices (they get this folder automatically)</label>
` : ''}
      <label class="check"><input type="checkbox" id="sel" ${c.selective ? 'checked' : ''}> Selective sync (files stay online-only until downloaded)</label>
      <label class="check"><input type="checkbox" id="arc" ${c.archive ? 'checked' : ''}> Keep deleted and changed files in Archive</label>
      <label>Archive retention (days)<input id="arcDays" type="number" min="1" value="${c.archiveDays}"></label>
      <p>${f.level ? '<button id="rescan">Rescan now</button>' : ''} <button id="pause">${c.paused ? 'Resume' : 'Pause'}</button>
      ${f.level === 'ro' ? `<button id="ow">Overwrite changed files${f.modified ? ` (${f.modified})` : ''}</button>` : ''}
      ${Android ? '' : '<button id="open">Open folder</button>'}</p>
    </div>
    <div data-tab="peers" class="hidden">${(full.peerInfo || []).length ? full.peerInfo.map(p => `<div class="fileitem"><div class="grow"><b>${esc(p.name)}</b> <span class="chip">${levelName(p.level)}</span>
      ${p.online ? `<span class="chip ok">online${p.via === 'relay' ? ' (relay)' : ''}</span>` : `<span class="muted small">seen ${ago(p.lastSeen)}</span>`}
      ${p.banned ? '<span class="chip bad">banned</span>' : ''}${p.downgraded ? '<span class="chip warn">changes ignored</span>' : ''}</div>
      <button data-dev="${p.device}" data-act="down">${p.downgraded ? 'Accept changes' : 'Ignore changes'}</button>
      <button data-dev="${p.device}" data-act="ban" class="danger">${p.banned ? 'Unban' : 'Ban'}</button></div>`).join('') : '<p class="muted">No peers have connected yet.</p>'}
      <p class="muted small">For a guaranteed revocation, move the files to a new folder and share it again with the people who should keep access.</p></div>
    ${ign !== null ? `<div data-tab="ign" class="hidden"><p class="muted small">Files matching these patterns are not synced. One pattern per line; * and ** wildcards, leading / anchors to the folder root, ! re-includes.</p><textarea id="ig">${esc(ign)}</textarea></div>` : ''}
    <div data-tab="adv" class="hidden">
      <label class="check"><input type="checkbox" id="lan" ${c.useLan ? 'checked' : ''}> Search LAN</label>
      <label class="check"><input type="checkbox" id="trk" ${c.useTracker ? 'checked' : ''}> Use tracker</label>
      <label class="check"><input type="checkbox" id="rly" ${c.useRelay ? 'checked' : ''}> Use relay</label>
      <label class="check"><input type="checkbox" id="so" ${c.sendOnly ? 'checked' : ''}> Send only (ignore changes made on other devices)</label>
      <label class="check"><input type="checkbox" id="kd" ${c.keepDeletes ? 'checked' : ''}> Don't delete files on other devices when I delete them here</label>
      <label>Predefined hosts (host:port, one per line)<textarea id="hosts" style="min-height:60px">${esc((c.hosts || []).join('\n'))}</textarea></label>
      <label>Rescan interval (seconds)<input id="rs" type="number" min="30" value="${c.rescanSecs}"></label>
    </div>
    <div class="err" id="fErr"></div>
    <div class="foot"><button class="danger" id="rm">Remove…</button><span style="flex:1"></span><button data-close>Cancel</button><button class="primary" id="sv">Save</button></div>`, d => {
    tabs(d);
    const act = (id, fn) => { const b = $('#' + id, d); if (b) b.onclick = fn; };
    act('rescan', async () => { await post(`folders/${f.id}/rescan`); toast('Rescanning'); });
    act('pause', async () => { await api('PATCH', 'folders/' + f.id, { paused: !c.paused }); closeModal(); refresh(); });
    act('ow', async () => { const r = await post(`folders/${f.id}/overwrite`); toast(`Restoring ${r.restored} files`); });
    act('open', () => post(`folders/${f.id}/open`).catch(() => copy(c.path)));
    $$('[data-act]', d).forEach(b => b.onclick = async () => {
      const p = full.peerInfo.find(x => x.device === b.dataset.dev);
      await post(`folders/${f.id}/peers/${p.device}`, { banned: b.dataset.act === 'ban' ? !p.banned : p.banned, downgraded: b.dataset.act === 'down' ? !p.downgraded : p.downgraded });
      closeModal(); folderDialog(f);
    });
    act('rm', () => modal(`<h2>Remove “${esc(f.name)}”?</h2><p>Syncking stops syncing this folder on this device. Other devices are not affected.${S.status.identity ? ' It won’t be added back from your devices automatically; you can connect it again under My devices.' : ''}</p>
      <label class="check"><input type="checkbox" id="df"> Also delete the files from this device</label>
      <div class="foot"><button data-close>Cancel</button><button class="danger" id="rmOk">Remove</button></div>`, d2 => {
      $('#rmOk', d2).onclick = async () => { await api('DELETE', `folders/${f.id}${$('#df', d2).checked ? '?deleteFiles=1' : ''}`); closeModal(); refresh(); };
    }));
    $('#sv', d).onclick = async () => {
      const body = {
        name: $('#nm', d).value, selective: $('#sel', d).checked, archive: $('#arc', d).checked, archiveDays: +$('#arcDays', d).value,
        useLan: $('#lan', d).checked, useTracker: $('#trk', d).checked, useRelay: $('#rly', d).checked, sendOnly: $('#so', d).checked,
        keepDeletes: $('#kd', d).checked, hosts: $('#hosts', d).value.split('\n'), rescanSecs: +$('#rs', d).value
      };
      if (ign !== null) body.ignoreList = $('#ig', d).value;
      const sm = $('#shareMine', d);
      if (sm && sm.checked === !!c.private) {
        if (!sm.checked && !confirm(`Make “${f.name}” private? It will be DELETED from your other devices. This device keeps it.`)) return;
        body.private = !sm.checked;
      }
      try { await api('PATCH', 'folders/' + f.id, body); closeModal(); refresh(); } catch (e) { $('#fErr', d).textContent = e.message; }
    };
  });
}

async function approvalsDialog() {
  const list = await get('approvals');
  modal(`<h2>Access requests</h2>${list.length ? list.map(a => `<div class="fileitem"><div class="grow"><b>${esc(a.deviceName)}</b> wants <b>${levelName(a.level)}</b> access to <b>${esc(a.folderName)}</b>
    <div class="muted small">${esc(a.device)} · ${ago(a.time)}</div></div><button class="danger" data-deny="${a.id}">Deny</button><button class="primary" data-allow="${a.id}">Approve</button></div>`).join('') : '<p class="muted">No pending requests.</p>'}
    <div class="foot"><button data-close>Close</button></div>`, d => {
    $$('[data-allow]', d).forEach(b => b.onclick = async () => { await post('approvals/' + b.dataset.allow, { allow: true }); toast('Approved'); approvalsDialog(); refresh(); });
    $$('[data-deny]', d).forEach(b => b.onclick = async () => { await post('approvals/' + b.dataset.deny, { allow: false }); approvalsDialog(); refresh(); });
  });
}

// deep links: #link=<syncking link> (used by OS URL handlers)
function handleHash() {
  const m = location.hash.match(/^#link=(.+)$/);
  if (!m) return;
  history.replaceState(null, '', location.pathname + location.search);
  const link = decodeURIComponent(m[1]);
  if (/[#&?]x=identity(&|$)/.test(link)) { openDeviceLink(link); return; }
  addFolderDialog('key');
  setTimeout(() => { const i = $('#kl'); if (i) { i.value = link; i.dispatchEvent(new Event('input')); } }, 50);
}
async function openDeviceLink(link) {
  go('devices');
  if (!confirm('Link this device to your other devices with this link?')) return;
  try { await post('identity/join', { link }); toast('Waiting for approval on your other device…'); }
  catch (e) { toast(e.message); }
  render();
}
window.synckingOpenLink = link => { location.hash = 'link=' + encodeURIComponent(link); handleHash(); };

// Pull down at the top of a page to refresh it (touch screens). Not on
// Preferences or over a dialog, where it would throw away unsaved changes.
function pullToRefresh() {
  const view = $('#view'), ind = $('#ptr'), MAX = 90, GO = 60;
  let y0 = null, dy = 0;
  const reset = () => { y0 = null; dy = 0; ind.style.height = '0'; ind.classList.remove('ready'); };
  view.addEventListener('touchstart', e => {
    const blocked = S.view === 'settings' || !$('#modal').classList.contains('hidden');
    y0 = !blocked && view.scrollTop <= 0 && e.touches.length === 1 ? e.touches[0].clientY : null;
  }, { passive: true });
  view.addEventListener('touchmove', e => {
    if (y0 === null) return;
    dy = e.touches[0].clientY - y0;
    if (dy <= 0 || view.scrollTop > 0) { reset(); return; }
    const h = Math.min(MAX, dy * 0.5);
    ind.style.height = h + 'px';
    ind.querySelector('span').style.transform = `rotate(${h * 4}deg)`;
    ind.classList.toggle('ready', h >= GO);
  }, { passive: true });
  view.addEventListener('touchend', async () => {
    if (y0 === null) return;
    const go = Math.min(MAX, dy * 0.5) >= GO;
    y0 = null;
    if (!go) { reset(); return; }
    ind.style.height = '44px'; ind.classList.add('spin');
    try { await refresh(); await render(); } finally { ind.classList.remove('spin'); reset(); }
  });
}

async function start() {
  try { await refresh(); } catch (e) { return; }
  $('#app').classList.remove('hidden');
  try { S.lastEvent = (await get('events?since=0&timeout=0')).reduce((m, e) => Math.max(m, e.seq), 0); } catch (e) {}
  setTimeout(() => firstEvents = false, 1000);
  eventLoop();
  setInterval(refresh, 2000);
  handleHash();
  pullToRefresh();
  window.addEventListener('hashchange', handleHash);
  if (!Android && window.Notification && Notification.permission === 'default') document.addEventListener('click', () => Notification.requestPermission(), { once: true });
}
start();
