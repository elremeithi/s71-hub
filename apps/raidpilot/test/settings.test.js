'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const { startUnraid } = require('./unraid-api');
const { startRaidPilot, SECRET } = require('./helper');
const { OPS, FEATURES } = require('../src/unraid');

const SURE = { 'X-S71-Confirmed': '1' }; // what the hub adds after checking the code
const PLG = 'https://example.com/plugins/some.plugin.plg';

async function setup(t, unraid = {}, env = {}) {
  const u = await startUnraid({ keys: { K: { read: true, change: true } }, ...unraid });
  const rp = await startRaidPilot({ env: { UNRAID_URL: u.url, UNRAID_API_KEY: 'K', ...env } });
  t.after(async () => { await rp.stop(); u.close(); });
  const base = `/api/s/${rp.saved().servers[0].id}`;
  return { u, rp, base, post: (p, body, headers) => rp.call('POST', base + p, body, headers) };
}
const changes = (u) => u.calls.filter((c) => c.kind === 'mutation').map((c) => c.op);
async function finished(rp, id) {
  for (let i = 0; i < 100; i++) {
    const j = (await rp.call('GET', '/api/jobs/' + id)).json;
    if (j.done) return j;
    await new Promise((r) => setTimeout(r, 100));
  }
  throw new Error('the job never ended');
}

test('asking what the API offers changes nothing', async (t) => {
  const { u, rp, base } = await setup(t);
  assert.equal((await rp.call('GET', base + '/plugins')).json.canInstall, true);
  assert.deepEqual(changes(u), []);
  const lines = OPS.Probe.split('\n');
  assert.match(lines[0], /^query Probe \{ online \}$/);
  assert.equal(lines.length, 1 + Object.values(FEATURES).flat().length);
  // asked once, then remembered
  await rp.call('GET', base + '/settings');
  assert.equal(u.calls.filter((c) => c.op === 'Probe').length, 1);
});

test('what an older Unraid lacks is left out, and not sent', async (t) => {
  const { u, rp, base, post } = await setup(t, { missing: ['installPlugin', 'updateSshSettings', 'configureUps', 'apiKeys', 'organizer'] });
  const plugins = await rp.call('GET', base + '/plugins');
  assert.equal(plugins.status, 200);
  assert.equal(plugins.json.canInstall, false);
  assert.ok(plugins.json.installedUnraidPlugins.length);
  assert.deepEqual((await rp.call('GET', base + '/settings')).json, { errors: {} });
  assert.deepEqual((await rp.call('GET', base + '/folders')).json, { entries: null });
  assert.equal((await post('/plugins/install', { url: PLG }, SURE)).status, 501);
  assert.deepEqual(changes(u), []);
  assert.ok(!u.calls.some((c) => ['Folders', 'Ssh', 'UpsConfig', 'ApiKeys'].includes(c.op)));
});

test('one missing part leaves the others', async (t) => {
  const { rp, base } = await setup(t, { missing: ['organizer', 'configureUps'] });
  const s = (await rp.call('GET', base + '/settings')).json;
  assert.deepEqual(s.ssh, { enabled: true, port: 22 });
  assert.equal(s.ups, undefined);
  assert.equal(s.keys.length, 3);
});

test('in the hub the risky changes need its word that the code was right', async (t) => {
  const { u, post } = await setup(t);
  const risky = [['/plugins/install', { url: PLG }], ['/settings/ssh', { enabled: true, port: 2222 }], ['/settings/ups', { batteryLevel: 20 }], ['/array/stop', {}], ['/array/start', {}]];
  for (const [p, body] of risky) {
    const r = await post(p, { ...body, code: 'x' });
    assert.equal(r.status, 403, p);
    assert.match(r.json.error, /needs your code/);
  }
  assert.deepEqual(changes(u), []);
  for (const [p, body] of risky) assert.equal((await post(p, body, SURE)).status, 200, p);
  assert.deepEqual(changes(u), ['PluginInstall', 'SshSet', 'UpsSet', 'ArrayStop', 'ArrayStart']);
});

