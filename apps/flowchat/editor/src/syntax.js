// The Markdown the editor knows on top of the common kind (GitHub's): ==highlight==, [[links]] to
// other notes, #tags, $formulas$, footnotes, the block at the top with properties, and ::: boxes.
import { tags as t, Tag, tagHighlighter } from '@lezer/highlight';

const own = { highlight: Tag.define(), math: Tag.define(), wiki: Tag.define(), hashtag: Tag.define(), foot: Tag.define(), front: Tag.define(), box: Tag.define() };

const Delim = { resolve: 'Highlight', mark: 'HighlightMark' };
const blank = (s) => !s || /\s/.test(s);
const WIKI = /^!?\[\[([^[\]\n|]{1,300})(?:\|([^[\]\n]{0,300}))?\]\]/;
const HASH = /^#(?=[\p{L}\p{M}\p{N}_/-]*\p{L})[\p{L}\p{M}\p{N}_/-]{1,60}/u;
const colour = (s) => /^#[0-9a-f]{3,8}$/i.test(s) && /\d/.test(s);

// A file attached in Nextcloud's plain editor: its name is written as it is, spaces and all, which
// common Markdown doesn't take for a link.
export const RAW_FILE = /^!?\[([^[\]\n]{0,300})\]\((\.attachments\.[\w-]{1,64}\/)([^\n/<>"()]*(?:\([^\n()]*\)[^\n/<>"()]*)*\.[A-Za-z0-9]{1,8})\)/;
export const isRaw = (m) => !!m && /\s/.test(m[3]) && !/\s["']/.test(m[3]);
export const rawSrc = (m) => { let n = m[3]; try { n = decodeURIComponent(n); } catch { /* a plain % */ } return m[2] + encodeURIComponent(n).replace(/[()]/g, (c) => (c === '(' ? '%28' : '%29')); };

export const noteSyntax = {
  remove: ['Subscript', 'Superscript', 'Emoji'],
  defineNodes: [
    { name: 'Highlight', style: { 'Highlight/...': own.highlight } }, { name: 'HighlightMark', style: t.processingInstruction },
    { name: 'InlineMath', style: { 'InlineMath/...': own.math } }, { name: 'MathMark', style: t.processingInstruction },
    { name: 'BlockMath', block: true, style: { 'BlockMath/...': own.math } },
    { name: 'WikiLink', style: { 'WikiLink/...': own.wiki } }, { name: 'WikiMark', style: t.processingInstruction },
    { name: 'Hashtag', style: own.hashtag }, { name: 'FootnoteRef', style: own.foot },
    { name: 'FrontMatter', block: true, style: own.front }, { name: 'BoxLine', block: true, style: own.box },
  ],
  parseInline: [
    {
      name: 'Highlight', after: 'Emphasis',
      parse(cx, next, pos) {
        if (next !== 61 || cx.char(pos + 1) !== 61 || cx.char(pos + 2) === 61 || cx.char(pos - 1) === 61) return -1;
        return cx.addDelimiter(Delim, pos, pos + 2, !blank(cx.slice(pos + 2, pos + 3)), !blank(cx.slice(pos - 1, pos)));
      },
    },
    {
      name: 'WikiLink', before: 'Link',
      parse(cx, next, pos) {
        if (next !== 91 && next !== 33) return -1;
        const m = WIKI.exec(cx.slice(pos, Math.min(cx.end, pos + 700)));
        if (!m) return -1;
        const start = pos + (next === 33 ? 3 : 2), end = pos + m[0].length, bar = m[2] === undefined ? [] : [cx.elt('WikiMark', start + m[1].length, start + m[1].length + 1)];
        return cx.addElement(cx.elt('WikiLink', pos, end, [cx.elt('WikiMark', pos, start), ...bar, cx.elt('WikiMark', end - 2, end)]));
      },
    },
    {
      name: 'RawFile', before: 'Link',
      parse(cx, next, pos) {
        if (next !== 91 && !(next === 33 && cx.char(pos + 1) === 91)) return -1;
        const m = RAW_FILE.exec(cx.slice(pos, Math.min(cx.end, pos + 700)));
        if (!isRaw(m)) return -1;
        const a = pos + (next === 33 ? 2 : 1), b = a + m[1].length, end = pos + m[0].length;
        return cx.addElement(cx.elt(next === 33 ? 'Image' : 'Link', pos, end, [cx.elt('LinkMark', pos, a), cx.elt('LinkMark', b, b + 1), cx.elt('LinkMark', b + 1, b + 2), cx.elt('URL', b + 2, end - 1), cx.elt('LinkMark', end - 1, end)]));
      },
    },
    {
      name: 'FootnoteRef', before: 'Link',
      parse(cx, next, pos) {
        if (next !== 91 || cx.char(pos + 1) !== 94) return -1;
        const m = /^\[\^[^\s[\]^]{1,60}\]/.exec(cx.slice(pos, Math.min(cx.end, pos + 64)));
        return m ? cx.addElement(cx.elt('FootnoteRef', pos, pos + m[0].length)) : -1;
      },
    },
    {
      name: 'InlineMath', before: 'Escape',
      parse(cx, next, pos) {
        if (next !== 36 || blank(cx.slice(pos + 1, pos + 2)) || cx.char(pos + 1) === 36) return -1;
        const s = cx.slice(pos, Math.min(cx.end, pos + 2000)), m = /^\$((?:\\.|[^$\\\n])*[^\s$\\]|(?:\\.|[^$\\\n])*\\[^\n])\$(?!\d)/.exec(s);
        if (!m) return -1;
        const end = pos + m[0].length;
        return cx.addElement(cx.elt('InlineMath', pos, end, [cx.elt('MathMark', pos, pos + 1), cx.elt('MathMark', end - 1, end)]));
      },
    },
    {
      name: 'Hashtag', before: 'Emphasis',
      parse(cx, next, pos) {
        if (next !== 35 || (pos > cx.offset && !/[\s(,;]/.test(cx.slice(pos - 1, pos)))) return -1;
        const m = HASH.exec(cx.slice(pos, Math.min(cx.end, pos + 62)));
        return m && !colour(m[0]) ? cx.addElement(cx.elt('Hashtag', pos, pos + m[0].length)) : -1;
      },
    },
  ],
  parseBlock: [
    {
      name: 'FrontMatter', before: 'HorizontalRule',
      parse(cx, line) {
        if (cx.lineStart !== 0 || line.text.trimEnd() !== '---') return false;
        const head = cx.input.read(0, Math.min(cx.input.length, 20000));
        if (!/^---[ \t]*\n[\s\S]*?\n(---|\.\.\.)[ \t]*(\n|$)/.test(head)) return false;
        let to = cx.lineStart + line.text.length;
        while (cx.nextLine()) { to = cx.lineStart + line.text.length; if (/^(---|\.\.\.)\s*$/.test(line.text)) { cx.nextLine(); break; } }
        cx.addElement(cx.elt('FrontMatter', 0, to));
        return true;
      },
    },
    {
      name: 'BlockMath', before: 'FencedCode',
      parse(cx, line) {
        if (line.next !== 36 || !line.text.startsWith('$$', line.pos)) return false;
        const from = cx.lineStart + line.pos, marks = [cx.elt('MathMark', from, from + 2)];
        const one = line.text.slice(line.pos + 2).trimEnd();
        let to = cx.lineStart + line.text.length;
        if (one.length > 2 && one.endsWith('$$')) { const e = from + 2 + one.length; marks.push(cx.elt('MathMark', e - 2, e)); cx.nextLine(); } else {
          while (cx.nextLine() && line.depth >= cx.depth) {
            if (!line.text.slice(line.pos).trim()) break; // a formula has no empty lines: this one was never closed
            to = cx.lineStart + line.text.length;
            if (/\$\$\s*$/.test(line.text)) { const e = cx.lineStart + line.text.trimEnd().length; marks.push(cx.elt('MathMark', e - 2, e)); cx.nextLine(); break; }
          }
        }
        cx.addElement(cx.elt('BlockMath', from, to, marks));
        return true;
      },
      endLeaf: (cx, line) => line.next === 36 && line.text.startsWith('$$', line.pos),
    },
    {
      name: 'BoxLine', before: 'FencedCode',
      parse(cx, line) {
        if (line.next !== 58 || !/^:::+\s*(\w[^:]*)?$/.test(line.text.slice(line.pos))) return false;
        cx.addElement(cx.elt('BoxLine', cx.lineStart + line.pos, cx.lineStart + line.text.length));
        cx.nextLine();
        return true;
      },
      endLeaf: (cx, line) => line.next === 58 && /^:::+\s*(\w[^:]*)?$/.test(line.text.slice(line.pos)),
    },
  ],
};

/** Names for the parts of a text; notes.css gives them their colours. The same in the reading view. */
export const names = tagHighlighter([
  { tag: t.heading, class: 'tk-head' }, { tag: t.strong, class: 'tk-strong' }, { tag: t.emphasis, class: 'tk-em' }, { tag: t.strikethrough, class: 'tk-strike' },
  { tag: own.highlight, class: 'tk-mark' }, { tag: own.math, class: 'tk-math' }, { tag: own.wiki, class: 'tk-link' }, { tag: own.hashtag, class: 'tk-tag' }, { tag: own.foot, class: 'tk-foot' }, { tag: own.front, class: 'tk-dim' }, { tag: own.box, class: 'tk-dim' },
  { tag: t.link, class: 'tk-link' }, { tag: t.url, class: 'tk-url' }, { tag: t.monospace, class: 'tk-mono' },
  { tag: [t.processingInstruction, t.contentSeparator, t.labelName, t.escape], class: 'tk-dim' },
  { tag: [t.keyword, t.modifier, t.operatorKeyword, t.controlKeyword, t.definitionKeyword, t.moduleKeyword, t.tagName, t.self], class: 'tk-kw' },
  { tag: [t.string, t.special(t.string), t.regexp, t.inserted, t.attributeValue], class: 'tk-str' },
  { tag: [t.number, t.bool, t.null, t.atom, t.unit, t.color, t.constant(t.name)], class: 'tk-num' },
  { tag: [t.comment, t.lineComment, t.blockComment, t.docComment], class: 'tk-com' },
  { tag: [t.function(t.variableName), t.function(t.propertyName), t.function(t.definition(t.variableName)), t.macroName], class: 'tk-fn' },
  { tag: [t.typeName, t.className, t.namespace, t.attributeName, t.propertyName], class: 'tk-type' },
  { tag: [t.deleted, t.invalid], class: 'tk-bad' }, { tag: [t.meta, t.annotation], class: 'tk-dim' },
]);

/** The headings of a text: [{line, level, text}]. */
export function outline(text) {
  const out = [], lines = text.split('\n');
  let fence = '', i = 0;
  if (lines[0] === '---') { const e = lines.findIndex((l, n) => n > 0 && /^(---|\.\.\.)\s*$/.test(l)); if (e > 0) i = e + 1; }
  for (; i < lines.length; i++) {
    const l = lines[i], f = /^\s{0,3}(`{3,}|~{3,})(.*)$/.exec(l);
    if (fence) { if (f && f[1][0] === fence[0] && f[1].length >= fence.length && !f[2].trim()) fence = ''; continue; }
    if (f) { fence = f[1]; continue; }
    const h = /^\s{0,3}(#{1,6})\s+(.+?)\s*#*\s*$/.exec(l);
    if (h) out.push({ line: i, level: h[1].length, text: plain(h[2]) });
  }
  return out;
}
/** A line without its marks, for a list. */
export const plain = (s) => s.replace(/!?\[\[([^[\]|]+)(?:\|([^[\]]*))?\]\]/g, (_, a, b) => b || a).replace(/!?\[([^\]]*)\]\([^)]*\)/g, '$1').replace(/(\*\*|__|~~|==|`)(.+?)\1/g, '$2').replace(/(^|[^\w*])[*_](\S(?:.*?\S)?)[*_](?![\w*])/g, '$1$2').replace(/\\([!-/:-@[-`{-~])/g, '$1').trim();
