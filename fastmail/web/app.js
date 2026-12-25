// What xpra/web/s71.js shows, how a link from the mail opens in this browser, and how a tablet's
// touch screen works.
const S71_APP = {
  title: 'Fastmail', main: 'Navigator',
  // Fastmail's desktop layout has room for folders, list and message side by side from 992 points.
  // On a narrower touch screen (a tablet held upright) everything is drawn smaller, so it still has.
  // A little more than that, as Firefox rounds its scale.
  fit: () => (matchMedia('(any-pointer: coarse)').matches ? Math.max(0.65, Math.min(1, window.innerWidth / 1020)) : 1),
};
document.title = S71_APP.title;

(() => {
  'use strict';
  document.head.append(Object.assign(document.createElement('link'), { rel: 'stylesheet', href: 'app.css' }));
  const C = XpraClient.prototype;

  const W = XpraWindow.prototype;
  for (const [o, f] of [[W, 'update_metadata'], [W, 'register_canvas_pointer_events'], [C, '_process_open_url'], [Utilities, 'normalizeWheel']]) {
    if (typeof o[f] !== 'function') throw new Error(`Xpra's client has no ${f} any more: look at fastmail/web/app.js`);
  }

  // The windows are Firefox's: leave its name out of their titles. The extension starts a title with
  // TYPING while the cursor is in a text field of that window (extension/typing.js).
  const TYPING = '\u2063';
  const plain = (win, m) => {
    if (!m || !('title' in m)) return;
    const t = Utilities.s(m.title);
    win.s71typing = t.startsWith(TYPING);
    m.title = t.replaceAll(TYPING, '').replace(/(^| [—–-] )Mozilla Firefox.*$/, '') || S71_APP.title;
    keyboard();
  };
  const meta = W.update_metadata;
  W.update_metadata = function (m, ...a) { plain(this, m); return meta.call(this, m, ...a); };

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

  // ---- wheel and touch. Firefox scrolls one line for each step of a wheel here, not three
  // (s71.cfg), so that touchpads and fingers move a page finely. A mouse wheel sends three steps.
  const wheel = Utilities.normalizeWheel;
  Utilities.normalizeWheel = (e) => {
    const n = wheel(e);
    if (!e.s71finger) { n.pixelX *= 3; n.pixelY *= 3; }
    return n;
  };
  const LINE = 19; // points a page moves for one step
  const STEP = 120; // what Xpra counts as one step

  // On a touch screen the program sees a mouse: a tap is a click, a long press a right click, and a
  // finger that moves scrolls what is under it, with some glide after a flick.
  const pointer = W.register_canvas_pointer_events;
  W.register_canvas_pointer_events = function (canvas) {
    pointer.call(this, canvas);
    canvas.style.touchAction = 'none';
    let f = null, gliding = 0;
    const fire = (type, button = 0) => canvas.dispatchEvent(new MouseEvent(type, {
      clientX: f.x, clientY: f.y, button, buttons: type === 'mousedown' ? (button ? 2 : 1) : 0, bubbles: true, cancelable: true, view: window }));
    const scroll = (at, dx, dy) => {
      const k = STEP / LINE / S71_APP.fit();
      const e = new WheelEvent('wheel', { clientX: at.sx, clientY: at.sy, deltaX: -dx * k, deltaY: -dy * k, bubbles: true, cancelable: true });
      e.s71finger = true;
      canvas.dispatchEvent(e);
    };
    const stop = () => { cancelAnimationFrame(gliding); gliding = 0; };
    const point = (e) => [...e.changedTouches].find((t) => t.identifier === f?.id);
    const on = (type, fn) => canvas.addEventListener(type, (e) => { e.preventDefault(); fn(e); }, { passive: false });

    on('touchstart', (e) => {
      const glided = gliding;
      stop();
      clearTimeout(f?.hold);
      if (e.touches.length > 1) { f = null; return; } // two fingers do nothing
      const t = e.changedTouches[0];
      f = { id: t.identifier, x: t.clientX, y: t.clientY, sx: t.clientX, sy: t.clientY, way: '', vx: 0, vy: 0, at: e.timeStamp, caught: !!glided, held: false };
      f.hold = setTimeout(() => { // a long press
        if (f.caught || f.way) return;
        f.held = true;
        for (const type of ['mousemove', 'mousedown', 'mouseup']) fire(type, 2);
      }, 500);
    });
    on('touchmove', (e) => {
      const t = point(e);
      if (!t) return;
      let dx = t.clientX - f.x, dy = t.clientY - f.y;
      if (!f.way) {
        if (Math.hypot(dx, dy) < (f.held ? 24 : 8)) return;
        clearTimeout(f.hold);
        f.way = Math.abs(dy) >= Math.abs(dx) ? 'y' : 'x'; // straight up and down, or sideways
      }
      const dt = Math.max(1, e.timeStamp - f.at);
      if (f.way === 'y') dx = 0; else dy = 0;
      f.vx = 0.6 * f.vx + 0.4 * dx / dt; f.vy = 0.6 * f.vy + 0.4 * dy / dt;
      f.x = t.clientX; f.y = t.clientY; f.at = e.timeStamp;
      scroll(f, dx, dy);
    });
    on('touchend', (e) => {
      if (!point(e)) return;
      clearTimeout(f.hold);
      if (!f.way) {
        if (!f.held && !f.caught) { // one that only stopped the glide isn't a tap
          for (const type of ['mousemove', 'mousedown', 'mouseup']) fire(type);
          tapped();
        }
      } else if (e.timeStamp - f.at < 100 && Math.hypot(f.vx, f.vy) > 0.3) {
        let { vx, vy } = f, last = performance.now();
        const at = f;
        const move = (now) => {
          const dt = Math.min(50, now - last);
          last = now;
          scroll(at, vx * dt, vy * dt);
          const slower = 0.95 ** (dt / 16);
          vx *= slower; vy *= slower;
          gliding = Math.hypot(vx, vy) > 0.05 ? requestAnimationFrame(move) : 0;
        };
        gliding = requestAnimationFrame(move);
      }
      f = null;
    });
    on('touchcancel', () => { clearTimeout(f?.hold); f = null; });
  };

  // The device's own keyboard (the button is s71.js's) opens when a tap lands in a text field, and
  // closes when one leaves it. Not without a tap: the mail may put its cursor in a field by itself.
  let tap = 0;
  function tapped() {
    tap = Date.now();
    setTimeout(keyboard, 600);
  }
  function keyboard() {
    const button = document.getElementById('s71-keyboard'), keys = document.getElementById('s71-keys');
    if (!button || Date.now() - tap > 2000) return;
    const want = !!client.id_to_window[client.focused_wid]?.s71typing;
    if (want !== (document.activeElement === keys)) button.click();
  }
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
