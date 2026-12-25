'use strict';
// Hijri dates on the calendar page (hijri.go): a switch beside the views. Every day then has its Hijri
// date, the Islamic days are among the events, and the months can go by the Hijri calendar. When a
// month begins is what the chosen country's authority says; what isn't announced is marked so.
const Hj = { on: false, by: '', byMonths: false, authorities: [], months: [] };
const HJ_PILL = { announced: ['ok', 'Announced'], calendar: ['ok', 'In the calendar'], expected: ['warn', 'Expected'], you: ['accent', 'Set by you'] };
const HJ_MONTHS = ['Muharram', 'Safar', 'Rabi al-Awwal', 'Rabi al-Thani', 'Jumada al-Ula', 'Jumada al-Akhira', 'Rajab', 'Sha\'ban', 'Ramadan', 'Shawwal', 'Dhu al-Qi\'dah', 'Dhu al-Hijjah'];
// month, day, name, and how a public holiday for the same thing may be called: then that one is shown
const HJ_DAYS = [[1, 1, 'Islamic New Year', /new year|muharram|hijr/i], [1, 10, 'Ashura', /ashura/i], [3, 12, 'The Prophet\'s birthday', /prophet|mawl|maulid/i], [7, 27, 'Isra and Mi\'raj', /isra|ascension|mi.?raj/i], [9, 1, 'First day of Ramadan', /ramadan|ramazan/i], [10, 1, 'Eid al-Fitr', /fitr|puasa|ramazan|ramadan/i], [12, 9, 'Day of Arafah', /arafa/i], [12, 10, 'Eid al-Adha', /adha|sacrifice|haji|kurban/i]];
const HJ_IT = { id: 'hijri', kind: 'calendar', name: 'Islamic days', color: '#2e8b57', readOnly: true };

function hjTake(v) {
  Object.assign(Hj, v, { months: (v.months || []).map((m) => ({ ...m, from: cvFromIso(m.start), y: +m.id.slice(0, 4), m: +m.id.slice(5) })) });
}
const hjLoad = async () => hjTake(await api('GET', '/api/calendars/hijri'));
const hjSave = async (v) => hjTake(await api('PUT', '/api/calendars/hijri', { on: Hj.on, by: Hj.by, byMonths: Hj.byMonths, ...v }));

// hjOf gives a day's Hijri date: { id, y, m, d, start, days, how }. Beyond the list it's calculated.
const hjCalc = new Intl.DateTimeFormat('en-u-ca-islamic-umalqura-nu-latn', { year: 'numeric', month: 'numeric', day: 'numeric', timeZone: 'UTC' });
const hjSeen = new Map();
function hjOf(day) {
  const l = Hj.months, last = l[l.length - 1];
  if (last && day >= l[0].from && day < last.from + last.days) {
    let a = 0, b = l.length - 1;
    while (a < b) { const c = (a + b + 1) >> 1; if (l[c].from <= day) a = c; else b = c - 1; }
    const m = l[a];
    return { id: m.id, y: m.y, m: m.m, d: day - m.from + 1, start: m.from, days: m.days, how: m.how, at: m };
  }
  if (!hjSeen.has(day)) {
    const p = (n) => Object.fromEntries(hjCalc.formatToParts(n * CV_DAY).map((x) => [x.type, parseInt(x.value, 10)])), x = p(day), start = day - x.day + 1;
    hjSeen.set(day, { id: `${x.year}-${String(x.month).padStart(2, '0')}`, y: x.year, m: x.month, d: x.day, start, days: p(start + 29).day === 30 ? 30 : 29, how: 'expected' });
  }
  return hjSeen.get(day);
}
const hjNum = (n) => n.toLocaleString(undefined, { useGrouping: false });
// A month's name: spelled as in the UAE in English, else as the browser has it.
function hjName(m) {
  if (/^en/i.test(navigator.language)) return HJ_MONTHS[m - 1];
  try { return new Intl.DateTimeFormat(navigator.language.split('-u-')[0] + '-u-ca-islamic-umalqura', { month: 'long', timeZone: 'UTC' }).format(Date.UTC(2026, 5, 16 + 14) + (m - 1) * 29.53 * CV_DAY); } catch { return HJ_MONTHS[m - 1]; }
}
const hjMonth = (id) => `${hjName(+id.slice(5))} ${hjNum(+id.slice(0, 4))}`;
const hjText = (day) => { const h = hjOf(day); return `${hjNum(h.d)} ${hjMonth(h.id)}`; };
const hjByMonths = () => Hj.on && Hj.byMonths;
function hjCountry(id) {
  try { return new Intl.DisplayNames([navigator.language, 'en'], { type: 'region' }).of(id); } catch { return Hj.authorities.find((a) => a.id === id)?.country || id; }
}