test('on its own, Dashboard asks for its password', async (t) => {
  const { u, rp, base } = await setup(t, {}, { ADMIN_PASSWORD: 'correct horse' });
  const own = async (path, body, cookie, more) => {
    const res = await fetch(rp.base + path, { method: 'POST', headers: { 'X-Requested-With': 'raidpilot', 'Content-Type': 'application/json', ...(cookie && { Cookie: cookie }), ...more }, body: JSON.stringify(body) });
    return { status: res.status, cookie: res.headers.get('set-cookie')?.split(';')[0], json: await res.json() };
  };
  const { cookie } = await own('/api/login', { password: 'correct horse' });
  const ssh = base + '/settings/ssh', want = { enabled: false, port: 22 };
  assert.equal((await own(ssh, want)).status, 401);
  assert.equal((await own(ssh, want, cookie)).status, 403);
  assert.equal((await own(ssh, { ...want, code: 'wrong' }, cookie)).status, 403);
  // only the hub's word counts, and that takes the hub's secret
  assert.equal((await own(ssh, want, cookie, SURE)).status, 403);
  assert.equal((await own(ssh, want, cookie, { ...SURE, 'X-S71-Hub': 'x'.repeat(SECRET.length) })).status, 403);
  assert.deepEqual(changes(u), []);
  assert.equal((await own(ssh, { ...want, code: 'correct horse' }, cookie)).status, 200);
  for (let i = 0; i < 5; i++) await own(ssh, { ...want, code: 'wrong' }, cookie);
  assert.equal((await own(ssh, { ...want, code: 'correct horse' }, cookie)).status, 429);
});

test('a plugin install is followed to its end', async (t) => {
  const { u, rp, post } = await setup(t);
  const all = [0, 1, 0, 0, 2, 1, 0, 3, 3].map((n) => `line ${n} of the installer`); // the same line can come back
  const steps = [all.slice(0, 2), all.slice(0, 5), all.slice(3, 8), all.slice(4, 9)];
  u.answers.PluginInstall = ({ url }) => { assert.equal(url, PLG); return { unraidPlugins: { installPlugin: { id: 'op1', status: 'RUNNING', output: [] } } }; };
  let n = 0;
  u.answers.PluginProgress = ({ id }) => { assert.equal(id, 'op1'); const output = steps[Math.min(n++, 3)]; return { pluginInstallOperation: { status: n >= 4 ? 'SUCCEEDED' : 'RUNNING', output } }; };
  const { json } = await post('/plugins/install', { url: PLG }, SURE);
  assert.equal((await post('/plugins/install', { url: PLG }, SURE)).status, 409, 'one at a time');
  const j = await finished(rp, json.jobId);
  assert.equal(j.ok, true);
  assert.equal(j.items[0].status, 'done');
  assert.deepEqual(j.output.split('\n').filter((l) => / line /.test(l)).map((l) => l.slice(11)), all);
});

test('a plugin that fails, or that Unraid forgets, says so', async (t) => {
  const { u, rp, post } = await setup(t);
  const run = async () => finished(rp, (await post('/plugins/install', { url: PLG }, SURE)).json.jobId);
  const op = (o) => ({ unraidPlugins: { installPlugin: { id: 'op1', status: 'RUNNING', output: [], ...o } } });
  u.answers.PluginInstall = () => op({ status: 'FAILED', output: ['plugin: wrong Unraid version'] });
  let j = await run();
  assert.equal(j.ok, false);
  assert.equal(j.items[0].status, 'failed');
  assert.match(j.output, /wrong Unraid version[\s\S]*Not installed\./);
  u.answers.PluginInstall = () => op({});
  u.answers.PluginProgress = () => ({ pluginInstallOperation: null });
  j = await run();
  assert.equal(j.ok, false);
  assert.match(j.output, /lost track of it/);
  u.answers.PluginInstall = () => { throw new Error('Forbidden resource'); };
  assert.match((await run()).output, /missing permission/);
});

