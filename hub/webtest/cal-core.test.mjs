// Checks hub/web/assets/cal-core.js: node --test hub/webtest/*.mjs
// Run it with several TZ=…, as the times it shows depend on where the browser is.
import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import * as C from '../web/assets/cal-core.js';

const eq = assert.deepEqual, NOW = Date.UTC(2026, 11, 25, 8), opt = { now: NOW, uid: 'new-uid' };
const crlf = (s) => s.replace(/\r?\n/g, '\r\n');
const cal = (...body) => crlf(`BEGIN:VCALENDAR\nVERSION:2.0\nPRODID:x\n${body.join('\n')}\nEND:VCALENDAR\n`);
const ev = (...l) => cal('BEGIN:VEVENT', 'UID:u1', 'DTSTAMP:20260101T000000Z', ...l, 'END:VEVENT');
const day = (s) => Date.UTC(s.slice(0, 4), s.slice(4, 6) - 1, s.slice(6, 8)) / 864e5;
const iso = (ms) => new Date(ms).toISOString().slice(0, 16);
const occ = (text, from, to) => C.occurrences(C.openFile(text), day(from), day(to)).sort((a, b) => a.start - b.start);
const starts = (text, from, to) => occ(text, from, to).map((o) => iso(o.start));
const at = (text, d) => occ(text, d, d)[0];
const fields = (o) => { const d = C.details(o.ev, o.cal, o); return [d, structuredClone({ ...d })]; };
const change = (text, d, set, which) => { const o = at(text, d), [was, f] = fields(o); return C.changeEvent(text, o, was, Object.assign(f, set(was)), which, opt); };
const linesOf = (text) => text.replace(/\r\n[ \t]/g, '').split('\r\n').filter(Boolean);
// The lines that are only in a, and only in b.
const diff = (a, b) => { const x = linesOf(a), y = linesOf(b); return [x.filter((l) => { const i = y.indexOf(l); if (i >= 0) y.splice(i, 1); return i < 0; }), y]; };
const known = /^(DTSTAMP|LAST-MODIFIED|SEQUENCE|REV)[:;]/;
const changed = (a, b) => diff(a, b).map((l) => l.filter((x) => !known.test(x)));

// ---------------------------------------------------------------- files as other apps write them

