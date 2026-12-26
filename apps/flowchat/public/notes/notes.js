// The Notes page. Every note is a Markdown file in a folder on the server (notefiles.js and
// notemore.js there); this is the list of them, the editor around vendor/editor.js, and the rest.
//
// Saving: what is typed goes to the server a moment later, together with the version it was made
// from. Did the file change meanwhile, on another device or in another program, the server merges
// both or keeps both, so nothing here ever asks which one to throw away. Text that couldn't be
// sent stays in this browser until it could.
const $ = (id) => document.getElementById(id);
const el = (tag, props = {}, ...kids) => {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(props)) {
    if (v === undefined || v === null || v === false) continue;
    if (k === 'class') e.className = v; else if (k === 'on') for (const [n, f] of Object.entries(v)) e.addEventListener(n, f); else if (k in e && k !== 'list') e[k] = v; else e.setAttribute(k, v);
  }
  e.append(...kids.filter((x) => x !== null && x !== undefined && x !== false));
  return e;
};
// Drawn here, so they look the same on every device: 24 by 24, in lines.
const DRAWN = {
  all: 'M4 6h16M4 12h16M4 18h10', star: 'M12 3.6l2.6 5.3 5.8.8-4.2 4.1 1 5.8-5.2-2.7-5.2 2.7 1-5.8-4.2-4.1 5.8-.8z', todo: 'M5 4h14a1 1 0 011 1v14a1 1 0 01-1 1H5a1 1 0 01-1-1V5a1 1 0 011-1zM8 12l3 3 5-6', trash: 'M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13M10 11v5M14 11v5',
  folder: 'M3 6a1 1 0 011-1h5l2 2h9a1 1 0 011 1v10a1 1 0 01-1 1H4a1 1 0 01-1-1z', home: 'M4 11l8-7 8 7M6 10v10h12V10', loose: 'M7 3h7l4 4v14H7zM14 3v4h4', bring: 'M12 4v11M7.5 10.5L12 15l4.5-4.5M4 20h16', gear: 'M4 7h9M17 7h3M4 17h3M11 17h9M15 4.8v4.4M9 14.8v4.4',
  down: 'M6 9l6 6 6-6', plus: 'M12 5v14M5 12h14', menu: 'M4 6h16M4 12h16M4 18h16', dots: 'M5.5 12h.01M12 12h.01M18.5 12h.01', sort: 'M8 5v14M4.5 15.5L8 19l3.5-3.5M16 19V5M12.5 8.5L16 5l3.5 3.5', back: 'M20 12H5M11 5l-7 7 7 7', side: 'M4 5h16v14H4zM14.5 5v14M17 9h.01M17 12h.01', find: 'M10.5 4a6.5 6.5 0 110 13 6.5 6.5 0 010-13zM15.5 15.5L20 20',
  undo: 'M8 5L4 9l4 4M4 9h10a5.5 5.5 0 010 11h-3', redo: 'M16 5l4 4-4 4M20 9H10a5.5 5.5 0 000 11h3', highlight: 'M9 14l8.5-9.5 2.5 2.5L10.5 15.5zM9 14l-3 4h5l1-1.5M4 21h16', code: 'M8.5 7L4 12l4.5 5M15.5 7l4.5 5-4.5 5', bullet: 'M9 6h11M9 12h11M9 18h11M4.5 6h.01M4.5 12h.01M4.5 18h.01', numbered: 'M10 6h10M10 12h10M10 18h10M4 4.5l1.5-.7V9M4 15h2.5L4 19h2.7',
  quote: 'M5 6v12M10 8h10M10 12h10M10 16h6', link: 'M10 14a4 4 0 005.7 0l3-3A4 4 0 0013 5.3l-1 1M14 10a4 4 0 00-5.7 0l-3 3A4 4 0 0011 18.7l1-1', note: 'M7 4H4v16h3M17 4h3v16h-3M9 9h6M9 12h6M9 15h4', picture: 'M4 5h16v14H4zM4 16l5-5 4 4 2.5-2.5L20 17M15 9h.01', file: 'M19 11l-7.5 7.5a4.5 4.5 0 01-6.4-6.4L13 4.3a3 3 0 014.3 4.3l-7.7 7.7a1.5 1.5 0 01-2.2-2.2L14 7.5', table: 'M4 5h16v14H4zM4 10h16M4 14.5h16M10 5v14', codeblock: 'M4 5h16v14H4zM9 9.5L7 12l2 2.5M15 9.5l2 2.5-2 2.5', page: 'M6 3h8l4 4v14H6zM9 12h6M9 16h6',
};
const icon = (name, full_) => { const s = document.createElementNS('http://www.w3.org/2000/svg', 'svg'), p = document.createElementNS('http://www.w3.org/2000/svg', 'path'); s.setAttribute('viewBox', '0 0 24 24'); s.setAttribute('class', full_ ? 'ic full' : 'ic'); s.setAttribute('aria-hidden', 'true'); p.setAttribute('d', DRAWN[name]); s.append(p); return s; };
const enc = encodeURIComponent, app = $('app');
const plural = (n, one, many = one + 's') => `${n.toLocaleString()} ${n === 1 ? one : many}`;
const keep = { get(k, d) { try { const v = localStorage.getItem('notes_' + k); return v === null ? d : JSON.parse(v); } catch { return d; } }, set(k, v) { try { localStorage.setItem('notes_' + k, JSON.stringify(v)); } catch { /* full, or not allowed */ } }, del(k) { try { localStorage.removeItem('notes_' + k); } catch { /* same */ } } };
const nameOf = (p) => p.slice(p.lastIndexOf('/') + 1), dirOf = (p) => (p.includes('/') ? p.slice(0, p.lastIndexOf('/')) : ''), titleOf = (p) => nameOf(p).replace(/\.(md|markdown|txt)$/i, '');
const fold = (s) => s.normalize('NFC').toLowerCase();
const phone = () => matchMedia('(max-width: 720px)').matches, touch = () => matchMedia('(pointer: coarse)').matches;
const inApp = /S71HubApp\//.test(navigator.userAgent);

let E = null; // vendor/editor.js
let ed = null; // the editor in the page
let S = { on: false, folder: '', folders: [] };
const notes = new Map(); // path -> what the server says about it
let view = keep.get('view', { kind: 'all' }), order = keep.get('order', 'new'), look = keep.get('look', 'live');
let cur = null; // the open note: {p, base, sent, dirty, title, ro, loading}
let found = null; // the search: {q, hits: Map p -> {x, n}, words}
let shown = 200, open = new Set(keep.get('openFolders', [])), picked = new Set(), rev = 0, used = Date.now(), offline = false;
const set = { theme: 'dark', size: 16, wide: 780, spell: true, daily: 'Journal', templates: 'Templates', ...keep.get('set', {}) };

// ---------- the server ----------
async function api(method, path, body, raw) {
  let r;
  try {
    r = await fetch('../api/notefiles' + path, { method, credentials: 'same-origin', headers: raw !== undefined ? { 'Content-Type': 'application/octet-stream' } : body ? { 'Content-Type': 'application/json' } : undefined, body: raw !== undefined ? raw : body ? JSON.stringify(body) : undefined });
  } catch { throw Object.assign(new Error("RaidPilot can't be reached"), { away: true }); }
  let d = {};
  try { d = await r.json(); } catch { /* no JSON: an error page */ }
  if (r.status === 401) { signedOut(); throw Object.assign(new Error('You are signed out'), { status: 401, away: true }); }
  if (!r.ok) throw Object.assign(new Error(d.error || `The server answered ${r.status}`), { status: r.status, away: r.status >= 502 && r.status <= 504 }, d);
  return d;
}
function signedOut() {
  tell('You are signed out. What you type stays in this browser until you sign in again.', [['Sign in', () => { if (location.pathname.includes('/app/')) window.top.location.reload(); else location.href = '../'; }]]);
}

// ---------- short messages, menus, dialogs ----------
function toast(text, action, then, ms = 4500) {
  const t = el('div', {}, el('span', { textContent: text }));
  const gone = setTimeout(() => t.remove(), ms);
  if (action) t.append(el('button', { textContent: action, on: { click() { clearTimeout(gone); t.remove(); then(); } } }));
  $('toasts').append(t);
}
const wrong = (e) => { if (e.status !== 401) toast(e.message || String(e), null, null, 7000); };
const trying = (f) => async (...a) => { try { return await f(...a); } catch (e) { wrong(e); return undefined; } };
function tell(text, buttons = []) {
  $('note').hidden = !text;
  $('note').replaceChildren(text || '', ...(text && buttons.length ? [el('br'), ...buttons.map(([t, f]) => el('button', { textContent: t, on: { click: f } }))] : []));
}
function menu(at, items) { // items: [text, do, sign, key] or '-' or 'a caption'
  closeMenu();
  const m = el('div', { class: 'menu', role: 'menu' });
  for (const i of items) {
    if (!i) continue;
    if (i === '-') m.append(el('hr')); else if (typeof i === 'string') m.append(el('div', { class: 'cap', textContent: i }));
    else m.append(el('button', { type: 'button', role: 'menuitem', on: { click() { closeMenu(); i[1](); } } }, el('span', { textContent: i[0] }), i[2] ? el('kbd', { textContent: i[2] }) : null));
  }
  document.body.append(m);
  const r = at.getBoundingClientRect ? at.getBoundingClientRect() : { left: at.x, right: at.x, bottom: at.y, top: at.y }, w = m.offsetWidth, h = m.offsetHeight;
  m.style.left = `${Math.max(6, Math.min(innerWidth - w - 6, r.left + w > innerWidth - 6 ? r.right - w : r.left))}px`;
  m.style.top = `${r.bottom + h + 6 > innerHeight && r.top - h - 4 > 0 ? r.top - h - 4 : Math.max(6, Math.min(innerHeight - h - 6, r.bottom + 4))}px`;
  const first = m.querySelector('button');
  if (first && !touch()) first.focus({ focusVisible: false });
  m.addEventListener('keydown', (e) => {
    const all = [...m.querySelectorAll('button')], i = all.indexOf(document.activeElement);
    if (e.key === 'ArrowDown') { e.preventDefault(); all[(i + 1) % all.length].focus(); } else if (e.key === 'ArrowUp') { e.preventDefault(); all[(i - 1 + all.length) % all.length].focus(); } else if (e.key === 'Escape') { e.stopPropagation(); closeMenu(); }
  });
}
const closeMenu = () => { for (const m of document.querySelectorAll('.menu')) m.remove(); };
addEventListener('pointerdown', (e) => { if (!e.target.closest('.menu')) closeMenu(); }, true);
/** A dialog: resolves with what done(value) was given, null when it was closed. fill(box, done, foot). */
function dialog(title, fill, cls = '') {
  return new Promise((ok) => {
    const d = el('dialog', { class: cls }), box = el('div', { class: 'in' }), foot = el('footer');
    let answered = false;
    const done = (v = null) => { if (!answered) { answered = true; d.close(); d.remove(); ok(v); } };
    if (title) d.append(el('header', {}, el('span', { textContent: title }), el('button', { class: 'icon', type: 'button', textContent: '✕', title: 'Close', on: { click: () => done() } })));
    d.append(box, foot);
    d.addEventListener('cancel', (e) => { e.preventDefault(); done(); });
    d.addEventListener('pointerdown', (e) => { if (e.target === d) { const r = d.getBoundingClientRect(); if (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom) done(); } });
    document.body.append(d);
    fill(box, done, foot, d);
    if (!foot.firstChild) foot.remove();
    d.showModal();
  });
}
const button = (text, click, cls) => el('button', { type: 'button', textContent: text, class: cls, on: { click } });
const sure = (title, text, yes, bad = true) => dialog(title, (b, done, f) => { b.append(el('p', { textContent: text })); f.append(button('Cancel', () => done()), button(yes, () => done(true), bad ? 'bad' : 'main')); });
const askFor = (title, label, value, yes, hint) => dialog(title, (b, done, f, d) => {
  const i = el('input', { type: 'text', value: value || '', dir: 'auto', id: 'asked', maxLength: 300 });
  b.append(el('label', { textContent: label, htmlFor: 'asked' }), i, hint ? el('p', { class: 'dim small', textContent: hint }) : null);
  i.addEventListener('keydown', (e) => { if (e.key === 'Enter') { e.preventDefault(); done(i.value.trim() || null); } });
  f.append(button('Cancel', () => done()), button(yes, () => done(i.value.trim() || null), 'main'));
  setTimeout(() => { i.focus(); i.select(); });
});
function pickFolder(title, now) {
  return dialog(title, (b, done) => {
    const q = el('input', { type: 'text', placeholder: 'Find a folder, or type a new one', dir: 'auto' }), box = el('div');
    const draw = () => {
      const w = fold(q.value.trim()), all = ['', ...S.folders].filter((f) => !w || fold(f || 'No folder').includes(w));
      box.replaceChildren(...all.slice(0, 200).map((f) => el('button', { class: 'row' + (f === now ? ' on' : ''), type: 'button', on: { click: () => done({ f }) } }, el('i', {}, icon(f ? 'folder' : 'home')), el('span', { textContent: f || 'No folder', dir: 'auto' }))),
        ...(w && !S.folders.some((f) => fold(f) === w) ? [el('button', { class: 'row', type: 'button', on: { click: () => done({ f: q.value.trim() }) } }, el('i', {}, icon('plus')), el('span', { textContent: `New folder "${q.value.trim()}"` }))] : []));
    };
    q.addEventListener('input', draw);
    q.addEventListener('keydown', (e) => { if (e.key === 'Enter') { e.preventDefault(); const f = box.querySelector('button'); if (f) f.click(); } });
    b.append(q, el('p'), box);
    draw();
    if (!touch()) setTimeout(() => q.focus());
  });
}

