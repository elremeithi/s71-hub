'use strict';
// Vaultwarden (vault.go): passwords for the Bitwarden apps, at an address of its own. The menu shows
// its web vault in a frame; its settings are at #/vaultwarden/settings. Uses the helpers in hub.js.

const vaultFrame = () => S.frames.vaultwarden;
function dropVault() { vaultFrame()?.remove(); delete S.frames.vaultwarden; }

function showVault() {
  const v = S.me.vaultwarden;
  if (!v.ready) { location.replace('#/vaultwarden/settings'); return; }
  // Its page only works where the browser has its encryption, and that takes https for this page too.
  if (!isSecureContext) return showPage('vaultwarden', pageVaultOutside);
  if (vaultFrame() && vaultFrame().dataset.at !== v.address) dropVault();
  if (!vaultFrame()) {
    const f = document.createElement('iframe');
    f.className = 'frame';
    f.title = 'Vaultwarden';
    f.dataset.at = v.address;
    f.setAttribute('allow', 'clipboard-read; clipboard-write; publickey-credentials-get *; publickey-credentials-create *; fullscreen');
    f.src = v.address + '/';
    $('#main').appendChild(f);
    S.frames.vaultwarden = f;
  }
  showFrame('vaultwarden');
}
async function pageVaultOutside(el) {
  const a = S.me.vaultwarden.address;
  el.innerHTML = `<h1>Vaultwarden</h1><p class="sub">You have RaidPilot open without https, and a browser only shows a vault inside a page that has it. It opens in a tab of its own instead.</p>
    <div class="row"><a class="btn primary" href="${esc(a)}/" target="_blank" rel="noopener">Open the vault</a><a class="btn" href="#/vaultwarden/settings">Settings</a></div>`;
}

const VAULT_EVERY = [['1h', 'Every hour'], ['3h', 'Every 3 hours'], ['6h', 'Every 6 hours'], ['12h', 'Every 12 hours'], ['daily', 'Every day']];

