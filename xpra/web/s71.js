// Makes Xpra's HTML5 client look like an app instead of a remote desktop. build-xpra.sh loads
// this after Xpra's own scripts and app.js, which names the program: S71_APP.title, and S71_APP.main,
// the window class of its main window (and S71_APP.fit, in place of the one below, and
// S71_APP.touch). It changes how windows are placed and drawn, and how touch works:
//  - the main window has no frame, fills the page and follows its size;
//  - other windows (writing, settings, dialogs) keep a title bar, and fill a phone's screen;
//  - on a sharp ("retina", phone) screen the program draws at that screen's full resolution.
(() => {
  'use strict';
  const phone = () => Math.min(window.innerWidth, window.innerHeight) < 600;
  // The program draws one dot per screen dot, and is told to draw everything this much larger.
  const scale = Math.max(1, Math.min(3, Math.round((window.devicePixelRatio || 1) * 4) / 4));
  // Its dialogs need about 540 points across. On a phone everything is drawn smaller to fit.
  const fit = S71_APP.fit || (() => Math.max(0.7, Math.min(1, window.innerWidth / 540)));
  let main = 0; // the main window's id

  const C = XpraClient.prototype, W = XpraWindow.prototype;

  const init = C.init;
  C.init = function (...a) {
    this.scale = scale;
    document.documentElement.style.setProperty('--s71-scale', scale);
    if (matchMedia('(pointer: coarse)').matches) touchKeyboard(this);
    return init.apply(this, a);
  };
  C._get_DPI = () => Math.round(96 * scale * fit());
  const caps = C._get_display_caps;
  C._get_display_caps = function () {
    this.desktop_width = this.container.clientWidth; // as scaled above, not as first measured
    this.desktop_height = this.container.clientHeight;
    return { ...caps.call(this), dpi: this._get_DPI() }; // one number: the server ignores {x, y} for fonts
  };

  const decorate = W._set_decorated;
  W._set_decorated = function (on) {
    return decorate.call(this, on && this.wid !== main);
  };

  // The main window fills the page, so it stays under the others: a message being written would
  // otherwise vanish behind it. Minimised windows wait as buttons at the bottom of the page.
  const zindex = W.update_zindex;
  W.update_zindex = function () {
    if (this.wid === main && !this.override_redirect) this.div.style.zIndex = 100;
    else zindex.call(this);
  };
  const waiting = document.createElement('div');
  waiting.id = 's71-waiting';
  const minimize = W.set_minimized;
  W.set_minimized = function (on) {
    minimize.call(this, on);
    this.s71button?.remove();
    if (!on) return;
    const b = this.s71button = document.createElement('button');
    b.type = 'button';
    b.textContent = this.title || 'Window';
    b.onclick = () => this.toggle_minimized();
    if (!waiting.isConnected) document.body.append(waiting);
    waiting.append(b);
  };
  const destroy = W.destroy;
  W.destroy = function () {
    this.s71button?.remove();
    return destroy.call(this);
  };

  const create = C._new_window;
  C._new_window = function (wid, x, y, w, h, metadata, popup, props) {
    const cls = (metadata['class-instance'] || [])[0], type = metadata['window-type'] || [];
    if (!popup && cls === S71_APP.main && type.includes('NORMAL') && !metadata['transient-for'] && !this.id_to_window[main]) main = wid;
    if (!popup && wid !== main) { // a first size that fits the page
      w = Math.min(w, Math.round(this.desktop_width * 0.94));
      h = Math.min(h, Math.round(this.desktop_height * 0.86));
    }
    create.call(this, wid, x, y, w, h, metadata, popup, props);
    const win = this.id_to_window[wid];
    if (!win || popup) return;
    if (wid === main) win.div.classList.add('s71-main');
    if (wid === main || (phone() && win.resizable)) win.set_maximized(true);
    else if (win.decorated) {
      // Xpra moves a new window down by its title bar's height, also when the page was only loaded
      // again: each reload moved it further. This also keeps all of a new window on the page.
      win.y = Math.max(win.topoffset, Math.min(y, this.desktop_height - win.h - win.bottomoffset));
      win.x = Math.max(win.leftoffset, Math.min(x, this.desktop_width - win.w - win.rightoffset));
      win.updateCSSGeometry();
      win.geometry_cb(win);
    }
    if (wid === main) document.title = win.title || S71_APP.title;
  };

  // Xpra warns that the virtual screen's size in millimetres is off. Nothing here uses that.
  const notice = C._process_notify_show;
  C._process_notify_show = function (packet) {
    if (Utilities.s(packet[6]) !== 'DPI Issue') notice.call(this, packet);
  };

  // A touch screen has no keys, and Xpra's own drawn keyboard has only Latin letters and no
  // suggestions. This button brings up the device's own keyboard instead: what it writes into a
  // hidden box is passed on as key presses, corrections included.
  function touchKeyboard(client) {
    const box = document.createElement('textarea'), btn = document.createElement('button');
    box.id = 's71-keys'; box.autocapitalize = 'sentences'; box.setAttribute('aria-hidden', 'true'); box.tabIndex = -1;
    btn.id = 's71-keyboard'; btn.type = 'button'; btn.title = 'Keyboard'; btn.setAttribute('aria-label', 'Keyboard'); btn.textContent = '\u2328';
    document.body.append(box, btn);
    const START = ' '.repeat(8); // something to delete, so that Backspace is noticed
    let was = START;
    const reset = () => { box.value = was = START; };
    const press = (key, string) => {
      if (!client.focused_wid) return;
      const props = { modifiers: [], keyval: 0, string, keycode: string.codePointAt(0) || 0, group: 0 };
      for (const down of [true, false]) client.send([PACKET_TYPES.keyboard_event, client.focused_wid, key, down, props]);
    };
    reset();
    btn.addEventListener('pointerdown', (e) => e.preventDefault()); // keep the focus where it is
    btn.addEventListener('click', () => {
      const show = document.activeElement !== box;
      client.capture_keyboard = !show;
      if (show) { reset(); box.focus(); } else box.blur();
    });
    box.addEventListener('blur', () => { client.capture_keyboard = true; });
    for (const t of ['keydown', 'keyup', 'keypress']) box.addEventListener(t, (e) => e.stopPropagation());
    box.addEventListener('input', (e) => {
      const a = Array.from(was), b = Array.from(box.value);
      let same = 0;
      while (same < a.length && same < b.length && a[same] === b[same]) same++;
      for (let i = same; i < a.length; i++) press('BackSpace', '\b');
      for (const ch of b.slice(same)) ch === '\n' ? press('Return', '\r') : press(CHAR_TO_NAME[ch] || ch, ch);
      was = box.value;
      if (!e.isComposing && (was.length < 4 || was.length > 400 || was.endsWith('\n'))) reset();
    });
  }

  // ---- wheel, touch and a touch screen's keyboard, for the programs with S71_APP.touch (Firefox)
  if (S71_APP.touch) {
    for (const [o, f] of [[W, 'update_metadata'], [W, 'register_canvas_pointer_events'], [Utilities, 'normalizeWheel']]) {
      if (typeof o[f] !== 'function') throw new Error(`Xpra's client has no ${f} any more: look at xpra/web/s71.js`);
    }
    // Firefox scrolls 18 of the screen's pixels for each step of a wheel here (their s71.cfg), and
    // Xpra sends a step for each 120 it's told of. So the page moves as far as this browser would
    // move one: exactly with a finger, and finely with a touchpad. With Ctrl a step zooms.
    const wheel = Utilities.normalizeWheel;
    Utilities.normalizeWheel = (e) => {
      const n = wheel(e), k = e.ctrlKey ? 1 : client.scale * 120 / 18;
      n.pixelX *= k; n.pixelY *= k;
      return n;
    };

    // On a touch screen the program sees a mouse: a tap is a click, a long press a right click, and a
    // finger that moves scrolls what is under it, with some glide after a flick.
    const pointer = W.register_canvas_pointer_events;
    W.register_canvas_pointer_events = function (canvas) {
      pointer.call(this, canvas);
      canvas.style.touchAction = 'none';
      let f = null, gliding = 0, pinch = 0;
      const apart = (e) => Math.hypot(e.touches[0].clientX - e.touches[1].clientX, e.touches[0].clientY - e.touches[1].clientY);
      const fire = (type, button = 0) => canvas.dispatchEvent(new MouseEvent(type, {
        clientX: f.x, clientY: f.y, button, buttons: type === 'mousedown' ? (button ? 2 : 1) : 0, bubbles: true, cancelable: true, view: window }));
      const scroll = (at, dx, dy) => canvas.dispatchEvent(new WheelEvent('wheel', { clientX: at.sx, clientY: at.sy, deltaX: -dx, deltaY: -dy, bubbles: true, cancelable: true }));
      const stop = () => { cancelAnimationFrame(gliding); gliding = 0; };
      const point = (e) => [...e.changedTouches].find((t) => t.identifier === f?.id);
      const on = (type, fn) => canvas.addEventListener(type, (e) => { e.preventDefault(); fn(e); }, { passive: false });

      on('touchstart', (e) => {
        const glided = gliding;
        stop();
        clearTimeout(f?.hold);
        if (e.touches.length > 1) { f = null; pinch = e.touches.length === 2 ? apart(e) : 0; return; }
        const t = e.changedTouches[0];
        f = { id: t.identifier, x: t.clientX, y: t.clientY, sx: t.clientX, sy: t.clientY, way: '', vx: 0, vy: 0, at: e.timeStamp, caught: !!glided, held: false };
        f.hold = setTimeout(() => { // a long press
          if (f.caught || f.way) return;
          f.held = true;
          for (const type of ['mousemove', 'mousedown', 'mouseup']) fire(type, 2);
        }, 500);
      });
      on('touchmove', (e) => {
        if (pinch && e.touches.length === 2) { // zooms, a step at a time, like Ctrl and the wheel
          const now = apart(e), more = now / pinch;
          if (more < 1.18 && more > 1 / 1.18) return;
          pinch = now;
          canvas.dispatchEvent(new WheelEvent('wheel', { clientX: e.touches[0].clientX, clientY: e.touches[0].clientY, deltaY: more > 1 ? -120 : 120, ctrlKey: true, bubbles: true, cancelable: true }));
          return;
        }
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
        if (e.touches.length < 2) pinch = 0;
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
      on('touchcancel', () => { clearTimeout(f?.hold); f = null; pinch = 0; });
    };

    // A window's title starts with this mark while the cursor is in a text field in it (Fastmail's
    // extension, the isolated browser's s71.cfg). It's taken off again here. The device's own keyboard
    // opens when a tap lands in such a field, and closes when one leaves it. Not without a tap: a
    // page may put its cursor in a field by itself.
    const TYPING = '\u2063';
    const title = W.update_metadata;
    W.update_metadata = function (m, ...a) {
      if (m && 'title' in m) {
        const t = Utilities.s(m.title);
        this.s71typing = t.startsWith(TYPING);
        m.title = t.replaceAll(TYPING, '') || S71_APP.title;
        keyboard();
      }
      return title.call(this, m, ...a);
    };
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
  }

  const meta = W.set_metadata_safe;
  W.set_metadata_safe = function (m) {
    meta.call(this, m);
    if (this.wid === main && this.title) document.title = this.title;
  };
})();