// ---------- the lists ----------
const SORT = { new: ['Last changed first', (a, b) => b.m - a.m], old: ['Oldest first', (a, b) => a.m - b.m], az: ['By name, A to Z', (a, b) => a.t.localeCompare(b.t, undefined, { numeric: true, sensitivity: 'base' })], za: ['By name, Z to A', (a, b) => b.t.localeCompare(a.t, undefined, { numeric: true, sensitivity: 'base' })] };
const all = () => [...notes.values()];
const under = (f, p) => f === '' || p === f || p.startsWith(f + '/');
function visible() {
  let l = all();
  if (found) { l = l.filter((n) => found.hits.has(n.p)); const at = new Map([...found.hits.keys()].map((p, i) => [p, i])); return l.sort((a, b) => at.get(a.p) - at.get(b.p)); }
  if (view.kind === 'fav') l = l.filter((n) => n.fav); else if (view.kind === 'folder') l = l.filter((n) => under(view.v, n.f)); else if (view.kind === 'none') l = l.filter((n) => !n.f); else if (view.kind === 'tag') l = l.filter((n) => (n.g || []).some((t) => fold(t) === fold(view.v) || fold(t).startsWith(fold(view.v) + '/')));
  return l.sort(SORT[order][1]);
}
const DAY = 86400e3;
function groupOf(m) {
  const now = new Date(), d = new Date(m), today = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  if (m >= today) return 'Today'; if (m >= today - DAY) return 'Yesterday'; if (m >= today - 7 * DAY) return 'The last seven days'; if (m >= today - 30 * DAY) return 'The last thirty days';
  return d.getFullYear() === now.getFullYear() ? d.toLocaleDateString('en-GB', { month: 'long' }) : String(d.getFullYear());
}
const ago = (m) => { const d = new Date(m), now = new Date(); return d.toDateString() === now.toDateString() ? d.toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' }) : d.toLocaleDateString('en-GB', { day: 'numeric', month: 'short', ...(d.getFullYear() === now.getFullYear() ? {} : { year: 'numeric' }) }); };
const full = (m) => new Date(m).toLocaleString('en-GB', { dateStyle: 'medium', timeStyle: 'short' });
const LABEL = () => ({ all: 'All notes', fav: 'Favourites', none: 'In no folder', folder: view.v, tag: '#' + view.v, todos: 'To-dos', trash: 'Recently deleted' }[view.kind] || 'All notes');

function drawNav() {
  const rows = [['all', 'all', 'All notes', notes.size], ['fav', 'star', 'Favourites', all().filter((n) => n.fav).length], ['todos', 'todo', 'To-dos', all().reduce((n, x) => n + (x.k ? x.k[1] - x.k[0] : 0), 0)], ['trash', 'trash', 'Recently deleted', '']];
  $('views').replaceChildren(...rows.map(([k, i, t, n]) => el('button', { type: 'button', class: 'row' + (view.kind === k ? ' on' : ''), on: { click: () => go({ kind: k }) } }, el('i', {}, icon(i)), el('span', { textContent: t }), el('b', { textContent: n === '' ? '' : n.toLocaleString() }))));
  const count = new Map(), kids = new Map();
  for (const n of notes.values()) for (let f = n.f; ; f = dirOf(f)) { count.set(f, (count.get(f) || 0) + 1); if (!f) break; }
  for (const f of S.folders) { const up = dirOf(f); if (!kids.has(up)) kids.set(up, []); kids.get(up).push(f); }
  const out = [], loose = all().filter((n) => !n.f).length;
  const walk = (up, deep) => {
    for (const f of (kids.get(up) || []).sort((a, b) => a.localeCompare(b, undefined, { numeric: true, sensitivity: 'base' }))) {
      const more = kids.has(f), on = view.kind === 'folder' && view.v === f;
      const r = el('div', { class: 'row' + (on ? ' on' : ''), role: 'button', tabIndex: 0, title: f, on: { click: () => go({ kind: 'folder', v: f }), keydown: (e) => { if (e.key === 'Enter') go({ kind: 'folder', v: f }); }, contextmenu: (e) => { e.preventDefault(); folderMenu(f, { x: e.clientX, y: e.clientY }); } } },
        el('button', { type: 'button', class: 'open', textContent: more ? (open.has(f) ? '▾' : '▸') : '', tabIndex: more ? 0 : -1, 'aria-label': open.has(f) ? 'Close' : 'Open', on: { click: (e) => { e.stopPropagation(); if (!more) { go({ kind: 'folder', v: f }); return; } if (open.has(f)) open.delete(f); else open.add(f); keep.set('openFolders', [...open]); drawNav(); } } }),
        el('span', { textContent: nameOf(f), dir: 'auto' }), el('b', { textContent: (count.get(f) || 0).toLocaleString() }));
      r.style.paddingInlineStart = `${6 + deep * 14}px`;
      dropOn(r, f);
      out.push(r);
      if (more && open.has(f)) walk(f, deep + 1);
    }
  };
  walk('', 0);
  if (loose && S.folders.length) { const r = el('button', { type: 'button', class: 'row' + (view.kind === 'none' ? ' on' : ''), on: { click: () => go({ kind: 'none' }) } }, el('i', {}, icon('loose')), el('span', { textContent: 'In no folder' }), el('b', { textContent: loose.toLocaleString() })); dropOn(r, ''); out.push(r); }
  $('folders').replaceChildren(...out);
  const tags = tagList();
  $('tagHead').hidden = !tags.length;
  const mine = view.kind === 'tag' ? fold(view.v) : '';
  $('tags').replaceChildren(...tags.slice(0, drawNav.all ? 1000 : 24).map(([t, n]) => el('button', { type: 'button', class: 'chip' + (fold(t) === mine ? ' on' : ''), textContent: `#${t}`, title: plural(n, 'note'), dir: 'auto', on: { click: () => go(fold(t) === mine ? { kind: 'all' } : { kind: 'tag', v: t }) } })), ...(tags.length > 24 && !drawNav.all ? [button(`${tags.length - 24} more`, () => { drawNav.all = true; drawNav(); }, 'chip')] : []));
}
function tagList() {
  const m = new Map();
  for (const n of notes.values()) for (const t of n.g || []) { const k = fold(t), x = m.get(k); if (x) x[1]++; else m.set(k, [t, 1]); }
  return [...m.values()].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));
}
function dropOn(r, f) {
  r.addEventListener('dragover', (e) => { if (e.dataTransfer.types.includes('text/x-note')) { e.preventDefault(); r.classList.add('drop'); } });
  r.addEventListener('dragleave', () => r.classList.remove('drop'));
  r.addEventListener('drop', (e) => { r.classList.remove('drop'); const d = e.dataTransfer.getData('text/x-note'); if (d) { e.preventDefault(); moveNotes(JSON.parse(d), f); } });
}
function marked(text, words) { // the words that were looked for, made to stand out
  const out = document.createDocumentFragment(), low = text.toLowerCase();
  if (!words || !words.length || low.length !== text.length) { out.append(text); return out; }
  for (let i = 0; i < text.length;) {
    let at = -1, w = '';
    for (const x of words) { const j = low.indexOf(x, i); if (j >= 0 && (at < 0 || j < at)) { at = j; w = x; } }
    if (at < 0) { out.append(text.slice(i)); break; }
    out.append(text.slice(i, at), el('mark', { textContent: text.slice(at, at + w.length) }));
    i = at + w.length;
  }
  return out;
}
/** A line of a note without its Markdown signs, for the list. */
const lineText = (l) => (/^\s*(\|?\s*:?-{3,}|[-*+]\s*$|[*_-]{3,}\s*$|```|~~~|:::|\$\$|<)/.test(l) ? '' : E.plain(l.replace(/^\s*(?:>\s*)*(?:\[![\w-]+\][+-]?\s*)?(?:#{1,6}\s+|(?:[-*+]|\d{1,9}[.)])\s+)?(?:\[[ xX]\]\s*)?/, '')).replace(/\s*\|\s*/g, '  ').trim());
const snips = new Map(); // version -> what the list shows of it
function snipOf(n) {
  if (!E || !n.snip) return n.snip || '';
  const k = n.v + n.t;
  if (!snips.has(k)) { if (snips.size > 5000) snips.clear(); const l = n.snip.split('\n').map(lineText).filter(Boolean); if (l[0] && fold(l[0]) === fold(n.t)) l.shift(); snips.set(k, l.join(' · ').slice(0, 200)); }
  return snips.get(k);
}
function drawList() {
  const l = visible(), box = $('list'), special = view.kind === 'todos' || view.kind === 'trash';
  $('listName').textContent = found ? `Found: ${plural(l.length, 'note')}` : special ? 'All notes' : LABEL();
  $('folderMenu').hidden = found || view.kind !== 'folder';
  let group = '';
  const out = [], dated = !found && (order === 'new' || order === 'old');
  for (const n of l.slice(0, shown)) {
    const g = dated ? (n.fav && view.kind !== 'fav' && order === 'new' ? '' : groupOf(n.m)) : '';
    if (dated && g !== group && g) { out.push(el('div', { class: 'group', textContent: g })); group = g; }
    const hit = found && found.hits.get(n.p), x = hit && hit.x ? marked(lineText(hit.x), found.words) : n.bad ? 'This file is not a text file' : snipOf(n) || 'Empty';
    const b = el('button', { type: 'button', class: 'item' + (cur && cur.p === n.p && !picked.size ? ' on' : '') + (picked.has(n.p) ? ' picked' : ''), draggable: !touch(), 'data-p': n.p },
      el('div', { class: 't' }, el('span', { textContent: n.t, dir: 'auto' }), n.fav ? el('em', { textContent: '★' }) : null), el('div', { class: 'x', dir: 'auto' }, x),
      el('div', { class: 'i' }, el('span', { textContent: ago(n.m) }), n.k ? el('span', { textContent: `☑ ${n.k[0]}/${n.k[1]}` }) : null, n.f && !(view.kind === 'folder' && view.v === n.f) ? el('span', { textContent: n.f, dir: 'auto' }) : null));
    out.push(b);
  }
  if (!l.length) out.push(el('div', { class: 'none' }, found ? 'Nothing was found.' : S.loading ? 'Reading the folder…' : view.kind === 'fav' ? 'No favourites yet. The star above a note makes it one.' : notes.size ? 'No notes here yet.' : 'No notes yet. Start one with the button above, or bring them in from Nextcloud.'));
  if (l.length > shown) out.push(el('div', { class: 'none' }, button(`Show more (${(l.length - shown).toLocaleString()})`, () => { shown += 300; drawList(); })));
  const top = box.scrollTop;
  box.replaceChildren(...out);
  box.scrollTop = top;
  $('picked').hidden = !picked.size;
  if (picked.size) $('picked').replaceChildren(el('b', { textContent: plural(picked.size, 'note') }), button('Move', async () => { const f = await pickFolder('Move to'); if (f) moveNotes([...picked], f.f); }), button('Delete', () => removeNotes([...picked])), button('Done', () => { picked.clear(); drawList(); }));
}
const favFirst = SORT.new[1];
SORT.new[1] = (a, b) => (view.kind === 'fav' || !!a.fav === !!b.fav ? favFirst(a, b) : a.fav ? -1 : 1);
let drawing = 0;
const redraw = () => { if (!drawing) drawing = requestAnimationFrame(() => { drawing = 0; drawNav(); drawList(); if (!$('side').hidden) drawSide(); }); };

function go(v) {
  if (found) { found = null; $('q').value = ''; }
  picked.clear();
  shown = 200;
  $('nav').classList.remove('open');
  view = v;
  if (v.kind === 'todos' || v.kind === 'trash') { leave(); special(v.kind); } else {
    keep.set('view', v);
    if (app.dataset.open === 'page') { app.dataset.open = ''; $('page').hidden = true; if (phone()) app.dataset.pane = 'list'; }
    $('list').scrollTop = 0;
  }
  drawNav(); drawList();
}
{
  // a tap opens; Ctrl or Shift, or a long press, chooses several
  let press = 0, held = false, last = null;
  const box = $('list'), at = (e) => { const b = e.target.closest && e.target.closest('.item'); return b ? b.dataset.p : null; };
  const pick = (p, range) => {
    if (range && last) { const ps = [...box.querySelectorAll('.item')].map((b) => b.dataset.p), a = ps.indexOf(last), b = ps.indexOf(p); for (const x of ps.slice(Math.min(a, b), Math.max(a, b) + 1)) picked.add(x); } else if (picked.has(p)) picked.delete(p); else picked.add(p);
    last = p;
    drawList();
  };
  box.addEventListener('click', (e) => {
    const p = at(e);
    if (!p) return;
    if (held) { held = false; return; }
    if (e.ctrlKey || e.metaKey || e.shiftKey || (picked.size && touch())) { if (!picked.size && cur && e.shiftKey) last = cur.p; pick(p, e.shiftKey); return; }
    picked.clear(); last = p;
    const hit = found && found.hits.get(p);
    openNote(p, hit && found.words.length ? { line: hit.n, find: found.words[0] } : {});
  });
  box.addEventListener('pointerdown', (e) => { const p = at(e); held = false; if (p && e.pointerType === 'touch') press = setTimeout(() => { held = true; pick(p); if (navigator.vibrate) navigator.vibrate(15); }, 500); });
  for (const t of ['pointerup', 'pointercancel', 'pointermove']) box.addEventListener(t, (e) => { if (t !== 'pointermove' || Math.abs(e.movementX) + Math.abs(e.movementY) > 4) clearTimeout(press); });
  box.addEventListener('contextmenu', (e) => { const p = at(e); if (!p) return; e.preventDefault(); if (!touch()) noteMenu(p, { x: e.clientX, y: e.clientY }); });
  box.addEventListener('dragstart', (e) => { const p = at(e); if (p) { e.dataTransfer.setData('text/x-note', JSON.stringify(picked.has(p) ? [...picked] : [p])); e.dataTransfer.setData('text/plain', `[[${titleOf(p)}]]`); } });
  box.addEventListener('scroll', () => { if (box.scrollTop + box.clientHeight > box.scrollHeight - 600 && visible().length > shown) { shown += 300; drawList(); } }, { passive: true });
}

// ---------- searching ----------
let asking = 0, askTimer = 0;
$('q').addEventListener('input', () => { clearTimeout(askTimer); askTimer = setTimeout(find, 180); });
$('q').addEventListener('keydown', (e) => { if (e.key === 'Escape') { $('q').value = ''; find(); } else if (e.key === 'Enter' || e.key === 'ArrowDown') { const b = $('list').querySelector('.item'); if (b) { e.preventDefault(); b.focus(); if (e.key === 'Enter') b.click(); } } });
$('list').addEventListener('keydown', (e) => { if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return; const l = [...$('list').querySelectorAll('.item')], i = l.indexOf(document.activeElement); if (i >= 0) { e.preventDefault(); (l[i + (e.key === 'ArrowDown' ? 1 : -1)] || $('q')).focus(); } });
async function find() {
  const q = $('q').value.trim(), me = ++asking;
  if (!q) { if (found) { found = null; drawList(); } return; }
  try {
    const r = await api('GET', `/find?q=${enc(q)}`);
    if (me !== asking) return;
    found = { q, hits: new Map(r.hits.map((h) => [h.p, h])), words: r.words || [] };
    shown = 200;
    drawList();
  } catch (e) { if (me === asking) wrong(e); }
}

// ---------- the open note ----------
const unsaved = new Set(); // notes with something to save, the open one or not
const stateText = (t, bad) => { $('state').textContent = t; $('state').classList.toggle('bad', !!bad); };
const draftKey = (p) => 'unsaved:' + p;
async function openNote(p, { line, find: word, fresh, back } = {}) { // back: the Back key brought it
  if (cur && cur.p === p && app.dataset.open === 'note') { app.dataset.pane = 'note'; if (line !== undefined) jump(line, word); return; }
  leave();
  const c = cur = { p, base: '', loading: true };
  app.dataset.open = 'note'; app.dataset.pane = 'note';
  $('page').hidden = true;
  $('warn').hidden = true;
  if (phone() && !back) history.pushState({ p }, '', '#' + enc(p)); else history.replaceState({ p }, '', '#' + enc(p));
  ed.open('', true);
  $('reading').replaceChildren();
  $('title').value = titleOf(p); $('title').readOnly = true;
  stateText('Opening…');
  head(); drawList();
  try {
    let got = await api('GET', `/note?p=${enc(p)}`);
    if (cur !== c) return;
    if (got.note.p !== p) { c.p = got.note.p; history.replaceState({ p: c.p }, '', '#' + enc(c.p)); }
    notes.set(c.p, got.note);
    c.loading = false; c.base = got.note.v; c.ro = !!got.note.bad || !!S.readonly;
    $('title').readOnly = c.ro;
    $('title').value = got.note.t;
    let text = got.body || '';
    const d = keep.get(draftKey(c.p));
    if (d && !c.ro) { // written here before, and never arrived
      if (d.body !== text) { text = d.body; c.base = d.base; c.dirty = true; unsaved.add(c); } else keep.del(draftKey(c.p));
    }
    c.text = text;
    ed.open(text, c.ro);
    { const m = /^---\n[\s\S]*?\n(?:---|\.\.\.)[ \t]*\n+/.exec(text); if (m) ed.view.dispatch({ selection: { anchor: m[0].length } }); } // not inside the facts at its top
    setLook(c.ro || (phone() && look === 'split') ? (c.ro ? 'read' : 'live') : look, false);
    if (got.note.bad) warn(got.note.bad === 'big' ? 'This file is too large to open here.' : 'This file is not a text file, so it is not shown.');
    stateText('');
    head(); count(); drawSide();
    if (c.dirty) save(c);
    if (fresh) { $('title').focus(); $('title').select(); } else if (line !== undefined) jump(line, word); else if (!touch() && look !== 'read') ed.focus();
  } catch (e) {
    if (cur !== c) return;
    if (e.gone || e.status === 404) { notes.delete(p); keep.del('last'); closeNote(); toast(e.message); redraw(); return; }
    stateText(`Not opened: ${e.message}. Trying again…`, true);
    setTimeout(() => { if (cur === c && c.loading) { cur = null; openNote(p); } }, 4000);
  }
}
function jump(line, word) {
  if (look === 'read') { const all_ = [...$('reading').querySelectorAll('[data-line]')], e = all_.filter((x) => Number(x.dataset.line) <= line).pop(); if (e) e.scrollIntoView({ block: 'start' }); return; }
  ed.goLine(line, !touch());
  if (word) { ed.find(word); if (!touch()) ed.focus(); }
}
function leave() {
  const c = cur;
  if (!c) return;
  if (!c.loading && !c.ro) {
    if (document.activeElement === $('title')) $('title').blur();
    // a note nobody gave a name is called after its first line, as Nextcloud does it
    if (c.touched && /^New note( \(\d+\))?$/.test(titleOf(c.p)) && c.title === undefined) { const first = (c.text || '').split('\n').map((l) => E.plain(l.replace(/^[\s#>*+-]+(\[.\]\s*)?|^\d+[.)]\s+/, ''))).find((l) => l && l !== '---'); if (first) { c.title = first.slice(0, 70).trim(); unsaved.add(c); } }
    if (unsaved.has(c)) save(c);
  }
  cur = null;
}
function closeNote() {
  leave();
  app.dataset.open = ''; app.dataset.pane = 'list';
  document.body.classList.remove('zen');
  history.replaceState({}, '', location.pathname + location.search);
  drawList();
}
addEventListener('popstate', (e) => {
  let link = ''; // RaidPilot's search leads to a note by its address alone
  try { link = e.state ? '' : decodeURIComponent(location.hash.slice(1)); } catch { /* not one of ours */ }
  const d = [...document.querySelectorAll('dialog[open]')].pop(), p = e.state ? e.state.p : notes.has(link) && link;
  if (d) { history.pushState(cur ? { p: cur.p } : {}, '', cur ? '#' + enc(cur.p) : location.pathname + location.search); d.dispatchEvent(new Event('cancel', { cancelable: true })); return; } // Back closes what is over the page first
  if (p) openNote(p, { back: true }); else if (cur || app.dataset.pane === 'note') { leave(); app.dataset.open = ''; app.dataset.pane = 'list'; drawList(); }
});
$('back').addEventListener('click', () => { if (history.state && history.state.p && phone() && history.length > 1 && cur) history.back(); else { closeNote(); if (view.kind === 'todos' || view.kind === 'trash') go({ kind: 'all' }); } });

function head() {
  const n = cur && notes.get(cur.p);
  if (!cur) return;
  $('where').textContent = dirOf(cur.p) || 'No folder';
  const fav = !!(n && n.fav);
  $('star').setAttribute('aria-pressed', String(fav)); $('star').replaceChildren(icon('star', fav));
  document.title = `${titleOf(cur.p)} · Notes`;
}
function warn(text, buttons = []) { $('warn').hidden = !text; $('warn').replaceChildren(text || '', ...(buttons.length ? [el('br'), ...buttons.map(([t, f]) => button(t, f))] : [])); }
let counting = 0;
function count() {
  clearTimeout(counting);
  counting = setTimeout(() => {
    if (!cur || cur.loading) return;
    const part = ed.chosen(), text = part || cur.text || '', words = (text.match(/[\p{L}\p{N}][\p{L}\p{M}\p{N}'’_-]*/gu) || []).length, n = notes.get(cur.p);
    $('count').textContent = `${plural(words, 'word')}, ${plural([...text].length, 'character')}${part ? ' chosen' : words > 200 ? `, ${Math.ceil(words / 220)} minutes to read` : ''}`;
    $('when').textContent = n ? `Changed ${full(n.m)}${n.by ? ' on ' + n.by : ''}` : '';
  }, 200);
}
function changed() {
  const c = cur;
  if (!c || c.loading || c.ro) return;
  used = Date.now();
  c.text = ed.text(); c.dirty = true; c.touched = true;
  unsaved.add(c);
  stateText(offline ? 'Kept in this browser for now' : 'Writing…', offline);
  clearTimeout(c.timer);
  c.timer = setTimeout(() => save(c), 700);
  if (!c.first) c.first = Date.now(); else if (Date.now() - c.first > 5000 && !c.saving) save(c); // also while somebody types without a stop
  if (look === 'split') draftView();
  count();
}
async function save(c) {
  clearTimeout(c.timer);
  if (c.saving) { c.again = true; return c.saving; }
  if (!c.dirty && c.title === undefined && c.folder === undefined) { unsaved.delete(c); return undefined; }
  c.saving = (async () => {
    const body = c.dirty ? c.text : undefined, title = c.title, folder = c.folder, was = c.p;
    c.dirty = false; c.title = undefined; c.folder = undefined; c.first = 0;
    try {
      const r = await api('PUT', '/note', { p: c.p, base: c.base, body, title, folder });
      offline = false;
      keep.del(draftKey(was));
      if (r.note.p !== was) { notes.delete(was); c.p = r.note.p; if (cur === c) history.replaceState({ p: c.p }, '', '#' + enc(c.p)); }
      notes.set(c.p, { ...notes.get(c.p), ...r.note });
      if (body !== undefined) {
        // Merged with a change from elsewhere: that text comes in here too. While somebody typed on, the next save brings both together.
        if (r.body !== undefined && cur === c && ed.text() === body) { ed.merge(r.body); c.text = r.body; c.base = r.note.v; } else c.base = r.body !== undefined ? r.sent : r.note.v;
      }
      if (cur === c) {
        if (document.activeElement !== $('title')) $('title').value = r.note.t;
        if (r.renamed) toast(`There is a note with that name already: this one is called "${r.renamed}"`);
        if (r.relinked) toast(`${plural(r.relinked, 'note')} with a link to it ${r.relinked === 1 ? 'was' : 'were'} changed along`);
        if (r.copy) both(r.copy);
        if (!c.dirty) stateText('Saved');
        head(); count();
      }
      redraw();
    } catch (e) {
      if (c.dirty === false && body !== undefined) c.dirty = true;
      if (c.title === undefined) c.title = title;
      if (c.folder === undefined) c.folder = folder;
      if (e.away || !e.status) {
        offline = true;
        if (c.dirty) keep.set(draftKey(c.p), { body: c.text, base: c.base, at: Date.now() });
        if (cur === c) stateText('No connection: kept in this browser, and saved as soon as it is back', true);
        c.timer = setTimeout(() => save(c), 5000);
      } else { c.title = undefined; c.folder = undefined; if (cur === c) stateText(`Not saved: ${e.message}`, true); else wrong(e); if (c.dirty) { keep.set(draftKey(c.p), { body: c.text, base: c.base, at: Date.now() }); c.timer = setTimeout(() => save(c), 15000); } }
    }
  })();
  await c.saving;
  c.saving = null;
  if (c.again) { c.again = false; return save(c); }
  if (!c.dirty && c.title === undefined) unsaved.delete(c);
  return undefined;
}
const both = (copy) => warn(`This note was changed in two places at once, in the same lines. Yours is here; the other one is kept beside it as "${titleOf(copy)}".`, [['Open the other one', () => openNote(copy)], ['All right', () => warn('')]]);
addEventListener('pagehide', () => { for (const c of unsaved) if (c.dirty) { keep.set(draftKey(c.p), { body: c.text, base: c.base, at: Date.now() }); if (c.text.length < 60000 && !c.saving) fetch('../api/notefiles/note', { method: 'PUT', keepalive: true, credentials: 'same-origin', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ p: c.p, base: c.base, body: c.text }) }).catch(() => {}); } });

$('title').addEventListener('keydown', (e) => { if (e.key === 'Enter' || (e.key === 'ArrowDown' && !e.shiftKey)) { e.preventDefault(); ed.view.dispatch({ selection: { anchor: 0 } }); ed.focus(); } else if (e.key === 'Escape') { $('title').value = titleOf(cur.p); ed.focus(); } });
$('title').addEventListener('blur', () => { const c = cur, t = $('title').value.trim(); if (!c || c.ro || c.loading) return; if (!t) { $('title').value = titleOf(c.p); return; } if (t !== titleOf(c.p)) { c.title = t; unsaved.add(c); save(c); } });
$('star').addEventListener('click', trying(async () => { if (cur) await favour([cur.p], !(notes.get(cur.p) || {}).fav); }));
async function favour(ps, on) { for (const p of ps) { await api('PUT', '/fav', { p, on }); const n = notes.get(p); if (n) n.fav = on || undefined; } head(); redraw(); }
$('where').addEventListener('click', async () => { if (!cur || cur.ro) return; const f = await pickFolder('Move to', dirOf(cur.p)); if (f) moveNotes([cur.p], f.f); });

// ---------- how it's shown ----------
let drafting = 0, reads = 0;
function setLook(l, chosen = true) {
  look = l;
  if (chosen) keep.set('look', l);
  $('editPane').dataset.look = l;
  for (const b of $('looks').children) b.classList.toggle('on', b.dataset.look === l);
  ed.look(l === 'live' ? 'live' : 'source');
  if (l === 'read' || l === 'split') drawReading(); else ed.view.requestMeasure();
}
$('looks').addEventListener('click', (e) => { const l = e.target.dataset.look; if (!l) return; const top = look === 'read' ? null : ed.top(); setLook(l); if (top !== null && l === 'read') jump(Math.floor(top)); if (l !== 'read' && !touch()) ed.focus(); });
const draftView = () => { clearTimeout(drafting); drafting = setTimeout(drawReading, 250); };
const dark = () => !document.documentElement.hasAttribute('data-light');
async function drawReading() {
  if (!cur) return;
  const me = ++reads, box = $('reading'), top = box.scrollTop, made = E.render(cur.text || '', host);
  await Promise.race([E.finish(made, dark()), new Promise((r) => { setTimeout(r, 400); })]);
  if (me !== reads) return;
  box.replaceChildren(...made.childNodes);
  if (!box.firstChild) box.append(el('p', { class: 'dim', textContent: 'This note is empty.' }));
  box.scrollTop = top;
}
// both sides of the split view move together
let leader = '';
$('reading').addEventListener('scroll', () => { if (look !== 'split' || leader !== 'read') return; const box = $('reading'), t = box.getBoundingClientRect().top; const l = [...box.querySelectorAll('[data-line]')]; let a = null, b = null; for (const x of l) { if (x.getBoundingClientRect().top - t <= 1) a = x; else { b = x; break; } } if (a) { const p = (t - a.getBoundingClientRect().top) / Math.max(1, (b ? b.getBoundingClientRect().top : a.getBoundingClientRect().bottom) - a.getBoundingClientRect().top); ed.toTop(Number(a.dataset.line) + Math.min(1, p) * Math.max(0, (b ? Number(b.dataset.line) : Number(a.dataset.line) + 1) - Number(a.dataset.line))); } }, { passive: true });
function follow() { if (look !== 'split' || leader !== 'write') return; const line = ed.top(), box = $('reading'); let a = null, b = null; for (const x of box.querySelectorAll('[data-line]')) { if (Number(x.dataset.line) <= line) a = x; else { b = x; break; } } if (!a) { box.scrollTop = 0; return; } const t = box.getBoundingClientRect().top - box.scrollTop, y = a.getBoundingClientRect().top - t, z = (b ? b.getBoundingClientRect().top : a.getBoundingClientRect().bottom) - t, la = Number(a.dataset.line), lb = b ? Number(b.dataset.line) : la + 1; box.scrollTop = y + (z - y) * Math.min(1, (line - la) / Math.max(1, lb - la)); }
for (const [id, who] of [['editor', 'write'], ['reading', 'read']]) for (const t of ['pointerenter', 'touchstart', 'wheel', 'keydown']) $(id).addEventListener(t, () => { leader = who; }, { passive: true });
// what a click in the finished page does; the live view and tables send theirs here too
function clicked(e) {
  const a = e.target.closest('a, .cm-go, .cm-foot, .box, img');
  if (!a) return;
  if (a.classList.contains('box')) { tickAt(a); return; }
  if (a.tagName === 'IMG') { if (!a.closest('.diagram')) host.zoom(a); return; }
  const d = a.dataset, href = d.href || d.file || (a.classList.contains('cm-go') ? '' : a.getAttribute('href') || '');
  if (d.wiki) { e.preventDefault(); followNote(d.wiki); return; }
  if (d.tag) { e.preventDefault(); if (phone()) closeNote(); go({ kind: 'tag', v: d.tag }); return; }
  if (d.foot) { e.preventDefault(); const t = d.foot, l = (cur.text || '').split('\n').findIndex((x) => x.startsWith(`[^${t}]:`)), r = document.getElementById(t); if (r) r.scrollIntoView(); else if (l >= 0) jump(l); return; }
  if (d.head) { e.preventDefault(); const s = (x) => fold(x).replace(/[^\p{L}\p{M}\p{N}]+/gu, '-').replace(/^-|-$/g, ''); let w = d.head; try { w = decodeURIComponent(w); } catch { /* as it is */ } const h = E.outline(cur.text || '').find((x) => s(x.text) === s(w)); if (h) jump(h.line); return; }
  if (!href) return;
  if (/^(https?|mailto|tel|sms|geo):/i.test(href) || /^www\./i.test(href)) { if (d.href) { e.preventDefault(); window.open(/^www\./i.test(href) ? 'https://' + href : href, '_blank', 'noopener,noreferrer'); } return; }
  if (/^[a-z][a-z0-9+.-]*:/i.test(href)) return;
  if (/^#/.test(href)) { e.preventDefault(); const h = E.outline(cur.text || '').find((x) => fold(x.text).replace(/[^\p{L}\p{M}\p{N}]+/gu, '-') === fold(href.slice(1))); if (h) jump(h.line); return; }
  const to = pathFrom(cur.p, href);
  if (to && notes.has(to)) { e.preventDefault(); openNote(to); return; }
  if (/\.(md|markdown|txt)$/i.test(to || '')) { e.preventDefault(); toast('That note is no longer in the folder'); return; }
  const u = host.url(href);
  if (u && /\.pdf$/i.test(to || '') && !inApp) { e.preventDefault(); window.open(u, '_blank', 'noopener'); } else if (u && !a.hasAttribute('download')) { e.preventDefault(); el('a', { href: u, download: decodeURI(nameOf(to || href)) }).click(); }
}
$('reading').addEventListener('click', clicked);
$('reading').addEventListener('keydown', (e) => { if ((e.key === ' ' || e.key === 'Enter') && e.target.classList.contains('box')) { e.preventDefault(); tickAt(e.target); } });
function tickAt(box) { // a to-do in the finished page: its line in the text is ticked
  if (!cur || cur.ro) return;
  const li = box.closest('[data-line]'), lines = (cur.text || '').split('\n'), n = li ? Number(li.dataset.line) : -1;
  if (n < 0 || !/^(\s*(?:>\s*)*(?:[-*+]|\d{1,9}[.)])\s+\[)[ xX]\]/.test(lines[n] || '')) return;
  const at = ed.view.state.doc.line(n + 1).from + lines[n].indexOf('[') + 1;
  ed.view.dispatch({ changes: { from: at, to: at + 1, insert: / /.test(lines[n][lines[n].indexOf('[') + 1]) ? 'x' : ' ' }, userEvent: 'input' });
  drawReading();
}
function pathFrom(note, href) {
  let s = href.replace(/[?#].*$/, '');
  try { s = decodeURIComponent(s); } catch { /* a plain % */ }
  if (!s || s.startsWith('/')) return null;
  const out = dirOf(note) ? dirOf(note).split('/') : [];
  for (const x of s.split('/')) { if (x === '..') { if (!out.length) return null; out.pop(); } else if (x && x !== '.') out.push(x); }
  return out.join('/');
}
/** The note a [[link]] means, seen from the open one: the server decides the same way. */
function noteFor(name, from = cur ? cur.p : '') {
  const want = fold(name.replace(/#.*$/, '').replace(/\.(md|markdown|txt)$/i, '').replace(/^\/+/, '').trim());
  if (!want) return cur ? cur.p : null;
  let best = null;
  for (const p of notes.keys()) {
    const f = fold(p.replace(/\.(md|markdown|txt)$/i, ''));
    if (f === want) return p;
    if (f !== want && !f.endsWith('/' + want)) continue;
    const near = dirOf(p) === dirOf(from);
    if (!best || (near && dirOf(best) !== dirOf(from)) || (near === (dirOf(best) === dirOf(from)) && p.length < best.length)) best = p;
  }
  return best;
}
async function followNote(name) {
  const p = noteFor(name), part = (/#(.+)$/.exec(name) || [])[1];
  if (p) { await openNote(p); if (part) { const h = E.outline(cur.text || '').find((x) => fold(x.text) === fold(part)); if (h) jump(h.line); } return; }
  const clean = name.replace(/#.*$/, '').trim();
  if (await sure('Start this note?', `There is no note called "${clean}" yet.`, 'Start it', false)) create({ title: nameOf(clean), folder: clean.includes('/') ? dirOf(clean) : dirOf(cur.p) });
}

// ---------- what the editor asks the page ----------
const host = {
  dark, click: clicked,
  url(src) { if (!cur) return null; if (/^[a-z][a-z0-9+.-]*:/i.test(src) && !src.startsWith('text:')) return null; if (/^[/#]/.test(src)) return null; return `../api/notefiles/picture?p=${enc(cur.p)}&src=${enc(src.includes('%') || src.startsWith('text:') ? src : encodeURI(src))}`; },
  knows: (name) => !!noteFor(name),
  zoom(img) { const z = el('div', { id: 'zoom', on: { click: () => z.remove() } }, el('img', { src: img.src, alt: img.alt })); document.body.append(z); },
  notes: () => all().sort((a, b) => b.m - a.m),
  tags: () => tagList().map((t) => t[0]),
  change: () => changed(), cursor: () => { showTools(); count(); if (look === 'split' && document.activeElement && $('editor').contains(document.activeElement)) leader = 'write'; },
  pick(kind) { const i = $('files'); i.accept = kind === 'image' ? 'image/*' : ''; i.value = ''; i.onchange = () => ed.addFiles(i.files); i.click(); },
  async files(list) { // pictures and other files go beside the note, and a link to each into it
    const c = cur, out = [];
    if (!c || c.ro) return out;
    for (const f of list) {
      const picture = /^image\/(png|jpeg|gif|webp|avif|bmp)$/.test(f.type) && f.size <= 25 * 1024 * 1024, name = /^image\.\w+$/.test(f.name) ? `Picture ${E.dateText()} ${E.timeText().replace(':', '.')}${f.name.slice(5)}` : f.name;
      if (f.size > 100 * 1024 * 1024) { toast(`"${f.name}" is too large: 100 MB at most`); continue; }
      stateText(`Sending ${f.name}…`);
      try {
        const r = await api('POST', `/${picture ? 'picture' : 'file'}?p=${enc(c.p)}&name=${enc(name)}`, null, f), label = r.name.replace(/([\\[\]])/g, '\\$1');
        out.push(`${picture || /\.(mp4|m4v|webm|mov|mp3|m4a|ogg|opus|wav|flac)$/i.test(r.name) ? '!' : ''}[${label}](${r.src})`);
      } catch (e) { toast(`"${f.name}" wasn't added: ${e.message}`); }
    }
    stateText('');
    return cur === c ? out : [];
  },
};

