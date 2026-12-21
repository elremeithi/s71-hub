// Browserless v2 screenshot requests, shared by the extension/app (lib/thumbs.js) and the server
// worker (server/worker/worker.mjs). Pure: give it a fetch function.
//
// POST <server>/chromium/screenshot?token=… (older images: /screenshot) with a JSON body; returns the image.

// Ad / tracker hosts never loaded for screenshots, and CSS hiding cookie-consent and ad banners.
export const AD_PATTERNS = ['doubleclick\\.net', 'googlesyndication\\.com', 'googleadservices\\.com', 'adservice\\.google\\.', 'googletagservices\\.com',
  'amazon-adsystem\\.com', 'taboola\\.com', 'outbrain\\.com', 'criteo\\.(com|net)', 'adnxs\\.com', 'pubmatic\\.com', 'rubiconproject\\.com',
  'adsrvr\\.org', 'moatads\\.com', 'scorecardresearch\\.com', 'quantserve\\.com', 'media\\.net', 'teads\\.tv', 'smartadserver\\.com', 'yieldmo\\.com', 'zedo\\.com'];
export const HIDE_CSS = `#onetrust-consent-sdk,#onetrust-banner-sdk,#CybotCookiebotDialog,.fc-consent-root,.qc-cmp2-container,[id^="sp_message_container"],
#usercentrics-root,#didomi-host,.cc-window,.cookie-banner,#cookie-banner,[id*="cookie-consent" i],[class*="cookie-consent" i],[class*="cookieconsent" i],
[id^="google_ads"],[id^="div-gpt-ad"],.adsbygoogle,ins.adsbygoogle,[data-ad-slot],[class*="ad-container" i],[id*="ad-container" i]{display:none!important}
html,body{overflow:auto!important}`;

export const serverBase = server => String(server || '').trim().replace(/\/+$/, '').replace(/^(?![a-z]+:\/\/)/i, 'http://');

// Ask the server for a screenshot. scale < 1 makes the server render a smaller image directly
// (deviceScaleFactor), which the worker uses because it has no image library to resize with.
// Returns the Response of the first attempt that produced an image; throws a readable error.
export async function requestScreenshot(fetchFn, url, { server, token, width = 1280, height = 800, delay = 1500, blockAds = true, scale = 1, timeoutMs = 75000 }) {
  const base = serverBase(server);
  const tok = token ? `token=${encodeURIComponent(token)}` : '';
  const qs = extra => { const parts = [tok, extra].filter(Boolean); return parts.length ? '?' + parts.join('&') : ''; };
  const full = { url, options: { type: 'jpeg', quality: 82, fullPage: false }, viewport: { width, height, deviceScaleFactor: scale }, gotoOptions: { waitUntil: 'networkidle2', timeout: 30000 }, waitForTimeout: delay, bestAttempt: true };
  const minimal = { url, options: { type: 'jpeg', quality: 82 }, viewport: { width, height } };
  // Most capable request first; each fallback drops options an older/stricter server rejects (HTTP 400).
  const attempts = blockAds
    ? [{ q: qs('blockAds=true'), body: { ...full, rejectRequestPattern: AD_PATTERNS, addStyleTag: [{ content: HIDE_CSS }] } },
       { q: qs('blockAds=true'), body: full }, { q: qs(''), body: full }, { q: qs(''), body: minimal }]
    : [{ q: qs(''), body: full }, { q: qs(''), body: minimal }];
  let lastErr;
  for (const path of ['/chromium/screenshot', '/screenshot']) {
    for (const { q, body } of attempts) {
      const ctl = new AbortController();
      const t = setTimeout(() => ctl.abort(), timeoutMs);
      let r;
      try { r = await fetchFn(base + path + q, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body), credentials: 'omit', signal: ctl.signal }); }
      finally { clearTimeout(t); }
      if (r.ok && /^image\//.test(r.headers.get('content-type') || '')) return r;
      const detail = (await r.text().catch(() => '')).replace(/\s+/g, ' ').slice(0, 160);
      lastErr = new Error(`Screenshot server: HTTP ${r.status}${r.status === 401 || r.status === 403 ? ' — check the token' : ''}${detail ? ': ' + detail : ''}`);
      if (r.status === 404) break;          // try the other endpoint path
      if (r.status !== 400) throw lastErr;  // 400 = option not supported: retry with less
    }
  }
  throw lastErr;
}
