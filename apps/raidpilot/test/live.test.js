'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const { startUnraid } = require('./unraid-api');
const { startRaidPilot, SECRET } = require('./helper');

const VIEW = 'QZJXKWVPQGZX', ACT = 'XJQWKZVGPXJK';
const CPU = { systemMetricsCpu: { percentTotal: 12, cpus: [{ percentTotal: 12 }] } };
const MEMORY = { systemMetricsMemory: { total: 100, used: 40, percentTotal: 40 } };
const NETWORK = { systemMetricsNetwork: [{ name: 'eth0', operstate: 'up', rxSec: 5, txSec: 6 }] };
const overview = (total) => ({ notificationsOverview: { unread: { info: 0, warning: 0, alert: total, total }, archive: { total: 0 } } });

async function setup(t, unraid = {}) {
  const u = await startUnraid({ keys: { [VIEW]: { read: true }, [ACT]: { read: true, change: true } }, ...unraid });
  const rp = await startRaidPilot({ env: { UNRAID_URL: u.url, UNRAID_API_KEY: VIEW, UNRAID_ACTION_API_KEY: ACT } });
  const pages = [];
  t.after(async () => { pages.forEach((p) => p.close()); await rp.stop(); u.close(); });
  const base = `/api/s/${rp.saved().servers[0].id}`;
  // a page: what it got, and a way to wait for something in it
  const page = async (q) => {
    const ctl = new AbortController();
    const res = await fetch(rp.base + base + '/live?' + q, { headers: { 'X-S71-Hub': SECRET }, signal: ctl.signal });
    const p = { status: res.status, type: res.headers.get('content-type'), events: [], text: '', ended: false, close: () => ctl.abort() };
    pages.push(p);
    if (res.status !== 200) { p.text = await res.text(); return p; }
    (async () => {
      const d = new TextDecoder();
      let buf = '';
      for await (const b of res.body) {
        const s = d.decode(b, { stream: true });
        p.text += s; buf += s;
        for (let i; (i = buf.indexOf('\n\n')) >= 0; buf = buf.slice(i + 2)) {
          const m = /^event: (\w+)\ndata: (.*)$/s.exec(buf.slice(0, i));
          if (m) p.events.push([m[1], JSON.parse(m[2])]);
        }
      }
    })().catch(() => {}).finally(() => { p.ended = true; });
    p.state = () => p.events.filter(([n]) => n === 'state').at(-1)?.[1] || {};
    p.last = (name) => p.events.filter(([n]) => n === name).at(-1)?.[1];
    return p;
  };
  return { u, rp, base, page };
}
async function until(what, f, ms = 8000) {
  for (const t0 = Date.now(); Date.now() - t0 < ms; await new Promise((r) => setTimeout(r, 25))) if (f()) return;
  assert.fail('never: ' + what);
}
const subs = (u) => [...u.subs.values()].map((s) => s.op).sort();
const pushMetrics = (u) => u.push('LiveCpu', CPU) + u.push('LiveMemory', MEMORY) + u.push('LiveNetwork', NETWORK);

test('metrics come live, over one connection for all pages', async (t) => {
  const { u, page } = await setup(t);
  const a = await page('t=metrics&t=notify'), b = await page('t=metrics');
  assert.match(a.type, /text\/event-stream/);
  await until('four subscriptions', () => subs(u).length === 4);
  assert.deepEqual(subs(u), ['LiveCpu', 'LiveMemory', 'LiveNetwork', 'LiveNotify']);
  assert.equal(u.sockets.size, 1);
  assert.deepEqual([...new Set(u.calls.map((c) => c.key))], [VIEW], 'the key that shows things is enough');
  assert.equal(a.state().metrics, false, 'not live before the first numbers');
  assert.equal(pushMetrics(u), 3);
  for (const p of [a, b]) {
    await until('metrics', () => p.last('metrics')?.network && p.state().metrics);
    assert.deepEqual(p.last('metrics'), { cpu: CPU.systemMetricsCpu, memory: MEMORY.systemMetricsMemory, network: NETWORK.systemMetricsNetwork });
  }
  // the first page leaves, the other keeps them; without pages Unraid stops measuring
  a.close();
  await new Promise((r) => setTimeout(r, 200));
  assert.equal(pushMetrics(u), 3);
  b.close();
  await until('all subscriptions ended', () => u.sockets.size === 0 && u.subs.size === 0);
  assert.ok(!a.text.includes(VIEW) && !a.text.includes(ACT));
});

