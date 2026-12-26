'use strict';
// Places: one list of locations for all your phones, and one press to start the way there. In the
// RaidPilot app the phone itself starts the map app (s71hub:go); in other browsers a link does.
// Shown by hub.js, whose helpers it uses.

const PL = {
  d: null, here: null, group: '', q: '', map: false,
  // The map apps, by the names the hub and the phone app know them by. pkg: on Android.
  apps: {
    vela: { name: 'Vela Maps', pkg: 'app.vela' },
    ungoogled: { name: 'Ungoogled Maps', pkg: 'org.ungoogled.android.apps.maps' },
    waze: { name: 'Waze', pkg: 'com.waze' },
    google: { name: 'Google Maps', pkg: 'com.google.android.apps.maps' },
    organic: { name: 'Organic Maps', pkg: 'app.organicmaps' },
    comaps: { name: 'CoMaps', pkg: 'app.comaps' },
    osmand: { name: 'OsmAnd', pkg: 'net.osmand.plus' },
    here: { name: 'HERE WeGo', pkg: 'com.here.app.maps' },
    magic: { name: 'Magic Earth', pkg: 'com.generalmagic.magicearth' },
  },
  modes: { '': 'By car', w: 'On foot', b: 'By bicycle' },
  inApp: / S71HubApp\//.test(navigator.userAgent),
  android: /Android/.test(navigator.userAgent),
  apple: /iPhone|iPad|Macintosh/.test(navigator.userAgent),
};
const plChoice = () => localStorage.getItem('s71.places.app') || '';
const plLL = (p) => (p.lat != null ? `${p.lat},${p.lon}` : '');

/** The link that starts the way to a place in one app, for this device. "" when there's none. */
function plGo(p, app, mode = p.mode || '') {
  const at = plLL(p), to = at || encodeURIComponent(p.address), a = PL.apps[app];
  if (app === 'waze') {
    const u = `waze.com/ul?${at ? 'll=' : 'q='}${to}&navigate=yes`;
    return PL.android ? `intent://${u}#Intent;scheme=https;package=${a.pkg};S.browser_fallback_url=${encodeURIComponent('https://' + u)};end` : 'https://' + u;
  }
  if (PL.android) {
    if (['organic', 'comaps', 'here', 'magic'].includes(app)) return `intent:${at || '0,0'}?q=${at ? to + encodeURIComponent(`(${p.name})`) : to}#Intent;scheme=geo;package=${a.pkg};end`;
    return `intent:q=${to}&mode=${mode || 'd'}#Intent;scheme=google.navigation;package=${a.pkg};end`;
  }
  if (app === 'google') return `https://www.google.com/maps/dir/?api=1&destination=${to}&travelmode=${{ w: 'walking', b: 'bicycling' }[mode] || 'driving'}&dir_action=navigate`;
  if (app === 'apple') return `https://maps.apple.com/?daddr=${to}&dirflg=${mode === 'w' ? 'w' : 'd'}`;
  if (app === 'osm') return at ? `https://www.openstreetmap.org/directions?to=${to}` : `https://www.openstreetmap.org/search?query=${to}`;
  return '';
}
const plHereApps = () => (PL.android ? Object.keys(PL.apps) : PL.apple ? ['apple', 'google', 'waze', 'osm'] : ['google', 'waze', 'osm']);
const plAppName = (k) => PL.apps[k]?.name || { apple: 'Apple Maps', osm: 'OpenStreetMap' }[k] || '';

/** For the RaidPilot app: the place itself, so that the phone needs no list for it. */
const plPhone = (p) => 's71hub:go?' + ['name', 'lat', 'lon', 'address', 'mode', 'app'].filter((k) => p[k] != null && p[k] !== '').map((k) => k + '=' + encodeURIComponent(p[k])).join('&');

function plStart(p) {
  if (PL.inApp) { location.href = plPhone(p); return; }
  const app = p.app && plHereApps().includes(p.app) ? p.app : plChoice();
  if (app && plHereApps().includes(app)) return plOpen(plGo(p, app));
  plPick(p);
}
function plOpen(link) { if (/^intent:/.test(link)) location.href = link; else window.open(link, '_blank', 'noopener,noreferrer'); }

