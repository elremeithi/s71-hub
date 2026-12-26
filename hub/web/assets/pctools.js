'use strict';
// Tools, Windows & Linux (pctools.go): apps, settings, a checklist and installer files for setting
// up a new PC. The Android side is in phoneapps.js. Shown by hub.js, whose helpers it uses.

// What is ticked, for the next script. This browser remembers it.
const PT = {
  d: null, // the hub's answer
  pick: { os: 'windows', distro: 'ubuntu', flatpakFirst: false, apps: [], tweaks: {}, set: '', pc: '' },
  q: '', showHidden: false, showNone: false, edit: false,
  load() { try { Object.assign(PT.pick, JSON.parse(localStorage.getItem('s71.pctools') || '{}')); } catch { /* start again */ } },
  save() { localStorage.setItem('s71.pctools', JSON.stringify(PT.pick)); },
};
PT.load();
const PT_DISTROS = { debian: 'Debian', ubuntu: 'Ubuntu, Mint, Pop!_OS', fedora: 'Fedora', arch: 'Arch, Manjaro', flatpak: 'Any other, Flatpak only' };
const ptOS = (os) => ({ windows: 'Windows', linux: 'Linux', both: 'Both' }[os] || os);

function ptCopy(text) {
  const done = () => toast('Copied');
  if (navigator.clipboard) { navigator.clipboard.writeText(text).then(done, (e) => toast(e.message, 'bad')); return; }
  const t = document.createElement('textarea'); // over plain http browsers have no clipboard access
  t.value = text; t.style.position = 'fixed'; t.style.opacity = '0';
  document.body.appendChild(t); t.select();
  try { document.execCommand('copy'); done(); } catch { toast('Copy it by hand', 'bad'); }
  t.remove();
}

// ---------- the code, before anything that changes what PCs run ----------

function ptAskCode(kind) {
  const totp = kind !== 'password';
  return new Promise((res) => {
    const d = dialog(`<form><div class="body"><h3>${totp ? 'Enter your code' : 'Enter your password'}</h3>
      <p class="muted">What is kept here runs on your PCs, often as administrator. The hub asks once, then not again for 15 minutes in this browser.</p>
      <label class="f"><span>${totp ? '6-digit code from your authenticator app' : 'The password you sign in to the hub with'}</span>
        <input class="inp" id="ptCode" ${totp ? 'inputmode="numeric" autocomplete="one-time-code"' : 'type="password" autocomplete="current-password"'}></label><div class="err hidden"></div></div>
      <div class="foot"><button class="btn primary">Continue</button><button class="btn" type="button" data-close>Cancel</button></div></form>`);
    const inp = $('#ptCode', d.el), err = $('.err', d.el);
    inp.focus();
    d.el.parentNode.addEventListener('click', (e) => { if (e.target.closest('[data-close]') || e.target === d.el.parentNode) res(false); });
    $('form', d.el).onsubmit = async (e) => {
      e.preventDefault();
      const b = $('.btn.primary', d.el);
      b.disabled = true;
      try { await api('POST', '/api/pctools/unlock', { code: inp.value.trim() }); d.close(); res(true); } catch (x) { err.textContent = x.message; err.classList.remove('hidden'); inp.select(); } finally { b.disabled = false; }
    };
  });
}
// ptWithCode calls the hub, and asks for the code when the hub wants it first. Restoring a backup
// uses it too.
async function ptWithCode(call) {
  for (;;) {
    try { return await call(); } catch (e) {
      if (!e.data?.needCode) throw e;
      if (!(await ptAskCode(e.data.code))) throw Object.assign(new Error('Nothing was changed: the code is needed for this'), { status: 403 });
    }
  }
}
const ptDo = (method, path, body, raw) => ptWithCode(() => api(method, '/api/pctools' + path, body, raw));
// ptForm: a dialog whose Save button sends it; the dialog stays open, with the reason, when that fails.
function ptForm(title, html, onSave, { ok = 'Save', more = '', wide = false } = {}) {
  const d = dialog(`<form><div class="body"><h3>${esc(title)}</h3>${html}<div class="err hidden"></div></div>
    <div class="foot">${more}<button class="btn primary">${esc(ok)}</button><button class="btn" type="button" data-close>Cancel</button></div></form>`, { wide });
  $('form', d.el).onsubmit = async (e) => {
    e.preventDefault();
    const b = $('.btn.primary', d.el), err = $('.err', d.el);
    b.disabled = true;
    try { await onSave((id) => { const f = $('#' + id, d.el); return f.type === 'checkbox' ? f.checked : f.value; }); d.close(); } catch (x) { err.textContent = x.message; err.classList.remove('hidden'); err.scrollIntoView({ block: 'nearest' }); } finally { b.disabled = false; }
  };
  return d;
}

// ---------- the page ----------

async function pagePCTools(el, pg, sub) {
  const android = sub === 'android';
  el.innerHTML = `<h1>Tools</h1><p class="sub">Set up a new PC, or a new phone, from one place.</p>
    <div class="pt-seg pt-kind" role="tablist" aria-label="Tools for">${[['', 'Windows & Linux'], ['android', 'Android']].map(([k, n]) => `<button role="tab" data-kind="${k}" aria-selected="${(k === 'android') === android}" class="${(k === 'android') === android ? 'on' : ''}">${esc(n)}</button>`).join('')}</div><div id="ptSide"></div>`;
  $$('[data-kind]', el).forEach((b) => { b.onclick = () => { location.hash = b.dataset.kind ? '#/pctools/android' : '#/pctools'; }; });
  return (android ? pageAndroidTools : pagePCSetup)($('#ptSide', el), pg, sub);
}

async function pagePCSetup(el, pg, sub) {
  const tabs = { apps: 'Apps', settings: 'Settings', checklist: 'Checklist', files: 'Installer files' };
  const tab = tabs[sub] ? sub : 'apps';
  const load = async () => { PT.d = await api('GET', '/api/pctools'); };
  await load();
  if (pg.dead) return;
  if (PT.pick.set && !PT.d.sets.some((s) => s.id === PT.pick.set)) PT.pick.set = '';
  el.innerHTML = `<div class="lg-tabs" role="tablist">${Object.entries(tabs).map(([k, n]) => `<button role="tab" aria-selected="${k === tab}" class="${k === tab ? 'on' : ''}" data-tab="${k}">${n}</button>`).join('')}</div><div id="ptBody"></div>`;
  $$('[data-tab]', el).forEach((b) => { b.onclick = () => { location.hash = '#/pctools/' + b.dataset.tab; }; });
  const body = $('#ptBody', el);
  const again = async () => { await load(); if (!pg.dead) draw(); };
  const draw = () => ({ apps: ptApps, settings: ptSettings, checklist: ptChecklist, files: ptFiles }[tab])(body, pg, again);
  draw();
  // says when a one-time link was used, while one is waiting
  every(pg, 5000, async () => {
    if (!PT.d.links.some((l) => !l.used && new Date(l.expires) > Date.now())) return;
    const now = (await api('GET', '/api/pctools').catch(() => PT.d)).links;
    for (const l of now) if (l.used && PT.d.links.some((x) => x.id === l.id && !x.used)) toast(`${l.by} fetched the script`);
    PT.d.links = now;
    const box = $('#ptLinks', el);
    if (box) { box.innerHTML = ptLinks(); ptWireLinks(el, again); }
  });
}

