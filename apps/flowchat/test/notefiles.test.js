'use strict';
// Notes as files: run with  node --test apps/flowchat/test/*.test.js
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const http = require('node:http');
const { createNoteFiles, merge3, cleanName, linkedPath, pictureType, decode } = require('../notefiles.js');

const PNG = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==', 'base64');
const wait = (ms) => new Promise((r) => setTimeout(r, ms));

// A server with nothing but the notes, on folders of its own.
async function rig(t, { on = true, folder = 'Notes', stored = [], files = {}, maySet = true, ...opts } = {}) {
  const dir = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'notefiles-')));
  const root = path.join(dir, 'shelf'), data = path.join(dir, 'data');
  fs.mkdirSync(root); fs.mkdirSync(data);
  for (const [p, text] of Object.entries(files)) put(p, text);
  function put(p, text) {
    const full = path.join(root, p);
    fs.mkdirSync(path.dirname(full), { recursive: true });
    fs.writeFileSync(full, text);
  }
  const events = [];
  const sealed = new Map();
  const state = { stored: [...stored] };
  const make = () => createNoteFiles({
    root, data, trashDays: 30, container: false, ...opts,
    broadcast: (event, d) => events.push([event, JSON.parse(JSON.stringify(d))]),
    readSealed: (f, _, d) => sealed.get(f) || d, writeSealed: (f, _, v) => sealed.set(f, JSON.parse(JSON.stringify(v))),
    store: { all: () => state.stored, remove: (ids) => { state.stored = state.stored.filter((n) => !ids.includes(n.id)); } },
  });
  let nf = make();
  const json = (res, status, body) => { res.writeHead(status, { 'Content-Type': 'application/json' }); res.end(JSON.stringify(body)); };
  const readJson = async (req, limit) => { let s = ''; for await (const c of req) { s += c; if (s.length > limit) throw Object.assign(new Error('too large'), { status: 413 }); } return JSON.parse(s || '{}'); };
  const server = http.createServer(async (req, res) => {
    const who = { device: req.headers['x-device'] || 'test', maySet };
    if (!(await nf.handle(req, res, new URL(req.url, 'http://x'), who, { json, readJson, headers: { 'X-Content-Type-Options': 'nosniff' } }))) json(res, 404, { error: 'Not found' });
  });
  await new Promise((r) => server.listen(0, '127.0.0.1', r));
  t.after(async () => { server.close(); await nf.idle().catch(() => {}); fs.rmSync(dir, { recursive: true, force: true }); });
  const base = `http://127.0.0.1:${server.address().port}/api/notefiles`;
  async function call(method, p = '', body, raw) {
    const res = await fetch(base + p, { method, body: raw || (body && JSON.stringify(body)) });
    const type = res.headers.get('content-type') || '';
    const out = type.includes('json') ? await res.json() : Buffer.from(await res.arrayBuffer());
    return { status: res.status, headers: res.headers, body: out };
  }
  const q = encodeURIComponent;
  const r = {
    root, data, events, call, put, state, sealed,
    q, full: (p) => path.join(root, folder, p),
    text: (p) => fs.readFileSync(path.join(root, folder, p), 'utf8'),
    has: (p) => fs.existsSync(path.join(root, folder, p)),
    list: async () => { const x = (await call('GET')).body; await nf.idle(); return x; },
    names: async () => (await call('GET')).body.notes.map((n) => n.p).sort(),
    open: async (p) => (await call('GET', `/note?p=${q(p)}`)).body,
    save: async (body) => call('PUT', '/note', body),
    look: async (o = {}) => { await call('POST', '/look', o); await nf.idle(); },
    idle: () => nf.idle(),
    restart: () => { nf = make(); },
    // every file below the notes folder, hidden ones too
    all: (d = path.join(root, folder)) => fs.readdirSync(d, { recursive: true, withFileTypes: true }).filter((e) => e.isFile()).map((e) => path.relative(d, path.join(e.parentPath, e.name))).sort(),
  };
  if (on) assert.equal((await call('PUT', '', { on: true, folder })).status, 200);
  return r;
}

