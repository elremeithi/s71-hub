'use strict';
// The vault as people use it, with everything real: the hub, Vaultwarden as its makers publish it, its
// web vault in Chromium, and Bitwarden's own command line app. They all reach it over https at one address.
//
//   node real.js <the hub's program> <folder with the apps> <bw>      CHROME=<browser> SHOTS=<folder>
//
// With APPS_BEFORE=<folder with the apps> the first hub runs the Vaultwarden in there, an older one. Then
// it's updated, and everything after that is with the new one.
//
// An account is made, filled, and backed up on the vault's own schedule's terms. Then the server is lost:
// a new hub with nothing in it gets that one backup, at the same address. Nobody signs in again. Last, the
// same vault runs in a container of its own, as many people have it, and moves into RaidPilot from there.
const { execFile, execFileSync, spawn } = require('child_process');
const crypto = require('crypto');
const fs = require('fs'), http = require('http'), https = require('https'), net = require('net'), os = require('os'), path = require('path');
const { chromium } = (() => { try { return require('playwright-core'); } catch { return require('playwright'); } })();

const [HUB, APPS, BW] = process.argv.slice(2).map((p) => path.resolve(p));
const BEFORE = process.env.APPS_BEFORE && path.resolve(process.env.APPS_BEFORE);
const T = fs.mkdtempSync(path.join(os.tmpdir(), 'vault-')), SHOTS = process.env.SHOTS;
const PORT = 18090, TLS = 18443, PW = 'vault-test-password', MASTER = 'correct horse battery staple 7';
const VAULT = `https://localhost:${TLS}`, HOME = `https://127.0.0.1:${TLS}`, WHO = 'nora@example.com';
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
let failed = 0;
const ok = (what, good, more = '') => { if (!good) failed++; console.log(`${good ? 'ok  ' : 'FAIL'} ${what}${more !== '' ? ': ' + more : ''}`); return good; };
const until = async (what, fn, most = 30000) => {
  const end = Date.now() + most;
  for (let last; ; await sleep(250)) {
    try { const v = await fn(); if (v) return v; } catch (e) { last = e; }
    if (Date.now() > end) throw new Error(`${what} didn't happen in ${most / 1000} s${last ? ': ' + last.message : ''}`);
  }
};

// ---------------------------------------------------------------- https in front, as a reverse proxy does it
const cert = path.join(T, 'cert.pem'), key = path.join(T, 'key.pem'), roots = path.join(T, 'roots.pem');
execFileSync('openssl', ['req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-days', '2', '-keyout', key, '-out', cert, '-subj', '/CN=localhost',
  '-addext', 'subjectAltName=DNS:localhost,IP:127.0.0.1', '-addext', 'basicConstraints=critical,CA:TRUE'], { stdio: 'ignore' });
fs.copyFileSync(cert, roots);
const seen = []; // the vault's requests, to know who signed in again
let behind = PORT;
const forward = (req) => ({ host: '127.0.0.1', port: behind, method: req.method, path: req.url, headers: { ...req.headers, 'x-forwarded-for': '203.0.113.9', 'x-forwarded-proto': 'https', 'x-real-ip': '203.0.113.9' } });
const front = https.createServer({ cert: fs.readFileSync(cert), key: fs.readFileSync(key) }, (req, res) => {
  const note = { at: req.headers.host, line: `${req.method} ${req.url.split('?')[0]}`, body: '' };
  if (req.url.startsWith('/identity/connect/token')) req.on('data', (d) => { note.body += d; });
  seen.push(note);
  const out = http.request(forward(req), (r) => { note.status = r.statusCode; res.writeHead(r.statusCode, r.headers); r.pipe(res); });
  out.on('error', () => { res.writeHead(502); res.end(); });
  req.pipe(out);
});
front.on('upgrade', (req, sock, head) => {
  const up = net.connect(PORT, '127.0.0.1', () => {
    const h = { ...req.headers, 'x-forwarded-for': '203.0.113.9', 'x-forwarded-proto': 'https' };
    up.write(`${req.method} ${req.url} HTTP/1.1\r\n${Object.entries(h).map(([k, v]) => `${k}: ${v}\r\n`).join('')}\r\n`);
    up.write(head); up.pipe(sock); sock.pipe(up);
  });
  seen.push({ at: req.headers.host, line: 'WS ' + req.url.split('?')[0] });
  up.on('error', () => sock.destroy()); sock.on('error', () => up.destroy());
  up.on('close', () => sock.destroy()); sock.on('close', () => up.destroy());
});
const passwords = () => seen.filter((s) => /grant_type=password/.test(s.body)).length;

