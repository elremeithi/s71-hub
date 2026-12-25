'use strict';
// The Contacts tab of Calendar & contacts (calendar.js, which has the helpers starting with cv).
const CV_COLL = new Intl.Collator(undefined, { sensitivity: 'base', numeric: true });
const cvPlainWord = (s) => s.normalize('NFKD').replace(/\p{M}/gu, '').toLowerCase();
const cvInitials = (c) => { const w = (c.name.match(/[\p{L}\p{N}]+/gu) || ['?']); return ([...w[0]][0] + (w.length > 1 ? [...w[w.length - 1]][0] : '')).toUpperCase(); };
const CV_FACE = ['#3b6ea5', '#7a5195', '#a05195', '#2f8f83', '#8a6d3b', '#b0573a', '#4f7d3a', '#5a6acf'];
function cvFace(x, big = '') {
  const n = [...x.c.name].reduce((a, ch) => (a * 31 + ch.codePointAt(0)) >>> 0, 7);
  return `<span class="cv-face ${big}" style="background:${CV_FACE[n % CV_FACE.length]}" aria-hidden="true">${x.e.photo ? `<img src="${cvPath(x.it.id, x.e.name)}/photo?v=${encodeURIComponent(x.e.etag)}" alt="" loading="lazy" decoding="async">` : esc(cvInitials(x.c))}</span>`;
}
const CV_KIND = { mobile: 'Mobile', home: 'Home', work: 'Work', main: 'Main', fax: 'Fax', pager: 'Pager', other: 'Other', '': 'No label' };
const cvKind = (k) => CV_KIND[k] ?? k;
const cvBday = (b) => { const l = Date.UTC(b.y || 2024, b.m - 1, b.d) / CV_DAY; if (!b.y) return cvDate(l, { day: 'numeric', month: 'long' }); const n = new Date(), age = n.getFullYear() - b.y - (n.getMonth() + 1 < b.m || (n.getMonth() + 1 === b.m && n.getDate() < b.d) ? 1 : 0); return `${cvDate(l, { day: 'numeric', month: 'long', year: 'numeric' })}${age >= 0 && age < 130 ? ` (${age} years old)` : ''}`; };
const cvAddress = (a) => [a.pobox, a.extra, a.street, [a.zip, a.city].filter(Boolean).join(' '), a.region, a.country].filter(Boolean).join('\n');

