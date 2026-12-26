'use strict';
// Tools, Android (phoneapps.go): the apps of your phones, kept on the server, to put on another
// phone in one go. The RaidPilot app does the work on the phone. Shown by pctools.js.

const PA = { d: null, q: '', phone: '', sig: '' };
const paHow = `<ol class="pa-how">
  <li>On the phone, start Shizuku, then open the RaidPilot app: menu → <b>Phone apps</b>.</li>
  <li>Tap <b>Back up</b>. The apps you installed come here, without what's in them: no accounts, settings or messages.</li>
  <li>On another phone, sign in to the RaidPilot app, open <b>Phone apps</b> there, tick all or a few and tap <b>Install</b>.</li></ol>`;

async function pageAndroidTools(body, pg) {
  const load = async () => { PA.d = await api('GET', '/api/phoneapps'); };
  await load();
  if (pg.dead) return;
  PA.sig = '';
  const draw = () => {
    const d = PA.d, sig = JSON.stringify([d, PA.q, PA.phone]);
    if (sig === PA.sig) return;
    PA.sig = sig;
    if (!d.phones.some((p) => p.id === PA.phone)) PA.phone = '';
    const apps = paGroups(d);
    body.innerHTML = `${d.problem ? `<div class="note warn">${esc(d.problem)}</div>` : ''}
      ${d.phones.length ? '' : `<div class="card"><h3>Keep your phone's apps here</h3><p class="muted">So a new phone gets all of them, or the ones you tick, in one go.</p>${paHow}</div>`}
      ${d.phones.length ? `<h2>Phones</h2><div class="pa-phones">${d.phones.map(paPhone).join('')}</div>` : ''}
      ${d.apps.length ? `<h2>Apps</h2>
        <div class="row pa-find"><input class="inp" id="paQ" type="search" placeholder="Find an app" aria-label="Find an app" value="${esc(PA.q)}">
          ${d.phones.length > 1 ? `<select class="inp" id="paPhone" aria-label="Phone"><option value="">From all phones</option>${d.phones.map((p) => `<option value="${esc(p.id)}" ${p.id === PA.phone ? 'selected' : ''}>On ${esc(p.name)} now</option>`).join('')}</select>` : ''}
          <span class="muted small">${apps.length} ${apps.length === 1 ? 'app' : 'apps'}, ${bytes(d.size)} in all, ${bytes(d.free)} free</span></div>
        <div class="pa-apps" id="paApps"></div>
        <p class="muted small">Android installs an app over one that's there only if the same maker signed both. An app you paid for still asks Google Play whether you did.</p>` : ''}
      ${d.phones.length ? `<details class="note"><summary>How to back up another phone, or install the apps on one</summary>${paHow}</details>` : ''}
      <h2>Settings</h2>
      <div class="setting"><div class="txt"><b>Folder</b><span>In Shelf's folder on the server: ${esc(d.folder)}. The files are ordinary APK files, so you can also copy them from there.</span></div><button class="btn" id="paFolder">Change</button></div>
      <div class="setting"><div class="txt"><b>Versions to keep of each app</b><span>Older ones are deleted when a new one arrives. A version that one of your phones still has always stays.</span></div>
        <select class="inp" id="paKeep" style="width:auto">${[1, 2, 3, 5, 10, -1].concat([1, 2, 3, 5, 10, -1].includes(d.keep) ? [] : [d.keep]).map((n) => `<option value="${n}" ${n === d.keep ? 'selected' : ''}>${n < 0 ? 'All' : n}</option>`).join('')}</select></div>
      <h2>Also for your phone</h2>
      <div class="setting"><span class="pa-ic">${icon('phone', 22)}</span><div class="txt"><b>Keep apps awake</b><span>Mail or messages come late because the phone puts the app to sleep? In the RaidPilot app: menu → Keep apps awake, and tick it.</span></div></div>
      <div class="setting"><span class="pa-ic">${icon('key', 22)}</span><div class="txt"><b>One-time codes</b><span>Copied the moment they arrive, and sent to your PC. In the RaidPilot app: menu → One-time codes.</span></div></div>
      ${d.cleaner ? '' : `<div class="setting"><span class="pa-ic">${icon('apkclean', 22)}</span><div class="txt"><b>App cleaner</b><span>Takes the trackers out of simple apps. It's off: switch it on under Settings, Services.</span></div></div>`}`;
    rows();
    const q = $('#paQ', body);
    if (q) q.oninput = () => { PA.q = q.value; PA.sig = ''; rows(); };
    const sel = $('#paPhone', body);
    if (sel) sel.onchange = () => { PA.phone = sel.value; rows(); };
    $$('[data-pa-forget]', body).forEach((b) => { b.onclick = async () => {
      const p = d.phones.find((x) => x.id === b.dataset.paForget);
      if (!await confirmBox('Forget this phone?', `<b>${esc(p.name)}</b> goes from this list. Its apps stay in the backup, and it comes back when you back it up again.`, 'Forget')) return;
      try { PA.d = await api('DELETE', '/api/phoneapps/phones/' + p.id); draw(); } catch (e) { toast(e.message, 'bad'); }
    }; });
    $('#paKeep', body).onchange = async (e) => {
      try { PA.d = await api('PUT', '/api/phoneapps/settings', { folder: d.folder, keep: +e.target.value }); toast('Saved'); } catch (x) { toast(x.message, 'bad'); }
      PA.sig = ''; draw();
    };
    $('#paFolder', body).onclick = () => ptForm('Folder for the apps', `<p class="muted">A folder in Shelf's folder, for example <b>Phone apps</b> or <b>Backups/Phone apps</b>. What's there already moves along.</p>
      <label class="f"><span>Folder</span><input class="inp" id="paDir" value="${esc(d.folder)}" maxlength="200"></label>`, async (v) => {
      PA.d = await api('PUT', '/api/phoneapps/settings', { folder: v('paDir'), keep: d.keep }); toast('Saved'); draw();
    });
  };
  const rows = () => {
    const box = $('#paApps', body);
    if (!box) return;
    const l = paGroups(PA.d);
    box.innerHTML = l.length ? l.map(paRow).join('') : '<div class="empty">No app like that.</div>';
    $$('[data-pa-del]', box).forEach((b) => { b.onclick = async () => {
      const a = PA.d.apps.find((x) => x.id === b.dataset.paDel), on = PA.d.phones.filter((p) => p.apps.includes(a.id)).map((p) => p.name);
      if (!await confirmBox('Delete it from the backup?', `<b>${esc(a.label)}</b> ${esc(a.version)}, ${bytes(a.size)}. ${on.length ? `It stays on ${esc(on.join(' and '))}, and comes back here with the next backup from there.` : 'No phone in the list has this version now, so you can\'t get it back from one.'}`, 'Delete', true)) return;
      try { PA.d = await api('DELETE', '/api/phoneapps/apps/' + a.id); draw(); } catch (e) { toast(e.message, 'bad'); }
    }; });
    $$('[data-pa-clean]', box).forEach((b) => { b.onclick = async () => {
      b.disabled = true;
      try { const r = await api('POST', `/api/phoneapps/apps/${b.dataset.paClean}/clean`, {}); location.hash = '#/apkclean/' + r.id; } catch (e) { toast(e.message, 'bad'); b.disabled = false; }
    }; });
    $$('img', box).forEach((i) => { i.onerror = () => { i.replaceWith(Object.assign(document.createElement('span'), { className: 'pa-none', innerHTML: icon('phone', 20) })); }; });
  };
  draw();
  every(pg, 10000, async () => { if ($('.dialog')) return; try { await load(); } catch { return; } if (!pg.dead && document.activeElement?.id !== 'paQ') draw(); });
}

function paPhone(p) {
  const have = p.apps.filter((id) => PA.d.apps.some((a) => a.id === id && !a.gone)).length;
  return `<div class="setting"><span class="pa-ic">${icon('phone', 22)}</span><div class="txt"><b>${esc(p.name)}</b><span>${p.android ? 'Android ' + esc(p.android) + ' · ' : ''}${have === p.apps.length ? `all ${have} apps are here` : `${have} of ${p.apps.length} apps are here`} · ${esc(ago(p.seen))}</span></div>
    ${have < p.apps.length ? '<span class="pill warn">Not all here yet</span>' : '<span class="pill ok">Backed up</span>'}<button class="btn sm" data-pa-forget="${esc(p.id)}">Forget</button></div>`;
}

// paGroups puts the versions of an app together, newest first, for what's being looked for.
function paGroups(d) {
  const q = PA.q.trim().toLowerCase(), on = d.phones.find((p) => p.id === PA.phone), m = new Map();
  for (const a of d.apps) {
    if (q && !(a.label + ' ' + a.pkg).toLowerCase().includes(q)) continue;
    const k = a.pkg + ' ' + a.signer;
    if (!m.has(k)) m.set(k, []);
    m.get(k).push(a);
  }
  return [...m.values()].filter((l) => !on || l.some((a) => on.apps.includes(a.id)));
}

function paRow(l) {
  const a = l[0], tools = (x) => `<div class="row pa-do">${x.gone ? '<span class="pill bad">File missing</span>' : `<a class="btn sm" href="/api/phoneapps/apps/${x.id}/file" download>Download</a>${PA.d.cleaner ? `<button class="btn sm" data-pa-clean="${x.id}">Take out trackers</button>` : ''}`}<button class="btn sm" data-pa-del="${x.id}" aria-label="Delete ${esc(x.label)} ${esc(x.version)}">Delete</button></div>`;
  const on = PA.d.phones.filter((p) => l.some((x) => p.apps.includes(x.id))).map((p) => p.name);
  return `<div class="pa-app">${a.icon ? `<img src="/api/phoneapps/icons/${encodeURIComponent(a.pkg)}" alt="" loading="lazy" width="36" height="36">` : `<span class="pa-none">${icon('phone', 20)}</span>`}
    <div class="tx"><b>${esc(a.label)}</b><span class="small muted">${esc(a.version)} · ${bytes(a.size)} · ${esc(ago(a.added))}${on.length ? ' · on ' + esc(on.join(', ')) : ''}</span>
      ${l.length > 1 ? `<details><summary class="small">${l.length - 1} older ${l.length === 2 ? 'version' : 'versions'}</summary>${l.slice(1).map((x) => `<div class="pa-old"><span class="small">${esc(x.version)} · ${bytes(x.size)} · ${esc(ago(x.added))}</span>${tools(x)}</div>`).join('')}</details>` : ''}</div>
    ${tools(a)}</div>`;
}
