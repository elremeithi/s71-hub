'use strict';
// The RaidPilot app's pop-up by the tray: sign-in, clipboard sync, history and settings.
const hashArgs = new URLSearchParams(location.hash.slice(1));
const key = hashArgs.get('k') || '';
let tab = hashArgs.get('tab') === 'settings' ? 'settings' : 'history';
let banner = window.s71First && (window.s71First.Title || window.s71First.Code) ? window.s71First : null; // what the pop-up was opened for (a code, a notice), shown at the top
let localPath = "", remotePath = "";
let search = '';
window.addEventListener('hashchange', () => { const t = new URLSearchParams(location.hash.slice(1)).get('tab'); if (t) { tab = t === 'settings' ? 'settings' : 'history'; draw(); } });
const day = (t) => { const d = new Date(t), n = new Date(); const y = new Date(n); y.setDate(n.getDate() - 1);
  return d.toDateString() === n.toDateString() ? 'Today' : d.toDateString() === y.toDateString() ? 'Yesterday' : d.toLocaleDateString(undefined, { weekday: 'long', day: 'numeric', month: 'long' }); };
const clock = (t) => new Date(t).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' });
const $ = (s) => document.querySelector(s);
const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const ago = (t) => { const s = (Date.now() - new Date(t)) / 1000; return s < 60 ? 'just now' : s < 3600 ? Math.floor(s / 60) + ' min ago' : Math.floor(s / 3600) + ' h ago'; };
async function api(method, path, body) {
  const r = await fetch(path, { method, headers: { 'X-Key': key, 'Content-Type': 'application/json' }, body: body ? JSON.stringify(body) : undefined });
  const out = await r.json().catch(() => ({}));
  if (!r.ok) { const e = new Error(out.error || 'Something went wrong'); e.needCode = out.needCode; throw e; }
  return out;
}
function toast(msg, kind = '') { const d = document.createElement('div'); d.className = kind; d.textContent = msg; $('#toast').appendChild(d); setTimeout(() => d.remove(), 3500); }

// The app opens the pop-up with what it's for: a note (a code, a notice), or nothing for a click
// on the tray icon. Esc closes it.
window.s71Open = (note) => {
  if (note && note.Signin) { openedFor = note.Signin; refresh(); return; } // shown above everything else (asks)
  openedFor = ''; banner = note && (note.Title || note.Code) ? note : null; tab = 'history'; search = '';
  refresh(true).then(() => { $('#main').scrollTop = 0; });
};
// New browsers asking to sign in to the hub. The app can turn one down; approving takes the
// number on the new screen, on the hub's own page or in the phone's prompt.
let openedFor = window.s71First?.Signin || ''; // the request the pop-up opened for by itself, until it's touched
let asksShown = '';
for (const ev of ['pointerdown', 'keydown']) document.addEventListener(ev, () => { openedFor = ''; }, true);
function drawAsks() {
  const list = st.signedIn ? st.signins || [] : [];
  const now = JSON.stringify(list);
  if (now === asksShown) return;
  asksShown = now;
  $('#asks').innerHTML = list.map((q) => `<div class="note ask" role="alertdialog" aria-label="Sign-in request"><div class="badge">Sign-in request</div>
    <b>Someone wants to sign in${q.site ? ' to open ' + esc(q.site) : ' to your hub'}</b>
    <div class="muted small">${esc(q.device)} · ${esc(q.ip)}${q.where ? ' (' + esc(q.where) + ')' : ''}</div>
    <div class="m">Not you? Turn it down. If it's you, approve it on your phone, or on a page of the hub with the number the new screen shows.</div>
    <div class="row"><button class="btn primary" data-no="${esc(q.id)}">Turn down</button><button class="btn" data-hub="1">Open the hub</button></div></div>`).join('');
  document.querySelectorAll('[data-no]').forEach((b) => { b.onclick = async () => {
    b.disabled = true;
    try { toast((await api('POST', '/api/signin-decline', { id: b.dataset.no })).result || 'Turned down'); } catch (e) { toast(e.message, 'bad'); b.disabled = false; }
    refresh();
  }; });
  document.querySelectorAll('[data-hub]').forEach((b) => { b.onclick = () => api('POST', '/api/signin-open').catch((e) => toast(e.message, 'bad')); });
  // Answered somewhere else, and nobody touched the pop-up that opened for it: it closes again.
  if (openedFor && !list.some((q) => q.id === openedFor)) { openedFor = ''; if (!list.length) api('POST', '/api/hide').catch(() => {}); }
}
document.addEventListener('keydown', (e) => { if (e.key === 'Escape' && !document.querySelector('#f')) api('POST', '/api/hide').catch(() => {}); });
function bannerView() {
  const n = banner;
  if (!n) return '';
  if (n.Code) return `<div class="note code"><div class="badge">One-time code${n.Copied ? ' · copied' : ''}</div>
    <div class="big">${esc(spaced(n.Code))}</div><div class="m">From ${esc(n.From || 'another device')}${n.Copied ? ' · on the clipboard, ready to paste' : ''}</div>
    <div class="row"><button class="btn primary" data-copy="${esc(n.CopyID)}">${n.Copied ? 'Copy again' : 'Copy code'}</button><div style="flex:1"></div><button class="btn link" id="nb">Dismiss</button></div></div>`;
  return `<div class="note"><b>${esc(n.Title)}</b>${n.Body ? `<div class="muted small">${esc(n.Body)}</div>` : ''}
    <div class="row">${n.CopyID ? `<button class="btn primary" data-copy="${esc(n.CopyID)}">${esc(n.CopyLabel || 'Copy')}</button>` : ''}<div style="flex:1"></div><button class="btn link" id="nb">Dismiss</button></div></div>`;
}
const spaced = (c) => c.length === 6 ? c.slice(0, 3) + ' ' + c.slice(3) : c.length === 8 ? c.slice(0, 4) + ' ' + c.slice(4) : c;

