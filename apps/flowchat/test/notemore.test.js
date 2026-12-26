'use strict';
// What the Notes page has on top (notemore.js): run with  node --test apps/flowchat/test/*.test.js
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const http = require('node:http');
const { execFileSync, spawn } = require('node:child_process');
const { facts, fromKeep } = require('../notemore.js');
const { rig, PNG, wait } = require('./rig.js');

const HISTORY = '.notes-history';
const python = (code, ...args) => execFileSync('python3', ['-I', '-c', code, ...args]);

test('tags, links and to-dos of a note', () => {
  const f = facts(['---', 'tags: [Home, "work/plan"]', '---', '# Not a tag', 'A #first and (#سفر) but not a#b, #123, #ff0099 or https://example.com/#top', '`#code` [[Other note|shown]] [[Sub/One#Head]] ![[pic.png]] [x](../a%20b.md) [y](https://example.com/z.md)',
    '```', '#fenced [[no]]', '- [ ] no', '```', '- [ ] one', '* [x] two', '> 1. [X] three', '#First again'].join('\n'));
  assert.deepEqual(f.g, ['Home', 'work/plan', 'first', 'سفر']);
  assert.deepEqual(f.l, ['Other note', 'Sub/One', 'pic.png', ':../a b.md']);
  assert.deepEqual(f.k, [2, 3]);
  assert.deepEqual(facts('plain text'), { g: undefined, l: undefined, k: undefined });
  assert.deepEqual(facts('---\ntags:\n  - one\n  - two words\n---\n').g, ['one']);
  const began = Date.now();
  facts('`'.repeat(200000) + '[['.repeat(100000) + '#'.repeat(100000));
  facts(('[['.repeat(1000) + '\n').repeat(300));
  assert.ok(Date.now() - began < 1500, 'odd text takes no time');
});

test('favourites follow a note', async (t) => {
  const r = await rig(t, { files: { 'Notes/a.md': 'one', 'Notes/b.md': 'two' } });
  await r.list();
  assert.equal((await r.call('PUT', '/fav', { p: 'a.md', on: true })).status, 200);
  assert.equal((await r.call('PUT', '/fav', { p: 'nope.md', on: true })).status, 404);
  await r.save({ p: 'a.md', title: 'Renamed', folder: 'Sub' });
  let l = (await r.list()).notes;
  assert.equal(l.find((n) => n.p === 'Sub/Renamed.md').fav, true);
  assert.equal(l.find((n) => n.p === 'b.md').fav, undefined);
  r.restart();
  l = (await r.list()).notes;
  assert.equal(l.find((n) => n.p === 'Sub/Renamed.md').fav, true, 'after a restart');
});

test('older versions', async (t) => {
  const long = 'A line of text.\n'.repeat(60);
  const r = await rig(t, { files: { 'Notes/a.md': long } });
  await r.list();
  const put = async (body) => { const { note } = await r.open('a.md'); return (await r.save({ p: 'a.md', base: note.v, body })).body; };
  await put(long + 'more');
  assert.equal((await r.call('GET', '/versions?p=a.md')).body.versions.length, 1);
  await put(long + 'more and more');
  assert.equal((await r.call('GET', '/versions?p=a.md')).body.versions.length, 1, 'one while somebody writes');
  await put('gone');
  const v = (await r.call('GET', '/versions?p=a.md')).body.versions;
  assert.equal(v.length, 2, 'and one before a lot goes away');
  assert.equal((await r.call('GET', `/version?p=a.md&at=${v[0].at}`)).body.body, long + 'more and more');
  assert.equal((await r.call('GET', `/version?p=a.md&at=${v[1].at}`)).body.body, long);
  assert.equal((await r.call('GET', '/version?p=a.md&at=../../x')).status, 404);
  await r.save({ p: 'a.md', title: 'b', folder: 'Deep/er' });
  assert.equal((await r.call('GET', `/versions?p=${r.q('Deep/er/b.md')}`)).body.versions.length, 2, 'they go along');
  assert.deepEqual(await r.names(), ['Deep/er/b.md'], 'and are no notes');
  assert.ok(r.has(HISTORY));
});