// ---------- Windows or Linux, sets, and the bar at the bottom ----------

const ptTweaks = () => PT.d.tweaks.filter((t) => t.os === PT.pick.os);
const ptTicked = () => {
  const apps = PT.d.apps.filter((a) => PT.pick.apps.includes(a.id)), tweaks = ptTweaks().filter((t) => PT.pick.tweaks[t.id]);
  return { apps, tweaks, can: apps.filter((a) => ptHow(a)) };
};
// ptHow says how an app is installed on the PC picked above, as pcApp.how does on the hub; '' when it can't be.
function ptHow(a) {
  const p = PT.pick;
  if (p.os === 'windows') return a.winget ? 'winget: ' + a.winget : '';
  const apt = p.distro === 'ubuntu' && a.ubuntu ? a.ubuntu.replace(/^-$/, '') : a.apt;
  const [kind, pk] = { debian: ['apt', a.apt], ubuntu: ['apt', apt], fedora: ['dnf', a.dnf], arch: ['pacman', a.pacman] }[p.distro] || ['', ''];
  if (a.flatpak && (!pk || p.flatpakFirst)) return 'Flatpak: ' + a.flatpak;
  return pk ? kind + ': ' + pk : '';
}
const ptWhere = () => (PT.pick.os === 'windows' ? 'winget' : PT.pick.distro === 'flatpak' ? 'Flathub' : PT_DISTROS[PT.pick.distro].split(',')[0] + '\'s packages or Flathub');
const ptAsk = (undo) => {
  const { apps, tweaks } = ptTicked(), p = PT.pick;
  return { title: PT.d.sets.find((s) => s.id === p.set)?.name || '', undo: !!undo, os: p.os, distro: p.distro, flatpakFirst: p.flatpakFirst,
    apps: apps.map((a) => a.id), tweaks: tweaks.map((t) => ({ id: t.id, values: ptValues(t) })) };
};
// ptValues: what was typed or picked for a setting; the browser's own time zone unless another was picked.
function ptValues(t) {
  const v = { ...(PT.pick.tweaks[t.id]?.values || {}) };
  for (const p of t.params || []) if (v[p.id] === undefined) v[p.id] = p.default || (p.type === 'zone' ? ptZone() : '');
  return v;
}
const ptZone = () => { const z = Intl.DateTimeFormat().resolvedOptions().timeZone; return PT.d.zones.includes(z) ? z : ''; };

function ptHead(redraw) {
  const p = PT.pick, sets = PT.d.sets;
  return {
    html: `<div class="row pt-head">
      <div class="pt-seg" role="group" aria-label="The new PC runs">${['windows', 'linux'].map((o) => `<button data-os="${o}" class="${p.os === o ? 'on' : ''}" aria-pressed="${p.os === o}">${ptOS(o)}</button>`).join('')}</div>
      ${p.os === 'linux' ? `<select class="inp" id="ptDistro" aria-label="Distribution">${Object.entries(PT_DISTROS).map(([k, n]) => `<option value="${k}" ${p.distro === k ? 'selected' : ''}>${n}</option>`).join('')}</select>
        ${p.distro !== 'flatpak' ? `<label class="radio small"><input type="checkbox" id="ptFlat" ${p.flatpakFirst ? 'checked' : ''}>Flatpak where there is one</label>` : ''}` : ''}
      <select class="inp" id="ptSet" aria-label="Saved set"><option value="">${sets.length ? 'Load a saved set…' : 'No saved sets yet'}</option>${sets.map((s) => `<option value="${esc(s.id)}" ${s.id === p.set ? 'selected' : ''}>${esc(s.name)} (${ptOS(s.os)})</option>`).join('')}</select>
      ${p.set ? '<button class="btn sm" id="ptSetSave">Save changes</button><button class="btn sm danger" id="ptSetDel">Delete set</button>' : ''}</div>`,
    wire(el, again) {
      $$('[data-os]', el).forEach((b) => { b.onclick = () => { if (p.os !== b.dataset.os) { p.os = b.dataset.os; p.set = ''; PT.save(); redraw(); } }; });
      const ds = $('#ptDistro', el); if (ds) ds.onchange = () => { p.distro = ds.value; PT.save(); redraw(); };
      const fl = $('#ptFlat', el); if (fl) fl.onchange = () => { p.flatpakFirst = fl.checked; PT.save(); redraw(); };
      $('#ptSet', el).onchange = (e) => {
        const s = sets.find((x) => x.id === e.target.value);
        p.set = s ? s.id : '';
        if (s) { p.os = s.os; p.distro = s.distro || p.distro; p.flatpakFirst = !!s.flatpakFirst; p.apps = [...s.apps]; p.tweaks = Object.fromEntries(s.tweaks.map((t) => [t.id, { values: t.values || {} }])); }
        PT.save(); redraw();
      };
      const sv = $('#ptSetSave', el); if (sv) sv.onclick = async () => { const a = ptAsk(); try { await ptDo('PUT', '/sets/' + p.set, { ...a, name: a.title }); toast('Saved'); again(); } catch (e) { toast(e.message, 'bad'); } };
      const del = $('#ptSetDel', el); if (del) del.onclick = async () => {
        if (!(await confirmBox('Delete this set?', 'Only the list goes: the apps and settings stay.', 'Delete', true))) return;
        try { await ptDo('DELETE', '/sets/' + p.set); p.set = ''; PT.save(); again(); } catch (e) { toast(e.message, 'bad'); }
      };
    },
  };
}

// The bar: how much is ticked, and what to do with it.
function ptBar(el, again) {
  const { apps, tweaks, can } = ptTicked(), n = apps.length + tweaks.length;
  let bar = $('.pt-bar', el);
  if (!bar) { bar = document.createElement('div'); bar.className = 'pt-bar'; el.appendChild(bar); }
  const count = (k, one) => `${k} ${one}${k === 1 ? '' : 's'}`;
  bar.innerHTML = `<div class="txt"><b>${n ? [apps.length ? count(apps.length, 'app') : '', tweaks.length ? count(tweaks.length, 'setting') : ''].filter(Boolean).join(', ') + ' ticked' : 'Nothing ticked yet'}</b>
      <span class="small muted">${n && can.length < apps.length ? `${apps.length - can.length} ${apps.length - can.length === 1 ? 'isn\'t' : 'aren\'t'} in ${ptWhere()} and will be left out` : n ? 'One script for all of it' : 'Tick apps here and settings under Settings'}</span></div>
    <button class="btn primary" data-b="see" ${n ? '' : 'disabled'}>See the script</button><button class="btn" data-b="set" ${n ? '' : 'disabled'}>Save as a set</button><button class="btn link" data-b="clear" ${n ? '' : 'disabled'}>Clear</button>`;
  bar.onclick = async (e) => {
    const b = e.target.closest('[data-b]')?.dataset.b;
    if (b === 'see') ptScript(again);
    if (b === 'clear') { PT.pick.apps = []; PT.pick.tweaks = {}; PT.pick.set = ''; PT.save(); again(); }
    if (b === 'set') {
      ptForm('Save as a set', `<p class="muted">Keeps what is ticked now under a name, for the next PC.</p><label class="f"><span>Name</span><input class="inp" id="ptSetName" maxlength="60" placeholder="Work laptop"></label>`, async (v) => {
        const r = await ptDo('POST', '/sets', { ...ptAsk(), name: v('ptSetName') });
        PT.pick.set = r.id; PT.save(); toast('Saved'); again();
      });
      $('#ptSetName').focus();
    }
  };
}

