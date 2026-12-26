// The live preview: the text is Markdown all the time, but its marks are hidden, and pictures,
// tables, formulas and diagrams are drawn, except where the cursor is.
import { Facet, StateEffect, StateField } from '@codemirror/state';
import { Decoration, EditorView, ViewPlugin, WidgetType } from '@codemirror/view';
import { RAW_FILE, isRaw, rawSrc } from './syntax.js';
import { syntaxTree } from '@codemirror/language';
import { TableWidget } from './table.js';
import { mediaFor, formula, diagram, kindOf, KINDS } from './render.js';

export const hostOf = Facet.define({ combine: (v) => v[0] });
const setFocus = StateEffect.define();
/** Something outside the text changed (another note's name, light or dark): draw anew. */
export const redraw = StateEffect.define();
export const focused = StateField.define({
  create: () => false,
  update(v, tr) { for (const e of tr.effects) if (e.is(setFocus)) v = e.value; return v; },
  provide: () => EditorView.focusChangeEffect.of((_, on) => setFocus.of(on)),
});
const redrawn = (tr) => tr.effects.some((e) => e.is(redraw) || e.is(setFocus));
const el = (tag, cls, text) => { const e = document.createElement(tag); if (cls) e.className = cls; if (text) e.textContent = text; return e; };

class Text extends WidgetType { // a mark drawn as something else
  constructor(cls, text) { super(); this.cls = cls; this.text = text; }
  eq(o) { return o.cls === this.cls && o.text === this.text; }
  toDOM() { const e = el('span', this.cls, this.text); e.setAttribute('aria-hidden', 'true'); return e; }
  ignoreEvent() { return false; }
}
class Check extends WidgetType {
  constructor(on, fixed) { super(); this.on = on; this.fixed = fixed; }
  eq(o) { return o.on === this.on && o.fixed === this.fixed; }
  toDOM(view) {
    const e = el('span', 'box');
    e.setAttribute('role', 'checkbox'); e.setAttribute('aria-checked', String(this.on));
    e.addEventListener('mousedown', (ev) => {
      ev.preventDefault();
      if (view.state.readOnly) return;
      const p = view.posAtDOM(e), s = view.state.sliceDoc(p, p + 3);
      if (/^\[[ xX]\]$/.test(s)) view.dispatch({ changes: { from: p + 1, to: p + 2, insert: s[1] === ' ' ? 'x' : ' ' }, userEvent: 'input' });
    });
    return e;
  }
  ignoreEvent() { return true; }
}
class Media extends WidgetType {
  constructor(src, alt, host) { super(); this.src = src; this.alt = alt; this.host = host; this.url = host.url(src); }
  eq(o) { return o.src === this.src && o.alt === this.alt && o.url === this.url; }
  toDOM(view) {
    const box = el('span', 'cm-pic'), m = mediaFor(this.src, this.alt, this.host);
    const again = () => view.requestMeasure();
    m.addEventListener('load', again); m.addEventListener('loadedmetadata', again);
    m.addEventListener('error', () => { if (m.tagName !== 'A') { m.replaceWith(el('span', 'away', `🖼 ${this.alt || this.src.split('/').pop()} (not found)`)); again(); } });
    if (m.tagName === 'IMG') m.addEventListener('dblclick', () => this.host.zoom(m));
    box.append(m);
    return box;
  }
  ignoreEvent(e) { return e.type !== 'mousedown' || /^(VIDEO|AUDIO|A)$/.test(e.target.tagName); }
}
class Maths extends WidgetType {
  constructor(tex, block) { super(); this.tex = tex; this.block = block; }
  eq(o) { return o.tex === this.tex && o.block === this.block; }
  toDOM(view) { const e = el(this.block ? 'div' : 'span', this.block ? 'math block cm-drawn' : 'math'); formula(e, this.tex, this.block).then(() => view.requestMeasure()); return e; }
  ignoreEvent() { return false; }
}
class Drawing extends WidgetType {
  constructor(src, dark) { super(); this.src = src; this.dark = dark; }
  eq(o) { return o.src === this.src && o.dark === this.dark; }
  toDOM(view) { const e = el('div', 'diagram cm-drawn', 'Drawing the diagram…'); diagram(e, this.src, this.dark).then(() => view.requestMeasure()); return e; }
  get estimatedHeight() { return 200; }
  ignoreEvent() { return false; }
}
class Fence extends WidgetType { // the line above a block of code
  constructor(lang, code) { super(); this.lang = lang; this.code = code; }
  eq(o) { return o.lang === this.lang && o.code === this.code; }
  toDOM() {
    const e = el('span', 'cm-fence'), b = el('button', '', 'Copy');
    b.type = 'button';
    b.addEventListener('mousedown', (ev) => { ev.preventDefault(); ev.stopPropagation(); });
    b.addEventListener('click', async () => { try { await navigator.clipboard.writeText(this.code); b.textContent = 'Copied'; } catch { b.textContent = 'Not copied'; } setTimeout(() => { b.textContent = 'Copy'; }, 1500); });
    e.append(el('span', '', this.lang || 'Code'), b);
    return e;
  }
  ignoreEvent(e) { return e.target.tagName === 'BUTTON'; }
}
class Props extends WidgetType { // the block at the top: tags, dates and so on
  constructor(src) { super(); this.src = src; }
  eq(o) { return o.src === this.src; }
  toDOM() {
    const e = el('div', 'cm-props cm-drawn'), rows = this.src.split('\n').slice(1, -1).filter((l) => l.trim());
    for (const l of rows.slice(0, 12)) { const m = /^([\w -]+):\s*(.*)$/.exec(l), r = el('div'); if (m) r.append(el('b', '', m[1]), ' ', m[2].replace(/^\[|\]$/g, '')); else r.textContent = l.trim(); e.append(r); }
    if (!e.firstChild) e.textContent = 'Properties';
    return e;
  }
  ignoreEvent() { return false; }
}