// ---------------------------------------------------------------- the hub
class Hub {
  constructor(name, env = {}, apps = APPS) { this.env = env; this.apps = apps; this.dir = path.join(T, name); this.bk = path.join(this.dir, 'backups'); this.cfg = path.join(this.dir, 'config'); fs.mkdirSync(this.bk, { recursive: true }); fs.mkdirSync(this.cfg); }
  async start() {
    const off = Object.fromEntries('raidpilot shelf syncking fastdav flowchat arrdeck dialdeck podcasts office pihole mail torrents links pctools browser drop timeline immich nginx'.split(' ').map((a) => [`ENABLE_${a.toUpperCase()}`, 'false']));
    const log = fs.openSync(path.join(this.dir, 'log'), 'a');
    this.p = spawn(HUB, [], { stdio: ['ignore', log, log], env: { PATH: process.env.PATH, ...off, HUB_LISTEN: `127.0.0.1:${PORT}`, HUB_CONFIG_DIR: this.cfg, HUB_BACKUP_DIR: this.bk, HUB_APPS_DIR: this.apps,
      SHELF_ROOT: path.join(this.dir, 'files'), HUB_PASSWORD: PW, HUB_TRUST_PROXY: 'true', PUID: String(process.getuid()), PGID: String(process.getgid()), SSL_CERT_FILE: roots, TZ: 'Asia/Dubai', ...this.env } });
    await until('the hub', () => fetch(`http://127.0.0.1:${PORT}/healthz`).then((r) => r.ok));
    const r = await fetch(`http://127.0.0.1:${PORT}/api/login`, { method: 'POST', headers: { 'Content-Type': 'application/json', 'X-S71': '1' }, body: JSON.stringify({ user: 'admin', password: PW }) });
    this.cookie = r.headers.getSetCookie().map((c) => c.split(';')[0]).join('; ');
    if (!r.ok) throw new Error('sign-in: ' + await r.text());
  }
  async api(method, url, body, fine = true) {
    const r = await fetch(`http://127.0.0.1:${PORT}${url}`, { method, headers: { 'X-S71': '1', 'Content-Type': 'application/json', Cookie: this.cookie }, body: body && JSON.stringify(body) });
    const d = await r.json().catch(() => ({}));
    if (fine && !r.ok) throw new Error(`${method} ${url}: ${r.status} ${JSON.stringify(d)}`);
    return { ...d, status: r.status };
  }
  job() { return until('the job', async () => { const { job } = await this.api('GET', '/api/backups'); return job?.finished && !job.finished.startsWith('0001') && job; }, 60000); }
  async stop() { this.p.kill(); await new Promise((r) => (this.p.exitCode !== null ? r() : this.p.once('exit', r))); }
  log() { return fs.readFileSync(path.join(this.dir, 'log'), 'utf8'); }
}

// ---------------------------------------------------------------- Bitwarden's command line app
const cli = (name) => {
  const home = path.join(T, 'cli-' + name);
  fs.mkdirSync(home, { recursive: true });
  let session = '';
  const run = (args, input) => new Promise((res, rej) => {
    const env = { PATH: process.env.PATH, HOME: home, BITWARDENCLI_APPDATA_DIR: home, NODE_EXTRA_CA_CERTS: cert, NO_PROXY: 'localhost,127.0.0.1', BW_NOINTERACTION: 'true', BW_PASSWORD: MASTER, NODE_NO_WARNINGS: '1' };
    if (session) env.BW_SESSION = session;
    const p = execFile(BW, args, { env, maxBuffer: 1 << 26 }, (e, out, err) => (e ? rej(new Error(`bw ${args[0]} ${args[1] || ''}: ${(err || out).trim().slice(0, 300)}`)) : res(out.trim())));
    p.stdin.end(input || '');
  });
  return { run, json: async (a, i) => JSON.parse(await run(a, i)),
    async login() { await run(['config', 'server', VAULT]); session = await run(['login', WHO, '--passwordenv', 'BW_PASSWORD', '--raw']); },
    async unlock() { session = await run(['unlock', '--passwordenv', 'BW_PASSWORD', '--raw']); } };
};
const b64 = (o) => Buffer.from(JSON.stringify(o)).toString('base64');
const login = (name, user, pass) => b64({ type: 1, name, notes: null, favorite: false, fields: [], login: { username: user, password: pass, uris: [{ match: null, uri: 'https://shop.example.com' }], totp: null }, reprompt: 0 });

