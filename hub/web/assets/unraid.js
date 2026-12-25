'use strict';
// Settings → Unraid keys: what the hub's keys for the Unraid API may do (unraidkeys.go), and the
// links to Unraid's own pages (unraidweb.go). Uses the helpers in hub.js, which is loaded after this.
const UK_USE = { all: 'Used for everything', read: 'Used to show things', change: 'Used for changes' };
const UK_LEVEL = { read: ['ok', 'Read only'], change: ['', 'Can make changes'], admin: ['bad', 'Admin: can do everything'] };

function unraidKeysSection(d) {
  if (!d || !d.set) return '';
  const lines = (k) => {
    if (k.error) return `<div class="err" style="margin:8px 0 0">${esc(k.error)}</div>`;
    const out = [];
    if (k.missing.length) out.push(['bad', `It can't ${k.missing.map(esc).join('; ')}. Those parts of the hub won't work.`]);
    if (k.more.length) {
      out.push(['warn', k.use === 'read' ? `It only needs to read, but it may also ${k.more.map(esc).join(', ')}. Give it the role Viewer in Unraid.`
        : `More than the hub uses. It may ${k.more.map(esc).join(', ')}. Choose single permissions in Unraid instead.`]);
    }
    if (k.root && k.level !== 'admin') out.push(['warn', 'It may install plugins. A plugin runs as root, so whoever has this key can take over the server.']);
    if (k.extra.length) out.push(['', `It may not ${k.extra.map(esc).join('; ')}. That's fine if you don't do those from here.`]);
    return out.map(([c, t]) => `<p class="uk-line ${c}">${t}</p>`).join('');
  };
  const known = d.keys.filter((k) => k.areas);
  const cell = (a) => (a.change ? (a.read ? 'reads, changes' : 'changes') : a.read ? 'reads' : '<span class="dim">no</span>');
  return `<h2>Unraid keys</h2><p class="sub">What the hub's keys for Unraid may do, as Unraid says it. The keys stay on the server and are never sent to a browser.</p>
    <div class="cards">${d.keys.map((k) => `<div class="card uk-key"><div class="row"><div class="grow"><b class="mono">${esc(k.setting)}</b><div class="muted small">${UK_USE[k.use]}${k.name ? ' · called “' + esc(k.name) + '” in Unraid' : ''}</div></div>
      ${k.level ? `<span class="pill ${k.use === 'read' && k.level !== 'read' ? 'bad' : UK_LEVEL[k.level][0]}">${UK_LEVEL[k.level][1]}</span>` : ''}</div>${lines(k)}</div>`).join('')}
      ${d.split && !d.same ? '' : `<div class="note" style="margin:0">${d.same ? '<b>Both settings hold the same key</b>, so nothing is split.' : '<b>One key does everything.</b> It keeps working, but if it leaks, whoever has it can do all of this. With two keys, the one used all day can only look.'}
        <details><summary>Use two keys</summary><ol class="small sv-steps">
          <li>In Unraid: <b>Settings → Management Access → API Keys → Create</b>. Call it <code>RaidPilot display</code>, with the role <b>Viewer</b> and nothing else.</li>
          <li>Create a second one, <code>RaidPilot changes</code>, with no role and these permissions: <b>Docker</b> read, update, delete. <b>VMs</b> read, update. <b>Array</b> read, update. <b>Notifications</b> read, create, update, delete. <b>Me</b> read.</li>
          <li>Only if you want to do these from the hub, add: <b>Vars</b> read, update (SSH settings). <b>Config</b> read, update (plugins and UPS; a plugin runs as root, so this makes the key as strong as Admin). <b>API key</b> read (list the keys).</li>
          <li>In the hub's container settings, put the first in <code>UNRAID_API_KEY</code> and the second in <code>UNRAID_ACTION_API_KEY</code>, and press <b>Apply</b>.</li>
          <li>Check this page, then delete the old key in Unraid.</li></ol></details></div>`}
      ${known.length ? `<details class="card uk-all"><summary>Every right, part by part</summary><table class="uk-t"><tr><th>Part of Unraid</th>${known.map((k) => `<th>${{ all: 'The key', read: 'Showing', change: 'Changes' }[k.use]}</th>`).join('')}</tr>
        ${known[0].areas.map((a, i) => `<tr><td>${esc(a.name)}</td>${known.map((k) => `<td>${cell(k.areas[i])}</td>`).join('')}</tr>`).join('')}</table></details>` : ''}</div>`;
}

// Server: Unraid's own pages. The address at home when you're there, the gateway's from outside;
// the other one is there too, since the hub can be wrong about where you are.
function unraidPagesCard(w) {
  if (!w || !w.pages.length) return '';
  const link = (u, main, text) => `<a class="btn ${main ? 'primary' : ''}" href="${esc(u)}" target="_blank" rel="noopener noreferrer">${text}</a>`;
  return `<div class="card"><h3 class="sv-h">Unraid's own pages</h3>${w.pages.map((p) => {
    const home = w.local || !p.outside;
    return `<div class="row sv-row"><div><b>${esc(p.name)}</b><div class="muted small">${!p.outside ? `<span class="mono">${esc(p.home)}</span>, at home only. To open them from anywhere behind the hub's sign-in, <a href="#/settings/gateway">set up the gateway</a>.`
      : home ? 'You\'re at home, so they open straight from the server. Unraid asks for its own password.'
        : 'They open behind the hub\'s sign-in, and then Unraid asks for its own password.'}</div></div>
      <div>${home ? link(p.home, true, 'Open Unraid\'s own pages') : link(p.outside, true, 'Open Unraid\'s own pages')}${p.outside ? ' ' + (home ? link(p.outside, false, 'From outside') : link(p.home, false, 'At home')) : ''}</div></div>`;
  }).join('')}</div>`;
}
