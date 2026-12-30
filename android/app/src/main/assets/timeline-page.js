(function (data) {
  'use strict';
  const valid = () => window === top && location.origin === new URL(data.origin).origin &&
    location.pathname === '/' && /^#\/?timeline(?:\/(?:settings|places|\d{4}-\d{2}-\d{2}))?\/?$/.test(location.hash);
  if (!valid()) return;
  const key = Symbol.for('raidpilot.timeline.controls');
  if (window[key]) { window[key].update(data); return; }
  const main = document.querySelector('#main');
  if (!main) return;
  const host = document.createElement('section');
  host.className = 'card rp-recording';
  host.setAttribute('aria-label','Recording on this phone');
  let sheet;
  try {
    sheet = new CSSStyleSheet();
  sheet.replaceSync(`
    #main.content { min-height:0; }
    .rp-recording { margin-bottom:14px; }
    .rp-recording { min-width:0; overflow-wrap:anywhere; padding:14px; }
    .rp-recording h2 { margin:0; font-size:1.22rem; }
    .rp-recording p { margin:6px 0; }
    .rp-recording .rp-buttons { display:grid; grid-template-columns:repeat(2,minmax(0,1fr)); gap:7px; margin:8px 0; }
    .rp-recording .btn,.rp-pan { display:block; width:100%; min-width:0; min-height:48px; white-space:normal; height:auto; padding:9px 4px; font-size:1rem; }
    .rp-recording .rp-days { display:grid; grid-template-columns:repeat(auto-fit,minmax(min(100%,5rem),1fr)); }
    .rp-recording label { display:flex; align-items:center; gap:5px; min-height:48px; }
    .rp-recording .inp { width:100%; min-height:48px; min-width:0; font-size:1rem; }
    .rp-recording input[type=checkbox] { width:19px; height:19px; accent-color:var(--accent); }
    .rp-pan { margin-bottom:8px; }
    .rp-vertical .tl-grid { grid-template-columns:minmax(0,1fr); }
    .rp-vertical .tl-list { max-height:none; overflow:visible; }
    .rp-vertical .tl-mapbox:not(.rp-interactive) { touch-action:pan-y; }
    .rp-vertical .tl-mapbox:not(.rp-interactive) #tlMap,
    .rp-vertical .tl-mapbox:not(.rp-interactive) #tlMap * { pointer-events:none !important; }
  `);
    document.adoptedStyleSheets = [...document.adoptedStyleSheets,sheet];
  } catch (_) {
    // A WebView lacking constructable stylesheets can still use the hub's buttons.
    sheet=null;
  }
  const days = ['Mon','Tue','Wed','Thu','Fri','Sat','Sun'], levels = ['Low','Medium','High','Off'];
  const node = (parent,tag,txt='',cls='') => {
    const el=document.createElement(tag);
    el.textContent=txt; el.className=cls; parent.append(el); return el;
  };
  function button(parent,label,click,selected) {
    const b=node(parent,'button',label,'btn'+(selected?' primary':''));
    b.type='button';
    if (selected!==undefined) b.setAttribute('aria-pressed',String(selected));
    b.onclick=e=>{ if (e.isTrusted && valid()) click(); };
    return b;
  }
  const send = action => { if (host.isConnected && valid()) location.href=data.action+action; };
  let status, draft=null, last='', page=null;
  function draw() {
    host.replaceChildren();
    node(host,'h2','Recording on this phone');
    node(host,'h3','Tracking frequency'+(!data.access||data.on?'':' · '+levels[data.detail]+' saved'));
    const detail=node(host,'div','','rp-buttons');
    levels.forEach((label,i)=>{
      const b=button(detail,label,()=>send('level'+i),data.access && (data.on?i===data.detail:i===3));
      b.disabled=!data.access;
      b.setAttribute('aria-label','Tracking frequency '+label);
    });
    if (!data.access) {
      status=null;
      node(host,'p','To change tracking frequency, open Timeline recording on this phone and check the paired hub and Timeline access.','muted');
      draft=null;
      button(host,'Set up Timeline on this phone',()=>send('setup'));
      return;
    }
    status=node(host,'p',data.status);
    status.setAttribute('role','status');
    node(host,'p','Records even when locked and syncs to your hub.','muted');
    const modes=node(host,'div','','rp-buttons');
    button(modes,'Always on',()=>send('always'),data.on&&!data.scheduled);
    const schedule=button(modes,'Schedule',()=>{
      draft=draft?null:{days:data.days,hours:data.hours,zone:data.zone};
      draw();
      host.querySelector('[aria-expanded]').focus({preventScroll:true});
    },data.on&&data.scheduled);
    schedule.setAttribute('aria-expanded',String(!!draft));
    if (data.scheduled) node(host,'p',days.filter((_,i)=>data.days&(1<<i)).join(' ')+' · '+data.hours+' · '+data.zone,'muted');
    if (draft) {
      node(host,'p','Start days · ranges may continue past midnight');
      const group=node(host,'div','','rp-days');
      days.forEach((day,i)=>{
        const label=node(group,'label'), box=node(label,'input');
        box.type='checkbox'; box.checked=!!(draft.days&(1<<i));
        box.onchange=()=>{ draft.days=box.checked?draft.days|(1<<i):draft.days&~(1<<i); };
        label.append(day);
      });
      for (const [k,title] of [['hours','Recording hours · 08:00-18:00'],['zone','Time zone · fixed when travelling']]) {
        const label=node(host,'label',title), input=node(host,'input','','inp');
        input.id=label.htmlFor='rp-'+k; input.value=draft[k]; input.maxLength=k==='zone'?80:256;
        input.autocomplete='off'; input.spellcheck=false; input.oninput=()=>{draft[k]=input.value;};
      }
      const save=node(host,'div','','rp-buttons');
      button(save,'Use schedule',()=>send('schedule/'+draft.days+'/'+encodeURIComponent(draft.zone.trim())+'/'+encodeURIComponent(draft.hours.trim())));
      button(save,'Cancel',()=>{draft=null;draw();});
    }
    if (data.on) button(host,data.paused?'Resume':'Pause',()=>send(data.paused?'resume':'pause'));
    node(host,'p',data.description,'muted');
    node(host,'p','Off stops new points and keeps your schedule. Earlier points may still sync.','muted');
    button(host,'Permissions and more',()=>send('setup'));
  }
  function mount() {
    if (!valid()) { dispose(); return; }
    const next=main.querySelector(':scope > .page');
    if (!next) return;
    // The hub renderer may still be fetching history, may show an error, or may redraw
    // the entire page. Neither English text nor a loaded map identifies this route.
    const route=typeof S!=='undefined' && S.page;
    if (route ? route.key!=='timeline' || route.el!==next || route.dead :
        !next.querySelector('#tlMap,#tsSave,#tlDate')) return;
    const heading=next.querySelector('h1');
    page=next;
    page.classList.add('rp-vertical');
    if (host.parentNode!==page) {
      if (heading) (heading.nextElementSibling?.matches("p.sub")?heading.nextElementSibling:heading).after(host);
      else page.prepend(host);
    }
    const grid=page.querySelector('.tl-grid'), box=grid?.querySelector('.tl-mapbox');
    if (sheet && box && !grid.previousElementSibling?.classList.contains('rp-pan')) {
      const pan=button(page,'Enable map pan and zoom',()=>{
        const active=box.classList.toggle('rp-interactive');
        pan.textContent=active?'Return to page scrolling':'Enable map pan and zoom';
        pan.setAttribute('aria-pressed',String(active));
      },false);
      pan.classList.add('rp-pan'); grid.before(pan);
    }
  }
  function update(next) {
    const signature=JSON.stringify([next.access,next.on,next.paused,next.detail,next.scheduled,next.days,next.zone,next.hours]);
    data=next;
    if (last!==signature) { last=signature; draft=null; draw(); }
    else if (status && status.textContent!==data.status) status.textContent=data.status;
    mount();
  }
  function dispose() {
    observer.disconnect(); host.remove(); page?.classList.remove('rp-vertical');
    page?.querySelector('.rp-pan')?.remove();
    window.removeEventListener('hashchange',mount);
    if (sheet) document.adoptedStyleSheets=document.adoptedStyleSheets.filter(x=>x!==sheet);
    delete window[key];
  }
  const observer=new MutationObserver(mount);
  observer.observe(main,{childList:true,subtree:true});
  window.addEventListener('hashchange',mount);
  window[key]={update};
  update(data);
})