test('merging only when it is certain', () => {
  const base = 'title\n\none\n\ntwo\n\nthree\n';
  assert.equal(merge3(base, base.replace('one', 'ONE'), base.replace('three', 'THREE')), 'title\n\nONE\n\ntwo\n\nTHREE\n');
  assert.equal(merge3(base, base.replace('one', 'ONE'), base), base.replace('one', 'ONE'));
  assert.equal(merge3(base, base, base.replace('one', 'ONE')), base.replace('one', 'ONE'));
  assert.equal(merge3(base, base.replace('one', 'ONE'), base.replace('one', 'ONE')), base.replace('one', 'ONE'), 'the same change twice');
  assert.equal(merge3(base, base.replace('one', 'ONE'), base.replace('one', 'uno')), null, 'the same line');
  assert.equal(merge3('a\nb\nc', 'A\nb\nc', 'a\nB\nc'), null, 'lines that touch');
  assert.equal(merge3('a\nb', 'a\nb\nmine', 'a\nb\ntheirs'), null, 'both added at the end');
  assert.equal(merge3(base, 'title\n', base.replace('two', 'TWO')), null, 'one removed what the other changed');
  // Whatever it merges holds every line that either side added.
  let seed = 7;
  const rnd = (n) => (seed = (seed * 1103515245 + 12345) % 2147483648) % n;
  let merged = 0;
  for (let i = 0; i < 4000; i++) {
    const o = Array.from({ length: 3 + rnd(8) }, () => 'l' + rnd(5));
    const change = (who) => {
      const l = [...o];
      for (let k = 0; k < 1 + rnd(2); k++) {
        const at = rnd(l.length + 1);
        if (rnd(3)) l.splice(at, rnd(2), `${who}${i}-${k}`); else l.splice(at, 1);
      }
      return l;
    };
    const a = change('a'), b = change('b');
    const out = merge3(o.join('\n'), a.join('\n'), b.join('\n'));
    if (out === null) continue;
    merged++;
    const lines = out.split('\n');
    for (const l of [...a, ...b]) if (/^[ab]\d+-/.test(l)) assert.ok(lines.includes(l), `${l} lost: ${o} | ${a} | ${b} -> ${out}`);
    const back = merge3(o.join('\n'), b.join('\n'), a.join('\n'));
    assert.equal(back, out, 'the same whoever comes first');
  }
  assert.ok(merged > 500, `only ${merged} merged`);
});

test('names that every system takes', () => {
  assert.equal(cleanName(' Meeting 10:30 / plans? '), 'Meeting 10-30 - plans');
  assert.equal(cleanName('../../etc/passwd'), '-..-etc-passwd');
  assert.equal(cleanName('.hidden'), 'hidden');
  assert.equal(cleanName('CON'), '_CON');
  assert.equal(cleanName('com1.txt'), '_com1.txt');
  assert.equal(cleanName('invoice\u202egnp.md\u0000\n'), 'invoice gnp.md');
  assert.equal(cleanName('قائمة التسوق'), 'قائمة التسوق');
  assert.equal(cleanName('...'), '');
  assert.ok(Buffer.byteLength(cleanName('ق'.repeat(300))) <= 180);
  assert.equal(cleanName('👍'.repeat(100)), '👍'.repeat(45), 'no half characters');
});

test('where a picture link leads', () => {
  assert.equal(linkedPath('a.md', '.attachments.12/my%20pic.png'), '.attachments.12/my pic.png');
  assert.equal(linkedPath('Work/a.md', '.attachments.12/image%20\\(1\\).png'), 'Work/.attachments.12/image (1).png');
  assert.equal(linkedPath('Work/a.md', '../x.png'), 'x.png');
  assert.equal(linkedPath('a.md', '<b c.png>'), 'b c.png');
  assert.equal(linkedPath('a.md', '100%.png'), '100%.png');
  assert.deepEqual(linkedPath('a.md', 'text://image?imageFileName=p%20q.png'), { old: 'p q.png' });
  for (const bad of ['../x.png', '..%2f..%2fetc%2fpasswd', '%2e%2e/x.png', '/etc/passwd', '//example.com/x.png', 'https://example.com/x.png', 'javascript:alert(1)',
    'data:image/png;base64,AA', 'file:///etc/passwd', '.s71-trash/x.png', '.attachments.12', '.attachments.12/.x.png', 'x%00.png', '..\\x.png', 'text://image?imageFileName=..%2Fx.png', '', '#a', '?x']) {
    assert.equal(linkedPath('a.md', bad), null, bad);
  }
});

test('pictures are known by their content, text by its encoding', () => {
  assert.equal(pictureType(PNG), 'png');
  assert.equal(pictureType(Buffer.from('<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>')), '');
  assert.equal(pictureType(Buffer.from('<html><script>alert(1)</script></html>')), '');
  assert.equal(decode(Buffer.from([0xc7, 0xe1, 0xd3])), null, 'Windows-1256');
  assert.equal(decode(Buffer.from('\ufeffhi', 'utf16le')), null);
  assert.deepEqual(decode(Buffer.from('\ufeffa\r\nb')), { text: 'a\nb', bom: true, crlf: true });
});

test('off until switched on, and nothing is lost by switching off', async (t) => {
  const r = await rig(t, { on: false });
  const s = (await r.call('GET')).body;
  assert.equal(s.on, false);
  assert.equal(s.notes, undefined);
  assert.ok(!fs.existsSync(path.join(r.root, 'Notes')), 'no folder is made before that');
  assert.equal((await r.call('POST', '/note', { title: 'x' })).status, 409);
  assert.equal((await r.call('PUT', '', { on: true, folder: 'documents/Notes' })).status, 200);
  await r.call('POST', '/note', { title: 'x', body: 'text' });
  const file = path.join(r.root, 'documents/Notes/x.md');
  assert.equal(fs.readFileSync(file, 'utf8'), 'text');
  assert.deepEqual(JSON.parse(fs.readFileSync(path.join(r.data, 'notefiles.json'), 'utf8')), { on: true, folder: 'documents/Notes' });
  assert.equal((await r.call('PUT', '', { on: false })).status, 200);
  assert.equal(fs.readFileSync(file, 'utf8'), 'text');
  assert.equal((await r.call('GET', '/note?p=x.md')).status, 409);
});

