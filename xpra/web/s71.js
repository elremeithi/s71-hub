// Makes Xpra's HTML5 client look like an app instead of a remote desktop. build-xpra.sh loads
// this after Xpra's own scripts and app.js, which names the program: S71_APP.title, and S71_APP.main,
// the window class of its main window (and S71_APP.fit, in place of the one below). It only changes
// how windows are placed and drawn:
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

  const meta = W.set_metadata_safe;
  W.set_metadata_safe = function (m) {
    meta.call(this, m);
    if (this.wid === main && this.title) document.title = this.title;
  };
})();
