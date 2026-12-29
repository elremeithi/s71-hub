'use strict';

// Same owner dashboard in desktop browsers and the Android WebView.
function mountArrayPilot(root) {
  const find = (s) => root.querySelector(s);
  const button = (action, text, cls = '') => `<button type="button" class="btn ${cls}" data-ap="${action}">${text}</button>`;
  const freshPage = () => Array.from(crypto.getRandomValues(new Uint8Array(32)), b=>b.toString(16).padStart(2,'0')).join('');
  let page = freshPage();
  let dash, operator, selected, record, action, review, timer, busy = false;
  async function request(path, data) {
    const res = await fetch('/api/arraypilot/' + path, {
      method: data ? 'POST' : 'GET', credentials: 'same-origin', cache: 'no-store', redirect: 'error',
      headers: { 'X-S71': '1', 'X-ArrayPilot-Page': page, 'Content-Type': 'application/json' }, body: data && JSON.stringify(data),
    });
    if ([401,403,404].includes(res.status) && path === "dashboard") { root.replaceChildren(); root.hidden = true; return null; }
    const value = await res.json();
    if (!res.ok) throw new Error(value.error || 'ArrayPilot unavailable');
    if (path === 'dashboard') operator = res.headers.get('X-ArrayPilot-Access') === 'operate';
    if (path.startsWith('plan/')) {
      review = res.headers.get('X-ArrayPilot-Review');
      action = res.headers.get('X-ArrayPilot-Action');
    }
    return value;
  }

  function setup() {
    const checks = (title, key, values) => `<fieldset><legend>${title}</legend><div class="row wrap">${values.map(v =>
      `<label><input type="checkbox" name="${key}" value="${esc(v)}"> ${esc(v)}</label>`).join('')}</div></fieldset>`;
    const num = (label, id, value, max) => `<label>${label}<input name="${id}" type="number" min="1" max="${max}" required value="${value}"></label>`;
    const ids = dash.disks.map(d => d.id), shares = Object.keys(dash.shares);
    root.innerHTML = `<details class="card"><summary><strong>ArrayPilot · SANDBOX</strong> <span class="muted small" id="apState"></span></summary>
      <p>Synthetic data only. No live disk access.</p><p id="apHealth"></p><div id="apDisks"></div>
      <p id="apSchedule"></p>
      <div class="row wrap">${button('refresh','Refresh')}${operator ? button('pause','Pause safely') + button('abort','Abort','danger') + button('disarm','Disarm schedule') : 'Read only'}</div>
      <p class="muted small">Pause and abort request a cooperative stop. Wait for the journal before resuming verified remaining files.</p>
      ${operator ? `<details><summary>Plan a transfer</summary><form>
        <div class="ap-fields"><label>Mode<select name="mode"><option value="balance">Balance</option><option value="scatter">Scatter</option><option value="gather">Gather</option></select></label>
        <label>Metric<select name="metric"><option value="waterlevel">Water level</option><option value="equal_free">Equal free space</option><option value="auto">Advisor</option></select></label>
        <label>Priority share<select name="priority_share"><option value="">None</option>${shares.map(v => `<option>${esc(v)}</option>`).join('')}</select></label></div>
        ${checks('Shares','shares',shares)}${checks('Sources','sources',ids)}${checks('Targets','targets',ids)}
        <div class="ap-fields">${num('Budget (GiB)','budget_gib',50,1000000)}${num('Tolerance (%)','tolerance_percent',5,50)}${num('File limit','max_files',1000,10000)}</div>
        ${button('preview','Preview plan','primary')}
        <details><summary>Schedule previews</summary>
          <p>Uses the selection above and server local time. No files move.</p>
          <div class="ap-fields"><label>Start<input name="start" type="time" value="02:00" required></label><label>End<input name="end" type="time" value="04:00" required></label>${num('Minimum usage (%)','min_usage_percent',90,100)}</div>
          ${button('auto','Save preview schedule')}
        </details></form></details>` : ''}
      <details><summary>Live automation</summary><p>On the Unraid host, open the local ArrayPilot admin interface on loopback port 7088. Review policy, host guard and schedule there before arming unattended moves. Only a local administrator can arm them.</p></details>
      <div id="apPlan"></div><div id="apConfirm" hidden>
        <p>This run only moves synthetic test files. Review every move, warning and required free space before continuing.</p>
        <label>Type or paste the full plan ID<input autocomplete="off" autocapitalize="none" spellcheck="false" id="apHash"></label>
        ${button('confirm','Execute plan','danger')}</div>
      <h3>Recent plans</h3><div id="apHistory"></div>
    </details><div role="status" id="apMessage"></div>`;
    if (operator) {
      find('form').onsubmit = e => e.preventDefault();
      find('[name=mode]').onchange = e => {
        for (const name of ['metric','priority_share']) find('[name='+name+']').disabled = e.target.value !== 'balance';
      };
    }
    find('#apHash').oninput = enable;
    find("details").ontoggle = () => { if (find("details")?.open) run("poll"); };
  }

  function enable() {
    if (!find('#apConfirm')) return;
    const live = dash.auto.enabled && !dash.auto.dry_run;
    for (const b of root.querySelectorAll('[data-ap]')) {
      const cmd = b.dataset.ap;
      b.disabled = busy || (['pause','abort'].includes(cmd) && !dash.running) ||
        (cmd === 'disarm' && !dash.auto.enabled) || (cmd === 'auto' && live) ||
        (['auto','preview'].includes(cmd) && !!dash.running);
    }
    const confirm = find('[data-ap=confirm]');
    confirm.disabled = busy || !operator || !review || !action || !dash.guard.ready || live || !!dash.running ||
      !selected || selected !== record?.plan.id || find('#apHash').value !== selected;
    confirm.textContent = action === 'resume' ? 'Resume verified remainder' : 'Execute plan';
  }

  function selection(f) {
    const r = {};
    for (const k of ['shares','sources','targets']) {
      r[k] = f.getAll(k);
      if (!r[k].length) throw new Error('Select ' + k);
    }
    r.mode = f.get('mode');
    r.metric = f.get('metric') || 'waterlevel';
    r.priority_share = f.get('priority_share') || '';
    if (r.priority_share && !r.shares.includes(r.priority_share)) throw new Error('Select the priority share too.');
    if (r.mode === 'scatter' && r.sources.length !== 1) throw new Error('Scatter needs one source.');
    if (r.mode !== 'balance' && r.sources.some(d => r.targets.includes(d))) throw new Error('Choose separate sources and targets.');
    for (const k of ['budget_gib','max_files','tolerance_percent']) r[k] = Number(f.get(k));
    return r;
  }

  async function showPlan(id) {
    if (!/^[a-f0-9]{64}$/.test(id)) throw new Error('Invalid plan ID');
    if (selected !== id) find('#apHash').value = '';
    selected = id;
    review = action = null;
    record = await request('plan/' + id);
    const p = record.plan;
    if (p.id !== id) throw new Error('Unexpected plan');
    const done = record.steps.filter(s => s.phase === 'done').length;
    find('#apPlan').innerHTML = `<h3>${esc(record.status)} · ${done} / ${p.move_count} files · ${bytes(p.total_bytes)}</h3>
      <code>${esc(id)}</code><p>${esc(p.advisor)} · ${esc(p.request.mode)} · ${esc(p.request.metric)}</p>
      ${Object.values(p.disks).map(d => `<div>${esc(d.id)} free · ${bytes(d.free)} → ${bytes(p.projected_free[d.id])} · reserve ${bytes(d.reserve)}</div>`).join('')}
      <p>${p.warning_count} warnings</p>${p.warnings.map(w => `<div>${esc(w)}</div>`).join('')}
      ${record.error ? `<p>${esc(record.error)}</p>` : ''}
      <div class="ap-list">${p.moves.map(m => `<p>${esc(m.source)} → ${esc(m.target)} · ${bytes(m.size)} · minimum free ${bytes(m.floor)}<br>${esc(m.rel)}</p>`).join('')}</div>
      ${record.steps.filter(s => s.phase !== 'done').map(s => `<div>Step ${s.n+1} · ${esc(s.phase)}</div>`).join('')}
      ${!action && operator && ['preview','aborted','error','needs_review'].includes(record.status) ? '<p>Execution unavailable. Check expiry, warnings and the journal in ArrayPilot.</p>' : ''}`;
    find('#apConfirm').hidden = !operator || !action;
  }

  async function refresh(newPlan) {
    const prior = operator;
    dash = await request('dashboard');
    if (!dash) return;
    root.hidden = false;
    if (dash.configured === false) {
      root.innerHTML = '<div class="card"><strong>ArrayPilot</strong> · Not configured · Live moves disabled</div>';
      return;
    }
    if (!find('#apState') || prior !== operator) setup();
    const a = dash.auto;
    const live = a.enabled && !a.dry_run;
    find('#apState').textContent = (dash.running ? 'Running' : 'Connected') + ' · Host guard ' + (dash.guard.ready ? 'ready' : 'blocked');
    find('#apHealth').textContent = dash.advisor + (dash.guard.ready ? ' · Approved shares ' + dash.guard.shares.join(', ') : ' · ' + dash.guard.reason);
    find('#apSchedule').textContent = !a.enabled ? 'Schedule off' : (live ? 'Live moves' : 'Previews only') + ' · ' + a.start + '–' + a.end + ' · ' + a.min_usage_percent + '% usage · ' + a.request.mode + ' · ' + a.request.shares.join(', ');
    find('#apDisks').innerHTML = dash.disks.map(d => {
      const percent = d.total ? Math.round(100*(1-d.free/d.total)) : 0;
      return `<div><strong>${esc(d.id)}</strong> · ${percent}% used · ${bytes(d.free)} free of ${bytes(d.total)}<progress value="${percent}" max="100" aria-label="${esc(d.id)} used"></progress></div>`;
    }).join('');
    if (!find("details").open) return;
    const history = await request('history');
    find('#apHistory').innerHTML = history.map(j => `<button type="button" class="btn" data-ap="plan" data-id="${esc(j.id)}">${esc(j.mode)} · ${esc(j.status)} · ${bytes(j.total_bytes)} · ${new Date(j.created*1000).toLocaleString()} · ${esc(j.id.slice(0,8))}</button>`).join('') || 'No plans yet';
    const current = newPlan || selected;
    if (current && (newPlan || dash.running === current || record?.status === 'running' || selected !== record?.plan.id || history.find(j=>j.id===current)?.status !== record.status)) await showPlan(current);
  }

  async function run(cmd, id) {
    if (busy || !root.isConnected) return;
    clearTimeout(timer);
    busy = true;
    enable();
    try {
      let next, message = '';
      if (cmd === 'preview' || cmd === 'auto') {
        const form = find('form');
        if (!form.reportValidity()) return;
        const f = new FormData(form), plan = selection(f);
        if (cmd === 'preview') next = (await request(cmd,plan)).id;
        else {
          await request(cmd,{enabled:true,dry_run:true,start:f.get('start'),end:f.get('end'),min_usage_percent:Number(f.get('min_usage_percent')),request:plan});
          message = 'Preview schedule saved';
        }
      } else if (cmd === 'confirm') {
        const confirm = find('#apHash').value;
        if (!action || !review || confirm !== selected) throw new Error('Review the plan again');
        const body = {id:selected,confirm,review}, verb = action;
        find('#apHash').value = '';
        action = review = null;
        const accepted = await request(verb,body);
        if (!accepted.accepted || accepted.id !== selected) throw new Error('Check the journal before retrying');
        message = 'Request accepted. Check the journal below.';
        next = selected;
      } else if (['pause','abort','disarm'].includes(cmd)) {
        const res = await request(cmd,{});
        message = cmd === 'disarm' ? 'Schedule disarmed' : res.job ? 'Stop requested. Waiting for the journal.' : 'No active job';
        next = res.job;
      } else if (cmd === 'plan') next = id;
      else if (cmd === 'refresh') next = selected;
      await refresh(next);
      if (message || cmd !== 'poll') {
        const status = find('#apMessage');
        if (status) status.textContent = message;
        if (message) toast(message,'ok');
      }
      if (next && cmd !== 'poll') find('#apPlan')?.scrollIntoView({block:'nearest'});
    } catch (e) {
      page = freshPage();
      action = review = null;
      if (!find('#apState')) {
        root.hidden = false;
        root.innerHTML = '<div class="card">ArrayPilot unavailable ' + button('refresh','Retry') + '</div>';
      } else {
        find('#apState').textContent = 'Refresh required';
        find('#apMessage').textContent = e.message;
        find('#apHash').value = '';
      }
      if (cmd !== 'poll') toast(e.message,'bad');
    } finally {
      busy = false;
      enable();
      if (root.isConnected && !root.hidden && dash?.configured !== false) timer = setTimeout(poll, dash?.running || record?.status === 'running' ? 3000 : 25000);
    }
  }
  function poll() {
    if (!root.isConnected) return;
    if (document.hidden || (find("#apState") && !find("details").open)) { timer = setTimeout(poll,5000); return; }
    run('poll');
  }
  const reset = () => {
    page = freshPage();
    review = action = selected = record = null;
    if (find('#apHash')) {
      find('#apHash').value = '';
      find('#apConfirm').hidden = true;
      find('#apPlan').replaceChildren();
      enable();
    }
  };
  const lifecycle = new AbortController();
  for (const event of ['offline','online','pagehide']) window.addEventListener(event, reset, {signal:lifecycle.signal});
  const detached = new MutationObserver(() => {
    if (!root.isConnected) { lifecycle.abort(); detached.disconnect(); clearTimeout(timer); }
  });
  detached.observe(document.body,{subtree:true,childList:true});
  root.onclick = e => {
    const b = e.target.closest('[data-ap]');
    if (b) run(b.dataset.ap,b.dataset.id);
  };
  poll();
}