test('links are changed when a note gets another name', async (t) => {
  const r = await rig(t, { files: {
    'Notes/Target.md': 'x', 'Notes/Work/Other.md': 'y',
    'Notes/a.md': 'See [[Target]], [[target|that one]], [[Target#Part]] and [[Targets]].\n\n[file](Target.md) [far](Work/Other.md)',
    'Notes/Work/b.md': '[[Target]] and [up](../Target.md)',
  } });
  await r.list();
  const out = (await r.save({ p: 'Target.md', title: 'New name', folder: 'Home' })).body;
  assert.equal(out.relinked, 2);
  assert.equal(r.text('a.md'), 'See [[New name]], [[New name|that one]], [[New name#Part]] and [[Targets]].\n\n[file](Home/New%20name.md) [far](Work/Other.md)');
  assert.equal(r.text('Work/b.md'), '[[New name]] and [up](../Home/New%20name.md)');
});

test('folders', async (t) => {
  const r = await rig(t, { files: { 'Notes/Work/a.md': '[[Work/Deep/b]]', 'Notes/Work/Deep/b.md': '![p](.attachments.7/p.png)', 'Notes/Work/Deep/.attachments.7/p.png': PNG, 'Notes/c.md': '[[Work/a]] [[b]] [x](Work/a.md)', 'Notes/Work/list.pdf': 'x' } });
  await r.list();
  assert.equal((await r.call('POST', '/folder', { p: 'Empty/One' })).status, 201);
  assert.ok((await r.list()).folders.includes('Empty/One'));
  assert.equal((await r.call('PUT', '/folder', { p: 'Work', to: 'Empty' })).status, 409);
  assert.equal((await r.call('PUT', '/folder', { p: 'Work', to: 'Work/Deep/x' })).status, 400);
  assert.equal((await r.call('PUT', '/folder', { p: '../Notes', to: 'x' })).status, 404);
  await r.call('PUT', '/fav', { p: 'Work/a.md', on: true });
  assert.equal((await r.call('PUT', '/folder', { p: 'Work', to: 'Empty/Office' })).status, 200);
  assert.deepEqual(await r.names(), ['Empty/Office/Deep/b.md', 'Empty/Office/a.md', 'c.md']);
  assert.equal(r.text('c.md'), '[[Empty/Office/a]] [[b]] [x](Empty/Office/a.md)');
  assert.equal(r.text('Empty/Office/a.md'), '[[Empty/Office/Deep/b]]');
  const l = await r.list();
  assert.equal(l.notes.find((n) => n.p === 'Empty/Office/a.md').fav, true);
  assert.ok(!l.folders.includes('Work'));
  assert.equal((await r.call('GET', `/picture?p=${r.q('Empty/Office/Deep/b.md')}&src=${r.q('.attachments.7/p.png')}`)).status, 200);

  const no = await r.call('DELETE', `/folder?p=${r.q('Empty/Office')}`);
  assert.equal(no.status, 409);
  assert.deepEqual([no.body.notes, no.body.others], [2, 1]);
  assert.equal((await r.call('DELETE', `/folder?p=${r.q('Empty/One')}`)).status, 200, 'an empty one goes at once');
  assert.equal((await r.call('DELETE', `/folder?p=${r.q('Empty/Office')}&all=1`)).status, 200);
  assert.deepEqual(await r.names(), ['c.md']);
  // and back from the trash
  const items = (await r.call('GET', '/trash')).body.items;
  assert.deepEqual(items.map((i) => [i.p, i.folder]), [['Empty/Office', true]]);
  assert.equal((await r.call('POST', '/trash', { id: items[0].id })).status, 200);
  await r.idle();
  assert.deepEqual((await r.list()).notes.map((n) => n.p).sort(), ['Empty/Office/Deep/b.md', 'Empty/Office/a.md', 'c.md']);
});

test('a deleted note comes back', async (t) => {
  const r = await rig(t, { files: { 'Notes/Sub/a.md': 'mine', 'other/x.md': 'not a note here' } });
  await r.list();
  await r.call('DELETE', `/note?p=${r.q('Sub/a.md')}`);
  r.put('Notes/Sub/a.md', 'a newer one');
  const [item] = (await r.call('GET', '/trash')).body.items;
  assert.equal(item.p, 'Sub/a.md');
  assert.ok(Math.abs(item.at - Date.now()) < 10000);
  const back = (await r.call('POST', '/trash', { id: item.id })).body;
  assert.equal(back.p, 'Sub/a (2).md');
  assert.equal(r.text(back.p), 'mine');
  assert.deepEqual((await r.call('GET', '/trash')).body.items, []);
  for (const id of [item.id, '0/../../x', '1/x', '']) assert.equal((await r.call('POST', '/trash', { id })).status, 404);
});