// ---------------------------------------------------------------- the web vault
const web = {
  async open() {
    this.ctx = await chromium.launchPersistentContext(path.join(T, 'chrome'), { executablePath: process.env.CHROME, headless: true, ignoreHTTPSErrors: true, viewport: { width: 1280, height: 860 } });
    this.ctx.setDefaultTimeout(15000);
  },
  shot: async (pg, name) => { if (SHOTS) await pg.screenshot({ path: path.join(SHOTS, name + '.png') }); },
};


// A phone, as far as the server can tell: it signs in once, and from then on only renews its sign-in.
const get = (url, headers = {}, method = 'GET', body = '') => new Promise((res, rej) => {
  const r = https.request(url, { method, headers, ca: fs.readFileSync(cert) }, (x) => { let b = ''; x.on('data', (d) => { b += d; }); x.on('end', () => res({ status: x.statusCode, headers: x.headers, body: b })); });
  r.on('error', rej); r.end(body);
});
const alive = () => fetch('http://127.0.0.1:47809/alive').then((r) => r.ok);
const phone = {
  is: { 'Bitwarden-Client-Name': 'mobile', 'Bitwarden-Client-Version': '2026.11.0', 'Device-Type': '0' },
  async ask(url, body) { const r = await get(VAULT + url, { ...this.is, 'Content-Type': 'application/json' }, 'POST', JSON.stringify(body)); return { status: r.status, ...JSON.parse(r.body[0] === '{' ? r.body : '{}') }; },
  async token(form) {
    const r = await get(VAULT + '/identity/connect/token', { ...this.is, 'Content-Type': 'application/x-www-form-urlencoded' }, 'POST', new URLSearchParams(form).toString()), d = JSON.parse(r.body[0] === '{' ? r.body : '{}');
    if (r.status === 200) { this.renew = d.refresh_token; this.access = d.access_token; }
    return { status: r.status, error: r.status === 200 ? '' : r.body.slice(0, 200) };
  },
  async login() { // what every Bitwarden app does with the master password: it never leaves the device
    const k = await this.ask('/identity/accounts/prelogin/password', { email: WHO }), n = k.kdfSettings?.iterations ?? k.kdfIterations;
    if (!n || (k.kdfSettings?.kdfType ?? k.kdf)) throw new Error('prelogin: ' + JSON.stringify(k));
    const main = crypto.pbkdf2Sync(MASTER, WHO, n, 32, 'sha256'), hash = crypto.pbkdf2Sync(main, MASTER, 1, 32, 'sha256').toString('base64');
    const r = await this.token({ grant_type: 'password', username: WHO, password: hash, scope: 'api offline_access', client_id: 'mobile', deviceType: '0', deviceIdentifier: crypto.randomUUID(), deviceName: 'phone' });
    if (r.status !== 200) throw new Error('sign-in: ' + r.error);
  },
  renewIt() { return this.token({ grant_type: 'refresh_token', refresh_token: this.renew, client_id: 'mobile' }); },
  async sync() { const r = await get(VAULT + '/api/sync?excludeDomains=true', { ...this.is, Authorization: 'Bearer ' + this.access }); return r.status === 200 ? JSON.parse(r.body) : { status: r.status }; },
};

