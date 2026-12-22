// The unlock page, shown on the home network while the server is locked.
(() => {
  const $ = (s) => document.querySelector(s);
  const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
  const tm = (ms) => new Date(ms).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
  const day = (ms) => new Date(ms).toLocaleDateString([], { weekday: 'short', day: 'numeric', month: 'short' });
  let timer;
  async function load() {
    let d;
    try { d = await (await fetch('/api/panic', { cache: 'no-store' })).json(); } catch { return; }
    if (!d.active) { location.href = '/'; return; }
    const when = new Date(d.since).toDateString() === new Date().toDateString() ? tm(d.since) : day(d.since) + ' ' + tm(d.since);
    let t = `Locked at ${when} by ${esc(d.by)}.`;
    if (d.until) {
      const left = Math.max(0, Math.round((d.until - Date.now()) / 60000));
      t += ` It unlocks by itself at ${tm(d.until)} (${left} min). You can unlock it now.`;
    } else t += ' You\u2019re on your home network, so you can unlock it here.';
    $('#lkWhen').innerHTML = t;
    const sum = d.summary || [];
    $('#lkReport').hidden = false;
    $('#lkSum').innerHTML = (sum.length ? sum.map((s) => `<li>${esc(s.charAt(0).toUpperCase() + s.slice(1))}</li>`).join('') : '<li class="dim">Nothing unusual was going on.</li>')
      + (d.report ? `<li class="dim">The full report (activity, sign-ins, visitors, logs) is saved in the hub's folder as panic/${esc(d.report)}, and in Settings once unlocked.</li>` : '');
    const st = d.steps || [];
    $('#lkSteps').hidden = !st.length;
    $('#lkStepList').innerHTML = st.map((s) => `<li class="${s.state}"><i>${s.state === 'ok' ? '\u2713' : s.state === 'failed' ? '!' : '\u2013'}</i><div>${esc(s.name)}${s.info ? `<br><span>${esc(s.info)}</span>` : ''}</div></li>`).join('');
    $('#lkCode').classList.toggle('hidden', !d.totp);
    $('#lkCode').required = !!d.totp;
    const parts = [];
    if (d.running) parts.push(`${d.running} container${d.running > 1 ? 's' : ''}`);
    if (d.vms) parts.push(`${d.vms} VM${d.vms > 1 ? 's' : ''}`);
    $('#lkRestore').textContent = 'Start again what was running' + (parts.length ? ': ' + parts.join(', ') : '');
  }
  $('#lkForm').addEventListener('submit', async (e) => {
    e.preventDefault();
    const f = new FormData(e.target), btn = $('.lk-go');
    btn.disabled = true; btn.textContent = 'Unlocking\u2026'; $('#lkErr').textContent = '';
    try {
      const r = await fetch('/api/panic/unlock', { method: 'POST', headers: { 'Content-Type': 'application/json', 'X-S71': '1' },
        body: JSON.stringify({ user: f.get('user'), password: f.get('password'), code: f.get('code') || '', restore: !!f.get('restore') }) });
      const d = await r.json().catch(() => ({}));
      if (!r.ok) throw new Error(d.error || 'Could not unlock');
      clearInterval(timer);
      btn.textContent = 'Unlocked'; setTimeout(() => { location.href = '/login'; }, 800);
    } catch (err) { $('#lkErr').textContent = err.message; btn.disabled = false; btn.textContent = 'Unlock'; }
  });
  load();
  timer = setInterval(load, 3000);
})();
