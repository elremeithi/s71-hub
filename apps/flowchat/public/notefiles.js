'use strict';
// Notes as files (see notefiles.js on the server): each note is a Markdown file in a folder inside
// Shelf's files. This part shows them in the same list and the same editor as the encrypted notes;
// app.js asks fileNotes.active() at the few places where the two differ. When the server doesn't
// offer it, or it isn't switched on, active() is false and everything here stays out of the way.
//
// The editor turns the formatted text back into Markdown. For files that is done block by block: a
// block nobody touched is written back exactly as it was in the file, so opening a note never
// changes it, and other editors' ways of writing Markdown stay. A block that can't be shown without
// losing part of it (a link with a title, for one) is shown as it is written instead.
const fileNotes = (() => {
  const LOOK_MS = 4000;             // how often a page showing Notes asks for outside changes
  const AWAY_MS = 15 * 60e3;        // ... until nobody has touched it for this long
  const PAGE = 300;                 // notes drawn at a time
  const DRAFTS = 'flow_unsaved:';   // text that couldn't be saved yet, kept in this browser
  const enc = encodeURIComponent;
  const plural = (n, one) => `${n.toLocaleString()} ${one}${n === 1 ? '' : 's'}`;

  let state = null;        // what the server said last; null when it doesn't offer files
  let store = false;       // the encrypted notes are on screen instead
  let rev = 0;
  let files = new Map();   // path -> {p, t: title, f: folder, m: date, s: size, v: version, snip, bad, by}
  let cur = null;          // the open note: {p, t, v, text, dirty, title, folder, saving, ...}
  const unsaved = new Set(); // notes with something still to save, the open one or not
  let folder = null;       // folder shown in the list: null all, '' the notes in no folder
  let shown = PAGE;
  let found = { q: '', hits: new Set() };
  let lastUse = Date.now();
  const tabId = Math.random().toString(36).slice(2, 10);

  const active = () => !!(state && state.on && !store);

  async function req(method, path, body, raw) {
    const res = await fetch('api/notefiles' + path, {
      method, credentials: 'same-origin',
      headers: body ? { 'Content-Type': 'application/json' } : raw ? { 'Content-Type': 'application/octet-stream' } : undefined,
      body: body ? JSON.stringify(body) : raw,
    });
    let data = {};
    try { data = await res.json(); } catch {}
    if (res.status === 401) { showLogin(); throw Object.assign(new Error('Signed out'), { status: 401 }); }
    if (!res.ok) throw Object.assign(new Error(data.error || `Request failed (${res.status})`), { status: res.status, gone: data.gone });
    return data;
  }

  // ---------- the text ----------
  let blocks = [];     // {nodes, src: as in the file, md: as the editor would write it, sep: what's between it and the next one}
  let owner = new WeakMap(); // element -> its block
  let lead = '', tail = '', drawn = null;
  const RAW_LINE = 5000, RAW_TEXT = 500000; // longer than this is shown as plain text, or typing would crawl

  // The letters of a text without its Markdown, to see whether the editor would lose any.
  const bare = (s) => s.replace(/^\s*(?:>\s*)*\d{1,9}[.)](?=\s)/gm, '').replace(/%[0-9a-f]{2}/gi, '')
    .replace(/<\/?(?:details|summary)>|::: *details|<br\s*\/?>/gi, '').replace(/[\s\\`*_~=#|:+.()[\]<>"-]+/g, '').toLowerCase();
  function toMarkdown(nodes) {
    if (nodes[0].classList && nodes[0].classList.contains('md-raw') && nodes.length === 1) return preText(nodes[0]);
    h2mRaw = h2mExact = true;
    try { return h2mBlocks(nodes).replace(/^\s*\n|\s+$/g, ''); } finally { h2mRaw = h2mExact = false; }
  }
  function rawBlock(src) {
    const pre = el('pre', 'md-raw', src);
    pre.title = 'Shown as it is written in the file';
    return pre;
  }
  function render(md, keepCaret) {
    if (md === drawn && (noteView.firstChild || !md.trim())) return;
    const at = keepCaret ? caretOffset() : -1;
    const before = at < 0 ? '' : visibleText();
    const top = noteView.scrollTop;
    const pool = new Map([...noteView.querySelectorAll('.md-pic img')].map((i) => [i.getAttribute('src'), i]));
    noteView.textContent = '';
    blocks = []; owner = new WeakMap();
    const lines = md.split('\n');
    const add = (nodes, from, to) => {
      const src = lines.slice(from, to).join('\n');
      let own = toMarkdown(nodes);
      const odd = nodes[0].tagName === 'P' && /^( {4}|\t)/m.test(src); // code by its indent, which a paragraph would lose
      if (!nodes[0].classList.contains('md-raw') && (odd || bare(own) !== bare(src))) {
        const pre = rawBlock(src);
        nodes[0].before(pre);
        for (const n of nodes) n.remove();
        nodes = [pre];
      }
      if (nodes[0].classList.contains('md-raw')) own = src;
      const b = { nodes, src, md: own, from, to, n: blocks.length };
      blocks.push(b);
      for (const n of nodes) owner.set(n, b);
    };
    if (md.length > RAW_TEXT || lines.some((l) => l.length > RAW_LINE)) {
      noteView.append(rawBlock(md));
      add([noteView.firstChild], 0, lines.length);
    } else if (md.trim()) {
      renderMarkdown(noteView, md, noop, 0, (from, to, had) => add([...noteView.childNodes].slice(had), from, to));
    }
    const gap = (from, to) => lines.slice(from, to).map((l) => l + '\n').join('');
    lead = blocks.length ? gap(0, blocks[0].from) : '';
    blocks.forEach((b, i) => { b.sep = blocks[i + 1] ? '\n' + gap(b.to, blocks[i + 1].from) : ''; });
    tail = blocks.length ? lines.slice(blocks[blocks.length - 1].to).map((l) => '\n' + l).join('') : '';
    for (const img of noteView.querySelectorAll('.md-pic img')) { // the pictures already here don't load again
      const old = pool.get(img.getAttribute('src'));
      if (old && old.isConnected === false) { img.replaceWith(old); pool.delete(img.getAttribute('src')); }
    }
    directions();
    drawn = md;
    noteView.scrollTop = top;
    if (at >= 0) placeCaret(movedCaret(before, at, visibleText()));
  }
  // Each block goes the way of its own first letter, so Arabic and English notes both read right.
  function directions() {
    for (const c of noteView.children) {
      if (c.tagName === 'PRE') c.dir = c.classList.contains('md-raw') ? 'auto' : 'ltr';
      else if (!c.dir) c.dir = 'auto';
    }
  }
  function visibleText() {
    const r = document.createRange();
    r.selectNodeContents(noteView);
    return r.toString();
  }
  // Where the caret belongs after the text around it changed from another place.
  function movedCaret(a, at, b) {
    if (a === b) return at;
    for (const n of [40, 12]) {
      const around = a.slice(Math.max(0, at - n), at + n), off = Math.min(n, at);
      let best = -1;
      if (around.length > n / 2) for (let i = b.indexOf(around); i >= 0; i = b.indexOf(around, i + 1)) if (best < 0 || Math.abs(i + off - at) < Math.abs(best - at)) best = i + off;
      if (best >= 0) return best;
    }
    let s = 0, e = 0;
    while (s < a.length && s < b.length && a[s] === b[s]) s++;
    while (e < a.length - s && e < b.length - s && a[a.length - 1 - e] === b[b.length - 1 - e]) e++;
    return at <= s ? at : at >= a.length - e ? b.length - (a.length - at) : Math.min(s, b.length);
  }
  // The Markdown of what the editor shows now.
  function read() {
    const kids = [...noteView.childNodes], pieces = [];
    let loose = [];
    const typed = () => {
      const text = loose.length ? toMarkdown(loose) : '';
      if (text.trim()) pieces.push({ text });
      loose = [];
    };
    for (let i = 0; i < kids.length; i++) {
      const b = owner.get(kids[i]);
      if (!b || !b.nodes.every((n, k) => kids[i + k] === n)) { loose.push(kids[i]); continue; }
      typed();
      const text = blockText(b);
      if (text.trim()) pieces.push({ text, b });
      i += b.nodes.length - 1;
    }
    typed();
    if (!pieces.length) return (drawn || '').trim() ? '' : drawn || '';
    let out = pieces[0].b && pieces[0].b.n === 0 ? lead : '';
    pieces.forEach((p, i) => {
      const next = pieces[i + 1];
      out += p.text + (!next ? '' : p.b && next.b && next.b.n === p.b.n + 1 ? p.b.sep : '\n\n');
    });
    return out + tail;
  }
  // A line with the blank lines after it, so lists with and without them between the items line up.
  function entries(s) {
    const out = [];
    for (const l of s.split('\n')) if (!l.trim() && out.length) out[out.length - 1] += '\n' + l; else out.push(l);
    return out;
  }
  // A block as it is in the file, with only the lines that were changed written anew.
  function blockText(b) {
    let now = toMarkdown(b.nodes), was = b.md;
    if (now === was) return b.src;
    if (b.nodes[0].classList.contains('md-raw')) return now;
    const same = (s) => {
      // Lines this file breaks without a backslash go on that way, and so do its list markers.
      if (/\n/.test(b.src) && !/(\\| {2})\n/.test(b.src) && !b.nodes.some((n) => n.tagName === 'PRE' || n.querySelector('pre'))) s = s.replace(/\\\n/g, '\n');
      const mark = b.nodes[0].tagName === 'UL' && !/^\s*- /m.test(b.src) && (/^\s*([*+]) /m.exec(b.src) || [])[1];
      return mark ? s.replace(/^(\s*)- /gm, `$1${mark} `) : s;
    };
    now = same(now); was = same(was);
    const a = entries(b.src), o = entries(was), c = entries(now);
    if (a.length !== o.length || a.some((l, i) => bare(l) !== bare(o[i]))) return now;
    let s = 0, e = 0;
    while (s < o.length && s < c.length && o[s] === c[s]) { c[s] = a[s]; s++; }
    while (e < o.length - s && e < c.length - s && o[o.length - 1 - e] === c[c.length - 1 - e]) { c[c.length - 1 - e] = a[a.length - 1 - e]; e++; }
    return c.join('\n');
  }

  // ---------- pictures ----------
  // Like the one in MD_INLINE, and also with brackets in the name, as Nextcloud writes them: image%20\(1\).png
  const TARGET = String.raw`(<[^>\n]*>|(?:\\.|[^\s()\\]|\([^\s()]*\))+)(?:\s+"[^"\n]*")?\)`;
  const PATTERNS = {
    img: new RegExp(String.raw`!\[((?:\\.|[^\]\\\n])*)\]\(` + TARGET),
    link: new RegExp(String.raw`(?<!!)\[((?:\\.|[^\]\\\n])+)\]\(` + TARGET),
  };
  const address = (target) => target.replace(/^<|>$/g, '').replace(/\\([()])/g, '$1');
  function picture(md, alt, target) {
    const url = target.replace(/^<|>$/g, '');
    alt = alt.replace(/\\(.)/g, '$1');
    const name = alt || url.split(/[\\/]/).pop();
    // Pictures from other sites aren't loaded (that would tell them you read the note).
    if (!cur || (/^[a-z][a-z0-9+.-]*:/i.test(url) && !url.startsWith('text:'))) return mdAtom('md-file', `🖼 ${name}`, md);
    const s = mdAtom('md-pic', '', md);
    const img = el('img');
    img.alt = name;
    img.loading = 'lazy';
    img.src = `api/notefiles/picture?p=${enc(cur.p)}&src=${enc(target)}`;
    s.append(img);
    return s;
  }
  // Pictures dropped, pasted or picked: into the folder Nextcloud keeps them in, then into the text.
  async function addPictures(list, range) {
    const c = cur;
    if (!c || c.ro) return;
    for (const file of list) {
      if (file.size > 25 * 1024 * 1024) { noteState(`"${file.name}" is too large: 25 MB at most`, true); continue; }
      noteState('Adding the picture…');
      try {
        const { name, src } = await req('POST', `/picture?p=${enc(c.p)}&name=${enc(file.name === 'image.png' ? '' : file.name)}`, null, file);
        if (c !== cur) return;
        const box = el('p');
        mdInline(box, `![${name.replace(/([\\[\]])/g, '\\$1')}](${src})`);
        insertAtCaret(box.querySelector('.md-atom'), range);
        range = null;
        changed();
      } catch (e) { if (c === cur) noteState(`Not added: ${e.message}`, true); }
    }
  }
  function insertAtCaret(node, range) {
    const sel = getSelection();
    if (!range && sel.rangeCount && noteView.contains(sel.anchorNode)) range = sel.getRangeAt(0);
    const inside = range && range.startContainer !== noteView && !(range.startContainer.nodeType === 1 ? range.startContainer : range.startContainer.parentElement).closest('pre, [contenteditable="false"]');
    if (inside) { range.deleteContents(); range.insertNode(node); } else {
      const p = el('p');
      p.append(node);
      noteView.append(p);
      directions();
    }
    const r = document.createRange();
    r.setStartAfter(node);
    r.collapse(true);
    sel.removeAllRanges();
    sel.addRange(r);
    node.scrollIntoView({ block: 'nearest' });
  }

  // ---------- the open note ----------
  const hashOf = (p) => '#file:' + enc(p);
  function pathIn(hash) {
    if (!state || !state.on || !hash.startsWith('file:')) return null;
    try { return decodeURIComponent(hash.slice(5)); } catch { return null; }
  }
  // Called by route() for the Notes tab. True when it's a file, or the list of them.
  function route(hash, encrypted) {
    if (!state || !state.on) return false;
    const p = pathIn(hash);
    const was = store;
    if (p !== null) store = false; else if (encrypted) store = true;
    if (was !== store) { if (store) leave(); else closeEncrypted(); }
    dress();
    if (store) return false;
    used();
    if (p === null) leave(); else open(p);
    return true;
  }
  function closeEncrypted() { store = true; closeNote(); store = false; } // in the encrypted notes' own way
  function showEditor(on) {
    $('noteEditor').hidden = !on;
    $('notePlaceholder').hidden = on;
    $('notesView').classList.toggle('editing', on);
  }
  function leave() {
    const c = cur;
    if (c) {
      // A note nobody gave a title is named after its first line, as Nextcloud Notes does.
      const line = c.touched && c.title === undefined && /^New note( \(\d+\))?$/.test(c.t) && mdPlain((c.text || '').split('\n').find((l) => mdPlain(l).trim()) || '').trim();
      if (line) { c.title = line.slice(0, 60).trim(); unsaved.add(c); }
      cur = null;
      save(c, true);
    }
    bar();
    drawn = null;
    noteView.contentEditable = 'true';
    noteTitle.readOnly = false;
    showEditor(false);
    list();
  }
  async function open(p) {
    showEditor(true);
    if (cur && cur.p === p) { list(); return; }
    if (cur) leave();
    const n = files.get(p);
    const c = cur = [...unsaved].find((x) => x.p === p) || { p, t: n ? n.t : titleFrom(p), v: '', text: '', loading: true };
    showEditor(true);
    noteView.contentEditable = 'false';
    noteTitle.readOnly = true;
    noteView.textContent = '';
    drawn = null; blocks = []; lead = tail = '';
    noteBody.value = '';
    noteTitle.value = c.title ?? c.t;
    $('noteWarn').hidden = true;
    where(c);
    list();
    if (!c.loading) { fill(c, c.text); noteState('Not saved yet…', true); save(c, true); return; }
    noteState('Loading…');
    try {
      const got = await req('GET', `/note?p=${enc(p)}`);
      if (cur !== c) return;
      take(c, got);
      if (fresh === c.p) { fresh = null; noteTitle.focus(); noteTitle.select(); }
      else if (!matchMedia('(pointer: coarse)').matches) focusNote();
    } catch (e) {
      if (cur !== c) return;
      if (e.gone || e.status === 404) {
        files.delete(p);
        cur = null;
        location.replace('#notes');
        say(e.message);
      } else { noteState(`Not loaded: ${e.message}. Retrying…`, true); setTimeout(() => { if (cur === c) { cur = null; open(p); } }, 4000); }
    }
  }
  let fresh = null; // the path of a note just made: its title is ready to be typed
  // What the server has of a note, onto the screen.
  function take(c, { note, body }) {
    c.loading = false;
    if (note.p !== c.p) rename(c, note.p);
    files.set(note.p, note);
    c.t = note.t; c.v = note.v; c.bad = note.bad;
    c.ro = !!note.bad || state.readonly;
    if (c !== cur) return;
    if (document.activeElement !== noteTitle || c.title === undefined) noteTitle.value = c.title ?? c.t;
    where(c);
    if (note.bad) {
      noteTitle.readOnly = true;
      noteState('');
      bar(note.bad === 'big' ? 'This file is too big to open here (2 MB at most). It stays as it is.'
        : "This file isn't UTF-8 text, so it can't be shown or changed here. It stays as it is. Another editor can save it as UTF-8.");
      return;
    }
    fill(c, body);
    noteState(`Saved ${fmtWhen(note.m)}${note.by ? ' · ' + note.by : ''}`);
    if (state.readonly) { noteTitle.readOnly = true; bar("Shelf's files are set to read only (SHELF_READONLY), so notes can't be changed here."); }
  }
  function fill(c, text) {
    c.text = noteBody.value = text;
    noteView.contentEditable = c.ro ? 'false' : 'true';
    noteView.dir = 'auto';
    noteTitle.dir = 'auto';
    noteTitle.readOnly = !!c.ro;
    render(text, document.activeElement === noteView);
    $('noteWarn').hidden = !noteView.querySelector(':scope > .md-raw');
  }
  const titleFrom = (p) => p.slice(p.lastIndexOf('/') + 1).replace(/\.(md|markdown|txt|note)$/i, '');
  function rename(c, to) {
    c.p = to;
    if (c === cur && pathIn(location.hash.slice(1)) !== null) history.replaceState(null, '', hashOf(to));
  }
  function where(c) {
    const f = c.p.includes('/') ? c.p.slice(0, c.p.lastIndexOf('/')) : '';
    $('noteFolder').replaceChildren(...(f ? ['In: ', el('bdi', null, f)] : ['No folder'])); // bdi: an Arabic name doesn't turn the line around
  }
  // A line above the note with something to know, and buttons: [['Label', () => {}], ...]
  function bar(text, buttons = []) {
    const b = $('fileBar');
    b.hidden = !text;
    b.textContent = '';
    if (!text) return;
    b.append(el('span', null, text));
    const row = el('span', 'conflict-actions');
    for (const [label, fn] of buttons) {
      const x = el('button', 'ghost', label);
      x.type = 'button';
      x.addEventListener('click', fn);
      row.append(x);
    }
    if (buttons.length) b.append(row);
  }
  function say(text) { // for when there is no note on screen to say it in
    setStatus(text, 'down');
    setTimeout(() => setStatus(`Synced · ${me ? me.device : ''}`, 'live'), 6000);
  }
  function keptBoth(copy) {
    bar(`This note was changed in two places at once. Both versions are kept: the other one is "${titleFrom(copy)}", in the same folder.`,
      [['Open it', () => { location.hash = hashOf(copy); }], ['OK', () => bar()]]);
  }

  // ---------- saving ----------
  let saveSoon = null, titleSoon = null;
  function changed() { // the text or the title was changed by hand
    const c = cur;
    if (!c || c.ro || c.loading) return;
    used();
    directions();
    const md = read();
    if (md !== c.text) { c.text = noteBody.value = md; c.dirty = c.touched = true; }
    if (noteTitle.value !== (c.title ?? c.t)) {
      c.title = noteTitle.value;
      // Every new title renames the file, so not at every letter.
      clearTimeout(titleSoon);
      titleSoon = setTimeout(() => save(c, true), 4000);
    }
    if (!c.dirty && c.title === undefined) return;
    unsaved.add(c);
    noteState('Editing…');
    clearTimeout(saveSoon);
    if (c.dirty) saveSoon = setTimeout(() => save(c), 700);
  }
  // Sends what a note still has to save: its text, and with titleToo also a new title or folder.
  async function save(c, titleToo) {
    if (titleToo) c.titleDue = true;
    if (c.title !== undefined && !c.title.trim() && (c !== cur || document.activeElement !== noteTitle)) { // a file has to have a name
      c.title = undefined;
      if (c === cur) noteTitle.value = c.t;
    }
    if (c.saving || !unsaved.has(c)) return;
    clearTimeout(c.again);
    c.saving = true;
    let sent;
    try {
      for (;;) {
        const title = c.titleDue && c.title !== undefined ? c.title.trim() : undefined;
        sent = { p: c.p, ...(c.dirty ? { base: c.v, body: c.text } : {}), ...(title ? { title } : {}), ...(c.folder !== undefined ? { folder: c.folder } : {}) };
        c.titleDue = false;
        const text = c.text, typed = c.title;
        if (sent.body === undefined && sent.title === undefined && sent.folder === undefined) break;
        c.dirty = false;
        if (c === cur) noteState('Saving…');
        const out = await req('PUT', '/note', sent);
        if (sent.title !== undefined && c.title === typed) c.title = undefined;
        if (sent.folder !== undefined && c.folder === sent.folder) c.folder = undefined;
        const from = c.p;
        rename(c, out.note.p);
        if (from !== c.p) files.delete(from);
        c.t = out.note.t;
        c.lost = false;
        if (rev <= out.rev || !files.has(c.p)) files.set(c.p, out.note); // else something newer is known already
        if (sent.body !== undefined) {
          // Merged with a change from outside. If more was typed meanwhile, that goes on from what
          // was sent, and the next save merges again; otherwise the merged text comes on screen.
          if (out.body !== undefined && c.text !== text) c.v = out.sent;
          else { c.v = out.note.v; if (out.body !== undefined) { if (c === cur) await quiet(c); if (c.text === text) fillIf(c, out.body); else c.v = out.sent; } }
        }
        if (c === cur) {
          if (c.title === undefined && noteTitle.value.trim() !== c.t && (document.activeElement !== noteTitle || typed !== undefined)) noteTitle.value = c.t;
          where(c);
        }
        if (out.copy) { if (c === cur) keptBoth(out.copy); else say(`Changed in two places: the other version is "${titleFrom(out.copy)}"`); }
        if (out.again && c === cur) bar('This note had been deleted or moved outside Flowchat. It is saved here again.', [['OK', () => bar()]]);
        if (out.pictures && c === cur) bar(`${plural(out.pictures, 'picture')} couldn't be moved along with the note, and may not show any more.`, [['OK', () => bar()]]);
        if (!c.dirty && !(c.titleDue && c.title !== undefined)) break;
      }
      if (!c.dirty && c.title === undefined && c.folder === undefined) { unsaved.delete(c); c.tries = 0; keepDrafts(); }
      if (c === cur && !c.dirty) { const n = files.get(c.p); noteState(`Saved ${fmtWhen(n ? n.m : Date.now())}`); }
      list();
    } catch (e) {
      if (sent.body !== undefined) c.dirty = true;
      c.titleDue = true;
      const slow = e.status >= 400 && e.status < 500 && e.status !== 408; // the server doesn't want it: asking again soon won't help
      if (e.status === 401) return; // signed out: reset() kept the text
      if (slow) c.folder = undefined;
      if (slow && sent.body === undefined) { // only a new title or folder
        c.title = undefined;
        if (!c.dirty) unsaved.delete(c);
        if (c === cur) { noteTitle.value = c.t; if (e.gone) lost(); else noteState(e.message, true); } else say(e.message);
      } else {
        if (c === cur) noteState(`Not saved: ${e.message}${slow ? '' : '. Retrying…'}`, true); else say(`"${c.t}" isn't saved: ${e.message}`);
        c.again = setTimeout(() => save(c, true), slow ? 30000 : 5000);
        keepDrafts();
      }
    } finally { c.saving = false; }
    if (c === cur) check();
  }
  const quiet = async (c) => { while (composing && c === cur) await new Promise((r) => setTimeout(r, 200)); }; // not in the middle of a word on a phone's keyboard
  function fillIf(c, text) { if (c === cur) fill(c, text); else c.text = text; }
  function flush() { if (cur) save(cur, true); for (const c of unsaved) save(c, true); }
  // Text that isn't on the server yet stays in this browser, so closing the page doesn't lose it.
  function keepDrafts() {
    const list = [...unsaved].filter((c) => c.dirty || c.saving).map((c) => ({ p: c.p, v: c.v, text: c.text }));
    try { if (list.length) localStorage.setItem(DRAFTS + tabId, JSON.stringify(list)); else localStorage.removeItem(DRAFTS + tabId); } catch {}
  }
  function takeDrafts() {
    let keys = [];
    try { keys = Object.keys(localStorage).filter((k) => k.startsWith(DRAFTS)); } catch {}
    for (const k of keys) {
      try {
        for (const d of JSON.parse(localStorage.getItem(k))) unsaved.add({ p: d.p, t: titleFrom(d.p), v: d.v, text: d.text, dirty: true });
        localStorage.removeItem(k);
      } catch {}
    }
    keepDrafts();
    for (const c of unsaved) save(c);
  }

  // ---------- changes from other devices and programs ----------
  // Whether the open note is still what the server has.
  let checking = false;
  async function check() {
    const c = cur;
    if (!c || c.loading || c.saving || c.dirty || checking) return;
    const n = files.get(c.p);
    if (state.problem || state.loading || c.bad || c.lost || (n && (!n.v || n.v === c.v))) return;
    checking = true;
    try {
      const got = await req('GET', `/note?p=${enc(c.p)}`);
      await quiet(c);
      if (c === cur && !c.dirty && !c.saving) { take(c, got); list(); }
    } catch (e) { if (e.gone && c === cur && !c.dirty) lost(); } finally { checking = false; }
  }
  function lost() {
    cur.lost = true;
    noteState('No longer in the folder', true);
    bar('This note was deleted or moved outside Flowchat. Its text is still here.', [
      ['Save it again', () => { if (cur) { cur.dirty = true; unsaved.add(cur); bar(); save(cur); } }],
      ['Close', () => { if (cur) { unsaved.delete(cur); cur.title = undefined; cur.touched = false; } location.hash = '#notes'; }],
    ]);
  }
  function event(d) {
    if (!state || !state.on) return;
    if (d.both && cur && cur.p === d.both.p) keptBoth(d.both.copy);
    if (d.rev <= rev) return; // already in the list that was loaded
    if (d.all || d.rev !== rev + 1) { load().catch(() => {}); if (d.all) return; }
    rev = d.rev;
    for (const [from, to] of d.moved || []) {
      for (const c of new Set([...unsaved, ...(cur ? [cur] : [])])) if (c.p === from) { rename(c, to); c.t = titleFrom(to); if (c === cur) { where(c); if (c.title === undefined) noteTitle.value = c.t; } }
    }
    for (const p of d.del || []) files.delete(p);
    for (const n of d.set || []) files.set(n.p, n);
    if (active()) list();
    check();
  }
  async function load() {
    let s;
    try { s = await req('GET', ''); } catch (e) { if (e.status === 404) { state = null; return; } throw e; }
    const was = active();
    if (s.on && !was && !store) flushNote(); // an encrypted note being typed in
    state = s;
    rev = s.rev;
    files = new Map((s.notes || []).map((n) => [n.p, n]));
    if (!s.on) { store = false; if (cur) { cur = null; bar(); } }
    dress();
    dialog();
    if (me && was !== active() && tab === 'notes') { openId = null; showEditor(false); if (location.hash !== '#notes') location.replace('#notes'); else route(); }
    if (active()) {
      list();
      check();
    }
  }
  const used = () => { lastUse = Date.now(); };
  let looking = false, missed = false;
  async function look(again) {
    if (!active() || !me || looking) return;
    // Not while nobody sees it, which in the hub is also when another app is in front.
    if (!$('notesView').getClientRects().length || document.visibilityState !== 'visible' || Date.now() - lastUse > AWAY_MS) { missed = true; return; }
    looking = true;
    again = again || missed;
    missed = false;
    try {
      const r = await req('POST', '/look', { open: cur ? cur.p : undefined, fresh: again || undefined });
      if (r.rev !== rev) setTimeout(() => { if (r.rev > rev) load().catch(() => {}); }, 1500); // an event may still be on its way
    } catch {} finally { looking = false; }
  }

  // ---------- the list ----------
  let searchSoon = null;
  function list() {
    if (!active()) return;
    const q = $('noteSearch').value.trim().toLowerCase();
    if (q !== found.q) {
      found = { q, hits: found.q && q.startsWith(found.q) ? found.hits : new Set() };
      shown = PAGE;
      clearTimeout(searchSoon);
      if (q) searchSoon = setTimeout(async () => {
        try { const r = await req('GET', `/search?q=${enc(q)}`); if (found.q === q) { found.hits = new Set(r.hits); list(); } } catch {}
      }, 250);
    }
    const all = [...files.values()].sort((a, b) => b.m - a.m || (a.p < b.p ? -1 : 1));
    const inFolder = (n) => folder === null || (folder === '' ? !n.f : n.f === folder || n.f.startsWith(folder + '/'));
    const some = all.filter((n) => inFolder(n) && (!q || (n.t + '\n' + n.f + '\n' + (n.snip || '')).toLowerCase().includes(q) || found.hits.has(n.p)));
    const ul = $('noteList');
    ul.textContent = '';
    for (const n of some.slice(0, shown)) {
      const li = el('li'), a = el('a', 'note-item');
      a.href = hashOf(n.p);
      if (cur && n.p === cur.p) a.setAttribute('aria-current', 'true');
      const title = el('strong', null, cur && n.p === cur.p && cur.title ? cur.title : n.t);
      const lines = (n.snip || '').split('\n').map((l) => mdPlain(l).trim()).filter(Boolean);
      const snip = n.bad === 'big' ? 'Too big to open here' : n.bad ? "Not UTF-8 text" : (lines[0] === n.t ? lines[1] : lines[0]) || '';
      a.append(title);
      if (snip) a.append(el('span', 'snip', snip.slice(0, 120)));
      for (const x of a.children) x.dir = 'auto';
      const when = el('span', 'when');
      if (n.f) { const f = el('span', 'where', n.f); f.dir = 'auto'; when.append(f, ' · '); }
      when.append(fmtWhen(n.m) + (n.by ? ` · ${n.by}` : ''));
      a.append(when);
      li.append(a);
      ul.append(li);
    }
    if (some.length > shown) {
      const more = el('button', 'ghost', `Show more (${plural(some.length - shown, 'note')})`);
      more.type = 'button';
      more.addEventListener('click', () => { shown += PAGE; list(); });
      const li = el('li', 'note-more');
      li.append(more);
      ul.append(li);
    }
    $('notesEmpty').hidden = true;
    $('filesEmpty').hidden = files.size > 0 || !!state.problem || state.loading;
    $('notesNoMatch').hidden = !files.size || some.length > 0;
    picker(all);
  }
  // The folders, as a list to choose from. The encrypted notes are the last entry while there are any.
  function picker(all) {
    const count = new Map();
    let none = 0;
    for (const n of all) { if (!n.f) none++; for (let f = n.f; f; f = f.includes('/') ? f.slice(0, f.lastIndexOf('/')) : '') count.set(f, (count.get(f) || 0) + 1); }
    const folders = [...new Set([...(state.folders || []), ...count.keys()])].filter((f) => count.get(f)).sort((a, b) => a.localeCompare(b, undefined, { sensitivity: 'base', numeric: true }));
    if (folder && !count.get(folder)) folder = null;
    const options = [['all', `All notes (${all.length})`]];
    if (folders.length) options.push(['none', `No folder (${none})`], ...folders.map((f) => ['f:' + f, `${f} (${count.get(f)})`]));
    if (notes.length) options.push(['store', `Encrypted notes (${notes.length})`]);
    const sel = $('notesFolder'), key = JSON.stringify(options);
    if (sel.dataset.key !== key) {
      sel.dataset.key = key;
      sel.textContent = '';
      for (const [value, label] of options) sel.append(new Option(label, value));
    }
    sel.value = store ? 'store' : folder === null ? 'all' : folder === '' ? 'none' : 'f:' + folder;
    $('folderNames').textContent = '';
    for (const f of folders) $('folderNames').append(new Option(f));
  }
  // Shows and hides what belongs to files only.
  function dress() {
    const on = !!(state && state.on), here = on && !store;
    $('notesFiles').hidden = !on;
    $('filesOffer').hidden = !state;
    $('noteFolder').hidden = $('notePicture').hidden = !here;
    if (!here) { $('fileBar').hidden = $('noteWarn').hidden = $('filesEmpty').hidden = true; }
    if (!here) { noteView.removeAttribute('dir'); noteTitle.removeAttribute('dir'); noteTitle.readOnly = false; noteView.contentEditable = 'true'; }
    if (!on) return;
    picker([...files.values()]);
    const left = state.store.count - state.store.copied;
    const note = $('filesNote');
    note.textContent = '';
    const say = (text, label) => {
      note.append(el('span', null, text + ' '));
      const b = el('button', 'link-btn', label);
      b.type = 'button';
      b.addEventListener('click', showDialog);
      note.append(b);
    };
    if (state.problem) say(state.problem + '.', 'Settings');
    else if (state.loading) note.append('Looking through the folder…');
    else if (state.more) say('There are more notes here than can be shown (10,000). Move some out of the folder.', 'Settings');
    else if (left > 0) say(`${plural(left, 'encrypted note')} ${left === 1 ? "isn't a file" : "aren't files"} yet.`, 'Copy to files');
    note.hidden = !note.firstChild;
  }

  async function create() {
    noteState('');
    try {
      const { note } = await req('POST', '/note', { title: 'New note', folder: folder || '', body: '' });
      files.set(note.p, note);
      fresh = note.p;
      $('noteSearch').value = '';
      location.hash = hashOf(note.p);
    } catch (e) { say(e.message); }
  }
  function remove() {
    const c = cur;
    if (!c) return;
    const days = state.trashDays;
    confirmAction(`Delete the note "${c.t}"? The file goes to the trash in Shelf and is deleted for good after ${plural(days, 'day')}. Its pictures stay in the folder.`, async () => {
      clearTimeout(saveSoon); clearTimeout(titleSoon); clearTimeout(c.again);
      try {
        // What was typed last goes to the trash with it.
        if (c.dirty) await save(c);
        while (c.saving) await new Promise((r) => setTimeout(r, 50));
        const r = await req('DELETE', `/note?p=${enc(c.p)}`);
        unsaved.delete(c); keepDrafts();
        c.touched = false; c.title = undefined;
        files.delete(c.p);
        if (cur === c) location.hash = '#notes';
        if (r.trash === 'folder') say(`Moved to .notes-trash in "${state.folder}": Shelf's trash can't be used there`);
      } catch (e) { noteState(`Not deleted: ${e.message}`, true); }
    });
  }

  // ---------- the settings ----------
  const dlg = () => $('filesDlg');
  function showDialog() {
    if ($('devicesDlg').open) $('devicesDlg').close();
    $('filesError').hidden = true;
    $('filesFolder').value = state.folder;
    dialog();
    dlg().showModal();
    load().catch(() => {});
  }
  function dialog() {
    if (!state) return;
    const s = state.store, job = s.job;
    $('filesSwitch').textContent = state.on ? 'Use this folder' : 'Switch on';
    $('filesStop').hidden = !state.on;
    $('filesShares').hidden = !state.shares;
    $('filesInHub').hidden = state.maySet;
    for (const id of ['filesSwitch', 'filesStop', 'filesFolder', 'filesCopy', 'filesClear']) $(id).disabled = !state.maySet;
    const running = !!(job && job.running);
    $('filesStore').hidden = !state.on || (!s.count && !job);
    $('filesCount').textContent = running ? `Copying: ${job.done.toLocaleString()} of ${job.total.toLocaleString()}…`
      : !s.count ? 'No encrypted notes are left.'
        : s.copied === s.count ? `${s.count === 1 ? 'Your encrypted note is' : `All ${s.count.toLocaleString()} encrypted notes are`} in the folder too.`
          : `${plural(s.count, 'encrypted note')}, ${s.copied ? `${s.copied.toLocaleString()} of them` : 'none of them'} copied to files.`;
    $('filesCopy').hidden = running || s.copied === s.count;
    $('filesClear').hidden = running || !s.copied;
    const bad = $('filesFailed');
    bad.textContent = '';
    for (const f of (job && !running && job.failed) || []) bad.append(el('li', null, f.title ? `"${f.title}" wasn't copied: ${f.why}` : `Copying stopped: ${f.why}`));
  }
  async function doing(button, fn) {
    const err = $('filesError');
    err.hidden = true;
    button.disabled = true;
    try { await fn(); } catch (e) { err.textContent = e.message; err.hidden = false; }
    button.disabled = !state || !state.maySet;
  }

  // ---------- wiring ----------
  let composing = false;
  function init() {
    addEventListener('beforeunload', (e) => { if (unsaved.size) { flush(); keepDrafts(); e.preventDefault(); } });
    addEventListener('visibilitychange', () => {
      if (document.visibilityState === 'hidden') { if (unsaved.size) keepDrafts(); } else { used(); look(true); }
    });
    addEventListener('focus', () => { used(); look(true); });
    for (const t of ['pointerdown', 'keydown']) addEventListener(t, () => { const was = lastUse; used(); if (lastUse - was > AWAY_MS) look(true); }, { passive: true });
    setInterval(look, LOOK_MS);
    noteView.addEventListener('compositionstart', () => { composing = true; });
    noteView.addEventListener('compositionend', () => { composing = false; });
    noteView.addEventListener('blur', () => { composing = false; });
    noteTitle.addEventListener('blur', () => { if (active() && cur && cur.title !== undefined) save(cur, true); });
    // A picture that can't be shown: its name instead. Errors don't bubble, but can be caught on the way down.
    noteView.addEventListener('error', (e) => {
      const s = e.target.tagName === 'IMG' && e.target.closest('.md-pic');
      if (s) { s.className = 'md-atom md-file'; s.textContent = `🖼 ${e.target.alt}`; }
    }, true);
    noteView.addEventListener('dblclick', (e) => { const s = e.target.closest?.('.md-pic'); if (s && s.firstChild) window.open(s.firstChild.src, '_blank', 'noopener,noreferrer'); });
    // Before app.js: a pasted picture has no text, and a dropped one belongs where it was dropped.
    const pics = (dt) => [...((dt && dt.files) || [])].filter((f) => /^image\//.test(f.type));
    noteView.addEventListener('paste', (e) => {
      if (!active() || !pics(e.clipboardData).length || e.clipboardData.getData('text/plain')) return;
      e.preventDefault(); e.stopImmediatePropagation();
      addPictures(pics(e.clipboardData));
    }, true);
    noteView.addEventListener('drop', (e) => {
      if (!active() || !e.dataTransfer.files.length) return;
      e.preventDefault();
      const list = pics(e.dataTransfer);
      if (!list.length) { noteState('Only pictures can be added to a note', true); return; }
      addPictures(list, document.caretRangeFromPoint ? document.caretRangeFromPoint(e.clientX, e.clientY) : null);
    });
    let where = -1; // the caret, which the file picker takes away
    $('notePicture').addEventListener('pointerdown', () => { where = caretOffset(); });
    $('notePicture').addEventListener('click', () => $('pictureFile').click());
    $('pictureFile').addEventListener('change', (e) => { const list = [...e.target.files]; e.target.value = ''; if (where >= 0) placeCaret(where); where = -1; addPictures(list); });

    $('notesFolder').addEventListener('change', (e) => {
      const v = e.target.value;
      if (v === 'store') { flush(); leave(); store = true; dress(); if (location.hash !== '#notes') location.hash = '#notes'; renderNoteList(); return; }
      if (store) { closeEncrypted(); dress(); if (location.hash !== '#notes') location.hash = '#notes'; load().catch(() => {}); }
      folder = v === 'all' ? null : v === 'none' ? '' : v.slice(2);
      shown = PAGE;
      list();
    });
    $('noteFolder').addEventListener('click', () => {
      if (!cur || cur.ro || cur.loading) return;
      $('folderName').value = cur.p.includes('/') ? cur.p.slice(0, cur.p.lastIndexOf('/')) : '';
      $('folderDlg').showModal();
      $('folderName').select();
    });
    $('folderDlg').addEventListener('close', () => {
      if ($('folderDlg').returnValue !== 'move' || !cur) return;
      const now = cur.p.includes('/') ? cur.p.slice(0, cur.p.lastIndexOf('/')) : '';
      const to = $('folderName').value.trim();
      if (to === now) return;
      cur.folder = to;
      unsaved.add(cur);
      save(cur, true);
    });
    $('filesOfferBtn').addEventListener('click', showDialog);
    $('filesSettings').addEventListener('click', showDialog);
    $('filesSwitch').addEventListener('click', (e) => doing(e.target, async () => {
      flush();
      const first = !state.on;
      await req('PUT', '', { on: true, folder: $('filesFolder').value });
      store = false;
      await load();
      if (tab !== 'notes') location.hash = '#notes';
      if (!first || !state.store.count) dlg().close();
    }));
    $('filesStop').addEventListener('click', (e) => doing(e.target, async () => {
      flush();
      await req('PUT', '', { on: false });
      await load();
      dlg().close();
    }));
    $('filesCopy').addEventListener('click', (e) => doing(e.target, async () => { state.store.job = await req('POST', '/copy', {}); dialog(); }));
    $('filesClear').addEventListener('click', (e) => confirmAction(
      `Remove the ${plural(state.store.copied, 'encrypted note')} that ${state.store.copied === 1 ? 'is' : 'are'} in the folder too? The files stay. This can't be undone.`,
      () => doing(e.target, async () => {
        const r = await req('POST', '/clear', {});
        await load();
        if (r.kept) throw new Error(`${plural(r.removed, 'encrypted note')} removed. ${plural(r.kept, 'note')} stayed: changed since it was copied, or its file isn't in the folder any more. Copy again first.`);
      }),
    ));
  }
  function connect(events) {
    events.addEventListener('notefiles', (e) => event(JSON.parse(e.data)));
    events.addEventListener('notefilesSet', () => { flush(); load().catch(() => {}); });
    events.addEventListener('notefilesCopy', (e) => { if (state) { state.store.job = JSON.parse(e.data); dialog(); } });
  }
  // First load; false when the server doesn't offer files.
  async function start() {
    try { await load(); } catch { setTimeout(() => { if (me) start(); }, 5000); return; }
    if (active()) takeDrafts();
  }
  function reset() { // signed out
    keepDrafts();
    state = null; store = false; files = new Map(); cur = null; folder = null; unsaved.clear(); drawn = null; blocks = [];
    noteView.textContent = '';
    dress(); bar();
  }
  // On "Sign out" nothing typed stays behind in the browser.
  function forget() { try { for (const k of Object.keys(localStorage)) if (k.startsWith(DRAFTS)) localStorage.removeItem(k); } catch {} }

  return { init, start, load, connect, reset, forget, active, pathIn, route, render, read, changed, flush, list, create, remove, picture, address, PATTERNS };
})();