// ---------- the script ----------

async function ptScript(again, undo = false) {
  const win = PT.pick.os === 'windows', shell = win ? 'PowerShell' : 'a terminal';
  let s, err = '';
  try { s = await ptDo('POST', '/script', ptAsk(undo)); } catch (e) { err = e.message; }
  const { tweaks } = ptTicked();
  if (!s && !undo) { toast(err, 'bad'); return; }
  const admin = win && tweaks.some((t) => (undo ? t.admin || t.undoAdmin : t.admin));
  const row = (title, text, btn) => `<div class="setting"><div class="txt"><b>${title}</b><span>${text}</span></div>${btn}</div>`;
  const d = dialog(`<div class="body"><h3>${win ? 'PowerShell script' : 'Shell script for ' + esc(PT_DISTROS[PT.pick.distro])}</h3>
    ${tweaks.length ? `<div class="lg-tabs"><button data-u="" class="${undo ? '' : 'on'}">Set up</button><button data-u="1" class="${undo ? 'on' : ''}">Undo the settings</button></div>` : ''}
    ${s ? `<p class="muted" style="margin:0 0 6px">It shows this list and asks before it starts. Read it through first: it will</p>
    <ul class="pt-plan">${s.plan.map((x) => `<li>${esc(x)}</li>`).join('')}</ul>
    ${s.missing?.length ? `<div class="note"><b>Not in the script</b>, because they aren't in ${ptWhere()}: ${s.missing.map((m) => (m.url ? `<a href="${esc(m.url)}" target="_blank" rel="noopener noreferrer">${esc(m.name)}</a>` : esc(m.name))).join(', ')}.</div>` : ''}
    ${s.notes?.length ? `<div class="note">${s.notes.map(esc).join('<br>')}</div>` : ''}
    <p class="muted" style="margin:14px 0 0">The whole script:</p><pre class="log pt-code" tabindex="0">${esc(s.text)}</pre>
    <h2 class="pt-h">Run it on the new PC</h2>${admin ? '<div class="note">Some of these settings need an administrator window: right-click Start and pick Terminal (Admin) or Windows PowerShell (Admin). In a normal window they are skipped, and the script says so.</div>' : ''}
    <div class="cards">
      ${row('Download it', `Then run it there: <code class="pt-cmd">${esc(s.run)}</code> <button class="btn link sm" data-c="run">Copy</button>`, '<button class="btn" data-c="file">Download</button>')}
      ${row('Paste it', `Copy the whole script and paste it into ${shell}.`, '<button class="btn" data-c="text">Copy the script</button>')}
      ${s.short && !undo ? row('Paste one line', `Installs the apps only: no list first, no settings.${win ? '' : ' It asks for your password for sudo.'}`, '<button class="btn" data-c="short">Copy the line</button>') : ''}
      <div class="setting" id="ptLink"><div class="txt"><b>Fetch it from the hub</b><span>One short line to type on the new PC, without signing in there. It works once, for 10 minutes. Anyone who has the line in that time can read this script, nothing else.</span></div><button class="btn" data-c="link">Make a one-time link</button></div>
    </div>` : `<div class="err">${esc(err)}</div>`}</div>
    <div class="foot"><button class="btn" data-close>Close</button></div>`, { wide: true });
  $$('[data-u]', d.el).forEach((b) => { b.onclick = () => { if (!!b.dataset.u !== undo) { d.close(); ptScript(again, !!b.dataset.u); } }; });
  $$('[data-c]', d.el).forEach((b) => {
    b.onclick = async () => {
      const k = b.dataset.c;
      if (k !== 'file' && k !== 'link') return ptCopy(s[k]);
      if (k === 'file') {
        // Windows PowerShell reads a file without the mark at its start as an old 8-bit one
        const text = win ? '\ufeff' + s.text.replace(/\r?\n/g, '\r\n') : s.text;
        const a = document.createElement('a');
        a.href = URL.createObjectURL(new Blob([text], { type: 'text/plain' })); a.download = s.file;
        a.click(); setTimeout(() => URL.revokeObjectURL(a.href), 10000);
        return;
      }
      b.disabled = true;
      try {
        const l = await ptDo('POST', '/link', ptAsk(undo));
        $('#ptLink', d.el).innerHTML = `<div class="txt"><b>Run this line in ${shell} on the new PC</b><code class="pt-cmd">${esc(l.command)}</code><span>Works once, until ${esc(new Date(l.expires).toLocaleTimeString(undefined, { timeStyle: 'short' }))}. It shows the list above and asks before it starts.</span></div><button class="btn primary">Copy</button>`;
        $('#ptLink .btn', d.el).onclick = () => ptCopy(l.command);
        again();
      } catch (e) { toast(e.message, 'bad'); b.disabled = false; }
    };
  });
}

function ptLinks() {
  if (!PT.d.links.length) return '';
  return `<div class="note">${PT.d.links.map((l) => `<div class="row"><span class="grow">One-time link for ${esc(l.title)}: ${l.used ? `used ${ago(l.used)} by ${esc(l.by)}` : new Date(l.expires) < Date.now() ? 'expired, not used' : 'not used yet, works until ' + esc(new Date(l.expires).toLocaleTimeString(undefined, { timeStyle: 'short' }))}</span>
    <button class="btn link sm" data-unlink="${esc(l.id)}">${l.used || new Date(l.expires) < Date.now() ? 'Dismiss' : 'Cancel it'}</button></div>`).join('')}</div>`;
}
function ptWireLinks(el, again) {
  $$('[data-unlink]', el).forEach((b) => { b.onclick = async () => { try { await ptDo('DELETE', '/link/' + b.dataset.unlink); again(); } catch (e) { toast(e.message, 'bad'); } }; });
}

// ---------- apps ----------

