'use strict';
// Notes as files: each note is a Markdown file of its own, in a folder the owner picked inside
// Shelf's files, laid out as Nextcloud Notes does it: subfolders are categories, the file's name is
// the title, and pictures are in hidden .attachments.<number> folders beside the notes.
//
// Off until it's switched on. The encrypted notes (server.js, "notes") are a store of their own:
// nothing here changes them, except the button that removes the ones already copied to files.
//
// Other programs write these files too, so nothing is ever replaced unseen. A save names the
// version it started from. When the file isn't that version any more, the two changes are merged if
// they are clearly apart; if not, the file's text is first put beside it as a note of its own.
//
// Finding outside changes: file-change events don't arrive for everything on Unraid's user shares
// (/mnt/user is a FUSE file system: what is written straight to a disk or a pool is never
// announced), so they can't be relied on. Instead a page that is showing Notes asks for a look
// every few seconds. A look costs one stat for the open note, one per folder every 20 seconds, and
// one per note every 3 minutes; only files whose date or size changed are read. With no page on
// Notes nothing is touched at all, so the disks can sleep.
const fs = require('node:fs');
const fsp = fs.promises;
const path = require('node:path');
const crypto = require('node:crypto');
const { more: createMore, facts } = require('./notemore.js'); // what the Notes page has on top

const NOTE = /\.(md|markdown|txt|note)$/i; // what Nextcloud Notes reads, without .org
const ATTACH = /^\.attachments\.[\w-]{1,64}$/;
const MAX_NOTE = 2 * 1024 * 1024; // holds the longest encrypted note in any script
const MAX_PICTURE = 25 * 1024 * 1024;
const MAX_NOTES = 10000;
const MAX_FOLDERS = 2000;
const MAX_DEPTH = 12;
const TEXT_CACHE = 32 * 1024 * 1024; // characters kept for searching; past that, notes are read again
const QUICK_MS = 20e3, FULL_MS = 180e3, FIRST_MS = 1500;
const SHARE_TRASH = '.s71-trash'; // Shelf's and FastDAV's trash (apps/shelf/trash.go)
const OWN_TRASH = '.notes-trash';

const fail = (status, message, extra) => Object.assign(new Error(message), { status, ...extra });
const hash = (text) => crypto.createHash('sha256').update(text).digest('hex').slice(0, 32);
const below = (p, dir) => p === dir || p.startsWith(dir === '/' ? '/' : dir + '/');
const dirOf = (p) => (p.includes('/') ? p.slice(0, p.lastIndexOf('/')) : '');
const nameOf = (p) => p.slice(p.lastIndexOf('/') + 1);
const titleOf = (name) => name.replace(NOTE, '');
const join = (dir, name) => (dir ? dir + '/' + name : name);
const lf = (s) => s.replace(/\r\n?/g, '\n');
const signature = (st) => `${st.mtimeMs}:${st.ctimeMs}:${st.size}:${st.ino}`;

