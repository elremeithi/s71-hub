'use strict';
// Off-site copy (offsite.go): an encrypted copy outside the house, made by Backrest in a container
// of its own. A part of the Backup page, shown by hub.js, whose helpers it uses. It keeps its own
// element, so that what's being typed stays when the rest of the page is drawn again.
function offsitePart(pg) {
  const el = document.createElement('div');
  const svc = () => S.me.services?.find((s) => s.id === 'offsite');
  let d = null, edit = false;
  const intro = 'An encrypted copy of your folders outside your home, for when the server breaks, burns or is stolen, or files are deleted or encrypted by ransomware. Backrest makes it, on a schedule.';
  const PLAN = { never: ['No copy yet', ''], ok: ['Good', 'ok'], partly: ['Some files skipped', 'warn'], failed: ['Failed', 'bad'] };
  const pill = (p) => { const [t, c] = p.running ? ['Copying now', 'accent'] : p.state === 'ok' && p.late ? ['Overdue', 'warn'] : PLAN[p.state] || [p.state, '']; return `<span class="pill ${c}">${esc(t)}</span>`; };
  const plan = (p) => `<div class="setting"><div class="txt"><b>${esc(p.id)}</b><span>${p.good ? `Last good copy ${ago(p.good)}${p.size ? `, ${bytes(p.size)}` : ''}${p.kept > 1 ? `, ${p.kept} dates to go back to` : ''}.` : 'No good copy yet.'}${p.next ? ` Next ${when(p.next)}.` : ' Not on a schedule.'}</span>
      ${p.state === 'failed' && !p.running ? `<span style="display:block;color:var(--bad);overflow-wrap:anywhere">${esc(p.problem || 'The last copy failed.')}</span>` : p.state === 'partly' ? '<span style="display:block">Some files couldn\'t be read, often because they were in use. Backrest lists them.</span>' : ''}</div>
      ${pill(p)}<button class="btn sm" data-copy-now="${esc(p.id)}" ${p.running ? 'disabled' : ''}>Copy now</button></div>`;
  const form = () => `<div class="cards">
      <div class="setting"><div class="txt"><b>Address from the hub</b><span>Where the hub reaches Backrest on your network.</span></div><input class="inp" id="osUrl" data-ah="backrest" style="max-width:320px" placeholder="http://192.168.1.10:9898" value="${esc(d.url)}" aria-label="Address from the hub"></div>
      <div class="setting"><div class="txt"><b>Name</b><span>To sign in to Backrest. A new Backrest has no sign-in yet: it gets this name and password.</span></div><input class="inp" id="osUser" style="max-width:320px" autocomplete="off" autocapitalize="none" spellcheck="false" value="${esc(d.user || (d.keySet ? '' : 'admin'))}" aria-label="Name in Backrest"></div>
      <div class="setting"><div class="txt"><b>Password</b><span>${d.keySet ? 'Empty: it stays as it is.' : 'At least 8 characters.'}</span></div><input class="inp" id="osKey" type="password" autocomplete="new-password" style="max-width:320px" placeholder="${d.keySet ? 'Saved' : ''}" aria-label="Password in Backrest"></div>
      <div class="setting"><div class="txt"><b>Address in the browser</b><span>Only if you open Backrest at another one. Empty: the address above.</span></div><input class="inp" id="osPub" data-ah="backrestPub" style="max-width:320px" value="${esc(d.public)}" aria-label="Address in the browser"></div></div>
      <div class="row" style="margin-top:12px"><button class="btn primary" id="osSave">Connect</button>${d.keySet ? '<button class="btn" id="osNo">Cancel</button>' : ''}</div>`;
  const todo = () => {
    const x = [];
    if (!d.keptKey) x.push('<div class="note"><b>Keep the copy\'s password outside this server too.</b> It\'s the one you gave the repository in Backrest. If the server is lost, nobody can open the copy without it. Write it on paper, or put it in a password manager on your phone.<div class="row" style="margin-top:8px"><button class="btn sm" id="osKept">I\'ve done that</button></div></div>');
    if (!d.restored) x.push('<div class="note"><b>Try bringing one file back.</b> A copy you never tried may not work when you need it. In Backrest, open a copy, then its Snapshot Browser, and restore a file to a new folder under <span class="mono">/restore</span>.</div>');
    return x.join('');
  };
  const draw = () => {
    const s = svc();
    if (!s || s.locked) { el.innerHTML = ''; return; }
    const head = `<h2>Off-site copy</h2>`;
    if (!s.on) {
      el.innerHTML = `${head}<div class="card" style="display:flex;gap:16px;align-items:center;flex-wrap:wrap"><div class="muted small" style="flex:1;min-width:240px">${intro}</div><button class="btn" id="osOn">Set it up</button></div>`;
      $('#osOn', el).onclick = async (e) => { e.target.disabled = true; try { await api('PUT', '/api/services/offsite', { on: true }); await loadMe(); await load(); } catch (x) { toast(x.message, 'bad'); e.target.disabled = false; } };
      return;
    }
    if (!d) { el.innerHTML = `${head}<div class="muted"><span class="spin"></span> Loading…</div>`; return; }
    const link = d.open ? `<a class="btn sm" href="${esc(d.open)}" target="_blank" rel="noopener noreferrer">Open Backrest</a>` : '';
    if (!d.keySet) {
      el.innerHTML = `${head}<div class="card"><p class="muted small" style="margin-top:0">${intro}</p><ol class="muted" style="margin:0;padding-left:20px;line-height:1.7">
        <li>In Unraid, add the <b>${esc(d.container)}</b> container from its template (the <span class="mono">s71-hub</span> repository, <span class="mono">backrest/s71-backrest.xml</span>).</li>
        <li>Connect it here, right after it starts. Until then, everyone on your home network can change it.</li></ol></div><div style="height:10px"></div>${form()}`;
    } else {
      el.innerHTML = `${head}<p class="sub">Encrypted, and made by Backrest on a schedule. You get an Unraid notification when a copy fails or is late.</p>
        ${d.up ? d.plans.length ? `${todo()}<div class="cards">${d.plans.map(plan).join('')}</div>` : `<div class="card"><b>Connected. Now say where the copy goes</b><ol class="muted" style="margin:8px 0 0;padding-left:20px;line-height:1.7">
          <li>In Backrest, <b>Add Repo</b>: where the copy goes, outside your home, and a password for it.</li>
          <li><b>Add Plan</b>: the folders under <span class="mono">/shares</span>, and when. Every day is a good start.</li></ol>
          <p class="muted small" style="margin:8px 0 0">The <a href="https://github.com/elremeithi/s71-hub/blob/main/backrest/README.md" target="_blank" rel="noopener noreferrer">guide</a> has the details, with settings that work well.</p></div>` : `<div class="note"><b>Backrest can't be asked how it's doing.</b> ${esc(d.problem || '')}</div>`}
        ${edit ? `<div style="height:10px"></div>${form()}` : `<div class="row" style="margin-top:12px">${link}<button class="btn sm" id="osEdit">Change the connection</button><span class="muted small">${d.restored ? `Last file brought back ${ago(d.restored)}.` : ''}</span></div>`}`;
    }
    const on = (id, fn) => { const b = $(id, el); if (b) b.onclick = fn; };
    on('#osEdit', () => { edit = true; draw(); });
    on('#osNo', () => { edit = false; draw(); });
    on('#osKept', async () => { try { await api('POST', '/api/offsite/kept-key'); d.keptKey = true; draw(); } catch (x) { toast(x.message, 'bad'); } });
    on('#osSave', async (e) => {
      const b = e.target;
      b.disabled = true; b.textContent = 'Connecting…';
      try {
        const { note } = await api('PUT', '/api/offsite/settings', { url: $('#osUrl', el).value, public: $('#osPub', el).value, user: $('#osUser', el).value, key: $('#osKey', el).value });
        edit = false; toast(note); await load();
      } catch (x) { toast(x.message, 'bad'); b.disabled = false; b.textContent = 'Connect'; }
    });
    $$('[data-copy-now]', el).forEach((b) => { b.onclick = async () => {
      b.disabled = true;
      try { await api('POST', '/api/offsite/backup', { plan: b.dataset.copyNow }); toast('Started. It goes on when you leave this page.'); } catch (x) { toast(x.message, 'bad'); }
      load();
    }; });
  };
  const load = async () => {
    if (!svc()?.on) { draw(); return; }
    const n = await api('GET', '/api/offsite').catch((x) => ({ ...(d || { url: '', plans: [] }), up: false, problem: x.message }));
    if (pg.dead) return;
    d = n; draw();
  };
  draw(); load();
  every(pg, 10000, () => { if (d?.keySet && !edit) load(); }); // not while something is being typed
  return el;
}
