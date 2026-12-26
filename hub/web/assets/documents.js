'use strict';
// Documents: papers found by any word on them, with what they are and until when they're good.
// Shown by hub.js, whose helpers it uses. The scanner is documents_scan.js.

const DC = { d: null, q: '', found: null, near: false, kind: '', who: '', tag: '', soon: false, sort: 'added' };
const dcKind = (k) => DC.d.kinds.find((x) => x.id === k) || DC.d.kinds.at(-1);
const dcDate = (s) => (s ? new Date(s + 'T12:00:00').toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: 'numeric' }) : '');
const dcLeft = (x) => (x.until ? Math.round((Date.parse(x.until) - Date.parse(DC.d.today)) / 864e5) : null);
const dcLive = (x) => !!x.until && !x.done && !x.quiet && !x.gone;
/** Whether it belongs among those that run out soon: from its first reminder on, until a year after. */
const dcSoon = (x) => { if (!dcLive(x)) return false; const n = dcLeft(x); return n <= Math.max(...(x.remind || dcKind(x.kind).days), 7) && n > -365; };
const dcDays = (n) => (n === 0 ? 'today' : n === 1 ? 'tomorrow' : n === -1 ? 'yesterday' : n < 0 ? `${-n} days ago` : n > 90 ? `in ${Math.round(n / 30.4)} months` : `in ${n} days`);
const dcDone = (x) => ({ bill: 'Paid', tax: 'Handed in' }[x.kind] || 'Renewed');

/** The pieces of the text that the search found, with its words in bold. */
function dcBit(b) {
  const t = Array.from(b.text), bit = (i, k) => esc(t.slice(i, k).join('')); // counted in letters, not in JavaScript's units
  let out = '', at = 0;
  for (const [from, to] of b.bold || []) { out += bit(at, from) + '<b>' + bit(from, to) + '</b>'; at = to; }
  return out + bit(at);
}

