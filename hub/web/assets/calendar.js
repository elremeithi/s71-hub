'use strict';
// Calendar & contacts, the page (calendars_page.go): the same calendars, tasks and contacts that
// phones and computers use through the hub's calendar server. It doesn't need Mail. What the files
// mean and how they're changed is in cal-core.js, contacts are in contacts.js.
const CV_DAY = 864e5;
const cvGet = (k, d) => { try { return JSON.parse(localStorage.getItem('s71.cal.' + k)) ?? d; } catch { return d; } };
const cvSet = (k, v) => { try { localStorage.setItem('s71.cal.' + k, JSON.stringify(v)); } catch { /* a private window keeps nothing */ } };
const Cv = { core: null, on: true, state: '', error: '', items: [], events: new Map(), tasks: new Map(), contacts: new Map(), day: null, view: cvGet('view', 'month'), hidden: new Set(cvGet('hidden', [])), refresh: async () => {} };

const cvColor = (x) => /^#[0-9a-f]{6}/i.exec(x?.color || '')?.[0] || (x?.kind === 'contacts' ? '#9a9a9a' : '#2f8fd8');
const cvInk = (hex) => { const n = parseInt(hex.slice(1), 16); return ((n >> 16) * 0.3 + ((n >> 8) & 255) * 0.59 + (n & 255) * 0.11) > 140 ? '#1a1a1a' : '#fff'; };
const cvPaint = (x) => { const c = cvColor(x); return `--c:${c};--ink:${cvInk(c)}`; };
const cvDate = (day, o = { weekday: 'long', day: 'numeric', month: 'long', year: 'numeric' }) => new Date(day * CV_DAY).toLocaleDateString(undefined, { ...o, timeZone: 'UTC' });
const cvTime = (ms) => new Date(ms).toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' });
const cvToday = () => Cv.core.localDay(Date.now());
const cvIso = (day) => new Date(day * CV_DAY).toISOString().slice(0, 10);
const cvFromIso = (s) => { const n = Date.parse(s + 'T00:00:00Z') / CV_DAY; return Number.isFinite(n) ? n : null; };
const cvClock = (ms) => { const d = new Date(ms); return String(d.getHours()).padStart(2, '0') + ':' + String(d.getMinutes()).padStart(2, '0'); };
const cvAt = (day, clock) => { const d = new Date(Cv.core.dayMs(day)), [h, m] = clock.split(':'); return new Date(d.getFullYear(), d.getMonth(), d.getDate(), +h, +m).getTime(); };
const cvNarrow = () => matchMedia('(max-width: 700px)').matches;
const cvDay = (day, o) => cvDate(day, o) + (Hj.on ? ' · ' + hjText(day) : '');
const cvWritable = (kind) => Cv.items.filter((x) => x.kind === kind && !x.readOnly);

// The first day of the week: chosen on the page, else what's usual where the browser is.
function cvWeekStart() {
  const v = cvGet('week', '');
  if (v !== '') return +v;
  try { const l = new Intl.Locale(navigator.language), w = l.getWeekInfo?.() || l.weekInfo; return w ? w.firstDay % 7 : 1; } catch { return 1; }
}

// ---------------------------------------------------------------- loading and saving

// cvLoad asks which calendars changed and brings in only those, each by itself, so a slow one doesn't
// hold up the others: some(names still to come) is
// called before the first and after each. from and to are days, for events.
async function cvLoad(kind, from, to, some) {
  const p = await api('GET', '/api/calendars/page'), store = Cv[kind];
  Object.assign(Cv, { on: p.on, state: p.state, error: p.error || '', items: p.items || [] });
  if (!p.on || p.error) return;
  const mine = Cv.items.filter((x) => (x.kind === 'contacts') === (kind === 'contacts') && !(kind === 'tasks' && x.readOnly));
  for (const id of store.keys()) if (!mine.some((x) => x.id === id)) store.delete(id);
  const need = mine.filter((x) => { const s = store.get(x.id); return !s || s.tag !== x.tag || (kind === 'events' && (s.from > from || s.to < to)); });
  if (!need.length) return;
  const a = from - 40, b = to + 41;
  const queue = [...need], left = new Set(need);
  let bad = null;
  some(need.map((x) => x.name), true);
  await Promise.all([1, 2, 3, 4].map(async () => {
    for (let x; (x = queue.shift());) {
      try {
        const l = (await api('GET', `/api/calendars/${kind}?ids=${encodeURIComponent(x.id)}${kind === 'events' ? `&from=${cvIso(a)}&to=${cvIso(b)}` : ''}`)).lists[x.id];
        if (l) {
          const old = new Map((store.get(x.id)?.entries || []).map((e) => [e.name + e.etag, e])); // what's read already needn't be again
          store.set(x.id, { tag: l.tag, error: l.error, from: a, to: b, entries: l.entries.map((e) => old.get(e.name + e.etag) || e) });
        }
      } catch (e) { bad = e; }
      left.delete(x);
      if (left.size) some([...left].map((y) => y.name));
    }
  }));
  if (bad) throw bad;
}
const cvPath = (id, name) => `/api/calendars/items/${encodeURIComponent(id)}/entries/${encodeURIComponent(name)}`;
const cvPut = (id, name, data, etag = '') => api('PUT', cvPath(id, name), { data, etag });
const cvDel = (id, name, etag) => api('DELETE', `${cvPath(id, name)}?etag=${encodeURIComponent(etag)}`);
const cvMove = (id, name, to, etag) => api('POST', cvPath(id, name) + '/move', { to, etag });

function cvUndo(msg, back) {
  const d = document.createElement('div');
  d.className = 'cv-undo';
  d.innerHTML = `<span>${esc(msg)}</span><button class="btn sm">Undo</button>`;
  $('#toast').appendChild(d);
  setTimeout(() => d.remove(), 12000);
  $('button', d).onclick = async () => { d.remove(); try { await back(); toast('It\'s back'); } catch (e) { toast(e.message, 'bad'); } Cv.refresh(); };
}

// cvForm is a dialog with a form. A click beside it doesn't close it, so what was typed stays.
function cvForm(title, html, onSave, { foot = '' } = {}) {
  const x = dialog(`<form class="cv-form"><div class="body"><h3>${esc(title)}</h3>${html}<div class="err hidden" role="alert"></div></div>
    <div class="foot">${foot}<button class="btn primary">Save</button><button class="btn" type="button" data-close>Cancel</button></div></form>`);
  x.el.classList.add('cv-mid');
  x.el.parentNode.addEventListener('click', (e) => { if (e.target === x.el.parentNode) e.stopImmediatePropagation(); }, true);
  const err = $('.err', x.el);
  x.fail = (e) => {
    err.innerHTML = esc(e.message[0].toUpperCase() + e.message.slice(1)) + ([404, 412].includes(e.status) ? ' <button class="btn sm" type="button">Show what\'s there now</button>' : '');
    err.classList.remove('hidden');
    if ($('button', err)) $('button', err).onclick = () => { x.close(); Cv.refresh(); };
    err.scrollIntoView({ block: 'nearest' });
  };
  $('form', x.el).onsubmit = async (e) => {
    e.preventDefault();
    const b = $('.foot .btn.primary', x.el);
    b.disabled = true; err.classList.add('hidden');
    try { if (await onSave(x) !== false) { x.close(); Cv.refresh(); } } catch (er) { x.fail(er); } finally { b.disabled = false; }
  };
  return x;
}
const cvSelect = (id, list, val, more = '') => `<select class="inp" id="${id}" ${more}>${list.map(([k, n]) => `<option value="${esc(k)}" ${String(k) === String(val) ? 'selected' : ''}>${esc(n)}</option>`).join('')}</select>`;
const cvPick = (id, kind, val, label = 'Calendar') => { const l = cvWritable(kind); return `<label class="f"><span>${label}</span>${cvSelect(id, l.map((x) => [x.id, x.name]), val, l.length < 2 ? 'disabled' : '')}</label>`; };
const cvDefault = (kind) => { const l = cvWritable(kind); return (l.find((x) => x.id === cvGet('last.' + kind)) || l.find((x) => !Cv.hidden.has(x.id)) || l[0])?.id; };

