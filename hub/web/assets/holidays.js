'use strict';
// Public holidays in the calendar (holidays.go): choosing countries, seeing how sure each day is, and
// setting one right once it's announced. Uses the helpers of calendar.js that start with cv.
const HOL_PILL = { official: ['ok', 'Official'], law: ['accent', 'By law'], agree: ['', '2 collections agree'], one: ['warn', 'Not certain'], expected: ['warn', 'Expected'], you: ['accent', 'Set by you'] };
const holPill = (how) => { const [c, n] = HOL_PILL[how] || ['', how]; return `<span class="pill ${c}">${esc(n)}</span>`; };
const holPath = (place) => '/api/calendars/holidays/' + encodeURIComponent(place);
const holDate = (iso, o = { weekday: 'short', day: 'numeric', month: 'short', year: 'numeric' }) => cvDate(cvFromIso(iso), o);

// holOf reads what the hub wrote into an event: the place, how sure it is, and the day's key.
function holOf(data) {
  const m = /^X-S71-HOLIDAY:(.*)$/m.exec(data.replace(/\r?\n[ \t]/g, '').replace(/\r/g, ''));
  if (!m) return null;
  const [place, how, ...key] = m[1].replace(/\\(.)/g, '$1').split('|');
  return { place, how, key: key.join('|') };
}

function holCountries(places) {
  let names = null;
  try { names = new Intl.DisplayNames([navigator.language, 'en'], { type: 'region' }); } catch { /* English then */ }
  const by = new Map();
  for (const p of places) {
    const c = p.id.slice(0, 2);
    if (!by.has(c)) by.set(c, { id: c, name: names?.of(c) || p.country, places: [] });
    by.get(c).places.push(p);
  }
  return [...by.values()].sort((a, b) => a.name.localeCompare(b.name));
}
const holPlace = (p) => p.region || (p.id.endsWith('+gov') ? 'Government offices' : 'The whole country');

