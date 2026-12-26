'use strict';
// A server with nothing but the notes, for the tests beside this file.
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const http = require('node:http');
const assert = require('node:assert/strict');
const { createNoteFiles } = require('../notefiles.js');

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

module.exports = { rig, PNG, wait };
