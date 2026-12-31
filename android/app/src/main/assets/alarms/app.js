const $=s=>document.querySelector(s), main=$('main'), dlg=$('dialog'), pad=n=>String(n).padStart(2,'0')
const icon=(name,size=20)=>`<svg width="${size}" height="${size}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${icons[name]}</svg>`
const btn=(action,name,label,cls='')=>`<button class="${cls}" onclick="${action}" aria-label="${label}" title="${label}">${icon(name)}</button>`
const esc=s=>s.replaceAll('&','&amp;').replaceAll('<','&lt;').replaceAll('"','&quot;')
const pages=['Alarms','Timer','Stopwatch','Challenges','Settings','World Clock'], symbols=['AlarmClock','Hourglass','Timer','Puzzle','Settings','WorldClock']
const clockTabs=[0,1,2,3,5]
const games=[
 ['Math','Calculator','Solve a mental arithmetic problem.'],
 ['Memory','Brain','Repeat a flashing pattern.'],
 ['Typing','Keyboard','Type a phrase exactly as shown.'],
 ['Sequence','Grid2x2','Tap shuffled numbers in order.'],
 ['Odd one out','ScanEye','Spot the different symbol.'],
 ['Color match','Palette','Identify the ink color of a word.'],
 ['Reverse digits','Binary','Enter a number backwards.'],
 ['Rapid tap','Hand','Hit a moving target repeatedly.'],
 ['Word scramble','Shuffle','Rebuild a scrambled word.'],
 ['Hold','Fingerprint','Press and hold without releasing.']
]
const pics=['Sunrise','Dumbbell','Coffee','Moon','BriefcaseBusiness','Sun','BookOpen','Bell'], tones=['Daybreak','Chimes','Pulse','First Light','Bamboo Bounce','Starlight','Morning Birds','Arcade Rush','Twin Bell'], days=['Sun','Mon','Tue','Wed','Thu','Fri','Sat']
const base=(time,label,pic,repeat,chain,on=true)=>({id:Math.random(),time,label,pic,repeat,chain,on,tone:0,snooze:5,level:1})
let snapshot=Native.read()
const data=JSON.parse(snapshot)||{alarms:[base('06:30','Morning routine',0,'12345',[0],false),base('07:15','Gym time',1,'135',[1],false),base('09:00','Weekend',2,'06',[2],false),base('22:30','Bedtime',3,'0123456',[],false)],volume:65,queue:[]}
const alarms=data.alarms
function save(){
 if(!Native.write(snapshot,JSON.stringify(data))){location.reload();return}
 snapshot=Native.read()
}
let page=0,ring=false,practice=false,toastId,previewTimer,previewButton
function toast(s){$('#toast').textContent=s;clearTimeout(toastId);toastId=setTimeout(()=>$('#toast').textContent='',3500)}
function stopSample(){
 clearTimeout(previewTimer)
 if(previewButton){previewButton.innerHTML=previewButton.dataset.initial;previewButton=null}
 Native.sample(-1,0)
}
function play(t,button){
 const same=button&&previewButton===button
 stopSample()
 if(same)return
 Native.sample(t,data.volume)
 if(button){
  previewButton=button
  button.dataset.initial=button.innerHTML
  button.innerHTML=icon('X',17)+' Stop'
 }
 previewTimer=setTimeout(stopSample,t<3?1800:8100)
}
dlg.addEventListener('close',stopSample)
document.addEventListener('visibilitychange',()=>{if(document.hidden)stopSample()})
document.addEventListener('change',e=>{if(['tone','newTone','timerTone'].includes(e.target.id))stopSample()})
function next(a,now=new Date()){
 if(a.until)return a.until
 for(let i=0;i<=7;i++){
 let d=new Date(now);d.setDate(d.getDate()+i);d.setHours(...a.time.split(':').map(Number),0,0)
 if(d>now&&(!a.repeat||a.repeat.includes(d.getDay())))return +d
 }
}
function schedule(a){delete a.until;delete a.used;a.due=a.on?next(a):null}

