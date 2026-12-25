// The Hijri date that the UAE's Awqaf authority shows on its home page, as any visitor sees it:
//   node awqaf.js [the last list] > awqaf.json
// The page draws itself, so it's opened in a browser. Once a day is enough: when the last list
// already has today's, nothing is asked and nothing is written.
const fs = require('fs'), zlib = require('zlib');
const PAGE = 'UAE Awqaf authority\'s home page', URL = 'https://www.awqaf.gov.ae/ar';
(async () => {
  const hour = +new Date().toLocaleString('en', { timeZone: 'Asia/Dubai', hour: 'numeric', hourCycle: 'h23' });
  if (hour < 5 || hour >= 17) return; // the Hijri day begins at sunset, and the page may change then
  try { if (JSON.parse(zlib.gunzipSync(fs.readFileSync(process.argv[2]))).read[PAGE] === new Date().toLocaleDateString('sv', { timeZone: 'Asia/Dubai' })) return; } catch { /* no list yet */ }
  const { chromium } = require('playwright-core');
  const b = await chromium.launch({ executablePath: process.env.CHROME || undefined, channel: process.env.CHROME ? undefined : 'chrome', proxy: process.env.HTTPS_PROXY ? { server: process.env.HTTPS_PROXY } : undefined });
  try {
    const p = await (await b.newContext({ locale: 'ar-AE', timezoneId: 'Asia/Dubai' })).newPage();
    await p.goto(URL, { waitUntil: 'domcontentloaded', timeout: 45000 });
    // A Hijri date by itself, with today's date beside it.
    const text = await (await p.waitForFunction(() => {
      const w = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
      while (w.nextNode()) {
        if (!/^\s*\d{1,2}\s+\D+\s+14[45]\d\D{0,5}$/.test(w.currentNode.textContent)) continue;
        const all = w.currentNode.parentElement.parentElement.innerText;
        if (all.length < 200 && all.includes(String(new Date().getFullYear()))) return all;
      }
      return null;
    }, null, { timeout: 40000 })).jsonValue();
    console.log(JSON.stringify({ text }));
  } finally { await b.close(); }
})().catch((e) => { console.error(String(e).slice(0, 300)); process.exit(1); });
