// One search over everything: files, papers, notes, chats, places, the calendar, contacts, links, podcasts,
// movies and RaidPilot's own pages. On a computer it opens over the page (Ctrl+K); on a phone it's a page.
// What it finds comes from hub/search.go, part by part.
'use strict';

/* What else an app or a page may be called, and every page with a name of its own. */
const SR_WORDS = {
  home: 'dashboard unraid server disks array cpu', shelf: 'files folders photos upload download share drive', flowchat: 'chat messages notes send to myself', syncking: 'syncthing sync folders devices',
  fastdav: 'webdav network drive', arrdeck: 'sonarr radarr lidarr prowlarr movies shows series music requests downloads', dialdeck: 'speed dial bookmarks new tab', immich: 'photos pictures camera backup',
  notes: 'markdown write to-do journal', documents: 'papers scan bills contracts invoices warranty reminders ocr', places: 'locations addresses navigate map waze vela', calendars: 'events appointments contacts phone numbers birthdays tasks holidays',
  podcasts: 'episodes antennapod listen', links: 'rss feeds reader short links qr codes', timeline: 'location history where was i map drives', pdfcraft: 'pdf edit annotate sign documents', office: 'word excel powerpoint documents spreadsheets', mail: 'email fastmail thunderbird',
  homenet: 'internet speed test wake on lan wol ups power cut battery devices router wifi outage nut',
  torrents: 'magnet qbittorrent prowlarr download', pihole: 'dns blocking lists domains', nginx: 'proxy hosts certificates domains ssl', vaultwarden: 'passwords bitwarden', browser: 'isolated web links safe', pctools: 'windows android apps apk backup install tweaks debloat',
  phoneprivacy: 'google audit trackers grapheneos', apkclean: 'apk trackers repack', drop: 'upload files from others share link', clipboard: 'copy paste codes otp', assistant: 'ai chat ask model',
};
const SR_PAGES = [ // name, address, other words, the heading to go to, the menu entry it needs
  ['Backup & restore', 'backup', 'zip copy schedule offsite cloud restic'], ['Public page', 'public', 'status page visitors'], ['Server', 'server', 'restart reboot shut down turn off smb nfs shares power'],
  ['Firewall', 'firewall', 'countries block vpn wireguard cloudflare panic lock'], ['Logs', 'logs', 'errors problems history'], ['Settings', 'settings', 'options preferences'], ['Setup guides', 'guides', 'help how to set up first time wizard start tutorial steps install connect'],
  ['Services: switch apps on and off', 'settings', 'enable disable turn off memory', 'Services'], ['Versions', 'settings', 'updates version number', 'Versions'],
  ['Sign-in', 'settings', 'login password authenticator two factor 2fa qr approve phone', 'Sign-in'], ['Passkeys', 'settings', 'fingerprint face login security key', 'Passkeys'],
  ['Signed-in devices', 'settings', 'sessions sign out phones browsers', 'Signed-in devices'], ['Recent sign-ins', 'settings', 'login history', 'Recent sign-ins'],
  ['People', 'settings/people', 'users family friends accounts invite'], ['Gateway: approve devices for your other sites', 'settings/gateway', 'nginx sign-in protect sites'],
  ['Sign-in for apps', 'settings/signin-apps', 'single sign-on sso openid oidc oauth'], ['Nightly check', 'settings/checkup', 'test report midnight'], ['Assistant settings', 'settings/assistant', 'ai model permissions tools'],
  ['Calendars, contacts and their devices', 'settings/calendars', 'caldav carddav davx5 thunderbird address book holidays hijri password'], ['Syncking server', 'settings/syncserver', 'relay discovery'],
  ['Windows app', 'settings', 'raidpilot for windows tray pc download', 'Apps'],
  ['Tasks', 'calendars/tasks', 'to-do list', '', 'calendars'], ['Contacts', 'calendars/contacts', 'people phone numbers address book', '', 'calendars'],
  ['Devices on your network, wake a computer', 'homenet/devices', 'wake on lan wol unknown new device mac address', '', 'homenet'], ['UPS and power cuts', 'homenet/ups', 'battery nut synology shutdown', '', 'homenet'], ['Internet speed', 'homenet', 'speed test outage provider', '', 'homenet'],
  ['QR codes', 'links/qr', 'make a qr code', '', 'links'], ['Short links', 'links/links', 'shorten url', '', 'links'], ['Reader', 'links/reader', 'rss feeds articles news', '', 'links'],
  ['Podcast apps, sync and import', 'podcasts/sync', 'antennapod opml', '', 'podcasts'], ['Timeline settings', 'timeline/settings', 'google history import waze keep days countries', '', 'timeline'], ['Saved places', 'timeline/places', 'home work', '', 'timeline'],
  ['Pi-hole lists', 'pihole/lists', 'blocklists allow block domain', '', 'pihole'], ['Pi-hole insights', 'pihole/insights', 'analytics top domains', '', 'pihole'], ['Pi-hole lookups', 'pihole/lookups', 'queries dns log', '', 'pihole'], ['Pi-hole devices, private DNS', 'pihole/phones', 'phones vpn wireguard dns over tls', '', 'pihole'],
];

