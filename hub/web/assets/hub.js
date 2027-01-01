'use strict';
// RaidPilot web UI: Fluent navigation, app frames and the hub's own pages.
const $ = (s, el = document) => el.querySelector(s);
const $$ = (s, el = document) => [...el.querySelectorAll(s)];
const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const bytes = (n) => { n = Number(n) || 0; const u = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']; let i = 0; while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; } return (i ? n.toFixed(n < 10 ? 1 : 0) : n) + ' ' + u[i]; };
const when = (t) => { if (!t || String(t).startsWith('0001')) return 'never'; return new Date(t).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' }); };
const ago = (t) => { if (!t || String(t).startsWith('0001')) return 'never'; const s = (Date.now() - new Date(t)) / 1000; if (s < 60) return 'just now'; if (s < 3600) return Math.floor(s / 60) + ' min ago'; if (s < 86400) return Math.floor(s / 3600) + ' h ago'; return Math.floor(s / 86400) + ' d ago'; };

// raw is a file or text to send as it is. Files go in pieces (transfer.js); more: {onprogress, signal}.
async function api(method, path, body, raw, more = {}) {
  if (raw instanceof Blob) {
    const r = await Transfer.send(raw, { to: path, method, ...more });
    let j = {};
    try { j = r.json(); } catch { /* not ours */ }
    if (r.status === 401) { location.href = '/login?next=' + encodeURIComponent(location.pathname + location.hash); throw new Error('Signed out'); }
    if (!r.ok) throw Object.assign(new Error(j.error || 'HTTP ' + r.status), { status: r.status, data: j });
    return j;
  }
  const opt = { method, headers: { 'X-S71': '1' }, credentials: 'same-origin' };
  if (raw !== undefined) opt.body = raw;
  else if (body !== undefined) { opt.headers['Content-Type'] = 'application/json'; opt.body = JSON.stringify(body); }
  const r = await fetch(path, opt);
  if (r.status === 401) { location.href = '/login?next=' + encodeURIComponent(location.pathname + location.hash); throw new Error('Signed out'); }
  const j = await r.json().catch(() => ({}));
  if (!r.ok) throw Object.assign(new Error(j.error || 'HTTP ' + r.status), { status: r.status, data: j });
  return j;
}
window.hubApi = api;

function toast(msg, kind = '') {
  const d = document.createElement('div');
  d.className = kind; d.textContent = msg;
  $('#toast').appendChild(d);
  setTimeout(() => d.remove(), kind === 'bad' ? 7000 : 3500);
}
window.hubToast = toast;

// dialog(html, {wide}) -> {el, close}; buttons with data-close close it.
// Every dialog has an X at the top right, which does what its Cancel button does. Some dialogs draw themselves
// again: then it's put back.
function dialogX(el) {
  const put = () => {
    if (el.querySelector(':scope > .dlg-x')) return;
    el.insertAdjacentHTML('afterbegin', '<div class="dlg-x"><button type="button" data-close aria-label="Close" title="Close"><svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" aria-hidden="true"><path d="M6 6l12 12M18 6 6 18"/></svg></button></div>');
  };
  put();
  new MutationObserver(put).observe(el, { childList: true });
}
function dialog(html, { wide = false } = {}) {
  const bd = document.createElement('div');
  bd.className = 'backdrop';
  bd.innerHTML = `<div class="dialog ${wide ? 'wide' : ''}" role="dialog">${html}</div>`;
  const close = () => bd.remove();
  bd.addEventListener('click', (e) => { if (e.target === bd || e.target.closest('[data-close]')) close(); });
  $('#dlg').appendChild(bd);
  dialogX(bd.firstChild);
  return { el: bd.firstChild, close };
}
function confirmBox(title, text, ok = 'OK', danger = false) {
  return new Promise((res) => {
    const d = dialog(`<div class="body"><h3>${esc(title)}</h3><p class="muted">${text}</p></div><div class="foot"><button class="btn primary ${danger ? 'danger' : ''}" data-ok>${esc(ok)}</button><button class="btn" data-close>Cancel</button></div>`);
    $('[data-ok]', d.el).onclick = () => { d.close(); res(true); };
    d.el.parentNode.addEventListener('click', (e) => { if (e.target.closest('[data-close]') || e.target === d.el.parentNode) res(false); });
  });
}
window.hubDialog = dialog; window.hubConfirm = confirmBox; window.hubHasNginx = () => S.me?.nginx?.enabled;
// Escape closes the top dialog, as its Cancel button would
document.addEventListener('keydown', (e) => {
  if (e.key !== 'Escape') return;
  const bd = [...document.querySelectorAll('#dlg .backdrop')].pop();
  if (!bd) return;
  const c = bd.querySelector('[data-close]');
  if (c) c.click(); else bd.remove();
});

// ---------------------------------------------------------------- icons
const IC = {
  x: '<path d="M6 6l12 12M18 6 6 18"/>',
  guides: '<circle cx="12" cy="12" r="9"/><path d="M9.4 9.3a2.7 2.7 0 1 1 4 2.4c-.9.5-1.4 1-1.4 2.1M12 17h.01"/>',
  home: '<path d="M3 10.5 12 3l9 7.5V20a1 1 0 0 1-1 1h-5v-6H9v6H4a1 1 0 0 1-1-1z"/>',
  raidpilot: '<rect x="3" y="4" width="18" height="6" rx="1.5"/><rect x="3" y="14" width="18" height="6" rx="1.5"/><path d="M7 7h.01M7 17h.01"/>',
  shelf: '<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>',
  syncking: '<path d="M4 12a8 8 0 0 1 14-5.3M20 4v5h-5M20 12a8 8 0 0 1-14 5.3M4 20v-5h5"/>',
  fastdav: '<circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3c2.5 2.5 3.5 5.5 3.5 9s-1 6.5-3.5 9c-2.5-2.5-3.5-5.5-3.5-9s1-6.5 3.5-9z"/>',
  flowchat: '<path d="M4 5h16v11H9l-5 4z"/>',
  dialdeck: '<rect x="3" y="3" width="7.5" height="7.5" rx="1.5"/><rect x="13.5" y="3" width="7.5" height="7.5" rx="1.5"/><rect x="3" y="13.5" width="7.5" height="7.5" rx="1.5"/><rect x="13.5" y="13.5" width="7.5" height="7.5" rx="1.5"/>',
  arrdeck: '<rect x="3" y="4" width="18" height="14" rx="2"/><path d="m10 8.5 5 2.5-5 2.5zM8 21h8"/>',
  immich: '<rect x="3" y="7" width="15" height="13" rx="2"/><path d="M7 4h12a2 2 0 0 1 2 2v10"/><circle cx="8" cy="12" r="1.6"/><path d="m18 16.5-4-4-7.5 7.5"/>',
  image: '<rect x="3" y="4" width="18" height="16" rx="2"/><circle cx="9" cy="10" r="2"/><path d="m21 16-5-5-9 9"/>',
  clip: '<rect x="6" y="4" width="12" height="17" rx="2"/><path d="M9 4.5V3.5A1.5 1.5 0 0 1 10.5 2h3A1.5 1.5 0 0 1 15 3.5v1M9 10h6M9 14h6M9 18h3"/>',
  key: '<circle cx="8" cy="15" r="4"/><path d="m11 12 9-9M17 6l3 3M15 8l2 2"/>',
  link: '<path d="M10 14a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1 1M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1"/>',
  globe: '<circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3c2.5 2.5 3.5 5.5 3.5 9s-1 6.5-3.5 9c-2.5-2.5-3.5-5.5-3.5-9s1-6.5 3.5-9z"/>',
  checkup: '<path d="M9 4h6v3H9zM9 5.5H6.5A1.5 1.5 0 0 0 5 7v12a1.5 1.5 0 0 0 1.5 1.5h11A1.5 1.5 0 0 0 19 19V7a1.5 1.5 0 0 0-1.5-1.5H15M8.5 14l2.5 2.5 4.5-5"/>',
  shield: '<path d="M12 3 4 6v6c0 4.5 3.4 8.3 8 9 4.6-.7 8-4.5 8-9V6z"/>',
  power: '<path d="M12 3v9"/><path d="M6.3 6.3a8 8 0 1 0 11.4 0"/>',
  backup: '<path d="M12 3v10M8 9l4 4 4-4"/><path d="M4 15v4a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-4"/>',
  settings: '<circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.7 1.7 0 0 0 .3 1.8l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.7 1.7 0 0 0-2.9 1.2V21a2 2 0 1 1-4 0v-.1a1.7 1.7 0 0 0-2.9-1.2l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1A1.7 1.7 0 0 0 3 15.1H3a2 2 0 1 1 0-4h.1a1.7 1.7 0 0 0 1.2-2.9l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1A1.7 1.7 0 0 0 9 4.6V4.5a2 2 0 1 1 4 0v.1a1.7 1.7 0 0 0 2.9 1.2l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.7 1.7 0 0 0 1.2 2.9h.1a2 2 0 1 1 0 4h-.1a1.7 1.7 0 0 0-1.5 1z"/>',
  out: '<path d="M10 4H6a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h4"/><path d="M15 8l4 4-4 4M19 12H9"/>',
  up: '<path d="m6 15 6-6 6 6"/>', down: '<path d="m6 9 6 6 6-6"/>',
  grip: '<circle cx="9" cy="7" r="1.3"/><circle cx="15" cy="7" r="1.3"/><circle cx="9" cy="12" r="1.3"/><circle cx="15" cy="12" r="1.3"/><circle cx="9" cy="17" r="1.3"/><circle cx="15" cy="17" r="1.3"/>',
  ai: '<path d="M12 3l1.8 4.7L18.5 9.5l-4.7 1.8L12 16l-1.8-4.7L5.5 9.5l4.7-1.8zM18 15l.9 2.1L21 18l-2.1.9L18 21l-.9-2.1L15 18l2.1-.9z"/>',
  logs: '<path d="M8 6h12M8 12h12M8 18h8"/><circle cx="4" cy="6" r="1"/><circle cx="4" cy="12" r="1"/><circle cx="4" cy="18" r="1"/>',
  search: '<circle cx="11" cy="11" r="7"/><path d="m20 20-3.5-3.5"/>',
  app: '<rect x="4" y="4" width="16" height="16" rx="3"/>',
  office: '<path d="M6 3h8l4 4v14H6z"/><path d="M14 3v4h4M9 12h6M9 16h6"/>',
  folder: '<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>',
  doc: '<path d="M6 3h8l4 4v14H6z"/><path d="M14 3v4h4M9 11h6M9 14h6M9 17h4"/>',
  sheet: '<rect x="4" y="4" width="16" height="16" rx="2"/><path d="M4 10h16M4 15h16M10 4v16"/>',
  slides: '<rect x="3" y="5" width="18" height="12" rx="2"/><path d="M12 17v3M8 21h8"/>',
  pdfcraft: '<path d="M5 3h9l5 5v13H5zM14 3v5h5M8 16l3-6 2 5 3-2"/>',
  pdf: '<path d="M6 3h8l4 4v14H6z"/><path d="M14 3v4h4"/><text x="8" y="17" font-size="5.5" stroke="none" fill="currentColor" font-family="sans-serif" font-weight="700">PDF</text>',
  pihole: '<path d="M12 3c3 2 6 2 8 2 0 8-3 13-8 16-5-3-8-8-8-16 2 0 5 0 8-2z"/><path d="M9 12l2 2 4-4"/>',
  nginx: '<circle cx="5.5" cy="12" r="2.5"/><path d="M8 12h3.5M11.5 12c3 0 2-6 5-6M11.5 12c3 0 2 6 5 6M11.5 12h5"/><circle cx="18.5" cy="6" r="2"/><circle cx="18.5" cy="12" r="2"/><circle cx="18.5" cy="18" r="2"/>',
  mail: '<rect x="3" y="5" width="18" height="14" rx="2"/><path d="M3 7l9 6 9-6"/>',
  panel: '<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M9 4v16"/>',
  torrents: '<path d="M12 3v12M7 10l5 5 5-5"/><path d="M4 17v2a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-2"/><circle cx="12" cy="3" r=".5"/>',
  links: '<path d="M5 4a15 15 0 0 1 15 15M5 10a9 9 0 0 1 9 9"/><circle cx="6" cy="18" r="1.6"/>',
  away: '<circle cx="12" cy="12" r="4"/><path d="M12 3v2M12 19v2M3 12h2M19 12h2M5.6 5.6 7 7M17 17l1.4 1.4M18.4 5.6 17 7M7 17l-1.4 1.4"/>',
  timeline: '<path d="M12 21s-6.5-5.7-6.5-11a6.5 6.5 0 0 1 13 0c0 5.3-6.5 11-6.5 11z"/><circle cx="12" cy="10" r="2.3"/>',
  browser: '<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M3 8.5h18M12 11l3.2 1.2v2c0 1.7-1.3 2.9-3.2 3.6-1.9-.7-3.2-1.9-3.2-3.6v-2z"/>',
  vaultwarden: '<path d="M12 3 4 6v6c0 4.5 3.4 8.3 8 9 4.6-.7 8-4.5 8-9V6z"/><circle cx="12" cy="10.5" r="1.8"/><path d="M12 12.3V16"/>',
  offsite: '<path d="M7 18a4 4 0 0 1-.6-7.95 5.5 5.5 0 0 1 10.7-1A4.5 4.5 0 0 1 17 18"/><path d="M12 20v-8M9 14.5l3-3 3 3"/>',
  drop: '<path d="M4 13v5a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-5"/><path d="M12 3v11M7.5 9.5 12 14l4.5-4.5"/><path d="M4 13h3.5l1.5 2.5h6l1.5-2.5H20"/>',
  phone: '<rect x="7" y="2.5" width="10" height="19" rx="2"/><path d="M11 18.5h2"/>',
  users: '<circle cx="9" cy="8" r="3.2"/><path d="M3 20a6 6 0 0 1 12 0M16 5.2a3 3 0 0 1 0 5.6M17.5 14.4A6 6 0 0 1 21 20"/>',
  clock: '<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>', bell: '<path d="M6 9a6 6 0 0 1 12 0c0 6 2 7 2 7H4s2-1 2-7M10 20h4"/>',
  calendars: '<rect x="3" y="5" width="18" height="16" rx="2"/><path d="M3 10h18M8 3v4M16 3v4M8 14h3M8 17h6"/>',
  syncserver: '<path d="M4 8h13M13 4l4 4-4 4M20 16H7M11 12l-4 4 4 4"/>',
  notes: '<path d="M6 3h9l4 4v14H6z"/><path d="M15 3v4h4M9 11h7M9 14.5h7M9 18h4"/>',
  homenet: '<rect x="3" y="14" width="18" height="6" rx="1.5"/><path d="M7 17h.01M11 17h.01"/><path d="M12 14v-3.5"/><path d="M8.5 8a5 5 0 0 1 7 0M5.8 5.2a9 9 0 0 1 12.4 0"/>',
  documents: '<path d="M7 3h7l4 4v11H7z"/><path d="M14 3v4h4M10 11h5M10 14h5"/><path d="M4 7v14h11"/>',
  places: '<path d="M12 21s-6.5-5.7-6.5-11a6.5 6.5 0 0 1 13 0c0 5.3-6.5 11-6.5 11z"/><path d="m12 6.8 1 2.1 2.3.3-1.7 1.6.4 2.3-2-1.1-2 1.1.4-2.3-1.7-1.6 2.3-.3z"/>',
  sms: '<path d="M4 4h16v13H9l-5 4zM8 9h8M8 12h5"/>',
  phoneprivacy: '<rect x="6" y="2.5" width="12" height="19" rx="2"/><path d="M8.5 11.5s1.3-2.3 3.5-2.3 3.5 2.3 3.5 2.3-1.3 2.3-3.5 2.3-3.5-2.3-3.5-2.3z"/><path d="M12 11.5h.01M11 18.5h2"/>',
  apkclean: '<path d="M6 10v7a1.5 1.5 0 0 0 1.5 1.5h9A1.5 1.5 0 0 0 18 17v-7zM6 10a6 6 0 0 1 12 0M8.3 5.2 7 3.2M15.7 5.2 17 3.2"/><path d="m9.5 14 1.8 1.8 3.2-3.4"/>',
  pctools: '<rect x="3" y="4" width="18" height="12" rx="2"/><path d="M8 20h8M12 16v4M8.5 10l2.5 2.5L15.5 8"/>',
  copy: '<rect x="8" y="8" width="12" height="12" rx="2"/><path d="M16 8V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2"/>',
  podcasts: '<rect x="9" y="3" width="6" height="11" rx="3"/><path d="M5 11a7 7 0 0 0 14 0M12 18v3M8 21h8"/>',
};
const icon = (k, size = 18) => `<svg width="${size}" height="${size}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${IC[k] || IC.app}</svg>`;

// ---------------------------------------------------------------- state & routing
const S = { me: null, editing: false, frames: {}, page: null, timer: null };
const NATIVE = { dialdeck: 1, podcasts: 1, office: 1, pdfcraft: 1, pihole: 1, nginx: 1, mail: 1, torrents: 1, links: 1, timeline: 1, places: 1, documents: 1, homenet: 1, browser: 1, pctools: 1, sms: 1, phoneprivacy: 1, drop: 1, calendars: 1, immich: 1, vaultwarden: 1, apkclean: 1 };

async function loadMe() {
  S.me = await api('GET', '/api/me');
  return S.me;
}
const appStatus = (id) => S.me.apps.find((a) => a.id === (id === 'notes' ? 'flowchat' : id)); // Notes is a page of Flowchat's
const homeApp = () => { const a = appStatus('raidpilot'); return a && a.enabled ? a : null; };

function route() {
  const h = location.hash.replace(/^#\/?/, '') || 'home';
  const [kind, id] = h.split('/');
  document.body.classList.remove('menu-open');
  if (kind === 'marketnews') return showPage('marketnews', pageMarketNews);
  if (S.me.person) { // everyone but the owner: what's open to them, and their own account (people.js)
    if (kind === 'settings' && id !== 'calendars') return showPage('settings', pageAccount);
    if (kind === 'search') return showPage('search', pageSearch);
    if (kind === 'clipboard' && S.me.clip.enabled) return showPage('clipboard', pageClipboard);
    if (!S.me.menu.some((m) => m.id === (kind === 'settings' || kind === 'app' ? id : kind))) return showPage('home', pagePersonHome);
  }
  // The RaidPilot app sees #/app/… and opens that app in a section of its own.
  if (kind === 'app' && S.me.menu.some((m) => m.id === id && !NATIVE[id])) return document.documentElement.classList.contains('in-app') ? undefined : showFrame(id);
  if (kind === 'dialdeck' && S.me.dialdeck.enabled) return showPage('dialdeck', pageDialDeck);
  if (kind === 'pdfcraft' && S.me.pdfcraft?.enabled) return showPage('pdfcraft', (el, pg) => pageOffice(el, pg, decodeURIComponent(h.slice(9)), 'pdfcraft'));
  if (kind === 'office' && S.me.office?.enabled) return showPage('office', (el, pg) => pageOffice(el, pg, decodeURIComponent(h.slice(7))));
  if (kind === 'mail' && S.me.mail?.enabled) {
    // Mail in the menu does what Mail → "When I pick Mail in the menu" says; #/mail/settings
    // always shows the hub's page, #/mail/here always the mail app inside the hub.
    const ml = S.me.mail, as = id === 'here' ? 'frame' : id === 'settings' ? '' : ml.openAs;
    if (ml.open && as === 'frame') return showFrame('mail', ml.open);
    if (ml.open && as === 'full') { history.replaceState(null, '', '#/mail/settings'); location.assign(ml.open); return; } // Back comes to the Mail page, not here again
    return showPage('mail', pageMail);
  }
  if (kind === 'calendars' && S.me.calendars?.enabled) return showPage('calendars', (el, pg) => pageCalendar(el, pg, id)); // calendar.js
  if (kind === 'browser' && S.me.browser?.enabled) return id === 'settings' ? showPage('browser', pageBrowser) : showBrowser(); // browser.js
  if (kind === 'vaultwarden' && S.me.vaultwarden?.enabled) return id === 'settings' ? showPage('vaultwarden', pageVault) : showVault(); // vault.js
  if (kind === 'torrents' && S.me.torrents?.enabled) return showPage('torrents', (el, pg) => pageTorrents(el, pg, id));
  if (kind === 'pihole' && S.me.pihole?.enabled) return showPage('pihole', (el, pg) => pagePihole(el, pg, id));
  if (kind === 'immich' && S.me.immich?.enabled) return showPage('immich', pagePhotos); // photos.js
  if (kind === 'nginx' && S.me.nginx?.enabled) return showPage('nginx', (el, pg) => pageNginx(el, pg, id)); // nginx.js
  if (kind === 'timeline' && S.me.timeline?.enabled) return showPage('timeline', (el, pg) => pageTimeline(el, pg, id));
  if (kind === 'places' && S.me.places?.enabled) return showPage('places', (el, pg) => pagePlaces(el, pg, id)); // places.js
  if (kind === 'homenet' && S.me.homenet?.enabled) return showPage('homenet', (el, pg) => pageHomeNet(el, pg, id)); // homenet.js
  if (kind === 'documents' && S.me.documents?.enabled) return showPage('documents', (el, pg) => pageDocuments(el, pg, id)); // documents.js
  if (kind === 'links' && S.me.links?.enabled) return showPage('links', (el, pg) => pageLinks(el, pg, id));
  if (kind === 'pctools' && S.me.pctools?.enabled) return showPage('pctools', (el, pg) => pagePCTools(el, pg, id)); // pctools.js
  if (kind === 'sms' && S.me.sms?.enabled) return showPage('sms', pageSMS);
  if (kind === 'phoneprivacy' && S.me.phoneprivacy?.enabled) return showPage('phoneprivacy', pagePrivacy); // phoneprivacy.js
  if (kind === 'drop' && S.me.drop?.enabled) return showPage('drop', pageDrop); // drop.js
  if (kind === 'apkclean' && S.me.apkclean?.enabled) return showPage('apkclean', (el, pg) => pageApkClean(el, pg, id)); // apkclean.js
  if (kind === 'podcasts' && S.me.podcasts?.enabled) return showPage('podcasts', (el, pg) => pagePodcasts(el, pg, id));
  if (kind === 'arrdeck') { location.replace('#/app/arrdeck'); return; } // old links: ArrDeck is an app of its own now
  if (kind === 'search') return showPage('search', pageSearch); // search.js
  if (kind === 'backup') return showPage('backup', pageBackup);
  if (kind === 'clipboard') return showPage('clipboard', pageClipboard);
  if (kind === 'public') return showPage('public', pagePublic);
  if (kind === 'firewall') return showPage('firewall', pageFirewall);
  if (kind === 'server') return showPage('server', pageServer);
  if (kind === 'settings' && id === 'assistant') return showPage('settings', (el, pg) => pageAssistant(el, pg, 'setup'));
  if (kind === 'settings' && id === 'checkup') return showPage('settings', pageCheckup); // checkup.js
  if (kind === 'settings' && id === 'gateway') return showPage('settings', pageGateway); // gateway.js
  if (kind === 'settings' && id === 'signin-apps') return showPage('settings', pageSignInApps); // signin_apps.js
  if (kind === 'settings' && id === 'syncserver') return showPage('settings', pageSyncServer); // syncserver.js
  if (kind === 'settings' && id === 'calendars') return showPage('settings', pageCalendars); // calendars.js
  if (kind === 'settings' && id === 'migration') return showPage('settings', pageMigration); // migration.js
  if (kind === 'settings' && id === 'people') return showPage('settings', pagePeople); // people.js
  if (kind === 'settings') return showPage('settings', pageSettings);
  if (kind === 'import') return showPage('import', (el, pg) => pageImport(el, pg));
  if (kind === 'assistant') { if (id === 'setup' || !S.me.assistant?.on) { location.replace('#/settings/assistant'); return; } return showPage('assistant', (el, pg) => pageAssistant(el, pg, 'chat')); }
  if (kind === 'guides') return showPage('guides', pageGuides); // guides.js
  if (kind === 'logs') return showPage('logs', (el, pg) => pageLogs(el, pg, id ? decodeURIComponent(id) : ''));
  return homeApp() ? showFrame('raidpilot') : showPage('home', pageHomeFallback);
}
const currentKey = () => { const h = location.hash.replace(/^#\/?/, '') || 'home'; return h.startsWith('app/') ? h.slice(4) : h.split('/')[0]; };

// An on-screen keyboard covers the page. Fastmail, Notes and the isolated browser get smaller in their frame
// instead, so that what is being written stays in view.
function roomForKeys(on) {
  const m = $('meta[name=viewport]'), add = ', interactive-widget=resizes-content', now = m.content.replace(add, '') + (on ? add : '');
  if (m.content !== now) m.content = now;
}

// App frames are kept alive while you move around, so each app keeps its place.
function showFrame(id, src) {
  stopPage();
  const main = $('#main');
  $$('.page', main).forEach((p) => p.remove());
  if (!S.frames[id]) {
    const f = document.createElement('iframe');
    f.className = 'frame';
    f.title = id;
    f.src = src || (id === 'raidpilot' ? '/app/raidpilot/?v=' + encodeURIComponent(S.me?.version || '') : (S.me.menu.find((m) => m.id === id)?.path || '/app/' + id + '/'));
    f.setAttribute('allow', 'clipboard-read; clipboard-write; fullscreen; camera; autoplay');
    Search.watch(f);
    main.appendChild(f);
    S.frames[id] = f;
  }
  for (const [k, f] of Object.entries(S.frames)) f.classList.toggle('hidden', k !== id);
  roomForKeys(id === 'browser' || id === 'notes' || (id === 'mail' && S.me.mail?.app === 'fastmail'));
  setTitle(id === 'raidpilot' ? 'Dashboard' : S.me.menu.find((m) => m.id === id)?.name);
  renderNav();
  if(id==="raidpilot" && !S.me.person) S.stopCritical=criticalPanel(main);
}
// closeGoneFrames takes away the apps that aren't open to this person any more.
function closeGoneFrames() {
  for (const [id, f] of Object.entries(S.frames)) {
    if (S.me.menu.some((m) => m.id === id)) continue;
    const shown = !f.classList.contains('hidden');
    f.remove();
    delete S.frames[id];
    if (shown) route();
  }
}
function showPage(key, render) {
  stopPage();
  const main = $('#main');
  $$('.page', main).forEach((p) => p.remove());
  for (const f of Object.values(S.frames)) f.classList.add('hidden');
  roomForKeys(false);
  const el = document.createElement('div');
  el.className = 'page';
  main.appendChild(el);
  S.page = { key, el, timers: [] };
  setTitle({ marketnews: 'Crypto market news', search: 'Search', guides: 'Setup guides', calendars: 'Calendar & contacts', dialdeck: 'DialDeck', podcasts: 'Podcasts', office: 'Office', pdfcraft: 'PdfCraft', torrents: 'Torrents', links: 'Reader & Links', nginx: 'Nginx', immich: 'Immich', timeline: 'Timeline', places: 'Places', documents: 'Documents', homenet: 'Home network', browser: 'Isolated browser', vaultwarden: 'Vaultwarden', pctools: 'Tools', sms: 'SMS Sync', phoneprivacy: 'Phone privacy', apkclean: 'App cleaner', drop: 'Drop', arrdeck: 'ArrDeck', backup: 'Backup & restore', import: 'Move in', clipboard: 'Clipboard', public: 'Public page', firewall: 'Firewall', server: 'Server', logs: 'Logs', assistant: 'Assistant', settings: 'Settings', mail: 'Mail', pihole: 'Pi-hole', home: 'Home' }[key]);
  renderNav();
  // a spinner until the page draws, and its error instead of a blank page if it fails
  el.innerHTML = '<div class="muted" style="padding:24px"><span class="spin"></span> Loading…</div>';
  const pg = S.page;
  Promise.resolve().then(() => render(el, pg)).catch((e) => {
    console.error(key, e);
    if (!pg.dead) el.innerHTML = `<div class="err">This page didn't load: ${esc(e.message || String(e))}. Try reloading (Ctrl+F5); if it stays, see Logs.</div>`;
  });
}
function stopPage() {
  S.stopCritical?.(); S.stopCritical=null;
  if (S.page) { S.page.timers.forEach(clearInterval); S.page.dead = true; S.page.onLeave?.(); }
  S.page = null;
}
const every = (pg, ms, fn) => pg.timers.push(setInterval(() => { if (!document.hidden && !pg.dead) fn(); }, ms));
// Phone app 2.0 takes a section's name from a title that ends in the hub's old name; later ones know both.
const HUB_NAME = / S71HubApp\/2\.0\b/.test(navigator.userAgent) ? 'S71 Hub' : 'RaidPilot';
function setTitle(t) { document.title = (t ? t + ' · ' : '') + HUB_NAME; $('#mTitle').textContent = t || 'RaidPilot'; }

// ---------------------------------------------------------------- navigation pane
// On a computer the menu can be a strip of icons. Each browser remembers its own choice.
const Nav = {
  mini() { return localStorage.getItem('s71.nav.mini') === '1'; },
  apply() { document.body.classList.toggle('nav-mini', Nav.mini()); Nav.untip(); },
  toggle() {
    const mini = !Nav.mini();
    localStorage.setItem('s71.nav.mini', mini ? '1' : '0');
    if (mini) S.editing = false; // the strip has no room for it
    renderNav();
    $('#navToggle').focus();
  },
  // The strip scrolls, which would cut off a label drawn inside it, so there is one label on the page.
  tip(b) {
    if (!document.body.classList.contains('nav-mini') || !matchMedia('(min-width: 861px)').matches) return;
    let t = $('#navTip');
    if (!t) { t = document.createElement('div'); t.id = 'navTip'; t.setAttribute('aria-hidden', 'true'); document.body.appendChild(t); }
    const box = b.getBoundingClientRect();
    t.textContent = b.getAttribute('aria-label') || b.textContent.trim();
    t.style.top = box.top + box.height / 2 + 'px';
    t.classList.add('on');
  },
  untip() { $('#navTip')?.classList.remove('on'); },
  watch() {
    const side = $('#side');
    const over = (e) => { const b = e.target.closest?.('.nv, #navToggle, .search'); if (b) Nav.tip(b); else Nav.untip(); };
    side.addEventListener('mouseover', over);
    side.addEventListener('focusin', (e) => { if (e.target.matches(':focus-visible')) over(e); });
    for (const ev of ['mouseleave', 'focusout', 'scroll', 'click']) side.addEventListener(ev, Nav.untip);
  },
};
Nav.apply();
// Only canonical sidebar destinations can be bookmarked. The current address
// might contain a search, a path or a sign-in parameter and is never copied.
function menuShortcut(button, route) {
  const name = button.getAttribute('aria-label') || button.textContent.trim();
  const valid = () => {
    if (!button.isConnected || S.editing || !S.me || !/^(?:app\/)?[a-z0-9_-]{1,40}$/.test(route)) return false;
    const id = route.replace(/^app\//, '');
    if (!menuVisible(id)) return false;
    if (route.startsWith('app/')) return S.me.menu.some(m => m.id === id && !NATIVE[id]) && appStatus(id)?.state === 'running';
    if (NATIVE[id]) return S.me.menu.some(m => m.id === id) && S.me[id]?.enabled !== false;
    if (['home','search','settings','marketnews'].includes(route)) return true;
    if (route === 'clipboard') return !S.me.person || S.me.clip?.enabled;
    if (route === 'assistant') return !S.me.person && S.me.assistant?.on;
    return !S.me.person && ['backup','public','server','firewall','logs','guides'].includes(route);
  };
  let timer, start, held = false;
  const clear = () => { clearTimeout(timer); start = null; };
  const prompt = () => {
    clear();
    if (held || S.editing || !button.isConnected || $('#dlg [data-menu-target]')) return;
    held = true;
    if (!valid()) { toast('This shortcut is unavailable. Check the app and menu settings.', 'bad'); return; }
    const addr = location.origin + '/#/' + route;
    const action = document.raidMenuAction;
    const native = typeof action === 'string' && /^s71hub:menu-[0-9a-f-]{36}-$/.test(action);
    const d = dialog(`<div class="body"><h3>Add ${esc(name)} to ${native ? 'home screen' : 'desktop'}?</h3>
      <p>${native ? 'Review the shortcut in RaidPilot and confirm with your launcher.' : 'Open this page, then use the browser menu to create a shortcut or bookmark it with Ctrl+D (⌘D on Mac). You can also drag this link to your desktop in supported browsers.'}</p>
      ${native ? '' : `<a draggable="true" href="${esc(addr)}" data-destination>${esc(name)}</a>`}</div>
      <div class="foot"><button class="btn primary" data-menu-target>${native ? 'Continue' : 'Open page'}</button><button class="btn" data-close>Cancel</button></div>`);
    const open = (e) => {
      e.preventDefault();
      d.close();
      if (!valid()) { toast('This shortcut is no longer available.', 'bad'); return; }
      if (native) location.href = action + route;
      else {
        if (location.search) history.replaceState(null, '', '/' + location.hash);
        location.hash = '#/' + route;
      }
    };
    $('[data-menu-target]', d.el).onclick = open;
    $('[data-destination]', d.el)?.addEventListener('click', open);
    $('[data-menu-target]', d.el).focus();
  };
  button.addEventListener('pointerdown', e => {
    clear();
    if (!e.isPrimary || e.button !== 0 || S.editing) return;
    held = false;
    start = e;
    timer = setTimeout(prompt, 550);
  });
  button.addEventListener('pointermove', e => {
    if (start && Math.hypot(e.clientX - start.clientX, e.clientY - start.clientY) > 10) clear();
  });
  for (const ev of ['pointerup','pointercancel','pointerleave','dragstart']) button.addEventListener(ev, clear);
  button.addEventListener('contextmenu', e => {
    if (S.editing) return;
    e.preventDefault();
    if (e.button === 2 && e.pointerType !== 'touch') held = false;
    prompt();
  });
  button.addEventListener('keydown', e => {
    if (e.key === 'ContextMenu' || (e.shiftKey && e.key === 'F10')) {
      e.preventDefault();
      if (!e.repeat) { held = false; prompt(); }
    }
  });
  button.addEventListener('click', e => {
    clear();
    if (held && e.detail) { e.preventDefault(); e.stopImmediatePropagation(); }
    held = false;
  }, true);
}
function renderNav() {
  const cur = currentKey();
  Nav.apply();
  const mini = Nav.mini(), mine = !S.me.person; // mine: the owner's menu
  if (mine) panicButtons();
  document.body.classList.toggle('on-home', cur === 'home' || cur === 'raidpilot');
  const items = S.me.menu.filter((m) => m.id !== 'search' && (S.editing || menuVisible(m.id))); // the phone app's menu has it as an entry
  const st = (id) => (NATIVE[id] && (id !== 'calendars' || !mine) ? 'running' : appStatus(id)?.state || ''); // the calendars have a server of their own, which can be down
  $('#side').innerHTML = `
    <div class="brand"><span class="logo">${icon('app', 16).replace('stroke="currentColor"', 'stroke="var(--accent-ink)"').replace(IC.app, '<rect x="4" y="4" width="16" height="6" rx="1.5"/><rect x="4" y="14" width="16" height="6" rx="1.5"/>')}</span><b>RaidPilot</b><span class="srv">${esc(S.me.user)}</span><button class="btn icon" id="navToggle" aria-expanded="${!mini}" aria-controls="side" aria-label="${mini ? 'Expand the menu' : 'Collapse the menu'}" ${mini ? '' : 'title="Collapse the menu"'}>${icon('panel')}</button></div>
    <button class="search" id="navSearch" aria-label="Search">${icon('search', 15)}<span>Search everything</span><kbd>${/Mac|iP(hone|ad)/.test(navigator.platform) ? '⌘' : 'Ctrl'} K</kbd></button>
    <button class="nv ${cur === 'home' || cur === 'raidpilot' ? 'active' : ''}" data-go="home">${icon('home')}${homeApp() ? 'Dashboard' : 'Home'}</button>
    ${(mine || S.me.clip.enabled) && menuVisible('clipboard') ? `<button class="nv ${cur === 'clipboard' ? 'active' : ''}" data-go="clipboard">${icon('clip')}Clipboard</button>` : ''}
    ${S.me.assistant?.on && menuVisible('assistant') ? `<button class="nv ${cur === 'assistant' ? 'active' : ''}" data-go="assistant">${icon('ai')}Assistant</button>` : ''}
    ${menuVisible('marketnews') ? `<button class="nv ${cur === 'marketnews' ? 'active' : ''}" data-go="marketnews">${icon('links')}Crypto market news</button>` : ''}
    <div class="navhead"><span>Apps</span><button class="btn link sm" id="editOrder" aria-pressed="${S.editing}">${S.editing ? 'Done' : 'Edit order'}</button></div>
    <div id="navApps">${items.map((m, i) => `
      <div class="navrow" data-id="${m.id}" draggable="${S.editing}">
        <button class="nv ${cur === m.id ? 'active' : ''}" data-go="${NATIVE[m.id] ? m.id : 'app/' + m.id}" ${mini ? '' : `title="${esc(m.name)}"`} aria-label="${esc(m.name)}">
          ${S.editing ? `<span class="grip">${icon('grip', 16)}</span>` : ''}${icon(m.id)}<span class="nm">${esc(m.name)}</span>${S.editing ? '' : `<span class="st ${st(m.id)}" title="${esc(st(m.id))}"></span>`}
        </button>
        ${S.editing ? `<button class="btn icon" data-move="-1" ${i === 0 ? 'disabled' : ''} aria-label="Move ${esc(m.name)} up">${icon('up')}</button><button class="btn icon" data-move="1" ${i === items.length - 1 ? 'disabled' : ''} aria-label="Move ${esc(m.name)} down">${icon('down')}</button>` : ''}
      </div>`).join('') || `<p class="dim small" style="padding:8px 12px">${mine ? 'No apps shown. Check Settings and your preset.' : 'Nothing is open to you yet.'}</p>`}
    </div>
    ${S.editing ? '<p class="muted small" style="margin:8px 12px 0">Drag an app, or use the arrows. The order is saved on the hub, for every device.' + (mine ? ' Apps turned off in the Unraid container settings are not listed.' : '') + '</p>' : ''}
    <div class="spacer"></div>
    ${mine ? `<button class="nv ${cur === 'backup' ? 'active' : ''}" data-go="backup">${icon('backup')}Backup &amp; restore</button>
    <button class="nv ${cur === 'public' ? 'active' : ''}" data-go="public">${icon('globe')}Public page</button>
    <button class="nv ${cur === 'server' ? 'active' : ''}" data-go="server">${icon('power')}Server</button>
    <button class="nv ${cur === 'firewall' ? 'active' : ''}" data-go="firewall">${icon('shield')}Firewall</button>
    <button class="nv ${cur === 'logs' ? 'active' : ''}" data-go="logs">${icon('logs')}Logs</button>
    <button class="nv ${cur === 'guides' ? 'active' : ''}" data-go="guides">${icon('guides')}Setup guides</button>` : ''}
    <button class="nv ${cur === 'settings' ? 'active' : ''}" data-go="settings">${icon('settings')}Settings</button>
    <button class="nv" id="signOut">${icon('out')}Sign out</button>`;
  $('#navSearch').onclick = () => Search.open();
  menuShortcut($('#navSearch'), 'search');
  $$('[data-go]', $('#side')).forEach(b => menuShortcut(b, b.dataset.go));
  $('#navToggle').onclick = Nav.toggle;
  $('#editOrder').onclick = () => { S.editing = !S.editing; renderNav(); };
  $('#signOut').onclick = async () => { await api('POST', '/api/logout').catch(() => {}); if (window.BroadcastChannel) new BroadcastChannel('raidpilot-logout').postMessage('logout'); location.href = '/login'; };
  $$('[data-go]', $('#side')).forEach((b) => { b.onclick = () => { if (!S.editing || !b.closest('.navrow')) { location.hash = '#/' + b.dataset.go; } }; });
  $$('[data-move]', $('#side')).forEach((b) => { b.onclick = () => moveApp(b.closest('.navrow').dataset.id, Number(b.dataset.move)); });
  if (S.editing) dragOrder();
}
async function saveOrder(ids) {
  const old = S.me.menu;
  S.me.menu = ids.map((id) => old.find((m) => m.id === id));
  renderNav();
  try { S.me.menu = (await api('PUT', '/api/menu', { order: ids })).menu; renderNav(); } catch (e) { S.me.menu = old; renderNav(); toast(e.message, 'bad'); }
}
function moveApp(id, d) {
  const ids = S.me.menu.map((m) => m.id);
  const i = ids.indexOf(id), j = i + d;
  if (j < 0 || j >= ids.length) return;
  [ids[i], ids[j]] = [ids[j], ids[i]];
  saveOrder(ids).then(() => $(`.navrow[data-id="${id}"] [data-move="${d}"]`)?.focus());
}
function dragOrder() {
  let dragId = null;
  $$('#navApps .navrow').forEach((row) => {
    row.ondragstart = (e) => { dragId = row.dataset.id; row.classList.add('ghost'); e.dataTransfer.effectAllowed = 'move'; e.dataTransfer.setData('text/plain', dragId); };
    row.ondragend = () => { dragId = null; $$('#navApps .navrow').forEach((r) => r.classList.remove('ghost', 'drop-before', 'drop-after')); };
    row.ondragover = (e) => {
      if (!dragId) return;
      e.preventDefault();
      const after = e.offsetY > row.offsetHeight / 2;
      $$('#navApps .navrow').forEach((r) => r.classList.remove('drop-before', 'drop-after'));
      if (row.dataset.id !== dragId) row.classList.add(after ? 'drop-after' : 'drop-before');
    };
    row.ondrop = (e) => {
      e.preventDefault();
      if (!dragId || row.dataset.id === dragId) return;
      const after = row.classList.contains('drop-after');
      const ids = S.me.menu.map((m) => m.id).filter((x) => x !== dragId);
      ids.splice(ids.indexOf(row.dataset.id) + (after ? 1 : 0), 0, dragId);
      saveOrder(ids);
    };
  });
}

// ---------------------------------------------------------------- home (when Dashboard is off)
function pageHomeFallback(el) {
  el.innerHTML = `<h1>Home</h1><p class="sub">Dashboard is turned off in the container settings (ENABLE_RAIDPILOT), so there is no server overview. Your apps:</p>
    <div class="grid">${S.me.menu.map((m) => `<a class="card" style="text-decoration:none;color:inherit" href="#/${NATIVE[m.id] ? m.id : 'app/' + m.id}"><div class="row">${icon(m.id, 22)}<b>${esc(m.name)}</b></div></a>`).join('')}</div>`;
}

// ---------------------------------------------------------------- DialDeck
async function pageDialDeck(el, pg) {
  let d = await api('GET', '/api/dialdeck');
  const draw = () => {
    const ws = d.worker?.status;
    const shotsOn = d.shotsMode !== 'off';
    el.innerHTML = `
      <h1>DialDeck</h1><p class="sub">Sync storage for your DialDeck speed dials, with sign-in from the extension and screenshots taken in the background.</p>
      <div class="grid" style="margin-bottom:8px">
        <div class="card"><div class="muted small">Storage</div><div style="font-size:18px;margin-top:4px">${d.storage === 'webdav' ? 'External WebDAV' : 'This hub'}</div><div class="small dim">${d.storage === 'webdav' ? esc(d.davUrl) : d.stats.hasData ? bytes(d.stats.size) + ' · ' + d.stats.packs + ' image packs' : 'No data yet'}</div></div>
        <div class="card"><div class="muted small">Sync data</div><div style="font-size:18px;margin-top:4px">${d.storage === 'webdav' ? 'On your WebDAV server' : d.stats.hasData ? (d.stats.encrypted ? '🔒 Encrypted' : 'Not encrypted') : '—'}</div><div class="small dim">${d.storage === 'hub' && d.stats.hasData ? 'Last change ' + ago(d.stats.updated) : ''}</div></div>
        ${d.person ? '' : `<div class="card"><div class="muted small">Background screenshots</div><div style="font-size:18px;margin-top:4px">${!shotsOn ? 'Off' : d.worker.running ? (ws?.lastError ? '<span class="pill warn">Problem</span>' : '<span class="pill ok">Running</span>') : '<span class="pill bad">Stopped</span>'}</div><div class="small dim">${shotsOn && ws ? `${ws.done} taken · ${ws.queue} waiting${ws.failed ? ' · ' + ws.failed + ' failed' : ''}` : ''}</div></div>`}
        <div class="card"><div class="muted small">Devices</div><div style="font-size:18px;margin-top:4px">${d.devices.length}</div><div class="small dim">${d.storage === 'hub' ? 'signed in to this hub' : 'device passwords are only used with hub storage'}</div></div>
      </div>

      <h2>Connect a browser</h2>
      <div class="cards">
        <div class="setting"><div class="txt"><b>Sign in from DialDeck</b><span>In DialDeck: Settings → Sync → <b>S71 Hub account</b>. Enter this address and your hub username and password. The browser gets its own device password, listed below.</span></div><code class="mono">${esc(location.origin)}</code><button class="btn sm" data-copy="${esc(location.origin)}">Copy</button></div>
        <div class="setting"><div class="txt"><b>On a phone</b><span>Install the DialDeck Android app from here (open this page on the phone), then sign in the same way. Sharing a link to the RaidPilot app can also add it as a speed dial.</span></div><a class="btn sm" href="/api/downloads/dialdeck-android" download>Download the Android app</a></div>
        <div class="setting"><div class="txt"><b>Or set it up by hand</b><span>Create a device password and enter the WebDAV address, username and password in DialDeck's WebDAV fields (also works for other WebDAV clients).</span></div><button class="btn" id="newDev">Create device password</button></div>
      </div>

      ${d.person ? `<p class="muted small">Address for WebDAV clients: <code class="mono">${esc(d.hubDavUrl)}</code>, username <code class="mono">${esc(d.user)}</code>, password: a device password.</p>` : `<h2>Storage</h2>
      <div class="card">
        <div class="row" style="gap:24px;margin-bottom:12px">
          <label class="radio"><input type="radio" name="sto" value="hub" ${d.storage !== 'webdav' ? 'checked' : ''}> Keep the data on this hub (built-in WebDAV)</label>
          <label class="radio"><input type="radio" name="sto" value="webdav" ${d.storage === 'webdav' ? 'checked' : ''}> Use another WebDAV server (Nextcloud, FastDAV…)</label>
        </div>
        <div id="davBox" class="${d.storage === 'webdav' ? '' : 'hidden'}">
          <label class="f"><span>WebDAV address</span><input class="inp" id="davUrl" data-ah="webdav" value="${esc(d.davUrl || '')}" placeholder="https://cloud.example.com/remote.php/dav/files/USERNAME/"></label>
          <div class="row"><label class="f grow"><span>Username</span><input class="inp" id="davUser" value="${esc(d.davUser || '')}" autocomplete="off"></label>
          <label class="f grow"><span>App password</span><input class="inp" id="davPass" type="password" placeholder="${d.davPassSet ? '•••••••• (saved, leave empty to keep)' : ''}" autocomplete="new-password"></label></div>
          <label class="f"><span>Folder</span><input class="inp" id="davFolder" value="${esc(d.folder || 'DialDeck')}"></label>
          <p class="muted small">Browsers that sign in with their hub account get these details filled in, so they sync straight with that server.</p>
        </div>
        <div id="hubBox" class="${d.storage === 'webdav' ? 'hidden' : ''}"><p class="muted small" style="margin:0">Address for WebDAV clients: <code class="mono">${esc(d.hubDavUrl)}</code>, username <code class="mono">${esc(d.user)}</code>, password: a device password. The data stays encrypted with your DialDeck passphrase if you turned encryption on; the hub only stores the encrypted files.</p></div>
      </div>

      <h2>Background screenshots</h2>
      <div class="card">
        <p class="muted small" style="margin-top:0">The hub renders thumbnails for dials set to <i>Screenshot</i> with a headless browser in another container or service, and saves them into your sync data for every device. In DialDeck set <i>Screenshots</i> to <b>Server worker</b>.</p>
        <label class="f"><span>Screenshot service</span><select class="inp" id="shMode">
          <option value="off" ${d.shotsMode === 'off' ? 'selected' : ''}>Off</option>
          <option value="browserless" ${d.shotsMode === 'browserless' ? 'selected' : ''}>Browserless container (REST API)</option>
          <option value="cdp" ${d.shotsMode === 'cdp' ? 'selected' : ''}>Any headless Chrome (DevTools endpoint)</option>
        </select></label>
        <div id="shBox" class="${shotsOn ? '' : 'hidden'}">
          <label class="f"><span id="shUrlLbl">Address</span><input class="inp" id="shUrl" data-ah="shots" placeholder="http://192.168.1.10:3000" value="${esc(d.shotsUrl || '')}"></label>
          <label class="f"><span>Token (if the service has one)</span><input class="inp" id="shTok" type="password" placeholder="${d.shotsTokenSet ? '•••••••• (saved, leave empty to keep)' : ''}" autocomplete="new-password"></label>
          <label class="f"><span>DialDeck encryption passphrase</span><input class="inp" id="pass" type="password" placeholder="${d.passphraseSet ? '•••••••• (saved, leave empty to keep)' : 'Needed when sync is end-to-end encrypted'}" autocomplete="new-password"></label>
          <p class="muted small">The passphrase lets the hub add screenshots to your encrypted data. It is stored in the hub's settings (and its backups, which you can protect with BACKUP_PASSWORD). Leave sync unencrypted or screenshots off if you do not want the hub to hold it.</p>
          <div id="shHelp" class="note"></div>
          <div class="row"><button class="btn" id="shTest">Test the service</button><span id="shRes" class="small"></span></div>
        </div>
        ${shotsOn && d.worker.log?.length ? `<details style="margin-top:14px"><summary class="muted small" style="cursor:pointer">Worker log</summary><pre class="log">${esc(d.worker.log.join('\n'))}</pre></details>` : ''}
        ${shotsOn && ws?.lastError ? `<div class="err">${esc(ws.lastError)}</div>` : ''}
      </div>
      <div class="row" style="margin-top:14px"><button class="btn primary" id="save">Save</button></div>`}

      <h2>Devices</h2>
      <div class="card" style="padding:4px 8px">${d.devices.length ? `<table class="t"><tr><th>Name</th><th>Password ends</th><th>Created</th><th>Last used</th><th></th></tr>${d.devices.map((v) => `<tr><td>${esc(v.name)}</td><td class="mono">…${esc(v.hint)}</td><td>${when(v.created)}</td><td>${ago(v.lastUsed)}</td><td style="text-align:right"><button class="btn sm danger" data-rm="${esc(v.id)}">Revoke</button></td></tr>`).join('')}</table>` : '<div class="empty">No devices yet.</div>'}</div>`;

    if (!d.person) dialDeckSettings();
    $$('[data-copy]', el).forEach((b) => { b.onclick = () => navigator.clipboard?.writeText(b.dataset.copy).then(() => toast('Copied')); });
    $('#newDev').onclick = async () => {
      const dl = dialog(`<div class="body"><h3>New device password</h3><label class="f"><span>Device name</span><input class="inp" id="dn" placeholder="Laptop – Firefox"></label><div id="dres"></div></div><div class="foot"><button class="btn primary" id="dgo">Create</button><button class="btn" data-close>Close</button></div>`);
      $('#dn', dl.el).focus();
      $('#dgo', dl.el).onclick = async () => {
        try {
          const r = await api('POST', '/api/dialdeck/devices', { name: $('#dn', dl.el).value });
          $('#dres', dl.el).innerHTML = `<div class="note">Enter these in DialDeck → Settings → Sync. The password is shown only now.</div>
            <table class="t"><tr><td class="muted">WebDAV URL</td><td class="mono">${esc(r.url)}</td></tr><tr><td class="muted">Username</td><td class="mono">${esc(r.username)}</td></tr><tr><td class="muted">App password</td><td class="mono">${esc(r.password)}</td></tr><tr><td class="muted">Folder</td><td class="mono">DialDeck</td></tr></table>`;
          $('#dgo', dl.el).remove();
          d = await api('GET', '/api/dialdeck'); draw();
        } catch (e) { toast(e.message, 'bad'); }
      };
    };
    $$('[data-rm]', el).forEach((b) => { b.onclick = async () => { if (!(await confirmBox('Revoke this device?', 'It stops syncing until it signs in again.', 'Revoke', true))) return; await api('DELETE', '/api/dialdeck/devices/' + b.dataset.rm); d = await api('GET', '/api/dialdeck'); draw(); }; });
  };
  // where the data is kept, and the screenshots: the owner's
  const dialDeckSettings = () => {
    const shHelp = () => {
      const m = $('#shMode').value;
      $('#shBox').classList.toggle('hidden', m === 'off');
      $('#shUrlLbl').textContent = m === 'cdp' ? 'DevTools endpoint' : 'Browserless address';
      $('#shUrl').placeholder = m === 'cdp' ? 'http://192.168.1.71:9222' : 'http://192.168.1.71:3000';
      $('#shHelp').innerHTML = m === 'cdp'
        ? 'Works with any Chrome that exposes the DevTools protocol, for example the <b>chromedp/headless-shell</b> container (port 9222), a browserless WebSocket address (<code>ws://host:3000?token=…</code>), or Chrome started with <code>--remote-debugging-port</code>.'
        : 'Install <b>Browserless</b> (ghcr.io/browserless/chromium) from Community Applications, then enter its address and token. Ads and cookie banners are hidden in screenshots.';
    };
    shHelp();
    $('#shMode').onchange = shHelp;
    $$('input[name=sto]', el).forEach((r) => { r.onchange = () => { const w = $('input[name=sto]:checked', el).value === 'webdav'; $('#davBox').classList.toggle('hidden', !w); $('#hubBox').classList.toggle('hidden', w); }; });
    $('#save').onclick = async () => {
      const body = { storage: $('input[name=sto]:checked', el).value, davUrl: $('#davUrl').value.trim(), davUser: $('#davUser').value.trim(), folder: $('#davFolder').value.trim(), shotsMode: $('#shMode').value, shotsUrl: $('#shUrl').value.trim() };
      if ($('#davPass').value) body.davPass = $('#davPass').value;
      if ($('#shTok').value) body.shotsToken = $('#shTok').value;
      if ($('#pass').value) body.passphrase = $('#pass').value;
      try { d = await api('PUT', '/api/dialdeck', body); toast('Saved'); draw(); } catch (e) { toast(e.message, 'bad'); }
    };
    $('#shTest').onclick = async (e) => {
      e.target.disabled = true; $('#shRes').innerHTML = '<span class="spin"></span> Taking a test screenshot…';
      try {
        const r = await api('POST', '/api/dialdeck/test-shots', { mode: $('#shMode').value, url: $('#shUrl').value.trim(), token: $('#shTok').value });
        $('#shRes').innerHTML = r.ok ? `<span class="pill ok">Works</span> ${bytes(r.bytes)} image in ${(r.ms / 1000).toFixed(1)} s` : `<span class="pill bad">Failed</span> ${esc(r.error)}`;
      } catch (x) { $('#shRes').innerHTML = `<span class="pill bad">Failed</span> ${esc(x.message)}`; } finally { e.target.disabled = false; }
    };
  };
  draw();
  every(pg, 15000, async () => { if (el.contains(document.activeElement) && document.activeElement.matches('input,select')) return; d = await api('GET', '/api/dialdeck'); draw(); });
}

// ---------------------------------------------------------------- Backup & restore
// The backup schedule in words, e.g. "Every 6 hours, from 03:00" or "Every Monday at 03:00".
const bkEveryText = (st) => {
  const e = st.every || 'daily', at = st.at || '03:00';
  if (/h$/.test(e)) { const n = parseInt(e, 10); return n === 1 ? `Every hour, at ${at.slice(3)} past` : `Every ${n} hours, from ${at}`; }
  if (e === 'weekly') return `Every ${['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'][st.day || 0]} at ${at}`;
  if (e === 'monthly') return `On day ${st.day || 1} of every month at ${at}`;
  return `Every day at ${at}`;
};
// How far back the kept backups reach, e.g. "7 backups every day reach back a week."
const bkKeepText = (st) => {
  const h = { '1h': 1, '3h': 3, '6h': 6, '12h': 12, daily: 24, weekly: 168, monthly: 720 }[st.every || 'daily'] * (st.keep || 7);
  const span = h < 48 ? h + ' hours' : h < 24 * 14 ? Math.round(h / 24) + ' days' : h < 24 * 90 ? Math.round(h / 168) + ' weeks' : Math.round(h / 720) + ' months';
  return st.nightly ? `With this schedule they reach back about ${span}.` : '';
};
async function pageBackup(el, pg) {
  let b = await api('GET', '/api/backups');
  const partName = (id) => b.parts.find((p) => p.id === id)?.name || id;
  const offsite = offsitePart(pg); // offsite.js
  const jobHtml = (j) => {
    if (!j) return '';
    const pct = j.total ? Math.min(100, Math.round((j.done / j.total) * 100)) : 0;
    const running = !j.finished || String(j.finished).startsWith('0001');
    return `<div class="card" style="margin-bottom:12px"><div class="row"><b style="flex:1">${j.kind === 'restore' ? 'Restoring' : 'Backing up'} ${esc(j.what)}</b>${running ? '<span class="spin"></span>' : j.error ? '<span class="pill bad">Failed</span>' : '<span class="pill ok">Done</span>'}</div>
      <div class="muted small" style="margin:6px 0">${esc(j.phase)}${j.total ? ` · ${bytes(j.done)} of ${bytes(j.total)}` : ''}</div>
      ${running ? `<div class="bar"><i style="width:${pct}%"></i></div>` : ''}
      ${j.error ? `<div class="err">${esc(j.error)}</div>` : j.result && !running ? `<div class="muted small">${esc(j.result)}</div>` : ''}</div>`;
  };
  const draw = () => {
    const st = b.settings;
    const running = b.job && (!b.job.finished || String(b.job.finished).startsWith('0001'));
    // Vaultwarden's own backups are many and small, so they are folded together
    const own = (f) => f.name.startsWith('s71-hub-vaultwarden-'), vaults = b.backups.filter(own), others = b.backups.filter((f) => !own(f));
    const table = (l) => `<table class="t"><tr><th>Backup</th><th>Contains</th><th>Size</th><th></th></tr>${l.map((f) => `<tr>
        <td><div>${when(f.info?.created || f.modified)}</div><div class="dim small mono">${esc(f.name)}</div></td>
        <td>${f.info ? (f.info.kind === 'full' ? '<span class="pill accent">Full</span> ' : '') + esc(f.info.parts.map(partName).join(', ')) + (f.info.shares ? ' <span class="pill">+ shares</span>' : '') + (f.info.encrypted ? ' 🔒' : '') : '<span class="pill warn">Unreadable</span>'}</td>
        <td>${bytes(f.size)}</td>
        <td style="text-align:right;white-space:nowrap"><a class="btn sm" href="/api/backups/file/${encodeURIComponent(f.name)}" download>Download</a> <button class="btn sm" data-restore="${esc(f.name)}" ${running || !f.info ? 'disabled' : ''}>Restore…</button> <button class="btn sm danger" data-del="${esc(f.name)}">Delete</button></td></tr>`).join('')}</table>`;
    el.innerHTML = `
      <h1>Backup &amp; restore</h1><p class="sub">Each backup is one zip with everything needed to set the hub up again on a new Unraid server: settings, app data and the container template.</p>
      <div id="job">${jobHtml(b.job)}</div>
      <div class="card" style="display:flex;gap:16px;align-items:center;flex-wrap:wrap;margin-bottom:4px">
        <div style="flex:1;min-width:240px"><b style="font-size:16px">Full backup</b><div class="muted small">All apps and hub settings${st.includeShares ? ', <b>with</b> the shared folders' : ''} · saved to <code class="mono">${esc(b.dir)}</code> · ${b.encrypted ? '🔒 encrypted with BACKUP_PASSWORD' : 'not encrypted (set BACKUP_PASSWORD in the container to encrypt)'}</div></div>
        <button class="btn primary" data-backup="full" ${running ? 'disabled' : ''}>Back up everything</button>
      </div>
      <div class="cards">
        <div class="setting"><div class="txt"><b>Automatic backups</b><span>Runs a full backup on the schedule below and keeps the newest ones.</span></div>
          <label class="switch"><input type="checkbox" id="nightly" ${st.nightly ? 'checked' : ''}></label></div>
        <div class="setting"><div class="txt"><b>How often</b><span>${bkEveryText(st)}</span></div>
          <select class="inp" id="every" style="width:170px">${[['1h', 'Every hour'], ['3h', 'Every 3 hours'], ['6h', 'Every 6 hours'], ['12h', 'Every 12 hours'], ['daily', 'Every day'], ['weekly', 'Every week'], ['monthly', 'Every month']].map(([v, t]) => `<option value="${v}" ${(st.every || 'daily') === v ? 'selected' : ''}>${t}</option>`).join('')}</select>
          ${st.every === 'weekly' ? `<select class="inp" id="day" style="width:140px">${['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'].map((d, i) => `<option value="${i}" ${st.day === i ? 'selected' : ''}>${d}</option>`).join('')}</select>` : ''}
          ${st.every === 'monthly' ? `<select class="inp" id="day" style="width:140px">${Array.from({ length: 28 }, (_, i) => i + 1).map((d) => `<option value="${d}" ${st.day === d ? 'selected' : ''}>Day ${d}</option>`).join('')}</select>` : ''}
          <input class="inp" id="at" type="time" value="${esc(st.at)}" style="width:120px" title="${/h$/.test(st.every || '') ? 'Starting at' : 'At'}"></div>
        <div class="setting"><div class="txt"><b>Backups to keep</b><span>When there are more, the oldest automatic and manual full backups are deleted. ${bkKeepText(st)}</span></div>
          <input class="inp" id="keep" type="number" min="1" max="365" value="${st.keep}" style="width:90px"></div>
        <div class="setting"><div class="txt"><b>Include shared folders</b><span>Also copy the shares the apps serve (Shelf, Syncking and FastDAV folders): ${b.sharesBytes == null ? 'counting' : bytes(b.sharesBytes) + ' now'}. They are usually backed up elsewhere, so this is off by default.</span></div>
          <label class="switch"><input type="checkbox" id="shares" ${st.includeShares ? 'checked' : ''}></label></div>
        <div class="setting"><div class="txt"><b>Unraid container template</b><span>${b.templateMounted ? 'Your saved template is read from the flash drive and put in every backup.' : 'Mount /boot/config/plugins/dockerMan/templates-user at /unraid-templates (read-only) to back up your exact template; otherwise one is rebuilt from the current settings.'}</span></div>
          ${b.templateMounted ? '<span class="pill ok">Found</span>' : '<span class="pill warn">Rebuilt</span>'}</div>
      </div>

      <a class="card imp-link" href="#/import"><b>Move in from the old containers</b><span class="muted small">Using the separate Shelf, FastDAV, FlowChat, RaidPilot, Syncking or DialDeck containers? Bring their data and settings in, so everything carries on where it left off.</span></a>

      <div id="offsite"></div>
      <h2>Per app</h2>
      <div class="cards">${b.parts.map((p) => `
        <div class="setting"><div class="txt"><b>${esc(p.name)}</b><span>${p.size == null ? 'Counting the size…' : bytes(p.size)} · last backup ${p.last ? ago(p.last) : 'never'}</span></div>
          <button class="btn sm" data-backup="${esc(p.id)}" ${running ? 'disabled' : ''}>Back up</button>
          <button class="btn sm" data-restorepart="${esc(p.id)}" ${running ? 'disabled' : ''}>Restore…</button></div>`).join('')}
      </div>

      <h2>Backups</h2>
      <div class="row" style="margin-bottom:10px"><label class="btn"><input type="file" id="up" accept=".zip" class="hidden">Upload a backup…</label><span class="muted small">To move to a new server: upload a full backup here, then restore it.</span></div>
      ${vaults.length ? `<details style="margin-bottom:10px" ${el.querySelector('#bkVault')?.open ? 'open' : ''} id="bkVault"><summary>Vaultwarden's own backups: ${vaults.length}, ${bytes(vaults.reduce((n, f) => n + f.size, 0))} together, the newest ${ago(vaults[0].modified)}</summary><div class="card" style="padding:4px 8px;margin-top:8px">${table(vaults)}</div></details>` : ''}
      <div class="card" style="padding:4px 8px">${others.length ? table(others) : '<div class="empty">No backups yet.</div>'}</div>`;

    $('#offsite', el).replaceWith(offsite);
    const saveSettings = async () => {
      const every = $('#every').value, prev = b.settings.every || 'daily';
      let day = $('#day') && every === prev ? Number($('#day').value) : every === 'monthly' ? 1 : 0;
      try { b.settings = (await api('PUT', '/api/backups/settings', { nightly: $('#nightly').checked, at: $('#at').value, every, day, keep: Number($('#keep').value), includeShares: $('#shares').checked })).settings; toast('Saved'); draw(); } catch (e) { toast(e.message, 'bad'); }
    };
    ['#nightly', '#at', '#keep', '#shares', '#every', '#day'].forEach((s) => { if ($(s)) $(s).onchange = saveSettings; });
    $$('[data-backup]', el).forEach((x) => { x.onclick = async () => { try { b.job = (await api('POST', '/api/backups', { part: x.dataset.backup })).job; draw(); } catch (e) { toast(e.message, 'bad'); } }; });
    $$('[data-del]', el).forEach((x) => { x.onclick = async () => { if (!(await confirmBox('Delete this backup?', esc(x.dataset.del), 'Delete', true))) return; await api('DELETE', '/api/backups/file/' + encodeURIComponent(x.dataset.del)).catch((e) => toast(e.message, 'bad')); refresh(); }; });
    $$('[data-restore]', el).forEach((x) => { x.onclick = () => restoreDialog(x.dataset.restore); });
    $$('[data-restorepart]', el).forEach((x) => {
      x.onclick = () => {
        const part = x.dataset.restorepart;
        const have = b.backups.filter((k) => k.info?.parts.includes(part));
        if (!have.length) return toast(`No backup in ${b.dir} contains ${partName(part)} yet. Put a backup zip there (or upload one below), then try again.`, 'bad');
        // every backup in the folder that holds this app: its own backups, full ones, and zips put there by hand
        const d = dialog(`<div class="body"><h3>Restore ${esc(partName(part))}</h3>
          <p class="muted small">Backups in <code class="mono">${esc(b.dir)}</code> that contain it, newest first. Zips you copy into that folder show up here too.</p>
          <div class="cards" style="margin:12px 0">${have.map((f, i) => `<label class="setting radio" style="min-height:48px;justify-content:flex-start;gap:12px;cursor:pointer"><input type="radio" name="rpick" value="${esc(f.name)}" ${i ? '' : 'checked'}>
            <span><b>${when(f.info.created || f.modified)}</b> · ${f.info.kind === 'full' ? 'full backup' : f.info.parts.length === 1 ? 'this app only' : esc(f.info.parts.map(partName).join(', '))} · ${bytes(f.size)}${f.info.encrypted ? ' 🔒' : ''}<br><span class="dim small mono">${esc(f.name)}</span></span></label>`).join('')}</div>
          </div><div class="foot"><button class="btn primary" id="rnext">Next</button><button class="btn" data-close>Cancel</button></div>`, { wide: true });
        $('#rnext', d.el).onclick = () => { const v = $('input[name=rpick]:checked', d.el)?.value; d.close(); if (v) restoreDialog(v, part); };
      };
    });
    $('#up').onchange = async (e) => {
      const file = e.target.files[0];
      if (!file) return;
      $('#job').innerHTML = `<div class="card"><span class="spin"></span> Uploading ${esc(file.name)} (${bytes(file.size)})…</div>`;
      try { await api('POST', '/api/backups/upload?name=' + encodeURIComponent(file.name), undefined, file); toast('Uploaded'); } catch (x) { toast(x.message, 'bad'); }
      refresh();
    };
  };
  const restoreDialog = (name, only) => {
    const f = b.backups.find((k) => k.name === name);
    const info = f.info;
    const d = dialog(`<div class="body"><h3>Restore</h3>
      <p class="muted">From <b>${when(info.created)}</b> (${bytes(f.size)}). The apps you pick are stopped, their current data is moved aside to <code class="mono">/config/.before-restore-…</code>, and the backup is put back with its owners, permissions and dates.</p>
      <div class="cards" style="margin:12px 0">${info.parts.map((p) => `<label class="setting switch" style="min-height:48px"><input type="checkbox" data-part="${esc(p)}" ${!only || only === p ? 'checked' : ''}><span>${esc(partName(p))}</span></label>`).join('')}</div>
      ${info.shares ? '<label class="switch" style="margin:10px 0"><input type="checkbox" id="rsh"><span>Also restore the shared folders (overwrites files with the same name)</span></label>' : ''}
      ${info.encrypted ? `<label class="f"><span>Backup password${b.encrypted ? ' (leave empty to use this hub\'s BACKUP_PASSWORD)' : ''}</span><input class="inp" id="rpw" type="password" autocomplete="off"></label>` : ''}
      ${info.parts.includes('notes') ? '<div class="note"><b>Notes as files</b> go back into their folder in Shelf. Notes that aren\'t in the backup stay, and one that has changed since is kept beside the restored one.</div>' : ''}
      ${info.parts.includes('hub') ? '<div class="note">Restoring <b>Hub settings</b> brings back the menu order, DialDeck and backup settings and device passwords. The sign-in password always comes from the container settings.</div>' : ''}
      </div><div class="foot"><button class="btn primary" id="rgo">Restore</button><button class="btn" data-close>Cancel</button></div>`);
    $('#rgo', d.el).onclick = async () => {
      const parts = $$('[data-part]', d.el).filter((c) => c.checked).map((c) => c.dataset.part);
      if (!parts.length) return toast('Pick at least one part', 'bad');
      try {
        b.job = (await ptWithCode(() => api('POST', '/api/restore', { name, parts, shares: !!$('#rsh', d.el)?.checked, password: $('#rpw', d.el)?.value || '' }))).job; // pctools.js
        d.close(); draw();
      } catch (e) { toast(e.message, 'bad'); }
    };
  };
  const refresh = async () => {
    const was = b.job && (!b.job.finished || String(b.job.finished).startsWith('0001'));
    b = await api('GET', '/api/backups');
    const now = b.job && (!b.job.finished || String(b.job.finished).startsWith('0001'));
    if (now) $('#job').innerHTML = jobHtml(b.job); else if (!el.contains(document.activeElement) || was) draw();
    if (was && !now && b.job?.kind === 'restore') loadMe().then(renderNav);
  };
  draw();
  every(pg, 1500, () => { if (b.job && (!b.job.finished || String(b.job.finished).startsWith('0001'))) refresh(); });
  every(pg, 20000, refresh);
}

// ---------------------------------------------------------------- Clipboard
const keepLabel = (h) => ({ 1: 'an hour', 6: '6 hours', 24: '24 hours', 72: '3 days', 168: '7 days' }[h] || '24 hours');
async function pageClipboard(el, pg) {
  let d = await api('GET', '/api/clip');
  let edit = null; // unsaved rule changes
  let es = null, live = false, typed = '';
  const timeLeft = (t) => { const m = Math.round((new Date(t) - Date.now()) / 60000); return m <= 0 ? 'expiring' : m < 60 ? `${m} min left` : `${Math.round(m / 60)} h left`; };
  const devices = () => d.devices || [];
  const draw = () => {
    const r = edit || d.rules;
    const keepFocus = document.activeElement?.id, selStart = document.activeElement?.selectionStart;
    const items = d.items || [];
    const others = devices().filter((x) => x.id !== d.you);
    el.innerHTML = `
      <div class="pb-head"><h1>Clipboard</h1><span class="pill ${live ? 'ok' : 'warn'}">${live ? 'Live' : 'Connecting…'}</span></div>
      <p class="sub">Copy on one device, paste on another. One-time codes from your phone show up on the PC with a Copy button, and the other way round. The RaidPilot app on the phone copies them there too, the moment they arrive. Text is kept only in the hub's memory, never on disk or in backups, and is dropped after ${r.keep === 10 ? '10 minutes' : r.keep === 1440 ? 'a day' : 'an hour'} (codes after 10 minutes). Images, like screenshots, are kept for ${keepLabel(r.imageKeep)}${r.imagesOff ? ' (image sync is off)' : ''}, outside backups.</p>
      ${d.rules.off ? '<div class="note" style="border-color:#fce10055">Clipboard sync is turned off below. Devices can\'t send or receive.</div>' : ''}
      <div class="clip-send card">
        <textarea class="inp" id="cbText" rows="2" placeholder="Type or paste text or an image to send to your other devices">${esc(typed)}</textarea>
        <div class="row"><span class="muted small">${others.length ? 'Goes to ' + others.map((x) => esc(x.device)).join(', ') : 'No other device is connected right now; it will be in the list for them.'}</span><div style="flex:1"></div>
          <button class="btn" id="cbPaste">Paste from this device</button>${r.imagesOff ? '' : '<label class="btn" for="cbFile">Send an image</label><input type="file" id="cbFile" accept="image/*" hidden>'}<button class="btn primary" id="cbSend">Send</button></div>
      </div>

      <h2>Recent <span class="dim small" style="font-weight:400">newest first</span>${items.length ? '<button class="btn link sm" id="cbClear" style="margin-left:auto">Clear all</button>' : ''}</h2>
      <div class="clip-list">${items.length ? items.map((it) => `
        <div class="clip-item ${it.kind}">
          <span class="ico">${icon(it.kind === 'otp' ? 'key' : it.kind === 'link' ? 'link' : it.kind === 'image' ? 'image' : 'clip', 16)}</span>
          <div class="body">${it.kind === 'image' ? `<a href="/api/clip/image/${esc(it.id)}" target="_blank" rel="noopener" class="thumb"><img src="/api/clip/image/${esc(it.id)}" alt="${esc(it.text)}" loading="lazy"></a><div class="txt small muted">${esc(it.text)} · ${bytes(it.image?.size || 0)}</div>` : it.kind === 'otp' ? `<div class="otp">${esc(it.code)}</div><div class="txt small">${esc(it.text)}</div>` : it.kind === 'link' ? `<a href="${esc(it.text)}" target="_blank" rel="noopener noreferrer" class="txt">${esc(it.text)}</a>` : `<div class="txt">${esc(it.text)}</div>`}
            <div class="meta">${esc(it.from)} · ${ago(it.at)} · ${timeLeft(it.expires)}${it.source === 'notification' ? ' · from a notification' : it.source === 'share' ? ' · shared' : ''}</div></div>
          <div class="acts"><button class="btn sm ${it.kind === 'otp' ? 'primary' : ''}" data-copy="${it.id}">Copy${it.kind === 'otp' ? ' code' : it.kind === 'image' ? ' image' : ''}</button>
          ${it.kind === 'image' ? `<a class="btn sm" href="/api/clip/image/${esc(it.id)}?download=1">Download</a>` : ''}</div>
          <button class="btn icon" data-del="${it.id}" aria-label="Delete">×</button>
        </div>`).join('') : '<p class="empty">Nothing yet. Copy something on a connected device, or send text from here.</p>'}</div>

      <h2>Devices</h2>
      <div class="cards">
        <div class="setting"><div class="txt"><b>Connected now</b><span>${devices().length ? devices().map((x) => `${esc(x.device)}${x.id === d.you ? ' (this page)' : ''}`).join(' · ') : 'None'}</span></div></div>
        <div class="setting"><div class="txt"><b>Windows</b><span>The RaidPilot app sits in the tray, sends the text and pictures you copy (PrintScreen, Snipping Tool) and puts what you copy elsewhere on this PC's clipboard. Codes are copied at once and shown in its pop-up by the tray. Click the tray icon for the history. Nothing copied from a password manager is sent.</span></div>
          ${d.windowsApp ? '<a class="btn" href="/api/clip/download/windows">Download for Windows</a>' : '<span class="muted small">Not included in this hub image</span>'}</div>
        <div class="setting"><div class="txt"><b>Phone</b><span>In the RaidPilot app: menu → Clipboard sync, then sign in with your hub user. Codes from text messages and notifications are sent at once when you allow notification access, and codes from your PC pop up with Copy code. To send something you copied, or a screenshot, use Share → RaidPilot (it can also save into a Shelf folder, send to Flowchat or add a link to DialDeck), or the Send clipboard tile in Quick Settings. With Shizuku, turn on "Send what I copy right away" there: what you copy on the phone is sent at once, with no tap (Android otherwise doesn't let apps read the clipboard in the background).</span></div></div>
        <div class="setting"><div class="txt"><b>Copy here at once</b><span>Text and codes copied on your other devices go straight on this computer's clipboard while a hub page is open and in front${Codes.appHere() ? ' (not needed on this PC: the RaidPilot app already does it, in the background too)' : ''}. Browsers only allow this while the page has the focus; otherwise they pop up with Copy as before.</span></div>
          <label class="switch"><input type="checkbox" id="cbAuto" ${Codes.auto() ? 'checked' : ''} aria-label="Copy here at once"></label></div>
        <div class="row"><b style="flex:1">Pop-ups in this browser</b><span class="muted small">At the bottom right of any hub page. Off: items only join the list here.</span>
          <button class="btn sm" id="popAllOn">Show all</button><button class="btn sm" id="popAllOff">Hide all</button></div>
        ${Codes.kinds.map(([k, t, dsc]) => `<div class="setting"><div class="txt"><b>${t}</b><span>${dsc}</span></div>
          <label class="switch"><input type="checkbox" data-pop="${k}" ${Codes.on(k) ? 'checked' : ''} aria-label="Pop up ${t.toLowerCase()}"></label></div>`).join('')}
        <div class="setting"><div class="txt"><b>Notifications for codes</b><span>When the hub is in the background, the browser's notification shows the code too${Codes.appHere() ? ' (not on this PC: the RaidPilot app already shows it)' : ''}.</span></div>
          ${!('Notification' in window) ? '<span class="muted small">This browser has no notifications</span>' : Notification.permission === 'granted' ? '<span class="pill ok">Notifications on</span>' : Notification.permission === 'denied' ? '<span class="muted small">Blocked in the browser\'s site settings</span>' : '<button class="btn" id="cbNotify">Turn on notifications</button>'}</div>
        <div class="setting"><div class="txt"><b>Signed-in apps</b><span>Each app has its own sign-in, listed and signed out under Settings.</span></div><a class="btn" href="#/settings">Open Settings</a></div>
      </div>

      <h2>Rules</h2>
      <div class="cards">
        <div class="setting"><div class="txt"><b>Clipboard sync</b><span>Off: devices can't send or receive, and the list is cleared.</span></div><label class="switch"><input type="checkbox" id="cbOn" ${r.off ? '' : 'checked'}></label></div>
        <div class="setting"><div class="txt"><b>Keep items for</b><span>One-time codes are always dropped after 10 minutes.</span></div>
          <select class="inp" id="cbKeep" style="width:160px">${[[10, '10 minutes'], [60, '1 hour'], [1440, '1 day']].map(([v, t]) => `<option value="${v}" ${r.keep === v ? 'selected' : ''}>${t}</option>`).join('')}</select></div>
        <div class="setting"><div class="txt"><b>Sync images</b><span>Screenshots and copied pictures (PrintScreen, Snipping Tool, “Copy image”). Copied files are not synced.</span></div><label class="switch"><input type="checkbox" id="cbImg" ${r.imagesOff ? '' : 'checked'}></label></div>
        <div class="setting"><div class="txt"><b>Keep images for</b><span>Then they are deleted from the hub and from every device's history. Up to 25 MB each, 1 GB in all.</span></div>
          <select class="inp" id="cbImgKeep" style="width:160px" ${r.imagesOff ? 'disabled' : ''}>${[[1, '1 hour'], [6, '6 hours'], [24, '24 hours'], [72, '3 days'], [168, '7 days']].map(([v, t]) => `<option value="${v}" ${r.imageKeep === v ? 'selected' : ''}>${t}</option>`).join('')}</select></div>
        <div class="setting"><div class="txt"><b>Spot one-time codes</b><span>A message that brings you a code, in some 30 languages, is shown as a code, with a Copy button. Amounts, phone numbers, order numbers and years are skipped.</span></div><label class="switch"><input type="checkbox" id="cbOtp" ${r.otpOff ? '' : 'checked'}></label></div>
        <div class="setting" style="align-items:flex-start"><div class="txt"><b>More code words</b><span>Extra words that mark a code message, one per line. For example your bank's wording.</span></div>
          <textarea class="inp" id="cbKw" rows="3" style="width:280px;max-width:100%;height:auto;padding:8px 11px" placeholder="kod&#10;Your bank login">${esc((r.keywords || []).join('\n'))}</textarea></div>
        <div class="setting" style="align-items:flex-start"><div class="txt"><b>Never sync</b><span>Text containing any of these is never sent, one per line. Use /…/ for a pattern, for example /\\bAE\\d{21}\\b/ for an IBAN.</span></div>
          <textarea class="inp mono" id="cbBlock" rows="3" style="width:280px;max-width:100%;height:auto;padding:8px 11px" placeholder="password&#10;/\\b\\d{16}\\b/">${esc((r.block || []).join('\n'))}</textarea></div>
      </div>
      <div style="display:flex;gap:8px;margin-top:14px;align-items:center"><button class="btn primary" id="cbSave" ${edit ? '' : 'disabled'}>Save rules</button>${edit ? '<button class="btn" id="cbUndo">Undo changes</button><span class="muted small">Not saved yet</span>' : ''}</div>`;
    if (keepFocus && $('#' + keepFocus, el)) { const f = $('#' + keepFocus, el); f.focus(); if (f.tagName === 'TEXTAREA' && selStart != null) try { f.setSelectionRange(selStart, selStart); } catch {} }

    const change = (fn, redraw = true) => { edit = JSON.parse(JSON.stringify(edit || d.rules)); fn(edit); if (redraw) draw(); else $('#cbSave', el).disabled = false; };
    $('#cbText', el).oninput = (e) => { typed = e.target.value; };
    $('#cbText', el).onkeydown = (e) => { if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) $('#cbSend', el).click(); };
    $('#cbSend', el).onclick = () => send(typed, 'typed');
    $('#cbText', el).onpaste = (e) => { // a pasted screenshot is sent as an image
      const files = [...(e.clipboardData?.items || [])].filter((x) => x.kind === 'file');
      if (files.length > 1) { e.preventDefault(); toast('Several files or pictures are copied: only one picture is sent at a time', 'bad'); return; }
      if (files[0]?.type.startsWith('image/')) { e.preventDefault(); sendImage(files[0].getAsFile(), 'copy'); }
    };
    $('#cbFile', el) && ($('#cbFile', el).onchange = (e) => { const f = e.target.files[0]; e.target.value = ''; if (f) sendImage(f, 'typed'); });
    $('#cbPaste', el).onclick = async () => {
      try {
        if (navigator.clipboard.read && !r.imagesOff) {
          const cis = await navigator.clipboard.read();
          if (cis.length > 1) { toast('Several items are copied: only one picture is sent at a time', 'bad'); return; }
          const t = cis[0]?.types.find((x) => x.startsWith('image/'));
          if (t) { sendImage(await cis[0].getType(t), 'copy'); return; }
        }
        const t = await navigator.clipboard.readText(); if (!t) { toast('The clipboard is empty'); return; } send(t, 'copy');
      } catch { toast('The browser did not allow reading the clipboard. Paste into the box instead.', 'bad'); }
    };
    $$('[data-copy]', el).forEach((b) => { b.onclick = async () => {
      const it = (d.items || []).find((x) => x.id === b.dataset.copy); if (!it) return;
      try {
        if (it.kind === 'image') { await copyImage(it); toast('Image copied'); return; }
        await navigator.clipboard.writeText(it.kind === 'otp' ? it.code : it.text); toast(it.kind === 'otp' ? 'Code copied' : 'Copied');
      } catch { toast('The browser did not allow copying' + (it.kind === 'image' ? '. Use Download instead.' : ''), 'bad'); }
    }; });
    $$('[data-del]', el).forEach((b) => { b.onclick = async () => { try { await api('DELETE', '/api/clip/' + b.dataset.del); d.items = d.items.filter((x) => x.id !== b.dataset.del); draw(); } catch (e) { toast(e.message, 'bad'); } }; });
    $('#cbClear', el) && ($('#cbClear', el).onclick = async () => { if (await confirmBox('Clear the clipboard list?', 'Removes every item from the hub, for all devices.', 'Clear')) { await api('DELETE', '/api/clip'); d.items = []; draw(); } });
    $('#cbNotify', el) && ($('#cbNotify', el).onclick = async () => { await Codes.allow(); draw(); });
    $$('[data-pop]', el).forEach((b) => { b.onchange = () => Codes.set(b.dataset.pop, b.checked); });
    $('#cbAuto', el).onchange = (e) => { Codes.setAuto(e.target.checked); if (e.target.checked) navigator.clipboard?.writeText('').catch(() => {}); };
    $('#popAllOn', el).onclick = () => { Codes.kinds.forEach(([k]) => Codes.set(k, true)); draw(); };
    $('#popAllOff', el).onclick = () => { Codes.kinds.forEach(([k]) => Codes.set(k, false)); draw(); };
    $('#cbOn', el).onchange = (e) => change((s) => { s.off = !e.target.checked; });
    $('#cbOtp', el).onchange = (e) => change((s) => { s.otpOff = !e.target.checked; });
    $('#cbKeep', el).onchange = (e) => change((s) => { s.keep = +e.target.value; });
    $('#cbImg', el).onchange = (e) => change((s) => { s.imagesOff = !e.target.checked; });
    $('#cbImgKeep', el).onchange = (e) => change((s) => { s.imageKeep = +e.target.value; });
    $('#cbKw', el).oninput = (e) => change((s) => { s.keywords = e.target.value.split('\n'); }, false);
    $('#cbBlock', el).oninput = (e) => change((s) => { s.block = e.target.value.split('\n'); }, false);
    $('#cbUndo', el) && ($('#cbUndo', el).onclick = () => { edit = null; draw(); });
    $('#cbSave', el).onclick = async () => {
      try { const out = await api('PUT', '/api/clip/settings', edit || d.rules); Object.assign(d, out); edit = null; toast('Saved'); connect(); draw(); } catch (e) { toast(e.message, 'bad'); }
    };
  };

  async function send(text, source) {
    if (!text.trim()) return;
    try {
      const out = await api('POST', '/api/clip', { text, source });
      if (out.skipped && out.skipped !== 'already sent') { toast('Not sent: ' + out.skipped, 'bad'); return; }
      if (source === 'typed') typed = '';
      if (out.item && !(d.items || []).some((x) => x.id === out.item.id)) d.items = [out.item, ...(d.items || [])];
      toast(out.item?.kind === 'otp' ? 'Code sent' : 'Sent'); draw();
    } catch (e) { toast(e.message, 'bad'); }
  }

  async function sendImage(blob, source) {
    if (!blob) return;
    if (blob.size > (d.maxImage || 25 << 20)) { toast('The image is too big (over 25 MB)', 'bad'); return; }
    try {
      const out = await api('POST', '/api/clip/image?source=' + source, undefined, blob);
      if (out.skipped && out.skipped !== 'already sent') { toast('Not sent: ' + out.skipped, 'bad'); return; }
      if (out.item && !(d.items || []).some((x) => x.id === out.item.id)) d.items = [out.item, ...(d.items || [])];
      toast('Image sent'); draw();
    } catch (e) { toast(e.message, 'bad'); }
  }

  // Browsers put only PNG on the clipboard: other types are redrawn as PNG first.
  async function copyImage(it) {
    const png = (async () => {
      const b = await (await fetch('/api/clip/image/' + it.id, { credentials: 'same-origin' })).blob();
      if (b.type === 'image/png') return b;
      const bmp = await createImageBitmap(b); const c = document.createElement('canvas'); c.width = bmp.width; c.height = bmp.height;
      c.getContext('2d').drawImage(bmp, 0, 0);
      return new Promise((res) => c.toBlob(res, 'image/png'));
    })();
    await navigator.clipboard.write([new ClipboardItem({ 'image/png': png })]); // a promise keeps Safari's user-gesture rule happy
  }

  function connect() {
    es?.close();
    if (d.rules.off) { live = false; return; }
    es = new EventSource('/api/clip/stream');
    es.addEventListener('hello', (e) => { Object.assign(d, JSON.parse(e.data)); live = true; draw(); });
    es.addEventListener('clip', (e) => {
      const it = JSON.parse(e.data);
      if (!(d.items || []).some((x) => x.id === it.id)) d.items = [it, ...(d.items || [])];
      // Only codes pop up (Codes, on every page); text and pictures just join this list.
      draw();
    });
    es.addEventListener('delete', (e) => { const { id } = JSON.parse(e.data); d.items = id ? d.items.filter((x) => x.id !== id) : []; draw(); });
    es.addEventListener('devices', (e) => { d.devices = JSON.parse(e.data); draw(); });
    es.addEventListener('rules', (e) => { d.rules = JSON.parse(e.data); draw(); });
    es.onerror = () => { if (live) { live = false; draw(); } };
  }
  pg.onLeave = () => { es?.close(); if (edit) toast('Clipboard rules: changes not saved', 'bad'); };
  draw();
  connect();
  every(pg, 30000, () => { if (!el.contains(document.activeElement) || !document.activeElement.matches('input,textarea,select')) draw(); }); // keeps "x min ago" fresh
}

// ---------------------------------------------------------------- Public status page
const PUB_ICON = { server: 'raidpilot', storage: 'backup', parity: 'shield', happening: 'syncking', load: 'flowchat', disks: 'dialdeck', power: 'app', services: 'arrdeck', vms: 'app', network: 'globe', media: 'arrdeck' };
const PUB_SIZE = { s: 'Small: a third of the width', m: 'Medium: half the width', l: 'Large: two thirds of the width' };

async function pagePublic(el, pg) {
  let d = await api('GET', '/api/public');
  let edit = null; // unsaved changes
  let drag = null;
  const cur = () => edit || d.settings;
  const change = (fn, redraw = true) => { edit = JSON.parse(JSON.stringify(cur())); fn(edit); if (redraw) draw(); else { const b = $('#pbSave', el); if (b) b.disabled = false; } };
  const name = (id) => d.catalog.find((c) => c.id === id)?.name || id;
  const draw = () => {
    const st = cur();
    const base = d.publicUrl || location.origin;
    const addr = base + '/status';
    const keepFocus = document.activeElement?.id;
    el.innerHTML = `
      <div class="pb-head"><h1>Public page</h1><span class="pill ${d.settings.enabled ? 'ok' : ''}">${d.settings.enabled ? 'On' : 'Off'}</span><div style="flex:1"></div>
        <a class="btn" href="/status${d.settings.enabled ? '' : '?preview=1'}" target="_blank" rel="noopener">${d.settings.enabled ? 'Open the page ↗' : 'Preview ↗'}</a></div>
      <p class="sub">A read-only page anyone on the internet can open, without signing in. It shows only the widgets below, and it can't change anything. Sign-in and the apps stay private.</p>
      ${d.unraid ? '' : '<div class="note" style="border-color:#fce10055">The hub has no Unraid address yet, so the page has nothing to show. Set UNRAID_URL and UNRAID_API_KEY in the container settings (the same ones Dashboard uses).</div>'}
      <div class="cards">
        <div class="setting"><div class="txt"><b>Public status page</b><span>Off: the address answers “Not found”.</span></div><label class="switch"><input type="checkbox" id="pbOn" ${st.enabled ? 'checked' : ''}></label></div>
        <div class="setting"><div class="txt"><b>Address</b><span>The country firewall applies here too.${d.publicUrl ? '' : ' Set HUB_PUBLIC_URL in the container settings to show the internet address here.'}</span></div>
          <code class="mono" style="color:var(--text)">${esc(addr)}</code><button class="btn sm" id="pbCopy">Copy</button></div>
        <div class="setting"><div class="txt"><b>Its own domain</b><span>Optional. Point a domain such as status.example.com at the hub (in your reverse proxy or Cloudflare) and enter it here: that domain then shows only this page, never the sign-in or the apps.</span></div>
          <input class="inp" id="pbHost" data-ah="statusName" style="width:280px;max-width:100%" placeholder="status.example.com" value="${esc(st.host || '')}"></div>
        <div class="setting" style="align-items:flex-start"><div class="txt"><b>Title and message</b><span>The message shows at the top, for example planned maintenance. Leave it empty to hide it.</span></div>
          <div style="width:420px;max-width:100%;display:flex;flex-direction:column;gap:8px"><input class="inp" id="pbTitle" maxlength="80" placeholder="Title (empty: the server's name)" value="${esc(st.title || '')}"><textarea class="inp" id="pbMsg" rows="2" maxlength="400" style="height:auto;padding:8px 11px" placeholder="Message (optional)">${esc(st.message || '')}</textarea></div></div>
      </div>

      <h2>Widgets <span class="dim small" style="font-weight:400">drag to reorder · the size sets the width on wide screens</span></h2>
      <div class="cards pb-list" id="pbList">${st.widgets.map((w, i) => {
        const c = d.catalog.find((x) => x.id === w.id) || { opts: [] };
        const opts = (c.opts || []).map((o) => `<label><input type="checkbox" data-opt="${o.key}" ${w.opts?.[o.key] ? 'checked' : ''}> ${esc(o.label)}</label>`).join('');
        const svc = w.id === 'services' ? `<label><input type="radio" name="pbsv" value="count" ${st.servicesMode !== 'names' ? 'checked' : ''}> Count only</label><label><input type="radio" name="pbsv" value="names" ${st.servicesMode === 'names' ? 'checked' : ''}> These names:</label>
          <span class="small" style="color:var(--text)">${st.services?.length ? esc(st.services.join(', ')) : '<span class="dim">none chosen</span>'}</span><button class="btn link sm" id="pbChoose">Choose…</button>` : '';
        return `<div class="setting ${w.on ? '' : 'off'}" data-i="${i}" draggable="true">
          <span class="grip" title="Drag to move">${icon('grip', 16)}</span><span class="ico">${icon(PUB_ICON[w.id], 16)}</span>
          <div class="txt"><b>${esc(c.name)}</b><span>${esc(c.desc)}</span></div>
          <span class="pb-move"><button class="btn icon" data-mv="-1" ${i === 0 ? 'disabled' : ''} aria-label="Move ${esc(c.name)} up">${icon('up', 16)}</button><button class="btn icon" data-mv="1" ${i === st.widgets.length - 1 ? 'disabled' : ''} aria-label="Move ${esc(c.name)} down">${icon('down', 16)}</button></span>
          <span class="sz" role="group" aria-label="Size of ${esc(c.name)}">${['s', 'm', 'l'].map((z) => `<button class="${w.size === z ? 'on' : ''}" data-sz="${z}" title="${PUB_SIZE[z]}">${z.toUpperCase()}</button>`).join('')}</span>
          <label class="switch"><input type="checkbox" data-on ${w.on ? 'checked' : ''} aria-label="Show ${esc(c.name)}"></label>
          ${opts || svc ? `<div class="opts">${opts}${svc}</div>` : ''}</div>`;
      }).join('')}</div>
      <div style="display:flex;gap:8px;margin-top:14px;align-items:center"><button class="btn primary" id="pbSave" ${edit ? '' : 'disabled'}>Save</button>
        <a class="btn" href="/status?preview=1" target="_blank" rel="noopener">Preview</a>${edit ? '<button class="btn" id="pbUndo">Undo changes</button><span class="muted small">Not saved yet. Preview shows the saved settings.</span>' : '<span class="muted small">More widgets can be added later.</span>'}</div>

      <h2>Updates</h2>
      <div class="cards">
        <div class="setting"><div class="txt"><b>Refresh every</b><span>How often the page updates in visitors' browsers. The hub reads the server once for everyone.</span></div>
          <select class="inp" id="pbRefresh" style="width:160px">${[[10, '10 seconds'], [30, '30 seconds'], [60, '1 minute'], [300, '5 minutes']].map(([v, t]) => `<option value="${v}" ${st.refresh === v ? 'selected' : ''}>${t}</option>`).join('')}</select></div>
        <div class="setting"><div class="txt"><b>Record the load every</b><span>Processor and memory use, recorded the whole time the hub runs, whether this page is on or off. Kept for 30 days, then the oldest points are dropped. The page's chart shows the last 24 hours.</span></div>
          <select class="inp" id="pbHist" style="width:160px">${[[15, '15 seconds'], [30, '30 seconds'], [60, '1 minute'], [300, '5 minutes']].map(([v, t]) => `<option value="${v}" ${st.historyEvery === v ? 'selected' : ''}>${t}</option>`).join('')}</select></div>
        <div class="setting"><div class="txt"><b>When the server is unreachable</b><span>If the hub can't read Unraid, the page says so instead of showing old numbers.</span></div><span class="pill">Always on</span></div>
      </div>`;
    if (keepFocus && $('#' + keepFocus, el)) { const f = $('#' + keepFocus, el); f.focus(); if (/^(text|search|url)$/.test(f.type) || f.tagName === 'TEXTAREA') try { f.setSelectionRange(f.value.length, f.value.length); } catch {} }

    $('#pbOn', el).onchange = (e) => change((s) => { s.enabled = e.target.checked; });
    $('#pbCopy', el).onclick = async () => { try { await navigator.clipboard.writeText(addr); toast('Copied'); } catch { toast(addr); } };
    $('#pbHost', el).oninput = (e) => change((s) => { s.host = e.target.value.trim(); }, false);
    $('#pbTitle', el).oninput = (e) => change((s) => { s.title = e.target.value; }, false);
    $('#pbMsg', el).oninput = (e) => change((s) => { s.message = e.target.value; }, false);
    $('#pbRefresh', el).onchange = (e) => change((s) => { s.refresh = +e.target.value; });
    $('#pbHist', el).onchange = (e) => change((s) => { s.historyEvery = +e.target.value; });
    const move = (from, to) => change((s) => { const [w] = s.widgets.splice(from, 1); s.widgets.splice(to, 0, w); });
    $$('#pbList .setting', el).forEach((row) => {
      const i = +row.dataset.i;
      $('[data-on]', row).onchange = (e) => change((s) => { s.widgets[i].on = e.target.checked; });
      $$('[data-sz]', row).forEach((b) => { b.onclick = () => change((s) => { s.widgets[i].size = b.dataset.sz; }); });
      $$('[data-opt]', row).forEach((b) => { b.onchange = () => change((s) => { s.widgets[i].opts = { ...s.widgets[i].opts, [b.dataset.opt]: b.checked }; }); });
      $$('[data-mv]', row).forEach((b) => { b.onclick = () => move(i, i + +b.dataset.mv); });
      row.ondragstart = (e) => { if (e.target.closest('input,button,select,textarea')) { e.preventDefault(); return; } drag = i; row.classList.add('dragging'); e.dataTransfer.effectAllowed = 'move'; };
      row.ondragend = () => { row.classList.remove('dragging'); drag = null; };
      row.ondragover = (e) => { if (drag !== null) { e.preventDefault(); row.classList.add('over'); } };
      row.ondragleave = () => row.classList.remove('over');
      row.ondrop = (e) => { e.preventDefault(); if (drag !== null && drag !== i) move(drag, i); };
    });
    $$('input[name=pbsv]', el).forEach((r) => { r.onchange = () => change((s) => { s.servicesMode = r.value; }); });
    $('#pbChoose', el) && ($('#pbChoose', el).onclick = chooseServices);
    $('#pbUndo', el) && ($('#pbUndo', el).onclick = () => { edit = null; draw(); });
    $('#pbSave', el).onclick = async () => {
      try { d = await api('PUT', '/api/public', cur()); edit = null; toast('Saved'); draw(); } catch (e) { toast(e.message, 'bad'); }
    };
  };

  async function chooseServices() {
    const dl = dialog(`<div class="body"><h3>Services on the page</h3><p class="muted">Choose the containers the page names, in this order. Others are counted as “more”.</p><div id="pbSvc"><span class="spin"></span> Reading the containers…</div></div>
      <div class="foot"><button class="btn primary" data-ok>Use these</button><button class="btn" data-close>Cancel</button></div>`);
    let names = [];
    try { names = (await api('GET', '/api/public/containers')).names || []; } catch (e) { $('#pbSvc', dl.el).innerHTML = `<div class="err">${esc(e.message)}</div>`; }
    const chosen = [...(cur().services || [])];
    for (const n of chosen) if (!names.includes(n)) names.push(n);
    if (names.length) {
      $('#pbSvc', dl.el).innerHTML = `<div class="pb-svc">${names.map((n) => `<label><input type="checkbox" value="${esc(n)}" ${chosen.includes(n) ? 'checked' : ''}> ${esc(n)}</label>`).join('')}</div>`;
    }
    $('[data-ok]', dl.el).onclick = () => {
      const picked = $$('#pbSvc input:checked', dl.el).map((i) => i.value);
      const order = [...chosen.filter((n) => picked.includes(n)), ...picked.filter((n) => !chosen.includes(n))];
      dl.close();
      change((s) => { s.services = order; s.servicesMode = 'names'; });
    };
  }
  draw();
  pg.onLeave = () => { if (edit) toast('Public page: changes not saved', 'bad'); };
}

// ---------------------------------------------------------------- Firewall
const COUNTRY_CODES = 'AD AE AF AG AI AL AM AO AQ AR AS AT AU AW AX AZ BA BB BD BE BF BG BH BI BJ BL BM BN BO BQ BR BS BT BV BW BY BZ CA CC CD CF CG CH CI CK CL CM CN CO CR CU CV CW CX CY CZ DE DJ DK DM DO DZ EC EE EG EH ER ES ET FI FJ FK FM FO FR GA GB GD GE GF GG GH GI GL GM GN GP GQ GR GS GT GU GW GY HK HM HN HR HT HU ID IE IL IM IN IO IQ IR IS IT JE JM JO JP KE KG KH KI KM KN KP KR KW KY KZ LA LB LC LI LK LR LS LT LU LV LY MA MC MD ME MF MG MH MK ML MM MN MO MP MQ MR MS MT MU MV MW MX MY MZ NA NC NE NF NG NI NL NO NP NR NU NZ OM PA PE PF PG PH PK PL PM PN PR PS PT PW PY QA RE RO RS RU RW SA SB SC SD SE SG SH SI SJ SK SL SM SN SO SR SS ST SV SX SY SZ TC TD TF TG TH TJ TK TL TM TN TO TR TT TV TW TZ UA UG UM US UY UZ VA VC VE VG VI VN VU WF WS XK YE YT ZA ZM ZW T1'.split(' ');
// The browser throws on anything that isn't a region code (an empty one, GeoIP's A1/A2/O1, …):
// those show as they are, and one odd address never stops the page from loading.
const countryName = (() => {
  let dn; try { dn = new Intl.DisplayNames(['en'], { type: 'region' }); } catch {}
  const special = { T1: 'Tor network (Cloudflare only)', XK: 'Kosovo', A1: 'Anonymous proxy', A2: 'Satellite provider', O1: 'Other', XX: 'Unknown', ZZ: 'Unknown' };
  return (c) => { if (!c) return 'Unknown'; if (special[c]) return special[c]; try { return (dn && dn.of(c)) || c; } catch { return c; } };
})();
const flag = (c) => (/^[A-Z]{2}$/.test(c || '') && c !== 'T1' ? String.fromCodePoint(...[...c].map((x) => 0x1f1a5 + x.charCodeAt(0))) : '🌐');

async function pageFirewall(el, pg) {
  let d = await api('GET', '/api/firewall');
  let edit = null; // unsaved changes
  const draw = () => {
    const st = edit || d.settings;
    const you = d.you, db = d.db, eg = d.edge;
    const dirty = !!edit;
    const youTxt = you.via === 'local' ? `your local network (${esc(you.ip)}), which is always allowed`
      : `${flag(you.country)} ${esc(countryName(you.country) || 'unknown country')} · ${esc(you.ip)} · found ${you.via === 'cloudflare' ? 'by Cloudflare' : you.via === 'database' ? 'in the country database' : '— not found'}`;
    const counts = Object.entries(d.blocked || {}).sort((a, b) => b[1] - a[1]);
    el.innerHTML = `
      <h1>Firewall</h1><p class="sub">Block visitors from some countries, or let in only the countries you choose. Covers everything the hub serves: sign-in, apps and the public page.</p>
      ${d.disabled ? '<div class="note" style="border-color:#fce10055">The firewall is turned off in the container settings (FIREWALL=off). Settings here are kept but not used.</div>' : ''}
      <div class="cards">
        <div class="setting"><div class="txt"><b>Mode</b><span>Your local network and VPN (Tailscale) are always let in, so you can always fix a rule from home.</span></div>
          <div style="display:flex;gap:18px;flex-wrap:wrap">${[['off', 'Off'], ['block', 'Block these countries'], ['allow', 'Allow only these countries']].map(([v, t]) => `<label class="radio"><input type="radio" name="fwmode" value="${v}" ${st.mode === v ? 'checked' : ''}> ${t}</label>`).join('')}</div></div>
        <div class="setting ${st.mode === 'off' ? 'fw-off' : ''}" style="align-items:flex-start"><div class="txt"><b>${st.mode === 'allow' ? 'Allowed countries' : 'Blocked countries'}</b><span>${st.mode === 'allow' ? 'Everyone else gets “Not available”, including visitors whose country is unknown.' : 'Visitors from these countries get “Not available”.'}</span>
            <div class="chips">${(st.countries || []).map((c) => `<span class="chip">${flag(c)} ${esc(countryName(c))} <button class="x" data-rm="${c}" aria-label="Remove ${esc(countryName(c))}">×</button></span>`).join('') || '<span class="dim small">None yet</span>'}</div></div>
          <div style="width:280px;max-width:100%"><input class="inp" id="fwAdd" list="fwList" placeholder="Add a country…" autocomplete="off"><datalist id="fwList">${COUNTRY_CODES.filter((c) => !(st.countries || []).includes(c)).map((c) => `<option value="${esc(countryName(c))} (${c})">`).join('')}</datalist></div></div>
        <div class="setting" style="align-items:flex-start"><div class="txt"><b>Always allowed</b><span>Addresses or ranges let in whatever their country, one per line. For example your office, or a friend abroad.</span></div>
          <textarea class="inp mono" id="fwIps" rows="3" style="width:280px;max-width:100%;height:auto;padding:8px 11px" placeholder="203.0.113.7&#10;198.51.100.0/24">${esc((st.allowIps || []).join('\n'))}</textarea></div>
        <div class="setting"><div class="txt"><b>Also block at Cloudflare</b><span>${d.cloudflareToken
          ? `Keeps the same rule as one custom WAF rule for ${d.publicHost ? '<b>' + esc(d.publicHost) + '</b>' : 'the hub’s address'} at Cloudflare, so blocked visitors never reach your server. Your other Cloudflare rules are not touched.`
          : 'If your domain is on Cloudflare, add an API token (CLOUDFLARE_API_TOKEN, with Zone WAF Edit and Zone Read) in the container settings, and the rule is also kept at Cloudflare, so blocked visitors never reach your server.'}
          ${d.cloudflareToken && eg.state !== 'off' ? `<br><span class="pill ${eg.state === 'ok' ? 'ok' : eg.state === 'error' ? 'bad' : 'warn'}">${eg.state === 'ok' ? 'In place' : eg.state === 'error' ? 'Problem' : 'Updating'}</span> ${esc(eg.info || '')}` : ''}</span></div>
          <label class="switch"><input type="checkbox" id="fwCf" ${st.cloudflare ? 'checked' : ''} ${d.cloudflareToken ? '' : 'disabled'}></label></div>
      </div>
      <div style="display:flex;gap:8px;margin:14px 0 0;align-items:center"><button class="btn primary" id="fwSave" ${dirty ? '' : 'disabled'}>Save</button>${dirty ? '<button class="btn" id="fwUndo">Undo changes</button><span class="muted small">Not saved yet</span>' : ''}</div>

      <h2>You</h2>
      <div class="setting"><div class="txt"><b>${you.allowed ? 'You are let in' : 'You would be blocked'}</b><span>You are visiting from ${youTxt}.</span></div><span class="pill ${you.allowed ? 'ok' : 'bad'}">${you.allowed ? 'Allowed' : 'Blocked'}</span></div>

      <h2>Country lookup</h2>
      <div class="cards">
        <div class="setting"><div class="txt"><b>Country database</b><span>${db.ranges ? `${db.ranges.toLocaleString()} address ranges${db.month ? ' · ' + esc(db.month) : ''} · updated ${ago(db.updated)}. Updated by itself every month while the firewall is on.` : 'Not downloaded yet. It is downloaded when you turn the firewall on (about 5 MB, once a month).'}
          ${db.error ? `<br><span style="color:var(--bad)">Last update failed: ${esc(db.error)}</span>` : ''}<br><a href="https://db-ip.com" target="_blank" rel="noopener">IP Geolocation by DB-IP</a> (free, CC BY 4.0). Visitors that come through Cloudflare use Cloudflare's own country instead.</span></div>
          <button class="btn sm" id="fwUpd">Update now</button></div>
      </div>

      <h2>Recent visitors <span class="dim small" style="font-weight:400">from the internet, while the firewall is on</span></h2>
      ${counts.length ? `<div class="chips" style="margin:0 0 10px">${counts.map(([c, n]) => `<span class="chip bad">${flag(c)} ${esc(c ? countryName(c) : 'Unknown')} · ${n} blocked</span>`).join('')}</div>` : ''}
      <div class="card" style="padding:4px 8px">${d.visitors?.length ? `<table class="t"><tr><th>Address</th><th>Country</th><th>Requests</th><th>Last</th><th>Last page</th><th></th></tr>
        ${d.visitors.map((v) => `<tr><td class="mono small">${esc(v.ip)}</td><td>${flag(v.country)} ${esc(v.country ? countryName(v.country) : 'Unknown')}${v.via === 'cloudflare' ? ' <span class="dim small">via Cloudflare</span>' : ''}</td><td>${v.hits}</td><td>${ago(v.last)}</td><td class="mono small dim" style="max-width:220px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap">${esc(v.path)}</td><td style="text-align:right"><span class="pill ${v.allowed ? 'ok' : 'bad'}">${v.allowed ? 'Let in' : 'Blocked'}</span></td></tr>`).join('')}</table>`
        : `<p class="empty">${d.settings.mode === 'off' ? 'Turn the firewall on to see who visits from the internet.' : 'No visitors from the internet yet.'}</p>`}</div>
      <p class="muted small">Only what goes through the hub's web port is covered. FastDAV (port 8443), Syncking's sync port and the Syncking server's port are reached directly; block those at your router or with the Cloudflare rule if they go through Cloudflare.</p>`;

    const change = (fn) => { edit = JSON.parse(JSON.stringify(edit || d.settings)); fn(edit); draw(); };
    $$('input[name=fwmode]', el).forEach((r) => { r.onchange = () => change((s) => { s.mode = r.value; }); });
    $$('[data-rm]', el).forEach((b) => { b.onclick = () => change((s) => { s.countries = s.countries.filter((c) => c !== b.dataset.rm); }); });
    const add = $('#fwAdd', el);
    add.onchange = () => {
      const v = add.value.trim(); const m = v.match(/\(([A-Z0-9]{2})\)\s*$/);
      const code = m ? m[1] : COUNTRY_CODES.find((c) => c === v.toUpperCase() || countryName(c).toLowerCase() === v.toLowerCase());
      if (!code) { toast('Pick a country from the list', 'bad'); return; }
      change((s) => { s.countries = [...new Set([...(s.countries || []), code])]; });
      setTimeout(() => $('#fwAdd', el)?.focus(), 0);
    };
    $('#fwIps', el).oninput = (e) => { edit = JSON.parse(JSON.stringify(edit || d.settings)); edit.allowIps = e.target.value.split(/[\s,]+/).filter(Boolean); $('#fwSave', el).disabled = false; };
    $('#fwCf', el).onchange = (e) => change((s) => { s.cloudflare = e.target.checked; });
    $('#fwUndo', el) && ($('#fwUndo', el).onclick = () => { edit = null; draw(); });
    $('#fwSave', el).onclick = async () => {
      const s = edit || d.settings;
      if (s.mode === 'allow' && !(s.countries || []).length) { toast('Choose at least one country to allow', 'bad'); return; }
      try { d = await api('PUT', '/api/firewall', s); edit = null; toast('Saved'); draw(); } catch (e) { toast(e.message, 'bad'); }
    };
    $('#fwUpd', el).onclick = async (e) => {
      e.target.disabled = true; e.target.innerHTML = '<span class="spin"></span> Downloading';
      try { d = await api('POST', '/api/firewall/update'); toast('Country database updated'); } catch (er) { toast(er.message, 'bad'); }
      draw();
    };
  };
  draw();
  every(pg, 15000, async () => { if (edit || $('.backdrop') || el.contains(document.activeElement) && document.activeElement.matches('input,textarea')) return; try { d = await api('GET', '/api/firewall'); draw(); } catch {} });
}

// ---------------------------------------------------------------- Settings
const MAIL_APPS = ['fastmail', 'thunderbird']; // Mail is one of these, or not in the hub at all
async function pageSettings(el, pg) {
  let dl = null; // installers for your devices: asked once, GitHub is checked at most hourly
  api('GET', '/api/downloads').then((x) => { dl = x; if (!$('.backdrop')) draw(); }).catch(() => {});
  let uk = null; // the Unraid keys' rights (unraid.js): asked once, Unraid takes a moment
  api('GET', '/api/unraid/keys').then((x) => { uk = x; if (!$('.backdrop')) draw(); }).catch(() => {});
  const getApp = (id, label) => {
    const x = dl?.[id];
    if (dl && !x?.version) return `<span class="dim small" title="${esc(x?.error || '')}">${esc(label)}: not available</span>`;
    return `<a class="btn sm" href="/api/downloads/${id}" download title="Install it on a phone: open this page there and tap it">${esc(label)}${x?.version ? ' ' + esc(x.version) : ''}</a>`;
  };
  const draw = async () => {
    const [me, ss, lg, updates] = await Promise.all([loadMe(), api('GET', '/api/sessions'), api('GET', '/api/login/settings').catch(() => null),
      api('GET', '/api/unraid/hub-updates').catch(() => null)]);
    const open = $$('details[open]', el).map((x) => x.querySelector('summary').textContent); // a redraw keeps them open
    el.innerHTML = `
      <h1>Settings</h1><p class="sub">Signed in as <b>${esc(me.user)}</b> · RaidPilot ${esc(me.version)}. Usernames, passwords and ports are set in the Unraid container settings (Docker tab → Edit).</p>
      <section data-modes></section>
      <h2>Admin</h2><div class="card"><div class="setting"><div class="txt"><b>Migration</b><span>Nextcloud → RaidPilot, private synthetic preview and conflict review. Live migration is disabled.</span></div><a class="btn sm" href="#/settings/migration">Open Migration</a></div></div>
      <h2>Services</h2><p class="sub">Preset-managed switches are marked. Other services require individual changes. Switch off what you don't use, to save memory and CPU. It stops at once and leaves the menu; its data stays and is still backed up. New to one of them? The <a href="#/guides">setup guides</a> go through each one step by step.</p>
      <div class="cards svc-grid">${(me.services || []).map((v) => `
        <div class="setting"><span style="color:var(--muted)">${icon(MAIL_APPS.includes(v.id) ? 'mail' : v.id === 'assistant' ? 'ai' : v.id, 22)}</span><div class="txt"><b>${esc(v.name)}</b>${me.menuMode?.managed?.includes(v.id) ? '<span class="pill">Preset</span>' : ''}${v.locked ? `<span>Off in the container settings (${esc(v.env || 'ENABLE_' + v.id.toUpperCase())}=false)</span>` : v.note ? `<span>${esc(v.note)}</span>` : ''}</div>${['syncserver', 'calendars'].includes(v.id) && !v.locked ? `<a class="btn sm" href="#/settings/${v.id}">Set up</a>`  + (v.id === 'calendars' && v.on ? ' <a class="btn sm" href="#/calendars">Open</a>' : '') : v.id === 'vaultwarden' && v.on ? '<a class="btn sm" href="#/vaultwarden/settings">Set up</a>' : v.id === 'offsite' && v.on ? '<a class="btn sm" href="#/backup">Open</a>' : v.id === 'drop' && v.on ? '<a class="btn sm" href="#/drop">Open</a>' : v.id === 'apkclean' && v.on ? '<a class="btn sm" href="#/apkclean">Open</a>' : ''}
          <label class="switch"><input type="checkbox" data-svc="${esc(v.id)}" ${v.on ? 'checked' : ''} ${v.locked ? 'disabled' : ''} aria-label="${esc(v.name)} on"></label></div>`).join('')}</div>
      ${me.checkup ? ckRow(me.checkup) : ''}
      <h2>Apps</h2>
      <div class="cards">${me.apps.map((a) => `
        <div class="setting"><span style="color:var(--muted)">${icon(a.id, 22)}</span><div class="txt"><b>${esc(a.name)}${a.version ? ` <span class="dim small">${esc(a.version)}</span>` : ''}</b><span>${esc(a.desc || '')}${a.external?.length ? ' · ' + a.external.map(esc).join(', ') : ''}</span></div>
          ${a.enabled ? `<span class="pill ${a.state === 'running' ? 'ok' : a.state === 'starting' ? 'warn' : 'bad'}">${esc(a.state)}</span><span class="dim small">${a.restarts ? a.restarts + ' restarts · ' : ''}since ${ago(a.since)}</span>
          ${a.id === 'shelf' ? getApp('shelf-android', 'Android app') : a.id === 'dialdeck' ? getApp('dialdeck-android', 'Android app') : ''}
          <button class="btn sm" data-logs="${a.id}">Logs</button><button class="btn sm" data-restart="${a.id}">Restart</button>` : `<span class="pill">Off</span><span class="dim small">${a.locked ? 'ENABLE_' + esc(a.id.toUpperCase()) + '=false' : 'Switched off above'}</span>`}</div>`).join('')}
        <div class="setting"><span style="color:var(--muted)">${icon('clip', 22)}</span><div class="txt"><b>RaidPilot for Windows</b><span>The tray app: clipboard sync, one-time codes from your phone and sign-in requests, in a pop-up by the tray.</span></div>
          ${dl && !dl.windows?.available ? '<span class="dim small">Not included in this hub image</span>' : '<a class="btn sm" href="/api/downloads/windows" download>Download for Windows</a>'}</div>
        <div class="setting"><span style="color:var(--muted)">${icon('ai', 22)}</span><div class="txt"><b>Assistant</b><span>A chat that runs a small AI model on this server to check and manage the hub and Unraid. It shows in the menu while it's on.</span></div>
          <span class="pill ${me.assistant?.on ? 'ok' : ''}">${me.assistant?.on ? 'On' : 'Off'}</span><a class="btn sm" href="#/settings/assistant">Assistant settings</a></div>
        ${me.dialdeck.enabled ? `<div class="setting"><span style="color:var(--muted)">${icon('dialdeck', 22)}</span><div class="txt"><b>DialDeck</b><span>Speed-dial sync, and background screenshots for it</span></div>${getApp('dialdeck-android', 'Android app')}<button class="btn sm" data-logs="dialdeck">Logs</button><button class="btn sm" data-restart="dialdeck">Restart</button></div>` : ''}
      </div>
      ${updates?.build ? `<h2>Docker updates</h2>
      <div class="card"><div class="setting"><div class="txt"><b>Update RaidPilot automatically</b>
        <span>Build ${esc(updates.build)} · Check GitHub every 3 minutes after a push to main. Once the build passes, Unraid updates only S71-Hub. RaidPilot briefly disconnects during the restart.</span>
        ${updates.on && updates.target > updates.build ? `<span>Build ${esc(updates.target)} requested. ${updates.attempts >= 3 ? 'Retries paused for this build. Check Logs and the Unraid template.' : 'If the update fails, the hub will retry after 30 minutes.'}</span>` : ''}
        </div><label class="switch"><input id="hubUpdates" type="checkbox" aria-label="Update RaidPilot automatically" ${updates.on ? 'checked' : ''}></label></div></div>` : ''}
      <h2>Versions</h2>
      <div class="card" style="padding:4px 8px"><table class="t"><tr><th>Part</th><th>Version</th><th></th></tr>
        ${me.apps.map((a) => `<tr><td>${esc(a.name)}</td><td class="mono">${esc(a.version || '–')}</td><td class="dim small">App</td></tr>`).join('')}
        ${(me.versions || []).map((v) => `<tr><td>${esc(v.name)}</td><td class="mono">${esc(v.version || '–')}</td><td class="dim small">${esc(v.note || '')}</td></tr>`).join('')}</table></div>
      ${unraidKeysSection(uk)}
      ${lg ? signInSection(lg) : ''}
      <h2>Signed-in devices</h2>
      ${lg ? trustSetting(ss) : ''}
      <div class="card" style="padding:4px 8px"><table class="t"><tr><th>Device</th><th>Address</th><th>Signed in</th><th>How</th><th>Last seen</th><th></th></tr>
        ${ss.sessions.map((s) => `<tr><td>${esc(s.device)} ${s.trusted ? '<span class="pill ok">Trusted</span>' : ''} ${s.id === ss.current ? '<span class="pill accent">This device</span>' : ''}</td><td class="mono small">${esc(s.ip)}</td><td>${when(s.created)}</td><td class="small">${esc(SIGNIN_HOW[s.method] || (s.app ? 'App' : ''))}</td><td>${ago(s.seen)}</td><td style="text-align:right">${s.id === ss.current ? '' : `<button class="btn sm danger" data-revoke="${esc(s.id)}">Sign out</button>`}</td></tr>`).join('')}</table></div>
      <h2>About</h2>
      <div class="card muted small">RaidPilot runs Dashboard, Shelf, Syncking, FastDAV, Flowchat, DialDeck and ArrDeck in one container behind one sign-in. Each app keeps its own data in its own folder under /config, so it can be backed up and restored on its own.</div>`;
    renderModes($('[data-modes]', el),me,draw);
    $$('details', el).forEach((x) => { x.open = open.includes(x.querySelector('summary').textContent); });
    $$('[data-logs]', el).forEach((b) => { b.onclick = () => { location.hash = '#/logs/' + b.dataset.logs; }; });
    $$('[data-restart]', el).forEach((b) => { b.onclick = async () => { try { await api('POST', `/api/apps/${b.dataset.restart}/restart`); toast('Restarting'); if (S.frames[b.dataset.restart]) { S.frames[b.dataset.restart].remove(); delete S.frames[b.dataset.restart]; } setTimeout(draw, 1500); } catch (e) { toast(e.message, 'bad'); } }; });
    const autoUpdate = $('#hubUpdates', el);
    if (autoUpdate) autoUpdate.onchange = async () => {
      autoUpdate.disabled = true;
      try {
        const saved = await api('PUT', '/api/unraid/hub-updates', { on: autoUpdate.checked });
        toast(saved.on ? 'Automatic RaidPilot updates on' : 'Automatic RaidPilot updates off');
      } catch (e) { toast(e.message, 'bad'); }
      draw();
    };
    const ck = $('#ckMain', el);
    if (ck) ck.onchange = async () => { try { await api('PUT', '/api/checkup', { on: ck.checked }); toast(ck.checked ? 'Nightly check on' : 'Nightly check off'); } catch (e) { toast(e.message, 'bad'); } draw(); };
    $$('[data-svc]', el).forEach((c) => { c.onchange = async () => {
      const id = c.dataset.svc;
      c.disabled = true;
      try {
        const res = await api('PUT', '/api/services/' + id, { on: c.checked });
        const fr = MAIL_APPS.includes(id) ? 'mail' : id; // the mail apps all show in the same frame
        if ((!c.checked || fr === 'mail') && S.frames[fr]) { S.frames[fr].remove(); delete S.frames[fr]; }
        toast(res.note || (c.checked ? 'Starting' : 'Switched off'), res.note && /wasn't changed/.test(res.note) ? 'bad' : '');
        setTimeout(async () => { await draw(); renderNav(); }, 1200);
      } catch (e) { c.checked = !c.checked; c.disabled = false; toast(e.message, 'bad'); }
    }; });
    $$('[data-revoke]', el).forEach((b) => { b.onclick = async () => { await api('DELETE', '/api/sessions/' + b.dataset.revoke); draw(); }; });
    if (lg) wireSignIn(el, lg, draw);
  };
  await draw();
  every(pg, 10000, () => { if (!$('.backdrop')) draw(); });
}

// ---------------------------------------------------------------- Settings: sign-in (login.go, passkey.go)
const SIGNIN_HOW = { password: 'Password', device: 'Approved on a device', qr: 'QR code', passkey: 'Passkey', app: 'App', gateway: 'Opened a site' };
const SIGNIN_WAYS = [['device', 'Approve on a signed-in device', 'The new screen shows a number; you type it here, or approve on the phone. The default once a device is signed in.'],
  ['passkey', 'Passkeys', 'Sign in with a passkey saved on a computer, phone or security key.'],
  ['qr', 'QR code', 'The new screen shows a QR code; a signed-in phone opens it and approves.']];
const pkB64 = {
  dec: (s) => Uint8Array.from(atob(s.replace(/-/g, '+').replace(/_/g, '/') + '==='.slice((s.length + 3) % 4)), (c) => c.charCodeAt(0)).buffer,
  enc: (b) => btoa(String.fromCharCode(...new Uint8Array(b))).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, ''),
};
function signInSection(lg) {
  const keys = lg.passkeys.map((p) => `<tr><td>${esc(p.name)}</td><td class="mono small">${esc(p.rpId)}</td><td>${when(p.created)}</td><td>${p.lastUsed ? ago(p.lastUsed) : 'never'}</td>
    <td style="text-align:right;white-space:nowrap"><button class="btn sm" data-pkren="${esc(p.id)}">Rename</button> <button class="btn sm danger" data-pkdel="${esc(p.id)}">Remove</button></td></tr>`).join('');
  const rec = (lg.recent || []).slice(0, 12).map((r) => `<tr><td>${ago(r.at)}</td><td>${r.user ? `<b>${esc(r.user)}</b> · ` : ''}${esc(SIGNIN_HOW[r.method] || r.method)}</td><td><span class="pill ${r.ok ? 'ok' : 'bad'}">${r.ok ? 'Signed in' : 'Refused'}</span></td>
    <td>${esc(r.device)}</td><td class="mono small">${esc(r.ip)}${r.where ? ' · ' + esc(r.where) : ''}</td><td class="small muted">${esc(r.note || '')}${r.tries > 1 ? ` (${r.tries} tries)` : ''}</td></tr>`).join('');
  return `<h2>Sign-in</h2><p class="sub">One sign-in for every app in the hub. The sign-in page offers the first way that's set up, in this order; your password (and authenticator code) always works too, so you can't lock yourself out.</p>
    <div class="cards">${SIGNIN_WAYS.map(([k, t, d]) => `<div class="setting"><span style="color:var(--muted)">${icon(k === 'passkey' ? 'key' : k === 'qr' ? 'image' : 'shield', 22)}</span><div class="txt"><b>${t}</b><span>${d}</span></div>
      <label class="switch"><input type="checkbox" data-way="${k}" ${lg.ways[k] ? 'checked' : ''} aria-label="${t} allowed"></label></div>`).join('')}
      <div class="setting"><span style="color:var(--muted)">${icon('settings', 22)}</span><div class="txt"><b>Password</b><span>Always on: it's how the hub is first set up, and your way back in.</span></div>
      <label class="switch"><input type="checkbox" checked disabled aria-label="Password always allowed"></label></div>
      <div class="setting"><span style="color:var(--muted)">${icon('globe', 22)}</span><div class="txt"><b>Gateway</b><span>Put this sign-in in front of other sites on your server: Unraid's own page, Nginx Proxy Manager, your router.</span></div>
      <a class="btn sm" href="#/settings/gateway">Set up sites</a></div>
      <div class="setting"><span style="color:var(--muted)">${icon('key', 22)}</span><div class="txt"><b>Sign-in for apps</b><span>A "Sign in with RaidPilot" button in Immich, Jellyfin and other apps, instead of a password of their own.</span></div>
      <a class="btn sm" href="#/settings/signin-apps">Set up apps</a></div>
      <div class="setting"><span style="color:var(--muted)">${icon('users', 22)}</span><div class="txt"><b>People</b><span>Give family or friends a sign-in of their own, and choose what's open to them.</span></div>
      <a class="btn sm" href="#/settings/people">People</a></div></div>
    <h3 style="margin:18px 0 8px">Passkeys</h3>
    ${lg.rpError ? `<div class="note">${esc(lg.rpError)}. Open the hub at its name over https (for example https://hub.example.com) to add one.</div>` : ''}
    <div class="card" style="padding:4px 8px">${keys ? `<table class="t"><tr><th>Name</th><th>For</th><th>Added</th><th>Last used</th><th></th></tr>${keys}</table>` : '<p class="muted small" style="margin:8px">No passkeys yet.</p>'}
      <div class="row" style="margin:8px 0"><button class="btn" id="pkAdd" ${lg.rpError || !window.PublicKeyCredential ? 'disabled' : ''}>Add a passkey…</button>
      ${'BarcodeDetector' in window ? '<button class="btn" id="qrScan">Scan a sign-in QR code</button>' : ''}</div></div>
    <h3 style="margin:18px 0 8px">Recent sign-ins</h3>
    <div class="card" style="padding:4px 8px">${rec ? `<table class="t"><tr><th>When</th><th>How</th><th></th><th>Device</th><th>Address</th><th>Note</th></tr>${rec}</table>` : '<p class="muted small" style="margin:8px">None yet.</p>'}</div>`;
}
// askCode asks for the authenticator code (or the password when that's off) before a change.
function askSignInCode(lg, title, extra = '') {
  return new Promise((res) => {
    const totp = lg.codeKind === 'totp';
    const d = dialog(`<div class="body"><h3>${esc(title)}</h3>${extra}<label class="f"><span>${totp ? 'Code from your authenticator app' : 'Your password'}</span>
      <input class="inp" id="acCode" ${totp ? 'inputmode="numeric" autocomplete="one-time-code" maxlength="8"' : 'type="password" autocomplete="current-password"'}></label></div>
      <div class="foot"><button class="btn primary" id="acOk">Continue</button><button class="btn" data-close>Cancel</button></div>`);
    const inp = $('#acCode', d.el); inp.focus();
    const ok = () => { const v = { code: inp.value.trim(), name: $('#acName', d.el)?.value.trim() || '' }; d.close(); res(v); };
    $('#acOk', d.el).onclick = ok; inp.onkeydown = (e) => { if (e.key === 'Enter') ok(); };
    d.el.parentNode.addEventListener('click', (e) => { if (e.target.closest('[data-close]') || e.target === d.el.parentNode) res(null); });
  });
}
async function addPasskey(lg) {
  const a = await askSignInCode(lg, 'Add a passkey', '<label class="f"><span>Name</span><input class="inp" id="acName" placeholder="For example: Work laptop" maxlength="40"></label>');
  if (!a) return false;
  const b = await api('POST', '/api/passkeys/begin', { code: a.code });
  const pk = b.options.publicKey;
  pk.challenge = pkB64.dec(pk.challenge); pk.user.id = pkB64.dec(pk.user.id);
  (pk.excludeCredentials || []).forEach((c) => { c.id = pkB64.dec(c.id); });
  let cred;
  try { cred = await navigator.credentials.create({ publicKey: pk }); } catch (e) { throw new Error(e.name === 'InvalidStateError' ? 'This device already has a passkey for the hub' : e.name === 'NotAllowedError' ? 'Cancelled' : e.message); }
  const r = cred.response;
  await api('POST', '/api/passkeys/finish', { ceremony: b.ceremony, name: a.name, credential: { id: cred.id, rawId: pkB64.enc(cred.rawId), type: cred.type,
    response: { clientDataJSON: pkB64.enc(r.clientDataJSON), attestationObject: pkB64.enc(r.attestationObject), transports: r.getTransports ? r.getTransports() : [] } } });
  return true;
}
// Scans a sign-in request's QR code with this phone's camera and opens it (approve.js answers it).
async function scanSignIn() {
  const d = dialog(`<div class="body"><h3>Scan a sign-in QR code</h3><video id="scV" playsinline muted style="width:100%;border-radius:6px;background:#000"></video><p class="dim small">Point the camera at the code on the new screen.</p></div>
    <div class="foot"><button class="btn" data-close>Cancel</button></div>`);
  let stream;
  try { stream = await navigator.mediaDevices.getUserMedia({ video: { facingMode: 'environment' } }); } catch (e) { d.close(); toast('No camera: ' + e.message, 'bad'); return; }
  const v = $('#scV', d.el); v.srcObject = stream; await v.play().catch(() => {});
  const det = new BarcodeDetector({ formats: ['qr_code'] });
  const stop = () => stream.getTracks().forEach((t) => t.stop());
  d.el.parentNode.addEventListener('click', (e) => { if (e.target.closest('[data-close]') || e.target === d.el.parentNode) stop(); });
  const look = async () => {
    if (!d.el.isConnected) return stop();
    try {
      const [c] = await det.detect(v);
      const u = c && new URL(c.rawValue);
      if (u && /\/login\/approve$/.test(u.pathname) && u.hash.length > 1) { stop(); d.close(); location.href = u.href; return; }
    } catch {}
    setTimeout(look, 300);
  };
  look();
}
function trustSetting(ss) {
  const trusted = !!ss.sessions.find((s) => s.id === ss.current)?.trusted;
  return `<div class="card setting"><div class="txt"><b>Approve without the two-digit number</b>
    <span>${trusted ? 'This browser is trusted until you sign out or remove trust. Check the requesting device and site before approving.' :
      'Only trust a private browser. Signing in with a passkey also enables this for that session.'}</span></div>
    <button type="button" class="btn sm" id="trustBrowser" data-trust="${!trusted}">${trusted ? 'Remove trust' : 'Trust this browser'}</button></div>
    <div class="card setting"><div class="txt"><b>Pair an Android phone</b><span>Give this account to a phone you control. Each phone has its own sign-ins.</span></div>
    <button type="button" class="btn primary" data-phone-pair>Pair phone</button></div>`;
}
function wireSignIn(el, lg, redraw) {
  const trust = $('#trustBrowser', el);
  if (trust) trust.onclick = async () => {
    const trusted = trust.dataset.trust === 'true';
    const code = trusted ? await askCode('Trust this browser?', 'Anyone using this session can approve a new sign-in with one tap. Only continue on a private device.', lg.codeKind, false) : '';
    if (trusted && !code) return;
    try {
      await api('PUT', '/api/login/trust', { trusted, code });
      await Signins.load();
      toast(trusted ? 'This browser is trusted' : 'Trust removed');
      redraw();
    } catch (e) { toast(e.message, 'bad'); }
  };
  $$('[data-way]', el).forEach((c) => { c.onchange = async () => {
    const ways = { ...lg.ways }; $$('[data-way]', el).forEach((x) => { ways[x.dataset.way] = x.checked; });
    const a = await askSignInCode(lg, 'Change the ways to sign in');
    if (!a) { c.checked = !c.checked; return; }
    try { await api('PUT', '/api/login/settings', { ways, code: a.code }); toast('Saved'); } catch (e) { toast(e.message, 'bad'); }
    redraw();
  }; });
  const add = $('#pkAdd', el);
  if (add) add.onclick = async () => { try { if (await addPasskey(lg)) { toast('Passkey added'); redraw(); } } catch (e) { toast(e.message, 'bad'); } };
  const scan = $('#qrScan', el);
  if (scan) scan.onclick = scanSignIn;
  $$('[data-pkren]', el).forEach((b) => { b.onclick = async () => {
    const p = lg.passkeys.find((x) => x.id === b.dataset.pkren);
    const d = dialog(`<div class="body"><h3>Rename the passkey</h3><label class="f"><span>Name</span><input class="inp" id="pkName" maxlength="40" value="${esc(p.name)}"></label></div>
      <div class="foot"><button class="btn primary" id="pkSave">Save</button><button class="btn" data-close>Cancel</button></div>`);
    const inp = $('#pkName', d.el); inp.select();
    const save = async () => { try { await api('PUT', '/api/passkeys/' + p.id, { name: inp.value }); d.close(); redraw(); } catch (e) { toast(e.message, 'bad'); } };
    $('#pkSave', d.el).onclick = save; inp.onkeydown = (e) => { if (e.key === 'Enter') save(); };
  }; });
  $$('[data-pkdel]', el).forEach((b) => { b.onclick = async () => {
    const p = lg.passkeys.find((x) => x.id === b.dataset.pkdel);
    if (!(await confirmBox('Remove the passkey?', `<b>${esc(p.name)}</b> won't sign in to the hub any more. Also delete it from the device's passkey list.`, 'Remove', true))) return;
    try { await api('DELETE', '/api/passkeys/' + p.id); toast('Removed'); redraw(); } catch (e) { toast(e.message, 'bad'); }
  }; });
}

// ---------------------------------------------------------------- office
// Documents in Shelf's folder, opened in ArtCraft's browser apps on the hub (/office/edit).
const OFFICE_ICON = { wordcraft: 'doc', gridcraft: 'sheet', deckcraft: 'slides', pdfcraft: 'pdf' };
async function pageOffice(el, pg, path, service = 'office') {
  const pdf = service === 'pdfcraft';
  const label = pdf ? 'PdfCraft' : 'Office';
  const endpoint = pdf ? '/api/pdfcraft' : '/api/office';
  const folderLink = (p) => '#/' + service + '/' + p.split('/').map(encodeURIComponent).join('/');
  const editor = '/' + service + '/edit?path=';
  path = (path || '').split('/').filter(Boolean).join('/');
  let ov = await api('GET', endpoint);
  const openFile = (p) => window.open(editor + encodeURIComponent(p), '_blank');
  const newFile = async (app) => {
    const a = ov.apps.find((x) => x.id === app);
    const d = dialog(`<div class="body"><h3>New ${esc(a.kind.toLowerCase())}</h3><label class="f"><span>Name</span><input class="inp" id="nfName" value="${esc('New ' + a.kind.toLowerCase())}"></label>
      <p class="muted small">It's saved in Shelf / ${esc(path.split('/').join(' / ') || 'the top folder')} as a ${esc(a.new)} file the first time you save.</p></div>
      <div class="foot"><button class="btn primary" id="nfGo">Create</button><button class="btn" data-close>Cancel</button></div>`);
    const inp = $('#nfName', d.el); inp.select();
    const go = () => { const n = inp.value.trim(); if (!n) return; d.close(); window.open(`/office/edit?app=${app}&dir=${encodeURIComponent(path)}&name=${encodeURIComponent(n)}`, '_blank'); };
    $('#nfGo', d.el).onclick = go; inp.onkeydown = (e) => { if (e.key === 'Enter') go(); };
  };
  const installCard = () => {
    const i = ov.install || {};
    const pct = i.total ? Math.min(100, (i.got / i.total) * 100) : 0;
    return `<div class="card"><h2 style="margin-top:0">${ov.installed ? 'Update' : 'Install'} ${pdf ? 'PdfCraft' : 'the office apps'}</h2>
      <p class="muted">${pdf ? 'Edit PDF files with ArtCraft’s open-source PdfCraft.' : 'Edit Word, Excel and PowerPoint files with WordCraft, GridCraft and DeckCraft.'} Download once to your hub${ov.latestSize ? ` (${bytes(ov.latestSize)})` : ''}. Your browser loads the editor from RaidPilot.</p>
      ${i.running ? `<div class="bar"><i style="width:${pct.toFixed(1)}%"></i></div><p class="small dim">${esc(i.phase || '')}${i.total ? ` · ${bytes(i.got)} of ${bytes(i.total)}` : ''}</p>`
        : `<div class="row"><button class="btn primary" id="ofInstall">${ov.local ? 'Install from the package in /config/' + service : ov.installed ? 'Update to ' + esc(ov.latest || 'the newest') : 'Install'}</button>${ov.latestError && !ov.local ? `<span class="small bad">${esc(ov.latestError)}</span>` : ''}</div>`}
      ${i.error ? `<p class="bad small">${esc(i.error)}</p>` : ''}
      <p class="dim small">No internet on the server? Put <code>${pdf ? 'pdfcraft.tar.gz' : 'office-apps.tar.gz'}</code> from this hub's GitHub releases in the <code>${service}</code> folder of the hub's appdata, then install.</p></div>`;
  };
  const draw = async () => {
    if (pg.dead) return;
    if (S.me.person && (ov.noFolder || !ov.installed)) { el.innerHTML = `<h1>${label}</h1><div class="empty">${ov.noFolder ? "Your folder can't be reached" : label + " isn't installed yet"}: ask the owner of this RaidPilot.</div>`; return; }
    if (ov.noFolder) { el.innerHTML = `<h1>${label}</h1><div class="empty">Shelf's folder isn't mapped into the hub, so there are no documents to show. Map your Shelf share to <code>/data/shelf</code> in the container settings.</div>`; return; }
    if (!ov.installed || ov.install?.running) {
      el.innerHTML = `<h1>${label}</h1><p class="sub">${pdf ? 'Open, edit and save PDFs on your hub.' : 'Your documents in Shelf, edited in the browser.'}</p>${installCard()}`;
      wireInstall();
      return;
    }
    if (pdf) {
      el.innerHTML = `<iframe title="PdfCraft" src="/pdfcraft/edit" style="width:100%;height:calc(100dvh - 110px);min-height:420px;border:0"></iframe>
        ${S.me.person ? '' : '<button class="btn sm link" id="ofCheck">Check for updates</button>'}<div id="ofUpd"></div>`;
      wireCheck();
      return;
    }
    const list = await api('GET', endpoint + '/list?path=' + encodeURIComponent(path)).catch((e) => ({ error: e.message }));
    if (pg.dead) return;
    const parts = path ? path.split('/') : [];
    const crumbs = [`<a href="#/${service}">Files</a>`, ...parts.map((p, i) => `<a href="${folderLink(parts.slice(0, i + 1).join('/'))}">${esc(p)}</a>`)].join(' <span class="dim">/</span> ');
    const formats = ov.apps.filter(a => a.installed && ['.docx','.xlsx','.pptx'].includes(a.new)).map(a => a.new);
    el.innerHTML = `<div class="pb-head" style="flex-wrap:wrap"><h1>${label}</h1><div style="flex:1"></div>
        <button id="ofUpload" class="btn primary" style="min-height:44px" ${list.error || !formats.length ? 'disabled' : ''}>Upload document</button>
        <input type="file" id="ofFile" hidden accept="${formats.join(',')}" aria-label="Choose an Office document">
        ${ov.apps.filter((a) => a.new && a.installed).map((a) => `<button class="btn" data-new="${a.id}">${icon(OFFICE_ICON[a.id], 16)} New ${esc(a.kind.toLowerCase())}</button>`).join('')}</div>
      <p class="sub">${formats.length ? 'Upload ' + formats.map(f => f.slice(1).toUpperCase()).join(', ') + ' up to 64 MiB. A new copy is saved in this folder and opens for editing.' : 'Install a document editor to upload files.'}</p>
      <div id="ofUploadStatus" role="status" aria-live="polite"></div>
      ${ov.local ? installCard() : ''}
      <div class="of-crumbs">${crumbs}</div>
      ${list.error ? `<div class="card">${esc(list.error)}</div>` : `<div class="card of-list">
        ${list.folders.map((f) => `<a class="of-row" href="${folderLink((path ? path + '/' : '') + f)}">${icon('folder', 20)}<b>${esc(f)}</b><span></span><span></span></a>`).join('')}
        ${list.files.map((f) => `<button class="of-row" data-open="${esc((path ? path + '/' : '') + f.name)}"><span class="of-ic ${f.app}">${icon(OFFICE_ICON[f.app], 20)}</span><b>${esc(f.name)}</b><span class="dim small">${ago(f.modified)}</span><span class="dim small">${bytes(f.size)}</span></button>`).join('')}
        ${!list.folders.length && !list.files.length ? `<div class="empty">${pdf ? 'No PDFs here yet. Import a PDF or open another folder.' : 'No documents here yet. Create one above or add Word, Excel or PowerPoint files here.'}</div>` : ''}
      </div>`}
      <p class="dim small" style="margin-top:16px">${ov.apps.map((a) => `${esc(a.name)} ${esc(a.version || '')}`).join(' · ')} by ArtCraft, open source (MIT or Apache-2.0). The hub keeps the last 10 versions of every file, under <b>Earlier versions</b> in the editor.
        ${S.me.person ? '' : '<button class="btn sm link" id="ofCheck">Check for updates</button>'}</p>
      <div id="ofUpd"></div>`;
    const pick = $('#ofUpload', el), input = $('#ofFile', el), status = $('#ofUploadStatus', el);
    pick.onclick = () => input.click();
    input.onchange = async () => {
      const file = input.files[0];
      input.value = '';
      if (!file || pick.disabled || pg.dead) return;
      if (!formats.some(ext => file.name.toLowerCase().endsWith(ext)) || !file.size || file.size > 64 * 1024 * 1024) {
        status.textContent = 'Choose a non-empty document in a supported format up to 64 MiB.';
        return;
      }
      pick.disabled = true;
      status.textContent = 'Uploading document…';
      try {
        const saved = await api('POST', endpoint + '/upload?dir=' + encodeURIComponent(path) + '&name=' + encodeURIComponent(file.name), undefined, file, {
          onprogress: (done, size) => { if (size) status.textContent = 'Uploading document ' + Math.floor(100 * done / size) + '%'; }
        });
        if (!saved?.path) throw new Error();
        if (!pg.dead && pick.isConnected) location.assign(editor + encodeURIComponent(saved.path));
      } catch (e) {
        status.textContent = e.status === 400 || e.status === 413 ? 'Choose a valid, macro-free Office document up to 64 MiB.' : 'Upload failed. Check your connection and folder access, then retry.';
      } finally { pick.disabled = false; }
    };
    $$('[data-open]', el).forEach((b) => { b.onclick = () => openFile(b.dataset.open); });
    if (ov.local) wireInstall();
    $$('[data-new]', el).forEach((b) => { b.onclick = () => newFile(b.dataset.new); });
    wireCheck();
  };
  const wireCheck = () => {
    if ($('#ofCheck')) $('#ofCheck').onclick = async () => {
      ov = await api('GET', endpoint + '?check=1');
      if (ov.latest && ov.latest !== ov.installed) { $('#ofUpd').innerHTML = installCard(); wireInstall(); }
      else toast(ov.latestError || label + ' is up to date', ov.latestError ? 'bad' : '');
    };
  };
  const wireInstall = () => {
    const b = $('#ofInstall');
    if (b) b.onclick = async () => {
      b.disabled = true;
      try { await api('POST', endpoint + '/install'); } catch (e) { toast(e.message, 'bad'); }
      poll();
    };
    if (ov.install?.running) poll();
  };
  let polling = false;
  const poll = async () => {
    if (polling) return; polling = true;
    while (!pg.dead) {
      await new Promise((r) => setTimeout(r, 1000));
      ov = await api('GET', endpoint).catch(() => ov);
      if (!ov.install?.running) break;
      const c = $('.card', el); if (c) { c.outerHTML = installCard(); }
    }
    polling = false;
    if (ov.install?.error) toast(ov.install.error, 'bad'); else if (ov.installed) toast(label + ' is installed');
    draw();
  };
  if (!ov.installed && !ov.local && !S.me.person) ov = { ...ov, ...(await api('GET', endpoint + '?check=1').catch(() => ({}))) };
  await draw();
}

// ---------------------------------------------------------------- podcasts
// Your podcasts, synced with AntennaPod (Nextcloud or gpodder.net sign-in), and a player that
// keeps playing while you move around the hub and saves where you stopped.
const fmtDur = (s) => { s = Math.max(0, Math.round(s || 0)); const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), x = s % 60; return h ? `${h}:${String(m).padStart(2, '0')}:${String(x).padStart(2, '0')}` : `${m}:${String(x).padStart(2, '0')}`; };
const Pod = {
  states: {},
  ep: null, el: null, lastSave: 0,
  src(u) { return location.protocol === 'https:' && u.startsWith('http:') ? '/api/podcasts/media?url=' + encodeURIComponent(u) : u; },
  save(force) {
    const a = Pod.el?.querySelector('audio');
    if (!a || !Pod.ep || !isFinite(a.currentTime)) return;
    if (!force && Date.now() - Pod.lastSave < 15000) return;
    Pod.lastSave = Date.now();
    const total = Math.round(isFinite(a.duration) ? a.duration : Pod.ep.duration || 0);
    const position = a.ended ? total : Math.round(a.currentTime);
    Pod.states[Pod.ep.url] = { position, total, played: total > 0 && position >= total - 30 };
    api('POST', '/api/podcasts/play', { podcast: Pod.ep.podcast, episode: Pod.ep.url, guid: Pod.ep.guid || '', started: Math.round(Pod.ep.startedAt || 0), position, total }).catch(() => {});
  },
  play(ep) {
    if (Pod.ep) Pod.save(true);
    Pod.ep = ep;
    if (!Pod.el) {
      Pod.el = document.createElement('div');
      Pod.el.className = 'pc-player';
      document.body.appendChild(Pod.el);
      document.body.classList.add('has-player');
      window.addEventListener('beforeunload', () => Pod.save(true));
    }
    Pod.el.innerHTML = `${ep.image ? `<img src="${esc(ep.image)}" alt="">` : `<span class="pc-noimg">${icon('podcasts', 22)}</span>`}
      <div class="pc-now"><b>${esc(ep.title)}</b><span class="dim small">${esc(ep.podcastTitle || '')}</span></div>
      <button class="btn sm" data-skip="-15" title="Back 15 seconds">−15</button><audio controls preload="metadata"></audio><button class="btn sm" data-skip="30" title="Forward 30 seconds">+30</button>
      <select class="inp pc-speed" aria-label="Speed">${[0.8, 1, 1.2, 1.5, 1.75, 2].map((v) => `<option value="${v}" ${v === Number(localStorage.podSpeed || 1) ? 'selected' : ''}>${v}×</option>`).join('')}</select>
      <button class="btn icon" data-close aria-label="Close the player">×</button>`;
    const a = Pod.el.querySelector('audio');
    a.src = Pod.src(ep.url);
    a.playbackRate = Number(localStorage.podSpeed || 1);
    const st = Pod.states[ep.url];
    a.addEventListener('loadedmetadata', () => { if (st && !st.played && st.position > 5) a.currentTime = st.position; }, { once: true });
    a.addEventListener('play', () => { Pod.ep.startedAt = a.currentTime; });
    a.addEventListener('timeupdate', () => Pod.save(false));
    a.addEventListener('pause', () => Pod.save(true));
    a.addEventListener('ended', () => { Pod.save(true); $$('.pc-ep').forEach((r) => { if (r.dataset.url === ep.url) r.classList.add('played'); }); });
    a.addEventListener('error', () => toast("This episode can't be played here", 'bad'));
    $$('[data-skip]', Pod.el).forEach((b) => { b.onclick = () => { a.currentTime = Math.max(0, a.currentTime + Number(b.dataset.skip)); }; });
    Pod.el.querySelector('.pc-speed').onchange = (e) => { localStorage.podSpeed = e.target.value; a.playbackRate = Number(e.target.value); };
    Pod.el.querySelector('[data-close]').onclick = () => { Pod.save(true); a.pause(); Pod.el.remove(); Pod.el = null; Pod.ep = null; document.body.classList.remove('has-player'); };
    a.play().catch(() => {});
    if ('mediaSession' in navigator) navigator.mediaSession.metadata = new MediaMetadata({ title: ep.title, artist: ep.podcastTitle || '', artwork: ep.image ? [{ src: ep.image }] : [] });
  },
};

async function pagePodcasts(el, pg, sub) {
  let tab = sub === 'sync' ? 'sync' : sub === 'subs' ? 'subs' : 'latest';
  let ov = await api('GET', '/api/podcasts');
  let feedUrl = null;
  if (sub === 'feed') { tab = 'subs'; try { feedUrl = decodeURIComponent(location.hash.replace(/^#\/podcasts\/feed\//, '')) || null; } catch { /* the list, then */ } }
  const progress = (e) => {
    const s = Pod.states[e.url];
    if (!s) return '';
    if (s.played) return '<span class="pill ok">Played</span>';
    const tot = s.total || e.duration;
    return tot ? `<span class="pc-bar" title="${fmtDur(s.position)} of ${fmtDur(tot)}"><i style="width:${Math.min(100, (s.position / tot) * 100)}%"></i></span><span class="dim small">${fmtDur(tot - s.position)} left</span>` : `<span class="dim small">at ${fmtDur(s.position)}</span>`;
  };
  const epRow = (e, showPodcast) => `<div class="pc-ep ${Pod.states[e.url]?.played ? 'played' : ''}" data-url="${esc(e.url)}">
      ${showPodcast && e.podcastImage ? `<img src="${esc(e.podcastImage)}" alt="" loading="lazy">` : ''}
      <div class="pc-txt"><b>${esc(e.title)}</b><span class="dim small">${showPodcast ? esc(e.podcastTitle) + ' · ' : ''}${e.date && !e.date.startsWith('0001') ? new Date(e.date).toLocaleDateString(undefined, { dateStyle: 'medium' }) : ''}${e.duration ? ' · ' + fmtDur(e.duration) : ''}</span>
        ${e.summary ? `<span class="small muted pc-sum">${esc(e.summary)}</span>` : ''}</div>
      <div class="pc-prog">${progress(e)}</div>
      <button class="btn sm primary" data-play="${esc(e.url)}">${Pod.states[e.url] && !Pod.states[e.url].played ? 'Resume' : 'Play'}</button>
      <button class="btn sm" data-done="${esc(e.url)}" title="Mark as played">✓</button></div>`;
  let eps = [];
  const wire = (podcast, podcastTitle, podcastImage) => {
    $$('[data-play]', el).forEach((b) => { b.onclick = () => { const e = eps.find((x) => x.url === b.dataset.play); Pod.play({ ...e, podcast: e.podcast || podcast, podcastTitle: e.podcastTitle || podcastTitle, image: e.image || e.podcastImage || podcastImage }); }; });
    $$('[data-done]', el).forEach((b) => { b.onclick = async () => {
      const e = eps.find((x) => x.url === b.dataset.done); const tot = e.duration || Pod.states[e.url]?.total || 1;
      await api('POST', '/api/podcasts/play', { podcast: e.podcast || podcast, episode: e.url, guid: e.guid || '', started: 0, position: tot, total: tot }).catch((x) => toast(x.message, 'bad'));
      Pod.states[e.url] = { position: tot, total: tot, played: true }; draw();
    }; });
  };
  const tabs = () => `<div class="lg-tabs">${[['latest', 'Latest'], ['subs', `Subscriptions (${ov.subs.length})`], ['sync', 'Apps, sync & import']].map(([k, t]) => `<button class="${tab === k && !feedUrl ? 'on' : ''}" data-tab="${k}">${t}</button>`).join('')}</div>`;
  const head = `<h1>Podcasts</h1><p class="sub">Listen here or in AntennaPod: subscriptions and where you stopped stay in step on every device.</p>`;
  const draw = async () => {
    if (pg.dead) return;
    if (feedUrl) {
      el.innerHTML = head + tabs() + '<div class="card"><span class="spin"></span> Reading the feed…</div>';
      wireTabs();
      const r = await api('GET', '/api/podcasts/feed?url=' + encodeURIComponent(feedUrl)).catch((e) => ({ error: e.message }));
      if (pg.dead || !feedUrl) return;
      if (r.error) { el.innerHTML = head + tabs() + `<div class="card">${esc(r.error)}</div>`; wireTabs(); return; }
      Object.assign(Pod.states, r.states);
      const f = r.feed; eps = f.episodes.map((e) => ({ ...e, podcast: f.url }));
      el.innerHTML = head + tabs() + `<div class="pc-head">${f.image ? `<img src="${esc(f.image)}" alt="">` : ''}<div><h2 style="margin:0">${esc(f.title)}</h2><div class="dim small">${esc(f.author || '')} · ${f.episodes.length} episodes${f.error ? ' · <span class="pill warn">' + esc(f.error) + '</span>' : ''}</div>
          <p class="small muted">${esc(f.summary || '')}</p><div class="row"><button class="btn sm" id="pcBack">← All podcasts</button><button class="btn sm" id="pcRefresh">Check for new episodes</button>
          ${r.subscribed ? '<button class="btn sm danger" id="pcUnsub">Unsubscribe</button>' : '<button class="btn sm primary" id="pcSub">Subscribe</button>'}</div></div></div>
        <div class="card pc-list">${eps.map((e) => epRow(e, false)).join('') || '<div class="empty">No episodes.</div>'}</div>`;
      wireTabs(); wire(f.url, f.title, f.image);
      $('#pcBack').onclick = () => { feedUrl = null; tab = 'subs'; draw(); };
      $('#pcRefresh').onclick = async () => { await api('GET', '/api/podcasts/feed?refresh=1&url=' + encodeURIComponent(f.url)).catch(() => {}); draw(); };
      if ($('#pcUnsub')) $('#pcUnsub').onclick = async () => { if (!(await confirmBox('Unsubscribe from ' + esc(f.title) + '?', 'It is removed on your other devices too.', 'Unsubscribe', true))) return; await api('DELETE', '/api/podcasts/subscribe?url=' + encodeURIComponent(f.url)); ov = await api('GET', '/api/podcasts'); feedUrl = null; tab = 'subs'; draw(); };
      if ($('#pcSub')) $('#pcSub').onclick = async () => { await api('POST', '/api/podcasts/subscribe', { url: f.url }); ov = await api('GET', '/api/podcasts'); draw(); };
      return;
    }
    if (tab === 'latest') {
      el.innerHTML = head + tabs() + (ov.subs.length ? '<div class="card"><span class="spin"></span> Checking your podcasts for new episodes…</div>' : `<div class="empty">No podcasts yet. Subscribe under <b>Subscriptions</b>, sign in from AntennaPod, or move in from Nextcloud or a gPodder server under <b>Apps, sync &amp; import</b>.</div>`);
      wireTabs();
      if (!ov.subs.length) return;
      const r = await api('GET', '/api/podcasts/latest').catch((e) => ({ error: e.message, episodes: [] }));
      if (pg.dead || tab !== 'latest' || feedUrl) return;
      Object.assign(Pod.states, r.states || {});
      eps = r.episodes;
      el.innerHTML = head + tabs() + `<div class="card pc-list">${eps.map((e) => epRow(e, true)).join('') || '<div class="empty">No episodes.</div>'}</div>`;
      wireTabs(); wire();
      return;
    }
    if (tab === 'subs') {
      el.innerHTML = head + tabs() + `<div class="row" style="margin-bottom:12px"><input class="inp grow" id="pcUrl" placeholder="Feed address, e.g. https://example.com/podcast.xml"><button class="btn primary" id="pcAdd">Subscribe</button></div>
        <div class="pc-grid">${ov.subs.map((s) => `<button class="pc-card" data-feed="${esc(s.url)}">${s.image ? `<img src="${esc(s.image)}" alt="" loading="lazy">` : `<span class="pc-noimg">${icon('podcasts', 40)}</span>`}<b>${esc(s.title)}</b><span class="dim small">${s.count != null ? s.count + ' episodes' : 'Not read yet'}${s.latest ? ' · ' + ago(s.latest) : ''}</span>${s.error ? '<span class="pill warn">Feed problem</span>' : ''}</button>`).join('')}</div>
        ${ov.subs.length ? '' : '<div class="empty">No subscriptions yet.</div>'}`;
      wireTabs();
      $$('[data-feed]', el).forEach((b) => { b.onclick = () => { feedUrl = b.dataset.feed; draw(); }; });
      $('#pcAdd').onclick = async () => {
        const url = $('#pcUrl').value.trim(); if (!url) return;
        $('#pcAdd').disabled = true;
        try { const r = await api('POST', '/api/podcasts/subscribe', { url }); toast('Subscribed to ' + r.title); ov = await api('GET', '/api/podcasts'); draw(); } catch (e) { toast(e.message, 'bad'); $('#pcAdd').disabled = false; }
      };
      $('#pcUrl').onkeydown = (e) => { if (e.key === 'Enter') $('#pcAdd').click(); };
      return;
    }
    // apps, sync & import
    el.innerHTML = head + tabs() + `
      <h2>AntennaPod</h2>
      <div class="cards">
        <div class="setting"><div class="txt"><b>Sign in as a Nextcloud server (easiest)</b><span>AntennaPod: Settings → Synchronization → Choose a provider → <b>Nextcloud</b>. Enter this address, then allow it in the browser page that opens. It gets its own password, listed below.</span></div><code class="mono">${esc(ov.origin)}</code><button class="btn sm" data-copy="${esc(ov.origin)}">Copy</button></div>
        <div class="setting"><div class="txt"><b>Or as a gpodder.net server</b><span>For AntennaPod's gpodder.net provider and other apps that speak the gPodder API (gPodder, Kasts…): choose a custom server, enter this address, the username <b>${esc(ov.user)}</b> and a podcast password made here. Never your hub password.</span></div><button class="btn" id="pcPw">Create a podcast password</button></div>
      </div>
      <h2>Signed-in podcast apps</h2>
      <div class="card" style="padding:4px 8px">${ov.devices.length ? `<table class="t"><tr><th>App</th><th>Sign-in</th><th>Password</th><th>Last used</th><th></th></tr>${ov.devices.map((d) => `<tr><td>${esc(d.name)}</td><td>${d.kind === 'nextcloud' ? 'Nextcloud' : 'gPodder'}</td><td class="mono small">…${esc(d.hint)}</td><td>${ago(d.lastUsed)}</td><td style="text-align:right"><button class="btn sm danger" data-rmdev="${esc(d.id)}">Remove</button></td></tr>`).join('')}</table>` : '<div class="empty">None yet.</div>'}</div>
      <h2>Move in</h2>
      <div class="card">
        <p class="muted small" style="margin-top:0">Copy your subscriptions and what you've played (and where) from your current server. Nothing is changed there.</p>
        <div class="row"><label class="f" style="flex:0 0 220px"><span>From</span><select class="inp" id="imKind"><option value="nextcloud">Nextcloud (gPodder Sync app)</option><option value="gpodder">A gPodder server (gpodder.net, oPodSync…)</option></select></label>
          <label class="f grow"><span>Server address</span><input class="inp" id="imUrl" data-ah="podMove" placeholder="https://cloud.example.com"></label></div>
        <div class="row"><label class="f grow"><span>Username</span><input class="inp" id="imUser" autocomplete="off"></label>
          <label class="f grow"><span>Password (for Nextcloud, an app password)</span><input class="inp" id="imPass" type="password" autocomplete="new-password"></label>
          <button class="btn primary" id="imGo" style="align-self:flex-end">Move in</button></div>
        <div class="row" style="margin-top:14px"><label class="btn"><input type="file" id="imOpml" class="hidden" accept=".opml,.xml,text/xml">Import an OPML file…</label><a class="btn" href="/api/podcasts/export.opml" download>Export OPML</a>
          <span class="muted small">OPML is the list of podcasts every podcast app can export and import.</span></div>
      </div>`;
    wireTabs();
    $$('[data-copy]', el).forEach((b) => { b.onclick = () => navigator.clipboard?.writeText(b.dataset.copy).then(() => toast('Copied')); });
    $('#pcPw').onclick = async () => {
      const name = prompt('Name it after the app or device, e.g. "Kasts on laptop"', 'Podcast app'); if (name == null) return;
      try {
        const r = await api('POST', '/api/podcasts/devices', { name });
        dialog(`<div class="body"><h3>Podcast password</h3><p class="muted">Enter it in the app now: it is shown only once.</p>
          <div class="cards"><div class="setting"><div class="txt"><b>Server</b></div><code class="mono">${esc(ov.origin)}</code></div><div class="setting"><div class="txt"><b>Username</b></div><code class="mono">${esc(r.user)}</code></div>
          <div class="setting"><div class="txt"><b>Password</b></div><code class="mono">${esc(r.password)}</code><button class="btn sm" id="cpPw">Copy</button></div></div></div><div class="foot"><button class="btn" data-close>Done</button></div>`).el.querySelector('#cpPw').onclick = () => navigator.clipboard?.writeText(r.password).then(() => toast('Copied'));
        ov = await api('GET', '/api/podcasts'); draw();
      } catch (e) { toast(e.message, 'bad'); }
    };
    $$('[data-rmdev]', el).forEach((b) => { b.onclick = async () => { if (!(await confirmBox('Remove this podcast app?', 'It stops syncing until it signs in again.', 'Remove', true))) return; await api('DELETE', '/api/podcasts/devices/' + b.dataset.rmdev); ov = await api('GET', '/api/podcasts'); draw(); }; });
    $('#imGo').onclick = async () => {
      $('#imGo').disabled = true;
      try { const r = await api('POST', '/api/podcasts/import', { kind: $('#imKind').value, url: $('#imUrl').value.trim(), user: $('#imUser').value.trim(), password: $('#imPass').value }); toast(`Moved in ${r.subs} podcasts and ${r.actions} played episodes`); ov = await api('GET', '/api/podcasts'); tab = 'subs'; draw(); } catch (e) { toast(e.message, 'bad'); $('#imGo').disabled = false; }
    };
    $('#imOpml').onchange = async (e) => {
      const f = e.target.files[0]; if (!f) return;
      try { const r = await api('POST', '/api/podcasts/import/opml', undefined, f); toast(`Imported ${r.subs} podcasts`); ov = await api('GET', '/api/podcasts'); tab = 'subs'; draw(); } catch (x) { toast(x.message, 'bad'); }
    };
  };
  const wireTabs = () => $$('[data-tab]', el).forEach((b) => { b.onclick = () => { feedUrl = null; tab = b.dataset.tab; history.replaceState(null, '', '#/podcasts/' + tab); draw(); }; });
  await draw();
}

// ---------------------------------------------------------------- logs
// One place to troubleshoot: the hub, its services and apps (live), Unraid's own logs, and both on
// one timeline. "Download troubleshooting bundle" gets everything in one zip, secrets masked.
// ---------------------------------------------------------------- reader & links
// An RSS and Atom reader, short links on a short domain of your own, and QR codes.
async function pageLinks(el, pg, sub) {
  let tab = ['links', 'qr'].includes(sub) ? sub : 'reader';
  let lk = null, rd = null;
  const rs = { feed: '', show: 'unread', offset: 0, items: [] };
  const head = `<h1>Reader &amp; Links</h1><p class="sub">Follow news feeds, make short links that anyone can open, and QR codes for them.</p>`;
  const tabs = () => `<div class="lg-tabs">${[['reader', 'Reader' + (rd?.unread ? ` (${rd.unread})` : '')], ['links', 'Links'], ['qr', 'QR codes']].map(([k, t]) => `<button class="${tab === k ? 'on' : ''}" data-tab="${k}">${t}</button>`).join('')}</div>`;
  const wireTabs = () => $$('[data-tab]', el).forEach((b) => { b.onclick = () => { tab = b.dataset.tab; history.replaceState(null, '', '#/links/' + tab); draw(); }; });
  const wireCopy = () => $$('[data-copy]', el).forEach((b) => { b.onclick = () => navigator.clipboard?.writeText(b.dataset.copy).then(() => toast('Copied')); });
  const loadLinks = async () => { lk = await api('GET', '/api/links'); };
  const loadReader = async (more) => {
    const r = await api('GET', `/api/reader?show=${rs.show}&feed=${encodeURIComponent(rs.feed)}&offset=${more ? rs.items.length : 0}`);
    rs.items = more ? rs.items.concat(r.items) : r.items;
    rd = r;
  };
  const qrBox = (src, size = 180) => `<div class="lk-qr"><img src="${esc(src)}" alt="QR code" width="${size}" height="${size}"></div>`;

  const showLinkQR = (x) => {
    const url = lk.base + x.slug, img = lk.qrBase + x.slug;
    const d = dialog(`<div class="body"><h3>QR code</h3><p class="muted small mono" style="word-break:break-all">${esc(url)}</p>
      ${qrBox('/api/qr?link=' + encodeURIComponent(x.slug), 220)}
      <div class="row" style="margin-top:12px"><a class="btn" href="/api/qr?link=${encodeURIComponent(x.slug)}&fmt=svg&dl=1">Download SVG</a><a class="btn" href="/api/qr?link=${encodeURIComponent(x.slug)}&fmt=png&dl=1">Download PNG</a></div>
      <p class="small muted" style="margin-top:14px">Image address that doesn't change${lk.public ? ' (anyone can open it)' : ''}:</p>
      <div class="row"><code class="mono small grow" style="word-break:break-all">${esc(img)}.svg</code><button class="btn sm" data-copy="${esc(img)}.svg">Copy</button></div></div>
      <div class="foot"><button class="btn" data-close>Close</button></div>`);
    $$('[data-copy]', d.el).forEach((b) => { b.onclick = () => navigator.clipboard?.writeText(b.dataset.copy).then(() => toast('Copied')); });
  };
  const editLink = (x) => {
    const d = dialog(`<div class="body"><h3>Edit ${esc(lk.base + x.slug)}</h3>
      <label class="f"><span>Goes to</span><input class="inp" id="leT" value="${esc(x.target)}"></label>
      <label class="f"><span>Note (only you see it)</span><input class="inp" id="leN" value="${esc(x.title || '')}" maxlength="200"></label>
      <label class="f"><span>Kind of redirect</span><select class="inp" id="leC"><option value="302">Temporary (302): you can change where it goes later</option><option value="301" ${x.code === 301 ? 'selected' : ''}>Permanent (301): browsers remember it, clicks may not all be counted</option></select></label></div>
      <div class="foot"><button class="btn primary" id="leSave">Save</button><button class="btn" data-close>Cancel</button></div>`);
    $('#leSave', d.el).onclick = async () => {
      try { await api('PUT', '/api/links/' + encodeURIComponent(x.slug), { target: $('#leT', d.el).value.trim(), title: $('#leN', d.el).value, code: +$('#leC', d.el).value }); d.close(); await loadLinks(); draw(); toast('Saved'); } catch (e) { toast(e.message, 'bad'); }
    };
  };

  const drawReader = () => {
    const feeds = rd.feeds;
    const opt = (v, t) => `<option value="${esc(v)}" ${rs.feed === v ? 'selected' : ''}>${esc(t)}</option>`;
    const items = rs.items.map((it) => `<div class="lk-item ${it.read ? 'read' : ''}" data-id="${it.id}">
        <button class="btn icon sm lk-star ${it.star ? 'on' : ''}" data-star="${it.id}" title="${it.star ? 'Unstar' : 'Star'}" aria-label="Star">${it.star ? '★' : '☆'}</button>
        <div class="lk-txt">${it.link ? `<a href="${esc(it.link)}" target="_blank" rel="noopener noreferrer" data-open="${it.id}"><b>${esc(it.title)}</b></a>` : `<b>${esc(it.title)}</b>`}
          <span class="dim small">${esc(it.feedTitle)}${it.author ? ' · ' + esc(it.author) : ''} · ${ago(it.date)}</span>
          ${it.summary ? `<span class="small muted lk-sum">${esc(it.summary)}</span>` : ''}</div>
        <button class="btn sm" data-read="${it.id}" title="${it.read ? 'Mark as unread' : 'Mark as read'}">${it.read ? 'Unread' : 'Read'}</button></div>`).join('');
    const empty = !feeds.length ? 'No feeds yet. Add one below, or import an OPML file from another reader.' : rs.show === 'unread' ? 'Nothing unread.' : rs.show === 'starred' ? 'Nothing starred yet.' : 'Nothing here yet.';
    el.innerHTML = head + tabs() + `
      <div class="row lk-bar">
        <select class="inp lk-feedsel" id="rdFeed" aria-label="Feed">${opt('', `All feeds (${rd.unread} unread)`)}${feeds.map((f) => opt(f.url, `${f.title}${f.unread ? ` (${f.unread})` : ''}${f.error ? ' ⚠' : ''}`)).join('')}</select>
        <select class="inp lk-showsel" id="rdShow" aria-label="Show">${[['unread', 'Unread'], ['all', 'All'], ['starred', `Starred (${rd.starred})`]].map(([v, t]) => `<option value="${v}" ${rs.show === v ? 'selected' : ''}>${t}</option>`).join('')}</select>
        <button class="btn" id="rdRefresh">Check for new</button><button class="btn" id="rdAll">Mark all read</button></div>
      ${rs.feed && feeds.find((f) => f.url === rs.feed)?.error ? `<div class="err">This feed didn't answer: ${esc(feeds.find((f) => f.url === rs.feed).error)}</div>` : ''}
      <div class="card lk-list">${items || `<div class="empty">${empty}</div>`}</div>
      ${rd.total > rs.items.length ? `<div class="row" style="margin-top:10px"><button class="btn" id="rdMore">Show more (${rd.total - rs.items.length})</button></div>` : ''}
      <h2>Feeds</h2>
      <div class="setting"><div class="txt"><b>Follow a feed</b><span>The address of an RSS or Atom feed. New items are fetched every hour.</span></div>
        <input class="inp grow" id="rdUrl" placeholder="https://example.com/feed.xml" style="flex:1;min-width:200px"><button class="btn primary" id="rdAdd">Follow</button></div>
      <div class="cards" style="margin-top:4px">${feeds.map((f) => `<div class="setting"><div class="txt"><b>${esc(f.title)}</b><span class="mono" style="word-break:break-all">${esc(f.url)}</span><span> · ${f.error ? `<span class="pill warn">${esc(f.error)}</span>` : 'checked ' + ago(f.checked)}</span></div>
        ${f.site ? `<a class="btn sm" href="${esc(f.site)}" target="_blank" rel="noopener noreferrer">Site</a>` : ''}<button class="btn sm danger" data-unsub="${esc(f.url)}">Unfollow</button></div>`).join('')}</div>
      <div class="row" style="margin-top:12px"><label class="btn"><input type="file" id="rdOpml" class="hidden" accept=".opml,.xml,text/xml">Import OPML…</label><a class="btn" href="/api/reader/export.opml" download>Export OPML</a>
        <span class="muted small">OPML is the list of feeds every reader can export and import.</span></div>`;
    wireTabs();
    $('#rdFeed').onchange = async (e) => { rs.feed = e.target.value; await loadReader(); drawReader(); };
    $('#rdShow').onchange = async (e) => { rs.show = e.target.value; await loadReader(); drawReader(); };
    $('#rdRefresh').onclick = async (e) => { e.target.disabled = true; e.target.innerHTML = '<span class="spin"></span> Checking…'; await api('POST', '/api/reader/refresh', { url: rs.feed }).catch((x) => toast(x.message, 'bad')); await loadReader(); drawReader(); };
    $('#rdAll').onclick = async () => { const r = await api('POST', '/api/reader/read-all', { feed: rs.feed }); toast(`Marked ${r.marked} as read`); await loadReader(); drawReader(); };
    if ($('#rdMore')) $('#rdMore').onclick = async () => { await loadReader(true); drawReader(); };
    const setItem = async (id, ch) => { const it = rs.items.find((x) => x.id === id); Object.assign(it, ch); await api('POST', '/api/reader/items/' + id, ch).catch((x) => toast(x.message, 'bad')); };
    $$('[data-open]', el).forEach((a) => { a.addEventListener('click', () => { const it = rs.items.find((x) => x.id === a.dataset.open); if (!it.read) { setItem(it.id, { read: true }); rd.unread = Math.max(0, rd.unread - 1); a.closest('.lk-item').classList.add('read'); } }); });
    $$('[data-read]', el).forEach((b) => { b.onclick = async () => { const it = rs.items.find((x) => x.id === b.dataset.read); await setItem(it.id, { read: !it.read }); rd.unread += it.read ? -1 : 1; drawReader(); }; });
    $$('[data-star]', el).forEach((b) => { b.onclick = async () => { const it = rs.items.find((x) => x.id === b.dataset.star); await setItem(it.id, { star: !it.star }); rd.starred += it.star ? 1 : -1; drawReader(); }; });
    $$('[data-unsub]', el).forEach((b) => { b.onclick = async () => { if (!(await confirmBox('Unfollow this feed?', 'Its items go too, starred ones included.', 'Unfollow', true))) return; await api('DELETE', '/api/reader/feeds?url=' + encodeURIComponent(b.dataset.unsub)); if (rs.feed === b.dataset.unsub) rs.feed = ''; await loadReader(); drawReader(); }; });
    $('#rdAdd').onclick = async () => {
      const url = $('#rdUrl').value.trim(); if (!url) return;
      $('#rdAdd').disabled = true;
      try { const r = await api('POST', '/api/reader/feeds', { url }); toast('Following ' + r.title); rs.feed = r.url; rs.show = 'all'; await loadReader(); drawReader(); } catch (e) { toast(e.message, 'bad'); $('#rdAdd').disabled = false; }
    };
    $('#rdUrl').onkeydown = (e) => { if (e.key === 'Enter') $('#rdAdd').click(); };
    $('#rdOpml').onchange = async (e) => {
      const f = e.target.files[0]; if (!f) return;
      try { const r = await api('POST', '/api/reader/import.opml', undefined, f); toast(`Imported ${r.feeds} feeds: their items arrive in a minute`); await loadReader(); drawReader(); } catch (x) { toast(x.message, 'bad'); }
    };
  };

  const drawLinks = () => {
    const rows = lk.links.map((x) => `<div class="lk-link ${x.off ? 'off' : ''}">
        <div class="lk-txt"><div class="row" style="gap:6px"><a class="mono" href="${esc(lk.base + x.slug)}" target="_blank" rel="noopener noreferrer">${esc(lk.base.replace(/^https?:\/\//, '') + x.slug)}</a>${x.off ? '<span class="pill">Off</span>' : ''}${x.code === 301 ? '<span class="pill">301</span>' : ''}</div>
          <span class="small muted lk-sum" title="${esc(x.target)}">→ ${esc(x.target)}</span>
          <span class="dim small">${x.title ? esc(x.title) + ' · ' : ''}${x.clicks} click${x.clicks === 1 ? '' : 's'} · last ${ago(x.lastUsed)}</span></div>
        <div class="lk-acts"><button class="btn sm" data-copy="${esc(lk.base + x.slug)}">Copy</button><button class="btn sm" data-qr="${esc(x.slug)}">QR</button><button class="btn sm" data-edit="${esc(x.slug)}">Edit</button>
          <label class="switch" title="${x.off ? 'Switched off' : 'On'}"><input type="checkbox" data-on="${esc(x.slug)}" ${x.off ? '' : 'checked'} aria-label="On"></label>
          <button class="btn sm danger" data-del="${esc(x.slug)}">Delete</button></div></div>`).join('');
    el.innerHTML = head + tabs() + `
      <div class="card"><h3 style="margin:0 0 10px">New short link</h3>
        <label class="f"><span>Goes to</span><input class="inp" id="lnT" placeholder="https://example.com/a/long/address"></label>
        <div class="row lk-new"><label class="f grow"><span>Name (optional: a random one otherwise)</span><div class="lk-slug"><span class="dim mono small">${esc(lk.base.replace(/^https?:\/\//, ''))}</span><input class="inp mono" id="lnS" placeholder="my-link" maxlength="48"></div></label>
          <label class="f"><span>Redirect</span><select class="inp" id="lnC"><option value="302">Temporary (302)</option><option value="301">Permanent (301)</option></select></label></div>
        <div class="row"><button class="btn primary" id="lnAdd">Make short link</button><span class="small muted">Names: letters, digits and -, 3 to 48 characters.</span></div></div>
      <h2>Your links (${lk.links.length})</h2>
      <div class="card lk-list">${rows || '<div class="empty">No short links yet.</div>'}</div>
      ${lk.hostFixed ? '' : `<h2>Short domain</h2>
      <div class="setting"><div class="txt"><b>Domain for short links</b><span>A short domain of its own, such as go.example.com, pointed at this hub (for example through your Cloudflare tunnel). Only short links answer there. Without one, links start with ${esc(location.origin)}/s/.</span></div>
        <input class="inp" id="lnHost" data-ah="linkName" placeholder="go.example.com" value="${esc(lk.host)}" style="flex:0 1 260px"></div>`}
      <div class="setting"><label class="switch txt" style="flex:1"><span style="flex:1"><b style="display:block;font-weight:400">Anyone can open short links</b><span>Off: only you, signed in to the hub, can open them.</span></span><input type="checkbox" id="lnPub" ${lk.public ? 'checked' : ''}></label></div>
      <div class="row" style="margin-top:10px"><button class="btn primary" id="lnSaveSet">Save</button></div>`;
    wireTabs(); wireCopy();
    $('#lnAdd').onclick = async () => {
      try {
        const r = await api('POST', '/api/links', { target: $('#lnT').value.trim(), slug: $('#lnS').value.trim(), code: +$('#lnC').value });
        navigator.clipboard?.writeText(r.url).catch(() => {});
        toast('Made ' + r.url + ' (copied)'); await loadLinks(); drawLinks();
      } catch (e) { toast(e.message, 'bad'); }
    };
    $('#lnSaveSet').onclick = async () => { try { await api('PUT', '/api/links/settings', { host: $('#lnHost')?.value.trim() ?? lk.host, public: $('#lnPub').checked }); toast('Saved'); await loadLinks(); drawLinks(); } catch (e) { toast(e.message, 'bad'); } };
    const find = (s) => lk.links.find((x) => x.slug === s);
    $$('[data-qr]', el).forEach((b) => { b.onclick = () => showLinkQR(find(b.dataset.qr)); });
    $$('[data-edit]', el).forEach((b) => { b.onclick = () => editLink(find(b.dataset.edit)); });
    $$('[data-on]', el).forEach((c) => { c.onchange = async () => { try { await api('PUT', '/api/links/' + encodeURIComponent(c.dataset.on), { off: !c.checked }); await loadLinks(); drawLinks(); } catch (e) { toast(e.message, 'bad'); } }; });
    $$('[data-del]', el).forEach((b) => { b.onclick = async () => { if (!(await confirmBox('Delete this short link?', esc(lk.base + b.dataset.del) + ' stops working, and its QR codes too.', 'Delete', true))) return; await api('DELETE', '/api/links/' + encodeURIComponent(b.dataset.del)); await loadLinks(); drawLinks(); }; });
  };

  let qrText = '';
  const drawQR = () => {
    const src = (fmt, dl) => '/api/qr?fmt=' + fmt + (dl ? '&dl=1' : '') + '&text=' + encodeURIComponent(qrText);
    el.innerHTML = head + tabs() + `
      <div class="lk-qrmake">
        <div class="card"><label class="f"><span>Text or address</span><textarea class="inp" id="qrT" maxlength="2000" placeholder="https://example.com, or any text">${esc(qrText)}</textarea></label>
          <div class="row"><a class="btn" id="qrSvg">Download SVG</a><a class="btn" id="qrPng">Download PNG</a></div>
          <label class="f" style="margin-top:14px"><span>Name (to find it again)</span><input class="inp" id="qrN" maxlength="120" placeholder="Guest Wi-Fi"></label>
          <div class="row"><button class="btn primary" id="qrSave">Save and host it</button></div>
          <p class="small muted">Saved codes get an image address that doesn't change. For short links, use QR on the Links tab: the code then holds the short address, so you can change where it goes later.</p></div>
        <div class="card lk-qrprev" id="qrPrev"></div></div>
      <h2>Saved QR codes (${lk.qrs.length})</h2>
      <div class="card lk-list">${lk.qrs.map((q) => `<div class="lk-link"><img src="${esc('/qr/t/' + q.id + '.svg')}" alt="" width="56" height="56" class="lk-thumb" loading="lazy">
          <div class="lk-txt"><b>${esc(q.name || 'QR code')}</b><span class="small muted lk-sum">${esc(q.text)}</span><span class="mono dim small" style="word-break:break-all">${esc(lk.qrBase + 't/' + q.id)}.svg</span></div>
          <div class="lk-acts"><button class="btn sm" data-copy="${esc(lk.qrBase + 't/' + q.id)}.svg">Copy address</button><a class="btn sm" href="/qr/t/${q.id}.png?dl=1">PNG</a><a class="btn sm" href="/qr/t/${q.id}.svg?dl=1">SVG</a><button class="btn sm danger" data-delqr="${q.id}">Delete</button></div></div>`).join('') || '<div class="empty">None saved yet.</div>'}</div>
      ${lk.public ? '<p class="small muted">Anyone with an image address can see the code, and so the text in it.</p>' : ''}`;
    wireTabs(); wireCopy();
    const upd = () => {
      const has = qrText.trim() !== '';
      $('#qrPrev').innerHTML = has ? qrBox(src('svg'), 240) : '<div class="empty">The code appears here as you type.</div>';
      for (const [id, f] of [['#qrSvg', 'svg'], ['#qrPng', 'png']]) { const a = $(id); if (has) a.href = src(f, true); else a.removeAttribute('href'); a.classList.toggle('disabled', !has); }
    };
    let tm; $('#qrT').oninput = (e) => { qrText = e.target.value; clearTimeout(tm); tm = setTimeout(upd, 250); };
    upd();
    $('#qrSave').onclick = async () => { try { await api('POST', '/api/qr', { text: qrText, name: $('#qrN').value }); toast('Saved'); await loadLinks(); drawQR(); } catch (e) { toast(e.message, 'bad'); } };
    $$('[data-delqr]', el).forEach((b) => { b.onclick = async () => { if (!(await confirmBox('Delete this QR code?', 'Its image address stops working.', 'Delete', true))) return; await api('DELETE', '/api/qr/' + b.dataset.delqr); await loadLinks(); drawQR(); }; });
  };

  const draw = async () => {
    if (pg.dead) return;
    if (!lk) await loadLinks();
    if (!rd) await loadReader();
    if (tab === 'links') drawLinks(); else if (tab === 'qr') drawQR(); else drawReader();
  };
  every(pg, 5 * 60000, async () => { if (tab === 'reader' && !$('.dialog')) { await loadReader(); drawReader(); } });
  await draw();
}

// ---------------------------------------------------------------- timeline
// Your own location history: the RaidPilot phone app records where you go; each day shows on a map
// with its stays and trips, and stays can be saved as named places for map apps.
let leafletLoad = null;
function loadLeaflet() {
  if (window.L?.map) return Promise.resolve();
  leafletLoad ??= new Promise((res, rej) => {
    const css = document.createElement('link');
    css.rel = 'stylesheet'; css.href = '/assets/leaflet/leaflet.css';
    document.head.appendChild(css);
    const s = document.createElement('script');
    s.src = '/assets/leaflet/leaflet.js';
    s.onload = () => res(); s.onerror = () => { leafletLoad = null; rej(new Error("the map didn't load")); };
    document.head.appendChild(s);
  });
  return leafletLoad;
}
const TL_OSM_CREDIT = '&copy; <a href="https://www.openstreetmap.org/copyright" target="_blank" rel="noopener">OpenStreetMap</a> contributors';
const TL_SLEPT = ["you're often here at night", 'you slept here']; // tlNightKind in timeline_ask.go, tlStayedKind in timeline_away.go
const tlTimes = (n) => n + (n === 1 ? ' visit' : ' visits');
const tlDate = (ms) => new Date(ms).toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: 'numeric' });
const tlCountry = (id) => { try { return new Intl.DisplayNames([navigator.language, 'en'], { type: 'region' }).of(id); } catch { return id; } };
const TL_MODE = { walking: 'On foot', cycling: 'Cycling', driving: 'Driving', flying: 'Flying', unknown: 'Moving' };
const tlDur = (ms) => { const m = Math.round(ms / 60000); return m < 60 ? m + ' min' : Math.floor(m / 60) + ' h' + (m % 60 ? ' ' + (m % 60) + ' min' : ''); };
const tlKm = (m) => (m >= 1000 ? (m / 1000).toFixed(m >= 10000 ? 0 : 1) + ' km' : Math.round(m) + ' m');
const tlTime = (ms) => new Date(ms).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' });
const tlTimeS = (ms) => new Date(ms).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit', second: '2-digit' });
const tlPts = (n) => n.toLocaleString() + (n === 1 ? ' point' : ' points');
const tlAt = (p) => `${p[0].toFixed(5)}, ${p[1].toFixed(5)}`; // a metre exact; // a point: [lat, lon, time, how exact in metres, speed in m/s]
const tlHow = (p) => `± ${p[3]} m${p[4] >= 0.5 ? ` · ${Math.round(p[4] * 3.6)} km/h` : ''}`;
const tlISO = (d) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
const tlShift = (iso, n) => { const [y, m, d] = iso.split('-').map(Number); return tlISO(new Date(y, m - 1, d + n)); };

async function pageTimeline(el, pg, sub) {
  let tab = ['places', 'settings'].includes(sub) ? sub : 'day';
  const tz = Intl.DateTimeFormat().resolvedOptions().timeZone || '';
  const today = tlISO(new Date());
  let date = /^\d{4}-\d{2}-\d{2}$/.test(sub || '') ? sub : today;
  let cfg = null, day = null, month = {}, monthKey = '', map = null, layers = null, pick = -1;
  let openPts = new Set(); // the stops and trips whose points show, by when they began
  const head = `<h1>Timeline</h1><p class="sub">Where you've been, from your phone, kept on this hub only.</p>`;
  const tabs = () => `<div class="lg-tabs">${[['day', 'Days'], ['places', `Places (${cfg.places.length})`], ['settings', 'Settings']].map(([k, t]) => `<button class="${tab === k ? 'on' : ''}" data-tab="${k}">${t}</button>`).join('')}</div>`;
  const wireTabs = () => $$('[data-tab]', el).forEach((b) => { b.onclick = () => { tab = b.dataset.tab; history.replaceState(null, '', '#/timeline' + (tab === 'day' ? '' : '/' + tab)); draw(); }; });
  let visits = null, vNo = 0;
  // The visits of every day come after the rest: the first time after a restart, years take a moment.
  const loadCfg = async () => {
    cfg = await api('GET', '/api/timeline');
    const no = ++vNo;
    api('GET', '/api/timeline/visits?tz=' + encodeURIComponent(tz)).then((v) => { if (no === vNo && !pg.dead) { visits = v; showVisits?.(); } }).catch(() => {});
  };
  let showVisits = null;
  const visitsOf = (id) => visits?.places.find((v) => v.id === id);
  const loadDay = async () => {
    day = await api('GET', `/api/timeline/day?date=${date}&tz=${encodeURIComponent(tz)}`);
    const mk = date.slice(0, 7);
    if (mk !== monthKey) { monthKey = mk; month = (await api('GET', `/api/timeline/month?month=${mk}&tz=${encodeURIComponent(tz)}`).catch(() => ({ days: {} }))).days; }
  };
  const dropMap = () => { if (map) { map.stop(); map._animatingZoom = false; map.remove(); map = null; } }; // else Leaflet ends a zoom on a map that's gone
  pg.onLeave = dropMap;

  const newMap = async (box) => {
    dropMap();
    await loadLeaflet();
    if (pg.dead) return null;
    map = L.map(box, { zoomControl: true, attributionControl: true });
    map.attributionControl.setPrefix('<a href="https://leafletjs.com" target="_blank" rel="noopener">Leaflet</a>');
    L.tileLayer(cfg.tileUrl, { maxZoom: 19, attribution: cfg.customTiles ? esc(cfg.attribution) : TL_OSM_CREDIT, referrerPolicy: 'strict-origin-when-cross-origin' }).addTo(map);
    return map;
  };

  // All the times at a saved place, or at a spot without a name.
  const showTimes = async (at) => {
    const r = await api('GET', '/api/timeline/visits/at?' + (at.id ? 'id=' + at.id : `lat=${at.lat}&lon=${at.lon}` + (at.name ? '&name=' + encodeURIComponent(at.name) : ''))).catch((e) => { toast(e.message, 'bad'); return null; });
    if (!r) return;
    const v = r.place;
    const d = dialog(`<div class="body"><h3>${esc(v.name || 'A place without a name')}</h3>
      <p class="muted" style="margin-top:0">${v.visits ? `${tlTimes(v.visits)}, ${tlDur(v.total)} in all, since ${tlDate(v.first)}.` : 'No visits recorded.'}</p>
      <div class="tl-times">${r.list.map((x) => `<button class="tl-item" data-go="${tlISO(new Date(x.start))}"><span class="tl-txt"><b>${new Date(x.start).toLocaleDateString(undefined, { weekday: 'short', day: 'numeric', month: 'short', year: 'numeric' })}</b>
        <span class="small muted">${tlTime(x.start)} – ${tlTime(x.end)} · ${tlDur(x.end - x.start)}</span></span></button>`).join('')}</div>
      ${v.visits > r.list.length ? `<p class="small muted">The newest ${r.list.length} are shown.</p>` : ''}</div>
      <div class="foot"><button class="btn" data-close>Close</button></div>`);
    $$('[data-go]', d.el).forEach((b) => { b.onclick = () => { d.close(); tab = 'day'; date = b.dataset.go; pick = -1; day = null; history.replaceState(null, '', '#/timeline/' + date); draw(); }; });
  };

  const savePlace = (init, done) => {
    const p = init || {};
    const d = dialog(`<div class="body"><h3>${p.id ? 'Edit place' : 'Save as a place'}</h3>
      <label class="f"><span>Name</span><input class="inp" id="tpN" maxlength="100" value="${esc(p.name || '')}" placeholder="Home"></label>
      <div id="tpS"></div>
      <div class="row"><label class="f grow"><span>Latitude</span><input class="inp mono" id="tpLa" value="${esc(p.lat)}" inputmode="decimal"></label>
        <label class="f grow"><span>Longitude</span><input class="inp mono" id="tpLo" value="${esc(p.lon)}" inputmode="decimal"></label></div>
      <label class="f"><span>Size (metres around it that count as this place)</span><input class="inp" id="tpR" type="number" min="20" max="5000" value="${esc(p.radius || 100)}"></label>
      <p class="small muted">Stays inside it, earlier and later ones, show its name. It's in <b>Places</b> too, ready to drive to.</p></div>
      <div class="foot"><button class="btn primary" id="tpSave">Save</button><button class="btn" data-close>Cancel</button></div>`);
    $('#tpN', d.el).focus();
    // What is there: from your map app, or from the names kept on this hub.
    if (p.lat != null) api('GET', `/api/timeline/names?lat=${p.lat}&lon=${p.lon}`).then((r) => {
      const box = $('#tpS', d.el);
      if (!box) return;
      if (!r.names.length) { box.innerHTML = r.countries ? '' : '<p class="small muted">Settings can bring in the names of shops and offices, to pick from here.</p>'; return; }
      box.innerHTML = `<p class="small muted" style="margin:0 0 6px">What may be there:</p><div class="tl-names">${r.names.map((n, i) => `<button class="tl-item" data-n="${i}"><span class="tl-txt"><b>${esc(n.name)}</b>
        <span class="small muted">${[n.other, n.kind, n.m + ' m away', n.from && 'from ' + n.from].filter(Boolean).map(esc).join(' · ')}</span></span></button>`).join('')}</div>`;
      $$('[data-n]', box).forEach((b) => { b.onclick = () => {
        const n = r.names[+b.dataset.n];
        $('#tpN', d.el).value = n.name;
        $$('[data-n]', box).forEach((x) => x.classList.toggle('on', x === b));
      }; });
    }).catch(() => {});
    $('#tpSave', d.el).onclick = async () => {
      const body = { name: $('#tpN', d.el).value, lat: +$('#tpLa', d.el).value, lon: +$('#tpLo', d.el).value, radius: +$('#tpR', d.el).value };
      try { await api(p.id ? 'PUT' : 'POST', '/api/timeline/places' + (p.id ? '/' + p.id : ''), body); d.close(); toast('Saved'); await loadCfg(); done?.(); } catch (e) { toast(e.message, 'bad'); }
    };
    $('#tpN', d.el).onkeydown = (e) => { if (e.key === 'Enter') $('#tpSave', d.el).click(); };
  };

  // Which place a stay was at: what you say here goes before anything the hub works out.
  const say = async (s, a) => {
    try { await api('POST', '/api/timeline/answers', { from: s.start, to: s.end, lat: s.lat, lon: s.lon, ...a }); } catch (e) { toast(e.message, 'bad'); return; }
    day = null; await loadCfg(); await refresh();
  };
  const picked = (n) => ({ name: n.name, kind: TL_SLEPT.includes(n.kind) ? '' : n.kind, ...(n.m > 0 && !n.from ? { plat: n.lat, plon: n.lon } : {}) });
  const whichPlace = (s) => {
    const mine = s.named && !s.named.auto;
    const d = dialog(`<div class="body"><h3>${where(s)}</h3>
      <p class="muted small" style="margin-top:0">${s.before && s.after ? 'All day' : `${tlTime(s.start)} – ${tlTime(s.end)}`} · ${tlDur(s.end - s.start)} · <span class="mono">${s.lat}, ${s.lon}</span></p>
      <div id="twN"><p class="small muted">Looking…</p></div>
      <label class="f"><span>Or write it</span><input class="inp" id="twT" maxlength="100" value="${esc(mine && s.named.name || '')}" placeholder="Dad's office"></label>
      <p class="small muted" style="margin-bottom:0">This names this one stay, and later ones here are likely to get the same name.</p>
      <div class="row" style="margin-top:12px"><button class="btn sm" id="twPlace">Save as a place, for every stay here…</button>${mine ? '<button class="btn sm" id="twBack">Forget my answer</button>' : ''}</div></div>
      <div class="foot"><button class="btn primary" id="twOk">Save</button><button class="btn" id="twNone">Not a place</button><button class="btn" data-close>Cancel</button></div>`);
    const name = $('#twT', d.el);
    let pick = null;
    name.oninput = () => { pick = null; $$('[data-n]', d.el).forEach((x) => x.classList.remove('on')); };
    const ok = async () => {
      if (!pick && !name.value.trim()) return name.focus();
      d.close(); await say(s, pick ? picked(pick) : { name: name.value });
    };
    api('GET', `/api/timeline/names?lat=${s.lat}&lon=${s.lon}&acc=${s.acc}&from=${s.start}&to=${s.end}&tz=${encodeURIComponent(tz)}`).then((r) => {
      const box = $('#twN', d.el);
      if (!box) return;
      if (!r.names.length) { box.innerHTML = r.countries ? '<p class="small muted">No names are known here.</p>' : '<p class="small muted">Under Settings you can bring in the names of shops, offices and other places, to pick from here.</p>'; return; }
      box.innerHTML = `<div class="tl-names">${r.names.map((n, i) => `<button class="tl-item" data-n="${i}"><span class="tl-txt"><b>${esc(n.name)}</b>
        <span class="small muted">${[n.other, n.kind, n.m && n.m + ' m away', n.from && 'from ' + n.from].filter(Boolean).map(esc).join(' · ')}</span></span></button>`).join('')}</div>`;
      $$('[data-n]', box).forEach((b) => {
        b.onclick = () => { pick = r.names[+b.dataset.n]; name.value = pick.name; $$('[data-n]', box).forEach((x) => x.classList.toggle('on', x === b)); };
        b.ondblclick = ok;
      });
    }).catch((e) => { const box = $('#twN', d.el); if (box) box.innerHTML = `<p class="small muted">${esc(e.message)}</p>`; });
    $('#twOk', d.el).onclick = ok;
    name.onkeydown = (e) => { if (e.key === 'Enter') ok(); };
    $('#twNone', d.el).onclick = () => { d.close(); say(s, { none: true }); };
    $('#twPlace', d.el).onclick = () => { const n = name.value; d.close(); savePlace({ lat: s.lat, lon: s.lon, name: n }, () => { day = null; refresh(); }); };
    if (mine) $('#twBack', d.el).onclick = async () => {
      d.close();
      try { await api('DELETE', `/api/timeline/answers?from=${s.start}&to=${s.end}`); } catch (e) { return toast(e.message, 'bad'); }
      day = null; await loadCfg(); await refresh();
    };
  };

  // ---------- one day ----------
  const stayName = (s) => (s.place ? s.place.name : s.named?.name ? (s.named.auto && s.named.sure < 50 ? 'Maybe ' : '') + s.named.name : !s.named && s.guess?.length ? `Maybe ${s.guess[0].name}` : isNow(s) ? 'You stopped here' : 'A stop');
  const stayMark = (s) => (s.place || !s.named?.name ? '' : s.named.auto ? ' · <span title="Worked out by RaidPilot: you haven\'t said">automatic</span>' : ' · <span class="tl-said">you said so</span>');
  const items = () => {
    const out = [];
    day.stays.forEach((s) => out.push({ kind: 'stay', at: s.start, s }));
    day.stops.forEach((s) => out.push({ kind: 'stay', at: s.start, s, brief: true }));
    day.trips.forEach((t) => out.push({ kind: 'trip', at: t.start, t }));
    out.sort((a, b) => a.at - b.at);
    // Every point belongs to one of them: the first and last of a trip are the stops' own.
    const own = new Array(day.path.length);
    out.forEach((x) => { x.pts = []; if (x.kind === 'stay') own.fill(x, x.s.from, x.s.to + 1); });
    for (const x of out) if (x.kind === 'trip') for (let i = x.t.from; i <= x.t.to; i++) own[i] ??= x;
    own.forEach((x, i) => x?.pts.push(day.path[i]));
    if (day.rough.length) out.push({ kind: 'rough', at: 0, pts: day.rough });
    return out;
  };
  // Still there, as far as the phone has said.
  const isNow = (s) => date === today && s.to === day.path.length - 1;
  const where = (s) => (isNow(s) ? 'Where are you?' : 'Where were you?');
  const sent = () => (cfg.status?.lastUpload ? `Last sent ${ago(cfg.status.lastUpload)} by ${cfg.status.lastDevice || 'your phone'}.` : 'Nothing sent yet: turn on Timeline in the RaidPilot app on your phone.');
  const drawDay = async () => {
    const list = items();
    const has = (iso) => month[iso] ? ' has' : '', stops = day.stays.length + day.stops.length;
    const many = (x) => (x.pts.length ? ` · ${tlPts(x.pts.length)}` : '');
    const rows = list.map((x, n) => (x.kind === 'rough' ? `<button class="tl-item tl-trip" data-pick="${n}"><span class="tl-line none"></span><span class="tl-txt"><span>Too imprecise for the map</span>
          <span class="small dim">Less precise than 200 m${many(x)}</span></span></button>` : x.kind === 'stay'
      ? `<button class="tl-item tl-stay ${pick === n ? 'on' : ''}" data-pick="${n}"><span class="tl-dot"></span><span class="tl-txt"><b>${esc(stayName(x.s))}</b>
          <span class="small muted">${x.s.before && x.s.after ? 'All day' : x.s.before ? 'Until ' + tlTime(x.s.end) : x.s.after ? 'From ' + tlTime(x.s.start) : tlTime(x.s.start) + ' – ' + tlTime(x.s.end)} · ${tlDur(x.s.end - x.s.start)}${many(x)}${stayMark(x.s)}</span></span>
          ${x.s.place ? `<span class="btn sm" data-times="${x.s.place.id}" role="button" hidden></span>` : x.s.named && !x.s.named.auto ? `<span class="btn sm" data-ask="${n}" role="button">Change</span>` : !x.s.guess?.length ? `<span class="btn sm${isNow(x.s) ? ' primary' : ''}" data-ask="${n}" role="button">${where(x.s)}</span>`
            : day.away ? `<span class="btn sm" data-ask="${n}" role="button">Change</span>`
            : `<span class="tl-ask"><span class="btn sm primary" data-yes="${n}" role="button" title="Yes, that's right">Yes</span><span class="btn sm" data-ask="${n}" role="button" title="Somewhere else, or not a place">No…</span></span>`}</button>`
      : `<button class="tl-item tl-trip ${pick === n ? 'on' : ''}" data-pick="${n}"><span class="tl-line"></span><span class="tl-txt"><span>${TL_MODE[x.t.mode] || 'Moving'} · ${tlKm(x.t.distance)}${x.t.via ? ` · with ${esc(x.t.via)}` : ''}</span>
          <span class="small dim">${tlTime(x.t.start)} – ${tlTime(x.t.end)} · ${tlDur(x.t.end - x.t.start)}${many(x)}</span></span></button>`) + `<div class="tl-pts" data-pts="${n}" hidden></div>`).join('');
    const empty = !day.path.length ? (day.recorded ? 'Only imprecise points this day (less precise than 200 m), so nothing to show.' : 'Nothing recorded this day.') : 'Nothing recorded this day.';
    el.innerHTML = head + tabs() + `
      <div class="row tl-bar">
        <button class="btn icon" id="tlPrev" aria-label="Day before">‹</button>
        <input class="inp tl-date" type="date" id="tlDate" value="${date}" max="${today}" aria-label="Day">
        <button class="btn icon" id="tlNext" aria-label="Day after" ${date >= today ? 'disabled' : ''}>›</button>
        <button class="btn" id="tlToday" ${date === today ? 'disabled' : ''}>Today</button>
        <span class="muted small tl-sum">${day.path.length ? `${stops} stop${stops === 1 ? '' : 's'} · ${tlKm(day.distance)} moved` : ''}${day.recorded ? `${day.path.length ? ' · ' : ''}<button class="tl-all" id="tlAll" title="Show every point in the list">${tlPts(day.recorded)}</button>` : ''}</span></div>
      <div class="tl-week">${[-6, -5, -4, -3, -2, -1, 0].map((k) => { const iso = tlShift(date, k); return iso > today ? '' : `<button class="chip${iso === date ? ' on' : ''}${has(iso)}" data-day="${iso}">${new Date(iso + 'T12:00').toLocaleDateString(undefined, { weekday: 'short', day: 'numeric' })}</button>`; }).join('')}</div>
      ${awayStrip(cfg.away, day, date === today)}
      <div class="tl-grid">
        <div class="card tl-mapbox"><div id="tlMap" class="tl-map"></div>${day.path.length ? '' : `<div class="tl-mapnote">${esc(empty)}</div>`}</div>
        <div class="card tl-list">${rows || `<div class="empty">${esc(empty)}</div>`}</div>
      </div>
      <p class="small muted" id="tlSent">${esc(sent())}</p>
      <div class="row"><a class="btn" href="/api/timeline/day.gpx?date=${date}&tz=${encodeURIComponent(tz)}" ${day.path.length ? '' : 'aria-disabled="true"'}>Download this day (GPX)</a>
        <button class="btn danger" id="tlDel" ${day.recorded ? '' : 'disabled'}>Delete this day</button></div>`;
    wireTabs();
    awayWire(el, cfg.away, (a) => { cfg.away = a; refresh(); });
    $('.tl-week', el).scrollLeft = 1e5; // the chosen day is the last chip
    const go = (iso) => { if (!iso || iso > today) return; date = iso; pick = -1; openPts = new Set(); history.replaceState(null, '', '#/timeline/' + (iso === today ? '' : iso)); refresh(); };
    $('#tlPrev').onclick = () => go(tlShift(date, -1));
    $('#tlNext').onclick = () => go(tlShift(date, 1));
    $('#tlToday').onclick = () => go(today);
    $('#tlDate').onchange = (e) => go(e.target.value);
    $$('[data-day]', el).forEach((b) => { b.onclick = () => go(b.dataset.day); });
    $('#tlDel').onclick = async () => {
      if (!(await confirmBox('Delete this day?', `Every point recorded on ${esc(new Date(date + 'T12:00').toLocaleDateString(undefined, { dateStyle: 'long' }))} is deleted from the hub. Saved places stay.`, 'Delete', true))) return;
      const r = await api('DELETE', `/api/timeline/day?date=${date}&tz=${encodeURIComponent(tz)}`); toast(`Deleted ${r.deleted} points`); monthKey = ''; await loadCfg(); refresh();
    };
    showVisits = () => $$('[data-times]', el).forEach((b) => { const v = visitsOf(b.dataset.times); b.hidden = !v?.visits; if (v) b.textContent = tlTimes(v.visits); });
    showVisits();
    $$('[data-times]', el).forEach((b) => { b.onclick = (e) => { e.stopPropagation(); showTimes({ id: b.dataset.times }); }; });
    $$('[data-ask]', el).forEach((b) => { b.onclick = (e) => { e.stopPropagation(); whichPlace(list[+b.dataset.ask].s); }; });
    $$('[data-yes]', el).forEach((b) => { b.onclick = (e) => { e.stopPropagation(); const { s } = list[+b.dataset.yes]; say(s, picked(s.guess[0])); }; });
    // A stop or a trip opens on the map, with its points under it.
    const showPts = (n, open) => {
      const x = list[n], box = $(`[data-pts="${n}"]`, el);
      if (open) openPts.add(x.at); else openPts.delete(x.at);
      $(`[data-pick="${n}"]`, el).setAttribute('aria-expanded', open);
      box.hidden = !open || !x.pts.length;
      if (box.hidden || box.firstChild) return;
      const more = (from) => {
        const to = Math.min(from + 200, x.pts.length);
        box.insertAdjacentHTML('beforeend', x.pts.slice(from, to).map((p, i) => `<button class="tl-pt" data-pt="${from + i}"><span>${tlTimeS(p[2])}</span><span class="mono">${tlAt(p)}</span><span class="dim">${tlHow(p)}</span></button>`).join('')
          + (to < x.pts.length ? `<button class="btn sm" data-more>${tlPts(x.pts.length - to)} more</button>` : ''));
        $$('[data-pt]', box).forEach((b) => { b.onclick = () => { $('#tlMap').scrollIntoView({ block: 'nearest', behavior: 'smooth' }); showPoint(x.pts[+b.dataset.pt]); }; });
        const m = $('[data-more]', box);
        if (m) m.onclick = () => { m.remove(); more(to); };
      };
      more(0);
    };
    const none = list.map((x, n) => n).filter((n) => list[n].pts.length);
    $$('[data-pick]', el).forEach((b) => { b.onclick = () => {
      const n = +b.dataset.pick;
      if (list[n].kind === 'rough') return showPts(n, !openPts.has(list[n].at));
      pick = pick === n ? -1 : n;
      $$('[data-pick]', el).forEach((x) => x.classList.toggle('on', +x.dataset.pick === pick));
      showPts(n, pick === n); focusPick(list);
    }; });
    none.forEach((n) => showPts(n, openPts.has(list[n].at)));
    if ($('#tlAll')) $('#tlAll').onclick = () => { const open = none.some((n) => !openPts.has(list[n].at)); none.forEach((n) => showPts(n, open)); if (open) $('.tl-list', el).scrollIntoView({ block: 'nearest', behavior: 'smooth' }); };
    await drawDayMap(list);
  };
  // One point: when, where in numbers, and how exact.
  const showPoint = (p) => {
    if (!map) return;
    const box = document.createElement('div');
    box.className = 'tl-pop';
    box.innerHTML = `<b>${tlTimeS(p[2])}</b><span class="mono">${tlAt(p)}</span><span class="muted">${tlHow(p)}</span>
      <span class="row"><button class="btn sm">Copy</button><a class="btn sm" href="geo:${p[0]},${p[1]}?q=${p[0]},${p[1]}" title="Opens in the map app you choose">Map app</a></span>`;
    $('button', box).onclick = () => ptCopy(tlAt(p));
    map.setView([p[0], p[1]], Math.max(map.getZoom(), 16));
    L.popup({ closeButton: false, minWidth: 190 }).setLatLng([p[0], p[1]]).setContent(box).openOn(map);
  };
  // A point as a dot, with a wide rim nobody sees, so a finger can hit it.
  const dot = (p, color) => Object.assign(L.circleMarker([p[0], p[1]], { radius: 3, weight: 14, opacity: 0, fillColor: color, fillOpacity: 0.95 }), { p });
  const drawDayMap = async (list) => {
    const m = await newMap($('#tlMap')).catch((e) => { $('#tlMap').innerHTML = `<div class="err">${esc(e.message)}</div>`; return null; });
    if (!m) return;
    layers = { all: L.featureGroup().addTo(m), pick: L.featureGroup().addTo(m) };
    const ll = day.path.map((p) => [p[0], p[1]]), cuts = [0, ...day.trips.filter((t, i) => i && t.from === day.trips[i - 1].to + 1).map((t) => t.from), ll.length]; // nothing recorded between two trips: no line there
    if (ll.length) L.polyline(cuts.slice(1).map((c, i) => ll.slice(cuts[i], c)), { color: '#60cdff', weight: 2, opacity: 0.3, interactive: false }).addTo(layers.all); // only to see what follows what
    const way = list.filter((x) => x.kind === 'trip').flatMap((x) => x.pts), every = Math.ceil(way.length / 1500); // a long day at High has thousands: the list has them all
    layers.dots = L.featureGroup().addTo(m);
    for (const p of cfg.places) L.circle([p.lat, p.lon], { radius: p.radius, color: '#6ccb5f', weight: 1, fillOpacity: 0.08 }).bindTooltip(esc(p.name)).addTo(layers.all);
    list.forEach((x, n) => {
      if (x.kind !== 'stay') return;
      L.circleMarker([x.s.lat, x.s.lon], { radius: 8, color: '#003a50', weight: 2, fillColor: x.s.place || x.s.named?.name && !x.s.named.auto ? '#6ccb5f' : '#fce100', fillOpacity: 1 })
        .bindTooltip(`${esc(stayName(x.s))} · ${tlTime(x.s.start)}–${tlTime(x.s.end)}`)
        .on('click', () => { if (pick !== n) $(`[data-pick="${n}"]`, el).click(); $(`[data-pick="${n}"]`, el).scrollIntoView({ block: 'nearest' }); })
        .addTo(layers.all);
    });
    way.forEach((p, i) => { if (i % every === 0) dot(p, '#60cdff').addTo(layers.dots); });
    for (const g of [layers.dots, layers.pick]) g.bindTooltip((l) => (l.p ? tlTimeS(l.p[2]) : '')).on('click', (e) => { if (e.layer.p) showPoint(e.layer.p); });
    if (ll.length) m.fitBounds(L.latLngBounds(ll).pad(0.1), { maxZoom: 16 });
    else if (cfg.places.length) m.fitBounds(L.latLngBounds(cfg.places.map((p) => [p.lat, p.lon])).pad(0.2), { maxZoom: 15 });
    else m.setView([20, 0], 2);
    focusPick(list);
  };
  const focusPick = (list) => {
    if (!map || !layers) return;
    layers.pick.clearLayers();
    const x = list[pick];
    if (!x) return;
    const dots = () => { const every = Math.ceil(x.pts.length / 1500); x.pts.forEach((p, i) => { if (i % every === 0) dot(p, '#fce100').addTo(layers.pick); }); };
    if (x.kind === 'stay') { L.circle([x.s.lat, x.s.lon], { radius: cfg.stayRadius, color: '#fce100', weight: 2, fillOpacity: 0.1, interactive: false }).addTo(layers.pick); dots(); map.setView([x.s.lat, x.s.lon], Math.max(map.getZoom(), 16)); return; }
    const seg = day.path.slice(x.t.from, x.t.to + 1).map((p) => [p[0], p[1]]);
    if (seg.length > 1) { L.polyline(seg, { color: '#fce100', weight: 2, opacity: 0.6, interactive: false }).addTo(layers.pick); dots(); map.fitBounds(L.latLngBounds(seg).pad(0.15), { maxZoom: 17 }); }
  };

  // ---------- places ----------
  const drawPlaces = async () => {
    const rows = cfg.places.map((p) => `<div class="lk-link tl-place">
        <div class="lk-txt"><b>${esc(p.name)}</b><span class="small muted" data-seen="${p.id}"></span><span class="mono small dim">${p.lat}, ${p.lon} · ${p.radius} m</span></div>
        <div class="lk-acts"><button class="btn sm" data-times="${p.id}" hidden>Visits</button><a class="btn sm" href="${esc(p.links.geo)}" title="Opens in the map app you choose">Open in map app</a>
          <a class="btn sm" href="${esc(p.links.waze)}" target="_blank" rel="noopener noreferrer" title="Drive there with Waze">Waze</a>
          <a class="btn sm" href="${esc(p.links.organic)}" target="_blank" rel="noopener noreferrer">Organic Maps</a>
          <a class="btn sm" href="${esc(p.links.osm)}" target="_blank" rel="noopener noreferrer">OpenStreetMap</a>
          <button class="btn sm" data-links="${p.id}">Share links</button><button class="btn sm" data-edit="${p.id}">Edit</button><button class="btn sm danger" data-del="${p.id}">Delete</button></div></div>`).join('');
    el.innerHTML = head + tabs() + `
      <div class="tl-grid tl-pgrid">
        <div class="card tl-mapbox"><div id="tlMap" class="tl-map"></div></div>
        <div><div class="card lk-list">${rows || '<div class="empty">No places yet. On the Days tab, tap <b>No…</b> or <b>Name it</b> next to a stay and save it as a place, or add one here.</div>'}</div>
          <div class="row" style="margin-top:10px"><button class="btn primary" id="tlAdd">Add a place</button></div></div>
      </div>
      <div id="tlSpots"></div>
      <h2>Use them in map apps</h2>
      <div class="card"><p style="margin-top:0">Vela Maps, Organic Maps, OsmAnd and other map apps open <b>geo:</b> links ("Open in map app" on a phone) and import <b>GPX</b> or <b>KML</b> bookmark files: download one here, then open it on the phone, or share it to the app.</p>
        <div class="row"><a class="btn" href="/api/timeline/places.gpx" download>Places as GPX</a><a class="btn" href="/api/timeline/places.kml" download>Places as KML</a><a class="btn" href="/api/timeline/places.geojson" download>Places as GeoJSON</a></div>
        <p><b>Vela Maps</b> also takes a list with your visits in each place's note: download it on the phone, then in Vela open Settings, look under saved places and lists, and import it there. Each download is a new list there, so delete the old one.</p>
        <div class="row"><a class="btn" href="/api/timeline/places.vela.json?tz=${encodeURIComponent(tz)}" download>List for Vela Maps</a></div>
        <p class="small muted" style="margin-bottom:0">Organic Maps and Waze links open in the app if it's installed, otherwise on its web page. Waze can't take a list of places. GeoJSON is for GIS tools such as QGIS or uMap.</p></div>`;
    wireTabs();
    const find = (id) => cfg.places.find((p) => p.id === id);
    showVisits = () => {
      if (!visits) return;
      $$('[data-seen]', el).forEach((s) => { const v = visitsOf(s.dataset.seen); s.textContent = v?.visits ? `${tlTimes(v.visits)} · ${tlDur(v.total)} in all · last on ${tlDate(v.last)}` : 'No visits recorded'; });
      $$('[data-times]', el).forEach((b) => { b.hidden = !visitsOf(b.dataset.times)?.visits; b.onclick = () => showTimes({ id: b.dataset.times }); });
      const box = $('#tlSpots', el);
      if (!box) return;
      const said = visits.named || [];
      box.innerHTML = (said.length ? `<h2>Where you said you were</h2><div class="card lk-list">${said.map((v, i) => `<div class="lk-link tl-place">
        <div class="lk-txt"><b>${esc(v.name)}</b><span class="small muted">${v.kind ? esc(v.kind) + ' · ' : ''}${tlTimes(v.visits)} · ${tlDur(v.total)} in all · last on ${tlDate(v.last)}</span></div>
        <div class="lk-acts"><button class="btn sm primary" data-keep="${i}">Save as a place</button><button class="btn sm" data-said="${i}">Visits</button>
          <a class="btn sm" href="geo:${v.lat},${v.lon}?q=${v.lat},${v.lon}(${encodeURIComponent(v.name)})" title="Opens in the map app you choose">Open in map app</a></div></div>`).join('')}</div>` : '')
        + (!visits.spots.length ? '' : `<h2>Visited more than once, without a name</h2><div class="card lk-list">${visits.spots.map((v, i) => `<div class="lk-link tl-place">
        <div class="lk-txt"><b>${v.guess ? 'Maybe ' + esc(v.guess[0].name) : 'A place'}</b><span class="small muted">${tlTimes(v.visits)} · ${tlDur(v.total)} in all · last on ${tlDate(v.last)}</span>
          ${v.guess?.length > 1 ? `<span class="small dim">or ${v.guess.slice(1).map((g) => esc(g.name)).join(', ')}</span>` : ''}</div>
        <div class="lk-acts"><button class="btn sm primary" data-name="${i}">Name it</button><button class="btn sm" data-spot="${i}">Visits</button>
          <a class="btn sm" href="geo:${v.lat},${v.lon}?z=18" title="Opens in the map app you choose">Open in map app</a><a class="btn sm" href="https://waze.com/ul?ll=${v.lat}%2C${v.lon}&navigate=yes" target="_blank" rel="noopener noreferrer" title="Drive there with Waze">Waze</a><a class="btn sm" href="https://www.openstreetmap.org/?mlat=${v.lat}&mlon=${v.lon}#map=18/${v.lat}/${v.lon}" target="_blank" rel="noopener noreferrer">OpenStreetMap</a></div></div>`).join('')}</div>`);
      $$('[data-keep]', box).forEach((b) => { b.onclick = () => { const v = said[+b.dataset.keep]; savePlace({ lat: v.lat, lon: v.lon, name: v.name }, () => { day = null; drawPlaces(); }); }; });
      $$('[data-said]', box).forEach((b) => { b.onclick = () => showTimes(said[+b.dataset.said]); });
      $$('[data-name]', box).forEach((b) => { b.onclick = () => { const v = visits.spots[+b.dataset.name]; savePlace({ lat: v.lat, lon: v.lon }, () => { day = null; drawPlaces(); }); }; });
      $$('[data-spot]', box).forEach((b) => { b.onclick = () => showTimes(visits.spots[+b.dataset.spot]); });
    };
    showVisits();
    $('#tlAdd').onclick = () => { const c = map?.getCenter(); savePlace(c ? { lat: +c.lat.toFixed(6), lon: +c.lng.toFixed(6) } : {}, drawPlaces); };
    $$('[data-edit]', el).forEach((b) => { b.onclick = () => savePlace(find(b.dataset.edit), drawPlaces); });
    $$('[data-del]', el).forEach((b) => { b.onclick = async () => { const p = find(b.dataset.del); if (!(await confirmBox('Delete this place?', `Stays at ${esc(p.name)} lose the name, and it goes from Places too, with its description and files. Recorded days stay.`, 'Delete', true))) return; await api('DELETE', '/api/timeline/places/' + p.id); await loadCfg(); drawPlaces(); }; });
    $$('[data-links]', el).forEach((b) => { b.onclick = () => {
      const p = find(b.dataset.links);
      const line = (t, v) => `<label class="f"><span>${t}</span><div class="row"><input class="inp mono grow" readonly value="${esc(v)}"><button class="btn sm" data-copy="${esc(v)}">Copy</button></div></label>`;
      const d = dialog(`<div class="body"><h3>${esc(p.name)}</h3>${line('geo: link (any map app on the phone, Vela Maps too)', p.links.geo)}${line('Waze', p.links.waze)}${line('Organic Maps', p.links.organic)}${line('OpenStreetMap', p.links.osm)}${line('Coordinates', p.lat + ', ' + p.lon)}</div>
        <div class="foot">${navigator.share ? '<button class="btn primary" id="tlShare">Share…</button>' : ''}<button class="btn" data-close>Close</button></div>`);
      $$('[data-copy]', d.el).forEach((c) => { c.onclick = () => navigator.clipboard?.writeText(c.dataset.copy).then(() => toast('Copied')); });
      if ($('#tlShare', d.el)) $('#tlShare', d.el).onclick = () => navigator.share({ title: p.name, text: p.name + ' ' + p.links.geo, url: p.links.organic }).catch(() => {});
    }; });
    const m = await newMap($('#tlMap')).catch(() => null);
    if (!m) return;
    const pts = cfg.places.map((p) => { L.circle([p.lat, p.lon], { radius: p.radius, color: '#6ccb5f', weight: 2, fillOpacity: 0.15 }).bindTooltip(esc(p.name), { permanent: cfg.places.length <= 30 }).addTo(m); return [p.lat, p.lon]; });
    if (pts.length) m.fitBounds(L.latLngBounds(pts).pad(0.2), { maxZoom: 16 }); else m.setView([20, 0], 2);
  };

  // ---------- settings ----------
  // The countries whose place names are kept here.
  const drawNames = async () => {
    const box = $('#tsNames', el);
    if (!box) return;
    if (S.me.person) {
      const on = (await api('GET', '/api/timeline/names/countries').catch(() => ({ countries: [] }))).countries.filter((c) => c.on);
      if (box.isConnected) box.innerHTML = `<div class="setting"><div class="txt"><b>${on.length ? on.map((c) => esc(tlCountry(c.id))).join(', ') : 'None yet'}</b><span>The owner of this RaidPilot picks the countries. Nobody sees which places you look up.</span></div></div>`;
      return;
    }
    const r = await api('GET', '/api/timeline/names/countries').catch((e) => ({ countries: [], problem: e.message }));
    if (!box.isConnected) return;
    const mb = (n) => (n >= 1e6 ? Math.round(n / 1e6) + ' MB' : 'under 1 MB');
    const all = r.countries.map((c) => ({ ...c, label: tlCountry(c.id) })).sort((a, b) => a.label.localeCompare(b.label));
    const on = all.filter((c) => c.on);
    const put = async (ids) => { try { await api('PUT', '/api/timeline/names/countries', { countries: ids }); } catch (e) { toast(e.message, 'bad'); } day = null; setTimeout(drawNames, 400); };
    box.innerHTML = `${on.map((c) => `<div class="setting"><div class="txt"><b>${esc(c.label)}</b><span>${c.here ? `${c.here.toLocaleString()} names, of ${esc(c.of)}` : c.busy ? 'Being fetched…' : 'Not here yet'}</span></div><button class="btn" data-drop="${c.id}">Remove</button></div>`).join('')}
      <div class="setting"><div class="txt"><b>Add a country</b><span>Fetched from GitHub in one piece, and again when there's a newer list.</span></div>
        <select class="inp" id="tsNC" style="flex:0 1 280px"><option value="">Choose…</option>${all.filter((c) => !c.on).map((c) => `<option value="${c.id}">${esc(c.label)} (${mb(c.size)})</option>`).join('')}</select></div>
      ${r.problem ? `<p class="small" style="color:var(--warn)">${esc(r.problem)}</p>` : ''}`;
    $('#tsNC', box).onchange = (e) => e.target.value && put([...on.map((c) => c.id), e.target.value]);
    $$('[data-drop]', box).forEach((b) => { b.onclick = () => put(on.map((c) => c.id).filter((id) => id !== b.dataset.drop)); });
    if (on.some((c) => !c.here && c.busy)) setTimeout(() => { if (!pg.dead && box.isConnected) drawNames(); }, 3000);
  };
  // Waze's own data: what's in the files, on a map, before anything is kept.
  const wazeFiles = async (files) => {
    const send = (check) => api('POST', '/api/timeline/waze' + (check ? '?check=1' : ''), undefined, text);
    let text = '', v;
    try { text = (await Promise.all(files.map((f) => f.text()))).join('\n\n'); v = await send(true); } catch (e) { return toast(e.message, 'bad'); }
    const n = (c, one, many) => `${c.toLocaleString()} ${c === 1 ? one : many}`;
    const old = v.untimed ? `<p class="small muted">${n(v.untimed, 'drive has', 'drives have')} no times in the file, so ${v.untimed === 1 ? 'it is' : 'they are'} left out.</p>` : '';
    const d = dialog(`<div class="body"><h3>${v.drives ? 'Is this where you drove?' : 'Nothing to add'}</h3>
      ${v.drives ? `<p class="muted" style="margin-top:0">${n(v.drives, 'drive', 'drives')} from ${tlDate(v.first)} to ${tlDate(v.last)}. ${v.fresh === 0 ? 'The Timeline has all of it already.' : v.fresh < v.points ? 'Times the Timeline already knows are left out.' : ''}</p><div id="twMap" class="tl-map tl-small"></div>` : ''}${old}</div>
      <div class="foot">${v.fresh ? '<button class="btn primary" id="twAdd">Add to the Timeline</button>' : ''}<button class="btn" data-close>${v.fresh ? 'Cancel' : 'Close'}</button></div>`);
    if ($('#twAdd', d.el)) $('#twAdd', d.el).onclick = async (e) => {
      e.target.disabled = true;
      try { await send(false); d.close(); toast(`${n(v.drives, 'drive', 'drives')} added`); day = null; monthKey = ''; await loadCfg(); drawSettings(); } catch (x) { e.target.disabled = false; toast(x.message, 'bad'); }
    };
    if (!v.drives) return;
    const m = await newMap($('#twMap', d.el)).catch(() => null);
    if (!m) return;
    const all = L.featureGroup(v.lines.map((l) => L.polyline(l, { color: '#60cdff', weight: 3, opacity: 0.8 }))).addTo(m);
    m.fitBounds(all.getBounds().pad(0.1), { maxZoom: 16 });
  };
  const drawSettings = () => {
    dropMap();
    showVisits = null;
    const keepName = (d) => (d === 0 ? 'Forever' : d % 365 === 0 ? (d / 365) + (d === 365 ? ' year' : ' years') : d + ' days');
    el.innerHTML = head + tabs() + `
      <h2>Your phone</h2>
      <div class="card"><p style="margin:0">In the RaidPilot app: menu → Clipboard sync → sign in to this hub, then turn on <b>Timeline recording</b> in the menu. It records about once a minute while you move and rarely while you're still, keeps points on the phone when it's offline, and sends them when it can. While a map app leads the way (Waze, Ungoogled Maps, Vela Maps and others), app 2.3 and newer records the drive closely, for no extra battery, and with Shizuku each trip says which app it was.</p>
        <p class="small muted" style="margin-bottom:0">${cfg.status?.lastUpload ? `Last sent ${ago(cfg.status.lastUpload)} by ${esc(cfg.status.lastDevice)}.` : 'Nothing sent yet.'} ${cfg.days} day${cfg.days === 1 ? '' : 's'} recorded${cfg.first ? `, from ${esc(cfg.first)}` : ''}.</p></div>
      ${awayRows(cfg.away)}
      <h2>Stays</h2>
      <div class="setting"><div class="txt"><b>A stay is</b><span>Staying within this distance of one spot for at least this long.</span></div>
        <input class="inp" type="number" id="tsR" min="30" max="500" value="${cfg.stayRadius}" style="width:90px" aria-label="Metres"> <span class="muted">metres for</span>
        <input class="inp" type="number" id="tsM" min="3" max="120" value="${cfg.stayMinutes}" style="width:80px" aria-label="Minutes"> <span class="muted">minutes</span></div>
      <h2>Names of shops, offices and other places</h2>
      <p class="muted" style="margin-top:0">${S.me.person ? '' : 'Pick the countries you go to. '}RaidPilot keeps the whole list for each here and looks a stay up in it, so nobody is asked about where you've been.</p>
      <div id="tsNames"><p class="muted">Loading…</p></div>
      ${cfg.suggestions ? `<div class="setting"><div class="txt"><b>Names from your map apps</b><span>${cfg.suggestions.toLocaleString()} place${cfg.suggestions === 1 ? '' : 's'} from the map app on your phone or from Google, offered as names for stays nearby.</span></div><button class="btn" id="tsForget">Forget them</button></div>` : ''}
      <p class="small muted">Place names © <a href="https://overturemaps.org" target="_blank" rel="noopener">Overture Maps Foundation</a> and its contributors. They can be out of date or a few doors off.</p>
      <div class="setting"><div class="txt"><b>Name stays by itself</b><span>A stay you haven't answered gets the likeliest name: by how close it is, what kind of place it is, how long and when you were there, and what you said before. It's marked Automatic. Off: names are only offered.</span></div>
        <label class="switch"><input type="checkbox" id="tsAuto" ${cfg.noAuto ? '' : 'checked'}></label></div>
      <h2>Drives from Waze</h2>
      <div class="setting"><div class="txt"><b>Bring in your past drives</b><span>Waze shows no other app where you've driven, but it lets many people <a href="https://support.google.com/waze/answer/9002354" target="_blank" rel="noopener noreferrer">download their data</a>, with the drives of about the last 3 months. It depends on the privacy law where you live. Unpack the ZIP with the password Waze gives you, then choose the files whose names begin with <b>account_activity</b>.</span></div>
        <label class="btn"><input type="file" id="tsWaze" class="hidden" accept=".csv,text/csv,text/plain" multiple>Choose files…</label></div>
      ${gglCard()}
      <h2>Privacy</h2>
      <div class="setting"><div class="txt"><b>Keep days for</b><span>Older days are deleted for good. Places are kept.</span></div>
        <select class="inp" id="tsK" style="flex:0 1 160px">${cfg.keepChoices.map((d) => `<option value="${d}" ${d === cfg.keepDays ? 'selected' : ''}>${keepName(d)}</option>`).join('')}</select></div>
      <div class="setting"><div class="txt"><b>Delete everything</b><span>Every recorded day, from the hub. Your saved places stay: they're the ones in Places. Points still waiting on the phone are sent later unless you turn Timeline off there.</span></div>
        <button class="btn danger" id="tsAll">Delete everything</button></div>
      <h2>Map</h2>
      <div class="setting"><div class="txt"><b>Map tile address</b><span>Where the map pictures come from. The tile server sees the areas you look at and this hub's address, never your points. OpenStreetMap unless changed.</span></div>
        <input class="inp mono" id="tsT" value="${esc(cfg.customTiles ? cfg.tileUrl : '')}" placeholder="${esc(cfg.tileUrl)}" style="flex:1 1 320px;min-width:0"></div>
      <div class="setting"><div class="txt"><b>Map credit</b><span>Shown in the corner of the map, as the tile server asks.</span></div>
        <input class="inp" id="tsA" value="${esc(cfg.customTiles ? cfg.attribution : '')}" placeholder="${esc(cfg.attribution)}" style="flex:1 1 320px;min-width:0"></div>
      <div class="row" style="margin-top:12px"><button class="btn primary" id="tsSave">Save</button></div>`;
    wireTabs();
    awayWire(el, cfg.away, (a) => { cfg.away = a; day = null; drawSettings(); });
    $('#tsSave').onclick = async () => {
      try {
        const r = await api('PUT', '/api/timeline/settings', { tileUrl: $('#tsT').value.trim(), attribution: $('#tsA').value.trim(), keepDays: +$('#tsK').value, stayRadius: +$('#tsR').value, stayMinutes: +$('#tsM').value, noAuto: !$('#tsAuto').checked });
        Object.assign(cfg, r); day = null; toast('Saved'); drawSettings();
      } catch (e) { toast(e.message, 'bad'); }
    };
    drawNames();
    $('#tsWaze').onchange = async (e) => { const fs = [...e.target.files]; e.target.value = ''; if (fs.length) await wazeFiles(fs); };
    $('#tsGoogle').onchange = async (e) => { const fs = [...e.target.files]; e.target.value = ''; if (fs.length) await gglFiles(fs, newMap, async () => { day = null; monthKey = ''; await loadCfg(); if (!pg.dead && tab === 'settings') drawSettings(); }); };
    if ($('#tsForget')) $('#tsForget').onclick = async () => { await api('DELETE', '/api/timeline/suggestions'); day = null; await loadCfg(); drawSettings(); };
    $('#tsAll').onclick = async () => {
      if (!(await confirmBox('Delete the whole timeline?', 'Every recorded day is deleted from the hub. Your saved places stay. This can\'t be undone, except from a backup.', 'Delete everything', true))) return;
      await api('DELETE', '/api/timeline'); toast('Deleted'); monthKey = ''; day = null; await loadCfg(); drawSettings();
    };
  };

  const refresh = async () => { await loadDay(); if (!pg.dead && tab === 'day') await drawDay(); };
  const draw = async () => {
    if (pg.dead) return;
    if (!cfg) await loadCfg();
    if (tab === 'places') return drawPlaces();
    if (tab === 'settings') return drawSettings();
    if (!day) await loadDay();
    await drawDay();
  };
  // Points that come in show by themselves. While you're looking at some, a line says so instead.
  const looking = () => tab !== 'day' || date !== today || !day || !cfg;
  const news = async () => {
    if (looking() || $('.backdrop')) return;
    const c = await api('GET', '/api/timeline').catch(() => null);
    if (!c || pg.dead || looking() || !$('#tlSent')) return;
    if (c.status?.lastUpload === cfg.status?.lastUpload) { $('#tlSent').textContent = sent(); return; }
    const show = async () => { await loadCfg(); await refresh(); };
    if (pick < 0 && !openPts.size && !$('.tl-pop') && !$('.backdrop')) return show();
    $('#tlSent').innerHTML = 'New points have come in. <button class="btn sm primary">Show them</button>';
    $('#tlSent button').onclick = show;
  };
  every(pg, 15000, news);
  pg.timers.push(setTimeout(news, 4000)); // the app sends what it has when it opens this page
  await draw();
}

const LOG_NAMES = { documents: 'Documents', homenet: 'Home network', places: 'Places', phoneapps: 'Phone apps', hub: 'Hub', auth: 'Sign-in', http: 'Requests', firewall: 'Firewall', backup: 'Backups', clipboard: 'Clipboard', guard: 'Ransomware alert', public: 'Public page', 'unraid-api': 'Unraid API', dialdeck: 'DialDeck', arrdeck: 'ArrDeck', podcasts: 'Podcasts', office: 'Office', pdfcraft: 'PdfCraft', links: 'Reader & Links', timeline: 'Timeline', pctools: 'Tools', drop: 'Drop', immich: 'Immich', privacy: 'Phone privacy' };
const logName = (s) => LOG_NAMES[s] || S.me.apps.find((a) => a.id === s)?.name || (s.startsWith('unraid:') ? 'Unraid ' + s.slice(7) : s);
const LV = { error: 'ERR', warn: 'WARN', info: 'INFO', debug: 'DBG' };
function logTime(t) {
  const d = new Date(t); if (isNaN(d) || d.getFullYear() < 2000) return '';
  const hms = d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false });
  return d.toDateString() === new Date().toDateString() ? hms : d.toLocaleDateString([], { month: 'short', day: 'numeric' }) + ' ' + hms;
}
const logRow = (e) => `<div class="lg-row lv-${e.lvl}"><time>${logTime(e.t)}</time><span class="lv">${LV[e.lvl] || ''}</span><span class="src">${esc(logName(e.src))}</span><span class="msg">${esc(e.msg)}</span></div>`;

async function pageLogs(el, pg, preset) {
  const direct = preset === 's61';
  const v = { tab: direct ? 's61' : 'hub', srcs: preset && !direct ? [preset] : [], min: 'debug', q: '', live: true, entries: [], sources: [], debug: false, unraid: null, file: '/var/log/syslog', lines: 2000, uq: '', umin: 'debug', ulines: null, tl: null };
  let es = null, last = 0, follow = true;
  pg.onLeave = () => es?.close();
  const qs = (o) => Object.entries(o).filter(([, x]) => x !== '' && x != null).map(([k, x]) => k + '=' + encodeURIComponent(x)).join('&');
  const filt = () => ({ src: v.srcs.join(','), min: v.min, q: v.q });

  async function loadHub() {
    const r = await api('GET', '/api/logs?' + qs({ ...filt(), limit: 2000 }));
    v.entries = r.entries; v.sources = r.sources; v.debug = r.debug; v.unraidSrc = r.unraid;
    last = r.entries.length ? r.entries[r.entries.length - 1].n : 0;
    connect();
  }
  function connect() {
    es?.close(); es = null;
    if (!v.live || v.tab !== 'hub') return;
    es = new EventSource('/api/logs/stream?' + qs({ ...filt(), after: last }));
    es.onmessage = (m) => {
      const e = JSON.parse(m.data); if (e.n <= last) return; last = e.n;
      v.entries.push(e); if (v.entries.length > 3000) v.entries.splice(0, v.entries.length - 3000);
      const box = $('#lgView', el); if (!box || v.tab !== 'hub') return;
      box.insertAdjacentHTML('beforeend', logRow(e));
      while (box.childElementCount > 3000) box.firstElementChild.remove();
      if (follow) box.scrollTop = box.scrollHeight;
      $('#lgCount', el) && ($('#lgCount', el).textContent = v.entries.length + ' lines');
    };
  }
  async function loadUnraid() {
    v.unraid = await api('GET', '/api/logs/unraid');
    if (v.unraid.files.length && !v.unraid.files.some((f) => f.path === v.file)) v.file = v.unraid.files[0].path;
  }
  async function loadFile() {
    v.ulines = null; draw();
    try { v.ulines = (await api('GET', '/api/logs/unraid/file?' + qs({ path: v.file, lines: v.lines, parse: 1 }))).entries; }
    catch (e) { v.ulines = []; v.uerr = e.message; }
    draw();
  }
  async function loadTimeline() {
    v.tl = null; draw();
    const [hub, un] = await Promise.all([
      api('GET', '/api/logs?' + qs({ min: v.min, q: v.q, limit: 3000 })),
      v.unraid?.files.length ? api('GET', '/api/logs/unraid/file?' + qs({ path: v.file, lines: v.lines, parse: 1 })).catch(() => ({ entries: [] })) : { entries: [] },
    ]);
    const rank = { debug: 0, info: 1, warn: 2, error: 3 }, words = v.q.toLowerCase().split(/\s+/).filter(Boolean);
    const ok = (e) => rank[e.lvl] >= rank[v.min] && words.every((w) => (e.src + ' ' + e.msg).toLowerCase().includes(w));
    v.tl = [...hub.entries, ...un.entries.filter(ok)].sort((a, b) => new Date(a.t) - new Date(b.t)).slice(-3000);
    draw();
  }

  const levelSel = (id, cur) => `<select class="inp" id="${id}" style="width:auto" aria-label="Level">${[['debug', 'Everything'], ['info', 'Info and up'], ['warn', 'Warnings and errors'], ['error', 'Errors only']].map(([k, t]) => `<option value="${k}" ${cur === k ? 'selected' : ''}>${t}</option>`).join('')}</select>`;
  const fileSel = () => `<select class="inp" id="lgFile" style="width:auto;max-width:260px" aria-label="Unraid log">${v.unraid.files.map((f) => `<option value="${esc(f.path)}" ${f.path === v.file ? 'selected' : ''}>${esc(f.name)} · ${bytes(f.size)}</option>`).join('')}</select>
    <select class="inp" id="lgLines" style="width:auto" aria-label="Lines">${[500, 2000, 10000].map((n) => `<option value="${n}" ${v.lines === n ? 'selected' : ''}>Last ${n.toLocaleString()} lines</option>`).join('')}</select>`;
  const unraidHelp = () => `<div class="card"><b>Unraid's logs aren't connected yet</b><p class="muted small" style="margin:6px 0 0">Either way works (the first is quicker and needs no API key):</p>
    <ol class="muted small" style="margin:6px 0 0;padding-left:18px"><li>In the container settings (Docker → S71-Hub → Edit), set <b>Unraid logs</b> to <code>/var/log</code>. It is mapped read-only to <code>/unraid-logs</code>.</li>
    <li>Or set <b>UNRAID_URL</b> and <b>UNRAID_API_KEY</b>, the same ones Dashboard uses.</li></ol>${v.unraid?.error ? `<p class="dim small" style="margin:8px 0 0">${esc(v.unraid.error)}</p>` : ''}</div>`;

  function draw() {
    const srcs = v.sources.slice().sort((a, b) => logName(a.src).localeCompare(logName(b.src)));
    const errs = srcs.reduce((n, s) => n + s.errors, 0);
    let body = '';
    if (v.tab === 'hub') {
      body = `<div class="chips lg-srcs" style="margin:0 0 10px">
          <button class="chip ${v.srcs.length ? '' : 'on'}" data-src="">All${errs ? ` <b class="lg-n">${errs}</b>` : ''}</button>
          ${srcs.map((s) => `<button class="chip ${v.srcs.includes(s.src) ? 'on' : ''}" data-src="${esc(s.src)}" title="Last day: ${s.count} lines, ${s.warnings} warnings, ${s.errors} errors">${esc(logName(s.src))}${s.errors ? ` <b class="lg-n">${s.errors}</b>` : s.warnings ? ` <b class="lg-n w">${s.warnings}</b>` : ''}</button>`).join('')}</div>
        <div class="row lg-bar">${levelSel('lgMin', v.min)}<input class="inp" id="lgQ" type="search" placeholder="Search" value="${esc(v.q)}" style="flex:1;min-width:140px">
          <button class="btn" id="lgLive" aria-pressed="${v.live}">${v.live ? 'Pause' : 'Go live'}</button><button class="btn" id="lgCopy">Copy</button></div>
        <div class="lg-view" id="lgView">${v.entries.map(logRow).join('') || '<p class="dim small" style="padding:12px">Nothing matches.</p>'}</div>
        <div class="row" style="margin-top:6px"><span class="dim small" id="lgCount">${v.entries.length} lines</span><div style="flex:1"></div>${v.live ? '<span class="pill ok">Live</span>' : '<span class="pill">Paused</span>'}</div>
        <div class="setting" style="margin-top:14px"><div class="txt"><b>Detailed logging</b><span>Also log every request and each clipboard item (kind and size, never the text). Turn it on while chasing a problem, then off: it fills the log quickly.</span></div>
          <label class="switch"><input type="checkbox" id="lgDebug" ${v.debug ? 'checked' : ''} aria-label="Detailed logging"></label></div>`;
    } else if (v.tab === 's61') {
      body = '<section id="s61Logs"></section>';
    } else if (!v.unraid) {
      body = '<p><span class="spin"></span></p>';
    } else if (!v.unraid.files.length) {
      body = unraidHelp();
    } else if (v.tab === 'unraid') {
      const rank = { debug: 0, info: 1, warn: 2, error: 3 }, words = v.uq.toLowerCase().split(/\s+/).filter(Boolean);
      const rows = (v.ulines || []).filter((e) => rank[e.lvl] >= rank[v.umin] && words.every((w) => e.msg.toLowerCase().includes(w)));
      body = `<div class="row lg-bar">${fileSel()}${levelSel('lgUMin', v.umin)}<input class="inp" id="lgUQ" type="search" placeholder="Search" value="${esc(v.uq)}" style="flex:1;min-width:140px"><button class="btn" id="lgReload">Refresh</button></div>
        <div class="lg-view" id="lgView">${v.ulines == null ? '<p style="padding:12px"><span class="spin"></span></p>' : rows.map(logRow).join('') || `<p class="dim small" style="padding:12px">${esc(v.uerr || 'Nothing matches.')}</p>`}</div>
        <p class="dim small">${v.ulines ? rows.length + ' of ' + v.ulines.length + ' lines · ' : ''}Read from ${v.unraid.source === 'mount' ? "Unraid's /var/log (mapped read-only)" : 'the Unraid API'}.</p>`;
    } else {
      body = `<div class="row lg-bar"><span class="muted small">Hub, apps and</span>${fileSel()}${levelSel('lgMin', v.min)}<input class="inp" id="lgQ" type="search" placeholder="Search" value="${esc(v.q)}" style="flex:1;min-width:140px"><button class="btn" id="lgReload">Refresh</button></div>
        <div class="lg-view" id="lgView">${v.tl == null ? '<p style="padding:12px"><span class="spin"></span></p>' : v.tl.map(logRow).join('') || '<p class="dim small" style="padding:12px">Nothing matches.</p>'}</div>
        <p class="dim small">${v.tl ? v.tl.length + ' lines · ' : ''}Everything in time order, to see what Unraid was doing when a hub service had trouble (and the other way round).</p>`;
    }
    el.innerHTML = `
      <div class="row" style="align-items:flex-start;flex-wrap:wrap"><div style="flex:1;min-width:240px"><h1>Logs</h1><p class="sub">The hub, its services and apps, and Unraid, in one place. Passwords, keys and tokens are masked.</p></div>
        <a class="btn primary" href="/api/logs/bundle" download>Download troubleshooting bundle</a></div>
      <div class="arr-tabs lg-tabs" role="tablist">${[['hub', 'Hub & apps'], ['s61','S61'], ['unraid', 'Unraid'], ['timeline', 'Timeline']].map(([k, t]) => `<button role="tab" aria-selected="${v.tab === k}" class="${v.tab === k ? 'on' : ''}" data-tab="${k}">${t}</button>`).join('')}</div>
      ${body}`;
    wire();
    if(v.tab==="s61") s61Panel($("#s61Logs",el),pg);
    const box = $('#lgView', el);
    if (box) { box.scrollTop = box.scrollHeight; box.onscroll = () => { follow = box.scrollTop + box.clientHeight >= box.scrollHeight - 30; }; }
  }

  let qTimer;
  function wire() {
    $$('[data-tab]', el).forEach((b) => { b.onclick = async () => {
      v.tab = b.dataset.tab; es?.close(); draw();
      if(v.tab==="s61")return;
      if (v.tab === 'hub') { await loadHub(); draw(); return; }
      if (!v.unraid) { await loadUnraid(); draw(); }
      if (!v.unraid.files.length) return;
      if (v.tab === 'unraid') loadFile(); else loadTimeline();
    }; });
    $$('[data-src]', el).forEach((b) => { b.onclick = async () => {
      const s = b.dataset.src;
      v.srcs = !s ? [] : v.srcs.includes(s) ? v.srcs.filter((x) => x !== s) : [...v.srcs, s];
      history.replaceState(null, '', '#/logs' + (v.srcs.length === 1 ? '/' + v.srcs[0] : ''));
      await loadHub(); draw();
    }; });
    const reHub = async () => { v.tab === 'hub' ? (await loadHub(), draw()) : loadTimeline(); };
    $('#lgMin', el) && ($('#lgMin', el).onchange = (e) => { v.min = e.target.value; reHub(); });
    $('#lgQ', el) && ($('#lgQ', el).oninput = (e) => { v.q = e.target.value; clearTimeout(qTimer); qTimer = setTimeout(async () => { await reHub(); const q = $('#lgQ', el); if (q) { q.focus(); q.setSelectionRange(q.value.length, q.value.length); } }, 350); });
    $('#lgLive', el) && ($('#lgLive', el).onclick = async () => { v.live = !v.live; if (v.live) await loadHub(); else es?.close(); draw(); });
    $('#lgCopy', el) && ($('#lgCopy', el).onclick = async () => {
      const t = v.entries.map((e) => `${new Date(e.t).toISOString()} ${e.lvl.toUpperCase()} [${e.src}] ${e.msg}`).join('\n');
      try { await navigator.clipboard.writeText(t); toast(`Copied ${v.entries.length} lines`); } catch { toast('The browser did not allow copying', 'bad'); }
    });
    $('#lgDebug', el) && ($('#lgDebug', el).onchange = async (e) => { try { v.debug = (await api('PUT', '/api/logs/settings', { debug: e.target.checked })).debug; toast(v.debug ? 'Detailed logging on' : 'Detailed logging off'); } catch (x) { toast(x.message, 'bad'); e.target.checked = !e.target.checked; } });
    $('#lgFile', el) && ($('#lgFile', el).onchange = (e) => { v.file = e.target.value; v.tab === 'unraid' ? loadFile() : loadTimeline(); });
    $('#lgLines', el) && ($('#lgLines', el).onchange = (e) => { v.lines = Number(e.target.value); v.tab === 'unraid' ? loadFile() : loadTimeline(); });
    $('#lgReload', el) && ($('#lgReload', el).onclick = () => (v.tab === 'unraid' ? loadFile() : loadTimeline()));
    $('#lgUMin', el) && ($('#lgUMin', el).onchange = (e) => { v.umin = e.target.value; draw(); });
    $('#lgUQ', el) && ($('#lgUQ', el).oninput = (e) => { v.uq = e.target.value; clearTimeout(qTimer); qTimer = setTimeout(() => { draw(); const q = $('#lgUQ', el); q.focus(); q.setSelectionRange(q.value.length, q.value.length); }, 250); });
  }

  if(!direct)await loadHub();
  draw();
  every(pg, 30000, async () => { if (v.tab === 'hub') { try { v.sources = (await api('GET', '/api/logs?limit=1')).sources; } catch {} } });
}

// ---------------------------------------------------------------- one-time codes, on every page
// A code copied or received on another device (a text message on the phone) pops up at the
// bottom right of any hub page, with Copy code, and stays until copied or closed, like the
// Windows app's notification. When the hub is in the background, the browser's own notification
// shows it too (once allowed), unless the RaidPilot app for Windows runs on this same PC, which
// already shows it.
// Which items pop up is this browser's choice (Clipboard page, "This browser"): codes on, text
// and pictures off unless turned on.
const Codes = {
  d: { devices: [], you: '', yourAddr: '' }, es: null, items: new Map(), retry: null,
  kinds: [['otp', 'One-time codes', 'With Copy code, until copied or closed. On a touch screen, tap next to it or swipe it away.'], ['text', 'Text', 'Closes by itself after 15 seconds.'], ['image', 'Pictures', 'Closes by itself after 15 seconds.']],
  on(k) { const v = localStorage.getItem('s71.pop.' + k); return v === null ? k === 'otp' : v === '1'; },
  set(k, on) { localStorage.setItem('s71.pop.' + k, on ? '1' : '0'); },
  auto() { return localStorage.getItem('s71.clip.auto') === '1'; },
  setAuto(on) { localStorage.setItem('s71.clip.auto', on ? '1' : '0'); },
  // Puts what arrived on this computer's clipboard, if that's on and the page has the focus.
  async autoCopy(it) {
    if (!this.auto() || it.kind === 'image' || this.appHere() || !document.hasFocus()) return false;
    try { await navigator.clipboard.writeText(it.kind === 'otp' ? it.code : it.text); } catch { return false; }
    toast(it.kind === 'otp' ? `Code from ${it.from} copied` : `Copied from ${it.from}: paste it anywhere`);
    return true;
  },
  start() {
    if (this.es || (S.me.person && !S.me.clip.enabled)) return;
    const es = (this.es = new EventSource('/api/clip/stream'));
    es.addEventListener('hello', (e) => { Object.assign(this.d, JSON.parse(e.data)); Signins.load(); });
    es.addEventListener('signin-request', (e) => Signins.show(JSON.parse(e.data)));
    es.addEventListener('signin-done', (e) => Signins.close(JSON.parse(e.data).id));
    es.addEventListener('devices', (e) => { this.d.devices = JSON.parse(e.data); });
    es.addEventListener('clip', async (e) => {
      const it = JSON.parse(e.data);
      if (it.fromId === this.d.you) return;
      if (await this.autoCopy(it)) return;
      if (this.on(it.kind)) this.show(it);
    });
    es.addEventListener('delete', (e) => { const { id } = JSON.parse(e.data); for (const k of [...this.items.keys()]) if (!id || k === id) this.close(k); });
    es.onerror = () => { // sync off on the hub (403) or the hub restarting: try again in a while
      if (es.readyState === EventSource.CLOSED) { this.es = null; clearTimeout(this.retry); this.retry = setTimeout(() => this.start(), 60000); }
    };
  },
  // The RaidPilot app for Windows, connected from this browser's address: it shows the code itself.
  appHere() { return (this.d.devices || []).some((x) => x.app && x.kind === 'windows' && x.addr && x.addr === this.d.yourAddr); },
  spaced: (c) => (c.length === 6 ? c.slice(0, 3) + ' ' + c.slice(3) : c.length === 8 ? c.slice(0, 4) + ' ' + c.slice(4) : c),
  box() { let b = $('#codes'); if (!b) { b = document.createElement('div'); b.id = 'codes'; b.setAttribute('aria-live', 'assertive'); document.body.appendChild(b); } return b; },
  show(it) {
    if (this.items.has(it.id)) return;
    const el = document.createElement('div');
    el.className = 'code-pop';
    el.setAttribute('role', 'alert');
    const ask = 'Notification' in window && Notification.permission === 'default' && !this.appHere();
    const otp = it.kind === 'otp', img = it.kind === 'image';
    const short = (t) => esc(t.length > 90 ? t.slice(0, 89) + '…' : t);
    el.innerHTML = `<div class="hd">${icon(otp ? 'key' : img ? 'image' : 'clip', 16)}<b>${otp ? 'One-time code delivered' : img ? 'Picture from ' + esc(it.from) : 'Copied on ' + esc(it.from)}</b><button class="x" aria-label="Close">×</button></div>
      ${otp ? `<div class="cd">${esc(this.spaced(it.code))}</div><div class="fr">From ${esc(it.from)} · ${short(it.text)}</div>`
        : img ? `<img class="pic" src="/api/clip/image/${encodeURIComponent(it.id)}" alt=""><div class="fr">${short(it.text)}</div>`
        : `<div class="tx">${short(it.text)}</div>`}
      ${img ? `<a class="btn primary cp" href="#/clipboard">Open the Clipboard page</a>` : `<button class="btn primary cp">${otp ? 'Copy code' : 'Copy'}</button>`}
      ${otp && ask ? '<button class="btn link sm al">Also notify me when the hub is in the background</button>' : ''}`;
    $('.x', el).onclick = () => this.close(it.id);
    $('.cp', el).onclick = img ? () => this.close(it.id) : () => this.copy(it.id);
    if ($('.al', el)) $('.al', el).onclick = () => this.allow();
    this.box().appendChild(el);
    this.swipe(el, () => this.close(it.id));
    const left = Math.max(5000, new Date(it.expires) - Date.now());
    // Codes stay until copied, closed or expired; text and pictures close by themselves.
    this.items.set(it.id, { it, el, timer: setTimeout(() => this.close(it.id), otp ? left : 15000) });
    setTimeout(() => this.outside(), 500); // not at once: a tap already on its way isn't meant for it
    if (otp && (document.visibilityState === 'hidden' || !document.hasFocus())) this.notify(it);
  },
  // On a touch screen a tap next to the pop-up closes it, also over an app that's shown in the page:
  // a clear sheet lies under the pop-ups while there are any. The code stays on the Clipboard page.
  // With a mouse nothing changes: a click elsewhere in a page shouldn't lose a code.
  outside() {
    let s = $('#codesOut');
    if (!this.items.size || !matchMedia('(pointer: coarse)').matches) return void s?.remove();
    if (s) return;
    s = document.createElement('div'); s.id = 'codesOut';
    s.onclick = () => { for (const k of [...this.items.keys()]) this.close(k); };
    document.body.appendChild(s);
  },
  // Pushed to the left or right with a finger, a pop-up goes away.
  swipe(el, gone) {
    let x0 = 0, y0 = 0, at = 0, on = false, id = null;
    el.addEventListener('pointerdown', (e) => { if (e.pointerType === 'mouse' || id !== null) return; id = e.pointerId; x0 = e.clientX; y0 = e.clientY; at = e.timeStamp; on = false; });
    el.addEventListener('pointermove', (e) => {
      if (e.pointerId !== id) return;
      const dx = e.clientX - x0;
      if (!on && Math.abs(dx) > 10 && Math.abs(dx) > Math.abs(e.clientY - y0)) { on = true; el.setPointerCapture(id); el.style.transition = 'none'; }
      if (on) { el.style.transform = `translateX(${dx}px)`; el.style.opacity = Math.max(0.2, 1 - Math.abs(dx) / el.offsetWidth); }
    });
    const end = (e) => {
      if (e.pointerId !== id) return;
      id = null;
      if (!on) return;
      const dx = e.clientX - x0, fast = Math.abs(dx) / Math.max(1, e.timeStamp - at) > 0.5;
      el.style.transition = 'transform .16s ease-out, opacity .16s ease-out';
      if (e.type === 'pointerup' && (Math.abs(dx) > el.offsetWidth * 0.3 || (fast && Math.abs(dx) > 30))) {
        el.style.transform = `translateX(${dx < 0 ? '-110vw' : '110vw'})`; el.style.opacity = 0; setTimeout(gone, 160);
      } else { el.style.transform = ''; el.style.opacity = ''; }
    };
    el.addEventListener('pointerup', end); el.addEventListener('pointercancel', end);
  },
  async copy(id) {
    const c = this.items.get(id); if (!c) return false;
    try {
      await navigator.clipboard.writeText(c.it.kind === 'otp' ? c.it.code : c.it.text);
      $('.cp', c.el).textContent = 'Copied'; $('.cp', c.el).disabled = true;
      setTimeout(() => this.close(id), 1200);
      return true;
    } catch { $('.cp', c.el).focus(); return false; }
  },
  close(id) { const c = this.items.get(id); if (!c) return; clearTimeout(c.timer); c.el.remove(); this.items.delete(id); this.outside(); this.unnotify(id); },
  async allow() {
    try { await Notification.requestPermission(); } catch {}
    $$('.code-pop .al').forEach((b) => b.remove());
    if (Notification.permission === 'granted') toast('Codes will also show as notifications when the hub is in the background');
  },
  async notify(it) {
    if (!('Notification' in window) || Notification.permission !== 'granted' || this.appHere()) return;
    const opts = { body: `One-time code from ${it.from}. Click to copy it.`, tag: 'code-' + it.id, requireInteraction: true, icon: '/assets/icon.png', data: { id: it.id } };
    try {
      const reg = navigator.serviceWorker && (await navigator.serviceWorker.getRegistration());
      if (reg) { await reg.showNotification('Code ' + this.spaced(it.code), opts); return; }
      const n = new Notification('Code ' + this.spaced(it.code), opts);
      n.onclick = () => { window.focus(); n.close(); this.copy(it.id); };
    } catch {}
  },
  async unnotify(id) {
    try { const reg = navigator.serviceWorker && (await navigator.serviceWorker.getRegistration()); if (reg) (await reg.getNotifications({ tag: 'code-' + id })).forEach((n) => n.close()); } catch {}
  },
};
// Sign-in requests from a new browser (login.go). Every request needs an explicit decision. They
// come over the live connection; when that's off (clipboard sync off), the list is checked.
const Signins = {
  items: new Map(),
  trusted: false,
  start() {
    this.load();
    setInterval(() => { if (!document.hidden && Codes.es?.readyState !== EventSource.OPEN) this.load(); }, 10000);
  },
  async load() {
    try {
      const d = await api('GET', '/api/login/requests');
      if (this.trusted !== !!d.trusted) {
        for (const id of this.items.keys()) this.close(id);
        this.trusted = !!d.trusted;
      }
      const ids = new Set(d.pending.map((q) => q.id));
      for (const id of [...this.items.keys()]) if (!ids.has(id)) this.close(id);
      d.pending.forEach((q) => this.show(q));
    } catch {}
  },
  show(q) {
    if (this.items.has(q.id) || q.qr) return;
    const el = document.createElement('div');
    el.className = 'code-pop signin-pop';
    // This marker only selects a UI. The server verifies the phone's signed answer.
    const phone = / S71HubApp\/\S+ \(approve\) \(review\)/.test(navigator.userAgent);
    const quick = this.trusted;
    const number = !phone && !quick;
    el.setAttribute('role', 'alertdialog');
    el.innerHTML = `<div class="hd">${icon('key', 16)}<b>Someone wants to sign in</b><button class="x" aria-label="Close">×</button></div>
      <div class="who"><b style="color:#fff">${esc(q.device)}</b> · ${esc(q.ip)}${q.where ? ' (' + esc(q.where) + ')' : ''}</div>
      <div class="fr">${q.site ? 'It\'s to open ' + esc(q.site) + '. ' : ''}${number ? 'Type the number on the new screen to approve.' : 'Only approve if you just requested access from this device and address.'}</div>
      <div class="row2">${number ? '<input class="inp" inputmode="numeric" maxlength="2" placeholder="00" aria-label="Number on the new screen">' : ''}<button class="btn primary ok">${phone ? 'Review on phone' : 'Approve'}</button><button class="btn no">Turn down</button></div>`;
    const inp = $('.inp', el);
    const send = async (yes) => {
      if (yes && phone) {
        location.href = 's71hub:review?request=' + encodeURIComponent(q.id);
        return;
      }
      if (yes && number && !/^\d{2}$/.test(inp.value.trim())) { inp.focus(); toast('Type the two-digit number from the new screen', 'bad'); return; }
      $$('button', el).forEach((b) => { b.disabled = true; });
      try { const r = await api('POST', '/api/login/requests/' + encodeURIComponent(q.id), { answer: yes ? 'approve' : 'decline', code: inp?.value.trim() || '', quick: yes && quick }); toast(r.result === 'Approved' ? 'Approved: that device is signing in' : r.result); }
      catch (e) { toast(e.message, 'bad'); this.load(); }
      this.close(q.id);
    };
    $('.x', el).onclick = () => this.close(q.id);
    $('.ok', el).onclick = () => send(true);
    $('.no', el).onclick = () => send(false);
    if (inp) inp.onkeydown = (e) => { if (e.key === 'Enter') send(true); };
    Codes.box().appendChild(el);
    this.items.set(q.id, { el, timer: setTimeout(() => this.close(q.id), Math.max(1000, q.expires - Date.now())) });
    if (document.visibilityState === 'hidden' && 'Notification' in window && Notification.permission === 'granted') {
      try { new Notification('Someone wants to sign in to the hub', { body: q.device + ' · ' + q.ip, tag: 'signin-' + q.id, icon: '/assets/icon.png' }); } catch {}
    }
  },
  close(id) { const c = this.items.get(id); if (!c) return; clearTimeout(c.timer); c.el.remove(); this.items.delete(id); },
};

// A notification was clicked: the hub is in front now, so copy the code (or point at the button).
navigator.serviceWorker?.addEventListener('message', (e) => { if (e.data?.type === 's71-code') Codes.copy(e.data.id); });

// Installed versions already identify themselves in the WebView. This also
// reaches older clients when they open the updated hub for the first time.
function watchAndroidUpdates() {
  const installed = / S71HubApp\/(\d+(?:\.\d+){1,2})\b/.exec(navigator.userAgent)?.[1];
  if (!installed) return;
  let last = 0;
  async function check() {
    if (document.hidden || Date.now() - last < 600000 || $('.backdrop')) return;
    last = Date.now();
    try {
      const item = (await api('GET', '/api/downloads'))['shelf-android'];
      if (!item?.code || !/^\d+(?:\.\d+){1,2}$/.test(item.version)) return;
      const a = installed.split('.').map(Number), b = item.version.split('.').map(Number);
      const difference = [0,1,2].map(i => (b[i] || 0) - (a[i] || 0)).find(x => x);
      if (!(difference > 0) || document.hidden || $('.backdrop')) return;
      const key = 'raidpilot-update-' + item.code;
      if (Date.now() - Number(localStorage.getItem(key) || 0) < 86400000) return;
      const d = dialog(`<div class="body"><h3>RaidPilot ${esc(item.version)} is available</h3>
        <p>You have ${esc(installed)}. Open the downloaded APK and confirm Update in Android. Keep the installed app and its data.</p></div>
        <div class="foot"><a class="btn primary" href="/api/downloads/shelf-android" download>Download update</a>
        <button class="btn" data-close>Later</button></div>`);
      $('a',d.el).onclick = () => setTimeout(d.close, 100);
      localStorage.setItem(key,String(Date.now()));
    } catch { /* A failed update check must not interrupt the hub. */ }
  }
  check();
  setInterval(check,600000);
  document.addEventListener('visibilitychange',check);
}

function drawerSurface(el) {
  if (!el || !el.closest('main') || document.querySelector('dialog[open], [aria-modal="true"], .backdrop, .modal:not([hidden])') ||
      window.visualViewport?.scale > 1.01 || !window.getSelection()?.isCollapsed) return false;
  const blocked = 'input, textarea, select, option, label, button, a, audio, video, iframe, canvas, object, embed, [contenteditable], [draggable=true], [role=slider], [role=scrollbar], [role=textbox], [role=spinbutton], [role=button], [role=switch], [role=application], [role=dialog], .leaflet-container, .tl-mapbox, .maplibregl-map, .mapboxgl-map, .CodeMirror, .monaco-editor, [data-no-drawer]';
  if (el.closest(blocked) || document.activeElement?.closest('input, textarea, select, [contenteditable], [role=textbox]')) return false;
  for (let node = el; node; node = node.parentElement) {
    const css = getComputedStyle(node);
    if (node.isContentEditable || css.touchAction === 'none' || css.touchAction.includes('pan-x') ||
        (node.scrollWidth > node.clientWidth + 1 && /auto|scroll/.test(css.overflowX))) return false;
  }
  return true;
}

// The Android wrapper handles its own drawer and receives system Back cancellation.
function installDrawerSwipe() {
  if (document.documentElement.classList.contains('in-app')) return;
  const small = matchMedia('(max-width: 860px)');
  let start = null;
  const cancel = () => { start = null; };
  const free = () => small.matches && !document.hidden && !document.body.classList.contains('menu-open');
  document.addEventListener('touchstart', (e) => {
    cancel();
    if (!free() || e.touches.length !== 1 || e.defaultPrevented) return;
    const t = e.touches[0];
    if (t.clientX < 0 || t.clientX >= 24 || t.touchType === 'stylus' || !drawerSurface(e.target)) return;
    start = { id: t.identifier, x: t.clientX, y: t.clientY, time: e.timeStamp, target: e.target, url: location.href };
  }, { passive: true, capture: true });
  const check = (e) => {
    if (!start) return;
    const end = e.type === 'touchend', t = end ? e.changedTouches[0] : e.touches[0];
    if (!free() || e.defaultPrevented || !t || t.identifier !== start.id || e.touches.length !== (end ? 0 : 1)
        || e.timeStamp - start.time >= 500 || start.url !== location.href) return cancel();
    const dx = t.clientX - start.x, dy = Math.abs(t.clientY - start.y);
    if (Math.max(Math.abs(dx), dy) >= 8 && dx <= 2 * dy) return cancel();
    if (end) {
      const open = dx >= 60 && start.target.isConnected && drawerSurface(start.target);
      cancel();
      if (open) {
        if (e.cancelable) e.preventDefault();
        document.body.classList.add('menu-open');
      }
    }
  };
  document.addEventListener('touchmove', check, { passive: true, capture: true });
  document.addEventListener('touchend', check, { passive: false });
  document.addEventListener('touchcancel', cancel, { passive: true, capture: true });
  window.addEventListener('blur', cancel);
  window.addEventListener('hashchange', cancel);
  document.addEventListener('visibilitychange', cancel);
}

// ---------------------------------------------------------------- boot
(async () => {
  try { await loadMe(); } catch (e) { $('#main').innerHTML = `<div class="page"><div class="err">${esc(e.message)}</div></div>`; return; }
  Nav.watch();
  $('#menuBtn').onclick = () => document.body.classList.toggle('menu-open');
  $('#findBtn').onclick = () => Search.open();
  installDrawerSwipe();
  // Phones: tap outside the menu, or swipe it left, to close it.
  const scrim = document.createElement('div'); scrim.className = 'scrim'; document.body.appendChild(scrim);
  scrim.onclick = () => document.body.classList.remove('menu-open');
  let sx = null;
  $('#side').addEventListener('touchstart', (e) => { sx = e.touches[0].clientX; }, { passive: true });
  $('#side').addEventListener('touchend', (e) => { if (sx !== null && sx - e.changedTouches[0].clientX > 60) document.body.classList.remove('menu-open'); sx = null; }, { passive: true });
  document.addEventListener('keydown', (e) => { if (e.key === 'Escape') document.body.classList.remove('menu-open'); });
  // Tables turn into cards on phones; each cell gets its column's name as a label.
  new MutationObserver(() => {
    for (const t of document.querySelectorAll('table.t:not([data-labelled])')) {
      const head = [...t.querySelectorAll('tr:first-child th')].map((th) => th.textContent.trim());
      if (head.length) for (const tr of t.querySelectorAll('tr')) [...tr.children].forEach((td, i) => { if (td.tagName === 'TD' && head[i]) td.dataset.l = head[i]; });
      t.dataset.labelled = '1';
    }
  }).observe(document.body, { childList: true, subtree: true });
  window.onhashchange = route;
  route();
  Codes.start();
  Signins.start();
  Guide.start(); // guides.js
  watchAndroidUpdates();
  if ('serviceWorker' in navigator && window.isSecureContext) navigator.serviceWorker.register('/sw.js').catch(() => {});
  setInterval(async () => { if (document.hidden) return; try { await loadMe(); if (!S.editing && !$('#side').contains(document.activeElement)) renderNav(); if (S.me.person) { Codes.start(); closeGoneFrames(); } } catch {} }, 20000); // their clipboard may have been opened since
})();

// ---------------------------------------------------------------- assistant
const AI_STATE = { off: ['Off', ''], setup: ['Not set up', 'warn'], starting: ['Loading the model…', 'accent'], ready: ['Ready', 'ok'], sleeping: ['Ready (asleep, wakes on your message)', 'ok'], error: ['Problem', 'bad'] };
const AI_LEVELS = [['auto', 'Runs right away'], ['approve', 'Ask me to approve'], ['code', 'Approve with my password'], ['off', 'Off (never)']];
function aiMd(s) { // a little Markdown: bold, code, lists; everything escaped first
  const lines = esc(s).split('\n'); let out = '', list = false;
  for (const l of lines) {
    const m = l.match(/^\s*(?:[-*•]|\d+[.)])\s+(.*)/);
    if (m) { if (!list) { out += '<ul>'; list = true; } out += '<li>' + m[1] + '</li>'; continue; }
    if (list) { out += '</ul>'; list = false; }
    out += l.trim() ? '<p>' + l + '</p>' : '';
  }
  if (list) out += '</ul>';
  return out.replace(/\*\*(.+?)\*\*/g, '<b>$1</b>').replace(/`([^`]+)`/g, '<code>$1</code>');
}
// aiTime shows a message's time: the clock time today, with the date on other days.
function aiTime(ms) {
  const d = new Date(ms), now = new Date();
  const t = d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' });
  return d.toDateString() === now.toDateString() ? t : d.toLocaleDateString([], { day: 'numeric', month: 'short' }) + ' ' + t;
}
const aiTimeFull = (ms) => new Date(ms).toLocaleString([], { dateStyle: 'full', timeStyle: 'medium' });

async function pageAssistant(el, pg, tab) {
  const AI_KEY = 's71.ai.chat', AI_DRAFT = 's71.ai.draft';
  const v = { tab: tab === 'setup' ? 'setup' : 'chat', d: null, cards: {}, chat: '', items: [], busy: false, draft: localStorage.getItem(AI_DRAFT) || '', streamTxt: null, ctrl: null };
  const remember = (id) => localStorage.setItem(AI_KEY, id || ''); // '' : a new conversation
  async function load(warm) {
    v.d = await api('GET', '/api/ai' + (warm ? '?warm=1' : ''));
    v.on = Object.fromEntries(v.d.links.map((l) => [l.id, l.on]));
  }
  async function openChat(id) {
    v.chat = id; v.items = [];
    let c = null;
    if (id) { c = await api('GET', '/api/ai/chats/' + id).catch(() => null); v.items = c ? c.items : []; if (!c) v.chat = ''; }
    remember(v.chat);
    if (c && c.running) { v.busy = true; v.streamTxt = c.live || ''; follow(id); } // still answering: it went on while you were away
    let got = 0; // how long each reply took after its message arrived
    for (const it of v.items) { if (it.k === 'user') got = it.got; else if (it.k === 'text' && it.at && got && it.at >= got) { it.took = ((it.at - got) / 1000).toFixed(1) + ' s after it arrived'; got = 0; } }
    draw(); scrollDown();
  }
  const scrollDown = () => { const b = $('#aiMsgs', el); if (b) b.scrollTop = b.scrollHeight; };
  const toolIcon = { running: '<span class="spin sm"></span>', done: '✓', error: '!', waiting: '?', declined: '✕' };
  const lvlTxt = { auto: '', approve: 'Needs your approval', code: 'Needs your approval and ' + (v.d?.codeKind === 'totp' ? 'authenticator code' : 'password') };
  // A card for a whole list: what's ticked and chosen is kept here while the page redraws.
  const cardOf = (t) => v.cards[t.id] || (v.cards[t.id] = { on: new Set(t.items.filter((x) => x.on).map((x) => x.id)), pick: {}, options: Object.fromEntries((t.options || []).map((o) => [o.id, o.value])), open: {} });
  const cardCount = (n) => n ? `Approve ${n}` : 'Tick at least one';
  function listHTML(t) {
    const c = cardOf(t), can = (x) => x.state === 'new' || x.state === 'check';
    const row = (x) => {
      const picks = x.pick || [], as = picks.find((p) => p.id === c.pick[x.id]) || {}, img = as.id ? as.image : x.image, open = can(x) && picks.length > 1 && (x.state === 'check' || c.open[x.id]);
      return `<li class="ai-li ${can(x) ? '' : 'off'}">${can(x) ? `<input type="checkbox" data-tick="${esc(x.id)}" aria-label="${esc(as.title || x.name)}" ${c.on.has(x.id) ? 'checked' : ''}>` : ''}
        ${img ? `<img src="${esc(img)}" alt="" loading="lazy" referrerpolicy="no-referrer">` : '<span class="noimg"></span>'}
        <div class="grow"><b>${esc(as.title || x.name)}</b><span class="dim small">${esc(as.id ? 'Your choice' : x.note || '')}</span>${open ? `<select class="inp" data-pick="${esc(x.id)}" aria-label="Which one">${picks.map((p) => `<option value="${esc(p.id)}" ${(c.pick[x.id] || picks[0].id) === p.id ? 'selected' : ''}>${esc(p.name)}</option>`).join('')}</select>` : ''}</div>
        ${can(x) && picks.length > 1 && !open ? `<button class="btn sm" data-change="${esc(x.id)}">Change</button>` : ''}</li>`;
    };
    const part = (xs, title) => xs.length ? `<details><summary class="dim small">${title} (${xs.length})</summary><ul class="ai-list">${xs.map(row).join('')}</ul></details>` : '';
    const look = t.items.filter((x) => x.state === 'check'), sure = t.items.filter((x) => x.state === 'new');
    return `${look.length ? `<p class="small ai-look">Have a look at ${look.length === 1 ? 'this one' : 'these ' + look.length} first</p>` : ''}
      <ul class="ai-list ${look.length + sure.length > 12 ? 'long' : ''}">${look.map(row).join('')}${sure.map(row).join('')}</ul>
      ${part(t.items.filter((x) => x.state === 'have'), 'Already there')}${part(t.items.filter((x) => x.state === 'none'), 'Not found')}
      ${(t.options || []).length ? `<div class="ai-opts">${t.options.map((o) => `<label class="small muted">${esc(o.name)}<select class="inp" data-opt="${esc(o.id)}">${o.values.map((x) => `<option value="${esc(x.id)}" ${c.options[o.id] === x.id ? 'selected' : ''}>${esc(x.name)}</option>`).join('')}</select></label>`).join('')}</div>` : ''}`;
  }
  function itemHTML(it) {
    if (it.k === 'user') {
      const t = [it.sent ? 'Sent ' + aiTime(it.sent) : '', it.got ? (it.sent ? 'received ' : 'Received ') + aiTime(it.got) : ''].filter(Boolean).join(' · ');
      return `<div class="ai-u">${esc(it.v)}</div>${t ? `<div class="ai-ts r" title="${esc(aiTimeFull(it.got || it.sent))}">${t}</div>` : ''}`;
    }
    if (it.k === 'text') return `<div class="ai-a">${aiMd(it.v)}</div>${it.at ? `<div class="ai-ts" title="${esc(aiTimeFull(it.at))}">Replied ${aiTime(it.at)}${it.took ? ' · ' + it.took : ''}</div>` : ''}`;
    if (it.k === 'error') return `<div class="ai-err">${esc(it.v)}</div>`;
    const t = it.v;
    if (t.status === 'waiting') {
      const code = it.needCode, list = (t.items || []).length > 0, n = list ? cardOf(t).on.size : 0;
      return `<div class="ai-tool ai-ask-card" data-id="${esc(t.id)}"><div class="ai-tl"><span class="ai-ic w">?</span><b>${esc(t.label)}</b></div>
        <p class="muted small">${code ? 'This one is protected: approve it with your ' + (it.codeKind === 'totp' ? 'authenticator code.' : 'hub password.') : 'The assistant wants to do this. Nothing happens until you approve.'}</p>${list ? listHTML(t) : ''}
        <div class="row">${code ? `<input class="inp" type="${it.codeKind === 'totp' ? 'text' : 'password'}" inputmode="${it.codeKind === 'totp' ? 'numeric' : 'text'}" autocomplete="off" placeholder="${it.codeKind === 'totp' ? '6-digit code' : 'Hub password'}" data-code style="width:180px">` : ''}
        <button class="btn primary" data-ok ${list && !n ? 'disabled' : ''}>${list ? cardCount(n) : 'Approve'}</button><button class="btn" data-no>Decline</button></div></div>`;
    }
    const cls = { done: 'ok', error: 'bad', declined: '', running: 'accent' }[t.status] || '';
    return `<div class="ai-tool st-${t.status}"><div class="ai-tl"><span class="ai-ic ${cls}">${toolIcon[t.status] || ''}</span><span>${esc(t.label)}</span>${t.status === 'running' ? `<span class="dim small" data-step="${esc(t.id)}">${esc(t.step || '')}</span>` : ''}${t.status === 'declined' ? '<span class="pill">Declined</span>' : ''}${t.level !== 'auto' && t.status === 'done' ? '<span class="pill ok">Approved</span>' : ''}</div>
      ${t.result ? `<details><summary class="dim small">${t.status === 'error' ? 'What went wrong' : 'What it found'}</summary><pre>${esc(t.result)}</pre></details>` : ''}</div>`;
  }
  function suggestions() {
    return [...['How is the server doing?', "What's using the disks right now?", 'Any errors in the logs today?'], ...(v.on.unraid ? ['Which containers are stopped?'] : []), ...v.d.links.filter((l) => l.on).flatMap((l) => l.ask || [])];
  }
  function chatHTML() {
    const st = v.d.status;
    if (!v.d.settings.on || st.state === 'off' || st.state === 'setup') return `<div class="card"><b>${st.state === 'setup' ? 'Choose a model first' : 'The assistant is off'}</b><p class="muted small" style="margin:6px 0 10px">It runs a small AI model here on your server: nothing you ask leaves your network.</p><a class="btn primary" href="#/settings/assistant">Set it up</a></div>`;
    return `<div class="ai-wrap">
      <aside class="ai-hist"><button class="btn" id="aiNew" style="width:100%">New conversation</button>
        ${v.d.chats.map((c) => `<div class="ai-hrow ${c.id === v.chat ? 'on' : ''}"><button data-chat="${esc(c.id)}" title="${esc(c.title)}">${esc(c.title || 'Conversation')}<span class="dim small">${ago(c.updated)}</span></button><button class="btn icon sm" data-del="${esc(c.id)}" aria-label="Delete conversation">✕</button></div>`).join('')}</aside>
      <section class="ai-main">
        <div class="ai-msgs" id="aiMsgs">${v.items.length ? v.items.map(itemHTML).join('') : `<div class="ai-empty"><p class="muted">Ask about the server, the hub's apps, the logs${v.on.arr ? ', your movies and shows' : ''}${v.on.ha ? ', Home Assistant' : ''}, or ask it to do something. Actions wait for your approval.</p><div class="chips">${suggestions().map((s) => `<button class="chip" data-sugg="${esc(s)}">${esc(s)}</button>`).join('')}</div></div>`}
          ${v.streamTxt !== null ? `<div class="ai-a" id="aiLive">${v.streamTxt ? aiMd(v.streamTxt) : '<span class="ai-dots"><i></i><i></i><i></i></span>'}</div>` : ''}</div>
        <form class="ai-form" id="aiForm"><textarea id="aiIn" rows="1" placeholder="Message the assistant" aria-label="Message">${esc(v.draft)}</textarea>
          ${v.busy ? '<button class="btn" type="button" id="aiStop">Stop</button>' : '<button class="btn primary" id="aiSend">Send</button>'}</form>
        <p class="dim small ai-foot">${st.state === 'error' ? `<span class="bad">${esc(st.detail || 'The engine has a problem.')}</span>` : st.state === 'standby' ? 'Runs on your server, offline. The model loads at your next message (a few seconds), then stays ready.' : 'Runs on your server, offline.'}${st.gen ? ` · ${Math.round(st.gen)} tokens a second` : ''}${v.d.settings.engine !== 'external' && ['ready', 'sleeping', 'starting'].includes(st.state) ? '<button class="btn sm" style="float:right;margin:-4px 0 0 8px" type="button" id="aiUnload" title="Stop the assistant and free the memory it uses. It loads again at your next message.">Stop the assistant and free memory</button>' : ''}</p>
      </section></div>`;
  }
  function setupHTML() {
    const s = v.d.settings, hw = v.d.hardware, dl = v.d.download, files = v.d.files;
    const ext = s.engine === 'external';
    const fileOf = (f) => files.find((x) => x.file === f);
    const models = v.d.catalog.map((m) => {
      const have = fileOf(m.file), using = have && s.model === m.file, going = dl && dl.id === m.id && !dl.done;
      const tooBig = hw.ramFree && m.ram > hw.ramFree;
      return `<div class="ai-model ${using ? 'on' : ''}"><div class="grow"><b>${esc(m.name)}</b> ${using ? '<span class="pill ok">In use</span>' : ''}
        <div class="muted small">${esc(m.note)}</div><div class="dim small">${bytes(m.size)} download · about ${bytes(m.ram)} of memory while loaded${tooBig ? ' · <span class="bad">more than is free now</span>' : ''}</div>
        ${going ? `<div class="bar"><i style="width:${dl.total ? (dl.got / dl.total * 100).toFixed(1) : 0}%"></i></div><div class="dim small">${bytes(dl.got)} of ${bytes(dl.total)}${dl.rate ? ' · ' + bytes(dl.rate) + '/s' : ''}</div>` : ''}
        ${dl && dl.id === m.id && dl.error ? `<div class="bad small">${esc(dl.error)}</div>` : ''}</div>
        <div class="row">${going ? '<button class="btn" id="aiCancel">Cancel</button>' : have ? `${using ? '' : `<button class="btn primary" data-use="${esc(m.file)}">Use</button>`}<button class="btn" data-rm="${esc(m.file)}">Delete</button>` : `<button class="btn ${m.id === v.d.catalog[0].id && !(fileOf(s.model) || {}).former ? 'primary' : ''}" data-dl="${esc(m.id)}">Download</button>`}</div></div>`;
    }).join('');
    const own = files.filter((f) => !f.catalog).map((f) => `<div class="ai-model ${s.model === f.file ? 'on' : ''}"><div class="grow"><b>${esc(f.file)}</b> ${s.model === f.file ? '<span class="pill ok">In use</span>' : ''}<div class="dim small">${bytes(f.size)} · ${f.former ? 'recommended until December 2026, no longer offered' : 'a model file in your models folder'}</div></div>
      <div class="row">${s.model === f.file ? '' : `<button class="btn" data-use="${esc(f.file)}">Use</button>`}<button class="btn" data-rm="${esc(f.file)}">Delete</button></div></div>`).join('');
    // still on the model that was recommended before: one press fetches the new one and uses it
    const best = v.d.catalog[0], bestName = best.name.replace(' (recommended)', '');
    const former = (fileOf(s.model) || {}).former ? `<div class="ai-model"><div class="grow"><b>${esc(bestName)} is better than the model you use now</b><div class="muted small">${dl && dl.id === best.id && !dl.done ? 'It\'s downloading. The assistant works as usual meanwhile.' : `It's as quick, and it did the right thing more often in our tests. ${fileOf(best.file) ? '' : `It's a ${bytes(best.size)} download, and the assistant works as usual meanwhile. `}Your conversations and settings stay, and you can delete the old model afterwards.`}</div></div>
      ${dl && dl.id === best.id && !dl.done ? '' : `<button class="btn primary" ${fileOf(best.file) ? `data-use="${esc(best.file)}"` : `data-dl="${esc(best.id)}" data-then="use"`}>Switch to it</button>`}</div>` : '';
    const groups = [...new Set(v.d.tools.map((t) => t.group))];
    const needs = (g) => (v.d.links.find((l) => l.name === g && !l.on) || {}).needs;
    const st = v.d.status, slow = st.gen && st.gen < 8 && (fileOf(s.model) || {}).size > 1.5 * v.d.catalog[0].size;
    return `<div class="setting"><div class="txt"><b>Assistant</b><span>A chat that checks and manages ${new Intl.ListFormat('en').format(['the hub', 'Unraid', ...(v.on.arr ? ['your movies and shows'] : []), ...(v.on.ha ? ['Home Assistant'] : [])])}. The model runs on this server: no online AI is used, and nothing you ask leaves your network${v.on.arr ? ', except titles that Radarr and Sonarr look up' : ''}.</span></div>
        <label class="switch"><input type="checkbox" id="aiOn" ${s.on ? 'checked' : ''} aria-label="Assistant on"></label></div>
      <h2>Engine</h2>
      <div class="seg" role="radiogroup"><label><input type="radio" name="aiEng" value="builtin" ${ext ? '' : 'checked'}> Built into the hub</label><label><input type="radio" name="aiEng" value="external" ${ext ? 'checked' : ''}> An engine on my network (Ollama, llama.cpp, LocalAI)</label></div>
      <div id="aiBuiltin" class="${ext ? 'hidden' : ''}">
        <p class="muted small">${esc(hw.cpu || 'CPU')} · ${hw.cores} threads · ${hw.ramFree ? bytes(hw.ramFree) + ' of ' + bytes(hw.ram) + ' memory free' : ''}${v.d.builtin ? '' : ' · <span class="bad">this image has no built-in engine</span>'}</p>
        ${st.gen ? `<p class="small">Measured speed: <b>${Math.round(st.gen)} tokens a second</b> writing${st.pp ? `, ${Math.round(st.pp)} reading` : ''}. ${st.gen >= 12 ? 'Quick.' : st.gen >= 8 ? 'Fine.' : 'Slow' + (slow ? ': the recommended model is about twice as fast.' : ': close other heavy work, or use an engine on a computer with a graphics card.')}</p>` : ''}
        <div class="ai-models">${former}${models}${own}</div>
        <p class="dim small">Download is the only time the hub goes online for the assistant: the file comes from Hugging Face and is checked against its published checksum. You can also put any <code>.gguf</code> model file in the models folder (<code>${esc(v.d.modelsDir || '/config/ai-models')}</code>).</p>
        <div class="row" style="margin-top:10px"><label class="small muted">CPU threads <select class="inp" id="aiThreads" style="width:auto"><option value="0">All cores (recommended)</option>${Array.from({ length: hw.cores }, (_, i) => i + 1).map((n) => `<option value="${n}" ${s.threads === n ? 'selected' : ''}>${n}</option>`).join('')}</select></label>
          <label class="small muted">Free the memory after <select class="inp" id="aiIdle" style="width:auto">${[[0, 'Never (always instant)'], [15, '15 minutes idle'], [30, '30 minutes idle'], [60, '1 hour idle'], [240, '4 hours idle']].map(([n, t]) => `<option value="${n}" ${(s.idleMin ?? 0) === n ? 'selected' : ''}>${t}</option>`).join('')}</select></label>
          <label class="small muted">Load the model <select class="inp" id="aiStart" style="width:auto">${[['', 'At your first message, then stays loaded'], ['hub', 'When the hub starts']].map(([k, t]) => `<option value="${k}" ${(s.start === 'first' ? '' : (s.start || '')) === k ? 'selected' : ''}>${t}</option>`).join('')}</select></label></div>
        <p class="dim small">The engine runs at low priority, so the mover, parity checks and transfers always come first. Once loaded, it stays running in the background, with every conversation kept, whichever page you're on. With <b>Never</b>, it never unloads; otherwise the next message after it frees the memory takes a few seconds longer.</p>
      </div>
      <div id="aiExternal" class="${ext ? '' : 'hidden'}"><div class="row"><input class="inp grow" id="aiUrl" data-ah="ai" placeholder="http://192.168.1.10:11434" value="${esc(s.url || '')}"><input class="inp" id="aiExtModel" placeholder="Model name, e.g. qwen3:1.7b" value="${esc(s.extModel || '')}" style="width:240px"></div>
        <p class="dim small">Only addresses on this server or your local network are accepted. Handy for a graphics card: run Ollama from Unraid's apps with the GPU, then put its address here.</p></div>
      <h2>What it may do</h2>
      <p class="muted small">Every action waits for your approval unless you choose otherwise. The approval card shows exactly what the hub will do. ${v.on.ha ? 'Unlocking doors, disarming alarms and forcing' : 'Stopping the array and forcing'} a VM off always need your ${v.d.codeKind === 'totp' ? 'authenticator code' : 'password'}.</p>
      ${groups.map((g) => `<div class="ai-lv-g"><b>${esc(g)}</b>${needs(g) ? `<div class="dim small">Not set up. It needs ${esc(needs(g))}.</div>` : ''}${v.d.tools.filter((t) => t.group === g && (t.available || !needs(g))).map((t) => `<div class="ai-lv"><span>${esc(t.title)}</span>
        <select class="inp" data-lv="${t.name}" aria-label="${esc(t.title)}">${AI_LEVELS.filter(([k]) => k === 'off' || (t.min ? ['approve', 'code'].indexOf(k) >= ['approve', 'code'].indexOf(t.min) : t.auto || k !== 'auto')).map(([k, txt]) => `<option value="${k}" ${t.level === k ? 'selected' : ''}>${txt}${k === t.default ? ' (default)' : ''}</option>`).join('')}</select></div>`).join('')}</div>`).join('')}
      <p class="dim small">Not possible: rebooting or shutting down the server itself. Unraid's API has no way to do it, so the assistant tells you to use Unraid's own page.</p>
      <div class="row" style="margin-top:16px"><button class="btn primary" id="aiSave">Save</button></div>`;
  }
  function draw() {
    if (pg.dead) return;
    const st = v.d.status, [stxt, scls] = AI_STATE[st.state] || [st.state, ''];
    if (v.tab === 'setup') {
      el.innerHTML = `<div class="pb-head"><h1>Assistant</h1><span class="pill ${scls}" title="${esc(st.detail || '')}">${stxt}</span><div style="flex:1"></div><a class="btn" href="#/settings">← Settings</a>${v.d.settings.on ? '<a class="btn" href="#/assistant">Open the chat</a>' : ''}</div>
        <p class="sub">Turn it on to add Assistant to the menu.</p>${setupHTML()}`;
      el.classList.remove('ai-page');
      wire();
      return;
    }
    el.innerHTML = `<div class="pb-head"><h1>Assistant</h1><span class="pill ${scls}" title="${esc(st.detail || '')}">${stxt}</span><div style="flex:1"></div>${v.tab === 'chat' && v.items.length ? '<button class="btn ai-new-m" data-new>New</button>' : ''}</div>
      ${chatHTML()}<p class="dim small" style="margin-top:6px"><a href="#/settings/assistant">Assistant settings</a></p>`;
    el.classList.toggle('ai-page', v.tab === 'chat' && $('.ai-wrap', el) !== null);
    wire();
  }
  function wire() {
    $$('[data-tab]', el).forEach((b) => { b.onclick = () => { v.tab = b.dataset.tab; history.replaceState(null, '', '#/assistant' + (v.tab === 'setup' ? '/setup' : '')); draw(); if (v.tab === 'chat') scrollDown(); }; });
    if (v.tab === 'chat') {
      const inp = $('#aiIn', el);
      if (inp) {
        const grow = () => { inp.style.height = 'auto'; inp.style.height = Math.min(inp.scrollHeight, 180) + 'px'; };
        grow(); inp.oninput = () => { v.draft = inp.value; localStorage.setItem(AI_DRAFT, v.draft); grow(); };
        inp.onkeydown = (e) => { if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); $('#aiForm', el).requestSubmit(); } };
        if (!v.busy && matchMedia('(pointer:fine)').matches) inp.focus();
      }
      $('#aiForm', el) && ($('#aiForm', el).onsubmit = (e) => { e.preventDefault(); const t = (v.draft || '').trim(); if (t && !v.busy) send(t); });
      $('#aiUnload', el) && ($('#aiUnload', el).onclick = async () => {
        try { v.ctrl?.abort(); const r = await api('POST', '/api/ai/unload'); v.d.status = r.status; draw(); toast('Assistant stopped, memory freed. It loads again at your next message.'); } catch (e) { toast(e.message, 'bad'); }
      });
      $('#aiStop', el) && ($('#aiStop', el).onclick = () => { api('POST', '/api/ai/stop').catch(() => {}); v.ctrl?.abort(); });
      $$('#aiNew, [data-new]', el).forEach((b) => { b.onclick = () => { if (!v.busy) openChat(''); }; });
      $$('[data-chat]', el).forEach((b) => { b.onclick = () => { if (!v.busy) openChat(b.dataset.chat); }; });
      $$('[data-del]', el).forEach((b) => { b.onclick = async () => { await api('DELETE', '/api/ai/chats/' + b.dataset.del); await load(); if (v.chat === b.dataset.del) openChat(''); else draw(); }; });
      $$('[data-sugg]', el).forEach((b) => { b.onclick = () => send(b.dataset.sugg); });
      $$('.ai-ask-card', el).forEach((c) => {
        const go = (ok) => { const code = $('[data-code]', c); if (ok && code && !code.value.trim()) { code.focus(); return; } approve(c.dataset.id, ok, code ? code.value : ''); };
        const card = v.cards[c.dataset.id], ok = $('[data-ok]', c);
        if (card) {
          $$('[data-tick]', c).forEach((x) => { x.onchange = () => { card.on[x.checked ? 'add' : 'delete'](x.dataset.tick); ok.textContent = cardCount(card.on.size); ok.disabled = !card.on.size; }; });
          const redraw = () => { const m = $('#aiMsgs', el), at = m.scrollTop, in_ = $('.ai-list', c).scrollTop; draw(); $('#aiMsgs', el).scrollTop = at; const l = $(`[data-id="${c.dataset.id}"] .ai-list`, el); if (l) l.scrollTop = in_; };
          $$('[data-pick]', c).forEach((x) => { x.onchange = () => { card.pick[x.dataset.pick] = x.value; card.on.add(x.dataset.pick); redraw(); }; });
          $$('[data-opt]', c).forEach((x) => { x.onchange = () => { card.options[x.dataset.opt] = x.value; }; });
          $$('[data-change]', c).forEach((x) => { x.onclick = () => { card.open[x.dataset.change] = true; redraw(); }; });
        }
        $('[data-ok]', c).onclick = () => go(true); $('[data-no]', c).onclick = () => go(false);
        const code = $('[data-code]', c); if (code) code.onkeydown = (e) => { if (e.key === 'Enter') go(true); };
      });
    } else {
      $$('input[name=aiEng]', el).forEach((r) => { r.onchange = () => { const x = $('input[name=aiEng]:checked', el).value === 'external'; $('#aiBuiltin', el).classList.toggle('hidden', x); $('#aiExternal', el).classList.toggle('hidden', !x); }; });
      $$('[data-dl]', el).forEach((b) => { b.onclick = async () => { try { await api('POST', '/api/ai/models/' + b.dataset.dl + '/download' + (b.dataset.then ? '?use=1' : '')); await load(); draw(); poll(); } catch (e) { toast(e.message, 'bad'); } }; });
      $('#aiCancel', el) && ($('#aiCancel', el).onclick = async () => { await api('POST', '/api/ai/models/cancel'); setTimeout(async () => { await load(); draw(); }, 400); });
      $$('[data-use]', el).forEach((b) => { b.onclick = () => save({ model: b.dataset.use, on: true }); });
      $$('[data-rm]', el).forEach((b) => { b.onclick = async () => { if (!(await confirmBox('Delete this model file?', esc(b.dataset.rm) + ' is removed from the server. You can download it again later.', 'Delete', true))) return; await api('DELETE', '/api/ai/models/' + encodeURIComponent(b.dataset.rm)).catch((e) => toast(e.message, 'bad')); await load(); draw(); }; });
      $('#aiSave', el).onclick = () => save({});
    }
  }
  async function save(over) {
    const s = v.d.settings, levels = { ...(s.levels || {}) };
    $$('[data-lv]', el).forEach((x) => { const t = v.d.tools.find((t) => t.name === x.dataset.lv); if (x.value === t.default) delete levels[t.name]; else levels[t.name] = x.value; });
    const body = { on: $('#aiOn', el).checked, engine: $('input[name=aiEng]:checked', el).value, model: s.model, url: $('#aiUrl', el).value.trim(), extModel: $('#aiExtModel', el).value.trim(),
      threads: Number($('#aiThreads', el).value), idleMin: Number($('#aiIdle', el).value), start: $('#aiStart', el).value, levels, ...over };
    try { await api('PUT', '/api/ai/settings', body); toast('Saved'); await load(); if (!!S.me.assistant?.on !== !!body.on) { S.me = await loadMe(); renderNav(); } draw(); poll(); } catch (e) { toast(e.message, 'bad'); }
  }
  let polling = false;
  async function poll() { // while a download runs or the model loads
    if (polling) return; polling = true;
    while (!pg.dead) {
      await new Promise((r) => setTimeout(r, 1500));
      if (pg.dead || v.busy) continue;
      const before = JSON.stringify([v.d.download, v.d.status.state, v.d.files.length]);
      await load().catch(() => {});
      if (JSON.stringify([v.d.download, v.d.status.state, v.d.files.length]) !== before) draw();
      if (!(v.d.download && !v.d.download.done) && v.d.status.state !== 'starting') break;
    }
    polling = false;
  }
  // stream posts to the assistant and shows its reply word by word.
  async function stream(path, body) {
    v.busy = true; v.streamTxt = ''; draw(); scrollDown();
    v.ctrl = new AbortController();
    const flush = () => { if (v.streamTxt) v.items.push({ k: 'text', v: v.streamTxt }); v.streamTxt = ''; };
    const lastUser = () => { for (let i = v.items.length - 1; i >= 0; i--) if (v.items[i].k === 'user') return v.items[i]; return null; };
    try {
      const r = await fetch(path, { method: 'POST', headers: { 'X-S71': '1', 'Content-Type': 'application/json' }, body: JSON.stringify(body), signal: v.ctrl.signal });
      if (!r.ok) { const j = await r.json().catch(() => ({})); throw new Error(j.error || 'HTTP ' + r.status); }
      const rd = r.body.getReader(), dec = new TextDecoder(); let buf = '';
      for (;;) {
        const { value, done } = await rd.read(); if (done) break;
        buf += dec.decode(value, { stream: true });
        let i; while ((i = buf.indexOf('\n\n')) >= 0) {
          const line = buf.slice(0, i); buf = buf.slice(i + 2);
          if (!line.startsWith('data:')) continue;
          const ev = JSON.parse(line.slice(5));
          if (ev.t === 'chat') { v.chat = ev.v; remember(v.chat); }
          else if (ev.t === 'user') { const u = lastUser(); if (u) { u.got = ev.got; if (!ev.sent) u.sent = 0; } }
          else if (ev.t === 'at') {
            flush(); const it = v.items[v.items.length - 1], u = lastUser();
            if (it && it.k === 'text') { it.at = ev.v; if (u && u.got && ev.v >= u.got && !v.items.slice(v.items.indexOf(u) + 1, -1).some((x) => x.k === 'text' && x.took)) it.took = ((ev.v - u.got) / 1000).toFixed(1) + ' s after it arrived'; }
          }
          else if (ev.t === 'text') { v.streamTxt += ev.v; const live = $('#aiLive', el); if (live) { live.innerHTML = aiMd(v.streamTxt); scrollDown(); } continue; }
          else if (ev.t === 'tool' || ev.t === 'approve') {
            flush(); const it = { k: 'tool', v: ev.v, needCode: ev.needCode, codeKind: ev.codeKind };
            const j = v.items.findIndex((x) => x.k === 'tool' && x.v.id === ev.v.id), was = j >= 0 && v.items[j].v; if (j >= 0) v.items[j] = it; else v.items.push(it);
            const step = was && was.status === 'running' && ev.v.status === 'running' && was.label === ev.v.label && $(`[data-step="${ev.v.id}"]`, el);
            if (step) { step.textContent = ev.v.step || ''; continue; }
          } else if (ev.t === 'error') { flush(); v.items.push({ k: 'error', v: ev.v }); }
          else if (ev.t === 'speed') { v.d.status.gen = ev.v; continue; }
          else if (ev.t === 'done') flush();
          draw(); scrollDown();
        }
      }
    } catch (e) { if (e.name !== 'AbortError') v.items.push({ k: 'error', v: e.message }); }
    flush(); v.streamTxt = null; v.busy = false; v.ctrl = null;
    await load().catch(() => {}); draw(); scrollDown();
  }
  // follow shows a reply that started before this page was opened, until it's finished.
  async function follow(id) {
    while (!pg.dead && v.chat === id) {
      await new Promise((r) => setTimeout(r, 1000));
      if (pg.dead || v.chat !== id || v.ctrl) return;
      const c = await api('GET', '/api/ai/chats/' + id).catch(() => null);
      if (!c) return;
      if (!c.running) { v.busy = false; v.streamTxt = null; await load().catch(() => {}); return openChat(id); }
      const grew = c.items.length !== v.items.length;
      v.items = c.items;
      if (grew || c.live !== v.streamTxt) { v.streamTxt = c.live || ''; const live = $('#aiLive', el); if (live && !grew) live.innerHTML = c.live ? aiMd(c.live) : '<span class="ai-dots"><i></i><i></i><i></i></span>'; else draw(); scrollDown(); }
    }
  }
  function send(text) { const sent = Date.now(); v.items.push({ k: 'user', v: text, sent }); v.draft = ''; localStorage.removeItem(AI_DRAFT); stream('/api/ai/chat', { chat: v.chat, text, sent }); }
  const approve = (id, ok, code) => { const c = v.cards[id]; stream('/api/ai/approve', { chat: v.chat, id, ok, code, picks: c && ok ? { on: [...c.on], pick: c.pick, options: c.options } : undefined }); };
  await load(true);
  // back to the conversation you had open, or the one still being answered
  const kept = localStorage.getItem(AI_KEY), recent = v.d.chats[0];
  const pick = v.d.running || (kept && v.d.chats.some((c) => c.id === kept) ? kept : '') || (localStorage.getItem(AI_KEY) === null && recent && Date.now() - new Date(recent.updated) < 3600e3 ? recent.id : '');
  if (pick) await openChat(pick); else draw();
  if (v.d.status.state === 'starting' || (v.d.download && !v.d.download.done)) poll();
}

// ---------- moving in from the old containers ----------
async function pageImport(el, pg) {
  let d = await api('GET', '/api/import');
  const sel = new Set();
  let first = true;
  const jobHTML = (j) => {
    if (!j.running && !j.log.length) return '';
    const pct = j.total ? Math.min(100, Math.round((j.done / j.total) * 100)) : 0;
    return `<div class="card" style="margin-bottom:14px"><div class="row"><b style="flex:1">${j.running ? 'Moving in ' + esc(j.app || '…') : j.error ? 'Finished, with problems' : 'Moved in'}</b>${j.running ? '<span class="spin"></span>' : j.error ? '<span class="pill bad">Check below</span>' : '<span class="pill ok">Done</span>'}</div>
      ${j.running && j.total ? `<div class="muted small" style="margin:6px 0">${bytes(j.done)} of ${bytes(j.total)}</div><div class="bar"><i style="width:${pct}%"></i></div>` : ''}
      <pre class="imp-log">${esc(j.log.join('\n'))}</pre>${j.error ? `<div class="err">${esc(j.error)}</div>` : ''}</div>`;
  };
  const itemHTML = (it) => {
    const key = it.id + '|' + it.container;
    const can = !it.blocked && !d.job.running;
    if (first && can && !it.done) sel.add(key);
    const state = it.state === 'running' ? '<span class="pill warn">Running: it will be stopped</span>' : it.state ? `<span class="pill">${esc(it.state)}</span>` : '';
    return `<label class="card imp-item ${can ? '' : 'na'}">
      <div class="row"><input type="checkbox" data-imp="${esc(key)}" ${sel.has(key) && can ? 'checked' : ''} ${can ? '' : 'disabled'}>
        <div style="flex:1;min-width:0"><b>${esc(it.name)}</b> <span class="muted small">from ${esc(it.container)}</span></div>
        ${it.done ? `<span class="pill ok">Moved in ${ago(it.done)}</span>` : ''}${state}</div>
      ${it.data ? `<div class="dim small mono imp-data">${esc(it.data)} · ${bytes(it.size)} · ${it.files} files</div>` : ''}
      <ul class="imp-list">
        ${(it.keeps || []).map((k) => `<li class="ok">✓ ${esc(k)}</li>`).join('')}
        ${it.settings && it.settings.length ? `<li class="muted">Settings that come with it: ${esc(it.settings.join(', '))}</li>` : ''}
        ${(it.warnings || []).map((w) => `<li class="warn">⚠ ${esc(w)}</li>`).join('')}
        ${it.blocked ? `<li class="bad">✕ ${esc(it.blocked)}</li>` : ''}
      </ul></label>`;
  };
  const hostsHTML = () => {
    const apps = d.hostApps.filter((id) => d.items.some((it) => it.id === id) || d.hosts[id]);
    if (!apps.length) return '';
    const name = { shelf: 'Shelf', flowchat: 'FlowChat', fastdav: 'FastDAV' };
    return `<h2>Old addresses</h2>
      <p class="muted small">If your phones and PCs reach an app at its own address, like <code class="mono">shelf.example.com</code>, enter it here. Then, in your reverse proxy (nginx), point that address at the hub's address and port instead of the old container's. The hub serves the app there exactly as before, with its own sign-in, so devices keep their address and stay signed in.</p>
      <div class="cards">${apps.map((id) => `<div class="setting"><div class="txt"><b>${name[id] || id}</b><span>Addresses, separated by commas</span></div>
        <input class="inp" data-ah="appName" data-host="${id}" placeholder="${id}.example.com" value="${esc((d.hosts[id] || []).join(', '))}" style="max-width:340px"></div>`).join('')}</div>
      <div class="row" style="margin-top:10px"><button class="btn" id="impHosts">Save addresses</button></div>`;
  };
  const draw = () => {
    const running = d.job.running;
    el.innerHTML = `<div class="pb-head"><h1>Move in from the old containers</h1></div>
      <p class="sub">The hub finds your separate Shelf, FastDAV, FlowChat, RaidPilot, Syncking and DialDeck containers, and Sonarr, Radarr and Prowlarr for ArrDeck. It stops each one, turns off its autostart, copies its data in and brings its settings along, so everything carries on where it left off: no restore, and devices don't sign in again. The hub's own data for each app is kept aside first.</p>
      ${d.note ? `<div class="note">${esc(d.note)}</div>` : ''}
      <div id="impJob">${jobHTML(d.job)}</div>
      ${d.items.length ? `<div class="imp-items">${d.items.map(itemHTML).join('')}</div>
        <div class="row" style="margin-top:12px"><button class="btn primary" id="impGo" ${running ? 'disabled' : ''}>Move in the ones ticked</button><a class="btn" href="#/backup">Back</a></div>`
      : '<div class="card muted">No old containers found in Unraid\'s templates.</div>'}
      ${hostsHTML()}`;
    first = false;
    $$('[data-imp]', el).forEach((c) => { c.onchange = () => { if (c.checked) sel.add(c.dataset.imp); else sel.delete(c.dataset.imp); }; });
    const go = $('#impGo', el);
    if (go) go.onclick = async () => {
      const picked = d.items.filter((it) => sel.has(it.id + '|' + it.container) && !it.blocked);
      const ids = [...new Set(picked.map((it) => it.id))];
      if (!ids.length) return toast('Tick at least one', 'bad');
      const stopping = picked.filter((it) => it.state === 'running').map((it) => it.container);
      const ok = await confirmBox('Move in ' + picked.map((it) => it.name).join(', ') + '?',
        (stopping.length ? `The old container${stopping.length > 1 ? 's' : ''} <b>${esc(stopping.join(', '))}</b> will be stopped and ${stopping.length > 1 ? 'their' : 'its'} autostart turned off. ` : '')
        + 'Their data is copied in. The old copies are left as they are, so you can go back by starting the old containers again.', 'Move in');
      if (!ok) return;
      try { await api('POST', '/api/import', { apps: ids }); d.job.running = true; d.job.log = []; draw(); poll(); } catch (e) { toast(e.message, 'bad'); }
    };
    const hs = $('#impHosts', el);
    if (hs) hs.onclick = async () => {
      const body = {};
      $$('[data-host]', el).forEach((i) => { body[i.dataset.host] = i.value.split(',').map((s) => s.trim()).filter(Boolean); });
      try { await api('PUT', '/api/import/hosts', body); toast('Saved'); d = await api('GET', '/api/import'); draw(); } catch (e) { toast(e.message, 'bad'); }
    };
  };
  let polling = false;
  async function poll() {
    if (polling) return;
    polling = true;
    while (el.isConnected) {
      await new Promise((r) => setTimeout(r, 1500));
      const n = await api('GET', '/api/import').catch(() => null);
      if (!n) continue;
      d = n;
      if (d.job.running) { const j = $('#impJob', el); if (j) j.innerHTML = jobHTML(d.job); } else { draw(); break; }
    }
    polling = false;
  }
  draw();
  if (d.job.running) poll();
}

// ---------- panic button ----------
const PANIC_SHIELD = '<svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3l8 3v6c0 5-3.5 8-8 9-4.5-1-8-4-8-9V6z"/><path d="M9.5 9.5l5 5M14.5 9.5l-5 5"/></svg>';
function panicButtons() {
  if ($('#pnBtn')) return;
  const mk = (id) => { const b = document.createElement('button'); b.className = 'pn-btn'; b.id = id; b.innerHTML = PANIC_SHIELD + 'Panic'; b.title = 'Lock the server down'; b.onclick = openPanic; return b; };
  $('#main').appendChild(mk('pnBtn'));
  $('.mobile-top')?.appendChild(mk('pnBtnM'));
}
async function openPanic() {
  const saved = JSON.parse(localStorage.getItem('s71.panic') || '{}');
  const o = { mode: 'hold', internet: true, shares: true, containers: true, array: false, router: true, ...saved };
  const dl = dialog(`<div class="body pn-dlg">
    <h3><span class="pn-ic">${PANIC_SHIELD}</span>Lock down the server</h3>
    <p class="muted small" style="margin:0">Use it when something looks wrong: ransomware, a break-in, a stolen password. Everything below happens at once, and a report of what was going on is saved for later.</p>
    <div class="pn-seg">
      <label><input type="radio" name="mode" value="10m"><b>For 10 minutes</b><span>Then everything comes back by itself</span></label>
      <label><input type="radio" name="mode" value="hold"><b>Until I unlock it at home</b><span>Only from your home network, with your password and code</span></label>
    </div>
    <div class="pn-list" id="pnList"><p class="dim small">Checking the server\u2026</p></div>
    <p class="small pn-note" id="pnNote"></p>
    <button class="pn-hold" id="pnHold"><i></i><span>Hold to lock down</span></button>
  </div><div class="foot"><button class="btn" data-close>Cancel</button></div>`);
  const el = dl.el;
  $(`input[name=mode][value="${o.mode}"]`, el).checked = true;
  let d = {};
  try { d = await api('GET', '/api/panic'); } catch (e) { d = {}; }
  const items = () => {
    const hold = o.mode === 'hold';
    const n = d.runningNow, v = d.vmsNow;
    const count = n == null ? '' : ` ${n} container${n === 1 ? '' : 's'}${v ? ` and ${v} VM${v === 1 ? '' : 's'}` : ''} running now.`;
    const row = (k, on, title, text, why) => `<label class="${why ? 'off' : ''}"><input type="checkbox" data-k="${k}" ${on && !why ? 'checked' : ''} ${why ? 'disabled' : ''}><div>${title}<br><span>${why || text}</span></div></label>`;
    $('#pnList', el).innerHTML = [
      '<label><input type="checkbox" checked disabled><div>Lock the hub<br><span>Everyone is signed out, open pages and apps are cut off, and every app stops. Only your home network sees the unlock page.</span></div></label>',
      row('internet', o.internet, 'Cut the internet off', !d.plugin ? 'Cloudflare blocks every visitor to your domain.' : (d.cloudflare ? 'Cloudflare blocks every visitor to your domain, and Unraid\u2019s' : 'Unraid\u2019s') + ' firewall cuts the server and its containers off. Your home network stays open.' + (d.plugin.ok ? '' : ' The S71 Panic plugin isn\u2019t answering right now: see the Server page.'), d.cloudflare || d.plugin ? '' : 'Needs the Cloudflare API token (CLOUDFLARE_API_TOKEN) in the container settings.'),
      row('shares', o.shares, 'Lock up file sharing (SMB, NFS)', 'Shares go off at once, so no computer can change another file, and stay off until you unlock.', d.helper ? '' : 'Needs the RaidPilot helper on the server: set it up on the Server page.'),
      row('containers', o.containers, 'Stop every container and VM', `nginx, tunnels, Plex and the rest. Their autostart stays off until you unlock.${count}`, d.unraid ? '' : 'Needs UNRAID_URL and UNRAID_API_KEY in the container settings.'),
      row('array', o.array && hold, 'Stop the array', 'File sharing stops, so no PC can change a file. The hub stops too: at home, start the array in Unraid, then unlock here.', !d.unraid ? 'Needs the Unraid API.' : hold ? '' : 'Only when locking until you unlock it: nothing could start it again by itself.'),
      row('router', o.router, 'Cut the server off at the router', 'Calls your router\u2019s lock address.', d.router ? '' : 'Set PANIC_ROUTER_LOCK_URL (and PANIC_ROUTER_UNLOCK_URL) in the container settings to use it.'),
    ].join('');
    $('#pnNote', el).textContent = d.unraid ? 'Your email and Discord are told at once, through Unraid\u2019s notifications.' : '';
  };
  items();
  el.addEventListener('change', (e) => {
    if (e.target.name === 'mode') { o.mode = e.target.value; items(); }
    else if (e.target.dataset.k) o[e.target.dataset.k] = e.target.checked;
  });
  // hold for 1.5 s, so a slip of the finger doesn't lock the server
  const btn = $('#pnHold', el), bar = $('i', btn);
  let t0 = 0, raf = 0;
  const stop = () => { cancelAnimationFrame(raf); t0 = 0; bar.style.width = '0'; };
  const tick = () => {
    const p = Math.min(1, (performance.now() - t0) / 1500);
    bar.style.width = p * 100 + '%';
    if (p < 1) { raf = requestAnimationFrame(tick); return; }
    stop(); fire();
  };
  const start = () => { if (!t0 && !btn.disabled) { t0 = performance.now(); raf = requestAnimationFrame(tick); } };
  btn.addEventListener('pointerdown', (e) => { e.preventDefault(); start(); });
  ['pointerup', 'pointerleave', 'pointercancel', 'keyup'].forEach((ev) => btn.addEventListener(ev, () => { if (t0) stop(); }));
  btn.addEventListener('keydown', (e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); start(); } });
  btn.addEventListener('click', (e) => e.preventDefault());
  btn.addEventListener('contextmenu', (e) => e.preventDefault());
  async function fire() {
    const body = { mode: o.mode };
    $$('[data-k]', el).forEach((c) => { body[c.dataset.k] = c.checked && !c.disabled; });
    localStorage.setItem('s71.panic', JSON.stringify({ mode: o.mode, internet: o.internet, shares: o.shares, containers: o.containers, array: o.array, router: o.router }));
    btn.disabled = true; $('span', btn).textContent = 'Locking\u2026';
    try {
      await api('POST', '/api/panic', body);
      location.href = '/';
    } catch (e) { toast(e.message, 'err'); btn.disabled = false; $('span', btn).textContent = 'Hold to lock down'; }
  }
}

// ---------- Server: power, array, file sharing ----------
// The S71 Panic plugin on Unraid; nothing without it.
function pluginCard(p) {
  if (!p) return '';
  const bad = (p.problems || []).map((t) => `<li>${esc(t)}</li>`).join('');
  return `<div class="card"><h3 class="sv-h">S71 Panic plugin ${p.ok ? (p.locked ? '<span class="pill warn">locked</span>' : '<span class="pill ok">connected</span>') : '<span class="pill warn">not answering</span>'}</h3>
    ${p.error ? `<p class="small" style="margin:0 0 6px">${esc(p.error)}</p>` : ''}${bad ? `<ul class="small" style="margin:0 0 6px;padding-left:18px">${bad}</ul>` : ''}
    <p class="muted small" style="margin:0">During a lock, Unraid\u2019s own firewall cuts the internet off for the server and its containers. If the hub can\u2019t unlock it, unlock in Unraid: <b>Settings \u2192 S71 Panic</b>, or <code>s71-panic unlock</code> in its terminal.</p>
    ${p.ok ? `<p class="dim small" style="margin:6px 0 0">${p.phoneWhy ? 'Phones can\u2019t unlock through it: ' + esc(p.phoneWhy) : `${p.phones} phone${p.phones === 1 ? '' : 's'} can unlock through it${p.relay ? ', over the relay too' : ''}`}. Version ${esc(p.version)}.</p>` : ''}
  </div>`;
}
async function askCode(title, text, kind, danger = true) {
  return new Promise((res) => {
    const pw = kind !== 'totp';
    const d = dialog(`<div class="body"><h3>${esc(title)}</h3><p class="muted">${text}</p>
      <label class="f"><span>${pw ? 'Hub password' : 'Code from your authenticator app'}</span>
      <input class="inp" id="scCode" ${pw ? 'type="password" autocomplete="current-password"' : 'inputmode="numeric" maxlength="8" autocomplete="one-time-code"'}></label></div>
      <div class="foot"><button class="btn primary ${danger ? 'danger' : ''}" data-ok>${esc(title.replace(/\?$/, ''))}</button><button class="btn" data-close>Cancel</button></div>`);
    const inp = $('#scCode', d.el);
    setTimeout(() => inp.focus(), 50);
    const ok = () => { const v = inp.value.trim(); if (!v) return inp.focus(); d.close(); res(v); };
    $('[data-ok]', d.el).onclick = ok;
    inp.addEventListener('keydown', (e) => { if (e.key === 'Enter') ok(); });
    d.el.parentNode.addEventListener('click', (e) => { if (e.target.closest('[data-close]') || e.target === d.el.parentNode) res(null); });
  });
}

const AP_TIMEOUT = { nothing: 'Do nothing', block: 'Sign that device out', panic: 'Press the panic button' };
const AP_SIGNINS = { always: 'Every new sign-in', away: 'Only during away hours', off: 'Never' };
const hh = (h) => String(h).padStart(2, '0') + ':00';

function approvalsCard(ap) {
  if (!ap) return '';
  const st = ap.settings;
  const strip = (ap.usual || []).map((u, h) => `<span class="ap-h ${u ? 'on' : ''} ${h === ap.hour ? 'now' : ''}" title="${hh(h)}: ${u ? 'usually on the hub' : 'usually away'}"></span>`).join('');
  const relay = ap.relay.on ? (ap.relay.connected ? '<span class="pill ok">relay connected</span>' : `<span class="pill warn">relay: ${esc(ap.relay.error || 'not connected')}</span>`) : '<span class="pill">no relay</span>';
  const pend = (ap.pending || []).filter((p) => p.kind !== 'login').map((p) => `<div class="row sv-row"><div><b>${esc(p.title)}</b><div class="muted small">${esc(p.text)}</div></div><div class="btns">
    ${p.held ? '' : '<button class="btn" data-id="' + esc(p.id) + '" data-ans="me">That was me</button>'}
    ${p.answers.includes('block') ? '<button class="btn" data-id="' + esc(p.id) + '" data-ans="block">Block</button>' : ''}
    <button class="btn danger" data-id="${esc(p.id)}" data-ans="panic">Panic</button></div></div>`).join('');
  const rec = (ap.recent || []).slice(0, 5).map((r) => `<div class="ap-rec"><div><b>${esc(r.title)}</b> <span class="pill ${r.answer === 'me' ? 'ok' : r.answer === 'timeout' ? '' : 'warn'}">${esc(r.result)}</span><div class="muted small">${esc(r.text)} · ${new Date(r.at).toLocaleString()}${r.by ? ' · ' + esc(r.by) : ''}</div></div></div>`).join('');
  return `<div class="card"><h3 class="sv-h">Phone prompts ${ap.away ? '<span class="pill warn">away hours now</span>' : ''} ${relay}</h3>
    <p class="muted small" style="margin:0 0 8px">The phones above get a prompt with <b>That was me</b>, <b>Block</b> and <b>Panic</b> for ${st.signIns === 'off' ? 'ransomware alerts' : st.signIns === 'away' ? 'sign-ins during away hours and ransomware alerts' : 'every new sign-in and ransomware alerts'}.
    ${st.hold ? 'During away hours a new sign-in waits until you approve it.' : ''} With no answer in ${st.timeout} minutes: ${esc(AP_TIMEOUT[st.onTimeout].toLowerCase())}.</p>
    ${ap.phones ? '' : '<p class="small" style="margin:0 0 8px"><b>Set up a phone first</b> (RaidPilot app: menu \u2192 Unlock the server). Until then, nothing is asked or held.</p>'}
    ${pend}
    <div class="ap-strip" aria-label="Your usual hours">${strip}</div>
    <div class="ap-legend dim small"><span>00</span><span>06</span><span>12</span><span>18</span><span>24</span></div>
    <p class="dim small" style="margin:4px 0 8px">${st.learn ? (ap.learned ? 'Bright: the hours you usually use the hub, learned from the last four weeks. The others count as away hours.' : 'Still learning your usual hours (it takes about two weeks of use).') : 'Learning is off.'}
    ${(st.away || []).length ? ' Also away: ' + st.away.map((r) => hh(r.from) + ' to ' + hh(r.to)).join(', ') + '.' : ''} Times are the server\u2019s (${esc(ap.zone)}).</p>
    <div class="btns"><button class="btn" id="apEdit">Change\u2026</button></div>
    ${rec ? '<h4 class="small muted" style="margin:14px 0 4px">Recent prompts</h4>' + rec : ''}
  </div>`;
}

async function editApprovals(ap, codeKind, done) {
  const st = ap.settings;
  const hours = (v) => Array.from({ length: 24 }, (_, h) => `<option value="${h}" ${h === v ? 'selected' : ''}>${hh(h)}</option>`).join('');
  const range = (r, i) => `<div class="row ap-range" data-i="${i}"><select class="inp" data-from>${hours(r.from)}</select> to <select class="inp" data-to>${hours(r.to)}</select> <button class="btn" data-del>Remove</button></div>`;
  const dl = dialog(`<div class="body"><h3>Phone prompts</h3>
    <label class="f"><span>Ask about</span><select class="inp" id="apSign">${Object.entries(AP_SIGNINS).map(([k, t]) => `<option value="${k}" ${st.signIns === k ? 'selected' : ''}>${t}</option>`).join('')}</select></label>
    <label class="switch" style="margin:8px 0"><input type="checkbox" id="apHold" ${st.hold ? 'checked' : ''}><span>During away hours, hold new sign-ins until I approve</span></label>
    <label class="switch" style="margin:8px 0"><input type="checkbox" id="apAlerts" ${st.alerts ? 'checked' : ''}><span>Ask about ransomware alerts</span></label>
    <label class="f"><span>If I don\u2019t answer within</span><select class="inp" id="apTime">${[2, 5, 10, 15, 30, 60].map((m) => `<option value="${m}" ${st.timeout === m ? 'selected' : ''}>${m} minutes</option>`).join('')}</select></label>
    <label class="f"><span>then</span><select class="inp" id="apThen">${Object.entries(AP_TIMEOUT).map(([k, t]) => `<option value="${k}" ${st.onTimeout === k ? 'selected' : ''}>${t}</option>`).join('')}</select></label>
    <p class="dim small" style="margin:0 0 8px">A held sign-in never gets in without your answer. Panic locks the server until you unlock it: internet, file sharing and containers.</p>
    <label class="switch" style="margin:8px 0"><input type="checkbox" id="apLearn" ${st.learn ? 'checked' : ''}><span>Learn my away hours from when I use the hub</span></label>
    <div class="f"><span>Always away (for example at night)</span><div id="apRanges">${st.away.map(range).join('')}</div><button class="btn" id="apAdd" style="margin-top:6px">Add hours</button></div>
    <label class="f"><span>${codeKind === 'totp' ? 'Code from your authenticator app' : 'Hub password'}</span><input class="inp" id="apCode" ${codeKind === 'totp' ? 'inputmode="numeric" maxlength="8" autocomplete="one-time-code"' : 'type="password" autocomplete="current-password"'}></label>
    </div><div class="foot"><button class="btn primary" data-ok>Save</button><button class="btn" data-close>Cancel</button></div>`);
  const box = $('#apRanges', dl.el);
  dl.el.addEventListener('click', (e) => {
    if (e.target.id === 'apAdd') { if (box.children.length < 6) box.insertAdjacentHTML('beforeend', range({ from: 23, to: 7 }, box.children.length)); return; }
    if (e.target.closest('[data-del]')) e.target.closest('.ap-range').remove();
  });
  $('[data-ok]', dl.el).onclick = async () => {
    const code = $('#apCode', dl.el).value.trim();
    if (!code) return $('#apCode', dl.el).focus();
    const settings = {
      signIns: $('#apSign', dl.el).value, hold: $('#apHold', dl.el).checked, alerts: $('#apAlerts', dl.el).checked,
      timeout: +$('#apTime', dl.el).value, onTimeout: $('#apThen', dl.el).value, learn: $('#apLearn', dl.el).checked,
      away: [...box.querySelectorAll('.ap-range')].map((r) => ({ from: +$('[data-from]', r).value, to: +$('[data-to]', r).value })).filter((r) => r.from !== r.to),
    };
    try { await api('PUT', '/api/approvals/settings', { settings, code }); dl.close(); toast('Saved'); done(); } catch (err) { toast(err.message, 'err'); }
  };
}

async function pageServer(el, pg) {
  const ACT = {
    reboot: ['Reboot the server?', 'Every container, VM and share stops, and the server starts again. The hub is back in a few minutes.'],
    shutdown: ['Shut the server down?', 'Everything stops and the server turns off. To start it again you need to press its power button (or wake it over the network).'],
    'array-stop': ['Stop the array?', 'Every share stops, and so does every container and VM on the array. The hub stops too if its data is on the array: start the array again in Unraid\u2019s page.'],
    'array-start': ['Start the array?', 'The disks are mounted and the shares, containers and VMs that start with the array come back.'],
    'smb-on': ['Turn SMB on?', 'Windows and Mac computers can reach the shares again.'],
    'nfs-on': ['Turn NFS on?', 'Linux computers can reach the NFS shares again.'],
  };
  async function run(action, label) {
    let code = '';
    if (ACT[action]) {
      code = await askCode(ACT[action][0], ACT[action][1], d.codeKind, !action.endsWith('-on') && action !== 'array-start');
      if (code == null) return;
    }
    try {
      await api('POST', '/api/server/action', { action, code });
      toast(label);
      setTimeout(load, 2500);
    } catch (e) { toast(e.message, 'err'); }
  }
  let d = {};
  const ago = (ms) => { const s = Math.round((Date.now() - ms) / 1000); return s < 90 ? s + ' s ago' : Math.round(s / 60) + ' min ago'; };
  async function load() {
    try { d = await api('GET', '/api/server'); d.keys = await api('GET', '/api/panic/keys').catch(() => []); d.ap = await api('GET', '/api/approvals').catch(() => null); d.sh = await api('GET', '/api/server/shares').catch(() => null); d.web = await api('GET', '/api/unraid/web').catch(() => null); } catch (e) { el.innerHTML = `<div class="card">${esc(e.message)}</div>`; return; }
    const help = d.helper;
    const needHelper = help ? '' : '<span class="dim small">Needs the helper (below)</span>';
    const arr = d.array || '';
    const arrOn = arr === 'started';
    const share = (k, name, on, locked, who) => `<div class="row sv-row"><div><b>${name}</b> <span class="pill ${help ? (on ? 'ok' : 'warn') : ''}">${help ? (on ? 'on' : locked ? 'off, kept off' : 'off') : 'unknown'}</span><div class="muted small">${who}</div></div>
      <div>${help ? (on ? `<button class="btn" data-a="${k}-off" data-l="${name} is turning off">Turn off</button>`
        : (locked ? '' : `<button class="btn" data-a="${k}-off" data-l="${name} stays off">Keep it off</button> `) + `<button class="btn" data-a="${k}-on" data-l="${name} is turning on">Turn on</button>`) : needHelper}</div></div>`;
    el.innerHTML = `<div class="sv">
      ${unraidPagesCard(d.web)}
      <div class="card"><h3 class="sv-h">Power</h3>
        <div class="row sv-row"><div><b>Reboot</b><div class="muted small">A clean restart, the same as Unraid\u2019s Reboot button.</div></div><div>${help ? '<button class="btn" data-a="reboot" data-l="The server is rebooting">Reboot</button>' : needHelper}</div></div>
        <div class="row sv-row"><div><b>Shut down</b><div class="muted small">A clean shut-down. It stays off until someone presses its power button.</div></div><div>${help ? '<button class="btn danger" data-a="shutdown" data-l="The server is shutting down">Shut down</button>' : needHelper}</div></div>
      </div>
      <div class="card"><h3 class="sv-h">Array</h3>
        <div class="row sv-row"><div><b>The array is ${esc(arr || 'unknown')}</b><div class="muted small">${d.unraid ? 'Through the Unraid API.' : 'Set UNRAID_URL and UNRAID_API_KEY in the container settings.'}</div></div>
        <div>${!d.unraid ? '' : arrOn ? '<button class="btn danger" data-a="array-stop" data-l="Stopping the array">Stop the array</button>' : arr === 'stopped' ? '<button class="btn" data-a="array-start" data-l="Starting the array">Start the array</button>' : ''}</div></div>
      </div>
      <div class="card"><h3 class="sv-h">File sharing</h3>
        <p class="muted small" style="margin:0 0 6px">Turned off here, sharing stays off, even when the array starts again, until you turn it on. Turning it off needs no password.</p>
        ${share('smb', 'SMB', d.smb, d.smbLocked, 'Windows and Mac computers')}
        ${share('nfs', 'NFS', d.nfs, d.nfsLocked, 'Linux computers')}
      </div>
      <div class="card"><h3 class="sv-h">Phones that can unlock the server</h3>
        <p class="muted small" style="margin:0 0 6px">After the panic button, these phones can unlock from anywhere, with a fingerprint or face on the phone and your hub code. Add one in the RaidPilot app: menu → Unlock the server.</p>
        ${(d.keys || []).length ? d.keys.map((k) => `<div class="row sv-row"><div><b>${esc(k.device)}</b><div class="muted small">Added ${new Date(k.added).toLocaleDateString()}${k.used ? ' · last unlocked ' + new Date(k.used).toLocaleString() : ''}</div></div><div><button class="btn" data-key="${esc(k.id)}" data-name="${esc(k.device)}">Remove</button></div></div>`).join('') : '<p class="dim small" style="margin:0">None yet. Without one, the server unlocks only from your home network.</p>'}
      </div>
      ${approvalsCard(d.ap)}
      ${pluginCard(d.plugin)}
      ${sharesCard(d.sh, d.helper)}
      <div class="card"><h3 class="sv-h">RaidPilot helper ${help ? (d.helperVersion < 4 ? '<span class="pill warn">running an older version: paste the script again</span>' : '<span class="pill ok">running</span>') : d.seen ? '<span class="pill warn">not heard from since ' + ago(d.seen) + '</span>' : '<span class="pill warn">not set up</span>'}</h3>
        <p class="muted small" style="margin:0">Unraid\u2019s API can\u2019t reboot, shut down, turn file sharing off or wake a sleeping computer, so a small script does it. The hub leaves a request in its folder and the script carries it out within seconds. The hub never needs your root password.</p>
        <ol class="small sv-steps">
          <li>In Unraid, install <b>User Scripts</b> from Apps, if you haven\u2019t.</li>
          <li>Settings \u2192 User Scripts \u2192 <b>Add new script</b>, name it <code>s71-hub-helper</code>.</li>
          <li>Edit it, and paste in the script below in place of what\u2019s there.</li>
          <li>Set its schedule to <b>Custom</b> with <code>* * * * *</code>, and press <b>Apply</b>.</li>
        </ol>
        <div class="btns"><button class="btn primary" id="svCopy">Copy the script</button> <button class="btn" id="svShow">Show it</button></div>
        <pre class="sv-script hidden" id="svScript"></pre>
        <p class="small" style="margin:8px 0 0"><b>If the hub can\u2019t unlock the server</b> after the panic button (Docker or the hub won\u2019t start), the helper also gives Unraid an <code>s71-unlock</code> command. In the Unraid terminal, at home or over your VPN, run <code>s71-unlock</code>, or <code>s71-unlock --restore</code> to also start again what was running. It takes the Cloudflare rule down, calls the router\u2019s unlock address, lets file sharing back on and puts autostart back, and the hub starts unlocked.</p>
        <p class="dim small" style="margin:8px 0 0">It reads requests from <code>${esc(d.dir || '')}</code>. Don\u2019t share the appdata folder over SMB, so no computer can leave a request there.</p>
      </div></div>`;
  }
  el.addEventListener('click', async (e) => {
    const b = e.target.closest('[data-a]');
    if (b) return run(b.dataset.a, b.dataset.l);
    const sw = e.target.closest('[data-sw]');
    if (sw) return sharesClick(sw, d.sh, d.codeKind, load);
    if (e.target.id === 'apEdit') return editApprovals(d.ap, d.codeKind, load);
    const ans = e.target.closest('[data-ans]');
    if (ans) {
      try { const r = await api('POST', '/api/approvals/' + encodeURIComponent(ans.dataset.id), { answer: ans.dataset.ans }); toast(r.result); load(); } catch (err) { toast(err.message, 'err'); }
      return;
    }
    const k = e.target.closest('[data-key]');
    if (k) {
      if (!(await confirmBox('Remove ' + k.dataset.name + '?', 'It can no longer unlock the server after the panic button.', 'Remove', true))) return;
      try { await api('DELETE', '/api/panic/keys/' + encodeURIComponent(k.dataset.key)); toast('Removed'); load(); } catch (err) { toast(err.message, 'err'); }
      return;
    }
    if (e.target.id === 'svCopy' || e.target.id === 'svShow') {
      let sc;
      try { sc = await (await fetch('/api/server/helper.sh')).text(); } catch { return toast('Could not get the script', 'err'); }
      if (e.target.id === 'svShow') { const p = $('#svScript', el); p.textContent = sc; p.classList.toggle('hidden'); return; }
      try { await navigator.clipboard.writeText(sc); toast('Script copied'); } catch { const p = $('#svScript', el); p.textContent = sc; p.classList.remove('hidden'); toast('Select the script below and copy it'); }
    }
  });
  el.addEventListener('toggle', (e) => { if (e.target.classList.contains('sw-list')) sharesCard.open = e.target.open; }, true);
  await load();
  pg.timers.push(setInterval(() => { if (el.isConnected && !document.querySelector('.backdrop')) load(); }, 10000));
}

// ---------------------------------------------------------------- Pi-hole and phones
const fmtSize = (n) => !n ? '0 B' : n < 1024 ? n + ' B' : n < 1048576 ? (n / 1024).toFixed(0) + ' KB' : n < 1073741824 ? (n / 1048576).toFixed(1) + ' MB' : (n / 1073741824).toFixed(2) + ' GB';
const fmtNum = (n) => (n ?? 0).toLocaleString();

// Pi-hole charts. Allowed and blocked keep these two colours everywhere (checked for
// colour-blind separation and 3:1 contrast on the dark card).
const PH_C = { allowed: '#338ced', blocked: '#e76624' };
const phTip = (() => {
  let t;
  return {
    show(html, x, y) {
      if (!t) { t = document.createElement('div'); t.className = 'ph-tip'; document.body.appendChild(t); }
      t.innerHTML = html; t.style.display = 'block';
      const r = t.getBoundingClientRect();
      t.style.left = Math.max(8, Math.min(x + 14, innerWidth - r.width - 8)) + 'px';
      t.style.top = Math.max(8, y - r.height - 12) + 'px';
    },
    hide() { if (t) t.style.display = 'none'; },
  };
})();
const phClock = (ts) => new Date(ts * 1000).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
const phDur = (sec) => { sec = Math.max(0, Math.round(sec)); const d = Math.floor(sec / 86400), h = Math.floor(sec % 86400 / 3600), m = Math.floor(sec % 3600 / 60); return d ? `${d} d ${h} h` : h ? `${h} h ${m} min` : `${m} min`; };
const phPct = (a, b) => b ? (100 * a / b).toFixed(1) + '%' : '0%';
// A round axis top: 1, 2 or 5 times a power of ten.
const phNice = (v) => { if (v <= 0) return 1; const p = 10 ** Math.floor(Math.log10(v)); return [1, 2, 2.5, 5, 10].map((k) => k * p).find((x) => x >= v); };

// Lookups per 10 minutes over the last day: allowed stacked on blocked, one shared axis.
function phHistory(box, hist) {
  hist = (hist || []).filter((h) => h && h.timestamp);
  if (!hist.length) { box.innerHTML = '<div class="empty">No history yet.</div>'; return; }
  const W = Math.max(320, box.clientWidth || 800), H = 190, top = 8, base = H - 22, left = 0, right = 40;
  const n = hist.length, step = (W - left - right) / n, gap = step >= 5 ? 2 : step >= 3 ? 1 : 0, bw = Math.max(1, step - gap);
  const labelEvery = step * 18 >= 80 ? 3 : step * 36 >= 80 ? 6 : 12; // hours between time labels
  const max = phNice(Math.max(1, ...hist.map((h) => h.total || 0)));
  const y = (v) => (base - top) * v / max;
  let g = '';
  for (const f of [0.5, 1]) g += `<line x1="${left}" x2="${W - right}" y1="${base - y(max * f)}" y2="${base - y(max * f)}" stroke="#ffffff1a"/><text x="${W - right + 6}" y="${base - y(max * f) + 4}" class="ph-ax">${fmtNum(max * f)}</text>`;
  g += `<line x1="${left}" x2="${W - right}" y1="${base}" y2="${base}" stroke="#ffffff33"/>`;
  let bars = '';
  hist.forEach((h, i) => {
    const x = left + i * step + gap / 2, hb = y(h.blocked || 0), ha = y(Math.max(0, (h.total || 0) - (h.blocked || 0)));
    const r = Math.min(2, bw / 2);
    if (hb >= 0.5) bars += `<rect x="${x.toFixed(1)}" y="${(base - hb).toFixed(1)}" width="${bw.toFixed(1)}" height="${hb.toFixed(1)}" rx="${r}" fill="${PH_C.blocked}"/>`;
    if (ha >= 0.5) bars += `<rect x="${x.toFixed(1)}" y="${(base - hb - (hb >= 0.5 ? gap : 0) - ha).toFixed(1)}" width="${bw.toFixed(1)}" height="${ha.toFixed(1)}" rx="${r}" fill="${PH_C.allowed}"/>`;
    const d = new Date(h.timestamp * 1000);
    if (d.getMinutes() < 10 && d.getHours() % labelEvery === 0) g += `<text x="${(x + bw / 2).toFixed(1)}" y="${H - 6}" text-anchor="middle" class="ph-ax">${phClock(h.timestamp)}</text>`;
  });
  box.innerHTML = `<svg width="${W}" height="${H}" role="img" aria-label="Lookups per 10 minutes over the last day, allowed and blocked">${g}${bars}<rect class="ph-hl" x="0" y="${top}" width="${step}" height="${base - top}" fill="#ffffff12" style="display:none"/><rect x="0" y="0" width="${W - right}" height="${H}" fill="transparent" class="ph-hit"/></svg>`;
  const svg = box.firstChild, hl = svg.querySelector('.ph-hl');
  svg.querySelector('.ph-hit').onmousemove = (e) => {
    const i = Math.min(n - 1, Math.max(0, Math.floor((e.offsetX - left) / step))), h = hist[i];
    hl.setAttribute('x', left + i * step); hl.style.display = '';
    const al = Math.max(0, h.total - h.blocked);
    phTip.show(`<b>${phClock(h.timestamp)}–${phClock(h.timestamp + 600)}</b><div><i style="background:${PH_C.allowed}"></i>Allowed ${fmtNum(al)}</div><div><i style="background:${PH_C.blocked}"></i>Blocked ${fmtNum(h.blocked)} (${phPct(h.blocked, h.total)})</div><div class="dim">From cache ${fmtNum(h.cached)}</div>`, e.clientX, e.clientY);
  };
  svg.querySelector('.ph-hit').onmouseleave = () => { hl.style.display = 'none'; phTip.hide(); };
}

// Lookups a minute, as the live view measures them: one line, with a hover readout.
function phSpark(box, pts) {
  const W = Math.max(240, box.clientWidth || 500), H = 90, top = 16, base = H - 4;
  if (pts.length < 2) { box.innerHTML = '<div class="dim small" style="padding:30px 0;text-align:center">Measuring… the line starts after a few seconds.</div>'; return; }
  const t0 = pts[0].t, t1 = pts[pts.length - 1].t, span = Math.max(1, t1 - t0);
  const max = phNice(Math.max(1, ...pts.map((p) => p.v)));
  const X = (t) => (t - t0) / span * (W - 4) + 2, Y = (v) => base - (base - top) * v / max;
  const d = pts.map((p, i) => `${i ? 'L' : 'M'}${X(p.t).toFixed(1)},${Y(p.v).toFixed(1)}`).join('');
  box.innerHTML = `<svg width="${W}" height="${H}" role="img" aria-label="Lookups a minute, last few minutes"><line x1="0" x2="${W}" y1="${Y(max)}" y2="${Y(max)}" stroke="#ffffff1a"/><text x="${W - 4}" y="${Y(max) - 3 > 10 ? Y(max) - 3 : Y(max) + 12}" text-anchor="end" class="ph-ax">${fmtNum(max)}/min</text><line x1="0" x2="${W}" y1="${base}" y2="${base}" stroke="#ffffff33"/><path d="${d}" fill="none" stroke="${PH_C.allowed}" stroke-width="2" stroke-linejoin="round" stroke-linecap="round"/><line class="ph-cx" y1="${top}" y2="${base}" stroke="#ffffff55" style="display:none"/><circle class="ph-dot" r="4" fill="${PH_C.allowed}" stroke="var(--card)" stroke-width="2" style="display:none"/><rect width="${W}" height="${H}" fill="transparent" class="ph-hit"/></svg>`;
  const svg = box.firstChild, cx = svg.querySelector('.ph-cx'), dot = svg.querySelector('.ph-dot');
  svg.querySelector('.ph-hit').onmousemove = (e) => {
    const t = t0 + (e.offsetX - 2) / (W - 4) * span;
    const p = pts.reduce((a, b) => Math.abs(b.t - t) < Math.abs(a.t - t) ? b : a);
    cx.setAttribute('x1', X(p.t)); cx.setAttribute('x2', X(p.t)); cx.style.display = '';
    dot.setAttribute('cx', X(p.t)); dot.setAttribute('cy', Y(p.v)); dot.style.display = '';
    phTip.show(`<b>${new Date(p.t).toLocaleTimeString()}</b><div>${fmtNum(Math.round(p.v))} lookups a minute</div>`, e.clientX, e.clientY);
  };
  svg.querySelector('.ph-hit').onmouseleave = () => { cx.style.display = 'none'; dot.style.display = 'none'; phTip.hide(); };
}

// A ranked breakdown: one hue, the value and share written out on every row.
const phBreak = (rows, total) => {
  rows = rows.filter((r) => r[1] > 0).sort((a, b) => b[1] - a[1]);
  if (!rows.length) return '<div class="dim small">Nothing yet.</div>';
  const max = rows[0][1];
  return rows.map(([k, v, hint]) => `<div class="ph-bar"${hint ? ` title="${esc(hint)}"` : ''}><span class="k">${esc(k)}</span><span class="b"><i style="width:${Math.max(1, 100 * v / max)}%"></i></span><span class="v">${fmtNum(v)}<span class="dim"> · ${phPct(v, total)}</span></span></div>`).join('');
};
const PH_STATUS = {
  FORWARDED: ['Asked the internet', 'Pi-hole asked its upstream server'], CACHE: ['Answered from cache', 'Pi-hole already knew the answer'], CACHE_STALE: ['From cache (refreshing)', 'An expired answer served while Pi-hole fetched a new one'],
  GRAVITY: ['Blocked by a list', 'On one of your blocklists'], REGEX: ['Blocked by a pattern', 'Matched one of your block patterns'], DENYLIST: ['Blocked by you', 'On your Always blocked list'],
  GRAVITY_CNAME: ['Blocked (hidden behind an alias)', 'The name pointed to a blocked name'], REGEX_CNAME: ['Blocked by a pattern (alias)', ''], DENYLIST_CNAME: ['Blocked by you (alias)', ''],
  EXTERNAL_BLOCKED_IP: ['Blocked upstream', 'The upstream server blocked it'], EXTERNAL_BLOCKED_NULL: ['Blocked upstream', ''], EXTERNAL_BLOCKED_NXRA: ['Blocked upstream', ''], EXTERNAL_BLOCKED_EDE15: ['Blocked upstream', ''],
  RETRIED: ['Retried', 'Pi-hole asked again after no answer'], RETRIED_DNSSEC: ['Retried for DNSSEC', ''], IN_PROGRESS: ['Still waiting', ''], DBBUSY: ['Refused while busy', 'Pi-hole was updating its lists'], SPECIAL_DOMAIN: ['Special name', 'e.g. a canary domain that turns off encrypted DNS in browsers'], UNKNOWN: ['Unknown', ''],
};
const PH_REPLY = { IP: 'An address', CNAME: 'An alias', NODATA: 'No such record', NXDOMAIN: 'No such name', DOMAIN: 'A name', RRNAME: 'A record name', SERVFAIL: 'Server failure', REFUSED: 'Refused', NOTIMP: 'Not supported', DNSSEC: 'DNSSEC data', BLOB: 'Other data', OTHER: 'Other', NONE: 'No reply', UNKNOWN: 'Unknown' };
const phStatusName = (st) => (PH_STATUS[st] || [st])[0];

// Whether the hub's page and an address are on the same site (the same last two parts of the
// host name, or the same host), so that a Strict sign-in cookie carries into a frame.
const frameSameSite = (open) => {
  let h; try { h = new URL(open).hostname; } catch { return true; }
  const site = (x) => (/^[\d.]+$|:/.test(x) ? x : x.split('.').slice(-2).join('.'));
  return site(h) === site(location.hostname);
};

// Torrents: search every indexer in Prowlarr and send results to qBittorrent. The hub talks to
// both, so Prowlarr's API key and qBittorrent's password never reach the browser.
const TR_CATS = [['', 'All categories'], ['2000', 'Movies'], ['5000', 'TV'], ['3000', 'Music and audio'], ['7000', 'Books'], ['4000', 'PC and software'], ['1000', 'Console and games'], ['8000', 'Other']];
const trState = (s) => {
  if (/^(paused|stopped)/.test(s)) return ['Paused', ''];
  if (/^(error|missingFiles)$/.test(s)) return ['Error', 'bad'];
  if (/^(uploading|forcedUP)$/.test(s)) return ['Seeding', 'ok'];
  if (s === 'stalledUP' || s === 'queuedUP') return ['Done', 'ok'];
  if (s === 'stalledDL') return ['Waiting for peers', 'warn'];
  if (s === 'metaDL' || s === 'forcedMetaDL') return ['Getting details', 'accent'];
  if (/^checking/.test(s) || s === 'moving' || s === 'allocating') return ['Checking', ''];
  if (s === 'queuedDL') return ['Queued', ''];
  return ['Downloading', 'accent'];
};
const trEta = (s) => { if (!s || s >= 8640000) return ''; if (s < 60) return s + ' s'; if (s < 3600) return Math.round(s / 60) + ' min'; if (s < 86400) return (s / 3600).toFixed(1) + ' h'; return Math.round(s / 86400) + ' d'; };

async function pageTorrents(el, pg, sub) {
  let cfg = await api('GET', '/api/torrents');
  const mine = !!cfg.person; // somebody the owner opened Torrents to: no settings, and only their own downloads
  let tab = !mine && (sub === 'settings' || (!cfg.prowlarr && !cfg.qbit)) ? 'settings' : 'search';
  const q = { text: '', cat: '', indexer: '' };
  let indexers = null, results = null, searchErr = '', searching = false, sortKey = 'seeders', sortDir = -1;
  let downloads = null, dlErr = '';
  const head = `<h1>Torrents</h1><p class="sub">${mine ? "Search and download with the server's qBittorrent. You see the downloads you added; they're saved in a folder with your username." : 'Search all your indexers in Prowlarr and send what you pick to qBittorrent.'}</p>`;
  const tabs = () => mine ? '' : `<div class="lg-tabs">${[['search', 'Search'], ['settings', 'Settings']].map(([k, t]) => `<button class="${tab === k ? 'on' : ''}" data-tab="${k}">${t}</button>`).join('')}</div>`;

  const sorted = () => {
    const r = [...(results || [])];
    const v = (x) => sortKey === 'size' ? x.size : sortKey === 'age' ? -(Date.parse(x.published) || 0) : x.seeders;
    return r.sort((a, b) => (v(a) - v(b)) * sortDir);
  };
  const drawResults = () => {
    const box = $('#trRes', el); if (!box) return;
    if (searching) { box.innerHTML = '<div class="card muted"><span class="spin"></span> Asking your indexers… slow ones can take up to a minute.</div>'; return; }
    if (searchErr) { box.innerHTML = `<div class="err">${esc(searchErr)}</div>`; return; }
    if (!results) { box.innerHTML = ''; return; }
    if (!results.length) { box.innerHTML = '<div class="card empty">Nothing found. Try fewer words or another category.</div>'; return; }
    const th = (k, t) => `<th><button class="btn link sm" data-sort="${k}" style="padding:0;height:auto;color:${sortKey === k ? 'var(--text)' : 'var(--muted)'}">${t}${sortKey === k ? (sortDir < 0 ? ' ↓' : ' ↑') : ''}</button></th>`;
    const opts = [['seeders|-1', 'Most seeders'], ['seeders|1', 'Fewest seeders'], ['size|-1', 'Largest'], ['size|1', 'Smallest'], ['age|-1', 'Newest'], ['age|1', 'Oldest']];
    box.innerHTML = `<div class="row" style="margin:0 0 6px"><span class="dim small" style="flex:1">${results.length} result${results.length === 1 ? '' : 's'}</span><select class="inp" id="trSort" aria-label="Sort by" style="width:auto;height:30px">${opts.map(([v, t]) => `<option value="${v}" ${v === sortKey + '|' + sortDir ? 'selected' : ''}>${t}</option>`).join('')}</select></div><div class="card" style="padding:4px 8px"><table class="t tr-res"><tr><th>Name</th>${th('size', 'Size')}${th('seeders', 'Seeders')}<th>Indexer</th>${th('age', 'Age')}<th></th></tr>
      ${sorted().map((x) => `<tr><td data-l="Name"><div><div class="tr-name">${x.info ? `<a href="${esc(x.info)}" target="_blank" rel="noopener noreferrer">${esc(x.title)}</a>` : esc(x.title)}</div>${x.category ? `<div class="dim small">${esc(x.category)}</div>` : ''}</div></td>
        <td data-l="Size" class="tr-nw">${bytes(x.size)}</td><td data-l="Seeders" class="tr-nw"><span style="color:${x.seeders > 0 ? 'var(--ok)' : 'var(--dim)'}">${fmtNum(x.seeders)}</span> <span class="dim">/ ${fmtNum(x.leechers)}</span></td>
        <td data-l="Indexer" class="small">${esc(x.indexer)}</td><td data-l="Age" class="small tr-nw">${x.published ? ago(x.published) : ''}</td>
        <td style="text-align:right"><button class="btn sm primary" data-get="${esc(x.id)}">Download</button></td></tr>`).join('')}</table></div>`;
    $('#trSort', box).onchange = (e) => { const [k, d] = e.target.value.split('|'); sortKey = k; sortDir = +d; drawResults(); };
    $$('[data-sort]', box).forEach((b) => { b.onclick = () => { const k = b.dataset.sort; sortDir = sortKey === k ? -sortDir : -1; sortKey = k; drawResults(); }; });
    $$('[data-get]', box).forEach((b) => { b.onclick = async () => {
      b.disabled = true; b.innerHTML = '<span class="spin"></span>';
      try { await api('POST', '/api/torrents/add', { id: b.dataset.get }); b.textContent = 'Sent'; toast('Sent to qBittorrent'); loadDownloads(); }
      catch (e) { toast(e.message, 'bad'); b.disabled = false; b.textContent = 'Download'; }
    }; });
  };
  const drawDownloads = () => {
    const box = $('#trDl', el); if (!box) return;
    if (!cfg.qbit) { box.innerHTML = `<div class="card muted">${mine ? "Downloading isn't set up yet. Ask the owner of this RaidPilot." : 'Connect qBittorrent in Settings to see downloads here.'}</div>`; return; }
    if (dlErr) { box.innerHTML = `<div class="err">${esc(dlErr)}</div>`; return; }
    if (!downloads) { box.innerHTML = '<div class="card muted"><span class="spin"></span> Loading…</div>'; return; }
    if (!downloads.length) { box.innerHTML = `<div class="card empty">${mine ? "You haven't downloaded anything yet." : 'Nothing in qBittorrent yet.'}</div>`; return; }
    box.innerHTML = `<div class="card" style="padding:4px 8px"><table class="t tr-dl"><tr><th>Name</th><th>Progress</th><th>Speed</th><th>State</th><th></th></tr>
      ${downloads.map((d) => { const [st, cls] = trState(d.state), paused = /^(paused|stopped)/.test(d.state), pct = Math.floor(d.progress * 1000) / 10; return `<tr>
        <td data-l="Name"><div><div class="tr-name">${esc(d.name)}</div><div class="dim small">${bytes(d.size)}${d.category ? ' · ' + esc(d.category) : ''}${d.by ? ' · added by ' + esc(d.by) : ''}</div></div></td>
        <td data-l="Progress" class="tr-prog"><div style="flex:1;min-width:0"><div class="bar"><i style="width:${pct}%"></i></div><div class="dim small">${pct}%${d.progress < 1 && trEta(d.eta) ? ' · ' + trEta(d.eta) + ' left' : ''}</div></div></td>
        <td data-l="Speed" class="small tr-nw">↓ ${bytes(d.dlspeed)}/s<br><span class="dim">↑ ${bytes(d.upspeed)}/s</span></td>
        <td data-l="State"><div><span class="pill ${cls}" style="white-space:nowrap">${st}</span><div class="dim small">${fmtNum(d.num_seeds)} seeds · ${fmtNum(d.num_leechs)} peers</div></div></td>
        <td style="text-align:right;white-space:nowrap"><button class="btn sm" data-${paused ? 'resume' : 'pause'}="${esc(d.hash)}">${paused ? 'Resume' : 'Pause'}</button> <button class="btn sm danger" data-rm="${esc(d.hash)}" data-name="${esc(d.name)}">Remove</button></td></tr>`; }).join('')}</table></div>`;
    $$('[data-pause],[data-resume]', box).forEach((b) => { b.onclick = async () => {
      const act = 'pause' in b.dataset ? 'pause' : 'resume'; b.disabled = true;
      try { await api('POST', `/api/torrents/downloads/${b.dataset[act]}/${act}`); } catch (e) { toast(e.message, 'bad'); }
      loadDownloads();
    }; });
    $$('[data-rm]', box).forEach((b) => { b.onclick = () => {
      const d = dialog(`<div class="body"><h3>Remove this torrent?</h3><p class="muted" style="word-break:break-word">${esc(b.dataset.name)}</p>
        <label class="radio"><input type="checkbox" id="trFiles"> Also delete the downloaded files</label></div>
        <div class="foot"><button class="btn primary danger" data-ok>Remove</button><button class="btn" data-close>Cancel</button></div>`);
      $('[data-ok]', d.el).onclick = async () => {
        const files = $('#trFiles', d.el).checked; d.close();
        try { await api('DELETE', `/api/torrents/downloads/${b.dataset.rm}${files ? '?files=1' : ''}`); toast('Removed'); } catch (e) { toast(e.message, 'bad'); }
        loadDownloads();
      };
    }; });
  };
  let loading = false;
  const loadDownloads = async () => {
    if (!cfg.qbit || loading || pg.dead) return;
    loading = true;
    try { downloads = (await api('GET', '/api/torrents/downloads')).downloads; dlErr = ''; } catch (e) { dlErr = e.message; }
    loading = false;
    if (tab === 'search') drawDownloads();
  };
  const runSearch = async () => {
    q.text = $('#trQ', el).value.trim(); q.cat = $('#trCat', el).value; q.indexer = $('#trIdx', el).value;
    if (!q.text) { $('#trQ', el).focus(); return; }
    searching = true; searchErr = ''; drawResults();
    $('#trGo', el).disabled = true;
    try { results = (await api('GET', `/api/torrents/search?q=${encodeURIComponent(q.text)}&cat=${q.cat}&indexer=${q.indexer}`)).results; } catch (e) { searchErr = e.message; results = null; }
    searching = false;
    if (pg.dead || tab !== 'search') return;
    $('#trGo', el).disabled = false;
    drawResults();
  };
  const addMagnet = () => {
    const d = dialog(`<div class="body"><h3>Add a magnet link</h3><label class="f"><span>Magnet link</span><input class="inp mono" id="trMag" placeholder="magnet:?xt=urn:btih:…" autocomplete="off"></label></div>
      <div class="foot"><button class="btn primary" data-ok>Add</button><button class="btn" data-close>Cancel</button></div>`);
    $('#trMag', d.el).focus();
    $('[data-ok]', d.el).onclick = async () => {
      try { await api('POST', '/api/torrents/add', { magnet: $('#trMag', d.el).value }); d.close(); toast('Sent to qBittorrent'); loadDownloads(); } catch (e) { toast(e.message, 'bad'); }
    };
  };

  const draw = () => {
    if (pg.dead) return;
    if (tab === 'settings') return drawSettings();
    el.innerHTML = head + tabs() + (cfg.prowlarr ? `<div class="card"><form class="row" id="trForm">
        <input class="inp grow" id="trQ" placeholder="Search, e.g. ubuntu 24.04" value="${esc(q.text)}" aria-label="Search" style="flex:2 1 220px;width:auto">
        <select class="inp" id="trCat" aria-label="Category" style="flex:1 1 150px;width:auto">${TR_CATS.map(([v, t]) => `<option value="${v}" ${q.cat === v ? 'selected' : ''}>${t}</option>`).join('')}</select>
        <select class="inp" id="trIdx" aria-label="Indexer" style="flex:1 1 150px;width:auto"><option value="">All indexers</option>${(indexers || []).map((x) => `<option value="${x.id}" ${q.indexer === String(x.id) ? 'selected' : ''}>${esc(x.name)}</option>`).join('')}</select>
        <button class="btn primary" id="trGo" ${searching ? 'disabled' : ''}>${icon('search', 15)} Search</button></form></div>
        <div id="trRes" style="margin-top:12px"></div>` : `<div class="card muted">${mine ? "Searching isn't set up yet. Ask the owner of this RaidPilot." : 'Connect Prowlarr in Settings to search.'}</div>`) + `
      <div class="row" style="margin-top:28px;margin-bottom:10px"><h2 style="margin:0;flex:1">Downloads</h2>${cfg.qbit ? '<button class="btn sm" id="trMagnet">Add a magnet link</button>' : ''}</div>
      <div id="trDl"></div>`;
    wireTabs();
    if ($('#trForm', el)) $('#trForm', el).onsubmit = (e) => { e.preventDefault(); runSearch(); };
    if ($('#trMagnet', el)) $('#trMagnet', el).onclick = addMagnet;
    drawResults(); drawDownloads();
  };
  const drawSettings = () => {
    el.innerHTML = head + tabs() + `<h2 style="margin-top:8px">Prowlarr</h2>
      <div class="cards">
        <div class="setting"><div class="txt"><b>Address</b><span>Where the hub reaches Prowlarr on your network.</span></div><input class="inp" id="trPu" data-ah="prowlarr" style="max-width:340px" placeholder="http://192.168.1.10:9696" value="${esc(cfg.prowlarrUrl)}"></div>
        <div class="setting"><div class="txt"><b>API key</b><span>Prowlarr: Settings, General, API Key.${cfg.prowlarrKeySet ? ' Saved; leave empty to keep it.' : ''}</span></div><input class="inp" id="trPk" type="password" autocomplete="off" style="max-width:340px" placeholder="${cfg.prowlarrKeySet ? '••••••••' : ''}"></div>
      </div>
      <h2>qBittorrent</h2>
      <div class="cards">
        <div class="setting"><div class="txt"><b>Address</b><span>Its Web UI (qBittorrent: Tools, Options, Web UI).</span></div><input class="inp" id="trQu" data-ah="qbit" style="max-width:340px" placeholder="http://192.168.1.10:8080" value="${esc(cfg.qbitUrl)}"></div>
        <div class="setting"><div class="txt"><b>User name</b><span>The Web UI's user name.</span></div><input class="inp" id="trQn" autocomplete="off" style="max-width:340px" value="${esc(cfg.qbitUser)}"></div>
        <div class="setting"><div class="txt"><b>Password</b><span>${cfg.qbitPassSet ? 'Saved; leave empty to keep it.' : 'The Web UI\'s password.'}</span></div><input class="inp" id="trQp" type="password" autocomplete="off" style="max-width:340px" placeholder="${cfg.qbitPassSet ? '••••••••' : ''}"></div>
        <div class="setting"><div class="txt"><b>Category</b><span>Optional. What the hub adds goes in this qBittorrent category.</span></div><input class="inp" id="trCatSet" style="max-width:340px" placeholder="e.g. hub" value="${esc(cfg.category)}"></div>
        <div class="setting"><div class="txt"><b>Save to</b><span>Optional. A folder as qBittorrent sees it. Empty: qBittorrent's default.</span></div><input class="inp" id="trSave" style="max-width:340px" placeholder="/downloads" value="${esc(cfg.savePath)}"></div>
      </div>
      <div class="row" style="margin-top:14px"><button class="btn primary" id="trSaveBtn">Connect</button></div>`;
    wireTabs();
    $('#trSaveBtn', el).onclick = async (ev) => {
      const b = ev.currentTarget;
      b.disabled = true; b.innerHTML = '<span class="spin"></span> Connecting…';
      try {
        cfg = await api('PUT', '/api/torrents/settings', { prowlarrUrl: $('#trPu').value, prowlarrKey: $('#trPk').value, qbitUrl: $('#trQu').value, qbitUser: $('#trQn').value, qbitPass: $('#trQp').value, category: $('#trCatSet').value, savePath: $('#trSave').value });
        toast('Saved and connected'); indexers = null; downloads = null; tab = 'search'; history.replaceState(null, '', '#/torrents');
        draw(); loadIndexers(); loadDownloads();
      } catch (e) { toast(e.message, 'bad'); b.disabled = false; b.textContent = 'Connect'; }
    };
  };
  const wireTabs = () => $$('[data-tab]', el).forEach((b) => { b.onclick = () => { tab = b.dataset.tab; history.replaceState(null, '', '#/torrents' + (tab === 'settings' ? '/settings' : '')); draw(); if (tab === 'search') loadDownloads(); }; });
  const loadIndexers = async () => {
    if (!cfg.prowlarr) return;
    try { indexers = (await api('GET', '/api/torrents/indexers')).indexers; } catch { indexers = []; }
    const s = $('#trIdx', el); if (!s || pg.dead) return;
    const cur = s.value;
    s.innerHTML = '<option value="">All indexers</option>' + indexers.map((x) => `<option value="${x.id}" ${cur === String(x.id) ? 'selected' : ''}>${esc(x.name)}</option>`).join('');
  };

  draw();
  loadIndexers(); loadDownloads();
  // Downloads refresh every few seconds while the page is in view (every() skips hidden tabs).
  every(pg, 3000, () => { if (tab === 'search' && !$('.backdrop')) loadDownloads(); });
  const onVis = () => { if (!document.hidden && tab === 'search') loadDownloads(); };
  document.addEventListener('visibilitychange', onVis);
  pg.onLeave = () => document.removeEventListener('visibilitychange', onVis);
}

// The hub's companions (Fastmail, Thunderbird, the isolated browser) are containers of their own. These
// help to add one: a command that puts its template on the server with everything filled in but the
// password, and a card that looks for the container until it's there (containers.go).
const boxCommand = (dir, box, frame, hub) => {
  const from = [...new Set([location.origin, hub])].filter((o) => /^https?:\/\/[\w.:[\]-]+$/.test(o || '')).join(' ');
  return `f=/boot/config/plugins/dockerMan/templates-user/my-${box}.xml; [ -s $f ] && echo "It is there already" || { x=$(curl -fsSL https://raw.githubusercontent.com/elremeithi/s71-hub/main/${dir}/s71-${dir}.xml) && echo "$x" | sed 's|\\(Target="${frame}".*>\\)</Config>|\\1${from}</Config>|' > $f && echo Done; }`;
};
const boxSteps = (b, found) => `<div class="card"><b>Add ${esc(b.box)}</b>
  <ol class="muted" style="margin:8px 0 0;padding-left:20px;line-height:1.7">
    <li>Paste this in Unraid's terminal (<span class="mono">&gt;_</span> at the top right of its page). It puts the template there, filled in except for the password.
      <div class="row" style="margin:6px 0;align-items:flex-start"><code class="mono small" style="flex:1;min-width:0;max-height:5.2em;overflow:auto;word-break:break-all;line-height:1.5">${esc(boxCommand(b.dir, b.box, b.frame, b.hub))}</code><button class="btn sm" type="button" data-boxcopy>Copy</button></div></li>
    <li>In Unraid: <b>Docker → Add Container</b>, pick <b>${esc(b.box)}</b> at <b>Template</b>, type a <b>Password</b> of at least 8 characters${b.pick ? ` (${b.pick})` : ''}, and press <b>Apply</b>.</li>
    <li>${found?.problem ? 'Come back here, type its address below and save.' : 'Come back here. This page finds it by itself.'}</li>${b.then ? `
    <li>${b.then}</li>` : ''}</ol></div>`;
const wireBox = (b, el) => { const c = $('[data-boxcopy]', el); if (c) c.onclick = () => ptCopy(boxCommand(b.dir, b.box, b.frame, b.hub)); }; // pctools.js

// Mail is Fastmail or Thunderbird, each in its own container; this page checks that the chosen
// one is up, opens it, and switches between them. url and pub: its two addresses' names.
const MAILS = {
  fastmail: { name: 'Fastmail', box: 'S71-Fastmail', port: 8193, url: 'fmUrl', pub: 'fmPublic', host: 'fastmail', frame: 'FM_FRAME_ANCESTORS',
    about: 'Fastmail\'s own web app, kept open and signed in on your server and shown here. It has its own container, S71-Fastmail.' },
  thunderbird: { name: 'Thunderbird', box: 'S71-Thunderbird', port: 8191, url: 'tbUrl', pub: 'tbPublic', host: 'thunderbird', frame: 'TB_FRAME_ANCESTORS',
    about: 'Mozilla Thunderbird with its add-ons, running on your server and shown here. It has its own container, S71-Thunderbird.' },
};
// Fastmail itself, in a window of this browser: it needs no container, and has its own sign-in there.
// The window's name brings the same one back next time; once it's on Fastmail it can't be read from here.
// ui=desktop: Fastmail picks its layout by the kind of browser, and gives Android the phone one, on a large tablet too.
// The Android app has a screen of its own for it since 2.3, and takes the link there; a phone opens Fastmail's app.
const inApp = document.documentElement.classList.contains('in-app');
const appFrom = (major, minor) => { const v = / S71HubApp\/(\d+)\.(\d+)/.exec(navigator.userAgent); return !!v && (+v[1] > major || (+v[1] === major && +v[2] >= minor)); };
function fastmailWindow() {
  if (inApp) { location.href = 'https://app.fastmail.com/?ui=desktop'; return; }
  const w = window.open('', 's71-fastmail', 'popup,width=1200,height=850');
  if (!w) return toast('Your browser held the window back. Allow pop-ups for this page, then try again.', 'bad');
  try { if (w.location.href === 'about:blank') w.location.href = 'https://app.fastmail.com/?ui=desktop'; } catch { /* it's there already */ }
  w.focus();
}
async function pageMail(el, pg) {
  let m = await api('GET', '/api/mail'), found = null, using = false;
  const box = () => { const a = MAILS[m.app]; return { dir: m.app, box: a.box, frame: a.frame, hub: m.hub, pick: m.app === 'fastmail' ? 'a new one, not your Fastmail password' : '',
    then: `Open it, sign in with that password, and ${m.app === 'fastmail' ? 'then to Fastmail in it, with <b>Keep me logged in</b> ticked' : 'add your mail accounts in Thunderbird'}.` }; };
  // Without an address: is the container there? Asked again and again, so that it shows up here once it's added.
  const setup = () => {
    const b = box(), c = found?.container;
    if (!found) return `<div class="card muted"><span class="spin"></span> Looking for ${b.box} on this server…</div>`;
    if (!c) return (found.problem ? `<div class="note">RaidPilot can't look for ${b.box} itself: ${esc(found.problem)}.</div>` : '') + boxSteps(b, found);
    return `<div class="setting"><span style="color:var(--muted)">${icon('mail', 22)}</span><div class="txt"><b>${b.box} is on this server${c.running ? '' : ', but stopped'}</b><span>${c.at ? `At <span class="mono">${esc(c.at)}</span>. ` : ''}${using ? 'Waiting until it answers, up to a minute…' : 'One press, and it\'s Mail in RaidPilot.'}</span></div>
      <button class="btn primary" id="mlUse" ${using ? 'disabled' : ''}>${using ? 'One moment…' : c.running ? 'Use it' : 'Start and use it'}</button></div>`;
  };
  const drawSetup = () => {
    const at = $('#mlFind', el);
    if (!at) return;
    const html = setup();
    if (at.dataset.now !== html) { at.innerHTML = html; at.dataset.now = html; wireBox(box(), at); }
    if ($('#mlUse', at)) $('#mlUse', at).onclick = async () => {
      using = true; drawSetup();
      try {
        const { note } = await api('POST', '/api/mail/use');
        S.me = await api('GET', '/api/me'); m = await api('GET', '/api/mail');
        toast(`${MAILS[m.app].name} is ready.` + (note && !/already/.test(note) ? ' ' + note : ''));
      } catch (e) { toast(e.message, 'bad'); }
      using = false; draw();
    };
  };
  const look = async () => {
    if (pg.dead || using || m[MAILS[m.app].url]) return;
    try { found = await api('GET', '/api/mail/find'); } catch { return; }
    if (!pg.dead) drawSetup();
  };
  const draw = () => {
    if (pg.dead) return;
    const id = m.app, a = MAILS[id], name = a.name, url = m[a.url], pub = m[a.pub], set = !!url;
    const own = id === 'fastmail' && (!inApp || appFrom(2, 3)) ? `<button class="btn" id="mlOwn" title="app.fastmail.com${inApp ? '' : ' in a window of this browser'}">${inApp ? 'Fastmail itself' : 'Own window'}</button>` : '';
    el.innerHTML = `<h1>Mail</h1><p class="sub">${a.about}</p>
      ${set ? `<div class="setting"><span style="color:var(--muted)">${icon('mail', 22)}</span><div class="txt"><b>${name} <span class="pill ${m.up ? 'ok' : 'bad'}">${m.up ? 'Running' : 'Not reachable'}</span>${m.version ? ` <span class="dim small">${id === 'fastmail' ? 'Firefox ' : ''}${esc(m.version)}</span>` : ''}</b>
          <span>${m.up ? '<b>Open here</b> shows it inside the hub, with the menu beside it; it stays open while you use other apps. <b>Full page</b> opens it in this tab instead of the hub.' : esc(m.problem || '')}${own ? inApp ? ' <b>Fastmail itself</b> opens it on this device, quicker to the touch, with a sign-in of its own.' : ' <b>Own window</b> opens Fastmail itself in this browser, with a sign-in of its own.' : ''}</span></div>
          <a class="btn primary" href="#/mail/here">Open here</a><a class="btn" href="${esc(m.open)}" id="mlFull">Full page</a>${own}</div>` : `<div id="mlFind"></div>${own ? `
          <div class="setting" style="margin-top:12px"><div class="txt"><b>Without the container</b><span>Opens Fastmail itself ${inApp ? 'on this device' : 'in a window of this browser'}. It isn't kept open on the server.</span></div>${own}</div>` : ''}`}
      <h2>Settings</h2>
      <div class="cards">
        <div class="setting"><div class="txt"><b>Mail app</b><span>Changing it starts the chosen app's container and stops the other one. Accounts and settings aren't shared: each has its own.</span></div>
          <select class="inp" id="mlApp" style="max-width:340px" aria-label="Mail app">${Object.entries(MAILS).map(([v, x]) => `<option value="${v}" ${v === id ? 'selected' : ''}>${x.name}</option>`).join('')}</select></div>
        <div class="setting"><div class="txt"><b>Address from the hub</b><span>Where the hub reaches ${name} on your network.</span></div><input class="inp" id="mlUrl" data-ah="${m.app}" style="max-width:340px" placeholder="http://192.168.1.10:${a.port}" value="${esc(url)}"></div>
        <div class="setting"><div class="txt"><b>When I pick Mail in the menu</b><span>${m.openAs === 'frame' || m.openAs === 'full' ? 'This page stays at <span class="mono">#/mail/settings</span>.' : 'Show this page, with the ways to open it.'}</span></div>
          <select class="inp" id="mlAs" style="max-width:340px">${[['', 'Show this page'], ['frame', `Open ${name} here, in the hub`], ['full', `Open ${name} full page`]].map(([v, t]) => `<option value="${v}" ${(m.openAs || '') === v ? 'selected' : ''}>${t}</option>`).join('')}</select></div>
        <div class="setting"><div class="txt"><b>Address in the browser</b><span>Where you open it, if that's different, e.g. through Nginx Proxy Manager or Cloudflare. Empty: the address above.</span></div><input class="inp" id="mlPub" data-ah="mailPub" style="max-width:340px" placeholder="https://${a.host}.example.com" value="${esc(pub)}"></div>
      </div>
      <div class="row" style="margin-top:12px"><button class="btn primary" id="mlSave">Save</button></div>
      ${set && m.up && !m.frames?.includes(location.origin) ? `<div class="note" style="margin-top:16px"><b>Open here ${m.frames ? 'won\'t' : 'may not'} work yet.</b> ${a.box} ${m.frames ? 'doesn\'t know' : 'has to know'} this page's address. In Unraid, edit the container and set <b>Shown inside the hub</b> (<span class="mono">${a.frame}</span>) to <span class="mono">${esc([...(m.frames || []), location.origin].join(' '))}</span>. Full page always works.</div>` : ''}
      ${set && location.protocol === 'https:' && /^http:/.test(m.open) ? `<div class="note" style="margin-top:16px">This hub is open over https, and a browser won't show an http page inside it. Give ${name} an https address too, for example on the <a href="#/nginx">Nginx page</a> with WebSockets on, and enter it as <b>Address in the browser</b>.</div>` : ''}`;
    drawSetup();
    const save = async () => {
      try {
        const app = $('#mlApp').value, addr = {};
        for (const x of Object.values(MAILS)) { addr[x.url] = m[x.url]; addr[x.pub] = m[x.pub]; }
        addr[a.url] = $('#mlUrl').value; addr[a.pub] = $('#mlPub').value;
        const { note } = await api('PUT', '/api/mail/settings', { app, ...addr, openAs: $('#mlAs').value });
        if (S.frames.mail) { S.frames.mail.remove(); delete S.frames.mail; } // the address may have changed
        S.me = await api('GET', '/api/me'); m = await api('GET', '/api/mail');
        const now = MAILS[m.app].name;
        if (note) { toast('Saved. ' + note, /weren't/.test(note) ? 'bad' : ''); setTimeout(async () => { m = await api('GET', '/api/mail').catch(() => m); if (!el.contains(document.activeElement)) draw(); }, 6000); } // its container may still be starting
        else toast(m.up ? `Saved. ${now} is running.` : `Saved, but ${now} isn't reachable yet.`, m.up ? '' : 'bad');
        found = null; draw(); look(); } catch (e) { toast(e.message, 'bad'); m = await api('GET', '/api/mail').catch(() => m); draw(); }
    };
    $('#mlSave').onclick = save;
    $('#mlApp').onchange = save;
    $('#mlAs').onchange = save;
    if ($('#mlOwn')) $('#mlOwn').onclick = fastmailWindow;
    if ($('#mlFull')) $('#mlFull').onclick = (e) => { e.preventDefault(); history.replaceState(null, '', '#/mail/settings'); location.assign(m.open); };
  };
  draw();
  look();
  every(pg, 5000, look);
  every(pg, 30000, async () => { if (using || el.contains(document.activeElement) && document.activeElement.matches('input,select')) return; m = await api('GET', '/api/mail').catch(() => m); draw(); });
}

// Private DNS is Android's own setting: lookups over TLS to a server by its name, without a VPN.
const privateDNS = (p) => {
  const c = p.cert, d = p.domain, star = `<span class="mono">*.${esc(d || 'dns.example.com')}</span>`;
  const state = !p.on ? '<span class="pill">Off</span>' : p.problem ? '<span class="pill bad">Stopped</span>' : !c.ok ? '<span class="pill warn">No certificate yet</span>' : '<span class="pill ok">Running</span>';
  const answered = p.phones.reduce((n, x) => n + x.ok, 0);
  return `<h2 style="margin-top:28px">Private DNS, without a VPN</h2>
    <div class="setting"><div class="txt"><b>Private DNS ${state}</b>
        <span>${p.problem ? esc(p.problem) : 'Pi-hole anywhere through a setting Android has itself: no app, and it works next to any VPN. Only lookups come here, encrypted.'}</span>
        ${p.on && !p.problem ? `<span>${p.heard ? `Last reached ${ago(p.heardAt)}. Lookups answered: ${fmtNum(answered)}.` : '<b>Nothing has reached it yet.</b>'}</span>` : ''}</div>
      <label class="switch"><input type="checkbox" id="pdOn" ${p.on ? 'checked' : ''} ${d ? '' : 'disabled'} aria-label="Private DNS"></label></div>
    <div class="card" style="margin:8px 0">
      <div class="row"><label class="grow"><span class="dim small">Device names end in</span><input class="inp" id="pdDomain" data-ah="dnsName" value="${esc(d)}" placeholder="dns.example.com" autocapitalize="off" spellcheck="false"></label>
        <button class="btn" id="pdSave" style="align-self:flex-end">Save</button></div>
      <p class="muted small" style="margin-bottom:0;line-height:1.6">It takes three things, once:<br>
        1. <b>A record</b> for ${star} at your domain's DNS, that leads to your home's address. In Cloudflare, set it to <b>DNS only</b> (the grey cloud).<br>
        2. <b>A certificate</b> for ${star}. ${c.ok ? `RaidPilot has it, good until ${esc(new Date(c.until).toLocaleDateString())}, and takes over each new one from Nginx Proxy Manager.` : `Make it on the <a href="#/nginx/certs">Nginx page</a> with your domain's DNS. RaidPilot then takes it from there.`}<br>
        3. <b>The port:</b> on your router, forward TCP port 853 to port 8853 of this server. The container needs the port <b>Private DNS port</b>: 8853 on the server, ${esc(p.port)} in the container.</p>
      ${p.on && c.problem ? `<div class="${c.ok ? 'note' : 'err'}" style="margin-top:10px">${c.ok ? 'No newer certificate: ' : ''}${esc(c.problem)}. <button class="btn sm" id="pdCert" style="margin-left:6px">Look again</button></div>` : ''}</div>
    <div class="row" style="margin:14px 0 8px"><h3 style="margin:0" class="grow">Devices with Private DNS</h3><button class="btn primary" id="pdAdd" ${d ? '' : 'disabled title="Save the domain first"'}>Add a device</button></div>
    <div class="cards">${p.phones.map((x) => `<div class="setting"><span style="color:var(--muted)">${icon('pihole', 22)}</span><div class="txt"><b>${esc(x.name)} <span class="mono small dim">${esc(x.ip)}</span></b>
        <span>${x.seen ? `Last lookup ${ago(x.seen)} · ${fmtNum(x.ok)} answered${x.failed ? `, ${fmtNum(x.failed)} failed` : ''}` : 'No lookup yet'}</span><span data-reach="${esc(x.id)}" style="display:block"></span></div>
        <button class="btn sm" data-pdcheck="${esc(x.id)}" ${p.on ? '' : 'disabled title="Switch Private DNS on first"'}>Check</button><button class="btn sm" data-pdname="${esc(x.id)}">Its name</button><button class="btn sm danger" data-pdrm="${esc(x.id)}">Remove</button></div>`).join('') || '<div class="empty">No devices yet.</div>'}</div>
    <div class="note" style="margin-top:10px">When this server or your internet at home is off, or after the panic button, a phone with Private DNS finds nothing. Set Private DNS on the phone to <b>Automatic</b> until it's back. Use this or the tunnel on a phone, not both.</div>`;
};

const wirePrivateDNS = (p, draw) => {
  const run = async (b, fn) => { b.disabled = true; try { await fn(); } catch (e) { toast(e.message, 'bad'); } draw(); };
  const name = (x) => {
    const d = dialog(`<div class="body"><h3>${esc(x.name)}</h3><p class="muted">Open this page on the phone and copy its name. Then: Settings → Network &amp; internet → <b>Private DNS</b> → Private DNS provider hostname, and paste it there.</p>
      <div class="row"><input class="inp mono grow" id="pdHost" readonly value="${esc(x.host)}" aria-label="The device’s name"><button class="btn primary" id="pdCopy">Copy</button></div>
      <p class="dim small">Or with Shizuku or adb: <span class="mono" style="overflow-wrap:anywhere">settings put global private_dns_specifier ${esc(x.host)}; settings put global private_dns_mode hostname</span></p>
      <p class="dim small">Keep it to yourself: whoever knows it can have your Pi-hole answer their lookups. If it gets out, remove the device here and add it again.</p></div>
      <div class="foot"><button class="btn" data-close>Close</button></div>`);
    $('#pdHost', d.el).onclick = (ev) => ev.target.select();
    $('#pdCopy', d.el).onclick = () => { $('#pdHost', d.el).select(); navigator.clipboard?.writeText(x.host).then(() => toast('Copied'), () => toast('Select the name and copy it', 'bad')); };
  };
  $('#pdOn').onchange = (ev) => run(ev.target, () => api('PUT', '/api/phones/private', { on: ev.target.checked }));
  $('#pdSave').onclick = async (ev) => {
    const to = $('#pdDomain').value.trim();
    if (p.phones.length && to && to !== p.domain && !(await confirmBox('Change the domain?', 'The names of all devices change with it, so each device needs its new name.', 'Change'))) return;
    run(ev.target, async () => { await api('PUT', '/api/phones/private', { domain: to }); toast('Saved'); });
  };
  if ($('#pdCert')) $('#pdCert').onclick = (ev) => run(ev.target, () => api('POST', '/api/phones/private/certificate'));
  $('#pdAdd').onclick = () => {
    const d = dialog(`<div class="body"><h3>Add a device</h3><label><span class="dim small">Name</span><input class="inp" id="pdName" placeholder="Laptop or Pixel" maxlength="60"></label></div>
      <div class="foot"><button class="btn primary" id="pdMake">Add</button><button class="btn" data-close>Cancel</button></div>`);
    $('#pdMake', d.el).onclick = async () => { try { const r = await api('POST', '/api/phones/private', { name: $('#pdName', d.el).value }); d.close(); draw(); name(r); } catch (e) { toast(e.message, 'bad'); } };
    setTimeout(() => $('#pdName', d.el)?.focus(), 50);
  };
  $$('[data-pdname]').forEach((b) => { b.onclick = () => name(p.phones.find((x) => x.id === b.dataset.pdname)); });
  $$('[data-pdcheck]').forEach((b) => { b.onclick = async () => {
    const out = $(`[data-reach="${b.dataset.pdcheck}"]`);
    b.disabled = true; out.innerHTML = '<span class="spin"></span> Checking…';
    try { const r = await api('POST', `/api/phones/private/${b.dataset.pdcheck}/check`); out.innerHTML = `<b style="color:var(--${r.ok ? 'ok' : 'warn'})">${esc(r.text)}</b>${r.more ? ` <span class="dim small">${esc(r.more)}</span>` : ''}`; } catch (e) { out.textContent = e.message; }
    b.disabled = false;
  }; });
  $$('[data-pdrm]').forEach((b) => { b.onclick = async () => { if (await confirmBox('Remove this device?', 'Its name stops working at once. On the phone, set Private DNS to Automatic first, or it finds nothing.', 'Remove', true)) run(b, () => api('DELETE', '/api/phones/private/' + b.dataset.pdrm)); }; });
};

async function pagePihole(el, pg, sub) {
  // Keep the policy page independent of overview, query and phone endpoints.
  if (sub === 'dynamic' && !S.me.person) return pageDynamicPolicy(el, pg);
  let tab = ['insights', 'lookups', 'lists', 'phones', 'settings'].includes(sub) ? sub : 'overview';
  let ov = await api('GET', '/api/pihole');
  let ph = await api('GET', '/api/phones').catch(() => ({ phones: [] }));
  let onlyBlocked = false, pendingUpdate = false, search = ''; // pendingUpdate: list changes Pi-hole hasn't applied yet
  if (!ov.url) tab = 'settings';
  const phoneName = (ip) => [...ph.phones, ...(ph.private?.phones || [])].find((p) => p.ip === ip)?.name;
  const who = (c) => esc(phoneName(c?.ip) || c?.name || c?.ip || '');
  const head = `<h1>Pi-hole</h1><p class="sub">Blocks ads and tracking for the devices that use it. Your devices reach it from anywhere, through the hub's own WireGuard tunnel or Android's Private DNS.</p>`;
  const tabs = () => `<div class="lg-tabs ph-tabs">${[['overview', 'Overview'], ['insights', 'Insights'], ['lookups', 'Lookups'], ['lists', 'Lists'], ...(S.me.person ? [] : [['dynamic', 'AI Dynamic Blocklist']]), ['phones', `Devices (${ph.phones.length + (ph.private?.phones.length || 0)})`], ['settings', 'Settings']].map(([k, t]) => `<button class="${tab === k ? 'on' : ''}" data-tab="${k}">${t}</button>`).join('')}</div>`;
  const wireTabs = () => $$('[data-tab]', el).forEach((b) => { b.onclick = () => { if (b.dataset.tab === 'dynamic') { location.hash = '#/pihole/dynamic'; return; } tab = b.dataset.tab; history.replaceState(null, '', '#/pihole/' + tab); draw(); }; });
  const domainAct = (d, blocked) => blocked ? `<button class="btn sm" data-allow="${esc(d)}" title="Never block it again">Allow</button>` : `<button class="btn sm danger" data-deny="${esc(d)}" title="Block it from now on">Block</button>`;
  const wireDomainActs = () => {
    $$('[data-allow],[data-deny]', el).forEach((b) => { b.onclick = async () => {
      const allow = 'allow' in b.dataset, d = allow ? b.dataset.allow : b.dataset.deny;
      try { await api('POST', '/api/pihole/domains', { domain: d, type: allow ? 'allow' : 'deny' }); toast(allow ? d + ' is allowed. It is in Lists, under My allowed sites.' : d + ' is blocked'); b.disabled = true; } catch (e) { toast(e.message, 'bad'); }
    }; });
  };

  // Live view: the hub asks Pi-hole every 3 seconds for its counters and the newest lookups.
  const live = { after: 0, feed: [], samples: [], pts: [], paused: false };
  let restarting = false;
  let ins = null; // the Insights data, shared with the Overview's chart and tables
  const listName = (id) => { const l = (ins?.lists?.lists || []).find((x) => x.id === id); if (!l) return ''; const s = ov.suggested.find((x) => x.url === l.address); return s ? s.name : l.comment || l.address.replace(/^https?:\/\//, '').slice(0, 48); };
  const loadInsights = async () => { try { ins = await api('GET', '/api/pihole/insights'); } catch (e) { ins = { error: e.message }; } };
  const setLive = (onAir) => { const s = $('#phLiveSt', el), b = $('#phLivePause', el); if (!s) return; s.className = 'pill ' + (onAir ? 'ok' : ''); s.textContent = onAir ? '● Live' : 'Paused'; b.textContent = onAir ? 'Pause' : 'Resume'; };
  const rateNow = () => live.pts.length ? live.pts[live.pts.length - 1].v : null;
  const drawTiles = () => {
    const box = $('#phTiles', el); if (!box) return;
    const s = ov.summary || {}, q = s.queries || {}, r = rateNow();
    const tiles = [
      ['Lookups today', fmtNum(q.total), `${fmtNum(q.unique_domains)} different names`],
      ['Blocked', fmtNum(q.blocked), `${(q.percent_blocked ?? 0).toFixed(1)}% of all lookups`],
      ['Right now', r == null ? '…' : fmtNum(Math.round(r)) + '/min', `Pi-hole's average: ${fmtNum(Math.round((q.frequency || 0) * 60))}/min`],
      ['From cache', q.cached == null ? '—' : phPct(q.cached, q.total), `${fmtNum(q.forwarded)} asked upstream`],
      ['Devices using it', fmtNum(s.clients?.active), `of ${fmtNum(s.clients?.total)} seen`],
      ['Domains on blocklists', fmtNum(s.gravity?.domains_being_blocked), s.gravity?.last_update ? 'lists updated ' + ago(s.gravity.last_update * 1000) : ''],
    ];
    box.innerHTML = tiles.map(([k, v, sub]) => `<div class="card"><div class="dim small">${k}</div><div style="font-size:26px;font-weight:600">${v}</div><div class="dim small">${esc(sub)}</div></div>`).join('');
  };
  const feedRow = (x) => {
    const ms = x.reply?.time > 0.0005 && !x.blocked ? ' · ' + Math.round(x.reply.time * 1000) + ' ms' : '';
    return `<tr class="${x.isNew ? 'ph-new' : ''}"><td class="small dim" data-l="Time">${new Date(x.time * 1000).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' })}</td><td class="small ph-cut" data-l="Device">${who(x.client)}</td>
    <td data-l="Name"><div class="mono small" style="word-break:break-all">${esc(x.domain)}</div><div class="dim small">${esc(x.type)}${ms}</div></td>
    <td data-l="Result">${x.blocked ? `<span class="pill bad" title="${esc(phStatusName(x.status))}">Blocked</span>${x.list_id ? `<div class="dim small ph-cut">${esc(listName(x.list_id))}</div>` : `<div class="dim small">${esc(phStatusName(x.status))}</div>`}` : `<span class="pill">${x.status === 'CACHE' || x.status === 'CACHE_STALE' ? 'Cache' : 'Allowed'}</span>`}</td></tr>`;
  };
  const drawFeed = () => { const t = $('#phFeed', el); if (t) t.innerHTML = live.feed.length ? '<colgroup><col style="width:100px"><col style="width:22%"><col><col style="width:30%"></colgroup><tr><th>Time</th><th>Device</th><th>Name</th><th>Result</th></tr>' + live.feed.map(feedRow).join('') : '<tr><td class="dim">Waiting for lookups…</td></tr>'; };
  const tick = async () => {
    if (tab !== 'overview' || restarting || live.paused || !$('#phFeed', el)) return;
    let r;
    try { r = await api('GET', '/api/pihole/live?after=' + live.after); } catch { const s = $('#phLiveSt', el); if (s) { s.className = 'pill warn'; s.textContent = 'No answer'; } return; }
    if (pg.dead || restarting) return;
    const total = r.summary?.queries?.total ?? 0;
    const last = live.samples[live.samples.length - 1];
    if (last && total < last.total) live.samples = []; // Pi-hole's day rolled over or it restarted
    live.samples.push({ t: r.at, total });
    live.samples = live.samples.filter((x) => x.t > r.at - 6 * 60000);
    // Each point is the rate over the 30 seconds before it, so single lookups don't spike the line.
    const pts = [];
    for (const x of live.samples) { const from = live.samples.find((y) => y.t >= x.t - 30000); if (from && x.t - from.t >= 10000) pts.push({ t: x.t, v: (x.total - from.total) * 60000 / (x.t - from.t) }); }
    live.pts = pts.filter((p) => p.t > r.at - 5 * 60000);
    const first = !live.after;
    live.after = Math.max(live.after, r.newest || 0);
    const fresh = (r.queries || []).sort((a, b) => b.id - a.id).map((x) => ({ ...x, isNew: !first }));
    live.feed = fresh.concat(live.feed.map((x) => ({ ...x, isNew: false }))).slice(0, 25);
    ov.summary = r.summary;
    if (tab !== 'overview') return;
    setLive(true); drawTiles(); drawFeed(); phSpark($('#phSpark', el), live.pts);
    const rt = $('#phRate', el); if (rt) rt.textContent = fresh.length && !first ? `+${fresh.length} new` : '';
  };
  const drawOverviewInsights = () => {
    if (!ins || ins.error || !$('#phHist', el)) return;
    const hist = ins.history?.history || [];
    phHistory($('#phHist', el), hist);
    $('#phHistT', el).innerHTML = `<table class="t"><tr><th>From</th><th>Allowed</th><th>Blocked</th><th>From cache</th></tr>${hist.slice().reverse().map((h) => `<tr><td data-l="From">${phClock(h.timestamp)}</td><td data-l="Allowed">${fmtNum(Math.max(0, h.total - h.blocked))}</td><td data-l="Blocked">${fmtNum(h.blocked)}</td><td data-l="From cache">${fmtNum(h.cached)}</td></tr>`).join('')}</table>`;
    $('#phTopB', el).innerHTML = (ins.topBlocked?.domains || []).map((d) => `<tr><td class="mono small" style="word-break:break-all">${esc(d.domain)}</td><td class="dim small">${fmtNum(d.count)}</td><td style="text-align:right">${domainAct(d.domain, true)}</td></tr>`).join('') || '<tr><td class="dim">Nothing yet.</td></tr>';
    $('#phTopC', el).innerHTML = (ins.topClients?.clients || []).map((c) => `<tr><td>${who(c)}</td><td class="mono small dim">${esc(c.ip)}</td><td class="dim small">${fmtNum(c.count)}</td></tr>`).join('') || '<tr><td class="dim">Nothing yet.</td></tr>';
    $('#phRecent', el).innerHTML = (ins.recentBlocked?.blocked || []).map((d) => `<span class="pill" style="margin:2px">${esc(d)}</span>`).join('') || '<span class="dim small">Nothing yet.</span>';
    wireDomainActs();
  };
  const insightsHTML = (recent) => {
    const s = ins.summary || {}, q = s.queries || {}, f = ins.ftl?.ftl || {}, m = ins.metrics?.metrics || {}, v = ins.version?.version || {}, sys = ins.system?.system || {};
    const card = (title, body, sub) => `<div class="card"><h3 style="margin:0 0 4px">${title}</h3>${sub ? `<div class="dim small" style="margin-bottom:10px">${sub}</div>` : ''}${body}</div>`;
    const kv = (rows) => `<table class="t">${rows.filter((r) => r[1] !== undefined && r[1] !== '').map(([k, x]) => `<tr><td class="dim small">${k}</td><td style="text-align:right">${x}</td></tr>`).join('')}</table>`;
    // Status: merge the blocked kinds under readable names.
    const st = {}; for (const [k, n] of Object.entries(q.status || {})) { const name = phStatusName(k); st[name] = (st[name] || 0) + n; }
    const statusRows = Object.entries(st).map(([k, n]) => [k, n, Object.values(PH_STATUS).find((x) => x[0] === k)?.[1]]);
    const types = Object.entries(q.types || {}).map(([k, n]) => [k, n, { A: 'IPv4 address', AAAA: 'IPv6 address', HTTPS: 'Encrypted-connection hints', PTR: 'Name of an address', SRV: 'Service location', TXT: 'Text record', SVCB: 'Service binding', MX: 'Mail server', SOA: 'Zone info', CNAME: 'Alias', NS: 'Name server', ANY: 'Everything' }[k]]);
    const replies = Object.entries(q.replies || {}).map(([k, n]) => [PH_REPLY[k] || k, n]);
    // Upstreams: share and average answer time.
    const ups = (ins.upstreams?.upstreams || []).filter((u) => u.count > 0).sort((a, b) => b.count - a.count);
    const upTotal = ins.upstreams?.total_queries || q.total;
    const upRows = ups.map((u) => {
      const name = u.ip === 'blocklist' ? 'Blocked by Pi-hole' : u.ip === 'cache' ? 'Pi-hole\'s cache' : (u.name && u.name !== u.ip ? esc(u.name) + ' ' : '') + `<span class="mono small dim">${esc(u.ip)}${u.port > 0 ? '#' + u.port : ''}</span>`;
      const ms = u.statistics?.response > 0 ? (u.statistics.response * 1000).toFixed(1) + ' ms' : '';
      return `<tr><td>${name}</td><td class="small" style="text-align:right">${fmtNum(u.count)} <span class="dim">· ${phPct(u.count, upTotal)}</span></td><td class="small dim" style="text-align:right">${ms}${u.statistics?.variance > 0 ? ' ± ' + (Math.sqrt(u.statistics.variance) * 1000).toFixed(1) : ''}</td></tr>`;
    }).join('');
    // Slowest of the recent lookups that went to the internet.
    const slow = (recent || []).filter((x) => x.reply?.time > 0 && x.status === 'FORWARDED').sort((a, b) => b.reply.time - a.reply.time).slice(0, 8);
    // Which lists catch the most, among recent lookups.
    const byList = {}; for (const x of recent || []) if (x.blocked && x.list_id) byList[x.list_id] = (byList[x.list_id] || 0) + 1;
    const listRows = Object.entries(byList).map(([id, n]) => [listName(+id) || 'List ' + id, n]);
    const nBlockedRecent = (recent || []).filter((x) => x.blocked).length;
    const domRows = (arr, blocked) => (arr || []).map((d) => `<tr><td class="mono small" style="word-break:break-all">${esc(d.domain)}</td><td class="dim small">${fmtNum(d.count)}</td><td style="text-align:right">${domainAct(d.domain, blocked)}</td></tr>`).join('') || '<tr><td class="dim">Nothing yet.</td></tr>';
    const cliRows = (arr) => (arr || []).map((c) => `<tr><td>${who(c)}</td><td class="mono small dim">${esc(c.ip)}</td><td class="dim small" style="text-align:right">${fmtNum(c.count)}</td></tr>`).join('') || '<tr><td class="dim">Nothing yet.</td></tr>';
    const cache = m.dns?.cache || {};
    const msgs = (ins.messages?.messages || []).slice().sort((a, b) => b.timestamp - a.timestamp);
    const upd = (k) => { const l = v[k]?.local?.version || v[k]?.local, r = v[k]?.remote?.version || v[k]?.remote; return l ? esc(l) + (r && r !== l ? ` <span class="pill warn">${esc(r)} available</span>` : '') : ''; };
    const ver = v.docker?.local ? `Docker ${upd('docker')}` : `Core ${upd('core')}, FTL ${upd('ftl')}`;
    const ram = sys.memory?.ram;
    return `
      ${msgs.length ? `<div class="card" style="margin-bottom:12px;border-left:3px solid var(--warn)"><h3 style="margin:0 0 6px">Pi-hole says <span class="pill warn">${msgs.length}</span></h3>${msgs.slice(0, 6).map((x) => `<div class="small" style="margin:4px 0"><span class="dim">${ago(x.timestamp * 1000)}</span> · ${esc(x.plain)}</div>`).join('')}</div>` : ''}
      <div class="grid" style="grid-template-columns:repeat(auto-fit,minmax(340px,1fr))">
        ${card('What happened to the lookups', phBreak(statusRows, q.total), 'Today, by how Pi-hole answered them.')}
        ${card('What was asked for', phBreak(types, q.total), 'Kinds of lookup. Hover a row to see what it means.')}
        ${card('What came back', phBreak(replies, q.total), 'The answers devices got.')}
        ${card('Which lists catch the most', listRows.length ? phBreak(listRows, nBlockedRecent) : '<div class="dim small">None of the recent lookups were blocked by a list.</div>', `Among the last ${fmtNum((recent || []).length)} lookups.`)}
        ${card('Upstream servers', `<table class="t"><tr><th>Answered by</th><th style="text-align:right">Lookups</th><th style="text-align:right">Average time</th></tr>${upRows || '<tr><td class="dim">Nothing yet.</td></tr>'}</table>`, 'Where Pi-hole got the answers, and how fast.')}
        ${card('Slowest recent lookups', `<table class="t">${slow.map((x) => `<tr><td class="mono small" style="word-break:break-all">${esc(x.domain)}</td><td class="small dim">${who(x.client)}</td><td class="small" style="text-align:right">${Math.round(x.reply.time * 1000)} ms</td></tr>`).join('') || '<tr><td class="dim">Nothing slow.</td></tr>'}</table>`, 'Names that took longest to answer from the internet.')}
        ${card('Most looked-up', `<table class="t">${domRows(ins.topAllowed?.domains, false)}</table>`, 'Allowed names, today.')}
        ${card('Most blocked', `<table class="t">${domRows(ins.topBlocked?.domains, true)}</table>`, 'Blocked names, today.')}
        ${card('Busiest devices', `<table class="t">${cliRows(ins.topClients?.clients)}</table>`)}
        ${card('Devices with the most blocked', `<table class="t">${cliRows(ins.topBlockedClients?.clients)}</table>`, 'Often a phone or TV full of trackers.')}
        ${card('Cache', kv([
          ['Answered from cache today', phPct(q.cached, q.total)],
          ['Names it can hold', fmtNum(cache.size)],
          ['Stored since start', fmtNum(cache.inserted)],
          ['Pushed out early', cache.live_freed ? `${fmtNum(cache.live_freed)} <span class="pill warn">cache too small</span>` : fmtNum(cache.live_freed)],
          ['Expired', fmtNum(cache.expired)],
        ]), 'Names pushed out early mean a bigger cache would help (Settings, DNS, cache size).')}
        ${card('Pi-hole itself', kv([
          ['Version', ver],
          ['Running for', f.uptime ? phDur(f.uptime / 1000) : ''],
          ['Its CPU / memory', f['%cpu'] != null ? `${(+f['%cpu']).toFixed(1)}% / ${(+f['%mem']).toFixed(1)}%` : ''],
          ['Server load', sys.cpu?.load?.raw ? sys.cpu.load.raw.map((x) => x.toFixed(2)).join(' · ') : ''],
          ['Server memory used', ram?.['%used'] != null ? (+ram['%used']).toFixed(0) + '%' : ''],
          ['Your own allowed / blocked names', f.database ? `${fmtNum(f.database.domains?.allowed?.enabled)} / ${fmtNum(f.database.domains?.denied?.enabled)}` : ''],
          ['Lists on / all', f.database?.lists ? `${fmtNum(f.database.lists.enabled)} / ${fmtNum(f.database.lists.total)}` : ''],
          ['Privacy level', f.privacy_level != null ? ['Show everything', 'Hide names', 'Hide names and devices', 'Anonymous'][f.privacy_level] || f.privacy_level : ''],
          ['Blocklists updated', s.gravity?.last_update ? ago(s.gravity.last_update * 1000) : ''],
        ]))}
      </div>`;
  };

  const draw = async () => {
    if (pg.dead) return;
    if (tab === 'overview') {
      if (restarting) {
        el.innerHTML = head + tabs() + '<div class="card" role="status"><span class="spin"></span> Restarting Pi-hole DNS and waiting for it to reconnect…</div>';
        wireTabs();
        return;
      }
      if (ov.error) {
        el.innerHTML = head + tabs() + `<div class="setting"><div class="txt"><b>Can't reach Pi-hole</b><span>${esc(ov.error)}</span></div><button class="btn" id="phRetry">Check again</button></div>`;
        wireTabs();
        $('#phRetry', el).onclick = async (e) => {
          e.currentTarget.disabled = true;
          try { ov = await api('GET', '/api/pihole'); } catch (err) { ov.error = err.message; }
          if (tab === 'overview') draw();
        };
        return;
      }
      const b = ov.blocking || {};
      const on = b.blocking === 'enabled';
      el.innerHTML = head + tabs() + `
        <div class="setting"><div class="txt"><b>Blocking <span class="pill ${on ? 'ok' : 'warn'}">${on ? 'On' : b.blocking === 'disabled' ? 'Paused' : esc(b.blocking || '…')}</span></b>
          <span>${on ? 'Ads and trackers are blocked.' : b.timer ? 'Back on in ' + Math.ceil(b.timer / 60) + ' min.' : 'Nothing is blocked until you turn it back on.'}</span></div>
          ${on ? '<button class="btn" data-pause="5">Pause 5 min</button><button class="btn" data-pause="60">Pause 1 hour</button><button class="btn danger" data-pause="0">Turn off</button>' : '<button class="btn primary" id="phOn">Turn on</button>'}</div>
        <div class="setting" style="margin-top:4px"><div class="txt"><b>Pi-hole DNS</b><span>Devices may briefly lose DNS while Pi-hole restarts.</span></div>
          <button class="btn" id="phRestart">Restart Pi-hole</button></div>
        <div class="grid" id="phTiles" style="margin:12px 0"></div>
        <div class="card"><div class="row" style="margin-bottom:6px"><h3 class="grow" style="margin:0">Last 24 hours</h3><span class="ph-leg"><i style="background:${PH_C.allowed}"></i>Allowed<i style="background:${PH_C.blocked}"></i>Blocked</span></div>
          <div id="phHist"><span class="spin"></span></div>
          <details class="small"><summary class="dim">Show as a table</summary><div id="phHistT" style="max-height:260px;overflow:auto"></div></details></div>
        <div class="grid" style="grid-template-columns:repeat(auto-fit,minmax(min(340px,100%),1fr));margin-top:12px">
          <div class="card"><div class="row"><h3 class="grow" style="margin:0">Live <span class="pill ok" id="phLiveSt">● Live</span></h3><span class="dim small" id="phRate"></span><button class="btn sm" id="phLivePause">Pause</button></div>
            <div id="phSpark" style="margin:8px 0"></div><table class="t ph-feed" id="phFeed"></table></div>
          <div style="display:grid;gap:12px;align-content:start">
            <div class="card" style="padding:4px 8px"><h3 style="margin:10px 8px">Most blocked</h3><table class="t" id="phTopB"></table></div>
            <div class="card" style="padding:4px 8px"><h3 style="margin:10px 8px">Busiest devices</h3><table class="t" id="phTopC"></table></div>
            <div class="card" style="padding:4px 8px"><h3 style="margin:10px 8px">Just blocked</h3><div id="phRecent" style="padding:0 8px 10px"></div></div>
          </div>
        </div>`;
      wireTabs();
      drawTiles(); drawFeed(); phSpark($('#phSpark', el), live.pts); drawOverviewInsights();
      $$('[data-pause]', el).forEach((x) => { x.onclick = async () => { await api('POST', '/api/pihole/blocking', { on: false, minutes: +x.dataset.pause }).catch((e) => toast(e.message, 'bad')); ov = await api('GET', '/api/pihole'); draw(); }; });
      if ($('#phOn')) $('#phOn').onclick = async () => { await api('POST', '/api/pihole/blocking', { on: true }).catch((e) => toast(e.message, 'bad')); ov = await api('GET', '/api/pihole'); draw(); };
      $('#phRestart', el).onclick = async () => {
        if (!await confirmBox('Restart Pi-hole?', 'This restarts the DNS service (FTL). All devices using it may briefly have trouble opening sites.', 'Restart', true) || pg.dead || restarting) return;
        restarting = true;
        draw();
        try {
          await api('POST', '/api/pihole/restart');
          Object.assign(live, { after: 0, feed: [], samples: [], pts: [] });
          ins = null;
          // Only retry reads. A slow restart must never trigger a second restart.
          const until = Date.now() + 20000;
          do {
            await new Promise((resolve) => setTimeout(resolve, 2000));
            if (pg.dead) return;
            try { ov = await api('GET', '/api/pihole'); } catch (e) { ov.error = e.message; }
            if (ov.summary && !ov.error) break;
          } while (Date.now() < until);
          if (pg.dead) return;
          if (ov.summary && !ov.error) toast('Pi-hole accepted the restart and is responding.');
          else ov.error = 'Restart requested. Still waiting for Pi-hole. ' + (ov.error || '');
        } catch (e) { if (!pg.dead) toast(e.message, 'bad'); }
        finally {
          restarting = false;
          if (tab === 'overview') draw();
        }
      };
      $('#phLivePause').onclick = () => { live.paused = !live.paused; setLive(!live.paused); if (!live.paused) tick(); };
      setLive(!live.paused);
      if (!ins) loadInsights().then(() => { if (tab === 'overview') drawOverviewInsights(); });
      if (!live.after) tick();
      return;
    }
    if (tab === 'insights') {
      if (!ins) { el.innerHTML = head + tabs() + '<div class="card"><span class="spin"></span> Gathering statistics…</div>'; wireTabs(); await loadInsights(); if (pg.dead || tab !== 'insights') return; }
      if (ins.error) { el.innerHTML = head + tabs() + `<div class="card">${esc(ins.error)}</div>`; wireTabs(); return; }
      let recent = [];
      try { recent = (await api('GET', '/api/pihole/queries')).queries; } catch {}
      if (pg.dead || tab !== 'insights') return;
      el.innerHTML = head + tabs() + insightsHTML(recent);
      wireTabs(); wireDomainActs();
      return;
    }
    if (tab === 'lookups') {
      el.innerHTML = head + tabs() + '<div class="card"><span class="spin"></span> Loading…</div>';
      wireTabs();
      let r;
      const qs = new URLSearchParams(); if (onlyBlocked) qs.set('blocked', '1'); if (search) qs.set('q', search);
      try { r = await api('GET', '/api/pihole/queries?' + qs); } catch (e) { el.innerHTML = head + tabs() + `<div class="card">${esc(e.message)}</div>`; wireTabs(); return; }
      if (pg.dead || tab !== 'lookups') return;
      el.innerHTML = head + tabs() + `<div class="row" style="margin-bottom:10px;flex-wrap:wrap"><input class="inp grow" id="phSearch" type="search" style="max-width:420px" placeholder="Search by name or device, e.g. youtube or 10.71.0.2" value="${esc(search)}"><label class="switch"><input type="checkbox" id="phBlk" ${onlyBlocked ? 'checked' : ''}><span>Only blocked</span></label><span class="dim small">${r.queries.length >= 300 ? 'The newest 300' : fmtNum(r.queries.length)} ${search ? 'matching' : ''} lookups${r.searched ? ' from Pi-hole\'s whole history' : ''}</span></div>
        <div class="card" style="padding:4px 8px"><table class="t"><tr><th>Time</th><th>Device</th><th>Domain</th><th></th><th></th></tr>
        ${r.queries.map((x) => `<tr><td class="small dim">${new Date(x.time * 1000).toLocaleTimeString()}</td><td class="small">${who(x.client)}</td><td class="mono small" style="word-break:break-all">${esc(x.domain)}</td><td>${x.blocked ? '<span class="pill bad">Blocked</span>' : '<span class="pill">Allowed</span>'}</td><td style="text-align:right">${domainAct(x.domain, x.blocked)}</td></tr>`).join('') || '<tr><td class="dim">No lookups.</td></tr>'}</table></div>`;
      wireTabs(); wireDomainActs();
      $('#phBlk').onchange = (e) => { onlyBlocked = e.target.checked; draw(); };
      let tmr; const si = $('#phSearch');
      si.oninput = () => { clearTimeout(tmr); tmr = setTimeout(() => { search = si.value.trim(); draw().then(() => { const n = $('#phSearch', el); if (n) { n.focus(); n.setSelectionRange(n.value.length, n.value.length); } }); }, 400); };
      return;
    }
    if (tab === 'lists') {
      el.innerHTML = head + tabs() + '<div class="card"><span class="spin"></span> Loading…</div>';
      wireTabs();
      let d, l;
      try { [d, l] = await Promise.all([api('GET', '/api/pihole/domains'), api('GET', '/api/pihole/lists')]); } catch (e) { el.innerHTML = head + tabs() + `<div class="card">${esc(e.message)}</div>`; wireTabs(); return; }
      if (pg.dead || tab !== 'lists') return;
      const services = (d.domains || []).filter((x) => x.service);
      const doms = (t) => (d.domains || []).filter((x) => x.type === t && !x.service);
      // Mine: added in RaidPilot, or without a note (RaidPilot left none before it kept this list). Newest first.
      const mark = /^RaidPilot(: )?/, mine = doms('allow').filter((x) => !x.comment || mark.test(x.comment)).sort((a, b) => (b.date_added || 0) - (a.date_added || 0));
      const others = doms('allow').filter((x) => !mine.includes(x)), note = (x) => (x.comment || '').replace(mark, '');
      const domTable = (l) => `<table class="t">${l.map((x) => `<tr><td class="mono small" style="word-break:break-all">${esc(x.domain)}${x.kind === 'regex' ? ' <span class="pill">pattern</span>' : ''}${note(x) ? `<div class="dim">${esc(note(x))}</div>` : ''}</td><td style="text-align:right"><button class="btn sm" data-rmdom="${esc(x.type)}|${esc(x.kind)}|${esc(x.domain)}">Remove</button></td></tr>`).join('') || '<tr><td class="dim">None.</td></tr>'}</table>`;
      const have = new Set((l.lists || []).map((x) => x.address));
      const bad = (l.lists || []).filter((x) => ov.harmful?.[x.address]);
      el.innerHTML = head + tabs() + `
        ${pendingUpdate ? `<div class="setting" style="border-left:3px solid var(--warn);margin-bottom:12px"><div class="txt"><b>Your list changes aren't working yet</b><span>Pi-hole applies added, removed and switched lists when it updates its blocklists.</span></div><button class="btn primary" data-gravity>Update blocklists now</button></div>` : ''}
        ${bad.map((x) => `<div class="setting" style="border-left:3px solid var(--bad);margin-bottom:12px"><div class="txt"><b>This list breaks things <span class="pill bad">Remove it</span></b><span class="mono small" style="display:block;word-break:break-all">${esc(x.address)}</span><span style="display:block;margin-top:4px">${esc(ov.harmful[x.address])}</span></div><button class="btn danger" data-rmlist="${esc(x.address)}" data-norecheck>Remove</button></div>`).join('')}
        <div class="card" id="phServices" style="margin-bottom:12px">
          <h3 style="margin-top:0">Allow a whole service${services.length ? ` <span class="pill">${services.length}</span>` : ''}</h3>
          <p class="dim small" style="margin-top:-6px">Choose a preset or enter your own domains. One rule covers these names and all their subdomains for devices in Pi-hole’s Default group.</p>
          <div class="row">
            <label class="f grow"><span>Service</span><select class="inp" id="phPreset"><option value="">Choose a service…</option>
              ${(d.services || []).map((svc, i) => `<option value="${i}">${esc(svc.name)}</option>`).join('')}
              <option value="custom">Custom service…</option></select></label>
            <label class="f grow hidden" id="phNameRow"><span>Service name</span><input class="inp" id="phSvcName" maxlength="80" placeholder="e.g. My streaming app"></label>
          </div>
          <div id="phSvcEdit" class="hidden">
            <label class="f"><span>Domains · edit as needed, separated by commas or new lines</span>
              <textarea class="inp mono small" id="phSvcDomains" style="min-height:68px" rows="3" placeholder="example.com, example.net" autocapitalize="off" spellcheck="false"></textarea></label>
            <div class="row"><button class="btn primary" id="phAllowSvc">Allow service</button><span class="dim small grow">Includes any tracking on these domains. Existing rules stay in place.</span></div>
          </div>
          <div class="cards" style="margin-top:8px">${services.map((x) => `<div class="setting"><div class="txt" style="overflow-wrap:anywhere">
            <b>${esc(x.service.name)} <span class="pill ${x.enabled === false ? '' : 'ok'}">${x.enabled === false ? 'Off' : 'Allowed'}</span></b>
            <span>${esc(x.service.domains.join(' · '))}</span></div>
            <button class="btn sm" data-rmdom="allow|regex|${esc(x.domain)}" data-service="${esc(x.service.name)}">Remove</button></div>`).join('')}</div>
        </div>
        <div class="card" id="phMine" style="margin-bottom:12px"><h3 style="margin-top:0">My allowed sites${mine.length ? ` <span class="pill">${mine.length}</span>` : ''}</h3>
          <p class="dim small" style="margin-top:-6px">Sites you allowed yourself, here or in Lookups. Pi-hole never blocks them.</p>
          <div class="row" style="flex-wrap:wrap"><input class="inp grow" id="phAllowIn" style="min-width:200px" placeholder="A site's name or address, e.g. login.example.com" autocapitalize="off" spellcheck="false"><input class="inp grow" id="phAllowNote" style="min-width:160px" maxlength="200" placeholder="What is it for? (optional)"><button class="btn primary" data-adddom="allow">Allow</button></div>
          <div class="cards" style="margin-top:10px">${mine.map((x) => `<div class="setting"><div class="txt"><b class="mono small" style="word-break:break-all">${esc(x.domain)}${x.kind === 'regex' ? ' <span class="pill">pattern</span>' : ''}${x.enabled === false ? ' <span class="pill">Off</span>' : ''}</b><span>${note(x) ? esc(note(x)) + ' · ' : ''}${x.date_added ? 'Added ' + new Date(x.date_added * 1000).toLocaleDateString([], { day: 'numeric', month: 'short', year: 'numeric' }) : ''}</span></div><button class="btn sm" data-rmdom="allow|${esc(x.kind)}|${esc(x.domain)}">Remove</button></div>`).join('') || '<div class="empty">None yet.</div>'}</div></div>
        <div class="grid" style="grid-template-columns:repeat(auto-fit,minmax(min(320px,100%),1fr))">
          ${others.length ? `<div class="card"><h3 style="margin-top:0">Allowed outside RaidPilot</h3>${domTable(others)}</div>` : ''}
          <div class="card"><h3 style="margin-top:0">Always blocked</h3><div class="row"><input class="inp grow" id="phDenyIn" placeholder="e.g. tracker.example.com"><button class="btn" data-adddom="deny">Block</button></div>${domTable(doms('deny'))}</div>
        </div>
        <h2>Your other blocklists</h2>
        <div class="cards">${(l.lists || []).filter((x) => x.type === 'block' && !ov.suggested.some((y) => y.url === x.address) && !ov.harmful?.[x.address]).map((x) => `<div class="setting"><div class="txt"><b class="mono small" style="word-break:break-all">${esc(x.address)}</b><span>${fmtNum(x.number)} domains${x.comment ? ' · ' + esc(x.comment) : ''}${x.enabled ? '' : ' · off'}</span></div><button class="btn sm" data-rmlist="${esc(x.address)}">Remove</button></div>`).join('') || '<div class="empty">No blocklists.</div>'}</div>
        ${[['basics', 'Well-kept general lists', 'Ads, trackers and threats on every device.'],
          ['makers', 'Trackers built into devices and apps', 'Blocks only their tracking and telemetry. The phone, TV or app keeps working.'],
          ['services', 'Block a whole service', 'Pi-hole blocks the listed domains after a list update. Allow rules can override this.'],
          ['bypass', 'Stop devices going around Pi-hole', '']].map(([g, t, note]) => `<h3>${t}</h3>${note ? `<p class="dim small" style="margin-top:-6px">${note}</p>` : ''}
          <div class="cards">${ov.suggested.filter((x) => x.group === g).map((x) => { const cur = (l.lists || []).find((y) => y.address === x.url); return `<div class="setting"><div class="txt"><b>${esc(x.name)}${cur ? ` <span class="pill ${cur.enabled ? 'ok' : ''}">${cur.enabled ? fmtNum(cur.number) + ' domains' : 'Off'}</span>` : ''}</b><span>${esc(x.note)}</span></div>${cur ? `<label class="switch" title="Use this list"><input type="checkbox" data-togglelist="${esc(x.url)}" ${cur.enabled ? 'checked' : ''}></label>` : `<button class="btn sm${g === 'services' ? ' danger' : ''}" data-addlist="${esc(x.url)}" data-name="${esc(x.name)}"${g === 'services' ? ' data-whole="1"' : ''}>${g === 'services' ? 'Block' : 'Add'}</button>`}</div>`; }).join('')}</div>`).join('')}
        <h3>Another list</h3>
        <div class="cards">
          <div class="setting"><div class="row grow"><input class="inp grow" id="phListIn" placeholder="Another list's address, https://…"><button class="btn" id="phListAdd">Add</button></div></div></div>
        <div class="row" style="margin-top:12px"><button class="btn primary" id="phGravity">Update blocklists now</button><span class="dim small">Pi-hole also updates them every week on its own. New lists start working after an update.</span></div>
        <pre class="card mono small hidden" id="phGravOut" style="white-space:pre-wrap;max-height:300px;overflow:auto"></pre>`;
      wireTabs();
      const preset = $('#phPreset', el), svcName = $('#phSvcName', el), roots = $('#phSvcDomains', el);
      preset.onchange = () => {
        const svc = d.services?.[preset.value];
        $('#phSvcEdit', el).classList.toggle('hidden', !preset.value);
        $('#phNameRow', el).classList.toggle('hidden', preset.value !== 'custom');
        svcName.value = svc?.name || '';
        roots.value = svc?.domains.join(', ') || '';
        if (preset.value === 'custom') svcName.focus();
      };
      $('#phAllowSvc', el).onclick = async (e) => {
        const btn = e.currentTarget, name = svcName.value.trim();
        const domains = [...new Set(roots.value.toLowerCase().split(/[,\s]+/).filter(Boolean))];
        if (!name || !domains.length) { toast('Enter a service name and at least one domain.', 'bad'); return; }
        const conflicts = doms('deny').filter((x) => x.kind === 'exact' && x.enabled !== false && domains.some((d) => x.domain === d || x.domain.endsWith('.' + d)));
        const warning = conflicts.length ? `<br><br>These names also have explicit block rules. Check their groups in Pi-hole if they still fail.<br>${esc(conflicts.map((x) => x.domain).join(', '))}` : '';
        if (!await confirmBox('Allow ' + name + '?', `Allow these domains and all subdomains in Pi-hole’s Default group, including any trackers they host?<br><br><span class="mono small" style="overflow-wrap:anywhere">${esc(domains.join(', '))}</span>${warning}`, 'Allow service') || pg.dead) return;
        btn.disabled = true;
        try {
          await api('POST', '/api/pihole/domains', { type: 'allow', service: { name, domains } });
          toast(name + ' allow rule added.');
          if (tab === 'lists') draw();
        } catch (err) { toast(err.message, 'bad'); btn.disabled = false; }
      };
      $$('[data-adddom]', el).forEach((b) => { b.onclick = async () => {
        const t = b.dataset.adddom, inp = $(t === 'allow' ? '#phAllowIn' : '#phDenyIn');
        try { await api('POST', '/api/pihole/domains', { domain: inp.value, type: t, comment: t === 'allow' ? $('#phAllowNote').value : '' }); draw(); } catch (e) { toast(e.message, 'bad'); }
      }; });
      $$('#phAllowIn,#phAllowNote,#phDenyIn', el).forEach((i) => { i.onkeydown = (e) => { if (e.key === 'Enter') $(`[data-adddom="${i.id === 'phDenyIn' ? 'deny' : 'allow'}"]`, el).click(); }; });
      $$('[data-rmdom]', el).forEach((b) => { b.onclick = async () => {
        if (b.dataset.service && !await confirmBox('Remove the ' + b.dataset.service + ' allow rule?', 'Pi-hole will apply your remaining rules to these domains.', 'Remove', true)) return;
        const [t, k, ...rest] = b.dataset.rmdom.split('|'), dm = rest.join('|'); // patterns may contain |
        b.disabled = true;
        await api('DELETE', `/api/pihole/domains/${t}/${k}/${encodeURIComponent(dm)}`).catch((e) => toast(e.message, 'bad'));
        if (tab === 'lists') draw();
      }; });
      $$('[data-rmlist]', el).forEach((b) => { b.onclick = async () => { if (!(await confirmBox('Remove this blocklist?', esc(b.dataset.rmlist), 'Remove', true))) return; await api('DELETE', '/api/pihole/lists?address=' + encodeURIComponent(b.dataset.rmlist)).then(() => { pendingUpdate = true; }, (e) => toast(e.message, 'bad')); draw(); }; });
      const addList = async (address, comment) => { try { await api('POST', '/api/pihole/lists', { address, comment }); pendingUpdate = true; draw(); } catch (e) { toast(e.message, 'bad'); } };
      $$('[data-addlist]', el).forEach((b) => { b.onclick = async () => { if (b.dataset.whole && !(await confirmBox('Block ' + esc(b.dataset.name) + '?', 'After the next list update, Pi-hole blocks the listed domains unless an allow rule takes priority. You can turn this list off here later.', 'Block', true))) return; addList(b.dataset.addlist, b.dataset.name); }; });
      $$('[data-togglelist]', el).forEach((c) => { c.onchange = async () => { try { await api('PUT', '/api/pihole/lists', { address: c.dataset.togglelist, enabled: c.checked }); pendingUpdate = true; draw(); } catch (e) { toast(e.message, 'bad'); c.checked = !c.checked; } }; });
      $('#phListAdd').onclick = () => addList($('#phListIn').value.trim(), '');
      const gravity = async () => {
        const btns = $$('#phGravity,[data-gravity]', el); btns.forEach((x) => { x.disabled = true; x.innerHTML = '<span class="spin"></span> Updating…'; });
        const out = $('#phGravOut'); out.classList.remove('hidden'); out.textContent = 'This can take a minute or two…';
        let ok = false;
        try { const r = await api('POST', '/api/pihole/gravity'); out.textContent = r.lines.join('\n'); toast('Blocklists updated. Your changes work now.'); ok = true; } catch (x) { out.textContent = x.message; }
        btns.forEach((x) => { x.disabled = false; x.textContent = 'Update blocklists now'; });
        if (ok) { pendingUpdate = false; const keep = out.textContent; await draw(); const o = $('#phGravOut', el); if (o) { o.classList.remove('hidden'); o.textContent = keep; } }
      };
      $$('#phGravity,[data-gravity]', el).forEach((b) => { b.onclick = gravity; });
      return;
    }
    if (tab === 'phones') {
      ph = await api('GET', '/api/phones').catch(() => ph);
      if (pg.dead || tab !== 'phones') return;
      el.innerHTML = head + tabs() + `
        <div class="setting"><div class="txt"><b>Tunnel ${ph.running ? '<span class="pill ok">Running</span>' : ph.error ? '<span class="pill bad">Stopped</span>' : '<span class="pill">Off until you add a device</span>'}</b>
          <span>${ph.error ? esc(ph.error) : `WireGuard on UDP port ${ph.listenPort} of the hub container. Device lookups go to Pi-hole at ${esc(ph.dns || 'its address')}.`}</span>
          ${ph.running ? `<span>${ph.heard && ph.heard.count ? `Last packet reached the hub ${ago(ph.heard.at)}, from ${esc(ph.heard.from)} (${fmtNum(ph.heard.count)} so far). Lookups from devices: ${fmtNum(ph.lookups.OK)} answered, ${fmtNum(ph.lookups.Failed)} failed.${ph.lookups.lastError ? ` <b>Last failure ${ago(ph.lookups.lastErrorAt)}:</b> ${esc(ph.lookups.lastError)}` : ''}` : '<b>No packets have reached the hub yet.</b> When a device tries to connect and this stays, the router or the container isn’t passing UDP ' + (ph.port || ph.listenPort) + ' through.'}</span>` : ''}</div></div>
        <div class="card" style="margin:8px 0">
          <div class="row"><label class="grow"><span class="dim small">Name or address devices reach S71 at</span><input class="inp" id="wgEnd" data-ah="vpnName" value="${esc(ph.endpoint || '')}" placeholder="vpn.example.com"></label>
          <label style="width:150px"><span class="dim small">Port on your router</span><input class="inp" id="wgPort" type="number" min="1" max="65535" value="${ph.port || ''}" placeholder="${ph.listenPort}"></label>
          <button class="btn" id="wgSave" style="align-self:flex-end">Save</button></div>
          <p class="dim small" style="margin-bottom:0">On your router, forward UDP port ${ph.port || ph.listenPort} to the Unraid server. The container setting “WireGuard port” must map it to port ${ph.listenPort}.</p></div>
        <div class="row" style="margin:14px 0 8px"><h2 style="margin:0" class="grow">Devices</h2><button class="btn primary" id="wgAdd" ${ph.endpoint ? '' : 'disabled title="Save the address first"'}>Add a device</button></div>
        <div class="cards">${ph.phones.map((p) => `<div class="setting"><span style="color:var(--muted)">${icon('pihole', 22)}</span><div class="txt"><b>${esc(p.name)} <span class="mono small dim">${esc(p.ip)}</span></b>
            <span>${p.seen && !String(p.seen).startsWith('0001') ? 'Last connected ' + ago(p.seen) + ' · ' + fmtSize(p.rx + p.tx) : 'Not connected yet'}</span></div>
            <select class="inp" data-mode="${esc(p.id)}" style="width:auto"><option value="dns" ${p.all ? '' : 'selected'}>DNS only</option><option value="all" ${p.all ? 'selected' : ''}>Everything through S71</option></select>
            <button class="btn sm" data-qr="${esc(p.id)}">QR &amp; settings</button><button class="btn sm danger" data-rm="${esc(p.id)}">Remove</button></div>`).join('') || '<div class="empty">No devices yet.</div>'}</div>
        <h3>Connect a device</h3>
        <div class="card muted small" style="line-height:1.6">
          <b>Windows</b> · Open QR &amp; settings, then copy and import from the clipboard or download and import the .conf file.<br><b>Android</b><br>1. Install <b>WG Tunnel</b> (F-Droid, IzzyOnDroid or Google Play) or the official <b>WireGuard</b> app, and scan the device’s QR code.<br>
          2. With Shizuku: in WG Tunnel, Auto-tunnel → Wi-Fi detection method → <b>Shizuku</b>, so it reads your Wi-Fi name without location access. Then add your home Wi-Fi under <b>Trusted Wi-Fi</b>: the tunnel goes off at home and on everywhere else.<br>
          3. Android Settings → Network → Private DNS: <b>Off</b> or <b>Automatic</b>. A Private DNS name overrides the tunnel's DNS.<br>
          4. Android Settings → Network → VPN → ⚙ next to the app → <b>Always-on VPN</b>. Or by Shizuku: <span class="mono">settings put secure always_on_vpn_app com.zaneschepke.wireguardautotunnel</span><br>
          <b>DNS only</b> sends just the lookups home: light on battery and your upload. <b>Everything through S71</b> sends all traffic home first, so S71 is the exit; after changing it, import the new configuration.
        </div>${ph.private ? privateDNS(ph.private) : ''}`;
      wireTabs();
      if (ph.private) wirePrivateDNS(ph.private, draw);
      $('#wgSave').onclick = async () => { try { await api('PUT', '/api/phones/settings', { endpoint: $('#wgEnd').value, port: +$('#wgPort').value || 0 }); toast('Saved'); draw(); } catch (e) { toast(e.message, 'bad'); } };
      $('#wgAdd').onclick = () => {
        const d = dialog(`<div class="body"><h3>Add a device</h3><label><span class="dim small">Name</span><input class="inp" id="wgName" placeholder="Laptop or Pixel" maxlength="60"></label>
          <div class="seg" style="margin-top:12px"><label><input type="radio" name="wgAll" value="dns" checked> DNS only (recommended)</label><label><input type="radio" name="wgAll" value="all"> Everything through S71</label></div></div>
          <div class="foot"><button class="btn primary" id="wgMake">Add</button><button class="btn" data-close>Cancel</button></div>`);
        $('#wgMake', d.el).onclick = async () => {
          try { const r = await api('POST', '/api/phones', { name: $('#wgName', d.el).value, all: $('input[name=wgAll]:checked', d.el).value === 'all' }); d.close(); showQR(r); draw(); } catch (e) { toast(e.message, 'bad'); }
        };
        setTimeout(() => $('#wgName', d.el)?.focus(), 50);
      };
      $$('[data-qr]', el).forEach((b) => { b.onclick = async () => {
        try {
          const result = await api('GET', `/api/phones/${b.dataset.qr}/config`);
          if (!pg.dead && tab === 'phones' && b.isConnected) showQR(result);
        } catch { toast('Cannot load this device configuration. Check your sign-in and access.', 'bad'); }
      }; });
      $$('[data-mode]', el).forEach((s) => { s.onchange = async () => {
        const p = ph.phones.find((x) => x.id === s.dataset.mode);
        try { const r = await api('PUT', '/api/phones/' + p.id, { name: p.name, all: s.value === 'all' }); showQR(r, 'Replace the old tunnel on your device using the new configuration. The hub already applies the new mode.'); draw(); } catch (e) { toast(e.message, 'bad'); }
      }; });
      $$('[data-rm]', el).forEach((b) => { b.onclick = async () => { if (!(await confirmBox('Remove this device?', 'Its tunnel configuration stops working immediately.', 'Remove', true))) return; await api('DELETE', '/api/phones/' + b.dataset.rm); draw(); }; });
      return;
    }
    // settings
    el.innerHTML = head + tabs() + `<div class="card">
      <p class="muted" style="margin-top:0">The hub manages Pi-hole 6 through its API. In Pi-hole: Settings → Web interface / API → <b>Configure app password</b>, copy it, and press Enable.</p>
      <label><span class="dim small">Pi-hole's web address</span><input class="inp" id="phUrl" data-ah="pihole" value="${esc(ov.url || '')}" placeholder="http://192.168.1.53"></label>
      <label style="margin-top:10px;display:block"><span class="dim small">App password${ov.passwordSet ? ' (saved; leave empty to keep it)' : ''}</span><input class="inp" id="phPass" type="password" autocomplete="off"></label>
      <label style="margin-top:10px;display:block"><span class="dim small">Where it answers lookups: only if that's not the web address's host, port 53</span><input class="inp" id="phDns" data-ah="piholeDns" value="${esc(ov.dns && ov.url && !ov.url.includes(ov.dns.replace(/:53$/, '')) ? ov.dns : '')}" placeholder="Leave empty to use the web address's host"></label>
      <div class="row" style="margin-top:14px"><button class="btn primary" id="phSave">Connect</button></div>
      <p class="dim small">For device lookups from the tunnel, Pi-hole's Settings → DNS → Interface settings must allow them: “Allow only local requests” works when the hub reaches Pi-hole from your home network; otherwise choose “Permit all origins” (safe while Pi-hole's port 53 isn't open to the internet).</p></div>`;
    wireTabs();
    $('#phSave').onclick = async (ev) => {
      const b = ev.currentTarget;
      b.disabled = true; b.innerHTML = '<span class="spin"></span> Connecting…';
      try { await api('PUT', '/api/pihole/settings', { url: $('#phUrl').value, password: $('#phPass').value, dns: $('#phDns').value }); ov = await api('GET', '/api/pihole'); toast('Connected to Pi-hole'); tab = 'overview'; draw(); }
      catch (e) { toast(/timeout|deadline|reach/i.test(e.message) && !/Host access/.test(e.message) ? e.message + '. If Pi-hole has its own IP on this server, turn on Unraid Settings → Docker → Host access to custom networks.' : e.message, 'bad'); b.disabled = false; b.textContent = 'Connect'; }
    };
  };

  const showQR = (r, note) => {
    // The authenticated response carries the same INI used to generate the QR.
    const ini = r.config;
    if (typeof ini !== 'string' || !ini.trim()) {
      toast('Configuration unavailable. Reopen the device and try again.', 'bad');
      return;
    }
    const d = dialog(`<div class="body" style="text-align:center"><h3>${esc(r.name)}</h3>${note ? `<p class="muted">${esc(note)}</p>` : ''}
      <img src="${esc(r.qr)}" alt="WireGuard QR code" style="width:min(300px,100%);image-rendering:pixelated;background:#fff;padding:8px;border-radius:6px">
      <p>Scan the QR code or choose Import from clipboard in your VPN app. In WireGuard for Windows, you can paste into Add empty tunnel.</p>
      <p class="dim small">Contains a private key. Turn off clipboard sync and history before copying. Clear your clipboard after importing.</p>
      <div data-status role="status" aria-live="polite"></div>
      <button class="btn hidden" style="white-space:normal;height:auto;min-height:44px" data-manual>Show configuration for manual copy</button>
      <div data-field></div></div>
      <div class="foot" style="flex-wrap:wrap"><button class="btn primary" style="min-height:44px" data-copy>Copy configuration</button>
        <button class="btn" style="min-height:44px" data-download>Download settings file</button><button class="btn" data-close>Done</button></div>`);
    const copy = $('[data-copy]', d.el), status = $('[data-status]', d.el);
    const manual = $('[data-manual]', d.el), field = $('[data-field]', d.el);
    const select = (visible) => {
      const area = document.createElement('textarea');
      area.className = 'inp mono';
      area.readOnly = true;
      area.spellcheck = false;
      area.autocomplete = 'off';
      area.rows = 5;
      area.setAttribute('aria-label', 'Private WireGuard configuration');
      if (!visible) area.style.cssText = 'position:fixed;top:0;left:0;opacity:0;pointer-events:none';
      area.value = ini;
      field.replaceChildren(area);
      area.focus({ preventScroll: !visible });
      area.select();
    };
    manual.onclick = (event) => {
      if (!event.isTrusted) return;
      if (field.firstChild) {
        field.replaceChildren();
        manual.textContent = 'Show configuration for manual copy';
      } else {
        select(true);
        manual.textContent = 'Hide configuration';
        status.textContent = 'Use Ctrl+C or your device’s Copy command.';
      }
    };
    copy.onclick = async (event) => {
      if (!event.isTrusted || copy.disabled) return;
      copy.disabled = true;
      field.replaceChildren();
      manual.classList.add("hidden");
      manual.textContent = 'Show configuration for manual copy';
      let copied = false;
      try {
        if (window.isSecureContext && navigator.clipboard?.writeText) {
          await navigator.clipboard.writeText(ini);
          copied = true;
        }
      } catch { /* Denied clipboard permission. Never log the configuration. */ }
      if (!d.el.isConnected) return;
      if (!copied) {
        try {
          select(false);
          copied = document.execCommand('copy');
        } catch { /* Manual copy remains available. */ }
        finally { field.replaceChildren(); }
      }
      copy.disabled = false;
      copy.focus({ preventScroll: true });
      status.textContent = copied ? 'Configuration copied. Paste it into your VPN app now.' : 'Clipboard unavailable. Copy manually in private or download the file.';
      manual.classList.toggle("hidden", copied);
    };
    $('[data-download]', d.el).onclick = (event) => {
      if (!event.isTrusted) return;
      const link = document.createElement('a');
      try {
        // Give each attempt its own URL. Clicking elsewhere or closing the dialog
        // must never invalidate a pending browser download.
        const url = URL.createObjectURL(new Blob([ini], { type: 'application/octet-stream' }));
        setTimeout(() => URL.revokeObjectURL(url), 60000);
        link.href = url;
        link.download = r.file;
        link.hidden = true;
        d.el.appendChild(link);
        link.click();
      } catch { status.textContent = 'Download unavailable. Try Copy configuration.'; }
      finally { link.remove(); }
    };
  };

  await draw();
  every(pg, 10000, async () => {
    if ($('.backdrop') || (el.contains(document.activeElement) && document.activeElement.matches('input,select'))) return;
    if (tab === 'phones' || tab === 'lookups') draw();
  });
  every(pg, 3000, tick); // the live view
  every(pg, 60000, async () => { if (restarting) return; await loadInsights(); if (tab === 'overview' && !restarting) { ov = await api('GET', '/api/pihole').catch(() => ov); drawOverviewInsights(); } }); // the chart's newest bar
}