test('only the hub’s own page may switch it, change the folder or copy the encrypted notes', async (t) => {
  const r = await rig(t, { on: false, maySet: false });
  for (const [m, p] of [['PUT', ''], ['POST', '/copy'], ['POST', '/clear']]) assert.equal((await r.call(m, p, { on: true, folder: 'x' })).status, 403);
  assert.ok(!fs.existsSync(path.join(r.root, 'x')));
});

test('the folder stays inside Shelf’s files', async (t) => {
  const r = await rig(t, { on: false });
  const out = fs.mkdtempSync(path.join(os.tmpdir(), 'outside-'));
  t.after(() => fs.rmSync(out, { recursive: true, force: true }));
  fs.symlinkSync(out, path.join(r.root, 'link'));
  fs.mkdirSync(path.join(r.root, 'real/Notes'), { recursive: true });
  fs.symlinkSync('real', path.join(r.root, 'inside'));
  fs.writeFileSync(path.join(r.root, 'file'), '');
  for (const folder of ['', '/', '..', '../x', 'a/../../x', '.hidden', 'a/.s71-trash', 'link', 'link/new', 'file', 'file/x', 'a\u0000b']) {
    const x = await r.call('PUT', '', { on: true, folder });
    assert.ok(x.status >= 400 && x.status < 500, `${JSON.stringify(folder)}: ${x.status}`);
  }
  assert.deepEqual(fs.readdirSync(out), []);
  assert.equal((await r.call('GET')).body.on, false);
  assert.equal((await r.call('PUT', '', { on: true, folder: 'inside/Notes' })).status, 200, 'a link to another place in Shelf is fine');
});

test('never in the container’s own storage, which an update throws away', async (t) => {
  const file = path.join(fs.mkdtempSync(path.join(os.tmpdir(), 'mounts-')), 'mountinfo');
  t.after(() => fs.rmSync(path.dirname(file), { recursive: true, force: true }));
  fs.writeFileSync(file, '1 0 0:1 / / rw - overlay overlay rw\n');
  const r = await rig(t, { on: false, container: true, mountinfo: file });
  const x = await r.call('PUT', '', { on: true, folder: 'Notes' });
  assert.equal(x.status, 409);
  assert.match(x.body.error, /Shelf: files/);
  assert.ok(!fs.existsSync(path.join(r.root, 'Notes')));
  fs.appendFileSync(file, `2 1 0:2 /mnt/user ${r.root} rw - fuse.shfs shfs rw\n`);
  assert.equal((await r.call('PUT', '', { on: true, folder: 'Notes' })).status, 200);
});

test('a folder copied over from Nextcloud Notes', async (t) => {
  const r = await rig(t, { on: false, files: {
    'Notes/Shopping.md': '- [ ] milk\n- [x] bread\n',
    'Notes/Work/Plan.md': '# Plan\n\n![image (1).png](.attachments.4711/image%20\\(1\\).png)\n',
    'Notes/Work/.attachments.4711/image (1).png': PNG,
    'Notes/Work/Clients/Old one.txt': 'text',
    'Notes/سفر/رحلة.md': 'مرحبا',
    'Notes/Work/list.org': '* not Markdown', 'Notes/Work/photo.png': PNG, 'Notes/.hidden.md': 'x', 'Notes/.s71-trash/a/b.md': 'x',
  } });
  const day = new Date('2024-03-05T10:00:00Z');
  fs.utimesSync(path.join(r.root, 'Notes/Shopping.md'), day, day);
  await r.call('PUT', '', { on: true, folder: 'Notes' });
  const s = await r.list();
  const by = Object.fromEntries((await r.call('GET')).body.notes.map((n) => [n.p, n]));
  assert.deepEqual(Object.keys(by).sort(), ['Shopping.md', 'Work/Clients/Old one.txt', 'Work/Plan.md', 'سفر/رحلة.md'].sort());
  assert.equal(by['Shopping.md'].m, day.getTime());
  assert.deepEqual([by['Work/Plan.md'].t, by['Work/Plan.md'].f], ['Plan', 'Work']);
  assert.equal(by['Shopping.md'].snip, '- [ ] milk\n- [x] bread');
  assert.deepEqual(s.folders.sort(), ['Work', 'Work/Clients', 'سفر'].sort());
  const pic = await r.call('GET', `/picture?p=${r.q('Work/Plan.md')}&src=${r.q('.attachments.4711/image%20\\(1\\).png')}`);
  assert.equal(pic.status, 200);
  assert.equal(pic.headers.get('content-type'), 'image/png');
  assert.ok(pic.body.equals(PNG));
  const old = await r.call('GET', `/picture?p=${r.q('Work/Plan.md')}&src=${r.q('text://image?imageFileName=image%20(1).png')}`);
  assert.equal(old.status, 200, 'as Nextcloud 22 to 24 wrote it');
  // Looking at notes changes nothing on disk.
  assert.equal(fs.statSync(r.full('Shopping.md')).mtimeMs, day.getTime());
  assert.equal(r.all().length, 9);
});

