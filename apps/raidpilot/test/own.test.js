'use strict';
const test = require('node:test');
const assert = require('node:assert');
const { ownId, isOwn, ownLast } = require('../src/own');

const A = 'a'.repeat(64), B = 'b'.repeat(64);

test('finds the container it runs in', () => {
  const line = (root, at) => `812 790 0:45 ${root} ${at} rw,relatime - btrfs /dev/loop2 rw`;
  assert.equal(ownId([line('/', '/'), line(`/var/lib/docker/containers/${A}/resolv.conf`, '/etc/resolv.conf'), line(`/var/lib/docker/containers/${A}/hostname`, '/etc/hostname')].join('\n')), A);
  assert.equal(ownId(line(`/containers/${A}/hostname`, '/etc/hostname')), A, 'Docker on a disk image of its own');
  assert.equal(ownId(line(`/var/lib/docker/containers/${B}/hostname`, '/data/other')), '', 'another container’s file, mapped in');
  assert.equal(ownId(line('/', '/')), '');
  assert.equal(ownId(''), '');
});

test('its own container is updated last', () => {
  const list = [{ id: `srv:${A}`, n: 'S71-Hub' }, { id: `srv:${B}`, n: 'shelf' }, { id: 'srv:c', n: 'SearXNG' }];
  assert.deepEqual(ownLast(list, A).map((c) => c.n), ['shelf', 'SearXNG', 'S71-Hub']);
  assert.deepEqual(ownLast(list, '').map((c) => c.n), ['S71-Hub', 'shelf', 'SearXNG'], 'outside a container the order stays');
  assert.equal(isOwn(list[0], A), true);
  assert.equal(isOwn(list[1], A), false);
  assert.equal(isOwn({ id: '' }, ''), false);
});
