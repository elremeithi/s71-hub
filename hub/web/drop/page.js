'use strict';
// The guests' page of a link: a name (and the password) first, then the pictures and files of one
// folder, and adding to it. What stands after the # in the address is the link's key. The browser
// doesn't send that part by itself; this script sends it once, when the page is opened.

const page = document.getElementById('page');
const key = /^#([a-z2-9]{8})([a-z2-9]{26})$/.exec(location.hash);
const base = key ? '/g/' + key[1] : '';
let me = null; // what the server says about the link

// el makes an element. Everything that comes from other people goes in as text, never as HTML.
function el(tag, props = {}, ...kids) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(props)) {
    if (k.startsWith('on')) e.addEventListener(k.slice(2), v);
    else if (k in e && k !== 'list') e[k] = v;
    else e.setAttribute(k, v);
  }
  e.append(...kids.filter(x => x !== null && x !== undefined && x !== false));
  return e;
}
const bytes = n => {
  const u = ['bytes', 'KB', 'MB', 'GB', 'TB'];
  let i = 0;
  while (n >= 1024 && i < 4) { n /= 1024; i++; }
  return (i > 1 && n < 100 ? n.toFixed(1).replace(/\.0$/, '') : Math.round(n)) + ' ' + u[i];
};
const sleep = ms => new Promise(r => setTimeout(r, ms));
const store = {
  get(k) { try { return JSON.parse(localStorage.getItem(k)); } catch { return null; } },
  set(k, v) { try { v === null ? localStorage.removeItem(k) : localStorage.setItem(k, JSON.stringify(v)); } catch { /* private window */ } },
};

// ask sends a request and gives {code, ...answer}; code 0 is no connection.
async function ask(method, path, body) {
  try {
    const r = await fetch(base + path, { method, headers: method === 'GET' ? {} : { 'X-Drop': '1', 'Content-Type': 'application/json' }, body: body && JSON.stringify(body), cache: 'no-store' });
    let j = {};
    if ((r.headers.get('Content-Type') || '').includes('json')) j = await r.json().catch(() => ({}));
    return { ...j, code: r.status, wait: +r.headers.get('Retry-After') || 0 };
  } catch {
    return { code: 0 };
  }
}

// ---------- getting in ----------

function say(title, ...lines) {
  page.replaceChildren(el('div', { className: 'box narrow' }, el('h1', {}, title), ...lines.map(l => typeof l === 'string' ? el('p', {}, l) : l)));
}
const dead = () => say('This link doesn’t work', 'It may have ended, or a part of it is missing. Ask the person who sent it for a new one.');
const again = () => el('button', { className: 'main', onclick: () => location.reload() }, 'Try again');

async function start() {
  if (!key) return say('Open your link', 'This page needs the whole link that someone sent you. Open it from their message, or scan their code.');
  let r = await ask('GET', '/info');
  if (r.code === 200) return enter(r);
  if (r.code === 404) r = await ask('POST', '/open', { key: key[2] });
  if (r.code === 401) return door(r);
  if (r.code === 404) return dead();
  if (r.code === 0) return say('No connection', 'Check that your phone or computer is online.', again());
  say('Not possible now', r.error || 'The server can’t be reached at the moment.', again());
}

function door(r) {
  const name = el('input', { type: 'text', id: 'name', maxLength: 40, required: true, autocomplete: 'name', value: store.get('drop-name') || '' });
  const pass = r.password && el('input', { type: 'password', id: 'pass', maxLength: 200, required: true, autocomplete: 'off' });
  const err = el('p', { className: 'bad', role: 'alert' });
  const go = el('button', { className: 'main wide' }, 'Continue');
  const form = el('form', {
    className: 'box narrow',
    onsubmit: async ev => {
      ev.preventDefault();
      go.disabled = true;
      err.textContent = '';
      const a = await ask('POST', '/open', { key: key[2], name: name.value, password: pass ? pass.value : '' });
      go.disabled = false;
      if (a.code === 200) { store.set('drop-name', name.value.trim()); return enter(a); }
      if (a.code === 404) return dead();
      err.textContent = a.error || (a.code === 0 ? 'No connection. Try again.' : a.code === 401 ? 'Enter your name' + (pass ? ' and the password.' : '.') : 'That didn’t work. Try again.');
      if (pass && a.code === 401) { pass.value = ''; pass.focus(); }
    },
  }, el('h1', {}, r.title || 'Shared files'), el('p', { className: 'quiet' }, 'Someone shared these files with you.'),
  el('label', { htmlFor: 'name' }, 'Your name'), name,
  pass && el('label', { htmlFor: 'pass' }, 'Password for this link'), pass, err, go);
  page.replaceChildren(form);
  (name.value && pass ? pass : name).focus();
}