test('writing, renaming and moving', async (t) => {
  const r = await rig(t);
  const a = (await r.call('POST', '/note', { title: 'Plan: a/b?', folder: 'Work', body: 'one' })).body.note;
  assert.equal(a.p, 'Work/Plan- a-b.md');
  const same = (await r.call('POST', '/note', { title: 'plan- A-B', folder: 'Work' })).body.note;
  assert.equal(same.p, 'Work/plan- A-B (2).md', 'capitals alone don’t make a name free');
  let x = await r.save({ p: a.p, base: a.v, body: 'two' });
  assert.equal(x.status, 200);
  assert.equal(r.text(a.p), 'two');
  x = await r.save({ p: a.p, title: 'Plans', folder: 'Home/2026' });
  assert.equal(x.body.note.p, 'Home/2026/Plans.md');
  assert.equal(r.text('Home/2026/Plans.md'), 'two');
  assert.ok(!r.has(a.p));
  // a page that still has the old name
  x = await r.save({ p: a.p, base: x.body.note.v, body: 'three' });
  assert.equal(x.body.note.p, 'Home/2026/Plans.md');
  assert.equal(r.text('Home/2026/Plans.md'), 'three');
  // back to the old name: names never lead in a circle
  await r.save({ p: 'Home/2026/Plans.md', title: 'Plan- a-b', folder: 'Work' });
  await r.call('DELETE', `/note?p=${r.q('Work/Plan- a-b.md')}`);
  assert.equal((await r.call('GET', `/note?p=${r.q('Work/Plan- a-b.md')}`)).status, 404);
  x = await r.save({ p: same.p, title: '' });
  assert.equal(x.body.note.p, 'Work/New note.md');
  assert.deepEqual(r.all().filter((f) => /part$/.test(f)), [], 'no temporary files left');
});

test('a new title never replaces a file', async (t) => {
  const r = await rig(t, { files: { 'Notes/a.md': 'A', 'Notes/b.md': 'B' } });
  const x = await r.save({ p: 'a.md', title: 'b' });
  assert.equal(x.body.note.p, 'b (2).md');
  assert.equal(x.body.renamed, 'b (2)');
  assert.equal(r.text('b.md'), 'B');
  assert.equal(r.text('b (2).md'), 'A');
});

test('an outside change while a note is open: merged when certain, else both are kept', async (t) => {
  const start = 'title\n\none\n\ntwo\n\nthree\n';
  const r = await rig(t, { files: { 'Notes/n.md': start } });
  await r.list();
  const n = await r.open('n.md');
  r.put('Notes/n.md', start.replace('three', 'THREE'));
  let x = (await r.save({ p: 'n.md', base: n.note.v, body: start.replace('one', 'ONE') })).body;
  assert.equal(x.merged, true);
  assert.equal(x.body, 'title\n\nONE\n\ntwo\n\nTHREE\n');
  assert.equal(r.text('n.md'), x.body);
  // The page typed on from what it had sent: that is its base, not the merged text.
  x = (await r.save({ p: 'n.md', base: x.sent, body: start.replace('one', 'ONE!') })).body;
  assert.equal(r.text('n.md'), 'title\n\nONE!\n\ntwo\n\nTHREE\n', 'the outside change is still there');
  // The same line: the page's text stays in the note, the file's goes beside it.
  const v = x.note.v;
  r.put('Notes/n.md', 'title\n\nfrom outside\n\ntwo\n\nTHREE\n');
  x = (await r.save({ p: 'n.md', base: v, body: 'title\n\nfrom here\n\ntwo\n\nTHREE\n' })).body;
  assert.match(x.copy, /^n \(other version, \d{4}-\d\d-\d\d \d\d\.\d\d\)\.md$/);
  assert.match(r.text('n.md'), /from here/);
  assert.match(r.text(x.copy), /from outside/);
  assert.ok(r.events.some(([e, d]) => e === 'notefiles' && d.both && d.both.p === 'n.md' && d.both.copy === x.copy));
  // A program that keeps putting its version back makes no pile of copies.
  const first = x.copy;
  r.put('Notes/n.md', 'title\n\nfrom outside\n\ntwo\n\nTHREE\n');
  x = (await r.save({ p: 'n.md', base: x.note.v, body: 'title\n\nfrom here again\n\ntwo\n\nTHREE\n' })).body;
  assert.equal(x.copy, first);
  // A page from before a restart of the server: its base isn't known any more, so both are kept.
  r.restart();
  r.put('Notes/n.md', start);
  x = (await r.save({ p: 'n.md', base: 'f'.repeat(32), body: 'typed long ago' })).body;
  assert.equal(r.text(x.copy), start);
  assert.equal(r.text('n.md'), 'typed long ago');
  // No base at all: never written over unseen.
  x = (await r.save({ p: 'n.md', body: 'blind' })).body;
  assert.equal(r.text(x.copy), 'typed long ago');
});

