// Uses the page of a running S71-Fastmail as a computer and as a tablet would, with the stand-in
// mail (world.py, mail.html) in place of Fastmail. run.sh starts all that and calls this.
// page.js use|again <address of the page> <password> <world.py's log> <the files folder>
'use strict';
const fs = require('fs');
let pw; try { pw = require('playwright'); } catch { pw = require('playwright-core'); }
const [stage, base, password, logFile, files] = process.argv.slice(2);
const wait = (ms) => new Promise((r) => setTimeout(r, ms));
let failed = 0;
function check(what, ok, more = '') {
  if (!ok) failed++;
  console.log(`${ok ? 'ok     ' : 'FAILED '} ${what}${ok && !more ? '' : ' ' + (typeof more === 'string' ? more : JSON.stringify(more))}`);
}
// What reached the stand-in sites since the last mark. Its notes are Python's b'…': bring back the letters.
let mark = 0;
const log = () => fs.readFileSync(logFile, 'utf8');
const since = () => log().slice(mark).split('\n').map((l) => (/\\x/.test(l) ? Buffer.from(l.replace(/\\x(..)/g, (_, h) => String.fromCharCode(parseInt(h, 16))), 'latin1').toString() : l));
const start = () => { mark = log().length; };
async function until(fn, ms = 6000) {
  for (const end = Date.now() + ms; Date.now() < end; await wait(50)) { const v = await fn(); if (v) return v; }
  return null;
}
const noted = (re, ms) => until(() => since().map((l) => l.match(re)).filter(Boolean).pop(), ms);

async function device({ w = 1280, h = 800, dpr = 1, touch = false, held = false } = {}) {
  const b = await pw.chromium.launch({ ...(process.env.CHROME ? { executablePath: process.env.CHROME } : {}), ignoreDefaultArgs: ['--disable-popup-blocking'],
    args: ['--no-proxy-server', '--ignore-certificate-errors', '--host-resolver-rules=MAP shop.example.com 93.184.215.14,MAP public.example.org 93.184.215.14'] });
  const c = await b.newContext({ viewport: { width: w, height: h }, deviceScaleFactor: dpr, hasTouch: touch, isMobile: touch, ignoreHTTPSErrors: true });
  if (held) await c.addInitScript(() => { window.open = () => null; });
  const p = await c.newPage(), tabs = [], errors = [];
  c.on('page', (q) => { if (q !== p) tabs.push(q); });
  p.on('pageerror', (e) => errors.push(e.message));
  await p.goto(base); await p.fill('input[type=password]', password); await p.click('button');
  await p.waitForFunction(() => typeof client !== 'undefined' && Object.keys(client.id_to_window).length, null, { timeout: 60000 });
  await wait(2500);
  const cdp = await c.newCDPSession(p), finger = (type, ...at) => cdp.send('Input.dispatchTouchEvent', { type, touchPoints: at });
  return { b, p, tabs, errors,
    shot: (name) => (process.env.SHOTS ? p.screenshot({ path: `${process.env.SHOTS}/${name}.png` }) : null),
    windows: () => p.evaluate(() => Object.values(client.id_to_window).map((x) => x.title)),
    closeOthers: () => p.evaluate(() => Object.values(client.id_to_window).slice(1).forEach((x) => client.send_close_window(x))),
    keys: () => p.evaluate(() => document.activeElement.id === 's71-keys'),
    async tap(x, y, ms = 60) { await finger('touchStart', { x, y }); await wait(ms); await finger('touchEnd'); },
    async swipe(x, y, dy, steps = 12, hold = 120) {
      await finger('touchStart', { x, y });
      for (let i = 1; i <= steps; i++) { await finger('touchMove', { x, y: y + dy * i / steps }); await wait(16); }
      await wait(hold); await finger('touchEnd');
    } };
}

