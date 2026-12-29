'use strict';
// Runs only in the signed-in owner's dashboard. Never render event prose or identifiers.
function criticalPanel(main) {
  const names = {drive:'Drive failed or disabled', parity:'Parity degraded or invalid',
    login:'Repeated failed sign-ins', rewrite:'Possible ransomware activity', s61:'S61 critical system event'};
  const host = document.createElement('section');
  host.style.cssText = 'max-height:45vh;overflow:auto;padding:8px 14px;background:var(--card)';
  main.prepend(host);
  host.innerHTML = '<div role="alert"></div><details><summary style="cursor:pointer">Critical alerts</summary><p></p><div></div><button class="btn">Test alert</button> <span></span></details>';
  const banner = host.firstChild, details = host.lastChild;
  const prefix = 'critical.v1.';
  let timer, busy = false, stopped = false, events = [], test = false, sound;
  const get = key => localStorage.getItem(prefix + key);
  const put = (key, value) => localStorage.setItem(prefix + key, value);
  function play() {
    if (sound?.state !== 'running') { details.lastChild.textContent = 'Use Test alert to enable sound in this tab.'; return; }
    for (const i of [0,1,2]) {
      const o = sound.createOscillator(), g = sound.createGain(), t = sound.currentTime + i*.32;
      o.frequency.value = i===1 ? 980 : 720;
      g.gain.value=.08;
      g.gain.exponentialRampToValueAtTime(.001,t+.28);
      o.connect(g).connect(sound.destination); o.start(t); o.stop(t+.28);
    }
  }
  function render() {
    banner.replaceChildren();
    const shown = new Set();
    for (const event of (test ? [{critical:'test',id:'test',at:Date.now()}, ...events] : events)) {
      const key = event.critical, demo = key==='test' && event.id==='test';
      if (!demo && (!Object.hasOwn(names,key) || !/^[a-f0-9]{16}$/.test(event.id) || event.level!=='ALERT' ||
          ![1,2].includes(event.severity) || !Number.isSafeInteger(event.at) || event.at>Date.now()+60000 || Date.now()-event.at>86400000)) continue;
      if (shown.has(key)) continue;
      shown.add(key);
      if (!demo && get('ack.'+key)===event.id) continue;
      const line = document.createElement('div');
      line.style.cssText='padding:10px;background:#671e19;color:white;border-radius:10px;margin:4px 0';
      line.textContent = demo ? 'TEST · No incident ' : (event.severity===2?'Escalated · ':'Critical · ')+names[key]+' · '+new Date(event.at).toLocaleString()+' ';
      function action(label,fn) {
        const b=document.createElement('button'); b.className='btn'; b.textContent=label;
        b.onclick=()=>{fn();render();}; line.append(b);
      }
      action('Acknowledge',()=>{if(demo)test=false;else put('ack.'+key,event.id);});
      if (!demo) {
        const muted=Number(get('mute.'+key))>Date.now();
        action(muted?'Unmute':'Mute 1 hour',()=>put('mute.'+key,muted?0:Date.now()+3600000));
        if (get('seen.'+key)!==event.id) {
          put('seen.'+key,event.id);
          if (!muted && get('off.'+key)!=='1' && Date.now()-event.at<3600000) play();
        }
      }
      banner.append(line);
    }
  }
  for (const [key,name] of Object.entries(names)) {
    const label=document.createElement('label'), box=document.createElement('input');
    box.type='checkbox'; box.checked=get('off.'+key)!=='1';
    box.onchange=()=>put('off.'+key,box.checked?'0':'1');
    label.style.display='block'; label.append(box,' '+name); details.querySelector('div').append(label);
  }
  details.querySelector('button').onclick=async()=>{
    test=true; render();
    try { sound ||= new AudioContext(); await sound.resume(); details.lastChild.textContent='Sound enabled for this tab.'; play(); }
    catch { details.lastChild.textContent='Browser audio unavailable.'; }
  };
  async function poll() {
    if (busy || stopped || document.hidden) return;
    busy=true;
    try {
      const result=await api('GET','/api/notices?critical=1');
      if(stopped)return;
      if(!result.coverage) throw new Error();
      events=result.notices;
      const labels={array:'Drive and parity',login:'Sign-ins',rewrite:'Rewrite guard',s61:'S61',smart:'SMART trends',intrusion:'Confirmed intrusion'};
      details.querySelector('p').textContent=Object.entries(labels).map(([k,n])=>n+(result.coverage[k]?' enabled':' unavailable')).join(' · ')+'. Sound settings and acknowledgements apply to this browser. Keep this dashboard visible for updates.';
      render();
    } catch { details.querySelector('p').textContent='Monitoring unavailable. Any displayed alerts may be stale.'; }
    finally {busy=false;}
  }
  poll(); timer=setInterval(poll,15000);
  return ()=>{stopped=true; clearInterval(timer); host.remove(); sound?.close();};
}
