'use strict';
const http = require('http');
const fs = require('fs');
const path = require('path');
const crypto = require('crypto');
const { UnraidClient, endpoint } = require('./unraid');
const { MockClient } = require('./mock');
const { Live, stream, TOPICS } = require('./live');
const { ownId, isOwn, ownLast } = require('./own');
const { arrayOperation } = require('./array-operation');

const PORT = Number(process.env.PORT || 8484);
const DATA_DIR = process.env.DATA_DIR || path.join(__dirname, '..', 'data');
const MOCK = process.env.MOCK === '1';
const PUBLIC = path.join(__dirname, '..', 'public');
const CONFIG = path.join(DATA_DIR, 'config.json');

fs.mkdirSync(DATA_DIR, { recursive: true });

// ---------------- config ----------------
function loadConfig() {
  try { return JSON.parse(fs.readFileSync(CONFIG, 'utf8')); } catch (_) { return { servers: [] }; }
}
const config = loadConfig();
config.servers = config.servers || [];
function saveConfig() { fs.writeFileSync(CONFIG, JSON.stringify(config, null, 2), { mode: 0o600 }); }

if (MOCK && !config.servers.some((s) => s.url === 'demo')) {
  config.servers.unshift({ id: 'demo', name: 'Tower (demo)', url: 'demo', apiKey: 'demo' });
}
if (process.env.ADMIN_PASSWORD && !config.passwordHash) { config.passwordHash = hashPassword(process.env.ADMIN_PASSWORD); saveConfig(); }
// Optional first-run seed from environment variables.
const ENV = { url: process.env.UNRAID_URL, apiKey: process.env.UNRAID_API_KEY, actionKey: process.env.UNRAID_ACTION_API_KEY };
const isEnvServer = (s) => !!ENV.url && !!ENV.apiKey && s.url !== 'demo' && endpoint(s) === endpoint(ENV);
if (ENV.url && ENV.apiKey) {
  let s = config.servers.find(isEnvServer);
  if (!s) config.servers.push(s = { id: crypto.randomBytes(4).toString('hex'), name: process.env.UNRAID_NAME || 'Unraid', url: ENV.url, apiKey: ENV.apiKey, env: true });
  // Two keys there: they replace the one saved here, so an old key with every right doesn't stay in
  // use. A key that came from the settings follows them; one typed into Dashboard is left alone.
  if (ENV.actionKey) { delete s.actionKey; s.env = true; }
  if (s.env || s.apiKey === ENV.apiKey) { s.env = true; s.apiKey = ENV.apiKey; }
  saveConfig();
}
// The server with its keys. The settings' key for changes isn't written to the disk.
const withKeys = (s) => (ENV.actionKey && s.env && isEnvServer(s) ? { ...s, actionKey: ENV.actionKey } : s);

function hashPassword(pw) {
  const salt = crypto.randomBytes(16);
  return `scrypt:${salt.toString('hex')}:${crypto.scryptSync(pw, salt, 64).toString('hex')}`;
}
function verifyPassword(pw, stored) {
  if (!stored) return false;
  const [, salt, hash] = stored.split(':');
  return crypto.timingSafeEqual(crypto.scryptSync(String(pw), Buffer.from(salt, 'hex'), 64), Buffer.from(hash, 'hex'));
}

// ---------------- sessions ----------------
const SESSION_MS = 30 * 24 * 3600 * 1000;
const SESSIONS_FILE = path.join(DATA_DIR, 'sessions.json');
let sessions = new Map();
try { sessions = new Map(Object.entries(JSON.parse(fs.readFileSync(SESSIONS_FILE, 'utf8')))); } catch (_) {}
function saveSessions() {
  for (const [t, exp] of sessions) if (exp < Date.now()) sessions.delete(t);
  fs.writeFileSync(SESSIONS_FILE, JSON.stringify(Object.fromEntries(sessions)), { mode: 0o600 });
}
function newSession() {
  const t = crypto.randomBytes(32).toString('hex');
  sessions.set(t, Date.now() + SESSION_MS);
  saveSessions();
  return t;
}
function sessionToken(req) { return (/(?:^|;\s*)rp_session=([a-f0-9]{64})/.exec(req.headers.cookie || '') || [])[1]; }
// Running inside RaidPilot: the hub has already signed the user in and passes a per-boot secret.
const HUB_SECRET = process.env.S71_HUB_SECRET || '';
function fromHub(req) {
  const h = req.headers['x-s71-hub'];
  return !!HUB_SECRET && typeof h === 'string' && h.length === HUB_SECRET.length && crypto.timingSafeEqual(Buffer.from(h), Buffer.from(HUB_SECRET));
}
function authed(req) {
  if (fromHub(req)) return true;
  if (MOCK && !config.passwordHash) return true;
  const t = sessionToken(req);
  const exp = t && sessions.get(t);
  return !!exp && exp > Date.now();
}
const loginAttempts = new Map();
// A password that's asked for, with a pause after five wrong ones.
function checkPassword(req, pw) {
  const ip = req.socket.remoteAddress;
  const a = loginAttempts.get(ip) || { n: 0, t: 0 };
  if (a.n >= 5 && Date.now() - a.t < 60000) throw httpErr(429, 'Too many attempts, wait a minute');
  if (!verifyPassword(pw || '', config.passwordHash)) { loginAttempts.set(ip, { n: a.n + 1, t: Date.now() }); throw httpErr(401, 'Wrong password'); }
  loginAttempts.delete(ip);
}
// Changes that could lock you out, run code as root or take the server down need more than being
// signed in: in RaidPilot its code, which the hub checks (its Server page has the same rule), and on
// its own Dashboard's password.
function needsCode(req, b) {
  if (fromHub(req)) {
    if (req.headers['x-s71-confirmed'] !== '1') throw httpErr(403, 'This needs your code');
  } else if (config.passwordHash) {
    try { checkPassword(req, b.code); } catch (e) { throw httpErr(e.status === 401 ? 403 : e.status, e.message); }
  }
}

