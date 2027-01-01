// Home network: the line to the internet, the devices at home, and the UPS.
// Shown by hub.js, whose helpers it uses. What it shows comes from hub/homenet*.go.
'use strict';

const HN = { d: null, days: 7, show: 'all', q: '' };
const HN_DOWN = '#3987e5', HN_UP = '#d95926';
const HN_AWAY = { line: 'The provider\u2019s line: your router answered all the time', home: 'Something at home: your router didn\u2019t answer either', names: 'Only names didn\u2019t work: Pi-hole didn\u2019t answer', '': 'It isn\u2019t known where' };

const hnTime = (t) => new Date(t).toLocaleString(undefined, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
const hnLong = (s) => (s < 90 ? `${Math.round(s)} s` : s < 5400 ? `${Math.round(s / 60)} min` : s < 172800 ? `${Math.floor(s / 3600)} h ${Math.round((s % 3600) / 60)} min` : `${Math.floor(s / 86400)} days`);
const hnMbit = (v) => (v >= 1000 ? (v / 1000).toFixed(2) + ' Gbit/s' : (v < 10 ? v.toFixed(1) : Math.round(v)) + ' Mbit/s');
const hnTile = (label, value, sub, state = '') => `<div class="card hn-tile"><span class="small muted">${label}</span><b class="${state}">${value}</b><span class="small dim">${sub || '&nbsp;'}</span></div>`;

/** A line chart over time: one scale, a line under the pointer that reads out every series, and the same as a table.
 *  o: { series: [{ name, color, pts: [[seconds, value], …] }], from, to, gap (s), fmt, ref: { v, name }, max } */
function hnChart(box, o) {
  box.classList.add('hn-chart');
  const all = [...new Set(o.series.flatMap((s) => s.pts.map((p) => p[0])))].sort((a, b) => a - b);
  const table = `<details class="small"><summary>As a table</summary><div class="hn-scroll"><table class="t"><tr><th>When</th>${o.series.map((s) => `<th>${esc(s.name)}</th>`).join('')}</tr>${all.slice(-300).reverse().map((t) => `<tr><td data-l="When">${esc(hnTime(t * 1000))}</td>${o.series.map((s) => { const p = s.pts.find((x) => x[0] === t); return `<td data-l="${esc(s.name)}">${p ? esc(o.fmt(p[1])) : ''}</td>`; }).join('')}</tr>`).join('')}</table></div></details>`;
  box.innerHTML = (o.series.length > 1 ? `<div class="hn-key small muted">${o.series.map((s) => `<span><i style="background:${s.color}"></i>${esc(s.name)}</span>`).join('')}</div>` : '') + '<div class="hn-plot" tabindex="0" role="img"><svg></svg><div class="hn-tip hidden"></div></div>' + table;
  const plot = $('.hn-plot', box), svg = $('svg', box), tip = $('.hn-tip', box), H = o.h || 190, L = 46, R = 14, T = 10, B = 24;
  plot.setAttribute('aria-label', o.label);
  let X, W = 0, at = -1;
  const top = (() => {
    if (o.max) return o.max;
    const m = Math.max(1, o.ref ? o.ref.v : 0, ...o.series.flatMap((s) => s.pts.map((p) => p[1]))) * 1.05, k = 10 ** Math.floor(Math.log10(m));
    return [1, 2, 4, 5, 8, 10].map((x) => x * k).find((x) => x >= m);
  })();
  const Y = (v) => T + (H - T - B) * (1 - Math.min(v, top) / top);
  const draw = () => {
    W = plot.clientWidth;
    if (!W) return;
    X = (t) => L + (W - L - R) * (t - o.from) / (o.to - o.from);
    let g = '';
    for (let i = 0; i <= 4; i += top / 4 % 1 && top < 8 ? 2 : 1) {
      const v = top * i / 4;
      g += `<line x1="${L}" x2="${W - R}" y1="${Y(v)}" y2="${Y(v)}" stroke="#ffffff${i ? '14' : '30'}"/><text x="${L - 8}" y="${Y(v) + 4}" text-anchor="end">${v >= 10000 ? v / 1000 + 'K' : v.toLocaleString()}</text>`;
    }
    const step = [3600, 10800, 21600, 43200, 86400, 172800, 604800, 1209600, 2592000, 7776000].find((s) => (o.to - o.from) / s <= Math.max(2, (W - L - R) / 76)) || 15552000;
    const day = new Date(o.from * 1000); day.setHours(0, 0, 0, 0);
    for (let t = day.getTime() / 1000; t <= o.to; t += step) {
      const d = new Date(t * 1000), x = X(t);
      if (x < L + 14 || x > W - R - 14) continue;
      g += `<text x="${x}" y="${H - 6}" text-anchor="middle">${esc(step < 86400 && d.getHours() ? d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' }) : d.toLocaleDateString(undefined, { day: 'numeric', month: 'short' }))}</text>`;
    }
    if (o.ref) g += `<line x1="${L}" x2="${W - R}" y1="${Y(o.ref.v)}" y2="${Y(o.ref.v)}" stroke="#c5c5c5" stroke-width="1.5" stroke-dasharray="6 4"/><text x="${W - R}" y="${Y(o.ref.v) - 5}" text-anchor="end">${esc(o.ref.name)}: ${esc(o.fmt(o.ref.v))}</text>`;
    for (const s of o.series) {
      let d = '', last = 0;
      for (const [t, v] of s.pts) { d += `${last && t - last <= o.gap ? 'L' : 'M'}${X(t).toFixed(1)} ${Y(v).toFixed(1)}`; last = t; }
      g += `<path d="${d}" fill="none" stroke="${s.color}" stroke-width="2" stroke-linejoin="round" stroke-linecap="round"/>`;
      const alone = s.pts.length <= 40 ? s.pts : s.pts.filter((p, i) => (!i || p[0] - s.pts[i - 1][0] > o.gap) && (i === s.pts.length - 1 || s.pts[i + 1][0] - p[0] > o.gap));
      g += alone.map((p) => `<circle cx="${X(p[0]).toFixed(1)}" cy="${Y(p[1]).toFixed(1)}" r="4" fill="${s.color}" stroke="var(--card)" stroke-width="2"/>`).join('');
    }
    svg.setAttribute('width', W); svg.setAttribute('height', H);
    svg.innerHTML = g + `<line class="hn-cross" y1="${T}" y2="${H - B}" stroke="#ffffff50" visibility="hidden"/>`;
    show(at);
  };
  const show = (i) => {
    at = i;
    const line = $('.hn-cross', svg), t = all[i];
    tip.classList.toggle('hidden', t === undefined);
    if (!line) return;
    line.setAttribute('visibility', t === undefined ? 'hidden' : 'visible');
    if (t === undefined) return;
    line.setAttribute('x1', X(t)); line.setAttribute('x2', X(t));
    tip.innerHTML = o.series.map((s) => { const p = s.pts.find((x) => x[0] === t); return p ? `<div><i style="background:${s.color}"></i><b>${esc(o.fmt(p[1]))}</b> ${o.series.length > 1 ? esc(s.name) : ''}</div>` : ''; }).join('') + `<div class="dim">${esc(hnTime(t * 1000))}${o.more ? esc(o.more(t)) : ''}</div>`;
    const w = tip.offsetWidth, x = X(t);
    tip.style.left = (x + 12 + w > W ? Math.max(0, x - 12 - w) : x + 12) + 'px';
  };
  plot.onpointermove = (e) => {
    if (!X || !all.length) return;
    const x = e.clientX - plot.getBoundingClientRect().left;
    show(all.reduce((b, t, i) => (Math.abs(X(t) - x) < Math.abs(X(all[b]) - x) ? i : b), 0));
  };
  plot.onpointerleave = () => show(-1);
  plot.onblur = () => show(-1);
  plot.onkeydown = (e) => {
    if (!all.length || e.key !== 'ArrowLeft' && e.key !== 'ArrowRight') return;
    e.preventDefault();
    show(Math.min(all.length - 1, Math.max(0, at < 0 ? all.length - 1 : at + (e.key === 'ArrowRight' ? 1 : -1))));
  };
  new ResizeObserver(() => { if (plot.isConnected && plot.clientWidth !== W) draw(); }).observe(plot);
  draw();
}

// Older hubs encode empty lists as null. Keep missing telemetry distinct
// from a successful measurement with no incidents or no signed-in clients.
const hnList = (xs) => Array.isArray(xs) ? xs.filter((x) => x != null) : [];
function hnSnapshot(raw) {
  const d = raw || {}, l = d.line || {}, u = d.ups || {};
  return {
    ...d, settings: d.settings || {}, unavailable: !d.settings,
    historyKnown: Array.isArray(d.aways) && Array.isArray(d.hours),
    devicesKnown: Array.isArray(d.devices), cutsKnown: Array.isArray(d.cuts),
    aways: hnList(d.aways), hours: hnList(d.hours), speeds: hnList(d.speeds), cuts: hnList(d.cuts),
    devicesFrom: hnList(d.devicesFrom), devices: hnList(d.devices).map((x) => ({ ...x, ips: hnList(x.ips) })),
    line: { ...l, recent: hnList(l.recent), to: hnList(l.to) },
    ups: { ...u, day: hnList(u.day), names: hnList(u.names), clients: hnList(u.clients),
      clientsKnown: Array.isArray(u.clients) && u.clientsKnown !== false && !u.err },
  };
}

async function pageHomeNet(el, pg, sub) {
  let tab = ['devices', 'ups'].includes(sub) ? sub : 'internet', drawn = '';
  const load = async () => { HN.d = hnSnapshot(await api('GET', '/api/homenet')); };
  const save = async (x, said = 'Saved') => { try { HN.d = hnSnapshot(await api('PUT', '/api/homenet/settings', x)); if (HN.d.unavailable) { draw(); return false; } if (said) toast(said); draw(); return true; } catch (e) { toast(e.message, 'bad'); draw(); return false; } };
  const setting = (title, text, ctl) => `<div class="setting"><div class="txt"><b>${title}</b><span>${text}</span></div>${ctl}</div>`;
  const sw = (id, on, label) => `<label class="switch"><input type="checkbox" id="${id}" ${on ? 'checked' : ''} aria-label="${label}"></label>`;
  const num = (id, v, unit, label, w = 90) => `<span class="hn-num"><input class="inp" id="${id}" type="number" min="0" inputmode="numeric" value="${v || ''}" placeholder="0" aria-label="${label}" style="width:${w}px"> ${unit}</span>`;
  await load();
  if (pg.dead) return;

  // ---------- the internet ----------
  const internet = (box) => {
    const { d } = HN, l = d.line, s = d.settings, now = Date.now() / 1000, month = now - 30 * 86400;
    const open = d.aways.find((a) => !a.to), seen = Math.max(month, Math.min(d.hours[0]?.t ?? now, d.aways[0] ? Date.parse(d.aways[0].from) / 1000 : now));
    const cut = (a) => Math.max(0, (a.to ? Date.parse(a.to) / 1000 : now) - Math.max(month, Date.parse(a.from) / 1000));
    const lost = d.aways.filter((a) => a.what !== 'names').reduce((n, a) => n + cut(a), 0), late = d.aways.filter((a) => cut(a) > 0);
    const good = d.speeds.filter((x) => !x.err), last = good.at(-1), looked = typeof l.up === 'boolean' && typeof l.looked === 'string' && !l.looked.startsWith('0001') && Number.isFinite(Date.parse(l.looked));
    const sampled = d.historyKnown && s.watch && looked && d.hours.some((h) => h.all > 0 && h.t >= month);
    const pct = sampled && now - seen > 3600 ? Math.max(0, 100 * (1 - lost / (now - seen))) : null;
    box.innerHTML = `
      <div class="hn-tiles">
        ${s.watch === false ? hnTile('Internet', 'Not watched', 'Switch it on below') : !s.watch || !looked ? hnTile('Internet', 'Unknown', 'No current reading') : open?.what === 'names' ? hnTile('Internet', 'No names', 'The line is fine, Pi-hole doesn\u2019t answer', 'warn') : open || !l.up ? hnTile('Internet', 'Away', open ? 'since ' + hnTime(open.from) : 'looking again', 'bad') : hnTile('Internet', 'Fine', Number.isFinite(l.ms) ? `answers in ${l.ms} ms` : 'Latency unavailable', 'ok')}
        ${hnTile('Last 30 days', pct === null ? '\u2013' : (pct >= 99.995 ? '100' : pct.toFixed(2)) + ' %', pct === null ? (sampled ? 'Known after an hour' : 'History unavailable') : late.length ? `${late.length} time${late.length === 1 ? '' : 's'} away` : `never away${now - seen < 28 * 86400 ? ', in ' + hnLong(now - seen) : ''}`)}
        ${last ? hnTile('Download', hnMbit(last.down), s.planDown ? `${Math.round(100 * last.down / s.planDown)} % of what you pay for` : ago(last.t * 1000)) + hnTile('Upload', hnMbit(last.up), s.planUp ? `${Math.round(100 * last.up / s.planUp)} % of what you pay for` : `answers in ${last.ms} ms`) : ''}
      </div>
      <div class="card"><div class="row"><h3 style="margin:0;flex:1">Speed</h3>${good.length > 1 ? `<select class="inp hn-days" id="hnDays" aria-label="Show">${[[1, 'Last day'], [7, 'Last week'], [30, 'Last month'], [365, 'Last year']].map(([k, t]) => `<option value="${k}" ${k === HN.days ? 'selected' : ''}>${t}</option>`).join('')}</select>` : ''}<button class="btn primary" id="hnGo">Measure now</button></div>
        <p class="muted small" id="hnMeas" style="margin:8px 0 0">${last ? '' : 'Not measured yet. '}It\u2019s measured from your server to Cloudflare\u2019s speed test, for about 15 seconds and with up to ${s.speedMost} MB. Downloads that run at the same time make it look slower.</p>
        ${d.speeds.at(-1)?.err ? `<p class="err">The last one, ${esc(ago(d.speeds.at(-1).t * 1000))}, didn\u2019t work: ${esc(d.speeds.at(-1).err)}</p>` : ''}
        ${last?.loaded ? `<p class="small muted" style="margin:6px 0 0">While the line was busy, an answer took ${last.loaded} ms instead of ${last.ms} ms.${last.loaded > last.ms + 150 ? ' That\u2019s a lot: calls and games stutter while something downloads. Many routers have a setting against it, called SQM or QoS.' : ''}</p>` : ''}
        <div id="hnSpeeds"></div></div>
      <div class="card"><h3 style="margin-top:0">How quickly the internet answers</h3><div id="hnMs"></div></div>
      <div class="card"><h3 style="margin-top:0">When it was away</h3>${d.aways.length ? `<table class="t"><tr><th>From</th><th>For</th><th>What it was</th></tr>${[...d.aways].reverse().slice(0, 50).map((a) => `<tr><td data-l="From">${esc(hnTime(a.from))}</td><td data-l="For">${a.to ? esc(hnLong((Date.parse(a.to) - Date.parse(a.from)) / 1000)) : '<span class="pill bad">still</span>'}</td><td data-l="What it was">${HN_AWAY[a.what || '']}</td></tr>`).join('')}</table>` : `<p class="muted" style="margin:0">${sampled ? 'No recorded outages.' : 'Outage history unavailable.'}</p>`}</div>
      <h2>Settings</h2><div class="cards">
        ${setting('Watch the internet', l.to.length ? `Every 30 seconds RaidPilot knocks at ${l.to.map((x) => `<code>${esc(x.replace(':443', ''))}</code>`).join(', ')} (Cloudflare and Quad9), one after the other, and only says hello. ${l.router ? `Your router is <code>${esc(l.router)}</code>.` : 'Your router doesn\u2019t answer it, so it can\u2019t tell whether it was the line or something at home.'}` : 'Probe addresses unavailable.', sw('hnWatch', s.watch, 'Watch the internet'))}
        ${setting('Tell me afterwards', `A notice when it was away for 2 minutes or longer${s.planDown ? ', or when three measurements in a row are far below what you pay for' : ''}.${d.notices ? '' : ' Needs an Unraid API key: Dashboard, Settings.'}`, sw('hnSay', s.watchSay, 'Tell me afterwards'))}
        ${setting('Measure the speed by itself', s.speedEvery ? `Next: ${esc(hnTime(Math.max(Date.now(), d.nextSpeed * 1000)))}. That\u2019s up to ${bytes(24 / s.speedEvery * 30 * s.speedMost * 1e6)} a month.` : 'Off: only when you press the button. Leave it off if you pay for every gigabyte.', `<select class="inp hn-pick" id="hnEvery" aria-label="Measure">${[[0, 'Off'], [24, 'Once a day'], [12, 'Every 12 hours'], [6, 'Every 6 hours'], [3, 'Every 3 hours'], [1, 'Every hour']].map(([k, t]) => `<option value="${k}" ${k === s.speedEvery ? 'selected' : ''}>${t}</option>`).join('')}</select>`)}
        ${setting('What one measurement may use', 'More gives a truer figure on a fast line: about 100 MB is enough up to 100 Mbit/s, 1000 MB for 1 Gbit/s.', `<select class="inp hn-pick" id="hnMost" aria-label="At most">${[...new Set([50, 100, 300, 600, 1000, 2000, s.speedMost].filter(Number.isFinite))].sort((a, b) => a - b).map((k) => `<option ${k === s.speedMost ? 'selected' : ''} value="${k}">${k} MB</option>`).join('')}</select>`)}
        ${setting('What you pay for', 'From your contract, in Mbit/s. It\u2019s drawn into the picture, and compared.', `<div class="row">${num('hnPD', s.planDown, 'down', 'Download')}${num('hnPU', s.planUp, 'up', 'Upload')}</div>`)}
      </div>`;
    const from = now - HN.days * 86400, pts = (k) => good.filter((x) => x.t >= from).map((x) => [x.t, x[k]]);
    if (pts('down').length > 1) hnChart($('#hnSpeeds', box), { label: 'Download and upload speed over time', series: [{ name: 'Download', color: HN_DOWN, pts: pts('down') }, { name: 'Upload', color: HN_UP, pts: pts('up') }], from: Math.max(from, Math.min(...pts('down').map((p) => p[0])) - 1800), to: now, gap: Math.max(2.5 * 3600 * (s.speedEvery || 24), 7200), fmt: hnMbit, ref: s.planDown ? { v: s.planDown, name: 'You pay for' } : null, more: (t) => { const x = good.find((g) => g.t === t); return ` · ${x.ms} ms${x.from ? ' · ' + x.from : ''}`; } });
    else if (good.length > 1) $('#hnSpeeds', box).innerHTML = '<p class="muted small">Nothing was measured in that time.</p>';
    const hrs = d.hours.filter((h) => h.t >= now - 7 * 86400 && h.ms);
    if (hrs.length > 1) hnChart($('#hnMs', box), { h: 150, label: 'Answer time by hour, last 7 days', series: [{ name: 'Answer time', color: HN_DOWN, pts: hrs.map((h) => [h.t, h.ms]) }], from: hrs[0].t, to: Math.max(now, hrs[0].t + 7200), gap: 5400, fmt: (v) => Math.round(v) + ' ms', more: (t) => { const h = hrs.find((x) => x.t === t); return h.lost ? ` · ${h.lost} of ${h.all} without an answer` : ''; } });
    else $('#hnMs', box).innerHTML = `<p class="muted small" style="margin:0">${s.watch ? 'It shows here by the hour, from the second hour on.' : 'Switch on “Watch the internet” below.'}</p>`;
    const on = (id, ev, fn) => { const x = $('#' + id, box); if (x) x[ev] = () => fn(x); };
    on('hnWatch', 'onchange', (x) => save({ watch: x.checked }));
    on('hnSay', 'onchange', (x) => save({ watchSay: x.checked }));
    on('hnEvery', 'onchange', (x) => save({ speedEvery: +x.value }));
    on('hnMost', 'onchange', (x) => save({ speedMost: +x.value }));
    on('hnPD', 'onchange', (x) => save({ planDown: +x.value || 0 }));
    on('hnPU', 'onchange', (x) => save({ planUp: +x.value || 0 }));
    on('hnDays', 'onchange', (x) => { HN.days = +x.value; draw(); });
    on('hnGo', 'onclick', async () => { try { await api('POST', '/api/homenet/speed', {}); HN.d.measuring = { phase: 'ping' }; measuring(); } catch (e) { toast(e.message, 'bad'); } });
    if (d.measuring) measuring();
  };

  let watching = false;
  const measuring = async () => {
    if (watching) return;
    watching = true;
    try {
      while (!pg.dead) {
        const m = (await api('GET', '/api/homenet/speed'))?.measuring, p = $('#hnMeas', el), b = $('#hnGo', el);
        if (!m) break;
        if (p) p.innerHTML = `<span class="spin"></span> ${{ ping: 'Looking how quickly it answers…', down: 'Downloading…', up: 'Uploading…' }[m.phase]} ${m.now ? `<b>${hnMbit(m.now)}</b>` : ''}`;
        if (b) b.disabled = true;
        await new Promise((r) => setTimeout(r, 500));
      }
      await load();
    } catch (e) { toast(e.message, 'bad'); }
    watching = false;
    if (!pg.dead) draw();
  };

  // ---------- devices ----------
  const plain = (s) => (s || '').replace(/\.(lan|local|home|home\.arpa|localdomain)$/i, '');
  const title = (x) => x.name || plain(x.host) || (x.maker ? `Something made by ${x.maker}` : 'A device without a name');
  const waking = (x) => {
    const w = x.waking;
    if (!w) return '';
    return w.took ? `<span class="pill ok">awake after ${hnLong(w.took)}</span>` : w.over ? '<span class="pill warn">no answer after 3 minutes</span>' : `<span class="pill accent"><span class="spin"></span> waking</span>`;
  };
  const devices = (box) => {
    const { d } = HN, all = d.devices, fresh = all.filter((x) => !x.known), here = all.filter((x) => x.here), star = all.filter((x) => x.wake);
    if (HN.show === 'new' && !fresh.length || HN.show === 'wake' && !star.length) HN.show = 'all';
    const from = d.devicesFrom || [];
    box.innerHTML = `
      ${!from.length ? `<div class="card"><h3 style="margin-top:0">Where the list comes from</h3><p class="muted" style="margin-bottom:0">RaidPilot runs in a container, and Docker doesn\u2019t let it look around at home. Two others know who is there, and either is enough: <a href="#/pihole">Pi-hole</a>${d.devicesErr ? ` (${esc(d.devicesErr)})` : ''}, and the RaidPilot helper on Unraid (<a href="#/server">Server page</a>). You can still add a computer by hand and wake it.</p></div>` : ''}
      ${from.length && !from.includes('pihole') ? `<p class="small muted">Pi-hole isn\u2019t answering${d.devicesErr ? ': ' + esc(d.devicesErr) : ''}. Only devices your server has spoken to are up to date.</p>` : ''}
      ${star.length ? `<h2 style="margin-top:0">Wake</h2><div class="hn-wake">${star.map((x) => `<button class="card" data-wake="${esc(x.id)}" ${x.waking && !x.waking.took && !x.waking.over ? 'disabled' : ''}>${icon('power', 22)}<b dir="auto">${esc(title(x))}</b>${waking(x) || (x.here ? '<span class="pill ok">on</span>' : '<span class="pill">asleep or off</span>')}</button>`).join('')}</div>` : ''}
      <div class="row"><input class="inp grow" id="hnQ" type="search" placeholder="Name, address or maker" aria-label="Look for a device" value="${esc(HN.q)}"><button class="btn" id="hnAdd">Add a computer to wake</button></div>
      <div class="chips" style="margin-bottom:12px">${[['all', 'All', all.length], ['here', 'Here now', here.length], ['new', 'New', fresh.length], ['wake', 'To wake', star.length]].filter(([k, , n]) => n || k === 'all').map(([k, t, n]) => `<button class="chip ${HN.show === k ? 'on' : ''}" data-show="${k}">${t} (${n})</button>`).join('')}${fresh.length > 1 ? '<button class="btn sm" id="hnKnow">I know them all</button>' : ''}</div>
      <div class="cards" id="hnList"></div>
      <h2>Settings</h2><div class="cards">${setting('Tell me about new devices', `A notice when something you don\u2019t know joins your network.${d.notices ? '' : ' Needs an Unraid API key: Dashboard, Settings.'}`, sw('hnNew', d.settings.newSay, 'Tell me about new devices'))}</div>`;
    const list = () => {
      const q = HN.q.toLowerCase().trim(), rows = all.filter((x) => ({ all: true, here: x.here, new: !x.known, wake: x.wake }[HN.show]) && (!q || [title(x), x.host, x.maker, x.id, x.ip, ...(x.ips || [])].join(' ').toLowerCase().includes(q)));
      rows.sort((a, b) => a.known - b.known || (b.here || 0) - (a.here || 0));
      $('#hnList', box).innerHTML = rows.map((x) => `<button class="card hn-dev" data-dev="${esc(x.id)}"><i class="hn-dot ${x.here ? 'on' : ''}" title="${x.here ? 'Here now' : 'Not here'}"></i><span class="hn-txt"><b dir="auto">${esc(title(x))}</b><span class="small muted">${esc([x.ip, x.name && plain(x.host) !== x.name && plain(x.host), x.maker !== title(x) && !title(x).endsWith(x.maker || '\0') && x.maker].filter(Boolean).join(' · '))}</span></span><span class="hn-end">${x.known ? '' : '<span class="pill warn">new</span>'}${waking(x)}<span class="small dim">${x.here ? 'here' : !x.seen || x.seen.startsWith('0001') ? 'not seen yet' : ago(x.seen)}</span></span></button>`).join('')
        || `<div class="empty">${all.length ? 'Nothing matches.' : !d.devicesKnown ? 'Device list unavailable.' : 'No devices yet: the list fills within a few minutes.'}</div>`;
      $$('[data-dev]', box).forEach((b) => { b.onclick = () => device(all.find((x) => x.id === b.dataset.dev)); });
    };
    list();
    $('#hnQ', box).oninput = (e) => { HN.q = e.target.value; list(); };
    $('#hnNew', box).onchange = (e) => save({ newSay: e.target.checked });
    $('#hnAdd', box).onclick = () => device(null);
    if ($('#hnKnow', box)) $('#hnKnow', box).onclick = async () => { try { HN.d = hnSnapshot(await api('POST', '/api/homenet/devices/known', {})); draw(); } catch (e) { toast(e.message, 'bad'); } };
    $$('[data-show]', box).forEach((b) => { b.onclick = () => { HN.show = b.dataset.show; draw(); }; });
    $$('[data-wake]', box).forEach((b) => { b.onclick = () => wake(b.dataset.wake); });
  };

  const wake = async (id) => {
    try { toast((await api('POST', `/api/homenet/devices/${encodeURIComponent(id)}/wake`, {})).text); await load(); draw(); } catch (e) {
      const d = dialog(`<div class="body"><h3>It can\u2019t be woken yet</h3><p class="muted">${esc(e.message.charAt(0).toUpperCase() + e.message.slice(1))}.</p></div><div class="foot">${/helper/.test(e.message) ? '<a class="btn primary" href="#/server" data-close>Open the Server page</a>' : ''}<button class="btn" data-close>Close</button></div>`);
      $$('[data-close]', d.el).forEach((b) => b.addEventListener('click', d.close));
    }
  };

  const device = (x) => {
    const add = !x, noMac = x && x.id.startsWith('ip-');
    const d = dialog(`<div class="body"><h3 dir="auto">${add ? 'Add a computer to wake' : esc(title(x))}</h3>
      ${add ? '<p class="muted small">For a computer that isn\u2019t in the list. On Windows, <code>ipconfig /all</code> shows its “Physical Address”; use the one of the network cable.</p><label class="f"><span>MAC address (of its network card)</span><input class="inp mono" id="hnMac" placeholder="3c:ec:ef:12:34:56" autocomplete="off" spellcheck="false"></label>' : ''}
      <label class="f"><span>Name</span><input class="inp" id="hnName" dir="auto" maxlength="80" value="${esc(x?.name || '')}" placeholder="${esc(x ? x.host || 'For example: living room TV' : 'For example: office PC')}"></label>
      ${add || x.own ? `<label class="f"><span>Its address, if it\u2019s always the same (then RaidPilot can tell when it\u2019s awake)</span><input class="inp" id="hnIp" inputmode="decimal" value="${esc(x?.ip || '')}" placeholder="192.168.1.50"></label>` : ''}
      ${add ? '' : `<dl class="hn-facts small">${[['Address', [...new Set([x.ip, ...(x.ips || [])])].filter(Boolean).join(', ')], ['MAC address', noMac ? '' : x.id], ['Calls itself', x.host], ['Maker of the network card', x.maker], ['First seen', when(x.first)], ['Last seen', x.here ? 'Here now' : when(x.seen)], ['Asked Pi-hole', x.asked ? x.asked.toLocaleString() + ' times' : '']].filter((r) => r[1]).map(([k, v]) => `<dt class="muted">${k}</dt><dd dir="auto">${esc(v)}</dd>`).join('')}</dl>
      ${x.random ? '<p class="small muted">It made this address up. Phones and laptops do that for every network, so nobody can follow them around, and some change it now and then: the same phone can then turn up as a new device.</p>' : ''}
      ${noMac ? '<p class="small muted">Its hardware address isn\u2019t known, so it can\u2019t be woken. Pi-hole sees only an address when it runs in a container with a network of its own; the RaidPilot helper on Unraid (version 4) fills that in for devices your server speaks with.</p>' : `<label class="switch" style="margin:12px 0"><input type="checkbox" id="hnStar" ${x.wake ? 'checked' : ''}><span>Show a button that wakes it</span></label>`}
      ${x.waking?.over ? '<p class="small muted">It didn\u2019t answer. In its BIOS, “Wake on LAN” (or “Power on by PCI-E”) has to be on; in Windows, the network card\u2019s “Wake on Magic Packet” on and “Fast startup” off. It needs a network cable: over Wi-Fi it rarely works.</p>' : ''}`}
      ${add ? '<details class="small muted"><summary>What the computer needs</summary><p>In its BIOS, “Wake on LAN” (or “Power on by PCI-E”) on. In Windows: Device Manager, the network card, Advanced, “Wake on Magic Packet” on; and Control Panel, Power Options, “Fast startup” off. And a network cable: over Wi-Fi it rarely works.</p></details>' : ''}
      </div><div class="foot"><button class="btn primary" id="hnOk">${add ? 'Add' : x.known ? 'Save' : 'Save, I know it'}</button>${!add && !noMac ? '<button class="btn" id="hnWakeIt">Wake it</button>' : ''}${add ? '' : '<button class="btn" id="hnForget">Forget it</button>'}<button class="btn" data-close>Cancel</button></div>`);
    const put = async (id, body) => { await api('PUT', '/api/homenet/devices/' + encodeURIComponent(id), body); await load(); draw(); };
    $('#hnOk', d.el).onclick = async () => {
      const body = { name: $('#hnName', d.el).value, known: true, wake: add || !!$('#hnStar', d.el)?.checked };
      if ($('#hnIp', d.el)) body.ip = $('#hnIp', d.el).value.trim();
      if (add) body.add = true;
      try { await put(add ? $('#hnMac', d.el).value || 'nothing' : x.id, body); d.close(); } catch (e) { toast(e.message, 'bad'); }
    };
    if ($('#hnWakeIt', d.el)) $('#hnWakeIt', d.el).onclick = () => { d.close(); wake(x.id); };
    if ($('#hnForget', d.el)) $('#hnForget', d.el).onclick = async () => {
      d.close();
      if (!await confirmBox('Forget this device?', 'If it\u2019s on your network, it comes back as a new one.', 'Forget it', true)) return;
      try { await api('DELETE', '/api/homenet/devices/' + encodeURIComponent(x.id)); await load(); draw(); } catch (e) { toast(e.message, 'bad'); }
    };
  };

  // ---------- the UPS ----------
  const steps = (addr) => `<ol class="hn-steps">
      <li><b>On the Synology</b> the UPS is plugged into: Control Panel → Hardware &amp; Power → UPS. Tick <b>Enable UPS support</b> and <b>Enable network UPS server</b>.</li>
      <li>There, press <b>Permitted DiskStation Devices</b> and add Unraid\u2019s address${addr ? `: <code>${esc(addr)}</code>` : ''}. Only listed devices get an answer. (If RaidPilot\u2019s container has an address of its own at home, add that one too.)</li>
      <li>Type the Synology\u2019s address here.</li></ol>`;
  const ups = (box) => {
    const { d } = HN, s = d.settings, u = d.ups, home = /^\d+(\.\d+){3}$/.test(d.home) ? d.home : '';
    if (!s.ups) {
      box.innerHTML = `<div class="card"><h3 style="margin-top:0">Your UPS, over the network</h3>
        <p class="muted">The UPS is plugged into one machine with a USB cable, and that one can tell the others. RaidPilot then shows how the battery is doing, says when the power goes, and makes sure that Unraid shuts down in time.</p>${steps(home)}
        <div class="row" id="hnUpsRow"><input class="inp grow" id="hnUps" placeholder="192.168.1.20" inputmode="url" aria-label="Address of the machine with the UPS"><button class="btn primary" id="hnFind">Find the UPS</button></div>
        <p class="small dim" style="margin-bottom:0">It needn\u2019t be a Synology: any machine with a NUT server does, and those with another port, such as 192.168.1.20:3493. RaidPilot only reads there, which takes no password.</p></div>`;
      const go = async () => {
        const b = $('#hnFind', box), at = $('#hnUps', box).value;
        b.disabled = true;
        try {
          const f = await api('POST', '/api/homenet/ups/find', { at });
          const names = hnList(f?.names);
          let name = f?.name || names[0];
          if (!f?.at || !name) throw new Error('UPS information unavailable');
          if (names.length > 1) {
            name = await new Promise((res) => {
              const w = dialog(`<div class="body"><h3>Which one?</h3><p class="muted">There is more than one UPS.</p><div class="btns">${names.map((n) => `<button class="btn" data-n="${esc(n)}">${esc(n)}</button>`).join('')}</div></div>`);
              $$('[data-n]', w.el).forEach((x) => { x.onclick = () => { w.close(); res(x.dataset.n); }; });
            });
          }
          await save({ ups: f.at, upsName: name }, 'Found it');
        } catch (e) { toast(e.message.charAt(0).toUpperCase() + e.message.slice(1), 'bad'); b.disabled = false; }
      };
      $('#hnFind', box).onclick = go;
      $('#hnUps', box).onkeydown = (e) => { if (e.key === 'Enter') go(); };
      return;
    }
    const st = (u.status || '').split(/\s+/), replace = !!s.upsReplaceNotice && !u.err && st.includes('RB'), bat = u.battery || st.includes('OB') && !st.includes('CAL') && !st.includes('OL'), host = s.ups.replace(/:3493$/, '');
    const statusKnown = !u.err && st.some((flag) => ['OL', 'OB', 'CAL', 'BYPASS'].includes(flag)) && !st.includes('OFF');
    const words = u.err ? ['Can\u2019t be seen', 'bad'] : !statusKnown ? ['Status unavailable', ''] : bat ? [st.includes('LB') ? 'Battery nearly empty' : 'On battery', 'bad'] : st.includes('CAL') ? ['Testing its battery', 'warn'] : st.includes('BYPASS') ? ['Passing the power through', 'warn'] : st.includes('OL') && !st.includes('OFF') && !st.includes('LB') ? (replace ? ['On mains', 'warn'] : ['Fine, on mains', 'ok']) : ['Status unavailable', ''];
    const signed = statusKnown && u.clientsKnown && home && u.clients.includes(home), others = u.clients.filter((c) => !['127.0.0.1', '::1', 'localhost', host].includes(c));
    box.innerHTML = `
      <div class="hn-tiles">
        ${hnTile('UPS', words[0], esc(u.model || s.upsName || host) + (bat && u.since ? ', since ' + hnTime(u.since) : ''), words[1])}
        ${Number.isFinite(u.charge) ? hnTile('Battery', Math.round(u.charge) + ' %', u.err ? 'Last reading' : st.includes('CHRG') ? 'charging' : bat ? 'in use' : statusKnown ? 'charge level' : 'State unknown', replace ? 'warn' : '') : ''}
        ${u.left ? hnTile('Lasts', hnLong(u.left), 'without mains, at this load') : ''}
        ${Number.isFinite(u.load) ? hnTile('Load', Math.round(u.load) + ' %', u.watts ? `about ${Math.round(u.watts)} W` : u.volts ? `${Math.round(u.volts)} V from the wall` : '') : ''}
      </div>
      ${replace ? '<div class="card"><b class="warn">Replace battery (RB)</b><p>The UPS reported this flag through NUT. Check the unit and manufacturer guidance. Charge and runtime do not measure battery wear.</p></div>' : ''}
      ${u.err ? `<div class="err">${esc(u.err.charAt(0).toUpperCase() + u.err.slice(1))}.</div>` : ''}${u.shutErr ? `<div class="err">Unraid should have shut down, but ${esc(u.shutErr)}.</div>` : ''}
      <div class="card"><h3 style="margin-top:0">Does Unraid shut down in time? ${!statusKnown || u.shutErr ? '<span class="pill warn">unverified</span>' : s.shut ? (d.helper ? '<span class="pill ok">yes, by RaidPilot</span>' : '<span class="pill bad">no: the helper isn\u2019t running</span>') : signed ? '<span class="pill ok">yes, by its own plugin</span>' : u.clientsKnown ? '<span class="pill warn">not yet</span>' : '<span class="pill">Client list unavailable</span>'}</h3>
        ${signed ? `<p class="muted" style="margin-bottom:0">Unraid (<code>${esc(home)}</code>) is signed in at the UPS server, so it hears of a power cut and shuts itself down as you set it in Settings → NUT Settings.</p>`
    : `<p class="muted">${u.clientsKnown ? (others.length ? `Signed in at the UPS server: ${others.map((c) => `<code>${esc(c)}</code>`).join(', ')}. ${home ? `Unraid (<code>${esc(home)}</code>) isn\u2019t among them.` : 'Is one of them Unraid?'}` : 'Nobody but the machine itself is signed in at the UPS server.') : ''} There are two ways; one is enough.</p>
        <details ${s.shut ? '' : 'open'}><summary><b>Unraid\u2019s own plugin</b> (better: it works while Docker is stopped, too)</summary><ol class="hn-steps">
          <li>In Unraid: Apps, look for <b>NUT</b> (Network UPS Tools), install it. If Settings → UPS Settings is in use, stop that first.</li>
          <li>Settings → NUT Settings: <b>UPS mode</b>: Slave. <b>Master IP</b>: <code>${esc(host)}</code>. <b>UPS name</b>: <code>${esc(s.upsName)}</code>. <b>Monitor user</b>: <code>monuser</code>, <b>password</b>: <code>secret</code>: a Synology has these built in, and they can\u2019t be changed there.</li>
          <li><b>Shutdown mode</b>: Time on battery, for example 3 minutes. Then <b>Start NUT service</b>: yes, and Apply.</li>
          <li>Come back here: within seconds this says that Unraid is signed in.</li></ol></details>`}
        ${signed && !s.shut ? '' : `<label class="switch" style="margin:14px 0 6px"><input type="checkbox" id="hnShut" ${s.shut ? 'checked' : ''}><span><b>RaidPilot shuts Unraid down</b><br><span class="small muted">Through the RaidPilot helper on Unraid. Without the plugin, and only while RaidPilot itself runs.</span></span></label>
        ${s.shut ? `<div class="row hn-when">after ${num('hnMin', s.shutMinutes, 'minutes on battery', 'Minutes on battery', 70)} or when ${num('hnPct', s.shutCharge, '% are left', 'Percent left', 70)}</div><p class="small muted" style="margin-bottom:0">At once when the UPS says its battery is nearly empty, when the Synology tells everyone to shut down, or when it goes away during a power cut. 0 means: only then.</p>${signed ? '<p class="small warn-t">Unraid\u2019s own plugin is signed in as well. That does no harm, but one is enough.</p>' : ''}` : ''}`}</div>
      <div class="card"><h3 style="margin-top:0">Battery, last 24 hours</h3><div id="hnBat"></div></div>
      <div class="card"><h3 style="margin-top:0">When the power was away</h3>${d.cuts.length ? `<table class="t"><tr><th>From</th><th>For</th><th>Battery went to</th><th></th></tr>${[...d.cuts].reverse().slice(0, 50).map((c) => `<tr><td data-l="From">${esc(hnTime(c.from))}</td><td data-l="For">${c.to ? esc(hnLong((Date.parse(c.to) - Date.parse(c.from)) / 1000)) : '<span class="pill bad">still</span>'}</td><td data-l="Battery went to">${c.low === undefined ? '' : c.low + ' %'}</td><td data-l="Then">${c.shut ? 'Unraid was shut down' : ''}</td></tr>`).join('')}</table>` : `<p class="muted" style="margin:0">${d.cutsKnown && statusKnown ? 'No recorded power cuts.' : 'Power history unavailable.'}</p>`}</div>
      <div class="card"><details><summary><b>Before you rely on it</b></summary><ol class="hn-steps">
          <li>The <b>switch and router</b> between the Synology and Unraid need the UPS as well: without them the message doesn\u2019t arrive.</li>
          <li>Give both machines addresses that <b>don\u2019t change</b> (in the router: DHCP reservation).</li>
          <li>On the Synology, in the same place, choose <b>Until low battery</b>, so that it goes last. Leave “Shut down UPS when the system enters safe mode” off, or the power is gone for everyone.</li>
          <li>In Unraid\u2019s BIOS, let it <b>switch itself on</b> when the power is back (“Restore on AC power loss”).</li>
          <li>Try it: pull the UPS\u2019s plug out of the wall for a minute. Within 15 seconds a notice should arrive and this page say “On battery”.</li></ol></details></div>
      <h2>Settings</h2><div class="cards">${setting('Where the UPS is', `<code>${esc(s.ups)}</code>, called <code>${esc(s.upsName)}</code>. RaidPilot asks it every 10 seconds, and every 5 while the power is away.${d.notices ? '' : ' Notices need an Unraid API key: Dashboard, Settings.'}`, '<button class="btn" id="hnUpsOff">Change</button>')}${setting('Battery replacement notice', 'Optional NUT replacement-battery advisory. Power cuts, low battery, lost connection and shutdown alerts remain on.', sw('hnUpsReplaceNotice', s.upsReplaceNotice, 'Battery replacement notice'))}</div>`;
    const day = (u.day || []).map((p) => [p.t, p.c]), now = Date.now() / 1000;
    if (day.length > 1) hnChart($('#hnBat', box), { h: 150, max: 100, label: 'Battery charge in percent', series: [{ name: 'Battery', color: HN_DOWN, pts: day }], from: day[0][0], to: Math.max(now, day[0][0] + 600), gap: 300, fmt: (v) => Math.round(v) + ' %', more: (t) => { const p = u.day.find((x) => x.t === t); return ` · load ${p.l} %${p.v ? ` · ${p.v} V` : ''}`; } });
    else $('#hnBat', box).innerHTML = '<p class="muted small" style="margin:0">It fills by the minute, for as long as RaidPilot runs.</p>';
    if ($('#hnShut', box)) $('#hnShut', box).onchange = async (e) => {
      if (e.target.checked && !await confirmBox('Let RaidPilot shut Unraid down?', `When the power has been away for ${s.shutMinutes || 3} minutes, or the battery runs low, RaidPilot asks Unraid to shut down: containers and virtual machines stop first, then the array. It doesn\u2019t switch itself on again unless its BIOS is set that way.`, 'Yes, shut it down')) { e.target.checked = false; return; }
      save({ shut: e.target.checked });
    };
    if ($('#hnUpsReplaceNotice', box)) $('#hnUpsReplaceNotice', box).onchange = (e) => save({ upsReplaceNotice: e.target.checked });
    if ($('#hnMin', box)) $('#hnMin', box).onchange = (e) => save({ shutMinutes: +e.target.value || 0 });
    if ($('#hnPct', box)) $('#hnPct', box).onchange = (e) => save({ shutCharge: +e.target.value || 0 });
    $('#hnUpsOff', box).onclick = async () => { if (await confirmBox('Use another UPS server?', 'RaidPilot stops watching this one until you have given the new address.', 'Change')) save({ ups: '', shut: false }, ''); };
  };

  // ---------- the page ----------
  const draw = () => {
    if (pg.dead) return;
    if (HN.d.unavailable) {
      el.innerHTML = '<h1>Home network</h1><p class="err">Home network status unavailable. Retrying…</p>';
      drawn = JSON.stringify(HN.d);
      return;
    }
    const n = HN.d.devices.filter((x) => !x.known).length;
    el.innerHTML = `<h1>Home network</h1><p class="sub">Your line to the internet, what\u2019s on your network, and the UPS.</p>
      ${HN.d.broken ? `<div class="err">${esc(HN.d.broken.charAt(0).toUpperCase() + HN.d.broken.slice(1))}.</div>` : ''}
      <div class="arr-tabs lg-tabs" role="tablist">${[['internet', 'Internet'], ['devices', 'Devices' + (n ? ` <span class="pill warn">${n} new</span>` : '')], ['ups', 'UPS']].map(([k, t]) => `<button role="tab" aria-selected="${tab === k}" class="${tab === k ? 'on' : ''}" data-tab="${k}">${t}</button>`).join('')}</div><div id="hnBox"></div>`;
    $$('[data-tab]', el).forEach((b) => { b.onclick = () => { tab = b.dataset.tab; history.replaceState(null, '', '#/homenet' + (tab === 'internet' ? '' : '/' + tab)); draw(); }; });
    ({ internet, devices, ups })[tab]($('#hnBox', el));
    drawn = JSON.stringify(HN.d);
  };
  draw();
  every(pg, 5000, async () => {
    const quick = tab === 'ups' || tab === 'devices' && !HN.d.devices.length || HN.d.devices.some((x) => x.waking && !x.waking.took && !x.waking.over);
    if (watching || !quick && Date.now() - (pg.hnAt || 0) < 20000) return;
    pg.hnAt = Date.now();
    try { await load(); } catch { return; }
    const busy = document.activeElement?.closest?.('.page') === el && document.activeElement.matches('input,select,textarea,.hn-plot') || $('details[open] table', el) || $('.hn-tip:not(.hidden)', el);
    if (!pg.dead && !watching && !busy && JSON.stringify(HN.d) !== drawn) {
      const open = $$('details', el).map((x) => x.open);
      draw();
      $$('details', el).forEach((x, i) => { if (open.length > i) x.open = open[i]; });
    }
  });
}
