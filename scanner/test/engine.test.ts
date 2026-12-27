// The real engine on a page made here: lines of "text" on paper that is bent like a book's page. Afterwards
// the lines have to be straight. Needs the models: SCANNER_MODELS=<folder> npm test
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import test from 'node:test';
import * as ort from 'onnxruntime-web/wasm';
import { clean, flatten, see } from '../engine';
import type { Models } from '../flattener/models';
import type { Pixels } from '../flattener/types';

const dir = process.env.SCANNER_MODELS;
const manifest = JSON.parse(fs.readFileSync(new URL('../manifest.json', import.meta.url), 'utf8'));

async function load(): Promise<Models> {
  ort.env.wasm.numThreads = 1;
  const of: Record<string, ort.InferenceSession> = {};
  for (const r of ['gate', 'orient', 'dewarp']) of[r] = await ort.InferenceSession.create(fs.readFileSync(path.join(dir!, `${r}.onnx`)));
  return { manifest, async run(role, inputs) {
    const feed = Object.fromEntries(Object.entries(inputs).map(([k, v]) => [k, new ort.Tensor('float32', v, manifest.models[role].inputs[k])]));
    return Object.fromEntries(Object.entries(await of[role].run(feed)).map(([k, v]) => [k, new Float32Array(v.data as Float32Array)]));
  } };
}

const W = 900, H = 1200, bend = (u: number) => 55 * Math.sin(Math.PI * u); // how far a line sinks, along its length
const rnd = (n: number) => { const r = Math.sin(n) * 43758.5453; return r - Math.floor(r); };
/** Paper from 150 to 750 and 200 to 1000 on a wooden desk, with 36 lines of made-up words. */
function photo(paper = true): Pixels {
  const data = new Uint8ClampedArray(W * H * 4);
  for (let y = 0; y < H; y++) for (let x = 0; x < W; x++) {
    const u = (x - 150) / 600, v = (y - 200 - bend(u)) / 760, i = (y * W + x) * 4, on = paper && u >= 0 && u < 1 && v >= 0 && v < 1;
    const line = v * 40 - 2, n = Math.floor(line), written = on && n >= 0 && n < 36 && line - n < 0.42 && u > 0.1 && u < (n % 5 === 4 ? 0.6 : 0.9);
    const ink = written && rnd(n * 37.7 + Math.floor(u * 22) * 91.3) > 0.25 && (Math.floor(u * 160) + Math.floor((line - n) * 7)) % 3 > 0;
    const c = ink ? [50, 50, 55] : on ? [228, 222, 210] : [120, 85, 60], grain = (rnd(x * 12.9898 + y * 78.233) - 0.5) * 14;
    for (let k = 0; k < 3; k++) data[i + k] = c[k] * (1 - 0.2 * x / W) + grain;
    data[i + 3] = 255;
  }
  return { width: W, height: H, data };
}
const dark = (p: Pixels, x: number, y: number) => p.data[(y * p.width + x) * 4] < 120;
/** How far one line of ink wanders up and down, as a part of the page's height. */
function wander(p: Pixels): number {
  const inkAt = (x0: number, x1: number) => { const rows: number[] = []; for (let y = 0; y < p.height; y++) { let n = 0; for (let x = x0; x < x1; x++) if (dark(p, x, y)) n++; rows.push(n / (x1 - x0)); } return rows; };
  const a = inkAt(Math.round(p.width * 0.12), Math.round(p.width * 0.2)), b = inkAt(Math.round(p.width * 0.46), Math.round(p.width * 0.54));
  let best = 0, by = 0;
  for (let d = -Math.round(p.height * 0.012); d <= p.height * 0.012; d++) { let s = 0; for (let y = 50; y < p.height - 50; y++) s += a[y] * (b[y + d] || 0); if (s > best) { best = s; by = d; } }
  return Math.abs(by) / p.height;
}

test('a bent page comes out flat, and white', { skip: !dir && 'SCANNER_MODELS is not set' }, async () => {
  const m = await load(), pic = photo();
  const s = await see(m, pic, null);
  assert.ok(s.outline, 'the page is seen');
  assert.ok(s.outline.points.every(([x, y]) => x >= 0 && x <= 1 && y >= 0 && y <= 1), 'as parts of the picture');
  const xs = s.outline.points.map((q) => q[0]), ys = s.outline.points.map((q) => q[1]);
  for (const [got, want] of [[Math.min(...xs), 150 / W], [Math.max(...xs), 750 / W], [Math.min(...ys), 200 / H], [Math.max(...ys), 1015 / H]]) assert.ok(Math.abs(got - want) < 0.03, `${got} for ${want}`);
  assert.equal((await see(m, photo(false), null)).outline, null, 'an empty desk has no page');

  const f = await flatten(m, photo());
  assert.ok(Math.abs(f.image.height / f.image.width - 760 / 600) < 0.12, `${f.image.width} x ${f.image.height}`);
  assert.ok(wander(f.image) < 0.004, `the lines still wander by ${wander(f.image)}`);
  assert.ok(Math.abs(f.corners[0][0] - 150 / W) < 0.02 && Math.abs(f.corners[2][0] - 750 / W) < 0.02, String(f.corners));
  const c = clean(f.image), mid = (Math.round(c.height * 0.03) * c.width + (c.width >> 1)) * 4;
  assert.ok(Math.min(c.data[mid], c.data[mid + 1], c.data[mid + 2]) > 240, 'the paper is white');
  await assert.rejects(flatten(m, photo(false)), /No clear page/);
});