const ui = {};
function enter(r) {
  me = r;
  document.title = me.title;
  const until = new Date(me.ends).toLocaleDateString(undefined, { day: 'numeric', month: 'long', year: 'numeric' });
  ui.look = el('section', { id: 'look', hidden: !me.look });
  ui.ups = el('ul', { className: 'ups', 'aria-label': 'Files you add' });
  ui.sum = el('p', { className: 'quiet', role: 'status' });
  page.replaceChildren(el('h1', {}, me.title),
    el('p', { className: 'quiet' }, `Open until ${until}. You are here as ${me.name}. `, el('button', { className: 'link', onclick: rename }, 'Change name')),
    me.add ? adder() : '', ui.look);
  if (me.look) show('');
}
async function rename() {
  if (jobs.some(j => j.state === 'on' || j.state === 'wait')) return void (ui.sum.textContent = 'Wait until your files are added, then change your name.');
  const r = await ask('POST', '/open', { key: key[2] });
  if (r.code === 401) door(r); else if (r.code === 404) dead();
}

// ---------- adding ----------
// A file goes in pieces. When the connection breaks, the server says how much it has, and the rest
// follows. The upload's number is kept in the browser, so that even after closing the page the same
// file goes on where it stopped, once it's picked again.

const jobs = [];
const AT_ONCE = 2;
const noteKey = f => `drop-up:${key[1]}:${f.name}|${f.size}|${f.lastModified}`;
const DAY = 24 * 3600 * 1000;

function unfinished() {
  const out = [];
  try {
    for (const k of Object.keys(localStorage)) {
      if (!k.startsWith('drop-up:')) continue;
      const v = store.get(k);
      if (!v || Date.now() - v.t > DAY) store.set(k, null);
      else if (k.startsWith(`drop-up:${key[1]}:`)) out.push(v.name);
    }
  } catch { /* private window */ }
  return out;
}

function adder() {
  const input = el('input', { type: 'file', multiple: true, hidden: true, id: 'files', onchange: () => { add(input.files); input.value = ''; } });
  const old = unfinished();
  const box = el('section', { className: 'box', id: 'pick' },
    input, el('button', { className: 'main', onclick: () => input.click() }, 'Add photos or files'),
    el('p', { className: 'quiet small' }, `Up to ${bytes(me.maxFile)} for one file. ${bytes(me.left)} left for everyone. You can’t delete a file after adding it.`));
  if (old.length) box.append(el('p', { id: 'old' }, `${old.length === 1 ? 'One file wasn’t' : old.length + ' files weren’t'} finished: ${old.slice(0, 5).join(', ')}${old.length > 5 ? '…' : ''}. Pick ${old.length === 1 ? 'it' : 'them'} again to go on where it stopped.`));
  const over = on => ev => { ev.preventDefault(); box.classList.toggle('over', on); };
  box.addEventListener('dragover', over(true));
  box.addEventListener('dragleave', over(false));
  box.addEventListener('drop', ev => { over(false)(ev); add(ev.dataTransfer.files); });
  return el('div', {}, box, el('div', {}, ui.sum, ui.ups));
}

