'use strict';
// Drop (drop.go): links that let guests look at one folder of your files, or add to it, with only a
// browser. Shown by hub.js, whose helpers it uses. The guests' own page is in web/drop.
async function pageDrop(el, pg) {
  let d = await api('GET', '/api/drop');
  const GB = 2 ** 30;
  const what = (l) => l.look && l.add ? 'Look and add' : l.look ? 'Only look' : 'Only add';
  const day = (s) => new Date(s + 'T12:00').toLocaleDateString(undefined, { day: 'numeric', month: 'long', year: 'numeric' });
  const plus = (n) => { const t = new Date(d.today + 'T12:00Z'); t.setUTCDate(t.getUTCDate() + n); return t.toISOString().slice(0, 10); };
  const big = (s) => s[0].toUpperCase() + s.slice(1);
  const say = (e) => toast(big(e.message), 'bad');
  const run = async (method, path, body, msg) => {
    d = await api(method, '/api/drop' + path, body);
    draw();
    if (msg) toast(msg);
    return d;
  };
  const form = (title, html, ok, onSave) => {
    const x = dialog(`<form><div class="body"><h3>${esc(title)}</h3>${html}<div class="err hidden" role="alert"></div></div>
      <div class="foot"><button class="btn primary">${esc(ok)}</button><button class="btn" type="button" data-close>Cancel</button></div></form>`);
    $('form', x.el).onsubmit = async (e) => {
      e.preventDefault();
      const b = $('.foot .primary', x.el), err = $('.err', x.el);
      b.disabled = true; err.classList.add('hidden');
      try { await onSave(x.el); x.close(); } catch (er) { err.textContent = big(er.message) + (/[.!?]$/.test(er.message) ? '' : '.'); err.classList.remove('hidden'); err.scrollIntoView({ block: 'nearest' }); } finally { b.disabled = false; }
    };
    return x;
  };

  const address = () => {
    const x = form('Address for guests', `
      <p class="muted">Guests get an address of their own, which leads to port ${esc(d.port)} of this container and to nothing else. The hub's own address never opens a guest link.</p>
      <ol class="drop-steps"><li>In Unraid, edit the S71-Hub container and check that <b>Drop port</b> is set.</li>
        <li>In your reverse proxy or Cloudflare Tunnel, send a name like <span class="mono">share.example.com</span> to that port, with https.</li>
        <li>Enter that address here.</li></ol>
      <label class="f"><span>Address</span><input class="inp" id="drAddr" data-ah="drop" value="${esc(d.address)}" placeholder="https://share.example.com" autocomplete="off" spellcheck="false" inputmode="url"></label>
      ${d.trustProxy ? '' : '<p class="muted small">If guests come through a proxy or Cloudflare, also set <span class="mono">HUB_TRUST_PROXY</span> to true in the container settings. Otherwise the hub sees them all at one address: the proxy\'s.</p>'}`, 'Save',
    (f) => run('PUT', '/address', { address: $('#drAddr', f).value }, 'Saved'));
    $('#drAddr', x.el).focus();
  };

  // ---------- making and changing a link ----------
  const edit = (l) => {
    const share = (v, now) => `<label class="drop-may"><input type="radio" name="drMay" value="${v}" ${now ? 'checked' : ''}><span><b>${{ both: 'Look and add', look: 'Only look', add: 'Only add' }[v]}</b><small>${{ both: 'Guests see and download what is in the folder, and add their own files.', look: 'Guests see and download what is in the folder.', add: 'Guests add files, but don\'t see what is there.' }[v]}</small></span></label>`;
    const may = l ? (l.look && l.add ? 'both' : l.look ? 'look' : 'add') : 'both';
    let at = '', okHere = false;
    const x = form(l ? `Change ${l.name}` : 'New link', `
      ${l ? `<p class="muted">Folder: <b>${esc(l.folder)}</b>. For another folder, make a new link.</p>` : '<div class="f"><span class="drop-lab">Folder in Shelf that guests get</span><div class="drop-pick" id="drPick"></div></div>'}
      <label class="f"><span>Name, which guests see</span><input class="inp" id="drName" maxlength="80" value="${esc(l?.name || '')}" placeholder="${l ? '' : 'Same as the folder'}"></label>
      <fieldset class="f drop-set"><legend class="drop-lab">What may guests do?</legend>${share('both', may === 'both')}${share('look', may === 'look')}${share('add', may === 'add')}</fieldset>
      <label class="f"><span>Last day</span><input class="inp" type="date" id="drEnds" required min="${plus(0)}" max="${plus(365)}" value="${l && l.open ? l.lastDay : plus(30)}"></label>
      <div class="row drop-limits" id="drLimits"><label class="f"><span>All files together, in GB</span><input class="inp" type="number" id="drAll" min="0.01" step="any" value="${l?.maxBytes ? +(l.maxBytes / GB).toFixed(2) : 20}"></label>
        <label class="f"><span>One file, in GB</span><input class="inp" type="number" id="drOne" min="0.01" step="any" value="${l?.maxFile ? +(l.maxFile / GB).toFixed(2) : 4}"></label></div>
      <label class="f"><span>Password (optional)</span><input class="inp" id="drPass" maxlength="100" autocomplete="off" spellcheck="false" placeholder="${l?.password ? 'Unchanged' : 'None'}"></label>
      ${l?.password ? '<label class="row small"><input type="checkbox" id="drNoPass"> Remove the password</label>' : '<p class="muted small">Without one, everyone who gets the link can use it. Send the password another way than the link.</p>'}`, l ? 'Save' : 'Make the link',
    async (f) => {
      const v = $('[name=drMay]:checked', f).value, pw = $('#drPass', f).value.trim(), off = $('#drNoPass', f)?.checked;
      const body = { name: $('#drName', f).value, look: v !== 'add', add: v !== 'look', ends: $('#drEnds', f).value, maxBytes: Math.round(+$('#drAll', f).value * GB), maxFile: Math.round(+$('#drOne', f).value * GB) };
      if (pw || off) body.password = off ? '' : pw;
      if (l) { await run('PUT', '/links/' + l.id, body, 'Saved'); return; }
      if (!at || !okHere) throw new Error('Open the folder that guests should get.');
      const r = await run('POST', '/links', { ...body, folder: at }, '');
      setTimeout(() => card(r.links.find((y) => y.id === r.made), true));
    });
    const limits = () => $('#drLimits', x.el).classList.toggle('hidden', $('[name=drMay]:checked', x.el).value === 'look');
    $$('[name=drMay]', x.el).forEach((r) => { r.onchange = limits; });
    limits();
    if (l) return;
    // the folder: open one after the other; the one that's open is the one guests get
    const pick = $('#drPick', x.el);
    const open = async (p) => {
      let r;
      try { r = await api('GET', '/api/drop/folders?path=' + encodeURIComponent(p)); } catch (e) { say(e); return; }
      at = r.path; okHere = !r.refused;
      $('.err', x.el).classList.add('hidden');
      const parts = at ? at.split('/') : [];
      pick.innerHTML = `<div class="drop-path"><button type="button" class="btn sm" data-go="">Shelf</button>${parts.map((n, i) => `<span aria-hidden="true">/</span><button type="button" class="btn sm" data-go="${esc(parts.slice(0, i + 1).join('/'))}">${esc(n)}</button>`).join('')}</div>
        <div class="drop-dirs">${r.folders.map((n) => `<button type="button" data-go="${esc(at ? at + '/' + n : n)}">${icon('folder', 18)}<span>${esc(n)}</span></button>`).join('') || '<p class="muted small">No folders in here.</p>'}</div>
        <div class="row"><input class="inp grow" id="drNew" maxlength="100" placeholder="Name of a new folder" aria-label="Name of a new folder"><button type="button" class="btn sm" id="drMk">Make it here</button></div>
        <p class="small ${r.refused ? 'muted' : ''}" id="drGets">${r.refused ? esc(at ? big(r.refused) + '.' : 'Open a folder, or make a new one.') : `Guests get: <b>${esc(at)}</b>, with the folders in it.`}</p>`;
      $$('[data-go]', pick).forEach((b) => { b.onclick = () => open(b.dataset.go); });
      const mk = async () => {
        const n = $('#drNew', pick).value.trim();
        if (!n) { $('#drNew', pick).focus(); return; }
        try { await open((await api('POST', '/api/drop/folders', { path: at, name: n })).path); } catch (e) { say(e); }
      };
      $('#drMk', pick).onclick = mk;
      $('#drNew', pick).onkeydown = (e) => { if (e.key === 'Enter') { e.preventDefault(); mk(); } };
    };
    open('');
  };

  // ---------- one link: its address and QR code, and what guests added ----------
  const card = async (l, made) => {
    if (!l) return;
    let q;
    try { q = await api('GET', `/api/drop/links/${l.id}/qr`); } catch (e) { say(e); return; }
    const x = dialog(`<div class="body"><h3>${made ? 'The link is ready' : esc(l.name)}</h3>
      <p class="muted">${made ? 'Send it to your guests, or let them scan the code.' : 'Guests scan this with their phone\'s camera.'} ${l.password ? 'Tell them the password another way.' : 'Everyone who has it can use it.'}</p>
      <div class="cal-qr">${q.svg}</div>
      <p class="mono cal-val drop-url">${esc(l.url)}</p></div>
      <div class="foot"><button class="btn primary" id="drCopy">Copy link</button><a class="btn" download="link-qr.png" href="${esc(q.png)}">Save the code</a><button class="btn" data-close>Close</button></div>`);
    $('#drCopy', x.el).onclick = () => ptCopy(l.url); // pctools.js
  };
  const added = async (l) => {
    let r;
    try { r = await api('GET', `/api/drop/links/${l.id}/added`); } catch (e) { say(e); return; }
    const list = r.added || [], sum = Object.create(null); // guests choose their names, also ones like __proto__
    list.forEach((a) => { const s = sum[a.by] ||= { n: 0, b: 0 }; s.n++; s.b += a.size; });
    dialog(`<div class="body"><h3>Added to ${esc(l.name)}</h3>
      ${list.length ? `<p class="muted">${Object.entries(sum).map(([n, s]) => `<b>${esc(n)}</b>: ${s.n} ${s.n === 1 ? 'file' : 'files'}, ${bytes(s.b)}`).join(' · ')}</p>
      <div class="drop-added">${list.map((a) => `<div><b>${esc(a.file)}</b><span class="muted small">${esc(a.by)} · ${when(a.at)} · ${bytes(a.size)}${a.from ? ' · from ' + esc(a.from) : ''}</span></div>`).join('')}</div>
      ${r.files > list.length ? `<p class="muted small">The last ${list.length} of ${r.files} files.</p>` : ''}<p class="muted small">The names are what guests entered themselves.</p>` : '<p class="muted">Nothing yet.</p>'}</div>
      <div class="foot"><button class="btn primary" data-close>Close</button></div>`, { wide: true });
  };

  const draw = () => {
    const left = (l) => { const n = Math.round((new Date(l.lastDay) - new Date(d.today)) / 864e5); return n > 1 ? n + ' days left' : n === 1 ? 'one day left' : 'ends tonight'; };
    const row = (l) => `<div class="setting drop-link" data-id="${esc(l.id)}"><span style="color:var(--muted)">${icon(l.password ? 'key' : 'drop', 22)}</span>
        <div class="txt"><b>${esc(l.name)} <span class="pill ${l.open ? 'ok' : ''}">${l.open ? 'Open' : 'Ended'}</span></b>
          <span>${esc(l.folder)} · ${what(l)}${l.password ? ' · with a password' : ''}<br>
          ${l.open ? `Until ${day(l.lastDay)} (${left(l)})` : `Ended ${when(l.ends)}`} · opened ${l.opened === 1 ? 'once' : (l.opened || 0) + ' times'}${l.lastOpen ? ', last ' + ago(l.lastOpen) : ''}</span>
          ${l.add || l.files ? `<div class="bar drop-bar" title="${bytes(l.bytes)} of ${bytes(l.maxBytes)}"><i style="width:${Math.min(100, l.maxBytes ? 100 * l.bytes / l.maxBytes : 0)}%"></i></div><span>${l.files} ${l.files === 1 ? 'file' : 'files'} added, ${bytes(l.bytes)} of ${bytes(l.maxBytes)}${l.sending ? ` · ${l.sending} on the way` : ''}</span>` : ''}
          ${l.problem ? `<div class="err">${esc(big(l.problem))}. Guests see that the link doesn't work.</div>` : ''}</div>
        <div class="row drop-do">${l.open && l.url ? '<button class="btn sm primary" data-do="copy">Copy link</button><button class="btn sm" data-do="qr">QR code</button>' : ''}${l.add || l.files ? '<button class="btn sm" data-do="added">Who added what</button>' : ''}<button class="btn sm" data-do="edit">${l.open ? 'Change' : 'Open again'}</button>${l.open ? '<button class="btn sm" data-do="end">End now</button>' : ''}<button class="btn sm danger" data-do="del">Delete</button></div></div>`;
    el.innerHTML = `
      <h1>Drop</h1><p class="sub">Links for guests. Everyone who gets one can look at one folder of your files, or add to it, with only a browser.</p>
      ${d.problem ? `<div class="err"><b>Guest links don't work now.</b> Port ${esc(d.port)} can't be opened: ${esc(d.problem)}. Set another one with <span class="mono">DROP_LISTEN</span> in the container settings.</div>` : ''}
      ${!d.shelf ? '<div class="note">Shelf is off, so guests see names instead of small pictures. Larger views and downloads work.</div>' : ''}
      <div class="cards"><div class="setting"><span style="color:var(--muted)">${icon('globe', 22)}</span><div class="txt"><b>Address for guests</b><span>${d.address ? `<span class="mono">${esc(d.address)}</span>, which has to lead to port ${esc(d.port)} of this container` : `Not set yet. Links need an address of their own, which leads to port ${esc(d.port)} of this container.`}</span></div>
        ${d.up ? '<span class="pill ok">Listening</span>' : '<span class="pill bad">Closed</span>'}${d.address ? `<a class="btn sm" href="${esc(d.address)}/" target="_blank" rel="noopener noreferrer" title="When the address works, the page that opens says: Open your link">Try it</a>` : ''}<button class="btn ${d.address ? 'sm' : 'primary'}" id="drSet">${d.address ? 'Change' : 'Set up'}</button></div></div>
      ${d.open ? '<div class="note"><b>This address isn\'t encrypted (http).</b> On the way, others could read the files and use the link. Use https, except to try things out at home.</div>' : ''}
      ${d.sameHost ? '<div class="note"><b>This is the hub\'s own name with another port.</b> Browsers then send your hub sign-in to the guests\' port too. It ignores that, but a name of its own is safer.</div>' : ''}
      ${d.someCountries ? '<div class="note"><b>The firewall lets in only some countries.</b> Guests who are elsewhere can\'t open a link. Add their country under <a href="#/firewall">Firewall</a>.</div>' : ''}
      <div class="row drop-head"><h2>Links</h2>${d.address ? '<button class="btn primary" id="drAdd">New link</button>' : ''}</div>
      <div class="cards">${d.links.map(row).join('') || `<div class="setting"><div class="txt"><span>${d.address ? 'None yet.' : 'Set the address first.'}</span></div></div>`}</div>`;
    $('#drSet', el).onclick = address;
    if ($('#drAdd', el)) $('#drAdd', el).onclick = () => edit();
    $$('[data-do]', el).forEach((b) => {
      const l = d.links.find((x) => x.id === b.closest('[data-id]').dataset.id);
      b.onclick = async () => {
        switch (b.dataset.do) {
          case 'copy': ptCopy(l.url); break;
          case 'qr': card(l); break;
          case 'added': added(l); break;
          case 'edit': edit(l); break;
          case 'end': if (await confirmBox(`End ${l.name}?`, 'The link stops working at once, also for guests who are using it now. Files that aren\'t finished are dropped. You can open it again later.', 'End now', true)) run('POST', `/links/${l.id}/end`, {}, 'Ended').catch(say); break;
          case 'del': if (await confirmBox(`Delete ${l.name}?`, `The link and the list of who added what go away for good. The folder <b>${esc(l.folder)}</b> and its files stay.`, 'Delete', true)) run('DELETE', '/links/' + l.id, undefined, 'Deleted').catch(say); break;
        }
      };
    });
  };
  draw();
  every(pg, 5000, async () => {
    if ($('.backdrop')) return;
    try { const x = await api('GET', '/api/drop'); if (!pg.dead && !$('.backdrop') && JSON.stringify(x) !== JSON.stringify(d)) { d = x; draw(); } } catch { /* next time */ }
  });
}
