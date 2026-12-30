'use strict';
function menuVisible(id) {
  return !S.me.menuMode?.hidden?.includes(id);
}
function renderModes(root, me, redraw) {
  if (!root || !me.menuMode) return;
  const m=me.menuMode, visible=c=>!m.hidden?.includes(c.id);
  const count=m.choices.filter(visible).length;
  const modes=['Mobile','Cloud','All','User'];
  const managed=(me.services||[]).filter(v=>m.managed?.includes(v.id)&&!v.locked);
  const expanded=root.querySelector('details')?.open;
  root.innerHTML=`<h2>App and service presets</h2>
    <div class="mode-grid" role="group" aria-label="App presets">${modes.map(x=>`<button class="btn" data-mode="${x}" aria-pressed="${m.selected===x}">${x}</button>`).join('')}</div>
    <p role="status"><b>${esc(m.selected)} · ${count} of ${m.choices.length} shortcuts · ${managed.filter(v=>v.on).length}/${managed.length} services</b> across web and Android</p>
    <p class="muted">Mobile shows on-device Android tools. Web apps need the hub. Cloud shows tools requiring a hub, network or internet. Hybrid tools, such as one-time codes, appear in both. All shows every available shortcut. User restores your manual choices.</p>
    <p class="muted">Applies to your owner menu. Phone tools appear on Android. Essential controls stay accessible. Only marked service switches change. Permissions, security, shared services and background sync stay unchanged.</p>
    <details ${expanded?'open':''}><summary>Choose shortcuts</summary><div class="cards svc-grid">${m.choices.map(c=>`
    <div class="setting"><div class="txt"><b>${esc(c.name)}</b><span class="small muted"> ${c.id.startsWith('phone-')?'Android · ':''}${esc(c.kind)}</span></div>
      <label class="switch"><input type="checkbox" data-choice="${esc(c.id)}" aria-label="Show ${esc(c.name)}" ${visible(c)?'checked':''}></label></div>`).join('')}</div></details>`;
  async function update(change){
    const changes=change.id||(change.mode==='User'&&m.selected==='User')?[]:managed.filter(v=>v.on!==(change.mode==='User'?!(m.userOff||[]).includes(v.id):change.mode!=='Mobile'));
    if(changes.length && !await confirmBox('Apply '+change.mode+'?', 'Finish active edits first. '+changes.map(v=>(v.on?'Disable ':'Enable ')+esc(v.name)).join(', '), 'Apply',true))return;
    const focus=document.activeElement?.dataset;
    for(const el of root.querySelectorAll('input,button')) el.disabled=true;
    try {
      const next=await api('PUT','/api/menu-mode',{...change,revision:m.revision});
      me.menuMode=next;
      S.me.menuMode=next;
      if (next.managed) await redraw();
      renderNav();
    } catch(e){toast(e.message,'bad');}
    if(!root.isConnected)return;
    renderModes(root,me,redraw);
    if(focus) Array.from(root.querySelectorAll('input,button')).find(b=>focus.mode?b.dataset.mode===focus.mode:focus.choice&&b.dataset.choice===focus.choice)?.focus({preventScroll:true});
  }
  for(const b of root.querySelectorAll('[data-mode]')) b.onclick=()=>update({mode:b.dataset.mode});
  for(const c of root.querySelectorAll('[data-choice]')) c.onchange=()=>update({mode:'User',id:c.dataset.choice,on:c.checked});
}
