// Builds the Notes page's editor (src/) into ../public/notes/vendor. The Docker image does this by
// itself; for tests on a computer:  npm ci --ignore-scripts && node build.mjs
import { build } from 'esbuild';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const out = path.resolve(process.argv[2] || path.join(here, '../public/notes/vendor'));
fs.rmSync(out, { recursive: true, force: true });
const common = { bundle: true, minify: true, outdir: out, logLevel: 'warning', legalComments: 'none', target: ['chrome109', 'firefox115', 'safari16'] };
// Diagrams, formulas and the colours of code come as pieces of their own, loaded when a note has them.
const { metafile } = await build({ ...common, entryPoints: { editor: path.join(here, 'src/index.js') }, format: 'esm', splitting: true, chunkNames: '[name]-[hash]', metafile: true });
// Every browser that shows the page reads woff2, so the older kinds of font stay out.
const oldFonts = { name: 'old-fonts', setup(b) { b.onResolve({ filter: /\.(woff|ttf)$/ }, () => ({ path: 'data:,', external: true })); } };
await build({ ...common, entryPoints: { katex: path.join(here, 'node_modules/katex/dist/katex.css') }, loader: { '.woff2': 'file' }, assetNames: '[name]-[hash]', plugins: [oldFonts] });

// What is inside, with its licences, as those ask for.
const used = new Set();
for (const f of Object.keys(metafile.inputs)) { const m = /(?:^|\/)node_modules\/((?:@[^/]+\/)?[^/]+)\//.exec(f); if (m) used.add(m[1]); }
used.add('katex');
let text = "The Notes page's editor is made with these programs:\n";
for (const name of [...used].sort()) {
  const dir = path.join(here, 'node_modules', name), p = JSON.parse(fs.readFileSync(path.join(dir, 'package.json'), 'utf8'));
  const file = fs.readdirSync(dir).find((f) => /^(licen[cs]e|copying)/i.test(f));
  text += `\n${'='.repeat(70)}\n${name} ${p.version} (${typeof p.license === 'string' ? p.license : 'see below'})\n${'='.repeat(70)}\n${file ? fs.readFileSync(path.join(dir, file), 'utf8').trim() : (p.homepage || '')}\n`;
}
fs.writeFileSync(path.join(out, 'licences.txt'), text);
const files = fs.readdirSync(out);
console.log(`editor: ${files.length} files, ${Math.round(files.reduce((n, f) => n + fs.statSync(path.join(out, f)).size, 0) / 1024)} KB; the first ${Math.round(fs.statSync(path.join(out, 'editor.js')).size / 1024)} KB; ${used.size} programs`);
