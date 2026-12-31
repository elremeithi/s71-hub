// Loaded only by the app's offline Alarms WebView. All dates are calculated by Android's TZDB.
icons.WorldClock='<circle cx="12" cy="12" r="10"/><ellipse cx="12" cy="12" rx="4" ry="10"/><path d="M2 12h20M5 6.5h14M5 17.5h14"/>'
let wcLastSecond=-1, wcSearchTimer, wcSearchGeneration=0, wcBaseChoices=[]
const wcElement=(tag,cls,txt)=>{
 const e=document.createElement(tag)
 if(cls)e.className=cls
 if(txt!==undefined)e.textContent=txt
 return e
}
function wcSaved(){
 try{return JSON.parse(Native.worldClockRead())}catch(e){return []}
}
function wcWrite(next){
 if(!Native.worldClockWrite(JSON.stringify(next))){toast('Unable to save world clocks.');return false}
 return true
}
function wcDay(n){
 return n===0?'Today':n===1?'Tomorrow':n===-1?'Yesterday':n>0?'+'+n+' days':n+' days'
}
function drawWorldClock(){
 main.innerHTML='<div class="worldHeading heading"><h2>World Clock</h2><button class="primary" onclick="openWorldSearch()">'+icon('Plus')+' Add city</button></div>'+
 '<p class="worldHelp">Device time zone rules · No location or internet needed</p>'+
 '<div id="worldLocal" class="worldLocal"></div><div id="worldRows" class="worldRows"></div>'+
 '<p id="worldEmpty">Add cities and time zones to compare with your local time.</p>'
 wcLastSecond=-1
 tickWorldClock()
}
function wcButton(label,txt,action,disabled=false){
 const b=wcElement('button','worldAction',txt)
 b.type='button';b.setAttribute('aria-label',label);b.title=label;b.disabled=disabled
 b.addEventListener('click',action)
 return b
}
function wcRow(host,clock,i,count){
 const row=wcElement('div','worldRow')
 if(i==null)row.classList.add('worldNow')
 const title=wcElement('div','worldCity',i==null?'Local time':clock.name)
 row.append(title,wcElement('div','worldTime',clock.time),
   wcElement('div','worldWhen',(i==null?'Today':wcDay(clock.dayShift))+' · '+clock.date+' · '+clock.offset),
   wcElement('div','worldZone',clock.zone.replaceAll('_',' ')))
 if(i!=null){
   const actions=wcElement('div','worldActions')
   actions.append(wcButton('Move '+clock.name+' up','↑',()=>wcMove(i,-1),i===0),
    wcButton('Move '+clock.name+' down','↓',()=>wcMove(i,1),i===count-1),
    wcButton('Rename '+clock.name,'Rename',()=>wcRename(i)),wcButton('Remove '+clock.name,'Remove',()=>wcRemove(i)))
   row.append(actions)
 }
 host.append(row)
 return row
}
function wcUpdateRow(row,c,i){
 row.querySelector('.worldTime').textContent=c.time
 row.querySelector('.worldWhen').textContent=(i==null?'Today':wcDay(c.dayShift))+' · '+c.date+' · '+c.offset
 row.querySelector('.worldZone').textContent=c.zone.replaceAll('_',' ')
}
function tickWorldClock(){
 const local=$('#worldLocal'),rows=$('#worldRows')
 if(!local||!rows)return
 const second=Math.floor(Date.now()/1000)
 if(wcLastSecond===second)return
 wcLastSecond=second
 let snapshot
 try{snapshot=JSON.parse(Native.worldClockNow(!!data.military))}catch(e){snapshot={}}
 if(!snapshot.local||!Array.isArray(snapshot.clocks)){
   local.textContent='Clock data unavailable';return
 }
 const clocks=snapshot.clocks
 if(!local.firstElementChild||!local.querySelector('.worldTime')){
   local.textContent='';wcRow(local,snapshot.local,null,0)
 }else wcUpdateRow(local.firstElementChild,snapshot.local,null)
 // Do not replace focused accessibility actions every second.
 const key=JSON.stringify(clocks.map(c=>[c.zone,c.name]))
 if(rows.dataset.key!==key){
   rows.textContent='';rows.dataset.key=key
   clocks.forEach((c,i)=>wcRow(rows,c,i,clocks.length))
 }else clocks.forEach((c,i)=>wcUpdateRow(rows.children[i],c,i))
 $('#worldEmpty').hidden=clocks.length!==0
}
function wcRefresh(){
 wcLastSecond=-1;tickWorldClock()
}
function wcMove(i,delta){
 const rows=wcSaved(),j=i+delta
 if(i<0||j<0||i>=rows.length||j>=rows.length)return
 ;[rows[i],rows[j]]=[rows[j],rows[i]]
 if(wcWrite(rows))wcRefresh()
}
function wcRemove(i){
 const rows=wcSaved()
 if(i<0||i>=rows.length)return
 rows.splice(i,1)
 if(wcWrite(rows))wcRefresh()
}
function wcRename(i){
 const rows=wcSaved(),item=rows[i]
 if(!item)return
 modal('Rename clock','<label for="worldRenameInput">City or label</label><input id="worldRenameInput" maxlength="100" autocomplete="off">'+
 '<p>The selected time zone is unchanged.</p><button id="worldRenameSave" class="primary wide">Save name</button>')
 const input=$('#worldRenameInput')
 input.value=item.name
 $('#worldRenameSave').addEventListener('click',()=>{
   const next=wcSaved()
   if(!next[i]||next[i].zone!==item.zone||next[i].name!==item.name)return dlg.close()
   next[i].name=input.value.trim()
   if(wcWrite(next)){dlg.close();wcRefresh()}
 })
}
function openWorldSearch(){
 if(wcSaved().length>=64){toast('Up to 64 world clocks. Remove one first.');return}
 modal('Add city','<label for="worldSearch">Search city or time zone</label>'+
 '<input id="worldSearch" type="search" maxlength="128" placeholder="Example: Dubai, Tokyo, London" autocomplete="off">'+
 '<p>Time zones from the device and worldwide offline city data (GeoNames contributors · CC BY 4.0). You can rename any clock.</p>'+
 '<div id="worldResults" class="worldResults"></div>')
 const input=$('#worldSearch')
 input.addEventListener('input',()=>{wcSearchGeneration++;clearTimeout(wcSearchTimer);wcSearchTimer=setTimeout(wcSearchResults,300)})
 wcSearchResults()
}
function wcSearchResults(){
 const results=$('#worldResults'),input=$('#worldSearch')
 if(!results||!input||!dlg.open)return
 const generation=++wcSearchGeneration
 try{wcBaseChoices=JSON.parse(Native.worldClockSearch(input.value))}catch(e){wcBaseChoices=[]}
 wcRenderChoices(wcBaseChoices,input.value.trim().length>=2)
 if(input.value.trim().length>=2)Native.worldClockCitySearch(input.value,generation)
}
function wcCatalogResults(generation,raw){
 if(generation!==wcSearchGeneration||!dlg.open||!$('#worldResults'))return
 let matches
 try{matches=JSON.parse(raw)}catch(e){matches=[]}
 const seen=new Set(),merged=[]
 for(const c of [...matches,...wcBaseChoices]){
   const key=c.zone+'\n'+c.name.toLocaleLowerCase()
   if(seen.has(key))continue
   seen.add(key);merged.push(c)
   if(merged.length>=100)break
 }
 wcRenderChoices(merged,false)
}
function wcRenderChoices(choices,loading){
 const results=$('#worldResults')
 if(!results)return
 results.textContent=''
 if(!choices.length&&!loading){results.append(wcElement('p','', 'No match. Search by nearby major city or time zone.'));return}
 for(const c of choices){
   const b=wcElement('button','worldChoice')
   b.type='button';b.append(wcElement('span','worldCity',c.name),wcElement('span','worldZone',(c.detail?c.detail+' · ':'')+c.zone.replaceAll('_',' ')))
   b.addEventListener('click',()=>wcAdd(c))
   results.append(b)
 }
 if(loading)results.append(wcElement('p','','Searching offline city catalog…'))
 else if(choices.length>=100)results.append(wcElement('p','','Refine the search to see more results.'))
}
function wcAdd(c){
 const rows=wcSaved()
 if(rows.some(r=>r.zone===c.zone&&r.name.toLocaleLowerCase()===c.name.toLocaleLowerCase())){
   toast('Clock already added.');return
 }
 if(rows.length>=64){toast('Up to 64 world clocks.');return}
 rows.push({zone:c.zone,name:c.name})
 if(wcWrite(rows)){dlg.close();wcRefresh()}
}