const TZ_BERLIN = 'BEGIN:VTIMEZONE\nTZID:Europe/Berlin\nBEGIN:STANDARD\nDTSTART:19961027T030000\nRRULE:FREQ=YEARLY;BYDAY=-1SU;BYMONTH=10\nTZNAME:CET\nTZOFFSETFROM:+0200\nTZOFFSETTO:+0100\nEND:STANDARD\nBEGIN:DAYLIGHT\nDTSTART:19810329T020000\nRRULE:FREQ=YEARLY;BYDAY=-1SU;BYMONTH=3\nTZNAME:CEST\nTZOFFSETFROM:+0100\nTZOFFSETTO:+0200\nEND:DAYLIGHT\nEND:VTIMEZONE';
const SAMPLES = Object.fromEntries(Object.entries({
  davx5event: `BEGIN:VCALENDAR
VERSION:2.0
PRODID:DAVx5/4.4.3-ose ical4j/3.2.19 (org.fossify.calendar)
BEGIN:VEVENT
DTSTAMP:20261201T101112Z
UID:7f0f0d0e-1111-4222-8333-444455556666
SEQUENCE:2
SUMMARY:زيارة الطبيب
LOCATION:Clinic\\, 2nd floor
DESCRIPTION:Bring the blue card\\; and the old results
DTSTART;TZID=Europe/Berlin:20261224T100000
DTEND;TZID=Europe/Berlin:20261224T110000
RRULE:FREQ=WEEKLY;COUNT=4;BYDAY=TH
CLASS:PUBLIC
COLOR:tomato
STATUS:CONFIRMED
BEGIN:VALARM
TRIGGER:-PT10M
ACTION:DISPLAY
DESCRIPTION:زيارة الطبيب
END:VALARM
END:VEVENT
${TZ_BERLIN}
END:VCALENDAR
`,
  iphoneevent: `BEGIN:VCALENDAR
CALSCALE:GREGORIAN
PRODID:-//Apple Inc.//iPhone OS 18.1//EN
VERSION:2.0
${TZ_BERLIN}
BEGIN:VEVENT
ATTENDEE;CN="Ann, Lee";CUTYPE=INDIVIDUAL;EMAIL="ann@example.com";PARTSTAT=A
 CCEPTED;ROLE=REQ-PARTICIPANT:mailto:ann@example.com
CREATED:20261201T080000Z
DTEND;TZID=Europe/Berlin:20261224T193000
DTSTAMP:20261201T080001Z
DTSTART;TZID=Europe/Berlin:20261224T183000
LAST-MODIFIED:20261201T080000Z
LOCATION:Cafe\\nMain Street 1
ORGANIZER;CN="Me":mailto:me@example.com
SEQUENCE:1
SUMMARY:Coffee
TRANSP:OPAQUE
UID:0E1A2B3C-0000-4000-8000-00000000ABCD
URL;VALUE=URI:https://example.com/x?a=1,2
X-APPLE-STRUCTURED-LOCATION;VALUE=URI;X-ADDRESS="Main Street 1";X-APPLE-RA
 DIUS=70;X-TITLE=Cafe:geo:52.5,13.4
X-APPLE-TRAVEL-ADVISORY-BEHAVIOR:AUTOMATIC
BEGIN:VALARM
ACTION:DISPLAY
DESCRIPTION:Reminder
TRIGGER:-PT30M
UID:AAAA
X-WR-ALARMUID:AAAA
END:VALARM
BEGIN:VALARM
ACTION:DISPLAY
DESCRIPTION:Time to leave
TRIGGER;X-APPLE-TRAVEL-DURATION=PT20M:-PT20M
END:VALARM
END:VEVENT
END:VCALENDAR
`,
  google: `BEGIN:VCALENDAR
PRODID:-//Google Inc//Google Calendar 70.9054//EN
VERSION:2.0
CALSCALE:GREGORIAN
METHOD:PUBLISH
BEGIN:VEVENT
DTSTART:20261224T070000Z
DTEND:20261224T080000Z
DTSTAMP:20261201T000000Z
UID:abcdef1234567890@google.com
CREATED:20261130T120000Z
DESCRIPTION:<b>Agenda</b><br>Join: https://meet.example.com/abc-defg-hij\\n\\
 nLine
LAST-MODIFIED:20261201T000000Z
LOCATION:
SEQUENCE:0
STATUS:CONFIRMED
SUMMARY:Weekly call
TRANSP:OPAQUE
X-GOOGLE-CONFERENCE:https://meet.example.com/abc-defg-hij
END:VEVENT
END:VCALENDAR
`,
  nextcloud: `BEGIN:VCALENDAR
CALSCALE:GREGORIAN
VERSION:2.0
PRODID:-//IDN nextcloud.com//Calendar app 5.0.1//EN
BEGIN:VEVENT
CREATED:20261201T080000Z
DTSTAMP:20261201T080100Z
LAST-MODIFIED:20261201T080100Z
SEQUENCE:3
UID:11112222-3333-4444-5555-666677778888
DTSTART;VALUE=DATE:20261230
DTEND;VALUE=DATE:20270102
STATUS:CONFIRMED
SUMMARY:Holiday
RRULE:FREQ=YEARLY;BYMONTH=12;BYMONTHDAY=30
CATEGORIES:Family,Travel
END:VEVENT
END:VCALENDAR
`,
  outlook: `BEGIN:VCALENDAR
PRODID:-//Microsoft Corporation//Outlook 16.0 MIMEDIR//EN
VERSION:2.0
METHOD:PUBLISH
X-MS-OLK-FORCEINSPECTOROPEN:TRUE
BEGIN:VTIMEZONE
TZID:W. Europe Standard Time
BEGIN:STANDARD
DTSTART:16011028T030000
RRULE:FREQ=YEARLY;BYDAY=-1SU;BYMONTH=10
TZOFFSETFROM:+0200
TZOFFSETTO:+0100
END:STANDARD
BEGIN:DAYLIGHT
DTSTART:16010325T020000
RRULE:FREQ=YEARLY;BYDAY=-1SU;BYMONTH=3
TZOFFSETFROM:+0100
TZOFFSETTO:+0200
END:DAYLIGHT
END:VTIMEZONE
BEGIN:VEVENT
CLASS:PUBLIC
DTEND;TZID="W. Europe Standard Time":20260324T103000
DTSTAMP:20260301T100000Z
DTSTART;TZID="W. Europe Standard Time":20260324T100000
PRIORITY:5
RRULE:FREQ=WEEKLY;COUNT=3;BYDAY=TU
SEQUENCE:0
SUMMARY;LANGUAGE=en-us:Review
TRANSP:OPAQUE
UID:040000008200E00074C5B7101A82E008000000
X-ALT-DESC;FMTTYPE=text/html:<html><body>Hi</body></html>
X-MICROSOFT-CDO-BUSYSTATUS:BUSY
BEGIN:VALARM
TRIGGER:-PT15M
ACTION:DISPLAY
DESCRIPTION:Reminder
END:VALARM
END:VEVENT
END:VCALENDAR
`,
  thunderbird: `BEGIN:VCALENDAR
PRODID:-//Mozilla.org/NONSGML Mozilla Calendar V1.1//EN
VERSION:2.0
${TZ_BERLIN}
BEGIN:VEVENT
CREATED:20261201T080000Z
LAST-MODIFIED:20261202T080000Z
DTSTAMP:20261202T080000Z
UID:c0ffee00-0000-4000-8000-000000000000
SUMMARY:Stand-up
RRULE:FREQ=DAILY;UNTIL=20270110T083000Z
EXDATE:20261225T083000Z
DTSTART;TZID=Europe/Berlin:20261221T093000
DTEND;TZID=Europe/Berlin:20261221T094500
TRANSP:OPAQUE
X-MOZ-GENERATION:4
END:VEVENT
BEGIN:VEVENT
CREATED:20261202T080000Z
LAST-MODIFIED:20261202T080000Z
DTSTAMP:20261202T080000Z
UID:c0ffee00-0000-4000-8000-000000000000
SUMMARY:Stand-up
RECURRENCE-ID;TZID=Europe/Berlin:20261228T093000
DTSTART;TZID=Europe/Berlin:20261228T110000
DTEND;TZID=Europe/Berlin:20261228T111500
X-MOZ-GENERATION:4
END:VEVENT
END:VCALENDAR
`,
  iphone: `BEGIN:VCARD
VERSION:3.0
PRODID:-//Apple Inc.//iPhone OS 18.1//EN
N:Lee;Ann;Mary;Dr.;
FN:Dr. Ann Mary Lee
ORG:Acme\\, Inc.;Research
TITLE:Head of Tests
EMAIL;type=INTERNET;type=HOME;type=pref:ann@example.com
TEL;type=CELL;type=VOICE;type=pref:+971 50 000 0001
item1.TEL:+971 4 000 0002
item1.X-ABLabel:School
item2.ADR;type=HOME;type=pref:;;1 Sheikh St\\nFloor 2;Abu Dhabi;;;United Ara
 b Emirates
item2.X-ABADR:ae
item3.URL;type=pref:https\\://example.com/a
item3.X-ABLabel:_$!<HomePage>!$_
item4.X-ABRELATEDNAMES:Tom
item4.X-ABLabel:_$!<Brother>!$_
BDAY;X-APPLE-OMIT-YEAR=1604:1604-04-12
X-SOCIALPROFILE;type=twitter:https://example.com/ann
PHOTO;ENCODING=b;TYPE=JPEG:/9j/4AAQSkZJRgABAQ==
REV:2026-12-01T08:00:00Z
UID:ann-1
END:VCARD
`,
  davx5: `BEGIN:VCARD
VERSION:3.0
PRODID:DAVx5/4.4.3-ose ez-vcard/0.12.1
UID:sara-1
FN:سارة أحمد
N:أحمد;سارة;;;
TEL;TYPE=CELL:0500000003
EMAIL;TYPE=WORK:sara@example.com
CATEGORIES:Family,Work\\, old
X-PHONETIC-FIRST-NAME:Sara
IMPP;X-SERVICE-TYPE=Jabber:xmpp:sara@example.com
NOTE:مرحبا
REV:20261201T080000Z
END:VCARD
`,
  nextcloudcard: `BEGIN:VCARD
VERSION:4.0
UID:bob-1
FN:Bob Roe
ADR;TYPE=HOME:;;Street 1;London;;N1;UK
EMAIL;TYPE=HOME;PREF=1:bob@example.com
TEL;TYPE="cell,voice";VALUE=uri:tel:+44 20 7946 0000
BDAY;VALUE=DATE:19900305
PHOTO:data:image/jpeg;base64,/9j/4AAQSkZJRgABAQ==
RELATED;TYPE=friend:Ann
REV:20261201T080000Z
END:VCARD
`,
  outlook21: `BEGIN:VCARD
VERSION:2.1
N;LANGUAGE=en-us:Fox;Carl
FN:Carl Fox
UID:carl-1
ORG:Fox Ltd
TEL;CELL;VOICE:0500000004
TEL;WORK;VOICE:0500000005
ADR;WORK;PREF:;;Road 2;Dubai;;;UAE
EMAIL;PREF;INTERNET:carl@example.com
X-MS-OL-DEFAULT-POSTAL-ADDRESS:2
REV:20261201T080000Z
END:VCARD
`,
  group: `BEGIN:VCARD
VERSION:3.0
UID:g-1
FN:Friends
N:Friends;;;;
X-ADDRESSBOOKSERVER-KIND:group
X-ADDRESSBOOKSERVER-MEMBER:urn:uuid:ann-1
X-ADDRESSBOOKSERVER-MEMBER:urn:uuid:bob-1
END:VCARD
`,
}).map(([k, v]) => [k, crlf(v)]));

