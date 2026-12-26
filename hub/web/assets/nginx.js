'use strict';
// Nginx: the sites on the server, run through Nginx Proxy Manager's API (nginx.go). A new site
// takes a name and an address; the rest comes from the defaults. Uses the helpers in hub.js,
// which is loaded after this and calls pageNginx.
const NG_TABS = [['sites', 'Sites'], ['redirects', 'Redirects'], ['ports', 'Ports'], ['closed', 'Closed names'], ['certs', 'Certificates'], ['lists', 'Access lists'], ['history', 'History']];
const NG_ONE = { sites: 'site', redirects: 'redirect', ports: 'port', closed: 'closed name' };
const NG_FIELDS = { domain_names: 'names', forward_host: 'where it goes', forward_port: 'where it goes', forward_scheme: 'http or https', certificate_id: 'certificate', ssl_forced: 'always https', http2_support: 'HTTP/2',
  hsts_enabled: 'HSTS', hsts_subdomains: 'HSTS', trust_forwarded_proto: 'trusted proxy', block_exploits: 'common attacks', caching_enabled: 'caching', allow_websocket_upgrade: 'WebSockets', access_list_id: 'access list',
  advanced_config: 'nginx text or sign-in', locations: 'paths', forward_http_code: 'kind of redirect', forward_domain_name: 'where it sends people', preserve_path: 'keeping the path',
  incoming_port: 'port', forwarding_host: 'where it goes', forwarding_port: 'where it goes', tcp_forwarding: 'TCP', udp_forwarding: 'UDP' };

// ngxCall makes a change. It asks for the owner's code when the hub wants it, and waits for what
// takes longer than a page may wait. Nothing comes back when the code box is closed.
async function ngxCall(lg, method, path, body = {}) {
  let r;
  try { r = await api(method, path, body); } catch (e) {
    if (e.status !== 428) throw e;
    const a = await askSignInCode(lg, 'Are you sure?', `<p class="muted">${esc(e.data.why)}</p>`);
    if (!a) return null;
    r = await api(method, path, { ...body, confirm: a.code });
  }
  if (!r.job) return r;
  const wait = dialog(`<div class="body"><h3><span class="spin"></span> ${esc(r.title)}…</h3><p class="muted">This can take a minute or two. It goes on when you leave this page.</p></div>`);
  try { while (r.job) r = await api('GET', '/api/nginx/jobs/' + r.job); } finally { wait.close(); }
  return r;
}