// ---------- names ----------
function cut(s, bytes) { // at most so many bytes, never half a character
  let out = '', n = 0;
  for (const ch of s) {
    n += Buffer.byteLength(ch);
    if (n > bytes) break;
    out += ch;
  }
  return out;
}
// A title as a file name that Linux, Windows, Android and Nextcloud all take.
function cleanName(s) {
  s = String(s).normalize('NFC').replace(/[\u0000-\u001f\u007f\u202a-\u202e\u2066-\u2069\ufeff]/g, ' ') // the last ones turn text around, to hide what a name is
    .replace(/[/\\:]/g, '-').replace(/[*?"<>|]/g, '').replace(/\s+/g, ' ').replace(/^[\s.]+/, '').trim();
  s = cut(s, 180).trim();
  return /^(con|prn|aux|nul|com\d|lpt\d)(\.|$)/i.test(s) ? '_' + s : s;
}
// A folder typed on the page ("Work/Plans"), cleaned the same way.
function cleanFolder(s) {
  const parts = String(s || '').split(/[/\\]/).map((x) => cleanName(x).replace(/[\s.]+$/, '')).filter(Boolean);
  if (parts.length > MAX_DEPTH) throw fail(400, `Folders can be ${MAX_DEPTH} deep at most`);
  return parts.join('/');
}
// Parts of a path inside the notes folder. Hidden names are refused, so neither a trash nor
// anything else that isn't listed can be reached; ".." is one of them.
function partsOf(p, attachments) {
  if (typeof p !== 'string' || !p || p.length > 4096 || p.includes('\0')) throw fail(404, 'There is no such note');
  const parts = p.split('/');
  parts.forEach((s, i) => {
    if (!s || (s.startsWith('.') && !(attachments && ATTACH.test(s) && i < parts.length - 1))) throw fail(404, 'There is no such note');
  });
  return parts;
}

// ---------- text ----------
// A file's text as the page gets it, and what to put back on writing: the byte order mark and
// Windows line ends some editors use. What isn't UTF-8 text is never opened, so never damaged.
function decode(raw) {
  const bom = raw.length > 2 && raw[0] === 0xef && raw[1] === 0xbb && raw[2] === 0xbf;
  let text;
  try { text = new TextDecoder('utf-8', { fatal: true, ignoreBOM: true }).decode(bom ? raw.subarray(3) : raw); } catch { return null; }
  if (text.includes('\0')) return null;
  const crlf = (text.match(/\r\n/g) || []).length;
  return { text: lf(text), bom, crlf: crlf > 0 && crlf * 2 >= (text.match(/\n/g) || []).length };
}
const encode = (text, was) => Buffer.from((was && was.bom ? '\ufeff' : '') + (was && was.crlf ? text.replace(/\n/g, '\r\n') : text));

// The first lines of a note, for the list.
function firstLines(text) {
  let lines = text.slice(0, 4000).split('\n');
  if (lines[0] === '---') { const end = lines.indexOf('---', 1); if (end > 0) lines = lines.slice(end + 1); }
  return lines.map((l) => l.trim()).filter(Boolean).slice(0, 4).join('\n').slice(0, 300);
}

// ---------- merging ----------
// The places where b differs from a: lines [from, to) of a became these lines.
function changes(a, b) {
  let s = 0, e = 0;
  while (s < a.length && s < b.length && a[s] === b[s]) s++;
  while (e < a.length - s && e < b.length - s && a[a.length - 1 - e] === b[b.length - 1 - e]) e++;
  const n = a.length - s - e, m = b.length - s - e;
  if (!n && !m) return [];
  if (n * m > 4e6) return null; // too much to compare
  const w = m + 1, len = new Uint32Array((n + 1) * w); // longest common run of lines, from the end
  for (let i = n - 1; i >= 0; i--) {
    for (let j = m - 1; j >= 0; j--) {
      len[i * w + j] = a[s + i] === b[s + j] ? len[(i + 1) * w + j + 1] + 1 : Math.max(len[(i + 1) * w + j], len[i * w + j + 1]);
    }
  }
  const out = [];
  let i = 0, j = 0, open = null;
  while (i < n || j < m) {
    if (i < n && j < m && a[s + i] === b[s + j]) { open = null; i++; j++; continue; }
    if (!open) out.push(open = { from: s + i, to: s + i, lines: [] });
    if (j < m && (i === n || len[i * w + j + 1] >= len[(i + 1) * w + j])) open.lines.push(b[s + j++]);
    else { i++; open.to = s + i; }
  }
  return out;
}
// Both changes of the same text together, or null when it isn't certain: they must be apart, with
// at least one line between them that neither touched.
function merge3(base, mine, theirs) {
  const o = base.split('\n');
  const a = changes(o, mine.split('\n')), b = changes(o, theirs.split('\n'));
  if (!a || !b) return null;
  const all = [...a.map((h) => ({ ...h, by: 0 })), ...b.map((h) => ({ ...h, by: 1 }))].sort((x, y) => x.from - y.from || x.to - y.to);
  const out = [];
  let at = 0;
  for (let k = 0; k < all.length; k++) {
    const h = all[k];
    const next = all[k + 1];
    if (next && next.by !== h.by) {
      if (next.from === h.from && next.to === h.to && next.lines.join('\n') === h.lines.join('\n')) k++; // the same change twice
      else if (next.from <= h.to) return null;
      const after = all[k + 1];
      if (after && after.from <= h.to) return null;
    }
    out.push(o.slice(at, h.from), h.lines);
    at = h.to;
  }
  out.push(o.slice(at));
  return out.flat().join('\n');
}

// ---------- pictures ----------
const PICTURES = { png: 'image/png', jpg: 'image/jpeg', jpeg: 'image/jpeg', gif: 'image/gif', webp: 'image/webp', avif: 'image/avif', bmp: 'image/bmp', svg: 'image/svg+xml' };
// What else a note can play or show in place.
const MEDIA = { mp4: 'video/mp4', m4v: 'video/mp4', webm: 'video/webm', mov: 'video/quicktime', mp3: 'audio/mpeg', m4a: 'audio/mp4', ogg: 'audio/ogg', opus: 'audio/ogg', wav: 'audio/wav', flac: 'audio/flac', pdf: 'application/pdf' };
const extOf = (name) => (/\.([a-z0-9]{1,8})$/i.exec(name) || ['', ''])[1].toLowerCase();
// What a picture really is, whatever its name says. SVG isn't taken: it's a page that can hold scripts.
function pictureType(b) {
  if (b.length < 12) return '';
  if (b.readUInt32BE(0) === 0x89504e47) return 'png';
  if (b[0] === 0xff && b[1] === 0xd8 && b[2] === 0xff) return 'jpg';
  if (/^GIF8[79]a/.test(b.toString('latin1', 0, 6))) return 'gif';
  if (b.toString('latin1', 0, 4) === 'RIFF' && b.toString('latin1', 8, 12) === 'WEBP') return 'webp';
  if (b.toString('latin1', 4, 8) === 'ftyp' && /^avi[fs]/.test(b.toString('latin1', 8, 12))) return 'avif';
  if (b[0] === 0x42 && b[1] === 0x4d) return 'bmp';
  return '';
}
// Nextcloud's plain editor writes the name of an attached file as it is, with its spaces.
const LINK_TARGET = /\]\((<[^>\n]*>|\.attachments\.[\w-]{1,64}\/[^\n\/<>"()]*(?:\([^\n()]*\)[^\n\/<>"()]*)*\.[A-Za-z0-9]{1,8}(?=\))|(?:\\.|[^\s()\\]|\([^\s()]*\))+)/g;
// The path a link in a note points at, from the top of the notes folder; null when it isn't a file in it.
function linkedPath(note, src) {
  let s = String(src).replace(/^<|>$/g, '').replace(/\\([!-/:-@[-`{-~])/g, '$1');
  const old = /^text:\/\/image\?(?:.*&)?imageFileName=([^&#]+)/.exec(s); // how Nextcloud 22 to 24 wrote a picture
  if (!old && (/^[a-z][a-z0-9+.-]*:/i.test(s) || /^[/#?]/.test(s))) return null;
  s = old ? old[1] : /^\.attachments\..*\s/.test(s) ? s : s.replace(/[?#].*$/, '');
  try { s = decodeURIComponent(s); } catch { /* a plain % in a name */ }
  if (!s || s.length > 1024 || /[\0\\]/.test(s)) return null;
  if (old) return s.includes('/') ? null : { old: s };
  const full = path.posix.normalize(join(dirOf(note), s));
  try { partsOf(full, true); } catch { return null; }
  return full;
}

// ---------- Shelf's trash ----------
function readMounts(file) {
  let raw = '';
  try { raw = fs.readFileSync(file, 'utf8'); } catch { return []; }
  const plain = (s) => s.replace(/\\(040|011|012|134)/g, (_, o) => String.fromCharCode(parseInt(o, 8)));
  const out = [];
  for (const line of raw.split('\n')) {
    const f = line.split(' '), sep = f.indexOf('-');
    if (sep > 5) out.push({ root: plain(f[3]), at: plain(f[4]), type: f[sep + 1] || '' });
  }
  return out;
}
const holding = (mounts, dir) => mounts.reduce((best, m) => (below(dir, m.at) && (!best || m.at.length >= best.at.length) ? m : best), null);

/**
 * opts: root (Shelf's files), data (Flowchat's own folder), readonly, trashDays, broadcast(event, data),
 * readSealed/writeSealed (server.js), store {all(), remove(ids)} for the encrypted notes, and for
 * tests mountinfo and container.
 */
function createNoteFiles(opts) {
  const { root, broadcast } = opts;
  const CONFIG = path.join(opts.data, 'notefiles.json'); // the hub reads it for its backup (hub/notes.go)
  const COPIED = path.join(opts.data, 'notefiles-copied.json');
  const mountinfo = opts.mountinfo || '/proc/self/mountinfo';
  const inContainer = opts.container ?? (fs.existsSync('/.dockerenv') || fs.existsSync('/run/.containerenv'));
  let config = { on: false, folder: 'Notes' };
  try {
    const c = JSON.parse(fs.readFileSync(CONFIG, 'utf8'));
    if (typeof c.folder === 'string') config = { on: c.on === true, folder: c.folder };
  } catch {}
  function saveConfig() {
    fs.writeFileSync(CONFIG + '.tmp', JSON.stringify(config));
    fs.renameSync(CONFIG + '.tmp', CONFIG);
  }

  // What is in the folder: path -> {p, sig, m, s, ino, v?, snip?, bad?, by?}
  let index = new Map();
  let folders = new Map(); // path -> its date when it was last read
  let ready = false, more = false;
  let waited = false; // a page got its answer before the first look was done
  let rev = Date.now(); // goes up with every change; a page that missed one loads the list again
  let lastQuick = 0, lastFull = 0;
  let scanning = null;
  const touched = new Map(); // changed by this program, and when: a scan under way knows less
  const moved = new Map(); // old path -> new path, for pages that still have the old one
  const texts = new Map(); // path -> {sig, text}
  let textSize = 0;
  const versions = new Map(); // version -> text: what pages may have started from
  let versionSize = 0;
  const beside = new Map(); // note -> Map(version -> path), other versions already kept

  // Changes happen one at a time.
  let last = Promise.resolve();
  function serial(fn) {
    const run = last.then(fn, fn);
    last = run.catch(() => {});
    return run;
  }
  const touch = (...ps) => { for (const p of ps) touched.set(p, Date.now()); };

  function remember(v, text) {
    const old = versions.get(v);
    if (old !== undefined) versions.delete(v); else versionSize += text.length;
    versions.set(v, text);
    for (const [k, t] of versions) {
      if (versions.size <= 400 && versionSize <= 16 * 1024 * 1024) break;
      if (k === v) break;
      versions.delete(k); versionSize -= t.length;
    }
  }
  function keepText(p, sig, text) {
    const old = texts.get(p);
    if (old) { textSize -= old.text.length; texts.delete(p); }
    if (text === undefined || textSize + text.length > TEXT_CACHE) return;
    texts.set(p, { sig, text }); textSize += text.length;
  }

  // ---------- places ----------
  // The notes folder itself. It may be a link, but not one that leads out of Shelf's files.
  async function place(folder = config.folder) {
    let top, dir;
    try { top = await fsp.realpath(root); } catch { throw fail(503, "Shelf's files can't be reached on the server", { missing: true }); }
    const parts = folder.split('/');
    if (!folder || parts.some((s) => !s || s.startsWith('.') || s.includes('\0'))) throw fail(409, "The folder must be inside Shelf's files", { missing: true });
    try { dir = await fsp.realpath(path.join(top, ...parts)); } catch (e) {
      if (e.code === 'ENOENT') throw fail(409, `The folder "${folder}" isn't in Shelf's files`, { missing: true, absent: true });
      throw e;
    }
    if (dir === top || !below(dir, top)) throw fail(409, `The folder "${folder}" leads out of Shelf's files`, { missing: true });
    if (!(await fsp.stat(dir)).isDirectory()) throw fail(409, `"${folder}" is a file, not a folder`, { missing: true });
    // Without a folder of the server behind it, everything would be gone with the next update.
    if (lostOnUpdate(dir)) throw fail(409, 'That folder is inside the container, not on the server. Set "Shelf: files" in the container settings first', { missing: true });
    return dir;
  }
  function lostOnUpdate(dir) {
    if (!inContainer) return false;
    const m = holding(readMounts(mountinfo), dir);
    return !!m && m.at === '/';
  }
  // Where a path inside the folder is on disk. Every folder on the way must be a real one: a link
  // could lead anywhere the server can read.
  async function locate(base, p, attachments) {
    const parts = partsOf(p, attachments);
    const name = parts.pop();
    const dir = path.join(base, ...parts);
    let real;
    try { real = await fsp.realpath(dir); } catch (e) { if (e.code === 'ENOENT' || e.code === 'ENOTDIR') throw fail(404, 'There is no such note', { gone: true }); throw e; }
    if (real !== dir) throw fail(404, 'There is no such note');
    return { p, dir, name, abs: path.join(dir, name) };
  }
  // A folder of the notes, made if it isn't there.
  async function makeFolder(base, rel) {
    let dir = base;
    for (const s of rel ? rel.split('/') : []) {
      dir = path.join(dir, s);
      try { await fsp.mkdir(dir); await own(dir); } catch (e) { if (e.code !== 'EEXIST') throw e; }
      if (!(await fsp.lstat(dir)).isDirectory()) throw fail(400, `"${s}" is not a folder`);
    }
    return dir;
  }
  const isRoot = !!process.getuid && process.getuid() === 0;
  const owner = isRoot && Number(process.env.PUID) >= 0 ? [Number(process.env.PUID), Number(process.env.PGID || process.env.PUID)] : null;
  const own = async (p) => { if (owner) await fsp.chown(p, ...owner).catch(() => {}); };

  // ---------- reading ----------
  // Only plain files: not a link to one, and not a pipe, which would never end.
  async function read(abs, max = MAX_NOTE) {
    const fh = await fsp.open(abs, fs.constants.O_RDONLY | fs.constants.O_NOFOLLOW | fs.constants.O_NONBLOCK);
    try {
      const st = await fh.stat();
      if (!st.isFile()) throw fail(404, 'There is no such note');
      if (st.size > max) return { st, sig: signature(st), bad: 'big' };
      const raw = await fh.readFile();
      const got = decode(raw);
      return got ? { st, sig: signature(st), raw, ...got, v: hash(got.text) } : { st, sig: signature(st), raw, bad: 'text' };
    } finally { await fh.close(); }
  }
  async function readIfThere(at) {
    try { return await read(at.abs); } catch (e) { if (e.code === 'ENOENT') return null; throw e; }
  }

  // ---------- writing ----------
  const temp = (dir) => path.join(dir, `.notes-${crypto.randomBytes(8).toString('hex')}.part`);
  // Puts data at `at`, whole or not at all: a hidden file beside it, then a rename. was is the file
  // it replaces, null for a new one. Returns false when the file is no longer what was read.
  async function write(at, data, was, { date, sync = true } = {}) {
    if (was) await fsp.access(at.abs, fs.constants.W_OK); // a rename would replace a write-protected file too
    const tmp = temp(at.dir);
    try {
      const fh = await fsp.open(tmp, 'wx', 0o666);
      try {
        await fh.writeFile(data);
        if (was) {
          await fh.chmod(was.st.mode & 0o777);
          const me = await fh.stat();
          if (me.uid !== was.st.uid || me.gid !== was.st.gid) await fh.chown(was.st.uid, was.st.gid).catch(() => {}); // only root may give a file away
        } else if (owner) await fh.chown(...owner).catch(() => {});
        if (date) await fh.utimes(date, date);
        if (sync) await fh.sync();
      } finally { await fh.close(); }
      let now = null;
      try { now = await fsp.lstat(at.abs); } catch (e) { if (e.code !== 'ENOENT') throw e; }
      if (was ? !now || signature(now) !== was.sig : now) return false;
      if (!was && !(await reserve(at.abs))) return false;
      await fsp.rename(tmp, at.abs);
      return true;
    } finally { await fsp.rm(tmp, { force: true }).catch(() => {}); }
  }
  // Takes a name nobody has, as an empty file that is then replaced: a rename alone would silently
  // replace a file that another program made a moment ago.
  async function reserve(abs) {
    try { await (await fsp.open(abs, 'wx', 0o666)).close(); return true; } catch (e) { if (e.code === 'EEXIST') return false; throw e; }
  }
  // "Title.md", or "Title (2).md" and so on. Phones and Windows don't tell capitals apart.
  async function freeName(dir, stem, ext, except) {
    const taken = new Set((await fsp.readdir(dir)).filter((n) => n !== except).map((n) => n.normalize('NFC').toLowerCase()));
    for (let i = 1; ; i++) {
      const name = i === 1 ? stem + ext : `${stem} (${i})${ext}`;
      if (!taken.has(name.toLowerCase())) return name;
    }
  }
  async function writeNew(base, folder, stem, ext, data, options) {
    const dir = await makeFolder(base, folder);
    for (let i = 0; i < 20; i++) {
      const name = await freeName(dir, stem, ext);
      const at = { p: join(folder, name), dir, name, abs: path.join(dir, name) };
      touch(at.p);
      if (await write(at, data, null, options)) { moved.delete(at.p); return at; }
    }
    throw fail(500, 'No free name was found for this note');
  }

  const two = (n) => String(n).padStart(2, '0');
  function stamp() {
    const d = new Date();
    return `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())} ${two(d.getHours())}.${two(d.getMinutes())}`;
  }
  // Keeps the text a file has now as a note of its own, before the file gets another text.
  async function keepBeside(base, at, cur) {
    let kept = beside.get(at.p);
    if (!kept) beside.set(at.p, kept = new Map());
    const had = kept.get(cur.v);
    if (had) { // the same version again, from a program that keeps putting it back: once is enough
      try { if ((await read((await locate(base, had)).abs)).v === cur.v) return had; } catch {}
    }
    const ext = (NOTE.exec(at.name) || ['.md'])[0];
    const stem = cut(titleOf(at.name), 180).trim();
    const copy = await writeNew(base, dirOf(at.p), `${stem} (other version, ${stamp()})`, ext, cur.raw, { date: cur.st.mtime });
    kept.set(cur.v, copy.p);
    await learn(copy, cur.text);
    return copy.p;
  }

  // ---------- what the page is told ----------
  const card = (e) => ({ p: e.p, t: titleOf(nameOf(e.p)), f: dirOf(e.p), m: Math.round(e.m), s: e.s, v: e.v, snip: e.snip, bad: e.bad, by: e.by, g: e.g, l: e.l, k: e.k, fav: plus.isFav(e.p) || undefined });
  function tell({ set = [], del = [], gone = [], both }) {
    if (!set.length && !del.length && !gone.length && !both) return;
    rev++;
    if (set.length + del.length > 400) return broadcast('notefiles', { rev, all: true });
    broadcast('notefiles', { rev, set: set.map(card), del, moved: gone, both });
  }
  // Puts one file this program wrote in the index.
  async function learn(at, text, by) {
    const st = await fsp.lstat(at.abs);
    const e = { p: at.p, sig: signature(st), m: st.mtimeMs, s: st.size, ino: st.ino, v: hash(text), snip: firstLines(text), by, ...facts(text) };
    index.set(at.p, e);
    const dir = dirOf(at.p);
    for (let d = dir; ; d = dirOf(d)) { if (!folders.has(d)) folders.set(d, 0); if (!d) break; }
    keepText(at.p, e.sig, text);
    remember(e.v, text);
    touch(at.p);
    return e;
  }
  function forget(p) { index.delete(p); keepText(p); touch(p); }

  // ---------- looking for outside changes ----------
  async function pool(items, n, fn) {
    let i = 0;
    await Promise.all(Array.from({ length: Math.min(n, items.length) }, async () => { while (i < items.length) await fn(items[i++]); }));
  }
  // Reads the folders (all, or only those whose date changed) and takes over what is different.
  async function scan(full) {
    const began = Date.now();
    const base = await place();
    const kids = new Map();
    for (const d of folders.keys()) if (d) { const up = dirOf(d); if (!kids.has(up)) kids.set(up, []); kids.get(up).push(d); }
    const seen = new Map(), dates = new Map(), same = new Set(), unread = new Set();
    let tooMany = false;
    const queue = [''], files = [];
    while (queue.length) {
      const rel = queue.shift();
      const abs = path.join(base, rel);
      let list;
      try {
        const st = await fsp.lstat(abs);
        if (!st.isDirectory()) continue;
        if (!full && st.mtimeMs && folders.get(rel) === st.mtimeMs) {
          dates.set(rel, st.mtimeMs); same.add(rel); queue.push(...(kids.get(rel) || []));
          continue;
        }
        // Something can still be added within the same tick of the clock: a fresh date isn't trusted.
        dates.set(rel, began - st.mtimeMs < 2000 ? 0 : st.mtimeMs);
        list = await fsp.readdir(abs, { withFileTypes: true });
      } catch (e) {
        if (!rel) throw e;
        if (e.code !== 'ENOENT') { unread.add(rel); dates.set(rel, 0); } // it may hold notes: they stay listed
        continue;
      }
      list.sort((a, b) => (a.name < b.name ? -1 : 1));
      for (const d of list) {
        if (d.name.startsWith('.')) continue;
        const p = join(rel, d.name);
        if (d.isDirectory()) {
          if (dates.size + queue.length >= MAX_FOLDERS || p.split('/').length > MAX_DEPTH) tooMany = true; else queue.push(p);
        } else if (d.isFile() && NOTE.test(d.name)) {
          if (files.length >= MAX_NOTES) { tooMany = true; break; }
          files.push(p);
        }
      }
    }
    await pool(files, 16, async (p) => {
      try {
        const st = await fsp.lstat(path.join(base, p));
        if (st.isFile()) seen.set(p, { p, sig: signature(st), m: st.mtimeMs, s: st.size, ino: st.ino, fresh: began - st.mtimeMs < 2000 });
      } catch (e) { if (e.code !== 'ENOENT') unread.add(p); }
    });

    const mine = (p) => (touched.get(p) || 0) >= began - 50;
    const news = [], gone = []; // changed or new files, and entries whose file is no longer there
    for (const [p, e] of seen) {
      const old = index.get(p);
      if (mine(p) || (old && old.sig === e.sig)) continue;
      if (e.fresh) e.sig = ''; // looked at again next time
      news.push(e);
    }
    for (const [p, e] of index) {
      const dir = dirOf(p);
      if (seen.has(p) || mine(p) || same.has(dir) || unread.has(p) || [...unread].some((d) => below(dir, d))) continue;
      try { await fsp.lstat(path.join(base, p)); if (!tooMany) continue; } catch (x) { if (x.code !== 'ENOENT' && x.code !== 'ENOTDIR') continue; }
      gone.push(e);
    }
    // The same file under another name: moved or renamed outside. An open page goes along.
    const moves = [];
    for (const e of news) {
      if (index.has(e.p)) continue;
      const from = gone.find((g) => g.ino === e.ino && g.s === e.s && g.m === e.m);
      if (from && !moves.some((x) => x[0] === from.p)) { moves.push([from.p, e.p]); e.by = from.by; }
    }
    const first = !ready;
    for (const e of gone) { index.delete(e.p); keepText(e.p); }
    for (const [from, to] of moves) follow(from, to);
    for (const e of news) { const old = index.get(e.p); index.set(e.p, { ...(old || {}), ...e, fresh: undefined }); }
    folders = new Map([...[...folders].filter(([d]) => touchedUnder(d, began) && !dates.has(d)), ...dates]);
    more = tooMany;
    ready = true;
    if (full) lastFull = Date.now();
    lastQuick = Date.now();
    for (const [p, t] of touched) if (began - t > 600e3) touched.delete(p);

    // Now the text of what is new: at once for a few files, bit by bit for many.
    const list = news.sort((a, b) => b.m - a.m).map((e) => e.p);
    const del = gone.map((e) => e.p);
    if (first) {
      if (waited) { waited = false; rev++; broadcast('notefiles', { rev, all: true }); }
      warm(base, list);
      return;
    }
    if (list.length <= 60) {
      const before = new Map(list.map((p) => [p, index.get(p)?.v]));
      await pool(list, 4, (p) => take(base, p));
      const real = list.filter((p) => index.has(p) && (index.get(p).v !== before.get(p) || index.get(p).bad));
      tell({ set: real.map((p) => index.get(p)), del, gone: moves });
    } else {
      tell({ set: list.map((p) => index.get(p)).filter(Boolean), del, gone: moves });
      warm(base, list);
    }
  }
  const touchedUnder = (dir, since) => [...touched].some(([p, t]) => t >= since - 50 && below(p, dir || p));
  // Reads one note for the index.
  async function take(base, p) {
    const e = index.get(p);
    if (!e) return;
    const began = Date.now();
    let got;
    try { got = await read((await locate(base, p)).abs); } catch { return; }
    if (index.get(p) !== e || (touched.get(p) || 0) >= began) return; // written here meanwhile
    if (e.sig && e.sig !== got.sig) e.sig = ''; // it changed again meanwhile
    if (got.v !== e.v) e.by = undefined; // somebody else wrote it
    e.v = got.v; e.bad = got.bad;
    e.snip = got.bad ? '' : firstLines(got.text);
    Object.assign(e, facts(got.bad ? '' : got.text));
    e.m = got.st.mtimeMs; e.s = got.st.size;
    keepText(p, got.sig, got.bad ? undefined : got.text);
  }
  let warming = Promise.resolve();
  function warm(base, list) {
    warming = warming.then(async () => {
      for (let i = 0; i < list.length; i += 200) {
        const part = list.slice(i, i + 200);
        await pool(part, 4, (p) => take(base, p));
        tell({ set: part.map((p) => index.get(p)).filter(Boolean) });
      }
    }).catch(() => {});
  }
  function startScan(full) {
    if (scanning) return scanning;
    if (full) lastFull = Date.now(); else lastQuick = Date.now();
    scanning = scan(full).finally(() => { scanning = null; });
    scanning.catch(() => {}); // told to whoever waits for it
    return scanning;
  }
  const quietly = (p) => p.catch((e) => { if (!e.missing) console.warn(`Notes: could not look through the folder: ${e.code || e.message}`); });

  // A page showing Notes asks for this every few seconds.
  let lastOpenLook = 0;
  async function look({ open, fresh }) {
    if (!config.on) return { rev };
    const now = Date.now();
    if (now - lastFull > (fresh ? 10e3 : FULL_MS)) quietly(startScan(true));
    else if (now - lastQuick > (fresh ? 2e3 : QUICK_MS)) quietly(startScan(false));
    else if (typeof open === 'string' && index.has(open) && now - lastOpenLook > 1500) {
      lastOpenLook = now;
      try {
        const at = await locate(await place(), open);
        const sig = signature(await fsp.lstat(at.abs));
        const e = index.get(open);
        if (e && e.sig !== sig && (touched.get(open) || 0) < now - 50) {
          const v = e.v, bad = e.bad;
          e.sig = sig;
          await take(await place(), open);
          if (e.v !== v || e.bad !== bad) tell({ set: [e] });
        }
      } catch (e) { if (e.code === 'ENOENT' || e.gone) quietly(startScan(false)); }
    }
    return { rev };
  }

  // ---------- notes ----------
  function follow(from, to) {
    moved.delete(to); // so that following names always ends
    moved.set(from, to);
    if (moved.size > 2000) moved.delete(moved.keys().next().value);
    const kept = beside.get(from);
    if (kept) { beside.delete(from); beside.set(to, kept); }
    plus.renamed(from, to);
    plus.moveHistory(from, to);
  }
  // The place of a note a page asks for: it may have been renamed since.
  async function find(base, p) {
    partsOf(p);
    if (!NOTE.test(p)) throw fail(404, 'There is no such note');
    for (;;) {
      let at = null;
      try {
        at = await locate(base, p);
        if ((await fsp.lstat(at.abs)).isFile()) return at;
        throw fail(404, 'There is no such note'); // a link is left alone
      } catch (e) {
        if (e.code !== 'ENOENT' && !e.gone) throw e;
        if (!moved.has(p)) { if (at) return at; throw e; }
      }
      p = moved.get(p);
    }
  }
  async function get(p) {
    const base = await place();
    const at = await find(base, p);
    const cur = await readIfThere(at);
    if (!cur) throw fail(404, 'This note is no longer in the folder', { gone: true });
    const e = index.get(at.p);
    if (cur.bad) return { note: card({ p: at.p, m: cur.st.mtimeMs, s: cur.st.size, bad: cur.bad }) };
    remember(cur.v, cur.text);
    return { note: card({ ...(e || {}), p: at.p, m: cur.st.mtimeMs, s: cur.st.size, v: cur.v, snip: firstLines(cur.text), bad: undefined, by: e && e.v === cur.v ? e.by : undefined }), body: cur.text };
  }
  function textOf(body) {
    if (typeof body !== 'string') throw fail(400, 'No text was sent');
    const text = lf(body).replace(/\0/g, '');
    if (Buffer.byteLength(text) > MAX_NOTE) throw fail(413, 'Note is too long (2 MB at most)');
    return text;
  }
  function mayWrite() {
    if (!config.on) throw fail(409, 'Notes as files is switched off');
    if (opts.readonly) throw fail(403, "Shelf's files are set to read only (SHELF_READONLY)");
  }
  async function create(input, by) {
    mayWrite();
    const text = textOf(input.body || '');
    const folder = cleanFolder(input.folder);
    const stem = cleanName(input.title || '') || 'New note';
    return serial(async () => {
      const base = await place();
      if (index.size >= MAX_NOTES) throw fail(400, `Limit of ${MAX_NOTES} notes reached. Move some out of the folder first.`);
      const at = await writeNew(base, folder, stem, '.md', Buffer.from(text));
      const e = await learn(at, text, by);
      tell({ set: [e] });
      return { note: card(e), body: text };
    });
  }
  // Saves what a page has, and never refuses text because the file changed: see the top of this file.
  async function save(input, by) {
    mayWrite();
    const text = input.body === undefined ? undefined : textOf(input.body);
    return serial(async () => {
      const base = await place();
      const out = {};
      let at, e;
      try { at = await find(base, input.p); } catch (x) {
        if (!x.gone || text === undefined) throw x;
        await makeFolder(base, dirOf(input.p)); // its folder is gone too
        at = await locate(base, input.p);
      }
      for (let tries = 0; text !== undefined; tries++) {
        if (tries > 5) throw fail(503, 'Another program keeps changing this file');
        const cur = await readIfThere(at);
        if (cur && cur.bad) throw fail(409, 'This file is not a text file Flowchat can change');
        out.sent = hash(text);
        remember(out.sent, text);
        let next = text;
        if (!cur) out.again = true;
        else if (cur.v !== input.base && cur.v !== out.sent) {
          const from = versions.get(input.base);
          const merged = from === undefined ? null : merge3(from, text, cur.text);
          if (merged === null || Buffer.byteLength(merged) > MAX_NOTE) out.copy = await keepBeside(base, at, cur);
          else { next = merged; out.merged = true; }
        }
        touch(at.p);
        await plus.before(base, at, cur, next);
        if (cur && cur.text === next) {
          e = index.get(at.p);
          if (!e || e.v !== cur.v) e = await learn(at, next);
          break;
        }
        if (await write(at, encode(next, cur), cur)) {
          e = await learn(at, next, by);
          if (next !== text) out.body = next;
          break;
        }
        delete out.copy; delete out.merged; delete out.again;
      }
      const from = at.p;
      if (input.title !== undefined || input.folder !== undefined) {
        const linked = plus.linkers(at.p);
        const to = await rename(base, at, input, out);
        if (to) { at = to; e = index.get(at.p); if (linked.length) out.relinked = await plus.relink(linked, from, at.p) || undefined; e = index.get(at.p); }
      }
      e = e || index.get(at.p);
      if (!e) { const cur = await readIfThere(at); if (!cur || cur.bad) throw fail(404, 'This note is no longer in the folder', { gone: true }); e = await learn(at, cur.text, by); }
      const extra = out.copy ? [index.get(out.copy)] : [];
      if (text !== undefined || at.p !== from) {
        tell({ set: [...extra, e], del: at.p !== from ? [from] : [], gone: at.p !== from ? [[from, at.p]] : [], both: out.copy ? { p: at.p, copy: out.copy } : undefined });
      }
      return { ...out, note: card(e), rev };
    });
  }
  // A new title is a new file name; a new folder moves the file, and its pictures with it.
  async function rename(base, at, { title, folder }, out) {
    const ext = (NOTE.exec(at.name) || ['.md'])[0];
    const oldDir = dirOf(at.p);
    const stem = title === undefined || title === titleOf(at.name) ? titleOf(at.name) : cleanName(title) || 'New note';
    const newDir = folder === undefined || folder === oldDir ? oldDir : cleanFolder(folder);
    if (stem === titleOf(at.name) && newDir === oldDir) return null;
    const dir = await makeFolder(base, newDir);
    for (let i = 0; i < 20; i++) {
      const name = await freeName(dir, stem, ext, newDir === oldDir ? at.name : undefined);
      if (name === at.name && newDir === oldDir) return null;
      const to = { p: join(newDir, name), dir, name, abs: path.join(dir, name) };
      touch(at.p, to.p);
      if (!(await reserve(to.abs))) continue;
      try { await fsp.rename(at.abs, to.abs); } catch (e) {
        await fsp.rm(to.abs, { force: true }).catch(() => {}); // our own empty file
        if (e.code === 'ENOENT') throw fail(404, 'This note is no longer in the folder', { gone: true });
        throw e;
      }
      const old = index.get(at.p), text = texts.get(at.p);
      const st = await fsp.lstat(to.abs);
      forget(at.p);
      index.set(to.p, { ...(old || {}), p: to.p, sig: signature(st), m: st.mtimeMs, s: st.size, ino: st.ino });
      if (text) keepText(to.p, signature(st), text.text);
      for (let d = newDir; ; d = dirOf(d)) { if (!folders.has(d)) folders.set(d, 0); if (!d) break; }
      follow(at.p, to.p);
      movedCopy(at.p, to.p);
      if (stem !== titleOf(name)) out.renamed = titleOf(name);
      if (newDir !== oldDir) {
        const left = await carryPictures(base, at.p, to.p).catch(() => -1);
        if (left) out.pictures = left;
      }
      return to;
    }
    throw fail(500, 'No free name was found for this note');
  }

  async function remove(p) {
    mayWrite();
    return serial(async () => {
      const base = await place();
      const at = await find(base, p);
      let where = 'none';
      try { await fsp.lstat(at.abs); where = await toTrash(base, at); } catch (e) { if (e.code !== 'ENOENT') throw e; }
      forget(at.p);
      tell({ del: [at.p] });
      return { ok: true, trash: where };
    });
  }

  // ---------- trash ----------
  // The top of the share that holds dir, as Shelf finds it, so its trash is the one Shelf shows.
  function shareTop(dir) {
    const real = fs.realpathSync(root);
    const shares = [{ dir: real, all: false }];
    let rootMount = '';
    for (const m of readMounts(mountinfo)) {
      const all = m.root === '/' && m.type.startsWith('fuse.shfs'); // Unraid's /mnt/user: each folder in it is a share
      if (below(real, m.at) && m.at.length >= rootMount.length) { rootMount = m.at; shares[0].all = all && m.at === real; } else if (below(m.at, real)) shares.push({ dir: m.at, all });
    }
    let best = shares[0];
    for (const s of shares) if (below(dir, s.dir) && s.dir.length >= best.dir.length) best = s;
    if (!best.all) return best.dir;
    return path.join(best.dir, dir.slice(best.dir.length).split('/').filter(Boolean)[0]);
  }
  async function putIn(top, box, at) {
    const id = new Date().toISOString().replace(/[-:]/g, '').replace('T', '-').slice(0, 15) + '-' + crypto.randomBytes(4).toString('hex');
    const dir = path.join(top, box);
    try { await fsp.mkdir(dir); await own(dir); } catch (e) { if (e.code !== 'EEXIST') throw e; }
    if (!(await fsp.lstat(dir)).isDirectory()) throw new Error('the trash is not a folder');
    const slot = path.join(dir, id);
    try {
      await fsp.writeFile(slot + '.json', JSON.stringify({ path: path.relative(top, at.abs) }), { flag: 'wx' });
      await fsp.mkdir(slot);
      await own(slot); await own(slot + '.json');
      await fsp.rename(at.abs, path.join(slot, at.name));
    } catch (e) {
      await fsp.rmdir(slot).catch(() => {});
      await fsp.rm(slot + '.json', { force: true }).catch(() => {});
      await fsp.rmdir(dir).catch(() => {});
      throw e;
    }
  }
  async function toTrash(base, at) {
    try { await putIn(shareTop(at.dir), SHARE_TRASH, at); return 'shelf'; } catch (e) {
      if (e.code === 'ENOENT') { await fsp.lstat(at.abs); } // the note itself is gone: nothing to do
      await putIn(base, OWN_TRASH, at); // the top of the share can't be written, for one
      return 'folder';
    }
  }

  // ---------- pictures ----------
  // Of an old Nextcloud picture only the name is known: it's in one of the folder's attachments.
  async function boxOf(at, name) {
    const hits = (await fsp.readdir(at.dir)).filter((d) => ATTACH.test(d) && fs.existsSync(path.join(at.dir, d, name)));
    return hits.length === 1 ? hits[0] : null;
  }
  // The file a picture link in a note means.
  async function pictureAt(base, note, src) {
    partsOf(note);
    let p = linkedPath(note, src);
    if (p && p.old) {
      const box = await boxOf(await locate(base, note), p.old);
      p = box && join(dirOf(note), `${box}/${p.old}`);
    }
    if (!p) throw fail(404, 'There is no such picture');
    const at = await locate(base, p, true);
    if (NOTE.test(at.name) && !ATTACH.test(path.basename(at.dir))) throw fail(404, 'There is no such picture');
    return at;
  }
  async function sendPicture(req, res, headers, note, src) {
    const at = await pictureAt(await place(), note, src);
    let fh;
    try { fh = await fsp.open(at.abs, fs.constants.O_RDONLY | fs.constants.O_NOFOLLOW | fs.constants.O_NONBLOCK); } catch { throw fail(404, 'There is no such picture'); }
    const st = await fh.stat();
    if (!st.isFile()) { await fh.close(); throw fail(404, 'There is no such picture'); }
    // Asked for every time, but only sent again when the file changed.
    const etag = `"${hash(signature(st))}"`;
    if (req.headers['if-none-match'] === etag) { await fh.close(); res.writeHead(304, { ...headers, ETag: etag, 'Cache-Control': 'private, no-cache' }).end(); return; }
    const type = PICTURES[extOf(at.name)] || MEDIA[extOf(at.name)];
    // a player asks for the part it's at
    let start = 0, end = Math.max(0, st.size - 1), status = 200;
    const r = /^bytes=(\d*)-(\d*)$/.exec(req.headers.range || '');
    if (r && (r[1] || r[2]) && st.size > 0) {
      if (r[1]) { start = Number(r[1]); if (r[2]) end = Math.min(Number(r[2]), end); } else start = Math.max(0, st.size - Number(r[2]));
      if (start > end) { await fh.close(); res.writeHead(416, { ...headers, 'Content-Range': `bytes */${st.size}` }).end(); return; }
      status = 206;
    }
    const ascii = at.name.replace(/[^\x20-\x7e]/g, '_').replace(/["\\]/g, '_');
    res.writeHead(status, {
      ...headers,
      ...(status === 206 ? { 'Content-Range': `bytes ${start}-${end}/${st.size}` } : {}),
      'Accept-Ranges': 'bytes',
      'Content-Type': type || 'application/octet-stream',
      // Opened on its own an SVG would be a page, so it downloads; in a note it still shows as a picture.
      'Content-Disposition': `${type && type !== PICTURES.svg ? 'inline' : 'attachment'}; filename="${ascii}"; filename*=UTF-8''${encodeURIComponent(at.name)}`,
      // the browser's own PDF viewer doesn't start inside a sandbox
      ...(type === MEDIA.pdf ? {} : { 'Content-Security-Policy': "default-src 'none'; style-src 'unsafe-inline'; media-src 'self'; sandbox" }),
      'Cache-Control': 'private, no-cache', ETag: etag,
      'Content-Length': st.size ? end - start + 1 : 0,
    });
    fh.createReadStream({ start, end }).on('error', () => res.destroy()).pipe(res);
  }
  // The folder a note's other pictures are in, or a new one with a number, as Nextcloud numbers them. One
  // that was made a moment ago is used again: several pictures come before the note's text names it.
  const lately = new Map(); // note -> the name of its folder
  async function attachments(at, text) {
    let box = (/\]\(<?(\.attachments\.[\w-]{1,64})\//.exec(text) || [])[1];
    if (!box && fs.existsSync(path.join(at.dir, lately.get(at.abs) || '?/?'))) box = lately.get(at.abs);
    while (!box) {
      const n = `.attachments.${crypto.randomInt(1e9, 1e10)}`;
      if (!fs.existsSync(path.join(at.dir, n))) box = n;
    }
    const dir = path.join(at.dir, box);
    try { await fsp.mkdir(dir); await own(dir); } catch (e) { if (e.code !== 'EEXIST') throw e; }
    if (!(await fsp.lstat(dir)).isDirectory()) throw fail(409, `"${box}" is not a folder`);
    if (lately.size > 200) lately.clear();
    lately.set(at.abs, box);
    return [box, dir];
  }
  async function addPicture(note, name, req) {
    mayWrite();
    const chunks = [];
    let size = 0;
    for await (const c of req) {
      size += c.length;
      if (size > MAX_PICTURE) throw fail(413, 'The picture is too large (25 MB at most)');
      chunks.push(c);
    }
    const data = Buffer.concat(chunks);
    const ext = pictureType(data);
    if (!ext) throw fail(415, 'Only PNG, JPEG, GIF, WebP, AVIF and BMP pictures can be added');
    const stem = cleanName(String(name || '').replace(/\.[a-z0-9]{1,5}$/i, '')).replace(/[()[\]]/g, '').trim() || 'picture ' + stamp();
    return serial(async () => {
      const base = await place();
      const at = await find(base, note);
      const cur = await readIfThere(at);
      if (!cur || cur.bad) throw fail(404, 'This note is no longer in the folder', { gone: true });
      const [box, dir] = await attachments(at, cur.text);
      for (let i = 0; i < 20; i++) {
        const file = await freeName(dir, stem, '.' + ext);
        if (await write({ dir, abs: path.join(dir, file) }, data, null)) return { name: file, src: `${box}/${encodeURIComponent(file).replace(/[()]/g, (c) => '%' + c.charCodeAt(0).toString(16))}` };
      }
      throw fail(500, 'No free name was found for this picture');
    });
  }
  // After a note moved to another folder: its pictures go along, so its links stay right. What
  // other notes use too is copied. Returns how many stayed behind.
  async function carryPictures(base, from, to) {
    const { text } = await read(path.join(base, to));
    if (!text) return 0;
    const srcs = new Set([...text.matchAll(LINK_TARGET)].map((m) => m[1]));
    const was = dirOf(from), now = dirOf(to);
    const boxes = new Map(); // an attachments folder, or a single file -> [[old path, new path]]
    let left = 0;
    for (const src of srcs) {
      let a = linkedPath(from, src), b = linkedPath(to, src);
      if (a && a.old) {
        const name = a.old, box = await boxOf(await locate(base, from), name);
        if (!box) continue;
        a = join(was, `${box}/${name}`); b = join(now, `${box}/${name}`);
      }
      if (!a || a === b || NOTE.test(a)) continue;
      if (!b) { left++; continue; }
      const box = !was || a.startsWith(was + '/') ? a.slice(was ? was.length + 1 : 0).split('/')[0] : '';
      const key = ATTACH.test(box) ? box : a;
      if (!boxes.has(key)) boxes.set(key, []);
      boxes.get(key).push([a, b]);
    }
    for (const [box, list] of boxes) {
      try {
        if (ATTACH.test(box)) {
          const a = path.join(base, was, box), b = path.join(base, now, box);
          if (!(await fsp.lstat(a)).isDirectory()) continue;
          let shared = fs.existsSync(b);
          for (const e of index.values()) {
            if (shared) break;
            if (e.p === to || dirOf(e.p) !== was) continue;
            shared = (await textFor(base, e)).includes(box + '/');
          }
          if (!shared) { await fsp.rename(a, b); continue; }
        }
        for (const [a, b] of list) {
          const src = await locate(base, a, true);
          if (!(await fsp.lstat(src.abs)).isFile()) continue;
          const dst = path.join(base, b);
          await makeFolder(base, dirOf(b));
          await fsp.copyFile(src.abs, dst, fs.constants.COPYFILE_EXCL).catch((e) => { if (e.code !== 'EEXIST') throw e; });
          await own(dst);
        }
      } catch (e) { if (e.code !== 'ENOENT' && !e.gone) left += list.length; }
    }
    return left;
  }

  // ---------- searching ----------
  async function textFor(base, e) {
    const have = texts.get(e.p);
    if (have) return have.text;
    if (e.bad) return '';
    try { return (await read((await locate(base, e.p)).abs)).text || ''; } catch { return ''; }
  }
  async function search(q) {
    q = String(q || '').trim().toLowerCase();
    if (!q) return { hits: [] };
    const base = await place();
    const hits = [];
    await pool([...index.values()], 8, async (e) => {
      if (e.p.toLowerCase().includes(q) || (await textFor(base, e)).toLowerCase().includes(q)) hits.push(e.p);
    });
    return { hits };
  }

  // ---------- from the encrypted store ----------
  // Which encrypted notes have a file: id -> {at: the version copied, p: the file, v: its text}
  let copied = new Map();
  try { copied = new Map(Object.entries(opts.readSealed(COPIED, 'notefiles', {}))); } catch (e) { console.warn(`Notes: ${e.message}`); }
  const saveCopied = () => opts.writeSealed(COPIED, 'notefiles', Object.fromEntries(copied));
  let job = null; // the copying under way, or the last one: {running, done, total, failed}
  function movedCopy(from, to) {
    for (const c of copied.values()) if (c.p === from) { c.p = to; saveCopied(); return; }
  }
  const plainTitle = (n) => n.title || (n.body || '').split('\n').map((l) => l.replace(/^[\s#>*+-]+|[*_`~=\\]/g, '').trim()).find(Boolean)?.slice(0, 80) || 'Untitled';
  function storeState() {
    const all = opts.store.all();
    return { count: all.length, copied: all.filter((n) => copied.get(n.id)?.at === n.updated).length, job };
  }
  function copyStore() {
    mayWrite();
    if (job && job.running) return job;
    const todo = opts.store.all().filter((n) => copied.get(n.id)?.at !== n.updated).sort((a, b) => a.updated - b.updated);
    job = { running: true, done: 0, total: todo.length, failed: [] };
    (async () => {
      const base = await place();
      for (const n of todo) {
        const title = plainTitle(n);
        try {
          await serial(async () => {
            const stem = cleanName(title) || 'Untitled';
            // What a file name can't hold of the title stays as the first line.
            let text = lf(n.body || '');
            if (n.title && stem !== n.title) text = `# ${n.title}\n\n${text}`;
            const data = Buffer.from(text);
            const options = { date: new Date(n.updated), sync: false };
            // Changed here since it was copied, and the file wasn't: the file gets the newer text.
            const c = copied.get(n.id);
            let at = null;
            if (c && titleOf(nameOf(c.p)).startsWith(stem) && await isFile(base, c.p)) {
              at = await locate(base, c.p);
              const cur = await read(at.abs);
              touch(at.p);
              if (cur.v !== c.v || !(await write(at, data, cur, options))) at = null;
            }
            if (!at) at = await writeNew(base, '', stem, '.md', data, options);
            const back = await fsp.readFile(at.abs);
            if (!back.equals(data)) throw new Error('the copy is not the same as the note');
            const e = await learn(at, text, n.by);
            if (back.length > MAX_NOTE) e.bad = 'big';
            copied.set(n.id, { at: n.updated, p: at.p, v: e.v });
          });
        } catch (e) { job.failed.push({ title: title.slice(0, 80), why: friendly(e).message }); }
        job.done++;
        if (job.done % 25 === 0) { saveCopied(); broadcast('notefilesCopy', job); }
      }
    })().catch((e) => { job.failed.push({ title: '', why: friendly(e).message }); }).finally(() => {
      job.running = false;
      try { saveCopied(); } catch (e) { job.failed.push({ title: '', why: e.message }); }
      rev++;
      broadcast('notefilesCopy', job);
      broadcast('notefiles', { rev, all: true });
      console.log(`Notes: ${job.done - job.failed.length} of ${job.total} encrypted notes copied to files`);
    });
    return job;
  }
  async function isFile(base, p) {
    try { return (await fsp.lstat((await locate(base, p)).abs)).isFile(); } catch { return false; }
  }
  // Removes the encrypted notes that are in files, on the owner's word. One that was changed since,
  // or whose file isn't there any more, stays.
  async function clearStore() {
    if (job && job.running) throw fail(409, 'The notes are still being copied');
    const base = await place();
    const gone = [];
    let kept = 0;
    for (const n of opts.store.all()) {
      const c = copied.get(n.id);
      let there = false;
      if (c && c.at === n.updated) {
        there = await isFile(base, c.p);
        for (const e of there ? [] : index.values()) { // or renamed outside
          if (e.v === c.v && await isFile(base, e.p)) { there = true; break; }
        }
      }
      if (there) gone.push(n.id); else kept++;
    }
    opts.store.remove(gone);
    for (const id of gone) copied.delete(id);
    saveCopied();
    return { removed: gone.length, kept };
  }

  // ---------- switching ----------
  function friendly(e) {
    if (e.status) return e;
    const who = process.getuid ? `user ${process.getuid()}, group ${process.getgid()} (PUID and PGID)` : 'its own user';
    const known = {
      EACCES: [403, `Flowchat runs as ${who}, which may not do that in this folder. Give that user access to it on the server`],
      EPERM: [403, `Flowchat runs as ${who}, which may not do that in this folder. Give that user access to it on the server`],
      EROFS: [403, 'This folder is mounted read-only. Give the container path "Shelf: files" Read/Write access'],
      ENOSPC: [507, 'The disk is full'], EDQUOT: [507, 'The disk is full'],
      ENOENT: [404, 'This note is no longer in the folder'], ELOOP: [404, 'There is no such note'], ENOTDIR: [404, 'There is no such note'],
      ENAMETOOLONG: [400, 'That name is too long'],
    }[e.code];
    if (known) return fail(known[0], known[1]);
    console.error(e);
    return fail(500, `The server could not do that (${e.code || 'error'})`);
  }
  function reset() {
    index = new Map(); folders = new Map(); texts.clear(); textSize = 0; moved.clear(); beside.clear(); touched.clear();
    ready = false; more = false; lastFull = lastQuick = 0; rev++;
  }
  async function configure(input) {
    if (typeof input.on !== 'boolean') throw fail(400, 'Say whether to switch it on or off');
    return serial(async () => {
      if (scanning) await scanning.catch(() => {});
      let { folder } = config;
      if (input.folder !== undefined) {
        folder = String(input.folder).replace(/\\/g, '/').split('/').map((s) => s.trim()).filter(Boolean).join('/');
        if (!folder) throw fail(400, 'Type the name of a folder');
        if (folder.length > 500 || /[\u0000-\u001f]/.test(folder) || folder.split('/').some((s) => s.startsWith('.'))) {
          throw fail(400, "Type a folder inside Shelf's files, such as Notes or documents/Notes. Hidden folders can't be used");
        }
      }
      if (input.on) {
        if (opts.readonly) throw fail(403, "Shelf's files are set to read only (SHELF_READONLY), so notes can't be kept there");
        try { await place(folder); } catch (e) {
          if (!e.absent) throw e;
          const top = await fsp.realpath(root);
          const make = folder.split('/'), there = [];
          while (make.length && fs.existsSync(path.join(top, ...there, make[0]))) there.push(make.shift());
          const up = await fsp.realpath(path.join(top, ...there));
          if (!below(up, top)) throw fail(409, `The folder "${folder}" leads out of Shelf's files`);
          if (lostOnUpdate(up)) throw fail(409, 'That folder would be inside the container, not on the server. Set "Shelf: files" in the container settings first');
          await makeFolder(up, make.join('/'));
        }
        const dir = await place(folder);
        await fsp.access(dir, fs.constants.R_OK | fs.constants.W_OK | fs.constants.X_OK);
      }
      const other = input.on && folder !== config.folder;
      config = { on: input.on, folder };
      saveConfig();
      reset();
      if (other) { // what was copied to the old folder can be copied to this one, unless it moved here too
        const base = await place();
        for (const [id, c] of copied) if (!(await isFile(base, c.p))) copied.delete(id);
        saveCopied();
        job = null;
        plus.forgetAll();
      }
      console.log(`Notes as files: ${config.on ? `on, in "${folder}"` : 'off'}`);
      broadcast('notefilesSet', { on: config.on });
      return { on: config.on, folder };
    });
  }
  // Typed as the first part of the path, a folder that isn't there becomes a new share on Unraid.
  function newShare() {
    try {
      const real = fs.realpathSync(root);
      const m = holding(readMounts(mountinfo), real);
      return !!m && m.at === real && m.root === '/' && m.type.startsWith('fuse.shfs');
    } catch { return false; }
  }

  /** Thousands of notes on a disk that has to wake up take a while: nobody waits for all of them. */
  async function firstLook() {
    const wait = new Promise((r) => { setTimeout(r, FIRST_MS).unref(); });
    await Promise.race([startScan(true), wait]);
    waited = waited || !ready;
  }
  async function state(session) {
    const out = {
      on: config.on, folder: config.folder, rev, maySet: session.maySet, readonly: !!opts.readonly, cloud: opts.cloud !== false,
      shares: newShare(), trashDays: opts.trashDays || 30, store: storeState(),
    };
    if (!config.on) return out;
    try {
      await place();
      if (!ready) await firstLook();
      else if (Date.now() - lastFull > 10e3) quietly(startScan(true));
    } catch (e) { return { ...out, notes: [], folders: [], problem: friendly(e).message }; }
    plus.sweep();
    return { ...out, rev, loading: !ready, notes: [...index.values()].map(card), folders: [...folders.keys()].filter(Boolean).sort(), more };
  }

  // ---------- for the Notes page (notemore.js) ----------
  const addFolders = (f) => { for (let d = f; ; d = dirOf(d)) { if (!folders.has(d)) folders.set(d, 0); if (!d) break; } };
  const plus = createMore({
    fail, opts, NOTE, ATTACH, MAX_NOTE, MAX_NOTES, LINK_TARGET, SHARE_TRASH, OWN_TRASH,
    cleanName, cleanFolder, partsOf, linkedPath, encode, decode, hash,
    get index() { return index; }, on: () => config.on, ready: () => ready, firstLook,
    place, locate, find, get, save, makeFolder, own, read, readIfThere, write, reserve, freeName, writeNew, attachments,
    learn, forget, tell, touch, serial, pool, textFor, mayWrite, friendly, toTrash, shareTop, addFolders,
    tellAll() { rev++; broadcast('notefiles', { rev, all: true }); },
    /** Looks through the folder now; what is under p came back a moment ago, so it isn't skipped as our own doing. */
    lookAgain(p) { if (p) for (const x of [...touched.keys()]) if (below(x, p)) touched.delete(x); quietly(startScan(true)); },
    dropFolder(f) { for (const d of [...folders.keys()]) if (below(d, f)) folders.delete(d); },
    moveEntry(from, to) {
      const e = index.get(from), text = texts.get(from);
      forget(from);
      index.set(to, { ...e, p: to });
      if (text) keepText(to, text.sig, text.text);
      follow(from, to);
      movedCopy(from, to);
    },
  });

  /** Answers /api/notefiles…; false when the address isn't one of these. who: {device, maySet}. */
  async function handle(req, res, url, who, { json, readJson, headers }) {
    const p = url.pathname, q = url.searchParams, m = req.method;
    const body = (kb) => readJson(req, kb * 1024);
    const ownerOnly = () => { if (!who.maySet) throw fail(403, 'Open Flowchat inside RaidPilot to change this'); };
    try {
      switch (`${m} ${p.slice('/api/notefiles'.length)}`) {
        case 'GET ': json(res, 200, await state(who)); return true;
        case 'PUT ': ownerOnly(); json(res, 200, await configure(await body(8))); return true;
        case 'POST /look': json(res, 200, await look(await body(16))); return true;
        case 'GET /note': if (!config.on) throw fail(409, 'Notes as files is switched off'); json(res, 200, await get(q.get('p') || '')); return true;
        case 'POST /note': json(res, 201, await create(await body(8 * 1024), who.device)); return true;
        case 'PUT /note': json(res, 200, await save(await body(8 * 1024), who.device)); return true;
        case 'DELETE /note': json(res, 200, await remove(q.get('p') || '')); return true;
        case 'GET /search': json(res, 200, config.on ? await search(q.get('q')) : { hits: [] }); return true;
        case 'GET /picture': if (!config.on) throw fail(404, 'There is no such picture'); await sendPicture(req, res, headers, q.get('p') || '', q.get('src') || ''); return true;
        case 'POST /picture': json(res, 201, await addPicture(q.get('p') || '', q.get('name') || '', req)); return true;
        case 'POST /copy': ownerOnly(); json(res, 200, copyStore()); return true;
        case 'POST /clear': ownerOnly(); json(res, 200, await clearStore()); return true;
        default: return (await plus.handle(req, res, url, who, { json, body, headers })) || false;
      }
    } catch (e) {
      const x = friendly(e);
      if (res.headersSent) { res.destroy(); return true; }
      json(res, x.status, { error: x.message, ...(x.gone || e.code === 'ENOENT' ? { gone: true } : {}), ...(x.full ? { full: true, notes: x.notes, others: x.others } : {}) });
      return true;
    }
  }

  // From the phone's Share: a note of its own, or more at the end of the one with this title at the top of
  // the folder. Read again when something else changed it meanwhile, so nothing that was typed is lost.
  async function share({ title, body, after }, by) {
    try {
      const p = after && title + '.md';
      const old = p && await get(p).catch((e) => { if (e.gone) return null; throw e; });
      if (!old) return await create({ title, body }, by);
      if (old.body === undefined) throw fail(409, `"${title}" is not a text file Flowchat can change`);
      return await save({ p, base: old.note.v, body: after(old.body) }, by);
    } catch (e) { const x = friendly(e); throw Object.assign(new Error(x.message), { status: x.status }); }
  }

  return { handle, share, get on() { return config.on; }, has: (n) => config.on && copied.get(n.id)?.at === n.updated, async idle() { await last; await scanning; await warming; } };
}

module.exports = { createNoteFiles, merge3, cleanName, linkedPath, pictureType, decode };
