// What the buttons, the keys and the / menu do to the text.
import { EditorSelection } from '@codemirror/state';
import { syntaxTree } from '@codemirror/language';

const { cursor, range } = EditorSelection;

/** Puts marks around the selection, or the word at the cursor; takes them away when they are there. */
export function wrap(view, open, close = open) {
  const { state } = view;
  view.dispatch(state.changeByRange((r) => {
    let { from, to } = r;
    // at the end of what was made bold a moment ago: again steps out of it
    if (r.empty && state.sliceDoc(r.head, r.head + close.length) === close && !(open === '*' && /^\*\*(?!\*)/.test(state.sliceDoc(r.head, r.head + 3)))) { // italic inside bold is something new
      const l = state.doc.lineAt(r.head), before = state.sliceDoc(l.from, r.head), at = before.lastIndexOf(open);
      if (at >= 0 && at + open.length < before.length && !/\s$/.test(before)) return { range: cursor(r.head + close.length) };
    }
    if (r.empty) { const w = state.wordAt(r.head); if (w && w.from < r.head && w.to > r.head) ({ from, to } = w); }
    const text = state.sliceDoc(from, to), lead = /^\s*/.exec(text)[0].length, trail = text.trim() ? /\s*$/.exec(text)[0].length : 0;
    from += lead; to -= trail;
    const out = state.sliceDoc(Math.max(0, from - open.length), from), after = state.sliceDoc(to, to + close.length);
    const single = open === '*' && state.sliceDoc(Math.max(0, from - 2), from) === '**' && state.sliceDoc(Math.max(0, from - 3), from) !== '***'; // bold, not italic
    if (out === open && after === close && !single) return { changes: [{ from: from - open.length, to: from }, { from: to, to: to + close.length }], range: range(r.anchor - open.length, r.head - open.length) };
    const s = state.sliceDoc(from, to);
    if (s.length >= open.length + close.length && s.startsWith(open) && s.endsWith(close) && !(open === '*' && s.startsWith('**') && !s.startsWith('***'))) return { changes: [{ from, to: from + open.length }, { from: to - close.length, to }], range: range(from, to - open.length - close.length) };
    const changes = [{ from, insert: open }, { from: to, insert: close }];
    return { changes, range: r.empty ? cursor(r.head + open.length) : range(from + open.length, to + open.length) };
  }), { userEvent: 'input', scrollIntoView: true });
  view.focus();
  return true;
}