async function pageNginx(el, pg, sub) {
  let d, targets = [], find = '';
  let tab = NG_TABS.some((x) => x[0] === sub) ? sub : 'sites';
  const checked = {}; // kind/id -> what the last check said
  const call = (method, path, body) => ngxCall(d, method, path, body);
  const load = async () => { d = await api('GET', '/api/nginx'); };
  const again = async () => { await load(); draw(); };
  const cert = (id) => d.certs?.find((c) => c.id === id);
  const list = (id) => d.lists?.find((l) => l.id === id);
  const aim = (x) => `${x.forward_scheme}://${x.forward_host.includes('/') ? x.forward_host.replace('/', `:${x.forward_port}/`) : `${x.forward_host}:${x.forward_port}`}`;
  const days = (t) => Math.floor((t - Date.now()) / 86400000);
  const sw = (id, on, title, text = '', off = '') => `<label class="switch ng-sw"><input type="checkbox" id="${id}" ${on ? 'checked' : ''} ${off}><span>${title}${text ? `<br><span class="muted small">${text}</span>` : ''}</span></label>`;

  // ---------------------------------------------------------------- connecting
  function drawConnect(why) {
    const totp = d.codeKind === 'totp';
    el.innerHTML = `<h1>Nginx</h1>
      <p class="sub">Your sites, certificates and access lists from here, without opening Nginx Proxy Manager. RaidPilot signs in to it for you.</p>
      ${why ? `<div class="err">${esc(why)}</div>` : ''}
      <form class="card ng-connect" id="ngConnect">
        <label class="f"><span>Nginx Proxy Manager's address at home</span><input class="inp" id="ngUrl" data-ah="npm" value="${esc(d.url || d.suggest || '')}" placeholder="http://192.168.1.10:81" autocapitalize="off" spellcheck="false" required></label>
        <label class="f"><span>E-mail address you sign in there with</span><input class="inp" id="ngUser" value="${esc(d.user || '')}" type="email" autocomplete="off" required></label>
        <label class="f"><span>Password there</span><input class="inp" id="ngPass" type="password" autocomplete="off" required></label>
        <label class="f" id="ngOtpBox" hidden><span>Code for Nginx Proxy Manager from your authenticator app</span><input class="inp" id="ngOtp" inputmode="numeric" autocomplete="off" maxlength="8"></label>
        <label class="f"><span>${totp ? 'RaidPilot\'s code from your authenticator app' : 'Your RaidPilot password'}</span><input class="inp" id="ngCode" ${totp ? 'inputmode="numeric" autocomplete="one-time-code" maxlength="8"' : 'type="password" autocomplete="current-password"'} required></label>
        <div class="ng-err" role="alert"></div>
        <div class="row"><button class="btn primary">Connect</button>${d.set ? '<button class="btn" type="button" id="ngForget">Disconnect</button>' : ''}</div>
        <p class="dim small">It takes an administrator's account. You can make one just for RaidPilot in Nginx Proxy Manager under Users, so that it has a password of its own. RaidPilot keeps the sign-in encrypted, and only you can open this page.</p>
      </form>`;
    $('#ngConnect', el).onsubmit = async (e) => {
      e.preventDefault();
      const b = $('.btn.primary', el), v = (id) => $(id, el).value;
      b.disabled = true;
      try {
        const r = await api('PUT', '/api/nginx/connection', { url: v('#ngUrl'), user: v('#ngUser'), password: v('#ngPass'), otp: v('#ngOtp'), confirm: v('#ngCode') });
        if (r.needOtp) { $('#ngOtpBox', el).hidden = false; $('#ngOtp', el).focus(); $('.ng-err', el).innerHTML = '<div class="note">This account has two-step sign-in: enter its code too. RaidPilot then stays signed in.</div>'; if (totp) $('#ngCode', el).value = ''; b.disabled = false; return; }
        toast('Connected');
        await again();
      } catch (x) { b.disabled = false; $('.ng-err', el).innerHTML = `<div class="err">${esc(x.message)}</div>`; }
    };
    const f = $('#ngForget', el);
    if (f) f.onclick = async () => { try { await api('DELETE', '/api/nginx/connection'); await again(); } catch (e) { toast(e.message, 'bad'); } };
  }

  // ---------------------------------------------------------------- the lists
  const pill = (k, t, tip = '') => `<span class="pill ${k}" ${tip ? `title="${esc(tip)}"` : ''}>${esc(t)}</span>`;
  function hostRow(k, x) {
    const c = checked[k + '/' + x.id], names = x.domain_names || [], crt = cert(x.certificate_id), l = list(x.access_list_id);
    const link = names[0] && !names[0].startsWith('*') ? `<a href="${x.certificate_id ? 'https' : 'http'}://${esc(names[0])}/" target="_blank" rel="noopener">${esc(names[0])}</a>` : esc(x.title);
    const goes = k === 'sites' ? '→ ' + aim(x) : k === 'redirects' ? `→ ${x.forward_scheme === 'auto' ? '' : x.forward_scheme + '://'}${x.forward_domain_name}` : k === 'ports' ? `→ ${x.forwarding_host}:${x.forwarding_port}` : 'Shows that there\'s nothing here';
    const more = [goes, names.length > 1 ? 'also ' + names.slice(1).join(', ') : '', k !== 'ports' && !x.certificate_id ? 'no certificate' : crt ? 'certificate ' + crt.name : '', x.locations?.length ? `${x.locations.length} ${x.locations.length > 1 ? 'paths go' : 'path goes'} elsewhere` : ''].filter(Boolean);
    const g = x.guard || {};
    return `<div class="setting ng-row ${x.enabled ? '' : 'off'}" data-kind="${k}" data-id="${x.id}"><div class="txt"><b>${k === 'ports' ? `Port ${x.incoming_port} <span class="dim small">${[x.tcp_forwarding && 'TCP', x.udp_forwarding && 'UDP'].filter(Boolean).join(' + ')}</span>` : link}
        ${x.own ? pill('accent', 'RaidPilot') : ''}${x.error ? pill('bad', 'nginx refused it') : ''}${g.on && !g.old && !g.lost ? pill('ok', 'RaidPilot\'s sign-in') : ''}${g.lost ? pill('bad', 'Closed to everyone', 'It asks for RaidPilot\'s sign-in, but isn\'t in the gateway\'s list any more. Edit it and save to put it back') : ''}${g.old ? pill('warn', 'Old sign-in text') : ''}${l ? pill('', l.name, 'Access list') : ''}${crt && days(crt.until) < 14 ? pill('bad', days(crt.until) < 0 ? 'Certificate ran out' : `Certificate ends in ${days(crt.until)} days`) : ''}</b>
        <span class="ng-goes">${esc(more.join(' · '))}</span>
        ${x.error ? `<div class="err">${esc(x.error)}</div>` : ''}${c ? `<div class="${c.state === 'bad' ? 'err' : 'note'}">${esc(c.text)}</div>` : ''}</div>
      <div class="row ng-btns"><button class="btn sm" data-do="check">Check</button><button class="btn sm" data-do="edit">Edit</button>${x.own ? '' : `<button class="btn sm danger" data-do="delete">Delete</button><label class="switch" title="On or off"><input type="checkbox" data-do="turn" ${x.enabled ? 'checked' : ''} aria-label="${esc(x.title)} on"></label>`}</div></div>`;
  }
  const usedBy = (field, id) => ['sites', 'redirects', 'ports', 'closed'].flatMap((k) => d[k].filter((x) => x[field] === id || x.locations?.some((l) => l[field] === id)).map((x) => x.title));
  const used = (l) => (l.length ? `used by ${l.slice(0, 3).join(', ')}${l.length > 3 ? ` and ${l.length - 3} more` : ''}` : 'not used');
  function certRow(c) {
    const n = days(c.until), dflt = d.defaults.cert === String(c.id);
    return `<div class="setting ng-row" data-cert="${c.id}"><div class="txt"><b>${esc(c.name)} ${dflt ? pill('accent', 'For new sites') : ''}${n < 0 ? pill('bad', 'Ran out') : n < 14 ? pill('warn', `${n} days left`) : ''}</b>
        <span>${esc([c.names.join(', ') !== c.name && c.names.join(', '), c.provider === 'letsencrypt' ? 'Let\'s Encrypt' : 'your own', c.until > 0 && `good until ${new Date(c.until).toLocaleDateString(undefined, { dateStyle: 'medium' })}`, used(usedBy('certificate_id', c.id))].filter(Boolean).join(' · '))}</span></div>
      <div class="row ng-btns">${dflt ? '' : '<button class="btn sm" data-do="usecert">Use for new sites</button>'}${c.provider === 'letsencrypt' ? '<button class="btn sm" data-do="renew">Renew</button>' : ''}<button class="btn sm danger" data-do="delcert">Delete</button></div></div>`;
  }
  const listRow = (l) => `<div class="setting ng-row" data-list="${l.id}"><div class="txt"><b>${esc(l.name)}</b>
      <span>${esc([l.items?.length && `${l.items.length} ${l.items.length > 1 ? 'names' : 'name'} with a password`, l.clients?.length && l.clients.map((c) => (c.directive === 'deny' ? 'not ' : '') + c.address).join(', '), used(usedBy('access_list_id', l.id))].filter(Boolean).join(' · '))}</span></div>
      <div class="row ng-btns"><button class="btn sm" data-do="editlist">Edit</button><button class="btn sm danger" data-do="dellist">Delete</button></div></div>`;

  function quick() {
    const f = d.defaults, c = f.cert === 'auto' ? 'the certificate that fits, or a new one' : f.cert === 'new' ? 'a certificate of its own' : f.cert === 'none' ? 'no certificate' : 'certificate ' + (cert(+f.cert)?.name || 'that fits');
    const what = [c, f.ssl && f.cert !== 'none' && 'always https', f.websockets && 'WebSockets', f.exploits && 'common attacks blocked', f.guard ? 'behind RaidPilot\'s sign-in' : f.list ? 'access list ' + (list(f.list)?.name || '') : 'open to anybody'].filter(Boolean).join(', ');
    return `<form class="card ng-quick" id="ngQuick"><div class="row">
        <label class="f ng-name"><span>New site</span><span class="ng-suf"><input class="inp" id="ngName" data-ah="newSite" placeholder="${f.domain ? 'films' : 'films.example.com'}" autocapitalize="off" autocomplete="off" spellcheck="false"><i id="ngSuf">${f.domain ? '.' + esc(f.domain) : ''}</i></span></label>
        <label class="f grow"><span>Goes to</span><input class="inp" id="ngTo" data-ah="goes" list="ngTargets" placeholder="${esc(f.host || '192.168.1.10')}:7878${f.host ? ', or only the port' : ''}" autocapitalize="off" autocomplete="off" spellcheck="false"></label>
        <button class="btn primary" id="ngAdd">Add</button></div>
      <p class="dim small">It gets ${esc(what)}. <button class="btn link sm" type="button" id="ngMore">Choose for this one…</button><button class="btn link sm" type="button" id="ngDef">Change the defaults…</button></p></form>`;
  }
  const texts = {
    redirects: 'A name that sends people on to another address.', ports: 'A port of the server that goes straight to another address, for things that aren\'t websites, such as a game server. Open the port on Nginx Proxy Manager\'s container and in your router too.',
    closed: 'Names that show there\'s nothing there, instead of one of your sites.', certs: 'Let\'s Encrypt certificates are renewed by themselves. One for *.your-domain is good for every new site.',
    lists: 'Who gets in to a site: from which addresses, or with which name and password.',
  };

  function draw() {
    if (pg.dead) return;
    if (!d.set || d.again) return drawConnect(d.error);
    if (d.error && !d.sites) { // it's only not there right now
      el.innerHTML = `<h1>Nginx</h1><div class="err">${esc(d.error)}</div><div class="row"><button class="btn primary" id="ngTry">Try again</button><button class="btn" id="ngConn">Connection</button></div>`;
      $('#ngTry', el).onclick = (e) => run(e.target, again);
      $('#ngConn', el).onclick = () => drawConnect('');
      return;
    }
    const old = d.sites.filter((x) => x.guard.old), count = (k) => (d[k] || []).length;
    const rows = (k) => {
      const all = [...d[k]].sort((a, b) => (k === 'ports' ? a.incoming_port - b.incoming_port : a.title.localeCompare(b.title)));
      const l = all.filter((x) => !find || JSON.stringify([x.domain_names, x.title, x.forward_host, x.forward_port, x.forwarding_host, x.forward_domain_name]).toLowerCase().includes(find));
      return `${all.length > 7 ? `<label class="search ng-find">${icon('search', 15)}<input id="ngFind" placeholder="Find" aria-label="Find" value="${esc(find)}"></label>` : ''}
        <div class="cards" id="ngRows">${l.map((x) => hostRow(k, x)).join('') || `<p class="empty">${all.length ? 'Nothing found.' : 'None yet.'}</p>`}</div>`;
    };
    el.innerHTML = `<div class="pb-head"><h1>Nginx</h1>${d.version ? `<span class="pill ng-ver">Nginx Proxy Manager ${esc(d.version)}</span>` : ''}<div style="flex:1"></div><button class="btn" id="ngDefaults">Defaults</button><button class="btn" id="ngConn">Connection</button></div>
      ${d.error ? `<div class="err">${esc(d.error)}</div>` : ''}
      ${old.length ? `<div class="note row"><span class="grow">${old.length > 1 ? `${old.length} sites have` : esc(old[0].title) + ' has'} an old text for RaidPilot's sign-in, from before its settings changed.</span><button class="btn sm primary" id="ngOld">Put the new one in</button></div>` : ''}
      ${tab === 'sites' ? quick() : ''}
      <div class="lg-tabs ng-tabs" role="tablist">${NG_TABS.map(([k, t]) => `<button role="tab" class="${tab === k ? 'on' : ''}" aria-selected="${tab === k}" data-tab="${k}">${t}${k !== 'history' ? ` <span class="dim">${count(k)}</span>` : ''}</button>`).join('')}</div>
      ${texts[tab] || ['redirects', 'ports', 'closed', 'certs', 'lists'].includes(tab) ? `<div class="row ng-top"><p class="muted small grow">${texts[tab]}</p>${tab === 'certs' ? '<button class="btn" data-new="own">Add your own</button>' : ''}<button class="btn primary" data-new="${tab}">${{ redirects: 'Add a redirect', ports: 'Open a port', closed: 'Close a name', certs: 'New certificate', lists: 'New list' }[tab]}</button></div>` : ''}
      ${NG_ONE[tab] ? rows(tab) : tab === 'certs' ? `<div class="cards">${d.certs.map(certRow).join('') || '<p class="empty">None yet.</p>'}</div>` : tab === 'lists' ? `<div class="cards">${d.lists.map(listRow).join('') || '<p class="empty">None yet.</p>'}</div>` : '<div id="ngHist"></div>'}
      <datalist id="ngTargets">${targets.map((t) => `<option value="${esc(t.target)}">${esc(t.name)}</option>`).join('')}</datalist>`;
    $$('[data-tab]', el).forEach((b) => { b.onclick = () => { tab = b.dataset.tab; find = ''; history.replaceState(null, '', '#/nginx/' + tab); draw(); }; });
    $('#ngDefaults', el).onclick = editDefaults;
    $('#ngConn', el).onclick = () => drawConnect('');
    const ob = $('#ngOld', el);
    if (ob) ob.onclick = () => run(ob, async () => { await call('POST', '/api/nginx/guard', {}); toast('Done'); await again(); });
    const fi = $('#ngFind', el);
    if (fi) fi.oninput = () => { find = fi.value.trim().toLowerCase(); draw(); const x = $('#ngFind', el); x.focus(); x.setSelectionRange(x.value.length, x.value.length); };
    $$('[data-new]', el).forEach((b) => { b.onclick = () => ({ certs: newCert, own: ownCert, lists: () => editList(null) }[b.dataset.new] || (() => edit(b.dataset.new, null)))(); });
    if (tab === 'sites') wireQuick();
    if (tab === 'history') drawHistory();
  }

  // run does something from a button, and shows what went wrong.
  async function run(b, fn) {
    b.disabled = true;
    try { await fn(); } catch (e) { toast(e.message, 'bad'); } finally { b.disabled = false; }
  }

  function wireQuick() {
    const name = $('#ngName', el), to = $('#ngTo', el), suf = $('#ngSuf', el);
    name.oninput = () => { suf.hidden = name.value.includes('.') || name.value.trim() === '@'; };
    to.onchange = () => { const t = targets.find((x) => x.target === to.value); if (t && !name.value) { name.value = t.name.toLowerCase().replace(/[^a-z0-9-]+/g, '-').replace(/^-|-$/g, ''); name.oninput(); name.select(); name.focus(); } };
    $('#ngMore', el).onclick = () => edit('sites', null, { names: name.value, target: to.value });
    $('#ngDef', el).onclick = editDefaults;
    $('#ngQuick', el).onsubmit = (e) => { e.preventDefault(); run($('#ngAdd', el), async () => added('sites', await call('POST', '/api/nginx/hosts/sites', { names: name.value, target: to.value }))); };
  }
  // after adding, it's tried out at once: that's when a missing DNS record shows
  async function added(k, r) {
    if (!r) return;
    toast(`${k === 'ports' ? r.title.replace('port', 'Port') : r.title} is added`);
    await again();
    await check(k, r.id);
  }
  async function check(k, id) {
    checked[k + '/' + id] = { state: 'wait', text: 'Trying it…' };
    draw();
    try { checked[k + '/' + id] = await api('POST', `/api/nginx/hosts/${k}/${id}/check`); } catch (e) { checked[k + '/' + id] = { state: 'bad', text: e.message }; }
    if (!$('.backdrop') && document.activeElement?.tagName !== 'INPUT') draw(); else { const n = $(`.ng-row[data-kind="${k}"][data-id="${id}"]`, el); if (n) n.outerHTML = hostRow(k, d[k].find((x) => x.id === id)); }
  }

  // ---------------------------------------------------------------- the dialogs
  const certSelect = (id, v) => `<select class="inp" id="${id}">${[['auto', 'The one that fits, or a new one'], ...(d.certs || []).map((c) => [String(c.id), c.name + (days(c.until) < 0 ? ' (ran out)' : '')]), ['new', 'A new one, from Let\'s Encrypt'], ['none', 'None: http only']].map(([k, t]) => `<option value="${k}" ${k === v ? 'selected' : ''}>${esc(t)}</option>`).join('')}</select>`;
  const listSelect = (id, v) => `<select class="inp" id="${id}"><option value="0">Anybody</option>${(d.lists || []).map((l) => `<option value="${l.id}" ${l.id === v ? 'selected' : ''}>${esc(l.name)}</option>`).join('')}</select>`;
  const showErr = (dl, e) => { const b = $('.ng-err', dl.el); b.innerHTML = `<div class="err">${esc(e.message)}</div>`; b.scrollIntoView({ block: 'nearest' }); };
  const gateOff = () => (d.gate.ready ? '' : 'disabled');
  const gateText = () => (d.gate.ready ? 'Approve on your phone, a passkey or your password before the site opens. For sites you open in a browser; other apps can\'t get past it.' : 'First enter the two addresses under <a href="#/settings/gateway">Settings → Gateway</a>.');

  function edit(k, x, start = {}) {
    const f = d.defaults, site = k === 'sites', web = k !== 'ports';
    const v = x ? { names: (x.domain_names || []).join(', '), target: site ? aim(x) : k === 'redirects' ? (x.forward_scheme === 'auto' ? '' : x.forward_scheme + '://') + x.forward_domain_name : k === 'ports' ? `${x.forwarding_host}:${x.forwarding_port}` : '',
      cert: x.certificate_id ? String(x.certificate_id) : 'none', ssl: x.ssl_forced, http2: x.http2_support, hsts: x.hsts_enabled, hstsSub: x.hsts_subdomains, websockets: x.allow_websocket_upgrade, exploits: x.block_exploits, cache: x.caching_enabled, proto: x.trust_forwarded_proto,
      list: x.access_list_id || 0, guard: x.guard?.on, advanced: x.advanced_config || '', locations: x.locations || [], status: x.forward_http_code, keepPath: x.preserve_path, port: x.incoming_port, tcp: x.tcp_forwarding, udp: x.udp_forwarding }
      : { names: '', target: '', ...f, guard: f.guard && d.gate.ready, advanced: site ? f.advanced || '' : '', locations: [], status: 301, keepPath: true, port: '', tcp: true, udp: false, ...start };
    if (x && v.ssl === false && !x.certificate_id) { v.ssl = f.ssl; v.http2 = f.http2; } // off because there's no certificate: the default, once it has one
    const loc = (l) => `<div class="row ng-loc" data-text="${esc(l.advanced_config || '')}" data-list="${l.access_list_id || 0}"><input class="inp" data-p placeholder="/api" value="${esc(l.path || '')}" aria-label="Path" autocapitalize="off" spellcheck="false"><span>→</span><input class="inp" data-t placeholder="192.168.1.10:9000" list="ngTargets" value="${esc(l.forward_host ? aim(l) + (l.forward_path || '') : '')}" aria-label="Goes to" autocapitalize="off" spellcheck="false"><button class="btn sm" type="button" data-rm aria-label="Remove">✕</button></div>`;
    const dl = dialog(`<div class="body"><h3>${x ? 'Edit ' + esc(x.title) : { sites: 'Add a site', redirects: 'Add a redirect', ports: 'Open a port', closed: 'Close a name' }[k]}</h3>
      ${web ? `<label class="f"><span>${k === 'sites' ? 'Name, or several with commas' : 'Names'}</span><input class="inp" id="neNames" ${k === 'sites' ? 'data-ah="newSite"' : ''} value="${esc(v.names)}" placeholder="${f.domain ? `films, or films.${esc(f.domain)}` : 'films.example.com'}" autocapitalize="off" spellcheck="false"></label>` : `<label class="f"><span>Port that opens</span><input class="inp" id="nePort" value="${esc(v.port)}" inputmode="numeric" placeholder="25565"></label>`}
      ${k === 'closed' ? '' : `<label class="f"><span>${k === 'redirects' ? 'Sends people to' : 'Goes to'}</span><input class="inp" id="neTo" ${k === 'redirects' ? '' : 'data-ah="goes"'} value="${esc(v.target)}" ${k === 'redirects' ? 'placeholder="https://www.example.com"' : `list="ngTargets" placeholder="${esc(f.host || '192.168.1.10')}:7878"`} autocapitalize="off" spellcheck="false"></label>${site ? '<p class="dim small ng-hint">RaidPilot finds out by itself whether it\'s http or https, unless you write it in front.</p>' : ''}`}
      ${k === 'ports' ? `<div class="row ng-two">${sw('neTcp', v.tcp, 'TCP')}${sw('neUdp', v.udp, 'UDP')}</div>` : `<label class="f"><span>Certificate</span>${certSelect('neCert', v.cert)}</label>`}
      ${site ? `<label class="f"><span>Who gets in</span>${listSelect('neList', v.list)}</label>${sw('neGuard', v.guard, 'Behind RaidPilot\'s sign-in', gateText(), x?.own ? 'disabled' : gateOff())}` : ''}
      ${k === 'redirects' ? `<label class="f"><span>Kind</span><select class="inp" id="neStatus">${[[301, 'For good (301)'], [302, 'For now (302)'], [307, 'For now, forms too (307)'], [308, 'For good, forms too (308)']].map(([n, t]) => `<option value="${n}" ${n === v.status ? 'selected' : ''}>${t}</option>`).join('')}</select></label>${sw('neKeep', v.keepPath, 'Keep the rest of the address', 'example.com/films goes to the new address with /films')}` : ''}
      ${web ? sw('neSsl', v.ssl, 'Always https', 'Sends http visitors to https') : ''}
      ${site ? sw('neWs', v.websockets, 'WebSockets', 'Many apps need it to show changes at once') : ''}
      ${web ? `<details class="ng-more"><summary>More</summary>
        ${sw('neH2', v.http2, 'HTTP/2', 'Pages with many parts load faster')}${sw('neHsts', v.hsts, 'HSTS', 'Browsers remember to use only https here. Hard to take back')}${sw('neHstsSub', v.hstsSub, 'HSTS for the names below it too')}
        ${k !== 'closed' ? sw('neEx', v.exploits, 'Block common attacks', 'Refuses addresses that attacks often use. A few apps, Unraid among them, don\'t work with it') : ''}
        ${site ? sw('neCache', v.cache, 'Keep pictures and scripts for a while', 'Less work for the app; its updates may show later') + (x && x.trust_forwarded_proto === undefined ? '' : sw('neProto', v.proto, 'Another proxy in front is trusted', 'Believes it when it says a visitor came by https')) + `
        <h4>Paths that go somewhere else</h4><div id="neLocs">${v.locations.map(loc).join('')}</div><button class="btn sm" type="button" id="neLoc">Add a path</button>` : ''}
        <label class="f ng-text"><span>Text for nginx (it asks for your code)</span><textarea class="inp mono" id="neText" rows="4" autocapitalize="off" spellcheck="false" placeholder="client_max_body_size 0;">${esc(v.advanced)}</textarea></label></details>` : ''}
      <div class="ng-err" role="alert"></div></div>
      <div class="foot"><button class="btn primary" id="neOk">${x ? 'Save' : 'Add it'}</button><button class="btn" data-close>Cancel</button></div>`);
    const q = (id) => $(id, dl.el), on = (id) => q(id)?.checked, val = (id) => q(id)?.value;
    if (!x) (q('#neNames') || q('#nePort')).focus();
    const addLoc = q('#neLoc');
    if (addLoc) { addLoc.onclick = () => { q('#neLocs').insertAdjacentHTML('beforeend', loc({})); $('#neLocs .ng-loc:last-child [data-p]', dl.el).focus(); }; q('#neLocs').onclick = (e) => { if (e.target.closest('[data-rm]')) e.target.closest('.ng-loc').remove(); }; }
    q('#neOk').onclick = () => {
      const b = q('#neOk');
      b.disabled = true;
      const locs = site ? $$('.ng-loc', dl.el).map((n) => ({ path: $('[data-p]', n).value, target: $('[data-t]', n).value, advanced: n.dataset.text, list: +n.dataset.list })) : undefined;
      const body = { names: val('#neNames'), target: val('#neTo'), cert: val('#neCert'), ssl: on('#neSsl'), http2: on('#neH2'), hsts: on('#neHsts'), hstsSub: on('#neHstsSub'), websockets: on('#neWs'), exploits: on('#neEx'), cache: on('#neCache'), proto: on('#neProto'),
        guard: site && !q('#neGuard').disabled ? on('#neGuard') : undefined, list: site ? +val('#neList') : undefined, advanced: val('#neText'), locations: locs, status: k === 'redirects' ? +val('#neStatus') : undefined, keepPath: on('#neKeep'),
        port: k === 'ports' ? +val('#nePort') || 0 : undefined, tcp: on('#neTcp'), udp: on('#neUdp') };
      call(x ? 'PUT' : 'POST', `/api/nginx/hosts/${k}${x ? '/' + x.id : ''}`, body).then(async (r) => {
        if (!r) return;
        dl.close();
        if (!x) { if (tab !== k) tab = k; return added(k, r); }
        delete checked[k + '/' + x.id];
        toast('Saved');
        await again();
      }).catch((e) => showErr(dl, e)).finally(() => { b.disabled = false; });
    };
  }

  function editDefaults() {
    const f = d.defaults, u = d.unknown;
    const dl = dialog(`<div class="body"><h3>What a new site gets</h3>
      <p class="muted small" style="margin-top:0">Sites there are now stay as they are.</p>
      <div class="row ng-two"><label class="f grow"><span>Your domain</span><input class="inp" id="ndDom" data-ah="domain" value="${esc(f.domain)}" placeholder="example.com" autocapitalize="off" spellcheck="false"></label>
        <label class="f grow"><span>Your server, for a port alone</span><input class="inp" id="ndHost" data-ah="serverIp" value="${esc(f.host)}" placeholder="192.168.1.10" autocapitalize="off" spellcheck="false"></label></div>
      <label class="f"><span>Certificate</span>${certSelect('ndCert', f.cert)}</label>
      <label class="f"><span>Who gets in</span>${listSelect('ndList', f.list)}</label>
      ${sw('ndGuard', f.guard, 'Behind RaidPilot\'s sign-in', gateText(), gateOff())}
      ${sw('ndSsl', f.ssl, 'Always https')}${sw('ndH2', f.http2, 'HTTP/2')}${sw('ndWs', f.websockets, 'WebSockets')}${sw('ndEx', f.exploits, 'Block common attacks')}${sw('ndCache', f.cache, 'Keep pictures and scripts for a while')}
      ${sw('ndHsts', f.hsts, 'HSTS', 'Browsers remember to use only https here. Hard to take back')}${sw('ndHstsSub', f.hstsSub, 'HSTS for the names below it too')}
      <label class="f ng-text"><span>Text for nginx, in every new site</span><textarea class="inp mono" id="ndText" rows="3" autocapitalize="off" spellcheck="false" placeholder="client_max_body_size 0;">${esc(f.advanced || '')}</textarea></label>
      ${u ? `<h4>Names that aren't one of your sites</h4><label class="f"><span>Show</span><select class="inp" id="ndUnk">${[['congratulations', 'Nginx Proxy Manager\'s own page'], ['404', '"Not found"'], ['444', 'Nothing: no answer at all'], ['redirect', 'Another address'], ...(u.value === 'html' ? [['html', 'Your own page']] : [])].map(([k, t]) => `<option value="${k}" ${k === u.value ? 'selected' : ''}>${esc(t)}</option>`).join('')}</select></label>
      <label class="f" id="ndToBox"><span>Which address</span><input class="inp" id="ndTo" value="${esc(u.redirect || '')}" placeholder="https://example.com"></label>` : ''}
      <div class="ng-err" role="alert"></div></div>
      <div class="foot"><button class="btn primary" id="ndOk">Save</button><button class="btn" data-close>Cancel</button></div>`);
    const q = (id) => $(id, dl.el), on = (id) => q(id).checked;
    if (u) { const unk = q('#ndUnk'), show = () => { q('#ndToBox').hidden = unk.value !== 'redirect'; }; unk.onchange = show; show(); }
    q('#ndOk').onclick = async () => {
      const b = q('#ndOk');
      b.disabled = true;
      try {
        const r = await call('PUT', '/api/nginx/defaults', { domain: q('#ndDom').value, host: q('#ndHost').value, cert: q('#ndCert').value, list: +q('#ndList').value, guard: on('#ndGuard'), ssl: on('#ndSsl'), http2: on('#ndH2'), websockets: on('#ndWs'), exploits: on('#ndEx'), cache: on('#ndCache'), hsts: on('#ndHsts'), hstsSub: on('#ndHstsSub'), advanced: q('#ndText').value });
        if (!r) { b.disabled = false; return; }
        if (u && (q('#ndUnk').value !== u.value || q('#ndUnk').value === 'redirect' && q('#ndTo').value !== (u.redirect || ''))) await call('PUT', '/api/nginx/unknown', { value: q('#ndUnk').value, redirect: q('#ndTo').value, html: u.html || '' });
        dl.close(); toast('Saved'); await again();
      } catch (e) { showErr(dl, e); b.disabled = false; }
    };
  }

  async function newCert() {
    const dom = d.defaults.domain;
    const dl = dialog(`<div class="body"><h3>New certificate</h3>
      <label class="f"><span>Names, with commas</span><input class="inp" id="ncNames" value="${dom ? `*.${esc(dom)}, ${esc(dom)}` : ''}" placeholder="*.example.com, example.com" autocapitalize="off" spellcheck="false"></label>
      <label class="f"><span>How Let's Encrypt sees that they're yours</span><select class="inp" id="ncDns"><option value="">It opens the site (port 80 has to reach nginx)</option></select></label>
      <div id="ncDnsBox"><label class="f"><span>Key from your DNS provider</span><textarea class="inp mono" id="ncKey" rows="3" autocapitalize="off" autocomplete="off" spellcheck="false"></textarea></label>
        <label class="f"><span>Seconds to wait for the DNS change (empty: as usual)</span><input class="inp" id="ncWait" inputmode="numeric"></label>
        <p class="dim small">Nginx Proxy Manager keeps the key, to renew the certificate. RaidPilot doesn't.</p></div>
      <p class="dim small" id="ncStar">A name with * needs your DNS provider: choose it above.</p>
      <div class="ng-err" role="alert"></div></div>
      <div class="foot"><button class="btn primary" id="ncOk">Get it</button><button class="btn" data-close>Cancel</button></div>`);
    const q = (id) => $(id, dl.el), sel = q('#ncDns');
    let dns = [];
    const show = () => { const p = dns.find((x) => x.id === sel.value); q('#ncDnsBox').hidden = !p; q('#ncStar').hidden = !!p || !q('#ncNames').value.includes('*'); if (p) q('#ncKey').value = p.credentials; };
    sel.onchange = show; q('#ncNames').oninput = () => { q('#ncStar').hidden = !!sel.value || !q('#ncNames').value.includes('*'); }; show();
    q('#ncOk').onclick = async () => {
      const b = q('#ncOk');
      b.disabled = true;
      try { if (await call('POST', '/api/nginx/certs', { names: q('#ncNames').value, dns: sel.value, credentials: sel.value ? q('#ncKey').value : '', wait: +q('#ncWait').value || 0 })) { dl.close(); toast('The certificate is there'); await again(); } } catch (e) { showErr(dl, e); }
      b.disabled = false;
    };
    try { dns = (await api('GET', '/api/nginx/dns')).dns; sel.insertAdjacentHTML('beforeend', `<optgroup label="Through your DNS provider">${dns.map((p) => `<option value="${esc(p.id)}">${esc(p.name)}</option>`).join('')}</optgroup>`); } catch (e) { showErr(dl, e); }
  }
  function ownCert() {
    const dl = dialog(`<div class="body"><h3>Add your own certificate</h3>
      <label class="f"><span>Name</span><input class="inp" id="noName" placeholder="Cloudflare origin"></label>
      ${[['noCert', 'Certificate', 'CERTIFICATE'], ['noKey', 'Its key', 'PRIVATE KEY'], ['noChain', 'Certificates in between (if you got any)', 'CERTIFICATE']].map(([id, t, w]) => `<label class="f"><span>${t}</span><textarea class="inp mono" id="${id}" rows="3" placeholder="-----BEGIN ${w}-----" autocomplete="off" spellcheck="false"></textarea></label>`).join('')}
      <div class="ng-err" role="alert"></div></div><div class="foot"><button class="btn primary" id="noOk">Add it</button><button class="btn" data-close>Cancel</button></div>`);
    const q = (id) => $(id, dl.el);
    q('#noOk').onclick = async () => { try { if (await call('POST', '/api/nginx/certs', { name: q('#noName').value, cert: q('#noCert').value, key: q('#noKey').value, chain: q('#noChain').value })) { dl.close(); toast('Added'); await again(); } } catch (e) { showErr(dl, e); } };
  }

  function editList(l) {
    const user = (u) => `<div class="row ng-loc" data-user><input class="inp" data-u placeholder="Name" value="${esc(u.username || '')}" aria-label="Name" autocapitalize="off" autocomplete="off"><input class="inp" data-w type="password" placeholder="${u.username ? 'Password stays' : 'Password'}" aria-label="Password" autocomplete="new-password"><button class="btn sm" type="button" data-rm aria-label="Remove">✕</button></div>`;
    const addr = (c) => `<div class="row ng-loc" data-addr><select class="inp" aria-label="Allowed or not"><option value="allow">Let in</option><option value="deny" ${c.directive === 'deny' ? 'selected' : ''}>Keep out</option></select><input class="inp" placeholder="192.168.1.0/24" value="${esc(c.address || '')}" aria-label="Address" autocapitalize="off" spellcheck="false"><button class="btn sm" type="button" data-rm aria-label="Remove">✕</button></div>`;
    const dl = dialog(`<div class="body"><h3>${l ? 'Edit ' + esc(l.name) : 'New access list'}</h3>
      <label class="f"><span>Name</span><input class="inp" id="nlName" value="${esc(l?.name || '')}" placeholder="Only at home"></label>
      <h4>Addresses</h4><div id="nlAddrs">${(l?.clients?.length ? l.clients : [{}]).map(addr).join('')}</div><button class="btn sm" type="button" id="nlAddr">Add an address</button><p class="dim small">Everybody else is kept out. Behind Cloudflare's orange cloud nginx may see Cloudflare's address instead of the visitor's.</p>
      <h4>Names with a password</h4><div id="nlUsers">${(l?.items || []).map(user).join('')}</div><button class="btn sm" type="button" id="nlUser">Add a name</button>
      ${sw('nlAny', l?.satisfy_any, 'One of the two is enough', 'Off: with a name, the address has to be right as well')}${sw('nlPass', l?.pass_auth, 'Tell the app the name and password too')}
      <div class="ng-err" role="alert"></div></div><div class="foot"><button class="btn primary" id="nlOk">Save</button><button class="btn" data-close>Cancel</button></div>`);
    const q = (id) => $(id, dl.el);
    q('#nlAddr').onclick = () => q('#nlAddrs').insertAdjacentHTML('beforeend', addr({}));
    q('#nlUser').onclick = () => q('#nlUsers').insertAdjacentHTML('beforeend', user({}));
    dl.el.addEventListener('click', (e) => { if (e.target.closest('[data-rm]')) e.target.closest('.ng-loc').remove(); });
    q('#nlOk').onclick = async () => {
      const body = { name: q('#nlName').value, satisfy_any: q('#nlAny').checked, pass_auth: q('#nlPass').checked, items: $$('[data-user]', dl.el).map((n) => ({ username: $('[data-u]', n).value, password: $('[data-w]', n).value })), clients: $$('[data-addr]', dl.el).map((n) => ({ directive: $('select', n).value, address: $('input', n).value })) };
      try { if (await call(l ? 'PUT' : 'POST', '/api/nginx/lists' + (l ? '/' + l.id : ''), body)) { dl.close(); toast('Saved'); await again(); } } catch (e) { showErr(dl, e); }
    };
  }

  async function drawHistory() {
    const box = $('#ngHist', el), words = (l) => [...new Set((l || []).map((f) => NG_FIELDS[f] || f))].join(', ');
    box.innerHTML = `<h2>What RaidPilot can put back</h2><div class="cards">${d.undo.map((u) => `<div class="setting ng-row" data-undo="${esc(u.id)}"><div class="txt"><b>${esc(u.title)}</b><span>${u.what === 'deleted' ? 'Deleted' : 'Changed: ' + esc(words(u.changed))} · ${ago(u.at)} · ${esc(u.by)}</span></div><div class="row ng-btns"><button class="btn sm" data-do="undo">${u.what === 'deleted' ? 'Bring it back' : 'Put it back'}</button></div></div>`).join('') || '<p class="empty">Nothing yet. Changes and deletions from this page can be undone here.</p>'}</div>
      <h2>Everything that changed in Nginx Proxy Manager</h2><div id="ngAudit"><span class="spin"></span></div>`;
    const kinds = { 'proxy-host': 'Site', 'redirection-host': 'Redirect', stream: 'Port', 'dead-host': 'Closed name', certificate: 'Certificate', 'access-list': 'Access list', user: 'User', setting: 'Setting' };
    let h;
    try { h = (await api('GET', '/api/nginx/history')).history; } catch (e) { $('#ngAudit', el).innerHTML = `<div class="note">${esc(e.message)}</div>`; return; }
    const a = $('#ngAudit', el);
    if (a) a.innerHTML = h.length ? `<table class="t"><tr><th>When</th><th>What</th><th>By</th></tr>${h.map((x) => `<tr><td class="small">${when(x.at)}</td><td>${esc(kinds[x.type] || x.type)} ${esc(x.what)} ${esc(x.action)}</td><td>${esc(x.by)}</td></tr>`).join('')}</table>` : '<p class="muted">Nothing.</p>';
  }

  el.addEventListener('change', (e) => {
    const c = e.target.closest('[data-do="turn"]');
    if (!c) return;
    const n = c.closest('.ng-row'), { kind, id } = n.dataset;
    c.disabled = true;
    call('POST', `/api/nginx/hosts/${kind}/${id}/${c.checked ? 'on' : 'off'}`).then(async (r) => { if (r) toast(`${r.title} is ${r.enabled ? 'on' : 'off'}`); delete checked[kind + '/' + id]; await again(); }).catch((x) => { toast(x.message, 'bad'); draw(); });
  });
  el.addEventListener('click', (e) => {
    const b = e.target.closest('button[data-do]'), n = b?.closest('.ng-row');
    if (!n) return;
    const { kind, id } = n.dataset, x = kind && d[kind].find((o) => o.id === +id);
    const crt = n.dataset.cert && cert(+n.dataset.cert), l = n.dataset.list && list(+n.dataset.list);
    const doing = {
      edit: () => edit(kind, x),
      check: () => check(kind, x.id),
      delete: async () => { if (await confirmBox(`Delete ${x.title}?`, `This ${NG_ONE[kind]} stops working at once. You can bring it back under History.`, 'Delete', true) && await call('DELETE', `/api/nginx/hosts/${kind}/${id}`)) { toast('Deleted. You can bring it back under History'); await again(); } },
      undo: async () => { const r = await call('POST', '/api/nginx/undo/' + n.dataset.undo); if (r) { toast(`${r.title} is as it was`); await again(); } },
      usecert: async () => { await api('PUT', '/api/nginx/defaults', { ...d.defaults, cert: String(crt.id) }); toast('New sites get this certificate'); await again(); },
      renew: async () => { if (await call('POST', `/api/nginx/certs/${crt.id}/renew`)) { toast('Renewed'); await again(); } },
      delcert: async () => { if (await confirmBox(`Delete ${crt.name}?`, 'It can\'t be brought back, but you can make a new one.', 'Delete', true) && await call('DELETE', '/api/nginx/certs/' + crt.id)) { toast('Deleted'); await again(); } },
      editlist: () => editList(l),
      dellist: async () => { if (await confirmBox(`Delete ${l.name}?`, 'Its passwords can\'t be brought back.', 'Delete', true) && await call('DELETE', '/api/nginx/lists/' + l.id)) { toast('Deleted'); await again(); } },
    }[b.dataset.do];
    if (doing) run(b, async () => doing());
  });

  await again();
  // Another page can ask for a new site: its box opens, filled in.
  const wish = sessionStorage.getItem('s71.nginx.new');
  sessionStorage.removeItem('s71.nginx.new');
  if (wish && d.set && d.sites && !pg.dead) edit('sites', null, JSON.parse(wish));
  if (d.set) api('GET', '/api/nginx/targets').then((r) => { targets = r.targets; const t = $('#ngTargets', el); if (t) t.innerHTML = targets.map((x) => `<option value="${esc(x.target)}">${esc(x.name)}</option>`).join(''); }).catch(() => {});
  every(pg, 60000, () => { if (!$('.backdrop') && d.sites && !$('#ngConnect', el) && !['INPUT', 'TEXTAREA'].includes(document.activeElement?.tagName) && !$('#ngName', el)?.value && !$('#ngTo', el)?.value && tab !== 'history') again().catch(() => {}); });
}
