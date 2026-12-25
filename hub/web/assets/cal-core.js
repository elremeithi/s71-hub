// What calendar (.ics) and contact (.vcf) files mean, for calendar.js: no page parts in here, so
// hub/webtest/cal-core.test.mjs can check all of it.
//
// A file is kept as its own lines. A change replaces only the lines it is about; every other line
// goes back exactly as it came, also those only some other app understands.
//
// Times are milliseconds since 1970 (ms). A "wall" time is what a clock on the wall shows,
// counted as if that clock were UTC. Days are counted since 1970 too.

const DAY = 864e5;
const pad = (n, l = 2) => String(n).padStart(l, '0');

// ---------------------------------------------------------------- lines

const unfold = (text) => {
  const out = [];
  for (let l of String(text).replace(/^\ufeff/, '').split('\n')) {
    if (l.endsWith('\r')) l = l.slice(0, -1);
    if (out.length && (l[0] === ' ' || l[0] === '\t')) { const x = out[out.length - 1]; x.raw += '\r\n' + l; x.whole += l.slice(1); } else if (l.trim()) out.push({ raw: l, whole: l });
  }
  return out;
};

// A line is at most 75 bytes long; the rest goes on the next one, after a space.
export function fold(s) {
  let out = '', n = 0;
  for (const ch of s) {
    const c = ch.codePointAt(0), b = c < 0x80 ? 1 : c < 0x800 ? 2 : c < 0x10000 ? 3 : 4;
    if (n + b > 75) { out += '\r\n '; n = 1; }
    out += ch; n += b;
  }
  return out;
}

// split cuts at a character, but not inside "quotes" and not after a backslash.
const split = (s, at, quotes = true) => {
  const out = [''];
  let q = false;
  for (let i = 0; i < s.length; i++) {
    const c = s[i];
    if (c === '\\' && !quotes && i + 1 < s.length) { out[out.length - 1] += c + s[++i]; continue; }
    if (c === '"' && quotes) q = !q;
    if (c === at && !q) out.push(''); else out[out.length - 1] += c;
  }
  return out;
};