// The number of a day in the month view, and the other calendar's beside it. A month's first day has its name.
const hjNumber = (day) => (hjByMonths() ? hjNum(hjOf(day).d) : new Date(day * CV_DAY).getUTCDate());
function hjBeside(day, small) {
  if (!Hj.on) return '';
  const h = hjOf(day), g = new Date(day * CV_DAY).getUTCDate(), first = Hj.byMonths ? g === 1 : h.d === 1;
  const text = Hj.byMonths ? (first && !small ? cvDate(day, { day: 'numeric', month: 'short' }) : g) : first && !small ? `${hjNum(1)} ${hjName(h.m)}` : hjNum(h.d);
  const unsure = h.how === 'expected' && h.d === 1;
  return `<span class="cv-hj ${first ? 'first' : ''} ${unsure ? 'unsure' : ''}" dir="auto" ${unsure ? `title="${esc(hjMonth(h.id))} is expected to begin here. It isn't announced."` : ''}>${esc(String(text))}</span>`;
}
// The heading, and the other calendar's below it.
function hjTitle(plain, view, a, b) {
  if (!Hj.on) return [plain, ''];
  if (view === 'day') return [plain, hjText(a)];
  if (view === 'month' && Hj.byMonths) { const h = hjOf(Cv.day), o = { day: 'numeric', month: 'short', year: 'numeric' }; return [hjMonth(h.id), `${cvDate(h.start, o)} – ${cvDate(h.start + h.days - 1, o)}`]; }
  if (view === 'month') { const d = new Date(Cv.day * CV_DAY); a = Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), 1) / CV_DAY; b = Date.UTC(d.getUTCFullYear(), d.getUTCMonth() + 1, 0) / CV_DAY; }
  const x = hjOf(a), y = hjOf(b);
  return [plain, x.id === y.id ? hjMonth(x.id) : `${x.y === y.y ? hjName(x.m) : hjMonth(x.id)} – ${hjMonth(y.id)}`];
}

// hjDays are the Islamic days from one day to another, except those a public holiday already shows.
function hjDays(from, to, have) {
  const out = [];
  if (!Hj.on || Cv.hidden.has(HJ_IT.id)) return out;
  for (let day = from; day <= to;) {
    const h = hjOf(day);
    for (const [m, d, title, same] of HJ_DAYS) {
      const at = h.start + d - 1;
      if (m !== h.m || at < from || at > to || have.some((o) => o.it.holidays && o.day === at && same.test(o.title))) continue;
      const start = Cv.core.dayMs(at);
      out.push({ title, day: at, lastDay: at, start, end: start + CV_DAY, allDay: true, it: HJ_IT, e: { data: '' }, hijri: h });
    }
    day = h.start + h.days;
  }
  return out;
}

// hjSure says in words how sure a month's start is.
function hjSure(h) {
  const who = Hj.authorities.find((a) => a.id === Hj.by), m = h.at || {};
  const link = m.url ? cvLink(m.url, m.source) : esc(who?.who || '');
  return { announced: `Announced. Source: ${link}.`, calendar: `In the published calendar: ${link}.`, you: 'You set when this month begins.' }[h.how] || 'Expected: no announcement was read for this month, so it can move by a day or two.';
}
function hjOpen(o) {
  const h = o.hijri, x = dialog(`<div class="body cv-view"><h3><span class="cal-dot" style="background:${HJ_IT.color}"></span>${esc(o.title)}</h3>
      <div class="cv-line">${icon('clock', 18)}<div>${esc(cvDate(o.day))}<br><span class="dim small">${esc(hjText(o.day))}</span></div></div>
      <div class="cv-line">${icon('calendars', 18)}<div>${esc(hjMonth(h.id))} begins on ${esc(cvDate(h.start))}.<br><span class="muted">${hjSure(h)}</span></div></div></div>
    <div class="foot"><button class="btn" data-m>Hijri months…</button><button class="btn" data-close>Close</button></div>`);
  $('[data-m]', x.el).onclick = () => { x.close(); hjMonths(); };
  $('[data-close]', x.el).focus();
}

// ---------- the switch and what's beside the page ----------

