'use strict';
// Settings → Nightly check: what RaidPilot found when it went through itself (nightcheck.go). Uses the
// helpers in hub.js, which is loaded after this and calls pageCheckup.
const CK_STATE = { bad: ['Broken', 'bad'], warn: ['Look at it', 'warn'], ok: ['Fine', 'ok'], skip: ['Not tested', ''] };
const ckPills = (r) => (r.bad ? `<span class="pill bad">${r.bad} broken</span> ` : '') + (r.warn ? `<span class="pill warn">${r.warn} to look at</span> ` : '')
  + (r.bad || r.warn ? '' : r.ok ? '<span class="pill ok">All fine</span>' : '<span class="pill">Nothing tested</span>');
const ckTook = (r) => { const s = Math.max(1, Math.round((new Date(r.end) - new Date(r.start)) / 1000)); return s < 90 ? s + ' s' : Math.round(s / 60) + ' min'; };

async function pageCheckup(el, pg) {
  let d, rep = null, pick = '';
  const open = new Set(), folded = new Set();
  const load = async () => {
    d = await api('GET', '/api/checkup');
    const id = d.reports.some((r) => r.id === pick) ? pick : d.reports[0]?.id;
    if (id && rep?.report.id !== id) rep = await api('GET', '/api/checkup/' + id).catch(() => null);
    draw();
  };

  const finding = (i) => `<div class="card ck-item ck-${i.state}" data-id="${esc(i.id)}"><div class="row"><div class="grow"><b>${esc(i.name)}</b> <span class="pill ${CK_STATE[i.state][1]}">${CK_STATE[i.state][0]}</span>
      <div class="ck-text">${esc(i.text)}</div></div>
      <div class="row ck-btns">${i.go ? `<a class="btn sm" href="#/${esc(i.go)}">Open the page</a>` : ''}<button class="btn sm" data-mute="${i.muted ? '' : '1'}">${i.muted ? 'Report it again' : 'Ignore this'}</button></div></div>
    ${i.more ? `<details data-k="${esc(i.id)}" ${open.has(i.id) ? 'open' : ''}><summary>Details</summary><pre class="ck-more">${esc(i.more)}</pre></details>` : ''}</div>`;
  const plain = (title, key, list) => {
    if (!list.length) return '';
    const parts = d.parts.map((p, n) => [p, list.filter((i) => i.part === n)]).filter((x) => x[1].length);
    return `<details class="card ck-fold" data-f="${key}" ${folded.has(key) ? 'open' : ''}><summary>${title} (${list.length})</summary>
      ${parts.map(([p, l]) => `<h3>${esc(p)}</h3><table class="t">${l.map((i) => `<tr><td>${esc(i.name)}</td><td class="muted">${esc(i.text)}</td></tr>`).join('')}</table>`).join('')}</details>`;
  };

  function draw() {
    if (pg.dead) return;
    if (document.activeElement?.id === 'ckAt') return; // a time is being typed
    const l = d.live, r = rep?.report, sum = d.reports.find((x) => x.id === r?.id);
    const found = (r?.items || []).filter((i) => i.state === 'bad' || i.state === 'warn');
    const muted = found.filter((i) => i.muted);
    const shown = found.filter((i) => !i.muted).sort((a, b) => (a.state === b.state ? 0 : a.state === 'bad' ? -1 : 1));
    el.innerHTML = `<div class="pb-head"><h1>Nightly check</h1><div style="flex:1"></div><a class="btn" href="#/settings">← Settings</a></div>
      <p class="sub">Every night RaidPilot goes through itself and your server, from the main parts to the smaller things, and reports what's broken. It only reports: nothing is repaired, restarted or changed. The results come from real tests, not from the assistant's AI model.</p>
      <div class="cards">
        <div class="setting"><span style="color:var(--muted)">${icon('checkup', 22)}</span><div class="txt"><b>Check every night</b><span>You get a notification only when something new turns up, or is still there after three days.</span></div>
          <label class="ck-at"><span class="dim small">at</span> <input class="inp" type="time" id="ckAt" value="${esc(d.at)}" ${d.on ? '' : 'disabled'} aria-label="Time of the check"></label>
          <label class="switch"><input type="checkbox" id="ckOn" ${d.on ? 'checked' : ''} aria-label="Check every night"></label></div>
        <div class="setting"><div class="txt">${l ? `<b>Checking: ${esc(l.name)}</b><div class="bar" style="margin:8px 0 4px"><i style="width:${Math.round(100 * l.done / Math.max(1, l.of))}%"></i></div><span>${l.done} of ${l.of}</span>`
    : `<b>Check now</b><span>Takes a minute or two. It's ${esc(d.now)} on the server (${esc(d.zone)}).</span>`}</div>
          ${l ? '<button class="btn" id="ckStop">Stop</button>' : '<button class="btn primary" id="ckRun">Check now</button>'}</div>
      </div>
      ${r && sum ? `<div class="row ck-head"><h2>${sum.id === d.reports[0].id ? 'Last report' : 'Earlier report'}</h2><div class="grow"></div>
          <select class="inp" id="ckPick" aria-label="Report">${d.reports.map((x) => `<option value="${esc(x.id)}" ${x.id === r.id ? 'selected' : ''}>${esc(when(x.start))}${x.by === 'you' ? ' · started by you' : ''} · ${esc(x.line)}</option>`).join('')}</select>
          <button class="btn" id="ckCopy">Copy the report</button></div>
        <p class="sub">${ckPills(sum)}<span class="dim"> ${esc(when(r.start))}, took ${ckTook(r)} · RaidPilot ${esc(r.version)}</span></p>
        ${r.cut ? `<div class="note">It stopped early: ${esc(r.cut)}.</div>` : ''}
        <div class="cards">${shown.map(finding).join('') || `<p class="muted" style="margin:0">Nothing to report. ${sum.ok} tests went well.</p>`}</div>
        ${shown.length ? '<p class="dim small" style="margin-top:10px">To have something fixed, copy the report and paste it to whoever looks after RaidPilot. It has the details they need, with passwords and keys left out.</p>' : ''}
        <div class="cards" style="margin-top:14px">${plain('Fine', 'ok', r.items.filter((i) => i.state === 'ok'))}${plain('Not tested: switched off or not set up', 'skip', r.items.filter((i) => i.state === 'skip'))}
        ${muted.length ? `<details class="card ck-fold" data-f="muted" ${folded.has('muted') ? 'open' : ''}><summary>Ignored by you (${muted.length})</summary><div class="cards">${muted.map(finding).join('')}</div></details>` : ''}</div>`
    : l ? '' : `<p class="muted" style="margin-top:18px">No report yet. ${d.on ? `The first one comes at ${esc(d.at)}, or press Check now.` : 'Switch it on, or press Check now.'}</p>`}`;
    wire();
  }

  const put = async (body) => {
    try { d = await api('PUT', '/api/checkup', body); await loadMe(); toast(d.on ? `Every night at ${d.at}` : 'Switched off'); } catch (e) { toast(e.message, 'bad'); }
    draw();
  };
  const mute = async (b) => {
    b.disabled = true;
    try {
      d = await api('PUT', '/api/checkup/ignore', { id: b.closest('[data-id]').dataset.id, ignore: b.dataset.mute === '1' });
      rep = null; // the report has it otherwise now
      await load();
    } catch (e) { toast(e.message, 'bad'); b.disabled = false; }
  };
  const copyText = async () => {
    try { await navigator.clipboard.writeText(rep.text); toast('Copied'); } catch { // over http the browser doesn't allow it
      const b = dialog(`<div class="body"><h3>The report</h3><pre class="ck-more" id="ckText">${esc(rep.text)}</pre></div><div class="foot"><button class="btn primary" data-close>Close</button></div>`, { wide: true });
      getSelection().selectAllChildren($('#ckText', b.el));
      toast('Press Ctrl+C to copy the selected text');
    }
  };
  function wire() {
    $('#ckOn', el).onchange = (e) => put({ on: e.target.checked });
    const at = $('#ckAt', el);
    at.onblur = () => { if (at.value && at.value !== d.at) put({ at: at.value }); else setTimeout(draw); };
    at.onkeydown = (e) => { if (e.key === 'Enter') at.blur(); };
    const run = $('#ckRun', el), stop = $('#ckStop', el), sel = $('#ckPick', el), copy = $('#ckCopy', el);
    if (run) run.onclick = async () => {
      run.disabled = true;
      try { d = await api('POST', '/api/checkup/run'); pick = ''; draw(); } catch (e) { toast(e.message, 'bad'); run.disabled = false; }
    };
    if (stop) stop.onclick = async () => { stop.disabled = true; await api('POST', '/api/checkup/stop').catch(() => {}); };
    if (sel) sel.onchange = () => { pick = sel.value; load().catch((e) => toast(e.message, 'bad')); };
    if (copy) copy.onclick = copyText;
    $$('details[data-k]', el).forEach((x) => { x.ontoggle = () => { if (x.open) open.add(x.dataset.k); else open.delete(x.dataset.k); }; });
    $$('details[data-f]', el).forEach((x) => { x.ontoggle = () => { if (x.open) folded.add(x.dataset.f); else folded.delete(x.dataset.f); }; });
    $$('[data-mute]', el).forEach((b) => { b.onclick = () => mute(b); });
  }

  try { await load(); } catch (e) { el.innerHTML = `<div class="err">${esc(e.message)}</div>`; return; }
  every(pg, 1500, () => { if (d.live) load().catch(() => {}); });
}

// The row on the Settings page.
const ckRow = (c) => `<h2>Nightly check</h2><p class="sub">RaidPilot goes through itself and your server every night and reports what's broken. It repairs nothing.</p>
  <div class="cards"><div class="setting"><span style="color:var(--muted)">${icon('checkup', 22)}</span><div class="txt"><b>Check every night at ${esc(c.at)}</b><span>${c.last ? `Last time, ${esc(when(c.last))}: ${esc(c.line)}` : 'No report yet'}</span></div>
    <a class="btn sm" href="#/settings/checkup">Open the report</a><label class="switch"><input type="checkbox" id="ckMain" ${c.on ? 'checked' : ''} aria-label="Nightly check on"></label></div></div>`;
