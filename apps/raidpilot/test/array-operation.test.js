'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const { arrayOperation } = require('../src/array-operation');
const { startUnraid } = require('./unraid-api');
const { startRaidPilot } = require('./helper');
const idle = { running: false, paused: false, status: 'COMPLETED', progress: 0 };
const raw = { mdResync: 1, mdResyncAction: 'recon D12', mdResyncPos: '100000000', mdResyncSize: 8000000000 };
const read = (vars, p = idle, prev, now = 10000, disks) => arrayOperation(vars,p,prev,now,disks);
test('native rebuild wins over idle parity status and delivers measured progress, speed and ETA', () => {
  const first = read(raw);
  assert.equal(first.view.kind, 'rebuild');
  assert.deepEqual(first.view.disks, ['disk12']);
  assert.equal(first.view.progress, 1.25);
  assert.equal(first.view.speed, null);
  const next = read({...raw, mdResyncPos:'100500000'}, idle, first.sample, 20000);
  assert.equal(next.view.speed, 51200000);
  assert.equal(next.view.eta, 157990);
});
test('correctly separates parity sync, dual data rebuild, mixed reconstruction, parity check and clearing', () => {
  for (const [action, kind] of [['recon P Q','parity-sync'],['recon D9 D12','rebuild'],['recon D12 Q','rebuild-sync'],['check P Q','parity-check'],['clear D5','clear']]) {
    assert.equal(read({...raw, mdResyncAction:action}).view.kind,kind);
  }
});
test('finished or stale reconstruction does not falsely appear active', () => {
  assert.equal(read({...raw, mdResync:0,mdResyncPos:'0'}),null);
  assert.equal(read({...raw, mdResync:0,mdResyncPos:String(raw.mdResyncSize)}),null);
  assert.equal(read({mdResyncAction:'recon D12'}),null);
});
test('paused rebuild has progress but no speed or ETA', () => {
  const paused = read({...raw,mdResync:0});
  assert.equal(paused.view.paused,true);
  assert.equal(paused.view.speed,null);
  assert.equal(paused.view.eta,null);
});
test('big disk size fallback is explicitly estimated and no false progress when unavailable', () => {
  const vars = {...raw, mdResyncSize:null};
  assert.equal(read(vars,idle,null,10000,[{name:'disk12',size:'8000000000'}]).view.estimated,true);
  assert.equal(read(vars).view.progress,null);
});
test('older API falls back to active parity only and never interprets stale action as rebuild', () => {
  const result = read({mdResyncAction:'recon D12'}, {running:true, progress:7, correcting:false});
  assert.equal(result.view.kind,'parity-check');
  assert.equal(result.view.progress,7);
});
test('unknown native action is still active without making a guess', () => {
  assert.equal(read({...raw,mdResyncAction:'unrecognized'}).view.kind,'array-operation');
});
test('HTTP activity endpoint uses only read queries and returns explicit synthetic Disk 12 rebuild', async t => {
  const u = await startUnraid({keys:{fixture:{read:true}}});
  const rp = await startRaidPilot({env:{UNRAID_URL:u.url,UNRAID_API_KEY:'fixture'}});
  t.after(async()=>{await rp.stop();u.close();});
  u.answers.Activity = () => ({array:{parityCheckStatus:idle,disks:[{name:'disk12',device:'sdf',size:'8000000000',numReads:'0',numWrites:'500'}]}});
  u.answers.ActivitySync = () => ({vars:raw});
  const sid = rp.saved().servers[0].id;
  const res = await rp.call('GET','/api/s/'+sid+'/activity');
  assert.equal(res.status,200);
  assert.deepEqual(res.json.arrayOperation.disks,['disk12']);
  assert.equal(res.json.arrayOperation.kind,'rebuild');
  assert.ok(u.calls.every(c=>c.kind==='query'));
  assert.deepEqual(new Set(u.calls.map(c=>c.op)),new Set(['Activity','ActivityVars','ActivitySync']));
});
test('actual web dashboard activity renderer prioritizes rebuild, not Quiet or duplicate parity', () => {
  const js = fs.readFileSync(require.resolve('../public/app.js'),'utf8');
  const fragment = js.slice(js.indexOf('function activityRows('), js.indexOf('// transferText is'));
  const view = read(raw).view;
  const result = vm.runInNewContext(fragment+';activityRows({api:{parity:{running:true},arrayOperation:op,disks:[{name:"disk12",device:"sdf"}]},hub:{available:true,groups:[],disks:[{dev:"sdf",read:0,write:51904512}]}})',{
    op:view,AI:{parity:'parity'},I:{},S:{data:{}},MB:1e6,rate:n=>(n/1048576).toFixed(1)+' MB/s',dur:n=>String(n)
  });
  assert.equal(result.length,1);
  assert.equal(result[0].title,'Rebuilding Disk 12');
  assert.match(result[0].sub,/1\.3% done.*49\.5 MB\/s.*In progress/);
});