function hjGuess() {
  const by = (id) => Hj.authorities.some((a) => a.id === id) && id;
  let zone = '', region = '';
  try { zone = Intl.DateTimeFormat().resolvedOptions().timeZone; region = new Intl.Locale(navigator.language).region || ''; } catch { /* no guess */ }
  return by({ 'Asia/Dubai': 'AE', 'Asia/Riyadh': 'SA', 'Africa/Casablanca': 'MA', 'Asia/Kuala_Lumpur': 'MY', 'Asia/Kuching': 'MY', 'Europe/Istanbul': 'TR' }[zone]) || by(region) || 'SA';
}
async function hjToggle(draw) {
  try { if (!Hj.authorities.length) await hjLoad(); await hjSave({ on: !Hj.on, by: Hj.by || hjGuess() }); } catch (e) { toast(e.message, 'bad'); return; }
  draw(); Cv.refresh();
}
function hjSide() {
  if (!Hj.on) return '';
  const now = hjOf(cvToday()), next = hjOf(now.start + now.days), d = (n) => cvDate(n, { day: 'numeric', month: 'long' });
  return `<h2 class="cv-hj-h">Hijri dates</h2>
    <label class="cv-cal" style="${cvPaint(HJ_IT)}"><input type="checkbox" data-id="${HJ_IT.id}" ${Cv.hidden.has(HJ_IT.id) ? '' : 'checked'}><span>Islamic days</span></label>
    <label class="cv-cal" style="--c:var(--muted)"><input type="checkbox" data-hjm ${Hj.byMonths ? 'checked' : ''}><span>Show Hijri months</span></label>
    <label class="f cv-ws"><span>Dates as in</span>${cvSelect('hjBy', Hj.authorities.map((a) => [a.id, hjCountry(a.id)]), Hj.by)}</label>
    <p class="small muted cv-hj-p">${esc(hjName(now.m))} began on ${esc(d(now.start))}${now.how === 'expected' ? ' (not confirmed)' : ''}. ${esc(hjName(next.m))}${next.how === 'expected' ? ' is expected on ' : ' begins on '}${esc(d(next.start))}.</p>
    <button class="btn sm cv-hol" data-hjd>Hijri months…</button>`;
}
function hjSideReady(el, draw) {
  if (!Hj.on) return;
  const set = async (v) => { try { await hjSave(v); } catch (e) { toast(e.message, 'bad'); } draw(); Cv.refresh(); };
  $('[data-hjm]', el).onchange = (e) => set({ byMonths: e.target.checked });
  $('#hjBy', el).onchange = (e) => set({ by: e.target.value });
  $('[data-hjd]', el).onclick = () => hjMonths();
}

// ---------- when each month begins ----------

async function hjMonths() {
  let all;
  try { all = await api('GET', '/api/calendars/holidays'); await hjLoad(); } catch (e) { toast(e.message, 'bad'); return; }
  const x = dialog(`<div class="body hol"><h3>Hijri months</h3>
      <p class="muted">Countries can begin the same month on different days. Each start says how sure it is. A Hijri day begins at sunset the evening before.</p>
      <div class="hj-list"></div><div class="hol-check"></div></div><div class="foot"><button class="btn" data-close>Close</button></div>`, { wide: true });
  const box = $('.hj-list', x.el);
  const paint = () => {
    const who = Hj.authorities.find((a) => a.id === Hj.by), here = hjOf(cvToday()), years = [...new Set(Hj.months.map((m) => m.y))];
    box.innerHTML = `<div class="note hol-src"><p><b>${esc(hjCountry(Hj.by))}:</b> ${cvLink(who.url, who.who)}.</p><p>Months marked <b>Expected</b> or <b>Not confirmed</b> follow the calculated Umm al-Qura calendar, because no announcement was read. Every month has 29 or 30 days.</p></div>
      ${years.map((y) => `<details ${y === here.y ? 'open' : ''}><summary>${esc(hjNum(y))}</summary>${Hj.months.filter((m) => m.y === y).map((m) => `<div class="hol-day ${m.id === here.id ? 'hj-now' : m.from < here.start ? 'out' : ''}"><span class="hol-d">${esc(holDate(m.start, { weekday: 'short', day: 'numeric', month: 'short' }))}</span><span class="hol-n">${esc(hjName(m.m))}${m.id === here.id ? ' <span class="dim small">now</span>' : ''}${m.fixed ? ` <span class="dim small">(worked out: ${esc(holDate(m.fixed, { day: 'numeric', month: 'short' }))})</span>` : ''}</span><span class="pill ${HJ_PILL[m.how][0]}" ${m.source ? `title="${esc(m.source)}"` : ''}>${m.how === 'expected' && m.from <= cvToday() ? 'Not confirmed' : esc(HJ_PILL[m.how][1])}</span>${m.how === 'expected' || m.how === 'you' ? `<button class="btn sm" data-fix="${esc(m.id)}" aria-label="Change ${esc(hjMonth(m.id))}">Change</button>` : ''}</div>`).join('')}</details>`).join('')}`;
    $$('[data-fix]', box).forEach((b) => { b.onclick = () => hjFix(Hj.months.find((m) => m.id === b.dataset.fix), paint); });
  };
  paint();
  holChecks($('.hol-check', x.el), all, async () => { await hjLoad(); paint(); });
}
function hjFix(m, done) {
  const d = cvForm(hjMonth(m.id), `<p class="muted">Not announced when the list was made. Once it is, set its first day here. When the list has the announcement, that counts again. Public holidays are changed on their own, by opening the day.</p>
      <label class="f"><span>First day</span>${cvSelect('hjStart', m.can.map((s) => [s, holDate(s, undefined)]), m.start)}</label>`, async () => {
    hjTake(await api('PUT', '/api/calendars/hijri/' + m.id, { start: $('#hjStart', d.el).value }));
    done();
  }, { foot: m.fixed ? '<button class="btn" type="button" data-undo>Back to the list</button><span class="cv-gap"></span>' : '' });
  if (m.fixed) $('[data-undo]', d.el).onclick = async () => { try { hjTake(await api('PUT', '/api/calendars/hijri/' + m.id, { undo: true })); d.close(); done(); Cv.refresh(); } catch (e) { d.fail(e); } };
}
