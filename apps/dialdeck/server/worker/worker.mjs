#!/usr/bin/env node
// DialDeck screenshot worker: runs on your server (e.g. Unraid) next to Browserless.
//
// Your devices are the remote: they add dials or tap "Re-capture" and sync. This worker watches the
// same Nextcloud/WebDAV folder, renders the requested pages with Browserless (ads blocked), puts the
// screenshots into the encrypted image packs and updates the bundle. Every device then receives them
// on its next sync. Devices never need to reach Browserless themselves.
//
// It reuses DialDeck's own code (extension/lib) for WebDAV, the bundle/pack format, encryption and
// the field-level merge, so its writes merge cleanly with edits made on your devices at the same time.
//
// Configuration (environment variables; any of them can also be given as <NAME>_FILE=/path):
//   DAV_URL            https://cloud.example.com/remote.php/dav/files/USER/   (required)
//   DAV_USER           Nextcloud user
//   DAV_PASSWORD       Nextcloud app password
//   DAV_FOLDER         DialDeck                       (same folder as in the app's Sync settings)
//   PASSPHRASE         your DialDeck encryption passphrase (required when sync is encrypted)
//   SHOTS_MODE         browserless (REST API) or cdp (any Chrome DevTools endpoint)
//   BROWSERLESS_URL    http://192.168.1.71:3012
//   CDP_URL            http://headless-chrome:9222  or  ws://host:3000?token=...   (SHOTS_MODE=cdp)
//   STATUS_FILE        local JSON file the worker keeps its counters in (RaidPilot shows it)
//   BROWSERLESS_TOKEN  Browserless token, if it has one
//   POLL_SECONDS       30      how often to check for requests
//   BATCH              8       screenshots per round
//   CONCURRENCY        2       screenshots rendered at the same time
import fs from 'node:fs';
import { createHash, randomBytes } from 'node:crypto';
import { WebDAV } from '../../extension/lib/webdav.js';
import { keyFromInfo, encrypt } from '../../extension/lib/crypto.js';
import { encodeBundle, decodeBundle, buildPack } from '../../extension/lib/sync.js';
import { patch, settingsOf } from '../../extension/lib/model.js';
import { requestScreenshot } from '../../extension/lib/shots.js';
import { cdpScreenshot } from './cdp.mjs';

const VERSION = '1';
const env = (k, d) => {
  const f = process.env[k + '_FILE'];
  if (f) return fs.readFileSync(f, 'utf8').trim();
  return process.env[k] ?? d;
};
const CFG = {
  davUrl: env('DAV_URL'),
  user: env('DAV_USER', ''),
  pass: env('DAV_PASSWORD', ''),
  folder: (env('DAV_FOLDER', 'DialDeck') || 'DialDeck').replace(/^\/+|\/+$/g, ''),
  passphrase: env('PASSPHRASE', ''),
  server: env('BROWSERLESS_URL', 'http://192.168.1.71:3012'),
  token: env('BROWSERLESS_TOKEN', ''),
  mode: (env('SHOTS_MODE', 'browserless') || 'browserless').toLowerCase() === 'cdp' ? 'cdp' : 'browserless',
  cdpUrl: env('CDP_URL', ''),
  statusFile: env('STATUS_FILE', ''),
  poll: Math.max(2, Number(env('POLL_SECONDS', '30'))),
  batch: Math.max(1, Number(env('BATCH', '8'))),
  concurrency: Math.max(1, Number(env('CONCURRENCY', '2'))),
  retryBaseMs: Math.max(100, Number(env('RETRY_BASE_MS', '60000'))), // failed page: retry after 2, 4, 8… x this
};
const P = {
  bundle: `${CFG.folder}/dialdeck.bundle`,
  keyinfo: `${CFG.folder}/keyinfo.json`,
  packs: `${CFG.folder}/packs`,
  pack: id => `${CFG.folder}/packs/${id}.pack`,
  status: `${CFG.folder}/worker.json`,
};
const log = (...a) => console.log(new Date().toISOString(), ...a);
// Never log or store URLs: errors are reported with addresses removed.
const clean = e => String(e?.message || e).replace(/https?:\/\/\S+/g, '<url>').slice(0, 200);

let dav, key = null, lastEtag = null;
const stats = { done: 0, failed: 0, queue: 0, lastError: '', started: Date.now() };
const attempts = new Map(); // job key -> { n, next }
let lastStatusWrite = 0;