// Search aliases are applied only to entries already visible to this account.
const SR_ALIAS = {
  settings: 'settings preferences إعدادات الإعدادات', homenet: 'الشبكة المنزلية شبكة إنترنت',
  'homenet/ups': 'بطارية الكهرباء', 'homenet/devices': 'أجهزة الأجهزة',
  places: 'أماكن الأماكن مواقع المواقع', shelf: 'ملفات الملفات مجلدات', documents: 'وثائق مستندات',
  'settings/people': 'أشخاص مستخدمون العائلة', 'settings/gateway': 'بوابة', logs: 'سجلات',
  pihole: 'حجب إعلانات', 'pihole/phones': 'هواتف أجهزة', 'settings/calendars': 'تقويم',
  'calendars/contacts': 'جهات الاتصال', 'timeline/places': 'أماكن محفوظة', backup: 'نسخ احتياطي استعادة',
};
const srFold = (s) => s.normalize('NFKD').replace(/\p{M}/gu, '').toLowerCase();
/** RaidPilot's own apps, pages and settings with these words. They need no server. */
function srOwn(q) {
  const words = srFold(q).split(/\s+/).filter(Boolean), mine = !S.me.person, all = [];
  if (!words.length) return [];
  all.push({ name: homeApp() ? 'Dashboard' : 'Home', icon: 'home', go: '#/home', more: SR_WORDS.home });
  if (mine || S.me.clip.enabled) all.push({ name: 'Clipboard', icon: 'clip', go: '#/clipboard', more: SR_WORDS.clipboard });
  if (S.me.assistant?.on) all.push({ name: 'Assistant', icon: 'ai', go: '#/assistant', more: SR_WORDS.assistant });
  for (const m of S.me.menu) if (m.id !== 'search') all.push({ name: m.name, icon: m.id, go: '#/' + (NATIVE[m.id] ? m.id : 'app/' + m.id), more: SR_WORDS[m.id] || '', service: true });
  for (const [name, go, more, at, needs] of SR_PAGES) {
    const top = go.split('/')[0];
    if (needs ? !S.me.menu.some((m) => m.id === needs) : !mine && go !== 'settings/calendars' && (go !== 'settings' || at)) continue;
    all.push({ name, icon: { settings: 'settings', public: 'globe', server: 'power', firewall: 'shield' }[top] || top, go: '#/' + go, more, at, sub: needs ? S.me.menu.find((m) => m.id === needs).name : top === 'settings' && go !== 'settings' || at ? 'Settings' : '', page: true });
  }
  const starts = (text, w) => { const i = (' ' + text).search(new RegExp('[^\\p{L}\\p{N}]' + w.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), 'u')); return i; };
  const out = [];
  for (const x of all) {
    const path = x.go.replace(/^#\/(app\/)?/, ''), parent = path.split('/')[0];
    const name = srFold(x.name);
    const more = srFold([x.more, x.sub, SR_ALIAS[path], SR_ALIAS[parent]].filter(Boolean).join(' '));
    let score = x.page ? 0 : 2;
    if (words.every((w) => { const i = starts(name, w); if (i >= 0) score += i ? 10 : 14; else if (starts(more, w) >= 0) score += 3; else return false; return true; })) out.push({ ...x, score });
  }
  // Rank parents by their best match, then preserve relevance within each parent.
  const groups = new Map();
  for (const h of out.sort((a, b) => b.score - a.score)) {
    const settings = h.go === '#/settings' || h.go.startsWith('#/settings/');
    const parent = settings ? 'Settings' : h.sub || (h.service ? h.name : 'Main menu');
    const trail = settings ? 'Settings' : h.service || h.sub ? 'Services & apps › ' + parent : parent;
    if (!groups.has(trail)) groups.set(trail, []);
    groups.get(trail).push({ ...h, sub: trail + (h.at && h.at !== h.name ? ' › ' + h.at : '') });
  }
  return [...groups.values()].flat();
}

