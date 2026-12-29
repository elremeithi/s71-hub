'use strict';
// ArrDeck web: Radarr, Sonarr, Prowlarr, Bazarr and Mangarr in the hub. Every call goes through the hub
// (/api/arrdeck/s/<server>/<service>/...), which adds the API keys; the browser never sees them.
window.ArrDeck = (function start() {
  const $ = (s, el = document) => el.querySelector(s);
  const $$ = (s, el = document) => [...el.querySelectorAll(s)];
  const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
  const bytes = (n) => { n = Number(n) || 0; const u = ['B', 'KB', 'MB', 'GB', 'TB']; let i = 0; while (n >= 1024 && i < 4) { n /= 1024; i++; } return (i ? n.toFixed(n < 10 ? 1 : 0) : n) + ' ' + u[i]; };
  const day = (t) => (t ? new Date(t).toLocaleDateString(undefined, { dateStyle: 'medium' }) : '');
  const age = (t) => { if (!t) return ''; const d = (Date.now() - new Date(t)) / 864e5; return d < 1 ? Math.max(1, Math.round(d * 24)) + ' h' : Math.round(d) + ' d'; };
  // A fresh closure keeps late responses, dialogs and caches on their original server.
  function activate(el, servers, person, sid, tab) {
    retired = true;
    setPref('sid', sid);
    start().show(el, servers, person, sid, tab);
  }
  let retired = false;
  const api = async (...args) => {
    if (retired) throw new Error('Server changed');
    const result = await window.hubApi(...args);
    if (retired) throw new Error('Server changed');
    return result;
  };
  const toast = (...a) => !retired && window.hubToast(...a);
  const dialog = (...a) => !retired && window.hubDialog(...a);
  const confirmBox = (...a) => !retired && window.hubConfirm(...a);
  const prefKey = k => ['sid','tab'].includes(k) ? 'arrdeck.' + k : 'arrdeck.server.' + encodeURIComponent(A.sid) + '.' + k;
  const pref = (k, d) => { try { const v = localStorage.getItem(prefKey(k)); return v == null ? d : JSON.parse(v); } catch { return d; } };
  const setPref = (k, v) => { try { localStorage.setItem(prefKey(k), JSON.stringify(v)); } catch { /* Private browsing can disable preferences. */ } };
  const SVC = { radarr: 'Radarr', sonarr: 'Sonarr', prowlarr: 'Prowlarr', bazarr: 'Bazarr', mangarr: 'Mangarr', mangaharbor: 'MangaHarbor' };
  const VER = (svc) => (svc === 'prowlarr' || svc === 'mangarr' ? 'v1' : 'v3');

  // person: somebody the owner opened ArrDeck to. They look, add and search; the hub refuses the rest (people_shared.go).
  const A = { servers: [], person: false, sid: pref('sid', null), tab: pref('tab', 'search'), el: null, cache: {} };
  const srv = () => A.servers.find((s) => s.id === A.sid) || A.servers[0];
  const has = (svc) => !!srv()?.[svc];
  const B = window.ArrDeckBase || '';
  const base = (svc) => `${B}/api/arrdeck/s/${encodeURIComponent(srv().id)}/${svc}/`;
  async function arr(svc, method, path, body) {
    if (!has(svc)) throw new Error(`Set up ${SVC[svc]} in ArrDeck settings first`);
    const r = await api(method, base(svc) + 'api/' + VER(svc) + path, body);
    return r;
  }
  const list = async (svc, path) => { const r = await arr(svc, 'GET', path); return Array.isArray(r) ? r : r?.records || []; };

  // Poster/fanart: the server's own resized copy through the hub first, then the remote (TMDb/TVDb) image.
  function cover(svc, item, type = 'poster', small = true) {
    if (svc === 'mangarr') { const u = item.coverUrl || item.metadata?.coverUrl || ''; return /^https?:/.test(u) ? [u] : /^\/?api\//.test(u) && has(svc) ? [base(svc) + u.replace(/^\//, '')] : []; }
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
    try { const r = await api('GET', '/api/arrdeck/servers'); A.servers = r.servers; A.person = !!r.person; } catch (e) { el.innerHTML = `<div class="err">${esc(e.message)}</div>`; return; }
    if (A.person && !srv()) { el.innerHTML = '<div class="empty">There are no movies or shows here yet. Ask the owner of this RaidPilot to set up Radarr or Sonarr in ArrDeck.</div>'; return; }
    if (A.person && !['search', 'movies', 'shows'].includes(A.tab)) A.tab = 'search';
    if (!srv()) A.tab = 'settings';
    else A.sid = srv().id;
    draw();
  }
  function draw() {
    if (retired) return;
    const s = srv();
    const tabs = [['search', 'Search'], ['movies', 'Movies'], ['shows', 'Shows'], ['manga', 'Manga'], ['indexers', 'Indexers'], ['subtitles', 'Bazarr'], ['settings', 'Settings']].slice(0, A.person ? 3 : undefined);
    A.el.innerHTML = `
      <div class="arr-top"><h1>ArrDeck</h1>
        <div class="arr-tabs">${tabs.map(([k, l]) => `<button class="${A.tab === k ? 'on' : ''}" data-tab="${k}">${l}</button>`).join('')}</div>
        <div style="flex:1"></div>
        ${A.tab === 'settings' ? '' : A.servers.length > 1 ? `<select class="inp" id="arrSrv" aria-label="Active server" style="width:auto;max-width:100%">${A.servers.map((x) => `<option value="${esc(x.id)}" ${x.id === s?.id ? 'selected' : ''}>${A.servers.indexOf(x)+1} · ${esc(x.name)}</option>`).join('')}</select>` : s ? `<span class="pill">${esc(s.name)}</span>` : ''}
      </div><div id="arrBody"></div>`;
    $$('[data-tab]', A.el).forEach((b) => { b.onclick = () => { A.tab = b.dataset.tab; setPref('tab', A.tab); draw(); }; });
    const sel = $('#arrSrv', A.el);
    if (sel) sel.onchange = () => { activate(A.el, A.servers, A.person, sel.value, A.tab); };
    const body = $('#arrBody', A.el);
    ({ search: tabSearch, movies: (b) => tabLibrary(b, 'radarr'), shows: (b) => tabLibrary(b, 'sonarr'), manga: tabManga, indexers: tabIndexers, subtitles: tabSubtitles, settings: tabSettings })[A.tab](body);
  }
  const needs = (body, svc) => { if (has(svc)) return false; if (A.person) { body.innerHTML = `<div class="empty">${SVC[svc]} isn't set up here. Ask the owner of this RaidPilot.</div>`; return true; } body.innerHTML = `<div class="empty">${SVC[svc]} is not set up for this server. <a href="#" data-go-settings>Open settings</a></div>`; $('[data-go-settings]', body).onclick = (e) => { e.preventDefault(); A.tab = 'settings'; draw(); }; return true; };

  // ---------------------------------------------------------------- Search (Radarr + Sonarr lookup)
  function tabSearch(body) {
    body.innerHTML = `<div class="arr-bar"><input class="inp" id="q" placeholder="Search movies and shows" value="${esc(A.lastQ || '')}"><button class="btn primary" id="go">Search</button></div><div id="res" class="arr-list"></div>`;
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
      if (has('mangarr')) jobs.push(MGX().lookup(term).then((r) => r.results));
      if (!jobs.length) { res.innerHTML = '<div class="empty">Set up Radarr, Sonarr or Mangarr in Settings first.</div>'; return; }
      const got = await Promise.allSettled(jobs);
      const lists = got.filter((g) => g.status === 'fulfilled').map((g) => g.value);
      const mixed = [];
      for (let i = 0; i < Math.max(0, ...lists.map((l) => l.length)); i++) for (const l of lists) if (l[i]) mixed.push(l[i]);
      const errs = got.filter((g) => g.status === 'rejected').map((g) => g.reason.message);
      res.innerHTML = errs.map((e) => `<div class="err">${esc(e)}</div>`).join('') + (mixed.length ? mixed.map((o, i) => row(o, i)).join('') : '<div class="empty">Nothing found.</div>');
      $$('[data-i]', res).forEach((r) => { r.onclick = () => openItem(mixed[r.dataset.i]._svc, mixed[r.dataset.i]); });
    };
    const row = (o, i) => `<div class="it" data-i="${i}">${img(cover(o._svc, o)) || '<div class="noimg"></div>'}<div class="grow"><div class="t"><span class="arr-kind ${o._svc === 'radarr' ? 'movie' : o._svc === 'mangarr' ? 'manga' : 'show'}"></span><b>${esc(o.title)}</b> <span class="dim">${o.year || ''}</span></div>
      <div class="small muted" style="display:-webkit-box;-webkit-line-clamp:2;-webkit-box-orient:vertical;overflow:hidden">${esc(o.overview || '')}</div>
      <div class="small dim">${o.id || o.existingSeriesId ? '<span class="pill ok">In library</span> ' : ''}${o.ratings?.imdb?.value ? 'IMDb ' + o.ratings.imdb.value + ' · ' : o.ratings?.value ? '★ ' + o.ratings.value + ' · ' : ''}${esc((o.genres || []).slice(0, 3).join(', '))}${o.network ? ' · ' + esc(o.network) : ''}</div></div></div>`;
    $('#go', body).onclick = run;
    q.onkeydown = (e) => { if (e.key === 'Enter') run(); };
    if (A.lastQ) run();
    setTimeout(() => q.focus({ preventScroll: true }), 0);
  }
  function openItem(svc, o) {
    if (svc === 'mangarr') return o.existingSeriesId ? mangaDetail({ id: o.existingSeriesId }) : mangaAdd(o);
    if (o.id > 0) return svc === 'radarr' ? movieDetail(o) : seriesDetail(o);
    return addDialog(svc, o);
  }

  // ---------------------------------------------------------------- Library (movies / shows)
  function tabLibrary(body, svc) {
    if (needs(body, svc)) return;
    const movies = svc === 'radarr';
    const k = movies ? 'm' : 's';
    const mode = pref(k + 'mode', 'library');
    body.innerHTML = `<div class="arr-bar">
        <div class="arr-tabs">${[['library', 'Library'], ['upcoming', 'Upcoming'], ['queue', 'Queue'], ['add', 'Add']].map(([m, l]) => `<button class="${mode === m ? 'on' : ''}" data-mode="${m}">${l}</button>`).join('')}</div>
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
    el.innerHTML = `<div class="arr-bar"><input class="inp" id="lq" placeholder="Filter ${movies ? 'movies' : 'shows'}">
      ${['all', 'missing', 'downloaded', 'monitored', 'unmonitored'].map((x) => `<button class="arr-chip ${f === x ? 'on' : ''}" data-f="${x}">${x[0].toUpperCase() + x.slice(1)}</button>`).join('')}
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
      $('#lg', el).innerHTML = `<div class="muted small" style="margin-bottom:10px">${v.length} of ${items.length}</div>` + (v.length ? `<div class="arr-grid">${v.map((o) => `<div data-id="${o.id}"><div class="arr-poster">${img(cover(svc, o))}<div class="ph" ${cover(svc, o).length ? 'style="z-index:-1"' : ''}>${esc(o.title)}</div><div class="sb ${(movies ? movieState : showState)(o)}"></div></div>
        <div class="arr-cap">${esc(o.title)}<small>${o.year || ''}${movies ? (o.hasFile ? ' · ' + esc(o.movieFile?.quality?.quality?.name || '') : '') : ` · ${o.statistics?.episodeFileCount || 0}/${o.statistics?.episodeCount || 0} episodes`}</small></div></div>`).join('')}</div>` : '<div class="empty">Nothing here.</div>');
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
      el.innerHTML = a.length ? `<div class="arr-list">${a.map((o, i) => {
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
          <td class="num">${A.person ? '' : `<button class="btn sm" data-rm="${i}">Remove</button> <button class="btn sm danger" data-bl="${i}">Blocklist</button>`}</td></tr>`;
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
    el.innerHTML = `<div class="arr-bar"><input class="inp" id="aq" placeholder="Search ${movies ? 'TMDb for a movie' : 'TVDb for a show'}"><button class="btn primary" id="ag">Search</button></div><div id="ar" class="arr-list"></div>`;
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
    setTimeout(() => $('#aq', el).focus({ preventScroll: true }), 0);
  }

  // ---------------------------------------------------------------- Add
  const MOVIE_AVAIL = [['announced', 'Announced'], ['inCinemas', 'In cinemas'], ['released', 'Released']];
  const MONITOR = [['all', 'All episodes'], ['future', 'Future episodes'], ['missing', 'Missing episodes'], ['existing', 'Existing episodes'], ['firstSeason', 'First season'], ['latestSeason', 'Latest season'], ['pilot', 'Pilot episode'], ['none', 'None']];
  const TYPES = [['standard', 'Standard'], ['daily', 'Daily'], ['anime', 'Anime']];
  const opts = (list, cur) => list.map(([v, l]) => `<option value="${esc(v)}" ${String(v) === String(cur) ? 'selected' : ''}>${esc(l)}</option>`).join('');
  async function addDialog(svc, o) {
    const movies = svc === 'radarr';
    const k = movies ? 'm' : 's';
    const d = dialog(`<div class="body"><div class="arr-det">${img(cover(svc, o, 'poster', false), 'style="margin-top:0;width:120px"')}<div style="flex:1;min-width:0"><h3>${esc(o.title)} <span class="dim">${o.year || ''}</span></h3>
        <p class="muted small" style="max-height:120px;overflow:auto">${esc(o.overview || '')}</p>${links(svc, o)}</div></div>
        <div id="af" style="margin-top:16px"><div class="empty"><span class="spin"></span></div></div></div>
      <div class="foot"><button class="btn primary" id="aAdd" disabled>Add</button><button class="btn" data-close>Cancel</button></div>`, { wide: true });
    try {
      const [qp, rf, lp] = await Promise.all([list(svc, '/qualityprofile'), list(svc, '/rootfolder'), movies ? Promise.resolve(null) : list(svc, '/languageprofile').catch(() => null)]);
      const pq = pref(k + 'qp', qp[0]?.id), prf = pref(k + 'rf', rf[0]?.path);
      $('#af', d.el).innerHTML = `<div class="row">
        <label class="f grow"><span>Quality profile</span><select class="inp" id="qp">${opts(qp.map((p) => [p.id, p.name]), pq)}</select></label>
        <label class="f grow"><span>Root folder</span><select class="inp" id="rf">${opts(rf.map((r) => [r.path, r.freeSpace == null ? r.path : `${r.path} (${bytes(r.freeSpace)} free)`]), prf)}</select></label></div>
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
      d.el.innerHTML = `<div class="body">${fan.length ? `<div class="arr-hero" style="background-image:url('${fan[0].replace(/'/g, '%27')}')"></div>` : ''}
        <div class="arr-det ${fan.length ? '' : 'flat'}">${img(cover(svc, m, 'poster', false))}<div style="flex:1;min-width:0">
          <h3>${esc(m.title)} <span class="dim">${m.year || ''}</span></h3>
          <div class="small muted">${[m.certification, m.runtime ? m.runtime + ' min' : '', (m.genres || []).join(', '), m.studio].filter(Boolean).map(esc).join(' · ')}</div>
          <div class="small" style="margin-top:6px">${esc(ratings(m))}</div>
          <p style="margin:12px 0">${esc(m.overview || '')}</p>
          <div class="arr-facts">
            <span>Status</span><span><span class="pill ${movieState(m) === 'ok' ? 'ok' : movieState(m) === 'miss' ? 'bad' : movieState(m) === 'soon' ? 'accent' : ''}">${m.hasFile ? 'Downloaded' : m.isAvailable === false ? 'Not released yet' : 'Missing'}</span> ${m.monitored ? 'Monitored' : 'Unmonitored'}</span>
            ${m.inCinemas ? `<span>In cinemas</span><span>${day(m.inCinemas)}</span>` : ''}${m.digitalRelease ? `<span>Digital</span><span>${day(m.digitalRelease)}</span>` : ''}${m.physicalRelease ? `<span>Physical</span><span>${day(m.physicalRelease)}</span>` : ''}
            ${m.path ? `<span>Path</span><span class="mono small">${esc(m.path)}</span>` : ''}
            ${f ? `<span>File</span><span>${[esc(f.quality?.quality?.name || ''), bytes(f.size), f.relativePath ? `<span class="mono small">${esc(f.relativePath)}</span>` : ''].filter(Boolean).join(' · ')}</span>` : ''}
            <span>Minimum availability</span><span>${esc(m.minimumAvailability || '')}</span>
          </div>${links(svc, m)}</div></div></div>
        <div class="foot" style="flex-wrap:wrap"><button class="btn primary" id="ms">Search</button>${A.person ? '' : `<button class="btn" id="mi">Interactive search</button><button class="btn" id="mm">${m.monitored ? 'Unmonitor' : 'Monitor'}</button><button class="btn danger" id="md">Delete…</button>`}<div style="flex:1"></div><button class="btn" data-close>Close</button></div>`;
      $('#ms', d.el).onclick = async () => { try { await command(svc, { name: 'MoviesSearch', movieIds: [m.id] }); toast('Search started'); } catch (e) { toast(e.message, 'bad'); } };
      if (A.person) return;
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
      d.el.innerHTML = `<div class="body">${fan.length ? `<div class="arr-hero" style="background-image:url('${fan[0].replace(/'/g, '%27')}')"></div>` : ''}
        <div class="arr-det ${fan.length ? '' : 'flat'}">${img(cover(svc, s, 'poster', false))}<div style="flex:1;min-width:0">
          <h3>${esc(s.title)} <span class="dim">${s.year || ''}</span></h3>
          <div class="small muted">${[s.network, s.status, s.runtime ? s.runtime + ' min' : '', (s.genres || []).join(', ')].filter(Boolean).map(esc).join(' · ')}</div>
          <div class="small" style="margin-top:6px">${esc(ratings(s))}</div>
          <p style="margin:12px 0">${esc(s.overview || '')}</p>
          <div class="arr-facts"><span>Episodes</span><span>${s.statistics?.episodeFileCount || 0} of ${s.statistics?.episodeCount || 0} · ${bytes(s.statistics?.sizeOnDisk)}</span>
            <span>Monitored</span><span>${s.monitored ? 'Yes' : 'No'}</span>${s.path ? `<span>Path</span><span class="mono small">${esc(s.path)}</span>` : ''}
            ${s.nextAiring ? `<span>Next airing</span><span>${day(s.nextAiring)}</span>` : ''}</div>${links(svc, s)}</div></div>
        <h2 style="margin:20px 0 8px">Seasons</h2>
        <div class="arr-seasons">${seasons.map((se) => {
          const list = eps.filter((e) => e.seasonNumber === se.seasonNumber).sort((a, b) => b.episodeNumber - a.episodeNumber);
          const st = se.statistics || {};
          return `<details data-sn="${se.seasonNumber}" ${open.has(se.seasonNumber) ? 'open' : ''}><summary><b style="flex:1">${se.seasonNumber === 0 ? 'Specials' : 'Season ' + se.seasonNumber}</b><span class="small dim">${st.episodeFileCount || 0}/${st.episodeCount || st.totalEpisodeCount || 0}</span>
              ${A.person ? '' : `<button class="btn sm" data-smon="${se.seasonNumber}">${se.monitored ? 'Monitored' : 'Unmonitored'}</button>`}<button class="btn sm" data-ssearch="${se.seasonNumber}">Search</button>${A.person ? '' : `<button class="btn sm" data-sint="${se.seasonNumber}">Interactive</button>`}</summary>
            ${list.map((e) => `<div class="arr-ep"><span class="mono small dim">${ep(e)}</span><div class="grow"><div>${esc(e.title || '')}</div><div class="small dim">${e.airDateUtc ? day(e.airDateUtc) : 'TBA'}${e.hasFile ? ' · ' + esc(e.episodeFile?.quality?.quality?.name || 'Downloaded') : ''}</div></div>
              ${e.hasFile ? '<span class="pill ok">✓</span>' : e.airDateUtc && new Date(e.airDateUtc) < Date.now() && e.monitored ? '<span class="pill bad">Missing</span>' : ''}
              ${A.person ? '' : `<button class="btn sm" data-emon="${e.id}">${e.monitored ? 'Monitored' : 'Unmonitored'}</button>`}<button class="btn sm" data-esearch="${e.id}">Search</button>${A.person ? '' : `<button class="btn sm" data-eint="${e.id}">Interactive</button>`}</div>`).join('')}</details>`;
        }).join('')}</div></div>
        <div class="foot" style="flex-wrap:wrap"><button class="btn primary" id="ss">Search all missing</button>${A.person ? '' : `<button class="btn" id="sm">${s.monitored ? 'Unmonitor' : 'Monitor'}</button><button class="btn danger" id="sd">Delete…</button>`}<div style="flex:1"></div><button class="btn" data-close>Close</button></div>`;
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
    body.innerHTML = `<div class="arr-bar"><input class="inp" id="pq" placeholder="Search all indexers" value="${esc(A.pq || '')}"><button class="btn primary" id="pg">Search</button></div>
      <div class="arr-bar"><select class="inp" id="pc" style="flex:0 0 auto;width:auto;min-width:0">${opts(CATS, cat)}</select>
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
      const d = dialog(`<div class="body"><h3 style="word-break:break-word">${esc(o.title)}</h3><div class="arr-facts"><span>Indexer</span><span>${esc(o.indexer)}</span><span>Size</span><span>${bytes(o.size)}</span>${o.protocol === 'torrent' ? `<span>Seeders / leechers</span><span>${o.seeders ?? '?'} / ${o.leechers ?? '?'}</span>` : ''}<span>Published</span><span>${day(o.publishDate)}</span></div></div>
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
    setTimeout(() => $('#pq', body).focus({ preventScroll: true }), 0);
  }

  // ---------------------------------------------------------------- Manga (Mangarr, github.com/Asion001/mangarr)
  const MG = 'mangarr';
  // a metadata lookup result, in the shape the shared search list shows; no numeric id, so it never looks like a library item
  const mangaItem = (m) => ({ ...m, _svc: MG, id: undefined, metaId: m.id, overview: m.description, genres: m.genres || [] });
  function mangaState(o) {
    const st = o.stats || {};
    if (!o.monitored) return st.chapterCount && !st.missingCount ? 'ok' : 'off';
    if (!st.chapterCount) return 'soon';
    return st.missingCount ? 'miss' : 'ok';
  }
  const chap = (n) => (n == null || n === '' ? '' : String(n));
  const plain = (t) => { const d = document.createElement('div'); d.innerHTML = String(t || '').replace(/<br\s*\/?>/gi, '\n'); return d.textContent; };
  const mgKey = () => MG + ':' + srv().id;
  const mgTitle = (o) => o.displayTitle || o.title || '';
  const MG_MONITOR = [['all', 'All chapters'], ['future', 'New chapters only'], ['latest', 'The latest 10 and new ones'], ['none', 'None']];
  const pct = (x) => Math.max(0, Math.min(100, Math.round(x || 0)));

  // Two different apps are called Mangarr. The connection says which one ("flavor", found by Test);
  // each adapter turns its API into the same shapes, so the screens below work with either.
  const flavor = () => srv()?.mangarr?.flavor || 'asion';
  const kiranSeries = (o) => ({
    id: o.id, title: o.title, displayTitle: o.english_title || o.title, sortTitle: o.title, monitored: o.monitored, status: o.status,
    coverUrl: o.cover_url, addedAt: o.added_at, language: '', mangaupdatesId: o.mangaupdates_id, anilistId: o.anilist_id,
    stats: { chapterCount: o.chapter_count || 0, fileCount: o.downloaded_count || 0, missingCount: o.monitored ? Math.max(0, (o.chapter_count || 0) - (o.downloaded_count || 0)) : 0 },
    metadata: { year: o.year, description: o.description, genres: String(o.genres || '').split(/[,\n]/).map((g) => g.trim()).filter(Boolean), altTitles: String(o.alt_titles || '').split('\n').filter(Boolean),
      links: { ...(o.mangaupdates_id ? { MangaUpdates: `https://www.mangaupdates.com/series.html?id=${o.mangaupdates_id}` } : {}), ...(o.anilist_id ? { AniList: `https://anilist.co/manga/${o.anilist_id}` } : {}) } },
    fullPath: o.folder_name, sources: (o.effective_source_order || []).map((x) => ({ sourceName: x })),
  });
  const MGAPI = {
    asion: {
      name: 'Mangarr (Asion001)', getChapter: true, deleteFiles: true,
      series: () => list(MG, '/series'),
      detail: async (id) => { const [s, chs] = await Promise.all([arr(MG, 'GET', '/series/' + id), list(MG, `/series/${id}/chapters`).catch(() => [])]); return { s, chs }; },
      searchMissing: (id, chapterIds) => arr(MG, 'POST', `/series/${id}/search`, chapterIds ? { chapterIds } : {}),
      refresh: (id) => arr(MG, 'POST', `/series/${id}/refresh`),
      setMonitored: (id, on) => arr(MG, 'PUT', '/series/' + id, { monitored: on }),
      remove: (id, files) => arr(MG, 'DELETE', `/series/${id}?deleteFiles=${!!files}`),
      recent: async () => ({ released: await list(MG, `/calendar?start=${new Date(Date.now() - 14 * 864e5).toISOString()}&end=${new Date().toISOString()}`), expected: [] }),
      queue: async () => (await list(MG, '/queue?pageSize=100')).map((o) => ({ ...o, pct: o.live?.total ? (o.live.done / o.live.total) * 100 : o.pagesTotal ? (o.pagesDone / o.pagesTotal) * 100 : o.progress })),
      wanted: async () => { const r = await arr(MG, 'GET', '/wanted/missing?pageSize=500'); return { items: r.items || [], total: r.total }; },
      lookup: async (q) => { const r = await arr(MG, 'GET', '/series/lookup?q=' + encodeURIComponent(q)); return { results: (r.results || []).map(mangaItem), errors: r.errors || [], providers: r.providers }; },
    },
    kiran: {
      name: 'Mangarr (KiranTheRam)', getChapter: false, deleteFiles: false,
      series: async () => (await list(MG, '/series')).map(kiranSeries),
      detail: async (id) => {
        const o = await arr(MG, 'GET', '/series/' + id);
        return { s: kiranSeries(o), chs: (o.chapters || []).filter((c) => !c.excluded).map((c) => ({ id: c.id, number: c.number, numberSort: c.number, volume: c.volume, title: c.title, monitored: c.monitored, fileId: c.downloaded ? 1 : null, state: '' })) };
      },
      searchMissing: (id) => arr(MG, 'POST', '/series/editor/refresh', { series_ids: [id], search_missing: true }),
      refresh: (id) => arr(MG, 'POST', `/series/${id}/refresh`),
      setMonitored: async (id, on) => kiranSeries(await arr(MG, 'PUT', '/series/' + id, { monitored: on })),
      remove: (id) => arr(MG, 'DELETE', '/series/' + id),
      recent: async () => {
        const c = await arr(MG, 'GET', '/calendar?days_back=14&days_ahead=30');
        return {
          released: (c.released || []).map((o) => ({ seriesId: o.series_id, seriesTitle: o.series_title, number: o.number, title: o.title, releaseDate: o.released_at, fileId: o.downloaded ? 1 : null, monitored: o.monitored })),
          expected: (c.expected || []).map((o) => ({ seriesId: o.series_id, seriesTitle: o.series_title, at: o.expected_at, label: o.cadence_label, late: o.overdue, next: o.last_number != null ? o.last_number + 1 : null })),
        };
      },
      queue: async () => (await list(MG, '/queue')).map((o) => ({ id: o.id, seriesTitle: o.series_title, chapter: o.title, sourceName: o.source_name, status: /fail|error/i.test(o.status) ? 'failed' : o.status, error: o.error, pct: o.progress > 1 ? o.progress : o.progress * 100 })),
      wanted: async () => { const a = await list(MG, '/wanted?limit=500'); return { items: a.map((w) => ({ seriesId: w.series_id, seriesTitle: w.series_title, number: w.number, numberSort: w.number, releases: 1 })), total: a.length }; },
      lookup: async (q) => {
        const [a, lib] = await Promise.all([list(MG, '/search/metadata?q=' + encodeURIComponent(q)), loadManga().catch(() => [])]);
        const results = a.map((m) => {
          const pid = String(m.provider_id);
          const have = m.in_library && lib.find((x) => String(m.provider === 'anilist' ? x.anilistId : x.mangaupdatesId) === pid);
          return { ...m, _svc: MG, id: undefined, metaId: m.provider_id, title: m.english_title || m.title, overview: m.description, coverUrl: m.cover_url, totalChapters: m.total_chapters, genres: m.genres || [], moduleName: m.provider === 'anilist' ? 'AniList' : 'MangaUpdates', existingSeriesId: have ? have.id : 0, altTitles: m.alt_titles || [] };
        });
        return { results, errors: [], providers: 1 };
      },
    },
  };
  const MGX = () => MGAPI[flavor()] || MGAPI.asion;

  // The Manga tab shows Mangarr or MangaHarbor; with both set up, a switch at the top picks one.
  function tabManga(body) {
    const both = has(MG) && has(MH);
    let app = both ? pref('mgapp', MG) : has(MH) ? MH : MG;
    if (both) {
      body.innerHTML = `<div class="arr-bar"><span class="small muted">Manga with</span>${[[MG, 'Mangarr'], [MH, 'MangaHarbor']].map(([k, l]) => `<button class="arr-chip ${app === k ? 'on' : ''}" data-mgapp="${k}">${l}</button>`).join('')}</div><div id="mgb"></div>`;
      const outer = body;
      $$('[data-mgapp]', outer).forEach((b) => { b.onclick = () => { setPref('mgapp', b.dataset.mgapp); tabManga(outer); }; });
      body = $('#mgb', outer);
    }
    if (app === MH) return tabHarbor(body);
    if (needs(body, MG)) return;
    const mode = pref('gmode', 'library');
    body.innerHTML = `<div class="arr-bar"><div class="arr-tabs">${[['library', 'Library'], ['recent', 'New chapters'], ['queue', 'Queue'], ['wanted', 'Wanted'], ['add', 'Add']].map(([m, l]) => `<button class="${mode === m ? 'on' : ''}" data-mode="${m}">${l}</button>`).join('')}</div></div><div id="lib"></div>`;
    $$('[data-mode]', body).forEach((b) => { b.onclick = () => { setPref('gmode', b.dataset.mode); tabManga(body); }; });
    const el = $('#lib', body);
    ({ library: mangaLibrary, recent: mangaRecent, queue: mangaQueue, wanted: mangaWanted, add: mangaAddSearch }[mode] || mangaLibrary)(el);
  }
  // ---------------------------------------------------------------- MangaHarbor (a manga downloader: search sources, save chapters as CBZ)
  // It has no API key; the hub passes calls on to it like the other apps. Covers come from /api/cover.
  const MH = 'mangaharbor';
  const mh = (method, path, body) => api(method, base(MH) + 'api/' + path, body);
  const mhCover = (q) => base(MH) + 'api/cover?' + new URLSearchParams(q);
  // the folder name MangaHarbor saves a series under (as its own "Download all" does)
  const mhFolder = (source, title) => (source === 'mangapill' ? title : '[' + source + '] ' + title);
  const mhPoster = (url, title, attrs = '') => `<div class="arr-poster" ${attrs}><img loading="lazy" src="${esc(url)}" alt="" onerror="this.style.visibility='hidden'"><div class="ph" style="z-index:-1">${esc(title)}</div></div>`;
  let mhSources = null;
  const mhSrcs = async () => (mhSources ||= (await mh('GET', 'sources')).sources);

  function tabHarbor(el) {
    const mode = pref('hmode', 'search');
    el.innerHTML = `<div class="arr-bar"><div class="arr-tabs">${[['search', 'Search'], ['library', 'Library'], ['jobs', 'Downloads']].map(([m, l]) => `<button class="${mode === m ? 'on' : ''}" data-hmode="${m}">${l}</button>`).join('')}</div></div><div id="hb"></div>`;
    $$('[data-hmode]', el).forEach((b) => { b.onclick = () => { setPref('hmode', b.dataset.hmode); tabHarbor(el); }; });
    ({ search: harborSearch, library: harborLibrary, jobs: harborJobs }[mode] || harborSearch)($('#hb', el));
  }

  // Search every source at once; each source's results show as it answers.
  // Counts what one screen queued: the jobs that weren't in MangaHarbor's list before its first
  // download. show() repaints the progress; alive() stops the polling once the screen is gone.
  function mhTracker(show, alive) {
    const q = { before: null, n: 0, done: 0, failed: 0, timer: null };
    q.html = () => {
      if (!q.n) return '';
      const fin = q.done + q.failed >= q.n;
      return `<span class="pill ${fin ? (q.failed ? 'bad' : 'ok') : 'accent'}">${fin ? 'Finished' : 'Queued for download'}</span> <b>${q.done}/${q.n}</b> downloaded${q.failed ? ` · ${q.failed} failed` : ''}${fin ? '' : ' <span class="spin"></span>'}`;
    };
    q.snapshot = async () => { if (!q.before) q.before = new Set((await mh('GET', 'jobs').catch(() => [])).map((j) => j.id)); };
    q.add = (n) => {
      q.n += n;
      toast(`Queued for download · ${q.done}/${q.n}`);
      show();
      if (q.timer) return;
      const tick = async () => {
        q.timer = null;
        if (!alive()) return;
        try {
          const mine = (await mh('GET', 'jobs')).filter((j) => !q.before.has(j.id));
          q.done = mine.filter((j) => j.status === 'complete').length;
          q.failed = mine.filter((j) => j.status === 'failed').length;
          show();
          if (q.done + q.failed >= q.n) { toast(`Downloaded ${q.done}/${q.n}${q.failed ? `, ${q.failed} failed` : ''}`, q.failed ? 'bad' : undefined); return; }
        } catch { /* try again on the next tick */ }
        q.timer = setTimeout(tick, 2000);
      };
      q.timer = setTimeout(tick, 1000);
    };
    return q;
  }

  // Search, as on MangaHarbor's own page: every source at once, grouped by source, covers with
  // Select, Download all chapters and View chapters, a cover size slider, Download selected, and
  // the downloads below.
  function harborSearch(el) {
    const size = Number(pref('hsize', '150')) || 150;
    el.innerHTML = `<div class="arr-bar"><input class="inp" id="hq" placeholder="Search manga" value="${esc(A.mhQ || '')}"><button class="btn primary" id="hgo">Search</button></div>
      <div class="mh-size"><label for="hsz">Cover size</label><input id="hsz" type="range" min="130" max="280" step="10" value="${size}"></div>
      <div id="hmsg" class="small muted" role="status" aria-live="polite"></div>
      <div id="hprog" class="small" style="margin-top:6px"></div>
      <div class="mh-selbar" id="hsel" hidden><span id="hselc">0 selected</span><button class="btn primary sm" id="hdls" disabled>Download selected</button><button class="btn sm" id="hclr" disabled>Clear selection</button></div>
      <div id="hbulk" class="small" role="status" aria-live="polite"></div>
      <div id="hres"></div>
      <h2 style="margin:28px 0 4px">Downloads</h2><p class="small dim" style="margin:0 0 6px">Jobs are cleared when MangaHarbor restarts. Completed files remain in your library.</p><div id="hjobs"></div>`;
    const q = $('#hq', el), msg = $('#hmsg', el), res = $('#hres', el);
    const say = (t, bad) => { msg.textContent = t; msg.classList.toggle('mh-bad', !!bad); };
    const picked = new Map(), busy = new Set();
    let run = 0, bulk = false;
    const key = (src, id) => JSON.stringify([src, id]);
    const track = mhTracker(() => { const x = $('#hprog', el); if (x) x.innerHTML = track.html(); }, () => el.isConnected);
    const sel = () => {
      $('#hselc', el).textContent = `${picked.size} selected`;
      $('#hdls', el).disabled = bulk || !picked.size;
      $('#hclr', el).disabled = bulk || !picked.size;
      $$('[data-pick]', el).forEach((c) => { c.checked = picked.has(c.dataset.pick); c.disabled = bulk; });
    };
    // queue every chapter of a series; quiet when it's part of Download selected
    const queueSeries = async (src, o, btn, quiet) => {
      const k = key(src.id, o.id);
      if (busy.has(k)) return { ok: false, error: 'Already being queued' };
      busy.add(k);
      if (btn) btn.disabled = true;
      if (!quiet) say('Queuing chapters…');
      try {
        await track.snapshot();
        const r = await mh('POST', 'download-all', { source: src.id, series: o.id, series_title: o.title });
        if (!quiet) { say(`Queued ${r.queued} chapter(s); ${r.skipped} already saved or queued.`); if (r.queued) track.add(r.queued); }
        return { ok: true, ...r };
      } catch (e) {
        if (!quiet) say(e.message, true);
        return { ok: false, error: e.message };
      } finally { busy.delete(k); if (btn) btn.disabled = false; }
    };
    const card = (src, o) => {
      const k = key(src.id, o.id);
      return `<article style="min-width:0"><div class="mh-card"><img loading="lazy" src="${esc(mhCover({ source: src.id, series: o.id }))}" alt="${esc(o.title)} cover" onerror="this.style.visibility='hidden'">
        <label class="mh-pick"><input type="checkbox" data-pick="${esc(k)}" aria-label="Select ${esc(o.title)} from ${esc(src.name)}" ${bulk ? 'disabled' : ''}>Select</label>
        <div class="mh-acts"><button class="btn primary sm" data-all>Download all chapters</button><button class="btn sm" data-view>View chapters</button></div></div>
        <strong class="mh-title">${esc(o.title)}</strong><span class="mh-src">${esc(src.name)}</span></article>`;
    };
    const go = async () => {
      const term = q.value.trim();
      A.mhQ = term;
      if (!term || bulk) return;
      const me = ++run;
      picked.clear(); sel(); $('#hsel', el).hidden = true; $('#hbulk', el).textContent = '';
      res.innerHTML = '';
      let sources;
      try { sources = await mhSrcs(); } catch (e) { say(e.message, true); return; }
      if (me !== run) return;
      if (!sources.length) { say('No sources are configured in MangaHarbor.', true); return; }
      let left = sources.length, total = 0, failed = 0;
      say(`Searching ${left} sources…`);
      const sz = $('#hsz', el).value;
      res.innerHTML = sources.map((s) => `<section class="mh-group" data-src="${esc(s.id)}"><h3>${esc(s.name)}</h3><p class="mh-status">Searching…</p><div class="mh-grid" style="--cover-size:${sz}px"></div></section>`).join('');
      await Promise.all(sources.map(async (s) => {
        const sec = $(`[data-src="${CSS.escape(s.id)}"]`, res), st = $('.mh-status', sec), grid = $('.mh-grid', sec);
        try {
          const list = await mh('GET', 'search?' + new URLSearchParams({ source: s.id, q: term }));
          if (me !== run) return;
          st.textContent = list.length ? `${list.length} result(s)` : 'No results found.';
          total += list.length;
          grid.innerHTML = list.map((o) => card(s, o)).join('');
          [...grid.children].forEach((art, i) => {
            const o = list[i], k = key(s.id, o.id);
            $('[data-pick]', art).onchange = (e) => { if (e.target.checked) picked.set(k, { s, o }); else picked.delete(k); sel(); };
            $('[data-all]', art).onclick = async (e) => {
              const had = picked.get(k);
              const r = await queueSeries(s, o, e.target);
              if (r.ok && had && picked.get(k) === had) { picked.delete(k); sel(); }
            };
            $('[data-view]', art).onclick = () => harborSeries(s, o);
          });
          if (list.length) $('#hsel', el).hidden = false;
        } catch (e) {
          if (me !== run) return;
          failed++; st.classList.add('mh-bad'); st.textContent = 'Search failed: ' + (e.message || 'source unavailable');
        } finally {
          if (me === run) { left--; say(left ? `Searching… ${left} source(s) remaining.` : `${total} result(s)${failed ? `; ${failed} source(s) unavailable` : ''}.`); }
        }
      }));
    };
    $('#hsz', el).oninput = (e) => { setPref('hsize', e.target.value); $$('.mh-grid', el).forEach((g) => g.style.setProperty('--cover-size', e.target.value + 'px')); };
    $('#hclr', el).onclick = () => { picked.clear(); sel(); };
    $('#hdls', el).onclick = async () => {
      if (bulk || !picked.size) return;
      const chosen = [...picked.entries()];
      bulk = true; $('#hgo', el).disabled = true; sel();
      let n = 0, queued = 0, skipped = 0;
      const fails = [];
      for (const [k, { s, o }] of chosen) {
        $('#hbulk', el).textContent = `Queuing ${n + 1} of ${chosen.length}: ${o.title} (${s.name})…`;
        const r = await queueSeries(s, o, null, true);
        n++;
        if (r.ok) { queued += r.queued; skipped += r.skipped; picked.delete(k); } else fails.push(`${o.title} (${s.name}): ${r.error}`);
        sel();
      }
      bulk = false; $('#hgo', el).disabled = false; sel();
      $('#hbulk', el).textContent = `Queued ${queued} chapter(s); ${skipped} already saved or queued.` + (fails.length ? ` Failed: ${fails.join('; ')}` : '');
      if (queued) track.add(queued);
    };
    $('#hgo', el).onclick = go;
    q.onkeydown = (e) => { if (e.key === 'Enter') go(); };
    harborJobs($('#hjobs', el));
    if (A.mhQ) go();
    setTimeout(() => q.focus({ preventScroll: true }), 0);
  }

  // A series on a source: its names, cover and chapters, to download one or all.
  async function harborSeries(src, o) {
    const d = dialog('<div class="body"><div class="empty"><span class="spin"></span></div></div>', { wide: true });
    const p = { source: src.id, series: o.id };
    let chs, det, showAll = false;
    try { [chs, det] = await Promise.all([mh('GET', 'chapters?' + new URLSearchParams(p)), mh('GET', 'details?' + new URLSearchParams(p)).catch(() => null)]); }
    catch (e) { d.el.innerHTML = `<div class="body"><div class="err">${esc(e.message)}</div></div><div class="foot"><button class="btn" data-close>Close</button></div>`; return; }
    const title = det?.title || o.title;
    const q = mhTracker(() => { const x = $('#hprog', d.el); if (x) x.innerHTML = q.html(); }, () => d.el.isConnected);
    const paint = () => {
      const shown = showAll ? chs : chs.slice(0, 15);
      d.el.innerHTML = `<div class="body"><div class="arr-det flat"><img src="${esc(mhCover(p))}" alt="" onerror="this.style.visibility='hidden'"><div style="flex:1;min-width:0">
          <h3>${esc(title)}</h3>
          <div class="small muted">${esc(src.name)} · ${chs.length} chapters</div>
          ${det?.japanese_title ? `<div class="small">Japanese: ${esc(det.japanese_title)}</div>` : ''}
          ${det?.alternate_titles?.length ? `<div class="small dim">Also known as: ${esc(det.alternate_titles.slice(0, 8).join(' · '))}</div>` : ''}
          <div class="row" style="margin-top:10px"><button class="btn primary" id="hall" ${chs.length ? '' : 'disabled'}>Download all chapters</button></div>
          <div id="hprog" class="small" style="margin-top:8px">${q.html()}</div>
          <p class="small dim">Saved as CBZ files in MangaHarbor's library folder (for Komga). Chapters already saved or queued are skipped.</p></div></div>
        <table class="arr-tbl" style="width:100%;margin-top:14px">${shown.map((c, i) => `<tr><td>${esc(c.title)}</td><td style="text-align:right"><button class="btn sm" data-dl="${i}">Download</button></td></tr>`).join('')}</table>
        ${chs.length > 15 && !showAll ? `<button class="btn sm" id="hmore">Show all ${chs.length}</button>` : ''}</div>
        <div class="foot"><button class="btn" data-close>Close</button></div>`;
      $('#hall', d.el).onclick = async (e) => {
        e.target.disabled = true;
        try {
          await q.snapshot();
          const r = await mh('POST', 'download-all', { source: src.id, series: o.id, series_title: title });
          if (r.queued) q.add(r.queued);
          else toast(`Nothing new to download${r.skipped ? `: ${r.skipped} already saved or queued` : ''}`);
        }
        catch (x) { toast(x.message, 'bad'); e.target.disabled = false; }
      };
      $$('[data-dl]', d.el).forEach((b) => { b.onclick = async () => {
        b.disabled = true;
        try { await q.snapshot(); await mh('POST', 'download', { source: src.id, series_title: mhFolder(src.id, title), chapter: shown[b.dataset.dl] }); b.textContent = 'Queued'; q.add(1); }
        catch (x) { toast(x.message, 'bad'); b.disabled = false; }
      }; });
      if ($('#hmore', d.el)) $('#hmore', d.el).onclick = () => { showAll = true; paint(); };
    };
    paint();
  }

  // What's saved: one folder per series, with its CBZ chapters.
  async function harborLibrary(el) {
    let q = '';
    el.innerHTML = `<div class="arr-bar"><input class="inp" id="hlq" placeholder="Filter saved manga"><button class="btn" id="hlr" title="Reload">↻</button></div><div id="hlg"><div class="empty"><span class="spin"></span></div></div>`;
    const k = MH + ':' + srv().id;
    const paint = () => {
      const items = A.cache[k] || [];
      const v = items.filter((o) => !q || o.title.toLowerCase().includes(q));
      $('#hlg', el).innerHTML = `<div class="muted small" style="margin-bottom:10px">${v.length} of ${items.length}</div>` + (v.length ? `<div class="arr-grid">${v.map((o, i) => `<div>${mhPoster(mhCover({ series: o.id }), o.title, `data-l="${items.indexOf(o)}"`)}<div class="arr-cap">${esc(o.title)}</div></div>`).join('')}</div>` : '<div class="empty">Nothing saved yet.</div>');
      $$('[data-l]', el).forEach((d) => { d.onclick = () => harborSaved(items[d.dataset.l]); });
    };
    const load = async (force) => { if (force || !A.cache[k]) A.cache[k] = await mh('GET', 'library'); };
    $('#hlq', el).oninput = (e) => { q = e.target.value.trim().toLowerCase(); paint(); };
    $('#hlr', el).onclick = async () => { await load(true).catch((e) => toast(e.message, 'bad')); paint(); };
    try { await load(); paint(); } catch (e) { $('#hlg', el).innerHTML = `<div class="err">${esc(e.message)}</div>`; }
  }
  async function harborSaved(o) {
    const d = dialog('<div class="body"><div class="empty"><span class="spin"></span></div></div>', { wide: true });
    try {
      const chs = await mh('GET', 'library/chapters?' + new URLSearchParams({ series: o.id }));
      d.el.innerHTML = `<div class="body"><div class="arr-det flat"><img src="${esc(mhCover({ series: o.id }))}" alt="" onerror="this.style.visibility='hidden'"><div style="flex:1;min-width:0"><h3>${esc(o.title)}</h3><div class="small muted">${chs.length} chapters saved</div></div></div>
        <table class="arr-tbl" style="width:100%;margin-top:14px">${chs.map((c) => `<tr><td>${esc(c.title)}</td></tr>`).join('')}</table></div><div class="foot"><button class="btn" data-close>Close</button></div>`;
    } catch (e) { d.el.innerHTML = `<div class="body"><div class="err">${esc(e.message)}</div></div><div class="foot"><button class="btn" data-close>Close</button></div>`; }
  }

  // The download queue, refreshed every 2 seconds while it is on screen. MangaHarbor keeps it in
  // memory, so it starts empty after MangaHarbor restarts.
  async function harborJobs(el) {
    el.innerHTML = '<div id="hj"><div class="empty"><span class="spin"></span></div></div>';
    const order = { downloading: 0, failed: 1, complete: 2, queued: 3 };
    const tick = async () => {
      if (!el.isConnected) return;
      try {
        const jobs = await mh('GET', 'jobs');
        if (!el.isConnected) return;
        const n = (st) => jobs.filter((j) => j.status === st).length;
        // as on MangaHarbor's page: downloading first, then failed, complete and queued
        const v = [...jobs].sort((a, b) => (order[a.status] ?? 4) - (order[b.status] ?? 4)).slice(0, 100);
        $('#hj', el).innerHTML = jobs.length ? `<p class="small muted" style="margin:0 0 6px">${n('downloading')} downloading · ${n('queued')} queued · ${n('complete')} complete · ${n('failed')} failed${jobs.length > v.length ? ` · showing ${v.length} of ${jobs.length}` : ''}</p>
          <div class="mh-jobs">${v.map((j) => `<div class="mh-job"><span>${esc(j.title)}</span><span class="small ${j.status === 'failed' ? 'mh-bad' : 'muted'}">${esc(j.status)}${j.progress ? ' · ' + esc(j.progress) : ''}</span></div>`).join('')}</div>` : '<div class="muted small">No downloads yet.</div>';
      } catch (e) { $('#hj', el).innerHTML = `<div class="err">${esc(e.message)}</div>`; }
      setTimeout(tick, 2000);
    };
    tick();
  }

  const loadManga = async (force) => { if (force || !A.cache[mgKey()]) A.cache[mgKey()] = await MGX().series(); return A.cache[mgKey()]; };

  async function mangaLibrary(el) {
    let f = pref('gfilter', 'all'), sort = pref('gsort', 'title'), q = '';
    el.innerHTML = `<div class="arr-bar"><input class="inp" id="lq" placeholder="Filter manga">
      ${['all', 'missing', 'complete', 'monitored', 'unmonitored'].map((x) => `<button class="arr-chip ${f === x ? 'on' : ''}" data-f="${x}">${x[0].toUpperCase() + x.slice(1)}</button>`).join('')}
      <select class="inp" id="ls" style="flex:0 0 auto;min-width:0;width:auto">${[['title', 'Title'], ['added', 'Recently added'], ['missing', 'Most missing'], ['size', 'Size on disk']].map(([v, l]) => `<option value="${v}" ${sort === v ? 'selected' : ''}>${l}</option>`).join('')}</select>
      <button class="btn" id="lr" title="Reload">↻</button></div><div id="lg"><div class="empty"><span class="spin"></span></div></div>`;
    const paint = () => {
      const items = A.cache[mgKey()] || [];
      const names = (o) => [o.title, o.displayTitle, ...(o.metadata?.altTitles || [])].join('\n').toLowerCase();
      let v = items.filter((o) => !q || names(o).includes(q));
      if (f === 'missing') v = v.filter((o) => mangaState(o) === 'miss');
      if (f === 'complete') v = v.filter((o) => mangaState(o) === 'ok');
      if (f === 'monitored') v = v.filter((o) => o.monitored);
      if (f === 'unmonitored') v = v.filter((o) => !o.monitored);
      v.sort(sort === 'added' ? (a, b) => new Date(b.addedAt) - new Date(a.addedAt) : sort === 'missing' ? (a, b) => (b.stats?.missingCount || 0) - (a.stats?.missingCount || 0) : sort === 'size' ? (a, b) => (b.stats?.sizeOnDisk || 0) - (a.stats?.sizeOnDisk || 0) : (a, b) => (a.sortTitle || mgTitle(a)).localeCompare(b.sortTitle || mgTitle(b)));
      $('#lg', el).innerHTML = `<div class="muted small" style="margin-bottom:10px">${v.length} of ${items.length}</div>` + (v.length ? `<div class="arr-grid">${v.map((o) => `<div data-id="${o.id}"><div class="arr-poster">${img(cover(MG, o))}<div class="ph" ${cover(MG, o).length ? 'style="z-index:-1"' : ''}>${esc(mgTitle(o))}</div><div class="sb ${mangaState(o)}"></div></div>
        <div class="arr-cap">${esc(mgTitle(o))}<small>${o.stats?.fileCount || 0}/${o.stats?.chapterCount || 0} chapters${o.language ? ' · ' + esc(o.language.toUpperCase()) : ''}</small></div></div>`).join('')}</div>` : '<div class="empty">Nothing here.</div>');
      $$('[data-id]', el).forEach((d) => { d.onclick = () => mangaDetail(items.find((x) => String(x.id) === d.dataset.id)); });
    };
    $('#lq', el).oninput = (e) => { q = e.target.value.trim().toLowerCase(); paint(); };
    $$('[data-f]', el).forEach((b) => { b.onclick = () => { f = b.dataset.f; setPref('gfilter', f); $$('[data-f]', el).forEach((x) => x.classList.toggle('on', x === b)); paint(); }; });
    $('#ls', el).onchange = (e) => { sort = e.target.value; setPref('gsort', sort); paint(); };
    $('#lr', el).onclick = async () => { await loadManga(true).catch((e) => toast(e.message, 'bad')); paint(); };
    try { await loadManga(); paint(); } catch (e) { $('#lg', el).innerHTML = `<div class="err">${esc(e.message)}</div>`; }
  }

  async function mangaDetail(s0) {
    let s = s0, chs = [], showAll = false;
    const d = dialog('<div class="body"><div class="empty"><span class="spin"></span></div></div>', { wide: true });
    const draw = () => {
      const md = s.metadata || {}, st = s.stats || {};
      const list0 = [...chs].sort((a, b) => (b.numberSort ?? 0) - (a.numberSort ?? 0));
      const shown = showAll ? list0 : list0.slice(0, 12);
      d.el.innerHTML = `<div class="body"><div class="arr-det flat">${img(cover(MG, s))}<div style="flex:1;min-width:0">
          <h3>${esc(mgTitle(s))} <span class="dim">${md.year || ''}</span></h3>
          <div class="small muted">${[s.status, md.format, (md.genres || []).slice(0, 4).join(', '), (md.authors || []).join(', ')].filter(Boolean).map(esc).join(' · ')}</div>
          <p style="margin:12px 0;white-space:pre-line;display:-webkit-box;-webkit-line-clamp:6;-webkit-box-orient:vertical;overflow:hidden">${esc(plain(md.description))}</p>
          <div class="arr-facts">
            <span>Status</span><span><span class="pill ${{ ok: 'ok', miss: 'bad', soon: 'accent' }[mangaState(s)] || ''}">${st.missingCount ? st.missingCount + ' missing' : st.chapterCount ? 'Up to date' : 'No chapters yet'}</span> ${s.monitored ? 'Monitored' : 'Unmonitored'}</span>
            <span>Chapters</span><span>${st.fileCount || 0} of ${st.chapterCount || 0} downloaded${st.sizeOnDisk ? ' · ' + bytes(st.sizeOnDisk) : ''}${st.lastChapter ? ' · latest ' + chap(st.lastChapter) : ''}</span>
            ${s.language ? `<span>Language</span><span>${esc(s.language)}</span>` : ''}
            ${s.sources?.length ? `<span>Sources</span><span>${s.sources.map((x) => esc(x.sourceName || x.sourceId || '')).filter(Boolean).join(' → ')}</span>` : ''}
            ${s.fullPath || s.path ? `<span>Folder</span><span class="mono small">${esc(s.fullPath || s.path)}</span>` : ''}
          </div>
          ${Object.keys(md.links || {}).length ? `<div class="small" style="margin-top:8px">${Object.entries(md.links).filter(([, u]) => /^https?:/.test(u)).slice(0, 5).map(([k, u]) => `<a href="${esc(u)}" target="_blank" rel="noopener">${esc(k)}</a>`).join(' · ')}</div>` : ''}
        </div></div>
        ${list0.length ? `<h2 style="margin:16px 0 6px">Chapters</h2><div class="card" style="padding:4px 8px"><table class="t"><tr><th>#</th><th>Vol.</th><th>Title</th><th>Released</th><th></th></tr>
          ${shown.map((c) => `<tr><td>${esc(chap(c.number))}</td><td>${esc(c.volume ?? '')}</td><td>${esc(c.title || '')}</td><td class="small muted">${day(c.releaseDate)}</td><td style="text-align:right"><span class="pill ${c.fileId ? 'ok' : c.state === 'cleaned' ? '' : c.monitored ? 'bad' : ''}">${c.fileId ? 'Downloaded' : c.state === 'cleaned' ? 'Read and cleaned' : c.monitored ? 'Missing' : 'Not monitored'}</span>${!c.fileId && c.state !== 'cleaned' && MGX().getChapter ? ` <button class="btn sm" data-get="${c.id}">Get</button>` : ''}</td></tr>`).join('')}</table>
          ${list0.length > shown.length ? `<button class="btn link sm" id="gall">Show all ${list0.length}</button>` : ''}</div>` : ''}</div>
        <div class="foot" style="flex-wrap:wrap"><button class="btn primary" id="gsm">Search missing</button><button class="btn" id="gr">Refresh</button><button class="btn" id="gm">${s.monitored ? 'Unmonitor' : 'Monitor'}</button><button class="btn danger" id="gd">Delete…</button><div style="flex:1"></div><button class="btn" data-close>Close</button></div>`;
      $('#gall', d.el) && ($('#gall', d.el).onclick = () => { showAll = true; draw(); });
      $$('[data-get]', d.el).forEach((b) => { b.onclick = async () => { b.disabled = true; try { await MGX().searchMissing(s.id, [Number(b.dataset.get)]); toast('Looking for that chapter'); } catch (e) { toast(e.message, 'bad'); b.disabled = false; } }; });
      $('#gsm', d.el).onclick = async () => { try { await MGX().searchMissing(s.id); toast('Looking for missing chapters'); } catch (e) { toast(e.message, 'bad'); } };
      $('#gr', d.el).onclick = async () => { try { await MGX().refresh(s.id); toast('Refreshing chapters from the sources'); } catch (e) { toast(e.message, 'bad'); } };
      $('#gm', d.el).onclick = async () => { try { const n = await MGX().setMonitored(s.id, !s.monitored); s = { ...s, ...n, stats: n.stats || s.stats }; delete A.cache[mgKey()]; draw(); } catch (e) { toast(e.message, 'bad'); } };
      $('#gd', d.el).onclick = () => {
        const c = dialog(`<div class="body"><h3>Delete ${esc(mgTitle(s))}?</h3>${MGX().deleteFiles ? '<label class="switch"><input type="checkbox" id="df"><span>Also delete the chapter files from disk</span></label>' : '<p class="muted">It is removed from Mangarr. The chapter files on disk stay where they are.</p>'}</div><div class="foot"><button class="btn primary danger" id="dg">Delete</button><button class="btn" data-close>Cancel</button></div>`);
        $('#dg', c.el).onclick = async () => { try { await MGX().remove(s.id, $('#df', c.el)?.checked); toast('Deleted'); c.close(); d.close(); delete A.cache[mgKey()]; draw0(); } catch (e) { toast(e.message, 'bad'); } };
      };
    };
    try { ({ s, chs } = await MGX().detail(s0.id)); } catch (e) { if (!s0.title) { d.el.innerHTML = `<div class="body"><div class="err">${esc(e.message)}</div></div>`; return; } }
    draw();
  }

  async function mangaRecent(el) {
    el.innerHTML = '<div class="empty"><span class="spin"></span></div>';
    try {
      const [{ released: a, expected: ex }, series] = await Promise.all([MGX().recent(), loadManga().catch(() => [])]);
      const sById = new Map(series.map((x) => [x.id, x]));
      a.sort((x, y) => String(y.releaseDate).localeCompare(String(x.releaseDate)));
      ex.sort((x, y) => String(x.at).localeCompare(String(y.at)));
      const pic = (id) => img(cover(MG, sById.get(id) || {})) || '<div class="noimg"></div>';
      el.innerHTML = (ex.length ? `<h2 style="margin:4px 0 8px">Expected</h2><div class="arr-list">${ex.map((o, i) => `<div class="it" data-e="${i}">${pic(o.seriesId)}<div class="grow"><div class="t"><b>${esc(o.seriesTitle)}</b></div>
          <div class="small muted">${o.late ? '<span class="pill warn">Late</span> ' : ''}Chapter ${o.next != null ? esc(chap(o.next)) + ' ' : ''}around ${day(o.at)}${o.label ? ' · ' + esc(o.label) : ''}</div></div></div>`).join('')}</div>` : '')
        + (a.length ? `<h2 style="margin:${ex.length ? 18 : 4}px 0 8px">Released in the last 14 days</h2><div class="arr-list">${a.map((o, i) => `<div class="it" data-i="${i}">${pic(o.seriesId)}<div class="grow"><div class="t"><b>${esc(o.seriesTitle)}</b> <span class="muted">Chapter ${esc(chap(o.number))}${o.title ? ' · ' + esc(o.title) : ''}</span></div>
          <div class="small muted">${day(o.releaseDate)} · ${o.fileId ? '<span class="pill ok">Downloaded</span>' : o.monitored ? '<span class="pill bad">Missing</span>' : 'Not monitored'}</div></div></div>`).join('')}</div>` : '')
        || '<div class="empty">No new chapters in the last 14 days.</div>';
      $$('[data-i]', el).forEach((r) => { r.onclick = () => mangaDetail({ id: a[r.dataset.i].seriesId }); });
      $$('[data-e]', el).forEach((r) => { r.onclick = () => mangaDetail({ id: ex[r.dataset.e].seriesId }); });
    } catch (e) { el.innerHTML = `<div class="err">${esc(e.message)}</div>`; }
  }

  async function mangaQueue(el) {
    el.innerHTML = '<div class="empty"><span class="spin"></span></div>';
    try {
      const a = await MGX().queue();
      el.innerHTML = a.length ? `<div class="card" style="padding:4px 8px"><table class="t"><tr><th>Title</th><th>Source</th><th>Status</th><th>Progress</th><th></th></tr>${a.map((o, i) => `<tr>
          <td><b>${esc(o.seriesTitle)}</b><div class="small muted">${esc(o.chapter)}${o.isUpgrade ? ' · upgrade' : ''}</div></td><td class="small">${esc(o.sourceName)}${o.scanlator ? `<div class="dim">${esc(o.scanlator)}</div>` : ''}</td>
          <td><span class="pill ${o.status === 'failed' ? 'bad' : o.status === 'completed' ? 'ok' : o.status === 'queued' || o.status === 'paused' ? '' : 'accent'}">${esc(o.status)}</span>${o.error ? `<div class="small" style="color:var(--bad)">${esc(o.error)}</div>` : ''}</td>
          <td style="min-width:110px"><div class="bar"><i style="width:${pct(o.pct)}%"></i></div></td>
          <td style="text-align:right;white-space:nowrap">${o.status === 'failed' ? `<button class="btn sm" data-retry="${i}">Retry</button> ` : ''}<button class="btn sm danger" data-rm="${i}">Remove</button></td></tr>`).join('')}</table></div>`
        : '<div class="empty">Nothing downloading.</div>';
      $$('[data-retry]', el).forEach((b) => { b.onclick = async () => { try { await arr(MG, 'POST', `/queue/${a[b.dataset.retry].id}/retry`); mangaQueue(el); } catch (e) { toast(e.message, 'bad'); } }; });
      $$('[data-rm]', el).forEach((b) => { b.onclick = async () => { try { await arr(MG, 'DELETE', `/queue/${a[b.dataset.rm].id}`); mangaQueue(el); } catch (e) { toast(e.message, 'bad'); } }; });
    } catch (e) { el.innerHTML = `<div class="err">${esc(e.message)}</div>`; }
  }

  async function mangaWanted(el) {
    el.innerHTML = '<div class="empty"><span class="spin"></span></div>';
    try {
      const r = await MGX().wanted();
      const a = r.items;
      const series = await loadManga().catch(() => []);
      const sById = new Map(series.map((x) => [x.id, x]));
      const by = new Map();
      for (const w of a) { if (!by.has(w.seriesId)) by.set(w.seriesId, { ...w, n: [] }); by.get(w.seriesId).n.push(w); }
      const g = [...by.values()];
      el.innerHTML = g.length ? `<div class="muted small" style="margin-bottom:10px">${r.total ?? a.length} missing chapters in ${g.length}${(r.total ?? 0) > a.length ? '+' : ''} series</div><div class="arr-list">${g.map((o, i) => `<div class="it" data-i="${i}">${img(cover(MG, sById.get(o.seriesId) || {})) || '<div class="noimg"></div>'}<div class="grow"><div class="t"><b>${esc(o.seriesTitle)}</b></div>
          <div class="small muted">${o.n.length} missing: ${o.n.sort((x, y) => (x.numberSort ?? 0) - (y.numberSort ?? 0)).slice(0, 12).map((c) => esc(chap(c.number))).join(', ')}${o.n.length > 12 ? '…' : ''}${o.n.some((c) => c.releases) ? '' : ' · <span class="dim">no source has them yet</span>'}</div></div>
          <button class="btn sm" data-sm="${i}">Search</button></div>`).join('')}</div>`
        : '<div class="empty">Nothing missing.</div>';
      $$('[data-i]', el).forEach((r0) => { r0.onclick = (e) => { if (e.target.closest('[data-sm]')) return; mangaDetail({ id: g[r0.dataset.i].seriesId }); }; });
      $$('[data-sm]', el).forEach((b) => { b.onclick = async () => { b.disabled = true; try { await MGX().searchMissing(g[b.dataset.sm].seriesId); toast('Looking for missing chapters'); } catch (e) { toast(e.message, 'bad'); b.disabled = false; } }; });
    } catch (e) { el.innerHTML = `<div class="err">${esc(e.message)}</div>`; }
  }

  function mangaAddSearch(el) {
    el.innerHTML = `<div class="arr-bar"><input class="inp" id="gq" placeholder="Search for a manga, manhwa or manhua" value="${esc(A.lastMq || '')}"><button class="btn primary" id="gg">Search</button></div><div id="gres" class="arr-list"></div>`;
    const run = async () => {
      const term = $('#gq', el).value.trim(); A.lastMq = term; if (!term) return;
      const res = $('#gres', el); res.innerHTML = '<div class="empty"><span class="spin"></span></div>';
      try {
        const r = await MGX().lookup(term);
        const a = r.results;
        res.innerHTML = r.errors.map((e) => `<div class="err">${esc(e)}</div>`).join('') + (!r.providers ? '<div class="empty">No metadata provider is set up in Mangarr (Settings → Metadata).</div>' : a.length ? a.map((o, i) => `<div class="it" data-i="${i}">${img(cover(MG, o)) || '<div class="noimg"></div>'}<div class="grow"><div class="t"><span class="arr-kind manga"></span><b>${esc(o.title)}</b> <span class="dim">${o.year || ''}</span></div>
          <div class="small muted" style="display:-webkit-box;-webkit-line-clamp:2;-webkit-box-orient:vertical;overflow:hidden">${esc(plain(o.description))}</div>
          <div class="small dim">${o.existingSeriesId ? '<span class="pill ok">In library</span> ' : ''}${[o.format, o.status, o.totalChapters ? o.totalChapters + ' chapters' : '', (o.genres || []).slice(0, 3).join(', '), o.moduleName].filter(Boolean).map(esc).join(' · ')}</div></div></div>`).join('') : '<div class="empty">Nothing found.</div>');
        $$('[data-i]', res).forEach((x) => { x.onclick = () => openItem(MG, a[x.dataset.i]); });
      } catch (e) { res.innerHTML = `<div class="err">${esc(e.message)}</div>`; }
    };
    $('#gg', el).onclick = run;
    $('#gq', el).onkeydown = (e) => { if (e.key === 'Enter') run(); };
    if (A.lastMq) run();
    setTimeout(() => $('#gq', el).focus({ preventScroll: true }), 0);
  }

  // Adding needs a source to download from: Mangarr's quick search finds the best match in your catalogs.
  async function mangaAdd(o) {
    if (flavor() === 'kiran') return mangaAddKiran(o);
    const d = dialog(`<div class="body"><div class="arr-det flat">${img(cover(MG, o))}<div style="flex:1;min-width:0"><h3>${esc(o.title)} <span class="dim">${o.year || ''}</span></h3>
        <div class="small muted">${[o.format, o.status, o.totalChapters ? o.totalChapters + ' chapters' : ''].filter(Boolean).map(esc).join(' · ')}</div>
        <p class="small" style="display:-webkit-box;-webkit-line-clamp:4;-webkit-box-orient:vertical;overflow:hidden">${esc(plain(o.description))}</p></div></div>
      <h2 style="margin:12px 0 6px">Download from</h2><div id="gsrc"><div class="muted small"><span class="spin"></span> Looking in your sources…</div></div>
      <div id="gopt"></div></div>
      <div class="foot"><button class="btn primary" id="ga" disabled>Add and download</button><button class="btn" id="gl" disabled>Add, download later</button><button class="btn" data-close>Cancel</button></div>`, { wide: true });
    let roots = [], cands = [];
    try {
      const [qs, rf] = await Promise.all([
        arr(MG, 'POST', '/sources/quick-search', { query: o.title, titles: [o.title, ...Object.values(o.titles || {}), ...(o.altTitles || [])].filter(Boolean).slice(0, 8) }),
        list(MG, '/rootfolders').catch(() => []),
      ]);
      roots = rf;
      const seen = new Set();
      for (const c of [...(qs.match ? [qs.match] : []), ...(qs.top || []).sort((x, y) => y.score - x.score)]) {
        const k = c.moduleId + '|' + c.sourceId + '|' + c.manga?.url;
        if (!c.manga?.url || seen.has(k)) continue;
        seen.add(k); cands.push(c);
      }
      cands = cands.slice(0, 8);
    } catch (e) { $('#gsrc', d.el).innerHTML = `<div class="err">${esc(e.message)}</div>`; return; }
    if (!cands.length) {
      $('#gsrc', d.el).innerHTML = '<div class="note">None of your sources has this title. Add it in Mangarr itself, where you can search every catalog by hand.</div>';
      return;
    }
    const thr = 0.88;
    $('#gsrc', d.el).innerHTML = cands.map((c, i) => `<label class="radio" style="display:flex;gap:10px;align-items:center;margin:6px 0"><input type="radio" name="gsrc" value="${i}" ${i === 0 ? 'checked' : ''}>
        <span style="flex:1;min-width:0"><b>${esc(c.manga.title)}</b> <span class="muted small">${esc(c.sourceName)}${c.lang ? ' · ' + esc(c.lang) : ''}${c.chapters?.count ? ' · ' + c.chapters.count + ' chapters' : c.manga.chapterCount ? ' · ' + c.manga.chapterCount + ' chapters' : ''}${c.chapters?.latestNumber ? ' · latest ' + chap(c.chapters.latestNumber) : ''}</span></span>
        <span class="pill ${c.score >= thr ? 'ok' : ''}">${Math.round((c.score || 0) * 100)}%</span></label>`).join('');
    const opts = (a, v) => a.map(([k, l]) => `<option value="${esc(k)}" ${String(k) === String(v) ? 'selected' : ''}>${esc(l)}</option>`).join('');
    $('#gopt', d.el).innerHTML = `<div class="row" style="margin-top:12px">${roots.length ? `<label class="f grow"><span>Library</span><select class="inp" id="gf">${opts([['0', 'The language’s default'], ...roots.map((r) => [r.id, r.name || r.path])], pref('groot', '0'))}</select></label>` : ''}
        <label class="f grow"><span>Monitor</span><select class="inp" id="gmm">${opts(MG_MONITOR, pref('gmon', 'all'))}</select></label></div>`;
    const add = async (now, btn) => {
      const c = cands[Number($('input[name=gsrc]:checked', d.el).value)];
      const root = $('#gf', d.el) ? Number($('#gf', d.el).value) : 0, mon = $('#gmm', d.el).value;
      setPref('groot', root); setPref('gmon', mon);
      const body = {
        metadata: o.moduleId ? { moduleId: o.moduleId, provider: o.provider, id: String(o.metaId) } : undefined,
        title: o.title,
        sources: [{ moduleId: c.moduleId, sourceId: c.sourceId, url: c.manga.url, engineRef: c.manga.engineRef, title: c.manga.title, sourceName: c.sourceName, lang: c.lang }],
        monitor: mon, latestCount: mon === 'latest' ? 10 : undefined, searchMissing: now,
      };
      if (root) body.rootFolderId = root;
      if (c.lang) body.language = c.lang;
      $$('.foot .btn', d.el).forEach((b) => { b.disabled = true; });
      btn.innerHTML = '<span class="spin"></span> Adding';
      try { const sr = await arr(MG, 'POST', '/series', body); toast('Added ' + mgTitle(sr)); d.close(); delete A.cache[mgKey()]; o.existingSeriesId = sr.id; }
      catch (x) { toast(x.message, 'bad'); $$('.foot .btn', d.el).forEach((b) => { b.disabled = false; }); btn.textContent = now ? 'Add and download' : 'Add, download later'; }
    };
    $('#ga', d.el).disabled = false; $('#gl', d.el).disabled = false;
    $('#ga', d.el).onclick = (e) => add(true, e.target);
    $('#gl', d.el).onclick = (e) => add(false, e.target);
  }

  // KiranTheRam's Mangarr finds sources by itself after adding; it needs a library folder.
  async function mangaAddKiran(o) {
    const d = dialog('<div class="body"><div class="empty"><span class="spin"></span></div></div>');
    let roots;
    try { roots = await list(MG, '/rootfolders'); } catch (e) { d.el.innerHTML = `<div class="body"><div class="err">${esc(e.message)}</div></div>`; return; }
    if (!roots.length) { d.el.innerHTML = '<div class="body"><h3>No library folder</h3><p class="muted">Add a root folder in Mangarr first.</p></div><div class="foot"><button class="btn" data-close>Close</button></div>'; return; }
    const opts = (a, v) => a.map(([k, l]) => `<option value="${esc(k)}" ${String(k) === String(v) ? 'selected' : ''}>${esc(l)}</option>`).join('');
    const MON = [['all', 'All chapters'], ['missing', 'Missing chapters'], ['future', 'New chapters only'], ['latest_volume', 'From the latest volume'], ['none', 'None']];
    d.el.innerHTML = `<div class="body"><div class="arr-det flat">${img(cover(MG, o))}<div style="flex:1;min-width:0"><h3>${esc(o.title)} <span class="dim">${o.year || ''}</span></h3>
        <div class="small muted">${[o.status, o.totalChapters ? o.totalChapters + ' chapters' : ''].filter(Boolean).map(esc).join(' · ')}</div>
        <p class="small" style="display:-webkit-box;-webkit-line-clamp:5;-webkit-box-orient:vertical;overflow:hidden">${esc(plain(o.description))}</p></div></div>
      <div class="row"><label class="f grow"><span>Library folder</span><select class="inp" id="gf">${opts(roots.map((r) => [r.id, r.path]), pref('kroot', roots[0].id))}</select></label>
        <label class="f grow"><span>Monitor</span><select class="inp" id="gmm">${opts(MON, pref('kmon', 'all'))}</select></label></div>
      <label class="switch" style="margin-top:8px"><input type="checkbox" id="gs" ${pref('ksearch', true) ? 'checked' : ''}><span>Start looking for chapters now</span></label></div>
      <div class="foot"><button class="btn primary" id="ga">Add to Mangarr</button><button class="btn" data-close>Cancel</button></div>`;
    $('#ga', d.el).onclick = async (e) => {
      const root = Number($('#gf', d.el).value), mon = $('#gmm', d.el).value, now = $('#gs', d.el).checked;
      setPref('kroot', root); setPref('kmon', mon); setPref('ksearch', now);
      const body = { root_folder_id: root, monitored: mon !== 'none', monitor_mode: mon, search_now: now, english_title: o.english_title || '', alt_titles: o.altTitles || [] };
      body[o.provider === 'anilist' ? 'anilist_id' : 'mangaupdates_id'] = Number(o.metaId);
      e.target.disabled = true;
      try { const sr = await arr(MG, 'POST', '/series', body); toast('Added ' + (sr.english_title || sr.title)); d.close(); delete A.cache[mgKey()]; o.existingSeriesId = sr.id; }
      catch (x) { toast(x.message, 'bad'); e.target.disabled = false; }
    };
  }

  // ---------------------------------------------------------------- Settings & nzb360 import
  // Bazarr returns one wanted row per movie/episode. Its series action covers the entire show.
  function tabSubtitles(body) {
    if (needs(body, 'bazarr')) return;
    const server = srv();
    let shows = false, offset = 0, serial = 0;
    const limit = 25;
    const load = async () => {
      const version = ++serial;
      body.innerHTML = `<div class="arr-bar">
        <button class="arr-chip ${shows ? '' : 'on'}" data-kind="movies">Movies</button>
        <button class="arr-chip ${shows ? 'on' : ''}" data-kind="episodes">Episodes</button>
        <button class="btn sm" data-refresh>Refresh</button></div>
        <h2>Missing subtitles · ${esc(server.name)}</h2><div class="card" aria-live="polite"><span class="spin"></span></div>`;
      $$('[data-kind]', body).forEach(b => { b.onclick = () => { shows = b.dataset.kind === 'episodes'; offset = 0; load(); }; });
      $('[data-refresh]', body).onclick = load;
      const box = $('.card', body);
      try {
        const result = await api('GET', base('bazarr') + `api/${shows ? 'episodes' : 'movies'}/wanted?start=${offset}&length=${limit}`);
        if (version !== serial || !box.isConnected) return;
        const rows = result.data;
        if (!Array.isArray(rows)) throw new Error('Unexpected Bazarr response. Check the connection in Settings.');
        if (!rows.length && offset) { offset = Math.max(0, offset - limit); return load(); }
        const total = Number(result.total) || rows.length;
        box.innerHTML = rows.map((o,i) => {
          const langs = [o.missing_subtitles || []].flat().map(l => l?.name || l?.code2 || l?.code3 || (typeof l === 'string' ? l : '')).filter(Boolean);
          return `<div class="arr-ep"><div class="grow"><strong>${esc(shows ? o.seriesTitle : o.title)}</strong>
            <div class="small muted">${esc([shows && o.episode_number, ...langs].filter(Boolean).join(' · '))}</div></div>
            <button class="btn sm" data-sub="${i}">Search ${shows ? 'series' : 'movie'}</button></div>`;
        }).join('') || '<div class="empty">No missing subtitles.</div>';
        if (total > limit) {
          box.insertAdjacentHTML('beforeend', `<div class="arr-bar"><button class="btn sm" data-prev ${offset ? '' : 'disabled'}>Previous</button>
            ${offset+1}–${offset+rows.length} of ${total}<button class="btn sm" data-next ${offset+rows.length < total ? '' : 'disabled'}>Next</button></div>`);
          $('[data-prev]', box).onclick = () => { offset -= limit; load(); };
          $('[data-next]', box).onclick = () => { offset += limit; load(); };
        }
        $$('[data-sub]', box).forEach(b => { b.onclick = async () => {
          const item = rows[b.dataset.sub];
          const id = Number(shows ? item.sonarrSeriesId : item.radarrId);
          if (!Number.isSafeInteger(id) || id <= 0) return toast('Missing Bazarr title ID', 'bad');
          if (!await confirmBox('Search for missing subtitles?', `Bazarr on <b>${esc(server.name)}</b> will search and download subtitles for ${shows ? 'the entire series' : 'the movie'} <b>${esc(shows ? item.seriesTitle : item.title)}</b>.`, 'Search')) return;
          if (!b.isConnected || version !== serial) return;
          b.disabled = true;
          try {
            await api('PATCH', base('bazarr') + 'api/' + (shows ? 'series' : 'movies'), {action:'search-missing', [shows ? 'seriesid' : 'radarrid']:id});
            toast('Bazarr search sent to ' + server.name);
            if (version === serial && b.isConnected) load();
          } catch (e) { b.disabled = false; toast(e.message, 'bad'); }
        }; });
      } catch (e) { box.textContent = e.message; }
    };
    load();
  }

  function tabSettings(body) {
    const servers = JSON.parse(JSON.stringify(A.servers));
    let saving = false;
    let cur = servers.find((s) => s.id === A.sid) || servers[0];
    const paint = () => {
      body.innerHTML = `
        <div class="arr-bar">${servers.map((s) => `<button class="arr-chip ${s === cur ? 'on' : ''}" data-s="${servers.indexOf(s)}">${servers.indexOf(s)+1} · ${esc(s.name)}</button>`).join('')}<button class="arr-chip" id="sadd">+ Add server</button></div>
        ${cur ? `<div class="card"><label class="f"><span>Server name</span><input class="inp" id="sn" value="${esc(cur.name)}"></label>
          ${['radarr', 'sonarr', 'prowlarr', 'bazarr', 'mangarr', 'mangaharbor'].map((svc) => { const c = cur[svc] || {}; return `<h2 style="margin-top:18px">${SVC[svc]}</h2>
            <div class="row"><label class="f grow"><span>Address (with URL base, if any)</span><input class="inp" data-k="${svc}.url" data-ah="${svc}" value="${esc(c.url || '')}" placeholder="http://192.168.1.10:${{ radarr: 7878, sonarr: 8989, prowlarr: 9696, bazarr: 6767, mangarr: (c.flavor === 'kiran' ? 6996 : 8787), mangaharbor: 3000 }[svc]}"></label>
              ${svc === 'mangarr' ? `<label class="f" style="flex:0 0 230px"><span>Which Mangarr</span><select class="inp" data-k="mangarr.flavor">${[['asion', 'Asion001 · port 8787'], ['kiran', 'KiranTheRam · port 6996']].map(([k, l]) => `<option value="${k}" ${(c.flavor || 'asion') === k ? 'selected' : ''}>${l}</option>`).join('')}</select></label>` : ''}

              <label class="f grow" ${svc === 'mangaharbor' ? 'hidden' : ''}><span>API key</span><input class="inp" data-k="${svc}.key" type="password" placeholder="${c.keyHint ? '…' + esc(c.keyHint) + ' (saved, leave empty to keep)' : (svc === 'mangarr' ? 'Mangarr settings → API key' : 'Settings → General → API Key')}" autocomplete="off"></label></div>
            <div class="row"><label class="f grow"><span>Basic auth user (optional)</span><input class="inp" data-k="${svc}.user" value="${esc(c.user || '')}" autocomplete="off"></label>
              <label class="f grow"><span>Basic auth password</span><input class="inp" data-k="${svc}.pass" type="password" placeholder="${c.passSet ? '(saved)' : ''}" autocomplete="new-password"></label></div>
            <div class="row"><label class="switch"><input type="checkbox" data-k="${svc}.selfSigned" ${c.selfSigned ? 'checked' : ''}><span>Allow a self-signed certificate</span></label><div style="flex:1"></div><span class="small" data-res="${svc}"></span><button class="btn sm" data-test="${svc}">Test</button></div>`; }).join('')}
          <div class="row" style="margin-top:18px"><button class="btn primary" id="ssave">Save servers</button>${servers.length > 1 || cur.id ? '<button class="btn danger" id="sdel">Delete server</button>' : ''}</div></div>` : '<div class="empty">No servers yet. Add one, or import an nzb360 backup.</div>'}
        <h2>Import an nzb360 backup</h2>
        <div class="card"><p class="muted small" style="margin-top:0">Pick the backup file from nzb360 (Settings → Backup). It is read here in your browser: JSON, Android settings, zip, gzip, base64 and nzb360's own format. You then choose which connections to use.</p>
          <div class="row"><label class="btn"><input type="file" id="imp" class="hidden">Choose backup file…</label><button class="btn" id="impSrv">From the backups folder…</button></div></div>`;
      $$('[data-s]', body).forEach((b) => { b.onclick = () => { collect(); cur = servers[b.dataset.s]; paint(); }; });
      $('#sadd', body).onclick = () => { collect(); cur = { id: '', name: 'Server ' + (servers.length + 1) }; servers.push(cur); paint(); };
      if (cur) {
        $('#ssave', body).onclick = save;
        if ($('#sdel', body)) $('#sdel', body).onclick = async () => { if (!(await confirmBox('Delete ' + esc(cur.name) + '?', 'Its connections are removed from the hub.', 'Delete', true))) return; servers.splice(servers.indexOf(cur), 1); cur = servers[0]; await persist(); };
        $$('[data-test]', body).forEach((b) => { b.onclick = () => test(b.dataset.test); });
      }
      $('#imp', body).onchange = (e) => importFile(e.target.files[0]);
      $('#impSrv', body).onclick = pickServerFile;
    };
    // copy form fields into cur
    const collect = () => {
      if (!cur || !$('#sn', body)) return;
      cur.name = $('#sn', body).value.trim() || 'Server';
      for (const svc of ['radarr', 'sonarr', 'prowlarr', 'bazarr', 'mangarr', 'mangaharbor']) {
        const v = (k) => $(`[data-k="${svc}.${k}"]`, body);
        const existing = cur[svc];
        const url = v('url').value.trim();
        if (!url) { delete cur[svc]; continue; }
        const c = existing?.url === url ? existing : {};
        cur[svc] = { ...c, url, user: v('user').value.trim(), selfSigned: v('selfSigned').checked, key: v('key').value.trim() || c.key || '', pass: v('pass').value || c.pass || '' };
        if (svc === 'mangarr') cur[svc].flavor = v('flavor').value;
      }
    };
    const payload = () => servers.map((s) => {
      const o = { id: s.id, name: s.name };
      for (const svc of ['radarr', 'sonarr', 'prowlarr', 'bazarr', 'mangarr', 'mangaharbor']) if (s[svc]?.url) o[svc] = { url: s[svc].url, key: s[svc].key || '', user: s[svc].user || '', pass: s[svc].pass || '', selfSigned: !!s[svc].selfSigned, flavor: s[svc].flavor || '' };
      return o;
    });
    const persist = async () => {
      if (saving) return;
      saving = true;
      A.el.inert = true;
      try {
        const index = servers.indexOf(cur);
        const saved = (await api('PUT', '/api/arrdeck/servers', payload())).servers;
        toast('Saved');
        activate(A.el, saved, false, saved[index]?.id || saved[0]?.id || null, 'settings');
      } catch (e) { toast(e.message, 'bad'); }
      finally { saving = false; A.el.inert = false; }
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
        if (!out.isConnected) return;
        if (r.ok && r.flavor && svc === 'mangarr') { const f = $('[data-k="mangarr.flavor"]', body); if (f && f.value !== r.flavor) { f.value = r.flavor; c.flavor = r.flavor; toast('Switched to ' + MGAPI[r.flavor].name + ': that is what answered. Save to keep it.'); } }
        out.innerHTML = r.ok ? `<span class="pill ok">OK</span> ${esc(r.flavor ? MGAPI[r.flavor].name : r.app || SVC[svc])} ${esc(r.version || '')}` : `<span class="pill bad">Failed</span> ${esc(r.error)}`;
      } catch (e) { out.innerHTML = `<span class="pill bad">Failed</span> ${esc(e.message)}`; }
    };
    // a file copied into the hub's backups folder, so it needn't be uploaded from this device
    const pickServerFile = async () => {
      let r;
      try { r = await api('GET', '/api/arrdeck/backup-files'); } catch (e) { return toast(e.message, 'bad'); }
      if (!r.files.length) return toast(`No files in ${r.dir} yet. Copy the nzb360 backup there, then try again.`, 'bad');
      const d = dialog(`<div class="body"><h3>Backups folder</h3><p class="muted small">Files in <code class="mono">${esc(r.dir)}</code>, newest first.</p>
        <div class="cards" style="margin:12px 0">${r.files.map((f, i) => `<label class="setting radio" style="min-height:44px;justify-content:flex-start;gap:12px;cursor:pointer"><input type="radio" name="bpick" value="${i}" ${i ? '' : 'checked'}><span class="mono small" style="word-break:break-all">${esc(f.path)}<br><span class="dim">${new Date(f.modified).toLocaleString()} · ${Math.max(1, Math.round(f.size / 1024))} KB</span></span></label>`).join('')}</div></div>
        <div class="foot"><button class="btn primary" id="bgo">Read it</button><button class="btn" data-close>Cancel</button></div>`, { wide: true });
      $('#bgo', d.el).onclick = async () => {
        const f = r.files[+($('input[name=bpick]:checked', d.el)?.value || 0)];
        try {
          const res = await fetch(B + '/api/arrdeck/backup-files/file?path=' + encodeURIComponent(f.path), { credentials: 'same-origin' });
          if (!res.ok) throw new Error((await res.json().catch(() => ({}))).error || 'HTTP ' + res.status);
          d.close();
          importFile(new File([await res.blob()], f.path.split('/').pop()));
        } catch (e) { toast('Could not read the file: ' + e.message, 'bad'); }
      };
    };
    const importFile = async (file) => {
      if (!file) return;
      let r;
      try { r = await window.ArrDeckImport.parse(new Uint8Array(await file.arrayBuffer())); } catch (e) { return toast('Could not read the backup: ' + e.message, 'bad'); }
      if (!r.found.length) {
        dialog(`<div class="body"><h3>No connections found</h3><p class="muted">No Radarr, Sonarr, Prowlarr or Bazarr address with an API key was found in this file.</p>${r.keys.length ? `<details><summary class="small muted">Setting names in the file (no values)</summary><pre class="log">${esc(r.keys.slice(0, 200).join('\n'))}</pre></details>` : ''}</div><div class="foot"><button class="btn" data-close>Close</button></div>`);
        return;
      }
      const by = (svc) => r.found.filter((f) => f.svc === svc);
      const d = dialog(`<div class="body"><h3>Import from nzb360</h3><p class="muted small">Pick one connection per app. Keys are shown by their last 4 characters.</p>
        ${['radarr', 'sonarr', 'prowlarr', 'bazarr'].map((svc) => by(svc).length ? `<h2 style="margin:14px 0 6px">${SVC[svc]}</h2>${by(svc).map((f, i) => `<label class="radio" style="margin:6px 0;display:flex"><input type="radio" name="${svc}" value="${i}" ${i === 0 ? 'checked' : ''}><span class="mono small">${esc(f.url)}${f.local ? ' (local)' : ''} · key …${esc(f.key.slice(-4))}</span></label>`).join('')}<label class="radio" style="margin:6px 0;display:flex"><input type="radio" name="${svc}" value="-1"><span class="small">Don't import</span></label>` : '').join('')}
        <label class="f" style="margin-top:14px"><span>Import into</span><select class="inp" id="into">${cur ? `<option value="cur">${esc(cur.name)} (replaces its connections)</option>` : ''}<option value="new">A new server</option></select></label></div>
        <div class="foot"><button class="btn primary" id="igo">Import and test</button><button class="btn" data-close>Cancel</button></div>`);
      $('#igo', d.el).onclick = async () => {
        collect();
        let target = cur;
        if (!cur || $('#into', d.el).value === 'new') { target = { id: '', name: 'nzb360' + (servers.some((s) => s.name === 'nzb360') ? ' ' + (servers.length + 1) : '') }; servers.push(target); }
        for (const svc of ['radarr', 'sonarr', 'prowlarr', 'bazarr']) {
          const pick = $(`input[name=${svc}]:checked`, d.el);
          if (!pick || pick.value === '-1') continue;
          const f = by(svc)[Number(pick.value)];
          target[svc] = { url: f.url, key: f.key, user: f.user, pass: f.pass, selfSigned: false };
        }
        cur = target;
        d.close();
        paint();
        for (const svc of ['radarr', 'sonarr', 'prowlarr', 'bazarr']) if (cur[svc]) test(svc);
        toast('Imported: check the tests, then Save');
      };
    };
    paint();
  }

  return { mount, show(el, servers, person, sid, tab) {
    Object.assign(A, {el, servers, person, sid, tab});
    draw();
  }};
})();