let st = null, needCode = false, busy = false, form = {}, typed = '';

function draw() {
  const pill = $('#status');
  if (!st.signedIn) { localPath = remotePath = ''; pill.className = 'pill'; pill.textContent = 'Not signed in'; return drawSignIn(); }
  pill.className = 'pill ' + (st.connected ? 'ok' : 'warn');
  pill.textContent = st.connected ? 'Connected' : 'Connecting…';
  const s = st.settings;
  const at = document.activeElement, focus = at?.id, caret = at?.selectionStart;
  const warn = `${st.hubOff ? '<div class="card" style="border:1px solid #fce10055">Clipboard sync is turned off on the hub (Clipboard page → Rules).</div>' : ''}
    ${!st.connected && st.error ? `<div class="card" style="border:1px solid #ff99a455">${esc(st.error)}. Trying again by itself.</div>` : ''}`;
  const tabs = `<nav class="tabs"><button data-tab="history" class="${tab === 'history' ? 'on' : ''}">History</button><button data-tab="folders" class="${tab === 'folders' ? 'on' : ''}">Folders</button><button data-tab="settings" class="${tab === 'settings' ? 'on' : ''}">Settings</button></nav>`;
  $('#main').innerHTML = (tab === 'history' ? bannerView() : '') + warn + tabs + (tab === 'history' ? historyView(s) : tab === 'folders' ? foldersView() : settingsView(s));
  if ($('#nb')) $('#nb').onclick = () => { banner = null; draw(); };
  if (focus && $('#' + focus)) { $('#' + focus).focus(); if (caret != null) $('#' + focus).setSelectionRange(caret, at.selectionEnd); }
  document.querySelectorAll('[data-tab]').forEach((b) => { b.onclick = () => { tab = b.dataset.tab; draw(); }; });
  if (tab === 'history') wireHistory(); else if (tab === 'folders') wireFolders(); else wireSettings();
}