function time(t){
 let [h,m]=t.split(':')
 return data.military?t:`${+h%12||12}:${m} <small>${+h>=12?'PM':'AM'}</small>`
}
function clock(d){return pad(d.getHours())+':'+pad(d.getMinutes())}
function hero(){
 let a=alarms.filter(a=>a.on).sort((a,b)=>a.due-b.due)[0]
 if(!a)return '<h1 class="none">No alarms set</h1>Enjoy your quiet time'
 let d=new Date(a.due),now=new Date(),tom=new Date();tom.setDate(now.getDate()+1)
 let mins=Math.max(0,Math.ceil((d-now)/60000)),h=Math.floor(mins/60)
 let day=d.toDateString()===now.toDateString()?'Today':d.toDateString()===tom.toDateString()?'Tomorrow':d.toLocaleDateString('en-US',{weekday:'long'})
 return `<h1>${time(clock(d))}</h1>${a.until?'Snoozed':day} <b>·</b> in ${h?h+'h ':''}${mins%60}m`
}
function repeat(a){return a.until?'Snoozed until '+clock(new Date(a.until)):({'12345':'Weekdays','06':'Weekends','0123456':'Every day','':'Once'}[a.repeat]||[...a.repeat].map(i=>days[i]).join(', '))}
function draw(p=page){
 stopSample()
 if(page!==p)window.scrollTo(0,0)
 page=p
 if(viewMode==='mini')requestAnimationFrame(positionTimer)
 document.body.classList.toggle('preferences',p===4)
 if(p===4)return settingsPage()
 $('nav').innerHTML=clockTabs.map(i=>`<button class="${i===page?'active':''}" aria-current="${i===page?'page':'false'}" onclick="draw(${i})">${icon(symbols[i])}${pages[i]}</button>`).join('')
 $('#tools').innerHTML=btn('play(data.newTone);toast(tones[data.newTone])','Volume2','Test sound')+btn('settings()','Settings','Settings')
 if(p===3){main.innerHTML=`<h2>Challenges</h2><p>Practice a challenge or combine several when you edit an alarm.</p><div class="cards">${games.map(([n,s,d],i)=>`<button onclick="testGame(${i})"><i class="c${i%4}">${icon(s,25)}</i><strong>${n}</strong>${d}</button>`).join('')}</div>`;return}
 if(p===5){drawWorldClock();return}
 if(p){showClock();return}
 main.innerHTML=`<section><div>${icon('BellRing',18)} Next alarm</div><article>${hero()}</article></section>
 <div class="heading"><h2>My alarms</h2><button class="primary" onclick="edit(-1)">${icon('Plus')} Add alarm</button></div>
 ${alarms.map((a,i)=>`<div class="row ${a.on?'':'off'}">
 <button class="detail" onclick="edit(${i})"><i class="c${a.pic%4}">${icon(pics[a.pic],27)}</i><span class="time">${time(a.time)}</span>
 <span class="label">${esc(a.label)}<sub>${repeat(a)}</sub></span>
 <span class="chip">${a.chain.length?icon(games[a.chain[0]][1],16)+games[a.chain[0]][0]+(a.chain.length>1?' +'+(a.chain.length-1):''):icon('BellOff',16)+'No challenge'}</span></button>
 <button role="switch" aria-checked="${a.on}" aria-label="Toggle ${esc(a.label)}" onclick="toggle(${i})"></button>${btn('options('+i+')','EllipsisVertical','Alarm options','more')}</div>`).join('')}
 <footer>${icon('Info',16)} <span id="status"></span><button onclick="setup()">Alarm access</button></footer>`
}
function toggle(i){let a=alarms[i];a.on=!a.on;schedule(a);save();draw();if(a.on&&!JSON.parse(Native.access()).every(Boolean))setup()}
function modal(title,body){
 dlg.innerHTML=`<div class="heading"><h2>${title}</h2>${ring?'':btn('dlg.close()','X','Close')}</div>`+body
 if(!dlg.open)dlg.showModal()
 dlg.scrollTop=0
}
dlg.oncancel=e=>{if(ring)e.preventDefault()}
function options(i){
 modal(esc(alarms[i].label),[['Pencil','Edit alarm','edit('+i+')'],['Play','Test alarm','start(alarms['+i+'],true)'],['Copy','Duplicate','edit('+i+',true)'],['Trash2','Delete','removeAlarm('+i+')']].map(([s,n,f])=>`<button class="option" onclick="${f}">${icon(s)}${n}</button>`).join(''))
}
function removeAlarm(i){modal('Delete alarm?',`<p>${esc(alarms[i].label)} · ${time(alarms[i].time)}</p><button class="primary wide" onclick="alarms.splice(${i},1);save();dlg.close();draw()">Delete</button>`)}
const select=(id,list,value)=>`<select id="${id}">${list.map((s,i)=>`<option value="${i}" ${i==value?'selected':''}>${s}</option>`).join('')}</select>`
let draft
function edit(i,copy=false){
 const a=draft=i<0?{...base(data.newTime,'',0,data.newRepeat,[...data.newChain]),tone:data.newTone,snooze:data.newNap,level:data.newLevel}:structuredClone(alarms[i])
 modal(i<0||copy?'Add alarm':'Edit alarm',`<form id="editor">
 <div class="pair"><label>Time<input id="when" type=time required value="${a.time}"></label><label>Label<input maxlength=32 id="name" placeholder="Alarm" value="${esc(a.label)}"></label></div>
 <div class="choices">${pics.map((x,j)=>`<button type=button aria-label="${x}" aria-pressed="${a.pic===j}" onclick="draft.pic=${j};this.parentElement.querySelector('[aria-pressed=true]').ariaPressed='false';this.ariaPressed='true'">${icon(x,18)}</button>`).join('')}</div>
 Repeat <span id="summary">${repeat({...a,until:0})}</span><div class="choices">${weekdayOrder().map(j=>`<button type=button aria-label="${days[j]}" aria-pressed="${a.repeat.includes(j)}" onclick="pick(this,${j},true)">${days[j][0]}</button>`).join('')}</div>
 Dismiss challenges <span id="count">${a.chain.length} selected</span>
 <div class="chips">${games.map(([n,s],j)=>`<button type=button aria-pressed="${a.chain.includes(j)}" onclick="pick(this,${j})">${icon(s,15)}${n}</button>`).join('')}</div>
 <div class="pair"><label>Difficulty${select('level',['Easy','Medium','Hard'],a.level)}</label><label>Snooze${select('nap',['Off','5 min','10 min','15 min'],a.snooze/5)}</label></div>
 <label>Alarm sound</label><div class="pair">${select('tone',tones,a.tone)}<button type=button onclick="play(+$('#tone').value,this)">${icon('Play',17)} Preview</button></div>
 <button class="primary wide">Save alarm</button></form>`)
 $('#editor').onsubmit=e=>{
 e.preventDefault()
 Object.assign(a,{time:$('#when').value,label:$('#name').value.trim()||'Alarm',on:true,level:+$('#level').value,snooze:5*$('#nap').value,tone:+$('#tone').value})
 if(copy)a.id=Math.random();schedule(a);if(i<0||copy)alarms.push(a);else alarms[i]=a
 alarms.sort((a,b)=>a.time.localeCompare(b.time));save();dlg.close();draw();if(!JSON.parse(Native.access()).every(Boolean))return setup();toast('Alarm set for '+new Date(a.due).toLocaleString([], {weekday:'short',hour:'numeric',minute:'2-digit'}))
 }
}
function pick(el,j,day){
 el.ariaPressed=String(el.ariaPressed!=='true')
 if(day){draft.repeat=draft.repeat.includes(j)?draft.repeat.replace(j,''):[...draft.repeat,j].sort().join('');$('#summary').textContent=repeat({...draft,until:0})}
 else{draft.chain=draft.chain.includes(j)?draft.chain.filter(x=>x!==j):draft.chain.concat(j);$('#count').textContent=draft.chain.length+' selected'}
}
let candidate=null
function parseBackup(source){
 const check=ok=>{if(!ok)throw Error('Invalid backup')}
 const integer=(n,max)=>Number.isInteger(n)&&n>=0&&n<=max
 const validTime=s=>typeof s==='string'&&/^([01]\d|2[0-3]):[0-5]\d$/.test(s)
 const validDays=s=>typeof s==='string'&&/^[0-6]{0,7}$/.test(s)&&new Set(s).size===s.length
 const validChain=a=>Array.isArray(a)&&a.length<=games.length&&a.every(n=>integer(n,games.length-1))&&new Set(a).size===a.length
 const tone=n=>integer(n,tones.length-1)
 const duration=n=>[0,5,10,15].includes(n)
 const envelope=JSON.parse(source)
 check(envelope.format==='rise-backup'&&envelope.version===1&&Number.isSafeInteger(envelope.created)&&envelope.created>0&&envelope.created<8640000000000000)
 const s=envelope.state
 check(Array.isArray(s.alarms))
 const list=s.alarms.map(a=>{
  check(validTime(a.time)&&typeof a.label==='string'&&a.label.trim()&&a.label.length<=64&&integer(a.pic,pics.length-1))
  check(validDays(a.repeat)&&validChain(a.chain)&&typeof a.on==='boolean'&&tone(a.tone)&&duration(a.snooze)&&integer(a.level,2))
  return {...base(a.time,a.label,a.pic,a.repeat,a.chain,a.on),tone:a.tone,snooze:a.snooze,level:a.level}
 })
 const options={
  theme:v=>['light','dark','oled'].includes(v),weekStart:v=>integer(v,1),vibration:v=>integer(v,3),
  fade:v=>[0,10,30,60,120].includes(v),limit:v=>[0,1,2,3,5].includes(v),rounds:v=>[1,2,3,5].includes(v),
  newTime:validTime,newTone:tone,newRepeat:validDays,newChain:validChain,newLevel:v=>integer(v,2),newNap:duration,
  timerTone:tone,timerMinutes:v=>[1,3,5,10,15,20,25,30,45].includes(v),volume:v=>integer(v,100)&&v>0
 }
 const settings={}
 for(const key of Object.keys(defaults)){
  const value=s[key]
  check(options[key]?options[key](value):typeof value==='boolean')
  settings[key]=value
 }
 return {settings,list,date:new Date(envelope.created).toLocaleString()}
}
function reviewBackup(encoded){
 candidate=null
 if(ring||data.queue.length)return
 try{
  const decoded=new TextDecoder('utf-8',{fatal:true}).decode(Uint8Array.from(atob(encoded),c=>c.charCodeAt(0)))
  candidate=parseBackup(decoded)
 }catch{
  modal('Cannot restore','<p>Choose a backup of these alarms, or of the Rise app. Your alarms and settings have not changed.</p><button class="primary wide" onclick="dlg.close()">OK</button>')
  return
 }
 const {list,date}=candidate
 modal('Restore backup?',`<p>${esc(date)}</p><b>${list.length} alarms · ${list.filter(a=>a.on).length} enabled</b>
 ${list.slice(0,5).map(a=>'<p>'+a.time+' · '+esc(a.label)+' · '+tones[a.tone]+'</p>').join('')}
 ${list.length>5?'<p>And '+(list.length-5)+' more</p>':''}
 <p>This replaces your ${alarms.length} current alarms and settings, including snoozes. Enabled alarms start at their next local time. Your timer stays as it is.</p>
 <button class="primary wide" onclick="restoreBackup()">Replace alarms and settings</button>
 <button class="wide" onclick="candidate=null;dlg.close()">Cancel</button>`)
}
function restoreBackup(){
 if(!candidate||ring||data.queue.length)return
 const {list,settings}=candidate
 candidate=null
 list.forEach(schedule)
 const updated={...data,...settings,alarms:list}
 if(!Native.write(snapshot,JSON.stringify(updated))){
  dlg.close();syncRise();toast('Restore interrupted. Please try again.');return
 }
 snapshot=Native.read()
 alarms.splice(0,alarms.length,...list)
 Object.assign(data,settings)
 dlg.close();appearance();draw(0);tick()
 if(!ring&&!JSON.parse(access).every(Boolean))setup()
 else toast('Alarms and settings restored')
}

