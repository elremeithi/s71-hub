// Run by js_test.go: node transfer_test.cjs <address of the bad network>
const http = require('node:http'), assert = require('node:assert/strict'), { createHash } = require('node:crypto');
const base = process.argv[2];
globalThis.XMLHttpRequest = class {
  constructor() { this.h = {}; this.upload = {}; this.status = 0; this.responseText = ''; }
  open(m, u) { this.m = m; this.u = u; }
  setRequestHeader(k, v) { this.h[k] = v; }
  abort() { this.gone = true; this.r?.destroy(); this.onabort(); }
  async send(b) {
    const body = b == null ? null : typeof b === 'string' ? Buffer.from(b) : Buffer.from(await b.arrayBuffer());
    if (body) this.h['Content-Length'] = body.length;
    let ended = false; const end = (f) => { if (!ended && !this.gone) { ended = true; f.call(this); } };
    const r = this.r = http.request(this.u, { method: this.m, headers: this.h, timeout: this.timeout }, (a) => {
      const l = []; a.on('data', (c) => l.push(c)); a.on('error', () => end(this.onerror)); a.on('close', () => { if (!a.complete) end(this.onerror); });
      a.on('end', () => { if (!a.complete) return; this.status = a.statusCode; this.responseText = Buffer.concat(l).toString(); this.upload.onprogress?.({ loaded: body?.length || 0 }); end(this.onload); });
    });
    r.on('error', () => end(this.onerror)); r.on('timeout', () => r.destroy()); r.end(body);
  }
};
const T = require('./transfer.js');
const make = (n) => { const b = new Uint8Array(n); for (let i = 0; i < n; i++) b[i] = i * 7 + Math.floor(i / 251); return b; };
(async () => {
  for (const n of [0, 1, 55, 56, 63, 64, 65, 1000, 16384]) assert.equal(T.hex(T.sha(make(n))), createHash('sha256').update(make(n)).digest('hex'), `sha of ${n}`);
  for (const [n, want] of [[1, '6e340b9cffb37a989ca544e6bb780a2c78901d3fb33738768511a30617afa01d'], [5000000, 'f49a35d1cf456051bfa0c4e15fe7cb17a0676b1f613acfd1fc63db2c43a37ba6']]) {
    const b = make(n), l = []; for (let i = 0; i < n; i += 131072) l.push(await T.pieceSum(b.subarray(i, Math.min(n, i + 131072)), 131072, n <= 131072));
    const r = T.hex(await T.root(l, 131072)); if (want) assert.equal(r, want);
  }
  const t = Date.now(); T.sha(make(8 << 20)); console.log('sha-256 in plain JavaScript:', Math.round(8000 / (Date.now() - t)), 'MB/s');
  await Promise.all([0, 100, 3 << 20, (9 << 20) + 12345, 24 << 20].map(async (n, i) => {
    let seen = 0; const f = new File([make(n)], `papier-é-${i}.bin`, { type: 'text/plain', lastModified: 1 });
    const r = await T.send(f, { base: base + '/api/pieces', headers: { 'X-Who': 'js' }, to: `/in?name=js${i}`, onprogress: (d, a) => { assert.ok(d <= a); seen = d; } });
    assert.equal(r.status, 201); assert.equal(r.json().name, `js${i}`); assert.equal(seen, n);
  }));
  const stop = new AbortController(), big = new File([make(12 << 20)], 'stopped');
  setTimeout(() => stop.abort(), 60);
  await assert.rejects(T.send(big, { base: base + '/api/pieces', headers: { 'X-Who': 'js' }, to: '/in?name=stopped', signal: stop.signal }), { name: 'AbortError' });
  await assert.rejects(T.send(big, { base: base + '/api/pieces', headers: { 'X-Who': 'js' }, to: '/secret' }), { name: 'Refused', status: 403 });
  console.log('ok');
})().catch((e) => { console.error(e); process.exit(1); });