function cvContacts(body, pg) {
  const C = Cv.core;
  let people = [], groups = [], drawn = '', find = '', only = '', picked = Cv.person || '', listKey = '';
  const key = (x) => x.it.id + '/' + x.e.name;
  body.innerHTML = `<div class="cv-bar"><input class="inp cv-find" id="cvFind" type="search" dir="auto" placeholder="Search" aria-label="Search contacts"><span id="cvOnly"></span><button class="btn primary" data-new>New contact</button></div>
    <div class="cv-people"><div class="cv-names" aria-label="Contacts"></div><div class="cv-one" aria-live="polite"></div></div>
    <p class="small cv-foot"><span id="cvNum" class="dim"></span> <a href="#/settings/calendars">Address books and devices</a></p>`;
  const names = $('.cv-names', body), one = $('.cv-one', body), wrap = $('.cv-people', body);

  function gather() {
    const k = Cv.items.filter((x) => x.kind === 'contacts').map((x) => x.id + x.name + (Cv.contacts.get(x.id)?.tag || '')).join('|');
    if (k === listKey) return;
    listKey = k; people = []; groups = [];
    const byUid = new Map();
    for (const it of Cv.items) for (const e of (it.kind === 'contacts' && Cv.contacts.get(it.id)?.entries) || []) {
      try { e.c ??= C.contact(e.data); } catch (er) { console.warn(e.name, er); }
      if (!e.c) continue;
      if (e.c.isGroup) continue;
      const x = { e, it, c: e.c, sort: e.c.name };
      x.words = cvPlainWord([e.c.name, e.c.first, e.c.last, e.c.nick, e.c.company, e.c.department, e.c.title, e.c.notes, ...e.c.groups, ...e.c.emails.map((m) => m.value), ...e.c.addresses.map((a) => Object.values(a.value).join(' '))].join('\n'));
      x.digits = e.c.phones.map((p) => p.value.replace(/\D/g, '')).join(' ');
      people.push(x); byUid.set(it.id + e.c.uid, x);
    }
    people.sort((a, b) => CV_COLL.compare(a.sort, b.sort));
    // A group is a word in the contact itself, or (iPhone) a card with whom it holds.
    const by = new Map();
    for (const x of people) for (const g of x.c.groups) by.set(g, (by.get(g) || new Set()).add(key(x)));
    for (const it of Cv.items) for (const e of (it.kind === 'contacts' && Cv.contacts.get(it.id)?.entries) || []) if (e.c?.isGroup) for (const u of e.c.members) { const x = byUid.get(it.id + u); if (x) by.set(e.c.name, (by.get(e.c.name) || new Set()).add(key(x))); }
    groups = [...by].sort((a, b) => CV_COLL.compare(a[0], b[0]));
    const books = Cv.items.filter((x) => x.kind === 'contacts');
    const opts = [['', 'Everyone'], ...(books.length > 1 ? books.map((b) => ['b' + b.id, b.name]) : []), ...groups.map(([g, s]) => ['g' + g, `${g} (${s.size})`])];
    if (!opts.some(([v]) => v === only)) only = '';
    $('#cvOnly', body).innerHTML = opts.length > 1 ? cvSelect('cvWho', opts, only, 'aria-label="Which contacts"') : '';
    if ($('#cvWho', body)) $('#cvWho', body).onchange = (e) => { only = e.target.value; list(); };
  }
  function list() {
    const w = cvPlainWord(find).split(/\s+/).filter(Boolean), dg = find.replace(/\D/g, '').replace(/^0+/, ''), set = only[0] === 'g' ? groups.find(([g]) => g === only.slice(1))?.[1] : null;
    const l = people.filter((x) => (!only || (set ? set.has(key(x)) : 'b' + x.it.id === only)) && (!w.length || w.every((y) => x.words.includes(y)) || (dg.length > 2 && /^[\d\s()+./-]+$/.test(find) && x.digits.includes(dg))));
    let last = '';
    const h = l.map((x) => {
      const ch = [...cvPlainWord(x.sort)][0]?.toUpperCase() || '', hd = /\p{L}/u.test(ch) ? ch : '#', head = hd !== last && !find ? `<div class="cv-letter" aria-hidden="true">${esc(hd)}</div>` : '';
      last = hd;
      return `${head}<button class="cv-person ${key(x) === picked ? 'on' : ''}" data-k="${esc(key(x))}" ${key(x) === picked ? 'aria-current="true"' : ''}>${cvFace(x)}<span><b dir="auto">${esc(x.c.name)}</b>${x.c.company && x.c.company !== x.c.name ? `<span class="small dim" dir="auto">${esc(x.c.company)}</span>` : ''}</span></button>`;
    }).join('') || `<p class="empty">${people.length ? 'Nobody found.' : 'There are no contacts yet.'}</p>`;
    $('#cvNum', body).textContent = `${l.length.toLocaleString()} ${l.length === 1 ? 'contact' : 'contacts'} ·`;
    if (h !== drawn) { const f = names.contains(document.activeElement) ? document.activeElement.dataset.k : null, top = names.scrollTop; names.innerHTML = drawn = h; names.scrollTop = top; if (f) $$('.cv-person', names).find((b) => b.dataset.k === f)?.focus({ preventScroll: true }); }
  }
  function show() {
    const x = people.find((y) => key(y) === picked);
    Cv.person = x ? picked : '';
    wrap.classList.toggle('open', !!x);
    if (!x) { one.innerHTML = `<p class="empty">${people.length ? 'Pick a contact to see it here.' : ''}</p>`; one.dataset.e = ''; return; }
    if (one.dataset.e === key(x) + x.e.etag) return;
    one.dataset.e = key(x) + x.e.etag;
    const c = x.c, row = (label, html) => (html ? `<div class="cv-fact"><span class="dim small" dir="auto">${esc(label)}</span><div>${html}</div></div>` : '');
    const site = (u) => (C.linkOk(u) ? cvLink(u) : /^[\w-]+(\.[\w-]+)+(\/\S*)?$/.test(u) ? cvLink('https://' + u, u) : esc(u));
    one.innerHTML = `<button class="btn sm cv-back" data-back>‹ All contacts</button>
      <div class="cv-who">${cvFace(x, 'big')}<div><h2 dir="auto">${esc(c.name)}</h2>${[c.title, c.department, c.company !== c.name && c.company].filter(Boolean).length ? `<p class="muted" dir="auto">${esc([c.title, c.department, c.company !== c.name && c.company].filter(Boolean).join(' · '))}</p>` : ''}</div></div>
      ${c.phones.map((p) => row(cvKind(p.kind || 'Phone'), `<a href="tel:${esc(p.value.replace(/[^\d+*#,;]/g, ''))}"><bdi>${esc(p.value)}</bdi></a>`)).join('')}
      ${c.emails.map((p) => row(p.kind ? cvKind(p.kind) : 'Email', `<a href="mailto:${esc(encodeURIComponent(p.value).replace(/%40/g, '@'))}"><bdi>${esc(p.value)}</bdi></a>`)).join('')}
      ${c.addresses.map((a) => row(a.kind ? cvKind(a.kind) : 'Address', `<span class="cv-pre" dir="auto">${esc(cvAddress(a.value))}</span>`)).join('')}
      ${row('Birthday', c.birthday ? esc(cvBday(c.birthday)) : esc(c.birthdayText))}${row('Nickname', esc(c.nick))}
      ${c.urls.map((u) => row(u.kind && u.kind !== 'HomePage' ? cvKind(u.kind) : 'Website', site(u.value))).join('')}
      ${row('Groups', c.groups.map((g) => `<span class="pill" dir="auto">${esc(g)}</span>`).join(' '))}${row('Notes', c.notes && `<span class="cv-pre" dir="auto">${cvText(c.notes)}</span>`)}${row('Address book', `<span dir="auto">${esc(x.it.name)}</span>`)}
      <div class="row" style="margin-top:18px"><button class="btn primary" data-edit>Edit</button><button class="btn danger" data-del>Delete</button></div>`;
    $('[data-back]', one).onclick = () => { const k = picked; picked = ''; show(); list(); $$('.cv-person', names).find((b) => b.dataset.k === k)?.focus(); };
    $('[data-edit]', one).onclick = async (e) => { e.target.disabled = true; try { edit(x, await api('GET', cvPath(x.it.id, x.e.name))); } catch (er) { toast(er.message, 'bad'); Cv.refresh(); } e.target.disabled = false; };
    $('[data-del]', one).onclick = async () => {
      if (!await confirmBox(`Delete ${esc(c.name)}?`, 'It goes from your phone and other devices too.', 'Delete', true)) return;
      try { const full = await api('GET', cvPath(x.it.id, x.e.name)); await cvDel(x.it.id, x.e.name, full.etag); picked = ''; cvUndo(`“${c.name}” is deleted`, () => cvPut(x.it.id, x.e.name, full.data)); } catch (er) { toast(er.message, 'bad'); }
      Cv.refresh();
    };
  }
  names.onclick = (e) => { const b = e.target.closest('[data-k]'); if (!b) return; picked = b.dataset.k; $$('.cv-person', names).forEach((y) => { y.classList.toggle('on', y === b); if (y === b) y.setAttribute('aria-current', 'true'); else y.removeAttribute('aria-current'); }); drawn = ''; show(); if (cvNarrow()) $('[data-back]', one).focus(); };
  let timer;
  $('#cvFind', body).oninput = (e) => { clearTimeout(timer); timer = setTimeout(() => { find = e.target.value.trim(); list(); names.scrollTop = 0; }, 120); };
  $('[data-new]', body).onclick = () => { if (cvWritable('contacts').length) edit(null); else toast('Make an address book first, under Calendars and devices', 'bad'); };

  // edit opens the form for a contact and its whole file, or for a new one.
  function edit(x, full) {
    const c = full ? C.contact(full.data) : { last: '', first: '', middle: '', prefix: '', suffix: '', company: '', title: '', phones: [], emails: [], urls: [], addresses: [], birthday: null, notes: '', groups: [] };
    let photo;
    const inp = (id, label, v, more = '') => `<label class="f"><span>${label}</span><input class="inp" id="${id}" dir="auto" maxlength="1000" value="${esc(v)}" ${more}></label>`;
    const kinds = (list, k, more) => cvSelect('', [...new Set([...list, k])].map((y) => [y, cvKind(y)]), k, more);
    const LISTS = { phones: ['Phone', ['mobile', 'home', 'work', 'main', 'fax', 'other', ''], 'mobile', 'type="tel"'], emails: ['Email', ['home', 'work', 'other', ''], 'home', 'type="text" inputmode="email"'], urls: ['Website', ['home', 'work', 'other', ''], '', 'type="text" inputmode="url"'] };
    const way = (k, v, i = '') => `<div class="cv-way" data-w="${k}" data-n="${i}"><input class="inp" ${LISTS[k][3]} dir="auto" aria-label="${LISTS[k][0]}" value="${esc(v.value)}">${kinds(LISTS[k][1], v.kind, `aria-label="Kind of ${LISTS[k][0].toLowerCase()}"`)}<button class="btn icon" type="button" data-rm aria-label="Remove">✕</button></div>`;
    const A = [['street', 'Street'], ['city', 'Town'], ['region', 'Region'], ['zip', 'Postcode'], ['country', 'Country']];
    const addr = (v, i = '') => `<div class="cv-way cv-adr" data-w="addresses" data-n="${i}">${A.map(([k, n]) => (k === 'street' ? `<textarea class="inp" rows="2" data-a="${k}" dir="auto" placeholder="${n}" aria-label="${n}">${esc(v.value[k])}</textarea>` : `<input class="inp" data-a="${k}" dir="auto" placeholder="${n}" aria-label="${n}" value="${esc(v.value[k])}">`)).join('')}${kinds(['home', 'work', 'other', ''], v.kind, 'aria-label="Kind of address"')}<button class="btn icon" type="button" data-rm aria-label="Remove">✕</button></div>`;
    const months = Array.from({ length: 12 }, (_, i) => [i + 1, cvDate(Date.UTC(2026, i, 1) / CV_DAY, { month: 'long' })]);
    const block = (k, add) => `<div class="f"><span class="cv-lab">${{ phones: 'Phones', emails: 'Emails', addresses: 'Addresses', urls: 'Websites' }[k]}</span><div data-l="${k}">${c[k].map((v, i) => (k === 'addresses' ? addr(v, i) : way(k, v, i))).join('')}</div><button class="btn sm" type="button" data-more="${k}">${add}</button></div>`;
    const d = cvForm(x ? 'Change the contact' : 'New contact', `
      <div class="cv-photo"><span class="cv-face big" id="cvFace">${x?.e.photo ? `<img src="${cvPath(x.it.id, x.e.name)}/photo?v=${encodeURIComponent(full.etag)}" alt="">` : icon('users', 34)}</span><label class="btn sm">Choose a picture<input type="file" accept="image/*" id="cvFile"></label><button class="btn sm ${x?.e.photo ? '' : 'hidden'}" type="button" id="cvNoPic">Remove it</button></div>
      <div class="cv-two">${inp('cvFirst', 'First name', c.first)}${inp('cvLast', 'Last name', c.last)}</div>
      <details ${c.middle || c.prefix || c.suffix ? 'open' : ''}><summary>More names</summary><div class="cv-two">${inp('cvMiddle', 'Middle name', c.middle)}${inp('cvPrefix', 'Before the name', c.prefix, 'placeholder="Dr."')}${inp('cvSuffix', 'After the name', c.suffix)}</div></details>
      <div class="cv-two">${inp('cvCompany', 'Company', c.company)}${inp('cvJob', 'Job title', c.title)}</div>
      ${block('phones', 'Add a phone')}${block('emails', 'Add an email')}${block('addresses', 'Add an address')}
      <div class="f"><span class="cv-lab">Birthday</span><div class="cv-bd"><input class="inp" type="number" min="1" max="31" id="cvBd" placeholder="Day" aria-label="Day" value="${c.birthday?.d || ''}">${cvSelect('cvBm', [['', 'Month'], ...months], c.birthday?.m || '', 'aria-label="Month"')}<input class="inp" type="number" min="1605" max="2200" id="cvBy" placeholder="Year, if known" aria-label="Year, if known" value="${c.birthday?.y || ''}"></div></div>
      ${block('urls', 'Add a website')}
      ${inp('cvGroups', 'Groups, with commas between them', c.groups.map((g) => g.replace(/,/g, '\u201a')).join(', '), 'placeholder="Family, Work"')}
      ${cvPick('cvBook', 'contacts', x ? x.it.id : (only[0] === 'b' && only.slice(1)) || cvDefault('contacts'), 'Address book')}
      <label class="f"><span>Notes</span><textarea class="inp" id="cvNotes" dir="auto" rows="4">${esc(c.notes)}</textarea></label>`, save);
    // A comma inside a group's name is shown as one that looks alike, so it doesn't split the name.
    const q = (id) => $('#' + id, d.el), groupsWas = q('cvGroups').value;
    d.el.addEventListener('click', (e) => {
      const rm = e.target.closest('[data-rm]'), more = e.target.closest('[data-more]');
      if (rm) rm.parentNode.remove();
      if (!more) return;
      const k = more.dataset.more, l = $(`[data-l="${k}"]`, d.el);
      l.insertAdjacentHTML('beforeend', k === 'addresses' ? addr({ value: { street: '', city: '', region: '', zip: '', country: '' }, kind: 'home' }) : way(k, { value: '', kind: LISTS[k][2] }));
      $('input,textarea', l.lastElementChild).focus();
    });
    q('cvFile').onchange = async (e) => {
      const file = e.target.files[0];
      if (!file) return;
      try {
        // Shrunk here, so a phone isn't sent a picture of many megabytes with every contact.
        const pic = await createImageBitmap(file), k = Math.min(1, 512 / Math.max(pic.width, pic.height)), cv = document.createElement('canvas');
        cv.width = Math.max(1, Math.round(pic.width * k)); cv.height = Math.max(1, Math.round(pic.height * k));
        const g = cv.getContext('2d'); g.fillStyle = '#fff'; g.fillRect(0, 0, cv.width, cv.height); g.drawImage(pic, 0, 0, cv.width, cv.height);
        const url = cv.toDataURL('image/jpeg', 0.85);
        photo = url.slice(url.indexOf(',') + 1);
        q('cvFace').innerHTML = `<img src="${url}" alt="">`; q('cvNoPic').classList.remove('hidden');
      } catch { toast('This browser can\'t read that picture', 'bad'); }
      e.target.value = '';
    };
    q('cvNoPic').onclick = () => { photo = ''; q('cvFace').innerHTML = icon('users', 34); q('cvNoPic').classList.add('hidden'); };
    q('cvFirst').focus();

    async function save() {
      const v = (id) => q(id).value.trim(), was = c.birthday, same = (a, b) => (b.replace(/\r/g, '').trim() === a ? b : a);
      const ways = (k) => $$(`[data-w="${k}"]`, d.el).map((r) => {
        const old = r.dataset.n === '' ? null : c[k][+r.dataset.n], kind = $('select', r).value;
        if (k !== 'addresses') return { value: $('input', r).value.trim(), kind, line: old?.line };
        const a = { pobox: '', extra: '', ...old?.value };
        for (const y of $$('[data-a]', r)) a[y.dataset.a] = same(y.value.trim(), a[y.dataset.a] || '');
        return { value: a, kind, line: old?.line };
      }).filter((y) => (k === 'addresses' ? Object.values(y.value).some(Boolean) : y.value));
      const bd = parseInt(v('cvBd'), 10) || 0, bm = +v('cvBm') || 0, by = parseInt(v('cvBy'), 10) || 0;
      if (!!bd !== !!bm || (by && !bd)) throw new Error('A birthday needs its day and month.');
      if (bd && new Date(Date.UTC(by || 2024, bm - 1, bd)).getUTCDate() !== bd) throw new Error('That birthday doesn\'t exist.');
      const f = { ...c, first: v('cvFirst'), last: v('cvLast'), middle: v('cvMiddle'), prefix: v('cvPrefix'), suffix: v('cvSuffix'), company: v('cvCompany'), title: v('cvJob'), phones: ways('phones'), emails: ways('emails'), urls: ways('urls'), addresses: ways('addresses'),
        birthday: bd ? (was && was.d === bd && was.m === bm && was.y === by ? was : { y: by, m: bm, d: bd }) : null, notes: same(q('cvNotes').value.trim(), c.notes),
        groups: q('cvGroups').value === groupsWas ? c.groups : [...new Set(q('cvGroups').value.split(/[,،]/).map((g) => g.replace(/\u201a/g, ',').trim()).filter(Boolean))], photo };
      if (![f.first, f.last, f.company, f.middle].some(Boolean) && !f.phones.length && !f.emails.length) throw new Error('Give it a name, a phone or an email.');
      const book = v('cvBook');
      if (x) {
        const n = await cvPut(x.it.id, x.e.name, C.changeContact(c, f), full.etag);
        picked = book !== x.it.id ? book + '/' + (await cvMove(x.it.id, x.e.name, book, n.etag)).name : picked;
      } else { const uid = C.newId(); await cvPut(book, uid + '.vcf', C.newContact(f, { uid })); picked = book + '/' + uid + '.vcf'; }
      cvSet('last.contacts', book);
      toast('Saved');
    }
  }
  return { need: () => ['contacts'], draw: () => { if (pg.dead) return; gather(); list(); show(); }, leave: () => clearTimeout(timer) };
}
