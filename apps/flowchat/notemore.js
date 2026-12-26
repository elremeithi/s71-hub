'use strict';
// What the Notes page (public/notes) needs beyond reading and writing a note: favourites, older
// versions, folders, files of any kind, tags, links between notes, to-dos, a search that shows
// where it found something, bringing notes in from Nextcloud or a ZIP, and taking them out again.
//
// notefiles.js calls more(it) with what it has inside. Its rules hold here too: a file is never
// replaced unseen, changes happen one at a time (it.serial), and a path from a page always goes
// through it.locate, so it can't lead out of the notes folder.
const fs = require('node:fs');
const fsp = fs.promises;
const path = require('node:path');
const crypto = require('node:crypto');
const zlib = require('node:zlib');

const HISTORY = '.notes-history'; // beside the notes: <short hash of the path>/<time>.md
const KEEP = 100; // versions of one note
const EVERY_MS = 10 * 60e3; // one version in so long, while somebody writes
const DAY = 86400e3;
const MAX_FILE = 100 * 1024 * 1024; // an attachment
const MAX_ZIP = 4 * 1024 * 1024 * 1024 - 1;
const JUNK = /^(__MACOSX|Thumbs\.db|desktop\.ini)$/i;

const dirOf = (p) => (p.includes('/') ? p.slice(0, p.lastIndexOf('/')) : '');
const nameOf = (p) => p.slice(p.lastIndexOf('/') + 1);
const join = (dir, name) => (dir ? dir + '/' + name : name);
const same = (s) => s.normalize('NFC').toLowerCase();
const { fold } = require('./find.js');

