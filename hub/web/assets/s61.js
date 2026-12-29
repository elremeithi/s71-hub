'use strict';
function s61Panel(el,pg) {
  el.innerHTML='<h2>S61 · Synology</h2><p role="status">Checking receiver…</p>'+
    '<div class="row" style="flex-wrap:wrap"><input type="search" aria-label="Search S61" class="inp" placeholder="Search S61" style="min-width:0;flex:1">'+
    '<select class="inp" aria-label="Minimum severity"><option value="4">Warning +</option><option value="3">Error +</option><option value="2">Critical +</option><option value="1">Alert +</option><option value="0">Emergency</option></select>'+
    '<button class="btn">Refresh</button></div><p class="dim small">Receipt time · Up to 200 sanitized events in memory for 24 hours</p><section></section>';
  const status=el.querySelector('p'), list=el.querySelector('section'), input=el.querySelector('input'), min=el.querySelector('select');
  const levels=['Emergency','Alert','Critical','Error','Warning'];
  const sources=['Storage','Backup','Connection','Security','System'];
  const summaries=['Drive failure reported','Storage pool degraded','Backup failed','Intrusion confirmed by S61','Connection failed'];
  let events=[];
  function paint() {
    list.replaceChildren();
    for(const {priority:p,at,category,message} of events){
      if(!Number.isInteger(p)||p<0||p>Number(min.value)||!sources.includes(category)||!Number.isSafeInteger(at)) continue;
      const summary=summaries.includes(message)?message:category+' service reported an issue';
      const header='S61 · '+category+' · '+new Date(at).toLocaleString();
      const text=levels[p]+' · '+header+'\n'+summary;
      if(!text.toLowerCase().includes(input.value.toLowerCase().trim())) continue;
      const card=document.createElement('article');card.className='card';
      card.innerHTML='<strong></strong> <small></small><p></p><button class="btn primary">Copy</button>';
      const badge=card.firstChild;
      badge.style.cssText='padding:4px 8px;border-radius:8px;color:#180c04;background:'+(p===4?'#ff8c2f':'#ff766d');
      badge.textContent=levels[p]; card.querySelector('small').textContent=header;
      card.querySelector('p').textContent=summary;
      const button=card.lastChild;
      button.setAttribute('aria-label','Copy '+category+' '+levels[p]);
      button.onclick=async()=>{
        try { await navigator.clipboard.writeText(text);button.textContent='Copied'; }
        catch {
          let area=card.querySelector('textarea');
          if(!area){area=document.createElement('textarea');area.readOnly=true;area.className='inp';card.append(area);}
          area.value=text;area.select();
          if(document.execCommand('copy')){button.textContent='Copied';area.remove();}
          else button.textContent='Select text to copy';
        }
      };
      list.append(card);
    }
    if(!list.childElementCount)list.textContent=events.length?'No matches':'No S61 warnings received';
  }
  const refresh=el.querySelector('button');
  refresh.onclick=async()=>{
    refresh.disabled=true;
    try {
      const data=await api('GET','/api/logs/s61');
      if(pg.dead || !el.isConnected)return;
      events=Array.isArray(data.events)?data.events:[];
      status.textContent=data.connected?'S61 connected':'S61 disconnected · No active verified TLS connection';
    } catch {status.textContent='S61 receiver unavailable';events=[];}
    finally{refresh.disabled=false;paint();}
  };
  input.oninput=min.onchange=paint;refresh.click();
}