test('host-native data rebuild wins for the local server even when API reports idle', () => {
  const js = fs.readFileSync(require.resolve('../public/app.js'),'utf8');
  const fragment = js.slice(js.indexOf('function activityRows('), js.indexOf('// transferText is'));
  const native= read(raw).view;
  const result=vm.runInNewContext(fragment+';activityRows({api:{parity:{running:false},disks:[]},hub:{available:true,arrayDriverKnown:true,arrayOperation:native,groups:[],disks:[]}})',{
    native,AI:{parity:'parity'},I:{},S:{data:{},sid:'one',servers:[{id:'one',local:true}]},MB:1e6,rate:n=>String(n),dur:n=>String(n)
  });
  assert.equal(result[0].title,'Rebuilding Disk 12');
});

test('local array must never masquerade as remote array', () => {
  const js = fs.readFileSync(require.resolve('../public/app.js'),'utf8');
  const fragment = js.slice(js.indexOf('function activityRows('), js.indexOf('// transferText is'));
  const native= read(raw).view;
  const result=vm.runInNewContext(fragment+';activityRows({api:{parity:{running:false}},hub:{available:true,arrayDriverKnown:true,arrayOperation:native,groups:[],disks:[]}})',{
    native,AI:{parity:'parity'},I:{},S:{data:{},sid:'remote',servers:[{id:'remote',local:false}]},MB:1e6,rate:n=>String(n),dur:n=>String(n)
  });
  assert.equal(result[0].title,'Local host: Rebuilding Disk 12');
});

test('stale API operation loses to verified idle local driver', () => {
  const js = fs.readFileSync(require.resolve('../public/app.js'),'utf8');
  const fragment = js.slice(js.indexOf('function activityRows('), js.indexOf('// transferText is'));
  const native=read(raw).view;
  const result=vm.runInNewContext(fragment+';activityRows({api:{parity:{running:true},arrayOperation:native},hub:{available:true,arrayDriverKnown:true,groups:[],disks:[]}})',{
    native,AI:{parity:'parity'},I:{},S:{data:{},sid:'one',servers:[{id:'one',local:true}]},MB:1e6,rate:n=>String(n),dur:n=>String(n)
  });
  assert.equal(result.length,0);
});

test('only a matching invalid target and read/write pattern earns a clearly inferred rebuild', () => {
  const js = fs.readFileSync(require.resolve('../public/app.js'),'utf8');
  const fragment = js.slice(js.indexOf('function activityRows('), js.indexOf('// transferText is'));
  const disks=[{name:'disk12',device:'sdb',status:'INVALID'},{name:'disk1',device:'sdc',status:'OK'},{name:'disk2',device:'sdd',status:'OK'},{name:'disk3',device:'sde',status:'OK'},{name:'parity',device:'sdf',status:'OK'},{name:'parity2',device:'sdg',status:'OK'}];
  const rates=disks.map(d=>({dev:d.device,write:d.name==='disk12'?93e6:0,read:d.name==='disk12'?0:93e6}));
  const ctx={AI:{parity:'parity'},I:{},S:{data:{},sid:'one',servers:[{id:'one',local:true}]},MB:1e6,rate:n=>(n/1e6)+' MB/s',dur:n=>String(n),disks,rates};
  const result=vm.runInNewContext(fragment+';activityRows({api:{disks,parity:{running:false}},hub:{available:true,groups:[],disks:rates}})',ctx);
  assert.equal(result[0].title,'Likely rebuilding Disk 12');
  assert.match(result[0].sub,/Inferred.*Native progress unavailable/);
  const absent=vm.runInNewContext(fragment+';activityRows({api:{disks,parity:{running:false}},hub:{available:true,groups:[],disks:rates.map(d=>({...d,write:0}))}})',ctx);
  assert.equal(absent.length,0);
});
