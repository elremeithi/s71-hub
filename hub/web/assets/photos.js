/* global $, $$, api, dialog, confirmBox, esc, icon, toast, ago, every */
// Immich: the photo folder (photos.go). What's dropped into one folder is sorted into dated ones
// that Immich shows. Uses the helpers in hub.js, which is loaded after this and calls pagePhotos.
const phSize = (n) => n >= 1e9 ? (n / 1e9).toFixed(1) + ' GB' : n >= 1e6 ? (n / 1e6).toFixed(1) + ' MB' : Math.max(1, Math.round(n / 1e3)) + ' KB';
const phCount = (n, one, many) => `${n.toLocaleString()} ${n === 1 ? one : many || one + 's'}`;

async function pagePhotos(el, pg) {
  let d = await api('GET', '/api/immich'), more = false, address = false;
  const inShelf = (p) => '/app/shelf/#/' + [...d.folder.split('/'), ...p.split('/')].filter(Boolean).map(encodeURIComponent).join('/');
  const say = (e) => toast(e.message, 'bad');
  // act sends something and draws what comes back. The button waits meanwhile.
  const act = async (b, method, path, body, done) => {
    if (b) b.disabled = true;
    try { d = await api(method, path, body); if (done) toast(done); draw(); return true; } catch (e) { say(e); if (b?.isConnected) b.disabled = false; return false; }
  };

  function drawNew() {
    el.innerHTML = `<h1>Immich</h1>
      <p class="sub">One folder for your photos. Put them in, and RaidPilot sorts them by day and place for Immich to show.</p>
      <form class="card ph-new" id="phNew">
        <label class="f"><span>Name of the folder, in Shelf's files</span><input class="inp" id="phName" value="${esc(d.suggest)}" maxlength="200" autocomplete="off" spellcheck="false" required></label>
        <p class="muted small">It gets these folders. Your other files aren't touched.</p>
        <ul class="ph-tree">
          <li>${icon('folder', 18)}<div><b>Drop here</b><span>Put photos and videos in here, from a PC or a phone.</span></div></li>
          <li>${icon('folder', 18)}<div><b>Library</b><span>They end up here, like 2026/2026-12-25 Dubai/IMG_1234.jpg. Immich shows this folder.</span></div></li>
          <li>${icon('folder', 18)}<div><b>Needs a look</b><span>Photos without a date, and what isn't a photo.</span></div></li>
        </ul>
        <button class="btn primary">Make the folder</button>
      </form>`;
    $('#phNew', el).onsubmit = (e) => { e.preventDefault(); act($('.btn.primary', el), 'POST', '/api/immich/folder', { folder: $('#phName', el).value }, 'The folder is ready'); };
  }

  const recent = (x) => {
    const what = x.kind === 'sorted' ? `to <b>${esc(x.to)}</b>` : x.kind === 'copy' ? `an exact copy${x.to ? ` of one in <b>${esc(x.to)}</b>` : ''}` : 'to <b>Needs a look</b>';
    return `<li><span class="ph-n">${esc(x.name)}</span><span class="muted">${what}${x.how ? ` <span class="pill">${esc(x.how)}</span>` : ''}</span><span class="muted small">${ago(x.at)}</span></li>`;
  };

  function sorting() {
    const busy = d.todo > 0;
    const state = busy ? `Sorting ${d.doing.toLocaleString()} of ${d.todo.toLocaleString()}…` : d.waiting ? `${phCount(d.waiting, 'file')} waiting. They're sorted once they've been still for a minute.` : 'Nothing is waiting.';
    const l = more ? d.recent : d.recent.slice(0, 5);
    return `${d.error ? `<div class="err">${esc(d.error[0].toUpperCase() + d.error.slice(1))}.</div>` : ''}
      <div class="setting">${icon('folder', 22)}<div class="txt"><b>${esc(d.folder)} / Drop here</b><span>${state} ${d.sorted ? `Sorted so far: ${d.sorted.toLocaleString()}${d.copies ? `, exact copies: ${d.copies.toLocaleString()}` : ''}.` : ''}</span>
        ${busy ? `<div class="bar ph-bar"><i style="width:${Math.round(100 * d.doing / d.todo)}%"></i></div>` : ''}</div>
        ${d.shelf ? `<a class="btn sm" href="${inShelf('Drop here')}" target="_blank" rel="noopener">Open Drop here</a><a class="btn sm" href="${inShelf('Library')}" target="_blank" rel="noopener">Open the library</a>` : ''}</div>
      ${l.length ? `<ul class="ph-recent card">${l.map(recent).join('')}</ul>${d.recent.length > 5 ? `<button class="btn sm" id="phMore">${more ? 'Show fewer' : 'Show more'}</button>` : ''}` : ''}`;
  }

  function look() {
    if (!d.look.length) return '';
    const pics = d.look.filter((x) => x.pic).length;
    return `<h2>Needs a look <span class="pill warn">${d.look.length}</span></h2>
      <form class="card" id="phLook"><p class="muted small" style="margin-top:0">${pics ? 'Pick files that belong to one day, say which, and they go into the library. ' : ''}You can also open the folder and move or delete them yourself.</p>
      <div class="ph-look">${d.look.map((x, i) => `<label class="ph-one${x.pic ? '' : ' no'}">${x.pic ? `<input type="checkbox" data-i="${i}">` : ''}
        ${x.pic && d.shelf ? `<img loading="lazy" alt="" src="/app/shelf/api/thumb?p=${encodeURIComponent('/' + d.folder + '/Needs a look/' + x.name)}">` : icon('folder', 22)}
        <span class="ph-what"><b>${esc(x.name)}</b><span class="muted small">${phSize(x.size)} · ${esc(x.why)}</span></span></label>`).join('')}</div>
      ${pics ? `<div class="row ph-day"><label class="f"><span>Taken on</span><input class="inp" type="date" id="phDate" max="${new Date(Date.now() + 86400000).toISOString().slice(0, 10)}"></label>
        <label class="f grow"><span>Place, if you like</span><input class="inp" id="phPlace" maxlength="60" autocomplete="off"></label>
        <button class="btn primary" id="phSort" disabled>Sort them</button></div><p class="muted small" id="phHint" hidden></p>` : ''}
      ${d.shelf ? `<a class="btn sm" href="${inShelf('Needs a look')}" target="_blank" rel="noopener">Open the folder</a>` : ''}</form>`;
  }

  function immich() {
    const m = d.immich, deletes = d.choices.find((c) => c.id === 'deletes').on;
    const step = (n, done, title, body) => `<li class="${done ? 'done' : ''}"><span class="ph-step">${done ? '✓' : n}</span><div><b>${title}</b>${body}</div></li>`;
    const connect = `<form id="phConn" class="ph-form"><label class="f"><span>Immich's address at home</span><input class="inp" id="phUrl" data-ah="immich" value="${esc(m.url)}" placeholder="http://192.168.1.10:2283" autocapitalize="off" spellcheck="false" required></label>
        <label class="f"><span>API key</span><input class="inp" id="phKey" type="password" autocomplete="off" ${m.url ? 'placeholder="as it is"' : 'required'}></label>
        <details><summary>How to make the key</summary><p class="small">In Immich, signed in as its administrator: your picture, Account Settings, API Keys, New API Key. The photos will belong to that account. Tick only these rights:</p><p class="ph-rights">${d.rights.map((r) => `<code class="mono">${esc(r)}</code>`).join(' ')}</p></details>
        <div class="row"><button class="btn primary">Connect</button>${m.url ? '<button class="btn" type="button" id="phCancel">Cancel</button><button class="btn danger" type="button" id="phForget">Disconnect</button>' : ''}</div></form>`;
    const host = esc(d.host || '');
    const want = `<table class="ph-map"><tr><th>Config Type</th><td>Path</td></tr><tr><th>Container Path</th><td><code class="mono">/mnt/photos</code></td></tr>
        <tr><th>Host Path</th><td>${host ? `<code class="mono">${host}</code> <button type="button" class="btn sm" data-copy="${host}">Copy</button>` : `the folder <b>${esc(d.folder)}/Library</b>, where Shelf's files are on your server`}</td></tr>
        <tr><th>Access Mode</th><td><b>${deletes ? 'Read/Write' : 'Read Only'}</b></td></tr></table>`;
    if (!m.url || address) return `<div class="card">${connect}</div>`;
    const lost = m.error ? `<div class="err">${esc(m.error)}. <button class="btn sm" type="button" data-address>Change the connection</button></div>` : '';
    if (!m.library && !m.error) {
      const seen = m.mount;
      return `<ol class="card ph-steps">
        ${step(1, true, 'Immich is connected', `<p class="muted small">Version ${esc(m.version)} at ${esc(m.url)} <button class="btn sm" type="button" data-address>Change</button></p>`)}
        ${step(2, !!seen, 'Give Immich\'s container the folder', seen ? `<p class="muted small">${esc(seen.container)} has it at <code class="mono">${esc(seen.path)}</code>, ${seen.writable ? 'and may write to it' : 'read-only'}.</p>${mode(seen, deletes)}`
          : `<p class="small">On Unraid, under Docker: Immich, Edit, then Add another Path, Port, Variable, Label or Device. Apply restarts Immich.</p>${want}`)}
        ${step(3, false, 'Show it in Immich', `<p class="small">RaidPilot makes it an external library in Immich.</p><form class="row" id="phLib"><input class="inp grow" id="phPath" value="${esc(seen?.path || '/mnt/photos')}" aria-label="Path in Immich's container" spellcheck="false"><button class="btn primary">Add to Immich</button></form>`)}</ol>`;
    }
    const l = m.library;
    return `${lost}${l ? `<div class="setting"><div class="txt"><b>${phCount(l.assets, 'photo or video', 'photos and videos')} in Immich</b>
        <span>${m.scanError ? `<span class="ph-bad">${esc(m.scanError)}.</span>` : m.pending ? 'New photos: Immich looks in a moment.' : m.scanned ? `Immich last looked ${ago(m.scanned)}.` : ''} Immich ${esc(m.version)} at ${esc(m.url)}.</span></div>
        <button class="btn sm" id="phScan">Look now</button><button class="btn sm" type="button" data-address>Connection</button></div>` : ''}
      ${m.mount ? mode(m.mount, deletes) : m.unraid && !m.error ? `<div class="note">Immich's container doesn't have this folder now. It needs this path on Unraid:${want}</div>` : ''}`;
  }

  const mode = (x, deletes) => x.writable === deletes ? '' : `<div class="note">${deletes ? 'You chose that Immich may delete files here, but its container has the folder read-only.' : 'Immich could still delete files here: its container may write to the folder.'}
    On Unraid, under Docker: ${esc(x.container || 'Immich')}, Edit, and set the Access Mode of <code class="mono">${esc(x.path)}</code> to <b>${deletes ? 'Read/Write' : 'Read Only'}</b>.</div>`;

  function dump() {
    const m = d.immich;
    if (!m.url || !d.choices.find((c) => c.id === 'dump').on) return '';
    return `<div class="setting"><div class="txt"><b>Copy of Immich's database</b><span>${m.dumpError ? `<span class="ph-bad">${esc(m.dumpError)}.</span>` : m.dump ? `The newest: ${esc(m.dump)}.` : 'None yet.'} In ${esc(d.folder)} / Immich backup.</span></div>
      <button class="btn sm" id="phDump">Copy now</button></div>`;
  }

  function draw() {
    if (!d.folder) { drawNew(); return; }
    el.innerHTML = `<h1>Immich</h1>
      <p class="sub">Put photos into one folder. RaidPilot sorts them by day and place, and Immich shows them.</p>
      <div id="phSorting">${sorting()}</div><div id="phLooks">${look()}</div>
      <h2>In Immich</h2><div id="phImmich">${immich()}${dump()}</div>
      <h2>How it sorts</h2>
      <p class="muted small">This counts for new photos. What's in the library stays where it is: Immich would take a moved photo for a new one, and forget its albums and faces.</p>
      <div class="ph-choices">${d.choices.map((c) => `<label class="setting switch"><div class="txt"><b>${esc(c.title)}</b><span>${esc(c.text)}${c.id === 'deletes' ? '. While it is off, changes to a photo\'s date, place or description made in Immich can\'t be written beside it' : ''}.</span></div><input type="checkbox" data-c="${c.id}" ${c.on ? 'checked' : ''}></label>`).join('')}</div>
      <p class="small muted">Names of towns © <a href="https://www.geonames.org" target="_blank" rel="noopener">GeoNames</a>, <a href="https://creativecommons.org/licenses/by/4.0/" target="_blank" rel="noopener">CC BY 4.0</a>. They're on your server, so nobody is asked where a photo was taken.</p>
      <h2>From your phone</h2>
      <div class="card ph-phone"><p>The RaidPilot app can send new photos by itself. In its folder sync, add a folder: on the phone <b>DCIM/Camera</b>, on the server <b>${esc(d.folder)}/Drop here/Phone</b>.</p>
        <p><b>Two-way sync</b> leaves the photos on your phone, also after they're sorted here. <b>Move to server</b> takes them off the phone to free space.</p>
        <p class="muted small">If Immich's own app backs up the same photos too, Immich shows them twice: use one of the two.</p></div>`;
    bind();
  }

  function bind() {
    bindSorting(); bindLook(); bindImmich();
    $$('[data-c]', el).forEach((x) => { x.onchange = async () => {
      if (x.dataset.c === 'deletes' && x.checked && !await confirmBox('Let Immich delete files?', 'A photo that you delete in Immich is then deleted from the library folder too, once Immich empties its trash.', 'Let it')) { x.checked = false; return; }
      if (!await act(x, 'PUT', '/api/immich/choices', { [x.dataset.c]: x.checked })) x.checked = !x.checked;
    }; });
  }
  function bindSorting() { const b = $('#phMore', el); if (b) b.onclick = () => { more = !more; $('#phSorting', el).innerHTML = sorting(); bindSorting(); }; }
  function bindLook() {
    const f = $('#phLook', el), b = $('#phSort', el);
    if (!f || !b) return;
    const ticked = () => $$('[data-i]:checked', f).map((x) => d.look[+x.dataset.i]);
    const check = () => { b.disabled = !ticked().length || !$('#phDate', f).value; };
    f.onchange = (e) => {
      const l = ticked(), hint = $('#phHint', f), same = l.length > 0 && l.every((x) => x.date === l[0].date);
      if (e.target.dataset.i !== undefined) { hint.hidden = !same; if (same) hint.textContent = `As files, they were last changed on ${new Date(l[0].date + 'T12:00').toLocaleDateString(undefined, { dateStyle: 'long' })}. That can be the day, or the day they were copied.`; }
      check();
    };
    $('#phDate', f).oninput = check;
    f.onsubmit = (e) => { e.preventDefault(); if (!b.disabled) act(b, 'POST', '/api/immich/look', { files: ticked().map((x) => x.name), date: $('#phDate', f).value, place: $('#phPlace', f).value }, 'Sorted'); };
  }
  function bindImmich() {
    const box = $('#phImmich', el), on = (id, fn) => { const b = $(id, box); if (b) b.onclick = () => fn(b); };
    $$('[data-copy]', box).forEach((b) => { b.onclick = () => navigator.clipboard?.writeText(b.dataset.copy).then(() => toast('Copied')); });
    $$('[data-address]', box).forEach((b) => { b.onclick = () => { address = true; draw(); $('#phUrl', el).focus(); }; });
    on('#phCancel', () => { address = false; draw(); });
    on('#phForget', async (b) => {
      if (!await confirmBox('Disconnect Immich?', 'Photos are still sorted, but Immich isn\'t told about new ones. The library stays in Immich.', 'Disconnect')) return;
      address = false; act(b, 'DELETE', '/api/immich/connect');
    });
    on('#phScan', (b) => act(b, 'POST', '/api/immich/scan', {}, 'Immich is looking'));
    on('#phDump', (b) => act(b, 'POST', '/api/immich/dump', {}, 'Copied'));
    const c = $('#phConn', box), l = $('#phLib', box);
    if (c) c.onsubmit = (e) => { e.preventDefault(); const was = address; address = false; act($('.btn.primary', c), 'POST', '/api/immich/connect', { url: $('#phUrl', c).value, key: $('#phKey', c).value }, 'Immich is connected').then((ok) => { if (!ok) address = was; }); };
    if (l) l.onsubmit = (e) => { e.preventDefault(); act($('.btn.primary', l), 'POST', '/api/immich/library', { path: $('#phPath', l).value }, 'Immich has the folder now'); };
  }

  draw();
  // What's going on is drawn again by itself, but never under your hands.
  every(pg, 5000, async () => {
    if (!d.folder) return;
    let n;
    try { n = await api('GET', '/api/immich'); } catch { return; }
    const same = (k) => JSON.stringify(n[k]) === JSON.stringify(d[k]), lookSame = same('look'), imSame = same('immich');
    d = n;
    $('#phSorting', el).innerHTML = sorting(); bindSorting();
    if (!lookSame && !$('#phLooks :checked', el)) { $('#phLooks', el).innerHTML = look(); bindLook(); }
    if (!imSame && !address && !$('#phImmich form', el)) { $('#phImmich', el).innerHTML = immich() + dump(); bindImmich(); }
  });
}