const linesOf = (state) => { const out = new Map(); for (const r of state.selection.ranges) for (let p = r.from; ;) { const l = state.doc.lineAt(p); if (l.from < r.to || r.empty || l.from === r.from) out.set(l.number, l); if (l.to >= r.to) break; p = l.to + 1; } return [...out.values()]; };
const PRE = /^(\s*(?:>\s?)*)((?:[-*+]|\d{1,9}[.)])\s+(?:\[[ xX]\]\s+)?|#{1,6}\s+)?/;
/** Enter in an empty point of a list ends the list, with an empty line after it: without one, Markdown takes what follows as part of the point. */
export function leaveList(view) {
  const { state } = view, r = state.selection.main, l = state.doc.lineAt(r.head);
  if (!r.empty || r.head !== l.to || l.number < 2 || state.readOnly || !/^(?:[-*+]|\d{1,9}[.)])\s+(?:\[[ xX]\]\s*)?$/.test(l.text) || !state.doc.line(l.number - 1).text.trim()) return false;
  view.dispatch({ changes: { from: l.from, to: l.to, insert: state.lineBreak }, selection: { anchor: l.from + 1 }, scrollIntoView: true, userEvent: 'input' });
  return true;
}
/** Gives every chosen line that kind of beginning; again takes it away. */
function lines(view, is, make) {
  const { state } = view, list = linesOf(state).filter((l, _, all) => l.text.trim() || all.length === 1);
  const all = list.length > 0 && list.every((l) => is(PRE.exec(l.text)[2] || ''));
  const changes = list.map((l, i) => { const m = PRE.exec(l.text), at = l.from + m[1].length; return { from: at, to: at + (m[2] || '').length, insert: all ? '' : make(i) }; });
  const set = state.changes(changes);
  view.dispatch({ changes: set, selection: state.selection.map(set, 1), userEvent: 'input', scrollIntoView: true });
  view.focus();
  return true;
}
function quote(view) {
  const { state } = view, list = linesOf(state), all = list.every((l) => /^\s*>/.test(l.text));
  const set = state.changes(list.map((l) => (all ? { from: l.from, to: l.from + /^\s*>\s?/.exec(l.text)[0].length } : { from: l.from, insert: '> ' })));
  view.dispatch({ changes: set, selection: state.selection.map(set, 1), userEvent: 'input' });
  view.focus();
  return true;
}
/** Puts a block on lines of its own at the cursor. at: where the cursor goes in it, or [from, to]. */
export function block(view, text, at = text.length) {
  const { state } = view, r = state.selection.main, l = state.doc.lineAt(r.from), empty = !l.text.trim();
  const from = empty ? l.from : l.to, to = empty ? l.to : l.to;
  const above = from > 0 && !empty ? '\n\n' : from > 0 && l.number > 1 && state.doc.line(l.number - 1).text.trim() ? '\n' : '';
  const below = to < state.doc.length ? (state.doc.line(Math.min(state.doc.lines, l.number + 1)).text.trim() ? '\n' : '') : '\n';
  const [a, b] = Array.isArray(at) ? at : [at, at], base = from + above.length;
  view.dispatch({ changes: { from, to, insert: above + text + below }, selection: { anchor: base + a, head: base + b }, userEvent: 'input', scrollIntoView: true });
  view.focus();
  return true;
}
export function insert(view, text, at) {
  const r = view.state.selection.main, a = at === undefined ? text.length : at;
  view.dispatch({ changes: { from: r.from, to: r.to, insert: text }, selection: { anchor: r.from + a }, userEvent: 'input', scrollIntoView: true });
  view.focus();
  return true;
}
function fenced(view) {
  const { state } = view, r = state.selection.main;
  if (r.empty) return block(view, '```\n\n```', 4);
  const text = state.sliceDoc(state.doc.lineAt(r.from).from, state.doc.lineAt(r.to).to), f = '`'.repeat(Math.max(3, ...[...text.matchAll(/`{3,}/g)].map((m) => m[0].length + 1)));
  const from = state.doc.lineAt(r.from).from;
  view.dispatch({ changes: { from, to: from + text.length, insert: `${f}\n${text}\n${f}` }, selection: { anchor: from + f.length }, userEvent: 'input' });
  view.focus();
  return true;
}
function link(view, url = '') {
  const { state } = view, r = state.selection.main;
  let { from, to } = r;
  if (r.empty) { const w = state.wordAt(r.head); if (w) ({ from, to } = w); }
  const text = state.sliceDoc(from, to), isUrl = /^https?:\/\/\S+$/.test(text), s = isUrl ? `[](${text})` : `[${text}](${url})`;
  const at = isUrl || !text ? from + 1 : from + s.length - 1 - (url ? -1 : 0);
  view.dispatch({ changes: { from, to, insert: s }, selection: { anchor: at }, userEvent: 'input', scrollIntoView: true });
  view.focus();
  return true;
}
function footnote(view) {
  const text = view.state.doc.toString();
  let n = 1;
  while (text.includes(`[^${n}]`)) n++;
  const r = view.state.selection.main, end = view.state.doc.length, tail = `${text.endsWith('\n\n') || !text ? '' : text.endsWith('\n') ? (/\n\[\^[^\]]+\]:[^\n]*\n$/.test(text) ? '' : '\n') : '\n\n'}[^${n}]: `;
  view.dispatch({ changes: [{ from: r.to, insert: `[^${n}]` }, { from: end, insert: tail }], selection: { anchor: end + `[^${n}]`.length + tail.length }, userEvent: 'input', scrollIntoView: true });
  view.focus();
  return true;
}
function clearMarks(view) {
  const { state } = view;
  view.dispatch(state.changeByRange((r) => {
    if (r.empty) return { range: r };
    const text = state.sliceDoc(r.from, r.to).replace(/(\*\*\*|\*\*|__|~~|==|`)(?=\S)([^\n]*?\S)\1/g, '$2').replace(/(^|[^\w*])([*_])(?=\S)([^\n]*?\S)\2(?![\w*])/g, '$1$3').replace(/<\/?(?:u|kbd|sub|sup|mark)>/gi, '').replace(/^(\s*)#{1,6}\s+/gm, '$1');
    return { changes: { from: r.from, to: r.to, insert: text }, range: range(r.from, r.from + text.length) };
  }), { userEvent: 'input' });
  view.focus();
  return true;
}
const two = (n) => String(n).padStart(2, '0');
export const dateText = (d = new Date()) => `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}`;
export const timeText = (d = new Date()) => `${two(d.getHours())}:${two(d.getMinutes())}`;
const box = (kind) => (v) => block(v, `> [!${kind}] \n> `, `> [!${kind}] \n> `.length);