async function computer() {
  const d = await device(), { p, tabs } = d;
  await d.shot('computer');
  const out = { 'a link': [280, 108, 'https://shop.example.com/offer?id=1&b=%20c'], 'a link without a new tab': [440, 108, 'https://public.example.org/plain'], 'an http link': [592, 108, 'http://public.example.org/old'],
    'a link through the mail\'s own address': [773, 108, 'https://shop.example.com/redirected'], 'a link from a script': [975, 108, 'https://shop.example.com/script'], 'a link that is blank first': [1142, 108, 'https://shop.example.com/late'] };
  for (const [what, [x, y, want]] of Object.entries(out)) { // Chrome tries https for an http link, by itself
    await p.bringToFront(); start(); tabs.length = 0;
    const t = Date.now(); await p.mouse.click(x, y);
    const tab = await until(() => tabs[0]), ms = Date.now() - t;
    await tab?.waitForLoadState().catch(() => {}); await wait(500);
    const says = tab ? await tab.evaluate(() => [location.href, window.opener === null, document.referrer]) : [];
    const asked = since().filter((l) => l.startsWith(`GET ${new URL(want).host} /${want.split('/').slice(3).join('/')} `));
    check(`${what} opens in this browser, once`, says[0]?.replace(/^https?/, '') === want.replace(/^https?/, '') && says[1] === true && says[2] === '' && asked.length === 1 && tabs.length === 1, [ms + ' ms', ...says, asked.length]);
    await tab?.close();
  }
  await p.bringToFront(); tabs.length = 0; start();
  for (const [x, y] of [[267, 144], [348, 144], [418, 144], [450, 144]]) { await p.mouse.click(x, y); await wait(900); }
  check('javascript:, data:, file: and tel: do nothing', tabs.length === 0 && (await d.windows()).length === 1, await d.windows());
  await p.mouse.click(509, 144);
  check('mailto: stays with the mail', !!await noted(/GET app\.fastmail\.com \/action\/compose\/\?mailto=/)); await wait(1500);
  await p.mouse.click(656, 144);
  check('a message in a new window stays inside', !!await until(async () => (await d.windows()).includes('A message')) && !tabs.length);
  await d.closeOthers(); await wait(1000);
  const before = fs.readdirSync(files);
  await p.mouse.click(1077, 144);
  check('an attachment is saved in Files', !!await until(() => fs.readdirSync(files).some((f) => /^report.*\.pdf$/.test(f) && !before.includes(f)))); await wait(1500);
  await d.closeOthers(); await wait(800);

  await p.mouse.click(440, 320); await wait(400); start();
  await p.evaluate(async () => {
    for (const [key, code] of [['م', 'KeyL'], ['ر', 'KeyV'], ['ح', 'KeyP'], ['ب', 'KeyF'], ['ا', 'KeyH'], [' ', 'Space'], ['é', 'Digit2'], ['ш', 'KeyI'], ['€', 'KeyE']]) {
      for (const t of ['keydown', 'keyup']) { document.dispatchEvent(new KeyboardEvent(t, { key, code, bubbles: true, cancelable: true })); await new Promise((r) => setTimeout(r, 40)); }
    }
  });
  check('typing, also in Arabic', !!await noted(/text: مرحبا éш€/), since().filter((l) => /text:/.test(l)).pop()?.slice(-40) || '');
  for (const k of ['Control+t', 'Control+l', 'Control+h', 'Control+b', 'F6', 'F7', 'F10']) {
    await p.keyboard.press(k); await wait(800); start(); await p.keyboard.type('zy');
    check(`${k} doesn't take the keyboard away`, !!await noted(/text: .*zy/, 3000));
  }
  await p.keyboard.press('Control+w');
  check('closed, the mail opens again', !!await until(async () => { await wait(500); return (await d.windows()).some((t) => /^Inbox/.test(t)); }, 15000));
  check('no errors in the page', !d.errors.length, d.errors); await d.b.close();

  const h = await device({ held: true }); await wait(1500);
  await h.p.mouse.click(280, 108);
  check('a tab held back: the page says where the link goes', /shop\.example\.com/.test(await h.p.innerText('#s71-link', { timeout: 6000 }).catch(() => '')));
  await h.b.close();
}