// ---------------- clients ----------------
const clients = new Map();
function server(id) {
  const s = config.servers.find((x) => x.id === id);
  if (!s) throw httpErr(404, 'Unknown server');
  return s;
}
function client(id) {
  if (!clients.has(id)) { const s = withKeys(server(id)); clients.set(id, s.url === 'demo' ? new MockClient(s) : new UnraidClient(s)); }
  return clients.get(id);
}
// Its address or a key changed: start over, live updates included.
function forget(id) { clients.get(id)?.live?.stop(); clients.delete(id); }
const gql = (sid, op, vars, opts) => client(sid).request(op, vars, opts);
function httpErr(status, msg) { return Object.assign(new Error(msg), { status }); }
const cname = (c) => (c.names?.[0] || c.id).replace(/^\//, '');

// ---------------- jobs (container updates run in the background) ----------------
const OWN = (() => { try { return ownId(fs.readFileSync('/proc/self/mountinfo', 'utf8')); } catch (_) { return ''; } })();
const jobs = new Map();
function newJob(serverId, title, items) {
  const job = { id: crypto.randomBytes(6).toString('hex'), serverId, title, output: '', items: items.map((name) => ({ name, status: 'queued' })), done: false, ok: null, started: Date.now(), finished: null };
  jobs.set(job.id, job);
  if (jobs.size > 100) jobs.delete(jobs.keys().next().value);
  return job;
}
const log = (job, line) => { job.output += `[${new Date().toLocaleTimeString('en-GB')}] ${line}\n`; };

// Update one container by name. updateContainer runs Unraid's update_container
// script, which always re-pulls the image and re-creates the container from its
// template, so the same call is both "update" and "force update".
// A reverse proxy (Cloudflare: ~100 s) may cut the request before the pull ends;
// in that case we keep polling until the container has been re-created.
async function updateOne(sid, job, item) {
  item.status = 'running';
  const list = (await gql(sid, 'Containers')).docker.containers;
  const c = list.find((x) => cname(x) === item.name);
  if (!c) { item.status = 'failed'; log(job, `${item.name}: not found`); return false; }
  if (!c.templatePath) log(job, `${item.name}: no Unraid template found; the API may refuse to re-create it`);
  if (isOwn(c, OWN)) log(job, `${item.name}: this is the container Dashboard runs in. It goes away for a minute and comes back updated.`);
  const before = c.created;
  const t0 = Date.now();
  log(job, `${item.name}: pulling ${c.image} and re-creating...`);
  try {
    const r = await gql(sid, 'DockerUpdate', { id: c.id }, { timeout: 20 * 60e3 });
    const u = r.docker.updateContainer;
    item.status = 'done';
    log(job, `${item.name}: re-created, now ${String(u.state).toLowerCase()} (${u.status}) in ${Math.round((Date.now() - t0) / 1000)}s`);
    return true;
  } catch (e) {
    // Only a dropped connection or gateway timeout means "maybe still running"; GraphQL errors are real failures.
    const dropped = e.status === 504 || (e.upstream >= 500);
    if (!dropped) {
      item.status = 'failed'; log(job, `${item.name}: FAILED - ${e.message}`); return false;
    }
    log(job, `${item.name}: request dropped (${e.message}); waiting for Unraid to finish...`);
  }
  while (Date.now() - t0 < 20 * 60e3) {
    await new Promise((r) => setTimeout(r, 5000));
    let now;
    try { now = (await gql(sid, 'Containers')).docker.containers.find((x) => cname(x) === item.name); } catch (_) { continue; }
    if (now && (now.created > before || now.id !== c.id)) {
      item.status = 'done';
      log(job, `${item.name}: re-created, now ${String(now.state).toLowerCase()} (${now.status})`);
      return true;
    }
  }
  item.status = 'failed';
  log(job, `${item.name}: no re-created container after 20 minutes; check the Docker page`);
  return false;
}

function startUpdateJob(sid, names, force) {
  const job = newJob(sid, `${force ? 'Force update' : 'Update'} ${names.length === 1 ? names[0] : names.length + ' containers'}`, names);
  (async () => {
    let ok = true;
    if (force) log(job, 'Force mode: re-pulling images even if Unraid reports them up to date.');
    for (const item of job.items) ok = (await updateOne(sid, job, item).catch((e) => { item.status = 'failed'; log(job, `${item.name}: ${e.message}`); return false; })) && ok;
    try { await gql(sid, 'RefreshDigests', {}, { timeout: 120e3 }); log(job, 'Refreshed update status.'); } catch (_) {}
    job.ok = ok;
    log(job, ok ? 'All done.' : 'Finished with errors.');
  })().finally(() => { job.done = true; job.finished = Date.now(); });
  return { jobId: job.id };
}

// ---------------- http plumbing ----------------
function send(res, status, body, headers = {}) {
  res.writeHead(status, { 'Content-Type': 'application/json', 'Cache-Control': 'no-store', ...headers });
  res.end(JSON.stringify(body));
}
function readBody(req) {
  return new Promise((resolve, reject) => {
    let d = '';
    req.on('data', (c) => { d += c; if (d.length > 1e6) { reject(httpErr(413, 'Body too large')); req.destroy(); } });
    req.on('end', () => { try { resolve(d ? JSON.parse(d) : {}); } catch (_) { reject(httpErr(400, 'Bad JSON')); } });
  });
}
const MIME = { '.html': 'text/html; charset=utf-8', '.js': 'text/javascript; charset=utf-8', '.css': 'text/css', '.svg': 'image/svg+xml', '.png': 'image/png', '.webmanifest': 'application/manifest+json' };
// Content-addressed script/style paths prevent old WebView or edge-cache assets
// from surviving a container update. Never cache the entry HTML or mutable aliases.
const staticNames = ['app.js', 'arraypilot.js', 'style.css'];
const staticVersions = Object.fromEntries(staticNames.map(n => {
  const digest = crypto.createHash('sha256').update(fs.readFileSync(path.join(PUBLIC, n))).digest('hex').slice(0, 16);
  return [n, n.replace(/(\.[^.]+)$/, '.' + digest + '$1')];
}));
const staticAliases = Object.fromEntries(Object.entries(staticVersions).map(([a,b]) => [b,a]));
function readyHTML(data) {
  let html = data.toString('utf8');
  for (const [name, version] of Object.entries(staticVersions)) html = html.replaceAll('"' + name + '"', '"' + version + '"');
  return html;
}
function serveStatic(req, res, pathname) {
  const relative = pathname === '/' ? 'index.html' : pathname.replace(/^\//,'');
  const hashed = Object.hasOwn(staticAliases, relative);
  const file = path.resolve(PUBLIC, hashed ? staticAliases[relative] : relative);
  if (!file.startsWith(PUBLIC + path.sep)) return send(res, 403, { error: 'Forbidden' });
  const sec = { 'X-Content-Type-Options': 'nosniff', 'Referrer-Policy': 'no-referrer', 'X-Frame-Options': 'DENY' };
  const html = (data) => {
    res.writeHead(200, { 'Content-Type': MIME['.html'], 'Cache-Control': 'no-store', ...sec }); res.end(readyHTML(data));
  };
  fs.readFile(file, (err, data) => {
    if (err) {
      if (/\.(js|css)$/i.test(relative)) return send(res, 404, { error: 'Not found' });
      return fs.readFile(path.join(PUBLIC, 'index.html'), (e2, d2) => { if (e2) return send(res, 404, { error: 'Not found' }); html(d2); });
    }
    if (path.extname(file) === '.html') return html(data);
    res.writeHead(200, { 'Content-Type': MIME[path.extname(file)] || 'application/octet-stream',
      'Cache-Control': hashed ? 'private, max-age=31536000, immutable' : 'no-store', ...sec });
    res.end(data);
  });
}
// What the page may know of a server: never a key, nor a piece of one. fixed: both keys come from the container settings.
const publicServer = (s) => ({ id: s.id, name: s.name, url: s.url, demo: s.url === 'demo', local: isEnvServer(s), hasKey: !!s.apiKey, hasActionKey: !!withKeys(s).actionKey, fixed: !!withKeys(s).actionKey && !s.actionKey });
// A saved key only goes to the address it was given for: another one needs it typed again.
function sameAddress(s, url) {
  if (url && url !== s.url && (s.url === 'demo' || endpoint({ url }) !== endpoint(s))) throw httpErr(400, 'The address is different, so enter the API key again');
}
function withCookie(res, body) {
  const secure = process.env.COOKIE_SECURE === '1' ? '; Secure' : '';
  res.setHeader('Set-Cookie', `rp_session=${newSession()}; Path=/; HttpOnly; SameSite=Strict; Max-Age=${SESSION_MS / 1000}${secure}`);
  return body;
}

const routes = [];
function route(method, pattern, handler) {
  const keys = [];
  const re = new RegExp('^' + pattern.replace(/:(\w+)/g, (_, k) => { keys.push(k); return '([^/]+)'; }) + '$');
  routes.push({ method, re, keys, handler });
}

// ---------------- auth ----------------
route('GET', '/api/session', (req) => (fromHub(req) ? { authed: true, setup: false, mock: MOCK, hub: true, code: req.headers['x-s71-code-kind'] || 'password' } : { authed: authed(req), setup: !config.passwordHash && !MOCK, mock: MOCK }));
route('POST', '/api/setup', (req, res, p, b) => {
  if (config.passwordHash) throw httpErr(409, 'Already set up');
  if (!b.password || b.password.length < 8) throw httpErr(400, 'Use at least 8 characters');
  config.passwordHash = hashPassword(b.password);
  saveConfig();
  return withCookie(res, { ok: true });
});
route('POST', '/api/login', (req, res, p, b) => {
  checkPassword(req, b.password);
  return withCookie(res, { ok: true });
});
route('POST', '/api/logout', (req, res) => {
  const t = sessionToken(req);
  if (t) { sessions.delete(t); saveSessions(); }
  res.setHeader('Set-Cookie', 'rp_session=; Path=/; Max-Age=0');
  return { ok: true };
});
route('POST', '/api/password', (req, res, p, b) => {
  if (config.passwordHash && !verifyPassword(b.current || '', config.passwordHash)) throw httpErr(401, 'Current password is wrong');
  if (!b.password || b.password.length < 8) throw httpErr(400, 'Use at least 8 characters');
  config.passwordHash = hashPassword(b.password);
  sessions.clear();
  saveConfig();
  return withCookie(res, { ok: true });
});

// ---------------- servers ----------------
route('GET', '/api/servers', () => config.servers.map(publicServer));
route('POST', '/api/servers', (req, res, p, b) => {
  if (!b.name || !b.url) throw httpErr(400, 'Name and URL are required');
  const existing = b.id && config.servers.find((s) => s.id === b.id);
  if (!existing && !b.apiKey) throw httpErr(400, 'API key is required');
  const s = existing || { id: crypto.randomBytes(4).toString('hex') };
  const url = String(b.url).trim();
  if (existing && !b.apiKey) sameAddress(s, url);
  s.name = String(b.name).slice(0, 60);
  if (b.apiKey) { s.apiKey = String(b.apiKey).trim(); delete s.actionKey; delete s.env; } // a new first key drops the second: it may be for another address
  s.url = url;
  if (b.actionKey) s.actionKey = String(b.actionKey).trim();
  else if (b.oneKey) delete s.actionKey;
  if (!existing) config.servers.push(s);
  forget(s.id);
  saveConfig();
  return publicServer(s);
});
route('DELETE', '/api/servers/:sid', (req, res, p) => {
  config.servers = config.servers.filter((s) => s.id !== p.sid);
  forget(p.sid);
  saveConfig();
  return { ok: true };
});
route('POST', '/api/servers/test', async (req, res, p, b) => {
  if (b.id && !b.apiKey) sameAddress(server(b.id), String(b.url || '').trim());
  const s = b.id && !b.apiKey ? server(b.id) : { url: String(b.url || '').trim(), apiKey: b.apiKey };
  const c = s.url === 'demo' ? new MockClient(s) : new UnraidClient(s);
  const d = await c.request('Ping', {}, { timeout: 15000 });
  return { ok: true, hostname: d.info.os.hostname, unraid: d.info.versions.core.unraid, api: d.info.versions.core.api };
});

// ---------------- live updates ----------------
// ?t=metrics&t=log&path=/var/log/syslog: events for the page, see src/live.js.
route('GET', '/api/s/:sid/live', (req, res, p, b, url) => {
  const c = client(p.sid), topics = [...new Set(url.searchParams.getAll('t'))];
  if (!topics.length || topics.some((t) => !Object.hasOwn(TOPICS, t))) throw httpErr(400, 'Unknown topic');
  if (!(c instanceof UnraidClient)) throw httpErr(501, 'The demo has no live updates');
  stream(req, res, c.live ||= new Live(c), topics, url.searchParams.get('path') || '/var/log/syslog');
});

// ---------------- dashboard ----------------
// ?live=1: the page gets the metrics as they come, so leave them out
route('GET', '/api/s/:sid/overview', async (req, res, p, b, url) => {
  const ops = ['Info', 'Metrics', 'Temps', 'ArraySummary', 'Counts', 'VmCounts', 'NotifyCounts', 'Ups'].filter((op) => op !== 'Metrics' || !url.searchParams.has('live'));
  const results = await Promise.allSettled(ops.map((op) => gql(p.sid, op, {}, { partial: true, timeout: 20000 })));
  const out = { errors: {} };
  results.forEach((r, i) => {
    if (r.status === 'fulfilled') {
      const { _errors, ...data } = r.value || {};
      if (_errors) out.errors[ops[i]] = _errors;
      out[ops[i]] = data;
    } else out.errors[ops[i]] = r.reason.message;
  });
  // Every section failing means the server itself is unreachable or the key is bad.
  if (results.every((r) => r.status === 'rejected')) throw results[0].reason;
  return out;
});

// ---------------- activity ----------------
// From the Unraid API: parity check, mover, network and per-disk request rates. The per-process
// view comes from RaidPilot (it reads the process table of the server it runs on).
const diskPrev = new Map(); // sid -> { at, disks: { name: [reads, writes] } }
route('GET', '/api/s/:sid/activity', async (req, res, p) => {
  const [a, v, sync] = await Promise.allSettled([gql(p.sid, 'Activity', {}, { partial: true }), gql(p.sid, 'ActivityVars', {}, { partial: true, timeout: 4000 }), gql(p.sid, 'ActivitySync', {}, { partial: true, timeout: 4000 })]);
  if (a.status === 'rejected') throw a.reason;
  const arr = a.value.array || {}, now = Date.now();
  const prev = diskPrev.get(p.sid), cur = {};
  const disks = [...(arr.parities || []), ...(arr.disks || []), ...(arr.caches || [])].map((d) => {
    const r = Number(d.numReads || 0), w = Number(d.numWrites || 0);
    cur[d.name] = [r, w];
    const was = prev?.disks[d.name], secs = prev ? (now - prev.at) / 1000 : 0;
    const ok = was && secs > 0 && r >= was[0] && w >= was[1];
    return { name: d.name, device: d.device, status: d.status, spinning: d.isSpinning, readOps: ok ? (r - was[0]) / secs : null, writeOps: ok ? (w - was[1]) / secs : null };
  });
  const vars = v.status === 'fulfilled' ? v.value.vars || {} : {};
  const driver = sync.status === 'fulfilled' ? sync.value.vars || {} : {};
  const operation = arrayOperation({ ...vars, ...driver }, arr.parityCheckStatus, prev?.operation, now, [...(arr.disks || []), ...(arr.parities || [])]);
  diskPrev.set(p.sid, { at: now, disks: cur, operation: operation?.sample });
  return {
    parity: arr.parityCheckStatus || null,
    arrayOperation: operation?.view || null,
    mover: vars.shareMoverActive ?? null,
    resync: vars.mdResyncAction || null,
    progress: vars.fsProgress || null,
    metrics: a.value.metrics || null,
    disks,
  };
});

// ---------------- docker ----------------
route('GET', '/api/s/:sid/docker', async (req, res, p) => (await gql(p.sid, 'Containers')).docker.containers);
route('GET', '/api/s/:sid/docker/stats', async (req, res, p) => {
  const events = await client(p.sid).subscribeFor('Stats', 3500);
  const out = {};
  for (const e of events) out[e.dockerContainerStats.id] = e.dockerContainerStats;
  return out;
});
route('POST', '/api/s/:sid/docker/check-updates', async (req, res, p) => {
  await gql(p.sid, 'RefreshDigests', {}, { timeout: 180e3 });
  return (await gql(p.sid, 'Containers')).docker.containers;
});
// body: { names: [..] } or { all: true }, plus force: true to re-pull regardless of update status
route('POST', '/api/s/:sid/docker/update', async (req, res, p, b) => {
  const list = ownLast((await gql(p.sid, 'Containers')).docker.containers, OWN);
  let names;
  if (Array.isArray(b.names) && b.names.length) names = list.map(cname).filter((n) => b.names.map(String).includes(n));
  else if (b.all) names = list.filter((c) => (b.force ? true : c.isUpdateAvailable === true) && !c.isOrphaned).map(cname);
  else throw httpErr(400, 'Pick containers to update');
  if (!names.length) throw httpErr(400, b.force ? 'No containers found' : 'No updates available. Use force update to re-pull anyway.');
  return startUpdateJob(p.sid, names, !!b.force);
});
const DOCKER_OPS = { start: 'DockerStart', stop: 'DockerStop', restart: 'DockerRestart', pause: 'DockerPause', unpause: 'DockerUnpause' };
route('POST', '/api/s/:sid/docker/:id/action/:action', async (req, res, p) => {
  const op = DOCKER_OPS[p.action];
  if (!op) throw httpErr(400, 'Unknown action');
  const r = await gql(p.sid, op, { id: p.id }, { timeout: 120e3 });
  return r.docker[p.action];
});
route('GET', '/api/s/:sid/docker/:id/logs', async (req, res, p, b, url) => {
  const tail = Math.min(Math.max(parseInt(url.searchParams.get('tail'), 10) || 300, 10), 5000);
  return (await gql(p.sid, 'ContainerLogs', { id: p.id, tail }, { timeout: 60e3 })).docker.logs.lines;
});
route('POST', '/api/s/:sid/docker/:id/autostart', async (req, res, p, b) => {
  // The API replaces the whole autostart list, so send every container's entry.
  const list = (await gql(p.sid, 'Containers')).docker.containers.slice().sort((a, c) => (a.autoStartOrder ?? 999) - (c.autoStartOrder ?? 999));
  if (!list.some((c) => c.id === p.id)) throw httpErr(404, 'Unknown container');
  const entries = list.map((c) => ({ id: c.id, autoStart: c.id === p.id ? !!b.enable : !!c.autoStart, wait: c.autoStartWait || 0 }));
  await gql(p.sid, 'DockerAutostart', { entries });
  return { ok: true };
});
route('POST', '/api/s/:sid/docker/:id/remove', async (req, res, p, b) => {
  await gql(p.sid, 'DockerRemove', { id: p.id, withImage: !!b.withImage }, { timeout: 120e3 });
  return { ok: true };
});

// ---------------- VMs ----------------
route('GET', '/api/s/:sid/vms', async (req, res, p) => (await gql(p.sid, 'Vms')).vms?.domains || []);
const VM_OPS = { start: 'VmStart', stop: 'VmStop', pause: 'VmPause', resume: 'VmResume', 'force-stop': 'VmForceStop', reboot: 'VmReboot', reset: 'VmReset' };
route('POST', '/api/s/:sid/vms/:id/:action', async (req, res, p) => {
  const op = VM_OPS[p.action];
  if (!op) throw httpErr(400, 'Unknown action');
  await gql(p.sid, op, { id: p.id }, { timeout: 120e3 });
  return { ok: true };
});

// ---------------- array / disks / parity ----------------
route('GET', '/api/s/:sid/array', async (req, res, p) => (await gql(p.sid, 'ArrayDetail', {}, { partial: true })).array);
route('GET', '/api/s/:sid/disks', async (req, res, p) => (await gql(p.sid, 'Disks', {}, { timeout: 60e3 })).disks);
route('GET', '/api/s/:sid/parity-history', async (req, res, p) => (await gql(p.sid, 'ParityHistory')).parityHistory);
route('POST', '/api/s/:sid/array/start', async (req, res, p, b) => {
  if (fromHub(req)) needsCode(req, b);
  return (await gql(p.sid, 'ArrayStart', { pw: b.password || null }, { timeout: 300e3 })).array.setState;
});
route('POST', '/api/s/:sid/array/stop', async (req, res, p, b) => {
  if (fromHub(req)) needsCode(req, b);
  return (await gql(p.sid, 'ArrayStop', {}, { timeout: 300e3 })).array.setState;
});
const PARITY_OPS = { start: 'ParityStart', pause: 'ParityPause', resume: 'ParityResume', cancel: 'ParityCancel' };
route('POST', '/api/s/:sid/parity/:action', async (req, res, p, b) => {
  const op = PARITY_OPS[p.action];
  if (!op) throw httpErr(400, 'Unknown action');
  await gql(p.sid, op, p.action === 'start' ? { correct: !!b.correct } : {});
  return { ok: true };
});

// ---------------- shares ----------------
route('GET', '/api/s/:sid/shares', async (req, res, p) => (await gql(p.sid, 'Shares')).shares);

// ---------------- notifications ----------------
route('GET', '/api/s/:sid/notifications', async (req, res, p, b, url) => {
  const type = url.searchParams.get('type') === 'ARCHIVE' ? 'ARCHIVE' : 'UNREAD';
  return (await gql(p.sid, 'Notifications', { type })).notifications;
});
route('POST', '/api/s/:sid/notifications/archive', async (req, res, p, b) => {
  if (b.all) await gql(p.sid, 'NotifyArchiveAll');
  else await gql(p.sid, 'NotifyArchive', { id: String(b.id) });
  return { ok: true };
});
route('POST', '/api/s/:sid/notifications/delete', async (req, res, p, b) => {
  if (b.allArchived) await gql(p.sid, 'NotifyDeleteArchived');
  else await gql(p.sid, 'NotifyDelete', { id: String(b.id), type: b.type === 'ARCHIVE' ? 'ARCHIVE' : 'UNREAD' });
  return { ok: true };
});
route('POST', '/api/s/:sid/notifications/test', async (req, res, p) => {
  await gql(p.sid, 'NotifyCreate', { input: { title: 'Dashboard', subject: 'Test notification', description: 'Sent from Dashboard to check notifications work.', importance: 'INFO' } });
  return { ok: true };
});

// ---------------- system ----------------
route('GET', '/api/s/:sid/plugins', async (req, res, p) => {
  const [list, has] = await Promise.all([gql(p.sid, 'Plugins', {}, { partial: true }), client(p.sid).features().catch(() => ({}))]);
  return { ...list, canInstall: !!has.plugins };
});
// The lines of next that weren't in prev. Unraid keeps the last 500, so the first ones may be gone.
function newLines(prev, next) {
  for (let from = 0; from < prev.length; from++) {
    const kept = prev.length - from;
    if (kept <= next.length && prev.slice(from).every((l, i) => l === next[i])) return next.slice(kept);
  }
  return next;
}
async function installPlugin(sid, job, url) {
  const [item] = job.items;
  item.status = 'running';
  log(job, `Installing ${url}`);
  let op = (await gql(sid, 'PluginInstall', { url }, { timeout: 60e3 })).unraidPlugins.installPlugin;
  const id = op.id;
  let seen = [], heard = Date.now();
  // Unraid itself stops an install after 5 minutes.
  for (const t0 = Date.now(); ;) {
    newLines(seen, op.output || []).forEach((l) => log(job, l));
    seen = op.output || [];
    if (op.status === 'SUCCEEDED') { item.status = 'done'; return true; }
    if (op.status === 'FAILED') return false;
    await new Promise((r) => setTimeout(r, 1000));
    try {
      op = (await gql(sid, 'PluginProgress', { id })).pluginInstallOperation;
      heard = Date.now();
    } catch (e) {
      if (Date.now() - heard > 60e3 || e.status !== 504) throw e;
      op = { status: 'RUNNING', output: seen };
    }
    // the API starts again when the plugin is its own, and then forgets this install
    if (!op) throw new Error('Unraid lost track of it, which is what happens when the plugin is the Unraid API itself. Look in the list of plugins.');
    if (Date.now() - t0 > 10 * 60e3) throw new Error('No end after 10 minutes. Look in the list of plugins.');
  }
}
route('POST', '/api/s/:sid/plugins/install', async (req, res, p, b) => {
  needsCode(req, b);
  let u;
  try { u = new URL(String(b.url || '').trim()); } catch (_) { throw httpErr(400, 'Paste the address of a .plg file'); }
  // It runs as root, so nobody on the way may be able to swap it.
  if (u.protocol !== 'https:' || !/\.plg$/i.test(u.pathname)) throw httpErr(400, 'The address must start with https:// and end in .plg');
  if ([...jobs.values()].some((j) => j.plugin && j.serverId === p.sid && !j.done)) throw httpErr(409, 'Another plugin is being installed');
  if (!(await client(p.sid).features()).plugins) throw httpErr(501, "This Unraid's API can't install plugins");
  const name = u.pathname.split('/').pop().replace(/\.plg$/i, '');
  const job = Object.assign(newJob(p.sid, `Install ${name}`, [name]), { plugin: true });
  installPlugin(p.sid, job, u.href).catch((e) => { log(job, e.message); return false; }).then((ok) => {
    if (!ok) job.items[0].status = 'failed';
    log(job, ok ? 'Installed.' : 'Not installed.');
    Object.assign(job, { ok, done: true, finished: Date.now() });
  });
  return { jobId: job.id };
});

// ---------------- Unraid's settings ----------------
const UPS = {
  service: ['ENABLE', 'DISABLE'],
  upsCable: ['USB', 'SIMPLE', 'SMART', 'ETHER', 'CUSTOM'],
  upsType: ['USB', 'APCSMART', 'NET', 'SNMP', 'DUMB', 'PCNET', 'MODBUS'],
  killUps: ['YES', 'NO'],
};
const UPS_NUMBERS = { batteryLevel: 100, minutes: 1440, timeout: 86400, overrideUpsCapacity: 100000 };
route('GET', '/api/s/:sid/settings', async (req, res, p) => {
  const has = await client(p.sid).features();
  const out = { errors: {} };
  await Promise.all([
    ['ssh', 'Ssh', (d) => ({ enabled: !!d.vars.useSsh, port: d.vars.portssh || 22 })],
    ['ups', 'UpsConfig', (d) => d.upsConfiguration],
    ['keys', 'ApiKeys', (d) => d.apiKeys],
  ].filter(([k]) => has[k]).map(async ([k, op, pick]) => {
    try { out[k] = pick(await gql(p.sid, op)); } catch (e) { out.errors[k] = e.message; }
  }));
  return out;
});
route('POST', '/api/s/:sid/settings/ssh', async (req, res, p, b) => {
  needsCode(req, b);
  const want = { enabled: b.enabled === true, port: Number(b.port) };
  if (!Number.isInteger(want.port) || want.port < 1 || want.port > 65535) throw httpErr(400, 'The port is a number from 1 to 65535');
  const { vars } = await gql(p.sid, 'Ssh');
  // two programs on one port: Unraid's own pages could be the one that doesn't come back
  if (want.enabled && [vars.port, vars.portssl, vars.useTelnet && vars.porttelnet].includes(want.port)) throw httpErr(400, `Unraid already uses port ${want.port}`);
  const now = (await gql(p.sid, 'SshSet', want, { timeout: 60e3 })).updateSshSettings;
  // The API says nothing when it fails, so look at what it's set to afterwards.
  if (!!now.useSsh !== want.enabled || (want.enabled && now.portssh !== want.port)) throw httpErr(502, `Unraid hasn't taken it over: SSH is ${now.useSsh ? `on, on port ${now.portssh}` : 'off'}. Look again in a minute.`);
  return { ok: true };
});
route('POST', '/api/s/:sid/settings/ups', async (req, res, p, b) => {
  needsCode(req, b);
  const config = {};
  for (const [k, allowed] of Object.entries(UPS)) {
    if (b[k] === undefined) continue;
    if (!allowed.includes(b[k])) throw httpErr(400, `Not a choice for ${k}: ${b[k]}`);
    config[k] = b[k];
  }
  for (const [k, max] of Object.entries(UPS_NUMBERS)) {
    if (b[k] === undefined || b[k] === '') continue;
    const n = Number(b[k]);
    if (!Number.isInteger(n) || n < 0 || n > max) throw httpErr(400, `${k} is a whole number from 0 to ${max}`);
    config[k] = n;
  }
  for (const k of ['device', 'customUpsCable']) {
    if (b[k] === undefined) continue;
    // these go into a settings file, line by line
    if (typeof b[k] !== 'string' || !/^[\w.:@/ -]{0,100}$/.test(b[k])) throw httpErr(400, `${k} has a character that can't be used there`);
    config[k] = b[k];
  }
  if (!Object.keys(config).length) throw httpErr(400, 'Nothing to change');
  await gql(p.sid, 'UpsSet', { config }, { timeout: 90e3 });
  return { ok: true };
});

// ---------------- container folders ----------------
async function folders(sid) {
  const v = (await gql(sid, 'Folders')).docker.organizer.views.find((x) => x.id === 'default');
  return v && { root: v.rootId, entries: v.flatEntries.filter((e) => e.id !== v.rootId) };
}
route('GET', '/api/s/:sid/folders', async (req, res, p) => ((await client(p.sid).features()).folders ? folders(p.sid) : { entries: null }));
route('POST', '/api/s/:sid/folders/:what', async (req, res, p, b) => {
  const id = String(b.id || ''), name = String(b.name || '').trim();
  if ((p.what === 'create' || p.what === 'rename') && (!name || name.length > 60 || name.startsWith('/'))) throw httpErr(400, 'Give the folder a name of 1 to 60 characters, not starting with /');
  if (p.what === 'create') await gql(p.sid, 'FolderCreate', { name, items: (Array.isArray(b.items) ? b.items : []).map(String) });
  else if (p.what === 'rename') await gql(p.sid, 'FolderRename', { id, name });
  else if (p.what === 'remove') {
    // "remove" on the API takes anything in the list: this is only for folders
    if (!(await folders(p.sid)).entries.some((e) => e.id === id && e.type === 'folder')) throw httpErr(404, 'Unknown folder');
    await gql(p.sid, 'FolderRemove', { id });
  } else if (p.what === 'move') await gql(p.sid, 'FolderMove', { id, to: String(b.to || ''), position: Math.max(0, Math.floor(Number(b.position) || 0)) });
  else throw httpErr(400, 'Unknown action');
  return folders(p.sid);
});
route('GET', '/api/s/:sid/logs', async (req, res, p) => (await gql(p.sid, 'LogFiles')).logFiles);
route('GET', '/api/s/:sid/log', async (req, res, p, b, url) => {
  const lines = Math.min(Math.max(parseInt(url.searchParams.get('lines'), 10) || 300, 10), 5000);
  return (await gql(p.sid, 'LogFile', { path: String(url.searchParams.get('path') || '/var/log/syslog'), lines }, { timeout: 60e3 })).logFile;
});
route('GET', '/api/s/:sid/server', async (req, res, p) => gql(p.sid, 'Server', {}, { partial: true }));

// ---------------- jobs ----------------
route('GET', '/api/jobs', () => [...jobs.values()].reverse().map(({ output, ...j }) => j));
route('GET', '/api/jobs/:id', (req, res, p, b, url) => {
  const j = jobs.get(p.id);
  if (!j) throw httpErr(404, 'Unknown job');
  const from = Number(url.searchParams.get('from') || 0);
  return { ...j, output: j.output.slice(from), length: j.output.length };
});

// ---------------- server ----------------
const srv = http.createServer(async (req, res) => {
  const url = new URL(req.url, 'http://x');
  if (!url.pathname.startsWith('/api/')) return serveStatic(req, res, url.pathname);
  const open = ['/api/session', '/api/login', '/api/setup'].includes(url.pathname);
  if (!open && !authed(req)) return send(res, 401, { error: 'Not logged in' });
  // CSRF guard: state-changing calls must carry our custom header (browsers block it cross-site).
  if (req.method !== 'GET' && req.headers['x-requested-with'] !== 'raidpilot') return send(res, 403, { error: 'Missing request header' });
  for (const r of routes) {
    if (r.method !== req.method) continue;
    const m = r.re.exec(url.pathname);
    if (!m) continue;
    const params = {};
    try { r.keys.forEach((k, i) => { params[k] = decodeURIComponent(m[i + 1]); }); } catch (_) { return send(res, 400, { error: 'Bad URL' }); }
    try {
      const body = req.method === 'GET' ? {} : await readBody(req);
      const out = await r.handler(req, res, params, body, url);
      return res.headersSent ? undefined : send(res, 200, out ?? { ok: true }); // sent: live updates
    } catch (e) {
      return send(res, e.status && e.status < 600 ? e.status : 500, { error: e.message });
    }
  }
  send(res, 404, { error: 'Not found' });
});

srv.listen(PORT, process.env.HOST || undefined, () => console.log(`Dashboard listening on :${PORT}${MOCK ? ' (demo mode)' : ''}`));
