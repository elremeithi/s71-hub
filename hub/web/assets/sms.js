'use strict';

// Only the owner's hub session reads messages. No phone provider or local cache.
function pageSMS(el, pg) {
  el.innerHTML = `<h1>SMS Sync</h1>
    <div class="sms-tools">
      <input type="search" placeholder="Search messages or numbers" aria-label="Search SMS">
      <select aria-label="Source phone"><option value="">All phones</option></select>
      <a class="btn" href="/api/sms/backup" download>Back up Docker</a>
      <button class="btn" id="smsRestore">Restore Docker</button>
      <input hidden type="file" accept=".json,application/json">
    </div>
    <p class="small muted" role="status"></p>
    <div class="sms-grid"><div class="sms-list"></div><div class="sms-thread"></div></div>
    <p class="small muted">Only synced messages appear here. On Android, open SMS Sync settings to connect this phone or back up its own inbox. Docker backups are private, unencrypted JSON files.</p>`;
  const list = $('.sms-list', el), thread = $('.sms-thread', el);
  const search = $('input[type=search]', el), phone = $('select', el), status = $('[role=status]', el);
  const file = $('input[type=file]', el);
  const rows = [], phones = new Map();
  let current = '', count = 80, limit = 100, timer, request;
  async function copy(text) {
    try { await navigator.clipboard.writeText(text); toast('Copied'); }
    catch { window.prompt('Copy this text', text); }
  }
  function action(parent, label, fn) {
    const b = document.createElement('button');
    b.className = 'btn'; b.textContent = label; b.onclick = fn; parent.append(b);
    return b;
  }
  function draw() {
    const q = search.value.toLowerCase().trim(), groups = new Map();
    const seen = new Map();
    for (const m of rows) {
      if (phone.value && phone.value !== m.phone) continue;
      if (q && !m.searchKey.includes(q)) continue;
      const id = m.address;
      // Combine identical copies in the view only. The archive still retains every source.
      const key = JSON.stringify([id, m.date, m.sent, m.body]);
      if (seen.has(key)) { seen.get(key).sources.add(m.phone); continue; }
      const item = { ...m, sources: new Set([m.phone]) };
      seen.set(key, item);
      if (!groups.has(id)) groups.set(id, []);
      groups.get(id).push(item);
    }
    const sources = (m) => [...m.sources].map((id) => phones.get(id)).join(', ');
    const byDate = (a, b) => b.date - a.date;
    const chats = [...groups].map(([id, msgs]) => [id, msgs.sort(byDate)[0]]).sort((a,b) => byDate(a[1],b[1]));
    if (!groups.has(current)) { current = chats[0]?.[0] || ''; count = 80; }
    const top = list.scrollTop;
    list.replaceChildren();
    for (const [id, m] of chats.slice(0, limit)) {
      const b = action(list, '', () => { current = id; count = 80; thread.scrollTop = 0; draw(); });
      b.setAttribute('aria-pressed', String(current === id));
      b.innerHTML = `<strong dir="auto">${esc(m.address)}</strong><small>${esc(sources(m))} · ${esc(when(m.date))}</small><span dir="auto">${esc(m.body.slice(0,100))}</span>`;
    }
    if (chats.length > limit) action(list, 'More conversations', () => { limit += 100; draw(); });
    list.scrollTop = top;
    const pos = thread.scrollTop;
    thread.replaceChildren();
    if (!current) {
      thread.textContent = rows.length ? 'No matching messages.' : 'Waiting for your first phone sync or a Docker backup.';
      return;
    }
    const msgs = groups.get(current);
    const header = document.createElement('h2');
    header.textContent = msgs[0].address + ' · ' + msgs.length + (q ? ' matches' : ' messages');
    thread.append(header);
    for (const m of msgs.slice(0, count)) {
      const card = document.createElement('article');
      card.className = 'card' + (m.sent ? ' sms-sent' : '');
      card.innerHTML = `<small>${m.sent ? 'Sent' : 'Received'} · ${esc(sources(m))} · ${esc(when(m.date))}</small><p dir="auto">${esc(m.body)}</p>`;
      action(card, 'Copy', () => copy(m.body));
      const links = [...new Set((m.body.match(/(?:https?:\/\/|www\.)[^\s<>"']+/gi) || []).map(x => x.replace(/[.,;:!?،)\]]+$/, '')).filter(Boolean))];
      links.forEach((url,i) => {
        action(card, links.length === 1 ? 'Copy link' : 'Copy link ' + (i+1), () => copy(url)).title = url;
      });
      thread.append(card);
    }
    if (msgs.length > count) action(thread, 'Older messages', () => { count += 80; draw(); });
    thread.scrollTop = pos;
  }
  let typing;
  const filter = () => {
    clearTimeout(typing);
    if (!el.isConnected) return;
    count = 80; limit = 100; draw();
  };
  search.oninput = () => {
    clearTimeout(typing);
    if (!search.value.trim()) filter();
    else typing = setTimeout(filter, 140);
  };
  phone.onchange = filter;
  $('#smsRestore', el).onclick = () => file.click();
  file.onchange = async () => {
    const f = file.files[0]; file.value = '';
    if (!f || !confirm('Merge this SMS Sync backup into Docker? Existing messages stay. This does not write to Android.')) return;
    try {
      if (f.size > 64*1024*1024) throw Error('Backup exceeds 64 MB');
      const result = await api('POST','/api/sms/restore',undefined,await f.text());
      toast(result.added + ' messages restored');
    } catch (err) { toast(err.message, 'bad'); }
  };
  async function listen(wait) {
    if (pg.dead) return;
    request = new AbortController();
    try {
      const res = await fetch('/api/sms?after=' + rows.length + '&wait=' + Number(wait), { signal: request.signal, cache: 'no-store' });
      if (pg.dead) return;
      if ([401,403].includes(res.status)) { el.textContent = 'SMS Sync unavailable. Check your sign-in and service settings.'; return; }
      if (!res.ok) throw Error();
      const data = await res.json();
      if (pg.dead) return;
      if (data.start !== rows.length) { rows.length = 0; phones.clear(); phone.length = 1; }
      for (const m of data.messages || []) {
        m.searchKey = m.address.toLowerCase() + '\n' + m.body.toLowerCase();
        rows.push(m);
        if (!phones.has(m.phone)) {
          const name = (m.label || 'Phone') + ' · ' + m.phone.slice(-5);
          phones.set(m.phone, name); phone.add(new Option(name,m.phone));
        }
      }
      const caught = rows.length === data.total;
      status.textContent = (caught ? 'Live' : 'Loading') + ' · ' + rows.length + ' messages · ' + phones.size + ' phones · Newest first';
      if (!wait || data.messages?.length) { if (caught || rows.length === 500) draw(); }
      timer = setTimeout(() => listen(caught), 0);
    } catch {
      if (!pg.dead) { status.textContent = 'Disconnected · Reconnecting…'; timer = setTimeout(() => listen(false), 3000); }
    }
  }
  pg.onLeave = () => { clearTimeout(timer); request?.abort(); };
  status.textContent = 'Opening your archive…';
  listen(false);
}