function add(files) {
  document.getElementById('old')?.remove();
  for (const file of files) {
    if (jobs.some(j => (j.state === 'on' || j.state === 'wait') && noteKey(j.file) === noteKey(file))) continue; // picked twice
    const j = { file, state: 'wait', at: 0 };
    j.bar = el('progress', { max: file.size || 1, value: 0, 'aria-label': file.name });
    j.text = el('span', { className: 'quiet small' }, 'Waiting');
    j.btn = el('button', { onclick: () => j.state === 'bad' ? retry(j) : cancel(j) }, 'Cancel');
    j.row = el('li', {}, el('div', { className: 'row' }, el('span', { className: 'name' }, file.name), j.btn), j.bar, j.text);
    jobs.push(j);
    ui.ups.append(j.row);
  }
  next();
}
function next() {
  while (jobs.filter(j => j.state === 'on').length < AT_ONCE) {
    const j = jobs.find(x => x.state === 'wait');
    if (!j) break;
    j.state = 'on';
    send(j).catch(e => fail(j, e.message || 'That didn’t work.')).then(next);
  }
  const n = s => jobs.filter(j => j.state === s).length;
  const going = n('on') + n('wait');
  ui.sum.textContent = going ? `Adding ${going === 1 ? 'one file' : going + ' files'}. Keep this page open.` : n('done') ? `${n('done') === 1 ? 'One file was' : n('done') + ' files were'} added. Thank you!` : '';
  awake(going > 0);
}
function set(j, text, cls) { j.text.textContent = text; j.text.className = (cls || 'quiet') + ' small'; }
function fail(j, text) {
  if (j.state === 'off') return;
  j.state = 'bad';
  j.btn.hidden = false;
  j.btn.textContent = 'Try again';
  set(j, text, 'bad');
}
function retry(j) { j.state = 'wait'; j.btn.textContent = 'Cancel'; set(j, 'Waiting'); next(); }
function cancel(j) {
  j.state = 'off';
  j.xhr?.abort();
  if (j.id) ask('DELETE', '/add/' + j.id);
  store.set(noteKey(j.file), null);
  j.row.remove();
  next();
}
function done(j, name) {
  j.state = 'done';
  store.set(noteKey(j.file), null);
  j.bar.value = j.file.size;
  j.btn.hidden = true;
  set(j, name && name !== j.file.name ? `Added as ${name}` : 'Added', 'good');
  if (me.look && ui.at === '') { clearTimeout(ui.soon); ui.soon = setTimeout(() => show('', true), 800); }
}

// patience waits before another try, less long when the browser says it's online again.
function patience(j, sec) {
  return new Promise(r => {
    const t = setTimeout(end, sec * 1000);
    function end() { clearTimeout(t); removeEventListener('online', end); r(); }
    addEventListener('online', end);
  });
}

async function send(j) {
  const f = j.file, note = noteKey(f);
  if (!f.size) throw new Error('This file is empty.');
  j.id = store.get(note)?.id || j.id;
  let tries = 0, starts = 0;
  for (;;) {
    if (j.state !== 'on') return;
    // where are we?
    const a = j.id ? await ask('GET', '/add/' + j.id) : await ask('POST', '/add', { name: f.name, size: f.size, time: f.lastModified });
    if (j.state !== 'on') { if (a.id) ask('DELETE', '/add/' + a.id); return; }
    if (a.done) return done(j, a.name);
    if (a.code === 404) {
      // The upload is gone (or the whole link). Start this file again, but not for ever.
      if (!j.id || ++starts > 3) {
        const i = await ask('GET', '/info');
        if (i.code === 404) { dead(); throw new Error('The link has ended.'); }
        throw new Error('The server lost this file. Try again.');
      }
      j.id = null;
      store.set(note, null);
      continue;
    }
    if (a.code === 0 || a.code === 503 || a.code === 429 || a.code === 502 || a.code === 504 || a.code >= 520) {
      set(j, a.code === 0 ? 'No connection. This goes on by itself.' : 'The server is busy. This goes on by itself.');
      await patience(j, a.wait || Math.min(30, 2 ** Math.min(tries++, 5)));
      continue;
    }
    if (a.code !== 200) throw new Error(sentence(a.error) || 'The server didn’t take this file.');
    if (a.id) { j.id = a.id; store.set(note, { id: a.id, t: Date.now(), name: f.name }); }
    j.at = a.at;
    // pieces, as long as they go through
    for (;;) {
      if (j.state !== 'on') return;
      const n = Math.min(j.piece ||= 512 << 10, me.piece), t = Date.now();
      const p = await put(j, f.slice(j.at, j.at + n));
      if (j.state !== 'on') return;
      if (p.done) return done(j, p.name);
      if (p.code === 200) { j.piece = Math.max(FEW, Math.min(me.piece, n * 4, n * 2000 / Math.max(5, Date.now() - t))) & -FEW; j.at = p.at; tries = 0; store.set(note, { id: j.id, t: Date.now(), name: f.name }); continue; }
      j.piece = Math.max(FEW, n >> 1) & -FEW;
      if (p.code === 413 && n > FEW) { me.piece = n >> 1; continue; }
      if (p.code === 413) throw new Error('Something between you and the server refuses even small pieces. Tell the person who sent you the link.');
      if ([400, 401, 403, 500, 507].includes(p.code)) throw new Error(sentence(p.error) || 'The server didn’t take this file.');
      if (p.lost) throw new Error('This file can’t be read any more. Pick it again.');
      if (p.code === 0) set(j, 'No connection. This goes on by itself.');
      await patience(j, p.wait || Math.min(30, 2 ** Math.min(tries++, 5)));
      break; // ask how much arrived
    }
  }
}
const sentence = s => s && s[0].toUpperCase() + s.slice(1) + (/[.!?]$/.test(s) ? '' : '.');

