'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const net = require('node:net');
const path = require('node:path');
const { spawn } = require('node:child_process');
const { fold, wordsOf, find } = require('../find.js');
const { rig } = require('./rig.js');

test('letters are compared as people type them', () => {
  assert.equal(fold('Café ÉTÉ Straße ٢٠٢٦'), 'cafe ete strasse 2026');
  assert.equal(fold('أُمّي في المدينة'), fold('امي في المدينه'));
  assert.equal(fold('a\nb\r\nç'), 'a\nb\r\nc'); // its lines stay lines
  assert.deepEqual(wordsOf('  “Big House” may, الكهرباء ').map((w) => [w.s, w.start]), [['big house', true], ['may', true], ['كهرباء', false]]);
  assert.deepEqual(wordsOf(' ,, '), []);
});

test('messages and notes are found, the newest first', () => {
  const m = [
    { id: 'a', ts: 1, device: 'PC', text: 'The dewa bill' }, { id: 'b', ts: 2, device: 'Phone', file: { name: 'DEWA May.pdf' } },
    { id: 'c', ts: 3, device: 'PC', text: `${'x '.repeat(3000)} dewa at the end` }, { id: 'd', ts: 4, device: 'PC', text: 'sudewa' },
  ];
  const n = [{ id: 'n', title: '', body: 'First line\nabout DEWA', updated: 9, by: 'PC' }];
  const r = find('dewa', 10, m, n);
  assert.equal(r.all, 4);
  assert.deepEqual(r.hits.map((h) => [h.id, h.kind, h.title]), [['n', 'note', 'First line'], ['c', 'text', undefined], ['b', 'file', 'DEWA May.pdf'], ['a', 'text', undefined]]);
  assert.ok(r.hits[1].text.length < 1300 && r.hits[1].text.includes('dewa at the end'));
  assert.deepEqual([find('dewa', 1, m, n).hits.length, find('dewa', 1, m, n).all], [1, 4]);
  assert.equal(find('dewa bill', 10, m, n).all, 1);
  assert.equal(find('', 10, m, n).all, 0);
});

test('notes are found whatever way a word was written', async (t) => {
  const early = await rig(t, { files: { 'Notes/a.md': 'found at once' } });
  assert.equal((await early.call('GET', '/find?q=once')).body.hits.length, 1); // nobody has opened Notes yet
  const r = await rig(t, { files: { 'Notes/a.md': 'عنوان\nفاتورة الكهرباء لشهر مايو', 'Notes/Café.md': 'one\ntwo\nStraße é und so' } });
  await r.list();
  const hits = async (q) => (await r.call('GET', `/find?q=${r.q(q)}`)).body.hits.map((h) => [h.p, h.n, h.x]);
  assert.deepEqual(await hits('فاتوره كهرباء'), [['a.md', 1, 'فاتورة الكهرباء لشهر مايو']]);
  assert.deepEqual(await hits('cafe so'), [['Café.md', 2, 'Straße é und so']]);
});

test("RaidPilot's search asks the server, which never gives codes", async (t) => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'flowfind-')), secret = 'a-secret-of-the-hub-for-tests';
  const port = await new Promise((ok) => { const s = net.createServer().listen(0, '127.0.0.1', () => { const p = s.address().port; s.close(() => ok(p)); }); });
  const p = spawn(process.execPath, [path.join(__dirname, '..', 'server.js')], { env: { PATH: process.env.PATH, PORT: String(port), HOST: '127.0.0.1', DATA_DIR: dir, APP_PASSWORD: 'not-a-real-password-1', S71_HUB_SECRET: secret }, stdio: 'ignore' });
  t.after(async () => { const end = new Promise((ok) => p.once('exit', ok)); p.kill(); await end; fs.rmSync(dir, { recursive: true, force: true }); });
  const call = async (method, where, body, head = { 'X-S71-Hub': secret, 'X-S71-Session': 'one', 'X-S71-Device': 'PC' }) => {
    const r = await fetch(`http://127.0.0.1:${port}/api/${where}`, { method, headers: { ...head, 'Content-Type': 'application/json' }, body: body && JSON.stringify(body) });
    return { status: r.status, body: await r.json() };
  };
  for (let i = 0; ; i++) try { await call('GET', 'config'); break; } catch (e) { if (i > 100) throw e; await new Promise((ok) => setTimeout(ok, 50)); }
  assert.ok((await call('POST', 'messages', { text: 'Pay the DEWA bill' })).status < 300);
  assert.ok((await call('POST', 'notes', { title: 'Dewa', body: 'account 77' })).status < 300);
  const r = await call('GET', 'find?q=dewa&most=5');
  assert.deepEqual([r.status, r.body.all, r.body.hits.map((h) => h.kind)], [200, 2, ['note', 'text']]);
  assert.equal((await call('GET', 'find?q=dewa', undefined, {})).status, 401);
});
