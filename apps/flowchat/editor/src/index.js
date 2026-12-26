// The editor of the Notes page: one object with the few things the page needs.
import { Annotation, Compartment, EditorSelection, EditorState, Prec, Transaction } from '@codemirror/state';
import { EditorView, drawSelection, dropCursor, highlightActiveLine, highlightSpecialChars, keymap, placeholder, rectangularSelection } from '@codemirror/view';
import { defaultKeymap, history, historyKeymap, indentLess, indentMore, redo, undo } from '@codemirror/commands';
import { bracketMatching, codeFolding, foldGutter, foldKeymap, indentOnInput, indentUnit, syntaxHighlighting, syntaxTree } from '@codemirror/language';
import { insertNewlineContinueMarkupCommand, markdown, markdownKeymap, markdownLanguage } from '@codemirror/lang-markdown';
import { languages } from '@codemirror/language-data';
import { closeSearchPanel, findNext, highlightSelectionMatches, openSearchPanel, search, searchKeymap, SearchQuery, setSearchQuery } from '@codemirror/search';
import { acceptCompletion, autocompletion, closeBrackets, closeBracketsKeymap, completionKeymap, startCompletion } from '@codemirror/autocomplete';
import { names, noteSyntax, outline, plain } from './syntax.js';
import { hostOf, live, redraw, source } from './preview.js';
import { COMMANDS, block, dateText, insert, leaveList, stateAt, timeText, wrap } from './commands.js';
import { EMOJI } from './emoji.js';
import { fromHtml } from './paste.js';
import { finish, render } from './render.js';

export { COMMANDS, EMOJI, dateText, finish, outline, plain, render, timeText };
const remote = Annotation.define();
const KEYS = { bold: 'Mod-b', italic: 'Mod-i', underline: 'Mod-u', link: 'Mod-k', code: 'Mod-e', strike: 'Mod-Shift-x', highlight: 'Mod-Shift-h', todo: 'Mod-Shift-9', bullet: 'Mod-Shift-8', numbered: 'Mod-Shift-7', quote: 'Mod-Shift-.', codeblock: 'Mod-Alt-c', h1: 'Mod-Alt-1', h2: 'Mod-Alt-2', h3: 'Mod-Alt-3', h4: 'Mod-Alt-4', text: 'Mod-Alt-0', clear: 'Mod-\\' };
const mac = /Mac|iPhone|iPad/.test(navigator.platform || '');
export const keyText = (name) => (KEYS[name] || '').replace('Mod', mac ? '⌘' : 'Ctrl').replace('Shift', mac ? '⇧' : 'Shift').replace('Alt', mac ? '⌥' : 'Alt').replace(/-(?=.)/g, mac ? '' : '+').replace(/([a-z])$/, (c) => c.toUpperCase());

/**
 * host: { url(src), knows(name), dark(), click(event), zoom(img), files(list) -> [markdown], pick(kind),
 *         notes() -> [{t, f, p}], tags() -> [tag], change(), cursor() }
 */