function ptApps(el, pg, again) {
  const p = PT.pick, redraw = () => ptApps(el, pg, again), head = ptHead(redraw), hiddenN = PT.d.apps.filter((a) => a.hidden).length;
  el.innerHTML = `<div id="ptLinks">${ptLinks()}</div>${head.html}
    <div class="row" style="margin:0 0 6px"><input class="inp grow" id="ptQ" type="search" placeholder="Search apps" aria-label="Search apps" value="${esc(PT.q)}" style="width:auto">
      ${hiddenN ? `<button class="btn" id="ptHid" aria-pressed="${PT.showHidden}">${PT.showHidden ? 'Leave out hidden' : `Show hidden (${hiddenN})`}</button>` : ''}<button class="btn" id="ptAdd">Add an app</button></div><div id="ptList"></div>`;
  head.wire(el, again);
  ptWireLinks(el, again);
  const list = () => {
    const q = PT.q.trim().toLowerCase();
    const all = PT.d.apps.filter((a) => (PT.showHidden || !a.hidden) && (!q || [a.name, a.cat, a.winget, a.apt, a.dnf, a.pacman, a.flatpak].join(' ').toLowerCase().includes(q)));
    // what can't be installed on it and has no website to get it from only gets in the way
    const show = all.filter((a) => q || PT.showNone || ptHow(a) || a.url || p.apps.includes(a.id)), none = all.length - show.length;
    const cats = [...new Set(show.map((a) => a.cat))];
    $('#ptList', el).innerHTML = cats.map((c) => `<h2>${esc(c)}</h2><div class="pt-apps">${show.filter((a) => a.cat === c).map((a) => {
      const how = ptHow(a);
      return `<div class="pt-app ${how ? '' : 'off'} ${a.hidden ? 'gone' : ''}"><label><input type="checkbox" data-app="${esc(a.id)}" ${p.apps.includes(a.id) ? 'checked' : how ? '' : 'disabled'}>
        <span class="nm"><b>${esc(a.name)}</b>${a.own ? ' <span class="pill">yours</span>' : a.changed ? ' <span class="pill">changed</span>' : ''}${a.hidden ? ' <span class="pill">hidden</span>' : ''}
        <span class="small dim how">${how ? esc(how) : 'Not in ' + ptWhere()}</span>${a.note && how ? `<span class="small muted">${esc(a.note)}</span>` : ''}</span></label>
        ${!how && a.url ? `<a class="small" href="${esc(a.url)}" target="_blank" rel="noopener noreferrer" aria-label="${esc(a.name)}'s website">Site</a>` : ''}
        <button class="btn link sm" data-edit="${esc(a.id)}" aria-label="Change ${esc(a.name)}">Edit</button></div>`;
    }).join('')}</div>`).join('') || '<p class="empty">No apps match. Add your own with “Add an app”.</p>';
    if (none) $('#ptList', el).insertAdjacentHTML('beforeend', `<p class="muted small">${none} more ${none === 1 ? 'isn\'t' : 'aren\'t'} in ${ptWhere()}. <button class="btn link sm" data-none>Show them</button></p>`);
  };
  list();
  ptBar(el, again);
  $('#ptQ', el).oninput = (e) => { PT.q = e.target.value; list(); };
  const h = $('#ptHid', el); if (h) h.onclick = () => { PT.showHidden = !PT.showHidden; redraw(); };
  $('#ptAdd', el).onclick = () => ptEditApp(null, again);
  $('#ptList', el).onchange = (e) => {
    const id = e.target.dataset.app;
    if (!id) return;
    p.apps = p.apps.filter((x) => x !== id);
    if (e.target.checked) p.apps.push(id);
    PT.save(); ptBar(el, again);
  };
  $('#ptList', el).onclick = (e) => {
    if (e.target.closest('[data-none]')) { PT.showNone = true; return list(); }
    const id = e.target.closest('[data-edit]')?.dataset.edit; if (id) ptEditApp(PT.d.apps.find((a) => a.id === id), again);
  };
}

function ptEditApp(a, again) {
  const v = a || {}, f = (id, label, val, ph = '', extra = '') => `<label class="f"><span>${label}</span><input class="inp" id="${id}" value="${esc(val || '')}" placeholder="${esc(ph)}" ${extra}></label>`;
  const d = ptForm(a ? a.name : 'Add an app', `
    <div class="pt-two">${f('aName', 'Name', v.name)}${f('aCat', 'Group', v.cat, 'My apps', 'list="ptCats"')}</div><datalist id="ptCats">${[...new Set(PT.d.apps.map((x) => x.cat))].map((c) => `<option value="${esc(c)}">`).join('')}</datalist>
    <h2 class="pt-h">Windows</h2><div class="pt-two">${f('aWinget', 'winget id, exactly (winget search shows it)', v.winget, 'Mozilla.Firefox')}
      <label class="f"><span>Install for</span><select class="inp" id="aScope">${[['', 'As the app prefers'], ['user', 'This user only'], ['machine', 'Everyone on the PC']].map(([k, n]) => `<option value="${k}" ${(v.scope || '') === k ? 'selected' : ''}>${n}</option>`).join('')}</select></label></div>
    ${f('aArgs', 'Extra options for its installer, if you need any', v.args, '/NODESKTOPICON')}
    <h2 class="pt-h">Linux</h2><p class="muted small" style="margin:0 0 10px">Package names, with spaces between them. Fill in what you use.</p>
    <div class="pt-two">${f('aApt', 'Debian and Ubuntu (apt)', v.apt)}${f('aUbuntu', 'Ubuntu, if it differs (- for none)', v.ubuntu)}${f('aDnf', 'Fedora (dnf)', v.dnf)}${f('aPacman', 'Arch (pacman)', v.pacman)}${f('aFlatpak', 'Flathub id', v.flatpak, 'org.mozilla.firefox')}${f('aURL', 'Website', v.url, 'https://example.com')}</div>
    ${f('aNote', 'Note, shown with the script', v.note)}`, async (g) => {
    await ptDo(a ? 'PUT' : 'POST', '/apps' + (a ? '/' + encodeURIComponent(a.id) : ''), { name: g('aName'), cat: g('aCat'), winget: g('aWinget'), scope: g('aScope'), args: g('aArgs'), apt: g('aApt'), ubuntu: g('aUbuntu'), dnf: g('aDnf'), pacman: g('aPacman'), flatpak: g('aFlatpak'), url: g('aURL'), note: g('aNote') });
    toast('Saved'); again();
  }, { wide: true, more: a ? `<button class="btn" type="button" data-x="hide">${a.hidden ? 'Show in the list' : 'Hide from the list'}</button>${a.own ? '<button class="btn danger" type="button" data-x="del">Delete</button>' : a.changed ? '<button class="btn" type="button" data-x="back">Put back as it was</button>' : ''}<span class="pt-gap"></span>` : '' });
  $$('[data-x]', d.el).forEach((b) => {
    b.onclick = async () => {
      const k = b.dataset.x, id = encodeURIComponent(a.id);
      if (k === 'del' && !(await confirmBox(`Delete ${a.name} from the list?`, 'Nothing is removed from any PC.', 'Delete', true))) return;
      try {
        if (k === 'hide') await ptDo('PUT', '/hidden/' + id, { hidden: !a.hidden }); else await ptDo('DELETE', '/apps/' + id);
        if (k === 'del' || k === 'hide' && !a.hidden) { PT.pick.apps = PT.pick.apps.filter((x) => x !== a.id); PT.save(); }
        d.close(); again();
      } catch (e) { toast(e.message, 'bad'); }
    };
  });
}

// ---------- settings ----------