// A piece takes about two seconds: as large as the line is fast, so that little is lost when it breaks off.
const FEW = 128 << 10;

// put sends one piece with its checksum, and gives up when nothing moves for a minute.
async function put(j, piece) {
  let sum;
  try { sum = await Transfer.sum(await piece.arrayBuffer()); } catch { return { lost: true }; }
  return new Promise(res => {
    const x = j.xhr = new XMLHttpRequest();
    let still;
    const alive = () => { clearTimeout(still); still = setTimeout(() => x.abort(), 60000); };
    const end = v => { clearTimeout(still); j.xhr = null; res(v); };
    x.open('PUT', `${base}/add/${j.id}?at=${j.at}`);
    x.setRequestHeader('X-Drop', '1');
    x.setRequestHeader('X-Sum', sum);
    x.setRequestHeader('Content-Type', 'application/octet-stream');
    x.upload.onprogress = ev => {
      alive();
      const at = j.at + ev.loaded;
      j.bar.value = at;
      set(j, `${bytes(at)} of ${bytes(j.file.size)}`);
    };
    x.onload = () => { let a = {}; try { a = JSON.parse(x.responseText); } catch { /* a proxy's page */ } end({ ...a, code: x.status, wait: +x.getResponseHeader('Retry-After') || 0 }); };
    x.onerror = x.onabort = () => end({ code: 0 });
    alive();
    x.send(piece);
  });
}

let lock = null;
async function awake(on) {
  try {
    if (on && !lock && document.visibilityState === 'visible') {
      lock = 'asked';
      lock = await navigator.wakeLock.request('screen');
      lock.addEventListener('release', () => { lock = null; });
    } else if (!on && lock?.release) {
      await lock.release();
    }
  } catch { lock = null; }
}
const busy = () => jobs.some(j => j.state === 'on' || j.state === 'wait');
document.addEventListener('visibilitychange', () => { if (document.visibilityState === 'visible') awake(busy()); });
addEventListener('beforeunload', ev => { if (busy()) ev.preventDefault(); });

// ---------- looking ----------

// Nginx Proxy Manager's "Block common exploits" takes a file called "concat (2).jpg" for an attack,
// unless the bracket is written as a number too.
const enc = p => encodeURIComponent(p).replaceAll('(', '%28');
const fileURL = (p, view) => `${base}/file?p=${enc(p)}${view ? '&view=1' : ''}`;
const thumbURL = (p, large) => `${base}/thumb?p=${enc(p)}${large ? '&l=1' : ''}`;
const join = (a, b) => a ? a + '/' + b : b;

async function show(at, quiet) {
  if (!quiet) { ui.at = at; ui.look.replaceChildren(el('p', { className: 'quiet' }, 'Loading…')); }
  const r = await ask('GET', '/list?p=' + enc(at));
  if (ui.at !== at) return; // another folder was opened meanwhile
  if (r.code !== 200) {
    if (quiet) return;
    if (at) return ui.look.replaceChildren(el('p', {}, 'This folder isn’t there any more. '), el('button', { onclick: () => show('') }, 'Back to the start'));
    const i = await ask('GET', '/info');
    if (i.code === 404) return dead();
    return ui.look.replaceChildren(el('p', {}, 'The files can’t be shown now. '), el('button', { onclick: () => show(at) }, 'Try again'));
  }
  const dirs = r.files.filter(f => f.d), pics = r.files.filter(f => f.k), rest = r.files.filter(f => !f.d && !f.k);
  const n = pics.length + rest.length;
  const parts = at ? at.split('/') : [];
  ui.look.replaceChildren(
    el('div', { className: 'row apart' }, el('h2', {}, parts.length ? parts[parts.length - 1] : n === 1 ? 'One file' : `${n}${r.more ? '+' : ''} files`),
      n + dirs.length > 0 && !r.more && el('a', { className: 'btn', id: 'zip', href: `${base}/zip?p=${enc(at)}`, download: '' }, 'Download all (zip)')),
    parts.length ? el('nav', { className: 'row crumbs', 'aria-label': 'Folders' }, el('button', { onclick: () => show('') }, 'Start'),
      ...parts.slice(0, -1).map((x, i) => el('button', { onclick: () => show(parts.slice(0, i + 1).join('/')) }, x))) : '',
    dirs.length ? el('div', { className: 'folders' }, ...dirs.map(d => el('button', { onclick: () => show(join(at, d.n)) }, folderMark(), d.n))) : '',
    el('div', { className: 'pics' }, ...pics.map((f, i) => tile(at, pics, i))),
    rest.length ? el('ul', { className: 'files' }, ...rest.map(f => el('li', {}, el('span', {}, f.n, ' ', el('span', { className: 'quiet small' }, bytes(f.s || 0))),
      el('a', { className: 'btn', href: fileURL(join(at, f.n)), download: f.n }, 'Download')))) : '',
    !n && !dirs.length ? el('p', { className: 'quiet' }, me.add && !at ? 'Nothing here yet. Be the first to add something.' : 'Nothing here.') : '',
    r.more ? el('p', { className: 'quiet' }, 'There are more files in here than this page can show.') : '');
}