// ---------------------------------------------------------------- lines

test('folding keeps every line within 75 bytes, and whole letters', () => {
  const s = 'SUMMARY:' + 'موعد طبيب الأسنان 🦷 '.repeat(12);
  for (const l of C.fold(s).split('\r\n')) assert.ok(Buffer.byteLength(l) <= 75, l);
  assert.equal(C.fold(s).replace(/\r\n /g, ''), s);
});

test('a file nobody changed comes back as it was', () => {
  for (const [name, text] of Object.entries(SAMPLES)) assert.equal(C.parse(text).map(C.write).join(''), text, name);
});

test('line ends, a byte order mark, and broken files', () => {
  const t = ev('DTSTART:20261224T100000Z', 'SUMMARY:A');
  assert.equal(occ('\ufeff' + t.replace(/\r/g, ''), '20261224', '20261224').length, 1);
  for (const bad of ['', 'hello', 'BEGIN:VCALENDAR', 'END:VEVENT\nEND:VCALENDAR', 'BEGIN:VCALENDAR\nBEGIN:VEVENT\nEND:VCALENDAR', ev('SUMMARY:no start'), ev('DTSTART:tomorrow'), ev('DTSTART:20260231'), ev('DTSTART;TZID=Nowhere/Land:20261224T100000', 'DURATION:P9999999999999W')]) {
    const c = C.openFile(bad);
    if (c) C.occurrences(c, day('20261201'), day('20261231'));
  }
  assert.equal(C.contact('nothing'), null);
});

// ---------------------------------------------------------------- repeating

test('repeat rules agree with python-dateutil', () => {
  const w = (s) => Date.UTC(s.slice(0, 4), s.slice(4, 6) - 1, s.slice(6, 8), s.slice(9, 11), s.slice(11, 13));
  const list = JSON.parse(fs.readFileSync(new URL('rules.json', import.meta.url)));
  assert.ok(list.length > 300);
  for (const [r, s, a, b, want, n] of list) {
    const x = C.repeat(C.readRule(r), w(s), false, w(a), w(b));
    eq([x.list.length, x.list.slice(0, 20)], [n, want.map(w)], `${r} from ${s}`);
  }
});

test('no rule keeps the page busy', () => {
  const all = (n) => [...Array(n).keys()].join();
  for (const r of ['FREQ=DAILY;BYMONTH=2;BYMONTHDAY=30', 'FREQ=SECONDLY;BYMONTH=2;BYMONTHDAY=30', 'FREQ=MONTHLY;BYSETPOS=366;BYDAY=MO', 'FREQ=SECONDLY', 'FREQ=YEARLY;INTERVAL=1000000;BYMONTH=2;BYMONTHDAY=30',
    `FREQ=DAILY;BYHOUR=${all(24)};BYMINUTE=${all(60)};BYSECOND=${all(60)}`, 'FREQ=SECONDLY;COUNT=999999999', 'FREQ=YEARLY;INTERVAL=99999999999999999999', 'FREQ=WEEKLY;COUNT=99999999;BYWEEKNO=53', 'FREQ=DAILY;INTERVAL=0', 'FREQ=DAILY;INTERVAL=-1', 'FREQ=NEVER', '']) {
    const t = performance.now();
    occ(ev('DTSTART:20200101T090000Z', 'RRULE:' + r), '20261201', '20270131');
    assert.ok(performance.now() - t < 1500, `${r}: ${performance.now() - t} ms`);
  }
});

test('dates left out, added and changed on their own', () => {
  const t = cal('BEGIN:VEVENT', 'UID:u1', 'DTSTART;TZID=Europe/London:20261201T090000', 'DTEND;TZID=Europe/London:20261201T093000', 'RRULE:FREQ=DAILY;COUNT=6', 'EXDATE;TZID=Europe/London:20261202T090000,20261203T090000', 'EXDATE:20261204T090000Z',
    'RDATE;TZID=Europe/London:20261220T110000', 'SUMMARY:Stand-up', 'END:VEVENT',
    'BEGIN:VEVENT', 'UID:u1', 'RECURRENCE-ID:20261205T090000Z', 'DTSTART;TZID=Europe/London:20261215T140000', 'DTEND;TZID=Europe/London:20261215T150000', 'SUMMARY:Moved', 'END:VEVENT',
    'BEGIN:VEVENT', 'UID:u1', 'RECURRENCE-ID;TZID=Europe/London:20261206T090000', 'DTSTART;TZID=Europe/London:20261206T090000', 'STATUS:CANCELLED', 'SUMMARY:Off', 'END:VEVENT');
  eq(occ(t, '20261201', '20261231').map((o) => [iso(o.start), o.title, o.off]), [['2026-12-01T09:00', 'Stand-up', false], ['2026-12-06T09:00', 'Off', true], ['2026-12-15T14:00', 'Moved', false], ['2026-12-20T11:00', 'Stand-up', false]]);
  eq(starts(ev('DTSTART:20261201T090000Z', 'RRULE:FREQ=DAILY;COUNT=3', 'EXDATE;VALUE=DATE:20261202'), '20261201', '20261231'), ['2026-12-01T09:00', '2026-12-03T09:00']);
  eq(occ(ev('DTSTART;VALUE=DATE:20261201', 'RRULE:FREQ=DAILY;UNTIL=20261203', 'EXDATE;VALUE=DATE:20261202'), '20261101', '20261231').map((o) => o.day), [day('20261201'), day('20261203')]);
});

