'use strict';
// The page around an isolated browser: its bar, and the frame that shows it. What the frame says
// comes from the untrusted side: it's only ever shown as text, and nothing it says does more
// than fill the bar.
const $ = (s) => document.querySelector(s);
const id = location.pathname.split('/')[2];
if (location.search) history.replaceState(null, '', location.pathname);
// A phone's screen gets a browser that shows pages as a phone does (the hub decides the same way).
const phone = matchMedia('(pointer: coarse)').matches && Math.min(screen.width, screen.height) < 600;
let frame = null, gone = false, inHub = false, copied = '', shown = '', warned = false, problem = '', met = false;

const api = async (method, path = '') => {
  const r = await fetch('/api/sessions/' + id + path, { method, headers: { 'X-S71': '1' } });
  if (r.status === 401) {
    if (inHub) over('Not signed in any more', 'The browser\'s container was started again, or its password changed.', 'Open it again', () => hub('again'));
    else over('Sign in again', 'This browser is no longer signed in here.', 'Sign in', () => { location.href = '/'; });
    throw new Error('signed out');
  }
  const j = await r.json().catch(() => ({}));
  if (!r.ok) throw Object.assign(new Error(j.error || 'That didn\'t work.'), { code: r.status });
  return j;
};

// The page around this one, when it's RaidPilot. Only pages named in IB_FRAME_ANCESTORS can be.
const hub = (what) => { if (parent !== window) parent.postMessage({ s71: what }, '*'); }; // says nothing worth hiding
$('#hub').onclick = () => hub('settings');

// over covers the browser with a message and a button.
function over(what, why, button, go) {
  $('#cover').hidden = false;
  $('#what').textContent = what;
  $('#why').textContent = why;
  $('#again').hidden = !button;
  $('#again').textContent = button || '';
  $('#again').onclick = go;
}
function ended() {
  gone = true;
  hub('over');
  frame?.remove();
  frame = null;
  drop('');
  for (const b of ['#copied', '#paste', '#close']) $(b).hidden = true;
  $('#note').textContent = '';
  over('Closed and wiped', 'Nothing of that session is left on the server, except finished downloads.', 'Open a clean browser', async () => {
    if (inHub) { hub('again'); return; } // which may have to start the container first
    try {
      const r = await fetch('/api/sessions', { method: 'POST', headers: { 'X-S71': '1' }, body: JSON.stringify({ mobile: phone }) }), j = await r.json();
      if (!r.ok) throw new Error(j.error);
      location.href = j.page;
    } catch (e) { over('That didn\'t work', e.message, 'Try again', () => { location.href = '/'; }); }
  });
}
function start({ screen, mobile }) {
  frame?.remove();
  frame = document.createElement('iframe');
  frame.title = 'The isolated browser';
  frame.setAttribute('sandbox', 'allow-scripts');
  frame.src = screen + (mobile ? '?mobile' : '');
  $('#stage').append(frame);
}

// ---------- the small window under the bar
function drop(name, ...parts) {
  shown = name;
  $('#drop').hidden = !name;
  $('#drop').replaceChildren(...parts);
}
const el = (tag, text, more = {}) => Object.assign(document.createElement(tag), { textContent: text, ...more });
const foot = (...b) => { const d = el('div', ''); d.className = 'foot'; d.append(...b); return d; };
const close = () => el('button', 'Close', { onclick: () => drop('') });