function folderMark() {
  const s = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  s.setAttribute('viewBox', '0 0 24 24'); s.setAttribute('width', 20); s.setAttribute('height', 20); s.setAttribute('aria-hidden', 'true');
  const p = document.createElementNS(s.namespaceURI, 'path');
  p.setAttribute('fill', 'currentColor');
  p.setAttribute('d', 'M3 6a2 2 0 0 1 2-2h4.6l2 2.5H19a2 2 0 0 1 2 2V18a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z');
  s.append(p);
  return s;
}

function tile(at, pics, i) {
  const f = pics[i], p = join(at, f.n);
  const b = el('button', { title: f.n, 'aria-label': `${{ image: 'Picture', video: 'Video', audio: 'Sound' }[f.k]} ${f.n}`, onclick: () => view(at, pics, i) });
  const plain = () => b.replaceChildren(el('span', { className: 'what' }, f.n));
  if (f.k === 'audio') plain();
  else b.append(el('img', { loading: 'lazy', alt: '', src: `${thumbURL(p)}&t=${f.t}`, onerror: () => { plain(); if (f.k === 'video') b.append(el('span', { className: 'film' })); } }));
  if (f.k === 'video') b.append(el('span', { className: 'film' }));
  return b;
}

function view(at, pics, i) {
  const stage = el('div', { className: 'stage' }), title = el('span', {}), save = el('a', { className: 'btn' }, 'Download');
  const prev = el('button', { className: 'step prev', 'aria-label': 'Previous', onclick: () => go(i - 1) }, '‹');
  const nxt = el('button', { className: 'step next', 'aria-label': 'Next', onclick: () => go(i + 1) }, '›');
  const box = el('dialog', { 'aria-label': 'Larger view', onclose: () => box.remove() }, el('div', { className: 'top' }, title, save, el('button', { onclick: () => box.close() }, 'Close')), stage);
  function go(k) {
    if (k < 0 || k >= pics.length) return;
    i = k;
    const f = pics[i], p = join(at, f.n);
    title.textContent = `${f.n} (${i + 1} of ${pics.length})`;
    save.href = fileURL(p);
    save.download = f.n;
    prev.hidden = i === 0;
    nxt.hidden = i === pics.length - 1;
    let what;
    const none = () => stage.replaceChildren(el('p', {}, 'Your browser can’t show this one. You can download it.'), prev, nxt);
    if (f.k === 'image') {
      // Shelf's smaller version first; without it, the file itself
      what = el('img', { alt: f.n, src: thumbURL(p, true) + `&t=${f.t}`, onerror: () => { if (what.dataset.own) return none(); what.dataset.own = 1; what.src = fileURL(p, true); } });
    } else {
      what = el(f.k, { controls: true, autoplay: true, playsInline: true, src: fileURL(p, true), onerror: none });
    }
    stage.replaceChildren(what, prev, nxt);
  }
  let x0 = null;
  stage.addEventListener('touchstart', ev => { x0 = ev.touches.length === 1 ? ev.touches[0].clientX : null; }, { passive: true });
  stage.addEventListener('touchend', ev => {
    const zoomed = (window.visualViewport?.scale || 1) > 1.05;
    const d = x0 === null || zoomed ? 0 : ev.changedTouches[0].clientX - x0;
    if (Math.abs(d) > 60) go(i + (d < 0 ? 1 : -1));
    x0 = null;
  });
  box.addEventListener('keydown', ev => { if (ev.key === 'ArrowLeft') go(i - 1); if (ev.key === 'ArrowRight') go(i + 1); });
  document.body.append(box);
  go(i);
  box.showModal();
}

addEventListener('hashchange', () => location.reload());
start();