async function main() {
  await new Promise((r) => front.listen(TLS, '127.0.0.1', r));
  const file = path.join(T, 'recipe.txt'), text = 'flour, water, salt\n'.repeat(5000);
  fs.writeFileSync(file, text);

  console.log('\n# A new hub, and a vault in it');
  const a = new Hub('first', {}, BEFORE || APPS);
  hub = a;
  await a.start();
  ok('it starts switched off', !(await a.api('GET', '/api/me')).vaultwarden.enabled);
  await a.api('PUT', '/api/services/vaultwarden', { on: true });
  await web.open();
  const home = await web.ctx.newPage();
  await home.goto(HOME + '/login');
  await home.locator('#others button:has-text("password")').click(); // another device could approve it: this test's own
  await home.fill('input[name=user]', 'admin'); await home.fill('input[type=password]', PW); await home.press('input[type=password]', 'Enter');
  await home.locator('nav >> text=Vaultwarden').first().click();
  await home.locator('#vwAddr').waitFor();
  ok('the menu leads to its settings while it has no address', home.url().endsWith('#/vaultwarden/settings'));
  await web.shot(home, '1-new');
  await home.fill('#vwAddr', 'http://vault.example.com'); await home.click('#vwSave');
  ok('an address without https is refused', await home.locator('#toast >> text=https').first().waitFor().then(() => true, () => false));
  await home.fill('#vwAddr', VAULT); await home.click('#vwSave');
  await home.locator('#vwReach .note').waitFor();
  ok('it sees that the address leads here', (await home.locator('#vwReach').innerText()).includes('leads here, with https'), await home.locator('#vwReach').innerText());
  await until('Vaultwarden', alive);
  await home.locator('label.switch:has(#vwSign)').click();
  await home.locator('#toast >> text=New accounts are on').waitFor();
  await web.shot(home, '2-ready');

  console.log('\n# An account, and things in it');
  await until('Vaultwarden', alive);
  const pg = await web.ctx.newPage();
  await pg.goto(VAULT + '/#/signup');
  await pg.fill('input[type=email]', WHO); await pg.fill('input[formcontrolname=name]', 'Nora'); await pg.click('button[type=submit]');
  await pg.locator('input[type=password]').nth(1).waitFor();
  await pg.locator('input[type=password]').nth(0).fill(MASTER); await pg.locator('input[type=password]').nth(1).fill(MASTER);
  await pg.locator('input[formcontrolname=checkForBreaches]').uncheck();
  await pg.click('button[type=submit]');
  await pg.locator('text=Add it later').first().click();
  await pg.locator('button:has-text("Skip to web app"), a:has-text("Skip to web app"), app-vault').first().waitFor();
  const skip = pg.locator('button:has-text("Skip to web app"), a:has-text("Skip to web app")').first();
  if (await skip.isVisible()) await skip.click();
  await pg.locator('app-vault').first().waitFor();
  ok('an account made in the web vault', true);
  const one = cli('desk');
  await one.login();
  const bread = await one.json(['create', 'item', login('Bakery', 'nora', 'first-secret')]);
  ok('an entry made in Bitwarden\'s own app', !!bread.id);
  ok('it shows in the open web vault by itself', await pg.locator('text=Bakery').first().waitFor({ timeout: 15000 }).then(() => true, () => false));
  await one.run(['create', 'attachment', '--file', file, '--itemid', bread.id]);
  ok('a file attached to it', (await one.json(['get', 'item', bread.id])).attachments?.length === 1);
  await web.shot(pg, '3-vault');

  await phone.login();
  ok('a phone signed in', !!phone.renew);

  await a.api('PUT', '/api/vaultwarden', { signUps: false });
  await until('Vaultwarden', alive);
  const late = await phone.ask('/identity/accounts/register/send-verification-email', { email: 'mallory@example.com', name: 'Mallory' });
  ok('with new accounts off, nobody else can make one', late.status >= 400, late.status);

  console.log('\n# In RaidPilot\'s own page');
  await home.reload();
  await home.evaluate(() => { location.hash = '#/vaultwarden'; });
  const frame = home.frameLocator('iframe[title=Vaultwarden]');
  await frame.locator('#email').waitFor();
  const box = frame.locator('input[type=password]');
  await until('the password step', async () => { // its page takes a moment before the button works
    if (await box.isVisible()) return true;
    await frame.locator('#email').fill(WHO); await frame.locator('#email').press('Enter');
    return box.waitFor({ timeout: 1500 }).then(() => true, () => false);
  });
  await box.fill(MASTER); await frame.locator('input[type=password]').press('Enter');
  ok('the web vault works inside RaidPilot\'s page', await frame.locator('text=Bakery').first().waitFor().then(() => true, () => false));
  await web.shot(home, '4-frame');
  const page = await get(VAULT + '/');
  ok('only RaidPilot\'s page may show it inside', /frame-ancestors 'self' https:\/\/127\.0\.0\.1:18443 chrome-extension/.test(page.headers['content-security-policy']) && !page.headers['x-frame-options'], (page.headers['content-security-policy'].match(/frame-ancestors [^;]*/) || [''])[0].slice(0, 120));

  console.log('\n# Its admin page');
  ok('it is closed at the address', (await get(VAULT + '/admin')).status === 403 && (await get(VAULT + '/admin/diagnostics')).status === 403);
  ok('it asks for the owner\'s password', (await a.api('POST', '/api/vaultwarden/admin', { confirm: 'wrong' }, false)).status === 403);
  await sleep(1200); // after a wrong one, the hub waits a moment
  await home.evaluate(() => { location.hash = '#/vaultwarden/settings'; });
  await home.click('#vwAdmin'); await home.fill('#scCode', PW); await home.click('.dialog [data-ok]');
  const [adm] = await Promise.all([web.ctx.waitForEvent('page'), home.locator('.dialog a:has-text("Open the admin page")').click()]);
  const link = await adm.waitForURL('**/admin').then(() => true, () => false);
  await adm.goto(VAULT + '/admin/users/overview');
  ok('it opens from RaidPilot', link && await adm.locator(`text=${WHO}`).first().waitFor().then(() => true, () => false), adm.url());
  await web.shot(adm, '5-admin');
  await adm.close();
  const { url } = await a.api('POST', '/api/vaultwarden/admin', { confirm: PW });
  const first = await get(url), again = await get(url);
  ok('its link works once', first.status === 200 && again.status === 403, `${first.status}, then ${again.status}`);
  ok('and only from RaidPilot\'s own cookie on', (await get(VAULT + '/admin', { Cookie: first.headers['set-cookie'].map((c) => c.split(';')[0]).filter((c) => !c.startsWith('s71_')).join('; ') })).status === 403);

  console.log('\n# A backup, while it runs');
  const before = await a.api('GET', '/api/me');
  await a.api('POST', '/api/backups', { part: 'vaultwarden' });
  const job = await a.job(), v = await a.api('GET', '/api/vaultwarden');
  const same = (await a.api('GET', '/api/me')).apps.find((x) => x.id === 'vaultwarden').since === before.apps.find((x) => x.id === 'vaultwarden').since;
  ok('made', !job.error && v.kept === 1 && !!v.last.file, job.error || `${v.last.file}, ${v.keptSize} bytes in ${new Date(job.finished) - new Date(job.started)} ms`);
  ok('Vaultwarden wasn\'t stopped for it', same);
  const zip = path.join(a.bk, v.last.file), names = execFileSync('unzip', ['-Z1', zip]).toString().trim().split('\n');
  console.log('     ' + names.join(' '));
  ok('it has the database, the keys, the file and the settings, and nothing that is only passing', ['db.sqlite3', 'rsa_key.pem', 'raidpilot.json'].every((n) => names.includes('vaultwarden/' + n)) && names.some((n) => /attachments\/.+\/.+/.test(n)) && !names.some((n) => /-wal|-shm|db_2|icon_cache|\/tmp/.test(n)));
  ok('no copy of the database is left beside it', !fs.readdirSync(path.join(a.cfg, 'vaultwarden')).some((n) => n.startsWith('db_')));
  await home.reload(); await home.locator('#vwKeep').waitFor();
  await web.shot(home, '6-backed-up');

  // The phone renews its sign-in after the backup was made, so the backup knows an older one.
  const old = phone.renew;
  await sleep(1100);
  const renewed = await phone.renewIt();
  ok('the phone renewed its sign-in after the backup', renewed.status === 200, old === phone.renew ? 'and got the same key again' : 'and got a new key');
  await one.run(['create', 'item', login('Too late', 'nora', 'x')]);

  const count = passwords();
  if (BEFORE) {
    console.log('\n# Another version of Vaultwarden, on the same vault');
    await a.stop();
    const note = path.join(a.cfg, 'hub', 'vault-backup.json'), kept = JSON.parse(fs.readFileSync(note)); // the hub under test knows one version: the new one
    fs.writeFileSync(note, JSON.stringify({ ...kept, version: '0.0.1' }));
    a.apps = APPS;
    await a.start();
    await until('Vaultwarden', alive);
    const l = (await a.api('GET', '/api/vaultwarden')).last;
    ok('RaidPilot kept the vault as it was before that', !!l.before && l.before !== v.last.file && fs.existsSync(path.join(a.bk, l.before)), l.before);
    ok('the phone is still signed in after the update', (await phone.renewIt()).status === 200 && (await phone.sync()).ciphers?.length === 2);
    await one.run(['sync', '--force']);
    ok('so is the app, with the password and the file', (await one.json(['get', 'item', bread.id])).login.password === 'first-secret' && (await one.json(['get', 'item', bread.id])).attachments?.length === 1);
    ok('and an entry can be added', !!(await one.json(['create', 'item', login('After the update', 'nora', 'x')])).id);
  }

  console.log('\n# The server is lost. A new one, with nothing in it, gets the backup');
  await a.stop();
  const b = new Hub('second');
  hub = b;
  fs.copyFileSync(zip, path.join(b.bk, v.last.file));
  await b.start();
  ok('it is a clean one', !(await b.api('GET', '/api/me')).vaultwarden.enabled && !fs.existsSync(path.join(b.cfg, 'vaultwarden', 'db.sqlite3')));
  const t = Date.now();
  await b.api('POST', '/api/restore', { name: v.last.file });
  const back = await b.job();
  ok('restored', !back.error, back.error || back.result);
  const me = (await b.api('GET', '/api/me')).vaultwarden;
  ok('it is switched on again, at the same address', me.enabled && me.address === VAULT);
  await until('Vaultwarden', alive);
  console.log(`     answering ${Date.now() - t} ms after the restore began`);
  ok('new accounts are still off', !(await b.api('GET', '/api/vaultwarden')).signUps);

  const still = await phone.renewIt();
  ok('the phone is still signed in', still.status === 200, still.error || '');
  ok('and gets its entries', (await phone.sync()).ciphers?.length === 1);
  await one.run(['sync', '--force']);
  const got = await one.json(['get', 'item', bread.id]);
  ok('the app is still signed in, and has the password', got.login.password === 'first-secret');
  const out = path.join(T, 'back.txt');
  await one.run(['get', 'attachment', 'recipe.txt', '--itemid', bread.id, '--output', out]);
  ok('the attached file is whole', fs.readFileSync(out, 'utf8') === text);
  await pg.bringToFront(); await pg.reload();
  await pg.locator('input[type=password]').first().waitFor();
  ok('the web vault is locked, not signed out', await pg.locator('button:has-text("Unlock")').first().waitFor().then(() => true, () => false), pg.url());
  await web.shot(pg, '7-after');
  await pg.locator('input[type=password]').first().fill(MASTER); await pg.keyboard.press('Enter');
  ok('it opens with the master password', await pg.locator('text=Bakery').first().waitFor().then(() => true, () => false));
  await one.run(['create', 'item', login('After the move', 'nora', 'y')]);
  ok('a change shows by itself there again', await pg.locator('text=After the move').first().waitFor().then(() => true, () => false));
  ok('nobody signed in again', passwords() === count, `${count} sign-ins before, ${passwords()} now`);

  console.log('\n# The same vault in a container of its own, which moves into RaidPilot');
  await b.stop();
  const appdata = path.join(T, 'appdata'), theirs = path.join(appdata, 'vaultwarden'), tpl = path.join(T, 'templates');
  fs.cpSync(path.join(b.cfg, 'vaultwarden'), theirs, { recursive: true });
  fs.rmSync(path.join(theirs, 'raidpilot.json'));
  fs.mkdirSync(tpl);
  const vars = { DOMAIN: VAULT, SIGNUPS_ALLOWED: 'false', ADMIN_TOKEN: 'an-old-token', INVITATION_ORG_NAME: 'Our house' };
  fs.writeFileSync(path.join(tpl, 'my-vaultwarden.xml'), `<?xml version="1.0"?><Container version="2"><Name>vaultwarden</Name><Repository>vaultwarden/server:latest</Repository><Network>bridge</Network>
    <Config Name="Data" Target="/data" Default="" Mode="rw" Type="Path">/mnt/user/appdata/vaultwarden</Config>${Object.entries(vars).map(([k, x]) => `<Config Name="${k}" Target="${k}" Default="" Type="Variable">${x}</Config>`).join('')}</Container>`);
  const own = path.join(APPS, 'vaultwarden');
  const said = fs.openSync(path.join(T, 'old.log'), 'a'), box2 = spawn(path.join(own, 'vaultwarden'), [], { cwd: own, stdio: ['ignore', said, said], env: { ...vars, DATA_FOLDER: theirs, WEB_VAULT_FOLDER: path.join(own, 'web-vault'), ROCKET_ADDRESS: '127.0.0.1', ROCKET_PORT: '18091' } });
  alone = box2;
  behind = 18091;
  await until('the old container', () => fetch('http://127.0.0.1:18091/alive').then((r) => r.ok));
  await one.run(['create', 'item', login('In the old container', 'nora', 'z')]);
  ok('the phone uses it there', (await phone.renewIt()).status === 200 && (await phone.sync()).ciphers?.length === 3);
  const done = []; // what RaidPilot asks of Unraid
  const unraid = http.createServer((req, res) => {
    let q = ''; req.on('data', (d) => { q += d; });
    req.on('end', async () => {
      let data = { docker: { containers: [{ id: 'c:vw', names: ['/vaultwarden'], state: 'RUNNING', autoStart: true }] } };
      if (q.includes('stop(id')) { done.push('stop'); box2.kill(); await new Promise((r) => box2.once('exit', r)); data = { docker: { stop: { state: 'EXITED' } } }; } else if (q.includes('updateAutostart')) { done.push('autostart off'); data = { docker: { updateAutostartConfiguration: true } }; }
      res.setHeader('Content-Type', 'application/json'); res.end(JSON.stringify({ data }));
    });
  });
  await new Promise((r) => unraid.listen(0, '127.0.0.1', r));
  const c = new Hub('third', { HUB_IMPORT_DIR: appdata, UNRAID_TEMPLATES_DIR: tpl, UNRAID_URL: `http://127.0.0.1:${unraid.address().port}`, UNRAID_API_KEY: 'a-key' });
  hub = c;
  await c.start();
  await c.api('PUT', '/api/services/vaultwarden', { on: true });
  const found = await c.api('GET', '/api/vaultwarden/old');
  ok('RaidPilot finds it', found.items.length === 1 && !found.items[0].blocked, JSON.stringify(found.items.map((i) => [i.container, i.state, i.settings, i.blocked, i.warnings])));
  behind = PORT;
  await web.ctx.clearCookies({ domain: '127.0.0.1' });
  await home.goto(HOME + '/login');
  await home.locator('#others button:has-text("password")').click().catch(() => {});
  await home.fill('input[name=user]', 'admin'); await home.fill('input[type=password]', PW); await home.press('input[type=password]', 'Enter');
  await home.locator('nav >> text=Vaultwarden').first().click();
  await home.locator('[data-old]').click();
  await web.shot(home, '8-move-in');
  await home.locator('.dialog button:has-text("Move in")').click();
  await home.locator('#vwOld >> text=Moved in').first().waitFor();
  ok('moved in, with the old one stopped and not starting by itself', done.join(', ') === 'stop, autostart off' && !(await c.api('GET', '/api/vaultwarden/old')).job.error, done.join(', '));
  await until('Vaultwarden', alive);
  await web.shot(home, '9-moved-in');
  const now = await c.api('GET', '/api/vaultwarden');
  ok('its address and settings came along', now.address === VAULT && !now.signUps && now.extra.includes('INVITATION_ORG_NAME') && !now.extra.includes('ADMIN_TOKEN'), now.extra.trim());
  ok('the phone is still signed in', (await phone.renewIt()).status === 200 && (await phone.sync()).ciphers?.length === 3);
  await one.run(['sync', '--force']);
  ok('so is the app, with the last entry too', (await one.json(['get', 'item', 'In the old container'])).login.password === 'z');
  ok('the old copy is untouched', fs.existsSync(path.join(theirs, 'db.sqlite3')) && !fs.existsSync(path.join(theirs, 'raidpilot.json')));
  ok('and nobody signed in again', passwords() === count);
  unraid.close();
}

let hub, alone;
(async () => {
  try { await main(); } catch (e) { failed++; console.log('FAIL', e); for (const [i, p] of (web.ctx?.pages() || []).entries()) await web.shot(p, 'fail-' + i).catch(() => {}); }
  await web.ctx?.close().catch(() => {});
  await hub?.stop().catch(() => {});
  alone?.kill();
  if (failed && fs.existsSync(path.join(T, 'old.log'))) console.log('\n--- the old container said\n' + fs.readFileSync(path.join(T, 'old.log'), 'utf8').split('\n').slice(-25).join('\n'));
  if (failed && hub) console.log('\n--- the hub said\n' + hub.log().split('\n').slice(-40).join('\n'));
  console.log(failed ? `\n${failed} FAILED` : '\nALL OK');
  fs.rmSync(T, { recursive: true, force: true });
  process.exit(failed ? 1 : 0);
})();
