// The scanner's engine, away from the page so that nothing on it waits. Started by documents_scan.js, which
// sends {id, do, …} and gets {id, ok} or {id, error}. Everything happens on this device.
import * as ort from 'onnxruntime-web/wasm';
import files from 'scanner-files'; // {name: {bytes, sum}}, written by build.mjs
import manifest from './manifest.json';
import { clean, flatten, see } from './engine';
import type { Models } from './flattener/models';
import type { Manifest, PageOutline } from './flattener/types';

// The models are 36 MB: they're kept in the browser's own database. An app's web view keeps no file this big
// in its ordinary cache, and the Cache API is missing where the page came over plain http.
const db = new Promise<IDBDatabase | null>((done) => {
  try {
    const r = indexedDB.open('raidpilot-scanner', 1);
    r.onupgradeneeded = () => r.result.createObjectStore('files');
    r.onsuccess = () => done(r.result);
    r.onerror = r.onblocked = () => done(null);
  } catch { done(null); }
});
async function kept<T>(mode: IDBTransactionMode, f: (s: IDBObjectStore) => IDBRequest<T>): Promise<T | undefined> {
  const d = await db;
  if (!d) return undefined;
  return new Promise((done) => {
    try { const r = f(d.transaction('files', mode).objectStore('files')); r.onsuccess = () => done(r.result); r.onerror = () => done(undefined); } catch { done(undefined); }
  });
}

const want = Object.entries(files as Record<string, { bytes: number; sum: string }>);
const all = want.reduce((n, [, f]) => n + f.bytes, 0);
let got = 0;
async function file(name: string): Promise<ArrayBuffer> {
  const { bytes, sum } = (files as Record<string, { bytes: number; sum: string }>)[name], key = `${name} ${sum}`;
  const had = await kept('readonly', (s) => s.get(key) as IDBRequest<ArrayBuffer>);
  if (had && had.byteLength === bytes) { got += bytes; return had; }
  const res = await fetch(new URL(`${name}?v=${sum}`, self.location.href));
  if (!res.ok || !res.body) throw new Error(`the scanner's engine isn't there (${res.status})`);
  const out = new Uint8Array(bytes), r = res.body.getReader();
  let at = 0, said = 0;
  for (let c = await r.read(); !c.done; c = await r.read()) {
    if (at + c.value.length > bytes) throw new Error('the scanner\'s engine came wrong');
    out.set(c.value, at); at += c.value.length; got += c.value.length;
    if (got - said > 5e5) { said = got; self.postMessage({ part: got / all }); }
  }
  if (at !== bytes) throw new Error('the scanner\'s engine came only in part');
  await kept('readwrite', (s) => s.put(out.buffer, key));
  return out.buffer;
}

async function load(): Promise<Models> {
  const keys = await kept('readonly', (s) => s.getAllKeys());
  for (const k of keys || []) if (!want.some(([n, f]) => `${n} ${f.sum}` === k)) await kept('readwrite', (s) => s.delete(k)); // of an older version
  ort.env.wasm.numThreads = 1; // more need headers that RaidPilot's page can't have
  ort.env.wasm.wasmBinary = await file('ort.wasm');
  const of = {} as Record<string, ort.InferenceSession>;
  for (const role of ['gate', 'orient', 'dewarp']) of[role] = await ort.InferenceSession.create(await file(`${role}.onnx`), { executionProviders: ['wasm'], graphOptimizationLevel: 'all' });
  const m = manifest as unknown as Manifest;
  return {
    manifest: m,
    async run(role, inputs) {
      const feed: Record<string, ort.Tensor> = {};
      for (const [k, v] of Object.entries(inputs)) feed[k] = new ort.Tensor('float32', v, m.models[role].inputs[k]);
      const o = await of[role].run(feed), res: Record<string, Float32Array> = {};
      for (const [k, v] of Object.entries(o)) { res[k] = new Float32Array(v.data as Float32Array); v.dispose(); }
      return res;
    },
  };
}

let models: Promise<Models> | undefined, line: PageOutline | null = null, turn: Promise<unknown> = Promise.resolve();
self.onmessage = ({ data }) => {
  turn = turn.then(async () => {
    try {
      const m = await (models ??= load()), give: Transferable[] = [];
      let ok: unknown = true;
      if (data.do === 'see') { const s = await see(m, data.image, line); line = s.outline; ok = s; }
      if (data.do === 'forget') line = null;
      if (data.do === 'flatten') { const f = await flatten(m, data.image, data.straight); give.push(f.image.data.buffer); ok = f; }
      if (data.do === 'clean') { const c = clean(data.image); give.push(c.data.buffer); ok = c; }
      self.postMessage({ id: data.id, ok }, { transfer: give });
    } catch (e) { self.postMessage({ id: data.id, error: e instanceof Error ? e.message : String(e) }); }
  });
};