async function init() {
  if (!CFG.davUrl) throw new Error('DAV_URL is required');
  dav = new WebDAV({ url: CFG.davUrl, username: CFG.user, password: CFG.pass });
  const r = await dav.get(P.keyinfo, 'text');
  if (r.status === 200) {
    if (!CFG.passphrase) throw new Error('The DialDeck data is end-to-end encrypted: set PASSPHRASE to the same passphrase as in the app');
    key = await keyFromInfo(CFG.passphrase, JSON.parse(r.body));
    log('encryption key ready');
  } else log('sync data is not encrypted (no keyinfo.json)');
}

const jobKey = d => `${d.id}|${d.url}|${d.thumb?.request || 0}`;
// Same rule as the app's awaitingServer(): a screenshot dial with no image yet, or a re-capture request.
const wanted = d => !d.deleted && d.type === 'link' && d.thumb?.mode === 'auto' && !d.thumb?.failed &&
  /^https?:/i.test(d.url || '') && (!d.thumb?.image || (d.thumb?.request || 0) > (d.thumb?.at || 0));

function shoot(url, opts) {
  return CFG.mode === 'cdp' ? cdpScreenshot(CFG.cdpUrl, url, opts) : requestScreenshot(fetch, url, { server: CFG.server, token: CFG.token, ...opts });
}

async function render(d, st) {
  const width = st.captureWidth || 1280, height = st.captureHeight || 800;
  const opts = { width, height, delay: st.captureDelay ?? 1500, blockAds: st.screenshotBlockAds !== false, scale: Math.min(1, (st.thumbWidth || 560) / width) };
  const r = await shoot(d.url, opts);
  const bytes = new Uint8Array(await r.arrayBuffer());
  return { bytes, type: r.headers.get('content-type') || 'image/jpeg', h: createHash('sha256').update(bytes).digest('hex') };
}

async function tick() {
  const r = await dav.get(P.bundle);
  if (r.status === 404) { stats.queue = 0; return; } // no device has synced yet
  const now = Date.now();
  const retryDue = [...attempts.values()].some(a => a.next <= now);
  if (r.etag && r.etag === lastEtag && !retryDue) return; // nothing new since the last round
  const bundle = await decodeBundle(r.body, key);
  const st = settingsOf(bundle.data);
  if (st.screenshotMode && st.screenshotMode !== 'worker') { lastEtag = r.etag; stats.queue = 0; return; } // app set to another mode
  const all = Object.values(bundle.data.dials).filter(wanted);
  stats.queue = all.length;
  const jobs = all.filter(d => (attempts.get(jobKey(d))?.next || 0) <= now).slice(0, CFG.batch);
  if (!jobs.length) { lastEtag = r.etag; return; }
  log(`${all.length} screenshot(s) waiting; rendering ${jobs.length}`);

  // render with limited concurrency
  const results = [];
  let i = 0, serverDown = null;
  await Promise.all(Array.from({ length: Math.min(CFG.concurrency, jobs.length) }, async () => {
    while (i < jobs.length && !serverDown) {
      const d = jobs[i++];
      const k = jobKey(d);
      try {
        results.push({ d, readTs: d._ts?.thumb || 0, url: d.url, shot: await render(d, st) });
        attempts.delete(k);
      } catch (e) {
        const msg = clean(e);
        if (/fetch failed|ECONNREFUSED|EHOSTUNREACH|ETIMEDOUT|ENOTFOUND|aborted|timed out|connection closed|CDP_URL/i.test(msg)) { serverDown = msg; break; } // Browserless itself is down: not this page's fault
        const a = attempts.get(k) || { n: 0 };
        a.n++; a.next = Date.now() + Math.min(3600e3, CFG.retryBaseMs * 2 ** a.n);
        attempts.set(k, a);
        stats.lastError = msg;
        if (a.n >= 3) results.push({ d, readTs: d._ts?.thumb || 0, url: d.url, failed: true }); // give up: stop the app's spinner; "Re-capture" retries
      }
    }
  }));
  if (serverDown) { stats.lastError = 'Screenshot service not reachable: ' + serverDown; log(stats.lastError); }
  if (!results.length) return;

  // upload the new screenshots as one pack (images before the bundle that references them)
  const ok = results.filter(x => x.shot);
  let packId = null;
  if (ok.length) {
    packId = randomBytes(16).toString('hex');
    const seen = new Set();
    const entries = ok.filter(x => !seen.has(x.shot.h) && seen.add(x.shot.h)).map(x => ({ h: x.shot.h, type: x.shot.type, bytes: x.shot.bytes }));
    await dav.ensureDir(P.packs);
    const body = buildPack(entries);
    await dav.put(P.pack(packId), key ? await encrypt(key, body.buffer) : body, { ifNoneMatch: '*', contentType: 'application/octet-stream' });
  }

  // apply to the latest bundle; on a concurrent write (412) re-read and re-apply
  let cur = bundle, etag = r.etag;
  for (let attempt = 0; attempt < 6; attempt++) {
    const t = Date.now();
    let changed = 0;
    for (const x of results) {
      const d = cur.data.dials[x.d.id];
      // skip if the dial changed since we read it (address edited, thumbnail mode switched, deleted…)
      if (!d || d.deleted || d.url !== x.url || d.thumb?.mode !== 'auto' || (d._ts?.thumb || 0) > x.readTs) continue;
      if (x.applied === t) continue;
      x.applied = t;
      if (x.shot) {
        patch(d, { thumb: { ...d.thumb, image: x.shot.h, at: t, src: 'server', failed: false, fit: 'cover' } }, t);
        cur.index[x.shot.h] = packId;
      } else patch(d, { thumb: { ...d.thumb, failed: true, at: t, src: 'server' } }, t);
      changed++;
    }
    if (!changed) break;
    const w = await dav.put(P.bundle, await encodeBundle(cur, key), { ifMatch: etag, contentType: 'application/octet-stream' });
    if (w.status === 412) {
      const r2 = await dav.get(P.bundle);
      if (r2.status !== 200) break;
      cur = await decodeBundle(r2.body, key); etag = r2.etag;
      continue;
    }
    lastEtag = w.etag || (await dav.stat(P.bundle))?.etag || null;
    const made = results.filter(x => x.shot).length, failed = results.length - made;
    stats.done += made; stats.failed += failed;
    if (made) stats.lastShotAt = Date.now();
    stats.queue = Math.max(0, stats.queue - made - failed);
    log(`saved ${made} screenshot(s)${failed ? `, ${failed} failed` : ''}`);
    break;
  }
  await writeStatus(true);
}