const CARET = { '^n': '\n', '^N': '\n', "^'": '"', '^^': '^' };
function readLine({ raw, whole }) {
  let i = 0, q = false;
  for (; i < whole.length && (q || whole[i] !== ':'); i++) if (whole[i] === '"') q = !q;
  const [head, ...ps] = split(whole.slice(0, i), ';');
  const dot = head.lastIndexOf('.');
  return {
    raw, group: dot > 0 ? head.slice(0, dot) : '', name: head.slice(dot + 1).trim().toUpperCase(), value: whole.slice(i + 1),
    params: ps.map((p) => {
      const e = p.indexOf('=');
      if (e < 0) return { name: 'TYPE', values: [p], bare: true }; // vCard 2.1: TEL;CELL
      return { name: p.slice(0, e).trim().toUpperCase(), values: split(p.slice(e + 1), ',').map((v) => v.replace(/^"(.*)"$/, '$1').replace(/\^[nN'^]/g, (x) => CARET[x])) };
    }),
  };
}
const writeParam = (v) => { v = v.replace(/\^/g, '^^').replace(/\n/g, '^n').replace(/"/g, "^'"); return /[:;,]/.test(v) ? `"${v}"` : v; };
export function makeLine(name, value, params = [], group = '') {
  const l = { group, name, value: String(value).replace(/[\r\n]+/g, ' '), params: params.filter((p) => p.values.length) };
  l.raw = fold((group ? group + '.' : '') + name + l.params.map((p) => ';' + (p.bare ? p.values.join(';') : p.name + '=' + p.values.map(writeParam).join(','))).join('') + ':' + l.value);
  return l;
}
const P = (name, ...values) => ({ name, values });
export const param = (l, name) => l?.params.find((p) => p.name === name)?.values[0] || '';

const enText = (s) => String(s).replace(/\\/g, '\\\\').replace(/\r\n|\r|\n/g, '\\n').replace(/,/g, '\\,').replace(/;/g, '\\;');
const deText = (s) => s.replace(/\\([\\;,nN:])/g, (m, c) => (c === 'n' || c === 'N' ? '\n' : c));

// ---------------------------------------------------------------- blocks: BEGIN:VEVENT … END:VEVENT

// parse gives the file's outermost blocks. A block is { name, items }, its items lines or blocks.
export function parse(text) {
  const root = { name: '', items: [] }, open = [root];
  for (const x of unfold(text)) {
    const l = readLine(x), top = open[open.length - 1];
    if (l.name === 'BEGIN') { const b = { name: l.value.trim().toUpperCase(), items: [] }; top.items.push(b); open.push(b); } else if (l.name === 'END') { if (open.length > 1) open.pop(); } else top.items.push(l);
  }
  return root.items.filter((x) => x.items);
}
export const write = (b) => `BEGIN:${b.name}\r\n${b.items.map((x) => (x.items ? write(x) : x.raw + '\r\n')).join('')}END:${b.name}\r\n`;
const copy = (b) => ({ ...b, items: b.items.map((x) => (x.items ? copy(x) : x)) });
const blocks = (b, name) => b.items.filter((x) => x.items && x.name === name);
const lines = (b, name) => b.items.filter((x) => !x.items && x.name === name);
const line = (b, name) => lines(b, name)[0];
const text = (b, name) => { const l = line(b, name); return l ? deText(l.value) : ''; };
const drop = (b, ...names) => { b.items = b.items.filter((x) => x.items || !names.includes(x.name)); };
// put replaces the first line of that name in its place, or adds it before the first inner block.
function put(b, l) {
  const i = b.items.findIndex((x) => !x.items && x.name === l.name);
  if (i >= 0) { b.items[i] = l; b.items = b.items.filter((x, j) => j <= i || x.items || x.name !== l.name); return; }
  append(b, l);
}
const append = (b, l) => { const j = b.items.findIndex((x) => x.items); b.items.splice(j < 0 ? b.items.length : j, 0, l); };
const putText = (b, name, value) => (value ? put(b, makeLine(name, enText(value), line(b, name)?.params)) : drop(b, name));

// ---------------------------------------------------------------- time zones

const zones = new Map(); // a zone's name -> its Intl formatter, or null when the browser doesn't know it
const formatter = (tz) => {
  if (!zones.has(tz)) {
    let f = null;
    try { f = new Intl.DateTimeFormat('en-US', { timeZone: tz, hourCycle: 'h23', era: 'short', year: 'numeric', month: 'numeric', day: 'numeric', hour: 'numeric', minute: 'numeric', second: 'numeric' }); } catch { /* not one it knows */ }
    zones.set(tz, f);
  }
  return zones.get(tz);
};
const slowOffset = (f, ms) => {
  const o = {};
  for (const p of f.formatToParts(ms)) o[p.type] = p.value;
  const d = new Date(0);
  d.setUTCFullYear(o.era === 'BC' ? 1 - o.year : +o.year, o.month - 1, +o.day);
  d.setUTCHours(+o.hour, +o.minute, +o.second);
  return d.getTime() - Math.floor(ms / 1000) * 1000;
};
const dayOffsets = new Map(); // zone|day -> its offset, or null on a day the clocks change
function offset(tz, ms) {
  const f = formatter(tz), day = Math.floor(ms / DAY), key = tz + '|' + day;
  let o = dayOffsets.get(key);
  if (o === undefined) {
    const a = slowOffset(f, day * DAY), b = slowOffset(f, (day + 1) * DAY);
    o = a === b ? a : null;
    if (dayOffsets.size > 50000) dayOffsets.clear();
    dayOffsets.set(key, o);
  }
  return o ?? slowOffset(f, ms);
}

// A zone is { id, at(ms) -> offset, or null for "wherever you are" }.
const known = (tz) => ({ id: tz, at: (ms) => offset(tz, ms) });
const UTC = { id: 'UTC', at: () => 0 };
const FLOAT = { id: '', at: (ms) => -new Date(ms).getTimezoneOffset() * 6e4 };

const readOffset = (s) => { const m = /^([+-])(\d\d)(\d\d)(\d\d)?/.exec(s || ''); return m ? (m[1] === '-' ? -1 : 1) * (m[2] * 3600 + m[3] * 60 + +(m[4] || 0)) * 1000 : 0; };
// A zone described in the file itself, such as Outlook's "W. Europe Standard Time".
function described(block, id) {
  const parts = block.items.filter((x) => x.items && line(x, 'DTSTART')).map((x) => ({ x, from: readOffset(line(x, 'TZOFFSETFROM')?.value), to: readOffset(line(x, 'TZOFFSETTO')?.value) }));
  if (!parts.length) return null;
  const years = new Map(); // year -> when the clocks change around it, in order
  const changes = (y) => {
    if (!years.has(y)) {
      const out = [];
      for (const { x, from, to } of parts) {
        const s = readTime(line(x, 'DTSTART').value), rule = line(x, 'RRULE');
        if (!s) continue;
        const wall = [s.wall];
        for (const r of lines(x, 'RDATE')) for (const v of r.value.split(',')) { const t = readTime(v); if (t) wall.push(t.wall); }
        if (rule) wall.push(...repeat(readRule(rule.value), s.wall, false, Date.UTC(y - 2, 0, 1), Date.UTC(y + 2, 0, 1), (u) => u.utc ? u.wall + from : u.wall).list);
        for (const w of wall) out.push({ ms: w - from, from, to });
      }
      years.set(y, out.sort((a, b) => a.ms - b.ms));
    }
    return years.get(y);
  };
  return { id, at: (ms) => {
    const l = changes(new Date(ms).getUTCFullYear());
    let o = l[0]?.from ?? 0;
    for (const c of l) { if (c.ms > ms) break; o = c.to; }
    return o;
  } };
}

function zoneOf(tzid, cal) {
  if (!tzid) return FLOAT;
  if (/^(utc|z|gmt|etc\/utc|etc\/gmt)$/i.test(tzid)) return UTC;
  cal.zones ??= new Map();
  if (cal.zones.has(tzid)) return cal.zones.get(tzid);
  const parts = tzid.split('/').filter(Boolean); // /mozilla.org/20050126_1/Europe/Berlin
  let z = null;
  for (let i = 0; i < parts.length && !z; i++) {
    const n = parts.slice(i).join('/');
    if ((n.includes('/') || !i) && formatter(n)) z = { ...known(n), id: tzid };
  }
  if (!z) { const b = cal.root && blocks(cal.root, 'VTIMEZONE').find((x) => line(x, 'TZID')?.value.trim() === tzid); z = b ? described(b, tzid) : null; }
  z ??= FLOAT;
  cal.zones.set(tzid, z);
  return z;
}

// toMs says when a clock in that zone shows this. An hour that comes twice is the first one; one
// that's skipped counts from before the change, as RFC 5545 says.
export function toMs(wall, zone) {
  const a = wall - zone.at(wall - DAY);
  if (a + zone.at(a) === wall) return a;
  const b = wall - zone.at(wall + DAY);
  return b + zone.at(b) === wall ? b : a;
}
export const toWall = (ms, zone) => ms + zone.at(ms);

// localZone is the browser's own, by name where it has one.
export function localZone() {
  const id = Intl.DateTimeFormat().resolvedOptions().timeZone;
  return id && formatter(id) ? (id === 'UTC' ? UTC : known(id)) : FLOAT;
}
export const localDay = (ms) => { const d = new Date(ms); return Date.UTC(d.getFullYear(), d.getMonth(), d.getDate()) / DAY; };
export const dayMs = (day) => { const d = new Date(day * DAY); return new Date(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate()).getTime(); };

// ---------------------------------------------------------------- times in files

// readTime reads 20261225, 20261225T100000 and 20261225T100000Z.
function readTime(v) {
  const m = /^\s*(\d{4})-?(\d\d)-?(\d\d)(?:T(\d\d):?(\d\d):?(\d\d)?(?:\.\d+)?(Z)?)?\s*$/i.exec(v || '');
  if (!m) return null;
  const wall = Date.UTC(m[1], m[2] - 1, m[3], m[4] || 0, m[5] || 0, m[6] || 0);
  if (+m[1] < 100 || new Date(wall).getUTCDate() !== +m[3]) return null;
  return { wall, date: m[4] === undefined, utc: !!m[7] };
}
const writeWall = (wall, date) => { const d = new Date(wall); const s = pad(d.getUTCFullYear(), 4) + pad(d.getUTCMonth() + 1) + pad(d.getUTCDate()); return date ? s : `${s}T${pad(d.getUTCHours())}${pad(d.getUTCMinutes())}${pad(d.getUTCSeconds())}`; };
const stamp = (ms) => writeWall(ms) + 'Z';

// when reads a line such as DTSTART;TZID=Europe/London:20261224T100000.
function when(l, cal) {
  const t = l && readTime(l.value);
  if (!t) return null;
  if (t.date) return { date: true, wall: t.wall, day: t.wall / DAY, zone: FLOAT, ms: dayMs(t.wall / DAY) };
  const zone = t.utc ? UTC : zoneOf(param(l, 'TZID'), cal);
  return { date: false, wall: t.wall, zone, ms: toMs(t.wall, zone) };
}
// timeLine writes one: as a day, in UTC, floating, or in its zone.
const timeLine = (name, wall, zone, date, keep = []) => {
  const rest = keep.filter((p) => !['TZID', 'VALUE'].includes(p.name));
  if (date) return makeLine(name, writeWall(wall, true), [P('VALUE', 'DATE'), ...rest]);
  return makeLine(name, writeWall(wall) + (zone.id === 'UTC' ? 'Z' : ''), zone.id && zone.id !== 'UTC' ? [P('TZID', zone.id), ...rest] : rest);
};

// readDuration gives { days, ms }: a day is a day, also when the clocks change.
export function readDuration(s) {
  const m = /^\s*([+-])?P(?:(\d+)W)?(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+)S)?)?\s*$/i.exec(s || '');
  if (!m) return null;
  const k = m[1] === '-' ? -1 : 1, far = (x, most) => Math.min(+x || 0, most); // nothing lasts longer than a hundred years
  return { days: k * (far(m[2], 5200) * 7 + far(m[3], 36500)), ms: k * (far(m[4], 876000) * 3600 + far(m[5], 5e7) * 60 + far(m[6], 3e9)) * 1000 };
}

// ---------------------------------------------------------------- repeating

const WD = ['SU', 'MO', 'TU', 'WE', 'TH', 'FR', 'SA'];
const RANGE = { BYMONTH: [1, 12], BYMONTHDAY: [-31, 31], BYYEARDAY: [-366, 366], BYWEEKNO: [-53, 53], BYHOUR: [0, 23], BYMINUTE: [0, 59], BYSECOND: [0, 59], BYSETPOS: [-366, 366] };

export function readRule(s) {
  const r = { freq: '', interval: 1, count: 0, until: null, wkst: 1, by: {}, text: s };
  for (const part of String(s).trim().split(';')) {
    const [k, v = ''] = part.split('=').map((x) => x.trim().toUpperCase());
    if (k === 'FREQ') r.freq = v;
    else if (k === 'INTERVAL') r.interval = Math.min(Math.max(parseInt(v, 10) || 1, 1), 1e6);
    else if (k === 'COUNT') r.count = Math.max(parseInt(v, 10) || 0, 0);
    else if (k === 'UNTIL') r.until = readTime(v);
    else if (k === 'WKST') r.wkst = Math.max(WD.indexOf(v), 0);
    else if (k === 'BYDAY') r.by.BYDAY = v.split(',').map((x) => /^([+-]?\d+)?(SU|MO|TU|WE|TH|FR|SA)$/.exec(x)).filter(Boolean).map((m) => ({ n: +(m[1] || 0), wd: WD.indexOf(m[2]) }));
    else if (RANGE[k]) r.by[k] = v.split(',').map(Number).filter((n) => Number.isInteger(n) && n >= RANGE[k][0] && n <= RANGE[k][1] && (n || RANGE[k][0] === 0));
  }
  return ['DAILY', 'WEEKLY', 'MONTHLY', 'YEARLY', 'HOURLY', 'MINUTELY', 'SECONDLY'].includes(r.freq) ? r : null;
}

const ymd = (day) => { const d = new Date(day * DAY); return { y: d.getUTCFullYear(), m: d.getUTCMonth() + 1, d: d.getUTCDate(), wd: d.getUTCDay() }; };
const dayNo = (y, m, d) => { const x = new Date(0); x.setUTCFullYear(y, m - 1, d); return x.getTime() / DAY; };
const monthLen = (y, m) => dayNo(y, m + 1, 1) - dayNo(y, m, 1);
// weekNo is the week of the year a day is in, from its end too: week 1 has at least four days in it.
function weekNo(day, wkst) {
  const start = (y) => { const j4 = dayNo(y, 1, 4); return j4 - ((ymd(j4).wd - wkst + 7) % 7); };
  let y = ymd(day).y;
  if (day >= start(y + 1)) y++; else if (day < start(y)) y--;
  const n = Math.floor((day - start(y)) / 7) + 1;
  return [n, n - 1 - (start(y + 1) - start(y)) / 7];
}

const MOST_STEPS = 300000, MOST_FOUND = 20000, LAST_DAY = 2932896; // the end of the year 9999

/**
 * repeat lists when a rule comes round, as wall times from `from` up to `to` (which isn't in it).
 * Every step does a bounded amount of work and the steps are counted, so no rule, however odd,
 * keeps the page busy: `cut` says that it gave up early. The start itself always counts.
 */
export function repeat(rule, start, date, from, to, untilWall = (u) => u.wall) {
  const out = [], none = { list: start >= from && start < to ? [start] : [], cut: false, n: 1 };
  if (!rule) return none;
  const s = ymd(Math.floor(start / DAY)), sod = ((start % DAY) + DAY) % DAY, by = { ...rule.by };
  const last = rule.until ? (rule.until.date ? rule.until.wall + DAY - 1 : untilWall(rule.until)) : Infinity;
  const { freq, interval, wkst } = rule;
  if (!['BYWEEKNO', 'BYYEARDAY', 'BYMONTHDAY', 'BYDAY'].some((k) => by[k])) {
    if (freq === 'YEARLY') { by.BYMONTH ??= [s.m]; by.BYMONTHDAY = [s.d]; } else if (freq === 'MONTHLY') by.BYMONTHDAY = [s.d]; else if (freq === 'WEEKLY') by.BYDAY = [{ n: 0, wd: s.wd }];
  }
  const nth = freq === 'MONTHLY' || (freq === 'YEARLY' && !by.BYWEEKNO); // only there "2nd Monday" means something
  const fits = (day) => {
    const t = ymd(day);
    if (by.BYMONTH && !by.BYMONTH.includes(t.m)) return false;
    if (by.BYMONTHDAY && !by.BYMONTHDAY.includes(t.d) && !by.BYMONTHDAY.includes(t.d - monthLen(t.y, t.m) - 1)) return false;
    if (by.BYYEARDAY) { const n = day - dayNo(t.y, 1, 1) + 1; if (!by.BYYEARDAY.includes(n) && !by.BYYEARDAY.includes(n - 1 - (dayNo(t.y + 1, 1, 1) - dayNo(t.y, 1, 1)))) return false; }
    if (by.BYWEEKNO) { const [a, b] = weekNo(day, wkst); if (!by.BYWEEKNO.includes(a) && !by.BYWEEKNO.includes(b)) return false; }
    if (by.BYDAY) {
      const inYear = freq === 'YEARLY' && !by.BYMONTH;
      const i = inYear ? day - dayNo(t.y, 1, 1) : t.d - 1, len = inYear ? dayNo(t.y + 1, 1, 1) - dayNo(t.y, 1, 1) : monthLen(t.y, t.m);
      if (!by.BYDAY.some((x) => x.wd === t.wd && (!x.n || !nth || x.n === Math.floor(i / 7) + 1 || x.n === -Math.floor((len - 1 - i) / 7) - 1))) return false;
    }
    return true;
  };

  let n = 0, steps = 0, cut = false, done = false;
  const give = (w) => { n++; if (w >= from && w < to) out.push(w); if ((rule.count && n >= rule.count) || out.length >= MOST_FOUND) { done = true; cut ||= out.length >= MOST_FOUND; } };
  const take = (w) => { if (w > last || w >= to) done = true; else if (w > start) give(w); };
  // Without a number of times, what came before `from` needn't be looked at.
  const ahead = !rule.count && from > start;
  if (!ahead) give(start);

  if (['HOURLY', 'MINUTELY', 'SECONDLY'].includes(freq) && !date) {
    const step = { HOURLY: 36e5, MINUTELY: 6e4, SECONDLY: 1e3 }[freq] * interval;
    let w = start + (ahead ? Math.floor((from - start) / step) * step : step);
    const ok = (l, v) => !l || l.includes(v);
    for (; w < to && !done; w += step) {
      if (++steps > MOST_STEPS) { cut = true; break; }
      const d = new Date(w);
      if (ok(by.BYHOUR, d.getUTCHours()) && ok(by.BYMINUTE, d.getUTCMinutes()) && ok(by.BYSECOND, d.getUTCSeconds()) && fits(Math.floor(w / DAY))) take(w);
    }
    return { list: out, cut, n };
  }

  const t0 = new Date(sod);
  const num = (a, b) => a - b;
  let times = [0];
  if (!date) {
    times = [];
    for (const h of [...new Set(by.BYHOUR || [t0.getUTCHours()])].sort(num)) for (const m of [...new Set(by.BYMINUTE || [t0.getUTCMinutes()])].sort(num)) for (const x of [...new Set(by.BYSECOND || [t0.getUTCSeconds()])].sort(num)) times.push((h * 3600 + m * 60 + x) * 1000);
    if (times.length > 1440) { times.length = 1440; cut = true; }
  }
  // Each step looks at one day, week, month or year.
  const sday = Math.floor(start / DAY), week0 = sday - ((s.wd - wkst + 7) % 7);
  const span = {
    DAILY: (k) => [sday + k * interval, 1],
    WEEKLY: (k) => [week0 + 7 * k * interval, 7],
    MONTHLY: (k) => { const m = s.m - 1 + k * interval, y = s.y + Math.floor(m / 12); return [dayNo(y, (m % 12) + 1, 1), monthLen(y, (m % 12) + 1)]; },
    YEARLY: (k) => [dayNo(s.y + k * interval, 1, 1), dayNo(s.y + k * interval + 1, 1, 1) - dayNo(s.y + k * interval, 1, 1)],
  }[freq === 'HOURLY' || freq === 'MINUTELY' || freq === 'SECONDLY' ? 'DAILY' : freq];
  const f = ymd(Math.floor(Math.max(from, start) / DAY));
  const passed = { DAILY: () => Math.floor(from / DAY) - sday, WEEKLY: () => Math.floor((Math.floor(from / DAY) - week0) / 7), MONTHLY: () => (f.y - s.y) * 12 + f.m - s.m, YEARLY: () => f.y - s.y }[freq] || (() => 0);
  let k = 0;
  if (ahead) k = Math.max(Math.floor(passed() / interval) - 1, 0);
  for (; !done; k++) {
    const [a, len] = span(k);
    if (!(a <= LAST_DAY) || a * DAY >= to || a * DAY > last) break; // written so that a date too far off for a computer (NaN) ends it too
    if ((steps += len) > MOST_STEPS) { cut = true; break; }
    let set = [];
    for (let d = a; d < a + len; d++) if (fits(d)) for (const t of times) set.push(d * DAY + t);
    if ((steps += set.length) > 3 * MOST_STEPS) { cut = true; break; }
    if (by.BYSETPOS) set = set.filter((_, i) => by.BYSETPOS.includes(i + 1) || by.BYSETPOS.includes(i - set.length));
    for (const w of set) { take(w); if (done) break; }
  }
  return { list: out, cut, n };
}

const dayText = (day, o = { day: 'numeric', month: 'long', year: 'numeric' }) => new Date(day * DAY).toLocaleDateString(undefined, { ...o, timeZone: 'UTC' });
export const weekday = (wd, style = 'long') => dayText(3 + wd, { weekday: style }); // 4 January 1970 was a Sunday
const wordList = (l) => (l.length < 2 ? l.join('') : l.slice(0, -1).join(', ') + ' and ' + l.at(-1));

/**
 * ruleForm says a rule as the page's form does: { freq: '' | DAILY | WEEKLY | MONTHLY | YEARLY, every,
 * days (of the week), on: 'day' | 'nth' | 'last', end: 'never' | 'until' | 'count', until (day), count }.
 * One the form can't show gives { freq: 'KEEP' }.
 */
export function ruleForm(text, day) {
  const out = { freq: '', every: 1, days: [ymd(day).wd], on: 'day', end: 'never', until: null, count: 10 };
  if (!text) return out;
  const r = readRule(text), t = nthOf(day), keep = { ...out, freq: 'KEEP' };
  const has = Object.keys(r?.by || {});
  if (!r || !['DAILY', 'WEEKLY', 'MONTHLY', 'YEARLY'].includes(r.freq)) return keep;
  Object.assign(out, { freq: r.freq, every: r.interval });
  if (r.count) Object.assign(out, { end: 'count', count: r.count }); else if (r.until) Object.assign(out, { end: 'until', until: r.until.utc ? localDay(r.until.wall) : Math.floor(r.until.wall / DAY) });
  const only = (...names) => has.every((k) => names.includes(k)), one = (k, v) => !r.by[k] || (r.by[k].length === 1 && v.includes(r.by[k][0]));
  if (r.freq === 'DAILY') return only() ? out : keep;
  if (r.freq === 'WEEKLY') {
    if (!only('BYDAY') || r.by.BYDAY?.some((x) => x.n)) return keep;
    if (r.by.BYDAY?.length) out.days = [...new Set(r.by.BYDAY.map((x) => x.wd))].sort();
    return out;
  }
  if (r.freq === 'YEARLY') return only('BYMONTH', 'BYMONTHDAY') && one('BYMONTH', [t.m]) && one('BYMONTHDAY', [t.d]) ? out : keep;
  if (!r.by.BYDAY) return only('BYMONTHDAY') && one('BYMONTHDAY', [t.d]) ? out : keep;
  const d = r.by.BYDAY, n = d[0]?.n || r.by.BYSETPOS?.[0];
  if (!only('BYDAY', 'BYSETPOS') || d.length !== 1 || d[0].wd !== t.wd || (r.by.BYSETPOS && (d[0].n || r.by.BYSETPOS.length > 1)) || !(n === t.n || (n === -1 && t.last))) return keep;
  return { ...out, on: n === -1 ? 'last' : 'nth' };
}

/** ruleFrom writes the form's rule for one that starts on that day. wkst: the first day of the week here. */
export function ruleFrom(f, day, allDay, zone, wkst = 1) {
  if (!f.freq || f.freq === 'KEEP') return '';
  const t = nthOf(day), out = ['FREQ=' + f.freq];
  if (f.every > 1) out.push('INTERVAL=' + f.every);
  if (f.freq === 'WEEKLY') { out.push('BYDAY=' + [...new Set([...f.days, ...(f.days.length ? [] : [t.wd])])].sort().map((d) => WD[d]).join(',')); if (f.every > 1 && wkst !== 1) out.push('WKST=' + WD[wkst]); }
  if (f.freq === 'MONTHLY') out.push(f.on === 'day' ? 'BYMONTHDAY=' + t.d : 'BYDAY=' + (f.on === 'last' ? -1 : t.n) + WD[t.wd]);
  if (f.end === 'count') out.push('COUNT=' + Math.max(1, f.count));
  if (f.end === 'until' && f.until !== null) out.push('UNTIL=' + (allDay ? writeWall(f.until * DAY, true) : stamp(toMs((f.until + 1) * DAY - 1000, zone))));
  return out.join(';');
}
export const nthText = (day) => { const t = nthOf(day); return { ...t, words: ['first', 'second', 'third', 'fourth', 'fifth'][t.n - 1] }; };

/** ruleText says it in words. */
export function ruleText(text, day) {
  const f = ruleForm(text, day), t = nthText(day);
  if (!f.freq) return '';
  if (f.freq === 'KEEP') return 'Repeats in a way of its own';
  const unit = { DAILY: 'day', WEEKLY: 'week', MONTHLY: 'month', YEARLY: 'year' }[f.freq];
  let s = f.every === 1 ? `Every ${unit}` : `Every ${f.every} ${unit}s`;
  if (f.freq === 'WEEKLY') s = f.days.length === 7 && f.every === 1 ? 'Every day' : s + ' on ' + wordList([...f.days].sort((a, b) => ((a + 6) % 7) - ((b + 6) % 7)).map((d) => weekday(d)));
  if (f.freq === 'MONTHLY') s += f.on === 'day' ? ' on day ' + t.d : ` on the ${f.on === 'last' ? 'last' : t.words} ${weekday(t.wd)}`;
  if (f.freq === 'YEARLY') s += ' on ' + dayText(day, { day: 'numeric', month: 'long' });
  return s + (f.end === 'count' ? `, ${f.count} times` : f.end === 'until' ? ', until ' + dayText(f.until) : '');
}

// ---------------------------------------------------------------- events

// wallIn says a time as a date of the series t: its wall time in the series' own zone.
const tod = (w) => ((w % DAY) + DAY) % DAY;
const wallIn = (w, t) => (t.start.date ? (w.date ? w.wall : localDay(w.ms) * DAY) : w.date ? w.wall + tod(t.start.wall) : toWall(w.ms, t.start.zone));

const DONE_DAYS = 1100; // the longest event that's looked for before the days shown

/** openFile reads one file: { root, zones, all: its events and tasks, main, changed }. */
export function openFile(data) {
  const root = parse(data).find((b) => b.name === 'VCALENDAR');
  if (!root) return null;
  const cal = { root, zones: new Map() };
  cal.all = root.items.filter((x) => x.items && (x.name === 'VEVENT' || x.name === 'VTODO'));
  cal.main = cal.all.find((x) => !line(x, 'RECURRENCE-ID'));
  cal.changed = cal.all.filter((x) => line(x, 'RECURRENCE-ID'));
  return cal;
}

function times(ev, cal) {
  const start = when(line(ev, 'DTSTART'), cal);
  if (!start) return null;
  const end = when(line(ev, 'DTEND'), cal), dur = !end && readDuration(line(ev, 'DURATION')?.value);
  if (start.date) return { start, days: Math.max(end ? localDay(end.ms) - start.day + (end.date ? 0 : 1) : dur ? dur.days : 1, 1), end };
  return { start, ms: Math.max(end ? end.ms - start.ms : dur ? toMs(start.wall + dur.days * DAY, start.zone) + dur.ms - start.ms : 0, 0), end };
}

const listed = (ev, cal, name) => lines(ev, name).flatMap((l) => l.value.split(',').map((v) => when({ ...l, value: v.split('/')[0] }, cal)).filter(Boolean));

const untilIn = (t) => (u) => (u.utc && !t.start.date ? toWall(u.wall, t.start.zone) : u.wall);

function found(ev, t, wall, cal, id) {
  const at = t.start, o = { ev, cal, id, title: text(ev, 'SUMMARY'), place: text(ev, 'LOCATION'), off: line(ev, 'STATUS')?.value.trim().toUpperCase() === 'CANCELLED', repeats: !!(cal.main && (line(cal.main, 'RRULE') || line(cal.main, 'RDATE'))) };
  if (at.date) { o.allDay = true; o.day = wall / DAY; o.lastDay = o.day + t.days - 1; o.start = dayMs(o.day); o.end = dayMs(o.lastDay + 1); } else { o.allDay = false; o.start = toMs(wall, at.zone); o.end = o.start + t.ms; o.day = localDay(o.start); o.lastDay = Math.max(localDay(o.end - (t.ms ? 1 : 0)), o.day); }
  return o;
}

/**
 * occurrences lists an open file's events from day `from` up to and with day `to`:
 * { title, place, allDay, start, end (ms), day, lastDay, off (cancelled), repeats, id }.
 * id is the wall time of this date in the series, which says which one it is, also after it moved.
 */
export function occurrences(cal, from, to) {
  const out = [];
  const add = (o) => { if (o.day <= to && o.lastDay >= from) out.push(o); };
  const m = cal.main, t = m && m.name === 'VEVENT' && times(m, cal);
  const moved = new Set();
  for (const ev of cal.changed) {
    if (ev.name !== 'VEVENT') continue;
    const rid = when(line(ev, 'RECURRENCE-ID'), cal), et = times(ev, cal);
    if (!rid || !et) continue;
    const id = wallIn(rid, t || { start: rid });
    moved.add(id);
    add(found(ev, et, et.start.wall, cal, id));
  }
  if (!t) return out;
  const rules = lines(m, 'RRULE').map((l) => readRule(l.value)), long = t.start.date ? t.days * DAY : t.ms;
  const a = Math.max((from - 2) * DAY - Math.min(long, DONE_DAYS * DAY), t.start.wall), b = (to + 3) * DAY;
  const date = t.start.date, until = untilIn(t);
  const walls = new Set();
  for (const r of rules.length ? rules : [null]) { const x = repeat(r, t.start.wall, date, a, b, until); if (x.cut) cal.cut = true; for (const w of x.list) walls.add(w); }
  for (const w of listed(m, cal, 'RDATE')) walls.add(wallIn(w, t));
  const skip = listed(m, cal, 'EXDATE'), skipIds = new Set(skip.filter((x) => !x.date || date).map((x) => wallIn(x, t))), skipDays = new Set(date ? [] : skip.filter((x) => x.date).map((x) => x.day));
  for (const w of walls) if (!moved.has(w) && !skipIds.has(w) && !skipDays.has(Math.floor(w / DAY))) add(found(m, t, w, cal, w));
  return out;
}

// ---------------------------------------------------------------- what an event says, and changing it

const AFTER = (l) => param(l, 'RELATED').toUpperCase() === 'END';
/** alarms: { min: minutes before the start (below 0: after it), or null when it's of another kind }. */
function alarms(ev) {
  return blocks(ev, 'VALARM').map((b) => {
    const l = line(b, 'TRIGGER'), d = l && !AFTER(l) && readDuration(l.value);
    return { min: d && (line(b, 'ACTION')?.value.trim().toUpperCase() || 'DISPLAY') !== 'EMAIL' ? 0 - (d.days * 1440 + d.ms / 6e4) : null, block: b };
  });
}

/** details gives an event's fields. at is one date of a series, from occurrences. */
export function details(ev, cal, at) {
  const t = times(ev, cal), zone = t.start.zone;
  const o = at && at.ev === ev ? at : found(ev, t, t.start.wall, cal, 0);
  const org = line(ev, 'ORGANIZER');
  const person = (l) => ({ name: param(l, 'CN') || l.value.replace(/^mailto:/i, ''), email: /^mailto:/i.test(l.value) ? l.value.slice(7) : '', answer: param(l, 'PARTSTAT').toUpperCase() });
  return {
    title: text(ev, 'SUMMARY'), allDay: o.allDay, start: o.start, end: o.end, day: o.day, lastDay: o.lastDay,
    zone: t.start.date || zone === FLOAT || zone === UTC ? '' : zone.id, place: text(ev, 'LOCATION'), notes: text(ev, 'DESCRIPTION'), url: line(ev, 'URL')?.value.replace(/\\([,;])/g, '$1') || '',
    rule: line(ev, 'RRULE')?.value.trim() || '', alarms: alarms(ev).map((a) => a.min), people: lines(ev, 'ATTENDEE').map(person), organizer: org ? person(org) : null, off: o.off,
    free: line(ev, 'TRANSP')?.value.trim().toUpperCase() === 'TRANSPARENT',
  };
}

const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);
function touch(b, now) {
  put(b, makeLine('DTSTAMP', stamp(now)));
  put(b, makeLine('LAST-MODIFIED', stamp(now)));
  if (b.name !== 'VEVENT' && b.name !== 'VTODO') return;
  put(b, makeLine('SEQUENCE', (parseInt(line(b, 'SEQUENCE')?.value, 10) || 0) + 1));
}

function setAlarms(ev, want) {
  const have = alarms(ev);
  const left = want.filter((x) => x !== null);
  const gone = new Set();
  for (const a of have) {
    if (a.min === null) { if (!want.includes(null)) gone.add(a.block); continue; }
    const i = left.indexOf(a.min);
    if (i >= 0) left.splice(i, 1); else gone.add(a.block);
  }
  ev.items = ev.items.filter((x) => !gone.has(x));
  for (const min of left) {
    const m = Math.abs(min), iso = m % 1440 === 0 && m ? `P${m / 1440}D` : m >= 1440 ? `P${Math.floor(m / 1440)}DT${m % 1440}M` : m % 60 === 0 && m ? `PT${m / 60}H` : `PT${m}M`;
    ev.items.push({ name: 'VALARM', items: [makeLine('ACTION', 'DISPLAY'), makeLine('TRIGGER', (min > 0 ? '-' : '') + iso), makeLine('DESCRIPTION', enText(text(ev, 'SUMMARY') || 'Reminder'))] });
  }
}

const nthOf = (day) => { const t = ymd(day), n = Math.floor((t.d - 1) / 7) + 1; return { n, last: t.d + 7 > monthLen(t.y, t.m), ...t }; };
/** shiftRule makes a rule fit a new first day: "every Thursday" moved to a Friday is every Friday. */
export function shiftRule(s, fromDay, toDay) {
  if (!s || fromDay === toDay) return s;
  const a = nthOf(fromDay), b = nthOf(toDay);
  return s.split(';').map((p) => {
    const [k, v = ''] = p.split('=');
    switch (k.toUpperCase()) {
      case 'BYDAY': {
        const l = v.toUpperCase().split(',');
        const to = l.map((x) => {
          const m = /^([+-]?\d+)?([A-Z]{2})$/.exec(x);
          if (!m || m[2] !== WD[a.wd]) return x;
          return (!m[1] ? '' : +m[1] < 0 ? (b.last ? '-1' : b.n) : b.n > 4 ? '-1' : b.n) + WD[b.wd];
        });
        return 'BYDAY=' + [...new Set(to)].join(',');
      }
      case 'BYMONTHDAY': return +v === a.d ? 'BYMONTHDAY=' + b.d : p;
      case 'BYMONTH': return +v === a.m ? 'BYMONTH=' + b.m : p;
      default: return p;
    }
  }).join(';');
}

// fieldsInto writes what changed from `was` to `f` into the event, and leaves the rest alone.
// Times are in ms, or days when it's all day.
function fieldsInto(ev, cal, was, f, here) {
  if (f.title !== was.title) putText(ev, 'SUMMARY', f.title);
  if (f.place !== was.place) { putText(ev, 'LOCATION', f.place); drop(ev, 'GEO', 'X-APPLE-STRUCTURED-LOCATION'); } // these are about the old place
  if (f.notes !== was.notes) { putText(ev, 'DESCRIPTION', f.notes); drop(ev, 'X-ALT-DESC'); } // the same notes as a web page
  const t = times(ev, cal);
  const newTime = f.allDay !== was.allDay || f.day !== was.day || f.lastDay !== was.lastDay || (!f.allDay && (f.start !== was.start || f.end !== was.end));
  const zone = t.start.date || (f.rule && (t.start.zone === UTC || t.start.zone === FLOAT) && f.rule !== was.rule) ? here : t.start.zone;
  if (newTime || (f.rule !== was.rule && zone !== t.start.zone && !f.allDay)) {
    const keep = (n) => line(ev, n)?.params || [];
    if (f.allDay) {
      put(ev, timeLine('DTSTART', f.day * DAY, zone, true, keep('DTSTART')));
      put(ev, timeLine('DTEND', (f.lastDay + 1) * DAY, zone, true, keep('DTEND')));
    } else {
      put(ev, timeLine('DTSTART', toWall(f.start, zone), zone, false, keep('DTSTART')));
      // An end in a zone of its own, such as a flight's, stays in it.
      const ez = t.end && !t.end.date && !t.start.date && t.end.zone !== t.start.zone && zone === t.start.zone ? t.end.zone : zone;
      put(ev, timeLine('DTEND', toWall(f.end, ez), ez, false, keep('DTEND')));
    }
    drop(ev, 'DURATION');
  }
  if (!same(f.alarms, was.alarms)) setAlarms(ev, f.alarms);
}

// useZones adds a description of every zone the file now names, and drops none.
function useZones(cal, now) {
  const have = new Set(blocks(cal.root, 'VTIMEZONE').map((b) => line(b, 'TZID')?.value.trim()));
  const need = new Map();
  const look = (b) => { for (const x of b.items) { if (x.items) { if (x.name !== 'VTIMEZONE') look(x); } else { const z = param(x, 'TZID'); if (z && !have.has(z)) { const t = readTime(x.value.split(/[,/]/)[0]); need.set(z, Math.min(need.get(z) ?? Infinity, t ? t.wall : now)); } } } };
  look(cal.root);
  const made = [];
  for (const [z, from] of need) if (formatter(z)) made.push(describe(z, from));
  if (made.length) cal.root.items.splice(cal.root.items.findIndex((x) => x.items), 0, ...made);
}

const newFile = () => ({ root: { name: 'VCALENDAR', items: [makeLine('VERSION', '2.0'), makeLine('PRODID', '-//RaidPilot//Calendar//EN')] }, zones: new Map() });
const finish = (cal, now) => { useZones(cal, now); return write(cal.root); };
export const newId = () => { const h = [...crypto.getRandomValues(new Uint8Array(16))].map((b) => b.toString(16).padStart(2, '0')).join(''); return [h.slice(0, 8), h.slice(8, 12), '4' + h.slice(13, 16), 'a' + h.slice(17, 20), h.slice(20)].join('-'); }; // randomUUID needs https

/** newEvent makes a file from fields: { title, allDay, start, end | day, lastDay, rule, alarms, place, notes }. */
export function newEvent(f, { now = Date.now(), uid = newId(), here = localZone() } = {}) {
  const cal = newFile(), ev = { name: 'VEVENT', items: [makeLine('UID', uid), makeLine('CREATED', stamp(now))] };
  put(ev, makeLine('DTSTAMP', stamp(now))); put(ev, makeLine('LAST-MODIFIED', stamp(now)));
  if (f.allDay) { put(ev, timeLine('DTSTART', f.day * DAY, here, true)); put(ev, timeLine('DTEND', (f.lastDay + 1) * DAY, here, true)); } else { put(ev, timeLine('DTSTART', toWall(f.start, here), here)); put(ev, timeLine('DTEND', toWall(f.end, here), here)); }
  putText(ev, 'SUMMARY', f.title || '(No title)');
  if (f.rule) put(ev, makeLine('RRULE', f.rule));
  putText(ev, 'LOCATION', f.place); putText(ev, 'DESCRIPTION', f.notes);
  if (f.allDay) put(ev, makeLine('TRANSP', 'TRANSPARENT')); // a birthday or a trip doesn't make you busy
  setAlarms(ev, f.alarms || []);
  cal.root.items.push(ev);
  return finish(cal, now);
}

const untilBefore = (t, wall) => (t.start.date ? writeWall(wall - DAY, true) : t.start.zone === FLOAT ? writeWall(wall - 1000) : stamp(toMs(wall, t.start.zone) - 1000));
const ruleWith = (s, set) => [...s.split(';').filter((p) => p && !/^(COUNT|UNTIL)=/i.test(p)), ...set].join(';');
const idLine = (name, wall, t) => timeLine(name, wall, t.start.zone, t.start.date);
const recId = (ev, t, cal) => { const r = when(line(ev, 'RECURRENCE-ID'), cal); return r ? wallIn(r, t) : null; };
// The dates left out (EXDATE) and added (RDATE), put through fn; what it gives as null goes. nt: how
// the series' dates are written now.
function mapDates(ev, cal, t, fn, nt = t) {
  for (const name of ['EXDATE', 'RDATE']) {
    if (!line(ev, name)) continue;
    const walls = listed(ev, cal, name).map((w) => wallIn(w, t)), to = walls.map(fn);
    if (nt === t && same(to, walls)) continue;
    drop(ev, name);
    for (const w of to) if (w !== null) append(ev, idLine(name, w, nt));
  }
}

/**
 * changeEvent changes one: { text } to store in its place, and for "this and later" also { more },
 * the new series, to store as a file of its own.
 * at: the occurrence that was opened. was: its details then. f: the fields now.
 * which: 'one', 'later' or 'all' for one that repeats.
 */
export function changeEvent(data, at, was, f, which, { now = Date.now(), here = localZone(), uid = newId() } = {}) {
  const cal = openFile(data), main = cal.main, t = main && times(main, cal);
  const done = () => ({ text: finish(cal, now) });
  const own = cal.changed.find((x) => x.name === 'VEVENT' && t && recId(x, t, cal) === at.id);
  if (!main || !t || !at.repeats) { // one that doesn't repeat, or a single date you were invited to
    const ev = main || cal.changed.find((x) => { const o = occurrences({ ...cal, changed: [x], main: null }, -1e6, 1e7)[0]; return o && o.id === at.id; });
    fieldsInto(ev, cal, was, f, here);
    if (f.rule !== was.rule) { if (f.rule) put(ev, makeLine('RRULE', f.rule)); else drop(ev, 'RRULE'); }
    touch(ev, now);
    return done();
  }
  if (which === 'one') {
    let ev = own;
    if (!ev) {
      ev = copy(main);
      drop(ev, 'RRULE', 'RDATE', 'EXDATE', 'EXRULE', 'DURATION');
      const a = at.id, e = t.start.date ? a + t.days * DAY : toWall(toMs(a, t.start.zone) + t.ms, t.start.zone);
      put(ev, idLine('DTSTART', a, t)); put(ev, idLine('DTEND', e, t));
      const i = ev.items.findIndex((x) => x.name === 'UID');
      ev.items.splice(i + 1, 0, idLine('RECURRENCE-ID', a, t));
      cal.root.items.splice(cal.root.items.lastIndexOf(cal.changed.at(-1) || main) + 1, 0, ev);
    }
    fieldsInto(ev, cal, was, { ...f, rule: was.rule }, here);
    touch(ev, now);
    return done();
  }
  // All of them, or this and later: the first date moves as far as the one that was changed did.
  if (which === 'all' || at.id <= t.start.wall) { series(cal, t, t.start.wall, at.id, was, f, here, now); return done(); }
  // This and later: the old series ends before this date, and a new one starts with it.
  const base = at.id, next = openFile(data), m = next.main, nt = times(m, next);
  const before = splitOff(cal, t, base, now);
  put(m, idLine('DTSTART', base, nt));
  put(m, idLine('DTEND', nt.start.date ? base + nt.days * DAY : toWall(toMs(base, nt.start.zone) + nt.ms, nt.start.zone), nt));
  drop(m, 'DURATION');
  mapDates(m, next, nt, (w) => (w >= base ? w : null));
  next.root.items = next.root.items.filter((x) => !next.changed.includes(x) || recId(x, nt, next) >= base);
  next.changed = next.changed.filter((x) => next.root.items.includes(x));
  const old = line(m, 'RRULE')?.value.trim() || '', count = readRule(old)?.count, rule = count ? ruleWith(old, ['COUNT=' + Math.max(count - before, 1)]) : old;
  if (rule) put(m, makeLine('RRULE', rule));
  for (const x of [m, ...next.changed]) { put(x, makeLine('UID', uid)); put(x, makeLine('SEQUENCE', 0)); }
  series(next, times(m, next), base, base, { ...was, rule }, { ...f, rule: f.rule === was.rule ? rule : f.rule }, here, now);
  return { text: finish(cal, now), more: finish(next, now) };
}

// series changes a whole series as one of its dates (id) was changed, from `was` to `f`. first is
// the wall time of its first date, t its times.
function series(cal, t, first, id, was, f, here, now) {
  const ev = cal.main, z = f.allDay || t.start.date ? here : t.start.zone;
  const target = f.allDay ? f.day * DAY : toWall(f.start, z), from = was.allDay ? was.day * DAY : toWall(was.start, z);
  const days = Math.floor(target / DAY) - Math.floor(from / DAY), day = Math.floor(id / DAY);
  const old = line(ev, 'RRULE')?.value.trim() || '';
  let rule = f.rule === was.rule ? shiftRule(old, day, day + days) : f.rule;
  const start = details(ev, cal, found(ev, t, first, cal, first));
  const want = { ...f, allDay: start.allDay, start: start.start, end: start.end, day: start.day, lastDay: start.lastDay, rule };
  if (f.allDay !== was.allDay || target !== from || f.end - f.start !== was.end - was.start || f.lastDay - f.day !== was.lastDay - was.day) {
    const w = (Math.floor((t.start.date ? first : toWall(start.start, z)) / DAY) + days) * DAY + (f.allDay ? 0 : tod(target));
    want.allDay = f.allDay; want.day = Math.floor(w / DAY); want.lastDay = want.day + f.lastDay - f.day;
    want.start = f.allDay ? dayMs(want.day) : toMs(w, z); want.end = f.allDay ? dayMs(want.lastDay + 1) : want.start + f.end - f.start;
  }
  fieldsInto(ev, cal, { ...start, rule: old, title: was.title, place: was.place, notes: was.notes, alarms: was.alarms }, want, here);
  const nt = times(ev, cal), until = f.rule === was.rule && readRule(rule)?.until;
  if (until && (nt.start.wall !== first || nt.start.date !== t.start.date)) { // its last date moves too
    const last = Math.floor((until.utc && !t.start.date ? toWall(until.wall, t.start.zone) : until.wall) / DAY) + Math.floor(nt.start.wall / DAY) - Math.floor(first / DAY);
    rule = ruleWith(rule, ['UNTIL=' + (nt.start.date ? writeWall(last * DAY, true) : nt.start.zone === FLOAT ? writeWall((last + 1) * DAY - 1000) : stamp(toMs((last + 1) * DAY - 1000, nt.start.zone)))]);
  }
  if (rule !== old) { if (rule) put(ev, makeLine('RRULE', rule)); else drop(ev, 'RRULE'); }
  if (!rule) { drop(ev, 'EXDATE', 'RDATE'); cal.root.items = cal.root.items.filter((x) => !cal.changed.includes(x)); } else {
    // What says which dates were left out or changed has to move along.
    const timed = !nt.start.date && !t.start.date;
    const now0 = timed ? toWall(toMs(first, t.start.zone), nt.start.zone) : 0, step = Math.floor(nt.start.wall / DAY) - Math.floor(first / DAY);
    const to = (w) => (timed ? toWall(toMs(w, t.start.zone), nt.start.zone) + nt.start.wall - now0 : (Math.floor(w / DAY) + step) * DAY + (nt.start.date ? 0 : tod(nt.start.wall)));
    if (nt.start.wall !== first || nt.start.date !== t.start.date || nt.start.zone !== t.start.zone) {
      const ids = cal.changed.map((x) => recId(x, t, cal));
      mapDates(ev, cal, t, to, nt);
      cal.changed.forEach((x, i) => { if (ids[i] !== null) put(x, idLine('RECURRENCE-ID', to(ids[i]), nt)); });
    }
    if (f.rule !== was.rule) { // a changed date the new rule no longer has would stay behind on its own
      const r = readRule(rule), has = (w) => repeat(r, nt.start.wall, nt.start.date, w, w + 1, untilIn(nt)).list.length > 0;
      cal.root.items = cal.root.items.filter((x) => !cal.changed.includes(x) || has(recId(x, nt, cal)));
    }
  }
  // Dates that were changed on their own get the new words where they still had the old ones.
  for (const x of cal.changed) for (const [n, k] of [['SUMMARY', 'title'], ['LOCATION', 'place'], ['DESCRIPTION', 'notes']]) if (f[k] !== was[k] && text(x, n) === was[k]) putText(x, n, f[k]);
  touch(ev, now);
}

// splitOff ends a series before the date `wall`, and says how many dates it had until then.
function splitOff(cal, t, wall, now) {
  const main = cal.main, l = line(main, 'RRULE');
  let n = 0;
  if (l) {
    const r = readRule(l.value);
    n = r?.count ? repeat(r, t.start.wall, t.start.date, t.start.wall, wall).list.length : 0;
    put(main, makeLine('RRULE', ruleWith(l.value.trim(), ['UNTIL=' + untilBefore(t, wall)])));
  }
  mapDates(main, cal, t, (w) => (w < wall ? w : null));
  cal.root.items = cal.root.items.filter((x) => !cal.changed.includes(x) || recId(x, t, cal) < wall);
  touch(main, now);
  return n;
}

/** removeEvent deletes 'one', 'later' or 'all': { text } to store, or { gone: true } to delete the file. */
export function removeEvent(data, at, which, { now = Date.now() } = {}) {
  const cal = openFile(data), main = cal.main, t = main && times(main, cal);
  if (which === 'all' || !main || !t || !at.repeats) return { gone: true };
  if (which === 'later') {
    if (at.id <= t.start.wall) return { gone: true };
    splitOff(cal, t, at.id, now);
  } else {
    cal.root.items = cal.root.items.filter((x) => !cal.changed.includes(x) || recId(x, t, cal) !== at.id);
    append(main, idLine('EXDATE', at.id, t));
  }
  touch(main, now);
  const left = openFile(write(cal.root)), r = line(left.main, 'RRULE') && readRule(line(left.main, 'RRULE').value);
  // Nothing left of a series that ends: the file would stay behind, invisible.
  if (!left.changed.length && (!r || r.until || (r.count && r.count < 1000)) && !occurrences(left, Math.floor(t.start.wall / DAY) - 2, r?.until ? Math.floor(r.until.wall / DAY) + 2 : Math.floor(t.start.wall / DAY) + 40000).length) return { gone: true };
  return { text: finish(cal, now) };
}

// ---------------------------------------------------------------- describing a zone (VTIMEZONE)

const offsetText = (ms) => { const s = Math.abs(ms) / 1000; return (ms < 0 ? '-' : '+') + pad(Math.floor(s / 3600)) + pad(Math.floor(s / 60) % 60) + (s % 60 ? pad(s % 60) : ''); };

/** describe writes a zone out for other apps: with a rule where the clocks change by one, else with dates. */
export function describe(tz, from) {
  const y0 = Math.max(new Date(from).getUTCFullYear() - 1, 1970), z = known(tz), changes = [];
  for (let d = Date.UTC(y0, 0, 1), o = z.at(d); d < Date.UTC(y0 + 21, 0, 1); d += DAY) {
    const next = z.at(d + DAY);
    if (next === o) continue;
    let a = d, b = d + DAY; // the change is in (a, b]
    while (b - a > 1000) { const m = Math.floor((a + b) / 2000) * 1000; if (z.at(m) === o) a = m; else b = m; }
    changes.push({ ms: b, wall: b + o, from: o, to: next });
    o = next;
  }
  const low = Math.min(...changes.map((c) => c.to), z.at(from));
  const part = (o, first, extra) => ({ name: o.to === low ? 'STANDARD' : 'DAYLIGHT', items: [makeLine('DTSTART', writeWall(first)), makeLine('TZOFFSETFROM', offsetText(o.from)), makeLine('TZOFFSETTO', offsetText(o.to)), makeLine('TZNAME', offsetText(o.to)), ...extra] });
  const b = { name: 'VTIMEZONE', items: [makeLine('TZID', tz)] };
  const o0 = z.at(Date.UTC(y0, 0, 1));
  if (!changes.length) { b.items.push({ ...part({ from: o0, to: o0 }, 0, []), name: 'STANDARD' }); return b; }
  const up = changes.filter((c) => c.to > c.from), down = changes.filter((c) => c.to < c.from);
  const ruleOf = (l) => { // the same weekday of the same month every year
    const d = l.map((c) => ({ ...nthOf(Math.floor(c.wall / DAY)), at: c.wall % DAY, c }));
    const every = (fn) => d.every((x) => fn(x) === fn(d[0]));
    if (l.length !== 21 || !every((x) => x.m) || !every((x) => x.wd) || !every((x) => x.at) || !every((x) => x.c.from) || !every((x) => x.c.to) || !d.every((x, i) => x.y === y0 + i)) return '';
    const day = WD[d[0].wd];
    if (d.every((x) => x.last)) return `FREQ=YEARLY;BYMONTH=${d[0].m};BYDAY=-1${day}`;
    if (every((x) => x.n)) return `FREQ=YEARLY;BYMONTH=${d[0].m};BYDAY=${d[0].n}${day}`;
    const lo = Math.min(...d.map((x) => x.d)), hi = Math.max(...d.map((x) => x.d));
    return hi - lo === 6 ? `FREQ=YEARLY;BYMONTH=${d[0].m};BYMONTHDAY=${[0, 1, 2, 3, 4, 5, 6].map((i) => lo + i).join(',')};BYDAY=${day}` : '';
  };
  const ra = ruleOf(up), rb = ruleOf(down);
  if (ra && rb) { b.items.push(part(up[0], up[0].wall, [makeLine('RRULE', ra)]), part(down[0], down[0].wall, [makeLine('RRULE', rb)])); return b; }
  b.items.push({ ...part({ from: o0, to: o0 }, Date.UTC(y0, 0, 1), []), name: 'STANDARD' });
  const kinds = new Map();
  for (const c of changes) { const k = c.from + '|' + c.to; kinds.set(k, [...(kinds.get(k) || []), c]); }
  for (const l of kinds.values()) b.items.push(part(l[0], l[0].wall, l.slice(1).map((c) => makeLine('RDATE', writeWall(c.wall)))));
  return b;
}

// ---------------------------------------------------------------- tasks

/** task reads a file's task, or null: { title, due (ms or null), dueDay, timed, priority, notes, done, repeats, percent }. */
export function task(cal) {
  const b = cal?.all.find((x) => x.name === 'VTODO' && !line(x, 'RECURRENCE-ID'));
  if (!b) return null;
  const due = when(line(b, 'DUE'), cal), start = when(line(b, 'DTSTART'), cal), st = line(b, 'STATUS')?.value.trim().toUpperCase() || '';
  const done = st === 'COMPLETED' || (!st && !!line(b, 'COMPLETED')) || line(b, 'PERCENT-COMPLETE')?.value.trim() === '100';
  const p = parseInt(line(b, 'PRIORITY')?.value, 10) || 0;
  return { title: text(b, 'SUMMARY'), notes: text(b, 'DESCRIPTION'), due: due ? due.ms : null, dueDay: due ? (due.date ? due.day : localDay(due.ms)) : null, timed: !!due && !due.date, start: start ? start.ms : null,
    priority: p, done, off: st === 'CANCELLED', doneAt: when(line(b, 'COMPLETED'), cal)?.ms || null, repeats: !!line(b, 'RRULE'), rule: line(b, 'RRULE')?.value.trim() || '', percent: parseInt(line(b, 'PERCENT-COMPLETE')?.value, 10) || 0, uid: line(b, 'UID')?.value || '', parent: lines(b, 'RELATED-TO').find((l) => !param(l, 'RELTYPE') || param(l, 'RELTYPE').toUpperCase() === 'PARENT')?.value || '', alarms: alarms(b).length };
}

const doneLines = (b, now) => { put(b, makeLine('STATUS', 'COMPLETED')); put(b, makeLine('COMPLETED', stamp(now))); put(b, makeLine('PERCENT-COMPLETE', 100)); };

/** newTask and changeTask take { title, notes, dueDay, due (ms, when timed), timed, priority }. */
export function newTask(f, { now = Date.now(), uid = newId(), here = localZone() } = {}) {
  const cal = newFile(), b = { name: 'VTODO', items: [makeLine('UID', uid), makeLine('CREATED', stamp(now)), makeLine('DTSTAMP', stamp(now)), makeLine('LAST-MODIFIED', stamp(now))] };
  putText(b, 'SUMMARY', f.title || '(No title)'); putText(b, 'DESCRIPTION', f.notes);
  if (f.priority) put(b, makeLine('PRIORITY', f.priority));
  if (f.dueDay !== null && f.dueDay !== undefined) put(b, f.timed ? timeLine('DUE', toWall(f.due, here), here) : timeLine('DUE', f.dueDay * DAY, here, true));
  put(b, makeLine('STATUS', 'NEEDS-ACTION'));
  cal.root.items.push(b);
  return finish(cal, now);
}

export function changeTask(data, was, f, { now = Date.now(), here = localZone() } = {}) {
  const cal = openFile(data), b = cal.all.find((x) => x.name === 'VTODO' && !line(x, 'RECURRENCE-ID'));
  if (f.title !== was.title) putText(b, 'SUMMARY', f.title);
  if (f.notes !== was.notes) putText(b, 'DESCRIPTION', f.notes);
  if (f.priority !== was.priority) { if (f.priority) put(b, makeLine('PRIORITY', f.priority)); else drop(b, 'PRIORITY'); }
  if (f.dueDay !== was.dueDay || f.timed !== was.timed || (f.timed && f.due !== was.due)) {
    const old = when(line(b, 'DUE'), cal), start = when(line(b, 'DTSTART'), cal), zone = old && !old.date ? old.zone : here;
    drop(b, 'DUE', 'DURATION');
    if (f.dueDay !== null) {
      put(b, f.timed ? timeLine('DUE', toWall(f.due, zone), zone) : timeLine('DUE', f.dueDay * DAY, zone, true));
      // A start has to be of the same kind and not later than the due date, or phones refuse the task.
      const due = when(line(b, 'DUE'), cal);
      if (start && (start.date !== due.date || start.ms > due.ms)) { if (line(b, 'RRULE')) put(b, timeLine('DTSTART', due.wall, due.zone, due.date)); else drop(b, 'DTSTART'); }
    }
  }
  touch(b, now);
  return finish(cal, now);
}

/** tickTask marks it done, or not done. One that repeats goes on to its next date: { text, next (ms) }. */
export function tickTask(data, done, { now = Date.now() } = {}) {
  const cal = openFile(data), b = cal.all.find((x) => x.name === 'VTODO' && !line(x, 'RECURRENCE-ID'));
  let next = null;
  if (!done) { put(b, makeLine('STATUS', 'NEEDS-ACTION')); drop(b, 'COMPLETED', 'PERCENT-COMPLETE'); } else {
    const l = line(b, 'RRULE'), rule = l && readRule(l.value), due = when(line(b, 'DUE'), cal), start = when(line(b, 'DTSTART'), cal), at = due || start;
    if (rule && at) {
      const from = at.wall + 1, far = rule.freq === 'YEARLY' ? 41 * 366 * rule.interval : 1500 * Math.min(rule.interval, 400);
      const w = rule.count === 1 ? undefined : repeat({ ...rule, count: 0 }, at.wall, at.date, from, from + Math.min(far, 1e6) * DAY, untilIn({ start: at })).list[0];
      if (w !== undefined) {
        next = at.date ? dayMs(w / DAY) : toMs(w, at.zone);
        if (due) put(b, timeLine('DUE', w, due.zone, due.date, line(b, 'DUE').params));
        if (start) put(b, timeLine('DTSTART', start.wall + w - at.wall, start.zone, start.date, line(b, 'DTSTART').params));
        if (rule.count) put(b, makeLine('RRULE', ruleWith(l.value.trim(), ['COUNT=' + (rule.count - 1)])));
        put(b, makeLine('STATUS', 'NEEDS-ACTION')); drop(b, 'COMPLETED', 'PERCENT-COMPLETE');
      }
    }
    if (next === null) doneLines(b, now);
  }
  touch(b, now);
  return { text: finish(cal, now), next };
}

// ---------------------------------------------------------------- contacts

const PHONE = { CELL: 'mobile', IPHONE: 'mobile', FAX: 'fax', PAGER: 'pager', HOME: 'home', WORK: 'work', MAIN: 'main', OTHER: 'other' };
const typesOf = (l) => l.params.filter((p) => p.name === 'TYPE').flatMap((p) => p.values.flatMap((v) => v.split(','))).map((v) => v.trim().toUpperCase());
const labelOf = (card, l) => { // Apple and DAVx5 keep a label of your own beside it: item1.X-ABLabel:School
  if (!l.group) return '';
  const x = card.items.find((y) => y.name === 'X-ABLABEL' && y.group.toUpperCase() === l.group.toUpperCase());
  return x ? deText(x.value).replace(/^_\$!<(.*)>!\$_$/, '$1').trim() : '';
};
const kindOf = (card, l) => {
  const own = labelOf(card, l), t = typesOf(l);
  if (own) { const k = own.toLowerCase(); return ['mobile', 'home', 'work', 'fax', 'main', 'other', 'pager'].includes(k) ? k : own; }
  for (const k of ['CELL', 'IPHONE', 'FAX', 'PAGER', 'HOME', 'WORK', 'MAIN', 'OTHER']) if (t.includes(k)) return PHONE[k];
  return '';
};
const list = (v) => split(v, ',', false).map(deText);
const comps = (v) => split(v, ';', false);
const plainUri = (l, scheme) => { const v = deText(l.value).trim(); return v.toLowerCase().startsWith(scheme) ? v.slice(scheme.length) : v; };

// A birthday is { y (0 when it isn't known), m, d }.
export function readBirthday(l) {
  const v = (l?.value || '').trim(), omit = param(l, 'X-APPLE-OMIT-YEAR');
  let m = /^(\d{4})-?(\d\d)-?(\d\d)(?:T.*)?$/i.exec(v);
  if (m) return { y: +m[1] === +omit || +m[1] <= 1604 ? 0 : +m[1], m: +m[2], d: +m[3] };
  m = /^--(\d\d)-?(\d\d)/.exec(v);
  return m ? { y: 0, m: +m[1], d: +m[2] } : null;
}

/** contact reads a card. Each phone, email, address and web page also has its line, for changing it. */
export function contact(data) {
  const card = parse(data).find((b) => b.name === 'VCARD');
  if (!card) return null;
  const n = comps(line(card, 'N')?.value || '').map((x) => deText(x).trim()), fn = text(card, 'FN').trim();
  const org = comps(line(card, 'ORG')?.value || '').map((x) => deText(x).trim());
  const ways = (name, read) => lines(card, name).map((l) => ({ value: read(l), kind: kindOf(card, l), pref: typesOf(l).includes('PREF') || !!param(l, 'PREF'), line: l })).filter((x) => (typeof x.value === 'string' ? x.value : Object.values(x.value).some(Boolean)));
  if (!n.some(Boolean) && fn && fn !== org[0]) n[1] = fn; // some apps give the whole name only
  const c = {
    card, uid: line(card, 'UID')?.value || '', version: line(card, 'VERSION')?.value.trim() || '3.0',
    last: n[0] || '', first: n[1] || '', middle: n[2] || '', prefix: n[3] || '', suffix: n[4] || '', fn, nick: lines(card, 'NICKNAME').flatMap((l) => list(l.value)).join(', '),
    company: org[0] || '', department: org.slice(1).filter(Boolean).join(', '), title: text(card, 'TITLE'),
    phones: ways('TEL', (l) => plainUri(l, 'tel:')), emails: ways('EMAIL', (l) => plainUri(l, 'mailto:')), urls: ways('URL', (l) => deText(l.value).trim()),
    addresses: ways('ADR', (l) => { const a = comps(l.value).map((x) => deText(x).trim()); return { pobox: a[0] || '', extra: a[1] || '', street: a[2] || '', city: a[3] || '', region: a[4] || '', zip: a[5] || '', country: a[6] || '' }; }),
    birthday: readBirthday(line(card, 'BDAY')), birthdayText: text(card, 'BDAY'), notes: lines(card, 'NOTE').map((l) => deText(l.value)).join('\n'),
    groups: lines(card, 'CATEGORIES').flatMap((l) => list(l.value)).map((x) => x.trim()).filter(Boolean),
    isGroup: /^group$/i.test((line(card, 'KIND') || line(card, 'X-ADDRESSBOOKSERVER-KIND'))?.value.trim() || ''),
    members: [...lines(card, 'MEMBER'), ...lines(card, 'X-ADDRESSBOOKSERVER-MEMBER')].map((l) => l.value.replace(/^urn:uuid:/i, '')),
  };
  c.name = fn || [c.first, c.last].filter(Boolean).join(' ') || c.nick || c.company || c.emails[0]?.value || c.phones[0]?.value || 'No name';
  return c;
}

const KINDS = { mobile: 'CELL', home: 'HOME', work: 'WORK', main: 'MAIN', fax: 'FAX', pager: 'PAGER', other: 'OTHER' };
// typed gives a line the type picked for it. Other types, such as VOICE and PREF, stay.
function typed(card, l, kind) {
  if (kind === kindOf(card, l)) return l;
  const old = card.version === '2.1' && l.params.some((p) => p.bare);
  const keep = l.params.filter((p) => p.name !== 'TYPE'), t = l.params.filter((p) => p.name === 'TYPE').flatMap((p) => p.values.flatMap((v) => v.split(','))).filter((v) => !KINDS_IN.has(v.trim().toUpperCase()));
  if (KINDS[kind]) t.unshift(KINDS[kind]);
  if (l.group) card.items = card.items.filter((x) => x.name !== 'X-ABLABEL' || x.group.toUpperCase() !== l.group.toUpperCase());
  return makeLine(l.name, l.value, [...(t.length ? [{ name: 'TYPE', values: t, bare: old }] : []), ...keep], l.group);
}
const KINDS_IN = new Set(Object.keys(PHONE));

// waysInto stores the phones (or emails, …) of the form: changed ones in their own place, new ones after them.
function waysInto(card, name, was, now, writeValue) {
  const kept = new Map(now.filter((x) => x.line).map((x) => [x.line, x])), had = new Set(was.map((x) => x.line));
  card.items = card.items.filter((l) => !had.has(l) || kept.has(l));
  // A label without what it's about goes too.
  const groups = new Set(card.items.filter((x) => x.name !== 'X-ABLABEL' && x.name !== 'X-ABADR').map((x) => (x.group || '').toUpperCase()));
  card.items = card.items.filter((x) => !['X-ABLABEL', 'X-ABADR'].includes(x.name) || !x.group || groups.has(x.group.toUpperCase()));
  for (const [l, x] of kept) {
    const w = was.find((y) => y.line === l);
    let n = l;
    if (!same(x.value, w.value)) n = makeLine(name, writeValue(x.value, l), l.params.filter((p) => !(p.name === 'VALUE' && name !== 'URL') && p.name !== 'LABEL'), l.group);
    if (x.kind !== w.kind) { const i = card.items.indexOf(l); if (n !== l) card.items[i] = n; const nn = typed(card, n, x.kind); card.items[card.items.indexOf(n)] = nn; } else if (n !== l) card.items[card.items.indexOf(l)] = n;
  }
  let at = card.items.findLastIndex((x) => x.name === name);
  if (at < 0) at = card.items.length - 1;
  for (const x of now) if (!x.line) card.items.splice(++at, 0, makeLine(name, writeValue(x.value), KINDS[x.kind] ? [{ name: 'TYPE', values: [KINDS[x.kind]], bare: card.version === '2.1' }] : []));
}

const adrText = (a, l) => { const c = l ? comps(l.value) : []; const f = [a.pobox, a.extra, a.street, a.city, a.region, a.zip, a.country]; const old = c.map((x) => deText(x).trim()); return f.map((x, i) => ((old[i] || '') === (x || '') ? c[i] || '' : enText(x))).join(';'); };

const fullName = (f) => [f.prefix, f.first, f.middle, f.last].filter(Boolean).join(' ') + (f.suffix ? ', ' + f.suffix : '');

function contactInto(card, was, f, now) {
  const words = ['last', 'first', 'middle', 'prefix', 'suffix'];
  if (words.some((k) => f[k] !== was[k])) {
    const old = comps(line(card, 'N')?.value || '');
    put(card, makeLine('N', words.map((k, i) => (f[k] === was[k] ? old[i] || '' : enText(f[k]))).join(';'), line(card, 'N')?.params, line(card, 'N')?.group));
    put(card, makeLine('FN', enText(fullName(f) || f.company || f.emails[0]?.value || f.phones[0]?.value || 'No name'), [], line(card, 'FN')?.group));
    drop(card, 'SORT-STRING');
  } else if (f.company !== was.company && !words.some((k) => f[k])) put(card, makeLine('FN', enText(f.company || f.emails[0]?.value || f.phones[0]?.value || 'No name')));
  if (f.company !== was.company) {
    const l = line(card, 'ORG'), rest = comps(l?.value || '').slice(1);
    if (f.company || rest.some(Boolean)) put(card, makeLine('ORG', [enText(f.company), ...rest].join(';'), l?.params, l?.group)); else drop(card, 'ORG');
  }
  if (f.title !== was.title) putText(card, 'TITLE', f.title);
  if (!same(f.birthday, was.birthday)) {
    const b = f.birthday;
    if (!b) drop(card, 'BDAY'); else if (b.y) put(card, makeLine('BDAY', card.version === '4.0' ? `${pad(b.y, 4)}${pad(b.m)}${pad(b.d)}` : `${pad(b.y, 4)}-${pad(b.m)}-${pad(b.d)}`)); else put(card, card.version === '4.0' ? makeLine('BDAY', `--${pad(b.m)}${pad(b.d)}`) : makeLine('BDAY', `1604-${pad(b.m)}-${pad(b.d)}`, [P('X-APPLE-OMIT-YEAR', '1604')]));
  }
  if (f.notes !== was.notes) putText(card, 'NOTE', f.notes);
  if (!same(f.groups, was.groups)) { drop(card, 'CATEGORIES'); if (f.groups.length) put(card, makeLine('CATEGORIES', f.groups.map(enText).join(','))); }
  waysInto(card, 'TEL', was.phones, f.phones, (v) => enText(v));
  waysInto(card, 'EMAIL', was.emails, f.emails, (v) => enText(v));
  waysInto(card, 'URL', was.urls, f.urls, (v) => v.replace(/[\r\n]/g, ''));
  waysInto(card, 'ADR', was.addresses, f.addresses, adrText);
  if (f.photo !== undefined) { // base64 of a JPEG, or '' to take it away
    drop(card, 'PHOTO');
    if (f.photo) put(card, card.version === '4.0' ? makeLine('PHOTO', 'data:image/jpeg;base64,' + f.photo) : card.version === '2.1' ? makeLine('PHOTO', f.photo, [P('ENCODING', 'BASE64'), { name: 'TYPE', values: ['JPEG'], bare: true }]) : makeLine('PHOTO', f.photo, [P('ENCODING', 'b'), P('TYPE', 'JPEG')]));
  }
  put(card, makeLine('REV', card.version === '4.0' ? stamp(now) : new Date(now).toISOString().replace(/\.\d+/, '')));
}

const EMPTY = { last: '', first: '', middle: '', prefix: '', suffix: '', company: '', title: '', phones: [], emails: [], urls: [], addresses: [], birthday: null, notes: '', groups: [] };

export function newContact(f, { now = Date.now(), uid = newId() } = {}) {
  const card = { name: 'VCARD', version: '3.0', items: [makeLine('VERSION', '3.0'), makeLine('PRODID', '-//RaidPilot//Contacts//EN'), makeLine('UID', uid), makeLine('N', ';;;;'), makeLine('FN', 'No name')] };
  contactInto(card, EMPTY, { ...EMPTY, ...f }, now);
  if (!f.first && !f.last && !f.company) put(card, makeLine('FN', enText(f.emails?.[0]?.value || f.phones?.[0]?.value || 'No name')));
  return write(card);
}

/** changeContact: c is what contact() gave for this text, f the same fields as they are now. */
export function changeContact(c, f, { now = Date.now() } = {}) {
  const card = { ...copy(c.card), version: c.version };
  contactInto(card, c, f, now);
  return write(card);
}

/** linkOk: only links that can't run anything. */
export const linkOk = (s) => /^(https?:\/\/|mailto:|tel:)/i.test(String(s).trim());