/** Which map app, for this once or from now on. */
function plPick(p) {
  if (PL.inApp) { location.href = plPhone(p) + '&pick=1'; return; }
  const d = dialog(`<div class="body"><h3>${esc(p.name)}</h3>
    <p class="muted" style="margin-top:0">${PL.android ? 'Start the way there with:' : 'Open the way there in:'}</p>
    <div class="cards">${plHereApps().map((k) => `<button class="nv" data-app="${k}"><span>${esc(plAppName(k))}</span>${k === plChoice() ? '<span class="pill">used last time</span>' : ''}</button>`).join('')}</div>
    <label class="radio" style="margin-top:12px"><input type="checkbox" id="plKeep" checked><span>Use it from now on in this browser</span></label>
    ${PL.android ? `<p class="small muted">A browser can't see which map apps you have. The RaidPilot app can: there, Places shows only the ones on that phone.${plLL(p) ? ` <a href="geo:${plLL(p)}?q=${plLL(p)}">Let Android ask</a>` : ''}</p>` : '<p class="small muted">On your phones, open Places in the RaidPilot app: it starts the map app on that phone.</p>'}</div>
    <div class="foot"><button class="btn" data-close>Close</button></div>`);
  $$('[data-app]', d.el).forEach((b) => { b.onclick = () => {
    if ($('#plKeep', d.el).checked) localStorage.setItem('s71.places.app', b.dataset.app);
    d.close(); plOpen(plGo(p, b.dataset.app));
  }; });
}

function plFar(p) {
  if (!PL.here || p.lat == null) return Infinity;
  const r = Math.PI / 180, x = (p.lon - PL.here[1]) * r * Math.cos((p.lat + PL.here[0]) / 2 * r), y = (p.lat - PL.here[0]) * r;
  return Math.hypot(x, y) * 6371008;
}
const plPos = (o = {}) => new Promise((ok, no) => {
  if (!navigator.geolocation || !isSecureContext) return no(new Error('A browser gives its position only on an https address'));
  navigator.geolocation.getCurrentPosition((g) => { PL.here = [g.coords.latitude, g.coords.longitude]; ok(PL.here); },
    (e) => no(new Error(e.code === 1 ? "This browser isn't allowed to see where you are" : "This device doesn't know where it is now")), { timeout: 12000, maximumAge: 60000, ...o });
});
const plText = (s) => esc(s).replace(/\bhttps?:\/\/[^\s<]+[^\s<.,;)]/g, (u) => `<a href="${u}" target="_blank" rel="noopener noreferrer">${u}</a>`)
  .replace(/(^|[\s(])(\+?\d[\d ()-]{6,}\d)(?=$|[\s,.;)])/g, (_, b, n) => `${b}<a href="tel:${n.replace(/[^\d+]/g, '')}">${n}</a>`);
const plFace = (p) => `<span class="pl-face" aria-hidden="true">${p.icon ? esc(p.icon) : icon('places', 20)}</span>`;
const plSub = (p) => [PL.here && p.lat != null ? tlKm(plFar(p)) : '', p.address || p.about.split('\n')[0]].filter(Boolean).join(' · ');

async function pagePlaces(el, pg, sub) {
  let map = null;
  const load = async () => { PL.d = await api('GET', '/api/places'); PL.d.places.forEach((p) => { p.about ||= ''; p.files ||= []; }); };
  pg.onLeave = () => { map?.remove(); map = null; };
  await load();
  if (pg.dead) return;
  const one = (id) => PL.d.places.find((p) => p.id === id);
  const go = (to) => { history.replaceState(null, '', '#/places' + to); };

  const shown = () => {
    const words = PL.q.toLowerCase().split(/\s+/).filter(Boolean);
    const list = PL.d.places.filter((p) => (!PL.group || (PL.group === '*' ? p.star : p.group === PL.group))
      && words.every((w) => `${p.name} ${p.address || ''} ${p.about} ${p.group || ''}`.toLowerCase().includes(w)));
    return PL.here ? list.sort((a, b) => (b.star || 0) - (a.star || 0) || plFar(a) - plFar(b)) : list;
  };
  const rows = () => shown().map((p) => `<div class="card pl-row" data-id="${p.id}">
      <button class="pl-open" data-open>${plFace(p)}<span class="pl-txt"><b dir="auto">${esc(p.name)}${p.star ? ' <span class="pl-star" title="Favourite">★</span>' : ''}</b>
        <span class="small muted" dir="auto">${esc(plSub(p))}</span>
        <span class="small dim">${[p.group ? esc(p.group) : '', p.files.length ? `${p.files.length} ${p.files.length === 1 ? 'file' : 'files'}` : '', p.mode ? PL.modes[p.mode] : ''].filter(Boolean).join(' · ')}</span></span></button>
      <span class="pl-do"><button class="btn primary" data-start>Navigate</button><button class="btn pl-more" data-pick title="With another map app" aria-label="With another map app">${icon('down', 16)}</button></span></div>`).join('');

  const drawList = () => {
    const box = $('#plList', el);
    if (!box) return;
    map?.remove(); map = null;
    if (PL.map) return void drawMap(box);
    const n = PL.d.places.length;
    box.className = 'cards';
    box.innerHTML = n ? rows() || '<p class="muted">Nothing matches.</p>' : `<div class="card pl-none"><h3>No places yet</h3>
      <p class="muted">Add home, work, the school, a clinic: anything you drive to. Then all your phones have the same list, and one press starts the way there.</p>
      <div class="row"><button class="btn primary" id="plFirst">Add a place</button><button class="btn" id="plFile">Bring in a file</button>${PL.d.timeline ? `<button class="btn" id="plTl">Copy the ${PL.d.timeline} from the Timeline</button>` : ''}</div>
      <p class="small muted">A file can be GPX, KML, KMZ, GeoJSON or CSV: what Organic Maps, OsmAnd, Google My Maps and Google Takeout (“Saved”) give you.</p></div>`;
    $$('.pl-row', box).forEach((r) => {
      const p = one(r.dataset.id);
      $('[data-open]', r).onclick = () => { go('/' + p.id); show(p); };
      $('[data-start]', r).onclick = () => plStart(p);
      $('[data-pick]', r).onclick = () => plPick(p);
    });
    if ($('#plFirst', box)) { $('#plFirst', box).onclick = () => edit({}); $('#plFile', box).onclick = file; if ($('#plTl', box)) $('#plTl', box).onclick = timeline; }
  };
  const newMap = async (box) => {
    await loadLeaflet();
    if (pg.dead) return null;
    const m = L.map(box, { zoomControl: true, attributionControl: true });
    m.attributionControl.setPrefix('<a href="https://leafletjs.com" target="_blank" rel="noopener">Leaflet</a>');
    L.tileLayer(PL.d.tileUrl, { maxZoom: 19, attribution: PL.d.customTiles ? esc(PL.d.attribution) : TL_OSM_CREDIT, referrerPolicy: 'strict-origin-when-cross-origin' }).addTo(m);
    return m;
  };
  const dot = (at, p = {}) => L.marker(at, { icon: L.divIcon({ className: 'pl-pin', html: `<span><i>${p.icon ? esc(p.icon) : '●'}</i></span>`, iconSize: [30, 38], iconAnchor: [15, 38], tooltipAnchor: [0, -36] }), draggable: !!p.drag, title: p.name || '' });
  const drawMap = async (box) => {
    box.className = 'card tl-mapbox';
    box.innerHTML = '<div class="tl-map pl-map"></div>';
    map = await newMap(box.firstChild).catch((e) => { toast(e.message, 'bad'); return null; });
    if (!map) return;
    const list = shown().filter((p) => p.lat != null);
    list.forEach((p) => dot([p.lat, p.lon], p).addTo(map).bindTooltip(esc(p.name)).on('click', () => { go('/' + p.id); show(p); }));
    if (list.length) map.fitBounds(L.latLngBounds(list.map((p) => [p.lat, p.lon])).pad(0.2), { maxZoom: 15 }); else map.setView(PL.here || [24.5, 54.4], 6);
    const blind = shown().length - list.length;
    if (blind) toast(`${blind} without a position: the list shows them`);
  };

  const draw = () => {
    const groups = [...new Set(PL.d.places.map((p) => p.group).filter(Boolean))].sort((a, b) => a.localeCompare(b));
    if (PL.group && PL.group !== '*' && !groups.includes(PL.group)) PL.group = '';
    const stars = PL.d.places.some((p) => p.star);
    el.innerHTML = `<h1>Places</h1><p class="sub">One list for all your phones: press Navigate, and the map app on that phone starts.</p>
      ${PL.d.error ? `<div class="err">${esc(PL.d.error)}</div>` : ''}
      <div class="row pl-top"><input class="inp" id="plQ" type="search" placeholder="Search" aria-label="Search places" value="${esc(PL.q)}"><button class="btn primary" id="plAdd">Add a place</button>
        <button class="btn" id="plMap">${PL.map ? 'List' : 'Map'}</button><button class="btn" id="plNear" title="The nearest first">Nearest</button><button class="btn" id="plMore">More…</button></div>
      ${groups.length || stars ? `<div class="chips pl-groups">${[['', 'All'], ...(stars ? [['*', '★ Favourites']] : []), ...groups.map((g) => [g, g])].map(([k, t]) => `<button class="chip ${PL.group === k ? 'on' : ''}" data-g="${esc(k)}">${esc(t)}</button>`).join('')}</div>` : ''}
      <div id="plList"></div>`;
    $('#plQ', el).oninput = (e) => { PL.q = e.target.value; drawList(); };
    $('#plAdd', el).onclick = () => edit({});
    $('#plMap', el).onclick = () => { PL.map = !PL.map; draw(); };
    $('#plNear', el).onclick = async () => { try { await plPos(); drawList(); } catch (e) { toast(e.message, 'bad'); } };
    $('#plMore', el).onclick = more;
    $$('[data-g]', el).forEach((b) => { b.onclick = () => { PL.group = b.dataset.g; draw(); }; });
    drawList();
  };

  // ---------- one place ----------
  const src = (p, f, save) => `/api/places/${p.id}/files/${f.id}${save ? '?save=1' : ''}`;
  const isPic = (f) => /\.(jpe?g|png|gif|webp|avif)$/i.test(f.name);
  const show = (p) => {
    const pics = p.files.filter(isPic), rest = p.files.filter((f) => !isPic(f));
    const d = dialog(`<div class="body"><div class="pl-head">${plFace(p)}<h3 dir="auto">${esc(p.name)}</h3></div>
      <p class="muted" dir="auto" style="margin-top:0">${esc([p.group, p.address].filter(Boolean).join(' · '))}${p.lat != null ? `${p.group || p.address ? '<br>' : ''}<button class="btn sm link" id="plCopy" title="Copy the position" style="padding:0">${plLL(p)}</button>` : ''}${PL.here && p.lat != null ? ` · ${tlKm(plFar(p))} away` : ''}</p>
      ${p.about ? `<p class="pl-about" dir="auto">${plText(p.about)}</p>` : ''}
      ${pics.length ? `<div class="pl-pics">${pics.map((f) => `<a href="${src(p, f)}" target="_blank" rel="noopener"><img src="${src(p, f)}" alt="${esc(f.name)}" loading="lazy"></a>`).join('')}</div>` : ''}
      ${rest.map((f) => `<div class="setting"><div class="t"><a href="${src(p, f)}" target="_blank" rel="noopener">${esc(f.name)}</a><span class="small muted">${bytes(f.size)}</span></div></div>`).join('')}</div>
      <div class="foot pl-foot"><button class="btn primary" id="plNow">Navigate now</button><button class="btn" id="plWith">With…</button><button class="btn" id="plEdit">Edit</button><button class="btn danger" id="plDel">Delete</button><button class="btn" data-close>Close</button></div>`);
    d.el.parentNode.addEventListener('click', () => { if (!d.el.isConnected) go(''); });
    $('#plNow', d.el).onclick = () => plStart(p);
    $('#plWith', d.el).onclick = () => plPick(p);
    if ($('#plCopy', d.el)) $('#plCopy', d.el).onclick = () => ptCopy(plLL(p)); // pctools.js
    $('#plEdit', d.el).onclick = () => { d.close(); go(''); edit(p); };
    $('#plDel', d.el).onclick = async () => {
      if (!await confirmBox('Delete this place?', `<b dir="auto">${esc(p.name)}</b> goes from the list on all your phones${p.files.length ? ', with its files' : ''}.`, 'Delete', true)) return;
      try { await api('DELETE', '/api/places/' + p.id); d.close(); go(''); await load(); draw(); } catch (e) { toast(e.message, 'bad'); }
    };
  };

  // ---------- adding and changing ----------
  const edit = async (p) => {
    const v = { ...p, files: [...(p.files || [])] }, add = [], gone = [];
    const groups = [...new Set(PL.d.places.map((x) => x.group).filter(Boolean))].sort();
    const d = dialog(`<div class="body"><h3>${p.id ? 'Change this place' : 'Add a place'}</h3><div class="pl-edit"><div>
      <label class="f"><span>Where is it?</span><input class="inp" id="plWhere" dir="auto" autocomplete="off" placeholder="Paste a map link, or type a name or address"></label>
      <div class="pl-hits" id="plHits"></div>
      <div class="row" style="margin:0 0 12px"><button class="btn sm" id="plOSM">Search OpenStreetMap</button><button class="btn sm" id="plHere">Where I am now</button></div>
      <p class="small muted" id="plAt" style="margin-top:0"></p>
      <label class="f"><span>Name</span><input class="inp" id="plName" dir="auto" maxlength="120" value="${esc(v.name || '')}"></label>
      <label class="f"><span>Address <span class="dim">(needed only without a position on the map)</span></span><input class="inp" id="plAddr" dir="auto" maxlength="300" value="${esc(v.address || '')}"></label>
      <label class="f"><span>Description</span><textarea class="inp" id="plAbout" dir="auto" rows="5" placeholder="Gate code, floor, where to park, a phone number…">${esc(v.about || '')}</textarea></label></div><div>
      <div class="tl-map pl-map" id="plPickMap"></div><p class="small muted" style="margin:6px 0 12px">Click the map to put the pin there, or drag the pin.</p>
      <div class="row pl-two"><label class="f"><span>Group</span><input class="inp" id="plGroup" dir="auto" maxlength="60" list="plGroups" value="${esc(v.group || (PL.group !== '*' ? PL.group : ''))}"><datalist id="plGroups">${groups.map((g) => `<option value="${esc(g)}">`).join('')}</datalist></label>
        <label class="f pl-emoji"><span>Emoji</span><input class="inp" id="plIcon" maxlength="16" value="${esc(v.icon || '')}" placeholder="🏠"></label></div>
      <div class="row pl-two"><label class="f"><span>How you go there</span><select class="inp" id="plMode">${Object.entries(PL.modes).map(([k, t]) => `<option value="${k}" ${k === (v.mode || '') ? 'selected' : ''}>${t}</option>`).join('')}</select></label>
        <label class="f"><span>Always with</span><select class="inp" id="plApp"><option value="">Each phone's own choice</option>${Object.entries(PL.apps).map(([k, a]) => `<option value="${k}" ${k === v.app ? 'selected' : ''}>${esc(a.name)}</option>`).join('')}</select></label></div>
      <label class="switch" style="margin:0 0 12px"><input type="checkbox" id="plStar" ${v.star ? 'checked' : ''}><span>Favourite: at the top of the list</span></label>
      <div id="plFiles"></div><label class="btn sm">Attach files<input type="file" id="plUp" multiple hidden></label></div></div>
      <div class="err hidden" style="margin-top:12px"></div></div>
      <div class="foot"><button class="btn primary" id="plSave">Save</button><button class="btn" data-close>Cancel</button></div>`, { wide: true });
    const $d = (s) => $(s, d.el), err = $d('.err');
    let m = null, pin = null;
    const at = (la, lo, move) => {
      v.lat = Math.round(la * 1e6) / 1e6; v.lon = Math.round(lo * 1e6) / 1e6;
      $d('#plAt').textContent = `Position: ${plLL(v)}`;
      if (!m) return;
      if (!pin) { pin = dot([la, lo], { drag: true, icon: v.icon }).addTo(m); pin.on('dragend', () => { const g = pin.getLatLng(); at(g.lat, g.lng); }); } else pin.setLatLng([la, lo]);
      if (move) m.setView([la, lo], Math.max(m.getZoom(), 16));
    };
    const files = () => {
      $d('#plFiles').innerHTML = [...v.files.map((f, i) => [f, `o${i}`]), ...add.map((f, i) => [f, `n${i}`])].map(([f, k]) => `<div class="chip" style="margin:0 6px 6px 0"><span dir="auto">${esc(f.name)}</span> <span class="dim">${bytes(f.size)}</span><button class="x" data-rm="${k}" aria-label="Remove ${esc(f.name)}">×</button></div>`).join('');
      $$('[data-rm]', d.el).forEach((b) => { b.onclick = () => { const i = +b.dataset.rm.slice(1); if (b.dataset.rm[0] === 'o') gone.push(v.files.splice(i, 1)[0]); else add.splice(i, 1); files(); }; });
    };
    files();
    const take = (h) => {
      if (h.lat != null) at(h.lat, h.lon, true);
      if (h.name && !$d('#plName').value.trim()) $d('#plName').value = h.name;
      if (h.address && !$d('#plAddr').value.trim()) $d('#plAddr').value = h.address;
      $d('#plHits').innerHTML = '';
    };
    const hits = (list, none) => {
      $d('#plHits').innerHTML = list.map((h, i) => `<button class="pl-hit" data-h="${i}"><b dir="auto">${esc(h.name)}</b><span class="small muted" dir="auto">${esc([h.kind, h.m ? tlKm(h.m) : '', h.address].filter(Boolean).join(' · '))}</span></button>`).join('') || (none ? `<p class="small muted">${none}</p>` : '');
      $$('[data-h]', d.el).forEach((b) => { b.onclick = () => take(list[+b.dataset.h]); });
    };
    const centre = () => { const c = m?.getCenter(); return c ? `&lat=${c.lat.toFixed(5)}&lon=${c.lng.toFixed(5)}` : ''; };
    let no = 0, wait = null;
    const look = async (osm) => {
      const q = $d('#plWhere').value.trim(), mine = ++no;
      if (q.length < 2) return hits([]);
      try {
        if (/^(https?:|geo:|google\.navigation:|waze:)|https?:\/\/|^[(\s]*[-+]?\d{1,3}(\.\d+)?\s*°?\s*[NS]?\s*[,; ]|^[2-9CFGHJMPQRVWX]{8}\+/i.test(q)) {
          const x = await api('POST', '/api/places/read', { text: q });
          if (mine !== no) return;
          if (x.lat != null) { take(x); return toast('The position is on the map'); }
          $d('#plWhere').value = x.search; if (!$d('#plName').value.trim()) $d('#plName').value = x.name || '';
          return look(false);
        }
        const r = await api('GET', `/api/places/search?q=${encodeURIComponent(q)}${osm ? '&osm=1' : ''}${centre()}`);
        if (mine === no) hits(r.found, osm ? 'OpenStreetMap doesn\'t know that. Try fewer words, or put the pin on the map.' : PL.d.names ? 'Not in the lists of shops and places near the middle of the map. Try OpenStreetMap.' : '');
      } catch (e) { if (mine === no) hits([], esc(e.message)); }
    };
    $d('#plWhere').oninput = () => { clearTimeout(wait); wait = setTimeout(() => look(false), 450); };
    $d('#plWhere').onkeydown = (e) => { if (e.key === 'Enter') { e.preventDefault(); clearTimeout(wait); look(false); } };
    $d('#plOSM').title = 'What you typed goes to OpenStreetMap\'s server';
    $d('#plOSM').onclick = () => look(true);
    $d('#plHere').onclick = async () => { try { const h = await plPos({ maximumAge: 5000, enableHighAccuracy: true }); at(h[0], h[1], true); } catch (e) { toast(e.message, 'bad'); } };
    $d('#plUp').onchange = (e) => { for (const f of e.target.files) if (f.size > 50 * 1024 * 1024) toast(`${f.name} is larger than 50 MB`, 'bad'); else add.push(f); e.target.value = ''; files(); };
    newMap($d('#plPickMap')).then((x) => {
      if (!x) return;
      if (!d.el.isConnected) return x.remove();
      m = x;
      const near = PL.d.places.find((q) => q.lat != null);
      m.setView(v.lat != null ? [v.lat, v.lon] : PL.here || (near ? [near.lat, near.lon] : [24.5, 54.4]), v.lat != null ? 16 : PL.here || near ? 12 : 6);
      if (v.lat != null) at(v.lat, v.lon);
      m.on('click', (e) => at(e.latlng.lat, e.latlng.lng));
    }).catch(() => { $d('#plPickMap').textContent = 'The map can\'t be shown. A link or numbers work without it.'; });
    if (!p.id) $d('#plWhere').focus();
    $d('#plSave').onclick = async () => {
      const b = $d('#plSave');
      err.classList.add('hidden'); b.disabled = true;
      try {
        const body = { name: $d('#plName').value, lat: v.lat, lon: v.lon, address: $d('#plAddr').value, about: $d('#plAbout').value, group: $d('#plGroup').value, icon: $d('#plIcon').value, mode: $d('#plMode').value, app: $d('#plApp').value, star: $d('#plStar').checked };
        const saved = await api(v.id ? 'PUT' : 'POST', '/api/places' + (v.id ? '/' + v.id : ''), body);
        v.id = saved.id; // a file that fails doesn't add the place twice
        while (gone.length) { await api('DELETE', `/api/places/${v.id}/files/${gone[0].id}`).catch((e) => { if (e.status !== 404) throw e; }); gone.shift(); }
        while (add.length) { b.textContent = `Sending ${add[0].name}…`; v.files.push(await api('POST', `/api/places/${v.id}/files?name=${encodeURIComponent(add[0].name)}`, undefined, add[0])); add.shift(); files(); }
        d.close(); m?.remove(); toast('Saved'); await load(); draw();
      } catch (e) { err.textContent = e.message; err.classList.remove('hidden'); b.disabled = false; b.textContent = 'Save'; }
    };
  };

  // ---------- files and the Timeline ----------
  const file = () => {
    const i = Object.assign(document.createElement('input'), { type: 'file', accept: '.gpx,.kml,.kmz,.geojson,.json,.csv,.zip', multiple: true });
    i.onchange = async () => {
      let read = 0, added = 0, blind = 0;
      try { for (const f of i.files) { const r = await api('POST', '/api/places/import?name=' + encodeURIComponent(f.name), undefined, f); read += r.read; added += r.added; blind += r.noPosition; } } catch (e) { toast(e.message, 'bad'); }
      await load(); draw();
      if (read) confirmBox('Brought in', `${added} of ${read} places are new${read > added ? '; the others were in the list already' : ''}.${blind ? ` ${blind} came with a name only, which is how Google writes its lists. The map app looks for the name when you start. For an exact position, open the place, <b>Edit</b>, and put the pin on the map.` : ''}`, 'OK');
    };
    i.click();
  };
  const timeline = async () => { try { const r = await api('POST', '/api/places/timeline', {}); await load(); draw(); toast(r.added ? `${r.added} added` : 'All of them are in the list already'); } catch (e) { toast(e.message, 'bad'); } };
  const more = () => {
    const d = dialog(`<div class="body"><h3>Places</h3><div class="cards">
      <button class="nv" id="plM1"><span>Bring in a file</span></button>${PL.d.timeline ? '<button class="nv" id="plM2"><span>Copy the Timeline\'s named places</span></button>' : ''}
      ${PL.d.places.length ? ['gpx', 'kml', 'geojson'].map((x) => `<a class="nv" href="/api/places/export/${x}" download><span>Download as ${{ gpx: 'GPX (OsmAnd, Organic Maps)', kml: 'KML (Google My Maps, Google Earth)', geojson: 'GeoJSON (everything but the files)' }[x]}</span></a>`).join('') : ''}</div>
      <h4>On your phones</h4><p class="muted" style="margin-top:4px">Open <b>Places</b> in the RaidPilot app. It keeps the list on the phone, so it works without a connection, and shows the map apps that phone has. Give a place an icon on the home screen, and one press starts the way there.</p>
      <p class="muted">So that it really starts at once: in <b>Vela</b>, Settings → Navigation → <b>Links from other apps</b> → <b>Start navigation</b>. Waze and Ungoogled Maps start by themselves.</p></div>
      <div class="foot"><button class="btn" data-close>Close</button></div>`);
    $('#plM1', d.el).onclick = () => { d.close(); file(); };
    if ($('#plM2', d.el)) $('#plM2', d.el).onclick = () => { d.close(); timeline(); };
  };

  draw();
  if (sub === 'new') { go(''); edit({}); } else if (sub && one(sub)) show(one(sub));
  every(pg, 30000, async () => { if ($('.backdrop')) return; const r = await api('GET', '/api/places?rev=' + PL.d.rev).catch(() => null); if (r && !r.same) { await load(); draw(); } });
}
