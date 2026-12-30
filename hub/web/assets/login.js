'use strict';
// The hub's sign-in: approve on a signed-in device, a passkey, a QR code, or the password
// (always there). The best way that's set up shows first; the others are one click away.
// On an app's own port the hub's sign-in lives under /.s71/, out of the app's way.
const B = location.pathname.startsWith('/.s71/') ? '/.s71' : '';
// Opened for a site behind the gateway (gateway.go): signed in, the same address goes on to it.
const GATE = location.pathname === '/gate/start' ? new URLSearchParams(location.search).get('r') || '' : '';
const $ = (s) => document.querySelector(s);
const f = $('#f');
const NAMES = { device: 'Approve on a signed-in device', passkey: 'Use a passkey', qr: 'Use a QR code', password: 'Use your password' };
// Inside the RaidPilot app for Android, on a phone set up to approve (the app adds "(approve)" to its
// name then). A sign-in asked for there can be approved right there: this address makes the app show
// the phone's own prompt, which needs your fingerprint as always. The name proves nothing (any
// browser can send it), so it only changes the words and shows the prompt.
const APP = !GATE && / S71HubApp\/\S+ \(approve\)/.test(navigator.userAgent);
const askApp = (what, id) => { if (APP) location.href = `s71hub:approve?${what}=${encodeURIComponent(id)}`; };
let ways = ['password'];
let strong = ''; // the site's name, when the password isn't enough for it
let people = false; // more people than the owner sign in here
let active = null; // the sign-in request waiting now: { id, ticket, expires, stop }

function post(path, body) {
  return fetch(B + path, { method: 'POST', headers: { 'Content-Type': 'application/json', 'X-S71': '1' }, body: JSON.stringify(body || {}) })
    .then(async (r) => { const j = await r.json().catch(() => ({})); return { r, j }; });
}

function go() {
  if (GATE) return location.reload();
  const next = new URLSearchParams(location.search).get('next');
  location.replace(next && next.startsWith('/') && !/^\/[\/\\]/.test(next) ? next : '/');
}

function showErr(msg) {
  const err = $('#err');
  err.innerHTML = '';
  if (!msg) return;
  const div = document.createElement('div');
  div.className = 'err';
  div.textContent = msg;
  err.appendChild(div);
}

function needCode() {
  $('#codeRow').classList.remove('hidden');
  if (people) $('#codeText').textContent = 'Code from your authenticator app, if you use one';
}
const keepName = (n) => { if (people && n) try { localStorage.setItem('s71.user', n); } catch { /* no storage here */ } };

function stopRequest() {
  if (!active) return;
  active.stop = true;
  post('/api/login/request/cancel', { id: active.id, ticket: active.ticket }).catch(() => {});
  active = null;
}

function show(way) {
  stopRequest();
  showErr('');
  document.querySelectorAll('.way').forEach((el) => el.classList.toggle('hidden', el.dataset.way !== way));
  for (const s of ['#devStart', '#qrStart']) $(s).classList.remove('hidden');
  for (const s of ['#devWait', '#qrWait']) $(s).classList.add('hidden');
  const others = $('#others');
  others.innerHTML = '';
  for (const w of ways) {
    if (w === way) continue;
    const b = document.createElement('button');
    b.className = 'btn link sm';
    b.type = 'button';
    b.textContent = NAMES[w];
    b.onclick = () => show(w);
    others.appendChild(b);
  }
  if (way === 'password') f.querySelector('input').focus();
}