async function pageVault(el, pg) {
  let d = await api('GET', '/api/vaultwarden');
  let old = null, reach = null, busy = false;
  const host = () => d.address.replace(/^https?:\/\//, '');
  const target = () => d.local || 'the address of RaidPilot on your network, with its port';

  const steps = () => `<div class="card"><b>${d.address ? 'Send ' + esc(host()) + ' to RaidPilot' : 'Set it up'}</b>
      ${d.address ? `<p class="muted" style="margin:6px 0 10px">The name has to lead to RaidPilot, with an https certificate. ${d.nginx ? 'RaidPilot can add the site to Nginx Proxy Manager for you.' : `In your reverse proxy, send it to <span class="mono">${esc(target())}</span>, with WebSockets on.`} The name also has to be in your domain's DNS, like your other sites.</p>
        <div class="row">${d.nginx ? '<button class="btn primary" id="vwNginx">Add the site</button>' : ''}<button class="btn ${d.nginx ? '' : 'primary'}" id="vwCheck">Check it</button></div>`
      : '<p class="muted" style="margin:6px 0 0">The vault needs a name of its own, like <span class="mono">vault.example.com</span>, with https. Enter it below. RaidPilot then says how to send it here.</p>'}
      <div id="vwReach">${reached()}</div></div>`;
  const reached = () => (!reach ? '' : reach.wait ? '<p class="muted small"><span class="spin"></span> Checking…</p>'
    : `<div class="${reach.ok ? 'note' : 'err'}" style="margin-top:10px">${esc(reach.text)}${reach.more ? `<br><span class="small">${esc(reach.more)}</span>` : ''}</div>`);

  const backups = () => {
    const s = d.schedule, l = d.last;
    const how = s.off ? 'Off. It\'s still in every full backup.' : l.error ? '' : !l.checked ? 'The first one is made within the hour.'
      : `Last looked at ${ago(l.checked)}${l.saved && !String(l.saved).startsWith('0001') ? `, last change saved ${ago(l.saved)}` : ''}. When nothing has changed, no new one is made.`;
    return `<h2>Backups</h2><div class="cards">
      <div class="setting"><div class="txt"><b>Its own backups</b><span>${esc(how)}${l.error ? `<span class="err" style="display:block;margin-top:6px">The last one failed: ${esc(l.error)}</span>` : ''} Vaultwarden keeps running meanwhile.</span></div>
        <button class="btn sm" id="vwNow">Back up now</button><label class="switch"><input type="checkbox" id="vwBk" ${s.off ? '' : 'checked'} aria-label="Its own backups"></label></div>
      ${s.off ? '' : `<div class="setting"><div class="txt"><b>How often</b><span>Besides the full backups of RaidPilot, which have it too.</span></div>
        <select class="inp" id="vwEvery" style="width:170px" aria-label="How often">${VAULT_EVERY.map(([k, t]) => `<option value="${k}" ${k === s.every ? 'selected' : ''}>${t}</option>`).join('')}</select></div>
      <div class="setting"><div class="txt"><b>Backups to keep</b><span>The newest ones, and one of each day before that. Now ${d.kept}, ${bytes(d.keptSize)} together, in <code class="mono">${esc(d.dir)}</code>.${l.before ? ` The one from just before the update to Vaultwarden ${esc(l.version)} also stays, until the next update: <span class="mono">${esc(l.before)}</span>.` : ''}</span></div>
        <input class="inp" id="vwKeep" type="number" min="1" max="500" value="${s.keep}" style="width:80px" aria-label="Newest backups to keep"><span class="muted small">newest</span>
        <input class="inp" id="vwDays" type="number" min="0" max="365" value="${s.days}" style="width:80px" aria-label="Days to keep one a day"><span class="muted small">days</span></div>`}</div>
      ${d.encrypted ? '' : '<div class="note">The entries in a vault are always encrypted with your master password. A backup also has names of accounts and the keys that keep your apps signed in, so set <b>Backup password</b> in RaidPilot\'s container settings before you copy backups to other places.</div>'}
      <p class="muted small">To bring it back, also on a new server: <a href="#/backup">Backup &amp; restore</a>. At the same address, your apps stay signed in.</p>`;
  };

  const draw = () => {
    if (pg.dead) return;
    el.innerHTML = `<div class="row" style="align-items:flex-start;flex-wrap:wrap;margin-bottom:12px"><div style="flex:1;min-width:240px"><h1>Vaultwarden</h1><p class="sub">Passwords for the Bitwarden apps and browser extensions, on your own server. ${d.state === 'running' ? '<span class="pill ok">Running</span>' : d.address ? `<span class="pill warn">${esc(d.state)}</span>` : ''} <span class="dim small">${esc(d.version || '')}</span></p></div>
        ${d.reached ? '<a class="btn primary" href="#/vaultwarden">Open the vault</a>' : ''}</div>
      ${d.reached ? `<div class="card"><b>In the Bitwarden apps</b><p class="muted" style="margin:6px 0 0">Before you sign in, choose <b>Self-hosted</b> as the server, and enter <span class="mono">${esc(d.address)}</span>.</p><div id="vwReach">${reached()}</div></div>` : steps()}
      ${d.address ? '' : `<div id="vwOld">${oldHTML()}</div>`}
      <h2>Settings</h2>
      <div class="cards">
        <form class="setting" id="vwAddrForm"><div class="txt"><b>Address</b><span>${d.reached ? 'With another address, every app has to be signed in again there, and passkeys for the vault stop working.' : 'The name of the vault, without anything behind it.'}</span></div>
          <input class="inp" id="vwAddr" data-ah="vault" style="max-width:300px" placeholder="https://vault.example.com" value="${esc(d.address)}" aria-label="Address" autocapitalize="none" spellcheck="false" autocomplete="off"><button class="btn sm" id="vwSave">Save</button>${d.reached ? '<button class="btn sm" type="button" id="vwCheck">Check</button>' : ''}</form>
        <div class="setting"><div class="txt"><b>New accounts</b><span>${d.signUps ? 'On: anybody who opens the address can make an account. Make yours, then switch this off.' : 'Off. Switch it on for a moment to make an account.'}</span></div><label class="switch"><input type="checkbox" id="vwSign" ${d.signUps ? 'checked' : ''} aria-label="New accounts"></label></div>
        ${d.address ? '<div class="setting"><div class="txt"><b>Admin page</b><span>Vaultwarden\'s own: accounts, invitations, two-step sign-in, trying out mail. It\'s closed at its address, and opens only from here, for an hour.</span></div><button class="btn sm" id="vwAdmin">Open</button></div>' : ''}
      </div>
      ${d.reached && !d.trustProxy ? '<div class="note">Vaultwarden sees every visitor as your reverse proxy, so somebody who guesses passwords can hold up sign-in for you too. Set <b>Behind a reverse proxy</b> (HUB_TRUST_PROXY) to true in RaidPilot\'s container settings.</div>' : ''}
      ${backups()}
      <details style="margin-top:18px" id="vwMore"><summary>More settings of Vaultwarden</summary><div class="card" style="margin-top:8px"><p class="muted small" style="margin:0 0 8px">Mail, sign-in with RaidPilot, notices to phones: one setting per line, as in <a href="https://github.com/dani-garcia/vaultwarden/blob/main/.env.template" target="_blank" rel="noopener">Vaultwarden's list</a>. For sign-in with RaidPilot, copy the lines from <a href="#/settings/signin-apps">Sign-in for apps</a>. Passwords and keys show as stars, and stay as they are when you leave the stars.</p>
        <textarea class="inp mono" id="vwExtra" rows="7" style="width:100%" spellcheck="false" autocapitalize="off" aria-label="More settings" placeholder="SMTP_HOST=smtp.example.com&#10;SMTP_FROM=vault@example.com">${esc(d.extra)}</textarea>
        <div class="row" style="margin-top:8px"><button class="btn" id="vwExtraSave">Save and restart Vaultwarden</button></div></div></details>
      ${d.address ? `<div id="vwOld">${oldHTML()}</div>` : ''}`;
    wire();
  };

  // ---------------------------------------------------------------- an existing Vaultwarden
  const oldHTML = () => {
    if (!old || (!old.items.length && !old.job.running)) return '';
    const j = old.job, log = j.log || [], run = j.running || (log.length && old.ours);
    return `<h2>Move in from its own container</h2><p class="muted small">RaidPilot stops the old container, switches its autostart off and copies its data in. The old copy stays as it is. Then send the same address to RaidPilot instead, and every app stays signed in.</p>
      ${run ? `<div class="card"><div class="row"><b style="flex:1">${j.running ? 'Moving in' : j.error ? 'Finished, with problems' : 'Moved in'}</b>${j.running ? '<span class="spin"></span>' : ''}</div><pre class="imp-log">${esc(log.join('\n'))}</pre>${j.error ? `<div class="err">${esc(j.error)}</div>` : ''}</div>` : ''}
      ${old.note ? `<div class="note">${esc(old.note)}</div>` : ''}
      <div class="imp-items">${old.items.map((it) => `<div class="card imp-item ${it.blocked ? 'na' : ''}"><div class="row"><div style="flex:1;min-width:0"><b>${esc(it.container)}</b> ${it.state ? `<span class="muted small">${esc(it.state)}</span>` : ''}</div>${it.done ? `<span class="pill ok">Moved in ${ago(it.done)}</span>` : ''}${it.blocked ? '' : `<button class="btn sm" data-old="${esc(it.container)}" ${j.running ? 'disabled' : ''}>Move in…</button>`}</div>
        ${it.data ? `<div class="dim small mono imp-data">${esc(it.data)} · ${bytes(it.size)} · ${it.files} files</div>` : ''}
        <ul class="imp-list">${(it.keeps || []).map((k) => `<li class="ok">✓ ${esc(k)}</li>`).join('')}${it.settings?.length ? `<li class="muted">Settings that come with it: ${esc(it.settings.join(', '))}</li>` : ''}${(it.warnings || []).map((w) => `<li class="warn">⚠ ${esc(w)}</li>`).join('')}${it.blocked ? `<li class="bad">✕ ${esc(it.blocked)}</li>` : ''}</ul></div>`).join('')}</div>`;
  };
  const drawOld = () => {
    const box = $('#vwOld', el);
    if (!box) return;
    box.innerHTML = oldHTML();
    $$('[data-old]', box).forEach((b) => { b.onclick = async () => {
      const it = old.items.find((x) => x.container === b.dataset.old);
      const ok = await confirmBox(`Move in ${it.container}?`, `${it.state === 'running' ? 'The old container is stopped and its autostart turned off. ' : ''}${d.address ? '<b>What\'s in RaidPilot\'s vault now is replaced</b>, and kept aside in its folder. ' : ''}The old container's data is copied, and left as it is.`, 'Move in', !!d.address);
      if (!ok) return;
      try { await api('POST', '/api/vaultwarden/old', { container: it.container }); old.ours = true; old.job = { running: true, log: [] }; drawOld(); } catch (e) { toast(e.message, 'bad'); }
    }; });
  };
  const askOld = async () => {
    const n = await api('GET', '/api/vaultwarden/old').catch(() => null);
    if (!n || pg.dead) return;
    const was = old?.job.running;
    n.ours = old?.ours || n.job.running;
    old = n;
    if (was && !n.job.running) { reach = null; d = await api('GET', '/api/vaultwarden'); await loadMe(); dropVault(); draw(); } else drawOld();
  };

  // ---------------------------------------------------------------- buttons
  const put = async (body, said = 'Saved') => {
    busy = true;
    try { d = await api('PUT', '/api/vaultwarden', body); if (said) toast(said); return true; } catch (e) { toast(e.message, 'bad'); return false; } finally { busy = false; await loadMe().catch(() => {}); draw(); }
  };
  const check = async () => {
    reach = { wait: true };
    if ($('#vwReach', el)) $('#vwReach', el).innerHTML = reached();
    try { reach = await api('POST', '/api/vaultwarden/check'); } catch (e) { reach = { text: e.message }; }
    d = await api('GET', '/api/vaultwarden').catch(() => d);
    await loadMe().catch(() => {});
    draw();
  };
  function wire() {
    drawOld();
    const on = (id, ev, fn) => { const x = $(id, el); if (x) x[ev] = fn; };
    on('#vwAddrForm', 'onsubmit', async (e) => {
      e.preventDefault();
      const to = $('#vwAddr', el).value;
      if (d.reached && to.trim().replace(/\/$/, '') !== d.address && !(await confirmBox('Change the address?', 'Every app has to be signed in again at the new address.', 'Change it', true))) return;
      reach = null;
      if (await put({ address: to }) && d.address) check();
    });
    on('#vwCheck', 'onclick', check);
    // the Nginx page opens its own box for a new site, filled in
    on('#vwNginx', 'onclick', () => { sessionStorage.setItem('s71.nginx.new', JSON.stringify({ names: host(), target: d.local || '', websockets: true, guard: false, list: 0 })); location.hash = '#/nginx/sites'; });
    on('#vwSign', 'onchange', (e) => put({ signUps: e.target.checked }, e.target.checked ? 'New accounts are on' : 'New accounts are off'));
    on('#vwAdmin', 'onclick', async () => {
      const code = await askCode('Open the admin page?', 'Anybody with it can change how the vault works, and delete accounts.', d.codeKind, false);
      if (!code) return;
      try {
        const { url } = await api('POST', '/api/vaultwarden/admin', { confirm: code });
        const x = dialog(`<div class="body"><h3>Admin page</h3><p class="muted">This link works once, within a minute.</p></div><div class="foot"><a class="btn primary" href="${esc(url)}" target="_blank" rel="noopener noreferrer">Open the admin page</a><button class="btn" data-close>Close</button></div>`);
        $('a.btn', x.el).onclick = () => setTimeout(x.close, 100);
        setTimeout(x.close, 60000);
      } catch (e) { toast(e.message, 'bad'); }
    });
    const plan = () => ({ schedule: { off: !$('#vwBk', el).checked, every: $('#vwEvery', el)?.value || d.schedule.every, keep: Number($('#vwKeep', el)?.value ?? d.schedule.keep), days: Number($('#vwDays', el)?.value ?? d.schedule.days) } });
    ['#vwBk', '#vwEvery', '#vwKeep', '#vwDays'].forEach((id) => on(id, 'onchange', () => put(plan())));
    on('#vwNow', 'onclick', async (e) => {
      const b = e.target;
      b.disabled = true; b.textContent = 'Backing up…';
      try {
        await api('POST', '/api/backups', { part: 'vaultwarden' });
        for (let i = 0; i < 120 && !pg.dead; i++) {
          await new Promise((r) => setTimeout(r, 700));
          const j = (await api('GET', '/api/backups').catch(() => null))?.job;
          if (!j?.finished || String(j.finished).startsWith('0001')) continue;
          toast(j.error || 'Backed up', j.error ? 'bad' : '');
          break;
        }
      } catch (x) { toast(x.message, 'bad'); }
      d = await api('GET', '/api/vaultwarden').catch(() => d);
      draw();
    });
    on('#vwExtraSave', 'onclick', async () => {
      const typed = $('#vwExtra', el).value;
      const ok = await put({ extra: typed }, 'Saved. Vaultwarden starts again with it');
      $('#vwMore', el).open = true;
      if (!ok) $('#vwExtra', el).value = typed;
    });
  }

  draw();
  if (d.address && !d.reached) check();
  askOld();
  every(pg, 2500, () => { if (old?.job.running) askOld(); else if (d.state === 'starting') refresh(); });
  every(pg, 20000, refresh);
  async function refresh() {
    if (busy || $('.backdrop') || $('#vwMore', el)?.open || ['INPUT', 'TEXTAREA', 'SELECT'].includes(document.activeElement?.tagName) || reach?.wait) return;
    const n = await api('GET', '/api/vaultwarden').catch(() => null);
    if (n && !pg.dead && !busy && JSON.stringify(n) !== JSON.stringify(d)) { d = n; draw(); }
  }
}