const inside = (state, from, to) => state.field(focused) && state.selection.ranges.some((r) => r.from <= to && r.to >= from);
// A selection that runs over the whole of it isn't somebody editing it.
const editing = (state, from, to) => state.selection.ranges.some((r) => (r.from >= from && r.from <= to && (r.to <= to || r.empty)) || (r.to >= from && r.to <= to && r.from >= from)) && (state.field(focused) || state.selection.main.from > 0);

// ---------- whole blocks ----------
function blocksOf(state) {
  const out = [], host = state.facet(hostOf), tree = syntaxTree(state);
  for (let n = tree.topNode.firstChild; n; n = n.nextSibling) {
    const { name } = n;
    if (name !== 'Table' && name !== 'BlockMath' && name !== 'FencedCode' && name !== 'FrontMatter') continue;
    const from = state.doc.lineAt(n.from).from, to = state.doc.lineAt(n.to).to;
    if (from !== n.from && state.sliceDoc(from, n.from).trim()) continue;
    const src = state.sliceDoc(from, to);
    let widget = null;
    if (name === 'Table') { if (to - from < 200000 && !editing(state, from, to)) widget = new TableWidget(src, host, state.readOnly); } else if (editing(state, from, to)) continue;
    else if (name === 'BlockMath') widget = new Maths(src.trim().replace(/^\$\$|\$\$$/g, '').trim(), true);
    else if (name === 'FrontMatter') widget = new Props(src);
    else { const m = /^\s*(`{3,}|~{3,})\s*mermaid\s*\n([\s\S]*?)\n\s*\1/i.exec(src); if (m) widget = new Drawing(m[2], host.dark()); }
    if (widget) out.push(Decoration.replace({ widget, block: true }).range(from, to));
  }
  return Decoration.set(out);
}
const blocks = StateField.define({
  create: blocksOf,
  update(v, tr) {
    if (tr.docChanged || tr.selection || redrawn(tr) || syntaxTree(tr.startState) !== syntaxTree(tr.state) || tr.startState.readOnly !== tr.state.readOnly) return blocksOf(tr.state);
    return v;
  },
  provide: (f) => EditorView.decorations.from(f),
});

// ---------- lines and words ----------
const hide = Decoration.replace({});
const lineCls = new Map();
const line = (cls) => { if (!lineCls.has(cls)) lineCls.set(cls, Decoration.line({ class: cls })); return lineCls.get(cls); };
const auto = Decoration.line({ attributes: { dir: 'auto' } }), ltr = Decoration.line({ attributes: { dir: 'ltr' } });
const HEAD = { ATXHeading1: 1, ATXHeading2: 2, ATXHeading3: 3, ATXHeading4: 4, ATXHeading5: 5, ATXHeading6: 6, SetextHeading1: 1, SetextHeading2: 2 };
const unlink = (s) => s.replace(/^<|>$/g, '').replace(/\\([()])/g, '$1');

function drawLines(view) {
  const { state } = view, { doc } = state, host = state.facet(hostOf), out = [], drawn = state.field(blocks), code = new Set();
  const add = (from, to, d) => { if (to > from) out.push(d.range(from, to)); };
  const covered = (from, to) => { let yes = false; drawn.between(from, to, (a, b) => { if (a <= from && b >= to) { yes = true; return false; } return undefined; }); return yes; };
  const each = (from, to, fn) => { for (let p = Math.max(from, view.viewport.from); p <= Math.min(to, view.viewport.to);) { const l = doc.lineAt(p); fn(l); p = l.to + 1; } };
  for (const { from, to } of view.visibleRanges) {
    syntaxTree(state).iterate({
      from, to,
      enter(n) {
        const { name } = n;
        if (name === 'Document') return undefined;
        if ((name === 'Table' || name === 'BlockMath' || name === 'FencedCode' || name === 'FrontMatter') && covered(n.from, n.to)) return false;
        if (HEAD[name]) { const l = doc.lineAt(n.from); out.push(line(`cm-h cm-h${HEAD[name]}`).range(l.from)); return undefined; }
        const on = () => inside(state, n.node.parent.from, n.node.parent.to);
        switch (name) {
          case 'HeaderMark': {
            const l = doc.lineAt(n.from);
            if (n.node.parent.name.startsWith('Setext') || inside(state, l.from, l.to)) return undefined;
            if (n.from === n.node.parent.from) add(n.from, Math.min(l.to, n.to + (/^\s*/.exec(state.sliceDoc(n.to, l.to))[0].length)), hide); else add(n.from - (/\s*$/.exec(state.sliceDoc(l.from, n.from))[0].length), n.to, hide);
            return undefined;
          }
          case 'EmphasisMark': case 'StrikethroughMark': case 'HighlightMark': if (!on()) add(n.from, n.to, hide); return undefined;
          case 'CodeMark': if (n.node.parent.name === 'InlineCode' && !on()) add(n.from, n.to, hide); return undefined;
          case 'InlineCode': add(n.from, n.to, Decoration.mark({ class: 'cm-codeword' })); return undefined;
          case 'Escape': if (!inside(state, n.from, n.to)) add(n.from, n.from + 1, hide); return false;
          case 'InlineMath': if (!inside(state, n.from, n.to)) add(n.from, n.to, Decoration.replace({ widget: new Maths(state.sliceDoc(n.from + 1, n.to - 1), false) })); return false;
          case 'Image': {
            const s = state.sliceDoc(n.from, n.to), m = /^!\[((?:\\.|[^\]\\])*)\]\((<[^>\n]*>|(?:\\.|[^\s()\\]|\([^\s()]*\))+)/.exec(s);
            const r = RAW_FILE.exec(s), raw = isRaw(r);
            if (!(m || raw) || doc.lineAt(n.from).to < n.to) return undefined;
            const widget = new Media(raw ? rawSrc(r) : unlink(m[2]), (raw ? r : m)[1].replace(/\\(.)/g, '$1'), host);
            if (inside(state, n.from, n.to)) out.push(Decoration.widget({ widget, side: 1 }).range(n.to)); else add(n.from, n.to, Decoration.replace({ widget }));
            return false;
          }
          case 'WikiLink': {
            const s = state.sliceDoc(n.from, n.to), m = /^(!?)\[\[([^|\]]+)(?:\|([^\]]*))?\]\]$/.exec(s);
            if (!m) return false;
            if (m[1] && /\.(png|jpe?g|gif|webp|avif|bmp|svg|mp3|m4a|ogg|wav|flac|mp4|webm|mov)$/i.test(m[2])) {
              const widget = new Media(m[2].trim(), m[3] || '', host);
              if (inside(state, n.from, n.to)) out.push(Decoration.widget({ widget, side: 1 }).range(n.to)); else add(n.from, n.to, Decoration.replace({ widget }));
              return false;
            }
            const mark = Decoration.mark({ class: host.knows(m[2]) ? 'cm-go' : 'cm-go missing', attributes: { 'data-wiki': m[2].trim() } });
            if (inside(state, n.from, n.to)) { add(n.from, n.to, mark); return false; }
            const start = n.from + m[1].length + 2 + (m[3] ? m[2].length + 1 : 0);
            add(n.from, start, hide); add(start, n.to - 2, mark); add(n.to - 2, n.to, hide);
            return false;
          }
          case 'Hashtag': add(n.from, n.to, Decoration.mark({ class: 'cm-go tag', attributes: { 'data-tag': state.sliceDoc(n.from + 1, n.to) } })); return false;
          case 'FootnoteRef': add(n.from, n.to, Decoration.mark({ class: 'cm-foot', attributes: { 'data-foot': state.sliceDoc(n.from + 2, n.to - 1) } })); return false;
          case 'Link': {
            const url = n.node.getChild('URL'), marks = n.node.getChildren('LinkMark');
            if (!url || marks.length < 2) return undefined;
            const open = inside(state, n.from, n.to), a = marks[0], b = marks[1];
            if (b.to <= a.to || b.from === a.to) return undefined;
            const r = RAW_FILE.exec(state.sliceDoc(n.from, n.to));
            add(a.to, b.from, Decoration.mark({ class: 'cm-go', attributes: { 'data-href': isRaw(r) ? rawSrc(r) : unlink(state.sliceDoc(url.from, url.to)) } }));
            if (!open) { add(a.from, a.to, hide); add(b.from, n.to, hide); }
            return undefined;
          }
          case 'Autolink': case 'URL': {
            const p = n.node.parent.name;
            if (p === 'Link' || p === 'Image' || p === 'LinkReference' || (name === 'URL' && p === 'Autolink')) return undefined;
            add(n.from, n.to, Decoration.mark({ class: 'cm-go', attributes: { 'data-href': unlink(state.sliceDoc(n.from, n.to)) } }));
            return undefined;
          }
          case 'TaskMarker': {
            const list = n.node.parent.prevSibling || (n.node.parent.parent && n.node.parent.parent.getChild('ListMark')), done = /x/i.test(state.sliceDoc(n.from, n.to));
            const l = doc.lineAt(n.from);
            if (done && l.to > n.to + 1) add(n.to + 1, l.to, Decoration.mark({ class: 'cm-done' }));
            if (!inside(state, n.from, n.to - 1)) add(n.from, n.to, Decoration.replace({ widget: new Check(done, state.readOnly) }));
            if (list && list.name === 'ListMark' && /^[-*+]$/.test(state.sliceDoc(list.from, list.to)) && !inside(state, list.from, n.to - 1)) add(list.from, n.from, hide);
            return false;
          }
          case 'ListMark': {
            const l = doc.lineAt(n.from), s = state.sliceDoc(n.from, n.to);
            let deep = -1;
            for (let x = n.node; x && deep < 6; x = x.parent) if (x.name === 'ListItem') deep++;
            out.push(line(`cm-li cm-li${deep}`).range(l.from));
            if (/^[-*+]$/.test(s) && !/^\s*\[[ xX]\]\s/.test(state.sliceDoc(n.to, n.to + 6)) && !inside(state, n.from, n.to)) add(n.from, n.to, Decoration.replace({ widget: new Text('cm-bullet', '•') }));
            return undefined;
          }
          case 'HorizontalRule': { const l = doc.lineAt(n.from); if (!inside(state, l.from, l.to)) add(n.from, n.to, Decoration.replace({ widget: new Text('cm-hr', '') })); return false; }
          case 'Blockquote': {
            const l = doc.lineAt(n.from), m = /^\s*>\s*\[!([\w-]+)\]([+-]?)\s*(.*)$/.exec(l.text), look = m ? `cm-co cm-co-${kindOf(m[1].toLowerCase())}` : 'cm-quote', last = doc.lineAt(n.to).number;
            each(n.from, n.to, (x) => out.push(line(`${look}${x.number === l.number ? ' first' : ''}${x.number === last ? ' last' : ''}`).range(x.from)));
            if (m && !inside(state, l.from, l.to)) {
              const a = l.from + l.text.indexOf('[!'), b = l.to - m[3].length;
              add(a, b, Decoration.replace({ widget: new Text('cm-cohead', m[3] ? '' : KINDS[m[1].toLowerCase()] || 'Note') }));
              add(b, l.to, Decoration.mark({ class: 'cm-cohead' }));
            }
            return undefined;
          }
          case 'QuoteMark': { const l = doc.lineAt(n.from); if (!inside(state, l.from, l.to)) add(n.from, Math.min(l.to, n.to + (state.sliceDoc(n.to, n.to + 1) === ' ' ? 1 : 0)), hide); return undefined; }
          case 'FencedCode': {
            const first = doc.lineAt(n.from), last = doc.lineAt(n.to), open = inside(state, first.from, last.to), closed = last.number > first.number && /^\s*(?:>\s?)*\s*(`{3,}|~{3,})\s*$/.test(last.text);
            each(n.from, n.to, (x) => { code.add(x.from); out.push(line(`cm-code${x.number === first.number ? ' first' : ''}${x.number === last.number ? ' last' : ''}`).range(x.from)); });
            if (!open && closed) {
              const info = n.node.getChild('CodeInfo');
              add(n.from, first.to, Decoration.replace({ widget: new Fence(info ? state.sliceDoc(info.from, info.to).split(/\s/)[0] : '', state.sliceDoc(first.to + 1, Math.max(first.to + 1, last.from - 1))) }));
              add(last.from + /^\s*(?:>\s?)*/.exec(last.text)[0].length, last.to, hide);
            }
            return undefined;
          }
          case 'CodeBlock': each(n.from, n.to, (x) => { code.add(x.from); out.push(line('cm-code').range(x.from)); }); return undefined;
          case 'BlockMath': case 'FrontMatter': each(n.from, n.to, (x) => { code.add(x.from); out.push(line('cm-raw').range(x.from)); }); return undefined;
          case 'Table': each(n.from, n.to, (x) => out.push(line('cm-raw').range(x.from))); return undefined;
          case 'BoxLine': {
            const l = doc.lineAt(n.from), m = /^\s*:::+\s*(\w*)\s*(.*)$/.exec(l.text);
            if (!m[1]) { if (!inside(state, l.from, l.to)) add(l.from, l.to, hide); return false; }
            // up to the ::: that closes it
            let e = n.node.nextSibling, deep = 1;
            for (let i = 0; e && i < 500; i++, e = e.nextSibling) if (e.name === 'BoxLine') { if (/\w/.test(state.sliceDoc(e.from, e.to))) deep++; else if (--deep === 0) break; }
            const last = e ? doc.lineAt(e.from).number : l.number;
            each(l.from, e ? e.to : l.to, (x) => out.push(line(`cm-co cm-co-${kindOf(m[1].toLowerCase())}${x.number === l.number ? ' first' : ''}${x.number === last ? ' last' : ''}${e && x.number === last && !inside(state, e.from, e.to) ? ' shut' : ''}`).range(x.from)));
            if (!inside(state, l.from, l.to)) add(l.from, l.to, Decoration.replace({ widget: new Text('cm-cohead', m[2] || KINDS[m[1].toLowerCase()] || 'Note') }));
            return false;
          }
          default: return undefined;
        }
      },
    });
    each(from, to, (l) => out.push((code.has(l.from) ? ltr : auto).range(l.from)));
  }
  return Decoration.set(out, true);
}
const marks = ViewPlugin.fromClass(class {
  constructor(view) { this.decorations = drawLines(view); }
  update(u) {
    if (u.docChanged || u.viewportChanged || u.selectionSet || syntaxTree(u.startState) !== syntaxTree(u.state) || u.transactions.some(redrawn)) this.decorations = drawLines(u.view);
  }
}, { decorations: (v) => v.decorations });

