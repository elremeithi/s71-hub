'use strict';
// ArrDeck web: Radarr, Sonarr and Prowlarr in the hub. Every call goes through the hub
// (/api/arrdeck/s/<server>/<service>/...), which adds the API keys; the browser never sees them.
(() => {
  const $ = (s, el = document) => el.querySelector(s);
  const $$ = (s, el = document) => [...el.querySelectorAll(s)];
  const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
  const bytes = (n) => { n = Number(n) || 0; const u = ['B', 'KB', 'MB', 'GB', 'TB']; let i = 0; while (n >= 1024 && i < 4) { n /= 1024; i++; } return (i ? n.toFixed(n < 10 ? 1 : 0) : n) + ' ' + u[i]; };
  const day = (t) => (t ? new Date(t).toLocaleDateString(undefined, { dateStyle: 'medium' }) : '');
  const age = (t) => { if (!t) return ''; const d = (Date.now() - new Date(t)) / 864e5; return d < 1 ? Math.max(1, Math.round(d * 24)) + ' h' : Math.round(d) + ' d'; };
  const api = (...a) => window.hubApi(...a);
  const toast = (...a) => window.hubToast(...a);
  const dialog = (...a) => window.hubDialog(...a);
  const confirmBox = (...a) => window.hubConfirm(...a);
  const pref = (k, d) => { try { const v = localStorage.getItem('arrdeck.' + k); return v == null ? d : JSON.parse(v); } catch { return d; } };
  const setPref = (k, v) => localStorage.setItem('arrdeck.' + k, JSON.stringify(v));
  const SVC = { radarr: 'Radarr', sonarr: 'Sonarr', prowlarr: 'Prowlarr' };
  const VER = (svc) => (svc === 'prowlarr' ? 'v1' : 'v3');

  const A = { servers: [], sid: pref('sid', null), tab: pref('tab', 'search'), el: null, cache: {} };
  const srv = () => A.servers.find((s) => s.id === A.sid) || A.servers[0];
  const has = (svc) => !!srv()?.[svc];
  const base = (svc) => `/api/arrdeck/s/${encodeURIComponent(srv().id)}/${svc}/`;
  async function arr(svc, method, path, body) {
    if (!has(svc)) throw new Error(`Set up ${SVC[svc]} in ArrDeck settings first`);
    const r = await api(method, base(svc) + 'api/' + VER(svc) + path, body);
    return r;
  }
  const list = async (svc, path) => { const r = await arr(svc, 'GET', path); return Array.isArray(r) ? r : r?.records || []; };

  // Poster/fanart: the server's own resized copy through the hub first, then the remote (TMDb/TVDb) image.
  function cover(svc, item, type = 'poster', small = true) {
    let local = '', remote = '';
    for (const im of item.images || []) if (im.coverType === type) { local = im.url || ''; remote = im.remoteUrl || ''; }
    if (type === 'poster' && !remote && item.remotePoster) remote = item.remotePoster;
    if (remote.includes('image.tmdb.org/t/p/original')) remote = remote.replace('/t/p/original', type !== 'poster' ? '/t/p/w780' : small ? '/t/p/w342' : '/t/p/w500');
    const out = [];
    const i = local.indexOf('MediaCover/');
    if (item.id > 0 && i >= 0 && has(svc)) {
      const rest = local.slice(i).split('?')[0];
      out.push(base(svc) + (type === 'poster' ? rest.replace('poster.jpg', small ? 'poster-250.jpg' : 'poster-500.jpg') : rest.replace('fanart.jpg', 'fanart-360.jpg')));
      out.push(base(svc) + rest);
    }
    if (/^https?:/.test(remote)) out.push(remote); else if (/^https?:/.test(local)) out.push(local);
    return out;
  }
  // <img> with fallbacks; data-alt holds the next candidates.
  const img = (urls, attrs = '') => (urls.length ? `<img loading="lazy" src="${esc(urls[0])}" data-alt="${esc(JSON.stringify(urls.slice(1)))}" ${attrs} alt="">` : '');
  document.addEventListener('error', (e) => {
    const t = e.target;
    if (t.tagName !== 'IMG' || !t.dataset.alt) return;
    const rest = JSON.parse(t.dataset.alt);
    if (rest.length) { t.dataset.alt = JSON.stringify(rest.slice(1)); t.src = rest[0]; } else { t.removeAttribute('data-alt'); t.style.visibility = 'hidden'; }
  }, true);

  // status bar colour, same rules as the app: green downloaded, red missing, blue not released, grey unmonitored
  function movieState(o) {
    if (o.hasFile) return 'ok';
    if (!o.monitored) return 'off';
    return o.isAvailable === false ? 'soon' : 'miss';
  }
  function showState(o) {
    const st = o.statistics || {};
    const have = st.episodeFileCount || 0, want = st.episodeCount || 0;
    if (want && have >= want) return 'ok';
    if (!o.monitored) return 'off';
    if (!want) return 'soon';
    return 'miss';
  }

  // ---------------------------------------------------------------- shell
  async function mount(el) {
    A.el = el;
    try { A.servers = (await api('GET', '/api/arrdeck/servers')).servers; } catch (e) { el.innerHTML = `<div class="err">${esc(e.message)}</div>`; return; }
    if (!srv()) A.tab = 'settings';
    else A.sid = srv().id;
    draw();
  }
  function draw() {
    const s = srv();
    const tabs = [['search', 'Search'], ['movies', 'Movies'], ['shows', 'Shows'], ['indexers', 'Indexers'], ['settings', 'Settings']];
    A.el.innerHTML = `
      <div class="ad-top"><h1>ArrDeck</h1>
        <div class="ad-tabs">${tabs.map(([k, l]) => `<button class="${A.tab === k ? 'on' : ''}" data-tab="${k}">${l}</button>`).join('')}</div>
        <div style="flex:1"></div>
        ${A.servers.length > 1 ? `<select class="inp" id="adSrv" style="width:auto">${A.servers.map((x) => `<option value="${esc(x.id)}" ${x.id === s?.id ? 'selected' : ''}>⇄ ${esc(x.name)}</option>`).join('')}</select>` : s ? `<span class="pill">${esc(s.name)}</span>` : ''}
      </div><div id="adBody"></div>`;
    $$('[data-tab]', A.el).forEach((b) => { b.onclick = () => { A.tab = b.dataset.tab; setPref('tab', A.tab); draw(); }; });
    const sel = $('#adSrv', A.el);
    if (sel) sel.onchange = () => { A.sid = sel.value; setPref('sid', A.sid); A.cache = {}; draw(); };
    const body = $('#adBody', A.el);
    ({ search: tabSearch, movies: (b) => tabLibrary(b, 'radarr'), shows: (b) => tabLibrary(b, 'sonarr'), indexers: tabIndexers, settings: tabSettings })[A.tab](body);
  }
  const needs = (body, svc) => { if (has(svc)) return false; body.innerHTML = `<div class="empty">${SVC[svc]} is not set up for this server. <a href="#" data-go-settings>Open settings</a></div>`; $('[data-go-settings]', body).onclick = (e) => { e.preventDefault(); A.tab = 'settings'; draw(); }; return true; };

  // ---------------------------------------------------------------- Search (Radarr + Sonarr lookup)
  function tabSearch(body) {
    body.innerHTML = `<div class="ad-bar"><input class="inp" id="q" placeholder="Search movies and shows" value="${esc(A.lastQ || '')}" autofocus><button class="btn primary" id="go">Search</button></div><div id="res" class="ad-list"></div>`;
    const q = $('#q', body);
    const run = async () => {
      const term = q.value.trim();
      A.lastQ = term;
      if (!term) return;
      const res = $('#res', body);
      res.innerHTML = '<div class="empty"><span class="spin"></span></div>';
      const jobs = [];
      if (has('radarr')) jobs.push(list('radarr', '/movie/lookup?term=' + encodeURIComponent(term)).then((a) => a.map((o) => ({ ...o, _svc: 'radarr' }))));
      if (has('sonarr')) jobs.push(list('sonarr', '/series/lookup?term=' + encodeURIComponent(term)).then((a) => a.map((o) => ({ ...o, _svc: 'sonarr' }))));
      if (!jobs.length) { res.innerHTML = '<div class="empty">Set up Radarr or Sonarr in Settings first.</div>'; return; }
      const got = await Promise.allSettled(jobs);
      const lists = got.filter((g) => g.status === 'fulfilled').map((g) => g.value);
      const mixed = [];
      for (let i = 0; i < Math.max(0, ...lists.map((l) => l.length)); i++) for (const l of lists) if (l[i]) mixed.push(l[i]);
      const errs = got.filter((g) => g.status === 'rejected').map((g) => g.reason.message);
      res.innerHTML = errs.map((e) => `<div class="err">${esc(e)}</div>`).join('') + (mixed.length ? mixed.map((o, i) => row(o, i)).join('') : '<div class="empty">Nothing found.</div>');
      $$('[data-i]', res).forEach((r) => { r.onclick = () => openItem(mixed[r.dataset.i]._svc, mixed[r.dataset.i]); });
    };
    const row = (o, i) => `<div class="it" data-i="${i}">${img(cover(o._svc, o)) || '<div class="noimg"></div>'}<div class="grow"><div class="t"><span class="ad-kind ${o._svc === 'radarr' ? 'movie' : 'show'}"></span><b>${esc(o.title)}</b> <span class="dim">${o.year || ''}</span></div>
      <div class="small muted" style="display:-webkit-box;-webkit-line-clamp:2;-webkit-box-orient:vertical;overflow:hidden">${esc(o.overview || '')}</div>
      <div class="small dim">${o.id ? '<span class="pill ok">In library</span> ' : ''}${o.ratings?.imdb?.value ? 'IMDb ' + o.ratings.imdb.value + ' · ' : o.ratings?.value ? '★ ' + o.ratings.value + ' · ' : ''}${esc((o.genres || []).slice(0, 3).join(', '))}${o.network ? ' · ' + esc(o.network) : ''}</div></div></div>`;
    $('#go', body).onclick = run;
    q.onkeydown = (e) => { if (e.key === 'Enter') run(); };
    if (A.lastQ) run();
    setTimeout(() => q.focus(), 0);
  }
  function openItem(svc, o) {
    if (o.id > 0) return svc === 'radarr' ? movieDetail(o) : seriesDetail(o);
    return addDialog(svc, o);
  }

  // ---------------------------------------------------------------- Library (movies / shows)
  function tabLibrary(body, svc) {
    if (needs(body, svc)) return;
    const movies = svc === 'radarr';
    const k = movies ? 'm' : 's';
    const mode = pref(k + 'mode', 'library');
    body.innerHTML = `<div class="ad-bar">
        <div class="ad-tabs">${[['library', 'Library'], ['upcoming', 'Upcoming'], ['queue', 'Queue'], ['add', 'Add']].map(([m, l]) => `<button class="${mode === m ? 'on' : ''}" data-mode="${m}">${l}</button>`).join('')}</div>
      </div><div id="lib"></div>`;
    $$('[data-mode]', body).forEach((b) => { b.onclick = () => { setPref(k + 'mode', b.dataset.mode); tabLibrary(body, svc); }; });
    const lib = $('#lib', body);
    if (mode === 'library') return library(lib, svc);
    if (mode === 'upcoming') return upcoming(lib, svc);
    if (mode === 'queue') return queue(lib, svc);
    return addSearch(lib, svc);
  }
  async function library(el, svc) {
    const movies = svc === 'radarr';
    const k = movies ? 'm' : 's';
    let f = pref(k + 'filter', 'all'), sort = pref(k + 'sort', 'title'), q = '';
    el.innerHTML = `<div class="ad-bar"><input class="inp" id="lq" placeholder="Filter ${movies ? 'movies' : 'shows'}">
      ${['all', 'missing', 'downloaded', 'monitored', 'unmonitored'].map((x) => `<button class="ad-chip ${f === x ? 'on' : ''}" data-f="${x}">${x[0].toUpperCase() + x.slice(1)}</button>`).join('')}
      <select class="inp" id="ls" style="flex:0 0 auto;min-width:0;width:auto">${[['title', 'Title'], ['added', 'Recently added'], ['year', 'Year'], ['size', 'Size on disk'], ['rating', 'Rating']].map(([v, l]) => `<option value="${v}" ${sort === v ? 'selected' : ''}>${l}</option>`).join('')}</select>
      <button class="btn" id="lr" title="Reload">↻</button></div><div id="lg"><div class="empty"><span class="spin"></span></div></div>`;
    const key = svc + ':' + srv().id;
    const load = async (force) => { if (force || !A.cache[key]) A.cache[key] = await list(svc, movies ? '/movie' : '/series'); return A.cache[key]; };
    const paint = () => {
      const items = A.cache[key] || [];
      const st = movies ? movieState : showState;
      let v = items.filter((o) => !q || (o.title || '').toLowerCase().includes(q) || (o.sortTitle || '').includes(q));
      if (f === 'missing') v = v.filter((o) => st(o) === 'miss');
      if (f === 'downloaded') v = v.filter((o) => st(o) === 'ok');
      if (f === 'monitored') v = v.filter((o) => o.monitored);
      if (f === 'unmonitored') v = v.filter((o) => !o.monitored);
      const size = (o) => (movies ? o.sizeOnDisk || o.movieFile?.size || 0 : o.statistics?.sizeOnDisk || 0);
      const rating = (o) => o.ratings?.imdb?.value || o.ratings?.tmdb?.value || o.ratings?.value || 0;
      v.sort(sort === 'added' ? (a, b) => new Date(b.added) - new Date(a.added) : sort === 'year' ? (a, b) => (b.year || 0) - (a.year || 0) : sort === 'size' ? (a, b) => size(b) - size(a) : sort === 'rating' ? (a, b) => rating(b) - rating(a) : (a, b) => (a.sortTitle || a.title).localeCompare(b.sortTitle || b.title));
      $('#lg', el).innerHTML = `<div class="muted small" style="margin-bottom:10px">${v.length} of ${items.length}</div>` + (v.length ? `<div class="ad-grid">${v.map((o) => `<div data-id="${o.id}"><div class="ad-poster">${img(cover(svc, o))}<div class="ph" ${cover(svc, o).length ? 'style="z-index:-1"' : ''}>${esc(o.title)}</div><div class="sb ${(movies ? movieState : showState)(o)}"></div></div>
        <div class="ad-cap">${esc(o.title)}<small>${o.year || ''}${movies ? (o.hasFile ? ' · ' + esc(o.movieFile?.quality?.quality?.name || '') : '') : ` · ${o.statistics?.episodeFileCount || 0}/${o.statistics?.episodeCount || 0} episodes`}</small></div></div>`).join('')}</div>` : '<div class="empty">Nothing here.</div>');
      $$('[data-id]', el).forEach((d) => { d.onclick = () => { const o = items.find((x) => String(x.id) === d.dataset.id); movies ? movieDetail(o) : seriesDetail(o); }; });
    };
    $('#lq', el).oninput = (e) => { q = e.target.value.trim().toLowerCase(); paint(); };
    $$('[data-f]', el).forEach((b) => { b.onclick = () => { f = b.dataset.f; setPref(k + 'filter', f); $$('[data-f]', el).forEach((x) => x.classList.toggle('on', x === b)); paint(); }; });
    $('#ls', el).onchange = (e) => { sort = e.target.value; setPref(k + 'sort', sort); paint(); };
    $('#lr', el).onclick = async () => { await load(true).catch((e) => toast(e.message, 'bad')); paint(); };
    try { await load(); paint(); } catch (e) { $('#lg', el).innerHTML = `<div class="err">${esc(e.message)}</div>`; }
  }
  async function upcoming(el, svc) {
    const movies = svc === 'radarr';
    el.innerHTML = '<div class="empty"><span class="spin"></span></div>';
    const iso = (ms) => new Date(Date.now() + ms).toISOString();
    try {
      const a = await list(svc, `/calendar?start=${iso(-864e5)}&end=${iso((movies ? 90 : 21) * 864e5)}${movies ? '' : '&includeSeries=true'}`);
      const when = (o) => (movies ? ['inCinemas', 'digitalRelease', 'physicalRelease'].map((k) => o[k]).filter((d) => d && new Date(d) > Date.now() - 864e5).sort()[0] : o.airDateUtc) || '';
      a.sort((x, y) => String(when(x)).localeCompare(String(when(y))));
      el.innerHTML = a.length ? `<div class="ad-list">${a.map((o, i) => {
        const s = movies ? o : o.series || {};
        const label = movies ? ['inCinemas', 'digitalRelease', 'physicalRelease'].find((k) => o[k] === when(o)) : '';
        return `<div class="it" data-i="${i}">${img(cover(svc, s)) || '<div class="noimg"></div>'}<div class="grow"><div class="t"><b>${esc(s.title)}</b>${movies ? '' : ` <span class="muted">S${String(o.seasonNumber).padStart(2, '0')}E${String(o.episodeNumber).padStart(2, '0')} · ${esc(o.title)}</span>`}</div>
          <div class="small muted">${day(when(o))}${label ? ' · ' + { inCinemas: 'In cinemas', digitalRelease: 'Digital', physicalRelease: 'Physical' }[label] : ''}${o.hasFile ? ' · <span class="pill ok">Downloaded</span>' : ''}</div></div></div>`;
      }).join('')}</div>` : '<div class="empty">Nothing coming up.</div>';
      $$('[data-i]', el).forEach((r) => { r.onclick = () => { const o = a[r.dataset.i]; movies ? movieDetail(o) : seriesDetail(o.series || { id: o.seriesId }); }; });
    } catch (e) { el.innerHTML = `<div class="err">${esc(e.message)}</div>`; }
  }
  async function queue(el, svc) {
    const movies = svc === 'radarr';
    el.innerHTML = '<div class="empty"><span class="spin"></span></div>';
    try {
      const a = await list(svc, '/queue?page=1&pageSize=100&' + (movies ? 'includeMovie=true' : 'includeSeries=true&includeEpisode=true'));
      el.innerHTML = a.length ? `<div class="card" style="padding:4px 8px"><table class="t"><tr><th>Title</th><th>Status</th><th>Progress</th><th>Time left</th><th></th></tr>${a.map((o, i) => {
        const pct = o.size ? Math.round((1 - (o.sizeleft || 0) / o.size) * 100) : 0;
        const name = movies ? o.movie?.title : `${o.series?.title || ''} S${String(o.episode?.seasonNumber ?? '').padStart(2, '0')}E${String(o.episode?.episodeNumber ?? '').padStart(2, '0')}`;
        return `<tr><td><div>${esc(name || o.title)}</div><div class="dim small">${esc(o.title)}</div>${(o.statusMessages || []).map((m) => `<div class="small" style="color:var(--warn)">${esc((m.messages || []).join(' ') || m.title)}</div>`).join('')}</td>
          <td><span class="pill ${o.trackedDownloadStatus === 'warning' ? 'warn' : o.trackedDownloadStatus === 'error' ? 'bad' : ''}">${esc(o.status)}</span></td>
          <td style="min-width:120px"><div class="bar"><i style="width:${pct}%"></i></div><div class="small dim">${pct}% · ${bytes(o.size)}</div></td><td class="small">${esc(o.timeleft || '')}</td>
          <td class="num"><button class="btn sm" data-rm="${i}">Remove</button> <button class="btn sm danger" data-bl="${i}">Blocklist</button></td></tr>`;
      }).join('')}</table></div>` : '<div class="empty">Queue is empty.</div>';
      const rm = async (i, block) => {
        if (!(await confirmBox(block ? 'Remove and blocklist?' : 'Remove from queue?', esc(a[i].title) + '<br><br>The download is also removed from the download client.' + (block ? ' This release will not be grabbed again.' : ''), block ? 'Blocklist' : 'Remove', true))) return;
        try { await arr(svc, 'DELETE', `/queue/${a[i].id}?removeFromClient=true&blocklist=${block}`); toast('Removed'); queue(el, svc); } catch (e) { toast(e.message, 'bad'); }
      };
      $$('[data-rm]', el).forEach((b) => { b.onclick = () => rm(b.dataset.rm, false); });
      $$('[data-bl]', el).forEach((b) => { b.onclick = () => rm(b.dataset.bl, true); });
    } catch (e) { el.innerHTML = `<div class="err">${esc(e.message)}</div>`; }
  }
  function addSearch(el, svc) {
    const movies = svc === 'radarr';
    el.innerHTML = `<div class="ad-bar"><input class="inp" id="aq" placeholder="Search ${movies ? 'TMDb for a movie' : 'TVDb for a show'}"><button class="btn primary" id="ag">Search</button></div><div id="ar" class="ad-list"></div>`;
    const run = async () => {
      const t = $('#aq', el).value.trim();
      if (!t) return;
      $('#ar', el).innerHTML = '<div class="empty"><span class="spin"></span></div>';
      try {
        const a = await list(svc, (movies ? '/movie/lookup?term=' : '/series/lookup?term=') + encodeURIComponent(t));
        $('#ar', el).innerHTML = a.length ? a.map((o, i) => `<div class="it" data-i="${i}">${img(cover(svc, o)) || '<div class="noimg"></div>'}<div class="grow"><div class="t"><b>${esc(o.title)}</b> <span class="dim">${o.year || ''}</span> ${o.id ? '<span class="pill ok">In library</span>' : ''}</div><div class="small muted" style="display:-webkit-box;-webkit-line-clamp:2;-webkit-box-orient:vertical;overflow:hidden">${esc(o.overview || '')}</div></div></div>`).join('') : '<div class="empty">Nothing found.</div>';
        $$('[data-i]', el).forEach((r) => { r.onclick = () => openItem(svc, a[r.dataset.i]); });
      } catch (e) { $('#ar', el).innerHTML = `<div class="err">${esc(e.message)}</div>`; }
    };
    $('#ag', el).onclick = run;
    $('#aq', el).onkeydown = (e) => { if (e.key === 'Enter') run(); };
    setTimeout(() => $('#aq', el).focus(), 0);
  }

  // ---------------------------------------------------------------- Add
  const MOVIE_AVAIL = [['announced', 'Announced'], ['inCinemas', 'In cinemas'], ['released', 'Released']];
  const MONITOR = [['all', 'All episodes'], ['future', 'Future episodes'], ['missing', 'Missing episodes'], ['existing', 'Existing episodes'], ['firstSeason', 'First season'], ['latestSeason', 'Latest season'], ['pilot', 'Pilot episode'], ['none', 'None']];
  const TYPES = [['standard', 'Standard'], ['daily', 'Daily'], ['anime', 'Anime']];
  const opts = (list, cur) => list.map(([v, l]) => `<option value="${esc(v)}" ${String(v) === String(cur) ? 'selected' : ''}>${esc(l)}</option>`).join('');
  async function addDialog(svc, o) {
    const movies = svc === 'radarr';
    const k = movies ? 'm' : 's';
    const d = dialog(`<div class="body"><div class="ad-det">${img(cover(svc, o, 'poster', false), 'style="margin-top:0;width:120px"')}<div style="flex:1;min-width:0"><h3>${esc(o.title)} <span class="dim">${o.year || ''}</span></h3>
        <p class="muted small" style="max-height:120px;overflow:auto">${esc(o.overview || '')}</p>${links(svc, o)}</div></div>
        <div id="af" style="margin-top:16px"><div class="empty"><span class="spin"></span></div></div></div>
      <div class="foot"><button class="btn primary" id="aAdd" disabled>Add</button><button class="btn" data-close>Cancel</button></div>`, { wide: true });
    try {
      const [qp, rf, lp] = await Promise.all([list(svc, '/qualityprofile'), list(svc, '/rootfolder'), movies ? Promise.resolve(null) : list(svc, '/languageprofile').catch(() => null)]);
      const pq = pref(k + 'qp', qp[0]?.id), prf = pref(k + 'rf', rf[0]?.path);
      $('#af', d.el).innerHTML = `<div class="row">
        <label class="f grow"><span>Quality profile</span><select class="inp" id="qp">${opts(qp.map((p) => [p.id, p.name]), pq)}</select></label>
        <label class="f grow"><span>Root folder</span><select class="inp" id="rf">${opts(rf.map((r) => [r.path, `${r.path} (${bytes(r.freeSpace)} free)`]), prf)}</select></label></div>
        <div class="row">${movies
          ? `<label class="f grow"><span>Minimum availability</span><select class="inp" id="av">${opts(MOVIE_AVAIL, pref('mavail', 'released'))}</select></label>`
          : `<label class="f grow"><span>Monitor</span><select class="inp" id="mon">${opts(MONITOR, pref('smon', 'all'))}</select></label>
             <label class="f grow"><span>Series type</span><select class="inp" id="ty">${opts(TYPES, o.seriesType || pref('stype', 'standard'))}</select></label>
             ${lp && lp.length ? `<label class="f grow"><span>Language profile</span><select class="inp" id="lp">${opts(lp.map((p) => [p.id, p.name]), pref('slp', lp[0].id))}</select></label>` : ''}`}</div>
        ${movies ? '' : `<label class="switch" style="margin-bottom:10px"><input type="checkbox" id="sf" ${pref('ssf', true) ? 'checked' : ''}><span>Season folders</span></label>`}
        <label class="switch"><input type="checkbox" id="sn" ${pref(k + 'sn', true) ? 'checked' : ''}><span>Start searching right away</span></label>`;
      $('#aAdd', d.el).disabled = false;
      $('#aAdd', d.el).onclick = async (e) => {
        const g = (id) => $('#' + id, d.el)?.value;
        const body = { ...o, qualityProfileId: Number(g('qp')), rootFolderPath: g('rf'), monitored: true };
        setPref(k + 'qp', body.qualityProfileId); setPref(k + 'rf', body.rootFolderPath); setPref(k + 'sn', $('#sn', d.el).checked);
        if (movies) {
          body.minimumAvailability = g('av'); setPref('mavail', g('av'));
          body.addOptions = { searchForMovie: $('#sn', d.el).checked, monitor: 'movieOnly' };
        } else {
          const mon = g('mon');
          Object.assign(body, { seriesType: g('ty'), seasonFolder: $('#sf', d.el).checked, monitored: mon !== 'none' });
          if (g('lp')) { body.languageProfileId = Number(g('lp')); setPref('slp', body.languageProfileId); }
          body.addOptions = { monitor: mon, searchForMissingEpisodes: $('#sn', d.el).checked, searchForCutoffUnmetEpisodes: false };
          setPref('smon', mon); setPref('stype', g('ty')); setPref('ssf', $('#sf', d.el).checked);
        }
        e.target.disabled = true;
        try {
          const added = await arr(svc, 'POST', movies ? '/movie' : '/series', body);
          toast(`Added ${o.title}`);
          delete A.cache[svc + ':' + srv().id];
          d.close();
          movies ? movieDetail(added) : seriesDetail(added);
        } catch (x) { toast(x.message, 'bad'); e.target.disabled = false; }
      };
    } catch (e) { $('#af', d.el).innerHTML = `<div class="err">${esc(e.message)}</div>`; }
  }
  function links(svc, o) {
    const l = [];
    if (o.imdbId) l.push(['IMDb', 'https://www.imdb.com/title/' + o.imdbId]);
    if (o.tmdbId) l.push(['TMDb', `https://www.themoviedb.org/${svc === 'radarr' ? 'movie' : 'tv'}/${o.tmdbId}`]);
    if (o.tvdbId) l.push(['TVDb', 'https://thetvdb.com/?tab=series&id=' + o.tvdbId]);
    if (o.youTubeTrailerId) l.push(['Trailer', 'https://www.youtube.com/watch?v=' + o.youTubeTrailerId]);
    return l.length ? `<div class="row" style="gap:6px">${l.map(([n, u]) => `<a class="btn sm" href="${esc(u)}" target="_blank" rel="noopener noreferrer">${n}</a>`).join('')}</div>` : '';
  }
  const ratings = (o) => {
    const r = o.ratings || {};
    const parts = [];
    if (r.imdb?.value) parts.push('IMDb ' + r.imdb.value);
    if (r.tmdb?.value) parts.push('TMDb ' + r.tmdb.value);
    if (r.rottenTomatoes?.value) parts.push('RT ' + r.rottenTomatoes.value + '%');
    if (r.metacritic?.value) parts.push('Metacritic ' + r.metacritic.value);
    if (!parts.length && r.value) parts.push('★ ' + r.value + (r.votes ? ` (${r.votes} votes)` : ''));
    return parts.join(' · ');
  };
  const command = (svc, body) => arr(svc, 'POST', '/command', body);

  // ---------------------------------------------------------------- Movie detail
  async function movieDetail(m0) {
    const svc = 'radarr';
    let m = m0;
    const d = dialog('<div class="body"><div class="empty"><span class="spin"></span></div></div>', { wide: true });
    const draw = () => {
      const fan = cover(svc, m, 'fanart');
      const f = m.movieFile;
      d.el.innerHTML = `<div class="body">${fan.length ? `<div class="ad-hero" style="background-image:url('${fan[0].replace(/'/g, '%27')}')"></div>` : ''}
        <div class="ad-det ${fan.length ? '' : 'flat'}">${img(cover(svc, m, 'poster', false))}<div style="flex:1;min-width:0">
          <h3>${esc(m.title)} <span class="dim">${m.year || ''}</span></h3>
          <div class="small muted">${[m.certification, m.runtime ? m.runtime + ' min' : '', (m.genres || []).join(', '), m.studio].filter(Boolean).map(esc).join(' · ')}</div>
          <div class="small" style="margin-top:6px">${esc(ratings(m))}</div>
          <p style="margin:12px 0">${esc(m.overview || '')}</p>
          <div class="ad-facts">
            <span>Status</span><span><span class="pill ${movieState(m) === 'ok' ? 'ok' : movieState(m) === 'miss' ? 'bad' : movieState(m) === 'soon' ? 'accent' : ''}">${m.hasFile ? 'Downloaded' : m.isAvailable === false ? 'Not released yet' : 'Missing'}</span> ${m.monitored ? 'Monitored' : 'Unmonitored'}</span>
            ${m.inCinemas ? `<span>In cinemas</span><span>${day(m.inCinemas)}</span>` : ''}${m.digitalRelease ? `<span>Digital</span><span>${day(m.digitalRelease)}</span>` : ''}${m.physicalRelease ? `<span>Physical</span><span>${day(m.physicalRelease)}</span>` : ''}
            <span>Path</span><span class="mono small">${esc(m.path || '')}</span>
            ${f ? `<span>File</span><span>${[esc(f.quality?.quality?.name || ''), bytes(f.size), f.relativePath ? `<span class="mono small">${esc(f.relativePath)}</span>` : ''].filter(Boolean).join(' · ')}</span>` : ''}
            <span>Minimum availability</span><span>${esc(m.minimumAvailability || '')}</span>
          </div>${links(svc, m)}</div></div></div>
        <div class="foot" style="flex-wrap:wrap"><button class="btn primary" id="ms">Search</button><button class="btn" id="mi">Interactive search</button><button class="btn" id="mm">${m.monitored ? 'Unmonitor' : 'Monitor'}</button><button class="btn danger" id="md">Delete…</button><div style="flex:1"></div><button class="btn" data-close>Close</button></div>`;
      $('#ms', d.el).onclick = async () => { try { await command(svc, { name: 'MoviesSearch', movieIds: [m.id] }); toast('Search started'); } catch (e) { toast(e.message, 'bad'); } };
      $('#mi', d.el).onclick = () => releases(svc, '/release?movieId=' + m.id, m.title);
      $('#mm', d.el).onclick = async () => { try { const cur = await arr(svc, 'GET', '/movie/' + m.id); cur.monitored = !cur.monitored; m = await arr(svc, 'PUT', '/movie/' + m.id, cur); delete A.cache[svc + ':' + srv().id]; draw(); } catch (e) { toast(e.message, 'bad'); } };
      $('#md', d.el).onclick = () => {
        const c = dialog(`<div class="body"><h3>Delete ${esc(m.title)}?</h3><label class="switch"><input type="checkbox" id="df"><span>Also delete the movie files from disk</span></label></div><div class="foot"><button class="btn primary danger" id="dg">Delete</button><button class="btn" data-close>Cancel</button></div>`);
        $('#dg', c.el).onclick = async () => { try { await arr(svc, 'DELETE', `/movie/${m.id}?deleteFiles=${$('#df', c.el).checked}&addImportExclusion=false`); toast('Deleted'); c.close(); d.close(); delete A.cache[svc + ':' + srv().id]; draw0(); } catch (e) { toast(e.message, 'bad'); } };
      };
    };
    try { m = await arr(svc, 'GET', '/movie/' + m0.id); } catch (e) { if (!m0.title) { d.el.innerHTML = `<div class="body"><div class="err">${esc(e.message)}</div></div>`; return; } }
    draw();
  }
  const draw0 = () => { if (A.el?.isConnected) draw(); };

  // ---------------------------------------------------------------- Series detail
  async function seriesDetail(s0) {
    const svc = 'sonarr';
    let s = s0, eps = [];
    const d = dialog('<div class="body"><div class="empty"><span class="spin"></span></div></div>', { wide: true });
    const save = async () => { s = await arr(svc, 'PUT', '/series/' + s.id, s); delete A.cache[svc + ':' + srv().id]; };
    const ep = (e) => `S${String(e.seasonNumber).padStart(2, '0')}E${String(e.episodeNumber).padStart(2, '0')}`;
    const open = new Set();
    const draw = () => {
      const fan = cover(svc, s, 'fanart');
      const seasons = [...(s.seasons || [])].sort((a, b) => b.seasonNumber - a.seasonNumber);
      d.el.innerHTML = `<div class="body">${fan.length ? `<div class="ad-hero" style="background-image:url('${fan[0].replace(/'/g, '%27')}')"></div>` : ''}
        <div class="ad-det ${fan.length ? '' : 'flat'}">${img(cover(svc, s, 'poster', false))}<div style="flex:1;min-width:0">
          <h3>${esc(s.title)} <span class="dim">${s.year || ''}</span></h3>
          <div class="small muted">${[s.network, s.status, s.runtime ? s.runtime + ' min' : '', (s.genres || []).join(', ')].filter(Boolean).map(esc).join(' · ')}</div>
          <div class="small" style="margin-top:6px">${esc(ratings(s))}</div>
          <p style="margin:12px 0">${esc(s.overview || '')}</p>
          <div class="ad-facts"><span>Episodes</span><span>${s.statistics?.episodeFileCount || 0} of ${s.statistics?.episodeCount || 0} · ${bytes(s.statistics?.sizeOnDisk)}</span>
            <span>Monitored</span><span>${s.monitored ? 'Yes' : 'No'}</span><span>Path</span><span class="mono small">${esc(s.path || '')}</span>
            ${s.nextAiring ? `<span>Next airing</span><span>${day(s.nextAiring)}</span>` : ''}</div>${links(svc, s)}</div></div>
        <h2 style="margin:20px 0 8px">Seasons</h2>
        <div class="ad-seasons">${seasons.map((se) => {
          const list = eps.filter((e) => e.seasonNumber === se.seasonNumber).sort((a, b) => b.episodeNumber - a.episodeNumber);
          const st = se.statistics || {};
          return `<details data-sn="${se.seasonNumber}" ${open.has(se.seasonNumber) ? 'open' : ''}><summary><b style="flex:1">${se.seasonNumber === 0 ? 'Specials' : 'Season ' + se.seasonNumber}</b><span class="small dim">${st.episodeFileCount || 0}/${st.episodeCount || st.totalEpisodeCount || 0}</span>
              <button class="btn sm" data-smon="${se.seasonNumber}">${se.monitored ? 'Monitored' : 'Unmonitored'}</button><button class="btn sm" data-ssearch="${se.seasonNumber}">Search</button><button class="btn sm" data-sint="${se.seasonNumber}">Interactive</button></summary>
            ${list.map((e) => `<div class="ad-ep"><span class="mono small dim">${ep(e)}</span><div class="grow"><div>${esc(e.title || '')}</div><div class="small dim">${e.airDateUtc ? day(e.airDateUtc) : 'TBA'}${e.hasFile ? ' · ' + esc(e.episodeFile?.quality?.quality?.name || 'Downloaded') : ''}</div></div>
              ${e.hasFile ? '<span class="pill ok">✓</span>' : e.airDateUtc && new Date(e.airDateUtc) < Date.now() && e.monitored ? '<span class="pill bad">Missing</span>' : ''}
              <button class="btn sm" data-emon="${e.id}">${e.monitored ? 'Monitored' : 'Unmonitored'}</button><button class="btn sm" data-esearch="${e.id}">Search</button><button class="btn sm" data-eint="${e.id}">Interactive</button></div>`).join('')}</details>`;
        }).join('')}</div></div>
        <div class="foot" style="flex-wrap:wrap"><button class="btn primary" id="ss">Search all missing</button><button class="btn" id="sm">${s.monitored ? 'Unmonitor' : 'Monitor'}</button><button class="btn danger" id="sd">Delete…</button><div style="flex:1"></div><button class="btn" data-close>Close</button></div>`;
      $$('details', d.el).forEach((x) => { x.ontoggle = () => { const n = Number(x.dataset.sn); x.open ? open.add(n) : open.delete(n); }; });
      const act = (sel, fn) => $$(sel, d.el).forEach((b) => { b.onclick = async (e) => { e.preventDefault(); e.stopPropagation(); try { await fn(b); } catch (x) { toast(x.message, 'bad'); } }; });
      act('[data-smon]', async (b) => { const se = s.seasons.find((x) => x.seasonNumber === Number(b.dataset.smon)); se.monitored = !se.monitored; await save(); draw(); });
      act('[data-ssearch]', async (b) => { await command(svc, { name: 'SeasonSearch', seriesId: s.id, seasonNumber: Number(b.dataset.ssearch) }); toast('Season search started'); });
      act('[data-sint]', async (b) => releases(svc, `/release?seriesId=${s.id}&seasonNumber=${b.dataset.sint}`, `${s.title} – season ${b.dataset.sint}`));
      act('[data-emon]', async (b) => { const e = eps.find((x) => x.id === Number(b.dataset.emon)); await arr(svc, 'PUT', '/episode/monitor', { episodeIds: [e.id], monitored: !e.monitored }); e.monitored = !e.monitored; draw(); });
      act('[data-esearch]', async (b) => { await command(svc, { name: 'EpisodeSearch', episodeIds: [Number(b.dataset.esearch)] }); toast('Episode search started'); });
      act('[data-eint]', async (b) => { const e = eps.find((x) => x.id === Number(b.dataset.eint)); releases(svc, '/release?episodeId=' + e.id, `${s.title} ${ep(e)}`); });
      act('#ss', async () => { await command(svc, { name: 'SeriesSearch', seriesId: s.id }); toast('Search started'); });
      act('#sm', async () => { s.monitored = !s.monitored; await save(); draw(); });
      act('#sd', async () => {
        const c = dialog(`<div class="body"><h3>Delete ${esc(s.title)}?</h3><label class="switch"><input type="checkbox" id="df"><span>Also delete the episode files from disk</span></label></div><div class="foot"><button class="btn primary danger" id="dg">Delete</button><button class="btn" data-close>Cancel</button></div>`);
        $('#dg', c.el).onclick = async () => { try { await arr(svc, 'DELETE', `/series/${s.id}?deleteFiles=${$('#df', c.el).checked}`); toast('Deleted'); c.close(); d.close(); delete A.cache[svc + ':' + srv().id]; draw0(); } catch (e) { toast(e.message, 'bad'); } };
      });
    };
    try { [s, eps] = await Promise.all([arr(svc, 'GET', '/series/' + s0.id), list(svc, '/episode?includeEpisodeFile=true&seriesId=' + s0.id)]); }
    catch (e) { d.el.innerHTML = `<div class="body"><div class="err">${esc(e.message)}</div></div>`; return; }
    const latest = Math.max(0, ...(s.seasons || []).map((x) => x.seasonNumber));
    open.add(latest);
    draw();
  }

  // ---------------------------------------------------------------- Interactive search
  async function releases(svc, path, title) {
    const d = dialog(`<div class="body"><h3>Interactive search</h3><p class="muted">${esc(title)}</p><div id="rl"><div class="empty"><span class="spin"></span> Searching indexers… this can take a minute.</div></div></div><div class="foot"><label class="switch" style="margin-right:auto"><input type="checkbox" id="rj" checked><span>Show rejected</span></label><button class="btn" data-close>Close</button></div>`, { wide: true });
    let all;
    try { all = await arr(svc, 'GET', path); } catch (e) { $('#rl', d.el).innerHTML = `<div class="err">${esc(e.message)}</div>`; return; }
    all = (Array.isArray(all) ? all : []).map((o, i) => ({ ...o, _rank: i }));
    const paint = () => {
      const showRej = $('#rj', d.el).checked;
      const v = all.filter((o) => showRej || !o.rejected).sort((a, b) => (a.rejected ? 1 : 0) - (b.rejected ? 1 : 0) || a._rank - b._rank);
      $('#rl', d.el).innerHTML = v.length ? `<table class="t"><tr><th>Release</th><th>Quality</th><th class="num">Size</th><th class="num">Age</th><th class="num">Peers</th><th></th></tr>${v.map((o) => `<tr class="${o.rejected ? 'rel-rej' : ''}">
        <td><div style="word-break:break-all">${esc(o.title)}</div><div class="small dim">${esc(o.indexer || '')} · ${esc(o.protocol || '')}${(o.languages || []).length ? ' · ' + esc(o.languages.map((l) => l.name).join(', ')) : ''}${o.customFormatScore ? ' · CF ' + o.customFormatScore : ''}</div>
          ${o.rejected ? `<div class="small" style="color:var(--bad)">${esc((o.rejections || []).join(' · '))}</div>` : ''}</td>
        <td class="small">${esc(o.quality?.quality?.name || '')}</td><td class="num small">${bytes(o.size)}</td><td class="num small">${age(o.publishDate)}</td>
        <td class="num small">${o.protocol === 'torrent' ? `${o.seeders ?? '?'}/${o.leechers ?? '?'}` : ''}</td>
        <td class="num"><button class="btn sm ${o.rejected ? '' : 'primary'}" data-g="${o._rank}">Grab</button></td></tr>`).join('')}</table>` : '<div class="empty">No releases found.</div>';
      $$('[data-g]', d.el).forEach((b) => {
        b.onclick = async () => {
          const o = all[b.dataset.g];
          if (o.rejected && !(await confirmBox('Grab a rejected release?', esc((o.rejections || []).join(' · ')) + `<br><br>${SVC[svc]} rejected this release. Grab it anyway?`, 'Grab'))) return;
          b.disabled = true;
          try { await arr(svc, 'POST', '/release', { guid: o.guid, indexerId: o.indexerId }); toast('Sent to the download client'); b.textContent = 'Sent'; } catch (e) { toast(e.message, 'bad'); b.disabled = false; }
        };
      });
    };
    $('#rj', d.el).onchange = paint;
    paint();
  }

  // ---------------------------------------------------------------- Indexers (Prowlarr)
  const CATS = [['', 'All'], ['2000', 'Movies'], ['5000', 'TV'], ['3000', 'Music'], ['7000', 'Books'], ['4000', 'PC/Software'], ['5070', 'Anime']];
  async function tabIndexers(body) {
    if (needs(body, 'prowlarr')) return;
    let cat = pref('pcat', ''), proto = pref('pproto', 'torrent'), sort = pref('psort', 'seeders'), chosen = pref('pidx', []), results = A.presults || [];
    body.innerHTML = `<div class="ad-bar"><input class="inp" id="pq" placeholder="Search all indexers" value="${esc(A.pq || '')}"><button class="btn primary" id="pg">Search</button></div>
      <div class="ad-bar"><select class="inp" id="pc" style="flex:0 0 auto;width:auto;min-width:0">${opts(CATS, cat)}</select>
        <select class="inp" id="pp" style="flex:0 0 auto;width:auto;min-width:0">${opts([['', 'Torrents and Usenet'], ['torrent', 'Torrents only'], ['usenet', 'Usenet only']], proto)}</select>
        <select class="inp" id="ps" style="flex:0 0 auto;width:auto;min-width:0">${opts([['seeders', 'Most seeders'], ['size', 'Largest'], ['age', 'Newest'], ['grabs', 'Most grabs']], sort)}</select>
        <button class="btn" id="pi">Indexers…</button><span class="small muted" id="pn"></span></div><div id="pr"></div>`;
    let indexers = [];
    list('prowlarr', '/indexer').then((a) => { indexers = a.filter((i) => i.enable); label(); }).catch(() => {});
    const label = () => { $('#pn', body).textContent = chosen.length ? `${chosen.length} of ${indexers.length} indexers` : `all ${indexers.length || ''} indexers`; };
    const paint = () => {
      let v = results.filter((o) => !proto || o.protocol === proto);
      v = v.sort(sort === 'size' ? (a, b) => b.size - a.size : sort === 'age' ? (a, b) => new Date(b.publishDate) - new Date(a.publishDate) : sort === 'grabs' ? (a, b) => (b.grabs || 0) - (a.grabs || 0) : (a, b) => (b.seeders || 0) - (a.seeders || 0));
      $('#pr', body).innerHTML = !results.length ? '' : v.length ? `<div class="muted small" style="margin-bottom:8px">${v.length} results</div><div class="card" style="padding:4px 8px"><table class="t"><tr><th>Title</th><th>Indexer</th><th class="num">Size</th><th class="num">Peers</th><th class="num">Age</th><th class="num">Grabs</th></tr>${v.map((o, i) => `<tr data-r="${i}" style="cursor:pointer">
        <td style="word-break:break-word">${esc(o.title)}<div class="small dim">${esc((o.categories || []).map((c) => c.name).slice(0, 2).join(', '))}</div></td><td class="small">${esc(o.indexer)}</td><td class="num small">${bytes(o.size)}</td>
        <td class="num small">${o.protocol === 'torrent' ? `<span style="color:var(--ok)">${o.seeders ?? 0}</span>/${o.leechers ?? 0}` : 'usenet'}</td><td class="num small">${age(o.publishDate)}</td><td class="num small">${o.grabs ?? ''}</td></tr>`).join('')}</table></div>` : '<div class="empty">No results with these filters.</div>';
      $$('[data-r]', body).forEach((tr) => { tr.onclick = () => result(v[tr.dataset.r]); });
    };
    const run = async () => {
      const t = $('#pq', body).value.trim();
      A.pq = t;
      if (!t) return;
      let p = '/search?type=search&limit=100&offset=0&query=' + encodeURIComponent(t);
      if (cat) p += '&categories=' + cat;
      for (const id of chosen) p += '&indexerIds=' + id;
      $('#pr', body).innerHTML = '<div class="empty"><span class="spin"></span> Searching indexers…</div>';
      try { results = A.presults = await list('prowlarr', p); paint(); } catch (e) { $('#pr', body).innerHTML = `<div class="err">${esc(e.message)}</div>`; }
    };
    const result = (o) => {
      const link = o.magnetUrl || o.downloadUrl || '';
      const d = dialog(`<div class="body"><h3 style="word-break:break-word">${esc(o.title)}</h3><div class="ad-facts"><span>Indexer</span><span>${esc(o.indexer)}</span><span>Size</span><span>${bytes(o.size)}</span>${o.protocol === 'torrent' ? `<span>Seeders / leechers</span><span>${o.seeders ?? '?'} / ${o.leechers ?? '?'}</span>` : ''}<span>Published</span><span>${day(o.publishDate)}</span></div></div>
        <div class="foot" style="flex-wrap:wrap"><button class="btn primary" id="rs">Send to download client</button>${o.magnetUrl ? `<a class="btn" href="${esc(o.magnetUrl)}">Open magnet</a>` : ''}${link ? '<button class="btn" id="rc">Copy link</button>' : ''}${o.infoUrl ? `<a class="btn" href="${esc(o.infoUrl)}" target="_blank" rel="noopener noreferrer">Indexer page</a>` : ''}<button class="btn" data-close>Close</button></div>`);
      $('#rs', d.el).onclick = async (e) => { e.target.disabled = true; try { await arr('prowlarr', 'POST', '/search', { guid: o.guid, indexerId: o.indexerId }); toast('Sent to the download client'); d.close(); } catch (x) { toast(x.message, 'bad'); e.target.disabled = false; } };
      if ($('#rc', d.el)) $('#rc', d.el).onclick = () => navigator.clipboard?.writeText(link).then(() => toast('Copied'));
    };
    $('#pg', body).onclick = run;
    $('#pq', body).onkeydown = (e) => { if (e.key === 'Enter') run(); };
    $('#pc', body).onchange = (e) => { cat = e.target.value; setPref('pcat', cat); if (A.pq) run(); };
    $('#pp', body).onchange = (e) => { proto = e.target.value; setPref('pproto', proto); paint(); };
    $('#ps', body).onchange = (e) => { sort = e.target.value; setPref('psort', sort); paint(); };
    $('#pi', body).onclick = () => {
      const d = dialog(`<div class="body"><h3>Indexers</h3><p class="muted small">Search these indexers (none ticked = all).</p>${indexers.map((i) => `<label class="switch" style="margin:6px 0"><input type="checkbox" value="${i.id}" ${chosen.includes(i.id) ? 'checked' : ''}><span>${esc(i.name)} <span class="dim small">${esc(i.protocol)}</span></span></label>`).join('') || '<div class="empty">No indexers</div>'}</div><div class="foot"><button class="btn primary" id="io">Done</button><button class="btn" id="ia">All</button></div>`);
      $('#io', d.el).onclick = () => { chosen = $$('input:checked', d.el).map((c) => Number(c.value)); setPref('pidx', chosen); label(); d.close(); };
      $('#ia', d.el).onclick = () => { chosen = []; setPref('pidx', chosen); label(); d.close(); };
    };
    label();
    paint();
    setTimeout(() => $('#pq', body).focus(), 0);
  }

  // ---------------------------------------------------------------- Settings & nzb360 import
  function tabSettings(body) {
    const servers = JSON.parse(JSON.stringify(A.servers));
    let cur = servers.find((s) => s.id === A.sid) || servers[0];
    const paint = () => {
      body.innerHTML = `
        <div class="ad-bar">${servers.map((s) => `<button class="ad-chip ${s === cur ? 'on' : ''}" data-s="${servers.indexOf(s)}">${esc(s.name)}</button>`).join('')}<button class="ad-chip" id="sadd">+ Add server</button></div>
        ${cur ? `<div class="card"><label class="f"><span>Server name</span><input class="inp" id="sn" value="${esc(cur.name)}"></label>
          ${['radarr', 'sonarr', 'prowlarr'].map((svc) => { const c = cur[svc] || {}; return `<h2 style="margin-top:18px">${SVC[svc]}</h2>
            <div class="row"><label class="f grow"><span>Address (with URL base, if any)</span><input class="inp" data-k="${svc}.url" value="${esc(c.url || '')}" placeholder="http://192.168.1.71:${svc === 'radarr' ? 7878 : svc === 'sonarr' ? 8989 : 9696}"></label>
              <label class="f grow"><span>API key</span><input class="inp" data-k="${svc}.key" type="password" placeholder="${c.keyHint ? '…' + esc(c.keyHint) + ' (saved, leave empty to keep)' : 'Settings → General → API Key'}" autocomplete="off"></label></div>
            <div class="row"><label class="f grow"><span>Basic auth user (optional)</span><input class="inp" data-k="${svc}.user" value="${esc(c.user || '')}" autocomplete="off"></label>
              <label class="f grow"><span>Basic auth password</span><input class="inp" data-k="${svc}.pass" type="password" placeholder="${c.passSet ? '(saved)' : ''}" autocomplete="new-password"></label></div>
            <div class="row"><label class="switch"><input type="checkbox" data-k="${svc}.selfSigned" ${c.selfSigned ? 'checked' : ''}><span>Allow a self-signed certificate</span></label><div style="flex:1"></div><span class="small" data-res="${svc}"></span><button class="btn sm" data-test="${svc}">Test</button></div>`; }).join('')}
          <div class="row" style="margin-top:18px"><button class="btn primary" id="ssave">Save</button>${servers.length > 1 || cur.id ? '<button class="btn danger" id="sdel">Delete server</button>' : ''}</div></div>` : '<div class="empty">No servers yet. Add one, or import an nzb360 backup.</div>'}
        <h2>Import an nzb360 backup</h2>
        <div class="card"><p class="muted small" style="margin-top:0">Pick the backup file from nzb360 (Settings → Backup). It is read here in your browser: JSON, Android settings, zip, gzip, base64 and nzb360's own format. You then choose which connections to use.</p>
          <label class="btn"><input type="file" id="imp" class="hidden">Choose backup file…</label></div>`;
      $$('[data-s]', body).forEach((b) => { b.onclick = () => { collect(); cur = servers[b.dataset.s]; paint(); }; });
      $('#sadd', body).onclick = () => { collect(); cur = { id: '', name: 'Server ' + (servers.length + 1) }; servers.push(cur); paint(); };
      if (cur) {
        $('#ssave', body).onclick = save;
        if ($('#sdel', body)) $('#sdel', body).onclick = async () => { if (!(await confirmBox('Delete ' + esc(cur.name) + '?', 'Its Radarr, Sonarr and Prowlarr connections are removed from the hub.', 'Delete', true))) return; servers.splice(servers.indexOf(cur), 1); cur = servers[0]; await persist(); };
        $$('[data-test]', body).forEach((b) => { b.onclick = () => test(b.dataset.test); });
      }
      $('#imp', body).onchange = (e) => importFile(e.target.files[0]);
    };
    // copy form fields into cur
    const collect = () => {
      if (!cur || !$('#sn', body)) return;
      cur.name = $('#sn', body).value.trim() || 'Server';
      for (const svc of ['radarr', 'sonarr', 'prowlarr']) {
        const v = (k) => $(`[data-k="${svc}.${k}"]`, body);
        const c = cur[svc] || {};
        const url = v('url').value.trim();
        if (!url) { delete cur[svc]; continue; }
        cur[svc] = { ...c, url, user: v('user').value.trim(), selfSigned: v('selfSigned').checked, key: v('key').value.trim() || c.key || '', pass: v('pass').value || c.pass || '' };
      }
    };
    const payload = () => servers.map((s) => {
      const o = { id: s.id, name: s.name };
      for (const svc of ['radarr', 'sonarr', 'prowlarr']) if (s[svc]?.url) o[svc] = { url: s[svc].url, key: s[svc].key || '', user: s[svc].user || '', pass: s[svc].pass || '', selfSigned: !!s[svc].selfSigned };
      return o;
    });
    const persist = async () => {
      try {
        const name = cur?.name;
        A.servers = (await api('PUT', '/api/arrdeck/servers', payload())).servers;
        const again = A.servers.find((s) => s.name === name) || A.servers[0];
        A.sid = again?.id || null; setPref('sid', A.sid);
        A.cache = {};
        toast('Saved');
        draw();
      } catch (e) { toast(e.message, 'bad'); }
    };
    const save = () => { collect(); persist(); };
    const test = async (svc) => {
      collect();
      const c = cur[svc];
      const out = $(`[data-res="${svc}"]`, body);
      if (!c?.url) { out.innerHTML = '<span class="pill">Not set</span>'; return; }
      out.innerHTML = '<span class="spin"></span>';
      try {
        const r = await api('POST', '/api/arrdeck/test', { server: cur.id, svc, conn: { url: c.url, key: c.key || '', user: c.user || '', pass: c.pass || '', selfSigned: !!c.selfSigned } });
        out.innerHTML = r.ok ? `<span class="pill ok">OK</span> ${esc(r.app || SVC[svc])} ${esc(r.version || '')}` : `<span class="pill bad">Failed</span> ${esc(r.error)}`;
      } catch (e) { out.innerHTML = `<span class="pill bad">Failed</span> ${esc(e.message)}`; }
    };
    const importFile = async (file) => {
      if (!file) return;
      let r;
      try { r = await window.ArrDeckImport.parse(new Uint8Array(await file.arrayBuffer())); } catch (e) { return toast('Could not read the backup: ' + e.message, 'bad'); }
      if (!r.found.length) {
        dialog(`<div class="body"><h3>No connections found</h3><p class="muted">No Radarr, Sonarr or Prowlarr address with an API key was found in this file.</p>${r.keys.length ? `<details><summary class="small muted">Setting names in the file (no values)</summary><pre class="log">${esc(r.keys.slice(0, 200).join('\n'))}</pre></details>` : ''}</div><div class="foot"><button class="btn" data-close>Close</button></div>`);
        return;
      }
      const by = (svc) => r.found.filter((f) => f.svc === svc);
      const d = dialog(`<div class="body"><h3>Import from nzb360</h3><p class="muted small">Pick one connection per app. Keys are shown by their last 4 characters.</p>
        ${['radarr', 'sonarr', 'prowlarr'].map((svc) => by(svc).length ? `<h2 style="margin:14px 0 6px">${SVC[svc]}</h2>${by(svc).map((f, i) => `<label class="radio" style="margin:6px 0;display:flex"><input type="radio" name="${svc}" value="${i}" ${i === 0 ? 'checked' : ''}><span class="mono small">${esc(f.url)}${f.local ? ' (local)' : ''} · key …${esc(f.key.slice(-4))}</span></label>`).join('')}<label class="radio" style="margin:6px 0;display:flex"><input type="radio" name="${svc}" value="-1"><span class="small">Don't import</span></label>` : '').join('')}
        <label class="f" style="margin-top:14px"><span>Import into</span><select class="inp" id="into">${cur ? `<option value="cur">${esc(cur.name)} (replaces its connections)</option>` : ''}<option value="new">A new server</option></select></label></div>
        <div class="foot"><button class="btn primary" id="igo">Import and test</button><button class="btn" data-close>Cancel</button></div>`);
      $('#igo', d.el).onclick = async () => {
        collect();
        let target = cur;
        if (!cur || $('#into', d.el).value === 'new') { target = { id: '', name: 'nzb360' + (servers.some((s) => s.name === 'nzb360') ? ' ' + (servers.length + 1) : '') }; servers.push(target); }
        for (const svc of ['radarr', 'sonarr', 'prowlarr']) {
          const pick = $(`input[name=${svc}]:checked`, d.el);
          if (!pick || pick.value === '-1') continue;
          const f = by(svc)[Number(pick.value)];
          target[svc] = { url: f.url, key: f.key, user: f.user, pass: f.pass, selfSigned: false };
        }
        cur = target;
        d.close();
        paint();
        for (const svc of ['radarr', 'sonarr', 'prowlarr']) if (cur[svc]) test(svc);
        toast('Imported: check the tests, then Save');
      };
    };
    paint();
  }

  window.ArrDeck = { mount };
})();