function ptSettings(el, pg, again) {
  const p = PT.pick, redraw = () => ptSettings(el, pg, again), head = ptHead(redraw), list = ptTweaks(), cats = [...new Set(list.map((t) => t.cat))];
  const param = (t, a) => {
    const v = ptValues(t)[a.id], id = `pv-${esc(t.id)}-${esc(a.id)}`, at = `data-t="${esc(t.id)}" data-p="${esc(a.id)}"`;
    if (a.type === 'many') { const on = v ? v.split(',') : []; return `<fieldset class="pt-many" ${at}><legend class="small muted">${esc(a.label)}</legend>${a.options.map(([k, n]) => `<label class="radio small"><input type="checkbox" value="${esc(k)}" ${on.includes(k) ? 'checked' : ''}>${esc(n)}</label>`).join('')}</fieldset>`; }
    return `<label class="f" for="${id}"><span>${esc(a.label)}</span>${a.type === 'choice' ? `<select class="inp" id="${id}" ${at}>${a.options.map(([k, n]) => `<option value="${esc(k)}" ${k === v ? 'selected' : ''}>${esc(n)}</option>`).join('')}</select>`
      : `<input class="inp" id="${id}" ${at} value="${esc(v)}" placeholder="${esc(a.type === 'zone' ? 'Europe/London' : a.hint || '')}" ${a.type === 'zone' ? 'list="ptZones"' : ''}>`}</label>`;
  };
  el.innerHTML = `<div id="ptLinks">${ptLinks()}</div>${head.html}<div class="row" style="margin:0 0 4px"><p class="muted small grow" style="margin:0">${p.os === 'windows' ? 'Before it changes a setting, the script notes the old value on that PC. The undo script puts it back.' : 'Before it changes a setting, the script notes the old value on that PC, and the undo script puts it back. Desktop settings are for GNOME.'}</p><button class="btn" id="ptAddT">Add a script</button></div>
    <datalist id="ptZones">${PT.d.zones.map((z) => `<option value="${esc(z)}">`).join('')}</datalist>
    ${cats.map((c) => `<h2>${esc(c)}</h2><div class="cards">${list.filter((t) => t.cat === c).map((t) => `<div class="card pt-tweak"><label class="pt-t"><input type="checkbox" data-tw="${esc(t.id)}" ${p.tweaks[t.id] ? 'checked' : ''}>
      <span><b>${esc(t.name)}</b>${t.admin ? ' <span class="pill">administrator</span>' : ''}${t.undo ? '' : ' <span class="pill warn">no undo</span>'}<span class="small muted what">${esc(t.what)}${t.noUndo ? ' No undo: ' + esc(t.noUndo) + '.' : ''}</span></span></label>
      <div class="pt-params ${p.tweaks[t.id] && t.params ? '' : 'hidden'}">${(t.params || []).map((a) => param(t, a)).join('')}</div>
      <details><summary class="small">Its script${t.undo ? ' and undo' : ''}</summary><pre class="log">${esc(t.do)}</pre>${t.undo ? `<p class="small muted" style="margin:8px 0 0">Undo:</p><pre class="log">${esc(t.undo)}</pre>` : ''}</details>
      ${t.own ? `<div class="row"><button class="btn sm" data-et="${esc(t.id)}">Edit</button><button class="btn sm danger" data-dt="${esc(t.id)}">Delete</button></div>` : ''}</div>`).join('')}</div>`).join('')}`;
  head.wire(el, again);
  ptWireLinks(el, again);
  ptBar(el, again);
  const set = (t, id, val) => { const x = p.tweaks[t] ||= { values: {} }; x.values = { ...x.values, [id]: val }; PT.save(); };
  el.onchange = (e) => {
    const i = e.target, id = i.dataset.tw;
    if (id) {
      if (i.checked) p.tweaks[id] = { values: {} }; else delete p.tweaks[id];
      const t = list.find((x) => x.id === id);
      if (t.params) i.closest('.pt-tweak').querySelector('.pt-params').classList.toggle('hidden', !i.checked);
      PT.save(); ptBar(el, again);
      return;
    }
    const many = i.closest('fieldset[data-p]');
    if (many) set(many.dataset.t, many.dataset.p, $$('input:checked', many).map((x) => x.value).join(','));
    else if (i.dataset.p) set(i.dataset.t, i.dataset.p, i.value);
  };
  $('#ptAddT', el).onclick = () => ptEditTweak(null, again);
  $$('[data-et]', el).forEach((b) => { b.onclick = () => ptEditTweak(list.find((t) => t.id === b.dataset.et), again); });
  $$('[data-dt]', el).forEach((b) => {
    b.onclick = async () => {
      if (!(await confirmBox('Delete this script?', 'PCs it already ran on stay as they are. Its undo script goes too.', 'Delete', true))) return;
      try { await ptDo('DELETE', '/tweaks/' + b.dataset.dt); delete p.tweaks[b.dataset.dt]; PT.save(); again(); } catch (e) { toast(e.message, 'bad'); }
    };
  });
}

function ptEditTweak(t, again) {
  const v = t || { os: PT.pick.os };
  const d = ptForm(t ? t.name : 'Add a script', `
    <div class="pt-two"><label class="f"><span>For</span><select class="inp" id="tOS">${['windows', 'linux'].map((o) => `<option value="${o}" ${v.os === o ? 'selected' : ''}>${ptOS(o)}</option>`).join('')}</select></label>
      <label class="f"><span>Name</span><input class="inp" id="tName" maxlength="80" value="${esc(v.name || '')}" placeholder="Map the media share"></label></div>
    <label class="f"><span>What it changes, exactly</span><input class="inp" id="tWhat" maxlength="300" value="${esc(v.what || '')}" placeholder="Adds drive M: for \\\\192.168.1.10\\media"></label>
    <label class="f"><span id="tDoL"></span><textarea class="inp mono" id="tDo" rows="8" spellcheck="false">${esc(v.do || '')}</textarea></label>
    <label class="f"><span>Undo script, if there is a way back</span><textarea class="inp mono" id="tUndo" rows="5" spellcheck="false">${esc(v.undo || '')}</textarea></label>
    <label class="switch" id="tAdminL"><input type="checkbox" id="tAdmin" ${v.admin ? 'checked' : ''}> Needs an administrator window</label>
    <div class="note">Don't put passwords or keys in it: the hub keeps the text as it is, and shows it on this page.</div>`, async (g) => {
    await ptDo(t ? 'PUT' : 'POST', '/tweaks' + (t ? '/' + t.id : ''), { os: g('tOS'), name: g('tName'), what: g('tWhat'), do: g('tDo'), undo: g('tUndo'), admin: g('tAdmin') });
    toast('Saved'); again();
  }, { wide: true });
  const os = $('#tOS', d.el), show = () => {
    const win = os.value === 'windows';
    $('#tDoL', d.el).textContent = win ? 'PowerShell (to stop early use return, not exit)' : 'Shell script for sh (to stop early use return, not exit)';
    $('#tAdminL', d.el).classList.toggle('hidden', !win);
  };
  os.onchange = show; show();
}

// ---------- the checklist ----------

