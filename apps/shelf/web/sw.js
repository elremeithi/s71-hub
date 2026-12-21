'use strict';
// Shelf's service worker: downloads in pieces.
//
// A download (a /files/... link with ?dl) is fetched as a series of 16 MB
// range requests and handed to the browser as one continuous file. No single
// request runs long enough to be cut by a proxy such as Cloudflare, and when
// a connection drops anyway, only the missing part is asked for again.
// Browsers run service workers only on https:// pages (and localhost); on a
// plain-http LAN address downloads simply go straight to the server.

const CHUNK = 16 * 1024 * 1024;
const TRIES = 12;

self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', e => e.waitUntil(self.clients.claim()));
// The page pings while it is open, which keeps this worker alive during long downloads.
self.addEventListener('message', e => e.waitUntil(Promise.resolve()));

self.addEventListener('fetch', e => {
  const r = e.request;
  if (r.method !== 'GET' || r.headers.has('range')) return;
  const url = new URL(r.url);
  if (url.origin !== self.location.origin || !url.pathname.startsWith(new URL('files/', self.registration.scope).pathname) || !url.searchParams.has('dl')) return;
  e.respondWith(pieced(url.href));
});

const sleep = ms => new Promise(r => setTimeout(r, ms));

// Fetches bytes start..end (inclusive). Retries dropped connections and
// gateway errors; gives up on answers that retrying cannot fix.
async function piece(url, start, end, validator) {
  let lastErr;
  for (let i = 0; i < TRIES; i++) {
    if (i) await sleep(Math.min(30000, 1000 * 2 ** (i - 1)));
    let res;
    try {
      const headers = { Range: `bytes=${start}-${end}` };
      if (validator) headers['If-Range'] = validator;
      res = await fetch(url, { headers, credentials: 'same-origin', cache: 'no-store' });
    } catch (err) {
      lastErr = err;
      continue;
    }
    if (res.status === 206) {
      const m = /bytes (\d+)-/.exec(res.headers.get('Content-Range') || '');
      if (m && Number(m[1]) === start) return res;
      lastErr = new Error('the server sent the wrong part of the file');
      continue;
    }
    if (res.status === 200 && validator) throw new Error('the file changed on the server during the download');
    if (res.status === 200 || res.status === 416 || (res.status >= 400 && res.status < 500 && res.status !== 408 && res.status !== 429)) return res;
    lastErr = new Error('HTTP ' + res.status);
  }
  throw lastErr;
}

async function pieced(url) {
  let first;
  try {
    first = await piece(url, 0, CHUNK - 1);
  } catch {
    return fetch(url); // let the browser report it
  }
  // Small files, errors (login expired, not found) and servers without
  // range support go through unchanged.
  if (first.status !== 206) return first;
  const total = Number((first.headers.get('Content-Range') || '').split('/')[1]);
  if (!Number.isFinite(total)) return first;
  const validator = first.headers.get('ETag') || first.headers.get('Last-Modified');

  const headers = new Headers();
  for (const h of ['Content-Type', 'Content-Disposition', 'Last-Modified', 'X-Content-Type-Options']) {
    const v = first.headers.get(h);
    if (v) headers.set(h, v);
  }
  headers.set('Content-Length', String(total));

  let pos = 0;
  let reader = first.body.getReader();
  const body = new ReadableStream({
    async pull(ctrl) {
      for (;;) {
        try {
          const { done, value } = await reader.read();
          if (!done) {
            pos += value.byteLength;
            ctrl.enqueue(value);
            return;
          }
        } catch {
          // The connection dropped inside a piece: ask again from where it stopped.
        }
        if (pos >= total) {
          ctrl.close();
          return;
        }
        try {
          const res = await piece(url, pos, Math.min(total, pos + CHUNK) - 1, validator);
          if (res.status !== 206) throw new Error('HTTP ' + res.status);
          reader = res.body.getReader();
        } catch (err) {
          ctrl.error(err);
          return;
        }
      }
    },
    cancel() {
      reader.cancel().catch(() => {});
    },
  });
  return new Response(body, { status: 200, headers });
}
