// Screenshots through the Chrome DevTools Protocol, for any headless Chrome/Chromium that exposes
// a DevTools endpoint (chromedp/headless-shell, browserless's WebSocket endpoint, a Chrome started
// with --remote-debugging-port, ...). Uses Node's built-in WebSocket (Node 22+), no dependencies.
//
// CDP_URL may be:
//   http://host:9222                         -> the browser's WebSocket address is read from /json/version
//   ws://host:9222/devtools/browser/<id>     -> used as is
//   ws://host:3000?token=...                 -> browserless and similar services
import { AD_PATTERNS, HIDE_CSS } from '../../extension/lib/shots.js';

// DevTools blocks by wildcard, not regex: turn the shared regex list into wildcards.
const BLOCKED = AD_PATTERNS.flatMap((p) => {
  const m = /^(.*)\(([^)]+)\)(.*)$/.exec(p);
  const alts = m ? m[2].split('|').map((a) => m[1] + a + m[3]) : [p];
  return alts.map((a) => '*' + a.replace(/\\\./g, '.') + '*');
});

async function browserWsUrl(cdpUrl) {
  const u = new URL(cdpUrl);
  if (u.protocol === 'ws:' || u.protocol === 'wss:') return u.href;
  const r = await fetch(new URL('/json/version', u), { signal: AbortSignal.timeout(10000) });
  if (!r.ok) throw new Error(`DevTools endpoint: HTTP ${r.status}`);
  const ws = new URL((await r.json()).webSocketDebuggerUrl);
  // Chrome reports its own idea of its address (often localhost): keep the host we were given.
  ws.protocol = u.protocol === 'https:' ? 'wss:' : 'ws:';
  ws.host = u.host;
  return ws.href;
}

function connect(url, timeoutMs) {
  return new Promise((resolve, reject) => {
    const ws = new WebSocket(url);
    const t = setTimeout(() => { try { ws.close(); } catch {} reject(new Error('DevTools endpoint: connection timed out')); }, timeoutMs);
    ws.onopen = () => { clearTimeout(t); resolve(ws); };
    ws.onerror = () => { clearTimeout(t); reject(new Error('DevTools endpoint: fetch failed (cannot connect)')); };
  });
}

class Session {
  constructor(ws) {
    this.ws = ws; this.id = 0; this.pending = new Map(); this.waiters = [];
    ws.onmessage = (ev) => {
      const msg = JSON.parse(typeof ev.data === 'string' ? ev.data : Buffer.from(ev.data).toString());
      if (msg.id && this.pending.has(msg.id)) {
        const { resolve, reject } = this.pending.get(msg.id);
        this.pending.delete(msg.id);
        if (msg.error) reject(new Error('DevTools: ' + msg.error.message)); else resolve(msg.result);
      } else if (msg.method) {
        this.waiters = this.waiters.filter((w) => !(w.method === msg.method && w.sessionId === msg.sessionId && (w.resolve(msg.params), true)));
      }
    };
    ws.onclose = () => { for (const { reject } of this.pending.values()) reject(new Error('DevTools: connection closed')); this.pending.clear(); };
  }
  send(method, params = {}, sessionId) {
    const id = ++this.id;
    return new Promise((resolve, reject) => {
      this.pending.set(id, { resolve, reject });
      this.ws.send(JSON.stringify({ id, method, params, ...(sessionId ? { sessionId } : {}) }));
    });
  }
  once(method, sessionId, timeoutMs) {
    return new Promise((resolve) => {
      const w = { method, sessionId, resolve };
      this.waiters.push(w);
      setTimeout(() => { this.waiters = this.waiters.filter((x) => x !== w); resolve(null); }, timeoutMs);
    });
  }
}

// Returns a Response holding a JPEG, like requestScreenshot() does for Browserless.
export async function cdpScreenshot(cdpUrl, url, { width = 1280, height = 800, delay = 1500, blockAds = true, scale = 1, timeoutMs = 75000 } = {}) {
  if (!cdpUrl) throw new Error('CDP_URL is not set');
  const ws = await connect(await browserWsUrl(cdpUrl), 15000);
  const s = new Session(ws);
  const deadline = setTimeout(() => ws.close(), timeoutMs);
  let targetId;
  try {
    ({ targetId } = await s.send('Target.createTarget', { url: 'about:blank' }));
    const { sessionId } = await s.send('Target.attachToTarget', { targetId, flatten: true });
    const call = (m, p) => s.send(m, p, sessionId);
    await call('Page.enable');
    await call('Network.enable');
    await call('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: scale, mobile: false });
    if (blockAds) {
      await call('Network.setBlockedURLs', { urls: BLOCKED });
      await call('Page.addScriptToEvaluateOnNewDocument', {
        source: `document.addEventListener('DOMContentLoaded',()=>{const s=document.createElement('style');s.textContent=${JSON.stringify(HIDE_CSS)};document.documentElement.appendChild(s)});`,
      });
    }
    const loaded = s.once('Page.loadEventFired', sessionId, 30000);
    const nav = await call('Page.navigate', { url });
    if (nav.errorText) throw new Error('Page could not be loaded: ' + nav.errorText);
    await loaded; // on timeout, take the screenshot of whatever is there (like bestAttempt)
    await new Promise((r) => setTimeout(r, delay));
    const shot = await call('Page.captureScreenshot', { format: 'jpeg', quality: 82, fromSurface: true });
    return new Response(Buffer.from(shot.data, 'base64'), { headers: { 'content-type': 'image/jpeg' } });
  } finally {
    clearTimeout(deadline);
    if (targetId) await s.send('Target.closeTarget', { targetId }).catch(() => {});
    try { ws.close(); } catch {}
  }
}
