// Markdown as a finished page: for reading, for the side beside the source, and for printing.
// A note can come from anywhere, so nothing in it runs: its HTML goes through DOMPurify, its links
// open elsewhere without telling where from, and pictures on other websites aren't loaded.
import MarkdownIt from 'markdown-it';
import footnote from 'markdown-it-footnote';
import DOMPurify from 'dompurify';
import { highlightCode } from '@lezer/highlight';
import { LanguageDescription } from '@codemirror/language';
import { languages } from '@codemirror/language-data';
import { names, RAW_FILE, isRaw, rawSrc } from './syntax.js';

const md = new MarkdownIt({ html: true, linkify: true, breaks: true });
md.linkify.set({ fuzzyLink: false, fuzzyEmail: false });
md.use(footnote);
md.validateLink = (url) => !/^\s*(javascript|vbscript|data|file):/i.test(url);

const inline = (name, before, re, first, make) => md.inline.ruler.before(before, name, (state, silent) => {
  if (state.src.charCodeAt(state.pos) !== first) return false;
  const m = re.exec(state.src.slice(state.pos, state.pos + 2100));
  if (!m || make(null, m, state) === false) return false;
  if (!silent) make(state, m, state);
  state.pos += m[0].length;
  return true;
});
const leaf = (state, tag, attrs, text) => { const t = state.push('note_leaf', tag, 0); t.attrs = Object.entries(attrs); t.content = text; };
for (const n of ['th_open', 'td_open']) md.renderer.rules[n] = (tokens, i, o, _, self) => { // styles are taken out below: how a column is aligned stays as an attribute
  const t = tokens[i], m = /text-align:(\w+)/.exec(t.attrGet('style') || '');
  if (m) { t.attrs = t.attrs.filter((a) => a[0] !== 'style'); t.attrSet('align', m[1]); }
  return self.renderToken(tokens, i, o);
};
md.renderer.rules.note_leaf = (tokens, i, o, env, self) => `<${tokens[i].tag}${self.renderAttrs(tokens[i])}>${md.utils.escapeHtml(tokens[i].content)}</${tokens[i].tag}>`;
inline('wiki', 'link', /^\[\[([^[\]\n|]{1,300})(?:\|([^[\]\n]{0,300}))?\]\]/, 91, (s, m) => { if (s) leaf(s, 'a', { class: 'wiki', 'data-wiki': m[1].trim() }, m[2] || m[1]); });
inline('embed', 'image', /^!\[\[([^[\]\n|]{1,300})(?:\|([^[\]\n]{0,300}))?\]\]/, 33, (s, m) => { if (s) { if (/\.(png|jpe?g|gif|webp|avif|bmp|svg)$/i.test(m[1])) leaf(s, 'img', { 'data-pic': m[1].trim(), alt: m[2] || m[1] }, ''); else leaf(s, 'a', { class: 'wiki', 'data-wiki': m[1].trim() }, m[2] || m[1]); } });
inline('rawlink', 'link', RAW_FILE, 91, (s, m) => { if (!isRaw(m)) return false; if (s) leaf(s, 'a', { href: rawSrc(m) }, m[1] || m[3]); });
inline('rawpic', 'image', RAW_FILE, 33, (s, m) => { if (!isRaw(m)) return false; if (s) leaf(s, 'img', { src: rawSrc(m), alt: m[1] }, ''); });
inline('math', 'escape', /^\$((?:\\.|[^$\\\n])*[^\s$\\]|(?:\\.|[^$\\\n])*\\[^\n])\$(?!\d)/, 36, (s, m) => { if (/^\s/.test(m[1])) return false; if (s) leaf(s, 'span', { class: 'math' }, m[1]); });
inline('hashtag', 'emphasis', /^#((?=[\p{L}\p{M}\p{N}_/-]*\p{L})[\p{L}\p{M}\p{N}_/-]{1,60})/u, 35, (s, m, at) => {
  if ((at.pos && !/[\s(,;]/.test(at.src[at.pos - 1])) || (/^[0-9a-f]{3,8}$/i.test(m[1]) && /\d/.test(m[1]))) return false;
  if (s) leaf(s, 'a', { class: 'tag', 'data-tag': m[1] }, m[0]);
});
// ==highlight==, the way ~~struck~~ is read
md.inline.ruler.before('emphasis', 'mark', (state, silent) => {
  const start = state.pos;
  if (silent || state.src.charCodeAt(start) !== 61) return false;
  const scanned = state.scanDelims(start, true);
  if (scanned.length !== 2) return false;
  state.push('text', '', 0).content = '==';
  state.delimiters.push({ marker: 61, length: 0, token: state.tokens.length - 1, end: -1, open: scanned.can_open, close: scanned.can_close });
  state.pos += 2;
  return true;
});
md.inline.ruler2.before('emphasis', 'mark', (state) => {
  for (const list of [state.delimiters, ...state.tokens_meta.filter((m) => m && m.delimiters).map((m) => m.delimiters)]) {
    for (const d of list) {
      if (d.marker !== 61 || d.end === -1) continue;
      Object.assign(state.tokens[d.token], { type: 'mark_open', tag: 'mark', nesting: 1, content: '' });
      Object.assign(state.tokens[list[d.end].token], { type: 'mark_close', tag: 'mark', nesting: -1, content: '' });
    }
  }
});
md.block.ruler.before('fence', 'math_block', (state, from, to, silent) => {
  const line = (n) => state.src.slice(state.bMarks[n] + state.tShift[n], state.eMarks[n]);
  const first = line(from).trimEnd();
  if (!first.startsWith('$$')) return false;
  if (silent) return true;
  let n = from + 1, tex;
  if (first.length > 4 && first.endsWith('$$')) tex = first.slice(2, -2); else {
    const rows = [first.slice(2)];
    for (; n < to; n++) { const l = line(n).trimEnd(); if (!l) break; if (l.endsWith('$$')) { rows.push(l.slice(0, -2)); n++; break; } rows.push(l); }
    tex = rows.join('\n');
  }
  const t = state.push('note_leaf', 'div', 0);
  t.attrs = [['class', 'math block']]; t.content = tex.trim(); t.map = [from, n]; t.block = true;
  state.line = n;
  return true;
}, { alt: ['paragraph', 'blockquote', 'list'] });
// ::: info … :::, as Nextcloud writes its boxes
md.block.ruler.before('fence', 'box', (state, from, to, silent) => {
  const line = (n) => state.src.slice(state.bMarks[n] + state.tShift[n], state.eMarks[n]).trim();
  const m = /^:::+\s*(\w+)\s*(.*)$/.exec(line(from));
  if (!m) return false;
  if (silent) return true;
  let n = from + 1, deep = 1;
  for (; n < to; n++) { const l = line(n); if (/^:::+\s*\w/.test(l)) deep++; else if (/^:::+$/.test(l) && --deep === 0) break; }
  const open = state.push('box_open', 'div', 1);
  open.attrs = [['class', 'callout'], ['data-kind', m[1].toLowerCase()], ['data-title', m[2]]]; open.map = [from, n]; open.block = true;
  const was = state.parentType, max = state.lineMax;
  state.parentType = 'blockquote'; state.lineMax = n;
  state.md.block.tokenize(state, from + 1, n);
  state.parentType = was; state.lineMax = max;
  state.push('box_close', 'div', -1).block = true;
  state.line = Math.min(to, n + 1);
  return true;
}, { alt: ['paragraph', 'blockquote', 'list'] });
// The line each part came from: to tick a to-do, and to keep both sides of the split view together.
md.core.ruler.push('lines', (state) => { for (const t of state.tokens) if (t.map && t.nesting >= 0 && t.type !== 'inline') t.attrSet('data-line', String(t.map[0])); });
const fence = md.renderer.rules.fence;
md.renderer.rules.fence = (tokens, i, ...rest) => {
  const t = tokens[i], lang = t.info.trim().split(/\s+/)[0] || '';
  if (/^mermaid$/i.test(lang)) return `<div class="diagram" data-line="${t.map ? t.map[0] : 0}">${md.utils.escapeHtml(t.content)}</div>`;
  return `<pre data-line="${t.map ? t.map[0] : 0}" data-lang="${md.utils.escapeHtml(lang)}"><code>${md.utils.escapeHtml(t.content)}</code></pre>`;
};
md.renderer.rules.code_block = (tokens, i) => fence && `<pre data-line="${tokens[i].map ? tokens[i].map[0] : 0}"><code>${md.utils.escapeHtml(tokens[i].content)}</code></pre>`;