// ---------- what is in a note ----------
const clip = (s) => (s.length > 4000 ? s.slice(0, 4000) : s);
/** The lines of a note outside code blocks, with their numbers, and its front matter. */
function* plainLines(text) {
  const lines = text.split('\n');
  let i = 0, fence = '';
  if (lines[0] === '---') { const end = lines.findIndex((l, n) => n > 0 && /^(---|\.\.\.)\s*$/.test(l)); if (end > 0) i = end + 1; }
  for (; i < lines.length; i++) {
    const f = /^\s{0,3}(?:>\s?)*(`{3,}|~{3,})(.*)$/.exec(clip(lines[i]));
    if (fence) { if (f && f[1][0] === fence[0] && f[1].length >= fence.length && !f[2].trim()) fence = ''; continue; }
    if (f && !(f[1][0] === '`' && f[2].includes('`'))) { fence = f[1]; continue; }
    yield [i, lines[i]];
  }
}
function frontTags(text) {
  if (!text.startsWith('---\n')) return [];
  const head = text.slice(4).split(/\n(?:---|\.\.\.)\s*(?:\n|$)/, 1)[0].slice(0, 4000).split('\n');
  const at = head.findIndex((l) => /^tags?\s*:/i.test(l));
  if (at < 0) return [];
  const rest = head[at].replace(/^tags?\s*:\s*/i, '');
  const list = rest ? rest.replace(/^\[|\]\s*$/g, '').split(/[,\s]+/) : [];
  if (!rest) for (const l of head.slice(at + 1)) { const m = /^\s*-\s+(.+)$/.exec(l); if (!m) break; list.push(m[1]); }
  return list.map((t) => t.replace(/^["'#]+|["']+$/g, '').trim()).filter((t) => /^[\p{L}\p{N}][\p{L}\p{M}\p{N}_/-]{0,60}$/u.test(t));
}
const TASK = /^(\s*(?:>\s*)*(?:[-*+]|\d{1,9}[.)])\s+\[)([ xX])(\]\s+)(.*)$/;
const TAG = /(^|[\s(,;])#([\p{L}\p{M}\p{N}_/-]*[\p{L}][\p{L}\p{M}\p{N}_/-]*)/gu;
/** Tags, links to other notes, and how many to-dos are done, for the list. */
function facts(text) {
  const tags = new Map(), links = new Set();
  let done = 0, all = 0;
  for (const t of frontTags(text)) tags.set(same(t), t);
  for (const [, raw] of plainLines(text)) {
    const task = TASK.exec(raw);
    if (task) { all++; if (task[2] !== ' ') done++; }
    if (!raw.includes('#') && !raw.includes('[')) continue;
    const line = clip(raw).replace(/`[^`]*`/g, ' ');
    if (links.size < 200) {
      for (const m of line.matchAll(/!?\[\[([^[\]|#^]{1,300})(?:[#^][^[\]|]*)?(?:\|[^[\]]*)?\]\]/g)) if (m[1].trim()) links.add(m[1].trim());
      for (const m of line.matchAll(/\]\(<?([^()<>\s]{1,600}\.(?:md|markdown))(?:#[^)]*)?>?\)/gi)) if (!/^[a-z][a-z0-9+.-]*:/i.test(m[1])) { try { links.add(':' + decodeURIComponent(m[1])); } catch { /* a plain % */ } }
    }
    if (tags.size >= 60 || !line.includes('#')) continue;
    for (const m of line.replace(/\bhttps?:\/\/\S+|\]\([^)]*\)|\[\[[^\]]*\]\]/g, ' ').matchAll(TAG)) {
      const t = m[2].replace(/^[/-]+|[/-]+$/g, '');
      if (t && t.length <= 60 && !(/^[0-9a-f]{3,8}$/i.test(t) && /\d/.test(t)) && !tags.has(same(t))) tags.set(same(t), t); // not a colour
    }
  }
  return { g: tags.size ? [...tags.values()] : undefined, l: links.size ? [...links] : undefined, k: all ? [done, all] : undefined };
}

// ---------- ZIP files ----------
const CRC = (() => { const t = new Uint32Array(256); for (let n = 0; n < 256; n++) { let c = n; for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1; t[n] = c >>> 0; } return t; })();
const crc32 = zlib.crc32 || ((b) => { let c = ~0; for (let i = 0; i < b.length; i++) c = CRC[(c ^ b[i]) & 255] ^ (c >>> 8); return ~c >>> 0; });

/** Lists a ZIP file by its own table of contents: [{name, size, packed, method, at, date, dir}]. */
async function zipList(fh, size) {
  const bad = () => Object.assign(new Error("This isn't a ZIP file that can be read"), { status: 400 });
  const tail = Buffer.alloc(Math.min(size, 65557 + 20));
  await fh.read(tail, 0, tail.length, size - tail.length);
  let e = -1;
  for (let i = tail.length - 22; i >= 0; i--) if (tail.readUInt32LE(i) === 0x06054b50) { e = i; break; }
  if (e < 0) throw bad();
  let count = tail.readUInt16LE(e + 10), length = tail.readUInt32LE(e + 12), at = tail.readUInt32LE(e + 16);
  if (e >= 20 && tail.readUInt32LE(e - 20) === 0x07064b50) { // the large kind, which Nextcloud makes
    const big = Buffer.alloc(56);
    const { bytesRead } = await fh.read(big, 0, 56, Number(tail.readBigUInt64LE(e - 20 + 8)));
    if (bytesRead < 56 || big.readUInt32LE(0) !== 0x06064b50) throw bad();
    count = Number(big.readBigUInt64LE(32)); length = Number(big.readBigUInt64LE(40)); at = Number(big.readBigUInt64LE(48));
  }
  if (length > 256 * 1024 * 1024 || at + length > size || count > 200000) throw bad();
  const toc = Buffer.alloc(length);
  await fh.read(toc, 0, length, at);
  const out = [];
  for (let i = 0; out.length < count && i + 46 <= length;) {
    if (toc.readUInt32LE(i) !== 0x02014b50) throw bad();
    const flags = toc.readUInt16LE(i + 8), n = toc.readUInt16LE(i + 28), x = toc.readUInt16LE(i + 30), c = toc.readUInt16LE(i + 32);
    let packed = toc.readUInt32LE(i + 20), real = toc.readUInt32LE(i + 24), from = toc.readUInt32LE(i + 42);
    const raw = toc.subarray(i + 46, i + 46 + n);
    const d = toc.readUInt16LE(i + 14), t = toc.readUInt16LE(i + 12);
    let date = new Date(1980 + (d >> 9), ((d >> 5) & 15) - 1, d & 31, t >> 11, (t >> 5) & 63, (t & 31) * 2);
    let name = null;
    for (let j = i + 46 + n, end = j + x; j + 4 <= end;) {
      const id = toc.readUInt16LE(j), len = toc.readUInt16LE(j + 2), v = toc.subarray(j + 4, Math.min(end, j + 4 + len));
      let k = 0;
      const wide = () => { const r = k + 8 <= v.length ? Number(v.readBigUInt64LE(k)) : 0; k += 8; return r; };
      if (id === 1) { if (real === 0xffffffff) real = wide(); if (packed === 0xffffffff) packed = wide(); if (from === 0xffffffff) from = wide(); }
      if (id === 0x5455 && v.length >= 5 && v[0] & 1) date = new Date(v.readUInt32LE(1) * 1000); // the exact time
      if (id === 0x7075 && v.length > 5) name = v.toString('utf8', 5);
      j += 4 + len;
    }
    if (name === null) name = flags & 0x800 || !Buffer.from(raw.toString('utf8')).compare(raw) ? raw.toString('utf8') : raw.toString('latin1');
    name = name.replace(/\\/g, '/');
    out.push({ name, size: real, packed, method: toc.readUInt16LE(i + 10), at: from, locked: !!(flags & 1), date: Number.isNaN(date.getTime()) ? new Date() : date, dir: name.endsWith('/') });
    i += 46 + n + x + c;
  }
  return out;
}
/** One file out of a ZIP, never more than it said it was. */
async function zipRead(fh, f) {
  if (f.locked) throw new Error('it has a password');
  if (f.packed > f.size * 1.01 + 1000) throw new Error('the ZIP file is damaged'); // packing never adds more
  const head = Buffer.alloc(30);
  await fh.read(head, 0, 30, f.at);
  if (head.readUInt32LE(0) !== 0x04034b50) throw new Error('the ZIP file is damaged');
  const data = Buffer.alloc(f.packed);
  const { bytesRead } = await fh.read(data, 0, f.packed, f.at + 30 + head.readUInt16LE(26) + head.readUInt16LE(28));
  if (bytesRead !== f.packed) throw new Error('the ZIP file is cut off');
  if (f.method === 0) return data;
  if (f.method !== 8) throw new Error('it is packed in a way this page can\'t read');
  return new Promise((ok, no) => zlib.inflateRaw(data, { maxOutputLength: Math.max(1, f.size) }, (e, b) => (e ? no(new Error('the ZIP file is damaged')) : ok(b))));
}
/** Writes a ZIP to a stream, file by file. */
function zipWriter(out) {
  const toc = [];
  let at = 0, count = 0;
  const put = (b) => { at += b.length; return out.write(b) ? null : new Promise((r) => { const go = () => { out.off('drain', go); out.off('close', go); r(); }; out.on('drain', go); out.on('close', go); }); };
  return {
    async add(name, data, date) {
      const n = Buffer.from(name), small = await new Promise((ok, no) => zlib.deflateRaw(data, (e, b) => (e ? no(e) : ok(b))));
      const packed = small.length < data.length ? small : data, method = packed === small ? 8 : 0;
      if (at + packed.length + 1e6 > MAX_ZIP || count >= 65000) throw new Error('more than fits in one ZIP file');
      const d = new Date(date);
      const year = Math.max(1980, d.getFullYear());
      const h = Buffer.alloc(26);
      h.writeUInt16LE(20, 0); h.writeUInt16LE(0x800, 2); h.writeUInt16LE(method, 4);
      h.writeUInt16LE((d.getHours() << 11) | (d.getMinutes() << 5) | (d.getSeconds() >> 1), 6);
      h.writeUInt16LE(((year - 1980) << 9) | ((d.getMonth() + 1) << 5) | d.getDate(), 8);
      h.writeUInt32LE(crc32(data) >>> 0, 10); h.writeUInt32LE(packed.length, 14); h.writeUInt32LE(data.length, 18); h.writeUInt16LE(n.length, 22);
      const rest = Buffer.alloc(14); // no comment, first disk, plain file; and where it starts
      rest.writeUInt32LE(at, 10);
      toc.push(Buffer.from([0x50, 0x4b, 1, 2, 20, 0]), h, rest, n);
      count++;
      await put(Buffer.concat([Buffer.from([0x50, 0x4b, 3, 4]), h, n]));
      await put(packed);
    },
    async end() {
      const t = Buffer.concat(toc), e = Buffer.alloc(22);
      e.writeUInt32LE(0x06054b50, 0); e.writeUInt16LE(count, 8); e.writeUInt16LE(count, 10); e.writeUInt32LE(t.length, 12); e.writeUInt32LE(at, 16);
      await put(Buffer.concat([t, e]));
      out.end();
    },
  };
}

/** A note of Google Keep (Takeout: Keep/<title>.json) as Markdown; null when it's something else. */
function fromKeep(o) {
  if (!o || typeof o !== 'object' || typeof o.isTrashed !== 'boolean' && typeof o.isArchived !== 'boolean') return null;
  if (o.isTrashed) return { skip: true };
  const lines = [];
  if (typeof o.textContent === 'string') lines.push(o.textContent);
  if (Array.isArray(o.listContent)) lines.push(o.listContent.map((x) => `- [${x.isChecked ? 'x' : ' '}] ${String(x.text || '').replace(/\n/g, ' ')}`).join('\n'));
  if (Array.isArray(o.attachments)) for (const a of o.attachments) if (typeof a.filePath === 'string') lines.push(`![](${encodeURI(a.filePath).replace(/[()]/g, (c) => '%' + c.charCodeAt(0).toString(16))})`);
  if (Array.isArray(o.annotations)) for (const a of o.annotations) if (typeof a.url === 'string' && /^https?:/.test(a.url) && !lines.join('\n').includes(a.url)) lines.push(`[${String(a.title || a.url).replace(/[[\]\n]/g, ' ')}](${a.url.replace(/[()\s]/g, encodeURIComponent)})`);
  const labels = (Array.isArray(o.labels) ? o.labels : []).map((l) => '#' + String(l.name || '').trim().replace(/\s+/g, '-')).filter((l) => l.length > 1);
  if (labels.length) lines.push(labels.join(' '));
  return { title: String(o.title || '').trim(), text: lines.filter(Boolean).join('\n\n') + '\n', date: Number(o.userEditedTimestampUsec) / 1000 || 0, fav: o.isPinned === true, archived: o.isArchived === true };
}

function more(it) {
  const { fail, opts, NOTE, ATTACH } = it;
  const META = path.join(opts.data, 'notefiles-meta.json'); // {fav: [paths], brought: {"host/id": {p, v}}}
  let meta = { fav: [], brought: {} };
  try { const m = JSON.parse(fs.readFileSync(META, 'utf8')); if (Array.isArray(m.fav)) meta = { fav: m.fav.filter((x) => typeof x === 'string'), brought: m.brought && typeof m.brought === 'object' ? m.brought : {} }; } catch { /* none yet */ }
  let fav = new Set(meta.fav);
  function saveMeta() {
    meta.fav = [...fav];
    fs.writeFileSync(META + '.tmp', JSON.stringify(meta));
    fs.renameSync(META + '.tmp', META);
  }
  const tellNotes = (ps) => it.tell({ set: ps.map((p) => it.index.get(p)).filter(Boolean) });

  // ---------- favourites ----------
  function favour({ p, on }) {
    if (!it.index.has(p)) throw fail(404, 'There is no such note', { gone: true });
    if (on) fav.add(p); else fav.delete(p);
    saveMeta();
    tellNotes([p]);
    return { ok: true };
  }

  // ---------- older versions ----------
  const box = (base, p) => path.join(base, HISTORY, crypto.createHash('sha256').update(p).digest('hex').slice(0, 20));
  async function times(dir) {
    try { return (await fsp.readdir(dir)).map((n) => (/^(\d{13})\.md$/.exec(n) || [])[1]).filter(Boolean).map(Number).sort((a, b) => a - b); } catch { return []; }
  }
  // Which of these times are kept: all of the last day, one a day for a month, then one a week.
  function thin(list, now = Date.now()) {
    const keep = new Set(), slots = new Set();
    for (const t of [...list].reverse()) {
      const age = now - t;
      const slot = age < DAY ? `t${t}` : age < 30 * DAY ? `d${Math.floor(t / DAY)}` : `w${Math.floor(t / DAY / 7)}`;
      if (slots.has(slot)) continue;
      slots.add(slot);
      if (keep.size < KEEP) keep.add(t);
    }
    return list.filter((t) => !keep.has(t));
  }
  /** Before a note gets another text: keeps the one it has, unless one was kept a moment ago. */
  async function before(base, at, cur, next) {
    if (!cur || cur.bad || !cur.text.trim() || cur.text === next) return;
    await moves;
    const dir = box(base, at.p), had = await times(dir);
    const lost = cur.text.length - next.length; // a lot went away at once: always worth keeping
    if (had.length && Date.now() - had[had.length - 1] < EVERY_MS && !(lost > 200 && lost > cur.text.length / 4)) return;
    const when = Math.min(Date.now(), Math.max(Math.round(cur.st.mtimeMs), (had[had.length - 1] || 0) + 1));
    try {
      for (const d of [path.join(base, HISTORY), dir]) {
        try { await fsp.mkdir(d); await it.own(d); } catch (e) { if (e.code !== 'EEXIST') throw e; }
        if (!(await fsp.lstat(d)).isDirectory()) return;
      }
      const f = path.join(dir, `${when}.md`);
      await fsp.writeFile(f, cur.text, { flag: 'wx' }).catch((e) => { if (e.code !== 'EEXIST') throw e; });
      await it.own(f);
      for (const t of thin([...had, when])) await fsp.rm(path.join(dir, `${t}.md`), { force: true });
    } catch (e) { console.warn(`Notes: the version before wasn't kept: ${e.code || e.message}`); } // saving matters more
  }
  let moves = Promise.resolve(); // one after the other
  const moveHistory = (from, to) => (moves = moves.then(() => carryHistory(from, to)));
  async function carryHistory(from, to) {
    try {
      const base = await it.place(), a = box(base, from), b = box(base, to);
      const list = await times(a);
      if (!list.length) return;
      if (!fs.existsSync(b)) { await fsp.rename(a, b); return; }
      for (const t of list) await fsp.rename(path.join(a, `${t}.md`), path.join(b, `${t}.md`));
      await fsp.rmdir(a);
    } catch { /* it's only history */ }
  }
  async function versionsOf(p) {
    await moves;
    const base = await it.place(), at = await it.find(base, p), dir = box(base, at.p), out = [];
    for (const t of (await times(dir)).reverse()) { try { out.push({ at: t, s: (await fsp.stat(path.join(dir, `${t}.md`))).size }); } catch { /* gone meanwhile */ } }
    return { versions: out };
  }
  async function version(p, t) {
    if (!/^\d{13}$/.test(t)) throw fail(404, 'There is no such version');
    const base = await it.place(), at = await it.find(base, p);
    try { return { at: Number(t), body: await fsp.readFile(path.join(box(base, at.p), `${t}.md`), 'utf8') }; } catch { throw fail(404, 'There is no such version'); }
  }
  // The history of notes that are gone goes after two months; once a day is enough.
  let swept = 0;
  async function sweep() {
    if (Date.now() - swept < DAY || !it.ready()) return;
    swept = Date.now();
    if ([...fav].some((p) => !it.index.has(p))) { fav = new Set([...fav].filter((p) => it.index.has(p))); saveMeta(); }
    try {
      const base = await it.place(), top = path.join(base, HISTORY), mine = new Set([...it.index.keys()].map((p) => nameOf(box(base, p))));
      for (const d of await fsp.readdir(top)) {
        if (mine.has(d) || !/^[0-9a-f]{20}$/.test(d)) continue;
        const dir = path.join(top, d), list = await times(dir);
        if (Date.now() - (await fsp.stat(dir)).mtimeMs < 60 * DAY) continue;
        for (const t of list) await fsp.rm(path.join(dir, `${t}.md`), { force: true });
        await fsp.rmdir(dir).catch(() => {});
      }
    } catch { /* none yet */ }
  }

  // ---------- when a note moves ----------
  function renamed(from, to) {
    let changed = false;
    if (fav.delete(from)) { fav.add(to); changed = true; }
    for (const b of Object.values(meta.brought)) if (b.p === from) { b.p = to; changed = true; }
    if (changed) saveMeta();
  }
  const titleOf = (p) => nameOf(p).replace(NOTE, '');
  /** What [[name]] means, seen from a note: the one with that path, or that title, the nearest first. */
  function resolve(from, link) {
    if (link.startsWith(':')) { const p = it.linkedPath(from, encodeURI(link.slice(1))); return p && it.index.has(p) ? p : null; }
    const want = same(link.replace(NOTE, '').replace(/^\/+/, ''));
    let best = null;
    for (const p of it.index.keys()) {
      const full = same(p.replace(NOTE, ''));
      if (full === want) return p;
      if (full.endsWith('/' + want) && (!best || (dirOf(p) === dirOf(from)) > (dirOf(best) === dirOf(from)) || ((dirOf(p) === dirOf(from)) === (dirOf(best) === dirOf(from)) && p.length < best.length))) best = p;
    }
    return best;
  }
  const escaped = (s) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  /** After a note got another name or folder: the notes that link to it are changed along. who: its links before. */
  async function relink(who, from, to) {
    let n = 0;
    for (const [p, links] of who) {
      const q = p === from ? to : p;
      try {
        const base = await it.place(), at = await it.locate(base, q), cur = await it.read(at.abs);
        if (cur.bad) continue;
        let text = cur.text;
        for (const l of links) {
          if (l.startsWith(':')) {
            const rel = path.posix.relative(dirOf(q) || '.', to);
            const old = l.slice(1);
            for (const o of new Set([old, encodeURI(old), encodeURIComponent(old).replace(/%2F/g, '/')])) text = text.split(`](${o}`).join(`](${encodeURI(rel).replace(/[()]/g, (c) => '%' + c.charCodeAt(0).toString(16))}`);
          } else {
            const next = l.includes('/') || titleTaken(to) ? to.replace(NOTE, '') : titleOf(to);
            text = text.replace(new RegExp(`\\[\\[${escaped(l)}(?=[\\]|#^])`, 'g'), () => `[[${next}`);
          }
        }
        if (text === cur.text) continue;
        it.touch(q);
        await before(base, at, cur, text);
        if (await it.write(at, it.encode(text, cur), cur, { date: cur.st.mtime })) { const e = await it.learn(at, text); it.tell({ set: [e] }); n++; }
      } catch { /* that one keeps its old link */ }
    }
    return n;
  }
  const titleTaken = (p) => { const t = same(titleOf(p)); let n = 0; for (const x of it.index.keys()) if (same(titleOf(x)) === t) n++; return n > 1; };
  const linkers = (p) => { const out = []; for (const e of it.index.values()) { const l = (e.l || []).filter((x) => resolve(e.p, x) === p); if (l.length) out.push([e.p, l]); } return out; };

  // ---------- folders ----------
  const folderPath = (p) => { const parts = it.partsOf(p); return parts.join('/'); };
  async function addFolder({ p }) {
    it.mayWrite();
    const f = it.cleanFolder(p);
    if (!f) throw fail(400, 'Give the folder a name');
    return it.serial(async () => {
      const base = await it.place();
      it.touch(f);
      await it.makeFolder(base, f);
      it.addFolders(f);
      it.tellAll();
      return { p: f };
    });
  }
  async function moveFolder({ p, to }) {
    it.mayWrite();
    const from = folderPath(p), next = it.cleanFolder(to);
    if (!next) throw fail(400, 'Give the folder a name');
    if (next === from) return { p: next };
    if (next.startsWith(from + '/')) throw fail(400, "A folder can't go into itself");
    return it.serial(async () => {
      const base = await it.place(), at = await it.locate(base, from);
      if (!(await fsp.lstat(at.abs)).isDirectory()) throw fail(404, 'There is no such folder');
      const up = await it.makeFolder(base, dirOf(next));
      const abs = path.join(up, nameOf(next));
      let there = null;
      try { there = await fsp.lstat(abs); } catch (e) { if (e.code !== 'ENOENT') throw e; }
      const same = there && there.ino === (await fsp.lstat(at.abs)).ino; // only other capitals
      if (there && !same) throw fail(409, `There is a folder "${next}" already`);
      const under = [...it.index.keys()].filter((x) => x.startsWith(from + '/')), linked = under.map((x) => [x, linkers(x)]);
      it.touch(from, next, ...under, ...under.map((x) => next + x.slice(from.length)));
      await fsp.rename(at.abs, abs);
      for (const x of under) { const y = next + x.slice(from.length); it.moveEntry(x, y); }
      it.dropFolder(from); it.addFolders(next);
      it.tellAll();
      for (const [x, who] of linked) {
        const y = next + x.slice(from.length);
        const rest = who.map(([q, l]) => [q.startsWith(from + '/') ? next + q.slice(from.length) : q, l.filter((s) => (s.startsWith(':') ? !q.startsWith(from + '/') : s.includes('/')))]).filter((w) => w[1].length);
        if (rest.length) await relink(rest, x, y);
      }
      return { p: next };
    });
  }
  async function removeFolder(p, all) {
    it.mayWrite();
    const f = folderPath(p);
    return it.serial(async () => {
      const base = await it.place(), at = await it.locate(base, f);
      if (!(await fsp.lstat(at.abs)).isDirectory()) throw fail(404, 'There is no such folder');
      let notes = 0, others = 0;
      const walk = async (dir) => { for (const d of await fsp.readdir(dir, { withFileTypes: true })) { if (d.isDirectory()) await walk(path.join(dir, d.name)); else if (!dir.slice(at.abs.length).split('/').some((s) => ATTACH.test(s))) { if (NOTE.test(d.name)) notes++; else others++; } } };
      await walk(at.abs);
      if (!all && notes + others > 0) throw fail(409, `There ${notes + others === 1 ? 'is' : 'are'} still ${[notes && `${notes} ${notes === 1 ? 'note' : 'notes'}`, others && `${others} other ${others === 1 ? 'file' : 'files'}`].filter(Boolean).join(' and ')} in it`, { full: true, notes, others });
      const under = [...it.index.keys()].filter((x) => x.startsWith(f + '/'));
      it.touch(f, ...under);
      if (notes + others) await it.toTrash(base, at); else await fsp.rm(at.abs, { recursive: true });
      for (const x of under) it.forget(x);
      it.dropFolder(f);
      it.tellAll();
      return { ok: true, notes, others };
    });
  }

  // ---------- files of any kind ----------
  async function addFile(note, name, req) {
    it.mayWrite();
    const base = await it.place();
    const said = Number(req.headers['content-length']);
    if (said > MAX_FILE) throw fail(413, 'The file is too large (100 MB at most)');
    const tmp = path.join(base, `.notes-${crypto.randomBytes(8).toString('hex')}.part`);
    try {
      const fh = await fsp.open(tmp, 'wx', 0o666);
      let size = 0;
      try { for await (const c of req) { size += c.length; if (size > MAX_FILE) throw fail(413, 'The file is too large (100 MB at most)'); await fh.write(c); } } finally { await fh.close(); }
      await it.own(tmp);
      const dot = /\.[a-z0-9]{1,8}$/i.exec(String(name || '')), stem = it.cleanName(String(name || '').slice(0, dot ? dot.index : undefined)).replace(/[()[\]]/g, '').trim() || 'file';
      const ext = dot ? dot[0] : '';
      return await it.serial(async () => {
        const at = await it.find(base, note), cur = await it.readIfThere(at);
        if (!cur || cur.bad) throw fail(404, 'This note is no longer in the folder', { gone: true });
        const [boxName, dir] = await it.attachments(at, cur.text);
        for (let i = 0; i < 20; i++) {
          const file = await it.freeName(dir, stem, ext), abs = path.join(dir, file);
          if (!(await it.reserve(abs))) continue;
          await fsp.rename(tmp, abs);
          return { name: file, size, src: `${boxName}/${encodeURIComponent(file).replace(/[()]/g, (c) => '%' + c.charCodeAt(0).toString(16))}` };
        }
        throw fail(500, 'No free name was found for this file');
      });
    } finally { await fsp.rm(tmp, { force: true }).catch(() => {}); }
  }

  // ---------- searching ----------
  // Notes in small plain letters, kept while there's room, so that typing on doesn't fold them all again.
  const lows = new Map();
  let held = 0;
  function folded(p, text) {
    const was = lows.get(p);
    if (was && was.text === text) return was.low;
    if (was) { held -= was.low.length; lows.delete(p); }
    const low = fold(text);
    if (held + low.length < 40e6) { lows.set(p, { text, low }); held += low.length; }
    return low;
  }
  /** Words, "exact words", #tag, folder:name, -not. Where each note has them, best first. */
  async function search(q) {
    const want = [], typed = [], not = [], tags = [], folders = [];
    for (const m of String(q || '').slice(0, 500).matchAll(/(-?)(?:(folder|in):)?(?:"([^"]+)"|(\S+))/gi)) {
      const s = fold(m[3] || m[4] || '');
      if (!s) continue;
      if (m[2]) folders.push(s); else if (m[1]) not.push(s); else if (!m[3] && /^#[^#\s]+$/.test(s)) tags.push(s.slice(1)); else { want.push(s); typed.push(same(m[3] || m[4])); }
    }
    if (!want.length && !tags.length && !folders.length && !not.length) return { hits: [] };
    const base = await it.place(), hits = [];
    if (!it.ready()) await it.firstLook(); // Flowchat has just started, for this search maybe
    await it.pool([...it.index.values()], 8, async (e) => {
      if (folders.length && !folders.every((f) => fold(dirOf(e.p)).includes(f))) return;
      if (tags.length && !tags.every((t) => (e.g || []).some((x) => fold(x) === t || fold(x).startsWith(t + '/')))) return;
      const title = fold(titleOf(e.p)), text = want.length || not.length ? await it.textFor(base, e) : '', low = folded(e.p, text);
      if (not.some((w) => title.includes(w) || low.includes(w))) return;
      let score = fav.has(e.p) ? 2 : 0;
      const at = [];
      for (const w of want) {
        const i = low.indexOf(w), inTitle = title.includes(w) || fold(e.p).includes(w);
        if (i < 0 && !inTitle) return;
        if (title.startsWith(w)) score += 30; else if (title.includes(w)) score += 20; else if (inTitle) score += 5;
        if (i >= 0) { at.push(i); score += Math.min(5, low.split(w, 6).length - 1); }
      }
      let line = '', n = 0;
      if (at.length) { // the lines are the same ones, also where a folded one is shorter
        const i = Math.min(...at);
        for (let j = low.indexOf('\n'); j >= 0 && j < i; j = low.indexOf('\n', j + 1)) n++;
        const whole = text.split('\n', n + 1)[n] || '', k = Math.max(0, i - low.lastIndexOf('\n', i - 1) - 61);
        line = (k ? '…' : '') + whole.slice(k, k + 200).trim();
      }
      hits.push({ p: e.p, x: line, n, score, m: e.m });
    });
    hits.sort((a, b) => b.score - a.score || b.m - a.m);
    return { hits: hits.slice(0, 500).map(({ p, x, n }) => ({ p, x, n })), words: typed, more: hits.length > 500 };
  }

  // ---------- to-dos ----------
  async function todos() {
    const base = await it.place(), out = [];
    const list = [...it.index.values()].filter((e) => e.k).sort((a, b) => b.m - a.m);
    for (const e of list) {
      const text = await it.textFor(base, e), items = [];
      let head = '';
      for (const [n, l] of plainLines(text)) {
        const h = /^#{1,6}\s+(.+?)\s*#*$/.exec(clip(l));
        if (h) { head = h[1]; continue; }
        const t = TASK.exec(l);
        if (t) items.push({ n, l, t: t[4].slice(0, 500), d: t[2] !== ' ', h: head || undefined });
        if (items.length >= 500) break;
      }
      if (items.length) out.push({ p: e.p, items });
      if (out.length >= 300) break;
    }
    return { notes: out };
  }
  /** Ticks one line. Its number may be off by now, so the line itself is looked for. */
  async function tick({ p, n, l, on }, by) {
    it.mayWrite();
    const { body, note } = await it.get(p);
    if (body === undefined) throw fail(409, 'This file is not a text file');
    const lines = body.split('\n');
    const i = lines[n] === l ? n : lines.indexOf(l);
    if (i < 0 || !TASK.test(lines[i])) throw fail(409, 'This to-do was changed meanwhile');
    lines[i] = lines[i].replace(TASK, (_, a, x, b, c) => a + (on ? 'x' : ' ') + b + c);
    const out = await it.save({ p: note.p, base: note.v, body: lines.join('\n') }, by);
    return { note: out.note, l: lines[i], n: i };
  }

  // ---------- recently deleted ----------
  const boxes = async () => { const base = await it.place(); return [[path.join(base, it.OWN_TRASH), base, base], [path.join(it.shareTop(base), it.SHARE_TRASH), it.shareTop(base), base]]; };
  async function trash() {
    const out = [];
    for (const [i, [dir, top, base]] of (await boxes()).entries()) {
      let names = [];
      try { names = (await fsp.readdir(dir)).filter((n) => /^\d{8}-\d{6}-[0-9a-f]{8}\.json$/.test(n)); } catch { continue; }
      await it.pool(names.sort().reverse().slice(0, 3000), 8, async (n) => {
        try {
          const was = JSON.parse(await fsp.readFile(path.join(dir, n), 'utf8')).path;
          if (typeof was !== 'string') return;
          const abs = path.resolve(top, was), slot = n.slice(0, -5);
          if (!abs.startsWith(base + '/')) return;
          const st = await fsp.lstat(path.join(dir, slot, path.basename(abs)));
          if (!(st.isDirectory() || st.isFile() && NOTE.test(abs))) return;
          const [, y, mo, d, h, mi, s] = /^(\d{4})(\d\d)(\d\d)-(\d\d)(\d\d)(\d\d)/.exec(slot);
          out.push({ id: `${i}/${slot}`, p: path.relative(base, abs), at: Date.UTC(y, mo - 1, d, h, mi, s), folder: st.isDirectory() || undefined, s: st.isFile() ? st.size : undefined });
        } catch { /* half gone */ }
      });
    }
    return { items: out.sort((a, b) => b.at - a.at).slice(0, 500), days: opts.trashDays || 30 };
  }
  async function trashed(id) {
    const m = /^([01])\/(\d{8}-\d{6}-[0-9a-f]{8})$/.exec(String(id));
    if (!m) throw fail(404, "This isn't in the trash any more");
    const [dir, top, base] = (await boxes())[Number(m[1])];
    const slot = path.join(dir, m[2]);
    try {
      const abs = path.resolve(top, JSON.parse(await fsp.readFile(slot + '.json', 'utf8')).path);
      if (!abs.startsWith(base + '/')) throw new Error('elsewhere');
      const file = path.join(slot, path.basename(abs));
      return { slot, base, p: path.relative(base, abs), file, st: await fsp.lstat(file) };
    } catch { throw fail(404, "This isn't in the trash any more"); }
  }
  async function restore({ id }) {
    it.mayWrite();
    return it.serial(async () => {
      const t = await trashed(id);
      const dir = await it.makeFolder(t.base, it.partsOf(t.p).slice(0, -1).join('/'));
      const ext = t.st.isDirectory() ? '' : (NOTE.exec(t.p) || [''])[0], stem = nameOf(t.p).slice(0, ext ? -ext.length : undefined);
      for (let i = 0; i < 20; i++) {
        const name = await it.freeName(dir, stem, ext), abs = path.join(dir, name);
        if (t.st.isDirectory() ? fs.existsSync(abs) : !(await it.reserve(abs))) continue;
        await fsp.rename(t.file, abs);
        await fsp.rm(t.slot + '.json', { force: true });
        await fsp.rmdir(t.slot).catch(() => {});
        const p = join(dirOf(t.p), name);
        if (t.st.isDirectory()) { it.lookAgain(p); return { p, folder: true }; }
        const cur = await it.read(abs);
        const e = await it.learn({ p, dir, name, abs }, cur.text || '');
        it.tell({ set: [e] });
        return { p };
      }
      throw fail(500, 'No free name was found');
    });
  }

  // ---------- bringing notes in ----------
  // one that was cut off by a restart would stay for good, and go into every backup
  for (const n of fs.existsSync(opts.data) ? fs.readdirSync(opts.data) : []) if (/^import-[0-9a-f]{12}\.zip$/.test(n)) fs.rmSync(path.join(opts.data, n), { force: true });
  let job = null; // {what, running, done, total, added, same, files, failed: [{title, why}]}
  const shown = () => job && { ...job, stop: undefined, failed: job.failed.slice(0, 100), failures: job.failed.length };
  function begin(what) {
    it.mayWrite();
    if (job && job.running) throw fail(409, 'Notes are still being brought in');
    job = { what, running: true, done: 0, total: 0, added: 0, same: 0, files: 0, failed: [] };
    return job;
  }
  function run(j, work) {
    work().catch((e) => { j.failed.push({ title: '', why: it.friendly(e).message }); }).finally(() => {
      j.running = false;
      try { saveMeta(); } catch (e) { j.failed.push({ title: '', why: e.message }); }
      it.lookAgain();
      it.tellAll();
      opts.broadcast('notesJob', shown());
      console.log(`Notes: ${j.added} brought in from ${j.what}, ${j.same} were here already, ${j.failed.length} failed`);
    });
    return shown();
  }
  const step = (j) => { j.done++; if (j.done % 10 === 0) opts.broadcast('notesJob', shown()); };
  /** Puts one note where it was, or beside the one that is there. Returns {p, same}. */
  async function bring(p, text, { date, key, favourite }) {
    text = text.replace(/\r\n?/g, '\n').replace(/\0/g, '');
    if (Buffer.byteLength(text) > it.MAX_NOTE) throw new Error('it is longer than 2 MB');
    return it.serial(async () => {
      const base = await it.place();
      if (it.index.size >= it.MAX_NOTES) throw new Error(`there is room for ${it.MAX_NOTES} notes`);
      const folder = it.cleanFolder(dirOf(p)), ext = (NOTE.exec(nameOf(p)) || ['.md'])[0], stem = it.cleanName(nameOf(p).replace(NOTE, '')) || 'New note';
      const mark = (q, v) => { if (key) meta.brought[key] = { p: q, v }; if (favourite) fav.add(q); };
      const v = it.hash(text);
      // Brought in before, and not changed here since: it gets the newer text.
      const had = key && meta.brought[key];
      if (had && it.index.has(had.p)) {
        const at = await it.locate(base, had.p), cur = await it.readIfThere(at);
        if (cur && !cur.bad && cur.v === v) { mark(had.p, v); return { p: had.p, same: true }; }
        if (cur && !cur.bad && cur.v === had.v) {
          it.touch(at.p);
          await before(base, at, cur, text);
          if (await it.write(at, it.encode(text, cur), cur, { date, sync: false })) { await it.learn(at, text); mark(at.p, v); return { p: at.p }; }
        }
      }
      const first = join(folder, stem + ext);
      try { const cur = await it.readIfThere(await it.locate(base, first)); if (cur && !cur.bad && cur.v === v) { if (!it.index.has(first)) await it.learn(await it.locate(base, first), text); mark(first, v); return { p: first, same: true }; } } catch (e) { if (!e.gone) throw e; }
      const at = await it.writeNew(base, folder, stem, ext, Buffer.from(text), { date, sync: false });
      await it.learn(at, text);
      mark(at.p, v);
      return { p: at.p };
    });
  }
  /** A picture or another file of a note, at the same place as it was. True when it's there now. */
  async function bringFile(p, data, date) {
    const parts = it.partsOf(p, true);
    return it.serial(async () => {
      const base = await it.place();
      let dir = base;
      for (const s of parts.slice(0, -1).map((x) => (ATTACH.test(x) ? x : it.cleanFolder(x)))) { // as the folder of its note is named
        dir = path.join(dir, s);
        try { await fsp.mkdir(dir); await it.own(dir); } catch (e) { if (e.code !== 'EEXIST') throw e; }
        if (!(await fsp.lstat(dir)).isDirectory()) throw new Error(`"${s}" is not a folder`);
      }
      const abs = path.join(dir, parts[parts.length - 1]);
      try { await fsp.writeFile(abs, data, { flag: 'wx' }); } catch (e) {
        if (e.code !== 'EEXIST') throw e;
        if ((await fsp.lstat(abs)).size === data.length) return false;
        throw new Error('another file with that name is there');
      }
      await it.own(abs);
      if (date) await fsp.utimes(abs, date, date).catch(() => {});
      return true;
    });
  }
  const why = (e) => (e.code ? it.friendly(e).message : e.message);

  async function fromZip(req, into) {
    const j = begin('a ZIP file');
    const tmp = path.join(opts.data, `import-${crypto.randomBytes(6).toString('hex')}.zip`);
    let size = 0, fh, list;
    const target = it.cleanFolder(into);
    try {
      const { bavail, bsize } = await fsp.statfs(opts.data), said = Number(req.headers['content-length']) || 0;
      if (said + 200e6 > bavail * bsize) throw fail(507, 'There is too little free space for this ZIP file where RaidPilot keeps its data');
      const w = await fsp.open(tmp, 'wx', 0o600);
      try { for await (const c of req) { size += c.length; if (size > MAX_ZIP) throw fail(413, 'The ZIP file is too large (4 GB at most)'); await w.write(c); } } finally { await w.close(); }
      fh = await fsp.open(tmp, 'r');
      list = (await zipList(fh, size)).filter((f) => !f.dir && f.name && !f.name.startsWith('/') && !f.name.split('/').some((s, i, all) => !s || JUNK.test(s) || (s.startsWith('.') && !(ATTACH.test(s) && i < all.length - 1)))); // hidden files are of no note
      if (!list.length) throw fail(400, 'There are no notes in this ZIP file');
    } catch (e) {
      j.running = false; job = null;
      if (fh) await fh.close();
      await fsp.rm(tmp, { force: true });
      throw e;
    }
    return run(j, async () => {
      try {
        // Everything in one folder ("Notes/…"): that folder isn't needed again.
        const tops = new Set(list.map((f) => f.name.split('/')[0]));
        const strip = tops.size === 1 && list.every((f) => f.name.includes('/')) ? [...tops][0].length + 1 : 0;
        const keep = list.some((f) => /(^|\/)Keep\/[^/]+\.json$/.test(f.name));
        const notes = list.filter((f) => NOTE.test(f.name) || keep && /\.json$/i.test(f.name)), files = list.filter((f) => !notes.includes(f) && !(keep && /\.html$/i.test(f.name)));
        j.total = notes.length + files.length;
        for (const f of files) {
          let p = f.name.slice(strip);
          try {
            if (keep) p = nameOf(p);
            if (f.size > MAX_FILE) throw new Error('it is larger than 100 MB');
            if (await bringFile(join(target, p), await zipRead(fh, f), f.date)) j.files++;
          } catch (e) { j.failed.push({ title: p.slice(-120), why: why(e) }); } finally { step(j); }
        }
        for (const f of notes) {
          let p = f.name.slice(strip);
          try {
            if (f.size > it.MAX_NOTE * 2) throw new Error('it is longer than 2 MB');
            const raw = await zipRead(fh, f);
            let text, date = f.date, favourite = false;
            if (keep && /\.json$/i.test(f.name)) {
              let o = null;
              try { o = JSON.parse(raw.toString('utf8')); } catch { /* something else */ }
              const k = fromKeep(o);
              if (!k || k.skip) continue;
              text = k.text; favourite = k.fav; if (k.date) date = new Date(k.date);
              const first = k.text.split('\n').map((l) => l.replace(/^[\s#>*+-]+(\[.\])?\s*/, '').trim()).find(Boolean) || 'Note';
              p = join(k.archived ? 'Archive' : '', (it.cleanName(k.title) || it.cleanName(first.slice(0, 80)) || 'Note') + '.md');
              if (k.archived) text = text.replace(/!\[\]\((?!https?:)/g, '![](../');
            } else {
              const got = it.decode(raw);
              if (!got) throw new Error('it is not a text file in UTF-8');
              text = got.text;
            }
            const r = await bring(join(target, p), text, { date, favourite });
            if (r.same) j.same++; else j.added++;
          } catch (e) { j.failed.push({ title: p.slice(-120), why: why(e) }); } finally { step(j); }
        }
      } finally { await fh.close(); await fsp.rm(tmp, { force: true }); }
    });
  }

  // Nextcloud Notes, through its own interface: https://github.com/nextcloud/notes/tree/main/docs/api
  async function fromNextcloud({ url, user, pass, folder }) {
    let base;
    try { base = new URL(/^https?:\/\//i.test(String(url).trim()) ? String(url).trim() : 'https://' + String(url).trim()); } catch { throw fail(400, "Type Nextcloud's address, such as https://cloud.example.com"); }
    base = base.origin + base.pathname.replace(/\/(index\.php|apps|login|settings|remote\.php)(\/.*)?$/, '').replace(/\/+$/, '');
    if (!user || !pass) throw fail(400, 'Type the user name and an app password');
    const target = it.cleanFolder(folder);
    const j = begin('Nextcloud');
    const headers = { Authorization: 'Basic ' + Buffer.from(`${user}:${pass}`).toString('base64'), 'OCS-APIRequest': 'true', 'User-Agent': 'RaidPilot' };
    // The password goes to that address alone: a redirect elsewhere isn't followed.
    async function ask(p, max, accept) {
      let u = base + p;
      for (let hop = 0; ; hop++) {
        const r = await fetch(u, { headers: { ...headers, Accept: accept || 'application/json' }, redirect: 'manual', signal: AbortSignal.timeout(120e3) });
        if (r.status >= 300 && r.status < 400 && hop < 3) {
          const to = new URL(r.headers.get('location') || '', u), was = new URL(u);
          if (to.hostname !== was.hostname || (was.protocol === 'https:' && to.protocol !== 'https:')) throw Object.assign(new Error(`it sends on to ${to.host}`), { status: 502 });
          u = to.href; continue;
        }
        if (!r.ok) { await r.body?.cancel(); throw Object.assign(new Error(`Nextcloud answered ${r.status}`), { http: r.status }); }
        const parts = [];
        let n = 0;
        for await (const c of r.body) { n += c.length; if (n > max) throw new Error('the answer is too large'); parts.push(c); }
        return Buffer.concat(parts);
      }
    }
    let list;
    try { list = JSON.parse((await ask('/index.php/apps/notes/api/v1/notes', 512 * 1024 * 1024)).toString('utf8')); if (!Array.isArray(list)) throw new Error('no list'); } catch (e) {
      if (e instanceof SyntaxError || e.message === 'no list') e.http = 404; // another page answered
      j.running = false; job = null;
      if (e.http === 401) throw fail(400, "Nextcloud doesn't take this user name and password. Make an app password under Settings → Security in Nextcloud");
      if (e.http === 404) throw fail(400, "There is no Notes app at this address. Check the address, and that Notes is switched on in Nextcloud");
      throw fail(400, e.http || e.status ? e.message : `Nextcloud can't be reached at ${base}: ${e.cause?.code || e.cause?.message || e.message}`);
    }
    let home = 'Notes';
    try { home = String(JSON.parse((await ask('/index.php/apps/notes/api/v1/settings', 65536)).toString('utf8')).notesPath || 'Notes'); } catch { /* older ones have none */ }
    const host = new URL(base).host + new URL(base).pathname.replace(/\/$/, '') + '/' + user;
    j.total = list.length;
    return run(j, async () => {
      const got = new Set();
      await it.pool(list, 3, async (n) => {
        const title = String(n.title || 'Untitled');
        try {
          if (typeof n.content !== 'string') throw new Error(n.error ? String(n.errorMessage || 'Nextcloud can\'t read it') : 'it came without a text');
          const cat = String(n.category || '').split('/').filter(Boolean).join('/');
          const r = await bring(join(target, join(cat, (it.cleanName(title) || 'Untitled') + '.md')), n.content, { date: new Date((Number(n.modified) || Date.now() / 1000) * 1000), key: `${host}#${n.id}`, favourite: n.favorite === true });
          if (r.same) j.same++; else j.added++;
          for (const m of n.content.matchAll(it.LINK_TARGET)) {
            const from = it.linkedPath(join(cat, 'x.md'), m[1]);
            if (!from || (!from.old && NOTE.test(from))) continue;
            const src = from.old || (cat && from.startsWith(cat + '/') ? from.slice(cat.length + 1) : from), id = `${cat}|${src}`;
            if (got.has(id)) continue;
            got.add(id);
            try {
              const enc = (p) => p.split('/').map(encodeURIComponent).join('/');
              let data = null;
              if (!from.old) try { data = await ask(`/remote.php/dav/files/${encodeURIComponent(user)}/${enc(join(home, from))}`, MAX_FILE, '*/*'); } catch (e) { if (e.http !== 404 && e.http !== 403) throw e; }
              data = data || await ask(`/index.php/apps/notes/api/v1.4/attachment/${encodeURIComponent(n.id)}?path=${encodeURIComponent(src)}`, MAX_FILE, '*/*');
              if (await bringFile(join(target, from.old ? join(cat, `.attachments.${n.id}/${from.old}`) : from), data)) j.files++;
            } catch (e) { j.failed.push({ title: `${title}: ${nameOf(src)}`.slice(0, 160), why: why(e) }); }
          }
        } catch (e) { j.failed.push({ title: title.slice(0, 120), why: why(e) }); } finally { step(j); }
      });
    });
  }

  // ---------- taking notes out ----------
  async function exportZip(res, headers, folder) {
    const base = await it.place(), f = folder ? folderPath(folder) : '';
    const top = f ? (await it.locate(base, f)).abs : base;
    if (!(await fsp.lstat(top)).isDirectory()) throw fail(404, 'There is no such folder');
    const name = `${(f ? nameOf(f) : 'Notes').replace(/["\\]/g, '_')} ${new Date().toISOString().slice(0, 10)}.zip`;
    res.writeHead(200, { ...headers, 'Content-Type': 'application/zip', 'Cache-Control': 'no-store', 'Content-Disposition': `attachment; filename="${name.replace(/[^\x20-\x7e]/g, '_')}"; filename*=UTF-8''${encodeURIComponent(name)}` });
    const z = zipWriter(res);
    const walk = async (dir, rel) => {
      for (const d of (await fsp.readdir(dir, { withFileTypes: true })).sort((a, b) => (a.name < b.name ? -1 : 1))) {
        if (res.destroyed) return;
        const abs = path.join(dir, d.name), p = join(rel, d.name);
        if (d.name.startsWith('.') && !ATTACH.test(d.name)) continue;
        if (d.isDirectory()) { await walk(abs, p); continue; }
        if (!d.isFile()) continue;
        const st = await fsp.stat(abs);
        if (st.size > MAX_FILE) continue;
        await z.add(p, await fsp.readFile(abs), st.mtime);
      }
    };
    try { await walk(top, ''); await z.end(); } catch (e) { console.warn(`Notes: the ZIP file wasn't finished: ${e.code || e.message}`); res.destroy(); }
  }

  /** The addresses of this file; undefined when it's none of them. */
  async function handle(req, res, url, who, { json, body, headers }) {
    const q = url.searchParams, m = req.method, on = () => { if (!it.on()) throw fail(409, 'Notes as files is switched off'); };
    const p = url.pathname.slice('/api/notefiles'.length);
    // Another server is asked, and many files come in: from the hub's own page only, as for the folder.
    const ownerOnly = () => { if (!who.maySet) throw fail(403, 'Open Notes inside RaidPilot to do this'); };
    switch (`${m} ${p}`) {
      case 'PUT /fav': on(); json(res, 200, favour(await body(16))); return true;
      case 'GET /versions': on(); json(res, 200, await versionsOf(q.get('p') || '')); return true;
      case 'GET /version': on(); json(res, 200, await version(q.get('p') || '', q.get('at') || '')); return true;
      case 'POST /folder': json(res, 201, await addFolder(await body(16))); return true;
      case 'PUT /folder': json(res, 200, await moveFolder(await body(16))); return true;
      case 'DELETE /folder': json(res, 200, await removeFolder(q.get('p') || '', q.get('all') === '1')); return true;
      case 'POST /file': json(res, 201, await addFile(q.get('p') || '', q.get('name') || '', req)); return true;
      case 'GET /find': on(); json(res, 200, await search(q.get('q'))); return true;
      case 'GET /todos': on(); json(res, 200, await todos()); return true;
      case 'PUT /todo': json(res, 200, await tick(await body(64), who.device)); return true;
      case 'GET /trash': on(); json(res, 200, await trash()); return true;
      case 'POST /trash': json(res, 200, await restore(await body(16))); return true;
      case 'POST /import': ownerOnly(); json(res, 202, await fromZip(req, q.get('folder') || '')); return true;
      case 'POST /nextcloud': ownerOnly(); if (it.opts.cloud === false) throw fail(403, 'Notes can only be fetched from a Nextcloud by the owner of RaidPilot. Use a ZIP file'); json(res, 202, await fromNextcloud(await body(16))); return true;
      case 'GET /job': json(res, 200, { job: shown() }); return true;
      case 'GET /export': on(); await exportZip(res, headers, q.get('folder') || ''); return true;
      default: return undefined;
    }
  }

  return { handle, facts, before, renamed, moveHistory, linkers, relink, sweep, isFav: (p) => fav.has(p), forgetAll() { fav = new Set(); meta.brought = {}; saveMeta(); } };
}

module.exports = { more, facts, zipList, zipRead, zipWriter, fromKeep, plainLines };