// ---------- the buttons for formatting ----------
const BAR = ['undo', 'redo', '-', 'h1', 'h2', 'h3', '-', 'bold', 'italic', 'strike', 'highlight', 'code', '-', 'todo', 'bullet', 'numbered', 'quote', '-', 'link', 'note', 'picture', 'file', 'table', 'codeblock', '-', 'more'];
function makeTools() {
  $('tools').replaceChildren(...BAR.map((n) => {
    if (n === '-') return el('i');
    const c = E.COMMANDS[n], name = n === 'undo' ? 'Undo' : n === 'redo' ? 'Redo' : n === 'more' ? 'More' : c[0], key = E.keyText(n);
    const pic = n === 'more' ? 'plus' : n;
    return el('button', { type: 'button', textContent: DRAWN[pic] ? undefined : c[2], title: key ? `${name} (${key})` : name, 'aria-label': name, 'data-do': n }, DRAWN[pic] ? icon(pic) : null);
  }));
  $('tools').addEventListener('mousedown', (e) => e.preventDefault()); // the text keeps the cursor
  $('tools').addEventListener('click', (e) => {
    const b = e.target.closest('button');
    if (!b || !cur || cur.ro) return;
    const n = b.dataset.do;
    if (n === 'undo') ed.undo(); else if (n === 'redo') ed.redo(); else if (n === 'more') menu(b, Object.entries(E.COMMANDS).filter(([k]) => !BAR.includes(k)).map(([k, c]) => [c[0], () => ed.run(k), c[2]])); else ed.run(n);
  });
}
let showing = 0;
function showTools() { if (!showing) showing = requestAnimationFrame(() => { showing = 0; if (!cur || look === 'read') return; const on = ed.active(); for (const b of $('tools').querySelectorAll('button')) b.classList.toggle('on', on.has(b.dataset.do)); }); }

