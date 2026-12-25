'use strict';
// Which container Dashboard itself runs in. Updating that one ends Dashboard and the list of
// updates it was working through, so among several it has to come last.

// ownId reads the container's id from /proc/self/mountinfo, or '' outside a container: Docker keeps
// the file it puts at /etc/hostname in a folder named after the container.
function ownId(mountinfo) {
  for (const line of String(mountinfo).split('\n')) {
    const [, , , root, at] = line.split(' ');
    const m = at === '/etc/hostname' && /\/containers\/([0-9a-f]{64})\/hostname$/.exec(root);
    if (m) return m[1];
  }
  return '';
}

const isOwn = (c, own) => !!own && String(c.id).split(':').pop() === own;

// ownLast keeps the order, with the own container at the end.
const ownLast = (list, own) => [...list.filter((c) => !isOwn(c, own)), ...list.filter((c) => isOwn(c, own))];

module.exports = { ownId, isOwn, ownLast };