$('#copied').onclick = () => {
  if (shown === 'copied') return drop('');
  const n = copied.length, box = el('pre', copied.slice(0, 2000) + (n > 2000 ? '…' : ''));
  const done = () => { copied = ''; $('#copied').hidden = true; drop(''); };
  const copy = el('button', 'Copy to this device', { className: 'main', onclick: async () => {
    try { await navigator.clipboard.writeText(copied); } catch { // no clipboard API over plain http
      const t = el('textarea', copied);
      document.body.append(t); t.select();
      const ok = document.execCommand('copy');
      t.remove();
      if (!ok) { getSelection().selectAllChildren(box); return; } // ready for Ctrl+C
    }
    done();
  } });
  drop('copied', el('p', `Copied in the isolated browser (${n} character${n === 1 ? '' : 's'}). Read it before you paste it anywhere: a page can put something else in it than you selected.`), box, foot(copy, el('button', 'Ignore', { onclick: done })));
};
$('#paste').onclick = async () => {
  if (shown === 'paste') return drop('');
  const box = el('textarea', '', { placeholder: 'Paste or type here' });
  const send = () => { if (box.value) frame?.contentWindow.postMessage({ s71: 'paste', text: box.value }, '*'); drop(''); frame?.focus(); };
  drop('paste', el('p', 'This text goes to the field you last clicked in the isolated browser.' + (matchMedia('(pointer: coarse)').matches ? '' : ' Ctrl+V in the browser does the same.')), box, foot(el('button', 'Send', { className: 'main', onclick: send }), close()));
  box.focus();
};
let loads = [];
$('#loads').onclick = () => {
  if (shown === 'loads') return drop('');
  const list = el('ul', '');
  list.append(...loads.map((n) => el('li', n)));
  drop('loads', el('p', 'Saved in the downloads folder on your server. Nothing opened them; check them before you do.'), list, ...(problem ? [el('p', problem, { className: 'bad' })] : []), foot(close()));
};
$('#close').onclick = async () => {
  drop('');
  over('Closing', 'Everything of this session is being removed.');
  gone = true;
  try { await api('DELETE'); ended(); } catch (e) { if (e.code === 404) ended(); else { gone = false; over('That didn\'t work', e.message, 'Try again', () => $('#close').click()); } }
};

// ---------- what the frame says
addEventListener('message', (e) => {
  if (e.source === parent && parent !== window && e.data?.s71 === 'hub') { inHub = true; $('#hub').hidden = false; }
  if (!frame || e.source !== frame.contentWindow || !e.data) return;
  switch (e.data.s71) {
    case 'connected':
      met = true;
      setTimeout(() => { if (!gone) $('#cover').hidden = true; }, 600);
      $('#paste').hidden = false;
      frame.focus();
      break;
    case 'lost':
      setTimeout(look, 300);
      break;
    case 'used':
      drop('');
      api('POST', '/used').catch(() => {});
      break;
    case 'copied':
      copied = String(e.data.text);
      $('#copied').hidden = !copied;
      if (shown === 'copied') drop('');
      break;
    case 'ended':
      frame.remove();
      frame = null;
      // It ended, or it was opened on another device: look which.
      setTimeout(async () => {
        try {
          const s = await api('GET'), again = () => { over('Connecting', ''); start(s); };
          if (gone) return;
          if (met) over('Shown somewhere else', 'This browser was opened on another device or in another tab.', 'Show it here', again);
          else over('No connection to its screen', 'If this page comes through a reverse proxy, turn on WebSockets there.', 'Try again', again);
          met = false;
        } catch (err) { if (err.code === 404) ended(); }
      }, 1500);
  }
});

// ---------- how it's going
async function look() {
  if (gone) return;
  try {
    const s = await api('GET');
    if (gone) return;
    if (s.ready && !frame && !$('#cover').hidden && $('#again').hidden) start(s);
    loads = s.downloads; problem = s.problem || '';
    $('#loads').hidden = !loads.length && !problem;
    $('#loads').textContent = problem ? 'Download problem' : loads.length === 1 ? '1 download' : loads.length + ' downloads';
    $('#note').textContent = s.warn ? `Not used for a while. It closes in ${Math.max(1, Math.ceil(s.left / 60))} min.` : 'Runs on your server. Wiped when you close it.';
    $('#note').classList.toggle('bad', s.warn);
    warned = s.warn;
  } catch (e) { if (e.code === 404) ended(); }
}
hub('hello');
(async () => { while (!gone) { await look(); await new Promise((r) => setTimeout(r, frame ? (warned ? 5000 : 10000) : 700)); } })();