const srBits = (b) => (b ? dcBit(b) : '');
const srDay = (d) => (d ? new Date(d + 'T12:00').toLocaleDateString([], { day: 'numeric', month: 'short', year: 'numeric' }) : '');

const Search = {
  last: '', box: null,
  /** Opens it: over the page on a computer, as a page of its own on a phone. */
  open() {
    document.body.classList.remove('menu-open');
    if (matchMedia('(max-width: 860px)').matches) { if (currentKey() === 'search') $('.page .sr-in')?.focus(); else location.hash = '#/search'; return; }
    if (this.box) { this.box.input.focus(); this.box.input.select(); return; }
    if (currentKey() === 'search') { $('.page .sr-in')?.focus(); return; }
    const back = document.activeElement, bd = document.createElement('div');
    bd.className = 'backdrop sr-over';
    bd.innerHTML = '<div class="dialog sr-dialog" role="dialog" aria-label="Search"><button data-close hidden></button></div>';
    const close = () => { this.box?.stop(); this.box = null; bd.remove(); if (back?.isConnected) back.focus(); };
    bd.addEventListener('click', (e) => { if (e.target === bd || e.target.closest('[data-close]')) close(); });
    $('#dlg').appendChild(bd);
    window.focus(); // the keys may have been pressed in an app's frame
    this.box = srBox(bd.firstChild, { q: this.last, over: true, gone: close });
  },
  key(e) {
    if ((e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === 'k' && !e.defaultPrevented) { e.preventDefault(); Search.open(); }
  },
  /** Lets the same keys work inside an app's frame, unless the app uses them itself. */
  watch(frame) { frame.addEventListener('load', () => { try { frame.contentWindow.addEventListener('keydown', Search.key); } catch { /* another site: its keys are its own */ } }); },
};
addEventListener('keydown', Search.key);

/** The page itself: #/search/words. */
function pageSearch(el, pg) {
  el.classList.add('sr-page');
  el.innerHTML = '';
  let q = '';
  try { q = decodeURIComponent(location.hash.replace(/^#\/?search\/?/, '')); } catch { /* as typed by hand */ }
  const box = srBox(el, { q: q || Search.last, page: true });
  pg.onLeave = box.stop;
}

/** Goes to what was found. */
function srGo(h) {
  if (h.app) return openIn(h.app, h.go);
  if (location.hash === h.go) route(); else location.hash = h.go;
  if (!h.at) return;
  let n = 0;
  const look = setInterval(() => { // the page draws a moment later
    const head = $$('.page :is(h2, h3)').find((x) => x.textContent.trim() === h.at);
    if (!head && ++n < 40) return;
    clearInterval(look);
    head?.scrollIntoView({ block: 'start' });
  }, 100);
}

/** An app at one address in it: in its frame, which may be open already, or in the phone app's own section. */
function openIn(id, url) {
  if (document.documentElement.classList.contains('in-app')) return void location.assign(url);
  const f = S.frames[id], to = new URL(url, location.href);
  if (!f) showFrame(id, url);
  else {
    try {
      const w = f.contentWindow, at = w.location;
      if (at.pathname !== to.pathname) at.assign(url);
      else if (at.hash !== to.hash) at.hash = to.hash;
      else w.dispatchEvent(new w.HashChangeEvent('hashchange'));
    } catch { f.src = url; }
  }
  const go = id === 'raidpilot' ? '#/home' : '#/app/' + id;
  if (location.hash === go) route(); else location.hash = go;
}

/** The box and what's under it. gone: closes what it's in, once something was picked. */
function srBox(root, { q, over, page, gone }) {
  const wrap = document.createElement('div');
  wrap.className = 'sr';
  wrap.innerHTML = `${page ? '<h1>Search</h1>' : ''}<label class="sr-top">${icon('search', 20)}<input class="sr-in" type="search" dir="auto" enterkeyhint="search" autocomplete="off" autocapitalize="off" spellcheck="false" placeholder="Search everything" aria-label="Search everything" value="${esc(q)}"><span class="spin hidden"></span></label>
    <div class="sr-only hidden"></div><div class="sr-list" aria-live="polite"></div>`;
  root.appendChild(wrap);
  const input = $('.sr-in', wrap), list = $('.sr-list', wrap), spin = $('.spin', wrap), onlyBar = $('.sr-only', wrap);
  let ctl = null, timer = 0, parts = [], got = new Map(), only = '', asked = null, busy = false, failed = '', picked = -1;

  const row = (h, i) => {
    const web = h.open ? `<a class="btn icon" href="${esc(h.open)}" target="_blank" rel="noopener noreferrer" title="Open ${esc(h.open)}" aria-label="Open the web page">${icon('out', 16)}</a>` : '';
    const copy = h.copy ? `<button class="btn icon" data-copy="${i}" title="Copy" aria-label="Copy">${icon('copy', 16)}</button>` : '';
    const sub = [h.sub, srDay(h.day)].filter(Boolean);
    return `<div class="sr-row"><a class="sr-hit" data-i="${i}" href="${esc(h.go)}">${h.pic ? `<img src="${esc(h.pic)}" alt="" loading="lazy">` : `<span class="sr-ic">${icon(h.icon, 20)}</span>`}
      <span class="sr-txt"><bdi class="sr-t">${h.name ? esc(h.name) : srBits(h.title)}</bdi>${h.text ? `<bdi class="sr-x">${srBits(h.text)}</bdi>` : ''}${sub.length ? `<span class="sr-s">${sub.map((x) => `<bdi>${esc(x)}</bdi>`).join(' · ')}</span>` : ''}</span></a>${copy}${web}</div>`;
  };
  let hits = [], touching = false, deferred = false;
  // Don't replace a pressed target when a higher-priority category arrives.
  list.addEventListener('pointerdown', e => {
    if (!e.isPrimary) return;
    touching = true;
    const release = () => {
      removeEventListener('pointerup', release);
      removeEventListener('pointercancel', release);
      removeEventListener('blur', release);
      touching = false;
      setTimeout(() => { if (deferred && root.isConnected) draw(); }, 0);
    };
    addEventListener('pointerup', release);
    addEventListener('pointercancel', release);
    addEventListener('blur', release);
  });
  const draw = () => {
    if (touching) { deferred = true; return; }
    deferred = false;
    const typed = input.value.trim(), own = only ? [] : srOwn(typed), at = hits[picked];
    const focus = list.contains(document.activeElement) ? document.activeElement : null;
    const link = focus?.closest('.sr-row')?.querySelector('.sr-hit');
    const focusedHit = link && hits[link.dataset.i];
    const indexOf = old => hits.findIndex(h => h === old || (h.go === old.go && h.at === old.at &&
      h.app === old.app && h.name === old.name && h.sub === old.sub));
    hits = [];
    let out = '';
    const add = (id, name, l, all, note) => {
      out += `<section class="sr-part" data-part="${id}"><h3>${esc(name)}${all > l.length ? ` <span class="dim">${all.toLocaleString()}</span>` : ''}${!only && all > l.length ? `<button class="btn link sm" data-only="${id}">Show ${all > 100 ? 'more' : 'all'}</button>` : ''}</h3>${l.map((h) => { hits.push(h); return row(h, hits.length - 1); }).join('')}${note ? `<p class="dim small">${esc(note)}</p>` : ''}</section>`;
    };
    if (own.length) add('own', 'In RaidPilot', own, own.length);
    // Stream timing must never decide the category order. Preserve the server's
    // ranking within a category, including the existing near-match explanation.
    const rank = id => id === 'files' ? 0 : id === 'places' ? 1 : 2;
    const lines = [...got.values()].sort((a, b) => rank(a.id) - rank(b.id)
      || Number(!!a.near) - Number(!!b.near)
      || parts.findIndex(p => p.id === a.id) - parts.findIndex(p => p.id === b.id));
    for (const l of lines) if (l.hits?.length) add(l.id, name(l.id), l.hits, l.all, [l.near ? 'Nothing here has exactly these words. This is close.' : '', l.note].filter(Boolean).join(' '));
    const bad = lines.filter((x) => x.error);
    if (bad.length) out += `<div class="sr-bad dim small">${bad.map((x) => `<p>${esc(name(x.id))}: ${esc(x.error)}.</p>`).join('')}</div>`;
    if (failed) out += `<div class="err">${esc(failed)}</div>`;
    else if (!typed) out = `<p class="muted sr-hint">${parts.length || !S.me.person ? 'Files, papers, notes, chats, places, the calendar, contacts and RaidPilot’s own pages, all in one place. Type any words, in English or Arabic.' : 'Type a few letters.'}</p>`;
    else if (!hits.length && !busy) out = `<p class="muted sr-hint">${typed.length < 2 ? 'Type one more letter to look through everything.' : `Nothing has “<bdi>${esc(typed)}</bdi>”.`}</p>` + out;
    list.innerHTML = out;
    picked = -1;
    if (at) pick(indexOf(at), false);
    if (focus) {
      const selected = focusedHit && $(`[data-i="${indexOf(focusedHit)}"]`, list)?.closest('.sr-row');
      const next = selected ? $(focus.matches('[data-copy]') ? '[data-copy]' : focus.matches('[target]') ? '[target]' : '.sr-hit', selected)
        : Array.from(list.querySelectorAll('[data-only]')).find(b => b.dataset.only === focus.dataset.only);
      (next || input).focus({ preventScroll: true });
    }
    spin.classList.toggle('hidden', !busy);
    onlyBar.classList.toggle('hidden', !only);
    if (only) onlyBar.innerHTML = `<button class="btn sm" data-back>← Everything</button><b>${esc(name(only))}</b>`;
  };
  const name = (id) => parts.find((p) => p.id === id)?.name || id;
  const pick = (i, move = true) => {
    $('.sr-row.on', list)?.classList.remove('on');
    picked = i;
    const r = i >= 0 && $(`[data-i="${i}"]`, list)?.parentNode;
    if (r) { r.classList.add('on'); if (move) r.scrollIntoView({ block: 'nearest' }); }
  };

  async function run() {
    const typed = input.value.trim(), key = only + '|' + typed;
    if (key === asked) return;
    asked = key; Search.last = typed;
    if (page) history.replaceState(null, '', '#/search' + (typed ? '/' + encodeURIComponent(typed) : ''));
    ctl?.abort();
    failed = '';
    if ([...typed].length < 2) { got = new Map(); busy = false; draw(); return; }
    const mine = ctl = new AbortController(), fresh = new Map();
    busy = true;
    const show = () => { if (mine === ctl && !mine.signal.aborted) { got = fresh; draw(); } };
    show();
    try {
      const r = await fetch('/api/search?q=' + encodeURIComponent(typed) + (only ? '&part=' + only : ''), { signal: mine.signal });
      if (r.status === 401) { location.href = '/login'; return; }
      if (!r.ok || !r.body) throw new Error((await r.json().catch(() => ({}))).error || 'RaidPilot answered ' + r.status);
      const rd = r.body.pipeThrough(new TextDecoderStream()).getReader();
      let rest = '';
      for (;;) {
        const { value, done } = await rd.read();
        if (done) break;
        const lines = (rest + value).split('\n');
        rest = lines.pop();
        for (const s of lines) {
          if (!s) continue;
          const l = JSON.parse(s);
          if (l.parts) { if (only) { for (const p of l.parts) if (!parts.some((x) => x.id === p.id)) parts.push(p); } else parts = l.parts; }
          if (!l.id) continue;
          fresh.set(l.id, l);
        }
        show();
      }
    } catch (e) {
      if (mine.signal.aborted) return;
      failed = navigator.onLine === false ? 'You are offline.' : e.message;
    }
    if (mine !== ctl || mine.signal.aborted) return;
    busy = false;
    show();
  }
  const open = (i) => { const h = hits[i]; if (!h) return; gone?.(); srGo(h); };
  input.oninput = () => {
    only = ''; clearTimeout(timer); ctl?.abort();
    asked = null; picked = -1; got = new Map(); failed = '';
    if ([...input.value.trim()].length < 2) return run();
    busy = true; draw(); // Local matches are selectable immediately, even offline.
    timer = setTimeout(run, 140);
  };
  input.onkeydown = (e) => {
    if (e.isComposing) return;
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); if (hits.length) pick((picked + (e.key === 'ArrowDown' ? 1 : -1) + hits.length + (picked < 0 && e.key === 'ArrowUp' ? 1 : 0)) % hits.length); } else if (e.key === 'Enter') { e.preventDefault(); run(); if (page && matchMedia('(pointer: coarse)').matches && picked < 0) input.blur(); else open(Math.max(0, picked)); }
  };
  onlyBar.onclick = (e) => { if (e.target.closest('[data-back]')) { only = ''; run(); input.focus(); } };
  list.onclick = (e) => {
    const more = e.target.closest('[data-only]'), copy = e.target.closest('[data-copy]'), hit = e.target.closest('.sr-hit');
    if (more) { only = more.dataset.only; run(); root.scrollTo?.({ top: 0 }); } else if (copy) ptCopy(hits[copy.dataset.copy].copy);
    else if (hit && !e.ctrlKey && !e.metaKey && !e.shiftKey) { e.preventDefault(); open(Number(hit.dataset.i)); }
  };
  if (q) run(); else draw();
  input.focus();
  input.select();
  return { input, stop() { clearTimeout(timer); ctl?.abort(); } };
}