// Only the direction of each line and the size of headings, for the view of the source.
const plainLines = ViewPlugin.fromClass(class {
  constructor(view) { this.decorations = this.draw(view); }
  update(u) { if (u.docChanged || u.viewportChanged || syntaxTree(u.startState) !== syntaxTree(u.state)) this.decorations = this.draw(u.view); }
  draw(view) {
    const out = [], code = new Set(), { doc } = view.state;
    for (const { from, to } of view.visibleRanges) {
      syntaxTree(view.state).iterate({ from, to, enter(n) { if (/^(FencedCode|CodeBlock|BlockMath)$/.test(n.name)) for (let p = Math.max(n.from, from); p <= Math.min(n.to, to);) { const l = doc.lineAt(p); code.add(l.from); p = l.to + 1; } } });
      for (let p = from; p <= to;) { const l = doc.lineAt(p); out.push((code.has(l.from) ? ltr : auto).range(l.from)); p = l.to + 1; }
    }
    return Decoration.set(out, true);
  }
}, { decorations: (v) => v.decorations });

// A drawn block opens for editing where it's clicked; a link in it goes where it leads.
const clicks = EditorView.domEventHandlers({
  mousedown(e, view) {
    if (e.button !== 0) return false;
    const host = view.state.facet(hostOf), go = e.target.closest && e.target.closest('.cm-go, .cm-foot');
    if (go && !e.shiftKey) {
      const at = view.posAtDOM(go), l = view.state.doc.lineAt(at);
      // where the marks are shown, the text is being edited; Ctrl still follows the link there
      const raw = view.state.field(blocks, false) === undefined || (view.state.field(focused) && view.state.selection.ranges.some((r) => r.from <= at + go.textContent.length + 1 && r.to >= Math.max(l.from, at - 1)));
      if (!raw || e.ctrlKey || e.metaKey) { e.preventDefault(); host.click(e); return true; }
    }
    const box = e.target.closest && e.target.closest('.cm-drawn');
    if (box && !view.state.readOnly) {
      e.preventDefault();
      const p = view.posAtDOM(box), l = view.state.doc.lineAt(p);
      view.focus();
      view.dispatch({ selection: { anchor: Math.min(view.state.doc.length, l.number < view.state.doc.lines ? l.to + 1 : l.to) } });
      return true;
    }
    return false;
  },
});

export const live = [focused, blocks, marks, clicks];
export const source = [focused, plainLines, clicks];