fetch(B + '/api/config' + (GATE ? '?gate=' + encodeURIComponent(GATE) : '')).then((r) => r.json()).then((c) => {
  if (c.authentik === true && location.origin === 'https://hub.s71nas.com' && location.pathname === '/login' && !/S71HubApp\//.test(navigator.userAgent)) {
    const form = document.createElement('form');
    form.action = '/auth/authentik/start';
    form.method = 'post';
    const button = document.createElement('button');
    button.className = 'btn primary wide';
    button.textContent = 'Continue with Authentik';
    form.append(button);
    if (new URLSearchParams(location.search).get('authentik') === 'failed') {
      const info = document.createElement('p');
      info.role = 'alert';
      info.textContent = 'Sign-in did not complete. Use another sign-in method below if phone approval is required.';
      form.prepend(info);
    }
    $('#box .brand').after(form);
  }
  people = !!c.people;
  if (c.totp) needCode();
  if (people) { // whose devices to ask
    $('#devWho').classList.remove('hidden');
    try { $('#devUser').value = localStorage.getItem('s71.user') || ''; } catch { /* no storage here */ }
    $('#devUser').onkeydown = (e) => { if (e.key === 'Enter') $('#devGo').click(); };
  }
  $('#ver').textContent = 'Version ' + c.version;
  if (c.person) { // a site that asks again: only the phone's own prompt will do, not another hub page
    NAMES.device = 'Approve on your phone';
    $('#devAsk').textContent = 'Approve this sign-in on your phone, with your fingerprint, face or PIN.' + (people ? ' This works only for the owner\'s phone. Everybody else: use a passkey or your password.' : '');
    $('#devGo').textContent = 'Ask my phone';
    $('#devHow').textContent = 'Approve it on your phone if it shows this number:';
  }
  if (APP) {
    NAMES.device = 'Approve on this phone';
    $('#devAsk').textContent = 'Approve this sign-in here with your fingerprint, face or PIN, or on another device that\'s signed in.';
    $('#devGo').textContent = 'Approve on this phone';
    $('#devHow').textContent = 'Approve it in the prompt. Or on another signed-in device, enter this number:';
  }
  strong = c.strong ? c.site : '';
  ways = (c.ways || ['password']).filter((w) => w !== 'passkey' || (window.PublicKeyCredential && window.isSecureContext));
  show(ways[0]);
  if (!ways.length) {
    showErr(`${strong} opens only with your phone's prompt or a passkey, and neither works in this browser yet. Set one up on the hub's own page: a passkey under Settings, your phone under Server.`);
  }
}).catch(() => show('password'));

// ---------- a request to a signed-in device (or by QR code) ----------
async function request(qr) {
  showErr('');
  const user = people && !qr ? $('#devUser').value.trim() : '';
  if (people && !qr && !user) { $('#devUser').focus(); showErr('Type your username first.'); return; }
  const { r, j } = await post('/api/login/request', { qr, gate: GATE, user });
  if (!r.ok) { showErr(j.error || 'That didn\'t work'); return; }
  keepName(user);
  active = { id: j.id, ticket: j.ticket, expires: j.expires };
  const me = active;
  const wait = qr ? '#qrWait' : '#devWait';
  $(qr ? '#qrStart' : '#devStart').classList.add('hidden');
  $(wait).classList.remove('hidden');
  if (qr) {
    $('#qrImg').innerHTML = j.qr || '';
    $('#qrCopy').onclick = (e) => { e.preventDefault(); navigator.clipboard?.writeText(j.link).then(() => { e.target.textContent = 'copied'; }); };
  } else {
    $('#devCode').textContent = j.code;
    askApp('request', j.id);
  }
  const left = $(qr ? '#qrLeft' : '#devLeft');
  const tick = async () => {
    if (me.stop) return;
    const s = Math.max(0, Math.round((me.expires - Date.now()) / 1000));
    left.textContent = s > 0 ? `Waiting for an answer: ${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')} left.` : '';
    try {
      const { j: w } = await post('/api/login/request/wait', { id: me.id, ticket: me.ticket });
      if (me.stop) return;
      if (w.state === 'approved') return go();
      if (w.state !== 'waiting') {
        active = null;
        show(qr ? 'qr' : 'device');
        return showErr(w.state === 'declined' ? 'This sign-in was turned down.' : 'Nobody answered in time. Try again, or use another way.');
      }
    } catch (_) { /* the network blinked: keep waiting */ }
    setTimeout(tick, 1500);
  };
  tick();
}
$('#devGo').onclick = () => request(false);
$('#qrGo').onclick = () => request(true);
$('#devCancel').onclick = () => show('device');
$('#qrCancel').onclick = () => show('qr');
window.addEventListener('pagehide', stopRequest);