test('files of any kind', async (t) => {
  const r = await rig(t, { files: { 'Notes/a.md': 'x' } });
  await r.list();
  const f = (await r.call('POST', `/file?p=a.md&name=${r.q('A list (1).pdf')}`, null, Buffer.from('%PDF-1.4'))).body;
  assert.match(f.src, /^\.attachments\.\d+\/A%20list%201\.pdf$/);
  await r.save({ p: 'a.md', base: (await r.open('a.md')).note.v, body: `[${f.name}](${f.src})` });
  const two = (await r.call('POST', `/file?p=a.md&name=${r.q('notes.md')}`, null, Buffer.from('# hi'))).body;
  assert.equal(path.dirname(two.src), path.dirname(f.src), 'into the same folder');
  const got = await r.call('GET', `/picture?p=a.md&src=${r.q(two.src)}`);
  assert.equal(got.body.toString(), '# hi');
  assert.match(got.headers.get('content-disposition'), /^attachment/);
  assert.match(got.headers.get('content-security-policy'), /sandbox/);
  const html = (await r.call('POST', `/file?p=a.md&name=${r.q('../../x.html')}`, null, Buffer.from('<script>1</script>'))).body;
  assert.equal((await r.call('GET', `/picture?p=a.md&src=${r.q(html.src)}`)).headers.get('content-type'), 'application/octet-stream');
  assert.deepEqual(await r.names(), ['a.md'], 'an attached .md is no note');
  assert.ok(!r.all().some((p) => p.endsWith('.part')));
});

test('searching with words, tags and folders', async (t) => {
  const r = await rig(t, { files: { 'Notes/Work/Plan.md': 'First line\nThe BUDGET for #travel/2026 is set', 'Notes/Home.md': 'budget of the house #home', 'Notes/Budget.md': 'nothing', 'Notes/x.md': 'the exact words here' } });
  await r.list();
  const find = async (q) => (await r.call('GET', `/find?q=${r.q(q)}`)).body.hits;
  assert.deepEqual((await find('budget')).map((h) => h.p), ['Budget.md', ...(await find('budget -nothing')).map((h) => h.p)]);
  assert.deepEqual((await find('budget first')).map((h) => [h.p, h.n, h.x]), [['Work/Plan.md', 0, 'First line']]);
  assert.deepEqual((await find('#travel')).map((h) => h.p), ['Work/Plan.md']);
  assert.deepEqual((await find('#Home budget')).map((h) => h.p), ['Home.md']);
  assert.deepEqual((await find('folder:work budget')).map((h) => h.p), ['Work/Plan.md']);
  assert.deepEqual((await find('"exact words"')).map((h) => h.p), ['x.md']);
  assert.deepEqual(await find('"words exact"'), []);
  assert.deepEqual(await find('  '), []);
});