test('UNTIL is the last one that counts', () => {
  eq(starts(ev('DTSTART;TZID=America/New_York:20261201T200000', 'RRULE:FREQ=DAILY;UNTIL=20261204T010000Z'), '20261130', '20261231').length, 3);
  eq(starts(ev('DTSTART;TZID=America/New_York:20261201T200000', 'RRULE:FREQ=DAILY;UNTIL=20261204T005959Z'), '20261130', '20261231').length, 2);
  eq(starts(ev('DTSTART;TZID=America/New_York:20261201T200000', 'RRULE:FREQ=DAILY;UNTIL=20261203'), '20261130', '20261231').length, 3);
});

// ---------------------------------------------------------------- times and zones

test('an event stays at its hour when the clocks change', () => {
  eq(starts(ev('DTSTART;TZID=Europe/London:20260327T090000', 'RRULE:FREQ=DAILY;COUNT=4'), '20260320', '20260405'), ['2026-03-27T09:00', '2026-03-28T09:00', '2026-03-29T08:00', '2026-03-30T08:00']);
  eq(starts(ev('DTSTART;TZID=America/New_York:20261030T090000', 'RRULE:FREQ=DAILY;COUNT=4'), '20261025', '20261110'), ['2026-10-30T13:00', '2026-10-31T13:00', '2026-11-01T14:00', '2026-11-02T14:00']);
  // 01:30 doesn't exist on 29 March and comes twice on 25 October.
  eq(starts(ev('DTSTART;TZID=Europe/London:20260328T013000', 'RRULE:FREQ=DAILY;COUNT=2'), '20260320', '20260405'), ['2026-03-28T01:30', '2026-03-29T01:30']);
  eq(starts(ev('DTSTART;TZID=Europe/London:20261025T013000'), '20261020', '20261030'), ['2026-10-25T00:30']);
});

test('zones by other names, and those only the file describes', () => {
  eq(starts(ev('DTSTART;TZID=/mozilla.org/20050126_1/Europe/Berlin:20260701T100000'), '20260701', '20260701'), ['2026-07-01T08:00']);
  eq(starts(SAMPLES.outlook, '20260101', '20261231'), ['2026-03-24T09:00', '2026-03-31T08:00', '2026-04-07T08:00']);
  eq(starts(ev('DTSTART;TZID=UTC:20260701T100000'), '20260701', '20260701'), ['2026-07-01T10:00']);
  // One nobody knows is taken as the time here.
  assert.equal(occ(ev('DTSTART;TZID=Moon Time:20260701T100000'), '20260630', '20260702')[0].start, new Date(2026, 6, 1, 10).getTime());
  assert.equal(occ(ev('DTSTART:20260701T100000'), '20260630', '20260702')[0].start, new Date(2026, 6, 1, 10).getTime());
});

test('whole days are the same days everywhere', () => {
  const o = occ(ev('DTSTART;VALUE=DATE:20261224', 'DTEND;VALUE=DATE:20261227', 'SUMMARY:Trip'), '20261225', '20261225')[0];
  eq([o.day, o.lastDay, o.start, o.end], [day('20261224'), day('20261226'), new Date(2026, 11, 24).getTime(), new Date(2026, 11, 27).getTime()]);
  eq(occ(ev('DTSTART;VALUE=DATE:20261224'), '20261224', '20261224').length, 1);
  eq(occ(ev('DTSTART;VALUE=DATE:20261224'), '20261225', '20261226').length, 0);
  eq(occ(ev('DTSTART;VALUE=DATE:20260301', 'DURATION:P3D'), '20260303', '20260303').length, 1);
});

test('a described zone says the same as the browser knows', () => {
  for (const z of ['Europe/London', 'America/New_York', 'Asia/Dubai', 'Africa/Casablanca', 'Asia/Jerusalem', 'Australia/Sydney', 'America/Santiago', 'Europe/Dublin', 'Australia/Lord_Howe', 'Asia/Kolkata', 'Africa/Cairo', 'UTC']) {
    const text = C.write(C.describe(z, Date.UTC(2026, 11, 1)));
    // Named differently, it can only be read from its own description.
    const own = text.replace(`TZID:${z}`, 'TZID:Own Time');
    const make = (tz, block) => cal(block.trimEnd(), 'BEGIN:VEVENT', 'UID:u', `DTSTART;TZID=${tz}:20251201T120000`, 'RRULE:FREQ=DAILY;INTERVAL=5', 'END:VEVENT');
    for (const [a, b] of [['20251201', '20261231'], ['20350101', '20351231']]) eq(starts(make('Own Time', own), a, b), starts(make(z, ''), a, b), z);
  }
});

// ---------------------------------------------------------------- new events

const here = new Date(2026, 11, 28, 18, 30).getTime();
const F = { title: 'Dinner; with, Ann\nand Bob', allDay: false, start: here, end: here + 36e5, day: day('20261228'), lastDay: day('20261228'), rule: '', alarms: [30, 0], place: 'مطعم', notes: 'Bring \\ wine' };