async function pageDocuments(el, pg, sub) {
  const go = (x) => history.replaceState(null, '', '#/documents' + x);
  const load = async (look) => { DC.d = await api('GET', '/api/documents' + (look ? '?look=1' : '')); };
  const one = (id) => DC.d.documents.find((x) => x.id === id);
  await load(true);
  if (pg.dead) return;

  // ---------- the list ----------
  const state = (x) => (x.gone ? '<span class="pill bad">The file is gone</span>'
    : DC.d.reading === x.id ? '<span class="pill">Reading…</span>'
      : ({ '': '<span class="pill">Waits to be read</span>', locked: '<span class="pill warn">Has a password</span>', failed: '<span class="pill bad">Can\'t be read</span>', none: '<span class="pill">No words on it</span>' }[x.state] || ''));
  const until = (x) => {
    if (!x.until || x.gone) return '';
    const n = dcLeft(x), k = dcKind(x.kind);
    if (x.done) return `<span class="pill ok">${dcDone(x)}</span>`;
    return `<span class="pill ${!x.quiet && n < 0 ? 'bad' : dcSoon(x) ? 'warn' : ''}" title="${esc(k.until)}: ${esc(dcDate(x.until))}">${n < 0 ? { 'Pay by': 'Was due', 'Hand in by': 'Was due', 'Runs out': 'Ran out' }[k.until] || 'Ended' : { 'Pay by': 'Due', 'Hand in by': 'Due', Until: 'Good until' }[k.until] || esc(k.until)} ${n > 90 || n < -30 || k.until === 'Until' && n > 1 ? dcDate(x.until) : dcDays(n)}</span>`;
  };
  const row = (x, hit) => `<button class="card dc-row" data-id="${x.id}"><span class="dc-pic">${x.thumb ? `<img src="/api/documents/${x.id}/thumb?${x.mod}" alt="" loading="lazy">` : icon('documents', 26)}</span>
      <span class="dc-txt"><b dir="auto">${esc(x.title)}</b><span class="small muted" dir="auto">${esc([dcKind(x.kind).name, x.title.includes(x.who || '\0') ? '' : x.who, x.amount, dcDate(x.date)].filter(Boolean).join(' · '))}</span>
      ${hit?.bit ? `<span class="small dc-bit" dir="auto">${hit.page > 1 ? `<span class="dim">Page ${hit.page}: </span>` : ''}${dcBit(hit.bit)}</span>` : ''}
      <span class="dc-pills">${until(x)}${state(x)}${(x.tags || []).map((t) => `<span class="pill" dir="auto">#${esc(t)}</span>`).join('')}${!x.sure && x.state === 'ok' && !x.gone ? '<span class="pill" title="RaidPilot worked out the title and dates by itself. Open it to check.">Not checked yet</span>' : ''}</span></span></button>`;
  const fits = (x) => (!DC.kind || x.kind === DC.kind) && (!DC.who || x.who === DC.who) && (!DC.tag || (x.tags || []).includes(DC.tag)) && (!DC.soon || dcSoon(x));

  const drawList = () => {
    const box = $('#dcList', el);
    if (!box) return;
    let list, hits = new Map();
    if (DC.found) {
      hits = new Map(DC.found.map((h) => [h.id, h]));
      list = DC.found.map((h) => one(h.id)).filter(Boolean);
    } else {
      const by = { added: (a, b) => b.added.localeCompare(a.added), date: (a, b) => (b.date || '').localeCompare(a.date || ''), until: (a, b) => (dcLive(a) ? a.until : '9').localeCompare(dcLive(b) ? b.until : '9'), title: (a, b) => a.title.localeCompare(b.title) };
      list = [...DC.d.documents].sort(by[DC.soon ? 'until' : DC.sort]);
    }
    list = list.filter(fits);
    const none = !DC.d.documents.length;
    $('#dcNear', el).innerHTML = DC.found && DC.near ? 'No paper has exactly that. These have words that are a letter or two off:' : '';
    box.innerHTML = list.slice(0, 300).map((x) => row(x, hits.get(x.id))).join('') + (list.length > 300 ? `<p class="muted">And ${list.length - 300} more: search, or pick a kind.</p>` : '')
      || `<div class="card"><h3 style="margin-top:0">${none ? 'No documents yet' : 'Nothing matches'}</h3><p class="muted" style="margin-bottom:0">${none ? `Scan a paper, upload files, or put them into the folder <b dir="auto">${esc(DC.d.folder)}</b> in Shelf.` : 'Try one word less, or another one from the paper.'}</p></div>`;
    $$('[data-id]', box).forEach((b) => { b.onclick = () => show(one(b.dataset.id), hits.get(b.dataset.id)?.page); });
  };
  const status = () => {
    const d = DC.d, s = $('#dcState', el);
    if (!s) return;
    const gone = d.documents.filter((x) => x.gone).length;
    s.innerHTML = [d.problem ? `<div class="err">${esc(d.problem)}</div>` : '', !d.ready ? '<div class="err">The programs that read papers are missing from this container: update RaidPilot. Until then, documents are listed and not read.</div>' : '',
      d.looking ? '<p class="small muted"><span class="spin"></span> Looking through the folder…</p>' : '',
      d.waiting && d.ready ? `<p class="small muted"><span class="spin"></span> Reading: ${d.waiting} to go</p>` : '',
      gone ? `<p class="small muted">${gone === 1 ? 'The file of one document isn\'t' : `The files of ${gone} documents aren't`} in the folder any more. <button class="btn sm" id="dcForget">Take ${gone === 1 ? 'it' : 'them'} off the list</button></p>` : ''].join('');
    if ($('#dcForget', s)) $('#dcForget', s).onclick = async () => {
      if (!await confirmBox('Take them off the list?', 'What you wrote about them goes too. If the files come back later, they are added as new ones.', 'Take off', true)) return;
      try { await api('POST', '/api/documents/clear', {}); await load(); draw(); } catch (e) { toast(e.message, 'bad'); }
    };
  };
  const chips = () => {
    const box = $('#dcChips', el), n = {}, soon = DC.d.documents.filter(dcSoon).length;
    if (!box) return;
    DC.d.documents.forEach((x) => { n[x.kind] = (n[x.kind] || 0) + 1; });
    const whos = [...new Set(DC.d.documents.map((x) => x.who).filter(Boolean))].sort((a, b) => a.localeCompare(b)), tags = [...new Set(DC.d.documents.flatMap((x) => x.tags || []))].sort((a, b) => a.localeCompare(b));
    if (DC.kind && !n[DC.kind]) DC.kind = '';
    if (DC.who && !whos.includes(DC.who)) DC.who = '';
    if (DC.tag && !tags.includes(DC.tag)) DC.tag = '';
    if (!soon) DC.soon = false;
    const chip = (k, v, t, on) => `<button class="chip ${on ? 'on' : ''}" data-${k}="${esc(v)}">${esc(t)}</button>`;
    box.innerHTML = [chip('kind', '', 'All', !DC.kind && !DC.soon && !DC.tag), soon ? chip('soon', '1', `Runs out soon (${soon})`, DC.soon) : '', ...DC.d.kinds.filter((k) => n[k.id]).map((k) => chip('kind', k.id, `${k.name} (${n[k.id]})`, DC.kind === k.id)), ...tags.map((t) => chip('tag', t, '#' + t, DC.tag === t))].join('')
      + (whos.length > 1 ? `<select class="inp dc-sel" id="dcWho" aria-label="From"><option value="">From anybody</option>${whos.map((w) => `<option ${w === DC.who ? 'selected' : ''}>${esc(w)}</option>`).join('')}</select>` : '')
      + `<select class="inp dc-sel" id="dcSort" aria-label="Order">${[['added', 'Added last first'], ['date', 'Newest paper first'], ['until', 'Runs out first'], ['title', 'By title']].map(([k, t]) => `<option value="${k}" ${k === DC.sort ? 'selected' : ''}>${t}</option>`).join('')}</select>`;
    const re = () => { chips(); drawList(); };
    $$('[data-kind]', box).forEach((b) => { b.onclick = () => { DC.kind = b.dataset.kind; if (!DC.kind) DC.tag = DC.who = ''; DC.soon = false; re(); }; });
    $$('[data-tag]', box).forEach((b) => { b.onclick = () => { DC.tag = DC.tag === b.dataset.tag ? '' : b.dataset.tag; re(); }; });
    $$('[data-soon]', box).forEach((b) => { b.onclick = () => { DC.soon = !DC.soon; DC.kind = ''; re(); }; });
    if ($('#dcWho', box)) $('#dcWho', box).onchange = (e) => { DC.who = e.target.value; re(); };
    $('#dcSort', box).onchange = (e) => { DC.sort = e.target.value; re(); };
  };
  let no = 0, wait = null;
  const find = async () => {
    const mine = ++no;
    if (DC.q.trim().length < 2) { DC.found = null; drawList(); return; }
    try {
      const r = await api('GET', '/api/documents/find?q=' + encodeURIComponent(DC.q));
      if (mine !== no || pg.dead) return;
      DC.found = r.found; DC.near = r.near; drawList();
    } catch (e) { if (mine === no) toast(e.message, 'bad'); }
  };

  const draw = () => {
    if (!DC.d.folder) return void start();
    el.innerHTML = `<h1>Documents</h1><p class="sub">Every paper in one place, found by any word on it.</p><div id="dcState"></div>
      <div class="row pl-top"><input class="inp" id="dcQ" type="search" placeholder="Any word, name or number on the paper" aria-label="Search documents" value="${esc(DC.q)}"><button class="btn primary" id="dcScan">Scan</button>
        <label class="btn" tabindex="0">Upload<input type="file" id="dcUp" multiple hidden></label><button class="btn" id="dcMore">More…</button></div>
      <div class="chips pl-groups" id="dcChips"></div><p class="muted" id="dcNear"></p><div class="cards" id="dcList"></div><div class="dc-drop hidden" id="dcDrop">Let go to add them</div>`;
    $('#dcQ', el).oninput = (e) => { DC.q = e.target.value; clearTimeout(wait); wait = setTimeout(find, 250); };
    $('#dcScan', el).onclick = () => scan();
    $('#dcUp', el).onchange = (e) => { const l = [...e.target.files]; e.target.value = ''; send(l); };
    $('#dcMore', el).onclick = more;
    status(); chips(); drawList();
    if (DC.q) find();
  };

  // ---------- the first time ----------
  /** A folder picker: draws itself into box and calls pick with each folder that's opened. */
  const folders = async (box, at, pick) => {
    let r;
    try { r = await api('GET', '/api/documents/folders?path=' + encodeURIComponent(at)); } catch (e) { box.innerHTML = `<div class="err">${esc(e.message)}</div>`; return; }
    const parts = r.path ? r.path.split('/') : [];
    box.innerHTML = `<div class="drop-path"><button type="button" class="btn sm" data-go="">Shelf</button>${parts.map((n, i) => `<span aria-hidden="true">/</span><button type="button" class="btn sm" data-go="${esc(parts.slice(0, i + 1).join('/'))}">${esc(n)}</button>`).join('')}</div>
      <div class="drop-dirs">${r.folders.map((n) => `<button type="button" data-go="${esc(r.path ? r.path + '/' + n : n)}">${icon('folder', 18)}<span dir="auto">${esc(n)}</span></button>`).join('') || '<p class="muted small">No folders in here.</p>'}</div>`;
    $$('[data-go]', box).forEach((b) => { b.onclick = () => { folders(box, b.dataset.go, pick); if (b.dataset.go) pick(b.dataset.go); }; });
  };
  const folderForm = (now) => `<label class="f"><span>Folder in Shelf</span><input class="inp" id="dcFolder" dir="auto" maxlength="400" value="${esc(now)}"></label><details class="dc-more"><summary>Pick one that's there</summary><div class="drop-pick" id="dcPick"></div></details>
      <p class="small muted">It's made if it isn't there. What's in it already is read too, with the folders inside. The files stay as they are.</p>`;
  const folderWire = (root) => { $('details', root).ontoggle = (e) => { if (e.target.open) folders($('#dcPick', root), '', (p) => { $('#dcFolder', root).value = p; }); }; };
  const start = () => {
    el.innerHTML = `<h1>Documents</h1><p class="sub">Every paper in one place, found by any word on it.</p>${DC.d.problem ? `<div class="err">${esc(DC.d.problem)}</div>` : ''}
      <div class="card dc-start"><ul class="dc-what"><li><b>Scan with the phone</b> or upload: bills, contracts, the passport, a warranty.</li><li><b>Search</b> for any word on them, in English and Arabic. Photos and scans too.</li><li><b>A reminder</b> before something runs out or has to be paid.</li></ul>
      <p>Papers are ordinary files in a folder of Shelf, so they're there without RaidPilot as well. Which folder?</p>${folderForm(DC.d.suggest)}
      <button class="btn primary" id="dcGo">Use this folder</button></div>`;
    folderWire(el);
    $('#dcGo', el).onclick = async (e) => {
      e.target.disabled = true;
      try { DC.d = await api('PUT', '/api/documents/settings', { folder: $('#dcFolder', el).value }); draw(); } catch (x) { toast(x.message, 'bad'); e.target.disabled = false; }
    };
  };
  const more = () => {
    const d = dialog(`<div class="body"><h3>Documents</h3>
      <div class="setting"><div class="txt"><b>Folder</b><span dir="auto">${esc(DC.d.folder)}${DC.d.others ? `. ${DC.d.others} other files in it aren't documents` : ''}</span></div><button class="btn" id="dcM1">Change</button><button class="btn" id="dcM2">Look for new files now</button></div>
      <div class="setting"><div class="txt"><b>Reminders</b><span>${DC.d.owner ? 'At 9 in the morning, with Unraid\'s own notices, before a paper runs out. Every kind has its own days, and a paper can have others.' : 'Papers that run out soon stand out on this page. For a notice on your phone, put the dates into your calendar.'}</span></div>${DC.d.owner ? `<label class="switch"><input type="checkbox" id="dcM3" ${DC.d.reminders ? 'checked' : ''}></label>` : ''}</div>
      <div class="setting"><div class="txt"><b>Dates in my calendar</b><span>${DC.d.calendars ? 'Makes a calendar called Documents, with an alarm for each reminder. Phones that have your calendars show it.' : 'Needs Calendar & contacts: Settings, Services.'}</span></div><label class="switch"><input type="checkbox" id="dcM4" ${DC.d.calendar ? 'checked' : ''} ${DC.d.calendars ? '' : 'disabled'}></label></div>
      <h4>What it reads</h4><p class="muted" style="margin-top:4px">PDF, photos and scans (JPG, PNG, HEIC, WebP, TIFF), Word, Excel, PowerPoint, OpenDocument and text. Handwriting isn't read, and the Arabic digits ٠١٢٣ are often misread on a scan: check dates and numbers there.</p>
      <h4>From the phone</h4><p class="muted" style="margin-top:4px"><b>Scan</b> on this page uses the phone's camera, finds the edges of the paper, and makes a PDF of one or more pages.</p></div>
      <div class="foot"><button class="btn" data-close>Close</button></div>`);
    const set = async (body, box) => { try { DC.d = await api('PUT', '/api/documents/settings', body); status(); } catch (e) { toast(e.message, 'bad'); if (box) box.checked = !box.checked; } };
    $('#dcM1', d.el).onclick = () => {
      d.close();
      const f = dialog(`<div class="body"><h3>Another folder</h3>${folderForm(DC.d.folder)}<p class="small muted">Files aren't moved. Papers that aren't in the new folder leave the list only when you say so.</p></div><div class="foot"><button class="btn primary" id="dcSet">Use this folder</button><button class="btn" data-close>Cancel</button></div>`);
      folderWire(f.el);
      $('#dcSet', f.el).onclick = async () => { try { DC.d = await api('PUT', '/api/documents/settings', { folder: $('#dcFolder', f.el).value }); f.close(); draw(); } catch (e) { toast(e.message, 'bad'); } };
    };
    $('#dcM2', d.el).onclick = async () => { try { await api('POST', '/api/documents/look', {}); d.close(); DC.d.looking = true; status(); } catch (e) { toast(e.message, 'bad'); } };
    if ($('#dcM3', d.el)) $('#dcM3', d.el).onchange = (e) => set({ reminders: e.target.checked }, e.target);
    $('#dcM4', d.el).onchange = async (e) => {
      const b = e.target;
      if (!b.checked && !await confirmBox('Take the calendar away?', 'The calendar <b>Documents</b> goes, with its dates. The papers stay.', 'Take away', true)) { b.checked = true; return; }
      set({ calendar: b.checked }, b);
    };
  };

  // ---------- adding ----------
  const send = async (files) => {
    let added = 0, had = 0;
    if (!files.length) return 0;
    const t = dialog(`<div class="body"><h3>Uploading</h3><p class="muted" id="dcS" dir="auto"></p></div>`);
    for (const [i, f] of files.entries()) {
      $('#dcS', t.el).textContent = `${files.length > 1 ? `${i + 1} of ${files.length}: ` : ''}${f.name}`;
      try {
        if (f.size > DC.d.most) throw new Error(`it's larger than ${bytes(DC.d.most)}`);
        const r = await api('POST', `/api/documents?name=${encodeURIComponent(f.name)}&mod=${f.lastModified || ''}`, undefined, f);
        if (r.had) { had++; if (files.length === 1) toast(`That paper is here already: ${r.document.title}`); } else added++;
      } catch (e) { toast(`${f.name}: ${e.message}`, 'bad'); }
    }
    t.close();
    if (added) toast(added === 1 ? 'Added. It\'s being read now.' : `${added} added. They're being read now.`);
    if (had && files.length > 1) toast(`${had} were here already`);
    await load(); if (!pg.dead) draw();
    return added + had;
  };
  const scan = () => dcScan(async (file) => (await send([file])) > 0);
  const over = (on) => $('#dcDrop', el)?.classList.toggle('hidden', !on);
  el.ondragover = (e) => { if (DC.d.folder && [...e.dataTransfer.types].includes('Files')) { e.preventDefault(); over(true); } };
  el.ondragleave = (e) => { if (!el.contains(e.relatedTarget)) over(false); };
  el.ondrop = (e) => { if (!DC.d.folder || !e.dataTransfer.files.length) return; e.preventDefault(); over(false); send([...e.dataTransfer.files]); };

  // ---------- one paper ----------
  const show = (x, page = 1) => {
    if (!x) return;
    go('/' + x.id);
    const pics = x.thumb && !x.gone, kinds = DC.d.kinds;
    const whos = [...new Set(DC.d.documents.map((y) => y.who).filter(Boolean))].sort();
    const d = dialog(`<div class="body dc-one"><div class="dc-look">${pics ? `<a id="dcBig" target="_blank" rel="noopener" title="Open the file"><img id="dcImg" alt="Page 1"></a>${x.pages > 1 ? '<div class="row dc-pager"><button class="btn sm" id="dcPrev" aria-label="Page before">‹</button><span class="small muted" id="dcAt"></span><button class="btn sm" id="dcNext" aria-label="Next page">›</button></div>' : ''}`
      : `<div class="dc-nopic">${icon('documents', 60)}<p class="muted">${x.gone ? 'Its file isn\'t in the folder any more.' : 'No picture of this one.'}</p></div>`}</div>
      <div class="dc-form"><div class="dc-pills">${until(x)}${state(x)}</div>${x.error ? `<p class="small muted">${esc(x.error)}</p>` : ''}
      ${!x.sure && x.state === 'ok' ? '<p class="small dc-check">RaidPilot worked this out by itself. Check it, above all the dates, then press Save.</p>' : ''}
      <label class="f"><span>Title</span><input class="inp" id="dcT" dir="auto" maxlength="200" value="${esc(x.title)}"></label>
      <div class="row pl-two"><label class="f"><span>What it is</span><select class="inp" id="dcK">${kinds.map((k) => `<option value="${k.id}" ${k.id === x.kind ? 'selected' : ''}>${esc(k.name)}</option>`).join('')}</select></label>
        <label class="f"><span>From</span><input class="inp" id="dcW" dir="auto" maxlength="120" list="dcWhos" value="${esc(x.who || '')}"><datalist id="dcWhos">${whos.map((w) => `<option value="${esc(w)}">`).join('')}</datalist></label></div>
      <div class="row pl-two"><label class="f"><span>Date on the paper</span><input class="inp" type="date" id="dcD" value="${esc(x.date || '')}"></label><label class="f"><span id="dcUL"></span><input class="inp" type="date" id="dcU" value="${esc(x.until || '')}"></label></div>
      <div class="row pl-two"><label class="f"><span>Number</span><input class="inp" id="dcN" dir="auto" maxlength="80" value="${esc(x.number || '')}"></label><label class="f"><span>Amount</span><input class="inp" id="dcA" dir="auto" maxlength="60" value="${esc(x.amount || '')}"></label></div>
      <label class="f"><span>Tags <span class="dim">(with commas between)</span></span><input class="inp" id="dcG" dir="auto" value="${esc((x.tags || []).join(', '))}"></label>
      <label class="f"><span>Note</span><textarea class="inp" id="dcO" dir="auto" rows="2">${esc(x.note || '')}</textarea></label>
      <details class="dc-more" ${x.remind || x.quiet ? 'open' : ''}><summary>Reminders and file name</summary>
        <label class="f"><span>Remind me this many days before</span><input class="inp" id="dcR" inputmode="numeric" placeholder="none"></label>
        <label class="switch"><input type="checkbox" id="dcQt" ${x.quiet ? 'checked' : ''}><span>No reminders for this one</span></label>
        <label class="switch"><input type="checkbox" id="dcRn" ${x.gone ? 'disabled' : ''}><span>Give the file this title and date as its name</span></label><p class="small dim" dir="auto">${esc(DC.d.folder + '/' + x.path)} · ${bytes(x.size)}</p></details>
      <div class="err hidden"></div></div></div>
      <div class="foot pl-foot"><button class="btn primary" id="dcSave">Save</button>${x.until || x.done ? `<button class="btn" id="dcDone">${x.done ? 'Not ' + dcDone(x).toLowerCase() : dcDone(x)}</button>` : ''}${x.gone ? '' : `<a class="btn" href="/api/documents/${x.id}/file?save=1" download>Download</a>`}<button class="btn" id="dcWords">Words</button><button class="btn" id="dcAgain">Read again</button><button class="btn danger" id="dcDel">Delete</button><button class="btn" data-close>Close</button></div>`, { wide: true });
    const $d = (s) => $(s, d.el), err = $d('.err');
    d.el.parentNode.addEventListener('click', () => { if (!d.el.isConnected && location.hash === '#/documents/' + x.id) go(''); });
    if (pics) {
      const n = Math.max(1, x.pages || 1), img = $d('#dcImg'), src = (i) => `/api/documents/${x.id}/page/${i}?${x.mod}`;
      let at = Math.min(Math.max(1, page || 1), n);
      const turn = (i) => {
        at = Math.min(Math.max(1, i), n);
        img.src = src(at); img.alt = `Page ${at}`; $d('#dcBig').href = `/api/documents/${x.id}/file` + (at > 1 ? '#page=' + at : '');
        if ($d('#dcAt')) { $d('#dcAt').textContent = `${at} of ${n}`; $d('#dcPrev').disabled = at === 1; $d('#dcNext').disabled = at === n; }
      };
      img.onerror = () => { if (!img.src.includes('/thumb')) img.src = `/api/documents/${x.id}/thumb?${x.mod}`; };
      if ($d('#dcPrev')) { $d('#dcPrev').onclick = () => turn(at - 1); $d('#dcNext').onclick = () => turn(at + 1); }
      turn(at);
    }
    let days = null; // typed by hand
    const kind = () => { const k = dcKind($d('#dcK').value); $d('#dcUL').textContent = k.until; if (days == null) $d('#dcR').value = (k.id === x.kind && x.remind ? x.remind : k.days).join(', '); };
    kind();
    $d('#dcK').onchange = kind;
    $d('#dcR').oninput = (e) => { days = e.target.value; };
    const body = (more = {}) => ({ title: $d('#dcT').value, kind: $d('#dcK').value, who: $d('#dcW').value, date: $d('#dcD').value, until: $d('#dcU').value, number: $d('#dcN').value, amount: $d('#dcA').value, tags: $d('#dcG').value.split(','), note: $d('#dcO').value,
      remind: ($d('#dcR').value.match(/\d+/g) || []).map(Number), quiet: $d('#dcQt').checked || !/\d/.test($d('#dcR').value), done: !!x.done, rename: $d('#dcRn').checked, ...more });
    const save = async (more, said) => {
      err.classList.add('hidden');
      try { await api('PUT', '/api/documents/' + x.id, body(more)); d.close(); go(''); toast(said); await load(); draw(); } catch (e) { err.textContent = e.message; err.classList.remove('hidden'); }
    };
    $d('#dcSave').onclick = () => save({}, 'Saved');
    if ($d('#dcDone')) $d('#dcDone').onclick = () => save({ done: !x.done }, x.done ? 'Saved' : 'Saved: no more reminders for it');
    $d('#dcWords').onclick = async () => {
      let r;
      try { r = await api('GET', `/api/documents/${x.id}/text`); } catch (e) { toast(e.message, 'bad'); return; }
      const text = r.pages.map((p, i) => (r.pages.length > 1 ? `— Page ${i + 1} —\n` : '') + p.trim()).join('\n\n').trim();
      const w = dialog(`<div class="body"><h3>The words on it</h3>${text ? `<pre class="dc-words" dir="auto">${esc(text)}</pre>` : '<p class="muted">None were read.</p>'}</div><div class="foot">${text ? '<button class="btn primary" id="dcCopy">Copy</button>' : ''}<button class="btn" data-close>Close</button></div>`, { wide: true });
      if (text) $('#dcCopy', w.el).onclick = () => ptCopy(text); // pctools.js
    };
    $d('#dcAgain').onclick = async () => {
      const guess = !x.sure || await confirmBox('Work it out again?', 'The paper is read again. Should RaidPilot also fill in the title, dates and the rest by itself again? What you typed there goes then; tags and the note stay.', 'Fill it in again');
      try { await api('POST', `/api/documents/${x.id}/read${guess ? '?guess=1' : ''}`, {}); d.close(); go(''); toast('It\'s being read again'); fresh(); } catch (e) { toast(e.message, 'bad'); }
    };
    $d('#dcDel').onclick = async () => {
      const where = x.gone ? 'Its file is gone already. What you wrote about it goes too.' : DC.d.trashDays ? `The file goes to Shelf's trash for ${DC.d.trashDays} days.` : 'The file is deleted for good: Shelf\'s trash is switched off.';
      if (!await confirmBox('Delete this document?', `<b dir="auto">${esc(x.title)}</b><br>${where}`, 'Delete', true)) return;
      try { await api('DELETE', '/api/documents/' + x.id); d.close(); go(''); await load(); draw(); } catch (e) { toast(e.message, 'bad'); }
    };
  };

  // ---------- keeping it up to date ----------
  const fresh = async () => {
    const r = await api('GET', '/api/documents?rev=' + DC.d.rev).catch(() => null);
    if (!r || pg.dead) return;
    if (r.same) { Object.assign(DC.d, { waiting: r.waiting, looking: r.looking, reading: r.reading, problem: r.problem }); status(); return; }
    const was = DC.d.folder;
    DC.d = r;
    if (r.folder !== was) return draw();
    if (!r.folder) return;
    status(); chips();
    if (DC.found) find(); else drawList();
  };
  draw();
  if (sub === 'scan') { go(''); if (DC.d.folder) scan(); } else if (sub && one(sub)) show(one(sub));
  every(pg, 1500, () => { if (DC.d.waiting || DC.d.reading || DC.d.looking) fresh(); });
  every(pg, 30000, fresh);
}
