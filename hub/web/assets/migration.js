'use strict';
// Owner Settings → Admin → Migration. No real source connection is enabled by this rollout.
async function pageMigration(el, pg) {
  let view = null, report = null, busy = false, err = '', status;
  const call = async (action, body = {}) => {
    if (busy || pg.dead) return;
    busy = true; err = ''; draw();
    try {
      const r = await api('POST', '/api/migration/' + action, body);
      if (pg.dead) return;
      if (action === 'reset') { view = null; report = null; }
      else { view = r.view; report = r.verified ? r : null; }
    } catch (e) { err = e.message; }
    finally { busy = false; draw(); }
  };
  const reasons = {'nonlocal-mount':'Incoming share, group or external mount','other-owner':'Other account','unverified-owner':'Owner unknown','unverified-mount':'Mount unknown','shared-or-unverified-access':'Access unknown or shared','encrypted-or-unverified':'Encrypted or uncertain'};
  function draw() {
    if (pg.dead) return;
    const conflicts = view?.conflicts || [], resolved = conflicts.every(c => c.decision !== 'pending');
    el.innerHTML = `<div class="pb-head"><h1>Migration</h1><div style="flex:1"></div><a class="btn" href="#/settings">← Admin settings</a></div>
    <p class="sub">Nextcloud → RaidPilot. Embedded inside this Docker container. Owner-only.</p>
    <div class="card"><span class="pill warn">Private fixture lab</span> <span class="pill">Live migration disabled</span>
      <p>Try import preview, owner-only conflict review, and verification using invented local files. No real Nextcloud login, file shares, production copying or source deletion is available. Real migration needs verified ownership, capacity and quota before it can be enabled.</p>
      <div class="row"><button class="btn primary" id="migPreview" ${busy || !status?.available ? 'disabled' : ''}>Start synthetic preview</button>
      ${view ? `<button class="btn" id="migReset" ${busy ? 'disabled' : ''}>Discard lab</button>` : ''}</div></div>
    ${err ? `<div class="note">${esc(err)}</div>` : ''}
    ${view ? `<div class="cards"><div class="card"><h2>Preview</h2><p>${esc(view.files)} eligible files · ${bytes(view.new_bytes)} new data · ${esc(view.identical)} identical items</p>
      <b>Excluded (never opened)</b><ul>${Object.entries(view.excluded_roots || {}).map(([k,n]) => `<li>${esc(reasons[k] || k)}: ${esc(n)}</li>`).join('')}</ul></div>
      <div class="card"><h2>Admin conflict review</h2>${conflicts.length ? conflicts.map((c,i)=>`<div class="setting"><div class="txt"><b>Conflict ${i+1}</b><span>Incoming ${bytes(c.incoming_bytes)} · Existing ${bytes(c.existing_bytes)} · ${esc(c.decision)}</span>
      ${c.suggested_suffix ? `<span>Proposed alternate name suffix: <code>${esc(c.suggested_suffix)}</code></span>` : ''}</div>
      <button class="btn sm" data-i="${i}" data-choice="skip" ${busy?'disabled':''}>Skip</button>
      <button class="btn sm" data-i="${i}" data-choice="keep-both" ${busy||!c.suggested_suffix?'disabled':''}>Keep both</button>
      <button class="btn sm" data-i="${i}" data-choice="defer" ${busy?'disabled':''}>Defer</button></div>`).join('') : '<p>No unresolved content conflicts.</p>'}
      <p class="muted small">No overwrite or entitlement override. Excluded items cannot be reviewed here.</p>
      <button class="btn primary" id="migVerify" ${busy||!resolved?'disabled':''}>Run synthetic verification</button></div></div>`:''}
    ${report ? `<div class="card"><span class="pill ok">Fixture verified</span><p>${esc(report.copied || 0)} copied and hash-verified, ${esc(report.identical || 0)} identical, ${esc(report.deferred || 0)} deferred. No production files changed.</p></div>`:''}`;
    const btn = $('#migPreview',el); if(btn) btn.onclick=()=>call('preview');
    const reset = $('#migReset',el); if(reset) reset.onclick=()=>call('reset');
    const verify = $('#migVerify',el); if(verify) verify.onclick=()=>{if(confirm('Run verification on invented fixture data only?'))call('verify',{confirm:view.preview_token});};
    $$('[data-choice]',el).forEach(b=>b.onclick=()=>{
      const c=conflicts[Number(b.dataset.i)], decision=b.dataset.choice;
      if(decision==='keep-both'&&!confirm('Keep both under the shown suffix? Existing file is retained.'))return;
      call('review',{confirm:view.preview_token,id:c.id,decision,...(decision==='keep-both'?{suffix:c.suggested_suffix}:{})});
    });
  }
  try { status=await api('GET','/api/migration/status'); } catch(e) {err=e.message;}
  draw();
}
