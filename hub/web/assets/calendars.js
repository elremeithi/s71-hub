'use strict';
// Settings → Calendars & contacts (calendars.go): the calendars and address books themselves, the
// devices that use them, and who else sees them. What's in them is on a page of its own
// (calendar.js). Shown by hub.js, whose helpers it uses.
async function pageCalendars(el, pg) {
  let d = await api('GET', '/api/calendars');
  const kinds = { calendar: ['Calendars', 'calendar', 'event or task', 'events and tasks'], contacts: ['Address books', 'address book', 'contact', 'contacts'] };
  const count = (x) => `${x.count.toLocaleString()} ${x.count === 1 ? kinds[x.kind][2] : kinds[x.kind][3]}`;
  const plain = 'This address isn\'t encrypted (http), so on the way anyone could read the password and your calendars.';
  // run changes something and shows the hub's answer. What went wrong is thrown for dialogs, else shown.
  const run = async (method, path, body, msg, raw) => {
    const r = await api(method, '/api/calendars' + path, body, raw);
    d = r.items ? r : await api('GET', '/api/calendars');
    draw();
    if (msg) toast(msg);
    return r;
  };
  const say = (e) => toast(e.message, 'bad');

  const form = (title, html, onSave, ok = 'Save') => {
    const x = dialog(`<form><div class="body"><h3>${esc(title)}</h3>${html}<div class="err hidden"></div></div>
      <div class="foot"><button class="btn primary">${esc(ok)}</button><button class="btn" type="button" data-close>Cancel</button></div></form>`);
    $('form', x.el).onsubmit = async (e) => {
      e.preventDefault();
      const b = $('.btn.primary', x.el), err = $('.err', x.el);
      b.disabled = true;
      try { await onSave(x.el, x); } catch (er) { err.textContent = er.message; err.classList.remove('hidden'); } finally { b.disabled = false; }
    };
    $('input', x.el)?.focus();
    return x;
  };

  const edit = (it, kind = it?.kind) => form(it ? it.name : `New ${kinds[kind][1]}`, `
      <label class="f"><span>Name</span><input class="inp" id="caName" maxlength="80" value="${esc(it?.name || '')}" placeholder="${kind === 'calendar' ? 'Family' : 'People'}"></label>
      <label class="f"><span>Colour</span><input class="cal-pick" type="color" id="caColor" value="${esc(it?.color || (kind === 'calendar' ? '#2f8fd8' : '#7a7a7a'))}"></label>`, async (f, x) => {
    const body = { kind, name: $('#caName', f).value, color: $('#caColor', f).value };
    await run(it ? 'PUT' : 'POST', '/items' + (it ? '/' + it.id : ''), body, it ? 'Saved' : 'Made');
    x.close();
  });

  // What someone else sees: each calendar not at all, to look at, or to change too.
  const pick = (id) => d.items.map((x) => `<div class="cal-share"><span class="cal-dot" style="background:${esc(x.color || '#888')}"></span><label for="cs-${esc(x.id)}">${esc(x.name)}</label>
      <select class="inp" id="cs-${esc(x.id)}" data-sh="${esc(x.id)}">${[['', 'Not shared'], ['r', 'Look'], ['rw', 'Look and change']].map(([k, n]) => `<option value="${k}" ${(x.shares[id] || '') === k ? 'selected' : ''}>${n}</option>`).join('')}</select></div>`).join('');
  const picked = (f) => Object.fromEntries($$('[data-sh]', f).filter((s) => s.value).map((s) => [s.dataset.sh, s.value]));

  const add = (guest) => form(guest ? 'Share with someone' : 'Add a device', `
      <p class="muted">${guest ? 'They get a password of their own for their phone or computer. It opens only the calendars and contacts you pick, and nothing else of the hub.' : 'It gets a password of its own, which opens your calendars and contacts and nothing else of the hub.'}</p>
      ${d.open ? `<div class="note"><b>Open the hub at its https address first,</b> if it has one. ${plain}</div>` : ''}
      <label class="f"><span>${guest ? 'Who is it for?' : 'Which device?'}</span><input class="inp" id="caDev" maxlength="80" placeholder="${guest ? 'Sam' : 'My phone'}"></label>${guest ? pick('') : ''}`, async (f, x) => {
    const r = await run('POST', '/devices', { name: $('#caDev', f).value, guest, shares: guest ? picked(f) : null });
    x.close();
    ready(r, guest);
  }, 'Make the password');

  const ready = (r, guest) => {
    const row = (t, v) => `<div class="setting"><div class="txt"><b>${t}</b><span class="mono cal-val">${esc(v)}</span></div><button class="btn sm" data-copy="${esc(v)}">Copy</button></div>`;
    const x = dialog(`<div class="body"><h3>Set it up on ${guest ? 'their' : 'the'} device</h3>
      <p class="muted"><b>The password is shown only now.</b> If it gets lost, remove it and make a new one.</p>
      <div class="cards">${row('Address', r.url)}${row('Name', r.user)}${row('Password', r.password)}</div>
      <h2>Android</h2><p>Install <b>DAVx⁵</b> from F-Droid or Google Play. Then scan this with the phone's camera, or tap the button if this is the phone: DAVx⁵ opens with everything filled in. In it, tick the calendars and address books you want.</p>
      ${r.qr ? `<div class="cal-qr">${r.qr}</div>` : ''}<div class="row" style="margin-top:10px"><a class="btn" href="${esc(r.link)}">Open in DAVx⁵</a></div>
      <h2>iPhone and iPad</h2><p>In Settings, find <b>Calendar accounts</b>, then Add account, Other, <b>Add CalDAV account</b>. Do the same under Contacts, with <b>Add CardDAV account</b>. Enter the address, name and password above.${d.open ? ' It asks whether to go on without encryption.' : ''}</p>
      <h2>Thunderbird</h2><p>New calendar, <b>On the network</b>, then the name and address above. For contacts: Address book, New, <b>Add CardDAV address book</b>.</p></div>
      <div class="foot"><button class="btn primary" data-close>Done</button></div>`, { wide: true });
    $$('[data-copy]', x.el).forEach((b) => { b.onclick = () => ptCopy(b.dataset.copy); }); // pctools.js
  };

  const broughtIn = (r) => {
    const n = r.kind === 'calendar' ? 'events and tasks' : 'contacts';
    if (!r.bad.length && r.done === r.total) { toast(`${r.name}: all ${r.total} ${n} are in`); return; }
    dialog(`<div class="body"><h3>${esc(r.name)}: ${r.done} of ${r.total} ${n} are in</h3>
      ${r.bad.length ? `<p>These couldn't be read, usually because of a broken date. Open the file you brought in to see them:</p><ul class="cal-bad">${r.bad.slice(0, 200).map((b) => `<li>${esc(b)}</li>`).join('')}</ul>${r.bad.length > 200 ? `<p class="muted">and ${r.bad.length - 200} more</p>` : ''}` : '<p>Compare the new one with the file you brought in, to see what is missing.</p>'}</div>
      <div class="foot"><button class="btn primary" data-close>OK</button></div>`);
  };

  const draw = () => {
    const on = d.on, up = d.state === 'running', mine = d.devices.filter((x) => !x.guest), guests = d.devices.filter((x) => x.guest);
    const state = !on ? '<span class="pill">Off</span>' : up ? '<span class="pill ok">Running</span>' : `<span class="pill ${d.state === 'starting' || d.state === 'stopped' ? 'warn' : 'bad'}">${esc(d.state === 'stopped' ? 'starting' : d.state)}</span>`;
    const sees = (id) => d.items.filter((x) => x.shares[id]).map((x) => esc(x.name) + (x.shares[id] === 'rw' ? ' (may change it)' : '')).join(', ');
    const names = (x) => d.devices.filter((p) => x.shares[p.id]).map((p) => p.name).join(', ');
    const dev = (x) => `<div class="setting"><span style="color:var(--muted)">${icon(x.guest ? 'users' : 'phone', 22)}</span><div class="txt"><b>${esc(x.name)}</b><span>${x.lastUsed ? 'Used ' + ago(x.lastUsed) : 'Not used yet'} · made ${when(x.created)}${x.guest ? `<br>${sees(x.id) ? 'Sees ' + sees(x.id) : 'Sees nothing now'}` : ''}</span></div>
        ${x.guest ? `<button class="btn sm" data-sees="${esc(x.id)}">What they see</button>` : ''}<button class="btn sm danger" data-rmdev="${esc(x.id)}">Remove</button></div>`;
    const item = (x) => `<div class="setting"><span class="cal-dot" style="background:${esc(x.color || '#888')}"></span><div class="txt"><b>${esc(x.name)}</b><span>${count(x)}${names(x) ? ' · shared with ' + esc(names(x)) : ''}</span></div>
        ${x.kind === 'contacts' ? `<label class="switch small" title="A calendar with everyone's birthday, on your devices"><input type="checkbox" data-bd="${esc(x.id)}" ${x.birthdays ? 'checked' : ''}> Birthdays calendar</label>` : ''}
        <a class="btn sm" href="/api/calendars/items/${esc(x.id)}/file" download>Download</a><button class="btn sm" data-ed="${esc(x.id)}">Edit</button><button class="btn sm danger" data-rm="${esc(x.id)}">Delete</button></div>`;
    const list = (k) => { const l = d.items.filter((x) => x.kind === k); return `<h2>${kinds[k][0]}</h2><div class="cards">${l.map(item).join('') || `<div class="setting"><div class="txt"><span>None yet.</span></div></div>`}</div>`; };
    el.innerHTML = `
      <h1>Calendars &amp; contacts</h1><p class="sub">Your calendars, tasks and contacts on this server, for your phone, Thunderbird and other apps, and on the hub's own page. They are kept as plain .ics and .vcf files, and are part of the hub's backups.</p>
      <div class="cards"><div class="setting"><span style="color:var(--muted)">${icon('calendars', 22)}</span><div class="txt"><b>Calendar and contacts server</b><span>${d.locked ? 'Off in the container settings (ENABLE_CALENDARS=false)' : on ? `At <span class="mono">${esc(d.url)}</span>` : 'Off: devices can\'t reach it'}</span></div>
        ${state}${on ? '<a class="btn sm primary" href="#/calendars">Open</a>' + (S.me.person ? '' : '<a class="btn sm" href="#/logs/calendars">Logs</a>') : ''}${S.me.person ? '' : `<label class="switch"><input type="checkbox" id="caOn" ${on ? 'checked' : ''} ${d.locked ? 'disabled' : ''} aria-label="Calendars and contacts on"></label>`}</div></div>
      ${d.error ? `<div class="err">${esc(d.error)}</div>` : ''}
      ${on && d.open ? `<div class="note"><b>Open the hub at its https address to set up devices,</b> if it has one. ${plain}</div>` : ''}
      ${on && up && !d.error ? `
      ${list('calendar')}${list('contacts')}
      <div class="row" style="margin-top:10px"><button class="btn" data-new="calendar">New calendar</button><button class="btn" data-new="contacts">New address book</button><button class="btn" id="caIn">Bring in a file</button><input type="file" id="caFile" accept=".ics,.vcf,.ical,.vcard,text/calendar,text/vcard" multiple hidden></div>
      <p class="muted small">Bring in the .ics and .vcf files you exported from Nextcloud, Google or an iPhone. Each becomes a new calendar or address book, so what you already have stays as it is.</p>
      <h2>Your devices</h2><div class="cards">${mine.map(dev).join('')}<div class="setting"><div class="txt"><b>${mine.length ? 'Add another device' : 'Add your phone or computer'}</b><span>Each device gets its own password, so you can remove a lost one without changing the others.</span></div><button class="btn ${mine.length ? '' : 'primary'}" id="caDevice">Add a device</button></div></div>
      <h2>Other people</h2><div class="cards">${guests.map(dev).join('')}<div class="setting"><div class="txt"><b>Share with someone</b><span>For family: they see only the calendars you pick, in their own calendar app. You choose whether they may change them.</span></div><button class="btn" id="caGuest" ${d.items.length ? '' : 'disabled title="Make a calendar first"'}>Share</button></div></div>` : ''}
      ${on && d.deleted.length ? `<h2>Deleted</h2><p class="sub">Kept for 30 days, whether deleted here or on a device.</p><div class="cards">${d.deleted.map((x) => `<div class="setting"><div class="txt"><b>${esc(x.name)}</b><span>${x.kind === 'calendar' ? 'Calendar' : 'Address book'}, deleted ${when(x.at)}</span></div><button class="btn sm" data-back="${esc(x.file)}" ${up ? '' : 'disabled'}>Bring back</button></div>`).join('')}</div>` : ''}`;

    const by = (list, id) => list.find((x) => x.id === id);
    if ($('#caOn', el)) $('#caOn', el).onchange = async (e) => {
      const want = e.target.checked;
      try { await api('PUT', '/api/services/calendars', { on: want }); toast(want ? 'Starting' : 'Switched off'); loadMe().then(renderNav).catch(() => {}); } catch (er) { say(er); }
      setTimeout(refresh, 700);
    };
    $$('[data-new]', el).forEach((b) => { b.onclick = () => edit(null, b.dataset.new); });
    $$('[data-ed]', el).forEach((b) => { b.onclick = () => edit(by(d.items, b.dataset.ed)); });
    $$('[data-bd]', el).forEach((b) => { b.onchange = () => run('PUT', `/items/${b.dataset.bd}/birthdays`, { on: b.checked }, b.checked ? 'The birthdays are a calendar now: tick it on your devices' : 'The birthdays calendar is gone').catch((e) => { say(e); draw(); }); });
    $$('[data-rm]', el).forEach((b) => {
      b.onclick = async () => {
        const x = by(d.items, b.dataset.rm);
        if (await confirmBox(`Delete ${x.name}?`, `${x.count ? 'Its ' + count(x) + ' go' : 'It goes'} from every device too.${x.count ? ' A copy is kept here for 30 days.' : ''}`, 'Delete', true)) run('DELETE', '/items/' + x.id, undefined, 'Deleted').catch(say);
      };
    });
    $$('[data-rmdev]', el).forEach((b) => {
      b.onclick = async () => {
        const x = by(d.devices, b.dataset.rmdev);
        if (await confirmBox(`Remove ${x.name}?`, 'Its password stops working at once. What is on the device already stays there until its account is removed too.', 'Remove', true)) run('DELETE', '/devices/' + x.id, undefined, 'Removed').catch(say);
      };
    });
    $$('[data-sees]', el).forEach((b) => {
      b.onclick = () => { const x = by(d.devices, b.dataset.sees); form(`What ${x.name} sees`, pick(x.id), async (f, dl) => { await run('PUT', '/devices/' + x.id, { shares: picked(f) }, 'Saved'); dl.close(); }); };
    });
    $$('[data-back]', el).forEach((b) => { b.onclick = async () => { b.disabled = true; try { broughtIn(await run('POST', `/deleted/${encodeURIComponent(b.dataset.back)}/restore`)); } catch (e) { say(e); b.disabled = false; } }; });
    if (!$('#caIn', el)) return;
    $('#caDevice', el).onclick = () => add(false);
    $('#caGuest', el).onclick = () => add(true);
    const file = $('#caFile', el), inBtn = $('#caIn', el);
    inBtn.onclick = () => { file.value = ''; file.click(); };
    file.onchange = async () => {
      const files = [...file.files];
      for (const f of files) {
        busy = true;
        const b = $('#caIn', el); // the page may have been drawn again meanwhile
        if (b) { b.disabled = true; b.textContent = `Bringing in ${f.name}…`; }
        try { broughtIn(await run('POST', '/import?name=' + encodeURIComponent(f.name.replace(/\.[^.]*$/, '')), undefined, '', f)); } catch (e) { toast(`${f.name}: ${e.message}`, 'bad'); }
      }
      busy = false; draw();
    };
  };
  let busy = false;
  const refresh = async () => {
    if (busy || pg.dead || $('.backdrop')) return;
    try { const x = await api('GET', '/api/calendars'); if (!busy && !pg.dead && !$('.backdrop') && JSON.stringify(x) !== JSON.stringify(d)) { d = x; draw(); } } catch { /* next time */ }
  };
  draw();
  every(pg, 3000, refresh);
}
