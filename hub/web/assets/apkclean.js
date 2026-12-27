'use strict';
// App cleaner (apkclean.go): takes the trackers out of an Android app and signs it again, and checks apps for
// malware (apkmalware.go). Shown by
// hub.js, whose helpers it uses.

// What the kinds of trackers do, in the order they're shown.
const APC_KINDS = [
  ['broker', 'Collectors of personal data', 'Gather what they can about you or your phone, to recognise you or to sell it.'],
  ['recording', 'Screen recorders', 'Record what you do in the app: what you tap, type and see.'],
  ['location', 'Location', 'Send where you are, often while the app isn\'t open.'],
  ['ads', 'Advertising', 'Show advertising, and follow you from app to app to choose it.'],
  ['source', 'Where you came from', 'Report which advertisement or link made you install the app.'],
  ['analytics', 'Usage statistics', 'Report what you open, for how long and on which phone.'],
  ['marketing', 'Marketing', 'Keep a profile of you, for messages and offers.'],
  ['crash', 'Crash reports', 'Tell the maker when the app fails, with facts about your phone.'],
  ['settings', 'Settings from afar', 'Let the maker change the app from a distance.'],
  ['push', 'Notifications', 'Bring the app\'s notifications.'],
  ['login', 'Sign-in', 'Let you sign in with an account of somebody else.'],
  ['shop', 'Subscriptions', 'Look after what you paid for.'],
  ['support', 'Help and chat', 'Let you write to the maker from inside the app.'],
  ['consent', 'Consent questions', 'Ask what you agree to.'],
];
// What may stop working in a cleaned app.
const APC_SIGNS = {
  secure: ['bad', 'This looks like an app for money, passwords or your identity.', 'Such an app should stay as its maker made it, so that you know nobody changed it. It may also refuse to start.'],
  integrity: ['warn', 'It asks Google whether it was changed.', 'Parts of the app may refuse to work, or all of it.'],
  licence: ['warn', 'It checks with Google Play that you paid for it.', 'A cleaned one usually fails that check, and RaidPilot doesn\'t get around it.'],
  purchases: ['', 'You can buy things in it.', 'Google Play doesn\'t know the cleaned app, so what you bought may not show up.'],
  google: ['', 'It has “Sign in with Google”.', 'That may stop working. Signing in with an e-mail address isn\'t affected.'],
  maps: ['', 'It shows a Google map.', 'The map may stay empty.'],
  push: ['', 'Its notifications come through Google.', 'Those from the maker\'s server may stop.'],
  shared: ['warn', 'It shares its data with other apps of the same maker.', 'The cleaned app can\'t do that.'],
  obb: ['warn', 'It comes with extra files (.obb), as big games do.', 'RaidPilot cleans the app only. Copy those files to Android/obb on your phone yourself.'],
  flutter: ['', 'It\'s made with Flutter.', 'Trackers built into that part can\'t be recognised by name. Their addresses are still cut.'],
  cleaned: ['', 'RaidPilot cleaned this file before.', 'You can clean it again, for example with other choices.'],
};

// The malware check (apkmalware.go): the three kinds it looks for, and weak points of an app that means no harm.
const APM_KINDS = [
  ['trojan', 'Trojan', 'pretends to be something else, to spy on you or steal from you'],
  ['virus', 'Virus', 'spreads by itself, or breaks into the phone'],
  ['malware', 'Other malware', 'ransom, mining, hiding what it does'],
  ['weak', 'Weak points', 'not harmful by itself, but easier for others to misuse'],
];
const APM_SAYS = {
  bad: ['bad', 'Don\'t install it', 'Something in this app is dangerous.'],
  careful: ['warn', 'Be careful', 'Nothing is known to be harmful, but read this before you install it.'],
  ok: ['ok', 'Looks safe to install', 'No malware, trojan or virus was found.'],
};