function ptChecklist(el, pg, again) {
  const p = PT.pick, redraw = () => ptChecklist(el, pg, again), pcs = PT.d.pcs, pc = pcs.find((x) => x.id === p.pc) || null;
  const steps = PT.d.steps.filter((s) => PT.edit || !pc || s.os === 'both' || s.os === pc.os);
  const mine = (x) => PT.d.steps.filter((s) => s.os === 'both' || s.os === x.os), left = (x) => { const m = mine(x); return `${m.filter((s) => x.done[s.id]).length} of ${m.length}`; };
  const n = pc ? mine(pc).filter((s) => pc.done[s.id]).length : 0, all = pc ? mine(pc).length : 0;
  el.innerHTML = `<div class="row pt-head"><div class="pt-seg wrap" role="group" aria-label="PC">${pcs.map((x) => `<button data-pc="${esc(x.id)}" class="${pc === x ? 'on' : ''}" aria-pressed="${pc === x}">${esc(x.name)} <span class="small dim">${left(x)}</span></button>`).join('')}<button id="ptAddPC">+ Add a PC</button></div>
      ${pc ? '<button class="btn sm" id="ptEditPC">Rename or remove</button>' : ''}<span class="pt-gap"></span><button class="btn" id="ptEditS" aria-pressed="${PT.edit}">${PT.edit ? 'Done' : 'Edit the list'}</button>${PT.edit ? '<button class="btn" id="ptAddS">Add a step</button>' : ''}</div>
    ${pc ? `<div class="bar" style="margin:0 0 12px" role="progressbar" aria-valuemin="0" aria-valuemax="${all}" aria-valuenow="${n}" aria-label="Steps done"><i style="width:${all ? (n / all) * 100 : 0}%"></i></div>` : PT.edit ? '' : '<div class="note">Add the PC you are setting up to tick these steps off. Every PC keeps its own ticks.</div>'}
    <div class="pt-steps">${steps.map((s, i) => `<div class="navrow pt-step ${pc?.done[s.id] && !PT.edit ? 'done' : ''}" data-id="${esc(s.id)}" draggable="${PT.edit}">
      ${PT.edit ? `<span class="grip">${icon('grip', 16)}</span>` : pc ? `<input type="checkbox" data-done="${esc(s.id)}" ${pc.done[s.id] ? 'checked' : ''} aria-label="${esc(s.title)}">` : ''}
      <div class="tx"><b>${esc(s.title)}</b>${(PT.edit || !pc) && s.os !== 'both' ? ` <span class="pill">${ptOS(s.os)}</span>` : ''}${s.notes ? `<div class="small muted nt">${esc(s.notes)}</div>` : ''}
        ${s.cmd ? `<div class="pt-copy"><code class="pt-cmd">${esc(s.cmd)}</code><button class="btn sm" data-cmd="${esc(s.id)}">Copy</button></div>` : ''}
        ${s.url ? `<a class="small" href="${esc(s.url)}" ${s.url.startsWith('#') ? '' : 'target="_blank" rel="noopener noreferrer"'}>${s.url.startsWith('#') ? 'Open it in the hub' : esc(s.url.replace(/^https?:\/\//, ''))}</a>` : ''}
        ${pc?.done[s.id] && !PT.edit ? `<div class="small dim">Done ${when(pc.done[s.id])}</div>` : ''}</div>
      ${PT.edit ? `<div class="mv"><button class="btn icon" data-move="-1" ${i ? '' : 'disabled'} aria-label="Move ${esc(s.title)} up">${icon('up')}</button><button class="btn icon" data-move="1" ${i < steps.length - 1 ? '' : 'disabled'} aria-label="Move ${esc(s.title)} down">${icon('down')}</button><button class="btn sm" data-es="${esc(s.id)}">Edit</button></div>` : ''}</div>`).join('') || '<p class="empty">No steps yet. Pick “Edit the list” to add some.</p>'}</div>`;

  const run = async (fn) => { try { await fn(); await again(); } catch (e) { toast(e.message, 'bad'); again(); } };
  $$('[data-pc]', el).forEach((b) => { b.onclick = () => { p.pc = p.pc === b.dataset.pc ? '' : b.dataset.pc; PT.save(); redraw(); }; });
  $('#ptAddPC', el).onclick = () => ptEditPC(null, again);
  const ep = $('#ptEditPC', el); if (ep) ep.onclick = () => ptEditPC(pc, again);
  $('#ptEditS', el).onclick = () => { PT.edit = !PT.edit; redraw(); };
  const as = $('#ptAddS', el); if (as) as.onclick = () => ptEditStep(null, again);
  $$('[data-es]', el).forEach((b) => { b.onclick = () => ptEditStep(PT.d.steps.find((s) => s.id === b.dataset.es), again); });
  $$('[data-cmd]', el).forEach((b) => { b.onclick = () => ptCopy(PT.d.steps.find((s) => s.id === b.dataset.cmd).cmd); });
  $$('[data-done]', el).forEach((b) => { b.onchange = () => run(() => ptDo('PUT', `/pcs/${pc.id}/steps/${encodeURIComponent(b.dataset.done)}`, { done: b.checked })); });
  if (!PT.edit) return;

  // moving a step: the arrows, or by dragging, as in the menu
  const order = (ids) => run(() => ptDo('PUT', '/order', { order: ids }));
  const ids = steps.map((s) => s.id);
  $$('[data-move]', el).forEach((b) => {
    b.onclick = () => { const i = ids.indexOf(b.closest('.pt-step').dataset.id), j = i + Number(b.dataset.move); [ids[i], ids[j]] = [ids[j], ids[i]]; order(ids); };
  });
  let drag = '';
  const clear = () => $$('.pt-step', el).forEach((r) => r.classList.remove('drop-before', 'drop-after', 'ghost'));
  $$('.pt-step', el).forEach((r) => {
    const after = (e) => { const b = r.getBoundingClientRect(); return e.clientY > b.top + b.height / 2; };
    r.ondragstart = (e) => { drag = r.dataset.id; r.classList.add('ghost'); e.dataTransfer.effectAllowed = 'move'; e.dataTransfer.setData('text/plain', drag); };
    r.ondragover = (e) => { if (!drag || drag === r.dataset.id) return; e.preventDefault(); const a = after(e); r.classList.toggle('drop-after', a); r.classList.toggle('drop-before', !a); };
    r.ondragleave = () => r.classList.remove('drop-before', 'drop-after');
    r.ondragend = () => { drag = ''; clear(); };
    r.ondrop = (e) => {
      e.preventDefault();
      const to = r.dataset.id, a = after(e), from = drag;
      drag = ''; clear();
      if (!from || from === to) return;
      const next = ids.filter((x) => x !== from);
      next.splice(next.indexOf(to) + (a ? 1 : 0), 0, from);
      order(next);
    };
  });
}

function ptEditPC(pc, again) {
  const d = ptForm(pc ? pc.name : 'Add a PC', `<label class="f"><span>Name</span><input class="inp" id="pcName" maxlength="60" value="${esc(pc?.name || '')}" placeholder="Work laptop"></label>
    <label class="f"><span>Runs</span><select class="inp" id="pcOS">${['windows', 'linux'].map((o) => `<option value="${o}" ${(pc?.os || PT.pick.os) === o ? 'selected' : ''}>${ptOS(o)}</option>`).join('')}</select></label>`, async (g) => {
    const r = await ptDo(pc ? 'PUT' : 'POST', '/pcs' + (pc ? '/' + pc.id : ''), { name: g('pcName'), os: g('pcOS') });
    PT.pick.pc = r.id; PT.save(); again();
  }, { more: pc ? '<button class="btn danger" type="button" data-x>Remove</button><span class="pt-gap"></span>' : '' });
  $('#pcName', d.el).focus();
  const x = $('[data-x]', d.el);
  if (x) x.onclick = async () => {
    if (!(await confirmBox(`Remove ${pc.name}?`, 'Its ticks go. The checklist stays.', 'Remove', true))) return;
    try { await ptDo('DELETE', '/pcs/' + pc.id); PT.pick.pc = ''; PT.save(); d.close(); again(); } catch (e) { toast(e.message, 'bad'); }
  };
}