// ---------- beside the note: contents, links, facts ----------
$('sideOpen').addEventListener('click', () => { $('side').hidden = !$('side').hidden; keep.set('side', !$('side').hidden); drawSide(); });
function drawSide() {
  if ($('side').hidden || !cur || cur.loading) return;
  const box = $('side'), n = notes.get(cur.p) || {}, heads = E.outline(cur.text || ''), low = Math.min(...heads.map((h) => h.level), 6);
  const here = [], out = new Map();
  for (const x of notes.values()) if (x.p !== cur.p && (x.l || []).some((l) => (l.startsWith(':') ? pathFrom(x.p, encodeURI(l.slice(1))) : noteFor(l, x.p)) === cur.p)) here.push(x);
  for (const l of n.l || []) { const p = l.startsWith(':') ? pathFrom(cur.p, encodeURI(l.slice(1))) : noteFor(l); if (!/\.\w{2,4}$/.test(l) || p) out.set(p || l, p && notes.has(p)); }
  const part = (title, rows, none) => [el('h3', { textContent: title }), ...(rows.length ? rows : [el('div', { class: 'dim small', textContent: none })])];
  box.replaceChildren(
    ...part('Contents', heads.map((h) => { const b = button(h.text, () => { jump(h.line); if (phone()) box.hidden = true; }); b.dir = 'auto'; b.style.paddingInlineStart = `${8 + (h.level - low) * 13}px`; return b; }), 'No headings yet'),
    ...part('Notes that link here', here.map((x) => { const b = button(x.t, () => openNote(x.p)); b.dir = 'auto'; return b; }), 'None. Type [[ in another note to link to this one'),
    ...(out.size ? part('Links in this note', [...out].map(([p, ok]) => { const b = button(ok ? titleOf(p) : `${p} (not started)`, () => (ok ? openNote(p) : followNote(p))); b.dir = 'auto'; return b; }), '') : []),
    el('h3', { textContent: 'About it' }), el('dl', {}, ...[['Changed', n.m ? full(n.m) : ''], ['Size', n.s === undefined ? '' : n.s < 1024 ? `${n.s} bytes` : `${Math.round(n.s / 1024).toLocaleString()} KB`], ['To-dos', n.k ? `${n.k[0]} of ${n.k[1]} done` : ''], ['File', nameOf(cur.p)]].filter((x) => x[1]).flatMap(([a, b]) => [el('dt', { textContent: a }), el('dd', { textContent: b, dir: 'auto' })])));
}

