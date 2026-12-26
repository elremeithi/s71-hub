'use strict';
// Isolated browser (browser.go): links you don't trust open in a browser on the server, in a
// container of its own. Shown by hub.js, whose helpers it uses.

// The menu shows the browser itself: the one that's open, or a clean one. Its links and settings are at
// #/browser/settings. On a phone's screen, also in the RaidPilot app, it's a phone's browser.
// Each session comes with a way in that works once, so the frame is a new one each time.
const Isolated = {
  phone: () => matchMedia('(pointer: coarse)').matches && Math.min(screen.width, screen.height) < 600,
  go({ open, as }) {
    // In the app only the hub's own address opens full page, so there it's always in the hub.
    if (as === 'full' && !inApp) { history.replaceState(null, '', '#/browser/settings'); location.assign(open); return; }
    sessionStorage.setItem('s71.browser.open', open);
    if (/^#\/browser(\/here)?$/.test(location.hash)) route(); else location.hash = '#/browser';
  },
  drop() { S.frames.browser?.remove(); delete S.frames.browser; },
};
function showBrowser() {
  const src = sessionStorage.getItem('s71.browser.open');
  sessionStorage.removeItem('s71.browser.open');
  if (src || S.frames.browser?.dataset.over) Isolated.drop();
  if (src) {
    const f = document.createElement('iframe');
    f.className = 'frame';
    f.title = 'Isolated browser';
    // Not allowed: taking the hub's place in the tab, opening windows, or reading the clipboard.
    f.setAttribute('sandbox', 'allow-scripts allow-same-origin allow-forms');
    f.setAttribute('allow', 'clipboard-write');
    f.src = src;
    $('#main').appendChild(f);
    S.frames.browser = f;
  }
  if (S.frames.browser) showFrame('browser'); else showPage('browser', pageBrowserStart);
}
async function pageBrowserStart(el, pg) {
  el.innerHTML = '<div class="muted" style="padding:24px"><span class="spin"></span> Opening the isolated browser. If its container has to start first, that takes up to a minute.</div>';
  try {
    const r = await api('POST', '/api/browser/show', { mobile: Isolated.phone() });
    if (!pg.dead) Isolated.go(r); // else it waits, and the menu goes back to it
  } catch (e) {
    if (pg.dead) return;
    if (e.data?.setup) { location.replace('#/browser/settings'); return; }
    el.innerHTML = `<h1>Isolated browser</h1><div class="err">${esc(e.message)}</div><div class="row" style="margin-top:12px"><button class="btn primary" id="ibAgain">Try again</button><a class="btn" href="#/browser/settings">Settings</a></div>`;
    $('#ibAgain', el).onclick = () => route();
  }
}
// What the page in the frame says. It's the container's own page, not the one that shows the untrusted browser.
addEventListener('message', (e) => {
  const f = S.frames?.browser;
  if (!f || e.source !== f.contentWindow || e.origin !== new URL(f.src).origin) return;
  switch (e.data?.s71) {
    case 'hello': e.source.postMessage({ s71: 'hub' }, e.origin); break;
    case 'over': f.dataset.over = '1'; break; // closed and wiped: the menu starts a clean one
    case 'again': Isolated.drop(); if (currentKey() === 'browser') route(); break;
    case 'settings': if (currentKey() === 'browser') location.hash = '#/browser/settings'; break;
  }
});

async function pageBrowser(el, pg) {
  let d = await api('GET', '/api/browser');
  let busy = false;
  const ready = () => d.url && d.keySet;
  let found = null; // the container, before it has an address here
  const box = () => ({ dir: 'browser', box: d.container, frame: 'IB_FRAME_ANCESTORS', hub: d.hub });
  const drawSetup = () => {
    const at = $('#ibFind', el), c = found?.container;
    if (!at) return;
    const html = !found ? `<div class="card muted"><span class="spin"></span> Looking for ${esc(d.container)} on this server…</div>`
      : c ? `<div class="card"><b>${esc(d.container)} is on this server${c.running ? '' : ', but stopped'}</b><p class="muted small" style="margin:6px 0 0">${c.at ? `Its address is filled in below: <span class="mono">${esc(c.at)}</span>. Type the password you gave it, and save.` : 'Start it in Unraid, so that its address can be filled in here.'}</p></div>`
        : (found.problem ? `<div class="note">RaidPilot can't look for ${esc(d.container)} itself: ${esc(found.problem)}.</div>` : '') + boxSteps({ ...box(), then: found.problem ? '' : 'Type the same password below, and save.' }, found);
    if (at.dataset.now !== html) { at.innerHTML = html; at.dataset.now = html; wireBox(box(), at); }
    if (c?.at && !$('#ibAddr', el).value) $('#ibAddr', el).value = c.at;
  };
  const look = async () => {
    if (pg.dead || busy || d.url) return;
    try { found = await api('GET', '/api/browser/find'); } catch { return; }
    if (!pg.dead) drawSetup();
  };
  const state = () => (d.up ? '<span class="pill ok">Running</span>' : d.canManage && !d.always ? '<span class="pill">Stopped</span>' : '<span class="pill bad">Not reachable</span>');
  const list = () => d.sessions.map((s) => `<div class="setting"><div class="txt"><b>${esc(s.site || 'Blank page')}</b><span>Opened ${ago(s.created)}${s.mobile ? ' for a phone' : ''}${s.watched ? ', in view now' : ''}. Closes in ${Math.max(1, Math.round(s.left / 60))} min if you don't use it.${s.downloads?.length ? ` ${s.downloads.length} ${s.downloads.length === 1 ? 'download' : 'downloads'}.` : ''}</span></div>
      <button class="btn sm" data-show="${esc(s.id)}">Show</button><button class="btn sm danger" data-close="${esc(s.id)}">Close and wipe</button></div>`).join('');
  const draw = () => {
    if (pg.dead) return;
    const http = location.protocol === 'https:' && /^http:/.test(d.public || d.url);
    el.innerHTML = `<div class="row" style="align-items:flex-start;flex-wrap:wrap;margin-bottom:12px"><div style="flex:1;min-width:240px"><h1>Isolated browser</h1><p class="sub">Opens links you don't trust in a browser on your server, not on this device. Each one starts clean, can't reach your home network, and is wiped when you close it.</p></div>${ready() ? '<a class="btn" href="#/browser">Open the browser</a>' : ''}</div>
      ${ready() ? `<form class="cards" id="ibGo"><div class="setting"><span style="color:var(--muted)">${icon('browser', 22)}</span><input class="inp" id="ibUrl" style="flex:1;min-width:200px" placeholder="Paste a link" aria-label="Link" autocomplete="off" autocapitalize="none" spellcheck="false"><button class="btn primary" id="ibOpen">Open isolated</button></div></form>
      <p class="muted small" style="margin:8px 0 0"><span id="ibState">${state()}</span> ${d.up ? esc(d.version ? 'Firefox ' + d.version : '') : d.canManage && !d.always ? 'It starts when you open the browser, which then takes up to a minute.' : esc(d.problem || '')}</p>
      <div id="ibList"></div>` : d.url ? '<div class="note">Type the container\'s password below, and save.</div>' : '<div id="ibFind"></div>'}
      <h2>Settings</h2>
      <div class="cards">
        <div class="setting"><div class="txt"><b>Address from the hub</b><span>Where the hub reaches the container on your network.</span></div><input class="inp" id="ibAddr" data-ah="isolated" style="max-width:340px" placeholder="http://192.168.1.10:8192" value="${esc(d.url)}" aria-label="Address from the hub"></div>
        <div class="setting"><div class="txt"><b>Password</b><span>The one you set in the container (IB_PASSWORD).${d.keySet ? ' Empty: it stays as it is.' : ''}</span></div><input class="inp" id="ibKey" type="password" autocomplete="new-password" style="max-width:340px" placeholder="${d.keySet ? 'Saved' : ''}" aria-label="The container's password"></div>
        <div class="setting"><div class="txt"><b>Address in the browser</b><span>If you open it at another one, e.g. through Nginx Proxy Manager or Cloudflare. Empty: the address above.</span></div><input class="inp" id="ibPub" data-ah="isolatedPub" style="max-width:340px" placeholder="https://browse.example.com" value="${esc(d.public)}" aria-label="Address in the browser"></div>
        <div class="setting"><div class="txt"><b>Show it</b><span>Inside the hub, with the menu beside it, or in its place. In the phone app it's always inside.</span></div><select class="inp" id="ibAs" style="max-width:340px" aria-label="Show it"><option value="">In the hub</option><option value="full" ${d.openAs === 'full' ? 'selected' : ''}>Full page</option></select></div>
        ${d.canManage ? `<div class="setting"><div class="txt"><b>Keep the container running</b><span>Off: the hub starts it when you open the browser and stops it when nothing has been open for 10 minutes.</span></div><label class="switch"><input type="checkbox" id="ibAlways" ${d.always ? 'checked' : ''} aria-label="Keep the container running"></label></div>` : ''}
      </div>
      <div class="row" style="margin-top:12px"><button class="btn primary" id="ibSave">Save</button></div>
      ${ready() ? `${d.openAs !== 'full' && http ? '<div class="note">This hub is open over https, and a browser won\'t show an http page inside it. Give the isolated browser an https address too, under <b>Address in the browser</b>, or show it full page.</div>' : ''}
      ${d.openAs !== 'full' && !http && !frameSameSite(d.public || d.url) ? '<div class="note">Its address isn\'t on this hub\'s domain, so your browser may not keep its sign-in inside the hub. Give both an address on the same domain, or show it full page.</div>' : ''}
      <h2>From other apps</h2><div class="card"><p class="muted small" style="margin:0">Other pages and apps can send a link here with this address in front of it. The hub shows the link and asks before it opens.</p><p class="mono small" style="margin:8px 0 0;word-break:break-all">${esc(location.origin)}/open#https://example.com/page</p></div>` : ''}`;
    drawList();
    drawSetup();
    const go = $('#ibGo', el);
    if (go) go.onsubmit = async (e) => {
      e.preventDefault();
      const b = $('#ibOpen', el);
      busy = b.disabled = true; b.textContent = d.up ? 'Opening…' : 'Starting…';
      try { Isolated.go(await api('POST', '/api/browser/open', { url: $('#ibUrl', el).value, mobile: Isolated.phone() })); } catch (x) { toast(x.message, 'bad'); }
      busy = b.disabled = false; b.textContent = 'Open isolated';
      if (!pg.dead) refresh();
    };
    $('#ibSave', el).onclick = async () => {
      try {
        const { note } = await api('PUT', '/api/browser/settings', { url: $('#ibAddr', el).value, public: $('#ibPub', el).value, key: $('#ibKey', el).value, openAs: $('#ibAs', el).value, always: !!$('#ibAlways', el)?.checked });
        d = await api('GET', '/api/browser');
        draw();
        if (note) toast('Saved. ' + note, /again|wasn't/.test(note) ? 'bad' : '');
        else if (d.up || !ready() || d.canManage && !d.always) toast('Saved');
        else toast('Saved, but: ' + d.problem, 'bad');
      } catch (x) { toast(x.message, 'bad'); }
    };
  };
  const drawList = () => {
    const box = $('#ibList', el);
    if (!box) return;
    box.innerHTML = d.sessions.length ? `<h2>Open now</h2><div class="cards">${list()}</div>` : '';
    $$('[data-show]', box).forEach((b) => { b.onclick = async () => { try { Isolated.go(await api('POST', `/api/browser/sessions/${b.dataset.show}/enter`)); } catch (x) { toast(x.message, 'bad'); refresh(); } }; });
    $$('[data-close]', box).forEach((b) => { b.onclick = async () => { b.disabled = true; try { await api('DELETE', '/api/browser/sessions/' + b.dataset.close); toast('Closed and wiped'); } catch (x) { toast(x.message, 'bad'); } refresh(); }; });
  };
  // Only the list and the state, so that what's being typed stays.
  const refresh = async () => {
    if (busy) return;
    const n = await api('GET', '/api/browser').catch(() => null);
    if (!n || pg.dead || busy) return;
    d = n; drawList();
    if ($('#ibState', el)) $('#ibState', el).innerHTML = state();
  };
  draw();
  look();
  every(pg, 5000, look);
  every(pg, 10000, refresh);
}