test('a note deleted outside while it is open is saved again', async (t) => {
  const r = await rig(t, { files: { 'Notes/Work/n.md': 'one' } });
  await r.list();
  const n = await r.open('Work/n.md');
  fs.rmSync(r.full('Work'), { recursive: true });
  const x = (await r.save({ p: 'Work/n.md', base: n.note.v, body: 'one and more' })).body;
  assert.equal(x.again, true);
  assert.equal(r.text('Work/n.md'), 'one and more');
});

test('many saves at once from two pages lose nothing', async (t) => {
  const r = await rig(t, { files: { 'Notes/n.md': 'start' } });
  const n = await r.open('n.md');
  await Promise.all(Array.from({ length: 12 }, (_, i) => r.save({ p: 'n.md', base: n.note.v, body: 'text ' + i })));
  const all = r.all().map((f) => r.text(f));
  for (let i = 0; i < 12; i++) assert.ok(all.includes('text ' + i), 'text ' + i);
});

test('files keep their line ends, byte order mark, mode and owner', async (t) => {
  const r = await rig(t, { files: { 'Notes/w.md': '\ufeffone\r\ntwo\r\n' } });
  fs.chmodSync(r.full('w.md'), 0o640);
  const root = process.getuid() === 0;
  if (root) fs.chownSync(r.full('w.md'), 1234, 1235);
  const n = await r.open('w.md');
  assert.equal(n.body, 'one\ntwo\n');
  const x = await r.save({ p: 'w.md', base: n.note.v, body: 'one\nTWO\n' });
  assert.equal(x.body.copy, undefined);
  assert.equal(r.text('w.md'), '\ufeffone\r\nTWO\r\n');
  const st = fs.statSync(r.full('w.md'));
  assert.equal(st.mode & 0o777, 0o640);
  if (root) assert.deepEqual([st.uid, st.gid], [1234, 1235]);
});

test('what isn’t UTF-8 text, or is too big, is never changed', async (t) => {
  const legacy = Buffer.from([0xc7, 0xe1, 0xd3, 0xe1, 0xc7, 0xe3]);
  const r = await rig(t, { files: { 'Notes/old.txt': legacy, 'Notes/big.md': 'x'.repeat(3 * 1024 * 1024) } });
  await r.list();
  const by = Object.fromEntries((await r.call('GET')).body.notes.map((n) => [n.p, n.bad]));
  assert.deepEqual(by, { 'old.txt': 'text', 'big.md': 'big' });
  assert.equal((await r.open('old.txt')).body, undefined);
  assert.equal((await r.save({ p: 'old.txt', body: 'x' })).status, 409);
  assert.equal((await r.save({ p: 'big.md', body: 'x' })).status, 409);
  assert.ok(fs.readFileSync(r.full('old.txt')).equals(legacy));
  assert.equal((await r.save({ p: 'n.md', body: 'x'.repeat(2 * 1024 * 1024 + 1) })).status, 413);
});

test('paths that try to leave the folder', async (t) => {
  const r = await rig(t, { files: { 'secret.md': 'secret', 'Notes/a.md': 'a', 'Notes/.hidden.md': 'h', 'Notes/.attachments.1/x.md': 'no note' } });
  fs.symlinkSync(path.join(r.root, 'secret.md'), r.full('link.md'));
  fs.symlinkSync(r.root, r.full('up'));
  for (const p of ['../secret.md', 'x/../../secret.md', '/etc/hosts.md', 'link.md', 'up/secret.md', '.hidden.md', '.attachments.1/x.md', 'a.md/', './a.md', '//a.md', '', 'a.md\0', 'a.png', 'a']) {
    const g = await r.call('GET', `/note?p=${r.q(p)}`);
    assert.equal(g.status, 404, `GET ${p}`);
    assert.equal(JSON.stringify(g.body).includes('secret"'), false);
    const s = await r.save({ p, body: 'changed' });
    assert.ok(s.status === 404, `PUT ${p}: ${s.status}`);
    assert.ok((await r.call('DELETE', `/note?p=${r.q(p)}`)).status === 404 || p === 'link.md', `DELETE ${p}`);
  }
  assert.equal(fs.readFileSync(path.join(r.root, 'secret.md'), 'utf8'), 'secret');
  assert.deepEqual(await r.names(), ['a.md']);
  let x = await r.save({ p: 'a.md', title: '../../out' });
  assert.equal(x.body.note.p, '-..-out.md');
  x = await r.save({ p: x.body.note.p, folder: '../../up' });
  assert.equal(x.status, 400, 'a linked folder is not a folder to move to');
  x = await r.save({ p: '-..-out.md', folder: '/../../etc/..' });
  assert.equal(x.body.note.p, 'etc/-..-out.md');
  assert.deepEqual(fs.readdirSync(r.root).sort(), ['Notes', 'secret.md']);
});