let previousPage=0
const defaults={
 theme:'dark',military:false,compact:false,showBanner:true,weekStart:0,
 vibration:1,fade:0,limit:0,rounds:1,shuffle:false,
 newTime:'07:00',newTone:0,newRepeat:'',newChain:[],newLevel:1,newNap:5,
 timerTone:0,timerMinutes:5,volume:65
}
function appearance(){
 const root=document.documentElement
 root.dataset.theme=data.theme
 root.classList.toggle('compact',data.compact)
 root.classList.toggle('noHero',!data.showBanner)
 Native.theme(data.theme)
}
function settings(){
 if(page!==4)previousPage=page
 draw(4);window.scrollTo(0,0)
}
function leaveSettings(){draw(previousPage);window.scrollTo(0,0)}
function pref(key,value){
 data[key]=value
 save()
 if(['theme','compact','showBanner'].includes(key))appearance()
 if(key==='theme')document.querySelectorAll('.themes button').forEach(el=>el.setAttribute('aria-pressed',el.dataset.mode===value))
 if(key==='weekStart')$('#repeatDefaults').innerHTML=defaultDays()
}
function weekdayOrder(){return Array.from({length:7},(_,i)=>(i+data.weekStart)%7)}
function defaultDays(){
 return weekdayOrder().map(i=>`<button aria-label="${days[i]}" aria-pressed="${data.newRepeat.includes(i)}" onclick="chooseDefault(this,${i},true)">${days[i]}</button>`).join('')
}
function chooseDefault(el,i,day){
 const key=day?'newRepeat':'newChain'
 let list=day?[...data[key]].map(Number):[...data[key]]
 const active=!list.includes(i)
 list=active?[...list,i]:list.filter(x=>x!==i)
 el.setAttribute('aria-pressed',active)
 pref(key,day?list.sort().join(''):list)
 $('#repeatText').textContent=repeat({repeat:data.newRepeat})
 $('#chainText').textContent=chainDescription()
}
function chainDescription(){return data.newChain.map(i=>games[i][0]).join(' → ')||'Dismiss with a button'}
function group(iconName,name,content){
 return `<div class="block"><h3>${icon(iconName,19)}${name}</h3><div class="panel">${content}</div></div>`
}
function setting(name,control,note=''){
 return `<label class="setting"><span>${name}${note?'<em>'+note+'</em>':''}</span>${control}</label>`
}
function togglePref(key,name,note=''){
 return setting(name,`<input type="checkbox" id="${key==='showBanner'?'showNext':key}" ${data[key]?'checked':''} onchange="pref('${key}',this.checked)">`,note)
}
function menu(key,name,options,note=''){
 return setting(name,`<select id="${key}" onchange="pref('${key}',+this.value)">${options.map((item,i)=>{
 const [value,label]=Array.isArray(item)?item:[i,item]
 return `<option value="${value}" ${value===data[key]?'selected':''}>${label}</option>`
 }).join('')}</select>`,note)
}
function settingsPage(){
 main.innerHTML=`<div class="prefs">
 <div class="settingsTitle"><button aria-label="Back" onclick="leaveSettings()"><svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M20 12H4M12 4l-8 8 8 8"/></svg></button><h2>Settings</h2><button onclick="leaveSettings()">Done</button></div>
 ${group('Palette','Appearance',`
 <div class="themes">${['light','dark','oled'].map((mode,i)=>`<button data-mode="${mode}" aria-pressed="${mode===data.theme}" onclick="pref('theme','${mode}')"><span>7:00<b></b></span>${['Light','Dark','OLED'][i]}</button>`).join('')}</div>
 ${togglePref('military','24-hour time')}
 ${menu('weekStart','Start week on',['Sunday','Monday'])}
 ${togglePref('showBanner','Next alarm banner')}
 ${togglePref('compact','Compact alarm list')}`)}
 ${group('Volume2','Sound & vibration',`
 <div class="volume"><label>Alarm volume <output id="percent">${data.volume}%</output>
 <input id="vol" type="range" min="1" max="100" value="${data.volume}" oninput="$('#percent').textContent=this.value+'%'" onchange="pref('volume',+this.value);play(data.newTone,this)"></label>
 <em>Relative to Android’s alarm volume. Also applies to timers.</em></div>
 ${menu('fade','Gradual volume',['Off',...[10,30,60,120].map(v=>[v,v+' sec'])],'Start alarms quietly and build to full volume.')}
 ${menu('vibration','Vibration',['Off','Double pulse','Quick pulses','Long pulse'],'For alarms and timers.')}`)}
 ${group('AlarmClock','New alarm defaults',`
 <div class="hint">These choices only apply to alarms you create from now on.</div>
 ${setting('Time',`<input type="time" id="newTime" required value="${data.newTime}" onchange="if(this.value)pref('newTime',this.value);else this.value=data.newTime">`)}
 <div class="multi">Repeat<em id="repeatText">${repeat({repeat:data.newRepeat})}</em><div id="repeatDefaults">${defaultDays()}</div></div>
 ${menu('newTone','Alarm sound',tones)}
 <button class="option" onclick="play(data.newTone,this)">${icon('Play',17)} Preview sound</button>
 ${menu('newNap','Snooze duration',['Off',[5,'5 min'],[10,'10 min'],[15,'15 min']])}
 <div class="multi">Dismiss challenges<em id="chainText">${chainDescription()}</em>
 <div class="chips">${games.map(([name,s],i)=>`<button aria-pressed="${data.newChain.includes(i)}" onclick="chooseDefault(this,${i},false)">${icon(s,15)}${name}</button>`).join('')}</div></div>
 ${menu('newLevel','Difficulty',['Easy','Medium','Hard'])}`)}
 ${group('Puzzle','Snooze & dismissal',`
 ${menu('limit','Max snoozes',['Unlimited',[1,'Once'],[2,'Twice'],[3,'3 times'],[5,'5 times']],'Per alarm occurrence, including existing alarms.')}
 ${menu('rounds','Challenge rounds',[[1,'1 round'],[2,'2 rounds'],[3,'3 rounds'],[5,'5 rounds']],'Complete the whole challenge list each round.')}
 ${togglePref('shuffle','Shuffle challenges','Randomize the order each time an alarm rings.')}`)}
 ${group('Hourglass','Timer',`
 ${menu('timerMinutes','Starting duration',[1,3,5,10,15,20,25,30,45].map(n=>[n,n+' min']))}
 ${menu('timerTone','Timer sound',tones)}
 <button class="option" onclick="play(data.timerTone,this)">${icon('Play',17)} Preview timer sound</button>`)}
 ${group('Copy','Backup & restore',`
 <div class="hint">Save your alarms, ringtones and settings as a readable JSON file. Keep it private. Active timers and snoozes are excluded. A backup made in the Rise app can be restored here too; then switch its alarms off there, or both ring.</div>
 <button class="option" onclick="Native.document(true)">${icon('Copy')} Save backup</button>
 <button class="option" onclick="Native.document(false)">${icon('Repeat')} Restore from file</button>`)}
 ${group('Settings','System',`
 <button class="option" onclick="setup()">${icon('Bell')} Alarm permissions <em id="permissionState"></em></button>
 <button class="option" onclick="resetOptions()">${icon('Repeat')} Restore default settings</button>`)}
 <footer>From Rise 1.4</footer></div>`
}
function resetOptions(){
 modal('Reset settings?',`<p>Restore the dark theme and all default settings. Your alarms and timer will stay in place.</p><button class="wide primary" onclick="Object.assign(data,defaults);save();appearance();dlg.close();settings()">Reset settings</button><button class="wide" onclick="dlg.close()">Cancel</button>`)
}
let current,step,session=0
function testGame(i){start(base('','Practice',0,'',[i]),true,true)}
function start(a,test=false,silent=false){
 if(!a.timer&&(!test||!silent)){
   const order=data.shuffle?shuffle([...a.chain]):a.chain
   a={...a,chain:Array.from({length:data.rounds},()=>order).flat()}
 }
 current=a;practice=test;step=0;ring=!test
 stopSample();if(!silent)play(a.tone)
 challenge()
}
function finish(snooze=false){
 session++;stopSample()
 if(!practice){
 data.queue.shift()
 if(snooze){
 let until=Date.now()+current.snooze*60000
 if(current.timer)data.timer={end:until}
 else if(alarms.some(a=>a.id===current.id)){
 let a=alarms.find(a=>a.id===current.id);a.on=true;a.used=(current.used||0)+1;a.until=a.due=until
 }
 else alarms.push({...current,used:(current.used||0)+1,repeat:'',on:true,due:until,until})
 }
 save()
 }
 ring=false;dlg.close();Native.display(false);draw();tick();toast(snooze?'Snoozed for '+current.snooze+' minutes':practice?'Practice complete':'Dismissed')
}
const rand=n=>Math.floor(Math.random()*n),choice=a=>a[rand(a.length)]
function shuffle(a){for(let i=a.length-1;i>0;i--){let j=rand(i+1);[a[i],a[j]]=[a[j],a[i]]}return a}
function challenge(){
 let token=++session,a=current,L=a.level,k=a.chain[step],n=L+3
 function win(){if(token!==session||!dlg.open||!board.isConnected)return;if(++step>=a.chain.length)finish();else challenge()}
 modal(esc(a.label),`<div class="game"><sub>${practice?'Practice':time(clock(new Date()))}${k==null?'':' · '+(step+1)+' of '+a.chain.length}</sub>
 <h2>${games[k]?.[0]||'Time’s up!'}</h2><p id="instruction"></p><div id="board"></div><p id="feedback" role=status></p></div>
 ${!practice&&a.snooze&&(!data.limit||(a.used||0)<data.limit)?`<button class="wide" onclick="finish(true)">Snooze · ${a.snooze} min</button>`:''}`)
 const board=$('#board'),say=s=>$('#instruction').textContent=s,wrong=()=>$('#feedback').textContent='Try again'
 function grid(items,click,cols=3){
 board.className='grid';board.style.gridTemplateColumns='repeat('+cols+',1fr)'
 board.innerHTML=items.map(x=>'<button>'+x+'</button>').join('')
 Array.from(board.children).forEach((el,i)=>el.onclick=()=>click(el,i))
 }
 function answer(q,result,num=true){
 say(q);board.innerHTML=`<form><input autocomplete=off aria-label="Answer" ${num?'inputmode=numeric':''} required><button class="primary wide">Check answer</button></form>`
 let input=board.querySelector('input');input.focus()
 board.firstChild.onsubmit=e=>{e.preventDefault();if(input.value.trim()===String(result))win();else{wrong();input.select()}}
 }
 if(k==null){board.innerHTML='<button class="primary wide" onclick="finish()">Dismiss</button>';return}
 if(k===0){let x=rand([9,50,20][L])+3,y=rand([9,40,11][L])+2;answer(x+(L===2?' × ':' + ')+y+' = ?',L===2?x*y:x+y)}
 if(k===1){
 let seq=Array.from({length:n},()=>rand(9)),pos=0,ready=false
 grid(Array(9).fill(''),(el,i)=>{
 if(!ready)return
 if(i!==seq[pos]){challenge();wrong();return}
 el.classList.add('lit');setTimeout(()=>el.classList.remove('lit'),170)
 if(++pos===n)win()
 })
 say('Watch the pattern')
 seq.forEach((i,j)=>{let el=board.children[i];setTimeout(()=>el.classList.add('lit'),400+j*650);setTimeout(()=>el.classList.remove('lit'),860+j*650)})
 setTimeout(()=>{if(token===session&&dlg.open&&board.isConnected){ready=true;say('Repeat the pattern')}},n*650+300)
 }
 if(k===2){let phrase=choice(['Rise and shine','Good morning','Today is mine'])+['',' and here we go',' and a new adventure awaits'][L];answer(phrase,phrase,false);$('#board input').placeholder='Copy the phrase'}
 if(k===3){let j=1; say('Tap in order starting with 1');grid(shuffle(Array.from({length:(L+2)*3},(_,i)=>i+1)),el=>{if(+el.textContent!==j)return wrong();el.disabled=true;if(++j>board.children.length)win()})}
 if(k===4){say('Find the odd one out');let count=n*n,target=rand(count);grid(Array.from({length:count},(_,i)=>icon(i===target?'SunMedium':'Sun',24)),(_,i)=>i===target?win():wrong(),n)}
 if(k===5){
 let colors=['Red','Blue','Green','Purple','Orange'].slice(0,n),c=choice(colors)
 say('Choose the ink color');$('#instruction').insertAdjacentHTML('afterend','<h2 style="color:'+c+'">'+choice(colors.filter(x=>x!==c))+'</h2>')
 grid(colors,el=>el.textContent===c?win():wrong(),2)
 }
 if(k===6){let s=String(rand(9*10**n)+10**n);answer('Reverse '+s,[...s].reverse().join(''))}
 if(k===7){let left=n*3;function move(){say('Tap the sun · '+left+' left');let i=rand(9);grid(Array.from({length:9},(_,j)=>j===i?icon('Sun'):''),(_,j)=>{if(i===j){if(--left)move();else win()}})}move()}
 if(k===8){let s=choice([['bird','dawn','rise'],['coffee','pillow','sunny'],['sunshine','breakfast','morning']][L]),mix=s;while(mix===s)mix=shuffle([...s]).join('');answer('Unscramble '+mix,s,false)}
 if(k===9){
 say('Hold for '+n+' seconds');board.innerHTML='<button class="primary wide hold">Hold here</button>'
 let el=board.firstChild,id
 el.onpointerdown=e=>{el.setPointerCapture(e.pointerId);clearTimeout(id);id=setTimeout(win,n*1000);el.style.animation='fade '+n+'s linear'}
 el.onlostpointercapture=()=>{clearTimeout(id);el.style.animation=''}
 }
}
let viewMode='normal',miniPosition=null
const overlay=document.createElement('aside')
overlay.id='floatingTimer'
overlay.hidden=true
document.body.appendChild(overlay)
const timerArt={
 full:'M9 4H4v5m11-5h5v5M4 15v5h5m11-5v5h-5',
 mini:'M4 4h16v16H4z M10 11h7v6h-7z',
 pip:'M8 19H3V5h18v4 M12 12h9v7h-9z M6 8l3 3M6 11h3V8',
 pause:'M9 5v14M15 5v14',
 resume:'M7 4l12 8-12 8z',
 grip:'M5 9h14M5 15h14'
}
const timerIcon=k=>`<svg width="21" height="21" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="${timerArt[k]}"/></svg>`
const modeButton=(k,name)=>`<button onclick="timerMode('${k}')" aria-label="${name}">${timerIcon(k)}${name}</button>`
function timerBack(){
 if(viewMode==='normal')return false
 timerMode('normal')
 return true
}
function returnFromPip(){
 syncRise()
 if(data.timer&&!ring&&!data.queue.length)timerMode('full')
 else timerMode('normal')
}
function timerMode(mode){
 if(!data.timer||ring||data.queue.length)mode='normal'
 if(mode==='pip'){
  timerMode('normal')
  Native.pictureInPicture()
  return
 }
 if(viewMode==='full'||mode==='full')Native.timerFullscreen(mode==='full')
 viewMode=mode
 document.body.classList.toggle('timerExpanded',mode==='full')
 overlay.className=mode
 overlay.hidden=mode==='normal'
 overlay.style.cssText=''
 if(overlay.hidden){overlay.innerHTML='';return}
 const running=!!data.timer.end
 const action=running?'Pause':'Resume'
 const control=`<button class="primary" onclick="toggleTimer()" aria-label="${action} timer">${timerIcon(running?'pause':'resume')}${mode==='full'?action:''}</button>`
 if(mode==='full'){
  overlay.innerHTML=`<div class="fullTop"><span>${icon('Hourglass')} Timer</span>${btn('timerBack()','X','Exit full screen')}</div>
  <div class="fullCenter"><div id="dial"><div><output></output><span>${running?'Counting down':'Paused'}</span></div></div>
  <div class="controls"><button onclick="resetTimer()">Reset</button>${control}</div></div>
  <div class="timerModes">${modeButton('mini','Pop-up')}${modeButton('pip','Over apps')}</div>`
 }else{
  overlay.innerHTML=`<div id="dragTimer">${timerIcon('grip')}<output></output></div>${control}
  <button aria-label="Full screen" onclick="timerMode('full')">${timerIcon('full')}</button>
  ${btn('timerBack()','X','Hide pop-up')}`
  const grip=$('#dragTimer')
  positionTimer()
  let offset
  grip.onpointerdown=e=>{
   grip.setPointerCapture(e.pointerId)
   offset=[e.clientX-overlay.offsetLeft,e.clientY-overlay.offsetTop]
  }
  grip.onpointermove=e=>{
   if(!grip.hasPointerCapture(e.pointerId))return
   miniPosition=[e.clientX-offset[0],e.clientY-offset[1]]
   positionTimer()
  }
 }
 updateClock()
}
function positionTimer(){
 if(viewMode!=='mini')return
 const maxX=innerWidth-overlay.offsetWidth-8
 const nav=$('nav')
 const bottom=nav&&getComputedStyle(nav).position==='fixed'&&nav.offsetHeight?nav.getBoundingClientRect().top:innerHeight
 const maxY=bottom-overlay.offsetHeight-10
 const [x,y]=miniPosition||[maxX,maxY]
 overlay.style.left=Math.max(8,Math.min(x,maxX))+'px'
 overlay.style.top=Math.max(8,Math.min(y,maxY))+'px'
}
window.addEventListener('resize',positionTimer)
function resetTimer(){
 timerMode('normal')
 delete data.timer
 save()
 if(page===1)showClock()
}
function toggleTimer(){
 const t=data.timer,now=Date.now()
 if(!t)return
 if(t.end){
  if(t.end<=now)return
  t.left=t.end-now
  delete t.end
 }else{
  t.end=now+t.left
  delete t.left
 }
 save()
 if(page===1)showClock()
 if(viewMode!=='normal')timerMode(viewMode)
}

