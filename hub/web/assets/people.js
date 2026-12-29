// Settings, People (the owner's): who else signs in to this RaidPilot, and what's open to them.
// And a person's own account, which is what Settings is for them. (people.go, people_api.go)
'use strict';

const peopleCode = (d, title, extra) => askSignInCode({ codeKind: d.codeKind }, title, extra);

// showInvite shows a new link once: it isn't kept anywhere, only its hash.
function showInvite(r) {
  const until = new Date(r.until).toLocaleDateString(undefined, { dateStyle: 'medium' });
  const home = /^https?:\/\/(\d+\.|\[|localhost)/.test(r.link);
  const d = dialog(`<div class="body"><h3>Link for ${esc(r.name)}</h3>
    <p class="muted">Send it to them, or let them scan it. They choose their own password there and are signed in. It works once, until ${esc(until)}, and it isn't shown again.</p>
    <div class="invite-qr">${r.qr || ''}</div>
    <label class="f"><span>Link</span><input class="inp mono" id="ivLink" readonly value="${esc(r.link)}"></label>
    <p class="dim small">Their username is <b>${esc(r.user)}</b>.${home ? ' This link has your home address in it, so it works only at home. Open RaidPilot at its name on the internet to make one that works from anywhere.' : ''}</p></div>
    <div class="foot"><button class="btn primary" id="ivCopy">Copy the link</button><button class="btn" data-close>Done</button></div>`);
  $('#ivCopy', d.el).onclick = async () => { try { await navigator.clipboard.writeText(r.link); toast('Copied'); } catch { $('#ivLink', d.el).select(); toast('Press Ctrl+C to copy it'); } };
  $('#ivLink', d.el).onfocus = (e) => e.target.select();
}

const peopleBoxes = (d, may) => `<div class="may">${d.services.map((v) => `<label class="chk"><input type="checkbox" value="${esc(v.id)}" ${may.includes(v.id) ? 'checked' : ''}> ${icon(v.id, 16)} ${esc(v.name)}${v.on ? '' : ' <span class="dim small">(switched off in RaidPilot)</span>'}${v.note ? `<span class="dim small may-note">${esc(v.note)}</span>` : ''}</label>`).join('')}</div>`;
// Their files: a folder in the owner's Shelf, asked for only when something open to them shows files.
const peopleFolder = (value) => `<label class="f hidden" id="ppFolderBox"><span>Their folder in your Shelf</span><input class="inp" id="ppFolder" maxlength="400" spellcheck="false" autocapitalize="none" value="${esc(value)}"><span class="dim small" style="margin-top:4px">Shelf and Office show them this folder and nothing outside it. It's made if it isn't there, and you see it in your own Shelf.</span></label>`;
function peopleFolderShows(el) {
  const show = () => $('#ppFolderBox', el).classList.toggle('hidden', !peoplePicked(el).some((id) => id === 'shelf' || id === 'office' || id === 'pdfcraft'));
  $$('.may input', el).forEach((c) => c.addEventListener('change', show));
  show();
}
const peoplePicked = (el) => $$('.may input:checked:not([data-door])', el).map((c) => c.value);
// The other sites and apps: behind the gateway, or signing in with RaidPilot (signin_apps.js).
const peopleDoors = (d, has, mail) => (d.doors.length ? `<div class="f" style="margin-top:14px"><span>Other sites and apps</span><div class="may">${d.doors.map((v) => `<label class="chk"><input type="checkbox" data-door="${v.app ? 'app' : 'site'}" value="${esc(v.id)}" ${has.includes(v.id) ? 'checked' : ''}> ${icon(v.app ? 'key' : 'globe', 16)} ${esc(v.name)}</label>`).join('')}</div><span class="dim small" style="margin-top:4px">What they can do there is up to that site or app, so look at its own users too.</span></div>` : '')
  + `<label class="f hidden" id="ppMailBox" style="margin-top:12px"><span>Their e-mail address in these apps</span><input class="inp" id="ppMail" type="email" maxlength="254" spellcheck="false" autocapitalize="none" value="${esc(mail)}" placeholder="sara@example.com"><span class="dim small" style="margin-top:4px">Many apps find an account by it, so only you can set it. Use one that's really theirs.</span></label>`;
const peopleDoorsPicked = (el) => $$('[data-door]:checked', el).map((c) => c.value);
function peopleMailShows(el) {
  const show = () => $('#ppMailBox', el).classList.toggle('hidden', !$('[data-door=app]:checked', el) && !$('#ppMail', el).value);
  $$('[data-door]', el).forEach((c) => c.addEventListener('change', show));
  show();
}

async function pagePeople(el, pg) {
  let d = await api('GET', '/api/people');
  const act = async (fn, done) => { try { const r = await fn(); if (r?.people) d = r; else d = await api('GET', '/api/people'); if (done) toast(done); } catch (e) { toast(e.message, 'bad'); } draw(); };
  const state = (p) => (p.trouble ? ['bad', p.trouble] : p.off ? ['', 'Switched off'] : p.waiting ? (p.inviteUntil ? ['warn', 'Invited, not in yet'] : ['warn', 'Needs a new link']) : ['ok', 'Can sign in']);
  const draw = () => {
    if (pg.dead) return;
    el.innerHTML = `<h1>People</h1><p class="sub">Give family or friends a sign-in of their own. Everyone gets their own files, chat, calendars, podcasts, links, timeline and clipboard, and never sees yours. Their files are in a folder of your Shelf, so you can see those; the rest isn't shown to you. You choose what's open to them; everything else in RaidPilot stays yours alone. ArrDeck and Torrents are the same ones you use, and they can do less there than you.</p>
      <div class="row" style="margin-bottom:14px"><button class="btn primary" id="ppNew">Add someone…</button><a class="btn" href="#/settings">Back to Settings</a></div>
      <div class="cards"><div class="setting"><span style="color:var(--muted)">${icon('users', 22)}</span><div class="txt"><b>${esc(d.owner)}</b><span>You, the owner. Your password is set in the container settings.</span></div><span class="pill accent">Everything</span></div>
      ${d.people.map((p) => { const [k, t] = state(p); return `<div class="setting"><span style="color:var(--muted)">${icon('users', 22)}</span>
        <div class="txt"><b>${esc(p.name || p.user)}${p.name && p.name.toLowerCase() !== p.user ? ` <span class="dim small">${esc(p.user)}</span>` : ''}</b>
          <span>${[...p.may.map((id) => esc(d.services.find((v) => v.id === id)?.name || id)), ...p.doors.map((id) => esc(d.doors.find((v) => v.id === id)?.name || id))].join(', ') || 'Nothing is open to them yet'}${p.may.includes('shelf') || p.may.includes('office') || p.may.includes('pdfcraft') ? `<br>Files in Shelf: ${esc(p.folder)}` : ''}<br>${p.devices ? `${p.devices} signed-in device${p.devices === 1 ? '' : 's'}, last seen ${ago(p.seen)}` : 'No signed-in devices'}${p.codes ? ' · authenticator app' : ''}${p.passkeys ? ' · passkey' : ''}</span></div>
        <span class="pill ${k}">${esc(t)}</span><button class="btn sm" data-edit="${esc(p.id)}">Change</button></div>`; }).join('')}</div>
      ${d.people.length ? '' : '<p class="muted">Nobody else yet.</p>'}`;
    $('#ppNew', el).onclick = add;
    $$('[data-edit]', el).forEach((b) => { b.onclick = () => edit(d.people.find((p) => p.id === b.dataset.edit)); });
  };
  const add = () => {
    const w = dialog(`<div class="body"><h3>Add someone</h3>
      <label class="f"><span>Name</span><input class="inp" id="ppName" maxlength="40" placeholder="For example: Sara"></label>
      <label class="f"><span>Username, to sign in with</span><input class="inp" id="ppUser" maxlength="32" autocapitalize="none" spellcheck="false" placeholder="sara"></label>
      <div class="f"><span>Open to them</span>${peopleBoxes(d, [])}</div>
      ${peopleFolder('')}
      ${peopleDoors(d, [], '')}
      <p class="dim small">You get a link to send them. They choose their own password with it.</p></div>
      <div class="foot"><button class="btn primary" id="ppAdd">Continue</button><button class="btn" data-close>Cancel</button></div>`);
    const name = $('#ppName', w.el), user = $('#ppUser', w.el), folder = $('#ppFolder', w.el);
    const usual = () => { folder.placeholder = 'People/' + (user.value.trim().toLowerCase() || 'sara'); };
    let typed = false;
    user.oninput = () => { typed = true; usual(); };
    name.oninput = () => { if (!typed) user.value = name.value.toLowerCase().normalize('NFD').replace(/[^a-z0-9._-]/g, ''); usual(); };
    usual();
    peopleFolderShows(w.el);
    peopleMailShows(w.el);
    name.focus();
    $('#ppAdd', w.el).onclick = async () => {
      if (!/^[a-z0-9][a-z0-9._-]{1,31}$/i.test(user.value.trim())) { user.focus(); toast('A username has 2 to 32 letters a to z, digits, dots, dashes or underscores', 'bad'); return; }
      const a = await peopleCode(d, 'Add ' + (name.value.trim() || user.value.trim()));
      if (!a) return;
      try {
        const r = await api('POST', '/api/people', { user: user.value, name: name.value, may: peoplePicked(w.el), folder: folder.value, doors: peopleDoorsPicked(w.el), mail: $('#ppMail', w.el).value, code: a.code });
        w.close(); showInvite(r); d = await api('GET', '/api/people'); draw();
      } catch (e) { toast(e.message, 'bad'); }
    };
  };
  const edit = (p) => {
    const who = p.name || p.user;
    const w = dialog(`<div class="body"><h3>${esc(who)}</h3>
      <label class="f"><span>Name</span><input class="inp" id="ppName" maxlength="40" value="${esc(p.name)}"></label>
      <div class="f"><span>Open to them</span>${peopleBoxes(d, p.may)}</div>
      ${peopleFolder(p.folder)}
      ${peopleDoors(d, p.doors, p.mail)}
      <div class="row" style="margin-top:14px"><button class="btn sm" id="ppLink">${p.waiting ? 'New invitation link' : 'Link for a new password'}</button>
        ${p.devices ? '<button class="btn sm" id="ppOut">Sign out everywhere</button>' : ''}
        <button class="btn sm" id="ppOff">${p.off ? 'Switch on again' : 'Switch off'}</button><button class="btn sm danger" id="ppDel">Remove…</button></div></div>
      <div class="foot"><button class="btn primary" id="ppSave">Save</button><button class="btn" data-close>Cancel</button></div>`);
    const put = async (body, opens, done) => {
      let code = '';
      if (opens) { const a = await peopleCode(d, 'Open more to ' + who); if (!a) return; code = a.code; }
      w.close();
      act(() => api('PUT', '/api/people/' + p.id, { ...body, code }), done);
    };
    peopleFolderShows(w.el);
    peopleMailShows(w.el);
    $('#ppSave', w.el).onclick = () => {
      const may = peoplePicked(w.el), folder = $('#ppFolder', w.el).value.trim();
      const moved = folder !== p.folder && (folder || p.folder !== 'People/' + p.user);
      const doors = peopleDoorsPicked(w.el), mail = $('#ppMail', w.el).value.trim();
      put({ name: $('#ppName', w.el).value, may, folder, doors, mail }, moved || mail.toLowerCase() !== p.mail || may.some((id) => !p.may.includes(id)) || doors.some((id) => !p.doors.includes(id)), moved ? 'Saved. Files in the old folder stay there' : 'Saved');
    };
    $('#ppOff', w.el).onclick = () => put({ off: !p.off }, p.off, p.off ? 'Switched on' : 'Switched off, and signed out everywhere');
    const out = $('#ppOut', w.el);
    if (out) out.onclick = () => { w.close(); act(() => api('POST', `/api/people/${p.id}/signout`), 'Signed out everywhere'); };
    $('#ppLink', w.el).onclick = async () => {
      const a = await peopleCode(d, 'Make a link for ' + who, p.waiting ? '' : '<p class="muted">With it they choose a new password. Their other devices are signed out then, and their authenticator app is taken off. Until they use it, nothing changes.</p>');
      if (!a) return;
      try { const r = await api('POST', `/api/people/${p.id}/invite`, { code: a.code }); w.close(); showInvite(r); d = await api('GET', '/api/people'); draw(); } catch (e) { toast(e.message, 'bad'); }
    };
    $('#ppDel', w.el).onclick = async () => {
      const a = await peopleCode(d, 'Remove ' + who, '<p class="muted">They\'re signed out at once, and their chat, calendars, podcasts, links, timeline and clipboard are gone from RaidPilot. What they had is kept for 30 days in the folder <b>people-removed</b> next to the hub\'s settings, then deleted. Their files stay in your Shelf, in <b>' + esc(p.folder) + '</b>.</p>');
      if (!a) return;
      w.close();
      act(() => api('POST', `/api/people/${p.id}/remove`, { code: a.code }), who + ' was removed');
    };
  };
  draw();
  every(pg, 15000, async () => { if (!$('.backdrop')) { d = await api('GET', '/api/people').catch(() => d); draw(); } });
}

// ---------------------------------------------------------------- a person's own page
async function pageAccount(el, pg) {
  const draw = async () => {
    const [a, ss, lg] = await Promise.all([api('GET', '/api/account'), api('GET', '/api/sessions'), api('GET', '/api/login/settings')]);
    if (pg.dead) return;
    el.innerHTML = `<h1>Settings</h1><p class="sub">Signed in as <b>${esc(a.user)}</b> · RaidPilot ${esc(S.me.version)}. What's open to you is up to the owner of this RaidPilot.</p>
      <h2>Your account</h2><div class="cards">
        <div class="setting"><span style="color:var(--muted)">${icon('users', 22)}</span><div class="txt"><b>${esc(a.name || a.user)}</b><span>The name the owner sees. You sign in with <b>${esc(a.user)}</b>.</span></div><button class="btn sm" id="acName2">Change</button></div>
        <div class="setting"><span style="color:var(--muted)">${icon('key', 22)}</span><div class="txt"><b>Password</b><span>Changing it signs out your other devices.</span></div><button class="btn sm" id="acPass">Change</button></div>
        <div class="setting"><span style="color:var(--muted)">${icon('shield', 22)}</span><div class="txt"><b>Authenticator app</b><span>${a.codes ? 'On: a new sign-in needs your password and a code from the app.' : 'Off. With it, somebody who learns your password still can\'t sign in.'}</span></div>
          <button class="btn sm" id="acCodes">${a.codes ? 'Take off' : 'Set up'}</button></div>
        ${a.shelf && (a.codes || a.appPass) ? `<div class="setting"><span style="color:var(--muted)">${icon('shelf', 22)}</span><div class="txt"><b>Password for Shelf's folder sync</b><span>${a.appPass ? 'Made. Folder sync in the phone app signs in with your username and this password. It opens your Shelf and nothing else.' : "Folder sync in the phone app can't ask for a code, so make it a password of its own. It opens your Shelf and nothing else."}</span></div>
          ${a.appPass ? '<button class="btn sm" id="acAppOff">Take away</button>' : ''}<button class="btn sm" id="acApp">${a.appPass ? 'New one' : 'Make one'}</button></div>` : ''}</div>
      ${accountPasskeys(lg)}
      ${S.me.clip.enabled || S.me.timeline.enabled || a.shelf ? `<h2>Apps for your devices</h2><div class="cards">
        <div class="setting"><span style="color:var(--muted)">${icon('phone', 22)}</span><div class="txt"><b>RaidPilot for Android</b><span>Open this page on your phone to install it, then sign in there with your username.</span></div><a class="btn sm" href="/api/downloads/shelf-android" download>Download</a></div>
        ${S.me.clip.enabled ? `<div class="setting"><span style="color:var(--muted)">${icon('clip', 22)}</span><div class="txt"><b>RaidPilot for Windows</b><span>Shares your clipboard and one-time codes between your phone and your PC.</span></div><a class="btn sm" href="/api/downloads/windows" download>Download</a></div>` : ''}</div>` : ''}
      <h2>Your signed-in devices</h2>
      ${lg ? trustSetting(ss) : ''}
      <div class="card" style="padding:4px 8px"><table class="t"><tr><th>Device</th><th>Address</th><th>Signed in</th><th>Last seen</th><th></th></tr>
        ${ss.sessions.map((s) => `<tr><td>${esc(s.device)} ${s.trusted ? '<span class="pill ok">Trusted</span>' : ''} ${s.id === ss.current ? '<span class="pill accent">This device</span>' : ''}</td><td class="mono small">${esc(s.ip)}</td><td>${when(s.created)}</td><td>${ago(s.seen)}</td><td style="text-align:right">${s.id === ss.current ? '' : `<button class="btn sm danger" data-revoke="${esc(s.id)}">Sign out</button>`}</td></tr>`).join('')}</table></div>`;
    $$('[data-revoke]', el).forEach((b) => { b.onclick = async () => { await api('DELETE', '/api/sessions/' + b.dataset.revoke).catch((e) => toast(e.message, 'bad')); draw(); }; });
    wireSignIn(el, lg, draw);
    $('#acName2', el).onclick = () => {
      const w = dialog(`<div class="body"><h3>Your name</h3><label class="f"><span>Name</span><input class="inp" id="nm" maxlength="40" value="${esc(a.name)}"></label></div><div class="foot"><button class="btn primary" id="ok">Save</button><button class="btn" data-close>Cancel</button></div>`);
      $('#ok', w.el).onclick = async () => { try { await api('PUT', '/api/account', { name: $('#nm', w.el).value }); w.close(); draw(); } catch (e) { toast(e.message, 'bad'); } };
      $('#nm', w.el).select();
    };
    if ($('#acApp', el)) $('#acApp', el).onclick = async () => {
      const c = await askSignInCode(lg, 'Make a password for folder sync', a.appPass ? '<p class="muted">The one you have stops working, and phones that use it have to sign in again.</p>' : '');
      if (!c) return;
      try {
        const r = await api('POST', '/api/account/app-password', { code: c.code });
        const w = dialog(`<div class="body"><h3>Password for folder sync</h3><p class="muted">Where the phone app asks for the Shelf server, the address is <b>${esc(location.origin)}/app/shelf</b>, your username is <b>${esc(a.user)}</b>, and this is the password. It isn't shown again.</p>
          <label class="f"><span>Password</span><input class="inp mono" id="apPw" readonly value="${esc(r.password)}"></label></div><div class="foot"><button class="btn primary" id="apCopy">Copy</button><button class="btn" data-close>Done</button></div>`);
        $('#apCopy', w.el).onclick = async () => { try { await navigator.clipboard.writeText(r.password); toast('Copied'); } catch { $('#apPw', w.el).select(); toast('Press Ctrl+C to copy it'); } };
      } catch (e) { toast(e.message, 'bad'); }
      draw();
    };
    if ($('#acAppOff', el)) $('#acAppOff', el).onclick = async () => { try { await api('DELETE', '/api/account/app-password'); toast('Taken away'); } catch (e) { toast(e.message, 'bad'); } draw(); };
    $('#acPass', el).onclick = () => {
      const w = dialog(`<form class="body" id="pwf" autocomplete="on"><h3>Change your password</h3><input name="user" autocomplete="username" value="${esc(a.user)}" class="hidden" tabindex="-1">
        <label class="f"><span>Current password</span><input class="inp" id="p0" type="password" autocomplete="current-password"></label>
        ${a.codes ? '<label class="f"><span>Code from your authenticator app</span><input class="inp" id="pc" inputmode="numeric" autocomplete="one-time-code" maxlength="8"></label>' : ''}
        <label class="f"><span>New password, at least ${a.min} characters</span><input class="inp" id="p1" type="password" autocomplete="new-password"></label>
        <label class="f"><span>New password again</span><input class="inp" id="p2" type="password" autocomplete="new-password"></label></form>
        <div class="foot"><button class="btn primary" id="ok" form="pwf">Change it</button><button class="btn" data-close>Cancel</button></div>`);
      $('#p0', w.el).focus();
      $('#pwf', w.el).onsubmit = async (e) => {
        e.preventDefault();
        if ($('#p1', w.el).value !== $('#p2', w.el).value) { toast('The two new passwords differ', 'bad'); return; }
        try { const r = await api('PUT', '/api/account/password', { current: $('#p0', w.el).value, code: $('#pc', w.el)?.value || '', password: $('#p1', w.el).value }); w.close(); toast('Changed' + (r.signedOut ? '. Your other devices were signed out' : '')); draw(); } catch (x) { toast(x.message, 'bad'); }
      };
    };
    $('#acCodes', el).onclick = async () => {
      if (a.codes) {
        const c = await askSignInCode(lg, 'Take off the authenticator app');
        if (c) { try { await api('DELETE', '/api/account/codes', { code: c.code }); toast('Taken off'); } catch (e) { toast(e.message, 'bad'); } draw(); }
        return;
      }
      let s;
      try { s = await api('POST', '/api/account/codes'); } catch (e) { toast(e.message, 'bad'); return; }
      const w = dialog(`<div class="body"><h3>Set up an authenticator app</h3><p class="muted">Scan this with the app (Aegis, 2FAS, Google Authenticator or your password manager), then type the code it shows.</p>
        <div class="invite-qr">${s.qr || ''}</div><p class="dim small">Or type this key into the app: <span class="mono">${esc(s.secret.replace(/(.{4})/g, '$1 ').trim())}</span></p>
        <label class="f"><span>Code from the app</span><input class="inp" id="cc" inputmode="numeric" autocomplete="one-time-code" maxlength="8"></label>
        <label class="f"><span>Your password</span><input class="inp" id="cp" type="password" autocomplete="current-password"></label></div>
        <div class="foot"><button class="btn primary" id="ok">Switch it on</button><button class="btn" data-close>Cancel</button></div>`);
      $('#ok', w.el).onclick = async () => { try { await api('PUT', '/api/account/codes', { current: $('#cp', w.el).value, code: $('#cc', w.el).value }); w.close(); toast('Your authenticator app is on'); draw(); } catch (e) { toast(e.message, 'bad'); } };
      $('#cc', w.el).focus();
    };
  };
  await draw();
  every(pg, 15000, () => { if (!$('.backdrop')) draw(); });
}

// accountPasskeys is the part of the owner's sign-in section that's a person's own.
function accountPasskeys(lg) {
  const h = signInSection(lg);
  return '<h2>Passkeys</h2>' + h.slice(h.indexOf('</h3>', h.indexOf('>Passkeys</h3>')) + 5).replace(/<h3[^>]*>Recent sign-ins<\/h3>/, '<h2>Recent sign-ins</h2>');
}

// A person's first page: what's open to them.
function pagePersonHome(el) {
  const doors = (S.me.doors || []).filter((v) => /^https?:\/\//.test(v.url));
  const items = [...(S.me.clip?.enabled ? [{ id: 'clip', name: 'Clipboard', go: 'clipboard' }] : []), ...S.me.menu.map((m) => ({ ...m, go: NATIVE[m.id] ? m.id : 'app/' + m.id }))];
  el.innerHTML = `<h1>Hello, ${esc(S.me.name)}</h1><p class="sub">${items.length || doors.length ? 'This is open to you:' : 'Nothing is open to you yet: ask the owner of this RaidPilot.'}</p>
    <div class="grid">${items.map((m) => `<a class="card" style="text-decoration:none;color:inherit" href="#/${esc(m.go)}"><div class="row">${icon(m.id, 22)}<b>${esc(m.name)}</b></div></a>`).join('')}${doors.map((v) => `<a class="card" style="text-decoration:none;color:inherit" href="${esc(v.url)}" target="_blank" rel="noopener"><div class="row">${icon('globe', 22)}<div><b>${esc(v.name)}</b><div class="dim small">${esc(v.url.replace(/^https?:\/\/|\/$/g, ''))}</div></div></div></a>`).join('')}</div>`;
}