function historyView(s) {
  const q = search.trim().toLowerCase();
  const items = (st.items || []).filter((it) => !q || (it.text + ' ' + it.from).toLowerCase().includes(q));
  let last = '', rows = '';
  for (const it of items) {
    const d = day(it.at);
    if (d !== last) { rows += `<h3>${esc(d)}</h3>`; last = d; }
    const otp = it.kind === 'otp', img = it.kind === 'image';
    const src = img ? `/api/image/${encodeURIComponent(it.id)}?k=${encodeURIComponent(key)}` : '';
    rows += `<div class="item ${otp ? 'otp' : ''} ${img ? 'image' : ''}"><div class="body">${otp ? `<div class="badge">One-time code</div><div class="code">${esc(it.code)}</div>` : ''}
      ${img ? `<img class="thumb" src="${src}" alt="${esc(it.text)}" loading="lazy">` : ''}
      <div class="t ${otp || img ? 'small muted' : ''}">${esc(it.text)}${img ? ' · kept until ' + clock(it.expires) + (day(it.expires) !== 'Today' ? ', ' + esc(day(it.expires)) : '') : ''}</div>
      <div class="m">${it.fromId && it.fromId === st.you ? 'Sent from this PC' : 'From ' + esc(it.from)} · ${clock(it.at)}</div></div>
      <div class="acts"><button class="btn ${otp ? 'primary' : ''}" data-copy="${esc(it.id)}">Copy${otp ? ' code' : img ? ' picture' : ''}</button>
      ${img ? `<a class="btn" href="${src}&download=1" download>Save</a>` : ''}</div></div>`;
  }
  return `<p class="muted small">Signed in to <b>${esc(st.server)}</b> as ${esc(st.user)}, as <b>${esc(st.device)}</b>.
      ${st.connected ? (st.others.length ? 'Also connected: ' + st.others.map(esc).join(', ') + '.' : 'No other device is connected right now.') : ''}</p>
    <div class="card"><textarea class="inp" id="text" rows="2" placeholder="Type text to send to your other devices">${esc(typed)}</textarea>
      <div class="row"><span class="dim small">Copying anything on this PC sends it too${s.noSend ? ' (turned off in Settings)' : ''}.</span><div style="flex:1"></div><button class="btn primary" id="send">Send</button></div></div>
    <div class="row"><input class="inp" id="search" type="search" placeholder="Search the history" value="${esc(search)}" style="flex:1">
      ${st.items.length && !s.noHistory ? '<button class="btn link" id="clearHist">Clear history</button>' : ''}</div>
    ${rows || (q ? '<p class="dim">Nothing matches.</p>' : '<p class="dim">Nothing yet. Copy something here or on another device.</p>')}
    <p class="dim small">${s.noHistory ? 'History on this PC is off: only what the hub still holds is shown.' : 'Kept on this PC for 30 days, sealed for your Windows user. Codes and pictures leave when they expire on the hub.'}</p>`;
}

function foldersView() {
  const f = st.folders;
  if (!f.linked) return '<div class="card"><b>Connect folders</b><p>Sign out under Settings, then sign in to RaidPilot with Folder sync selected. Your clipboard-only sign-in cannot read your files.</p></div>';
  return `<h2>Folder sync</h2>
    <p class="muted">Both directions every five minutes. Deleted files return from the other side. Conflicting edits keep both copies. Names starting with a dot are skipped.</p>
    ${(f.pairs || []).map((p,i) => `<div class="card pair"><b>${esc(p.Remote)}</b><div class="muted">${esc(p.Local)}</div><button class="btn link" data-remove="${i}">Stop syncing</button></div>`).join('')}
    <div class="row"><button class="btn" id="runSync" ${f.pairs?.length ? '' : 'disabled'}>Sync now</button><span class="small muted" id="syncInfo">${esc(f.status)}</span></div>
    <h2>Add a pair</h2>
    <form id="pair" class="card">
      <label class="f" for="localPath">Existing NTFS folder on this PC</label>
      <input class="inp" id="localPath" required placeholder="C:\Users\Abdulla\Documents\Receipts" value="${esc(localPath)}">
      <label class="f" for="remotePath">Folder in RaidPilot</label>
      <input class="inp" id="remotePath" required placeholder="Documents/Receipts" value="${esc(remotePath)}">
      <p class="small muted">Use a dedicated data folder. Files in both folders and their subfolders will be shared.</p>
      <button class="btn primary">Start sync</button>
    </form>`;
}