// ---------- starting, moving and deleting notes ----------
async function create({ title, folder, body, open: stay = true } = {}) {
  try {
    const at = folder !== undefined ? folder : view.kind === 'folder' && !found ? view.v : '';
    const r = await api('POST', '/note', { title, folder: at, body: body || (view.kind === 'tag' && title === undefined ? `\n\n#${view.v}\n` : '') });
    notes.set(r.note.p, r.note);
    if (view.kind === 'todos' || view.kind === 'trash') view = { kind: 'all' };
    if (stay) await openNote(r.note.p, { fresh: !title });
    redraw();
    return r.note.p;
  } catch (e) { wrong(e); return null; }
}
async function moveNotes(ps, folder) {
  let n = 0;
  for (const p of ps) {
    if (dirOf(p) === folder) continue;
    try {
      if (cur && cur.p === p) { cur.folder = folder; unsaved.add(cur); await save(cur); } else { const r = await api('PUT', '/note', { p, folder }); notes.delete(p); notes.set(r.note.p, r.note); if (r.pictures) toast(`Some files of "${r.note.t}" stayed where they were`); }
      n++;
    } catch (e) { wrong(e); }
  }
  picked.clear();
  if (n) toast(`${plural(n, 'note')} moved to ${folder || 'no folder'}`);
  redraw();
}
async function removeNotes(ps) {
  if (ps.length > 1 && !(await sure('Delete these notes?', `${plural(ps.length, 'note')} will go to Recently deleted.`, 'Delete'))) return;
  const gone = [];
  for (const p of ps) {
    try {
      if (cur && cur.p === p) { unsaved.delete(cur); clearTimeout(cur.timer); if (cur.dirty) await save(cur); cur = null; closeNote(); }
      await api('DELETE', `/note?p=${enc(p)}`);
      notes.delete(p); keep.del(draftKey(p)); gone.push(p);
    } catch (e) { wrong(e); }
  }
  picked.clear(); redraw();
  if (gone.length) toast(`${gone.length === 1 ? `"${titleOf(gone[0])}"` : plural(gone.length, 'note')} deleted`, 'Undo', trying(async () => {
    const { items } = await api('GET', '/trash');
    for (const p of gone) { const i = items.find((x) => x.p === p); if (i) await api('POST', '/trash', { id: i.id }); }
    await load();
    if (gone.length === 1 && notes.has(gone[0])) openNote(gone[0]);
  }), 8000);
}
function noteMenu(p, at) {
  const n = notes.get(p) || {}, mine = cur && cur.p === p;
  menu(at, [
    !mine && ['Open', () => openNote(p)], [n.fav ? 'No longer a favourite' : 'Make it a favourite', trying(() => favour([p], !n.fav))], ['Move to a folder…', async () => { const f = await pickFolder('Move to', dirOf(p)); if (f) moveNotes([p], f.f); }],
    ['Make a copy', trying(async () => { const g = mine ? { body: cur.text } : await api('GET', `/note?p=${enc(p)}`); create({ title: `${titleOf(p)} (copy)`, folder: dirOf(p), body: g.body }); })],
    ['Copy a link to it', () => copyText(`[[${titleOf(p)}]]`, 'Paste it into another note')], '-',
    ['Older versions…', () => versions(p)], mine && ['Find in this note', () => { if (look === 'read') setLook('live'); ed.find(); }, 'Ctrl F'], mine && ['Only the text on the screen', () => zen(true), 'F8'], mine && '-',
    mine && ['Copy it with its formatting', copyFormatted], mine && ['Copy as Markdown', () => copyText(cur.text, 'Copied')], ['Download as Markdown', trying(async () => { const g = mine ? { body: cur.text } : await api('GET', `/note?p=${enc(p)}`); give(new Blob([g.body || ''], { type: 'text/markdown' }), nameOf(p)); })],
    mine && ['Download as a web page', trying(asPage)], mine && !inApp && ['Print, or save as PDF', trying(printNote)], '-', ['Delete', () => removeNotes([p])],
  ]);
}
$('more').addEventListener('click', () => { if (cur && !cur.loading) noteMenu(cur.p, $('more')); });
function folderMenu(f, at) {
  menu(at, [
    ['New note here', () => create({ folder: f })], ['New folder in it', () => newFolder(f)], ['Rename or move…', () => renameFolder(f)], ['Download it as a ZIP file', () => { location.href = `../api/notefiles/export?folder=${enc(f)}`; }], '-', ['Delete the folder…', () => removeFolder(f)],
  ]);
}
$('folderMenu').addEventListener('click', () => folderMenu(view.v, $('folderMenu')));
async function newFolder(up) {
  const f = await askFor('New folder', 'Name', up ? up + '/' : '', 'Make it', 'With a / you make a folder inside another one: Work/Meetings');
  if (f) { try { const r = await api('POST', '/folder', { p: f }); for (let d = dirOf(r.p); d; d = dirOf(d)) open.add(d); await load(); go({ kind: 'folder', v: r.p }); } catch (e) { wrong(e); } }
}
async function renameFolder(f) {
  const to = await askFor('Rename or move the folder', 'Name, with the folders it is in', f, 'Save', 'Links in your notes are changed along.');
  if (!to || to === f) return;
  try {
    for (const c of [...unsaved]) await save(c);
    const r = await api('PUT', '/folder', { p: f, to });
    if (cur && under(f, dirOf(cur.p))) cur.p = r.p + cur.p.slice(f.length);
    if (view.kind === 'folder' && under(f, view.v)) view = { kind: 'folder', v: r.p + view.v.slice(f.length) };
    await load(); head();
  } catch (e) { wrong(e); }
}
async function removeFolder(f) {
  const go_ = (sure_) => api('DELETE', `/folder?p=${enc(f)}${sure_ ? '&all=1' : ''}`);
  try {
    if (cur && under(f, dirOf(cur.p))) closeNote();
    try { await go_(false); } catch (e) { if (!e.full) throw e; if (!(await sure(`Delete "${nameOf(f)}"?`, `${e.message}. All of it goes to Recently deleted.`, 'Delete all of it'))) return; await go_(true); }
    if (view.kind === 'folder' && under(f, view.v)) view = { kind: 'all' };
    await load(); toast(`"${nameOf(f)}" deleted`);
  } catch (e) { wrong(e); }
}