test('to-dos of all notes', async (t) => {
  const r = await rig(t, { files: { 'Notes/a.md': '# Shop\n- [ ] milk\n- [x] bread\n\n```\n- [ ] not this\n```\n', 'Notes/b.md': 'none' } });
  await r.list();
  const [n, ...rest] = (await r.call('GET', '/todos')).body.notes;
  assert.equal(rest.length, 0);
  assert.deepEqual(n.items.map((i) => [i.n, i.t, i.d, i.h]), [[1, 'milk', false, 'Shop'], [2, 'bread', true, 'Shop']]);
  r.put('Notes/a.md', 'a new line\n' + r.text('a.md'));
  assert.equal((await r.call('PUT', '/todo', { p: 'a.md', n: 1, l: '- [ ] milk', on: true })).status, 200);
  assert.match(r.text('a.md'), /^a new line\n# Shop\n- \[x\] milk\n- \[x\] bread\n/);
  assert.equal((await r.call('PUT', '/todo', { p: 'a.md', n: 1, l: '- [ ] milk', on: true })).status, 409);
});

test('a ZIP file goes in and out', async (t) => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'notezip-'));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  const zip = path.join(dir, 'in.zip');
  // made by another program, with the traps such a file can have
  python(`
import sys, zipfile, datetime
z = zipfile.ZipFile(sys.argv[1], "w", zipfile.ZIP_DEFLATED)
def put(name, data, when=(2021, 3, 4, 5, 6, 8)):
    i = zipfile.ZipInfo(name, when); i.compress_type = zipfile.ZIP_DEFLATED; z.writestr(i, data)
put("Notes/One.md", "the first ![p](.attachments.9/p.png)\\r\\nline")
put("Notes/عمل/Two.md", "second " * 1000)
put("Notes/.attachments.9/p.png", bytes.fromhex(sys.argv[2]))
put("Notes/Doc.pdf", "%PDF")
put("Notes/bad.md", b"\\xff\\xfe\\x00\\x01")
put("Notes/.hidden/x.md", "no")
put("Notes/.obsidian/app.json", "{}")
z.close()
z = zipfile.ZipFile(sys.argv[1], "a")
z.writestr("Notes/../../../evil.md", "out")
z.writestr("/abs.md", "out")
z.close()`, zip, PNG.toString('hex'));
  const r = await rig(t, { files: { 'Notes/One.md': 'mine is different' } });
  await r.list();
  const go = async (body, p = '') => { assert.equal((await r.call('POST', '/import' + p, null, body)).status, 202); for (;;) { const { job } = (await r.call('GET', '/job')).body; if (!job.running) return job; await new Promise((ok) => setTimeout(ok, 20)); } };
  const job = await go(fs.readFileSync(zip));
  assert.deepEqual([job.added, job.same, job.files, job.failed.map((f) => f.title)], [2, 0, 2, ['bad.md']]);
  assert.deepEqual(await r.names(), ['One (2).md', 'One.md', 'عمل/Two.md']);
  assert.equal(r.text('One.md'), 'mine is different');
  assert.equal(r.text('One (2).md'), 'the first ![p](.attachments.9/p.png)\nline');
  assert.equal(new Date(fs.statSync(r.full('One (2).md')).mtimeMs).getFullYear(), 2021);
  assert.equal((await r.call('GET', `/picture?p=${r.q('One (2).md')}&src=${r.q('.attachments.9/p.png')}`)).status, 200);
  assert.ok(!fs.existsSync(path.join(r.root, '..', 'evil.md')) && !fs.existsSync(path.join(r.root, 'evil.md')));
  assert.ok(!r.all().some((p) => p.includes('.hidden') || p.includes('.obsidian')));
  assert.equal(fs.readdirSync(r.data).filter((f) => f.startsWith('import-')).length, 0, 'the upload is gone');
  const again = await go(fs.readFileSync(zip), '?folder=' + r.q('Old/Ones'));
  assert.equal(again.added, 2);
  assert.ok(r.has('Old/Ones/عمل/Two.md') && r.has('Old/Ones/.attachments.9/p.png'));
  assert.equal((await r.call('POST', '/import', null, Buffer.from('not a zip'))).status, 400);
  assert.equal((await r.call('POST', '/import', null, fs.readFileSync(zip).subarray(0, 300))).status, 400);

  // out again: Python reads it, and says whether each file is whole
  const out = path.join(dir, 'out.zip');
  const got = await r.call('GET', '/export?folder=' + r.q('Old'));
  assert.equal(got.headers.get('content-type'), 'application/zip');
  fs.writeFileSync(out, got.body);
  const names = python('import sys, zipfile\nz = zipfile.ZipFile(sys.argv[1])\nassert z.testzip() is None\nprint("\\n".join(z.namelist()))\nassert z.read("Ones/عمل/Two.md").decode() == "second " * 1000\nassert z.getinfo("Ones/One.md").date_time[0] == 2021', out).toString().trim().split('\n').sort();
  assert.deepEqual(names, ['Ones/.attachments.9/p.png', 'Ones/Doc.pdf', 'Ones/One.md', 'Ones/عمل/Two.md'].sort());
  const whole = await r.call('GET', '/export');
  fs.writeFileSync(out, whole.body);
  assert.ok(!python('import sys, zipfile\nprint(zipfile.ZipFile(sys.argv[1]).namelist())', out).toString().includes('.notes-'), 'no history and no trash in it');
  // and in again, by our own reader
  assert.equal((await go(whole.body, '?folder=Round')).failed.length, 0);
});

test('Google Keep', () => {
  const k = fromKeep({ title: 'Shop', isTrashed: false, isArchived: false, isPinned: true, listContent: [{ text: 'milk', isChecked: true }, { text: 'bread' }], labels: [{ name: 'at home' }], attachments: [{ filePath: 'a (1).jpg' }], userEditedTimestampUsec: 1600000000000000 });
  assert.equal(k.text, '- [x] milk\n- [ ] bread\n\n![](a%20%281%29.jpg)\n\n#at-home\n');
  assert.deepEqual([k.fav, k.date], [true, 1600000000000]);
  assert.deepEqual(fromKeep({ isTrashed: true }), { skip: true });
  assert.equal(fromKeep({ name: 'something else' }), null);
});