// Notes can hold a small web page (Google writes them so): only its text is shown.
function cvPlain(s) {
  if (!/<(br|p|b|i|u|a|ul|ol|li|div|span|html|table)[\s>/]/i.test(s)) return s;
  const d = new DOMParser().parseFromString(s.replace(/<(br|\/p|\/div|\/li|\/tr)\s*\/?>/gi, '\n'), 'text/html');
  $$('style,script', d).forEach((x) => x.remove());
  return d.body.textContent.replace(/\n{3,}/g, '\n\n').trim();
}
const cvLink = (url, text = url) => (Cv.core.linkOk(url) ? `<a href="${esc(url)}" target="_blank" rel="noopener noreferrer">${esc(text)}</a>` : esc(text));
const cvText = (s) => cvPlain(s).split(/(https?:\/\/[^\s<>"']*[^\s<>"'.,;:!?)\]])/i).map((x, i) => (i % 2 ? cvLink(x) : esc(x))).join('');

// ---------------------------------------------------------------- the page

async function pageCalendar(el, pg, tab) {
  Cv.core ??= await import($('link[rel="calendar-core"]').href);
  if (!tab || !['tasks', 'contacts'].includes(tab)) await hjLoad().catch(() => {}); // without it, the calendar is as it was
  if (pg.dead) return;
  const to = location.hash.replace(/^#\/calendars\/?/, '').split('/'); // the search leads to one day, or to one contact
  if (/^\d{4}-\d\d-\d\d$/.test(to[0])) { const d = Date.parse(to[0]) / CV_DAY; if (Number.isFinite(d)) Cv.day = d; }
  if (to[0] === 'contacts' && to[2]) try { Cv.person = to.slice(1).map(decodeURIComponent).join('/'); } catch { /* the list, then */ }
  Cv.day ??= cvToday();
  tab = ['tasks', 'contacts'].includes(tab) ? tab : '';
  el.classList.add('cv-page');
  el.innerHTML = `<div class="cv-head"><h1>Calendar &amp; contacts</h1>
    <nav class="lg-tabs" aria-label="Calendar and contacts">${[['', 'Calendar'], ['tasks', 'Tasks'], ['contacts', 'Contacts']].map(([k, n]) => `<button data-tab="${k}" class="${k === tab ? 'on' : ''}" ${k === tab ? 'aria-current="page"' : ''}>${n}</button>`).join('')}</nav></div>
    <div class="cv-say" role="status"></div><div class="cv-body"><div class="muted"><span class="spin"></span> Loading…</div></div>`;
  $$('[data-tab]', el).forEach((b) => { b.onclick = () => { location.hash = '#/calendars' + (b.dataset.tab ? '/' + b.dataset.tab : ''); }; });
  const body = $('.cv-body', el), say = $('.cv-say', el);
  let ui = null, busy = null;
  const problem = (e) => {
    const bad = [...Cv.events.values(), ...Cv.tasks.values(), ...Cv.contacts.values()].find((l) => l.error);
    say.innerHTML = !Cv.on ? '<div class="note">The calendar server is switched off. ' + (S.me.person ? 'Ask the owner of this RaidPilot.' : '<a href="#/settings">Switch it on in Settings</a> to use this page.') + '</div>'
      : e ? `<div class="err">${esc(e)} <span class="small">Trying again by itself.</span></div>` : bad ? `<div class="err">${esc(bad.error)}</div>` : '';
  };
  const load = async () => {
    if (pg.dead) return;
    let left = [];
    const slow = setInterval(() => { if (!pg.dead && left.length) say.innerHTML = `<p class="muted small"><span class="spin"></span> Still reading ${left.map((n) => `<bdi>${esc(n)}</bdi>`).join(', ')}. The first time can take a while.</p>`; }, 1500);
    try {
      const [kind, from, to] = ui.need();
      await cvLoad(kind, from, to, (names, first) => { left = names; if (!first && !pg.dead && Cv.on) ui.draw(); });
      if (!pg.dead) problem(Cv.error);
    } catch (e) { if (!pg.dead) problem(e.message); }
    clearInterval(slow);
    if (pg.dead) return;
    body.classList.toggle('hidden', !Cv.on);
    if (Cv.on) ui.draw();
  };
  // One at a time: a change while it's loading is brought in right after.
  Cv.refresh = () => (busy = (busy || Promise.resolve()).then(load));
  ui = { '': cvCalendar, tasks: cvTasks, contacts: cvContacts }[tab](body, pg);
  await Cv.refresh();
  every(pg, 20000, Cv.refresh);
  const seen = () => { if (!document.hidden) Cv.refresh(); };
  document.addEventListener('visibilitychange', seen);
  pg.onLeave = () => { document.removeEventListener('visibilitychange', seen); ui.leave?.(); };
}

// The list of calendars beside the page. A tick shows or hides one, on this browser.
function cvSide(kind, draw) {
  const el = document.createElement('aside');
  el.className = 'cv-side';
  el.setAttribute('aria-label', 'Calendars');
  const paint = () => {
    const list = Cv.items.filter((x) => x.kind === 'calendar' && !(kind === 'tasks' && x.readOnly));
    el.innerHTML = `<h2>Calendars</h2>${list.map((x) => `<label class="cv-cal" style="${cvPaint(x)}"><input type="checkbox" data-id="${esc(x.id)}" ${Cv.hidden.has(x.id) ? '' : 'checked'}><span dir="auto">${esc(x.name)}</span></label>`).join('') || '<p class="muted small">There\'s no calendar yet.</p>'}
      ${kind === 'tasks' ? '' : `<label class="f cv-ws"><span>Week starts on</span>${cvSelect('cvWeek', [['', 'Automatic'], ['6', 'Saturday'], ['0', 'Sunday'], ['1', 'Monday']], cvGet('week', ''))}</label>`}
      ${kind === 'tasks' ? '' : '<button class="btn sm cv-hol" data-hol>Public holidays…</button>' + hjSide()}
      <a class="small" href="#/settings/calendars">Calendars and devices</a>`;
    if ($('[data-hol]', el)) $('[data-hol]', el).onclick = () => cvHolidays();
    hjSideReady(el, draw);
    $$('[data-id]', el).forEach((c) => { c.onchange = () => { Cv.hidden[c.checked ? 'delete' : 'add'](c.dataset.id); cvSet('hidden', [...Cv.hidden]); draw(); }; });
    if ($('#cvWeek', el)) $('#cvWeek', el).onchange = (e) => { cvSet('week', e.target.value); draw(true); };
  };
  return { el, paint };
}

// ---------------------------------------------------------------- the calendar

// An event that comes round every second would fill a day with thousands and hold up the page. So one
// event is shown at most this often a day, and a day draws at most so many, saying how many it left out.
const CV_OFTEN = 100, CV_FULL = 300;

// cvEvents lists what's shown from one day to another, in order.
function cvEvents(from, to) {
  const out = [], key = from + '|' + to;
  for (const it of Cv.items) {
    if (it.kind !== 'calendar' || Cv.hidden.has(it.id)) continue;
    for (const e of Cv.events.get(it.id)?.entries || []) {
      if (e.key !== key) {
        e.key = key; e.occ = [];
        // One broken file must not take the others with it.
        try { e.file ??= Cv.core.openFile(e.data); if (e.file) e.occ = Cv.core.occurrences(e.file, from, to); } catch (er) { console.warn(e.name, er); }
        e.often = false;
        if (e.occ.length > CV_OFTEN) { const n = new Map(), all = e.occ.length; e.occ = e.occ.filter((o) => { n.set(o.day, (n.get(o.day) || 0) + 1); return n.get(o.day) <= CV_OFTEN; }); e.often = e.occ.length < all; }
      }
      for (const o of e.occ) { o.e = e; o.it = it; out.push(o); }
    }
  }
  out.push(...hjDays(from, to, out));
  return out.sort((a, b) => a.day - b.day || b.allDay - a.allDay || a.start - b.start || b.lastDay - a.lastDay || a.title.localeCompare(b.title));
}
const cvWhen = (o) => {
  const d = { weekday: 'short', day: 'numeric', month: 'short' };
  if (o.allDay) return o.day === o.lastDay ? cvDate(o.day) : `${cvDate(o.day, d)} – ${cvDate(o.lastDay, { ...d, year: 'numeric' })}`;
  const last = Cv.core.localDay(o.end);
  if (last === o.day || o.lastDay === o.day) return `${cvDate(o.day)}, ${cvTime(o.start)}${o.end > o.start ? ' – ' + cvTime(o.end) : ''}`;
  return `${cvDate(o.day, d)}, ${cvTime(o.start)} – ${cvDate(last, d)}, ${cvTime(o.end)}`;
};
const cvName = (o) => o.title || '(No title)';
const cvAria = (o) => esc(`${cvName(o)}, ${cvWhen(o)}, ${o.it.name}${o.off ? ', cancelled' : ''}`);
const cvUnsure = (o) => (o.hijri ? o.hijri.how === 'expected' : o.it.holidays) && (o.hijri || /^X-S71-HOLIDAY:[^|]*\|(expected|one)\|/m.test(o.e.data)); // a holiday that isn't certain is drawn with a broken edge
const cvLong = (o) => o.allDay || o.end - o.start >= CV_DAY; // shown along the top, not among the hours

// cvLanes gives each event a line of its own where they share a day: [{ o, a, b, lane }], a and b in days from the first.
function cvLanes(list, from, to) {
  const ends = [];
  let day = -1, next = 0; // the lines before next are taken on this day
  return list.filter((o) => o.day <= to && o.lastDay >= from).sort((a, b) => Math.max(a.day, from) - Math.max(b.day, from) || cvLong(b) - cvLong(a) || b.lastDay - a.lastDay || a.start - b.start).map((o) => {
    const a = Math.max(o.day, from) - from, b = Math.min(o.lastDay, to) - from;
    if (a !== day) { day = a; next = 0; }
    while (next < ends.length && ends[next] >= a) next++;
    ends[next] = b;
    return { o, a, b, lane: next++ };
  });
}

function cvCalendar(body, pg) {
  const C = Cv.core;
  let shown = [], drawn = '', scrolled = false;
  body.innerHTML = `<div class="cv-bar"><button class="btn" data-go="0">Today</button><button class="btn icon" data-go="-1" aria-label="Earlier">‹</button><button class="btn icon" data-go="1" aria-label="Later">›</button>
      <h2 class="cv-title" aria-live="polite"></h2><div class="cv-views" role="group" aria-label="View">${[['month', 'Month'], ['week', 'Week'], ['day', 'Day'], ['list', 'List']].map(([k, n]) => `<button data-view="${k}">${n}</button>`).join('')}</div>
      <button class="btn cv-hj-on" data-hijri aria-pressed="false">Hijri</button>
      <button class="btn primary" data-new>New event</button></div>
    <div class="cv-cols"><div class="cv-main"></div></div>`;
  const main = $('.cv-main', body), side = cvSide('events', (again) => (again ? go(0, true) : draw()));
  $('.cv-cols', body).appendChild(side.el);
  const view = () => (cvNarrow() && Cv.view === 'week' ? 'day' : Cv.view);
  const weekOf = (day) => day - ((new Date(day * CV_DAY).getUTCDay() - cvWeekStart() + 7) % 7);
  const range = () => {
    const v = view(), d = new Date(Cv.day * CV_DAY), y = d.getUTCFullYear(), m = d.getUTCMonth();
    if (v === 'month' && hjByMonths()) { const h = hjOf(Cv.day); return [weekOf(h.start), weekOf(h.start + h.days - 1) + 6]; }
    if (v === 'month') { const a = weekOf(Date.UTC(y, m, 1) / CV_DAY); return [a, weekOf(Date.UTC(y, m + 1, 0) / CV_DAY) + 6]; }
    if (v === 'week') { const a = weekOf(Cv.day); return [a, a + 6]; }
    return v === 'day' ? [Cv.day, Cv.day] : [Cv.day, Cv.day + 29];
  };
  const go = (n, stay) => {
    const v = view(), d = new Date(Cv.day * CV_DAY);
    if (!n && !stay) Cv.day = cvToday();
    else if (v === 'month' && n && hjByMonths()) { const h = hjOf(Cv.day), to = hjOf(n < 0 ? h.start - 1 : h.start + h.days); Cv.day = to.start + Math.min(h.d, to.days) - 1; } else if (v === 'month' && n) { const y = d.getUTCFullYear(), m = d.getUTCMonth() + n; Cv.day = Math.min(Date.UTC(y, m, d.getUTCDate()), Date.UTC(y, m + 1, 0)) / CV_DAY; } else Cv.day += n * (v === 'week' ? 7 : v === 'day' ? 1 : 30);
    draw(); Cv.refresh(); // what's there already at once, the rest when it has come
  };
  const show = (day, v) => { Cv.day = day; Cv.view = v; cvSet('view', v); scrolled = false; draw(); Cv.refresh(); };

  const chip = (o, style, cls = '') => {
    const i = shown.push(o) - 1, long = cvLong(o);
    return `<button class="cv-ev ${long ? 'full' : ''} ${o.off ? 'off' : ''} ${cvUnsure(o) ? 'unsure' : ''} ${cls}" style="${cvPaint(o.it)};${style}" data-i="${i}" aria-label="${cvAria(o)}">${long ? '' : `<span class="tm">${cvTime(o.start)}</span>`}<span class="tt" dir="auto">${esc(cvName(o))}</span></button>`;
  };
  // A day's events below one another, for the phone's month and for the list.
  const more = (list) => (list.length > CV_FULL ? `<p class="muted small cv-rest">${list.length - CV_FULL} more on this day aren't shown.</p>` : '');
  const rows = (day, list) => list.slice(0, CV_FULL).map((o) => {
    const i = shown.push(o) - 1, tm = o.allDay || (o.day < day && o.lastDay > day) ? 'All day' : o.day < day ? 'until ' + cvTime(o.end) : cvTime(o.start);
    return `<button class="cv-row ${o.off ? 'off' : ''}" style="${cvPaint(o.it)}" data-i="${i}" aria-label="${cvAria(o)}"><span class="tm">${tm}</span><span class="cv-stripe"></span><span class="tx"><b dir="auto">${esc(cvName(o))}</b>${o.place ? `<span class="dim small" dir="auto">${esc(o.place)}</span>` : ''}</span></button>`;
  }).join('') + more(list);
  const on = (list, day) => list.filter((o) => o.day <= day && o.lastDay >= day);
  // The month in the middle: a day is outside it by the calendar the months go by.
  const outside = (d) => (hjByMonths() ? hjOf(d).id !== hjOf(Cv.day).id : new Date(d * CV_DAY).getUTCMonth() !== new Date(Cv.day * CV_DAY).getUTCMonth());
  const dayBtn = (d, inMonth) => `<button class="cv-dn ${d === cvToday() ? 'today' : ''} ${inMonth && outside(d) ? 'out' : ''}" data-day="${d}" aria-label="${esc(cvDay(d))}">${hjNumber(d)}</button>${hjBeside(d)}`;
  const heads = (a, n = 7) => Array.from({ length: n }, (_, i) => `<div class="cv-wd">${esc(cvDate(a + i, { weekday: 'short' }))}</div>`).join('');

  function month(a, b, list) {
    const weeks = (b - a + 1) / 7;
    if (cvNarrow()) {
      let h = `<div class="cv-month small">${heads(a)}`;
      for (let d = a; d <= b; d++) {
        const l = on(list, d), out = outside(d);
        h += `<button class="cv-cell ${d === Cv.day ? 'on' : ''} ${out ? 'out' : ''} ${d === cvToday() ? 'today' : ''}" data-pick="${d}" aria-pressed="${d === Cv.day}" aria-label="${esc(cvDay(d))}, ${l.length} ${l.length === 1 ? 'event' : 'events'}"><span class="n">${hjNumber(d)}</span>${hjBeside(d, true)}<span class="cv-dots">${[...new Set(l.map((o) => cvColor(o.it)))].slice(0, 4).map((c) => `<i style="background:${c}"></i>`).join('')}</span></button>`;
      }
      const l = on(list, Cv.day);
      return h + `</div><h3 class="cv-dayname">${esc(cvDay(Cv.day))}</h3><div class="cv-list">${rows(Cv.day, l) || '<p class="muted">Nothing on this day.</p>'}</div>`;
    }
    const room = innerHeight - main.offsetTop - 60, high = Math.max(112, Math.floor(room / weeks)), most = Math.floor((high - 32) / 23);
    let h = `<div class="cv-month">${heads(a)}`;
    for (let w = a; w <= b; w += 7) {
      const lanes = cvLanes(list, w, w + 6), deep = Array(7).fill(0);
      for (const x of lanes) for (let i = x.a; i <= x.b; i++) deep[i] = Math.max(deep[i], x.lane + 1);
      // Where a day has more than fit, its last line says how many more.
      const lim = deep.map((n) => (n > most ? most - 1 : most)), hid = Array(7).fill(0);
      let ev = '';
      for (const x of lanes) {
        let fits = true;
        for (let i = x.a; i <= x.b; i++) if (x.lane >= lim[i]) fits = false;
        if (!fits) { for (let i = x.a; i <= x.b; i++) hid[i]++; continue; }
        ev += chip(x.o, `left:calc(${x.a / 7 * 100}% + 3px);width:calc(${(x.b - x.a + 1) / 7 * 100}% - 7px);top:${30 + x.lane * 23}px`, (x.o.day < w ? 'from ' : '') + (x.o.lastDay > w + 6 ? 'on' : ''));
      }
      h += `<div class="cv-week" style="height:${high}px">${Array.from({ length: 7 }, (_, i) => `<div class="cv-cell ${outside(w + i) ? 'out' : ''}" data-add="${w + i}">${dayBtn(w + i, true)}</div>`).join('')}${ev}${hid.map((n, i) => (n ? `<button class="cv-more" style="left:calc(${i / 7 * 100}% + 3px);width:calc(${100 / 7}% - 7px);top:${30 + (most - 1) * 23}px" data-day="${w + i}">${n} more</button>` : '')).join('')}</div>`;
    }
    return h + '</div>';
  }

  const HOUR = 46;
  function hours(a, b, list) {
    const n = b - a + 1, all = cvLanes(list.filter(cvLong), a, b), lanes = all.filter((x) => x.lane < CV_OFTEN), deep = lanes.reduce((m, x) => Math.max(m, x.lane + 1), 0), mins = (ms) => { const d = new Date(ms); return d.getHours() * 60 + d.getMinutes(); };
    const col = (d) => {
      const all = on(list, d).filter((o) => !cvLong(o)), l = all.slice(0, CV_FULL).map((o) => { const s = o.day < d ? 0 : mins(o.start), e = o.lastDay > d ? 1440 : mins(o.end) || 1440; return { o, s, e: Math.max(o.end > o.start ? e : s, s + 26) }; }).sort((x, y) => x.s - y.s || y.e - x.e);
      let h = '', group = [], end = 0;
      const flush = () => { const w = Math.max(...group.map((x) => x.c + 1), 1); for (const x of group) h += chip(x.o, `top:${x.s / 60 * HOUR}px;height:${(Math.min(x.e, 1440) - x.s) / 60 * HOUR - 2}px;left:${x.c / w * 100}%;width:calc(${100 / w}% - 4px)`, x.e - x.s < 50 ? 'box low' : 'box'); group = []; };
      for (const x of l) {
        if (group.length && x.s >= end) flush();
        end = group.length ? Math.max(end, x.e) : x.e;
        const used = new Set(group.filter((y) => y.e > x.s).map((y) => y.c));
        x.c = 0; while (used.has(x.c)) x.c++;
        group.push(x);
      }
      flush();
      return `<div class="cv-col" data-col="${d}">${more(all)}${h}${d === cvToday() ? `<div class="cv-now" style="top:${mins(Date.now()) / 60 * HOUR}px"></div>` : ''}</div>`;
    };
    return `<div class="cv-hours" style="--n:${n};--h:${HOUR}px"><div class="cv-top"><div></div>${Array.from({ length: n }, (_, i) => `<div class="cv-wd">${esc(cvDate(a + i, { weekday: 'short' }))} ${dayBtn(a + i)}</div>`).join('')}
        <div class="cv-gut">All day${all.length > lanes.length ? `<br>${all.length - lanes.length} more` : ''}</div><div class="cv-long" style="height:${Math.max(deep, 1) * 23 + 6}px" data-long="${a}">${lanes.map((x) => chip(x.o, `left:calc(${x.a / n * 100}% + 2px);width:calc(${(x.b - x.a + 1) / n * 100}% - 5px);top:${3 + x.lane * 23}px`)).join('')}</div></div>
      <div class="cv-scroll"><div class="cv-gut">${Array.from({ length: 23 }, (_, i) => `<span style="top:${(i + 1) * HOUR}px">${cvTime(new Date(2026, 0, 1, i + 1).getTime())}</span>`).join('')}</div>${Array.from({ length: n }, (_, i) => col(a + i)).join('')}</div></div>`;
  }

  function agenda(a, b, list) {
    let h = '', n = 0;
    for (let d = a; d <= b; d++) {
      const l = on(list, d);
      if (!l.length) continue;
      if ((n += Math.min(l.length, CV_FULL)) > 1500) { h += '<p class="muted">There\'s more than fits here. Pick a later day to see it.</p>'; break; }
      h += `<h3 class="cv-dayname ${d === cvToday() ? 'today' : ''}">${esc(cvDay(d))}</h3><div class="cv-list">${rows(d, l)}</div>`;
    }
    return h || '<p class="empty">Nothing in these 30 days.</p>';
  }

  const title = (a, b) => {
    const v = view(), o = { day: 'numeric', month: 'short' };
    if (v === 'month') return cvDate(Cv.day, { month: 'long', year: 'numeric' });
    return v === 'day' ? cvDate(Cv.day, cvNarrow() ? { weekday: 'short', day: 'numeric', month: 'short', year: 'numeric' } : undefined) : `${cvDate(a, new Date(a * CV_DAY).getUTCFullYear() === new Date(b * CV_DAY).getUTCFullYear() ? o : { ...o, year: 'numeric' })} – ${cvDate(b, { ...o, year: 'numeric' })}`;
  };
  function draw() {
    if (pg.dead) return;
    const v = view(), [a, b] = range(), list = cvEvents(a, b);
    shown = [];
    const t = hjTitle(title(a, b), v, a, b);
    $('.cv-title', body).innerHTML = esc(t[0]) + (t[1] ? `<small>${esc(t[1])}</small>` : '');
    $('[data-hijri]', body).setAttribute('aria-pressed', Hj.on); $('[data-hijri]', body).classList.toggle('on', Hj.on);
    $$('[data-view]', body).forEach((x) => { const y = x.dataset.view === v; x.classList.toggle('on', y); x.setAttribute('aria-pressed', y); });
    side.paint();
    const h = v === 'month' ? month(a, b, list) : v === 'list' ? agenda(a, b, list) : hours(a, b, list);
    if (h === drawn) return; // nothing new: leave the page as it is, with whatever has the focus
    const top = $('.cv-scroll', main)?.scrollTop, f = main.contains(document.activeElement) ? document.activeElement : null, at = f && ['day', 'pick', 'i'].map((k) => (f.dataset[k] !== undefined ? `[data-${k}="${f.dataset[k]}"]` : '')).join('');
    main.innerHTML = drawn = h;
    if (at) $(at, main)?.focus({ preventScroll: true });
    const s = $('.cv-scroll', main);
    if (s) { s.scrollTop = scrolled && top !== undefined ? top : Math.max(0, ((a <= cvToday() && cvToday() <= b ? Math.min(new Date().getHours(), 17) : 8) - 1) * HOUR); scrolled = true; }
  }

  main.onclick = (e) => {
    const t = e.target.closest('[data-i],[data-day],[data-pick]') || e.target.closest('[data-add],[data-col],[data-long]');
    if (!t) return;
    if (t.dataset.i !== undefined) return cvOpen(shown[+t.dataset.i]);
    if (t.dataset.day !== undefined) return show(+t.dataset.day, 'day');
    if (t.dataset.pick !== undefined) { Cv.day = +t.dataset.pick; draw(); return Cv.refresh(); }
    if (t.dataset.add !== undefined) return cvEdit(null, { day: +t.dataset.add });
    const box = t.getBoundingClientRect();
    if (t.dataset.long !== undefined) return cvEdit(null, { day: +t.dataset.long + Math.floor((e.clientX - box.left) / box.width * (range()[1] - range()[0] + 1)), allDay: true });
    const m = Math.min(Math.max(Math.floor((e.clientY - box.top) / HOUR * 2) * 30, 0), 1410);
    cvEdit(null, { day: +t.dataset.col, clock: `${String(Math.floor(m / 60)).padStart(2, '0')}:${m % 60 ? '30' : '00'}` });
  };
  $$('[data-go]', body).forEach((b) => { b.onclick = () => go(+b.dataset.go); });
  $$('[data-view]', body).forEach((b) => { b.onclick = () => show(Cv.day, b.dataset.view); });
  $('[data-hijri]', body).onclick = () => hjToggle(draw);
  $('[data-new]', body).onclick = () => cvEdit(null, { day: Cv.day });
  let timer;
  const size = new ResizeObserver(() => { clearTimeout(timer); timer = setTimeout(draw, 120); });
  size.observe(body.closest('.page'));
  return { need: () => ['events', ...range()], draw, leave: () => { size.disconnect(); clearTimeout(timer); } };
}

// ---------------------------------------------------------------- one event

const CV_ANSWER = { ACCEPTED: 'comes', DECLINED: 'doesn\'t come', TENTATIVE: 'maybe' };
const cvUnits = (m) => { const [n, u] = m % 10080 === 0 ? [m / 10080, 'week'] : m % 1440 === 0 ? [m / 1440, 'day'] : m % 60 === 0 ? [m / 60, 'hour'] : [m, 'minute']; return `${n} ${u}${n === 1 ? '' : 's'}`; };
function cvAlarm(min, allDay) {
  if (min === null) return 'Another kind of reminder';
  if (!allDay) return min === 0 ? 'At the start' : cvUnits(Math.abs(min)) + (min > 0 ? ' before' : ' after the start');
  const d = Math.ceil(min / 1440), at = cvAt(cvToday(), `${Math.floor((d * 1440 - min) / 60)}:${(d * 1440 - min) % 60}`);
  return `${d === 0 ? 'On the day' : d === 1 ? 'The day before' : d === 7 ? 'A week before' : d > 0 ? d + ' days before' : 'Later'} at ${cvTime(at)}`;
}

function cvOpen(o) {
  if (o.hijri) return hjOpen(o);
  const C = Cv.core, d = C.details(o.ev, o.cal, o), series = o.cal.main && C.details(o.cal.main, o.cal), rule = o.repeats && series ? series.rule : '';
  const line = (k, html) => (html ? `<div class="cv-line">${icon(k, 18)}<div>${html}</div></div>` : '');
  let there = '';
  if (d.zone) { try { const f = new Intl.DateTimeFormat(undefined, { timeZone: d.zone, timeStyle: 'short' }); if (f.format(d.start) !== new Intl.DateTimeFormat(undefined, { timeStyle: 'short' }).format(d.start)) there = `${f.format(d.start)} in ${d.zone.split('/').pop().replace(/_/g, ' ')}`; } catch { /* a zone only the file knows */ } }
  const x = dialog(`<div class="body cv-view"><h3 dir="auto"><span class="cal-dot" style="background:${cvColor(o.it)}"></span>${esc(cvName(o))}</h3>
      ${o.off ? '<p><span class="pill bad">Cancelled</span></p>' : ''}
      ${line('clock', `${esc(cvWhen(o))}${Hj.on ? `<br><span class="dim small">${esc(hjText(o.day) + (o.lastDay > o.day ? ' – ' + hjText(o.lastDay) : ''))}</span>` : ''}${there ? `<br><span class="dim small">${esc(there)}</span>` : ''}${rule ? `<br><span class="muted">${esc(C.ruleText(rule, series.day))}</span>` : o.repeats ? '<br><span class="muted">Repeats on chosen dates</span>' : ''}${o.e.often ? `<br><span class="muted">Only the first ${CV_OFTEN} of each day are shown.</span>` : ''}`)}
      ${line('timeline', d.place ? `<span dir="auto" class="cv-pre">${cvText(d.place)}</span>` : '')}
      ${line('bell', d.alarms.length ? esc(d.alarms.map((m) => cvAlarm(m, d.allDay)).join(', ')) : '')}
      ${line('link', d.url ? cvLink(d.url) : '')}
      ${line('users', d.people.length ? `${d.organizer ? `<span class="muted">Invited by</span> <span dir="auto">${esc(d.organizer.name)}</span><br>` : ''}${d.people.slice(0, 60).map((p) => `<span dir="auto">${esc(p.name)}</span>${CV_ANSWER[p.answer] ? ` <span class="dim small">${CV_ANSWER[p.answer]}</span>` : ''}`).join('<br>')}` : '')}
      ${line('calendars', `<span dir="auto">${esc(o.it.name)}</span>`)}
      ${d.notes ? `<div class="cv-notes cv-pre" dir="auto">${cvText(d.notes)}</div>` : ''}
      ${o.it.holidays ? '' : o.it.readOnly ? '<p class="note">This comes from the contact\'s birthday. Change it there.</p>' : d.people.length ? '<p class="note">Changes you make here aren\'t sent to the others.</p>' : ''}</div>
    <div class="foot">${o.it.readOnly ? '' : '<button class="btn danger" data-del>Delete</button><span class="cv-gap"></span><button class="btn primary" data-edit>Edit</button>'}<button class="btn" data-close>Close</button></div>`);
  ($('[data-edit]', x.el) || $('[data-close]', x.el)).focus();
  if (o.it.holidays) holEvent(o, x);
  if (o.it.readOnly) return;
  $('[data-edit]', x.el).onclick = () => { x.close(); cvEdit(o); };
  $('[data-del]', x.el).onclick = async () => { const w = o.repeats ? await cvWhich('Delete a repeating event', ['one', 'later', 'all'], 'Delete', d.people.length) : 'all'; if (w) { x.close(); cvRemove(o, w); } };
}

// cvWhich asks how much of a series is meant.
function cvWhich(title, ways, ok, note) {
  const names = { one: 'Only this one', later: 'This one and later ones', all: 'All of them' };
  return new Promise((res) => {
    const x = dialog(`<form><div class="body"><h3>${esc(title)}</h3>${ways.map((w, i) => `<p><label class="radio"><input type="radio" name="w" value="${w}" ${i ? '' : 'checked'}> ${names[w]}</label></p>`).join('')}${note ? '<p class="dim small">The others aren\'t told.</p>' : ''}</div><div class="foot"><button class="btn primary">${esc(ok)}</button><button class="btn" type="button" data-close>Cancel</button></div></form>`);
    $('input', x.el).focus();
    x.el.parentNode.addEventListener('click', (e) => { if (e.target === x.el.parentNode || e.target.closest('[data-close]')) res(''); });
    $('form', x.el).onsubmit = (e) => { e.preventDefault(); const v = $('input:checked', x.el).value; x.close(); res(v); };
  });
}

async function cvRemove(o, which) {
  const { e, it } = o, r = Cv.core.removeEvent(e.data, o, which);
  try {
    if (r.gone) { await cvDel(it.id, e.name, e.etag); cvUndo(`“${cvName(o)}” is deleted`, () => cvPut(it.id, e.name, e.data)); } else { const n = await cvPut(it.id, e.name, r.text, e.etag); cvUndo(which === 'one' ? 'This one is deleted' : 'This one and later ones are deleted', () => cvPut(it.id, e.name, e.data, n.etag)); }
  } catch (er) { toast(er.message, 'bad'); }
  Cv.refresh();
}

// cvEdit opens the form: for an event, or with { day, clock, allDay } for a new one.
function cvEdit(o, at = {}) {
  const C = Cv.core, zone = C.localZone();
  if (!o && !cvWritable('calendar').length) { toast('Make a calendar first, under Calendars and devices', 'bad'); return; }
  let was;
  if (o) was = C.details(o.ev, o.cal, o); else {
    const next = new Date(); next.setHours(next.getHours() + 1, 0, 0, 0);
    const start = cvAt(at.day, at.clock || (at.day === cvToday() && next.getHours() ? cvClock(next.getTime()) : '09:00'));
    was = { title: '', allDay: !!at.allDay, start, end: start + 36e5, day: at.day, lastDay: at.day, place: '', notes: '', rule: '', alarms: [], people: [] };
  }
  if (o?.repeats && o.cal.main) was.rule = C.details(o.cal.main, o.cal).rule;
  let f = { ...was, alarms: [...was.alarms] };
  const ruleDay = o?.repeats ? Math.floor(o.id / CV_DAY) : was.day; // the day its rule is about, also when this one was moved
  let R = C.ruleForm(was.rule, ruleDay), touched = false;
  if (f.allDay) { f.start = cvAt(f.day, '09:00'); f.end = f.start + 36e5; }
  const x = cvForm(o ? 'Change the event' : 'New event', `
      <label class="f"><span>Title</span><input class="inp" id="cvTitle" dir="auto" maxlength="2000" value="${esc(f.title)}"></label>
      <label class="switch cv-sw"><input type="checkbox" id="cvAll" ${f.allDay ? 'checked' : ''}> All day</label>
      <div class="cv-two"><div class="f"><label for="cvD1">Starts</label><div class="cv-dt"><input class="inp" type="date" id="cvD1" required><input class="inp" type="time" id="cvT1" required aria-label="Start time"></div></div>
        <div class="f"><label for="cvD2">Ends</label><div class="cv-dt"><input class="inp" type="date" id="cvD2" required><input class="inp" type="time" id="cvT2" required aria-label="End time"></div></div></div>
      <div class="cv-two">${cvPick('cvCal', 'calendar', o ? o.it.id : cvDefault('calendar'))}<label class="f"><span>Repeat</span>${cvSelect('cvFreq', [['', 'Never'], ['DAILY', 'Every day'], ['WEEKLY', 'Every week'], ['MONTHLY', 'Every month'], ['YEARLY', 'Every year'], ...(R.freq === 'KEEP' ? [['KEEP', 'As it is now']] : [])], R.freq)}</label></div>
      <div id="cvRule"></div>
      <div class="f"><span class="cv-lab">Reminders</span><div id="cvAlarms"></div></div>
      <label class="f"><span>Place</span><input class="inp" id="cvPlace" dir="auto" maxlength="2000" value="${esc(f.place)}"></label>
      <label class="f"><span>Notes</span><textarea class="inp" id="cvNotes" dir="auto" rows="4">${esc(f.notes)}</textarea></label>
      ${was.people.length ? '<p class="note">Changes you make here aren\'t sent to the others.</p>' : ''}`, save);
  const q = (id) => $('#' + id, x.el);

  const times = () => { q('cvD1').value = cvIso(f.allDay ? f.day : C.localDay(f.start)); q('cvD2').value = cvIso(f.allDay ? f.lastDay : C.localDay(f.end)); q('cvT1').value = cvClock(f.start); q('cvT2').value = cvClock(f.end); for (const t of ['cvT1', 'cvT2']) q(t).classList.toggle('hidden', f.allDay); };
  const day = () => (f.allDay ? f.day : C.localDay(f.start));
  const read = (which) => {
    const a = cvFromIso(q('cvD1').value), b = cvFromIso(q('cvD2').value), t1 = q('cvT1').value || '00:00', t2 = q('cvT2').value || '00:00';
    if (a === null || b === null) return;
    const before = day();
    if (f.allDay) { const len = f.lastDay - f.day; f.day = a; f.lastDay = which === 1 ? a + len : b; } else { const len = f.end - f.start; f.start = cvAt(a, t1); f.end = which === 1 ? f.start + len : cvAt(b, t2); f.day = a; f.lastDay = Math.max(a, C.localDay(f.end - 1)); }
    // "Every Thursday" follows when the day is changed to a Friday.
    if (day() !== before && R.freq === 'WEEKLY') { const w = (d) => new Date(d * CV_DAY).getUTCDay(); R.days = [...new Set(R.days.map((d) => (d === w(before) ? w(day()) : d)))]; }
    times(); rule();
  };
  for (const [id, n] of [['cvD1', 1], ['cvT1', 1], ['cvD2', 2], ['cvT2', 2]]) q(id).onchange = () => read(n);
  q('cvAll').onchange = (e) => {
    if (e.target.checked) { f.day = C.localDay(f.start); f.lastDay = Math.max(f.day, C.localDay(f.end - 1)); f.allDay = true; } else { const end = cvClock(f.end); f.start = cvAt(f.day, cvClock(f.start)); f.end = cvAt(f.lastDay, end); if (f.end <= f.start) f.end = f.start + 36e5; f.allDay = false; }
    times(); alarms();
  };

  function rule() {
    const d = day(), n = C.nthText(d), box = q('cvRule');
    if (!R.freq || R.freq === 'KEEP') { box.innerHTML = ''; return; }
    if (R.on === 'nth' && n.n > 4) R.on = 'last';
    if (R.on === 'last' && !n.last) R.on = 'nth';
    const unit = { DAILY: 'days', WEEKLY: 'weeks', MONTHLY: 'months', YEARLY: 'years' }[R.freq], ws = cvWeekStart();
    box.innerHTML = `<div class="cv-rule"><div class="row"><span>Every</span><input class="inp cv-num" type="number" min="1" max="999" id="cvEvery" value="${R.every}" aria-label="How many ${unit}"><span>${unit}</span></div>
      ${R.freq === 'WEEKLY' ? `<div class="cv-days" role="group" aria-label="On which days">${Array.from({ length: 7 }, (_, i) => (i + ws) % 7).map((w) => `<button type="button" data-wd="${w}" class="${R.days.includes(w) ? 'on' : ''}" aria-pressed="${R.days.includes(w)}" aria-label="${esc(C.weekday(w))}">${esc(C.weekday(w, 'short'))}</button>`).join('')}</div>` : ''}
      ${R.freq === 'MONTHLY' ? cvSelect('cvOn', [['day', `On day ${n.d}`], ...(n.n < 5 ? [['nth', `On the ${n.words} ${C.weekday(n.wd)}`]] : []), ...(n.last ? [['last', `On the last ${C.weekday(n.wd)}`]] : [])], R.on, 'aria-label="On which day"') : ''}
      <div class="row"><span>Ends</span>${cvSelect('cvEnd', [['never', 'Never'], ['until', 'On a day'], ['count', 'After a number of times']], R.end, 'aria-label="Ends" style="width:auto"')}
        ${R.end === 'until' ? `<input class="inp cv-date" type="date" id="cvUntil" required aria-label="Last day" value="${cvIso(R.until ?? d + 30)}">` : R.end === 'count' ? `<input class="inp cv-num" type="number" min="1" max="9999" id="cvCount" value="${R.count}" aria-label="How many times"><span>times</span>` : ''}</div></div>`;
    const set = (id, fn, again) => { if (q(id)) q(id).onchange = (e) => { touched = true; fn(e.target.value); if (again) rule(); }; };
    set('cvEvery', (v) => { R.every = Math.min(Math.max(parseInt(v, 10) || 1, 1), 999); });
    set('cvOn', (v) => { R.on = v; });
    set('cvEnd', (v) => { R.end = v; if (v === 'until') R.until ??= d + 30; }, true);
    set('cvUntil', (v) => { R.until = cvFromIso(v) ?? R.until; });
    set('cvCount', (v) => { R.count = Math.min(Math.max(parseInt(v, 10) || 1, 1), 9999); });
    $$('[data-wd]', box).forEach((b) => { b.onclick = () => { const w = +b.dataset.wd; touched = true; R.days = R.days.includes(w) ? R.days.filter((y) => y !== w) : [...R.days, w]; if (!R.days.length) R.days = [n.wd]; rule(); $(`[data-wd="${w}"]`, box).focus(); }; });
  }
  q('cvFreq').onchange = (e) => { touched = true; R = e.target.value === 'KEEP' ? C.ruleForm(was.rule, ruleDay) : { ...(R.freq === 'KEEP' ? C.ruleForm('', day()) : R), freq: e.target.value }; if (e.target.value === 'KEEP') touched = false; rule(); };

  function alarms() {
    const base = f.allDay ? [-540, 900, 2340, 9540] : [0, 5, 10, 15, 30, 60, 120, 1440, 2880, 10080];
    q('cvAlarms').innerHTML = f.alarms.map((m, i) => `<div class="cv-al">${m === null ? `<span class="inp cv-fix">${cvAlarm(m)}</span>` : cvSelect('', [...new Set([...base, m])].map((v) => [v, cvAlarm(v, f.allDay)]), m, `data-al="${i}" aria-label="Reminder ${i + 1}"`)}<button class="btn icon" type="button" data-rm="${i}" aria-label="Remove this reminder">✕</button></div>`).join('') + `<button class="btn sm" type="button" id="cvAddAl">Add a reminder</button>`;
    $$('[data-al]', x.el).forEach((s) => { s.onchange = () => { f.alarms[+s.dataset.al] = +s.value; }; });
    $$('[data-rm]', x.el).forEach((b) => { b.onclick = () => { f.alarms.splice(+b.dataset.rm, 1); alarms(); }; });
    q('cvAddAl').onclick = () => { f.alarms.push(base.find((m) => !f.alarms.includes(m) && m !== 0 && m !== 5) ?? base[0]); alarms(); $$('[data-al]', x.el).pop().focus(); };
  }
  times(); rule(); alarms();
  q('cvTitle').focus();

  async function save() {
    const cal = q('cvCal').value;
    Object.assign(f, { title: q('cvTitle').value.trim(), place: q('cvPlace').value.trim(), notes: q('cvNotes').value });
    if (f.notes.trim() === was.notes.replace(/\r/g, '').trim()) f.notes = was.notes; // a text box changes line ends
    if (f.allDay ? f.lastDay < f.day : f.end < f.start) throw new Error('It ends before it starts.');
    if (f.allDay) { f.start = C.dayMs(f.day); f.end = C.dayMs(f.lastDay + 1); } else { f.day = C.localDay(f.start); f.lastDay = Math.max(f.day, C.localDay(f.end - (f.end > f.start ? 1 : 0))); }
    f.rule = touched || (!o && R.freq) ? C.ruleFrom(R, day(), f.allDay, zone, cvWeekStart()) : was.rule;
    if (R.end === 'until' && R.freq && touched && R.until < day()) throw new Error('It stops repeating before it starts.');
    if (!o) {
      const uid = C.newId();
      await cvPut(cal, uid + '.ics', C.newEvent(f, { uid }));
    } else {
      const { e, it } = o, moved = cal !== it.id;
      let which = 'all';
      if (o.repeats) {
        const ways = moved ? ['all'] : f.rule !== was.rule ? ['later', 'all'] : ['one', 'later', 'all'];
        which = await cvWhich('Change a repeating event', ways, 'Save', was.people.length);
        if (!which) return false;
      }
      const uid = C.newId(), r = C.changeEvent(e.data, o, was, f, which, { uid });
      if (r.more) { // the new series first: if the old one can't be cut short, it goes again
        const n = await cvPut(it.id, uid + '.ics', r.more);
        try { await cvPut(it.id, e.name, r.text, e.etag); } catch (er) { await cvDel(it.id, n.name, n.etag).catch(() => {}); throw er; }
      } else { const n = await cvPut(it.id, e.name, r.text, e.etag); if (moved) await cvMove(it.id, e.name, cal, n.etag); }
    }
    cvSet('last.calendar', cal);
    if (Cv.hidden.delete(cal)) cvSet('hidden', [...Cv.hidden]); // else what was just saved wouldn't show
    toast('Saved');
  }
}

// ---------------------------------------------------------------- tasks

const CV_PRIO = [['0', 'None'], ['1', 'High'], ['5', 'Medium'], ['9', 'Low']];
const cvPrio = (p) => (p === 0 ? 0 : p < 5 ? 1 : p === 5 ? 5 : 9);

function cvTasks(body, pg) {
  const C = Cv.core;
  let shown = [], drawn = '';
  body.innerHTML = `<form class="cv-bar cv-quick"><input class="inp" id="cvQuick" dir="auto" maxlength="2000" placeholder="Add a task" aria-label="Add a task"><button class="btn primary">Add</button></form>
    <div class="cv-cols"><div class="cv-main"></div></div>`;
  const main = $('.cv-main', body), side = cvSide('tasks', () => draw());
  $('.cv-cols', body).appendChild(side.el);
  $('form', body).onsubmit = async (e) => {
    e.preventDefault();
    const q = $('#cvQuick', body), title = q.value.trim(), cal = cvDefault('calendar'), uid = C.newId();
    if (!title) return;
    if (!cal) { toast('Make a calendar first, under Calendars and devices', 'bad'); return; }
    q.value = '';
    try { await cvPut(cal, uid + '.ics', C.newTask({ title, notes: '', dueDay: null, priority: 0 }, { uid })); if (Cv.hidden.delete(cal)) cvSet('hidden', [...Cv.hidden]); } catch (er) { q.value = title; toast(er.message, 'bad'); }
    Cv.refresh();
  };
  function draw() {
    if (pg.dead) return;
    side.paint();
    const all = [], today = cvToday(), withDone = cvGet('done', false);
    for (const it of Cv.items) {
      if (it.kind !== 'calendar' || it.readOnly || Cv.hidden.has(it.id)) continue;
      for (const e of Cv.tasks.get(it.id)?.entries || []) {
        try { e.task ??= C.task(C.openFile(e.data)); } catch (er) { console.warn(e.name, er); }
        if (e.task) all.push({ e, it, t: e.task });
      }
    }
    const open = all.filter((x) => !x.t.done && !x.t.off), done = all.filter((x) => x.t.done || x.t.off), names = new Map(all.map((x) => [x.t.uid, x.t.title]));
    const order = (a, b) => (a.t.due ?? Infinity) - (b.t.due ?? Infinity) || (cvPrio(a.t.priority) || 10) - (cvPrio(b.t.priority) || 10) || a.t.title.localeCompare(b.t.title);
    const late = (t) => !t.done && t.due !== null && (t.timed ? t.due < Date.now() : t.dueDay < today);
    shown = [];
    const row = (x) => {
      const i = shown.push(x) - 1, { t } = x, p = cvPrio(t.priority);
      const due = t.due === null ? '' : (t.dueDay === today ? 'Today' : t.dueDay === today + 1 ? 'Tomorrow' : cvDate(t.dueDay, { weekday: 'short', day: 'numeric', month: 'short', ...(Math.abs(t.dueDay - today) > 300 ? { year: 'numeric' } : {}) })) + (t.timed ? ', ' + cvTime(t.due) : '');
      return `<div class="cv-task ${t.done ? 'done' : ''}" style="${cvPaint(x.it)}"><input type="checkbox" data-tick="${i}" ${t.done ? 'checked' : ''} aria-label="Done: ${esc(t.title)}"><button data-i="${i}"><b dir="auto">${esc(t.title || '(No title)')}</b>
        <span class="small dim">${[due && `<span class="${late(t) ? 'cv-late' : ''}">${esc(due)}</span>`, t.repeats && 'Repeats', p && p !== 5 && (p === 1 ? '<span class="cv-late">High priority</span>' : 'Low priority'), t.off && 'Cancelled', t.parent && names.has(t.parent) && `Part of <span dir="auto">${esc(names.get(t.parent))}</span>`, t.notes && 'Has notes'].filter(Boolean).join(' · ')}</span></button></div>`;
    };
    const part = (name, l) => (l.length ? `<h3 class="cv-dayname">${name} <span class="dim">${l.length}</span></h3>${l.sort(order).slice(0, 1000).map(row).join('')}` : '');
    const h = `${part('Overdue', open.filter((x) => late(x.t)))}${part('Today', open.filter((x) => !late(x.t) && x.t.dueDay === today))}${part('Next 7 days', open.filter((x) => x.t.dueDay > today && x.t.dueDay <= today + 7))}${part('Later', open.filter((x) => x.t.dueDay > today + 7))}${part('No date', open.filter((x) => x.t.due === null))}
      ${open.length ? '' : `<p class="empty">${all.length ? 'Everything is done.' : 'There are no tasks yet.'}</p>`}
      ${done.length ? `<label class="switch cv-sw"><input type="checkbox" id="cvDone" ${withDone ? 'checked' : ''}> Show what's done (${done.length})</label>${withDone ? done.sort((a, b) => (b.t.doneAt || 0) - (a.t.doneAt || 0)).slice(0, 500).map(row).join('') : ''}` : ''}`;
    if (h === drawn) return;
    const f = main.contains(document.activeElement) ? document.activeElement.dataset : null;
    main.innerHTML = drawn = h;
    if (f?.tick) $(`[data-tick="${f.tick}"]`, main)?.focus({ preventScroll: true });
    $$('[data-tick]', main).forEach((c) => { c.onchange = () => tick(shown[+c.dataset.tick], c.checked); });
    $$('[data-i]', main).forEach((b) => { b.onclick = () => edit(shown[+b.dataset.i]); });
    if ($('#cvDone', main)) $('#cvDone', main).onchange = (e) => { cvSet('done', e.target.checked); draw(); };
  }
  async function tick(x, done) {
    const r = C.tickTask(x.e.data, done);
    drawn = '';
    try {
      const n = await cvPut(x.it.id, x.e.name, r.text, x.e.etag);
      if (done) cvUndo(r.next ? `Done. Next: ${cvDate(C.localDay(r.next), { weekday: 'short', day: 'numeric', month: 'short' })}` : 'Done', () => cvPut(x.it.id, x.e.name, x.e.data, n.etag));
    } catch (er) { toast(er.message, 'bad'); }
    Cv.refresh();
  }
  function edit(x) {
    const was = x.t, clock = was.timed ? cvClock(was.due) : '';
    const d = cvForm('Change the task', `
      <label class="f"><span>Task</span><input class="inp" id="cvTitle" dir="auto" maxlength="2000" value="${esc(was.title)}"></label>
      <div class="cv-two"><div class="f"><label for="cvDue">Due</label><div class="cv-dt"><input class="inp" type="date" id="cvDue" value="${was.dueDay === null ? '' : cvIso(was.dueDay)}"><input class="inp" type="time" id="cvDueT" aria-label="Due time" value="${clock}"></div></div>
        <label class="f"><span>Priority</span>${cvSelect('cvPrio', CV_PRIO, cvPrio(was.priority))}</label></div>
      ${was.repeats ? `<p class="note">${esc(C.ruleText(was.rule, was.dueDay ?? cvToday()))}. When it's done, it goes on to its next date.</p>` : ''}
      ${cvPick('cvCal', 'calendar', x.it.id)}
      <label class="f"><span>Notes</span><textarea class="inp" id="cvNotes" dir="auto" rows="5">${esc(was.notes)}</textarea></label>`, async (dl) => {
      const q = (id) => $('#' + id, dl.el), day = cvFromIso(q('cvDue').value), t = q('cvDueT').value, cal = q('cvCal').value, p = +q('cvPrio').value;
      if (day === null && t) throw new Error('Pick the day too, or clear the time.');
      const f = { title: q('cvTitle').value.trim(), notes: q('cvNotes').value, dueDay: day, timed: day !== null && !!t, due: day === null ? null : t ? cvAt(day, t) : null, priority: p === cvPrio(was.priority) ? was.priority : p };
      if (f.notes.trim() === was.notes.replace(/\r/g, '').trim()) f.notes = was.notes;
      if (!f.timed && was.dueDay === day && !was.timed) f.due = was.due;
      if (t === clock && day === was.dueDay) f.due = was.due; // keeps its seconds
      const n = await cvPut(x.it.id, x.e.name, C.changeTask(x.e.data, was, f), x.e.etag);
      if (cal !== x.it.id) await cvMove(x.it.id, x.e.name, cal, n.etag);
      toast('Saved');
    }, { foot: '<button class="btn danger" type="button" data-del>Delete</button><span class="cv-gap"></span>' });
    $('#cvTitle', d.el).focus();
    $('[data-del]', d.el).onclick = async () => {
      try { await cvDel(x.it.id, x.e.name, x.e.etag); d.close(); cvUndo(`“${was.title}” is deleted`, () => cvPut(x.it.id, x.e.name, x.e.data)); Cv.refresh(); } catch (er) { d.fail(er); }
    };
  }
  return { need: () => ['tasks'], draw };
}
