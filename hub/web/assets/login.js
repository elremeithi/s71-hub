'use strict';
// On an app's own port the hub's sign-in lives under /.s71/, out of the app's way.
const B = location.pathname.startsWith('/.s71/') ? '/.s71' : '';
const f = document.getElementById('f');
fetch(B + '/api/config').then((r) => r.json()).then((c) => {
  if (c.totp) document.getElementById('codeRow').classList.remove('hidden');
  document.getElementById('ver').textContent = 'Version ' + c.version;
}).catch(() => {});

function go() {
  const next = new URLSearchParams(location.search).get('next');
  location.replace(next && next.startsWith('/') && !next.startsWith('//') ? next : '/');
}

function showErr(msg) {
  const err = document.getElementById('err');
  err.innerHTML = '';
  const div = document.createElement('div');
  div.className = 'err';
  div.textContent = msg;
  err.appendChild(div);
}

// During your away hours a sign-in waits until you approve it on your phone.
function waitForPhone(id, ticket, expires) {
  const box = document.getElementById('wait');
  f.classList.add('hidden');
  box.classList.remove('hidden');
  const left = document.getElementById('waitLeft');
  let stop = false;
  document.getElementById('waitCancel').onclick = () => { stop = true; box.classList.add('hidden'); f.classList.remove('hidden'); };
  const tick = async () => {
    if (stop) return;
    const mins = Math.max(0, Math.ceil((expires - Date.now()) / 60000));
    left.textContent = mins > 0 ? 'Waiting up to ' + mins + ' more minute' + (mins === 1 ? '' : 's') + '.' : '';
    try {
      const r = await fetch(B + '/api/login/wait', { method: 'POST', headers: { 'Content-Type': 'application/json', 'X-S71': '1' }, body: JSON.stringify({ id, ticket }) });
      const j = await r.json();
      if (j.state === 'approved') return go();
      if (j.state !== 'waiting') {
        box.classList.add('hidden');
        f.classList.remove('hidden');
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
  document.getElementById('err').innerHTML = '';
  const btn = f.querySelector('button');
  btn.disabled = true;
  try {
    const r = await fetch(B + '/api/login', { method: 'POST', headers: { 'Content-Type': 'application/json', 'X-S71': '1' }, body: JSON.stringify(d) });
    const j = await r.json().catch(() => ({}));
    if (r.status === 403 && j.approval) return waitForPhone(j.approval, j.ticket, j.expires);
    if (!r.ok) throw new Error(j.error || 'Sign-in failed');
    go();
  } catch (x) {
    showErr(x.message);
  } finally { btn.disabled = false; }
};