test('Nextcloud Notes', async (t) => {
  const notes = [
    { id: 1, title: 'Shopping', category: '', content: 'milk', modified: 1700000000, favorite: true },
    { id: 2, title: 'Trip: Rome', category: 'Travel/Italy', content: 'see ![m](.attachments.2/map%201.png) and [t](.attachments.2/gone.pdf)', modified: 1600000000, favorite: false },
    { id: 3, title: 'Old', category: 'Travel', content: '![x](text://image?imageFileName=old.png)', modified: 1500000000 },
    { id: 4, title: 'Broken', category: '', error: true, errorMessage: 'no access' },
  ];
  const seen = [];
  let elsewhere = false;
  const cloud = http.createServer((req, res) => {
    seen.push(req.url);
    const send = (s, b, h = {}) => { res.writeHead(s, h); res.end(b); };
    if (elsewhere) return send(302, '', { Location: 'http://other.example.com/' });
    if (req.headers.authorization !== 'Basic ' + Buffer.from('sam:app-pass').toString('base64')) return send(401, '{}');
    if (req.url === '/cloud/index.php/apps/notes/api/v1/notes') return send(200, JSON.stringify(notes));
    if (req.url === '/cloud/index.php/apps/notes/api/v1/settings') return send(200, '{"notesPath":"My notes"}');
    if (req.url === '/cloud/remote.php/dav/files/sam/My%20notes/Travel/Italy/.attachments.2/map%201.png') return send(200, PNG);
    if (req.url === '/cloud/index.php/apps/notes/api/v1.4/attachment/3?path=old.png') return send(200, PNG);
    send(404, 'none');
  });
  await new Promise((ok) => cloud.listen(0, '127.0.0.1', ok));
  t.after(() => cloud.close());
  const at = `http://127.0.0.1:${cloud.address().port}`;
  const r = await rig(t);
  await r.list();
  const go = async (more = {}) => { const a = await r.call('POST', '/nextcloud', { url: at + '/cloud/index.php/apps/notes/', user: 'sam', pass: 'app-pass', ...more }); if (a.status !== 202) return a; for (;;) { const { job } = (await r.call('GET', '/job')).body; if (!job.running) return job; await new Promise((ok) => setTimeout(ok, 20)); } };
  assert.match((await go({ pass: 'wrong' })).body.error, /app password/);
  assert.match((await go({ url: at })).body.error, /no Notes app/);
  const job = await go();
  assert.deepEqual([job.total, job.added, job.files], [4, 3, 2]);
  assert.deepEqual(job.failed.map((f) => f.title).sort(), ['Broken', 'Trip: Rome: gone.pdf']);
  const l = (await r.list()).notes;
  assert.deepEqual(l.map((n) => n.p).sort(), ['Shopping.md', 'Travel/Italy/Trip- Rome.md', 'Travel/Old.md']);
  assert.equal(l.find((n) => n.p === 'Shopping.md').fav, true);
  assert.equal(l.find((n) => n.p === 'Shopping.md').m, 1700000000000);
  assert.equal((await r.call('GET', `/picture?p=${r.q('Travel/Italy/Trip- Rome.md')}&src=${r.q('.attachments.2/map%201.png')}`)).status, 200);
  assert.equal((await r.call('GET', `/picture?p=${r.q('Travel/Old.md')}&src=${r.q('text://image?imageFileName=old.png')}`)).status, 200);

  // again: what is the same stays, what changed there follows, what changed here is kept
  notes[0].content = 'milk and bread';
  notes[2].content += '\nnew there';
  await r.save({ p: 'Travel/Old.md', base: (await r.open('Travel/Old.md')).note.v, body: 'mine now' });
  const two = await go();
  assert.deepEqual([two.added, two.same], [2, 1]);
  assert.equal(r.text('Shopping.md'), 'milk and bread');
  assert.equal(r.text('Travel/Old.md'), 'mine now');
  assert.match(r.text('Travel/Old (2).md'), /new there/);
  assert.ok(!fs.readdirSync(r.data).some((f) => fs.readFileSync(path.join(r.data, f), 'utf8').includes('app-pass')), "the password isn't kept");
  elsewhere = true;
  assert.match((await go()).body.error, /sends on to other\.example\.com/);
});