function ptEditStep(s, again) {
  const v = s || { os: 'both' };
  const d = ptForm(s ? 'Edit this step' : 'Add a step', `<label class="f"><span>What to do</span><input class="inp" id="sTitle" maxlength="200" value="${esc(v.title || '')}"></label>
    <label class="f"><span>For</span><select class="inp" id="sOS">${[['both', 'Windows and Linux'], ['windows', 'Windows'], ['linux', 'Linux']].map(([k, n]) => `<option value="${k}" ${v.os === k ? 'selected' : ''}>${n}</option>`).join('')}</select></label>
    <label class="f"><span>Notes</span><textarea class="inp" id="sNotes" rows="3">${esc(v.notes || '')}</textarea></label>
    <label class="f"><span>Command to copy</span><textarea class="inp mono" id="sCmd" rows="2" spellcheck="false">${esc(v.cmd || '')}</textarea></label>
    <label class="f"><span>Link: a web address, or a page of the hub such as #/pctools/files</span><input class="inp" id="sURL" value="${esc(v.url || '')}" placeholder="https://example.com"></label>
    <p class="muted small" style="margin:0">The hub asks for your code when a command or link is new or changed.</p>`, async (g) => {
    await ptDo(s ? 'PUT' : 'POST', '/steps' + (s ? '/' + encodeURIComponent(s.id) : ''), { title: g('sTitle'), os: g('sOS'), notes: g('sNotes'), cmd: g('sCmd'), url: g('sURL') });
    again();
  }, { more: s ? '<button class="btn danger" type="button" data-x>Delete</button><span class="pt-gap"></span>' : '' });
  $('#sTitle', d.el).focus();
  const x = $('[data-x]', d.el);
  if (x) x.onclick = async () => {
    if (!(await confirmBox('Delete this step?', 'It goes from the list of every PC.', 'Delete', true))) return;
    try { await ptDo('DELETE', '/steps/' + encodeURIComponent(s.id)); d.close(); again(); } catch (e) { toast(e.message, 'bad'); }
  };
}

// ---------- installer files ----------

// Uploads go in pieces, one file after the other, and carry on while you use other pages of the
// hub. A piece that fails is sent again from where the hub says the file ends.
const PTUp = {
  list: [], // {file, id, at, state: waiting|going|paused|failed|done, error}
  running: false,
  changed: () => {},
  add(file, meta, resume) {
    PTUp.list.push({ file, meta, id: resume || '', at: 0, state: 'waiting', error: '' });
    PTUp.run();
  },
  async run() {
    if (PTUp.running) return;
    PTUp.running = true;
    for (let u; (u = PTUp.list.find((x) => x.state === 'waiting'));) {
      u.state = 'going'; PTUp.changed();
      try { await PTUp.send(u); } catch (e) { u.state = 'failed'; u.error = e.message; }
      PTUp.changed(true);
    }
    PTUp.running = false;
  },
  async send(u) {
    let piece = PT.d?.files.piece || 8 << 20, tries = 0;
    if (!u.id) { const r = await ptDo('POST', '/uploads', { name: u.file.name, size: u.file.size, ...u.meta }); u.id = r.id; piece = r.piece; } else {
      const r = await api('GET', '/api/pctools/uploads/' + u.id);
      if (r.size !== u.file.size) throw new Error('This isn\'t the same file: it has a different size');
      u.at = r.offset;
    }
    while (u.state === 'going') {
      try {
        const r = await ptDo('PUT', `/uploads/${u.id}?offset=${u.at}`, undefined, u.file.slice(u.at, u.at + piece));
        u.at = r.offset; tries = 0;
        if (r.done) { u.state = 'done'; toast(r.name === u.file.name ? r.name + ' is on the server' : `${u.file.name} is on the server as ${r.name}`); }
      } catch (e) {
        if (e.status === 409 && e.data?.offset !== undefined) { u.at = e.data.offset; if (++tries < 10) continue; }
        if (e.status === 413 && piece > 1 << 18) { piece >>= 1; continue; } // a proxy in front of the hub that takes less at once
        if (e.status && e.status < 500 && e.status !== 409 && !/upload stopped/.test(e.message)) throw e;
        if (e.status === 507 || ++tries > 12) throw e;
        u.error = 'Trying again…'; PTUp.changed();
        await new Promise((r) => setTimeout(r, Math.min(30, 2 ** tries) * 1000));
        // the hub knows how much of the last piece arrived
        try { u.at = (await api('GET', '/api/pctools/uploads/' + u.id)).offset; } catch (x) { if (x.status === 404) throw x; }
      }
      if (u.state === 'going') u.error = '';
      PTUp.changed();
    }
  },
};
addEventListener('beforeunload', (e) => { if (PTUp.list.some((u) => u.state === 'going' || u.state === 'waiting')) e.preventDefault(); });