function wireFolders() {
  if (!$('#pair')) return;
  const change = async (action, index) => {
    try {
      await api('POST','/api/folders',{action,index,local:localPath,remote:remotePath});
      if (action === 'add') localPath = remotePath = '';
      await refresh(true);
    } catch (e) { toast(e.message, 'bad'); }
  };
  $('#runSync').onclick = () => change('sync');
  $('#localPath').oninput = e => localPath = e.target.value;
  $('#remotePath').oninput = e => remotePath = e.target.value;
  $('#pair').onsubmit = e => {
    e.preventDefault();
    if (confirm(`Sync both ways?\n${localPath}\n↔ ${remotePath}`)) change('add');
  };
  document.querySelectorAll('[data-remove]').forEach(b => {
    b.onclick = () => { if (confirm('Stop this pair? All files will stay in place.')) change('remove', Number(b.dataset.remove)); };
  });
}

function settingsView(s) {
  return `<h2>This PC</h2>
    ${[['noSend', true, 'Send what I copy', 'Text and pictures (PrintScreen, Snipping Tool, “Copy image”) copied in any program go to your other devices. Copied files are not sent, and nothing copied from a password manager is.'],
       ['noReceive', true, 'Receive from my other devices', 'Text and pictures copied on your phone or another PC go on this PC\'s clipboard, ready to paste.'],
       ['noCodePopup', true, 'Open for one-time codes', 'A code from your phone is copied at once, ready to paste, and this pop-up opens with it. Off: codes are still copied, quietly.'],
       ['popText', false, 'Open for text', 'Off: text goes on the clipboard and in the history quietly.'],
       ['popImages', false, 'Open for pictures', 'Off: pictures go on the clipboard and in the history quietly.'],
       ['noHistory', true, 'Keep a history on this PC', 'Everything synced, for 30 days. Click the tray icon to see it.'],
       ['noSigninPopup', true, 'Open for sign-in requests', 'When a new browser asks to sign in to your hub, so you can turn it down if it isn\'t you. Off: it still shows here when you open the pop-up.'],
       ['autostart', false, 'Start with Windows', 'Starts in the tray when you sign in to Windows.']].map(([k, inv, t, d]) =>
      `<div class="setting"><div class="txt">${t}<span>${d}</span></div><input type="checkbox" class="switch" data-set="${k}" data-inv="${inv}" ${(inv ? !s[k] : s[k]) ? 'checked' : ''} aria-label="${t}"></div>`).join('')}
    <div class="row"><span class="dim small" style="flex:1">Open the pop-up for codes, text and pictures</span><button class="btn" data-pops="1">Show all</button><button class="btn" data-pops="0">Hide all</button></div>
    <div class="row"><button class="btn" id="openHub">Open the Clipboard page on the hub</button><div style="flex:1"></div><button class="btn link" id="signout">Sign out</button></div>
    <p class="dim small">RaidPilot for Windows ${esc(st.version)}. More hub services will join this app later.</p>`;
}

function wireHistory() {
  $('#search').oninput = (e) => { search = e.target.value; const p = e.target.selectionStart; draw(); $('#search').focus(); $('#search').setSelectionRange(p, p); };
  if ($('#clearHist')) $('#clearHist').onclick = async () => { if (confirm('Clear the history on this PC? Your other devices keep theirs.')) { st = await api('POST', '/api/history/clear'); draw(); } };
  $('#text').oninput = (e) => { typed = e.target.value; };
  $('#text').onkeydown = (e) => { if (e.key === 'Enter' && e.ctrlKey) $('#send').click(); };
  $('#send').onclick = async () => {
    if (!typed.trim()) return;
    try { const out = await api('POST', '/api/send', { text: typed }); if (out.skipped && out.skipped !== 'already sent') toast('Not sent: ' + out.skipped, 'bad'); else { typed = ''; toast('Sent'); } refresh(); } catch (e) { toast(e.message, 'bad'); }
  };
  document.querySelectorAll('[data-copy]').forEach((b) => { b.onclick = async () => { try { b.disabled = true; await api('POST', '/api/copy', { id: b.dataset.copy }); toast('Copied'); } catch (e) { toast(e.message, 'bad'); } finally { b.disabled = false; } }; });
}