test('a new event reads back as it was typed', () => {
  const text = C.newEvent(F, opt), o = at(text, '20261228'), d = C.details(o.ev, o.cal, o);
  for (const k of ['title', 'allDay', 'start', 'end', 'rule', 'alarms', 'place', 'notes']) eq(d[k], F[k], k);
  const tz = Intl.DateTimeFormat().resolvedOptions().timeZone;
  if (tz !== 'UTC') { assert.match(text, new RegExp(`DTSTART;TZID=${tz}:20261228T183000\r\n`)); assert.match(text, new RegExp(`BEGIN:VTIMEZONE\r\nTZID:${tz}\r\n`)); }
  assert.match(text, /SUMMARY:Dinner\\; with\\, Ann\\nand Bob\r\n/);
  assert.match(text, /TRIGGER:-PT30M\r\n/);
  assert.equal(text.match(/BEGIN:VCALENDAR/g).length, 1);
  const whole = C.newEvent({ ...F, allDay: true, lastDay: day('20261230'), rule: 'FREQ=YEARLY' }, opt), w = at(whole, '20271229');
  eq([w.day, w.lastDay, w.allDay], [day('20271228'), day('20271230'), true]);
  assert.match(whole, /DTSTART;VALUE=DATE:20261228\r\nDTEND;VALUE=DATE:20261231\r\n/);
  assert.ok(!whole.includes('VTIMEZONE'));
});

test('text can never become another line', () => {
  const t = C.newEvent({ ...F, title: 'x\r\nEND:VEVENT\r\nATTACH:http://example.com', place: 'a\rb', rule: 'FREQ=DAILY\r\nX-BAD:1' }, opt);
  eq(linesOf(t).filter((l) => /^(ATTACH|X-BAD|b)/.test(l)), []);
  assert.equal(C.openFile(t).all.length, 1);
  assert.ok(!C.newContact({ first: 'a\nTEL:1', urls: [{ value: 'http://x\r\nTEL:2', kind: '' }] }, opt).includes('\nTEL:'));
});

// ---------------------------------------------------------------- changing one

test('a new title touches the title only, in every app’s files', () => {
  for (const [name, text] of Object.entries(SAMPLES).filter(([, t]) => t.includes('BEGIN:VEVENT'))) {
    const o = C.occurrences(C.openFile(text), day('20260101'), day('20271231'))[0], [was, f] = fields(o);
    const out = C.changeEvent(text, o, was, { ...f, title: 'New title' }, 'all', opt).text;
    const [gone, added] = changed(text, out);
    assert.ok(gone.length && gone.every((l) => l.startsWith('SUMMARY')), `${name}: ${gone}`);
    assert.ok(added.every((l) => /^SUMMARY.*:New title$/.test(l)), `${name}: ${added}`);
    assert.match(out, /SEQUENCE:\d+/);
  }
});

test('saving without a change changes nothing that matters', () => {
  for (const text of Object.values(SAMPLES).filter((t) => t.includes('BEGIN:VEVENT'))) {
    for (const which of ['all', 'one']) {
      const o = C.occurrences(C.openFile(text), day('20260101'), day('20271231'))[0], [was, f] = fields(o);
      const out = C.changeEvent(text, o, was, f, which, opt).text;
      eq(starts(out, '20260101', '20271231'), starts(text, '20260101', '20271231'));
      if (which === 'all') eq(changed(text, out), [[], []]);
    }
  }
});

test('moving an event keeps its zone, and the zone of its end', () => {
  const t = ev('DTSTART;TZID=Asia/Tokyo:20261224T100000', 'DTEND;TZID=Europe/London:20261224T140000', 'SUMMARY:Flight');
  const out = change(t, '20261224', (w) => ({ start: w.start + 36e5, end: w.end + 36e5 }), 'all').text;
  assert.match(out, /DTSTART;TZID=Asia\/Tokyo:20261224T110000/); assert.match(out, /DTEND;TZID=Europe\/London:20261224T150000/);
  assert.equal(out.match(/BEGIN:VTIMEZONE/g).length, 2);
  assert.match(change(ev('DTSTART:20261224T100000Z', 'DURATION:PT1H'), '20261224', (w) => ({ end: w.end + 18e5 }), 'all').text, /DTSTART:20261224T100000Z\r\nDTEND:20261224T113000Z/);
});

test('from a time to a whole day and back', () => {
  const t = ev('DTSTART;TZID=Asia/Dubai:20261224T100000', 'DTEND;TZID=Asia/Dubai:20261224T110000');
  const d = change(t, '20261224', () => ({ allDay: true, day: day('20261225'), lastDay: day('20261226') }), 'all').text;
  assert.match(d, /DTSTART;VALUE=DATE:20261225\r\nDTEND;VALUE=DATE:20261227\r\n/);
  const back = change(d, '20261225', () => ({ allDay: false, start: here, end: here + 36e5 }), 'all').text;
  eq(starts(back, '20261201', '20270101'), [iso(here)]);
});

test('reminders: those of another kind stay', () => {
  const t = ev('DTSTART:20261224T100000Z', 'SUMMARY:A', 'BEGIN:VALARM', 'ACTION:DISPLAY', 'TRIGGER:-PT15M', 'X-WR-ALARMUID:1', 'END:VALARM', 'BEGIN:VALARM', 'ACTION:EMAIL', 'TRIGGER;VALUE=DATE-TIME:20261223T100000Z', 'END:VALARM');
  const [was] = fields(at(t, '20261224'));
  eq(was.alarms, [15, null]);
  const out = change(t, '20261224', () => ({ alarms: [15, null, 1440, 90, -5] }), 'all').text;
  eq(fields(at(out, '20261224'))[0].alarms, [15, null, 1440, 90, -5]);
  assert.match(out, /X-WR-ALARMUID:1/); assert.match(out, /TRIGGER:-P1D\r\n/); assert.match(out, /TRIGGER:-PT90M/); assert.match(out, /TRIGGER:PT5M/);
  const none = change(t, '20261224', () => ({ alarms: [null] }), 'all').text;
  assert.ok(!none.includes('X-WR-ALARMUID') && none.includes('ACTION:EMAIL'));
});

// ---------------------------------------------------------------- changing one that repeats

const WEEKLY = cal('BEGIN:VEVENT', 'UID:u1', 'DTSTART;TZID=Europe/London:20261203T090000', 'DTEND;TZID=Europe/London:20261203T100000', 'RRULE:FREQ=WEEKLY;BYDAY=TH;COUNT=8', 'EXDATE;TZID=Europe/London:20261217T090000', 'SUMMARY:Class', 'X-KEEP:me', 'END:VEVENT',
  'BEGIN:VEVENT', 'UID:u1', 'RECURRENCE-ID;TZID=Europe/London:20261231T090000', 'DTSTART;TZID=Europe/London:20261231T120000', 'DTEND;TZID=Europe/London:20261231T130000', 'SUMMARY:Class', 'LOCATION:Hall 2', 'END:VEVENT');
