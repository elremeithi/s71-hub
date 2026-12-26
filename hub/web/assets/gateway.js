'use strict';
// Settings → Gateway: the other sites that ask for the hub's sign-in (gateway.go). Uses the
// helpers in hub.js, which is loaded after this and calls pageGateway.
const GW_LASTS = [[60, '1 hour'], [240, '4 hours'], [480, '8 hours'], [1440, '1 day'], [10080, '7 days'], [43200, '30 days']];
const gwLasts = (m) => GW_LASTS.find((x) => x[0] === m)?.[1] || (m % 60 ? m + ' minutes' : m / 60 + ' hours');

async function pageGateway(el, pg) {
  let d;
  const checked = {}; // site -> what the last check said
  const ask = (title) => askSignInCode(d, title);
  const load = async () => { d = await api('GET', '/api/gateway'); draw(); };

  function siteCard(s) {
    const c = checked[s.id];
    const state = c ? `<span class="pill ${c.state === 'ok' ? 'ok' : c.state === 'unknown' ? 'warn' : 'bad'}">${{ ok: 'Protected', open: 'Not protected', closed: 'Closed to everyone', unknown: 'Couldn\'t check' }[c.state]}</span>`
      : s.asked ? `<span class="pill ok">nginx asked ${ago(s.asked)}</span>` : '<span class="pill warn">nginx hasn\'t asked yet</span>';
    return `<div class="card gw-site" data-site="${esc(s.id)}">
      <div class="row"><div class="grow"><b>${esc(s.label)}</b> ${state}<div class="muted small"><a href="https://${esc(s.host)}/" target="_blank" rel="noopener">${esc(s.host)}</a> · a sign-in lasts ${esc(gwLasts(s.minutes))}${s.strong ? ' · only your phone\'s prompt or a passkey' : s.again ? ' · asks again' : ''}</div>
        ${s.open.length ? `<div class="muted small">Open without a sign-in: ${s.open.map((p) => `<code>${esc(p)}</code>`).join(', ')}</div>` : ''}</div>
        <div class="row gw-btns">${d.nginx ? '<button class="btn sm" data-do="put">Put into nginx</button>' : ''}<button class="btn sm" data-do="nginx">nginx text</button><button class="btn sm" data-do="check">Check it</button><button class="btn sm" data-do="edit">Edit</button><button class="btn sm danger" data-do="remove">Remove</button></div></div>
      ${c ? `<div class="note">${esc(c.text)}</div>${c.also ? `<div class="err">${esc(c.also)}</div>` : ''}` : ''}
      ${s.strong && !d.phones && !d.passkeys ? '<div class="err">Nobody can open it yet: it takes your phone\'s prompt or a passkey, and neither is set up. Add a passkey under <a href="#/settings">Settings → Sign-in</a>, or set up the phone under <a href="#/server">Server</a>.</div>' : ''}
      ${s.strong && d.codeKind !== 'totp' ? '<div class="note">The hub has no authenticator code (HUB_TOTP_SECRET), so whoever learns your hub password could sign in to the hub, add a passkey of their own there and use it here. Set one in the container settings.</div>' : ''}
      ${s.signIns.length ? `<table class="t"><tr><th>Signed in</th><th>Address</th><th>Since</th><th>Until</th><th></th></tr>${s.signIns.map((x) => `<tr><td>${x.person ? `<b>${esc(x.person)}</b> · ` : ''}${esc(x.device)}</td><td class="mono small">${esc(x.ip)}</td><td>${ago(x.at)}</td><td>${when(x.until)}</td>
        <td style="text-align:right"><button class="btn sm danger" data-do="end" data-session="${esc(x.session)}">End</button></td></tr>`).join('')}</table>
        ${s.signIns.length > 1 ? '<button class="btn sm" data-do="endall">End all of them</button>' : ''}` : '<p class="dim small" style="margin:8px 0 0">Nobody is signed in to it.</p>'}</div>`;
  }

  function draw() {
    if (pg.dead) return;
    const ready = d.hubUrl && d.local;
    el.innerHTML = `<div class="pb-head"><h1>Gateway</h1><div style="flex:1"></div><a class="btn" href="#/settings">← Settings</a></div>
      <p class="sub">Puts the hub's sign-in in front of other sites on your server, such as Unraid's own page, Nginx Proxy Manager or your router: approve on your phone, a passkey, or your password. nginx asks the hub before it lets anyone through.</p>
      ${d.enabled ? '' : '<div class="err">Switched off in the container settings (ENABLE_GATEWAY=false). Every site below stays closed until it\'s on again, or its text is taken out of nginx.</div>'}
      <h2>Addresses</h2>
      <div class="card"><div class="row gw-addr">
        <label class="f grow"><span>The hub's own address, where people sign in</span><input class="inp" id="gwHub" data-ah="hubPublic" value="${esc(d.hubUrl || d.suggestHub)}" placeholder="https://hub.example.com" autocapitalize="off" spellcheck="false"></label>
        <label class="f grow"><span>Where nginx reaches the hub, on your network</span><input class="inp" id="gwLocal" data-ah="hubLocal" value="${esc(d.local || d.suggestLocal)}" placeholder="http://192.168.1.10:8080" autocapitalize="off" spellcheck="false"></label>
        <button class="btn ${ready ? '' : 'primary'}" id="gwSave">Save</button></div>
        <p class="dim small" style="margin:0">${d.nginx ? 'RaidPilot puts a change into your sites in nginx by itself.' : 'After changing the second one, paste each site\'s nginx text again.'}</p></div>
      <div class="row" style="margin:22px 0 8px"><h2 style="margin:0;flex:1">Sites</h2>${d.sites.some((s) => s.kind === 'unraid') ? '' : `<button class="btn" id="gwUnraid" ${ready ? '' : 'disabled title="Save the addresses first"'}>Add Unraid's own pages</button> `}<button class="btn ${ready ? 'primary' : ''}" id="gwAdd" ${ready ? '' : 'disabled title="Save the addresses first"'}>Add a site</button></div>
      <div class="cards">${d.sites.map(siteCard).join('') || '<p class="muted small" style="margin:0">None yet. Nothing changes for a site until you add it here and paste its text into nginx.</p>'}</div>
      <p class="dim small" style="margin-top:14px">A signed-in browser gets in without asking again, unless the site is set to ask again. Ending a hub sign-in, removing the device under Settings, or the panic button closes these sites for it at the next click. A site is only for you until you open it to somebody under <a href="#/settings/people">People</a>. If the hub isn't running they stay closed: use the site's own address at home, for example http://192.168.1.10.</p>`;
    $('#gwSave', el).onclick = saveAddresses;
    $('#gwAdd', el).onclick = () => edit(null);
    const un = $('#gwUnraid', el);
    if (un) un.onclick = () => edit(null, 'unraid');
  }

  async function saveAddresses() {
    const body = { hubUrl: $('#gwHub', el).value, local: $('#gwLocal', el).value };
    const a = await ask('Change the gateway\'s addresses');
    if (!a) return;
    try { d = await api('PUT', '/api/gateway', { ...body, code: a.code }); toast('Saved'); draw(); if (d.nginx) await ngxCall(d, 'POST', '/api/nginx/guard', {}); } catch (e) { toast(e.message, 'bad'); }
  }

  function edit(s, kind = s?.kind || '') {
    const unraid = kind === 'unraid'; // starts strict: these pages can do anything on the server
    const v = s || { host: '', label: unraid ? 'Unraid' : '', minutes: unraid ? 60 : 480, again: unraid, strong: unraid, open: [], direct: d.suggestUnraid };
    const lasts = GW_LASTS.some((x) => x[0] === v.minutes) ? GW_LASTS : [...GW_LASTS, [v.minutes, gwLasts(v.minutes)]];
    const totp = d.codeKind === 'totp';
    const dl = dialog(`<div class="body"><h3>${s ? 'Edit ' + esc(s.label) : unraid ? 'Add Unraid\'s own pages' : 'Add a site'}</h3>
      ${unraid ? '<p class="muted small" style="margin-top:0">These pages have full control of the server: its files, a terminal as root, every setting. Unraid\'s own login still comes after this one, so keep a strong root password.</p>' : ''}
      <label class="f"><span>${unraid ? 'Its name outside your home, which goes through nginx' : 'Host name'}</span><input class="inp" id="gsHost" data-ah="siteName" value="${esc(v.host)}" placeholder="unraid.example.com" autocapitalize="off" spellcheck="false"></label>
      <label class="f"><span>Name</span><input class="inp" id="gsLabel" value="${esc(v.label)}" placeholder="Unraid" maxlength="40"></label>
      ${unraid ? `<label class="f"><span>Unraid's own address at home</span><input class="inp" id="gsDirect" data-ah="unraid" value="${esc(v.direct || '')}" placeholder="http://192.168.1.10" autocapitalize="off" spellcheck="false"></label>` : ''}
      <label class="f"><span>A sign-in lasts</span><select class="inp" id="gsMin">${lasts.map(([m, t]) => `<option value="${m}" ${m === v.minutes ? 'selected' : ''}>${t}</option>`).join('')}</select></label>
      <label class="switch" style="margin:4px 0 14px"><input type="checkbox" id="gsAgain" ${v.again ? 'checked' : ''}><span>Ask again<br><span class="muted small">Being signed in to the hub isn't enough: each new sign-in here takes your phone's prompt, a passkey or your password. For sites that can do harm, such as Unraid.</span></span></label>
      <label class="switch" style="margin:4px 0 14px"><input type="checkbox" id="gsStrong" ${v.strong ? 'checked' : ''}><span>Not with the password<br><span class="muted small">Only your phone's prompt (fingerprint, face or PIN) or a passkey opens it, so a stolen password doesn't.</span></span></label>
      ${unraid ? `<label class="switch" style="margin:4px 0 14px"><input type="checkbox" id="gsGraphql" ${v.open.includes('/graphql') ? 'checked' : ''}><span>Leave Unraid's API open (/graphql)<br><span class="muted small">Off is right for almost everyone: the hub and Dashboard reach it at home. On, anyone on the internet can reach it and try API keys. Only for an app outside your home that talks to Unraid's API itself.</span></span></label>` : `
      <label class="f"><span>Paths left open, one per line (optional)</span><textarea class="inp" id="gsOpen" rows="2" placeholder="/graphql" autocapitalize="off" spellcheck="false">${esc(v.open.join('\n'))}</textarea></label>
      <p class="dim small" style="margin-top:-6px">For apps that can't show a sign-in page. Anyone can reach these paths, and everything under them, so only list ones that check a key or password of their own.</p>`}
      <label class="f"><span>${totp ? 'Code from your authenticator app' : 'Your hub password'}</span><input class="inp" id="gsCode" ${totp ? 'inputmode="numeric" autocomplete="one-time-code" maxlength="8"' : 'type="password" autocomplete="current-password"'}></label>
      <div class="gw-err" role="alert"></div></div>
      <div class="foot"><button class="btn primary" id="gsOk">${s ? 'Save' : 'Add it'}</button><button class="btn" data-close>Cancel</button></div>`);
    const q = (id) => $(id, dl.el);
    (s ? q('#gsLabel') : q('#gsHost')).focus();
    const strong = q('#gsStrong'), again = q('#gsAgain');
    strong.onchange = () => { if (strong.checked) again.checked = true; }; // the one needs the other
    again.onchange = () => { if (!again.checked) strong.checked = false; };
    q('#gsOk').onclick = async () => {
      const body = { host: q('#gsHost').value, label: q('#gsLabel').value, minutes: Number(q('#gsMin').value), again: again.checked, strong: strong.checked, kind, direct: q('#gsDirect')?.value,
        open: unraid ? (q('#gsGraphql').checked ? ['/graphql'] : []) : q('#gsOpen').value.split('\n'), code: q('#gsCode').value.trim() };
      try {
        const r = await api(s ? 'PUT' : 'POST', '/api/gateway/sites' + (s ? '/' + s.id : ''), body);
        dl.close();
        await load();
        const now = d.sites.find((x) => x.id === r.id);
        if (d.nginx) { // the Nginx page is connected: no text to paste
          try { if (await ngxCall(d, 'POST', '/api/nginx/guard', { host: now.host })) { toast('Saved, and put into nginx'); await load(); } return; } catch (e) { toast(e.message, 'bad'); }
        }
        if (!s) showText(now);
      } catch (e) { const b = $('.gw-err', dl.el); b.innerHTML = `<div class="err">${esc(e.message)}</div>`; b.scrollIntoView({ block: 'nearest' }); }
    };
  }

  async function showText(s) {
    let t;
    try { t = await api('GET', `/api/gateway/sites/${s.id}/nginx`); } catch (e) { toast(e.message, 'bad'); return; }
    const extra = s.kind === 'unraid' ? `<li>For Unraid: on <b>Details</b>, <b>Websockets Support</b> on, <b>Cache Assets</b> off and <b>Block Common Exploits</b> off (it refuses some of Unraid's own addresses). <b>Scheme</b> and <b>Forward Port</b> as in <code>${esc(s.direct)}</code>.</li>` : '';
    const how = {
      npm: `<ol class="small sv-steps"><li>In Nginx Proxy Manager open <b>Hosts → Proxy Hosts</b>, and the menu of <b>${esc(s.host)}</b> → <b>Edit</b>. It needs an SSL certificate, with <b>Force SSL</b> on.</li>
        <li>On <b>Details</b>, set <b>Access List</b> to <b>Publicly Accessible</b>. A list set to Satisfy Any would let people past the hub.</li>${extra}
        <li>On <b>Advanced</b> (the gear), paste this into <b>Custom Nginx Configuration</b>, and save.</li>
        <li>If the host now shows <b>Offline</b>, nginx didn't accept it: take the text out again and check for a second gateway (Authelia, Authentik) in there.</li></ol>`,
      nginx: `<ol class="small sv-steps"><li>This is a whole server block. If you have one for <b>${esc(s.host)}</b>, copy only the part from "# RaidPilot gateway" to "# end" into it, outside any <code>location</code>.</li>
        <li>Otherwise change the certificate and the site's own address.</li><li>Run <code>nginx -t</code>, then <code>nginx -s reload</code>.</li></ol>`,
    };
    const dl = dialog(`<div class="body"><h3>nginx text for ${esc(s.label)}</h3>
      <div class="row" role="tablist"><button class="btn sm" data-k="npm" role="tab">Nginx Proxy Manager</button><button class="btn sm" data-k="nginx" role="tab">Plain nginx</button></div>
      <div id="gtHow"></div><pre class="sv-script" id="gtText" tabindex="0"></pre>
      <p class="dim small" style="margin-bottom:0">It holds this site's key, so don't post it anywhere. To undo it, take the text out of nginx, then remove the site here.</p></div>
      <div class="foot"><button class="btn primary" id="gtCopy">Copy the text</button><button class="btn" data-close>Close</button></div>`, { wide: true });
    const show = (k) => {
      $('#gtHow', dl.el).innerHTML = how[k];
      $('#gtText', dl.el).textContent = t[k];
      $$('[data-k]', dl.el).forEach((b) => { b.classList.toggle('primary', b.dataset.k === k); b.setAttribute('aria-selected', b.dataset.k === k); });
    };
    $$('[data-k]', dl.el).forEach((b) => { b.onclick = () => show(b.dataset.k); });
    $('#gtCopy', dl.el).onclick = async () => {
      try { await navigator.clipboard.writeText($('#gtText', dl.el).textContent); toast('Copied'); } catch { getSelection().selectAllChildren($('#gtText', dl.el)); toast('Press Ctrl+C to copy the selected text'); }
    };
    show('npm');
  }

  // a browser still signed in to the hub gets back in by itself, unless the site asks again
  const ended = (s) => toast(s.again ? 'Ended' : 'Ended. While that browser is signed in to the hub it gets back in without asking: to keep it out, sign it out under Settings, Signed-in devices.');

  el.addEventListener('click', async (e) => {
    const b = e.target.closest('[data-do]');
    const s = b && d.sites.find((x) => x.id === b.closest('[data-site]').dataset.site);
    if (!s) return;
    const url = '/api/gateway/sites/' + s.id;
    try {
      if (b.dataset.do === 'nginx') await showText(s);
      else if (b.dataset.do === 'put') { b.disabled = true; if (await ngxCall(d, 'POST', '/api/nginx/guard', { host: s.host })) toast(s.host + ' asks for RaidPilot\'s sign-in now'); await load(); }
      else if (b.dataset.do === 'edit') edit(s);
      else if (b.dataset.do === 'check') { b.disabled = true; b.textContent = 'Checking…'; checked[s.id] = await api('POST', url + '/check'); await load(); }
      else if (b.dataset.do === 'end') { await api('DELETE', url + '/signins?session=' + encodeURIComponent(b.dataset.session)); ended(s); await load(); }
      else if (b.dataset.do === 'endall') { await api('DELETE', url + '/signins'); ended(s); await load(); }
      else if (b.dataset.do === 'remove') {
        if (!(await confirmBox('Remove ' + s.label + '?', `<b>${esc(s.host)}</b> then stays closed to everyone until you take the hub's text out of nginx. Do that first.`, 'Remove', true))) return;
        await api('DELETE', url); delete checked[s.id]; toast('Removed'); await load();
      }
    } catch (x) { toast(x.message, 'bad'); draw(); }
  });
  await load();
  // keep who's signed in fresh, but never throw away an address being typed
  const typing = () => ['#gwHub', '#gwLocal'].some((id) => { const i = $(id, el); return i && (i === document.activeElement || i.value !== i.defaultValue); });
  every(pg, 10000, () => { if (!$('.backdrop') && !typing()) load().catch(() => {}); });
}