// ---------- today's note, templates ----------
const READY = {
  Meeting: '# {{title}}\n\n**When:** {{date}} {{time}}\n**Who:** \n\n## What it is about\n\n- \n\n## What was decided\n\n- \n\n## To do\n\n- [ ] \n',
  'Shopping list': '- [ ] \n- [ ] \n- [ ] \n\n#shopping\n',
  'Trip': '# {{title}}\n\n| When | Where | Booked |\n| --- | --- | --- |\n|  |  |  |\n\n## Before we go\n\n- [ ] Passports\n- [ ] Chargers\n- [ ] Medicine\n\n## Places to see\n\n- \n\n#travel\n',
  Recipe: '# {{title}}\n\n**For:** 4 people\n**Time:** 30 minutes\n\n## What you need\n\n- [ ] \n\n## How it is made\n\n1. \n\n#recipe\n',
  'Plan for the week': '# Week of {{date}}\n\n## The three most important\n\n- [ ] \n- [ ] \n- [ ] \n\n| Day | Plan |\n| --- | --- |\n| Monday |  |\n| Tuesday |  |\n| Wednesday |  |\n| Thursday |  |\n| Friday |  |\n| Saturday |  |\n| Sunday |  |\n',
  'Something at home': '# {{title}}\n\n**Bought:** {{date}}\n**Where:** \n**Price:** \n**Warranty until:** \n\n> [!tip] The receipt\n> Drop a picture of it here.\n',
};
const filled = (text, title) => text.replace(/\{\{\s*(date|time|title)\s*\}\}/gi, (_, k) => ({ date: E.dateText(), time: E.timeText(), title }[k.toLowerCase()]));
async function today() {
  const name = E.dateText(), p = [...notes.keys()].find((x) => dirOf(x) === set.daily && titleOf(x) === name);
  if (p) { openNote(p); return; }
  const t = all().find((n) => n.f === set.templates && /^(journal|daily|today)$/i.test(n.t));
  const long = new Date().toLocaleDateString('en-GB', { weekday: 'long', day: 'numeric', month: 'long', year: 'numeric' });
  create({ title: name, folder: set.daily, body: t ? filled((await api('GET', `/note?p=${enc(t.p)}`)).body || '', name) : `# ${long}\n\n` });
}
const fromTemplate = () => dialog('Start from a template', (b, done) => {
  const own = all().filter((n) => n.f === set.templates || n.f.startsWith(set.templates + '/')).sort((a, c) => a.t.localeCompare(c.t));
  const start = async (name, text) => { const title = await askFor(name, 'Title of the new note', name === 'Plan for the week' ? `Week of ${E.dateText()}` : `${name} ${E.dateText()}`, 'Start'); if (title) { done(); create({ title, body: filled(text, title) }); } };
  const row = (t, f) => el('button', { type: 'button', class: 'row', on: { click: f } }, el('i', {}, icon('page')), el('span', { textContent: t, dir: 'auto' }));
  b.append(...own.map((n) => row(n.t, trying(async () => start(n.t, (await api('GET', `/note?p=${enc(n.p)}`)).body || '')))), own.length ? el('hr') : '', ...Object.entries(READY).map(([n, t]) => row(n, () => start(n, t))),
    el('p', { class: 'dim small', textContent: `Your own: every note in the folder "${set.templates}" shows up here. {{date}}, {{time}} and {{title}} in it are filled in.` }));
});
$('newNote').addEventListener('click', () => create()); $('quickNew').addEventListener('click', () => create());
$('newMore').addEventListener('click', () => menu($('newMore'), [["Today's note", trying(today)], ['From a template…', fromTemplate], '-', ['New folder…', () => newFolder(view.kind === 'folder' ? view.v : '')]]));
$('newFolder').addEventListener('click', () => newFolder(''));
$('navOpen').addEventListener('click', (e) => { e.stopPropagation(); $('nav').classList.toggle('open'); });
addEventListener('pointerdown', (e) => { if ($('nav').classList.contains('open') && !e.target.closest('#nav, #navOpen, .menu, dialog')) $('nav').classList.remove('open'); });
$('sort').addEventListener('click', () => menu($('sort'), Object.entries(SORT).map(([k, x]) => [x[0], () => { order = k; keep.set('order', k); drawList(); }, order === k ? '✓' : ''])));

// ---------- to-dos of all notes, recently deleted ----------
let doneToo = keep.get('doneToo', false);
async function special(kind) {
  app.dataset.open = 'page'; app.dataset.pane = 'note';
  const box = $('page');
  box.hidden = false;
  const bar = (title, ...more) => el('div', { class: 'bar' }, phone() ? el('button', { type: 'button', class: 'icon', 'aria-label': 'Back', on: { click: () => go({ kind: 'all' }) } }, icon('back')) : null, el('h1', { textContent: title }), ...more);
  box.replaceChildren(bar(LABEL()), el('p', { class: 'dim', textContent: 'Looking…' }));
  try {
    if (kind === 'todos') {
      for (const c of [...unsaved]) await save(c);
      const { notes: l } = await api('GET', '/todos');
      if (view.kind !== kind) return;
      const cards = l.map((n) => {
        const items = n.items.filter((i) => doneToo || !i.d);
        if (!items.length) return null;
        let h = null;
        return el('div', { class: 'card' }, el('div', { class: 't' }, button(titleOf(n.p), () => openNote(n.p)), el('span', { class: 'dim small', textContent: dirOf(n.p) })), ...items.flatMap((i) => {
          const b = el('span', { class: 'box', role: 'checkbox', tabIndex: 0, 'aria-checked': String(i.d) }), row = el('div', { class: 'task' + (i.d ? ' done' : ''), dir: 'auto' }, b, el('span', { textContent: E.plain(i.t), on: { click: () => openNote(n.p, { line: i.n }) } }));
          const flip = trying(async () => { const r = await api('PUT', '/todo', { p: n.p, n: i.n, l: i.l, on: !i.d }); i.d = !i.d; i.l = r.l; i.n = r.n; notes.set(r.note.p, r.note); b.setAttribute('aria-checked', String(i.d)); row.classList.toggle('done', i.d); drawNav(); });
          b.addEventListener('click', flip); b.addEventListener('keydown', (e) => { if (e.key === ' ' || e.key === 'Enter') { e.preventDefault(); flip(); } });
          const out = i.h && i.h !== h ? [el('div', { class: 'dim small', textContent: E.plain(i.h), dir: 'auto' }), row] : [row];
          h = i.h;
          return out;
        }));
      }).filter(Boolean);
      box.replaceChildren(bar('To-dos', el('label', { class: 'small' }, el('input', { type: 'checkbox', checked: doneToo, on: { change: (e) => { doneToo = e.target.checked; keep.set('doneToo', doneToo); special('todos'); } } }), ' Show what is done')), ...(cards.length ? cards : [el('p', { class: 'none', textContent: 'Nothing left to do. Boxes from all your notes come together here: type /to-do in a note.' })]));
    } else {
      const { items, days } = await api('GET', '/trash');
      if (view.kind !== kind) return;
      box.replaceChildren(bar('Recently deleted'), el('p', { class: 'dim', textContent: `Deleted notes stay here for ${days} days.` }), items.length ? el('div', { class: 'card' }, ...items.map((i) => {
        const row = el('div', { class: 'lines' }, el('div', {}, el('b', { textContent: (i.folder ? 'Folder ' : '') + titleOf(i.p), dir: 'auto' }), el('div', { class: 'dim small', textContent: `${dirOf(i.p) || 'No folder'}, deleted ${full(i.at)}` })), button('Put it back', trying(async () => { const r = await api('POST', '/trash', { id: i.id }); row.remove(); toast(`"${titleOf(r.p)}" is back`, r.folder ? null : 'Open', () => openNote(r.p)); await load(); })));
        return row;
      })) : el('p', { class: 'none', textContent: 'Nothing was deleted lately.' }));
    }
  } catch (e) { box.replaceChildren(bar(LABEL()), el('p', { class: 'none', textContent: e.message })); }
}

// ---------- older versions ----------
function diff(a, b) { // line by line: [sign, line]
  a = a.split('\n'); b = b.split('\n');
  let s = 0, e = 0;
  while (s < a.length && s < b.length && a[s] === b[s]) s++;
  while (e < a.length - s && e < b.length - s && a[a.length - 1 - e] === b[b.length - 1 - e]) e++;
  const x = a.slice(s, a.length - e), y = b.slice(s, b.length - e), mid = [];
  if (x.length * y.length > 4e6) mid.push(...x.map((l) => ['-', l]), ...y.map((l) => ['+', l])); else {
    const w = y.length + 1, t = new Uint32Array((x.length + 1) * w);
    for (let i = x.length - 1; i >= 0; i--) for (let j = y.length - 1; j >= 0; j--) t[i * w + j] = x[i] === y[j] ? t[(i + 1) * w + j + 1] + 1 : Math.max(t[(i + 1) * w + j], t[i * w + j + 1]);
    let i = 0, j = 0;
    while (i < x.length || j < y.length) { if (i < x.length && j < y.length && x[i] === y[j]) { mid.push([' ', x[i++]]); j++; } else if (j >= y.length || (i < x.length && t[(i + 1) * w + j] >= t[i * w + j + 1])) mid.push(['-', x[i++]]); else mid.push(['+', y[j++]]); }
  }
  return [...a.slice(0, s).map((l) => [' ', l]), ...mid, ...a.slice(a.length - e).map((l) => [' ', l])];
}
const versions = trying(async (p) => {
  if (cur && cur.p === p && unsaved.has(cur)) await save(cur);
  const { versions: l } = await api('GET', `/versions?p=${enc(p)}`), now = (await api('GET', `/note?p=${enc(p)}`)).body || '';
  if (!l.length) { toast('No older versions yet. One is kept every ten minutes while a note is changed.'); return; }
  let text = null, how = 'diff';
  await dialog(`Older versions of "${titleOf(p)}"`, (b, done, f) => {
    const list = el('div'), show = el('div', { class: 'md' }), box = el('div', { class: 'vers' }, list, show);
    const draw = async () => {
      if (text === null) return;
      if (how === 'page') { const m = E.render(text, host); await E.finish(m, dark()); show.replaceChildren(...m.childNodes); return; }
      show.replaceChildren(el('pre', { class: 'diff' }, ...diff(text, now).map(([s, x]) => el('div', { class: s === '+' ? 'add' : s === '-' ? 'del' : '', textContent: x || ' ', dir: 'auto' }))));
    };
    const pick = trying(async (v, r) => { text = (await api('GET', `/version?p=${enc(p)}&at=${v.at}`)).body; for (const x of list.children) x.classList.toggle('on', x === r); draw(); });
    for (const v of l) { const r = el('button', { type: 'button', class: 'row', on: { click: () => pick(v, r) } }, el('span', { textContent: full(v.at) })); list.append(r); }
    b.append(box);
    f.append(button('What changed since', () => { how = 'diff'; draw(); }), button('As a page', () => { how = 'page'; draw(); }), el('span', { class: 'fill' }), button('Copy its text', () => copyText(text, 'Copied')), button('Go back to this one', trying(async () => {
      if (text === null) return;
      if (cur && cur.p === p && !cur.ro) { ed.replace(text); await save(cur); } else { const g = await api('GET', `/note?p=${enc(p)}`); await api('PUT', '/note', { p, base: g.note.v, body: text }); }
      done(); toast('The older version is back. The one before it is among the versions too.');
    }), 'main'));
    pick(l[0], list.firstChild);
  }, 'wide');
});

