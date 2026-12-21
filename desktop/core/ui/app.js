'use strict';
// The S71 Hub app's window: sign-in, clipboard sync status and settings.
const key = new URLSearchParams(location.hash.slice(1)).get('k') || '';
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

let st = null, needCode = false, busy = false, form = {}, typed = '';

function draw() {
  const pill = $('#status');
  if (!st.signedIn) { pill.className = 'pill'; pill.textContent = 'Not signed in'; return drawSignIn(); }
  pill.className = 'pill ' + (st.connected ? 'ok' : 'warn');
  pill.textContent = st.connected ? 'Connected' : 'Connecting…';
  const s = st.settings;
  const focus = document.activeElement?.id;
  $('#main').innerHTML = `
    ${st.hubOff ? '<div class="card" style="border:1px solid #fce10055">Clipboard sync is turned off on the hub (Clipboard page → Rules).</div>' : ''}
    ${!st.connected && st.error ? `<div class="card" style="border:1px solid #ff99a455">${esc(st.error)}. Trying again by itself.</div>` : ''}
    <p class="muted">Signed in to <b>${esc(st.server)}</b> as ${esc(st.user)}, as <b>${esc(st.device)}</b>.
      ${st.connected ? (st.others.length ? 'Also connected: ' + st.others.map(esc).join(', ') + '.' : 'No other device is connected right now.') : ''}</p>
    <div class="card"><textarea class="inp" id="text" rows="2" placeholder="Type text to send to your other devices">${esc(typed)}</textarea>
      <div class="row"><span class="dim small">Copying anything on this PC sends it too${s.noSend ? ' (turned off below)' : ''}.</span><div style="flex:1"></div><button class="btn primary" id="send">Send</button></div></div>
    <h2>Recent</h2>
    ${st.items.length ? st.items.map((it) => `<div class="item"><div class="body">${it.kind === 'otp' ? `<div class="code">${esc(it.code)}</div>` : ''}<div class="t ${it.kind === 'otp' ? 'small muted' : ''}">${esc(it.text)}</div>
      <div class="m">${esc(it.from)} · ${ago(it.at)}</div></div><button class="btn ${it.kind === 'otp' ? 'primary' : ''}" data-copy="${esc(it.id)}">Copy${it.kind === 'otp' ? ' code' : ''}</button></div>`).join('')
      : '<p class="dim">Nothing yet. Copy something here or on another device.</p>'}
    <h2>This PC</h2>
    ${[['noSend', true, 'Send what I copy', 'Text copied in any program goes to your other devices. Text copied from password managers is never sent.'],
       ['noReceive', true, 'Receive from my other devices', 'Text copied on your phone or another PC goes on this PC\'s clipboard, ready to paste.'],
       ['autoCopyCodes', false, 'Copy one-time codes straight away', 'Off: codes pop up with a Copy button.'],
       ['notifyText', false, 'Notify for everything', 'Off: only codes pop up.'],
       ['autostart', false, 'Start with Windows', 'Starts in the tray when you sign in to Windows.']].map(([k, inv, t, d]) =>
      `<div class="setting"><div class="txt">${t}<span>${d}</span></div><input type="checkbox" class="switch" data-set="${k}" data-inv="${inv}" ${(inv ? !s[k] : s[k]) ? 'checked' : ''} aria-label="${t}"></div>`).join('')}
    <div class="row"><button class="btn" id="openHub">Open the Clipboard page on the hub</button><div style="flex:1"></div><button class="btn link" id="signout">Sign out</button></div>
    <p class="dim small">S71 Hub for Windows ${esc(st.version)}. More hub services will join this app later.</p>`;
  if (focus && $('#' + focus)) $('#' + focus).focus();
  $('#text').oninput = (e) => { typed = e.target.value; };
  $('#text').onkeydown = (e) => { if (e.key === 'Enter' && e.ctrlKey) $('#send').click(); };
  $('#send').onclick = async () => {
    if (!typed.trim()) return;
    try { const out = await api('POST', '/api/send', { text: typed }); if (out.skipped && out.skipped !== 'already sent') toast('Not sent: ' + out.skipped, 'bad'); else { typed = ''; toast('Sent'); } refresh(); } catch (e) { toast(e.message, 'bad'); }
  };
  document.querySelectorAll('[data-copy]').forEach((b) => { b.onclick = async () => { try { await api('POST', '/api/copy', { id: b.dataset.copy }); toast('Copied'); } catch (e) { toast(e.message, 'bad'); } }; });
  document.querySelectorAll('[data-set]').forEach((b) => { b.onchange = async () => {
    const next = { ...st.settings, [b.dataset.set]: b.dataset.inv === 'true' ? !b.checked : b.checked };
    try { st = await api('PUT', '/api/settings', next); draw(); } catch (e) { toast(e.message, 'bad'); b.checked = !b.checked; }
  }; });
  $('#openHub').onclick = () => api('POST', '/api/open-hub');
  $('#signout').onclick = async () => { if (confirm('Sign this PC out of the hub? Clipboard sync stops until you sign in again.')) { await api('POST', '/api/signout'); refresh(); } };
}

