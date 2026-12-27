'use strict';
// ArrDeck as an app of its own: the few hub helpers arrdeck.js uses, with addresses under the
// app's place in the hub (window.ArrDeckBase, e.g. /app/arrdeck).
(() => {
  const B = window.ArrDeckBase || '';
  const $ = (s, el = document) => el.querySelector(s);
  const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
  async function api(method, path, body, raw) {
    const opt = { method, headers: { 'X-S71': '1' }, credentials: 'same-origin' };
    if (raw !== undefined) opt.body = raw;
    else if (body !== undefined) { opt.headers['Content-Type'] = 'application/json'; opt.body = JSON.stringify(body); }
    // service calls already carry the app's place (they share it with poster addresses)
    const r = await fetch(B && path.startsWith(B + '/') ? path : B + path, opt);
    if (r.status === 401) { (window.top || window).location.href = '/login?next=' + encodeURIComponent((window.top || window).location.pathname + (window.top || window).location.hash); throw new Error('Signed out'); }
    const j = await r.json().catch(() => ({}));
    if (!r.ok) throw new Error(j.error || 'HTTP ' + r.status);
    return j;
  }
  function toast(msg, kind = '') {
    const d = document.createElement('div');
    d.className = kind; d.textContent = msg;
    $('#toast').appendChild(d);
    setTimeout(() => d.remove(), kind === 'bad' ? 7000 : 3500);
  }
  // Every dialog has an X at the top right, which does what its Cancel button does. Some dialogs draw themselves
  // again: then it's put back.
  function dialogX(el) {
    const put = () => {
      if (el.querySelector(':scope > .dlg-x')) return;
      el.insertAdjacentHTML('afterbegin', '<div class="dlg-x"><button type="button" data-close aria-label="Close" title="Close"><svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" aria-hidden="true"><path d="M6 6l12 12M18 6 6 18"/></svg></button></div>');
    };
    put();
    new MutationObserver(put).observe(el, { childList: true });
  }
  function dialog(html, { wide = false } = {}) {
    const bd = document.createElement('div');
    bd.className = 'backdrop';
    bd.innerHTML = `<div class="dialog ${wide ? 'wide' : ''}" role="dialog">${html}</div>`;
    const close = () => bd.remove();
    bd.addEventListener('click', (e) => { if (e.target === bd || e.target.closest('[data-close]')) close(); });
    $('#dlg').appendChild(bd);
    dialogX(bd.firstChild);
    return { el: bd.firstChild, close };
  }
  function confirmBox(title, text, ok = 'OK', danger = false) {
    return new Promise((res) => {
      const d = dialog(`<div class="body"><h3>${esc(title)}</h3><p class="muted">${text}</p></div><div class="foot"><button class="btn primary ${danger ? 'danger' : ''}" data-ok>${esc(ok)}</button><button class="btn" data-close>Cancel</button></div>`);
      $('[data-ok]', d.el).onclick = () => { d.close(); res(true); };
      d.el.parentNode.addEventListener('click', (e) => { if (e.target.closest('[data-close]') || e.target === d.el.parentNode) res(false); });
    });
  }
  document.addEventListener('keydown', (e) => {
    if (e.key !== 'Escape') return;
    const top = [...document.querySelectorAll('#dlg .backdrop')].pop();
    if (top) { const c = top.querySelector('[data-close]'); if (c) c.click(); else top.remove(); }
  });
  Object.assign(window, { hubApi: api, hubToast: toast, hubDialog: dialog, hubConfirm: confirmBox });
  // Errors show on the page (and in ArrDeck's log in the hub), never a blank page.
  const fail = (what) => {
    const el = $('#main');
    el.innerHTML = `<div class="err">ArrDeck didn't load: ${esc(what)}. Try reloading (Ctrl+F5); if it stays, see Logs → ArrDeck.</div>`;
    fetch(B + '/api/arrdeck/client-error', { method: 'POST', headers: { 'X-S71': '1', 'Content-Type': 'application/json' }, body: JSON.stringify({ error: String(what), agent: navigator.userAgent }) }).catch(() => {});
  };
  window.addEventListener('error', (e) => { if (e.message && !window.ArrDeckReady) fail(e.message); });
  window.addEventListener('unhandledrejection', (e) => { if (!window.ArrDeckReady) fail(e.reason?.message || e.reason); });
  window.arrDeckStart = () => {
    if (!window.ArrDeck) return fail("its script didn't load");
    Promise.resolve().then(() => window.ArrDeck.mount($('#main'))).then(() => { window.ArrDeckReady = true; }).catch((e) => fail(e.message || e));
  };
})();