function ptFiles(el, pg, again) {
  const f = PT.d.files, groups = [...new Set(f.list.map((x) => x.group || ''))].sort((a, b) => (a === '') - (b === '') || a.localeCompare(b));
  el.innerHTML = `<div class="card pt-drop" id="ptDrop"><div class="row"><div class="grow"><b>Drivers, licensed apps and tools</b><div class="small muted">Drop files here, or pick them. ${bytes(f.free)} free. Only you can download them, signed in to the hub.</div></div><button class="btn primary" id="ptPickF">Upload files</button><input type="file" id="ptFile" multiple hidden></div></div>
    <div id="ptUps"></div>
    ${f.folders ? `<div class="note">There ${f.folders === 1 ? 'is a folder' : `are ${f.folders} folders`} in /config/pctools-files that this page doesn't show: it lists the files next to them only.</div>` : ''}
    ${groups.map((g) => `<h2>${esc(g || (groups.length > 1 ? 'Other files' : 'Files'))}</h2><div class="cards">${f.list.filter((x) => (x.group || '') === g).map((x) => `<div class="card pt-file"><div class="tx"><b>${esc(x.name)}</b>${x.version ? ` <span class="pill">${esc(x.version)}</span>` : ''}${x.missing ? ' <span class="pill bad">not in the folder</span>' : ''}
        <div class="small muted">${bytes(x.size)}${x.added ? ' · added ' + when(x.added) : ''}</div>${x.notes ? `<div class="small nt">${esc(x.notes)}</div>` : ''}
        <div class="small dim sum">SHA-256 ${x.sha256 ? `<button class="mono" data-sum="${esc(x.sha256)}" title="Copy it">${esc(x.sha256)}</button>` : 'is being worked out…'}</div>
        ${x.was ? '<div class="err">This file was changed by something other than this page. If that wasn\'t you, delete it. If it was, pick Edit and Save.</div>' : ''}</div>
      <div class="row">${x.missing ? '' : `<a class="btn sm" href="/api/pctools/files/${encodeURIComponent(x.name)}" download>Download</a>`}<button class="btn sm" data-ef="${esc(x.name)}">Edit</button><button class="btn sm danger" data-df="${esc(x.name)}">${x.missing ? 'Forget' : 'Delete'}</button></div></div>`).join('')}</div>`).join('') || '<p class="empty">No files yet.</p>'}
    <h2>Backup</h2><div class="cards"><div class="setting"><div class="txt"><b>Put these files in the hub's full backups</b><span>Off, a full backup keeps the list, notes and SHA-256 but not the files, now ${bytes(f.list.reduce((n, x) => n + (x.missing ? 0 : x.size), 0))}. You can back the files up on their own on the Backup page at any time.</span></div><label class="switch"><input type="checkbox" id="ptBk" ${f.inBackup ? 'checked' : ''} aria-label="Put the installer files in full backups"></label></div></div>
    <p class="muted small">The files are in the hub's config folder, under pctools-files. Files you copy into it yourself show up here too.</p>`;
  const ups = () => {
    const box = $('#ptUps', el);
    if (!box) return;
    const here = new Set(PTUp.list.filter((u) => u.state !== 'done').map((u) => u.id)), old = PT.d.files.uploads.filter((u) => !here.has(u.id));
    const active = PTUp.list.filter((u) => u.state !== 'done');
    box.innerHTML = active.map((u) => { const i = PTUp.list.indexOf(u), pc = Math.floor((u.at / u.file.size) * 100); return `<div class="card pt-up"><div class="row"><div class="grow"><b>${esc(u.file.name)}</b><div class="small muted">${u.state === 'waiting' ? 'Waiting' : `${pc}% · ${bytes(u.at)} of ${bytes(u.file.size)}`}${u.state === 'paused' ? ' · paused' : ''} ${u.error ? `<span class="${u.state === 'failed' ? 'pt-bad' : ''}">${esc(u.error)}</span>` : ''}</div></div>
      ${u.state === 'going' ? `<button class="btn sm" data-pause="${i}">Pause</button>` : u.state === 'waiting' ? '' : `<button class="btn sm" data-goon="${i}">Carry on</button>`}<button class="btn sm danger" data-stop="${i}">Cancel</button></div><div class="bar"><i style="width:${pc}%"></i></div></div>`; }).join('')
      + old.map((u) => `<div class="card pt-up"><div class="row"><div class="grow"><b>${esc(u.name)}</b><div class="small muted">Unfinished: ${bytes(u.offset)} of ${bytes(u.size)}, started ${when(u.started)}. Pick the same file again to carry on. It is deleted after a week.</div></div><button class="btn sm" data-res="${esc(u.id)}">Carry on</button><button class="btn sm danger" data-drop="${esc(u.id)}">Delete</button></div></div>`).join('');
  };
  ups();
  PTUp.changed = (reload) => { if (pg.dead) return; if (reload) again(); else ups(); };
  // sums of big files take a while: look again until they are there
  clearTimeout(pg.ptSoon);
  const soon = () => { if (!pg.dead) { if (document.hidden || $('#dlg .backdrop')) pg.ptSoon = setTimeout(soon, 3000); else again(); } };
  if (f.list.some((x) => !x.sha256)) pg.ptSoon = setTimeout(soon, 3000);

  const take = (files) => {
    if (!files.length) return;
    const gs = [...new Set(PT.d.files.list.map((x) => x.group).filter(Boolean))], one = files.length === 1;
    ptForm(one ? 'Upload ' + files[0].name : `Upload ${files.length} files`, `<label class="f"><span>Group</span><input class="inp" id="fGroup" maxlength="40" list="ptGroups" placeholder="Drivers"></label><datalist id="ptGroups">${gs.map((g) => `<option value="${esc(g)}">`).join('')}</datalist>
      ${one ? '<label class="f"><span>Version</span><input class="inp" id="fVer" maxlength="60"></label>' : ''}<label class="f"><span>Notes, such as which PC it is for</span><textarea class="inp" id="fNotes" rows="3"></textarea></label>
      <p class="muted small" style="margin:0">Don't keep licence keys here: a password manager is the place for those.</p>`, async (g) => {
      const meta = { group: g('fGroup'), version: one ? g('fVer') : '', notes: g('fNotes') };
      for (const x of files) PTUp.add(x, meta);
      PTUp.changed();
    }, { ok: 'Upload' });
  };
  const inp = $('#ptFile', el);
  let resume = '';
  $('#ptPickF', el).onclick = () => { resume = ''; inp.multiple = true; inp.value = ''; inp.click(); };
  inp.onchange = () => { const fs = [...inp.files]; if (resume) { if (fs[0]) PTUp.add(fs[0], {}, resume); resume = ''; PTUp.changed(); } else take(fs); };
  const drop = $('#ptDrop', el);
  drop.ondragover = (e) => { e.preventDefault(); drop.classList.add('over'); };
  drop.ondragleave = () => drop.classList.remove('over');
  drop.ondrop = (e) => { e.preventDefault(); drop.classList.remove('over'); take([...e.dataTransfer.files]); };
  $('#ptUps', el).onclick = async (e) => {
    const b = e.target.closest('button'), x = b?.dataset;
    if (!b) return;
    const u = PTUp.list[x.pause ?? x.goon ?? x.stop];
    try {
      if (x.pause) { u.state = 'paused'; u.error = ''; ups(); }
      if (x.goon) { u.state = 'waiting'; u.error = ''; PTUp.run(); ups(); }
      if (x.stop) {
        if (!(await confirmBox('Cancel this upload?', 'What arrived so far is deleted.', 'Cancel the upload', true))) return;
        u.state = 'paused'; PTUp.list = PTUp.list.filter((y) => y !== u);
        for (let i = 0; u.id; i++) { // the last piece may still be arriving
          try { await ptDo('DELETE', '/uploads/' + u.id); break; } catch (err) { if (err.status === 404) break; if (err.status !== 409 || i > 20) throw err; await new Promise((r) => setTimeout(r, 1000)); }
        }
        again();
      }
      if (x.res) { resume = x.res; inp.multiple = false; inp.value = ''; inp.click(); }
      if (x.drop) { await ptDo('DELETE', '/uploads/' + x.drop); again(); }
    } catch (err) { toast(err.message, 'bad'); }
  };
  $$('[data-sum]', el).forEach((b) => { b.onclick = () => ptCopy(b.dataset.sum); });
  $$('[data-ef]', el).forEach((b) => {
    b.onclick = () => {
      const x = f.list.find((y) => y.name === b.dataset.ef);
      ptForm(x.name, `<label class="f"><span>Group</span><input class="inp" id="fGroup" maxlength="40" value="${esc(x.group || '')}"></label><label class="f"><span>Version</span><input class="inp" id="fVer" maxlength="60" value="${esc(x.version || '')}"></label><label class="f"><span>Notes</span><textarea class="inp" id="fNotes" rows="3">${esc(x.notes || '')}</textarea></label>`, async (g) => {
        await ptDo('PUT', '/files/' + encodeURIComponent(x.name), { group: g('fGroup'), version: g('fVer'), notes: g('fNotes') });
        toast('Saved'); again();
      });
    };
  });
  $$('[data-df]', el).forEach((b) => {
    b.onclick = async () => {
      if (!(await confirmBox(`Delete ${b.dataset.df}?`, 'The file, its version and notes go from the server. There is no trash for these.', 'Delete', true))) return;
      try { await ptDo('DELETE', '/files/' + encodeURIComponent(b.dataset.df)); again(); } catch (e) { toast(e.message, 'bad'); }
    };
  });
  $('#ptBk', el).onchange = async (e) => { try { await ptDo('PUT', '/files-in-backup', { on: e.target.checked }); toast('Saved'); again(); } catch (x) { toast(x.message, 'bad'); again(); } };
}