/** name: [what it's called, a word or two about it, the sign on its button, what it does] */
export const COMMANDS = {
  h1: ['Heading 1', 'big title', 'H1', (v) => lines(v, (m) => m.trim() === '#', () => '# ')],
  h2: ['Heading 2', 'title', 'H2', (v) => lines(v, (m) => m.trim() === '##', () => '## ')],
  h3: ['Heading 3', 'small title', 'H3', (v) => lines(v, (m) => m.trim() === '###', () => '### ')],
  h4: ['Heading 4', 'smaller title', 'H4', (v) => lines(v, (m) => m.trim() === '####', () => '#### ')],
  text: ['Plain text', 'no heading, no list', '¶', (v) => lines(v, () => false, () => '')],
  bold: ['Bold', '', 'B', (v) => wrap(v, '**')],
  italic: ['Italic', '', 'I', (v) => wrap(v, '*')],
  strike: ['Struck out', '', 'S', (v) => wrap(v, '~~')],
  underline: ['Underlined', '', 'U', (v) => wrap(v, '<u>', '</u>')],
  highlight: ['Highlight', 'marked with colour', '▉', (v) => wrap(v, '==')],
  code: ['Code in a line', '', '<>', (v) => wrap(v, '`')],
  clear: ['Remove formatting', 'of the chosen text', '⌫', clearMarks],
  todo: ['To-do list', 'boxes to tick', '☑', (v) => lines(v, (m) => /\[[ xX]\]/.test(m), () => '- [ ] ')],
  bullet: ['List', 'with dots', '•', (v) => lines(v, (m) => /^[-*+]\s+$/.test(m), () => '- ')],
  numbered: ['Numbered list', '', '1.', (v) => lines(v, (m) => /^\d/.test(m), (i) => `${i + 1}. `)],
  quote: ['Quote', '', '❝', quote],
  table: ['Table', 'edited cell by cell', '▦', (v) => { const t = '| Column 1 | Column 2 | Column 3 |\n| --- | --- | --- |\n|  |  |  |\n|  |  |  |'; block(v, t, t.length); const p = v.state.selection.main.head; v.dispatch({ selection: { anchor: Math.min(v.state.doc.length, p + 1) } }); setTimeout(() => { const all = [...v.dom.querySelectorAll('.cm-tablebox')].filter((b) => v.posAtDOM(b) <= p); if (all.length) all[all.length - 1].go(0, 0); }, 60); return true; }],
  codeblock: ['Block of code', 'with colours', '{ }', fenced],
  link: ['Link', 'to a website', '🔗', (v, url) => link(v, url)],
  note: ['Link to a note', 'type its name', '[[ ]]', (v) => insert(v, '[[]]', 2)],
  picture: ['Picture', 'from this device', '🖼', () => false],
  file: ['File', 'attached to the note', '📎', () => false],
  rule: ['Line', 'between two parts', '―', (v) => block(v, '---\n')],
  info: ['Box: info', '', 'ℹ', box('info')],
  tip: ['Box: tip', '', '💡', box('tip')],
  warning: ['Box: careful', '', '⚠', box('warning')],
  danger: ['Box: danger', '', '⛔', box('danger')],
  success: ['Box: done', '', '✔', box('success')],
  details: ['Box that folds', 'opens with a click', '▸', (v) => block(v, '> [!note]- Title\n> ', [11, 16])],
  math: ['Formula', 'written in LaTeX', '∑', (v) => block(v, '$$\n\n$$', 3)],
  mathline: ['Formula in a line', '', '√x', (v) => wrap(v, '$')],
  diagram: ['Diagram', 'drawn from text (Mermaid)', '◇', (v) => { const t = '```mermaid\nflowchart LR\n  A[Start] --> B{Ready?}\n  B -- Yes --> C[Go]\n  B -- No --> A\n```'; return block(v, t, 11); }],
  footnote: ['Footnote', 'at the end of the note', 'x¹', footnote],
  date: ['Today’s date', '', '📅', (v) => insert(v, dateText())],
  time: ['The time now', '', '🕒', (v) => insert(v, timeText())],
};

/** What the cursor is in, so the buttons can show it. */
export function stateAt(state) {
  const on = new Set(), pos = state.selection.main.head, l = state.doc.lineAt(pos), pre = PRE.exec(l.text)[2] || '';
  const h = /^(#{1,6})\s/.exec(pre);
  if (h) on.add(`h${h[1].length}`); else if (/\[[ xX]\]/.test(pre)) on.add('todo'); else if (/^[-*+]/.test(pre)) on.add('bullet'); else if (/^\d/.test(pre)) on.add('numbered');
  if (/^\s*>/.test(l.text)) on.add('quote');
  const names = { StrongEmphasis: 'bold', Emphasis: 'italic', Strikethrough: 'strike', Highlight: 'highlight', InlineCode: 'code', Link: 'link', FencedCode: 'codeblock' };
  for (let n = syntaxTree(state).resolveInner(pos, -1); n; n = n.parent) if (names[n.name]) on.add(names[n.name]);
  return on;
}
