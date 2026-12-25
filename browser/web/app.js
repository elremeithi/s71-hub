// The isolated browser in Xpra's page. Everything Xpra sends here comes from the untrusted side,
// so what it could use to reach this computer is taken out: opening links, sending files,
// notifications, and the clipboard, which only moves when the person says so. This page itself
// runs in a frame with an origin of its own (see clientPolicy in browser/server/web.go) and talks
// to the page around it only with messages.
const S71_APP = { title: 'Isolated browser', main: 'Navigator', touch: true };
// A session for a phone (server/mobile.go) is as wide as the phone, like a browser on it.
if (new URLSearchParams(location.search).has('mobile')) S71_APP.fit = () => 1;
document.title = S71_APP.title;

(() => {
  'use strict';
  const C = XpraClient.prototype;
  const tell = (what, more) => parent.postMessage({ s71: what, ...more }, '*'); // to a frame that only ever is the session's page
  const nothing = () => {};

  // ---- what the other side can't ask for
  for (const f of ['_process_open_url', '_process_send_file', '_process_send_file_chunk', '_process_ack_file_chunk', '_process_notify_show',
    '_process_notify_close', '_process_control', '_process_setting_change', '_process_bell', '_process_sound_data', '_process_challenge',
    '_process_clipboard_request', 'send_file', 'may_set_clipboard', 'read_clipboard', 'read_clipboard_text', 'read_clipboard_data']) {
    if (typeof C[f] !== 'function') throw new Error('Xpra\'s client has no ' + f + ' any more: look at browser/web/app.js');
    C[f] = nothing;
  }
  C._poll_clipboard = () => false;

  // ---- text from this computer goes there only when it is pasted
  let pasted = '';
  const paste = (client, text) => {
    pasted = String(text).slice(0, 1000000);
    client.send_clipboard_token(pasted, [TEXT_PLAIN]);
  };
  C.init_clipboard = function () {
    addEventListener('paste', (e) => {
      e.preventDefault();
      const text = e.clipboardData?.getData('text/plain');
      if (text) paste(this, text);
    });
  };
  C._process_clipboard_request = function (packet) {
    this.send_clipboard_string(packet[1], packet[2], packet[2] === 'CLIPBOARD' ? pasted : '');
  };

  // ---- text copied there waits in the page's bar until "Copy" is pressed
  C._process_clipboard_token = function (packet) {
    const items = packet[2]?.data || {};
    const type = [TEXT_PLAIN, UTF8_STRING, 'STRING', 'TEXT'].find((t) => Object.hasOwn(items, t));
    if (packet[1] !== 'CLIPBOARD' || !type) return;
    const [, , , data] = items[type];
    const text = typeof data === 'string' ? data : new TextDecoder().decode(data);
    if (text && text !== pasted) tell('copied', { text: text.slice(0, 1000000) });
  };

  // ---- the page around it: a paste from its bar, and that someone is there
  const init = C.init;
  C.init = function (...a) {
    addEventListener('message', (e) => {
      if (e.source !== parent || e.data?.s71 !== 'paste' || !this.connected) return;
      paste(this, e.data.text);
      const props = { modifiers: ['control'], keyval: 118, string: 'v', keycode: 86, group: 0 };
      setTimeout(() => { for (const down of [true, false]) this.send([PACKET_TYPES.keyboard_event, this.focused_wid, 'v', down, props]); }, 150);
    });
    return init.apply(this, a);
  };
  let last = 0;
  for (const t of ['keydown', 'pointerdown', 'wheel']) {
    addEventListener(t, () => { if (Date.now() - last > 20000) { last = Date.now(); tell('used'); } }, { capture: true, passive: true });
  }
  const hello = C._process_hello;
  C._process_hello = function (packet) { tell('connected'); return hello.call(this, packet); };

  // It tries again a few times by itself; meanwhile the page around it looks whether there is still something to connect to.
  const again = C.do_reconnect;
  C.do_reconnect = function () { tell('lost'); return again.call(this); };

  // ---- workers. A page with an origin of its own can't start one from a file; one that loads
  // the file itself works the same.
  const Base = window.Worker;
  window.Worker = class extends Base {
    constructor(file) {
      const url = new URL(file, location.href).href;
      const code = `{ const load = importScripts, at = ${JSON.stringify(url)};
        self.importScripts = (...f) => load(...f.map((x) => new URL(x, at).href)); load(at); }`;
      super(URL.createObjectURL(new Blob([code], { type: 'text/javascript' })));
    }
  };
})();
