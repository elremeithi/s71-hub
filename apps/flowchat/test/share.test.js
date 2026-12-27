'use strict';
// A text from the phone's Share becomes a note, or is added to the one named Shared: in the encrypted
// notes, and in notes that are files.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const net = require('node:net');
const { spawn } = require('node:child_process');

async function server(t, files) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'share-')), root = path.join(dir, 'shelf');
  fs.mkdirSync(root);
  const port = await new Promise((r) => { const s = net.createServer().listen(0, '127.0.0.1', () => { const p = s.address().port; s.close(() => r(p)); }); });
  const secret = 'a-secret-only-for-this-test';
  const p = spawn(process.execPath, [path.join(__dirname, '..', 'server.js')], { env: { PATH: process.env.PATH, PORT: String(port), HOST: '127.0.0.1', DATA_DIR: path.join(dir, 'data'), NOTES_ROOT: root, APP_PASSWORD: 'not-a-real-password-1', S71_HUB_SECRET: secret }, stdio: 'ignore' });
  t.after(async () => { p.kill(); await new Promise((r) => { p.once('exit', r); }); fs.rmSync(dir, { recursive: true, force: true, maxRetries: 5 }); });
  const call = async (method, at, body) => {
    const r = await fetch(`http://127.0.0.1:${port}${at}`, { method, body: body && JSON.stringify(body), headers: { 'Content-Type': 'application/json', 'X-S71-Hub': secret, 'X-S71-User': 'admin', 'X-S71-Session': 's1', 'X-S71-Device': 'Phone', 'X-S71-Prefix': '' } });
    return { status: r.status, body: await r.json().catch(() => null) };
  };
  for (let i = 0; ; i++) { try { await call('GET', '/api/notes'); break; } catch (e) { if (i > 100) throw e; await new Promise((r) => setTimeout(r, 50)); } }
  if (files) assert.equal((await call('PUT', '/api/notefiles', { on: true, folder: 'Notes' })).status, 200);
  return { call, root };
}

test('a shared text, in the encrypted notes', async (t) => {
  const { call } = await server(t, false);
  assert.equal((await call('POST', '/api/notes/share', { title: 'A page', text: 'https://example.com/a' })).status, 201);
  assert.equal((await call('POST', '/api/notes/share', { text: 'one', add: true })).status, 201);
  assert.equal((await call('POST', '/api/notes/share', { title: 'Two *x*', text: 'two', add: true })).status, 201);
  assert.equal((await call('POST', '/api/notes/share', { text: '  ' })).status, 400);
  const l = (await call('GET', '/api/notes')).body.notes;
  assert.equal(l.length, 2);
  assert.equal(l.find((n) => n.title === 'A page').body, 'https://example.com/a');
  assert.match(l.find((n) => n.title === 'Shared').body, /^\*\*\d{4}-\d\d-\d\d \d\d:\d\d\*\*\n\none\n\n---\n\n\*\*[^*]+\*\* Two \\\*x\\\*\n\ntwo\n$/);
});

test('a shared text, in notes that are files', async (t) => {
  const { call, root } = await server(t, true);
  const text = (n) => fs.readFileSync(path.join(root, 'Notes', n), 'utf8');
  assert.equal((await call('POST', '/api/notes/share', { text: '# Milk and bread\nand eggs' })).status, 201);
  assert.equal(text('Milk and bread.md'), '# Milk and bread\nand eggs\n');
  assert.equal((await call('POST', '/api/notes/share', { text: 'one', add: true })).status, 201);
  fs.appendFileSync(path.join(root, 'Notes', 'Shared.md'), '\ntyped on the PC\n'); // by another program
  assert.equal((await call('POST', '/api/notes/share', { text: 'قائمة', add: true })).status, 201);
  assert.match(text('Shared.md'), /one\n\ntyped on the PC\n\n---\n\n\*\*[^*]+\*\*\n\nقائمة\n$/);
  assert.deepEqual(fs.readdirSync(path.join(root, 'Notes')).filter((x) => x.endsWith('.md')).sort(), ['Milk and bread.md', 'Shared.md']);
});
