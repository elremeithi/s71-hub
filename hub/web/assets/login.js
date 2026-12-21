'use strict';
const f = document.getElementById('f');
fetch('/api/config').then((r) => r.json()).then((c) => {
  if (c.totp) document.getElementById('codeRow').classList.remove('hidden');
  document.getElementById('ver').textContent = 'Version ' + c.version;
}).catch(() => {});
f.onsubmit = async (e) => {
  e.preventDefault();
  const d = Object.fromEntries(new FormData(f));
  const err = document.getElementById('err');
  err.innerHTML = '';
  const btn = f.querySelector('button');
  btn.disabled = true;
  try {
    const r = await fetch('/api/login', { method: 'POST', headers: { 'Content-Type': 'application/json', 'X-S71': '1' }, body: JSON.stringify(d) });
    const j = await r.json().catch(() => ({}));
    if (!r.ok) throw new Error(j.error || 'Sign-in failed');
    const next = new URLSearchParams(location.search).get('next');
    location.replace(next && next.startsWith('/') && !next.startsWith('//') ? next : '/');
  } catch (x) {
    const div = document.createElement('div');
    div.className = 'err';
    div.textContent = x.message;
    err.appendChild(div);
  } finally { btn.disabled = false; }
};