// worker.json: encrypted, counts only, so the app can show whether the worker is running.
// Local status for RaidPilot (counts only, never addresses).
function writeLocalStatus() {
  if (!CFG.statusFile) return;
  const body = JSON.stringify({ seen: Date.now(), mode: CFG.mode, done: stats.done, failed: stats.failed, queue: stats.queue, lastError: stats.lastError, lastShotAt: stats.lastShotAt || 0, since: stats.started });
  try { fs.writeFileSync(CFG.statusFile + '.tmp', body); fs.renameSync(CFG.statusFile + '.tmp', CFG.statusFile); } catch (e) { log('local status write failed:', clean(e)); }
}

async function writeStatus(force) {
  if (!force && Date.now() - lastStatusWrite < 5 * 60e3) return;
  lastStatusWrite = Date.now();
  const body = JSON.stringify({ seen: Date.now(), version: VERSION, done: stats.done, failed: stats.failed, queue: stats.queue, lastError: stats.lastError, since: stats.started });
  await dav.put(P.status, key ? await encrypt(key, new TextEncoder().encode(body).buffer) : body, { contentType: 'application/octet-stream' }).catch(e => log('status write failed:', clean(e)));
}

// --test: render one page and report, without touching the sync folder.
async function selfTest() {
  const t0 = Date.now();
  try {
    const r = await shoot(env('TEST_URL', 'https://example.com/'), { width: 1280, height: 800, delay: 500, scale: 0.5, timeoutMs: 45000 });
    const bytes = (await r.arrayBuffer()).byteLength;
    console.log(JSON.stringify({ ok: true, mode: CFG.mode, bytes, ms: Date.now() - t0 }));
  } catch (e) {
    console.log(JSON.stringify({ ok: false, mode: CFG.mode, error: clean(e), ms: Date.now() - t0 }));
    process.exitCode = 1;
  }
}

async function main() {
  if (process.argv.includes('--test')) return selfTest();
  log(`DialDeck screenshot worker ${VERSION}: folder "${CFG.folder}", ${CFG.mode === 'cdp' ? 'DevTools endpoint' : 'Browserless'} ${CFG.mode === 'cdp' ? CFG.cdpUrl.replace(/token=[^&]+/, 'token=…') : CFG.server}, every ${CFG.poll}s`);
  for (;;) {
    try {
      if (!dav) await init();
      await tick();
      await writeStatus(false);
    } catch (e) {
      stats.lastError = clean(e);
      log('error:', stats.lastError);
      if (/passphrase|Decryption failed|required/i.test(stats.lastError)) { dav = null; } // re-read config/key next round
    } finally {
      writeLocalStatus();
    }
    if (process.env.WORKER_ONCE) break;
    await new Promise(res => setTimeout(res, CFG.poll * 1000));
  }
}

main();