test('pictures: only files of the folder, and never as a page', async (t) => {
  const svg = '<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"><script>alert(1)</script></svg>';
  const r = await rig(t, { files: { 'secret.png': PNG, 'Notes/a.md': 'a', 'Notes/.attachments.7/x.svg': svg, 'Notes/.attachments.7/page.html': '<script>alert(1)</script>', 'Notes/.s71-trash/t.png': PNG } });
  fs.symlinkSync(path.join(r.root, 'secret.png'), r.full('.attachments.7/link.png'));
  const pic = (src, p = 'a.md') => r.call('GET', `/picture?p=${r.q(p)}&src=${r.q(src)}`);
  for (const src of ['../secret.png', '.attachments.7/link.png', '.attachments.7/../../secret.png', '.s71-trash/t.png', 'a.md', '/etc/passwd', '.attachments.7']) assert.equal((await pic(src)).status, 404, src);
  for (const name of ['x.svg', 'page.html']) {
    const x = await pic('.attachments.7/' + name);
    assert.equal(x.status, 200);
    assert.match(x.headers.get('content-disposition'), /^attachment/);
    assert.match(x.headers.get('content-security-policy'), /default-src 'none'.*sandbox/);
    assert.equal(x.headers.get('x-content-type-options'), 'nosniff');
  }
  assert.equal((await pic('.attachments.7/page.html')).headers.get('content-type'), 'application/octet-stream');
});