function drawSignIn() {
  if (busy) return;
  $('#main').innerHTML = `
    <h2>Sign in to your hub</h2>
    <p class="muted">Use the address you open the hub at, and your hub user. This PC gets its own sign-in, which you can sign out any time under Settings in the hub.</p>
    <form class="card" id="f">
      <label class="f" for="server">Hub address</label><input class="inp" id="server" placeholder="hub.example.com" value="${esc(form.server ?? st.server)}" autocomplete="url" required>
      <label class="f" for="user">User</label><input class="inp" id="user" value="${esc(form.user ?? st.user)}" autocomplete="username" required>
      <label class="f" for="password">Password</label><input class="inp" id="password" type="password" autocomplete="current-password" required>
      ${needCode ? '<label class="f" for="code">Code from your authenticator app</label><input class="inp" id="code" inputmode="numeric" maxlength="6" autocomplete="one-time-code" required>' : ''}
      <label class="f" for="device">Show this PC as</label><input class="inp" id="device" value="${esc(form.device ?? st.device)}">
      <div class="row"><button class="btn primary" id="go">Sign in</button></div>
      <div class="err" id="err"></div>
    </form>`;
  const f = $('#f');
  ['server', 'user', 'device'].forEach((k) => { $('#' + k).oninput = (e) => { form[k] = e.target.value; }; });
  (needCode ? $('#code') : $('#server').value ? $('#password') : $('#server')).focus();
  f.onsubmit = async (e) => {
    e.preventDefault(); busy = true; $('#go').disabled = true; $('#go').textContent = 'Signing in…'; $('#err').textContent = '';
    try {
      await api('POST', '/api/signin', { server: $('#server').value, user: $('#user').value, password: $('#password').value, code: needCode ? $('#code').value : '', device: $('#device').value });
      needCode = false; form = {}; busy = false; refresh();
    } catch (er) {
      busy = false;
      if (er.needCode && !needCode) { const pw = $('#password').value; needCode = true; drawSignIn(); $('#password').value = pw; return; }
      $('#go').disabled = false; $('#go').textContent = 'Sign in'; $('#err').textContent = er.message;
    }
  };
}

async function refresh() {
  try { st = await api('GET', '/api/state'); } catch { return; }
  const editing = document.activeElement && document.activeElement.matches('input:not([type=checkbox]),textarea');
  if (!st.signedIn && $('#f')) { $('#status').textContent = 'Not signed in'; return; } // don't wipe the form being typed
  if (editing && st.signedIn && $('#text')) { // keep typing; only the status pill changes
    $('#status').className = 'pill ' + (st.connected ? 'ok' : 'warn'); $('#status').textContent = st.connected ? 'Connected' : 'Connecting…'; return;
  }
  draw();
}
refresh();
setInterval(refresh, 2000);
