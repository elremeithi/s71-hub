// Exercise the actual Home network tab with a synthetic response and DOM sinks.
const fs=require('node:fs'), vm=require('node:vm'), assert=require('node:assert/strict');
const box={}, el={};
let ups;
const ctx={api:async(method,path)=>{assert.equal(method,'GET');assert.equal(path,'/api/homenet');return {settings:{ups:'fixture.invalid',upsName:'ups'},ups}},
  $:s=>s==='#hnBox'?box:{}, $$:()=>[],esc:String,every:()=>{}};
vm.runInNewContext(fs.readFileSync('web/assets/homenet.js','utf8'),ctx);
(async()=>{
for(const [status,charge,err,flag] of [['OL RB',100,'',true],['OL\tRB CHRG',0,'',true],['OL RB',undefined,'',true],['OL RB',80,'stale',false],['OL LB',0,'',false],['OL XRB',10,'',false],['OL',100,'',false],['OB LB RB',5,'',true]]){
 ups={status,charge,err};
 await ctx.pageHomeNet(el,{},'ups');
 assert.equal(box.innerHTML.includes('Replace battery (RB)'),flag,status);
 assert(!box.innerHTML.includes('worn out'));
 if(flag)assert(!box.innerHTML.includes('Fine, on mains'));
 if(status==='OB LB RB')assert(box.innerHTML.includes('Battery nearly empty'));
}
console.log('8 synthetic UPS page checks passed');
})().catch(e=>{console.error(e);process.exitCode=1});