// ---------- passkey ----------
const b64 = {
  dec: (s) => Uint8Array.from(atob(s.replace(/-/g, '+').replace(/_/g, '/') + '==='.slice((s.length + 3) % 4)), (c) => c.charCodeAt(0)).buffer,
  enc: (b) => btoa(String.fromCharCode(...new Uint8Array(b))).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, ''),
};
$('#pkGo').onclick = async () => {
  showErr('');
  const btn = $('#pkGo');
  btn.disabled = true;
  try {
    const { r, j } = await post('/api/login/passkey/begin');
    if (!r.ok) throw new Error(j.error || 'Passkeys aren\'t available');
    const pk = j.options.publicKey;
    pk.challenge = b64.dec(pk.challenge);
    (pk.allowCredentials || []).forEach((c) => { c.id = b64.dec(c.id); });
    const cred = await navigator.credentials.get({ publicKey: pk });
    const res = cred.response;
    const out = { id: cred.id, rawId: b64.enc(cred.rawId), type: cred.type, response: {
      clientDataJSON: b64.enc(res.clientDataJSON), authenticatorData: b64.enc(res.authenticatorData), signature: b64.enc(res.signature),
      userHandle: res.userHandle ? b64.enc(res.userHandle) : undefined } };
    const fin = await post('/api/login/passkey/finish', { ceremony: j.ceremony, credential: out });
    if (fin.r.status === 403 && fin.j.approval) return waitForPhone(fin.j.approval, fin.j.ticket, fin.j.expires);
    if (!fin.r.ok) throw new Error(fin.j.error || 'Sign-in failed');
    go();
  } catch (x) {
    showErr(x.name === 'NotAllowedError' ? 'The passkey wasn\'t used (cancelled or timed out).' : x.message);
  } finally { btn.disabled = false; }
};

// ---------- the password ----------
// During your away hours a sign-in waits until you approve it on your phone.
function waitForPhone(id, ticket, expires) {
  const box = $('#wait');
  $('#box').classList.add('hidden');
  box.classList.remove('hidden');
  const left = $('#waitLeft');
  let stop = false;
  askApp('prompt', id);
  $('#waitCancel').onclick = () => { stop = true; box.classList.add('hidden'); $('#box').classList.remove('hidden'); };
  const tick = async () => {
    if (stop) return;
    const mins = Math.max(0, Math.ceil((expires - Date.now()) / 60000));
    left.textContent = mins > 0 ? 'Waiting up to ' + mins + ' more minute' + (mins === 1 ? '' : 's') + '.' : '';
    try {
      const { j } = await post('/api/login/wait', { id, ticket });
      if (j.state === 'approved') return go();
      if (j.state !== 'waiting') {
        box.classList.add('hidden');
        $('#box').classList.remove('hidden');
        return showErr(j.state === 'refused' ? 'This sign-in was turned down on your phone, or nobody answered in time.' : 'This sign-in ran out. Sign in again.');
      }
    } catch (_) { /* the network blinked: keep waiting */ }
    setTimeout(tick, 2000);
  };
  tick();
}

f.onsubmit = async (e) => {
  e.preventDefault();
  const d = Object.fromEntries(new FormData(f));
  showErr('');
  const btn = f.querySelector('button');
  btn.disabled = true;
  try {
    const { r, j } = await post('/api/login', d);
    if (r.status === 403 && j.approval) return waitForPhone(j.approval, j.ticket, j.expires);
    if (j.needCode && $('#codeRow').classList.contains('hidden')) {
      needCode();
      f.elements.code.focus();
    }
    if (!r.ok) throw new Error(j.error || 'Sign-in failed');
    keepName(d.user);
    go();
  } catch (x) {
    showErr(x.message);
  } finally { btn.disabled = false; }
};