export function createEditor(parent, host) {
  const mode = new Compartment(), lock = new Compartment(), wide = new Compartment();
  let view = null, looks = 'live', fixed = false;
  const places = new Set(); // where an upload will go, moved along while somebody types on
  host.undo = (v, again) => (again ? redo : undo)(v);

  const run = (name, arg) => {
    if (fixed || !COMMANDS[name]) return false;
    if (name === 'picture' || name === 'file') { host.pick(name === 'picture' ? 'image' : 'any'); return true; }
    return COMMANDS[name][3](view, arg);
  };
  // ---------- what is offered while typing ----------
  const inCode = (c) => { for (let n = syntaxTree(c.state).resolveInner(c.pos, -1); n; n = n.parent) if (/^(FencedCode|CodeBlock|InlineCode|InlineMath|BlockMath|URL)$/.test(n.name)) return true; return false; };
  const take = (name) => (v, _, from, to) => { v.dispatch({ changes: { from, to }, userEvent: 'delete' }); run(name); };
  function offer(c) {
    if (inCode(c)) return null;
    const l = c.state.doc.lineAt(c.pos), before = l.text.slice(0, c.pos - l.from);
    let m = /(?:^|\s)\/([\p{L}\d ]{0,20})$/u.exec(before);
    if (m && !/ {2}| $/.test(m[1])) {
      return { from: c.pos - m[1].length - 1, filter: false, options: rank(m[1], Object.entries(COMMANDS).map(([k, x]) => ({ label: x[0], detail: x[1], sign: x[2], words: `${x[0]} ${x[1]} ${k}`, apply: take(k) }))) };
    }
    m = /\[\[([^\][\n|]{0,80})$/.exec(before);
    if (m) {
      const from = c.pos - m[1].length, end = c.state.sliceDoc(c.pos, c.pos + 2) === ']]' ? 2 : 0, all = host.notes(), twice = new Map();
      for (const n of all) twice.set(n.t.toLowerCase(), (twice.get(n.t.toLowerCase()) || 0) + 1);
      return { from, filter: false, options: rank(m[1], all.map((n) => { const link = twice.get(n.t.toLowerCase()) > 1 && n.f ? `${n.f}/${n.t}` : n.t; return { label: n.t, detail: n.f, words: `${n.t} ${n.f}`, sign: '', apply: (v, _, a, b) => v.dispatch({ changes: { from: a, to: b + end, insert: `${link}]]` }, selection: { anchor: a + link.length + 2 }, userEvent: 'input.complete' }) }; })) };
    }
    m = /(?:^|[\s(,;])#([\p{L}\p{M}\p{N}_/-]{1,60})$/u.exec(before);
    if (m) return { from: c.pos - m[1].length, filter: false, options: rank(m[1], host.tags().map((t) => ({ label: t, words: t, sign: '#' }))) };
    m = /(?:^|\s):([a-z][a-z ]{1,20})$/i.exec(before);
    if (m) return { from: c.pos - m[1].length - 1, filter: false, options: rank(m[1], EMOJI.map(([e, w]) => ({ label: w.split(' ').slice(0, 2).join(' '), words: w, sign: e, apply: e }))) };
    return null;
  }
  const rank = (q, list) => {
    const w = q.toLowerCase().trim();
    if (!w) return list.slice(0, 200);
    const score = (o) => { const s = o.words.toLowerCase(); return s.startsWith(w) ? 0 : s.includes(` ${w}`) ? 1 : s.includes(w) ? 2 : 9; };
    return list.map((o, i) => [score(o), i, o]).filter((x) => x[0] < 9).sort((a, b) => a[0] - b[0] || a[1] - b[1]).slice(0, 60).map((x) => x[2]);
  };

  // ---------- files and pasted text ----------
  async function addFiles(list, pos) {
    if (fixed || !list.length) return;
    const at = { pos: pos === undefined ? view.state.selection.main.head : pos };
    places.add(at);
    try {
      const made = await host.files([...list]);
      if (!made.length || !places.has(at)) return;
      const text = made.join('\n'), l = view.state.doc.lineAt(at.pos), lead = made.length > 1 && l.text.trim() ? '\n' : '';
      view.dispatch({ changes: { from: at.pos, insert: lead + text }, selection: { anchor: at.pos + lead.length + text.length }, userEvent: 'input.paste', scrollIntoView: true });
    } finally { places.delete(at); }
  }
  const drops = EditorView.domEventHandlers({
    paste(e, v) {
      const d = e.clipboardData;
      if (!d || fixed) return false;
      const html = d.getData('text/html'), text = d.getData('text/plain');
      if (d.files.length && !(html && text.trim())) { e.preventDefault(); addFiles(d.files); return true; }
      if (!html || /vscode-|data-pm-slice|class="cm-/.test(html.slice(0, 3000)) && !/<(ul|ol|table|h[1-6])\b/i.test(html)) return false;
      if (inCode({ state: v.state, pos: v.state.selection.main.head })) return false;
      const md = fromHtml(html);
      if (!md) return false;
      e.preventDefault();
      // headings, lists and tables need lines of their own
      const r = v.state.selection.main, own = md.includes('\n') || /^(#{1,6} |[-*+>|] ?|\d+[.)] |```)/.test(md);
      const before = v.state.sliceDoc(v.state.doc.lineAt(r.from).from, r.from).trim(), after = v.state.sliceDoc(r.to, v.state.doc.lineAt(r.to).to).trim();
      v.dispatch(v.state.replaceSelection((own && before ? '\n\n' : '') + md + (own && after ? '\n\n' : '')), { userEvent: 'input.paste', scrollIntoView: true });
      return true;
    },
    drop(e, v) {
      if (!e.dataTransfer || !e.dataTransfer.files.length || fixed) return false;
      e.preventDefault();
      addFiles(e.dataTransfer.files, v.posAtCoords({ x: e.clientX, y: e.clientY }) ?? undefined);
      return true;
    },
  });

  const tab = (v) => { // in a list it goes deeper, elsewhere it's a space to the next stop
    const l = v.state.doc.lineAt(v.state.selection.main.head);
    if (!v.state.selection.main.empty || /^\s*(?:[-*+]|\d{1,9}[.)])\s/.test(l.text)) return indentMore(v);
    return insert(v, '    ');
  };
  const extensions = [
    hostOf.of(host),
    markdown({ base: markdownLanguage, codeLanguages: languages, extensions: noteSyntax, completeHTMLTags: false, addKeymap: false, pasteURLAsLink: true }),
    syntaxHighlighting(names),
    history(), drawSelection(), dropCursor(), rectangularSelection(), highlightSpecialChars(), highlightActiveLine(), highlightSelectionMatches({ minSelectionLength: 3 }),
    indentOnInput(), indentUnit.of('    '), bracketMatching(), closeBrackets(), codeFolding({ placeholderText: '…' }), foldGutter({ openText: '⌄', closedText: '›' }),
    EditorView.lineWrapping, EditorView.perLineTextDirection.of(true), EditorState.allowMultipleSelections.of(true), EditorState.tabSize.of(4),
    search({ top: true }), EditorState.phrases.of({ Find: 'Find in this note', Replace: 'Put in its place', next: 'Next', previous: 'Previous', all: 'Choose all', 'match case': 'Same capitals', regexp: 'Pattern', 'by word': 'Whole words', replace: 'Replace', 'replace all': 'Replace all', close: 'Close' }), autocompletion({ override: [offer], icons: false, maxRenderedOptions: 60, addToOptions: [{ render: (o) => { const s = document.createElement('span'); s.className = 'sign'; s.textContent = o.sign || ''; return s; }, position: 20 }] }),
    EditorView.contentAttributes.of({ spellcheck: 'true', autocorrect: 'on', autocapitalize: 'sentences', 'aria-label': 'Text of the note' }),
    placeholder('Write here. Type / for headings, lists, tables, pictures and more.'),
    mode.of(live), lock.of([]), wide.of([]), drops,
    Prec.high(keymap.of([
      ...Object.entries(KEYS).map(([name, key]) => ({ key, run: () => run(name), preventDefault: true })),
      { key: 'Tab', run: (v) => acceptCompletion(v) || tab(v), shift: indentLess },
      { key: 'Enter', run: leaveList },
      { key: 'Enter', run: insertNewlineContinueMarkupCommand({ nonTightLists: false }) },
      { key: 'Mod-Enter', run: () => { const l = view.state.doc.lineAt(view.state.selection.main.head), m = /^(\s*(?:>\s*)*(?:[-*+]|\d{1,9}[.)])\s+\[)([ xX])\]/.exec(l.text); if (!m) return run('todo'); view.dispatch({ changes: { from: l.from + m[1].length, to: l.from + m[1].length + 1, insert: m[2] === ' ' ? 'x' : ' ' } }); return true; } },
    ])),
    keymap.of([...closeBracketsKeymap, ...markdownKeymap, ...defaultKeymap, ...searchKeymap, ...historyKeymap, ...foldKeymap, ...completionKeymap]),
    EditorView.updateListener.of((u) => {
      if (u.docChanged) {
        for (const p of places) p.pos = u.changes.mapPos(p.pos, 1);
        if (!u.transactions.some((t) => t.annotation(remote))) host.change();
      }
      if (u.docChanged || u.selectionSet || u.focusChanged) host.cursor();
    }),
  ];
  const stateFor = (doc) => EditorState.create({ doc, extensions });
  view = new EditorView({ state: stateFor(''), parent });
  const dress = () => view.dispatch({ effects: [mode.reconfigure(looks === 'live' ? live : source), lock.reconfigure(fixed ? [EditorState.readOnly.of(true), EditorView.editable.of(false)] : [])] });

  return {
    view, run, addFiles, block: (text, at) => block(view, text, at), insert: (text, at) => insert(view, text, at), wrap: (a, b) => wrap(view, a, b),
    text: () => view.state.doc.toString(),
    /** Another note. */
    open(text, readOnly) { places.clear(); fixed = !!readOnly; view.setState(stateFor(text)); dress(); view.scrollDOM.scrollTop = 0; },
    /** The same note, changed elsewhere: only what differs is changed, so the cursor stays where it was. */
    merge(text) {
      const was = view.state.doc.toString();
      if (was === text) return;
      let a = 0, b = 0;
      while (a < was.length && a < text.length && was[a] === text[a]) a++;
      while (b < was.length - a && b < text.length - a && was[was.length - 1 - b] === text[text.length - 1 - b]) b++;
      view.dispatch({ changes: { from: a, to: was.length - b, insert: text.slice(a, text.length - b) }, annotations: [remote.of(true), Transaction.addToHistory.of(false)] });
    },
    /** Something the person did elsewhere on the page: like typing it, with undo. */
    replace(text) { view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: text }, userEvent: 'input' }); },
    look(name) { looks = name; dress(); },
    lock(on) { if (fixed !== on) { fixed = on; dress(); } },
    redraw() { view.dispatch({ effects: redraw.of(null) }); },
    focus: () => view.focus(),
    active: () => stateAt(view.state),
    chosen: () => view.state.selection.ranges.map((r) => view.state.sliceDoc(r.from, r.to)).join('\n'),
    line: () => view.state.doc.lineAt(view.state.selection.main.head).number - 1,
    goLine(n, focus = true) {
      const l = view.state.doc.line(Math.max(1, Math.min(view.state.doc.lines, n + 1)));
      view.dispatch({ selection: EditorSelection.cursor(l.to), effects: EditorView.scrollIntoView(l.from, { y: 'start', yMargin: 24 }) });
      if (focus) view.focus();
    },
    /** The first line on the screen, and how far into it: to scroll the other side along. */
    top() { const b = view.lineBlockAtHeight(view.scrollDOM.scrollTop); return view.state.doc.lineAt(b.from).number - 1 + (b.height ? (view.scrollDOM.scrollTop - b.top) / b.height : 0); },
    toTop(line) { const n = Math.max(1, Math.min(view.state.doc.lines, Math.floor(line) + 1)), b = view.lineBlockAt(view.state.doc.line(n).from); view.scrollDOM.scrollTop = b.top + (line - Math.floor(line)) * b.height; },
    find(text) { openSearchPanel(view); if (text) { view.dispatch({ effects: setSearchQuery.of(new SearchQuery({ search: text })) }); findNext(view); } },
    closeFind: () => closeSearchPanel(view),
    suggest: () => startCompletion(view),
    undo: () => { undo(view); view.focus(); }, redo: () => { redo(view); view.focus(); },
    fromHtml,
  };
}