async function tablet() {
  const d = await device({ dpr: 2, touch: true }), { p, tabs } = d; tabs.length = 0;
  await d.tap(280, 108);
  check('a tap on a link opens it in this browser', !!await until(() => tabs[0]));
  for (const t of tabs) await t.close();
  await p.bringToFront(); await wait(800); start(); await d.tap(60, 196);
  check('a tap follows a link in the mail', !!await noted(/size 1280x800/)); await wait(800);
  const top = () => Number(since().map((l) => l.match(/scroll (\d+)/)).filter(Boolean).pop()?.[1]);
  start(); await d.swipe(300, 600, -300); await wait(900); const slow = top();
  check('a finger scrolls, and the page follows it', slow > 280 && slow < 325, `300 moved it ${slow}`);
  let from = slow, flick = 0;
  for (let i = 0; i < 3 && flick <= 330; i++) { // a slow machine can make a flick look like a finger that stopped
    start(); await d.swipe(300, 600, -300, 6, 0); await wait(2500); flick = top() - from; from = top();
  }
  check('a flick glides on', flick > 330, `300 moved it ${flick}`);
  start(); await d.tap(300, 300); check('a tap is a click', !!await noted(/click on Sam Example/));
  start(); await d.tap(300, 300, 800); check('a long press is a right click', !!await noted(/right click on Sam Example/));
  await wait(500); check('no keyboard without a text field', !await d.keys());
  await d.tap(700, 200); check('a tap in a text field opens the keyboard', !!await until(() => d.keys()));
  start(); for (const c of 'Hello مرحبا') await p.keyboard.insertText(c);
  check('it writes, also in Arabic', !!await noted(/text: Hello مرحبا/));
  await d.shot('tablet'); await d.tap(300, 300); check('a tap elsewhere closes it', !!await until(async () => !await d.keys()));
  start(); await p.setViewportSize({ width: 800, height: 1280 });
  await noted(/size/, 8000); await wait(2500); // it may pass through another size while it turns
  const size = await noted(/size (\d+)x(\d+)/);
  check('held upright, folders, list and message still fit', size && +size[1] >= 992, size ? `${size[1]}x${size[2]}` : 'nothing');
  start(); await d.tap(670, 1254); check('taps reach the lower half there', !!await noted(/click at the bottom/));
  await d.shot('tablet-upright');

  start(); const c = await device({ w: 1440, h: 900 });
  check('opened on a computer, it takes the computer\'s size', !!await noted(/size 1440x900/, 8000));
  check('and the tablet says so', /opened somewhere else/.test(await d.p.innerText('body')));
  start(); await d.p.click('button, a'); check('and can take it back', !!await noted(/size 10\d\dx/, 10000));
  check('no errors in the page', !d.errors.length && !c.errors.length, [...d.errors, ...c.errors]);
  await c.b.close(); await d.b.close();
}

// Signs in at the stand-in, for "again" after the container was killed.
async function signIn() {
  const d = await device(); await d.p.mouse.click(45, 152); await wait(1500); await d.p.keyboard.type('sam'); await d.p.keyboard.press('Enter');
  check('signed in to the stand-in', !!await noted(/POST app\.fastmail\.com \/login/)); await wait(20000); await d.b.close(); // Firefox writes its cookies down every 15 seconds
}
async function again() {
  const last = log().split('\n').filter((l) => /GET app\.fastmail\.com \/mail\/Inbox/.test(l)).pop() || '';
  check('killed and started again: still signed in, without anyone opening the page', /kept=yes/.test(last) && /session=yes/.test(last), last.slice(0, 120));
  const d = await device(); check('and the mail is on the page', (await d.windows()).some((t) => /^Inbox/.test(t))); await d.b.close();
}

(async () => {
  if (stage === 'again') await again(); else { await computer(); await signIn(); await tablet(); }
  console.log(failed ? `${failed} failed` : 'all ok'); process.exit(failed ? 1 : 0);
})().catch((e) => { console.error(e); process.exit(1); });
