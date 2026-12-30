'use strict';

// Optional on-device nearest-neighbour classifier. Its output is presentation
// only. No inferred labels or scores go into requests or the generated list.
function policyClassifier() {
  const features = (name, mask) => [
    mask & 1 ? 1 : 0, mask & 2 ? 1 : 0, mask & 4 ? 0.5 : 0,
    /(^|[.-])(pixel|analytics|metrics|tracking|telemetry)([.-]|$)/.test(name) ? 1 : 0,
    /(^|[.-])(verify|signin|secure|claim|wallet)([.-]|$)/.test(name) ? 1 : 0
  ];
  const rows = [
    ['metrics.demo.invalid', 1, 'Tracking'], ['pixel.demo.invalid', 5, 'Tracking'],
    ['example.invalid', 1, 'Ad filtering'], ['signin.demo.invalid', 2, 'Security'],
    ['verify.demo.invalid', 6, 'Security'], ['example.invalid', 2, 'Security'],
    ['other.invalid', 4, 'Uncertain']
  ].map(([d,m,label]) => ({x:features(d,m),label}));
  return h => {
    const x = features(h.Domain,h.Sources);
    const distance = r => r.x.reduce((sum,val,i) => sum+(val-x[i])**2,0);
    return rows.reduce((a,b) => distance(a)<=distance(b) ? a : b).label;
  };
}

async function pageDynamicPolicy(el,pg) {
  const path = '/api/pihole/dynamic';
  let pending = false;
  const date = t => !t || t.startsWith('0001') ? 'Never' : when(t);
  const expires = t => !t || t.startsWith('0001') ? 'No snapshot' : when(Date.parse(t)+48*3600000);
  function draw({policy:s,ready}) {
    if (pg.dead) return;
    const active = new Set((s.Current || []).map(h=>h.Domain));
    const predict = s.AI ? policyClassifier() : null;
    const rows = (s.Preview || []).map(h => {
      const evidence = ['HaGeZi LIGHT','HaGeZi TIF Mini','Steven Black'].filter((_,i)=> h.Sources & (1<<i));
      return {...h, evidence, label:predict?.(h), both:(h.Sources & 3) && (h.Sources & 4)};
    });
    rows.sort((a,b)=> Number(!!b.both)-Number(!!a.both) || Number(b.label==='Security')-Number(a.label==='Security'));
    el.innerHTML = `<a href="#/pihole/lists">← Pi-hole lists</a><h1>AI Dynamic Blocklist</h1>
      <section class="card">
      <h2>${s.Enabled?'List enabled locally':'Disabled · preview only'} · Version ${s.Version}</h2>
      <p>${ready?'Dedicated HTTPS listener ready':'HTTPS listener not configured or unavailable'} · ${active.size} exact domains · ${s.Auto?'Automatic changes':s.Schedule?'Scheduled previews':'Manual review'}</p>
      <p>Last successful refresh ${date(s.Last)} · Snapshot expires ${expires(s.CurrentAt)}</p>
      <p role="status">${esc(s.Problem || '')}</p>
      <label><input type="checkbox" name="rank" ${s.AI?'checked':''}> AI review ranking on this device</label>
      <p>AI estimates only affect review order. Source-only mode uses the same safety rules. Blocking a host may break part of a site.</p>
      <div class="row" style="flex-wrap:wrap;gap:8px">
      <button class="btn" data-op="preview">Refresh preview</button>
      <button class="btn" data-op="schedule">Preview every 8 hours</button>
      <button class="btn" data-op="pause">Stop schedule</button>
      <button class="btn" data-op="auto" ${s.Enabled&&ready?'':'disabled'}>Allow automatic changes</button>
      <button class="btn" data-op="enable" ${!s.Enabled&&ready&&active.size?'':'disabled'}>Enable dedicated list</button>
      <button class="btn danger" data-op="disable" ${s.Binding||ready?'':'disabled'}>Emergency disable</button>
      <button class="btn" data-op="rollback" ${s.Previous?.length?'':'disabled'}>Restore previous snapshot</button></div>
      <p>Only the dedicated test group is eligible. Pi-hole needs its own Gravity refresh for changed contents. Verify disable in Pi-hole if unreachable. No global update is triggered.</p>
      <details><summary>Current exact domains</summary><pre style="white-space:pre-wrap;overflow-wrap:anywhere">${esc([...active].join('\n'))}</pre></details>
      </section>
      <section class="card"><h2>Protected domains</h2>
      <p>YouTube playback hosts and common shared infrastructure are protected. Add one domain per line to protect it and its subdomains.</p>
      <textarea aria-label="Protected domains" style="width:100%">${esc((s.Allow||[]).join('\n'))}</textarea>
      <button class="btn" data-op="allow">Save exceptions</button></section>
      <section class="card"><h2>Quarantine · ${rows.length} candidates</h2>
      <p>Snapshot selection replaces the current list. At most 10 changes. Automatic changes require both publishers on each included domain. Evidence expires ${expires(s.Last)}.</p>
      <p><a href="https://github.com/hagezi/dns-blocklists" target="_blank" rel="noopener noreferrer">HaGeZi · GPL-3.0</a> · <a href="https://github.com/StevenBlack/hosts/tree/master/data/StevenBlack" target="_blank" rel="noopener noreferrer">Steven Black · MIT</a></p>
      <button class="btn" data-op="approve" ${rows.length?'':'disabled'}>Approve selected snapshot</button>
      ${rows.map(h=>`<label style="display:block;overflow-wrap:anywhere;padding:12px 0"><input type="checkbox" name="domain" value="${esc(h.Domain)}" ${active.has(h.Domain)?'checked':''}>
      <bdi>${esc(h.Domain)}</bdi><br><span class="small muted">${h.evidence.join(' · ')} · ${h.both?'Two publishers':'Manual only'}${h.label?' · AI estimate · '+h.label:''}</span></label>`).join('')}</section>`;
    const act = async (action,confirm=true) => {
      if (pending && action!=='disable') return;
      const domains = Array.from(el.querySelectorAll('[name=domain]:checked'),v=>v.value);
      const allow = el.querySelector('textarea').value.trim().split(/\s+/).filter(Boolean);
      const messages = {
        schedule:'Fetch public sources every eight hours for review only?',
        auto:'Refresh every eight hours and automatically change up to ten exact domains per cycle using two publishers? Single-publisher entries can be removed.',
        enable:'Enable the pre-enrolled Pi-hole test list for the dedicated group?',
        approve:'Replace the snapshot with '+domains.length+' selected domains and stop automatic changes?',
        rollback:'Restore the previous unexpired snapshot and pause the schedule?',
        allow:'Replace protected domains and remove matches from the current and previous snapshots?'
      };
      if (messages[action] && !await confirmBox('Confirm policy change',messages[action],'Approve',true)) return;
      pending=true;
      const status=el.querySelector('[role=status]');
      status.textContent='Checking…';
      try {
        draw(await api('POST',path,{Action:action,Version:s.Version,Confirm:confirm,
          ...(action==='allow'?{Allow:allow}:{}),...(action==='approve'?{Domains:domains}:{})}));
      } catch(e) {
        status.textContent=e.message;
        el.querySelector('[name=rank]').checked=s.AI;
      } finally { pending=false; }
    };
    el.querySelector('[name=rank]').onchange=e=>act('ai',e.target.checked);
    el.querySelectorAll('[data-op]').forEach(b=>b.onclick=()=>act(b.dataset.op));
  }
  draw(await api('GET',path));
}
