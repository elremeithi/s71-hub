// Public status page. Draws the widgets the hub sends in /status/data; everything is read-only.
// Widths are set through element.style after rendering (the page's CSP allows no inline styles).
(() => {
  const $ = (s) => document.querySelector(s);
  const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
  const preview = new URLSearchParams(location.search).has('preview');
  let every = 30, last = null, timer = null;

  const size = (b) => {
    if (!(b > 0)) return '—';
    const u = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']; let i = 0;
    while (b >= 1000 && i < u.length - 1) { b /= 1000; i++; }
    return (b >= 100 || i === 0 ? Math.round(b) : b.toFixed(1).replace(/\.0$/, '')) + ' ' + u[i];
  };
  const mem = (b) => { if (!(b > 0)) return '—'; const g = b / 1024 ** 3; return g >= 1024 ? (g / 1024).toFixed(1).replace(/\.0$/, '') + ' TB' : (g >= 10 ? Math.round(g) : g.toFixed(1).replace(/\.0$/, '')) + ' GB'; };
  const rate = (b) => (b > 0 ? size(b) + '/s' : '0 B/s');
  const pct = (v) => (v == null || isNaN(v) ? '—' : Math.round(v) + '%');
  const dur = (s) => {
    s = Math.max(0, Math.round(s || 0));
    const d = Math.floor(s / 86400), h = Math.floor(s % 86400 / 3600), m = Math.floor(s % 3600 / 60);
    if (d >= 2) return d + ' days';
    if (d === 1) return '1 day' + (h ? ' ' + h + ' h' : '');
    if (h) return h + ' h' + (m ? ' ' + m + ' min' : '');
    return m + ' min';
  };
  const date = (t, withTime) => {
    const d = new Date(t); if (isNaN(d)) return '—';
    const o = { day: 'numeric', month: 'short' };
    if (d.getFullYear() !== new Date().getFullYear()) o.year = 'numeric';
    if (withTime) { o.hour = '2-digit'; o.minute = '2-digit'; }
    return d.toLocaleString(undefined, o);
  };
  const ago = (t) => {
    const s = Math.round((Date.now() - t) / 1000);
    return s < 5 ? 'just now' : s < 60 ? s + ' seconds ago' : s < 120 ? '1 minute ago' : Math.round(s / 60) + ' minutes ago';
  };
  const meter = (v, cls = '') => `<div class="meter ${cls}"><i data-w="${Math.max(0, Math.min(100, +v || 0))}"></i></div>`;
  const kv = (rows) => '<div class="kv">' + rows.filter(Boolean).map(([k, v]) => `<span>${k}</span><span>${v}</span>`).join('') + '</div>';
  const title = (t, r) => `<h2>${esc(t)}${r ? `<span class="r">${r}</span>` : ''}</h2>`;
  const ICON = {
    transfer: '<path d="M12 3v12M7 10l5 5 5-5"/><path d="M4 17v3h16v-3"/>',
    container: '<rect x="3" y="7" width="18" height="10" rx="2"/><path d="M7 7V5M17 7V5"/>',
    mover: '<path d="M4 12a8 8 0 0 1 14-5.3M20 4v5h-5M20 12a8 8 0 0 1-14 5.3M4 20v-5h5"/>',
    parity: '<path d="M12 3l8 4v5c0 5-3.5 8-8 9-4.5-1-8-4-8-9V7z"/><path d="M9 12l2 2 4-4"/>',
    alert: '<path d="M12 3l10 18H2z"/><path d="M12 10v5M12 18h.01"/>',
  };
  const icon = (k) => `<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">${ICON[k] || ICON.container}</svg>`;

  // The chart always spans the last 24 hours, newest on the right. Where the hub was not
  // recording (container restarted, page off) for over 15 minutes, the line breaks.
  function spark(points, idx, now) {
    if (!points || points.length < 2) return ''; // the chart fills in over the first minutes
    const end = now || points[points.length - 1][0], start = end - 86400;
    const X = (t) => Math.max(0, 240 * (t - start) / 86400), Y = (v) => 42 - 40 * Math.min(100, Math.max(0, v)) / 100;
    const runs = [[]];
    points.forEach((p, i) => {
      if (i && p[0] - points[i - 1][0] > 900) runs.push([]);
      runs[runs.length - 1].push([X(p[0]).toFixed(1), Y(p[idx]).toFixed(1)]);
    });
    let line = '', area = '';
    for (const r of runs) {
      if (r.length === 1) r.push([(+r[0][0] + 1).toFixed(1), r[0][1]]);
      const d = 'M' + r.map((q) => q.join(' ')).join(' L');
      line += d;
      area += `${d} L${r[r.length - 1][0]} 44 L${r[0][0]} 44Z`;
    }
    return `<svg class="spark" viewBox="0 0 240 44" preserveAspectRatio="none"><path d="${area}" fill="#ff8c2f22"/><path d="${line}" fill="none" stroke="#ff8c2f" stroke-width="1.5" vector-effect="non-scaling-stroke"/></svg>`;
  }

  const W = {
    server(d) {
      const up = d.uptime > 0;
      return title('Server', d.unraid ? 'Unraid ' + esc(d.unraid) : '') +
        `<div class="big">${up ? dur(d.uptime) : '—'} <small>up</small></div>` +
        kv([up && ['Online since', date(Date.now() - d.uptime * 1000, true)],
          d.cpu && ['Processor', esc(d.cpu) + (d.cores ? ' · ' + d.cores + ' cores' : '')],
          d.memory > 0 && ['Memory', mem(d.memory)]]);
    },
    storage(d) {
      const started = d.state === 'STARTED';
      const head = started ? 'Array started' : d.state ? 'Array ' + esc(d.state.toLowerCase()) : '';
      const big = d.total ? `${size(d.used)} <small>of ${size(d.total)} used</small>` : `${pct(d.pct)} <small>used</small>`;
      const disks = [d.data && d.data + ' data', d.parity && d.parity + ' parity', d.cache && d.cache + ' cache'].filter(Boolean).join(' · ');
      return title('Storage', head) + `<div class="big">${big}</div>` + meter(d.pct, d.pct > 90 ? 'warn' : '') +
        kv([d.free != null && ['Free', size(d.free)], disks && ['Disks', disks],
          ['Protection', d.parityValid ? '<span class="dot"></span>Parity valid' : d.parity ? '<span class="dot warn"></span>Parity not valid' : '<span class="dot off"></span>No parity disk']]);
    },
    parity(d) {
      if (d.running) {
        return title('Parity check', d.paused ? 'paused' : 'running') +
          `<div class="big">${pct(d.progress)} <small>done</small></div>` + meter(d.progress) +
          kv([['Errors so far', d.errors ?? 0], d.correcting != null && ['Type', d.correcting ? 'Correcting' : 'Read-only check']]);
      }
      const l = d.last;
      if (!l) return title('Parity check') + '<div class="na">No parity check has run yet.</div>';
      const spd = typeof l.speed === 'number' ? rate(l.speed) : (l.speed ? esc(l.speed) : '');
      return title('Parity check') + `<div class="big">${l.errors ?? 0} <small>errors</small></div>` +
        kv([['Last check', [date(l.date), l.duration ? dur(l.duration) : '', spd].filter(Boolean).join(' · ')],
          d.runs > 1 && ['History', d.cleanRuns === d.runs ? `${d.runs} checks in a row without errors` : d.cleanRuns ? `${d.cleanRuns} checks in a row without errors` : 'The last check found errors']]);
    },
    happening(d) {
      const rows = d.rows || [];
      const body = rows.length ? rows.map((r) => {
        const cls = r.kind === 'alert' ? 'bad' : r.kind === 'container' ? 'p' : '';
        const sub = [esc(r.text), r.who && esc(r.who), r.rate && rate(r.rate)].filter(Boolean).join(' · ');
        return `<div class="act"><div class="ic ${cls}">${icon(r.kind)}</div><div class="t"><div>${esc(r.title)}</div><div>${sub}</div></div>${r.progress != null ? meter(r.progress) : ''}</div>`;
      }).join('') : '<div class="na">Nothing special. The server is quiet.</div>';
      return title("What's happening", 'right now') + body;
    },
    load(d) {
      return title('Load', (d.history || []).length > 1 ? 'last 24 hours' : '') +
        `<div class="row2"><div><div class="lbl"><span>Processor</span><b>${pct(d.cpu)}</b></div>${meter(d.cpu, d.cpu > 90 ? 'warn' : '')}${spark(d.history, 1, d.now)}</div>` +
        `<div><div class="lbl"><span>Memory</span><b>${pct(d.mem)}${d.memUsed ? ' · ' + mem(d.memUsed) : ''}</b></div>${meter(d.mem, d.mem > 90 ? 'warn' : '')}${spark(d.history, 2, d.now)}</div></div>` +
        `<div class="row2 mt"><div class="lbl"><span>Network in</span><b>${rate(d.rx)}</b></div><div class="lbl"><span>Network out</span><b>${rate(d.tx)}</b></div></div>`;
    },
    disks(d) {
      const rows = (d.rows || []).map((r) => {
        const dot = r.problem ? 'bad' : r.hot ? 'warn' : '';
        let temp = '—';
        if (r.tempMax) temp = r.tempMin === r.tempMax ? r.tempMax + ' °C' : `${r.tempMin}–${r.tempMax} °C`;
        else if (r.temp) temp = r.temp + ' °C';
        let state = r.problem ? `<span class="bad-t">${esc(r.problem)}</span>` : r.state === 'standby' ? '<span class="dim">Spun down</span>' : 'Active';
        if (r.count) state = r.standby ? (r.standby === r.count ? '<span class="dim">All spun down</span>' : r.standby + ' spun down') : 'Active';
        const sz = r.count ? `${r.count} × ${size(r.size)}` : size(r.size);
        const used = r.pct != null ? meter(r.pct, r.cache ? 'ok' : r.pct > 95 ? 'warn' : '') : '—';
        return `<tr><td><span class="dot ${dot}"></span>${esc(r.name)}</td><td class="hide-m">${sz}</td><td class="use">${used}</td><td class="temp ${r.hot ? 'hot' : ''}">${temp}</td><td>${state}</td></tr>`;
      }).join('');
      return title('Disks', 'temperatures and space') + `<table class="d"><tr><th>Disk</th><th class="hide-m">Size</th><th>Used</th><th>Temp</th><th>State</th></tr>${rows}</table>`;
    },
    power(d) {
      if (d.none) return title('Power', 'UPS') + '<div class="na">No UPS is connected.</div>';
      const s = String(d.status || '').toUpperCase();
      const onBatt = s.includes('BATT') || s.includes('OB');
      return title('Power', 'UPS') + `<div class="big">${onBatt ? 'On battery' : s.includes('ONLINE') || s === 'OL' || !s ? 'On mains' : esc(d.status)}</div>` +
        (d.charge != null ? `<div class="lbl mt"><span>Battery</span><b>${pct(d.charge)}</b></div>${meter(d.charge, d.charge > 50 ? 'ok' : 'warn')}` : '') +
        kv([d.load != null && ['Load', pct(d.load) + (d.watts ? ' · ' + Math.round(d.watts) + ' W' : '')],
          d.runtime != null && ['Runtime', dur(d.runtime) + ' on battery']]);
    },
    services(d) {
      const head = `${d.running} of ${d.total} running`;
      if (!d.names) return title('Services') + `<div class="big">${d.running} <small>of ${d.total} running</small></div>`;
      const chips = d.names.map((n) => {
        const st = n.state === 'running' ? '' : n.state === 'missing' ? 'off' : n.state === 'restarting' ? 'warn' : 'bad';
        const label = n.state === 'running' ? '' : ' · ' + (n.state === 'missing' ? 'not found' : esc(n.state));
        return `<span class="chip"><span class="dot ${st}"></span>${esc(n.name)}${label}</span>`;
      }).join('') + (d.more ? `<span class="chip dim">+ ${d.more} more</span>` : '');
      return title('Services', head) + `<div class="chips">${chips}</div>`;
    },
    vms(d) {
      return title('Virtual machines') + `<div class="big">${d.running} <small>running</small></div>` +
        ((d.list || []).length ? kv(d.list.map((v) => [`<span class="dot ${v.state === 'running' ? '' : 'off'}"></span>${esc(v.name)}`,
          v.state === 'running' ? 'Running' : `<span class="dim">${{ shutoff: 'Stopped', shutdown: 'Stopping', paused: 'Paused', pmsuspended: 'Asleep', crashed: 'Crashed' }[v.state] || esc(v.state)}</span>`])) : '<div class="na">No virtual machines.</div>');
    },
    network(d) {
      return title('Network') + kv([['Local address', esc(d.lan) || '—'], ['Public address', esc(d.public) || '—']]);
    },
    media(d) {
      const rows = [d.movies != null && ['Movies', d.movies], d.shows != null && ['Shows', d.shows], d.manga != null && ['Manga', d.manga]].filter(Boolean);
      return title('Media library') + (rows.length ? kv(rows) : '<div class="na">ArrDeck has no library connected.</div>');
    },
  };

  function render(data) {
    document.title = (data.title || 'Server') + ' · status';
    $('#title').textContent = data.title || 'Server status';
    every = data.refresh || 30;
    $('#every').textContent = 'Refreshes every ' + (every < 60 ? every + ' seconds' : every / 60 + (every === 60 ? ' minute' : ' minutes'));
    $('#notice').hidden = !data.message;
    $('#noticeText').textContent = data.message || '';
    const st = data.state || {};
    const pill = $('#state');
    pill.hidden = false;
    pill.className = 'state ' + (st.level || 'ok');
    pill.querySelector('span').textContent = st.text || '';
    $('#down').hidden = data.online !== false;
    if (data.online === false) $('#down').textContent = 'The server is not answering right now, so there is nothing to show. This page tries again by itself.' + (data.reason ? ' (Only you see this: ' + data.reason + '.)' : '');
    const grid = $('#grid');
    grid.innerHTML = (data.widgets || []).map((w) => {
      let inner;
      try { inner = w.error ? title(names[w.id] || w.id) + `<div class="na">${esc(w.error)}</div>` : W[w.id](w.data || {}); }
      catch { inner = title(names[w.id] || w.id) + '<div class="na">Not available right now</div>'; }
      return `<section class="w ${w.size === 'm' ? 'm' : w.size === 'l' ? 'l' : ''}">${inner}</section>`;
    }).join('');
    grid.querySelectorAll('[data-w]').forEach((i) => { i.style.width = i.dataset.w + '%'; });
    last = data.at ? new Date(data.at).getTime() : Date.now();
    tick();
  }
  const names = { server: 'Server', storage: 'Storage', parity: 'Parity check', happening: "What's happening", load: 'Load', disks: 'Disks', power: 'Power', services: 'Services', vms: 'Virtual machines', network: 'Network', media: 'Media library' };

  function tick() {
    if (!last) return;
    $('#sub').textContent = (preview ? 'Preview · ' : '') + 'Home server status · updated ' + ago(last);
  }

  async function load() {
    clearTimeout(timer);
    try {
      const r = await fetch('/status/data', { cache: 'no-store', credentials: 'same-origin' });
      if (r.status === 404) { document.body.innerHTML = '<div class="wrap"><h1>Not found</h1></div>'; return; }
      if (!r.ok) throw new Error(r.status);
      render(await r.json());
    } catch {
      // The hub itself is unreachable: say so instead of leaving old numbers on screen.
      $('#grid').innerHTML = '';
      $('#down').hidden = false;
      const pill = $('#state'); pill.hidden = false; pill.className = 'state down';
      pill.querySelector('span').textContent = 'Server unreachable';
    }
    timer = setTimeout(load, every * 1000);
  }
  setInterval(tick, 5000);
  document.addEventListener('visibilitychange', () => { if (!document.hidden) load(); });
  load();
})();