function wireSettings() {
  document.querySelectorAll('[data-set]').forEach((b) => { b.onchange = async () => {
    const next = { ...st.settings, [b.dataset.set]: b.dataset.inv === 'true' ? !b.checked : b.checked };
    try { st = await api('PUT', '/api/settings', next); draw(); } catch (e) { toast(e.message, 'bad'); b.checked = !b.checked; }
  }; });
  document.querySelectorAll('[data-pops]').forEach((b) => { b.onclick = async () => {
    const on = b.dataset.pops === '1';
    try { st = await api('PUT', '/api/settings', { ...st.settings, noCodePopup: !on, popText: on, popImages: on }); draw(); } catch (e) { toast(e.message, 'bad'); }
  }; });
  $('#openHub').onclick = () => api('POST', '/api/open-hub');
  $('#signout').onclick = async () => { if (confirm('Sign this PC out of the hub? Clipboard and folder sync stop. If this PC is offline, revoke it in RaidPilot Settings too.')) { await api('POST', '/api/signout'); refresh(); } };
}

function drawSignIn() {
  if (busy) return;
  $('#main').innerHTML = `
    <h2>Sign in to RaidPilot</h2>
    <p class="muted">Use your RaidPilot account for one-time codes, clipboard history and optional folder sync.</p>
    <form class="card" id="f">
      <label class="f" for="server">Hub address</label><input class="inp" id="server" placeholder="hub.s71nas.com" value="${esc(form.server ?? (st.server || 'https://hub.s71nas.com'))}" autocomplete="url" required>
      <label class="f" for="user">User</label><input class="inp" id="user" value="${esc(form.user ?? st.user)}" autocomplete="username" required>
      <label class="f" for="password">Password</label><input class="inp" id="password" type="password" autocomplete="current-password" required>
      ${needCode ? '<label class="f" for="code">Code from your authenticator app</label><input class="inp" id="code" inputmode="numeric" maxlength="6" autocomplete="one-time-code" required>' : ''}
      <label class="f" for="device">Show this PC as</label><input class="inp" id="device" value="${esc(form.device ?? st.device)}">
      <label class="row"><input type="checkbox" id="folders" ${form.folders ? 'checked' : ''}> Enable folder sync (read and write)</label>
      <p class="small muted">Uses one RaidPilot sign-in over HTTPS. No files move until you choose folders.</p>
      <div class="row"><button class="btn primary" id="go">Sign in</button></div>
      <div class="err" id="err"></div>
    </form>`;
  const f = $('#f');
  $('#folders').onchange = e => form.folders = e.target.checked;
  ['server', 'user', 'device'].forEach((k) => { $('#' + k).oninput = (e) => { form[k] = e.target.value; }; });
  (needCode ? $('#code') : $('#server').value ? $('#password') : $('#server')).focus();
  f.onsubmit = async (e) => {
    e.preventDefault(); busy = true; $('#go').disabled = true; $('#go').textContent = 'Signing in…'; $('#err').textContent = '';
    try {
      await api('POST', '/api/signin', { server: $('#server').value, user: $('#user').value, password: $('#password').value, code: needCode ? $('#code').value : '', device: $('#device').value, folders: $('#folders').checked });
      needCode = false; form = {}; busy = false; refresh();
    } catch (er) {
      busy = false;
      if (er.needCode && !needCode) { const pw = $('#password').value; needCode = true; drawSignIn(); $('#password').value = pw; return; }
      $('#go').disabled = false; $('#go').textContent = 'Sign in'; $('#err').textContent = er.message;
    }
  };
}

async function refresh(all) {
  try { st = await api('GET', '/api/state'); } catch { return; }
  drawAsks();
  const editing = !all && document.activeElement && document.activeElement.matches('input:not([type=checkbox]),textarea');
  if (!st.signedIn && $('#f')) { $('#status').textContent = 'Not signed in'; return; } // don't wipe the form being typed
  if (editing && st.signedIn && ($('#text') || $('#search') || $('#pair'))) { // keep typing; only the status pill changes
    $('#status').className = 'pill ' + (st.connected ? 'ok' : 'warn'); $('#status').textContent = st.connected ? 'Connected' : 'Connecting…'; return;
  }
  draw();
}
refresh();
setInterval(() => refresh(), 2000);
