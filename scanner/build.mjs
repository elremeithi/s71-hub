// Builds the scanner's engine:  npm ci --ignore-scripts && node build.mjs <folder of the models> <where to>
// The Docker image does this by itself (hub/documents_scanner.go hands the files out).
import { build } from 'esbuild';
import { createHash } from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url)), [models, out] = process.argv.slice(2).map((p) => path.resolve(p));
fs.mkdirSync(out, { recursive: true });
const files = {};
const add = (from, name, sum) => {
  const b = fs.readFileSync(from), is = createHash('sha256').update(b).digest('hex');
  if (sum && is !== sum) throw new Error(`${name} isn't the file it should be`);
  fs.writeFileSync(path.join(out, name), b);
  files[name] = { bytes: b.length, sum: is.slice(0, 16) };
};
for (const l of fs.readFileSync(path.join(here, 'models.txt'), 'utf8').trim().split('\n')) { const [sum, name] = l.split(/\s+/); add(path.join(models, name), name, sum); }
const ort = path.join(here, 'node_modules/onnxruntime-web');
add(path.join(ort, 'dist/ort-wasm-simd-threaded.wasm'), 'ort.wasm');
await build({
  entryPoints: { scanner: path.join(here, 'worker.ts') }, outdir: out, bundle: true, minify: true, format: 'esm', logLevel: 'warning', legalComments: 'none',
  target: ['chrome109', 'firefox115', 'safari16'], conditions: ['module', 'browser'],
  plugins: [{ name: 'files', setup(b) { b.onResolve({ filter: /^scanner-files$/ }, (a) => ({ path: a.path, namespace: 'files' })); b.onLoad({ filter: /.*/, namespace: 'files' }, () => ({ contents: JSON.stringify(files), loader: 'json' })); } }],
});
const rule = '='.repeat(70);
fs.writeFileSync(path.join(out, 'licences.txt'), `The scanner of Documents is made with these programs:\n\n${rule}\nFlattener and its models, by World (Apache-2.0)\nhttps://github.com/deveworld/flattener\n${rule}\n${fs.readFileSync(path.join(here, 'flattener/LICENSE'), 'utf8').trim()}\n\n${rule}\nONNX Runtime Web 1.23.2, by Microsoft (MIT)\nhttps://github.com/microsoft/onnxruntime\n${rule}\n${fs.readFileSync(path.join(here, 'ort-licence.txt'), 'utf8').trim()}\n`);
for (const f of fs.readdirSync(out)) console.log(f, fs.statSync(path.join(out, f)).size);