const clean = (html) => DOMPurify.sanitize(html, {
  RETURN_DOM_FRAGMENT: true, USE_PROFILES: { html: true }, ADD_ATTR: ['data-pic'],
  FORBID_TAGS: ['style', 'form', 'input', 'button', 'textarea', 'select', 'option', 'dialog', 'audio', 'video', 'picture', 'source', 'map', 'area', 'template', 'slot', 'marquee'],
  FORBID_ATTR: ['style', 'id', 'name', 'srcset', 'background', 'popover', 'popovertarget', 'tabindex', 'accesskey', 'autofocus', 'action', 'usemap'],
});

export const KINDS = { note: 'Note', info: 'Info', tip: 'Tip', hint: 'Tip', important: 'Important', success: 'Done', check: 'Done', done: 'Done', question: 'Question', help: 'Question', faq: 'Question', warn: 'Careful', warning: 'Careful', caution: 'Careful', attention: 'Careful', danger: 'Danger', error: 'Problem', bug: 'Problem', failure: 'Problem', example: 'Example', quote: 'Quote', cite: 'Quote', abstract: 'Summary', summary: 'Summary', todo: 'To do' };
export const kindOf = (k) => ({ hint: 'tip', check: 'success', done: 'success', help: 'question', faq: 'question', warn: 'warning', caution: 'warning', attention: 'warning', error: 'danger', bug: 'danger', failure: 'danger', cite: 'quote', summary: 'abstract', todo: 'info', important: 'tip', example: 'abstract' }[k] || (KINDS[k] ? k : 'info'));

