import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';
let view = {preview_token:'a'.repeat(64), files:3,new_bytes:3,identical:1,excluded_roots:{'nonlocal-mount':2},conflicts:[{id:'b'.repeat(64),incoming_bytes:8,existing_bytes:8,suggested_suffix:' (import-bbbbbbbbbbbb)',decision:'pending'}]};
const calls=[], confirmations=[];
let nodes={}, buttons=[];
const el={get innerHTML(){return this.html||'';},set innerHTML(value){
 this.html=value; nodes=Object.fromEntries([...value.matchAll(/<button[^>]+id="([^"]+)"[^>]*>/g)].map(m=>[m[1],{disabled:m[0].includes('disabled')}]));
 buttons=[...value.matchAll(/<button[^>]+data-i="(\d+)" data-choice="([^"]+)"[^>]*>/g)].map(m=>({dataset:{i:m[1],choice:m[2]},disabled:m[0].includes('disabled')}));
}};
const api=async(method,path,body)=>{
 calls.push({method,path,body});
 if(path.endsWith('/status'))return {available:true,live:false};
 if(path.endsWith('/preview'))return {view};
 if(path.endsWith('/review')){view={...view,conflicts:view.conflicts.map(c=>({...c,decision:body.decision}))};return {view};}
 if(path.endsWith('/verify'))return {verified:true,copied:2,identical:1,view};
 if(path.endsWith('/reset'))return {ok:true};
 throw Error('unexpected');
};
const context=vm.createContext({api,$:s=>nodes[s.slice(1)],$$:()=>buttons,esc:s=>String(s),bytes:n=>String(n)+' B',confirm:s=>{confirmations.push(s);return true;}});
vm.runInContext(fs.readFileSync(new URL('../web/assets/migration.js',import.meta.url),'utf8'),context);
await context.pageMigration(el,{dead:false});
assert.match(el.innerHTML,/Live migration disabled/);
assert.equal(calls.length,1);
await nodes.migPreview.onclick();
assert.match(el.innerHTML,/Admin conflict review/);
assert.equal(nodes.migVerify.disabled,true);
buttons.find(b=>b.dataset.choice==='keep-both').onclick();
await new Promise(r=>setImmediate(r));
assert.equal(confirmations.length,1);
assert.equal(calls.at(-1).body.suffix,' (import-bbbbbbbbbbbb)');
assert.equal(calls.at(-1).body.confirm,'a'.repeat(64));
assert.equal(nodes.migVerify.disabled,false);
nodes.migVerify.onclick(); await new Promise(r=>setImmediate(r));
assert.match(el.innerHTML,/Fixture verified/);assert.match(el.innerHTML,/No production files changed/);
await nodes.migReset.onclick();assert.doesNotMatch(el.innerHTML,/Admin conflict review/);
assert.ok(calls.every(c=>!JSON.stringify(c.body||{}).includes('https://')));
console.log('PASS: migration page event flow: status, preview, confirm keep-both, verify, reset; no live parameters.');