// Uploads go on while you're on another page of RaidPilot.
const APCUp = {
  list: [], // {file, id, at, state: waiting|going|failed, error}
  running: false,
  changed: () => {},
  add(files) {
    for (const file of files) APCUp.list.push({ file, id: '', at: 0, state: 'waiting', error: '' });
    APCUp.run();
  },
  async run() {
    if (APCUp.running) return;
    APCUp.running = true;
    for (let u; (u = APCUp.list.find((x) => x.state === 'waiting'));) {
      u.state = 'going'; u.error = ''; APCUp.changed();
      try { await APCUp.send(u); APCUp.list = APCUp.list.filter((x) => x !== u); } catch (e) { u.state = 'failed'; u.error = e.message; }
      APCUp.changed(true);
    }
    APCUp.running = false;
  },
  async send(u) {
    if (!u.id) u.id = (await api('POST', '/api/apkclean/uploads', { name: u.file.name, size: u.file.size })).id;
    const at = '/api/apkclean/uploads/' + u.id;
    u.stop = new AbortController();
    await api('PUT', at + '?offset=0', undefined, u.file, { key: u.id, signal: u.stop.signal, onprogress: (n, all, waiting) => { u.at = n; u.error = waiting ? 'Trying again…' : ''; APCUp.changed(); } });
  },
};
addEventListener('beforeunload', (e) => { if (APCUp.list.some((u) => u.state === 'going' || u.state === 'waiting')) e.preventDefault(); });