let sw=0,since=0,laps=[]
const duration=ms=>[Math.floor(ms/3600000),Math.floor(ms/60000)%60,Math.floor(ms/1000)%60].map(pad).join(':')
const elapsed=()=>sw+(since?Date.now()-since:0)
function showClock(){
 let t=data.timer,timer=page===1
 main.innerHTML=`<div class="clock"><i class="c0">${icon(symbols[page],30)}</i><h2>${pages[page]}</h2>
 ${timer&&!t?`<div class="fields">${['Hours','Minutes','Seconds'].map((s,i)=>`<label><input type=number min=0 max="${i?59:99}" value="${i===1?data.timerMinutes:0}">${s}</label>`).join('')}</div>`:'<h1 id="read"></h1>'}
 <div class="controls"><button onclick="resetClock()">Reset</button><button class="primary" onclick="runClock()">${(timer?t?.end:since)?'Pause':(timer?t:sw)?'Resume':'Start'}</button>${!timer?'<button onclick="if(since){laps.unshift(elapsed());showClock()}">Lap</button>':''}</div>
 ${timer&&t?`<div class="timerModes">${modeButton('full','Full screen')}${modeButton('mini','Pop-up')}${modeButton('pip','Over apps')}</div>`:''}
 ${timer?'<p><button onclick="setup()">Check alarm access</button></p>':laps.map((v,i)=>'<p>Lap '+(laps.length-i)+' · '+duration(v)+'.'+pad(Math.floor(v/10)%100)+'</p>').join('')}</div>`
 updateClock()
}
function resetClock(){if(page===1)return resetTimer();else{sw=since=0;laps=[]}showClock()}
function runClock(){
 if(page===1){
 if(data.timer)return toggleTimer()
 const total=Array.from(document.querySelectorAll('.fields input')).reduce((v,x)=>v*60+x.valueAsNumber,0)*1000
 if(!(total>0)||$('.fields input:invalid'))return toast('Enter a valid duration')
 data.timer={end:Date.now()+total,total}
 save()
 }else if(since){sw=elapsed();since=0}else since=Date.now()
 showClock()
}
function updateClock(){
 const t=data.timer
 const ms=Math.max(0,t?.end?t.end-Date.now():t?.left||0)
 const value=duration(Math.ceil(ms/1000)*1000)
 if(viewMode!=='normal'){
  const out=overlay.querySelector('output')
  if(out&&out.textContent!==value)out.textContent=value
  if(viewMode==='full'){
   const fraction=t?.total?Math.min(1,ms/t.total):1
   $('#dial').style.setProperty('--remaining',(fraction*360).toFixed(2)+'deg')
  }
 }
 const read=$('#read')
 if(!read)return
 const v=elapsed()
 const label=page===1?value:duration(v)+'.'+pad(Math.floor(v/10)%100)
 if(read.textContent!==label)read.textContent=label
}