// ---------- taking a note out ----------
function give(blob, name) { const u = URL.createObjectURL(blob); el('a', { href: u, download: name }).click(); setTimeout(() => URL.revokeObjectURL(u), 60000); }
async function copyText(text, say) { try { await navigator.clipboard.writeText(text); toast(say); } catch { const t = el('textarea', { value: text }); document.body.append(t); t.select(); const ok = document.execCommand('copy'); t.remove(); toast(ok ? say : "This browser didn't allow copying"); } }
async function finished(light) { const m = E.render(cur.text || '', host); await E.finish(m, !light); return m; }
async function withPictures(box) { // pictures go into the page itself
  await Promise.all([...box.querySelectorAll('img')].map(async (i) => { if (!i.getAttribute('src') || i.src.startsWith('data:')) return; try { const b = await (await fetch(i.src)).blob(); i.src = await new Promise((ok, no) => { const r = new FileReader(); r.onload = () => ok(r.result); r.onerror = no; r.readAsDataURL(b); }); i.removeAttribute('loading'); } catch { /* it stays out */ } }));
}
const copyFormatted = trying(async () => {
  const m = await finished(true);
  await withPictures(m);
  for (const b of m.querySelectorAll('.box')) b.replaceWith(b.getAttribute('aria-checked') === 'true' ? '☑ ' : '☐ ');
  try { await navigator.clipboard.write([new ClipboardItem({ 'text/html': new Blob([m.innerHTML], { type: 'text/html' }), 'text/plain': new Blob([m.innerText || m.textContent], { type: 'text/plain' }) })]); toast('Copied. Paste it into a mail or a document'); } catch { toast("This browser didn't allow copying"); }
});
async function asPage() {
  const m = await finished(true), title = titleOf(cur.p);
  await withPictures(m);
  for (const a of m.querySelectorAll('a[href="#"]')) a.removeAttribute('href');
  const css = [...document.styleSheets].filter((s) => /notes\.css|katex/.test(s.href || '')).flatMap((s) => [...s.cssRules]).map((r) => r.cssText).filter((r) => /^:root\[data-light\]|\.md\b|\.callout|\.co-head|\.tk-|\.box|\.math|\.diagram|\.scroll|\.katex|\.away|\.footnotes/.test(r)).join('\n').replaceAll(':root[data-light]', ':root');
  const e = (s) => s.replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[c]));
  give(new Blob([`<!doctype html>\n<meta charset="utf-8">\n<meta name="viewport" content="width=device-width">\n<title>${e(title)}</title>\n<style>\n:root { --font: 'Segoe UI', system-ui, sans-serif; --mono: Consolas, monospace; }\n${css}\nbody { max-width: 780px; margin: 32px auto; padding: 0 18px; font: 16px/1.65 var(--font); background: #fff; }\n</style>\n<body class="md">\n${m.innerHTML}\n`], { type: 'text/html' }), `${title}.html`);
}
async function printNote() {
  const m = await finished(true), light = document.documentElement.hasAttribute('data-light');
  $('print').replaceChildren(el('h1', { textContent: titleOf(cur.p), dir: 'auto' }), ...m.childNodes);
  if ($('print').querySelectorAll('h1').length > 1 && $('print').querySelectorAll('h1')[1].textContent.trim() === titleOf(cur.p)) $('print').querySelector('h1').remove();
  await Promise.all([...$('print').querySelectorAll('img')].map((i) => { i.loading = 'eager'; return i.complete ? 0 : new Promise((r) => { i.onload = i.onerror = r; setTimeout(r, 8000); }); }));
  document.documentElement.setAttribute('data-light', '');
  const was = document.title;
  document.title = titleOf(cur.p);
  window.print();
  document.title = was;
  if (!light) document.documentElement.removeAttribute('data-light');
}

// ---------- bringing notes in ----------
$('bring').addEventListener('click', () => bringIn());
function bringIn(first = 'cloud') {
  $('nav').classList.remove('open');
  return dialog('Bring notes in, take them out', (b, done) => {
    const tabs = el('div', { class: 'tabs' }), box = el('div');
    const show = (k) => { for (const t of tabs.children) t.classList.toggle('on', t.dataset.k === k); box.replaceChildren(...PARTS[k]()); };
    const field = (label, props) => { const i = el('input', { type: 'text', autocomplete: 'off', spellcheck: false, ...props }); return [el('label', {}, label, i), i]; };
    const err = () => el('p', { class: 'err', role: 'alert' });
    const PARTS = {
      cloud() {
        const [a, url] = field('Address of your Nextcloud', { placeholder: 'https://cloud.example.com', value: keep.get('cloudUrl', ''), inputMode: 'url' }), [c, user] = field('User name', { value: keep.get('cloudUser', '') }), [d, pass] = field('App password', { type: 'password', autocomplete: 'new-password' }), [f, into] = field('Into which folder (empty: the same folders as in Nextcloud)', {}), bad = err();
        const run = button('Bring them in', async () => {
          run.disabled = true; bad.textContent = '';
          try { const j = await api('POST', '/nextcloud', { url: url.value.trim(), user: user.value.trim(), pass: pass.value.trim(), folder: into.value.trim() }); keep.set('cloudUrl', url.value.trim()); keep.set('cloudUser', user.value.trim()); done(); follow_(j); } catch (e) { bad.textContent = e.message; run.disabled = false; }
        }, 'main');
        return [el('p', { textContent: 'All notes come over with their folders, dates, favourites, pictures and files. Nothing is changed in Nextcloud, and you can do it again later: only what is new comes then.' }),
          el('ol', {}, el('li', { textContent: 'Address: what you type in the browser to open Nextcloud. At home that can be a number and a port, such as http://192.168.1.20:8080 (the server and the port are on Unraid’s Docker page).' }), el('li', { textContent: 'User name: the one you sign in to Nextcloud with.' }), el('li', { textContent: 'App password: in Nextcloud, click your picture at the top right → Personal settings → Security. At the bottom, type a name such as RaidPilot and click "Create new app password". Copy it here. It is used once and not kept.' })),
          a, c, d, f, bad, el('p', {}, run)];
      },
      zip() {
        const file = el('input', { type: 'file', accept: '.zip,application/zip' }), [f, into] = field('Into which folder (empty: at the top)', {}), bad = err();
        const run = button('Bring them in', async () => {
          if (!file.files[0]) { bad.textContent = 'Choose the ZIP file first'; return; }
          run.disabled = true; bad.textContent = 'Sending the file…';
          try { const j = await api('POST', `/import?folder=${enc(into.value.trim())}`, null, file.files[0]); done(); follow_(j); } catch (e) { bad.textContent = e.message; run.disabled = false; }
        }, 'main');
        return [el('p', { textContent: 'A ZIP file with notes as .md or .txt files, with their folders and pictures:' }), el('ul', {}, el('li', { textContent: 'Nextcloud: open Files, click ⋯ beside the folder Notes, then Download.' }), el('li', { textContent: 'Obsidian, Joplin (export as Markdown), Notion (export as Markdown): put the folder into a ZIP file.' }), el('li', { textContent: 'Google Keep: takeout.google.com, tick only Keep, and choose the ZIP file it sends you.' })),
          el('label', {}, 'The file', file), f, bad, el('p', {}, run), el('p', { class: 'dim small', textContent: 'A note that is here already is never replaced: the other one gets a number.' })];
      },
      out: () => [el('p', { textContent: 'All notes, with their folders, pictures and files, as one ZIP file. They are plain Markdown files, which any other program can read.' }), el('p', {}, button('Download all notes', () => { location.href = '../api/notefiles/export'; }, 'main')), el('p', { class: 'dim small', textContent: `The files are also in Shelf, in the folder "${S.folder}": your phone can keep a copy of it with folder sync, and it is part of RaidPilot’s backup.` })],
    };
    if (S.store && S.store.count > S.store.copied) box.before(el('p'));
    for (const [k, t] of [...(S.cloud !== false ? [['cloud', 'From Nextcloud']] : []), ['zip', 'From a ZIP file'], ['out', 'Take them out']]) tabs.append(el('button', { type: 'button', textContent: t, 'data-k': k, on: { click: () => show(k) } }));
    b.append(tabs, box);
    if (S.store && S.store.count > S.store.copied) b.append(el('hr'), el('p', { textContent: `Flowchat keeps ${plural(S.store.count - S.store.copied, 'older note')} of its own, encrypted.` }), button('Copy them here too', trying(async () => { await api('POST', '/copy', {}); done(); toast('They are being copied'); setTimeout(load, 2500); })));
    show(first === 'cloud' && S.cloud === false ? 'zip' : first);
  });
}
let jobBox = null;
function follow_(j) { drawJob(j); }
function drawJob(j) {
  if (!j) return;
  if (!jobBox) {
    dialog('Bringing notes in', (b, done, f, d) => { jobBox = { b, d, f }; f.append(button('Close', () => done(), 'main')); }).then(() => { jobBox = null; load(); });
  }
  const { b } = jobBox, bar = el('progress', { max: Math.max(1, j.total) });
  if (j.total) bar.value = j.done;
  b.replaceChildren(el('p', { textContent: j.running ? `From ${j.what}: ${j.done.toLocaleString()} of ${j.total.toLocaleString()}. You can close this; it goes on.` : `Done. ${plural(j.added, 'note')} brought in${j.same ? `, ${j.same.toLocaleString()} were here already` : ''}${j.files ? `, with ${plural(j.files, 'file')}` : ''}.` }), bar,
    ...(j.failures ? [el('p', { class: 'err', textContent: `${plural(j.failures, 'thing')} didn't come over:` }), el('ul', {}, ...j.failed.map((x) => el('li', { textContent: `${x.title ? x.title + ': ' : ''}${x.why}` })))] : []));
}

// ---------- settings and help ----------
function dress() {
  const light = set.theme === 'light' || (set.theme === 'auto' && matchMedia('(prefers-color-scheme: light)').matches);
  document.documentElement.toggleAttribute('data-light', light);
  document.documentElement.style.setProperty('--size', `${set.size}px`);
  document.documentElement.style.setProperty('--wide', set.wide > 1500 ? '100%' : `${set.wide}px`);
  if (ed) { ed.redraw(); ed.view.contentDOM.spellcheck = set.spell; if (cur && (look === 'read' || look === 'split')) drawReading(); }
}
$('prefs').addEventListener('click', () => { $('nav').classList.remove('open'); dialog('Settings and help', (b) => {
  const change = (k, v) => { set[k] = v; keep.set('set', set); dress(); };
  const choose = (label, k, list) => el('label', {}, label, el('select', { on: { change: (e) => change(k, typeof set[k] === 'number' ? Number(e.target.value) : e.target.value) } }, ...list.map(([v, t]) => el('option', { value: v, textContent: t, selected: String(set[k]) === String(v) }))));
  const type = (label, k) => el('label', {}, label, el('input', { type: 'text', value: set[k], on: { change: (e) => { if (e.target.value.trim()) change(k, e.target.value.trim().replace(/^\/+|\/+$/g, '')); } } }));
  const keys = [['Ctrl P', 'Go to a note, or start one'], ['Ctrl Shift P', 'All commands'], ['Ctrl Shift F', 'Search all notes'], ['Ctrl F', 'Find and replace in this note'], ...['bold', 'italic', 'link', 'code', 'highlight', 'strike', 'h1', 'todo', 'bullet', 'numbered', 'quote', 'clear'].map((k) => [E.keyText(k).replace(/\+/g, ' '), E.COMMANDS[k][0]]), ['Ctrl Enter', 'Tick a to-do'], ['Alt ↑ ↓', 'Move a line'], ['F8', 'Only the text on the screen']];
  b.append(
    choose('Colours', 'theme', [['dark', 'Dark, like RaidPilot'], ['light', 'Light'], ['auto', 'As this device is set']]), choose('Size of the text', 'size', [[14, 'Small'], [16, 'Normal'], [18, 'Large'], [21, 'Very large']]), choose('Width of the text', 'wide', [[640, 'Narrow'], [780, 'Normal'], [980, 'Wide'], [9999, 'All of the window']]),
    el('label', { class: 'check' }, el('input', { type: 'checkbox', checked: set.spell, on: { change: (e) => change('spell', e.target.checked) } }), 'Underline spelling mistakes'), type("Folder for today's notes", 'daily'), type('Folder with your templates', 'templates'),
    el('p', { class: 'dim small', textContent: 'These are kept in this browser, for this device alone.' }),
    el('h3', { textContent: 'While you write' }), el('ul', {}, ...['/ for headings, lists, tables, boxes, pictures, formulas, diagrams and dates', '[[ for a link to another note: when that note gets a new name, the link follows', '# and a word for a tag: tags come together on the left', ': and a word for a small picture, such as :coffee', 'Paste from a web page, Word or a mail: headings, lists and tables stay', 'Drop or paste a picture or a file: it goes into the note'].map((t) => el('li', { textContent: t }))),
    el('h3', { textContent: 'While you search' }), el('ul', {}, ...['"two words" for exactly these', '#tag, folder:work', '-word for notes without it'].map((t) => el('li', { textContent: t }))),
    el('h3', { textContent: 'Keys' }), ...keys.map(([k, t]) => el('div', { class: 'lines' }, el('div', { textContent: t }), ...k.split(' ').map((x) => el('kbd', { textContent: x })))),
    el('h3', { textContent: 'Where the notes are' }), el('p', { textContent: S.on ? `Each note is a Markdown file in the folder "${S.folder}" in Shelf. Older versions are kept beside them, in a hidden folder. The folder can be changed in Flowchat’s settings.` : '' }), el('p', {}, el('a', { href: 'vendor/licences.txt', target: '_blank', textContent: 'Programs inside the editor, and their licences' })));
}); });
function zen(on) { document.body.classList.toggle('zen', on); if (on) toast('F8 or Esc brings the rest back', phone() ? 'Bring it back' : null, () => zen(false)); ed.view.requestMeasure(); }

