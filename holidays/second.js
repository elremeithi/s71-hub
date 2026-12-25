'use strict';
// The second collection: node second.js 2026 2028 > second.json. Used only to check the first one
// (build.py), so its names of holidays aren't passed on.
// { "days": { "GB-SCT": ["2026-01-01", ...], ... }, "countries": { "GB": "United Kingdom", ... } }
const Holidays = require('date-holidays');
const [from, to] = process.argv.slice(2).map(Number);
const out = {};
const pad = (n) => String(n).padStart(2, '0');
function add(id, ...where) {
  const h = new Holidays(...where, { types: ['public'] });
  const days = new Set();
  for (let y = from; y <= to; y++) {
    for (const x of h.getHolidays(y) || []) {
      if (x.type !== 'public') continue;
      // x.date is the first day where it is; start and end are moments, which give the number of days
      const [Y, M, D] = x.date.slice(0, 10).split('-').map(Number);
      const n = Math.max(1, Math.round((x.end - x.start) / 864e5));
      for (let i = 0; i < n; i++) { const d = new Date(Date.UTC(Y, M - 1, D + i)); days.add(`${d.getUTCFullYear()}-${pad(d.getUTCMonth() + 1)}-${pad(d.getUTCDate())}`); }
    }
  }
  out[id] = [...days].sort();
}
const all = new Holidays();
for (const c of Object.keys(all.getCountries())) {
  add(c, c);
  for (const s of Object.keys(all.getStates(c) || {})) add(c + '-' + s, c, s);
}
const countries = {}, name = new Intl.DisplayNames(['en'], { type: 'region', fallback: 'none' });
for (let i = 0; i < 676; i++) { const c = String.fromCharCode(65 + Math.floor(i / 26), 65 + (i % 26)); if (name.of(c)) countries[c] = name.of(c); }
process.stdout.write(JSON.stringify({ days: out, countries }));