let access=''
function setup(){
 const list=JSON.parse(Native.access())
 modal('Alarm access','<p>Allow each item, so alarms ring on time and show on your lock screen.</p><div id="permissions">'+
 ['Alarms & reminders','Notifications','Full-screen alarms','High priority alerts'].map((n,i)=>
 '<button class="option" '+(list[i]?'disabled':'onclick="Native.request('+i+')"')+'>'+n+'<span style="margin-left:auto;color:'+(list[i]?'#28826a':'#da4520')+'">'+(list[i]?'Ready':'Allow')+'</span></button>').join('')+
 '</div><p>Check your Android alarm volume and Do Not Disturb settings. Try a one-minute alarm with your screen locked.</p><button class="primary wide" onclick="dlg.close()">Done</button>')
}
function tick(){
 if(page===5)tickWorldClock()
 if(viewMode!=='normal'&&(!data.timer||data.queue.length))timerMode('normal')
 if(!ring&&data.queue.length){Native.display(true);start(data.queue[0],false,true)}
 if($('article'))$('article').innerHTML=hero()
 let status=Native.access()
 if(status!==access){access=status;if(!ring&&dlg.open&&$('#permissions'))setup()}
 if($('#permissionState'))$('#permissionState').textContent=JSON.parse(access).every(Boolean)?'Ready':'Check access'
 if($('#status'))$('#status').textContent=JSON.parse(access).every(Boolean)?'Alarm access ready':'Permissions needed to ring reliably'
}
function syncRise(){
 const value=Native.read()
 if(value!==snapshot){
   snapshot=value
   const state=JSON.parse(value)
   alarms.splice(0,alarms.length,...state.alarms)
   delete data.timer
   Object.assign(data,state,{alarms})
   if(viewMode!=='normal')timerMode(viewMode)
   draw()
 }
 tick()
}
for(const [key,value] of Object.entries(defaults))if(data[key]===undefined)data[key]=value
appearance()
alarms.forEach(a=>{if(a.on&&!a.due)schedule(a)})
save()
$('#back').innerHTML='<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M20 12H4M12 4l-8 8 8 8"/></svg>'
draw();tick()
if(!ring&&!JSON.parse(access).every(Boolean))setup()
setInterval(syncRise,750);setInterval(updateClock,60)
