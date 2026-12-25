'use strict';
// Another page or app sent a link here for the isolated browser: /open#https://example.com/…
// Any site can link to this page, so it only shows the link and asks. The part after # never
// reaches a server log; /open?url=… works too, for apps that can't make the other.
const $ = (s) => document.querySelector(s);
const el = (tag, text, more = {}) => Object.assign(document.createElement(tag), { textContent: text, ...more });
const body = $('#body');
const onPhone = matchMedia('(pointer: coarse)').matches && Math.min(screen.width, screen.height) < 600; // as in browser.js
const err = (msg) => $('#err').replaceChildren(...(msg ? [el('div', msg, { className: 'err' })] : []));
const ask = (method, path, data) => fetch(path, { method, headers: { 'Content-Type': 'application/json', 'X-S71': '1' }, credentials: 'same-origin', body: data && JSON.stringify(data) })
  .then(async (r) => ({ r, j: await r.json().catch(() => ({})) }));

function sent() {
  let s = location.hash.slice(1);
  // The link may be written as it is, or encoded. Decoding one that isn't would change it.
  if (/^https?%3a/i.test(s)) { try { s = decodeURIComponent(s); } catch {} }
  if (!s) {
    s = new URLSearchParams(location.search).get('url') || '';
    if (s) history.replaceState(null, '', '/open#' + encodeURIComponent(s));
  }
  return s.trim();
}

function show() {
  err('');
  const link = sent();
  let u = null;
  try { u = new URL(link); } catch {}
  if (!u || !/^https?:$/.test(u.protocol)) {
    body.replaceChildren(el('p', link ? 'Only http and https links can be opened here.' : 'No link came with this address.', { className: 'muted' }), el('a', 'Open the hub', { className: 'btn wide', href: '/#/browser', style: 'display:grid;place-items:center' }));
    return;
  }
  const box = el('div', '', { className: 'note' });
  const full = el('div', u.href, { className: 'small mono', style: 'word-break:break-all;max-height:140px;overflow:auto;margin-top:4px' });
  box.append(el('b', u.hostname, { style: 'color:#fff;font-size:16px;word-break:break-all' }), full);
  const go = el('button', 'Open it isolated', { className: 'btn primary', style: 'flex:1;height:36px', disabled: true });
  const no = el('button', 'Don\'t open', { className: 'btn', style: 'flex:1;height:36px' });
  const row = el('div', '', { style: 'display:flex;gap:8px' });
  row.append(go, no);
  body.replaceChildren(el('p', 'Open this link in a clean browser on your server?', { className: 'muted' }), box,
    el('p', 'It can\'t reach your home network and is wiped when you close it. What you type there still goes to that site.', { className: 'dim small' }), row);
  // A page that gets you to double-click could bring this one up between the two clicks.
  const arm = () => { go.disabled = true; clearTimeout(arm.t); arm.t = setTimeout(() => { go.disabled = document.hidden; }, 700); };
  addEventListener('focus', arm); document.addEventListener('visibilitychange', arm); arm();
  no.onclick = () => { if (history.length > 1) history.back(); else location.replace('/'); setTimeout(() => close(), 300); };
  go.onclick = async (e) => {
    if (!e.isTrusted) return;
    err(''); go.disabled = no.disabled = true; go.textContent = 'Starting…';
    try {
      const { r, j } = await ask('POST', '/api/browser/open', { url: u.href, mobile: onPhone });
      if (r.status === 401) return signIn();
      if (r.ok) {
        if (j.as === 'full' && !/ S71HubApp\//.test(navigator.userAgent)) { location.replace(j.open); return; }
        sessionStorage.setItem('s71.browser.open', j.open);
        location.replace('/#/browser');
        return;
      }
      err(j.error || 'That didn\'t work');
      if (j.full) $('#err').append(el('a', 'See which are open', { href: '/#/browser/settings' }));
    } catch (x) { err(x.message); }
    go.textContent = 'Open it isolated'; go.disabled = no.disabled = false;
  };
}
function signIn() {
  body.replaceChildren(el('p', 'Sign in to the hub first. The link waits here.', { className: 'muted' }),
    el('a', 'Sign in', { className: 'btn primary wide', href: '/login?next=' + encodeURIComponent('/open' + location.hash), style: 'display:grid;place-items:center' }));
}
(async () => {
  sent();
  const { r, j } = await ask('GET', '/api/me');
  if (r.status === 401) return signIn();
  if (r.ok && !j.browser?.enabled) {
    body.replaceChildren(el('p', 'The isolated browser is off. Switch it on in the hub under Settings, Services.', { className: 'muted' }), el('a', 'Open Settings', { className: 'btn wide', href: '/#/settings', style: 'display:grid;place-items:center' }));
    return;
  }
  show();
  addEventListener('hashchange', show);
})().catch((e) => err(e.message));