const ALL = ['2026-12-03T09:00', '2026-12-10T09:00', '2026-12-24T09:00', '2026-12-31T12:00', '2027-01-07T09:00', '2027-01-14T09:00', '2027-01-21T09:00'];
const span = ['20261101', '20270601'];

test('only this one', () => {
  eq(starts(WEEKLY, ...span), ALL);
  const out = change(WEEKLY, '20261224', (w) => ({ start: w.start + 72e5, end: w.end + 72e5, title: 'Late class' }), 'one').text;
  eq(starts(out, ...span), ALL.map((s) => (s === '2026-12-24T09:00' ? '2026-12-24T11:00' : s)));
  assert.match(out, /RECURRENCE-ID;TZID=Europe\/London:20261224T090000/);
  assert.equal(out.match(/RRULE:FREQ=WEEKLY/g).length, 1);
  assert.equal(out.match(/X-KEEP:me/g).length, 2);
  // Changed again, it's the same one, not a second.
  const again = change(out, '20261224', () => ({ place: 'Hall 3' }), 'one').text;
  assert.equal(again.match(/BEGIN:VEVENT/g).length, 3);
  assert.equal(at(again, '20261224').place, 'Hall 3');
});

test('all of them, also with a new day', () => {
  const later = change(WEEKLY, '20261224', (w) => ({ start: w.start + 36e5, end: w.end + 36e5 }), 'all').text;
  eq(starts(later, ...span), ALL.map((s) => s.replace('T09', 'T10')));
  assert.match(later, /EXDATE;TZID=Europe\/London:20261217T100000/);
  const friday = change(WEEKLY, '20261224', (w) => ({ start: w.start + 864e5, end: w.end + 864e5 }), 'all').text;
  assert.match(friday, /RRULE:FREQ=WEEKLY;BYDAY=FR;COUNT=8/);
  eq(starts(friday, ...span), ['2026-12-04T09:00', '2026-12-11T09:00', '2026-12-25T09:00', '2026-12-31T12:00', '2027-01-08T09:00', '2027-01-15T09:00', '2027-01-22T09:00']);
  const words = change(WEEKLY, '20261224', () => ({ title: 'Lesson', place: 'Hall 1' }), 'all').text;
  eq(occ(words, ...span).map((o) => o.title), Array(7).fill('Lesson'));
  assert.equal(at(words, '20261231').place, 'Hall 2');
  // Without a repeat, one is left.
  eq(starts(change(WEEKLY, '20261224', () => ({ rule: '' }), 'all').text, ...span), ['2026-12-03T09:00']);
});

test('this one and later ones', () => {
  const { text, more } = change(WEEKLY, '20261224', (w) => ({ start: w.start + 36e5, end: w.end + 36e5, title: 'New' }), 'later');
  eq(starts(text, ...span), ALL.slice(0, 2));
  eq(starts(more, ...span), ['2026-12-24T10:00', '2026-12-31T12:00', '2027-01-07T10:00', '2027-01-14T10:00', '2027-01-21T10:00']);
  assert.match(text, /UNTIL=20261224T085959Z/); assert.ok(!text.includes('COUNT'));
  assert.match(more, /COUNT=5/); assert.ok(!more.includes('UID:u1'));
  assert.equal(more.match(/UID:new-uid/g).length, 2);
  assert.match(more, /X-KEEP:me/);
  // From the first on, it's all of them.
  assert.equal(change(WEEKLY, '20261203', () => ({ title: 'New' }), 'later').more, undefined);
  const days = change(ev('DTSTART;VALUE=DATE:20261201', 'DTEND;VALUE=DATE:20261202', 'RRULE:FREQ=DAILY'), '20261210', () => ({ title: 'x' }), 'later');
  assert.match(days.text, /UNTIL=20261209\r\n/); assert.match(days.more, /DTSTART;VALUE=DATE:20261210/);
});

test('deleting one, later ones or all', () => {
  const del = (d, which) => C.removeEvent(WEEKLY, at(WEEKLY, d), which, opt);
  eq(starts(del('20261224', 'one').text, ...span), ALL.filter((s) => !s.startsWith('2026-12-24')));
  eq(starts(del('20261231', 'one').text, ...span), ALL.filter((s) => !s.startsWith('2026-12-31')));
  eq(starts(del('20261224', 'later').text, ...span), ALL.slice(0, 2));
  eq(del('20261203', 'later'), { gone: true }); eq(del('20261224', 'all'), { gone: true });
  const one = ev('DTSTART:20261224T100000Z', 'RRULE:FREQ=DAILY;COUNT=1');
  eq(C.removeEvent(one, at(one, '20261224'), 'one', opt), { gone: true });
  const days = ev('DTSTART;VALUE=DATE:20261201', 'RRULE:FREQ=DAILY;COUNT=3');
  assert.match(C.removeEvent(days, at(days, '20261202'), 'one', opt).text, /EXDATE;VALUE=DATE:20261202/);
});

test('a series that crosses a clock change stays at its hour when moved', () => {
  const t = ev('DTSTART;TZID=Europe/London:20260320T090000', 'DTEND;TZID=Europe/London:20260320T100000', 'RRULE:FREQ=WEEKLY');
  // Opened on a summer date and moved an hour: the winter ones move an hour too.
  const out = change(t, '20260403', (w) => ({ start: w.start + 36e5, end: w.end + 36e5 }), 'all').text;
  eq(starts(out, '20260320', '20260404'), ['2026-03-20T10:00', '2026-03-27T10:00', '2026-04-03T09:00']);
});

test('one in UTC that gets a repeat takes the zone here', () => {
  const t = ev('DTSTART:20261224T100000Z', 'DTEND:20261224T110000Z');
  const out = change(t, '20261224', () => ({ rule: 'FREQ=WEEKLY' }), 'all').text;
  const tz = Intl.DateTimeFormat().resolvedOptions().timeZone;
  if (tz !== 'UTC') assert.match(out, new RegExp(`DTSTART;TZID=${tz}:`));
  assert.equal(starts(out, '20261224', '20261224')[0], '2026-12-24T10:00');
});

