'use strict';
// Phone privacy (phoneprivacy.go): what Google's apps on a phone may do and did, next to Google's own
// Android and GrapheneOS. The RaidPilot app on the phone sends the facts. Uses the helpers in hub.js.

// What a level is called, and its colour. The words say it all, the colour only helps to find them.
const PV_LEVEL = [['Nobody', 'ok'], ['Asked, not allowed', 'ok'], ['You allowed it', 'warn'], ['Allowed from the start', 'warn'], ['No switch for it', 'bad']];
const pvPill = (l) => `<span class="pill ${PV_LEVEL[l][1]}">${PV_LEVEL[l][0]}</span>`;
const pvDay = (t) => new Date(t).toLocaleDateString(undefined, { day: 'numeric', month: 'long', year: 'numeric' });

async function pagePrivacy(el, pg) {
  let d = await api('GET', '/api/phoneprivacy'), v = d.report;
  const open = new Set();

  const none = () => `<h1>Phone privacy</h1><p class="sub">What Google can get from your phone, next to the same phone with Google's own Android and with GrapheneOS.</p>
    <div class="card"><b>No phone checked yet</b>
      <ol class="pv-steps"><li>Open the RaidPilot app on your phone, version 2.5 or newer.</li><li>Open the menu at the left and pick <b>Privacy check</b>, under This phone.</li><li>Press <b>Check this phone</b>. It takes less than a minute, and the report opens here.</li></ol>
      <p class="muted small" style="margin:10px 0 0">It needs Shizuku, which lets the app ask Android what an app can't normally see. The check only reads. It sends facts about Google's apps to RaidPilot, and nothing about your other apps, accounts, messages or Wi-Fi networks.</p></div>`;

  const used = (w) => (!w.front && !w.alone ? '<span class="dim">not lately</span>'
    : w.alone >= w.front ? `${esc(ago(w.alone))}<span class="dim">, not on the screen</span>` : `${esc(ago(w.front))}<span class="dim">, on the screen</span>`);
  const detail = (r) => {
    const by = r.apps.filter((a) => a.level > 1), asked = r.apps.filter((a) => a.level === 1);
    return `<div class="pv-more">${by.length ? `<ul class="pv-who">${by.map((a) => `<li class="pv-l${a.level}"><b>${esc(a.app)}</b>${a.in ? `<span class="dim"> · ${esc(a.in)}</span>` : ''}${a.noNet ? '<span class="dim"> · no network</span>' : ''}<span class="dim"> · ${PV_LEVEL[a.level][0].toLowerCase()}</span>
        <div>${esc(a.what ? a.what[0].toUpperCase() + a.what.slice(1) : 'No more than this')}. <span class="muted">Used: ${used(a)}.</span></div></li>`).join('')}</ul>` : '<p class="muted" style="margin:0">None of Google\'s apps on this phone may do this.</p>'}
      ${asked.length ? `<p class="muted small">Would like to, and may not: ${esc(asked.map((a) => a.app).join(', '))}.</p>` : ''}
      <dl class="pv-dl"><dt>Google's own Android</dt><dd>${r.stock.apps.some((a) => a.level > 1) ? r.stock.apps.filter((a) => a.level > 1).slice(0, 4).map((a) => `${esc(a.app)}: ${esc(a.what)}`).join('. ') + (r.stock.apps.filter((a) => a.level > 1).length > 4 ? ', and others' : '') + '.' : 'Nobody.'}</dd>
        <dt>GrapheneOS with Google's apps</dt><dd>${esc(r.play)}</dd><dt>GrapheneOS without them</dt><dd>${esc(r.none)}</dd>${by.length ? `<dt>To take it back</dt><dd>${esc(r.how)}</dd>` : ''}</dl></div>`;
  };
  const row = (r) => `<details class="pv-row" data-k="${r.id}" ${open.has(r.id) ? 'open' : ''}><summary>
      <span class="pv-name"><b>${esc(r.name)}</b><span class="muted small">${esc(r.what)}</span></span>
      <span class="pv-cell"><i>This phone</i>${pvPill(r.level)}${r.last ? `<span class="dim small">used ${esc(ago(r.last))}</span>` : ''}</span>
      <span class="pv-cell"><i>Google's own Android</i>${pvPill(r.stock.level)}</span>
      <span class="pv-cell"><i>GrapheneOS with Google's apps</i><span class="pill ok">${/^(Never|None)/.test(r.play) ? 'Never' : /^The list/.test(r.play) ? 'Only the list' : 'Only if you allow it'}</span></span></summary>${detail(r)}</details>`;

  const tile = (n, what, more) => `<div class="card pv-tile"><b>${esc(n)}</b><span>${esc(what)}</span><span class="dim small">${esc(more)}</span></div>`;

  function draw() {
    if (pg.dead) return;
    if (!v) { el.innerHTML = none(); return; }
    const fixed = v.rows.filter((r) => r.level === 4).length, sfixed = v.rows.filter((r) => r.stock.level === 4).length;
    const most = Math.max(...v.traffic.map((t) => t.sent), 1);
    el.innerHTML = `<div class="pb-head pv-top"><h1>Phone privacy</h1><div style="flex:1"></div>
        ${d.phones.length > 1 ? `<select class="inp" id="pvPhone" aria-label="Phone">${d.phones.map((p) => `<option value="${esc(p.id)}" ${p.id === v.id ? 'selected' : ''}>${esc(p.name)}</option>`).join('')}</select>` : ''}
        ${v.times.length > 1 ? `<select class="inp" id="pvAt" aria-label="Report">${v.times.map((t) => `<option value="${t}" ${t === v.at ? 'selected' : ''}>${esc(when(t))}</option>`).join('')}</select>` : ''}</div>
      <p class="sub">What Google can get from <b>${esc(v.phone || v.name)}</b>, with ${v.graphene ? 'GrapheneOS' : 'Android'} ${esc(v.android)}, next to the same phone with ${v.graphene ? "Google's own Android" : "Google's own Android and with GrapheneOS"}. Checked ${esc(ago(v.at))}. For a new one, open Privacy check in the RaidPilot app's menu.</p>
      <div class="pv-tiles">
        ${tile(`${fixed} of ${v.rows.length}`, 'kinds of data that Google can get and you can\'t switch off', `Google's own Android: ${sfixed}. GrapheneOS: none, apart from a list of apps.`)}
        ${tile(v.rights || 'None', 'special rights of Google Play services', v.rights ? 'Apps you install yourself can\'t have these. On GrapheneOS it has none.' : `On Google's own Android it has ${v.stockRights}.`)}
        ${tile(v.apps, "apps of Google's", `${v.builtIn} came with the phone. ${v.accounts === 1 ? '1 Google account' : (v.accounts || 'No') + ' Google accounts'} on it.`)}
        ${tile(bytes(v.sent), "sent by Google's apps in 7 days", `${bytes(v.sentAlone)} of it while they weren't on the screen`)}
      </div>
      ${v.changes.length ? `<details class="card pv-fold" data-k="changes" ${open.has('changes') ? 'open' : ''}><summary>${v.changes.length} ${v.changes.length === 1 ? 'change' : 'changes'} since ${esc(pvDay(v.since))}</summary><ul>${v.changes.map((c) => `<li>${esc(c)}</li>`).join('')}</ul></details>` : ''}
      <h2>What it can get</h2>
      <div class="pv-table"><div class="pv-headrow" aria-hidden="true"><span></span><span>This phone</span><span>Google's own Android</span><span>GrapheneOS with Google's apps</span></div>${v.rows.map(row).join('')}</div>
      <p class="muted small">On GrapheneOS without Google's apps, the answer is “nobody” in every row. Android remembers a use for about a week at least.</p>
      ${v.tips.length ? `<h2>What you can change now</h2><div class="card"><ul class="pv-tips">${v.tips.map((t) => `<li>${esc(t)}</li>`).join('')}</ul></div>` : ''}
      <h2>Who does these jobs</h2>
      <div class="card pv-scroll"><table class="t pv-jobs"><tr><th>Job</th><th>This phone</th><th>Google's own Android</th><th>GrapheneOS</th></tr>${v.jobs.map((j) => `<tr><td><b>${esc(j.name)}</b><span class="muted small">${esc(j.why)}</span></td><td>${j.google ? `<span class="pill warn">${esc(j.now)}</span>` : `<span class="pill ok">${esc(j.now)}</span>`}</td><td>${esc(j.stock)}</td><td>${esc(j.graphene)}</td></tr>`).join('')}</table></div>
      ${v.traffic.length ? `<h2>What was sent in 7 days</h2><div class="card pv-scroll"><table class="t"><tr><th>App</th><th>Sent</th><th></th><th>Not on the screen</th><th>Received</th></tr>${v.traffic.slice(0, 12).map((t) => `<tr><td>${esc(t.app)}</td><td>${bytes(t.sent)}</td><td class="pv-barcell"><div class="bar"><i style="width:${Math.max(1, Math.round(100 * t.sent / most))}%"></i></div></td><td>${bytes(t.sentAlone)}</td><td>${bytes(t.got)}</td></tr>`).join('')}</table>
        <p class="muted small" style="margin:10px 0 0">How much, not what: it's encrypted. ${v.push ? `${v.push} of your ${v.others} other apps get their notifications through Google, which sees which app and when. ` : ''}</p></div>` : ''}
      <details class="card pv-fold" data-k="limits" ${open.has('limits') ? 'open' : ''}><summary>What this can't tell you</summary><ul>
        <li>What Google really does with a right. The table says what its apps may do, and when Android last saw them do it.</li>
        <li>What's already in your Google account: that's at <span class="mono">myactivity.google.com</span> and <span class="mono">takeout.google.com</span>.</li>
        <li>What other apps pass on to Google, for advertising or statistics.</li>
        <li>On GrapheneOS: which files or contacts you picked with Storage Scopes and Contact Scopes. They count as not allowed here.</li>
        <li>“Google's own Android” was measured on Google's developer image of Android ${esc(v.stockOf)}, before signing in. A Pixel has a few more of Google's apps, and signing in switches more on. The GrapheneOS column comes from <span class="mono">grapheneos.org</span> (features, usage guide and FAQ), not from a phone.</li>
        ${v.missing.length ? `<li>This phone didn't answer about: ${esc(v.missing.join(', '))}.</li>` : ''}</ul></details>
      <div class="row" style="margin-top:14px"><button class="btn" id="pvDel">Delete this phone's reports</button></div>`;
    $$('details[data-k]', el).forEach((x) => { x.ontoggle = () => (x.open ? open.add(x.dataset.k) : open.delete(x.dataset.k)); });
    const get = async (id, at) => { v = (await api('GET', `/api/phoneprivacy/${id}${at ? '?at=' + at : ''}`)).report; draw(); };
    const ph = $('#pvPhone', el), at = $('#pvAt', el);
    if (ph) ph.onchange = () => get(ph.value).catch((e) => toast(e.message, 'bad'));
    if (at) at.onchange = () => get(v.id, at.value).catch((e) => toast(e.message, 'bad'));
    $('#pvDel', el).onclick = async () => {
      if (!(await confirmBox('Delete the reports?', `RaidPilot forgets what it knows about ${esc(v.phone || v.name)}. Nothing changes on the phone.`, 'Delete', true))) return;
      try { await api('DELETE', '/api/phoneprivacy/' + v.id); d = await api('GET', '/api/phoneprivacy'); v = d.report; draw(); } catch (e) { toast(e.message, 'bad'); }
    };
  }
  draw();
}
