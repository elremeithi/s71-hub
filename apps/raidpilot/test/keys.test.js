'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const { startUnraid } = require('./unraid-api');
const { startRaidPilot } = require('./helper');

const VIEW = 'QZJXKWVPQGZX', ACT = 'XJQWKZVGPXJK', OLD = 'GWXZQPKJVWQK'; // letters no word has, to look for in answers
const KEYS = { [VIEW]: { read: true }, [ACT]: { read: true, change: true }, [OLD]: { read: true, change: true } };

async function setup(t, opts, unraid = {}) {
  const u = await startUnraid({ keys: KEYS, ...unraid });
  const rp = await startRaidPilot(opts(u));
  t.after(async () => { await rp.stop(); u.close(); });
  return { u, rp, sid: rp.saved().servers[0]?.id };
}
const keysOf = (u, kind) => [...new Set(u.calls.filter((c) => (c.kind === 'mutation') === (kind === 'change')).map((c) => c.key))];

test('one key keeps doing everything', async (t) => {
  const { u, rp, sid } = await setup(t, (u) => ({ env: { UNRAID_URL: u.url, UNRAID_API_KEY: OLD } }));
  const list = await rp.call('GET', `/api/s/${sid}/docker`);
  assert.equal(list.status, 200);
  assert.equal((await rp.call('POST', `/api/s/${sid}/docker/${list.json[0].id}/action/stop`)).status, 200);
  assert.deepEqual(keysOf(u, 'read'), [OLD]);
  assert.deepEqual(keysOf(u, 'change'), [OLD]);
});

test('two keys: showing uses the first, changes the second', async (t) => {
  const { u, rp, sid } = await setup(t, (u) => ({ env: { UNRAID_URL: u.url, UNRAID_API_KEY: VIEW, UNRAID_ACTION_API_KEY: ACT } }));
  assert.equal((await rp.call('GET', `/api/s/${sid}/overview`)).status, 200);
  const list = await rp.call('GET', `/api/s/${sid}/docker`);
  assert.equal((await rp.call('POST', `/api/s/${sid}/docker/${list.json[0].id}/action/stop`)).status, 200);
  assert.equal((await rp.call('POST', `/api/s/${sid}/notifications/test`)).status, 200);
  assert.deepEqual(keysOf(u, 'read'), [VIEW]);
  assert.deepEqual(keysOf(u, 'change'), [ACT]);
  assert.ok(!JSON.stringify(rp.saved()).includes(ACT), 'the key for changes is not written to the disk');
});

test('splitting the key replaces the one saved with every right', async (t) => {
  const { u, rp, sid } = await setup(t, (u) => ({
    env: { UNRAID_URL: u.url, UNRAID_API_KEY: VIEW, UNRAID_ACTION_API_KEY: ACT },
    config: { servers: [{ id: 'aa11', name: 'Tower', url: u.url + '/', apiKey: OLD }] },
  }));
  assert.equal(sid, 'aa11', 'the same server, not a second one');
  assert.equal(rp.saved().servers.length, 1);
  await rp.call('GET', `/api/s/${sid}/vms`);
  await rp.call('POST', `/api/s/${sid}/array/stop`);
  assert.ok(!u.calls.some((c) => c.key === OLD));
  assert.ok(!JSON.stringify(rp.saved()).includes(OLD));
});

test('a key typed into RaidPilot stays when the settings hold another single one', async (t) => {
  const { u, rp } = await setup(t, (u) => ({
    env: { UNRAID_URL: u.url, UNRAID_API_KEY: VIEW },
    config: { servers: [{ id: 'aa11', name: 'Tower', url: u.url, apiKey: OLD }] },
  }));
  await rp.call('GET', '/api/s/aa11/vms');
  assert.deepEqual(keysOf(u, 'read'), [OLD]);
});

test('no key ever reaches the page', async (t) => {
  const { u, rp } = await setup(t, (u) => ({ env: { UNRAID_URL: u.url, UNRAID_API_KEY: VIEW, UNRAID_ACTION_API_KEY: ACT } }));
  const added = await rp.call('POST', '/api/servers', { name: 'Second', url: u.url.replace('127.0.0.1', 'localhost'), apiKey: OLD, actionKey: ACT });
  assert.equal(added.status, 200);
  const list = await rp.call('GET', '/api/servers');
  for (const text of [added.text, list.text, (await rp.call('GET', '/api/session')).text]) {
    for (const k of Object.keys(KEYS)) for (let i = 0; i + 3 <= k.length; i++) assert.ok(!text.includes(k.slice(i, i + 3)), `a piece of a key is in ${text}`);
  }
  assert.deepEqual(list.json.map((s) => [s.hasKey, s.hasActionKey, s.fixed]), [[true, true, true], [true, true, false]]);
});

test('a saved key is not sent to another address', async (t) => {
  const thief = await startUnraid({ keys: KEYS });
  t.after(() => thief.close());
  const { rp, sid } = await setup(t, (u) => ({ env: { UNRAID_URL: u.url, UNRAID_API_KEY: OLD } }));
  assert.equal((await rp.call('POST', '/api/servers/test', { id: sid, url: thief.url })).status, 400);
  assert.equal((await rp.call('POST', '/api/servers', { id: sid, name: 'Tower', url: thief.url })).status, 400);
  await rp.call('GET', `/api/s/${sid}/vms`);
  assert.equal(thief.calls.length, 0);
  assert.equal((await rp.call('POST', '/api/servers', { id: sid, name: 'Renamed', url: rp.saved().servers[0].url })).status, 200);
  // with its key typed again, the new address is fine, and the old key for changes isn't kept for it
  assert.equal((await rp.call('POST', '/api/servers', { id: sid, name: 'Tower', url: thief.url, apiKey: VIEW })).status, 200);
  await rp.call('GET', `/api/s/${sid}/vms`);
  assert.deepEqual(thief.calls.map((c) => c.key), [VIEW]);
});

test('without the hub or a sign-in nothing answers', async (t) => {
  const { u, rp, sid } = await setup(t, (u) => ({ env: { UNRAID_URL: u.url, UNRAID_API_KEY: OLD } }));
  assert.equal((await rp.call('GET', `/api/s/${sid}/docker`, undefined, { 'X-S71-Hub': 'x' })).status, 401);
  assert.equal((await rp.call('POST', `/api/s/${sid}/array/stop`, {}, { 'X-Requested-With': '' })).status, 403);
  assert.equal(u.calls.length, 0);
});