test('only an https address of a .plg file is passed on', async (t) => {
  const { u, post } = await setup(t);
  for (const url of ['', 'some.plugin.plg', 'http://example.com/a.plg', 'https://example.com/a.sh', 'https://example.com/?x=a.plg', 'file:///boot/a.plg', undefined, 7]) assert.equal((await post('/plugins/install', { url }, SURE)).status, 400, String(url));
  assert.deepEqual(changes(u), []);
});

test('SSH: checked before, and looked at after', async (t) => {
  const { u, post } = await setup(t);
  for (const port of [0, 65536, 22.5, 'x', undefined, 80, 443]) assert.equal((await post('/settings/ssh', { enabled: true, port }, SURE)).status, 400, String(port));
  assert.deepEqual(changes(u), []);
  assert.equal((await post('/settings/ssh', { enabled: true, port: 2222 }, SURE)).status, 200);
  // the API answers without an error when it didn't work
  u.answers.SshSet = () => ({ updateSshSettings: { useSsh: true, portssh: 22 } });
  const r = await post('/settings/ssh', { enabled: false, port: 22 }, SURE);
  assert.equal(r.status, 502);
  assert.match(r.json.error, /SSH is on, on port 22/);
});

test('UPS: only settings it knows, and nothing that breaks the file', async (t) => {
  const { u, post } = await setup(t);
  for (const bad of [{}, { other: 1 }, { service: 'enable' }, { upsType: 'X' }, { batteryLevel: 101 }, { minutes: -1 }, { timeout: 1.5 }, { device: 'usb\nSERVICE disable' }, { device: '$(reboot)' }, { customUpsCable: '"' }, { device: ['a'] }]) {
    assert.equal((await post('/settings/ups', bad, SURE)).status, 400, JSON.stringify(bad));
  }
  assert.deepEqual(changes(u), []);
  assert.equal((await post('/settings/ups', { service: 'ENABLE', batteryLevel: '15', device: '192.168.1.10:3551', overrideUpsCapacity: '' }, SURE)).status, 200);
  assert.deepEqual(u.calls.at(-1).vars, { config: { service: 'ENABLE', batteryLevel: 15, device: '192.168.1.10:3551' } });
});

test('the list of API keys never asks for a key', async (t) => {
  assert.doesNotMatch(OPS.ApiKeys, /\bkey\b/);
  const { rp, base } = await setup(t, { keys: { K: { read: true } } });
  // a key with the role Viewer: the rest of the page still comes
  const s = (await rp.call('GET', base + '/settings')).json;
  assert.match(s.errors.keys, /Forbidden/);
  assert.ok(s.ssh && s.ups);
});

test('folders: made, ordered, renamed and removed, and only folders are removed', async (t) => {
  const { u, rp, base, post } = await setup(t);
  const inside = (d, id) => d.entries.filter((e) => e.parentId === id).map((e) => e.id);
  let r = await post('/folders/create', { name: 'Tools', items: ['/mariadb', '/vaultwarden'] });
  assert.deepEqual(inside(r.json, 'Tools'), ['/mariadb', '/vaultwarden']);
  r = await post('/folders/move', { id: '/vaultwarden', to: 'Tools', position: 0 });
  assert.deepEqual(inside(r.json, 'Tools'), ['/vaultwarden', '/mariadb']);
  r = await post('/folders/rename', { id: 'Tools', name: 'Storage' });
  assert.equal(r.json.entries.find((e) => e.id === 'Tools').name, 'Storage');
  assert.equal((await post('/folders/remove', { id: '/mariadb' })).status, 404);
  assert.ok(!changes(u).includes('FolderRemove'));
  r = await post('/folders/remove', { id: 'Tools' });
  assert.ok(!r.json.entries.some((e) => e.id === 'Tools') && r.json.entries.some((e) => e.id === '/mariadb'));
  for (const name of ['', ' ', '/x', 'x'.repeat(61)]) assert.equal((await post('/folders/create', { name })).status, 400);
  assert.equal((await rp.call('GET', base + '/folders')).json.root, 'root');
});
