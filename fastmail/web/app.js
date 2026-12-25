// What xpra/web/s71.js shows, and how a link from the mail opens in this browser.
const S71_APP = { title: 'Fastmail', main: 'Navigator' };
document.title = S71_APP.title;

(() => {
  'use strict';
  document.head.append(Object.assign(document.createElement('link'), { rel: 'stylesheet', href: 'app.css' }));
  const C = XpraClient.prototype;

  // The windows are Firefox's: leave its name out of their titles.
  const plain = (m) => { if (m && 'title' in m) m.title = Utilities.s(m.title).replace(/(^| [—–-] )Mozilla Firefox.*$/, '') || S71_APP.title; };
  const W = XpraWindow.prototype, meta = W.update_metadata;
  if (typeof meta !== 'function') throw new Error('Xpra\'s client has no update_metadata any more: look at fastmail/web/app.js');
  W.update_metadata = function (m, ...a) { plain(m); return meta.call(this, m, ...a); };

  // A link to another site, clicked in the mail. It never loaded on the server. Here it opens like
  // any link: in a new tab, without a way back to this page. If the browser holds that back, this
  // page says where the link goes and leaves the click to the person.
  C._process_open_url = function (packet) {
    let u;
    try { u = new URL(String(packet[1])); } catch { return; }
    if (u.protocol !== 'https:' && u.protocol !== 'http:') return;
    const tab = window.open('about:blank', '_blank');
    if (!tab || tab.closed) { ask(u); return; }
    tab.opener = null;
    tab.location.replace(u.href);
  };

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