// How often the hub looks for changes, and what the last look gave: for the holidays and for the
// Hijri months. all is what the hub says about holidays; again brings in what a look changed.
const HOL_EVERY = { 3: 'Every 3 hours', 6: 'Every 6 hours', 12: 'Twice a day', 24: 'Every day', 72: 'Every 3 days', 168: 'Once a week' };
function holChecks(el, all, again) {
  const k = all.check, q = (s) => $(s, el);
  const when = (t) => new Date(t).toLocaleString(undefined, { day: 'numeric', month: 'short', hour: 'numeric', minute: '2-digit' });
  const short = (iso) => holDate(iso, { day: 'numeric', month: 'short', year: 'numeric' }), how = (h) => `(${(HJ_PILL[h] || HOL_PILL[h] || ['', h])[1].toLowerCase()})`;
  const what = (c) => (c.place.startsWith('hijri:') ? `Hijri dates of ${esc(hjCountry(c.place.slice(6)))}, <bdi>${esc(hjMonth(c.name))}</bdi>` : `${esc(all.places.find((p) => p.id === c.place)?.country || c.place)}, <bdi>${esc(c.name)}</bdi>`);
  const one = (c) => `<li>${what(c)}: ${c.from ? `${esc(short(c.from))} ${esc(how(c.was))}` : 'new'} → ${c.to ? `${esc(short(c.to))} ${esc(how(c.how))}` : 'no longer in the list'} <span class="dim small">${esc(when(c.at))}</span></li>`;
  el.innerHTML = `<div class="hol-set">${S.me.person ? '' : `<label class="hol-col">Look for changes ${cvSelect('holEvery', all.choices.map((n) => [n, HOL_EVERY[n] || n + ' hours']), k.every)}</label>`}<button class="btn sm" data-look>Check now</button>
      <span class="small muted" role="status">${k.last ? `Last checked ${esc(when(k.last))}${k.error ? '' : ', all up to date'}` : 'Not checked yet'}</span></div>
    <p class="small muted">When an announcement is due within two days, it looks every hour.</p>
    ${k.error ? `<div class="err">${esc(k.error)}. It's tried again within the hour.</div>` : ''}
    ${k.changes?.length ? `<details><summary>What changed</summary><ul class="hol-news">${k.changes.map(one).join('')}</ul></details>` : ''}`;
  if (q('#holEvery')) q('#holEvery').onchange = async (e) => { try { await api('PUT', '/api/calendars/holidays-check', { every: +e.target.value }); k.every = +e.target.value; toast('Saved'); } catch (er) { toast(er.message, 'bad'); holChecks(el, all, again); } };
  q('[data-look]').onclick = async (e) => {
    e.target.disabled = true; e.target.textContent = 'Checking…';
    let bad = null;
    try { await api('POST', '/api/calendars/holidays-check'); } catch (er) { bad = er; }
    try { all.check = (await api('GET', '/api/calendars/holidays')).check; await again(); } catch (er) { bad = er; }
    holChecks(el, all, again); Cv.refresh();
    toast(bad ? 'The check failed' : 'Checked', bad ? 'bad' : '');
  };
}

async function cvHolidays(first) {
  let all;
  try { all = await api('GET', '/api/calendars/holidays'); } catch (e) { toast(e.message, 'bad'); return; }
  const list = holCountries(all.places), at = (id) => all.places.find((p) => p.id === id);
  let here = '';
  try { here = new Intl.Locale(navigator.language).region || ''; } catch { /* no guess */ }
  let place = at(first) ? first : (all.places.find((p) => p.on) || at(here) || { id: '' }).id, turn = 0, now = null;
  const x = dialog(`<div class="body hol"><h3>Public holidays</h3>
      <p class="muted">A calendar you can only look at, here and on your phone. Each day says how sure it is.</p>
      <div class="hol-on"></div>
      <div class="cv-two"><label class="f"><span>Country</span>${cvSelect('holC', [['', 'Choose a country'], ...list.map((c) => [c.id, c.name])], place.slice(0, 2))}</label><div id="holR"></div></div>
      <div class="hol-days" aria-live="polite"></div>
      <div class="hol-check"></div></div>
    <div class="foot"><button class="btn danger hidden" data-off>Remove</button><span class="cv-gap"></span><button class="btn primary" data-on disabled>Add</button><button class="btn" data-close>Close</button></div>`, { wide: true });
  const q = (s) => $(s, x.el), days = q('.hol-days'), add = q('[data-on]'), off = q('[data-off]');

  const chosen = () => {
    const on = all.places.filter((p) => p.on);
    q('.hol-on').innerHTML = on.length ? `<p class="hol-have"><span class="small muted">In your calendar:</span> ${on.map((p) => `<button class="btn sm" data-p="${esc(p.id)}">${esc(list.find((c) => c.id === p.id.slice(0, 2)).name + (p.id.length > 2 ? ', ' + holPlace(p).toLowerCase().replace(/^government/, 'government') : ''))}</button>`).join(' ')}</p>` : '';
    $$('[data-p]', x.el).forEach((b) => { b.onclick = () => { place = b.dataset.p; q('#holC').value = place.slice(0, 2); regions(); load(); }; });
  };
  const regions = () => {
    const c = list.find((y) => y.id === q('#holC').value), l = c?.places || [];
    if (!l.some((p) => p.id === place)) place = l[0]?.id || '';
    const sorted = [...l].sort((a, b) => !!a.region - !!b.region || holPlace(a).localeCompare(holPlace(b), undefined, { numeric: true }) * !!a.region);
    q('#holR').innerHTML = l.length > 1 ? `<label class="f"><span>Which holidays</span>${cvSelect('holP', sorted.map((p) => [p.id, holPlace(p)]), place)}</label>` : '';
    if (q('#holP')) q('#holP').onchange = (e) => { place = e.target.value; load(); };
  };
  const source = (d) => {
    const link = (s) => cvLink(s.url, s.name);
    const out = [];
    if (d.official) out.push(`<b>Official list:</b> ${link(d.official)}, up to ${d.official.to}. Later years come from open collections until it has them.`);
    if (d.law) out.push(`<b>Fixed days by law:</b> ${link(d.law)}.`);
    const told = new Map(); // one announcement can be about several days
    for (const a of (d.announced || []).filter((y) => y.day >= cvIso(cvToday()))) told.set(a.url, [...(told.get(a.url) || []), a]);
    for (const l of told.values()) { const f = (a) => holDate(a.day, { day: 'numeric', month: 'long', year: 'numeric' }); out.push(`<b>Announced, ${esc(f(l[0]))}${l.length > 1 ? ' – ' + esc(f(l[l.length - 1])) : ''}:</b> ${link(l[0])}.`); }
    if (d.law) out.push('<b>There is no official list with the dates of a whole year.</b> The other days come from open collections until they are announced.');
    else if (!d.official) out.push(d.alone ? '<b>No official list is read for this place yet,</b> and only one collection has it. Check a day with your government before you count on it.' : '<b>No official list is read for this place yet.</b> Days are compared between two open collections. Check a day with your government before you count on it.');
    if (d.note) out.push(esc(d.note));
    return `<div class="note hol-src">${out.map((s) => `<p>${s}</p>`).join('')}</div>`;
  };
  const paint = (d) => {
    now = d;
    const today = cvIso(cvToday()), years = new Map();
    for (const y of d.days) if (y.date >= today) years.set(y.date.slice(0, 4), [...(years.get(y.date.slice(0, 4)) || []), y]);
    const row = (y) => `<div class="hol-day ${y.off ? 'off' : ''} ${d.sure && (y.how === 'expected' || y.how === 'one') ? 'out' : ''}"><span class="hol-d">${esc(holDate(y.date, { weekday: 'short', day: 'numeric', month: 'short' }))}</span><span class="hol-n" dir="auto">${esc(y.name)}${y.off ? ' <span class="small dim">(not a holiday)</span>' : ''}</span><span title="${esc(d.how[y.how] || '')}">${holPill(y.how)}</span>${d.on && y.how !== 'official' ? `<button class="btn sm" data-fix="${esc(y.key)}" aria-label="Change ${esc(y.name)}">Change</button>` : ''}</div>`;
    days.innerHTML = `${source(d)}
      <div class="hol-set"><label class="hol-col">Colour <input type="color" id="holColor" value="${esc(d.color)}"></label>
      <label class="radio"><input type="checkbox" id="holSure" ${d.sure ? 'checked' : ''}> Leave out days that aren't certain</label></div>
      ${[...years].map(([y, l], i) => `<details ${i < 2 ? 'open' : ''}><summary>${y}</summary>${l.map(row).join('')}</details>`).join('')}
      <p class="small dim">List made on ${esc(cvDate(Math.floor(Date.parse(d.made) / CV_DAY)))}.${Date.now() - Date.parse(d.made) > 30 * CV_DAY ? ' <b>That\'s old, so newly announced days may be missing.</b>' : ''}</p>`;
    add.disabled = d.on; add.textContent = d.on ? 'Added' : 'Add';
    off.classList.toggle('hidden', !d.on);
    const set = () => save(() => api('PUT', holPath(d.id), { color: q('#holColor').value, sure: q('#holSure').checked }));
    q('#holColor').onchange = () => { if (now.on) set(); };
    q('#holSure').onchange = () => { if (now.on) set(); else { now.sure = q('#holSure').checked; const c = q('#holColor').value; paint({ ...now, color: c }); } };
    add.onclick = async () => { if (await set()) toast('Added to your calendar'); };
    $$('[data-fix]', days).forEach((b) => { b.onclick = () => holFix(d.id, d.days.find((y) => y.key === b.dataset.fix), (n) => { paint(n); Cv.refresh(); }); });
  };
  const checks = () => holChecks(q('.hol-check'), all, async () => { all = { ...all, ...await api('GET', '/api/calendars/holidays') }; load(); });
  async function save(fn) {
    add.disabled = true;
    try {
      const d = await fn();
      at(d.id).on = true; chosen(); if (place === d.id) paint(d);
      Cv.refresh();
      return true;
    } catch (e) { toast(e.message, 'bad'); if (now) paint(now); return false; }
  }
  async function load() {
    const t = ++turn;
    now = null; add.disabled = true; off.classList.add('hidden');
    if (!place) { days.innerHTML = ''; return; }
    days.innerHTML = '<p class="muted"><span class="spin"></span> Loading…</p>';
    try { const d = await api('GET', holPath(place)); if (t === turn) paint(d); } catch (e) { if (t === turn) days.innerHTML = `<div class="err">${esc(e.message)}</div>`; }
  }
  off.onclick = async () => {
    const id = place;
    if (!await confirmBox('Remove these holidays?', 'They go from your phone too. Days you set yourself are forgotten.', 'Remove', true)) return;
    try { await api('DELETE', holPath(id)); at(id).on = false; chosen(); load(); toast('Removed'); Cv.refresh(); } catch (e) { toast(e.message, 'bad'); }
  };
  q('#holC').onchange = () => { place = q('#holC').value; regions(); load(); };
  chosen(); regions(); load(); checks();
  q('#holC').focus();
}

// holFix sets one day right: as announced, another day, or no holiday at all.
function holFix(place, day, done) {
  const was = day.fixed || day.date;
  const d = cvForm(day.name, `<p class="muted">The list has ${esc(holDate(was, undefined))}. Once it's announced, set it here. When the list has it as official, that counts again.</p>
    <p><label class="radio"><input type="radio" name="w" value="on" ${day.off ? '' : 'checked'}> It's on</label> <input class="inp hol-when" type="date" id="holWhen" aria-label="The day it's on" value="${esc(day.off ? was : day.date)}"></p>
    <p><label class="radio"><input type="radio" name="w" value="off" ${day.off ? 'checked' : ''}> It isn't a holiday</label></p>
    ${day.fixed ? '<p><label class="radio"><input type="radio" name="w" value="undo"> As in the list again</label></p>' : ''}`, async () => {
    const w = $('input[name=w]:checked', d.el).value, date = $('#holWhen', d.el).value;
    if (w === 'on' && !date) throw new Error('Choose the day.');
    done(await api('PUT', holPath(place) + '/day', { key: day.key, date: w === 'on' ? date : '', undo: w === 'undo' }));
    toast('Saved');
  });
  $('#holWhen', d.el).onfocus = () => { $('input[value=on]', d.el).checked = true; };
}

// holEvent is what an open event of these calendars says below its name, and its button.
function holEvent(o, x) {
  const h = holOf(o.e.data);
  if (!h) return;
  $('.cv-view', x.el).insertAdjacentHTML('beforeend', `<p>${holPill(h.how)}</p>`);
  const foot = $('.foot', x.el), b = document.createElement('button');
  b.className = 'btn'; b.textContent = h.how === 'official' ? 'All holidays' : 'Change the day';
  foot.prepend(b);
  b.onclick = async () => {
    x.close();
    if (h.how === 'official') { cvHolidays(h.place); return; }
    try { const d = await api('GET', holPath(h.place)), y = d.days.find((z) => z.key === h.key); if (y) holFix(h.place, y, () => Cv.refresh()); else cvHolidays(h.place); } catch (e) { toast(e.message, 'bad'); }
  };
}
