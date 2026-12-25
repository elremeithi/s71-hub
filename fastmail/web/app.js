// What xpra/web/s71.js shows, and how a link from the mail opens in this browser.
const S71_APP = {
  title: 'Fastmail', main: 'Navigator', touch: true,
  // Fastmail's desktop layout has room for folders, list and message side by side from 992 points.
  // On a narrower touch screen (a tablet held upright) everything is drawn smaller, so it still has.
  // A little more than that, as Firefox rounds its scale.
  fit: () => (matchMedia('(any-pointer: coarse)').matches ? Math.max(0.65, Math.min(1, window.innerWidth / 1020)) : 1),
};
document.title = S71_APP.title;

(() => {
  'use strict';
  document.head.append(Object.assign(document.createElement('link'), { rel: 'stylesheet', href: 'app.css' }));
  const C = XpraClient.prototype, W = XpraWindow.prototype;

  for (const [o, f] of [[W, 'update_metadata'], [C, '_process_open_url']]) {
    if (typeof o[f] !== 'function') throw new Error(`Xpra's client has no ${f} any more: look at fastmail/web/app.js`);
  }

  // The windows are Firefox's: leave its name out of their titles.
  const meta = W.update_metadata;
  W.update_metadata = function (m, ...a) {
    if (m && 'title' in m) m.title = Utilities.s(m.title).replace(/(^| [—–-] )Mozilla Firefox.*$/, '') || S71_APP.title;
    return meta.call(this, m, ...a);
  };

  // A link to another site, clicked in the mail. It never loaded on the server. Here it opens like
  // any link: in a new tab, without a way back to this page. If the browser holds that back, this
  // page says where the link goes and leaves the click to the person.
  C._process_open_url = function (packet) {
    let u;
    try { u = new URL(String(packet[1])); } catch { return; }
    if (u.protocol !== 'https:' && u.protocol !== 'http:') return;
    const tab = window.open(u.href, '_blank');
    if (!tab || tab.closed) { ask(u); return; }
    tab.opener = null; // before anything of the other site runs
  };

  // With the keyboard open the page gets smaller, so that what is being written stays in view.
  document.querySelector('meta[name=viewport]').content += ', viewport-fit=cover, interactive-widget=resizes-content';

  let box = null;
  function ask(u) {
    box?.remove();
    box = document.createElement('div');
    box.id = 's71-link';
    box.setAttribute('role', 'dialog');
    box.setAttribute('aria-label', 'Open a link');
    const text = document.createElement('p'), site = document.createElement('b'), full = document.createElement('span');
    site.textContent = u.host; // names in other scripts show as xn--…, so none can pass for another
    text.append('This link goes to ', site);
    full.textContent = full.title = u.href;
    const open = document.createElement('a'), copy = document.createElement('button'), close = document.createElement('button');
    open.textContent = 'Open'; open.href = u.href; open.target = '_blank'; open.rel = 'noopener noreferrer';
    copy.type = close.type = 'button';
    copy.textContent = 'Copy'; close.textContent = 'Close';
    const done = () => { box?.remove(); box = null; };
    open.onclick = () => setTimeout(done);
    close.onclick = done;
    copy.onclick = async () => {
      try { await navigator.clipboard.writeText(u.href); } catch { // plain http has no clipboard for pages
        const t = document.createElement('textarea');
        t.value = u.href; box.append(t); t.select(); document.execCommand('copy'); t.remove();
      }
      copy.textContent = 'Copied';
    };
    const row = document.createElement('div');
    row.append(open, copy, close);
    box.append(text, full, row);
    for (const t of ['keydown', 'keyup', 'keypress', 'pointerdown', 'mousedown', 'mouseup', 'click', 'wheel', 'touchstart', 'copy']) box.addEventListener(t, (e) => e.stopPropagation());
    document.body.append(box);
    open.focus();
  }
})();
