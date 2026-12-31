'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const js = fs.readFileSync(require.resolve('../public/app.js'),'utf8');
const helpers = js.slice(js.indexOf('function mem('),js.indexOf('const rate = '));
const functions = js.slice(js.indexOf('function memoryUsage('),js.indexOf('const netsOf = '));
const context = vm.createContext({pct:n=>Math.round(n)+'%',lvl:()=>''});
vm.runInContext(helpers+functions+';this.memCard=memCard;this.memoryUsage=memoryUsage;',context);
const G=1024**3;
test('owner screenshot: cache-inclusive reported used no longer contradicts available and 46%',()=>{
  const result=context.memCard({memory:{total:31.3*G,used:31*G,available:16.9*G,percentTotal:46}});
  assert.match(result,/46%/);assert.match(result,/14\.4 GB of 31\.3 GB/);
  assert.match(result,/16\.9 GB/);assert.doesNotMatch(result,/31\.0 GB of/);
});
test('new available value updates used and percentage together even if reported percentage is stale',()=>{
  const result=context.memoryUsage({total:32*G,used:31*G,available:8*G,percentTotal:46});
  assert.equal(result.percent,75);assert.equal(result.used,24*G);
});
test('zero available is valid, not missing',()=>{
  const result=context.memoryUsage({total:32*G,available:0,percentTotal:0});
  assert.equal(result.percent,100);assert.equal(result.used,32*G);
});
test('old API with missing available estimates from percentage, never cache-inclusive used',()=>{
  const result=context.memoryUsage({total:32*G,used:31*G,percentTotal:25});
  assert.equal(result.used,8*G);assert.equal(result.available,24*G);assert.equal(result.estimated,true);
});
test('invalid or missing numbers are visibly unknown, no impossible arithmetic',()=>{
  assert.equal(context.memoryUsage({total:32*G,available:33*G,percentTotal:101}).percent,null);
  assert.equal(context.memoryUsage({}).used,null);
  assert.match(context.memCard({memory:{total:32*G,used:31*G}}),/– of 32\.0 GB/);
});