test('a rule follows its first day', () => {
  const s = (r, a, b) => C.shiftRule(r, day(a), day(b));
  eq(s('FREQ=WEEKLY;BYDAY=MO,TH', '20261224', '20261225'), 'FREQ=WEEKLY;BYDAY=MO,FR');
  eq(s('FREQ=MONTHLY;BYDAY=2TU', '20261208', '20261216'), 'FREQ=MONTHLY;BYDAY=3WE');
  eq(s('FREQ=MONTHLY;BYDAY=-1FR', '20261225', '20261231'), 'FREQ=MONTHLY;BYDAY=-1TH');
  eq(s('FREQ=MONTHLY;BYMONTHDAY=15', '20261215', '20261216'), 'FREQ=MONTHLY;BYMONTHDAY=16');
  eq(s('FREQ=YEARLY;BYMONTH=12;BYMONTHDAY=31', '20261231', '20270101'), 'FREQ=YEARLY;BYMONTH=1;BYMONTHDAY=1');
});

test('the end of a series moves along with it', () => {
  const t = ev('DTSTART;TZID=Europe/London:20261203T090000', 'DTEND;TZID=Europe/London:20261203T100000', 'RRULE:FREQ=WEEKLY;UNTIL=20261217T090000Z');
  eq(starts(change(t, '20261210', (w) => ({ start: w.start + 36e5, end: w.end + 36e5 }), 'all').text, ...span), ['2026-12-03T10:00', '2026-12-10T10:00', '2026-12-17T10:00']);
  eq(starts(change(t, '20261210', (w) => ({ start: w.start - 864e5, end: w.end - 864e5 }), 'all').text, ...span), ['2026-12-02T09:00', '2026-12-09T09:00', '2026-12-16T09:00']);
  const d = change(t, '20261210', () => ({ allDay: true, day: day('20261210'), lastDay: day('20261210') }), 'all').text;
  assert.match(d, /RRULE:FREQ=WEEKLY;UNTIL=20261217\r\n/);
  eq(occ(d, ...span).length, 3);
});

test('the form and its rules', () => {
  const d = day('20261224'), z = C.localZone(); // the fourth and not the last Thursday
  for (const r of ['FREQ=DAILY', 'FREQ=DAILY;INTERVAL=3;COUNT=5', 'FREQ=WEEKLY;BYDAY=TH', 'FREQ=WEEKLY;INTERVAL=2;BYDAY=MO,TH;UNTIL=20270301', 'FREQ=MONTHLY;BYMONTHDAY=24', 'FREQ=MONTHLY;BYDAY=4TH', 'FREQ=YEARLY']) assert.equal(C.ruleFrom(C.ruleForm(r, d), d, true, z), r);
  assert.equal(C.ruleFrom(C.ruleForm('FREQ=MONTHLY;BYDAY=TH;BYSETPOS=4', d), d, true, z), 'FREQ=MONTHLY;BYDAY=4TH');
  assert.equal(C.ruleFrom({ ...C.ruleForm('', day('20261231')), freq: 'MONTHLY', on: 'last' }, day('20261231'), true, z), 'FREQ=MONTHLY;BYDAY=-1TH');
  for (const r of ['FREQ=MONTHLY;BYDAY=2TU', 'FREQ=HOURLY', 'FREQ=YEARLY;BYDAY=20MO', 'FREQ=WEEKLY;BYMONTH=3', 'FREQ=MONTHLY;BYMONTHDAY=1,15', 'nonsense']) assert.equal(C.ruleForm(r, d).freq, 'KEEP', r);
  // Until a day here means the whole of that day.
  const u = C.ruleFrom({ ...C.ruleForm('', d), freq: 'DAILY', end: 'until', until: d + 2 }, d, false, z);
  assert.equal(occ(C.newEvent({ ...F, day: d, lastDay: d, start: new Date(2026, 11, 24, 23, 0).getTime(), end: new Date(2026, 11, 24, 23, 30).getTime(), rule: u }, opt), '20261201', '20270201').length, 3);
  assert.equal(C.ruleForm(u, d).until, d + 2);
  assert.match(C.ruleText('FREQ=WEEKLY;INTERVAL=2;BYDAY=MO,TH;COUNT=4', d), /^Every 2 weeks on .+ and .+, 4 times$/);
});

// ---------------------------------------------------------------- tasks

test('tasks', () => {
  const t = C.newTask({ title: 'Buy milk', notes: 'Two', dueDay: day('20261226'), timed: false, priority: 1 }, opt);
  const x = C.task(C.openFile(t));
  eq([x.title, x.notes, x.dueDay, x.timed, x.priority, x.done], ['Buy milk', 'Two', day('20261226'), false, 1, false]);
  const done = C.tickTask(t, true, opt).text, y = C.task(C.openFile(done));
  eq([y.done, y.doneAt], [true, NOW]);
  eq(changed(t, C.tickTask(done, false, opt).text), [[], []]);
  const timed = C.changeTask(t, x, { ...x, timed: true, due: here, dueDay: day('20261228') }, opt), z = C.task(C.openFile(timed));
  eq([z.due, z.timed, z.dueDay], [here, true, day('20261228')]);
  assert.ok(!C.changeTask(timed, z, { ...z, dueDay: null, due: null, timed: false }, opt).includes('DUE'));
});

test('a task that repeats goes on to its next date', () => {
  const t = cal('BEGIN:VTODO', 'UID:t', 'DTSTART;VALUE=DATE:20261220', 'DUE;VALUE=DATE:20261221', 'RRULE:FREQ=WEEKLY;COUNT=2', 'SUMMARY:Bins', 'X-APPLE-SORT-ORDER:5', 'END:VTODO');
  const a = C.tickTask(t, true, opt), x = C.task(C.openFile(a.text));
  eq([x.done, x.dueDay, x.rule], [false, day('20261228'), 'FREQ=WEEKLY;COUNT=1']);
  assert.match(a.text, /DTSTART;VALUE=DATE:20261227/); assert.match(a.text, /X-APPLE-SORT-ORDER:5/);
  const b = C.tickTask(a.text, true, opt);
  eq([b.next, C.task(C.openFile(b.text)).done], [null, true]);
  // Its start may not be later than its due date.
  const y = C.task(C.openFile(t)), c = C.changeTask(t, y, { ...y, dueDay: day('20261215') }, opt);
  assert.match(c, /DTSTART;VALUE=DATE:20261215/);
});

