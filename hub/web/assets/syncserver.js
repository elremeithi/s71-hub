'use strict';
// Settings → Syncking server (syncserver.go): the private lookup and relay server for your own
// Syncking devices. Shown by hub.js, whose helpers it uses.
async function pageSyncServer(el, pg) {
  let d = await api('GET', '/api/syncserver');
  let busy = false;
  const copy = (text) => {
    const done = () => toast('Copied');
    if (navigator.clipboard) { navigator.clipboard.writeText(text).then(done, (e) => toast(e.message, 'bad')); return; }
    const t = document.createElement('textarea'); // over plain http browsers have no clipboard access
    t.value = text; t.style.position = 'fixed'; t.style.opacity = '0';
    document.body.appendChild(t); t.select();
    try { document.execCommand('copy'); done(); } catch { toast('Copy it by hand: ' + text, 'bad'); }
    t.remove();
  };
  // what's typed in the address box survives the refresh every few seconds
  const save = async (body, msg) => {
    busy = true;
    try { d = await api('PUT', '/api/syncserver', body); toast(msg); draw(); return true; } catch (e) { toast(e.message, 'bad'); draw(); return false; } finally { busy = false; }
  };
  const draw = (typed = '') => {
    const l = d.live, run = d.state === 'running', list = d.addresses.map((a) => a.address);
    const others = (l?.devices || []).filter((x) => !x.hub);
    const state = !d.on ? '<span class="pill">Off</span>' : run ? '<span class="pill ok">Running</span>' : `<span class="pill ${d.state === 'starting' ? 'warn' : 'bad'}">${esc(d.state)}</span>`;
    const card = (t, v, s) => `<div class="card"><div class="muted small">${t}</div><div style="font-size:18px;margin-top:4px">${v}</div><div class="small dim">${s}</div></div>`;
    el.innerHTML = `
      <h1>Syncking server</h1><p class="sub">Two devices that can't connect directly, such as a phone on mobile data and this server, find each other here, and their files pass through here. They stay encrypted from device to device: this server can't read them. Without it, Syncking waits until the devices are on the same network. Syncking uses no public servers.</p>
      <div class="cards"><div class="setting"><span style="color:var(--muted)">${icon('syncserver', 22)}</span><div class="txt"><b>Syncking server</b><span>${d.locked ? 'Off in the container settings (ENABLE_SYNCSERVER=false)' : d.on ? `TCP port ${esc(d.port)}, since ${when(d.since)}${d.restarts ? `, restarted ${d.restarts}×` : ''}` : 'Off: the port is closed'}</span></div>
        ${state}${d.on ? '<a class="btn sm" href="#/logs/syncserver">Logs</a>' : ''}<label class="switch"><input type="checkbox" id="ssOn" ${d.on ? 'checked' : ''} ${d.locked ? 'disabled' : ''} aria-label="Syncking server on"></label></div></div>
      ${d.error ? `<div class="err">${esc(d.error)}</div>` : ''}
      ${d.on && !d.syncking ? '<div class="note">The hub\'s own Syncking is off, so this server only helps your other devices reach each other.</div>' : ''}
      ${l ? `<div class="grid" style="margin-top:12px">
        ${card('Devices connected', others.filter((x) => x.online).length, d.syncking ? ((l.devices.find((x) => x.hub)?.online) ? 'and the hub\'s own Syncking' : 'The hub\'s own Syncking isn\'t connected yet') : '')}
        ${card('Files and changes passed along', bytes(l.bytes), `${l.relayed} ${l.relayed === 1 ? 'connection' : 'connections'} since ${when(l.started)}, ${l.relaying} now`)}
        ${card('Strangers turned away', l.refused, l.refused ? 'last ' + ago(l.lastRefused) : 'since ' + when(l.started))}</div>` : ''}

      <h2>Its address</h2><p class="sub">Where your devices reach this server: a name or IP address, up to ${d.maxAddresses}. For use away from home, enter a name that points at your home connection, or this server's home address if your phone uses a VPN home. Adding the home address too helps devices find each other at home.</p>
      <div class="cards">${d.addresses.map((a) => `<div class="setting"><div class="txt"><b class="mono" style="word-break:break-all">${esc(a.address)}</b><span>${a.warning ? `<span class="pill warn">Won't work</span> ${esc(a.warning)}` : d.on ? (a.used && !a.used.startsWith('0001') ? 'A device used it ' + ago(a.used) : 'No device has used it yet') : ''}</span></div>
          <button class="btn sm danger" data-del="${esc(a.address)}" aria-label="Remove ${esc(a.address)}">Remove</button></div>`).join('')}
        ${list.length < d.maxAddresses ? `<div class="setting"><div class="txt"><b>${list.length ? 'Add another address' : 'Add an address'}</b><span>${d.suggest.length ? 'Or pick one: ' + d.suggest.map((s) => `<button class="btn sm" data-add="${esc(s)}">${esc(s)}</button>`).join(' ') : `Port ${esc(d.port)}, unless you add another after a colon`}</span></div>
          <input class="inp" id="ssAddr" data-ah="syncName" style="max-width:280px" placeholder="sync.example.com" value="${esc(typed)}" autocapitalize="none" spellcheck="false" aria-label="Address"><button class="btn" id="ssAdd">Add</button></div>` : ''}</div>
      <div class="note"><b>Away from home:</b> on your router, forward TCP port ${esc(d.port)} to this server. The name must point straight at your home: in Cloudflare, set its DNS record to <b>DNS only</b> (grey cloud), as Cloudflare's proxy and tunnels don't carry this. With a VPN home, forward nothing. The <b>Syncking server port</b> must also be mapped in the container's settings on Unraid.</div>

      ${d.addresses.length && d.on ? `<h2>Set up your devices</h2>
      <div class="cards">
        <div class="setting"><div class="txt"><b>Linked devices</b><span>Nothing to do: they get the address from the hub's Syncking the next time they sync with it. A new device gets it with the QR code in Syncking → My devices → Link a device.</span></div><a class="btn sm" href="#/app/syncking">Open Syncking</a></div>
        <div class="setting"><div class="txt"><b>Any other device</b><span>Paste this in Syncking → Preferences → Connection → Syncking server. It lets a device use this server, so give it only to your own.</span></div>${d.addresses.map((a) => `<button class="btn sm" data-copy="${esc(a.full)}">Copy full address${d.addresses.length > 1 ? ` (${esc(a.address.replace(/:\d+$/, ''))})` : ''}</button>`).join('')}</div>
        ${d.oldApps ? `<div class="setting"><div class="txt"><b>Syncking 1.0.10 and older</b><span>In Preferences → Connection, paste the full address above under <b>Tracker servers</b> and this one under <b>Relay servers</b>. Linked devices get both by themselves.</span></div>${d.addresses.map((a) => `<button class="btn sm" data-copy="${esc(a.address)}">Copy ${esc(a.address)}</button>`).join('')}</div>` : ''}
      </div>` : ''}

      ${l ? `<h2>Devices</h2><div class="card" style="padding:4px 8px">${l.devices.length ? `<table class="t"><tr><th>Device</th><th></th><th>From</th><th>Through</th><th>Last heard</th></tr>
        ${l.devices.map((x) => `<tr><td data-l="Device">${esc(x.name)} ${x.hub ? '<span class="pill accent">This hub</span>' : ''}${x.old ? '<span class="pill">Older app</span>' : ''}</td><td data-l="Now"><span class="pill ${x.online ? 'ok' : ''}">${x.online ? 'Connected' : 'Not connected'}</span></td>
          <td data-l="From" class="mono small">${x.hub ? 'inside the hub' : esc(x.ip)}</td><td data-l="Through" class="mono small">${esc(x.hub ? '' : x.via)}</td><td data-l="Last heard">${ago(x.seen)}</td></tr>`).join('')}</table>` : '<p class="muted small" style="margin:8px">None yet.</p>'}</div>
        <p class="muted small">Devices stay connected here so others can reach them. Files only pass through when there's no direct way.</p>` : ''}

      <h2>Limits and access</h2>
      <div class="cards">
        <div class="setting"><div class="txt"><b>Speed limit (Mbit/s)</b><span>For everything passed along together, so it doesn't fill your connection. 0 is no limit.</span></div><input class="inp" id="ssMbps" type="number" min="0" max="100000" style="width:110px" value="${d.mbps}" aria-label="Speed limit in Mbit/s"></div>
        <div class="setting"><div class="txt"><b>Let in Syncking 1.0.10 and older</b><span>Those apps send the address, with its key, unencrypted, so someone on the way (a public Wi-Fi) could read it and use this server too. They still couldn't read your files. Once every device is newer, switch this off and make a new address.</span></div><label class="switch"><input type="checkbox" id="ssOld" ${d.oldApps ? 'checked' : ''} aria-label="Let in older apps"></label></div>
        <div class="setting"><div class="txt"><b>New address</b><span>Makes a new key, if a device with the address was lost or someone else has it. The old one stops working at once.</span></div><button class="btn" id="ssKey" ${d.addresses.length ? '' : 'disabled'}>Make a new address…</button></div>
      </div>`;

    $('#ssOn', el).onchange = async (e) => {
      const on = e.target.checked;
      busy = true;
      try { await api('PUT', '/api/services/syncserver', { on }); toast(on ? 'Starting' : 'Switched off'); } catch (er) { toast(er.message, 'bad'); }
      busy = false;
      setTimeout(refresh, 1200);
    };
    const add = async (v) => { if (!v.trim()) return; if (await save({ addresses: [...list, v] }, 'Address added')) loadMe().catch(() => {}); else draw(v); };
    $$('[data-add]', el).forEach((b) => { b.onclick = () => add(b.dataset.add); });
    $$('[data-copy]', el).forEach((b) => { b.onclick = () => copy(b.dataset.copy); });
    $$('[data-del]', el).forEach((b) => { b.onclick = () => save({ addresses: list.filter((x) => x !== b.dataset.del) }, 'Address removed'); });
    if ($('#ssAdd', el)) {
      $('#ssAdd', el).onclick = () => add($('#ssAddr', el).value);
      $('#ssAddr', el).onkeydown = (e) => { if (e.key === 'Enter') add(e.target.value); };
    }
    $('#ssMbps', el).onchange = (e) => save({ mbps: Number(e.target.value) || 0 }, 'Speed limit saved');
    $('#ssOld', el).onchange = (e) => save({ oldApps: e.target.checked }, e.target.checked ? 'Older apps are let in' : 'Older apps are refused');
    $('#ssKey', el).onclick = async () => {
      if (!await confirmBox('Make a new address?', 'The current address stops working at once. Linked devices get the new one the next time they reach the hub directly, usually at home. On other devices, and on ones that are away until then, paste it by hand.', 'Make a new address', true)) return;
      busy = true;
      try { d = await api('POST', '/api/syncserver/key'); toast('New address made'); } catch (e) { toast(e.message, 'bad'); }
      busy = false; draw();
    };
  };
  const refresh = async () => {
    if (busy || pg.dead || $('.backdrop')) return;
    const f = document.activeElement;
    if (f && el.contains(f) && f.matches('input:not([type=checkbox])')) return; // someone is typing
    const typed = $('#ssAddr', el)?.value || '';
    try { const x = await api('GET', '/api/syncserver'); if (!busy && !pg.dead) { d = x; draw(typed); } } catch {}
  };
  draw();
  every(pg, 5000, refresh);
}
