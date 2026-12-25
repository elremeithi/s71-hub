// Uses the isolated browser as a phone would, through its own page, on the made-up internet of
// world.py. smoke-browser.sh calls it: phone.js <address> <password> <world.py's log>
'use strict';
const fs = require('fs');
let pw; try { pw = require('playwright'); } catch { pw = require('playwright-core'); }
const [base, password, logFile] = process.argv.slice(2);
const wait = (ms) => new Promise((r) => setTimeout(r, ms));
let failed = 0, mark = 0;
const check = (what, ok, more = '') => { if (!ok) failed++; console.log(`${ok ? 'ok     ' : 'FAILED '} ${what} ${more}`); };
async function until(fn, ms = 8000) { for (const end = Date.now() + ms; Date.now() < end; await wait(60)) { const v = await fn(); if (v) return v; } return null; }

// What the page (phone.html) said since the last start().
const log = () => fs.readFileSync(logFile, 'utf8');
const start = () => { mark = log().length; };
const since = () => log().slice(mark).split('\n').filter((l) => l.includes(' /log?')).map((l) => decodeURIComponent(l.split('/log?')[1].split(' cookie=')[0]));
const said = (re, ms) => until(() => since().filter((x) => re.test(x)).pop(), ms);
const hub = async (method, path, body) => (await fetch(base + path, { method, headers: { Authorization: 'Bearer ' + password }, body: body && JSON.stringify(body) })).json();

(async () => {
  start();
  const { id, page } = await hub('POST', '/api/sessions', { url: 'http://good.example.com/phone', mobile: true });
  // A made-up phone's sharpness doesn't reach a frame that Chrome gives a process of its own.
  const b = await pw.chromium.launch({ args: ['--disable-features=IsolateSandboxedIframes'], ...(process.env.CHROME ? { executablePath: process.env.CHROME } : {}) });
  const c = await b.newContext({ viewport: { width: 412, height: 780 }, deviceScaleFactor: 2.625, hasTouch: true, isMobile: true });
  const p = await c.newPage(), errors = [];
  p.on('pageerror', (e) => errors.push(e.message));
  await wait(20000); // a slow phone: the browser is up long before it
  check('the first page waits for the phone', !since().some((l) => l.startsWith('facts')));
  await p.goto(base + page);
  const cdp = await c.newCDPSession(p), finger = (type, ...at) => cdp.send('Input.dispatchTouchEvent', { type, touchPoints: at });
  const tap = async (x, y, ms = 60) => { await finger('touchStart', { x, y }); await wait(ms); await finger('touchEnd'); };
  const swipe = async (y, dy, steps = 12, hold = 120) => {
    await finger('touchStart', { x: 200, y });
    for (let i = 1; i <= steps; i++) { await finger('touchMove', { x: 200, y: y + dy * i / steps }); await wait(16); }
    await wait(hold); await finger('touchEnd');
  };
  const facts = await said(/^facts/, 60000);
  check('a phone\'s browser, as wide as the phone', / \(Android \d+; Mobile; rv:\d+\.0\) .* 4(09|1\d)x\d+ dpr 2\.\d+ \| coarse true hover false/.test(facts || ''), facts || '');
  await wait(3000);
  const screen = p.frames().find((f) => f.url().includes('/x/')), keys = () => screen.evaluate(() => document.activeElement.id === 's71-keys');
  const top = () => Number(since().map((l) => l.match(/^scroll (\d+)/)).filter(Boolean).pop()?.[1]);
  check('no keyboard before a tap', !await keys());

  start(); await swipe(650, -300); await wait(1000);
  check('a finger scrolls, and the page follows it', top() > 270 && top() < 330, `300 moved it ${top()}`);
  start(); await swipe(300, 420); await wait(1000); check('and back', top() === 0, String(top()));

  await tap(150, 316);
  check('a tap in a text field opens the keyboard', !!await until(keys)); start();
  for (const ch of 'Hi مرحبا') await p.keyboard.insertText(ch);
  check('it writes, also in Arabic', !!await said(/^text i Hi مرحبا$/), since().pop());
  start(); await tap(200, 560);
  check('a tap elsewhere closes it', !!await said(/^click Item/) && !!await until(async () => !await keys()));
  start(); await tap(200, 560, 800); check('a long press opens the menu', !!await said(/^menu Item/)); await wait(500);
  await tap(20, 765); await wait(500);

  start(); // two fingers
  await finger('touchStart', { x: 200, y: 460, id: 1 }, { x: 200, y: 540, id: 2 });
  for (let i = 1; i <= 12; i++) { await finger('touchMove', { x: 200, y: 460 - 6 * i, id: 1 }, { x: 200, y: 540 + 6 * i, id: 2 }); await wait(20); }
  await finger('touchEnd'); check('two fingers zoom', !!await said(/^size [23]\d\dx/), since().pop()); await wait(800);
  await p.keyboard.press('Control+0'); await wait(1000);

  for (let i = 0; i < 14; i++) await swipe(700, -550, 4, 0); // to the end, where the field is behind the keyboard
  await wait(2500); start(); await tap(150, 730);
  check('a tap at the very bottom lands there', !!await said(/^click t$/), since().join(', '));
  await until(keys); await wait(500); start(); await p.setViewportSize({ width: 412, height: 420 });
  check('the field comes into view above the keyboard', !!await said(/^see t true \d+-\d+ of 3\d\d$/, 4000), since().pop());
  await p.setViewportSize({ width: 412, height: 780 }); await wait(800);
  await tap(200, 64);
  check('the address bar opens it too', !!await until(keys));
  await wait(300); await p.keyboard.insertText('public.example.org/typed\n');
  check('and goes to what is typed', !!await until(() => /HTTP \S+ public\.example\.org \/typed /.test(log())));
  check('no errors in the page', !errors.length, errors.join('; '));
  await b.close();
  await hub('DELETE', '/api/sessions/' + id);
  if (failed) { console.log(failed + ' failed'); process.exit(1); }
})().catch((e) => { console.log('FAILED', e.message); process.exit(1); });
