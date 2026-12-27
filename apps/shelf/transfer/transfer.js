'use strict';
// Sends files to RaidPilot in small pieces, each with its checksum, several at once; what broke off goes on
// where it was, also after the page was closed (see hash.go for how it works, and client.go for the same in Go).
//
//   const r = await Transfer.send(file, { to: '/api/documents?name=x.pdf', onprogress: (done, all, waiting) => … });
//   r.status, r.type, r.text, r.json(): what the address answered. It throws only when there's no answer.
//
// This file is part of the transfer package; the pages get it from their server.
const Transfer = (() => {
  const LEAF = 16384, PIECE = 131072, MOST = 1 << 17, SMALL = 4 << 20, RUN = 32 << 20, AIM = 2000, LANES = 3, PATIENT = 15 * 60e3;

  // ---------- checksums ----------
  const K = new Uint32Array(64), H0 = new Uint32Array(8);
  { // SHA-256's constants: roots of the first primes
    const frac = (x) => ((x - Math.floor(x)) * 4294967296) | 0;
    for (let n = 2, i = 0; i < 64; n++) { let p = true; for (let d = 2; d * d <= n; d++) if (n % d === 0) { p = false; break; } if (p) { if (i < 8) H0[i] = frac(Math.sqrt(n)); K[i++] = frac(Math.cbrt(n)); } }
  }
  const W = new Int32Array(64);
  function sha(b) { // where the browser's own can't be had: pages over plain http
    const h = new Int32Array(H0), n = b.length, tail = new Uint8Array(((n % 64) < 56 ? 64 : 128));
    const full = n - (n % 64); tail.set(b.subarray(full)); tail[n % 64] = 128;
    new DataView(tail.buffer).setUint32(tail.length - 8, Math.floor(n / 536870912)); new DataView(tail.buffer).setUint32(tail.length - 4, (n << 3) >>> 0);
    const run = (d, end) => {
      for (let o = 0; o < end; o += 64) {
        for (let i = 0, j = o; i < 16; i++, j += 4) W[i] = (d[j] << 24) | (d[j + 1] << 16) | (d[j + 2] << 8) | d[j + 3];
        for (let i = 16; i < 64; i++) { const x = W[i - 15], y = W[i - 2]; W[i] = (W[i - 16] + W[i - 7] + (((x >>> 7) | (x << 25)) ^ ((x >>> 18) | (x << 14)) ^ (x >>> 3)) + (((y >>> 17) | (y << 15)) ^ ((y >>> 19) | (y << 13)) ^ (y >>> 10))) | 0; }
        let a = h[0], c1 = h[1], c = h[2], e1 = h[3], e = h[4], f = h[5], g = h[6], k = h[7];
        for (let i = 0; i < 64; i++) {
          const t = (k + (((e >>> 6) | (e << 26)) ^ ((e >>> 11) | (e << 21)) ^ ((e >>> 25) | (e << 7))) + ((e & f) ^ (~e & g)) + K[i] + W[i]) | 0;
          const u = ((((a >>> 2) | (a << 30)) ^ ((a >>> 13) | (a << 19)) ^ ((a >>> 22) | (a << 10))) + ((a & c1) ^ (a & c) ^ (c1 & c))) | 0;
          k = g; g = f; f = e; e = (e1 + t) | 0; e1 = c; c = c1; c1 = a; a = (t + u) | 0;
        }
        h[0] += a; h[1] += c1; h[2] += c; h[3] += e1; h[4] += e; h[5] += f; h[6] += g; h[7] += k;
      }
    };
    run(b, full); run(tail, tail.length);
    const o = new Uint8Array(32), v = new DataView(o.buffer); for (let i = 0; i < 8; i++) v.setInt32(i * 4, h[i]);
    return o;
  }
  const own = typeof crypto !== 'undefined' && crypto.subtle && (typeof isSecureContext === 'undefined' || isSecureContext);
  const sum = own ? async (b) => new Uint8Array(await crypto.subtle.digest('SHA-256', b)) : sha;
  const ZERO = new Uint8Array(32);
  const pair = (a, b) => { const x = new Uint8Array(64); x.set(a); x.set(b, 32); return sum(x); };
  async function tree(l, width, pad) {
    for (; width > 1; width /= 2) {
      const n = [];
      for (let i = 0; i < l.length; i += 2) n.push(pair(l[i], l[i + 1] || pad));
      l = await Promise.all(n); pad = await pair(pad, pad);
    }
    return l[0] || pad;
  }
  const pow2 = (n) => { let p = 1; while (p < n) p *= 2; return p; };
  const pieceSize = (size) => { let p = PIECE; while (Math.ceil(size / p) > MOST) p *= 2; return p; };
  async function pieceSum(b, piece, only) {
    const l = [];
    for (let i = 0; i < b.length; i += LEAF) l.push(sum(b.subarray(i, Math.min(b.length, i + LEAF))));
    return tree(await Promise.all(l), only ? pow2(l.length) : piece / LEAF, ZERO);
  }
  async function root(sums, piece) {
    if (sums.length < 2) return sums[0] || ZERO;
    return tree(sums, pow2(sums.length), await tree([ZERO], piece / LEAF, ZERO));
  }
  const hex = (b) => Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('');

  // ---------- requests ----------
  /** One request. It always resolves: status 0 is a connection that broke. */
  function ask(method, url, { body = null, head = {}, signal, moved, time = 90e3 } = {}) {
    return new Promise((ok, no) => {
      const x = new XMLHttpRequest();
      x.open(method, url); x.timeout = time;
      for (const [k, v] of Object.entries(head)) x.setRequestHeader(k, v);
      if (body) x.setRequestHeader('Content-Type', typeof body === 'string' ? 'application/json' : 'application/octet-stream');
      const stop = () => x.abort(), end = () => { signal?.removeEventListener('abort', stop); let s = null; try { s = JSON.parse(x.responseText); } catch { /* a proxy's page */ } ok({ code: x.status, s: s && typeof s === 'object' && s.state ? s : null }); };
      if (moved) x.upload.onprogress = (e) => moved(e.loaded);
      x.onload = x.onerror = x.ontimeout = end;
      x.onabort = () => { signal?.removeEventListener('abort', stop); no(new DOMException('Cancelled', 'AbortError')); };
      if (signal?.aborted) return void no(new DOMException('Cancelled', 'AbortError'));
      signal?.addEventListener('abort', stop);
      x.send(body);
    });
  }
  const passing = (c) => c === 0 || c === 408 || c === 425 || c === 429 || (c >= 500 && c !== 507 && c !== 501);
  class Refused extends Error { constructor(code, text) { super(text); this.name = 'Refused'; this.status = code; } }
  const words = (c) => ({ 0: 'The connection kept breaking off. Try again when it\'s steadier: it goes on where it stopped.', 401: 'You\'re signed out. Sign in again and send it once more: it goes on where it stopped.', 413: 'A proxy in front of the server lets nothing through, not even small pieces.', 507: 'There isn\'t enough space on the server.' }[c] || `The server answered ${c}.`);
  const answer = (s) => { const b = Uint8Array.from(atob(s.body || ''), (c) => c.charCodeAt(0)), text = new TextDecoder().decode(b); return { status: s.code, ok: s.code < 400, type: s.type || '', text, json: () => JSON.parse(text) }; };
  const nap = (ms, signal) => new Promise((ok, no) => { // ends early when the network comes back
    const end = () => { clearTimeout(t); globalThis.removeEventListener?.('online', wake); signal?.removeEventListener('abort', stop); }, wake = () => { end(); ok(); }, stop = () => { end(); no(new DOMException('Cancelled', 'AbortError')); };
    const t = setTimeout(wake, ms);
    globalThis.addEventListener?.('online', wake); signal?.addEventListener('abort', stop); if (signal?.aborted) stop();
  });

  /** Sends a File or Blob to an address of the server.
   *  to, method (POST), type; head: headers for the address, X-… only; headers: with every request (the sign-in's);
   *  base: where the pieces go; key: what it's found by later; onprogress(done, all, waiting);
   *  signal: to stop; keep: what arrived stays then, to go on later. */
  async function send(file, o) {
    const { to, method = 'POST', type = file.type || '', base = '/api/pieces', headers = { 'X-S71': '1' }, head = {}, signal, onprogress = () => {} } = o;
    const size = file.size, piece = pieceSize(size), count = Math.ceil(size / piece), sums = new Array(count);
    const bytes = new TextEncoder().encode(o.key || `${file.name || ''}|${size}|${file.lastModified || ''}`), key = hex(await sum(bytes));
    const run = hex(typeof crypto !== 'undefined' && crypto.getRandomValues ? crypto.getRandomValues(new Uint8Array(12)) : new Uint8Array(12).map(() => Math.random() * 256));
    const start = { key, run, to, method, type, size, head };
    let got = new Uint8Array(count), on = new Uint8Array(count), n = 0, id = '', last = Date.now(), most = Math.floor(RUN / piece), waiting = 0, old = false;
    const flying = new Map(), show = () => { let d = n * piece; for (const v of flying.values()) d += v; onprogress(Math.min(size, d), size, waiting > 0); };
    const call = (m, path, x = {}) => ask(m, base + path, { ...x, head: { ...headers, ...x.head }, signal });
    const read = async (i) => {
      let b;
      try { b = new Uint8Array(await file.slice(i * piece, Math.min(size, (i + 1) * piece)).arrayBuffer()); } catch { throw new Refused(0, 'The file can\'t be read any more. Pick it again.'); }
      if (b.length !== Math.min(piece, size - i * piece)) throw new Refused(0, 'The file changed while it was being sent. Send it again.');
      const h = await pieceSum(b, piece, count === 1);
      if (sums[i] && hex(sums[i]) !== hex(h)) throw new Refused(409, 'The file changed while it was being sent. Send it again.');
      sums[i] = h;
      return b;
    };
    const parts = async (from, k) => { const l = []; for (let i = from; i < from + k; i++) { const b = await read(i); l.push(sums[i], b); } return new Blob(l); };
    const again = async (tries, code) => {
      if (Date.now() - last > PATIENT) throw new Refused(code, words(code));
      waiting++; show();
      const d = Math.min(20000, 300 * 2 ** Math.min(tries, 7));
      try { await nap(d / 2 + Math.random() * d / 2, signal); } finally { waiting--; }
    };
    const bye = () => { if (id) ask('DELETE', `${base}/${id}`, { head: headers, time: 10e3 }).catch(() => {}); };
    // An address that says no for now (a code is needed first, or its disk is full) can take the file later: it stays.
    const kept = (s) => s.state === 'failed' && (s.code >= 500 || [401, 403, 409, 423].includes(s.code));
    const over = (s) => s && (s.state === 'done' || (s.state === 'failed' && !passing(s.code)));
    const learn = (s) => {
      if (!s?.piece) return;
      const b = atob(s.have || ''); let k = 0;
      for (let i = 0; i < count; i++) k += got[i] = i >> 3 < b.length && b.charCodeAt(i >> 3) & (128 >> (i & 7)) ? 1 : 0;
      if (k > n) last = Date.now();
      n = k; show();
    };
    const next = (k) => { let from = 0; while (from < count && (got[from] || on[from])) from++; let c = 0; while (from + c < count && c < k && !got[from + c] && !on[from + c]) on[from + c++] = 1; return [from, c]; };

    async function lane(me, stop) {
      let k = 2, tries = 0;
      while (!stop.now) {
        k = Math.max(1, Math.min(k, most));
        const [from, c] = next(k);
        if (!c) return;
        let r, took = 0;
        try {
          const body = await parts(from, c), t = Date.now();
          r = await call('PUT', `/${id}?from=${from}`, { body, moved: (b) => { flying.set(me, Math.min(b, c * piece)); show(); } });
          took = Date.now() - t;
        } finally { flying.delete(me); for (let i = from; i < from + c; i++) on[i] = 0; }
        if (r.code === 200 && r.s) {
          for (let i = from; i < from + c; i++) if (!got[i]) { got[i] = 1; n++; }
          last = Date.now(); tries = 0; show();
          k = Math.max(1, Math.min(k * 2, Math.floor(c * AIM / Math.max(took, 5))));
          continue;
        }
        if (r.code === 413) { if (c === 1) throw new Refused(413, words(413)); most = Math.max(1, c >> 1); continue; }
        if (r.code !== 422 && !passing(r.code)) throw new Refused(r.code, r.s?.error || words(r.code));
        k = Math.max(1, k >> 1);
        await again(tries++, r.code);
        const st = await call('GET', `/${id}`, { time: 20e3 }); // what arrived before it broke counts
        if (st.code === 200) learn(st.s); else if (st.code === 404) throw new Refused(404, words(404));
      }
    }

    async function whole() {
      let r;
      for (let tries = 0; ; tries++) {
        r = await call('POST', '/start', { body: JSON.stringify(start), time: 30e3 });
        if (r.code === 200 && r.s) break;
        if (!passing(r.code) && r.code !== 200) throw Object.assign(new Refused(r.code, r.s?.error || words(r.code)), { final: true });
        await again(tries, r.code);
      }
      id = r.s.id;
      if (r.s.state === 'done') return r.s;
      if (r.s.piece !== piece) throw new Refused(0, 'This page is older than the server: reload it.');
      learn(r.s);
      for (let tries = 0; ; tries++) {
        const stop = { now: false };
        const l = await Promise.allSettled(Array.from({ length: LANES }, (_, i) => lane(i, stop).catch((e) => { stop.now = true; throw e; })));
        const bad = l.find((x) => x.status === 'rejected'); if (bad) throw bad.reason;
        for (let i = 0; i < count; i++) if (!sums[i]) { old = true; await read(i); if (signal?.aborted) throw new DOMException('Cancelled', 'AbortError'); } // there from before: are they this file's?
        r = await call('POST', `/${id}/finish`, { body: JSON.stringify({ root: hex(await root(sums.slice(), piece)) }) });
        while (r.s?.state === 'working') r = await call('GET', `/${id}?wait=1`);
        if (over(r.s)) return r.s;
        if (r.code === 409 && r.s?.state === 'refused' && old) { old = false; throw new Refused(404, r.s.error); } // another file's: all of it is sent again
        if (r.code === 404 || (r.code === 409 && r.s?.state === 'refused')) throw new Refused(r.code, r.s?.error || words(r.code));
        if (r.s?.state === 'failed' && tries > 5) return r.s;
        if (r.s) { last = Date.now(); learn(r.s); } else if (!passing(r.code)) throw new Refused(r.code, words(r.code));
        await again(tries, r.s?.code || r.code);
      }
    }

    try {
      if (size <= SMALL) { // all of it in one request
        const body = await parts(0, count), h = btoa(JSON.stringify({ ...start, root: hex(await root(sums.slice(), piece)) }).replace(/[\u0080-\uffff]/g, (c) => '\\u' + c.charCodeAt(0).toString(16).padStart(4, '0')));
        let r = await call('PUT', '/one', { body, head: { 'X-Transfer': h }, moved: (b) => onprogress(Math.min(b, size), size, false) });
        id = r.s?.id || '';
        while (r.s?.state === 'working') r = await call('GET', `/${id}?wait=1`);
        if (over(r.s)) { if (!kept(r.s)) bye(); onprogress(size, size, false); return answer(r.s); }
        if (r.code !== 422 && r.code !== 413 && r.code !== 404 && r.code !== 200 && r.code !== 409 && !passing(r.code)) throw new Refused(r.code, r.s?.error || words(r.code));
      }
      for (let tries = 0; ; tries++) {
        try { const s = await whole(); if (!kept(s)) bye(); onprogress(size, size, false); return answer(s); } catch (e) {
          if (!(e instanceof Refused) || e.status !== 404 || e.final || tries > 20) throw e; // forgotten by the server: from the start
          got.fill(0); on.fill(0); n = 0;
        }
      }
    } catch (e) {
      if ((e.name === 'AbortError' && !o.keep) || e.status === 409) bye();
      throw e;
    }
  }
  return { send, sum: async (b) => hex(await sum(new Uint8Array(b))), sha, pieceSum, root, pieceSize, hex };
})();
if (typeof module !== 'undefined') module.exports = Transfer;