async function pageApkClean(el, pg, id) {
  let d = await api('GET', '/api/apkclean');
  const big = (s) => (s ? s[0].toUpperCase() + s.slice(1) + (/[.!?]$/.test(s) ? '' : '.') : '');
  const say = (e) => toast(big(e.message), 'bad');
  const count = (n, one, more) => `${n.toLocaleString()} ${n === 1 ? one : more}`;
  const busy = (a) => a.state === 'scan' || a.state === 'clean';
  const name = (a) => a.scan?.name || a.file;
  const picture = (a, size) => (a.icon ? `<img class="apc-pic" src="${esc(a.icon)}" width="${size}" height="${size}" alt="">` : `<span class="apc-pic" style="width:${size}px;height:${size}px;font-size:${Math.round(size / 2)}px" aria-hidden="true">${esc([...name(a)][0]?.toUpperCase() || '?')}</span>`);
  const status = (a) => {
    if (a.state === 'uploading') return APCUp.list.some((u) => u.id === a.id) ? '' : '<span class="pill">Upload stopped</span>';
    if (busy(a)) return `<span class="pill ac">${a.state === 'scan' ? 'Looking through it' : 'Cleaning'}</span>`;
    if (a.state === 'failed') return '<span class="pill bad">Didn\'t work</span>';
    if (a.report) return '<span class="pill ok">Cleaned</span>';
    if (a.block) return '<span class="pill warn">Can\'t be cleaned</span>';
    const n = a.scan.trackers.length;
    return n ? `<span class="pill warn">${count(n, 'tracker', 'trackers')}</span>` : '<span class="pill ok">No trackers known</span>';
  };
  const progress = (a) => `<div class="apc-go" data-go="${a.id}"><div class="row small muted"><span class="grow" data-what>${esc(a.what || 'Waiting for its turn')}</span><span data-pc>${a.percent} %</span></div><div class="bar"><i style="width:${a.percent}%"></i></div></div>`;

  // ---------- the list of apps ----------
  const uploads = () => {
    const box = $('#apcUps', el);
    if (box) box.innerHTML = APCUp.list.map((u, i) => `<div class="card apc-up"><div class="row"><div class="grow"><b>${esc(u.file.name)}</b><div class="small muted">${u.state === 'failed' ? esc(big(u.error)) : u.state === 'waiting' ? 'Waits for the one before it' : `${bytes(u.at)} of ${bytes(u.file.size)}${u.error ? ' · ' + esc(u.error) : ''}`}</div></div>
      ${u.state === 'failed' ? `<button class="btn sm" data-again="${i}">Try again</button>` : ''}<button class="btn sm" data-off="${i}">${u.state === 'failed' ? 'Close' : 'Cancel'}</button></div>
      ${u.state === 'failed' ? '' : `<div class="bar"><i style="width:${Math.round(100 * u.at / u.file.size)}%"></i></div>`}</div>`).join('');
    $$('[data-again]', el).forEach((b) => { b.onclick = () => { APCUp.list[b.dataset.again].state = 'waiting'; APCUp.run(); }; });
    $$('[data-off]', el).forEach((b) => { b.onclick = async () => {
      const u = APCUp.list[b.dataset.off];
      u.state = 'off';
      u.stop?.abort();
      APCUp.list = APCUp.list.filter((x) => x !== u);
      uploads();
      if (u.id) try { d = await api('DELETE', '/api/apkclean/apps/' + u.id); draw(); } catch { /* it goes by itself after a day */ }
    }; });
  };
  // ---------- the malware check ----------
  const verdict = (a) => (a.check ? `<span class="pill ${APM_SAYS[a.check.verdict][0]}">${APM_SAYS[a.check.verdict][1]}</span>` : d.malware && a.original && a.state !== 'uploading' ? '<span class="pill">Not checked yet</span>' : '');
  const day = (t) => new Date(t).toLocaleDateString(undefined, { day: 'numeric', month: 'long' });
  const patterns = () => {
    const c = d.clam;
    if (!c.here) return 'The virus scanner is missing in this image of RaidPilot. Update the container.';
    if (c.made) return `The virus scanner's patterns are of ${esc(day(c.made))}.${c.error ? ' ' + esc(big(c.error)) : ''}`;
    return esc(c.error ? big(c.error) : 'RaidPilot is fetching the virus scanner\'s patterns. The first time takes some minutes, and apps are checked with them right after.');
  };
  const checked = (a) => {
    const k = a.check;
    if (!d.malware) return '';
    if (!k) return a.original && a.state !== 'uploading' && !busy(a) ? '<div class="card"><b>It wasn\'t checked for malware yet</b><p class="muted small" style="margin:6px 0 0">That happens by itself, within minutes.</p></div>' : '';
    const [, title, text] = APM_SAYS[k.verdict], main = k.found.filter((x) => x.level !== 'note'), notes = k.found.filter((x) => x.level === 'note');
    const item = (x) => `<li class="apm-${x.level}"><b>${esc(big(x.title).replace(/\.$/, ''))}</b><span>${esc(x.why)}</span>${x.from || x.where?.length ? `<small class="mono">${esc([x.from, ...(x.where || [])].filter(Boolean).join(' · '))}</small>` : ''}</li>`;
    const line = ([id, name, what]) => {
      const of = k.found.filter((x) => x.kind === id), worst = of.some((x) => x.level === 'bad') ? 'bad' : of.some((x) => x.level === 'careful') ? 'warn' : 'ok';
      return `<div class="apm-k"><div><b>${name}</b><small class="muted">${what}</small></div><span class="pill ${worst}">${{ bad: 'Found', warn: 'Look below', ok: id === 'weak' && of.length ? 'Small ones' : 'Nothing found' }[worst]}</span></div>`;
    };
    return `<div class="card apm apm-is-${k.verdict}"><div class="row apm-top"><div class="grow"><h2>${title}</h2><div class="muted">${text}</div></div><span class="small muted">checked ${esc(ago(k.at))}</span></div>
        ${k.was && Date.now() - new Date(k.changed) < 30 * 864e5 ? `<p class="small" style="margin:10px 0 0">Until ${esc(day(k.changed))} the answer was “${APM_SAYS[k.was][1]}”. ${k.verdict === 'bad' ? 'If the app is on a phone, uninstall it there.' : ''}</p>` : ''}
        <div class="apm-t">${APM_KINDS.map(line).join('')}</div>
        ${main.length ? `<h4>Why</h4><ul class="apm-l">${main.map(item).join('')}</ul>` : ''}
        ${notes.length ? `<details ${main.length ? '' : 'open'}><summary>${count(notes.length, 'thing', 'things')} to know</summary><ul class="apm-l">${notes.map(item).join('')}</ul></details>` : ''}
        ${k.gap ? `<p class="small apc-bad" style="margin:12px 0 0">Not everything was looked at: ${esc(k.gap)}.</p>` : ''}
        <p class="small muted" style="margin:12px 0 0">${k.virusAt ? `Virus scanner with patterns of ${esc(day(k.virusAt))}. ` : ''}No check finds everything: also ask yourself where the file came from.</p>
        ${a.original ? `<label class="row apm-w"><input type="checkbox" id="apmWatch" ${a.unwatched ? '' : 'checked'}><span>Check it again whenever there's something new, and tell me if it gets worse<small class="muted">${a.watched || a.unwatched ? 'The file you uploaded stays on the server for that.' : `There are too many apps here, so this one goes on ${esc(day(a.until))}.`}</small></span></label>` : ''}
        ${k.sha256 ? `<details class="small muted"><summary>This file's fingerprint</summary><div class="mono apm-sum">${esc(k.sha256)}</div>With it, you can look the file up at other places, such as VirusTotal, without sending it.</details>` : ''}</div>`;
  };
  const tabs = () => `<div class="lg-tabs">${[['', 'Cut trackers'], ['check', d.malware ? 'Malware check' : 'Malware check: off']].map(([k, t]) => `<button class="${(id || '') === k ? 'on' : ''}" data-tab="${k}">${t}</button>`).join('')}</div>`;
  const cards = (l) => (l.length ? `<h2>Apps</h2><div class="cards">${l.map((a) => `<div class="setting apc-app">${picture(a, 40)}<div class="txt"><b>${a.state === 'uploading' ? esc(a.file) : `<a href="#/apkclean/${a.id}">${esc(name(a))}</a>`}</b><span>${[a.scan?.version, id === 'check' && a.check ? `checked ${ago(a.check.at)}` : a.report ? `cleaned ${ago(a.cleaned)}` : `uploaded ${ago(a.at)}`, bytes(a.report?.size || a.size)].filter(Boolean).map(esc).join(' · ')}</span>${busy(a) ? progress(a) : ''}</div>${id === 'check' && !busy(a) && a.state !== 'uploading' ? verdict(a) : (a.check?.verdict === 'bad' && !busy(a) ? verdict(a) : status(a))}
        ${a.report && id !== 'check' ? `<a class="btn sm" href="/api/apkclean/apps/${a.id}/file" download>Download</a>` : ''}${a.state === 'uploading' ? '' : `<a class="btn sm" href="#/apkclean/${a.id}">Open</a>`}<button class="btn sm danger" data-del="${a.id}">Delete</button></div>`).join('')}</div>` : '');
  const checkHelp = () => `<details class="note apc-help"><summary>What does it look at?</summary>
        <ul><li><b>Known viruses:</b> ClamAV, the open virus scanner, with the patterns its makers add every day.</li>
        <li><b>Known bad files, signatures and servers:</b> the public lists of Echap (apps for spying on somebody), Zimperium (bank trojans and others) and HaGeZi (dangerous servers).</li>
        <li><b>How the app behaves:</b> RaidPilot reads its code. It looks for what trojans do: tapping on your screen for you, reading codes from messages, hiding another app inside, stopping you from removing it, spreading to your contacts, asking for ransom. That finds malware nobody has reported yet.</li>
        <li><b>Whether it's real:</b> a well-known name on an app that isn't from its maker.</li></ul>
        <h4>Afterwards</h4><p>The apps here are checked again every time the patterns or lists are newer. When the answer gets worse, you get a notice, also on your phone.</p>
        <h4>What to know</h4><p>Everything happens on your server, and the app is never started. No scanner finds everything, and now and then one is wrong about a harmless app.</p></details>`;

  const lists = () => {
    const l = d.lists, every = [[1, 'Every day'], [7, 'Every week'], [30, 'Every month'], [-1, 'Never']];
    return `<h2>What it knows</h2><div class="card">
      ${id === 'check' ? `<p style="margin:0 0 12px">${patterns()}</p><div class="row apc-lists" style="margin:0 0 14px"><div class="grow small muted">Not needed? Switched off, its database is deleted, some 400 MB.</div><button class="btn sm" id="apmOff">Switch the malware check off</button></div>` : ''}
      <div class="row apc-lists"><div class="grow"><b>${count(l.trackers, 'tracker', 'trackers')}</b>${l.servers ? ` and ${count(l.servers, 'server', 'servers')} from a public block list` : ''}
        <div class="small muted">${l.last ? `Looked for new ones ${esc(ago(l.last))}.` : 'RaidPilot gets the newest lists by itself, a few minutes after this service is switched on.'}</div></div>
        <label class="row small">Look for new ones <select class="inp" id="apcEvery" style="width:auto">${every.map(([v, t]) => `<option value="${v}" ${v === l.every ? 'selected' : ''}>${t}</option>`).join('')}</select></label>
        <button class="btn sm" id="apcLook">Look now</button></div>
      <details class="apc-src"><summary class="small">Where they come from</summary><table class="t small"><tr><th>List</th><th>Has</th><th>Last answer</th></tr>${l.sources.filter((s) => d.malware || !['rules', 'spies', 'spyFiles', 'reports', 'danger'].includes(s.id)).map((s) => `<tr><td><a href="${esc(s.by)}" target="_blank" rel="noopener noreferrer">${esc(s.name)}</a></td><td>${s.count ? s.count.toLocaleString() + ' ' + s.what : 'Nothing yet'}</td><td>${s.at ? esc(ago(s.at)) : 'None'}${s.error ? `<div class="apc-bad">${esc(big(s.error))}</div>` : ''}</td></tr>`).join('')}</table>
        <p class="muted small" style="margin:8px 0 0">Trackers that several lists have are counted once. If a list doesn't answer or can't be used, the last good one stays.</p></details></div>`;
  };
  const turn = async (malware) => {
    try { d = await api('PUT', '/api/apkclean/settings', { malware }); toast(malware ? 'On. RaidPilot fetches the database now' : 'Off. The malware database is deleted'); } catch (x) { say(x); }
    draw();
  };
  const front = () => {
    const safe = id === 'check';
    if (safe && !d.malware) {
      el.innerHTML = `<h1>App cleaner</h1><p class="sub">Upload an Android app and find out whether it's safe to install.</p>${tabs()}
        <div class="card"><b>The malware check is off</b><p class="muted" style="margin:6px 0 12px">Apps aren't checked, and its database isn't kept. Switched on, RaidPilot fetches it again, some 400 MB, and checks the apps that are here.</p><button class="btn primary" id="apmOn">Switch it on</button></div>`;
      $('#apmOn', el).onclick = () => turn(true);
      wire();
      return;
    }
    el.innerHTML = `<h1>App cleaner</h1><p class="sub">${safe ? 'Upload an Android app and find out whether it\'s safe to install.' : 'Upload an Android app, choose which of its trackers to cut, and get it back ready to install.' + (d.malware ? ' It\'s checked for malware too.' : '')}</p>${tabs()}
      ${d.ready ? '' : '<div class="err">The program that does the work is missing in this image of RaidPilot. Update the container.</div>'}
      <div class="card apc-pick" id="apcPick"><div class="row"><div class="grow"><b>Choose an app</b><div class="small muted">Or drop it here: .apk, .apks, .xapk or .apkm, up to ${bytes(d.most)}.</div></div>
        <button class="btn primary" id="apcChoose">Choose a file</button><input type="file" id="apcFile" class="hidden" multiple></div></div>
      ${safe ? checkHelp() : `<details class="note apc-help"><summary>New to this? Read this first</summary>
        <h4>Which apps</h4><p>Music players, readers, weather, simple games, tools. Leave bank, payment and password apps alone, and apps you need for work.</p>
        <h4>Where to get the file</h4><ul><li><b>The maker's own website</b>, or its page on GitHub under Releases, is the best place.</li><li><b>From your phone:</b> the app App Manager (get it from F-Droid) can save an app you have as a file, with all its parts.</li><li><b>APKMirror</b> has many free apps, and checks that nobody changed them.</li></ul>
        <h4>What happens then</h4><ol><li>RaidPilot looks through the app and shows what it found. That takes a few seconds, for big apps up to a minute.</li><li>You choose what to cut. What's ticked already is a good choice.</li><li>You get a new file, and steps to put it on your phone.</li></ol>
        <h4>What to know</h4><ul><li>The cleaned app is signed by your RaidPilot, not by its maker. Android then sees it as another app: the original has to be uninstalled first, and its data goes with it.</li><li>The Play Store doesn't update it. Upload the newer version here, and install it over the old one: that keeps your data.</li><li>It's for your own phones. Apps belong to their makers, so don't pass cleaned ones on.</li></ul></details>`}
      <div id="apcUps"></div>
      ${cards(d.apps.filter((a) => a.state !== 'uploading' || !APCUp.list.some((u) => u.id === a.id)))}
      ${lists()}`;
    const file = $('#apcFile', el), pick = $('#apcPick', el);
    $('#apcChoose', el).onclick = () => file.click();
    file.onchange = () => { APCUp.add([...file.files]); file.value = ''; };
    pick.ondragover = (e) => { e.preventDefault(); pick.classList.add('over'); };
    pick.ondragleave = () => pick.classList.remove('over');
    pick.ondrop = (e) => { e.preventDefault(); pick.classList.remove('over'); APCUp.add([...e.dataTransfer.files]); };
    $('#apcEvery', el).onchange = async (e) => { try { d = await api('PUT', '/api/apkclean/settings', { every: +e.target.value }); toast('Saved'); } catch (x) { say(x); } draw(); };
    const off = $('#apmOff', el);
    if (off) off.onclick = async () => { if (await confirmBox('Switch the malware check off?', 'Its database and the answers about your apps are deleted. The apps stay.', 'Switch off')) turn(false); };
    $('#apcLook', el).onclick = async (e) => {
      e.target.disabled = true; e.target.textContent = 'Looking…';
      const was = d.lists.trackers;
      try {
        d = await api('POST', '/api/apkclean/check');
        const bad = d.lists.sources.filter((s) => s.error), more = d.lists.trackers - was;
        toast(bad.length ? `${bad.map((s) => s.name).join(' and ')} didn't work: see “Where they come from”` : more > 0 ? `${count(more, 'new tracker', 'new trackers')}` : 'Everything is up to date', bad.length ? 'bad' : '');
      } catch (x) { say(x); }
      draw();
    };
    wire();
    uploads();
  };

  // ---------- one app ----------
  let ticks = null; // what's ticked, while the page is redrawn
  const found = (t) => [t.classes ? count(t.classes, 'part of its code', 'parts of its code') : '', t.hosts?.length ? `${t.hosts.slice(0, 3).join(', ')}${t.hosts.length > 3 ? ` and ${t.hosts.length - 3} more` : ''}` : ''].filter(Boolean).join(' · ');
  const choose = (a) => {
    const s = a.scan, first = !ticks;
    if (first) ticks = new Set(a.plan ? [...a.plan.trackers.map((x) => 't:' + x), ...a.plan.hosts.map((x) => 'h:' + x)] : [...s.trackers.filter((t) => !t.off).map((t) => 't:' + t.id), ...s.others.filter((o) => o.listed).map((o) => 'h:' + o.host)]);
    const tick = (k, title, small, note, care) => `<label class="apc-t"><input type="checkbox" data-k="${esc(k)}" ${ticks.has(k) ? 'checked' : ''}><span><b>${title}</b>${small ? `<small>${esc(small)}</small>` : ''}${note ? `<small class="${care ? 'apc-n' : ''}">${esc(note)}</small>` : ''}</span></label>`;
    const kinds = APC_KINDS.map(([k, title, what]) => [title, what, s.trackers.filter((t) => t.kind === k)]).filter((x) => x[2].length);
    const listed = s.others.filter((o) => o.listed), rest = s.others.filter((o) => !o.listed);
    return `${kinds.map(([title, what, l]) => `<h2>${title}</h2><p class="sub">${what}</p><div class="card apc-ts">${l.map((t) => tick('t:' + t.id, esc(t.name) + (t.by && !t.name.includes(t.by) ? ` <span class="dim">by ${esc(t.by)}</span>` : ''), found(t), t.note, t.off)).join('')}</div>`).join('')}
      ${listed.length ? `<h2>Servers on a block list</h2><p class="sub">Addresses in this app that a public list blocks. RaidPilot doesn't know what they're for.</p><div class="card apc-ts">${listed.map((o) => tick('h:' + o.host, esc(o.host))).join('')}</div>` : ''}
      ${!s.trackers.length && !listed.length ? '<div class="card"><b>No trackers found</b><p class="muted" style="margin:6px 0 0">None of the trackers RaidPilot knows is in this app. You can use the original as it is.</p></div>' : ''}
      ${rest.length ? `<details class="card apc-rest" ${rest.some((o) => ticks.has('h:' + o.host)) ? 'open' : ''}><summary>${count(rest.length, 'other address', 'other addresses')} in this app</summary><p class="muted small">Most of them are the app's own, and it needs them. Tick one only if you know it.</p><div class="apc-cols">${rest.map((o) => tick('h:' + o.host, `<span class="apc-h">${esc(o.host)}</span>`)).join('')}</div></details>` : ''}
      ${s.signs.includes('secure') ? '<label class="row apc-sure"><input type="checkbox" id="apcSure"> <span>I know what this app is for, and want it cleaned all the same.</span></label>' : ''}
      <div class="apc-foot"><button class="btn primary" id="apcClean"></button>${a.report ? '<button class="btn" id="apcBack">Back</button>' : ''}<span class="muted small" id="apcSum"></span></div>`;
  };
  const steps = (a) => `<h2>Put it on your phone</h2><div class="card"><ol class="apc-steps">
      <li><b>Save what you want to keep.</b> Uninstalling the original deletes what it keeps on the phone. If it has an account or an export, use that first.</li>
      <li><b>Uninstall the original.</b> Android refuses to put the cleaned app over it. If a cleaned one is on the phone already, skip this: the new one goes over it and keeps its data.</li>
      <li><b>Open this page on your phone</b> and press Download.</li>
      <li><b>Open the file</b> from the notification, or from Downloads. The first time, Android asks whether this browser may install apps: allow it, then go back.</li>
      <li><b>If Google Play Protect stops it,</b> choose More details, then Install anyway. It only says that it doesn't know who signed the app: your RaidPilot did.</li></ol></div>
    <h2>If something doesn't work</h2><div class="card"><p style="margin:0">Choose again and leave more unticked. Start with settings from afar, sign-in and notifications: apps need those the most. Install the new one over the last one.</p>
      ${a.original ? `<p class="muted small" style="margin:8px 0 0">The original is kept for this until ${esc(new Date(a.until).toLocaleDateString(undefined, { day: 'numeric', month: 'long' }))}.</p>` : '<p class="muted small" style="margin:8px 0 0">The original was deleted after a week. Upload the app again to choose anew.</p>'}</div>`;
  const report = (a) => {
    const r = a.report, cut = (a.plan?.trackers.length || 0) + (a.plan?.hosts.length || 0), did = [
      r.calls && count(r.calls, 'connection leads nowhere', 'connections lead nowhere'), r.functions && count(r.functions, 'start-up doesn\'t happen', 'start-ups don\'t happen'),
      r.addresses && count(r.addresses, 'address is unusable', 'addresses are unusable'), r.switches && count(r.switches, "of the makers' own switches is off", "of the makers' own switches are off"),
      r.rights && 'it no longer asks for your advertising number', r.files && `${count(r.files, 'file was', 'files were')} changed`].filter(Boolean);
    return `<div class="card apc-done"><div class="row"><div class="grow"><b>${count(cut, 'tracker', 'trackers')} cut</b><div class="small muted">${esc(did.join(', '))}. ${r.left ? '' : 'None of their connections was left when RaidPilot checked the result.'}</div>
        ${r.left ? `<div class="small apc-bad">${count(r.left, 'place', 'places')} in the code may still reach a tracker.</div>` : ''}</div>
        <a class="btn primary" href="/api/apkclean/apps/${a.id}/file" download>Download, ${bytes(r.size)}</a>${a.original ? '<button class="btn" id="apcAgain">Choose again</button>' : ''}</div></div>${steps(a)}`;
  };
  let again = false;
  const one = (a) => {
    const s = a.scan, warn = s && !a.block ? s.signs.filter((x) => APC_SIGNS[x]).sort((x, y) => Object.keys(APC_SIGNS).indexOf(x) - Object.keys(APC_SIGNS).indexOf(y)) : [];
    const danger = a.check?.verdict === 'bad';
    const picking = s && !busy(a) && !a.block && a.original && (!a.report || again || a.state === 'failed');
    el.innerHTML = `<p class="small" style="margin:0 0 8px"><a href="#/apkclean">All apps</a></p>
      <div class="row apc-top">${picture(a, 56)}<div class="grow"><h1>${esc(name(a))}</h1><p class="sub" style="margin:0">${s ? `${s.version ? 'Version ' + esc(s.version) + ' · ' : ''}${bytes(a.size)} · <span class="mono">${esc(s.package)}</span>${s.parts > 1 ? ` · joined from ${s.parts} parts` : ''}` : bytes(a.size)}</p></div><button class="btn sm danger" data-del="${a.id}">Delete</button></div>
      ${a.state === 'failed' ? `<div class="err">${esc(big(a.error || 'It didn\'t work'))}</div>${!s && a.original ? '<button class="btn" id="apcRescan">Try again</button>' : ''}` : ''}
      ${busy(a) ? `<div class="card">${progress(a)}<p class="muted small" style="margin:10px 0 0">You can leave this page. It goes on by itself.</p></div>` : ''}
      ${a.block ? `<div class="err">${esc(big(a.block))}</div>` : ''}
      ${s && !s.intact && !s.signs.includes('cleaned') ? '<div class="err">This file isn\'t as its maker signed it: somebody changed it, or it\'s damaged. Get it from the maker\'s own website if you can.</div>' : ''}
      ${busy(a) ? '' : checked(a)}
      ${picking ? `${danger ? '<details class="apm-h"><summary>Cut trackers</summary><div class="err">That doesn\'t take malware out of an app. Leave this one alone.</div>' : '<section><h1 class="apm-h">Cut trackers</h1>'}` : ''}
      ${picking && a.report ? '<p class="muted">Until the new one is ready, the last cleaned app stays.</p>' : ''}
      ${warn.length && picking ? `<div class="card apc-signs"><b>What may change in this app</b><ul>${warn.map((x) => `<li class="${APC_SIGNS[x][0] === 'bad' ? 'apc-bad' : ''}"><b>${APC_SIGNS[x][1]}</b> ${APC_SIGNS[x][2]}</li>`).join('')}</ul></div>` : ''}
      ${picking ? choose(a) + (danger ? '</details>' : '</section>') : a.report && !busy(a) ? report(a) : ''}`;
    wire();
    const re = $('#apcRescan', el), ag = $('#apcAgain', el), back = $('#apcBack', el), go = $('#apcClean', el);
    const w = $('#apmWatch', el);
    if (w) w.onchange = async () => { try { d = await api('PUT', `/api/apkclean/apps/${a.id}/watch`, { on: w.checked }); toast('Saved'); } catch (e) { say(e); } draw(); };
    if (re) re.onclick = async () => { try { d = await api('POST', `/api/apkclean/apps/${a.id}/scan`); } catch (e) { say(e); } draw(); };
    if (ag) ag.onclick = () => { again = true; ticks = null; draw(); el.scrollIntoView(); };
    if (back) back.onclick = () => { again = false; draw(); };
    if (!go) return;
    const sum = () => {
      const n = ticks.size, sure = $('#apcSure', el);
      go.textContent = n ? `Cut ${count(n, 'tracker', 'trackers')} and sign the app` : 'Nothing is ticked';
      go.disabled = !n || (sure && !sure.checked);
      $('#apcSum', el).textContent = s.trackers.some((t) => t.off && !ticks.has('t:' + t.id)) ? 'What isn\'t ticked stays, because the app may need it.' : '';
    };
    $$('[data-k]', el).forEach((c) => { c.onchange = () => { ticks[c.checked ? 'add' : 'delete'](c.dataset.k); sum(); }; });
    if ($('#apcSure', el)) $('#apcSure', el).onchange = sum;
    sum();
    go.onclick = async () => {
      go.disabled = true;
      const of = (p) => [...ticks].filter((k) => k.startsWith(p)).map((k) => k.slice(2));
      try { d = await api('POST', `/api/apkclean/apps/${a.id}/clean`, { trackers: of('t:'), hosts: of('h:'), sure: !!$('#apcSure', el)?.checked }); again = false; ticks = null; draw(); $('#main').scrollTop = 0; el.scrollIntoView(); } catch (e) { say(e); sum(); }
    };
  };

  function wire() {
    $$('[data-tab]', el).forEach((b) => { b.onclick = () => { location.hash = '#/apkclean' + (b.dataset.tab ? '/' + b.dataset.tab : ''); }; });
    $$('[data-del]', el).forEach((b) => { b.onclick = async () => {
      const a = d.apps.find((x) => x.id === b.dataset.del);
      if (!a || !(await confirmBox(`Delete ${name(a)}?`, a.report ? 'The cleaned app is deleted from RaidPilot. On your phone it stays.' : 'The file you uploaded is deleted from RaidPilot.', 'Delete', true))) return;
      try { d = await api('DELETE', '/api/apkclean/apps/' + a.id); if (id && id !== 'check') location.hash = '#/apkclean'; else draw(); } catch (e) { say(e); }
    }; });
  }
  const look = () => d.apps.map((a) => a.id + a.state + (a.check?.at || '')).join() + d.clam.made;
  function draw() {
    if (pg.dead) return;
    const a = id && d.apps.find((x) => x.id === id);
    if (id && id !== 'check' && !a) { el.innerHTML = '<h1>App cleaner</h1><div class="card"><b>This app isn\'t here any more</b><p class="muted">RaidPilot deletes apps that weren\'t cleaned after a week.</p><a class="btn" href="#/apkclean">All apps</a></div>'; return; }
    if (a) one(a); else front();
  }
  APCUp.changed = async (done) => {
    if (pg.dead) return;
    if (done) { try { d = await api('GET', '/api/apkclean'); } catch { return; } if (!id || id === 'check') draw(); return; }
    if (!id || id === 'check') uploads();
  };
  let idle = 0;
  every(pg, 1500, async () => {
    if (!d.apps.some(busy) && !d.checking && (++idle < 20)) return; // now and then, for what was checked again
    idle = 0;
    const was = look();
    let n;
    try { n = await api('GET', '/api/apkclean'); } catch { return; }
    if (pg.dead) return;
    d = n;
    if (look() !== was) { draw(); return; }
    for (const a of d.apps.filter(busy)) {
      const g = $(`[data-go="${a.id}"]`, el);
      if (!g) continue;
      $('[data-what]', g).textContent = a.what || 'Waiting for its turn';
      $('[data-pc]', g).textContent = a.percent + ' %';
      $('.bar i', g).style.width = a.percent + '%';
    }
  });
  draw();
}