// ---------------------------------------------------------------- contacts

const CARDS = () => Object.entries(SAMPLES).filter(([, t]) => t.includes('BEGIN:VCARD'));
const form = (c) => Object.fromEntries(Object.entries(c).filter(([k]) => k !== 'card').map(([k, v]) => [k, Array.isArray(v) ? v.map((x) => (typeof x === 'string' ? x : { ...x })) : v]));

test('contacts as every app writes them', () => {
  const c = Object.fromEntries(CARDS().map(([n, t]) => [n, C.contact(t)]));
  eq([c.iphone.name, c.iphone.company, c.iphone.birthday], ['Dr. Ann Mary Lee', 'Acme, Inc.', { y: 0, m: 4, d: 12 }]);
  eq(c.iphone.phones.map((p) => [p.value, p.kind]), [['+971 50 000 0001', 'mobile'], ['+971 4 000 0002', 'School']]);
  eq(c.iphone.emails.map((p) => [p.value, p.kind, p.pref]), [['ann@example.com', 'home', true]]);
  eq(c.iphone.addresses[0].value.street, '1 Sheikh St\nFloor 2');
  eq([c.iphone.addresses[0].value.city, c.iphone.urls[0].value], ['Abu Dhabi', 'https://example.com/a']);
  eq([c.davx5.name, c.davx5.groups, c.davx5.phones[0].kind], ['سارة أحمد', ['Family', 'Work, old'], 'mobile']);
  eq([c.nextcloudcard.name, c.nextcloudcard.phones[0].value, c.nextcloudcard.birthday, c.nextcloudcard.version], ['Bob Roe', '+44 20 7946 0000', { y: 1990, m: 3, d: 5 }, '4.0']);
  eq([c.outlook21.name, c.outlook21.phones.map((p) => p.kind)], ['Carl Fox', ['mobile', 'work']]);
  eq([c.group.isGroup, c.group.members], [true, ['ann-1', 'bob-1']]);
});

test('saving a contact without a change changes nothing', () => {
  for (const [name, text] of CARDS()) { const c = C.contact(text); eq(changed(text, C.changeContact(c, form(c), opt)), [[], []], name); }
});

test('changing a contact touches what was changed only', () => {
  const c = C.contact(SAMPLES.iphone), f = form(c);
  f.phones[0].value = '+971 50 999 9999'; f.phones[1].kind = 'work'; f.phones.push({ value: '123', kind: 'home' }); f.notes = 'Line 1\nLine 2';
  const out = C.changeContact(c, f, opt), [gone, added] = changed(SAMPLES.iphone, out);
  eq(gone, ['TEL;type=CELL;type=VOICE;type=pref:+971 50 000 0001', 'item1.TEL:+971 4 000 0002', 'item1.X-ABLabel:School']);
  eq(added.sort(), ['NOTE:Line 1\\nLine 2', 'TEL;TYPE=HOME:123', 'TEL;TYPE=CELL;TYPE=VOICE;TYPE=pref:+971 50 999 9999', 'item1.TEL;TYPE=WORK:+971 4 000 0002'].sort());
  const d = C.contact(out);
  eq(d.phones.map((p) => [p.value, p.kind]), [['+971 50 999 9999', 'mobile'], ['+971 4 000 0002', 'work'], ['123', 'home']]);
});

test('names, company, birthday, groups, address and picture', () => {
  for (const [name, text] of CARDS().filter(([n]) => n !== 'group')) {
    const c = C.contact(text), f = form(c);
    Object.assign(f, { first: 'Zoë', last: 'O;Neil', company: 'Néw, Co', birthday: { y: 0, m: 2, d: 29 }, groups: ['A,b', 'C'], photo: 'QUJD' });
    f.addresses = [...f.addresses, { value: { pobox: '', extra: '', street: 'Main; 1', city: 'X', region: '', zip: '9', country: 'UAE' }, kind: 'home' }];
    const out = C.changeContact(c, f, opt), d = C.contact(out);
    eq([d.first, d.last, d.company, d.birthday, d.groups], ['Zoë', 'O;Neil', 'Néw, Co', { y: 0, m: 2, d: 29 }, ['A,b', 'C']], name);
    eq(d.addresses.at(-1).value, f.addresses.at(-1).value, name);
    assert.equal(d.version, c.version, name);
    assert.equal(out.match(/^PHOTO/gm).length, 1, name);
    const no = C.contact(C.changeContact(d, { ...form(d), birthday: null, groups: [], photo: '' }, opt));
    eq([no.birthday, no.groups], [null, []], name);
  }
  const ann = C.contact(SAMPLES.iphone);
  assert.match(C.changeContact(ann, { ...form(ann), company: 'Other' }, opt), /ORG:Other;Research\r\n/);
});

test('a new contact', () => {
  const t = C.newContact({ first: 'Ann', last: 'Lee', phones: [{ value: '+971 50 1', kind: 'mobile' }], birthday: { y: 1990, m: 3, d: 5 } }, opt);
  eq(linesOf(t), ['BEGIN:VCARD', 'VERSION:3.0', 'PRODID:-//RaidPilot//Contacts//EN', 'UID:new-uid', 'N:Lee;Ann;;;', 'FN:Ann Lee', 'BDAY:1990-03-05', 'TEL;TYPE=CELL:+971 50 1', 'REV:2026-12-25T08:00:00Z', 'END:VCARD']);
  assert.match(C.newContact({ emails: [{ value: 'a@example.com', kind: '' }] }, opt), /FN:a@example.com/);
  assert.match(C.newContact({ company: 'Acme' }, opt), /FN:Acme/);
});

test('only links that can’t run anything', () => {
  for (const [l, ok] of [['https://example.com', true], ['mailto:a@example.com', true], ['tel:+1', true], ['javascript:alert(1)', false], [' JavaScript:alert(1)', false], ['data:text/html,x', false], ['java\nscript:x', false]]) assert.equal(C.linkOk(l), ok, l);
});