test('adding pictures', async (t) => {
  const r = await rig(t, { files: { 'Notes/Work/a.md': 'a', 'Notes/b.md': '![x](.attachments.55/x.png)' } });
  const add = (p, name, data) => r.call('POST', `/picture?p=${r.q(p)}&name=${r.q(name)}`, null, data);
  let x = await add('Work/a.md', 'my photo (1).png', PNG);
  assert.equal(x.status, 201);
  assert.match(x.body.src, /^\.attachments\.\d{10}\/my%20photo%201\.png$/);
  const got = await r.call('GET', `/picture?p=${r.q('Work/a.md')}&src=${r.q(x.body.src)}`);
  assert.ok(got.body.equals(PNG));
  x = await add('b.md', '../../evil<img src=x onerror=alert(1)>.svg', PNG);
  assert.match(x.body.src, /^\.attachments\.55\//, 'beside the pictures it has');
  assert.match(x.body.name, /^[^/\\<>"]+\.png$/);
  assert.equal((await add('b.md', 'x.png', Buffer.from('<svg onload=alert(1)></svg>'))).status, 415);
  assert.equal((await add('../x.md', 'x.png', PNG)).status, 404);
  assert.equal((await add('b.md', 'x.png', Buffer.concat([PNG, Buffer.alloc(26 * 1024 * 1024)]))).status, 413);
});

test('pictures go along when a note moves', async (t) => {
  const r = await rig(t, { files: {
    'Notes/A/own.md': '![](.attachments.1/x.png)', 'Notes/A/.attachments.1/x.png': PNG,
    'Notes/A/one.md': '![](.attachments.2/y.png) ![](flat.png) ![](../top.png)', 'Notes/A/two.md': '![](.attachments.2/y.png)',
    'Notes/A/.attachments.2/y.png': PNG, 'Notes/A/.attachments.2/z.png': PNG, 'Notes/A/flat.png': PNG, 'Notes/top.png': PNG,
  } });
  await r.list();
  let x = await r.save({ p: 'A/own.md', folder: 'B/C' });
  assert.equal(x.body.pictures, undefined);
  assert.ok(r.has('B/C/.attachments.1/x.png') && !r.has('A/.attachments.1'), 'its own folder moves');
  x = await r.save({ p: 'A/one.md', folder: 'B' });
  assert.ok(r.has('B/.attachments.2/y.png') && r.has('A/.attachments.2/y.png'), 'one that others use is copied');
  assert.ok(!r.has('B/.attachments.2/z.png'));
  assert.ok(r.has('B/flat.png') && r.has('A/flat.png'));
  x = await r.save({ p: 'B/one.md', folder: '' });
  assert.equal(x.body.pictures, 1, 'a link that would leave the folder is told');
  assert.ok(r.has('top.png'));
});

test('a deleted note goes to Shelf’s trash', async (t) => {
  const file = path.join(fs.mkdtempSync(path.join(os.tmpdir(), 'mounts-')), 'mountinfo');
  t.after(() => fs.rmSync(path.dirname(file), { recursive: true, force: true }));
  fs.writeFileSync(file, '');
  const r = await rig(t, { folder: 'docs/Notes', mountinfo: file, files: { 'docs/Notes/W/a.md': 'A', 'docs/Notes/b.md': 'B' } });
  const slots = (dir) => {
    const box = path.join(dir, '.s71-trash');
    if (!fs.existsSync(box)) return [];
    return fs.readdirSync(box).filter((n) => /^\d{8}-\d{6}-[0-9a-f]{8}$/.test(n)).map((id) => [fs.readdirSync(path.join(box, id))[0], JSON.parse(fs.readFileSync(path.join(box, id + '.json'), 'utf8')).path]);
  };
  let x = await r.call('DELETE', `/note?p=${r.q('W/a.md')}`);
  assert.equal(x.body.trash, 'shelf');
  assert.deepEqual(slots(r.root), [['a.md', 'docs/Notes/W/a.md']]);
  // On Unraid's /mnt/user every folder is a share, with a trash of its own.
  fs.writeFileSync(file, `2 1 0:2 / ${r.root} rw - fuse.shfs shfs rw\n`);
  x = await r.call('DELETE', '/note?p=b.md');
  assert.deepEqual(slots(path.join(r.root, 'docs')), [['b.md', 'Notes/b.md']]);
  assert.equal((await r.call('DELETE', '/note?p=b.md')).body.trash, 'none');
  // Shelf's can't be used: one of its own, still not deleted
  fs.rmSync(path.join(r.root, 'docs/.s71-trash'), { recursive: true });
  fs.writeFileSync(path.join(r.root, 'docs/.s71-trash'), 'in the way');
  await r.call('POST', '/note', { title: 'c', body: 'C' });
  x = await r.call('DELETE', '/note?p=c.md');
  assert.equal(x.body.trash, 'folder');
  const own = r.full('.notes-trash');
  const id = fs.readdirSync(own).find((n) => !n.endsWith('.json'));
  assert.equal(fs.readFileSync(path.join(own, id, 'c.md'), 'utf8'), 'C');
  assert.deepEqual(await r.names(), []);
});

test('finding what other programs did, without reading everything', async (t) => {
  const files = {};
  for (let i = 0; i < 300; i++) files[`Notes/${i % 10}/n${i}.md`] = 'note ' + i;
  const r = await rig(t, { files });
  await r.list();
  await wait(2100); // dates from this very moment aren't trusted
  let now = Date.now() + 60e3;
  t.mock.method(Date, 'now', () => now);
  await r.look();
  const reads = t.mock.method(fs.promises, 'open');
  const stats = t.mock.method(fs.promises, 'lstat');
  const count = (m, what) => { const n = m.mock.calls.filter((c) => what.test(String(c.arguments[0]))).length; m.mock.resetCalls(); return n; };
  stats.mock.resetCalls();
  now += 21e3; r.events.length = 0;
  await r.look();
  assert.equal(count(reads, /\.md/), 0);
  assert.equal(count(stats, /\.md/), 0, 'a short look is one stat per folder');
  now += 3e3;
  await r.look({ open: '1/n1.md' });
  assert.equal(count(stats, /\.md/), 1, 'and one for the open note');
  now += 181e3;
  await r.look();
  assert.equal(count(stats, /\.md/), 300);
  assert.equal(count(reads, /\.md/), 0, 'nothing is read again');
  assert.deepEqual(r.events, [], 'nothing changed, nobody is told');

  // added, changed in place, renamed, deleted
  r.put('Notes/1/new.md', 'new');
  r.put('Notes/2/n2.md', 'changed');
  fs.renameSync(r.full('3/n3.md'), r.full('4/moved.md'));
  fs.rmSync(r.full('5/n5.md'));
  now += 21e3;
  await r.look({ open: '2/n2.md' });
  now += 3e3;
  await r.look({ open: '2/n2.md' });
  const all = r.events.filter(([e]) => e === 'notefiles').map(([, d]) => d);
  const set = all.flatMap((d) => d.set.map((n) => n.p)), del = all.flatMap((d) => d.del), moved = all.flatMap((d) => d.moved);
  assert.deepEqual([...new Set(set)].sort(), ['1/new.md', '2/n2.md', '4/moved.md']);
  assert.deepEqual(del.sort(), ['3/n3.md', '5/n5.md']);
  assert.deepEqual(moved, [['3/n3.md', '4/moved.md']]);
  assert.equal(count(reads, /\.md/), 3);
  // a page that still has it under its old name
  const x = await r.save({ p: '3/n3.md', base: (await r.open('4/moved.md')).note.v, body: 'typed' });
  assert.equal(x.body.note.p, '4/moved.md');
  assert.equal(x.body.copy, undefined);
  // no page looks: nothing is touched at all
  reads.mock.resetCalls(); stats.mock.resetCalls();
  now += 3600e3;
  await wait(50);
  assert.equal(reads.mock.callCount() + stats.mock.callCount(), 0);
});

test('the folder going away doesn’t look like every note was deleted', async (t) => {
  const r = await rig(t, { files: { 'Notes/a.md': 'a' } });
  await r.list();
  r.events.length = 0;
  fs.renameSync(path.join(r.root, 'Notes'), path.join(r.root, 'away'));
  const now = Date.now() + 200e3;
  t.mock.method(Date, 'now', () => now);
  await r.look().catch(() => {});
  assert.deepEqual(r.events, []);
  const s = (await r.call('GET')).body;
  assert.match(s.problem, /isn't in Shelf's files/);
  assert.ok(!fs.existsSync(path.join(r.root, 'Notes')), 'it isn’t made again by itself');
  assert.equal((await r.save({ p: 'a.md', body: 'typed' })).status, 409, 'and a save says so instead of "deleted"');
});

test('too many notes: the first ones, and the page is told', async (t) => {
  const r = await rig(t, { on: false });
  fs.mkdirSync(path.join(r.root, 'Notes'));
  for (let i = 0; i < 10050; i++) fs.writeFileSync(path.join(r.root, 'Notes', `n${i}.md`), '');
  await r.call('PUT', '', { on: true, folder: 'Notes' });
  const s = await r.list();
  assert.equal(s.notes.length, 10000);
  assert.equal(s.more, true);
});

test('searching the text of all notes', async (t) => {
  const r = await rig(t, { files: { 'Notes/a.md': 'Buy MILK', 'Notes/milk/b.md': 'x', 'Notes/c.md': 'nothing', 'Notes/د.md': 'قائمة التسوق' } });
  await r.list();
  assert.deepEqual((await r.call('GET', '/search?q=milk')).body.hits.sort(), ['a.md', 'milk/b.md']);
  assert.deepEqual((await r.call('GET', `/search?q=${r.q('التسوق')}`)).body.hits, ['د.md']);
});

test('copying the encrypted notes, and removing them afterwards', async (t) => {
  const when = Date.UTC(2025, 1, 2);
  const stored = [
    { id: 'a', title: 'Trip', body: 'pack', created: 1, updated: when, by: 'PC' },
    { id: 'b', title: 'Trip', body: 'another', created: 1, updated: when + 1, by: 'PC' },
    { id: 'c', title: '', body: '# **First** line\nmore', created: 1, updated: when + 2, by: 'PC' },
    { id: 'd', title: 'What / why?', body: 'because', created: 1, updated: when + 3, by: 'PC' },
    { id: 'e', title: '', body: '', created: 1, updated: when + 4, by: 'PC' },
  ];
  const r = await rig(t, { stored, files: { 'Notes/Trip.md': 'mine already' } });
  const done = async () => { for (let i = 0; i < 100; i++) { const s = (await r.call('GET')).body.store; if (s.job && !s.job.running) return s; await wait(20); } throw new Error('never done'); };
  await r.call('POST', '/copy');
  let s = await done();
  assert.deepEqual([s.count, s.copied, s.job.done, s.job.failed.length], [5, 5, 5, 0]);
  assert.deepEqual(await r.names(), ['First line.md', 'Trip (2).md', 'Trip (3).md', 'Trip.md', 'Untitled.md', 'What - why.md']);
  assert.equal(r.text('Trip.md'), 'mine already');
  assert.equal(r.text('Trip (2).md'), 'pack');
  assert.equal(fs.statSync(r.full('Trip (2).md')).mtimeMs, when);
  assert.equal(r.text('What - why.md'), '# What / why?\n\nbecause', 'a title that can’t be a file name isn’t lost');
  assert.equal(r.state.stored.length, 5, 'the encrypted ones stay');
  // Again: only what changed since, into the same file when that wasn't changed.
  r.state.stored[0] = { ...stored[0], body: 'pack more', updated: when + 100 };
  r.state.stored[1] = { ...stored[1], body: 'another one', updated: when + 100 };
  r.put('Notes/Trip (3).md', 'edited as a file');
  assert.equal((await r.call('GET')).body.store.copied, 3);
  await r.call('POST', '/copy');
  s = await done();
  assert.equal(s.job.total, 2);
  assert.equal(r.text('Trip (2).md'), 'pack more');
  assert.equal(r.text('Trip (3).md'), 'edited as a file');
  assert.equal(r.text('Trip (4).md'), 'another one');
  // Removing: not what was changed since, nor what has no file any more.
  r.state.stored[2] = { ...stored[2], body: 'newer', updated: when + 200 };
  await r.save({ p: 'What - why.md', title: 'Why' }); // renamed here: still known
  fs.rmSync(r.full('Untitled.md'));
  const x = (await r.call('POST', '/clear')).body;
  assert.deepEqual(x, { removed: 3, kept: 2 });
  assert.deepEqual(r.state.stored.map((n) => n.id), ['c', 'e']);
});

test('Shelf set to read only', async (t) => {
  const r = await rig(t, { on: false, readonly: true, files: { 'Notes/a.md': 'a' } });
  assert.equal((await r.call('PUT', '', { on: true, folder: 'Notes' })).status, 403);
  assert.equal(r.text('a.md'), 'a');
});