// ---------- going anywhere with the keyboard ----------
function quick(commands) {
  if (document.querySelector('dialog')) return;
  dialog('', (b, done, f, d) => {
    d.classList.add('quick');
    const i = el('input', { type: 'text', placeholder: commands ? 'A command' : 'Name of a note, or > for commands', dir: 'auto' }), res = el('div', { class: 'res' });
    let list = [], on = 0;
    const cmds = () => [['New note', () => create()], ["Today's note", trying(today)], ['From a template…', fromTemplate], ['New folder…', () => newFolder('')], ['To-dos', () => go({ kind: 'todos' })], ['Favourites', () => go({ kind: 'fav' })], ['Recently deleted', () => go({ kind: 'trash' })], ['Bring notes in, take them out', () => bringIn()], ['Settings and help', () => $('prefs').click()],
      ...(cur && !cur.ro ? [['Older versions…', () => versions(cur.p)], ['Only the text on the screen', () => zen(true)], ['Move to a folder…', () => $('where').click()], ['Print, or save as PDF', trying(printNote)], ...[...$('looks').children].map((x) => [`View: ${x.textContent}`, () => x.click()]), ...Object.entries(E.COMMANDS).map(([k, c]) => [`Insert or format: ${c[0]}`, () => ed.run(k), E.keyText(k)])] : [])];
    const draw = () => {
      const isCmd = commands || i.value.startsWith('>'), w = fold(i.value.replace(/^>/, '').trim()), bits = w.split(/\s+/).filter(Boolean);
      const fits = (s) => { s = fold(s); return bits.every((x) => s.includes(x)); };
      if (isCmd) list = cmds().filter((c) => fits(c[0])).map((c) => ({ t: c[0], k: c[2] || '', go: c[1] })); else {
        const rank = (n) => (fold(n.t) === w ? 0 : fold(n.t).startsWith(w) ? 1 : fold(n.t).includes(w) ? 2 : 3);
        list = all().filter((n) => fits(`${n.f} ${n.t}`)).sort((a, c) => rank(a) - rank(c) || c.m - a.m).slice(0, 40).map((n) => ({ t: n.t, k: n.f, go: () => openNote(n.p) }));
        if (w && !list.some((x) => fold(x.t) === w)) list.push({ t: `Start "${i.value.trim()}"`, k: 'new note', go: () => create({ title: i.value.trim() }) });
      }
      on = 0;
      res.replaceChildren(...list.map((x, n) => el('button', { type: 'button', class: n === on ? 'on' : '', on: { click: () => { done(); x.go(); } } }, el('span', { textContent: x.t, dir: 'auto' }), el('kbd', { textContent: x.k, hidden: !x.k }))));
    };
    i.addEventListener('input', draw);
    i.addEventListener('keydown', (e) => { if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); on = (on + (e.key === 'ArrowDown' ? 1 : -1) + list.length) % Math.max(1, list.length); [...res.children].forEach((x, n) => { x.classList.toggle('on', n === on); if (n === on) x.scrollIntoView({ block: 'nearest' }); }); } else if (e.key === 'Enter') { e.preventDefault(); if (list[on]) { done(); list[on].go(); } } });
    b.replaceWith(i, res); f.remove();
    draw();
    setTimeout(() => i.focus());
  });
}
addEventListener('keydown', (e) => {
  const mod = e.ctrlKey || e.metaKey, k = e.key.toLowerCase();
  if (e.key === 'Escape') { const z = $('zoom'); if (z) { z.remove(); return; } if (document.body.classList.contains('zen') && !document.querySelector('.cm-tooltip, .cm-panel, dialog')) zen(false); return; }
  if (e.key === 'F8') { e.preventDefault(); if (cur) zen(!document.body.classList.contains('zen')); return; }
  if (!mod || !S.on) return;
  if (k === 'p') { e.preventDefault(); quick(e.shiftKey); } else if (k === 's' && !e.shiftKey) { e.preventDefault(); if (cur) save(cur); } else if (k === 'f' && e.shiftKey) { e.preventDefault(); zen(false); app.dataset.pane = 'list'; $('q').focus(); $('q').select(); } else if (k === 'f' && cur && look === 'read' && !document.querySelector('dialog')) { e.preventDefault(); setLook('live'); ed.find(); }
}, true);

// ---------- first use, loading, and changes from elsewhere ----------
function setUp() {
  const box = $('start');
  box.hidden = S.on;
  if (S.on) return;
  const i = el('input', { type: 'text', id: 'startFolder', value: S.folder || 'Notes' }), bad = el('p', { class: 'err' });
  const inside = el('div', {}, el('h2', { textContent: S.missing ? 'Notes are switched off' : 'Your notes, as files of your own' }));
  if (S.missing) inside.append(el('p', { textContent: 'In the container’s settings, "Flowchat: notes as files" (ENABLE_NOTES) is set to false. Set it to true, or leave it empty, to use Notes.' }));
  else if (!S.maySet) inside.append(el('p', { textContent: 'Open Notes inside RaidPilot once to choose the folder for them.' }));
  else {
    const run = button('Start', async () => { run.disabled = true; bad.textContent = ''; try { await api('PUT', '', { on: true, folder: i.value.trim() }); await load(); if (!notes.size) bringIn(); } catch (e) { bad.textContent = e.message; run.disabled = false; } }, 'main');
    inside.append(el('p', { textContent: 'Every note is a plain text file (Markdown) in a folder on your server. You see it in Shelf too, your phone can keep a copy with folder sync, and it is in RaidPilot’s backup.' }), el('label', { textContent: 'Folder for the notes, inside Shelf’s files', htmlFor: 'startFolder' }), i,
      el('p', { class: 'dim small', textContent: S.shares ? 'On Unraid the first part is a share: Notes makes a new share with that name, documents/Notes a folder in the share documents. Notes that are in that folder already are shown.' : 'A new folder is made when there is none. Notes that are in it already are shown.' }), bad, run);
  }
  box.replaceChildren(inside);
}
let loading = null;
function load() { loading = loading || load_().finally(() => { loading = null; }); return loading; }
async function load_() {
  let s;
  try { s = await api('GET', ''); } catch (e) {
    if (e.status === 404) { S = { on: false, missing: true, folders: [] }; setUp(); return; }
    if (e.status !== 401) tell(`${e.message}. Trying again…`);
    setTimeout(load, 5000);
    return;
  }
  offline = false;
  const was = S.on;
  S = s;
  setUp();
  if (!s.on) { notes.clear(); return; }
  rev = s.rev;
  notes.clear();
  for (const n of s.notes) notes.set(n.p, n);
  tell(s.problem ? s.problem : s.readonly ? "Shelf's files are set to read only, so notes can only be read." : s.more ? `Only the first ${notes.size.toLocaleString()} notes are shown.` : '');
  if (s.loading) setTimeout(load, 1500);
  if (view.kind === 'folder' && !S.folders.includes(view.v)) view = { kind: 'all' };
  redraw();
  if (cur) theirs(cur); else if (!was) first();
  if (ed) ed.redraw();
}
function first() {
  sendDrafts();
  let p = '';
  try { p = decodeURIComponent(location.hash.slice(1)); } catch { /* not one of ours */ }
  if (p === 'today') today(); else if (p === 'new') create(); else if (p === 'todos') go({ kind: 'todos' }); else if (p && notes.has(p)) openNote(p); else if (!phone() && notes.has(keep.get('last', ''))) openNote(keep.get('last'));
  api('GET', '/job').then(({ job }) => { if (job && job.running) drawJob(job); }).catch(() => {});
}
// Text from an earlier visit that never arrived, of notes that aren't open.
async function sendDrafts() {
  let keys = [];
  try { keys = Object.keys(localStorage).filter((k) => k.startsWith('notes_unsaved:')); } catch { /* not allowed */ }
  for (const k of keys) {
    const p = k.slice('notes_unsaved:'.length), d = keep.get(draftKey(p));
    if (!d || (cur && cur.p === p)) continue;
    try { await api('PUT', '/note', { p, base: d.base, body: d.body }); keep.del(draftKey(p)); toast(`"${titleOf(p)}" had text that wasn't saved yet: it is now`); } catch { return; }
  }
}
/** The open note may have changed elsewhere. */
async function theirs(c) {
  const n = notes.get(c.p);
  if (c.loading || c.saving || !n || n.v === c.base || c.dirty) return; // what is being typed is merged when it's saved
  try {
    const g = await api('GET', `/note?p=${enc(c.p)}`);
    if (cur !== c || c.dirty || c.saving) return;
    c.base = g.note.v; c.text = g.body || ''; notes.set(g.note.p, g.note);
    if (ed.text() !== c.text) { ed.merge(c.text); if (look === 'read' || look === 'split') drawReading(); stateText(g.note.by ? `Changed on ${g.note.by}` : 'Changed elsewhere'); }
    if (document.activeElement !== $('title')) $('title').value = g.note.t;
    head(); count();
  } catch { /* the next look finds it */ }
}
function listen() {
  const es = new EventSource('../api/events');
  let firstTime = true;
  es.onopen = () => { if (!firstTime) { offline = false; load(); for (const c of [...unsaved]) save(c); sendDrafts(); } firstTime = false; };
  es.addEventListener('notefiles', (m) => {
    const d = JSON.parse(m.data);
    if (d.all) { load(); return; }
    for (const p of d.del || []) notes.delete(p);
    for (const n of d.set || []) { notes.set(n.p, n); for (let f = n.f; f; f = dirOf(f)) if (!S.folders.includes(f)) S.folders.push(f); }
    rev = d.rev;
    const c = cur;
    if (c) {
      const to = (d.moved || []).find((x) => x[0] === c.p);
      if (to && !c.saving) { c.p = to[1]; history.replaceState({ p: c.p }, '', '#' + enc(c.p)); $('title').value = titleOf(c.p); head(); } else if (!to && !c.saving && (d.del || []).includes(c.p) && !c.dirty) { closeNote(); toast('This note was deleted on another device', 'Look there', () => go({ kind: 'trash' })); }
      if (cur) theirs(c);
    }
    redraw();
    if (ed && (d.set || []).some((n) => n.p !== (c && c.p))) ed.redraw();
  });
  es.addEventListener('notefilesSet', () => load());
  es.addEventListener('notesJob', (m) => { const j = JSON.parse(m.data); if (jobBox) drawJob(j); if (!j.running) { if (!jobBox) toast(`${plural(j.added, 'note')} brought in from ${j.what}`); load(); } });
}
// Files changed by other programs (Shelf, the phone's folder sync): asked for while somebody looks.
async function lookAround(now) {
  if (!S.on || document.visibilityState === 'hidden' || Date.now() - used > 15 * 60e3) return;
  try { const r = await api('POST', '/look', { open: cur ? cur.p : undefined, fresh: now || undefined }); if (r.rev !== rev && r.rev > rev + 1) load(); offline = false; } catch { /* said when saving */ }
}
setInterval(() => lookAround(false), 5000);
document.addEventListener('visibilitychange', () => { if (document.visibilityState === 'visible') { used = Date.now(); lookAround(true); } else for (const c of [...unsaved]) save(c); });
for (const t of ['pointerdown', 'keydown', 'focus']) addEventListener(t, () => { used = Date.now(); }, { passive: true });
addEventListener('pagehide', () => { if (cur) keep.set('last', cur.p); else keep.del('last'); });
matchMedia('(prefers-color-scheme: light)').addEventListener('change', dress);

for (const [id, n] of [['newMore', 'down'], ['newFolder', 'plus'], ['navOpen', 'menu'], ['folderMenu', 'dots'], ['sort', 'sort'], ['quickNew', 'plus'], ['back', 'back'], ['star', 'star'], ['sideOpen', 'side'], ['more', 'dots']]) $(id).replaceChildren(icon(n));
for (const i of document.querySelectorAll('[data-ic]')) i.replaceChildren(icon(i.dataset.ic));
dress();
try { E = await import('./vendor/editor.js'); } catch (e) { console.error(e); tell("The editor didn't load. Reload the page; if that doesn't help, update RaidPilot.", [['Reload', () => location.reload()]]); throw e; }
ed = E.createEditor($('editor'), host);
ed.view.scrollDOM.addEventListener('scroll', follow, { passive: true });
$('side').hidden = !keep.get('side', false) || innerWidth < 1100;
makeTools();
dress();
setLook(look, false);
await load();
listen();
document.documentElement.dataset.ready = '1';