test('no numbers for a while: no longer live', async (t) => {
  const { u, page } = await setup(t);
  const p = await page('t=metrics');
  await until('subscriptions', () => subs(u).length === 3);
  pushMetrics(u);
  await until('live', () => p.state().metrics);
  await until('not live', () => !p.state().metrics, 13000);
});

test('container load and notifications', async (t) => {
  const { u, page } = await setup(t);
  const p = await page('t=stats&t=notify');
  await until('subscriptions', () => subs(u).length === 2);
  await until('notifications live without any', () => p.state().notify);
  for (const id of ['a', 'b']) u.push('Stats', { dockerContainerStats: { id, cpuPercent: 1, memUsage: '1 / 2' } });
  await until('both containers', () => p.last('stats')?.a && p.last('stats').b);
  u.push('LiveNotify', overview(3));
  await until('the count', () => p.last('notify')?.unread.total === 3);
});

test('a log: new lines as they come, and a hint to read it again', async (t) => {
  const { u, page } = await setup(t);
  const p = await page('t=log&path=' + encodeURIComponent('/var/log/docker.log'));
  await until('subscription', () => subs(u).length === 1);
  assert.deepEqual(u.calls.at(-1).vars, { path: '/var/log/docker.log' });
  const push = (content, totalLines = 0) => u.push('LiveLog', { logFile: { content, totalLines } });
  push('one\n'); push('two\n');
  await until('both lines', () => p.last('log')?.add === 'one\ntwo\n');
  push('three\n');
  await until('the third by itself', () => p.last('log').add === 'three\n');
  push('the last lines of a file that started over', 100);
  await until('read it again', () => p.last('log').reload);
});

test('a lost connection comes back by itself', async (t) => {
  const { u, page } = await setup(t);
  const p = await page('t=notify');
  await until('live', () => p.state().notify);
  u.noSockets = true;
  u.dropSockets();
  await until('not live', () => !p.state().notify);
  u.noSockets = false;
  await until('live again', () => p.state().notify);
  await until('subscribed again', () => u.push('LiveNotify', overview(1)) === 1);
  await until('an event', () => p.last('notify')?.unread.total === 1);
  assert.equal(p.ended, false);
});

test('without WebSockets the page is told, and everything can still be asked for', async (t) => {
  const { rp, base, page } = await setup(t, { noSockets: true });
  const p = await page('t=metrics&t=stats&t=notify&t=log');
  await new Promise((r) => setTimeout(r, 1500));
  assert.deepEqual(p.state(), { metrics: false, stats: false, notify: false, log: false });
  assert.ok((await rp.call('GET', base + '/overview')).json.Metrics.metrics.cpu);
  assert.equal((await rp.call('GET', base + '/log?path=/var/log/syslog')).status, 200);
});

test('an older API without one of them keeps the others', async (t) => {
  const { u, page } = await setup(t, { missing: ['systemMetricsNetwork'] });
  const p = await page('t=metrics&t=notify');
  await until('the others', () => subs(u).length === 3);
  u.push('LiveCpu', CPU); u.push('LiveMemory', MEMORY);
  await until('notifications', () => p.state().notify);
  await new Promise((r) => setTimeout(r, 1200));
  assert.equal(p.state().metrics, false, 'the page asks for all of them itself');
});

test('who may listen, and to what', async (t) => {
  const { u, rp, base, page } = await setup(t);
  assert.equal((await fetch(rp.base + base + '/live?t=metrics')).status, 401);
  for (const q of ['', 't=', 't=toString', 't=metrics&t=__proto__']) assert.equal((await page(q)).status, 400, q);
  assert.equal(u.sockets.size, 0);
  assert.equal((await rp.call('GET', base + '/overview?live=1')).json.Metrics, undefined);
});

test('a new key or address ends the old connection', async (t) => {
  const { u, rp, base, page } = await setup(t);
  const p = await page('t=notify');
  await until('live', () => p.state().notify);
  const s = rp.saved().servers[0];
  assert.equal((await rp.call('POST', '/api/servers', { id: s.id, name: s.name, url: s.url, apiKey: ACT })).status, 200);
  await until('the page is let go', () => p.ended);
  await until('closed', () => u.sockets.size === 0);
  const again = await page('t=notify');
  await until('live with the new key', () => again.state().notify);
  assert.equal(u.calls.at(-1).key, ACT);
  assert.ok(base);
});
