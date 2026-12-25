/* global $, L, api, dialog, esc, toast, tlDate */
// Timeline → Settings: past years from a Google export (timeline_google.go). Files are read one after
// another, then a map asks "is this you?", and only a yes keeps them.

const gglCard = () => `<h2>Past years from Google</h2>
  <div class="setting"><div class="txt"><b>Bring in your Google Timeline</b><span>Old exports from <a href="https://takeout.google.com" target="_blank" rel="noopener noreferrer">Google Takeout</a> and new ones from the phone both work: choose the ZIP as it is, or the files <b>Records.json</b>, the months in <b>Semantic Location History</b>, or <b>Timeline.json</b>. You see it on a map first. Times your phone recorded for RaidPilot itself stay as they are.</span></div>
    <label class="btn"><input type="file" id="tsGoogle" class="hidden" accept=".json,.zip,application/json,application/zip" multiple>Choose files…</label></div>
  <details class="note"><summary>How to get the file from your phone</summary><p style="margin-bottom:0">Since 2024 Google keeps the Timeline on the phone. Android: Settings, Location, Location services, Timeline, <b>Export Timeline data</b>. iPhone: in Google Maps, your picture, Your Timeline, the three dots, Location and privacy settings, <b>Export Timeline data</b>.</p></details>`;

// gglSmaller packs a large file before it's sent: these shrink to a tenth or less, and Cloudflare
// lets no more than 100 MB through at once.
async function gglSmaller(f) {
  if (f.size < 1e6 || /\.zip$/i.test(f.name) || !window.CompressionStream) return { body: f, gz: '' };
  return { body: await new Response(f.stream().pipeThrough(new CompressionStream('gzip'))).blob(), gz: '&gz=1' };
}

async function gglFiles(files, newMap, done) {
  const n = (c, one, many) => `${c.toLocaleString()} ${c === 1 ? one : many || one + 's'}`;
  const forget = () => api('DELETE', '/api/timeline/google').catch(() => {});
  let left = false;
  const w = dialog('<div class="body"><h3>Reading Google\'s files</h3><p class="muted" id="ggNow" aria-live="polite"></p><div class="bar"><i id="ggBar"></i></div></div><div class="foot"><button class="btn" data-close>Cancel</button></div>');
  w.el.parentNode.addEventListener('click', (e) => { if (e.target.closest('[data-close]') || e.target === w.el.parentNode) left = true; });
  const say = (t, part) => { if (!left) { $('#ggNow', w.el).textContent = t; $('#ggBar', w.el).style.width = Math.round(part * 100) + '%'; } };
  let v;
  try {
    for (const [i, f] of files.entries()) {
      const which = files.length > 1 ? ` (${i + 1} of ${files.length})` : '';
      say(`Packing ${f.name}${which}…`, i / files.length);
      const { body, gz } = await gglSmaller(f);
      if (left) { forget(); return; }
      say(`Reading ${f.name}${which}…${body.size > 2e7 ? ' This can take some minutes.' : ''}`, (i + .5) / files.length);
      await api('POST', `/api/timeline/google/file?${i ? '' : 'new=1'}${files.length === 1 ? '&one=1' : ''}${gz}`, undefined, body);
      if (left) { forget(); return; }
    }
    say('Putting it in order…', 1);
    v = await api('GET', '/api/timeline/google');
  } catch (e) { if (!left) { w.close(); toast(e.message, 'bad'); } forget(); return; }
  if (left) { forget(); return; }
  w.close();

  const years = Object.entries(v.years).sort().map(([y, d]) => `<span class="gg-year"><b>${y}</b> ${n(d, 'day')}</span>`).join('');
  let kept = false;
  const d = dialog(`<div class="body"><h3>Is this where you've been?</h3>
      <p class="muted" style="margin-top:0">${n(v.days, 'day')} from ${tlDate(v.first)} to ${tlDate(v.last)}${v.newDays < v.days ? `, ${v.newDays ? n(v.newDays, 'of them is', 'of them are') : 'none of them is'} new here` : ''}.${v.names ? ` Google's names for ${n(v.names, 'place')} are offered for stays nearby.` : ''}</p>
      ${v.keepDays ? `<div class="err">The Timeline deletes days older than ${n(v.keepDays, 'day')}, so older ones would soon be gone again. Set <b>Keep days for</b> to Forever first, under Privacy.</div>` : ''}
      <div id="ggMap" class="tl-map tl-small"></div><div class="gg-years">${years}</div></div>
      <div class="foot"><button class="btn primary" id="ggAdd">Add to the Timeline</button><button class="btn" data-close>Cancel</button></div>`, { wide: true });
  d.el.parentNode.addEventListener('click', (e) => { if (!kept && (e.target.closest('[data-close]') || e.target === d.el.parentNode)) forget(); });
  $('#ggAdd', d.el).onclick = async (e) => {
    const b = e.target;
    b.disabled = true;
    try {
      let r = await api('POST', '/api/timeline/google');
      kept = true;
      while (r.keeping) {
        b.textContent = `Adding ${Math.round(100 * (r.done || 0) / r.total)}%`;
        await new Promise((go) => { setTimeout(go, 700); });
        r = await api('GET', '/api/timeline/google');
      }
      d.close();
      if (r.error) toast(r.error, 'bad'); else toast(r.added ? 'Your past years are in the Timeline' : 'The Timeline had all of it already');
      await done(v.last);
    } catch (x) { b.disabled = false; b.textContent = 'Add to the Timeline'; toast(x.message, 'bad'); }
  };
  const m = await newMap($('#ggMap', d.el)).catch(() => null);
  if (!m) return;
  const dots = L.featureGroup(v.dots.map((p) => L.circleMarker(p, { radius: 3, stroke: false, fillColor: '#ff8c2f', fillOpacity: 0.7 }))).addTo(m);
  m.fitBounds(dots.getBounds().pad(0.1), { maxZoom: 14 });
}