test('only the owner brings notes in, and nothing works while it is off', async (t) => {
  const guest = await rig(t, { maySet: false, on: false });
  fs.mkdirSync(path.join(guest.root, 'Notes'));
  assert.equal((await guest.call('POST', '/import', null, Buffer.from('x'))).status, 403);
  assert.equal((await guest.call('POST', '/nextcloud', { url: 'x' })).status, 403);
  for (const [m, p] of [['GET', '/find?q=a'], ['GET', '/todos'], ['GET', '/trash'], ['GET', '/export'], ['PUT', '/fav'], ['POST', '/folder'], ['DELETE', '/folder?p=a'], ['POST', '/trash']]) assert.equal((await guest.call(m, p, m === 'GET' || m === 'DELETE' ? undefined : { p: 'a' })).status, 409, `${m} ${p}`);
});

test('files as Nextcloud\'s plain editor names them, with their spaces', async (t) => {
  const box = '.attachments.80/';
  const text = `![](${box}my pic (1).png) and [the list](${box}a list.pdf), ![x](${box}plain.png)\n\n(not one](${box}no\n`;
  const r = await rig(t, { files: { 'Notes/Work/a.md': text, 'Notes/Work/.attachments.80/my pic (1).png': PNG, 'Notes/Work/.attachments.80/plain.png': PNG } });
  await r.look({ fresh: true });
  assert.equal((await r.call('GET', `/picture?p=${r.q('Work/a.md')}&src=${r.q(box + 'my%20pic%20%281%29.png')}`)).status, 200);
  // in another folder the note still finds them
  const cur = await r.open('Work/a.md');
  assert.equal((await r.save({ p: 'Work/a.md', base: cur.note.v, body: cur.body, folder: 'Home' })).status, 200);
  assert.ok(r.has('Home/a.md'));
  const now = r.text('Home/a.md'), src = /^!\[\]\((.+?\.png)\)/.exec(now)[1];
  assert.equal((await r.call('GET', `/picture?p=${r.q('Home/a.md')}&src=${r.q(src)}`)).status, 200, now);
});

test('a ZIP file that was left behind goes at the next start', async (t) => {
  const r = await rig(t);
  const left = path.join(r.data, 'import-0123456789ab.zip'), other = path.join(r.data, 'mine.zip');
  fs.writeFileSync(left, 'x'); fs.writeFileSync(other, 'x');
  r.restart();
  assert.equal(fs.existsSync(left), false);
  assert.equal(fs.existsSync(other), true);
});

test('the Notes page is served whole, small, and once', async (t) => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'notespage-'));
  const port = 20000 + Math.floor(Math.random() * 12000);
  const child = spawn(process.execPath, [path.join(__dirname, '..', 'server.js')], { env: { PATH: process.env.PATH, PORT: String(port), HOST: '127.0.0.1', DATA_DIR: dir, APP_PASSWORD: 'page-test-password' }, stdio: 'ignore' });
  t.after(async () => { const gone = new Promise((r) => child.once('exit', r)); child.kill('SIGKILL'); await gone; fs.rmSync(dir, { recursive: true, force: true }); });
  const at = `http://127.0.0.1:${port}`;
  let res;
  for (let i = 0; i < 100 && !res; i++) res = await fetch(at + '/notes', { redirect: 'manual' }).catch(() => wait(50));
  assert.equal(res.status, 308);
  assert.equal(res.headers.get('location'), 'notes/');
  const page = await fetch(at + '/notes/');
  assert.equal(page.status, 200);
  assert.equal(page.headers.get('content-encoding'), 'gzip');
  assert.match(page.headers.get('content-security-policy'), /default-src 'self'/);
  assert.doesNotMatch(page.headers.get('content-security-policy'), /script-src|unsafe-eval/);
  assert.match(await page.text(), /<script/);
  for (const f of ['notes.js', 'notes.css']) assert.equal((await fetch(`${at}/notes/${f}`)).status, 200);
  const again = await fetch(at + '/notes/notes.js', { headers: { 'If-None-Match': (await fetch(at + '/notes/notes.js')).headers.get('etag') } });
  assert.equal(again.status, 304);
  for (const p of ['/notes/../server.js', '/notes/..%2fserver.js', '/notes/vendor/../../app.js', '/notes/package.json']) assert.doesNotMatch(await (await fetch(at + p)).text(), /SERVER_VERSION|createNoteFiles/);
});
