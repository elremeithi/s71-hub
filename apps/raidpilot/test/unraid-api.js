'use strict';
// A stand-in for the Unraid API, for the tests: GraphQL over HTTP and over graphql-transport-ws.
// The answers come from the demo data (src/mock.js). What it adds is what a real server does with
// them: it checks the key's rights, and says which fields an older API doesn't have.
const http = require('http');
const crypto = require('crypto');
const { MockClient } = require('../src/mock');

// The kind of an operation in a document that may hold several (GraphQL runs the named one).
function kindOf(query, name) {
  const m = new RegExp(`\\b(query|mutation|subscription)\\s+${name}\\b`).exec(query);
  return m && m[1];
}

function frame(text) {
  const b = Buffer.from(text), n = b.length;
  const head = n < 126 ? Buffer.from([0x81, n]) : n < 65536 ? Buffer.from([0x81, 126, n >> 8, n & 255]) : null;
  if (!head) throw new Error('too long for the stand-in');
  return Buffer.concat([head, b]);
}

// Whole text frames out of buf, and what's left. Enough for what a client sends here.
function unframe(buf) {
  const out = [];
  for (;;) {
    if (buf.length < 6) break;
    let n = buf[1] & 127, at = 2;
    if (n === 126) { n = buf.readUInt16BE(2); at = 4; }
    if (buf.length < at + 4 + n) break;
    const mask = buf.subarray(at, at + 4), data = Buffer.from(buf.subarray(at + 4, at + 4 + n));
    for (let i = 0; i < n; i++) data[i] ^= mask[i % 4];
    out.push({ op: buf[0] & 15, text: data.toString() });
    buf = buf.subarray(at + 4 + n);
  }
  return [out, buf];
}

/**
 * keys: { key: { read: true, change: true } }
 * missing: field names this (older) API doesn't know
 */
async function startUnraid({ keys, missing = [], noSockets = false }) {
  const demo = new MockClient({ url: 'demo' });
  const api = { calls: [], keys, missing: new Set(missing), sockets: new Set(), subs: new Map(), noSockets, answers: {} };
  // as GraphQL says it: one error for each place in the text, with its line
  const lacks = (query) => query.split('\n').flatMap((l, i) => [...api.missing].filter((f) => new RegExp(`\\b${f}\\b`).test(l)).map((f) => ({ message: `Cannot query field "${f}" on type "Query".`, locations: [{ line: i + 1, column: 1 }] })));

  const srv = http.createServer((req, res) => {
    let d = '';
    req.on('data', (c) => { d += c; });
    req.on('end', async () => {
      const say = (status, body) => { res.writeHead(status, { 'Content-Type': 'application/json' }); res.end(JSON.stringify(body)); };
      if (req.url !== '/graphql') return say(404, {});
      const b = JSON.parse(d), key = req.headers['x-api-key'], k = keys[key], kind = kindOf(b.query, b.operationName);
      api.calls.push({ op: b.operationName, kind, key, vars: b.variables });
      if (!k) return say(200, { errors: [{ message: 'API key validation failed' }] });
      if (!b.operationName && api.nameless) return say(200, api.nameless(b.query, key)); // the hub's own questions have no name
      const bad = lacks(b.query);
      if (bad.length) return say(400, { errors: bad });
      if (kind === 'mutation' ? !k.change : b.operationName === 'ApiKeys' ? !k.change : !k.read) return say(200, { errors: [{ message: 'Forbidden resource' }], data: null });
      try {
        const own = api.answers[b.operationName];
        say(200, { data: own ? own(b.variables) : await demo.request(b.operationName, b.variables) });
      } catch (e) { say(200, { errors: [{ message: e.message }], data: null }); }
    });
  });

  srv.on('upgrade', (req, sock) => {
    if (api.noSockets) return sock.end('HTTP/1.1 400 Bad Request\r\n\r\n');
    const accept = crypto.createHash('sha1').update(req.headers['sec-websocket-key'] + '258EAFA5-E914-47DA-95CA-C5AB0DC85B11').digest('base64');
    sock.write(`HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: ${accept}\r\nSec-WebSocket-Protocol: graphql-transport-ws\r\n\r\n`);
    api.sockets.add(sock);
    const say = (m) => { if (!sock.destroyed) sock.write(frame(JSON.stringify(m))); };
    let buf = Buffer.alloc(0), k = null, key;
    const mine = new Set();
    const gone = () => { api.sockets.delete(sock); mine.forEach((s) => api.subs.delete(s)); };
    sock.on('close', gone);
    sock.on('error', gone);
    sock.on('data', (c) => {
      let all;
      [all, buf] = unframe(Buffer.concat([buf, c]));
      for (const f of all) {
        if (f.op === 8) { sock.end(); return; }
        if (f.op !== 1) continue;
        const m = JSON.parse(f.text);
        if (m.type === 'connection_init') {
          key = m.payload?.['x-api-key']; k = keys[key];
          if (!k) { sock.end(); return; }
          say({ type: 'connection_ack' });
        } else if (m.type === 'subscribe') {
          const op = m.payload.operationName;
          api.calls.push({ op, kind: 'subscription', key, vars: m.payload.variables });
          const bad = lacks(m.payload.query);
          if (bad.length || !k?.read) { say({ id: m.id, type: 'error', payload: bad.length ? bad : [{ message: 'Forbidden resource' }] }); continue; }
          const s = Symbol(op);
          mine.add(s);
          api.subs.set(s, { op, vars: m.payload.variables, push: (data) => say({ id: m.id, type: 'next', payload: { data } }), end: () => say({ id: m.id, type: 'complete' }), id: m.id, sock });
        } else if (m.type === 'ping') {
          say({ type: 'pong' });
        } else if (m.type === 'complete') {
          for (const s of mine) if (api.subs.get(s)?.id === m.id) { api.subs.delete(s); mine.delete(s); }
        }
      }
    });
  });

  await new Promise((r) => srv.listen(0, '127.0.0.1', r));
  api.url = `http://127.0.0.1:${srv.address().port}`;
  // push an event to everyone subscribed to op; says how many got it
  api.push = (op, data) => { let n = 0; for (const s of api.subs.values()) if (s.op === op) { s.push(data); n++; } return n; };
  api.dropSockets = () => { for (const s of api.sockets) s.destroy(); };
  api.close = () => { api.dropSockets(); srv.close(); srv.closeAllConnections(); };
  return api;
}

module.exports = { startUnraid };