const make = (tag, cls, text) => { const e = document.createElement(tag); if (cls) e.className = cls; if (text !== undefined) e.textContent = text; return e; };
const MEDIA = { video: /\.(mp4|m4v|webm|mov|ogv)$/i, audio: /\.(mp3|m4a|aac|ogg|oga|opus|wav|flac)$/i };
const pathOf = (src) => { let s = src.replace(/[?#].*$/, ''); try { s = decodeURIComponent(s); } catch { /* a plain % */ } return s; };

/** What a picture or an attached file of a note becomes. host.url(src) is where it's found, or null. */
export function mediaFor(src, alt, host) {
  const size = /^(.*)\|(\d{1,4})(?:x\d+)?$/.exec(alt || ''), label = size ? size[1] : alt || '', name = pathOf(src).split('/').pop();
  const url = host.url(src);
  if (!url) { // on another website: loading it would tell them that the note is read
    const a = make('a', 'away', `🖼 ${label || name || 'Picture'}`);
    if (/^https?:/i.test(src)) { a.href = src; a.title = 'A picture on another website, which is not loaded. Click to open it there'; }
    return a;
  }
  const kind = MEDIA.video.test(name) ? 'video' : MEDIA.audio.test(name) ? 'audio' : 'img';
  const e = make(kind);
  if (kind === 'img') { e.alt = label; e.loading = 'lazy'; e.title = label && label !== name ? label : ''; } else { e.controls = true; e.preload = 'metadata'; }
  e.src = url;
  if (size) e.style.width = `${size[2]}px`;
  return e;
}

/** Markdown as elements. Formulas, diagrams and code get their looks from finish(), a moment later. */
export function render(text, host) {
  const lines = text.split('\n');
  if (lines[0] === '---') { const e = lines.findIndex((l, n) => n > 0 && /^(---|\.\.\.)\s*$/.test(l)); if (e > 0) lines.fill('', 0, e + 1); }
  const box = document.createElement('div');
  box.append(clean(md.render(lines.join('\n'))));
  dress(box, host);
  return box;
}
export function renderInline(text, host) {
  const box = document.createElement('span');
  box.append(clean(md.renderInline(text)));
  dress(box, host);
  return box;
}
function dress(box, host) {
  for (const img of [...box.querySelectorAll('img')]) {
    const src = img.dataset.pic || img.getAttribute('src') || '';
    img.replaceWith(mediaFor(src, img.alt, host));
  }
  for (const a of box.querySelectorAll('a')) {
    const href = a.getAttribute('href') || '';
    if (a.dataset.wiki) { a.href = '#'; a.classList.toggle('missing', !host.knows(a.dataset.wiki)); continue; }
    if (a.dataset.tag) { a.href = '#'; continue; }
    if (a.classList.contains('away') || !href) { a.target = '_blank'; a.rel = 'noopener noreferrer'; continue; }
    if (/^#fn/.test(href)) { a.dataset.foot = href.slice(1); continue; }
    if (/^#/.test(href)) { a.dataset.head = href.slice(1); continue; }
    if (/^[a-z][a-z0-9+.-]*:/i.test(href)) { a.target = '_blank'; a.rel = 'noopener noreferrer'; continue; }
    a.dataset.file = href; // another note, or a file beside this one
    const url = host.url(href);
    if (url && !/\.(md|markdown|txt)$/i.test(pathOf(href)) || /\.attachments\./.test(href)) { a.href = url || '#'; a.setAttribute('download', pathOf(href).split('/').pop()); a.classList.add('file'); }
  }
  for (const li of box.querySelectorAll('li')) {
    const first = li.firstElementChild && li.firstElementChild.tagName === 'P' ? li.firstElementChild : li;
    const t = first.firstChild, m = t && t.nodeType === 3 && /^\s*\[([ xX])\]\s/.exec(t.data);
    if (!m) continue;
    t.data = t.data.slice(m[0].length);
    const b = make('span', 'box'), on = m[1] !== ' ';
    b.setAttribute('role', 'checkbox'); b.setAttribute('aria-checked', String(on)); b.tabIndex = 0;
    first.prepend(b);
    li.classList.add('todo'); li.classList.toggle('done', on);
  }
  for (const q of box.querySelectorAll('blockquote')) { // > [!note] Title
    const p = q.firstElementChild, t = p && p.tagName === 'P' && p.firstChild, m = t && t.nodeType === 3 && /^\[!([\w-]+)\]([+-]?)[ \t]*([^\n]*)/.exec(t.data);
    if (!m) continue;
    t.data = t.data.slice(m[0].length).replace(/^\n/, '');
    if (p.firstChild === t && !t.data && t.nextSibling && t.nextSibling.nodeName === 'BR') t.nextSibling.remove();
    if (!p.textContent.trim() && !p.querySelector('img')) p.remove();
    const d = make('div', 'callout');
    if (q.dataset.line) d.dataset.line = q.dataset.line;
    d.dataset.kind = m[1].toLowerCase(); d.dataset.title = m[3]; d.dataset.fold = m[2];
    d.append(...q.childNodes);
    q.replaceWith(d);
  }
  for (const d of box.querySelectorAll('.callout')) {
    const k = d.dataset.kind || 'info', head = make(d.dataset.fold ? 'summary' : 'div', 'co-head', d.dataset.title || KINDS[k] || 'Note');
    d.dataset.look = kindOf(k);
    if (d.dataset.fold) { const x = make('details'); x.open = d.dataset.fold === '+'; x.append(head, ...d.childNodes); d.append(x); } else d.prepend(head);
  }
  for (const t of box.querySelectorAll('table')) { const w = make('div', 'scroll'); t.replaceWith(w); w.append(t); }
  for (const e of box.querySelectorAll('p,h1,h2,h3,h4,h5,h6,li,td,th,blockquote,summary,.co-head')) e.dir = 'auto';
  for (const f of box.querySelectorAll('.footnotes li')) f.dataset.note = '1';
}

// ---------- the parts that are loaded only when needed ----------
let katex = null, mermaid = null, count = 0;
const later = (get) => get.catch((e) => { console.warn('Notes: a part of the editor did not load', e); throw e; });
export async function formula(el, tex, block) {
  el.textContent = tex;
  try {
    katex = katex || later((async () => {
      if (!document.querySelector('link[data-katex]')) {
        const l = document.createElement('link');
        l.rel = 'stylesheet'; l.href = new URL('./katex.css', import.meta.url).href; l.dataset.katex = '1';
        document.head.append(l);
      }
      return (await import('katex')).default;
    })());
    (await katex).render(tex, el, { displayMode: block, throwOnError: false, trust: false, maxExpand: 300, maxSize: 20, strict: false });
  } catch { katex = null; }
}
const drawings = new Map();
/** A Mermaid diagram as a picture: a picture can't run or load anything. */
export async function diagram(el, source, dark) {
  const key = (dark ? 'd' : 'l') + source;
  try {
    let svg = drawings.get(key);
    if (!svg) {
      mermaid = mermaid || later(import('mermaid').then((m) => m.default));
      const m = await mermaid;
      m.initialize({ startOnLoad: false, securityLevel: 'strict', theme: dark ? 'dark' : 'default', htmlLabels: false, flowchart: { htmlLabels: false }, class: { htmlLabels: false }, suppressErrorRendering: true, maxTextSize: 50000, fontFamily: 'Segoe UI, system-ui, sans-serif' });
      ({ svg } = await m.render(`diagram${++count}`, source));
      if (drawings.size > 60) drawings.clear();
      drawings.set(key, svg);
    }
    const doc = new DOMParser().parseFromString(svg, 'text/html').querySelector('svg');
    const box = (doc.getAttribute('viewBox') || '').split(/[\s,]+/).map(Number);
    const img = make('img');
    img.alt = 'Diagram';
    if (box.length === 4 && box[2] > 0) { doc.setAttribute('width', box[2]); doc.setAttribute('height', box[3]); img.width = Math.round(box[2]); img.height = Math.round(box[3]); }
    img.src = 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(new XMLSerializer().serializeToString(doc));
    el.replaceChildren(img);
    el.classList.remove('bad');
  } catch (e) {
    for (const x of document.querySelectorAll(`#ddiagram${count}, #diagram${count}`)) x.remove();
    el.classList.add('bad');
    el.replaceChildren(make('div', 'why', `This diagram can't be drawn: ${String((e && e.message) || e).split('\n').slice(0, 3).join(' ')}`), make('pre', '', source));
  }
}
export async function colourCode(code, lang) {
  const d = lang && LanguageDescription.matchLanguageName(languages, lang, true), text = code.textContent;
  if (!d || text.length > 200000) return;
  try {
    const tree = (await d.load()).language.parser.parse(text), out = document.createDocumentFragment();
    highlightCode(text, tree, names, (s, cls) => { if (cls) out.append(make('span', cls, s)); else out.append(s); }, () => out.append('\n'));
    code.replaceChildren(out);
  } catch { /* plain, then */ }
}
export async function finish(box, dark) {
  const work = [];
  for (const e of box.querySelectorAll('.math')) work.push(formula(e, e.textContent, e.classList.contains('block')));
  for (const e of box.querySelectorAll('pre[data-lang]')) work.push(colourCode(e.querySelector('code'), e.dataset.lang));
  await Promise.all(work);
  for (const e of box.querySelectorAll('.diagram')) await diagram(e, e.textContent, dark); // one after the other: Mermaid shares its work space
}
