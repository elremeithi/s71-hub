// Tables: shown as a table and edited in place, cell by cell. What is typed goes into the note's
// text at once, so undo, saving and the other views see it like any other change.
import { WidgetType } from '@codemirror/view';
import { renderInline, finish } from './render.js';

const cellsOf = (line) => {
  const out = [];
  let cur = '', s = line.trim();
  if (s.startsWith('|')) s = s.slice(1);
  for (let i = 0; i < s.length; i++) {
    if (s[i] === '\\' && i + 1 < s.length) { cur += s[i] + s[++i]; continue; }
    if (s[i] === '|') { out.push(cur.trim()); cur = ''; continue; }
    cur += s[i];
  }
  if (cur.trim() || !s.endsWith('|')) out.push(cur.trim());
  return out;
};
/** {align: ['', 'left', …], rows: [[cell, …], …]}; the first row is the head. */
export function readTable(src) {
  const lines = src.split('\n').filter((l) => l.trim());
  const align = cellsOf(lines[1] || '').map((c) => (/^:-*:$/.test(c) ? 'center' : /-:$/.test(c) ? 'right' : /^:-/.test(c) ? 'left' : ''));
  const rows = [lines[0], ...lines.slice(2)].map(cellsOf), n = Math.max(rows[0].length, 1);
  return { align: Array.from({ length: n }, (_, i) => align[i] || ''), rows: rows.map((r) => Array.from({ length: n }, (_, i) => r[i] || '')) };
}
export function writeTable({ align, rows }) {
  const wide = align.map((_, i) => Math.min(40, Math.max(3, ...rows.map((r) => [...r[i]].length))));
  const line = (r) => '| ' + r.map((c, i) => c + ' '.repeat(Math.max(0, wide[i] - [...c].length))).join(' | ') + ' |';
  const rule = '| ' + align.map((a, i) => (a === 'left' || a === 'center' ? ':' : '-') + '-'.repeat(wide[i] - 2) + (a === 'right' || a === 'center' ? ':' : '-')).join(' | ') + ' |';
  return [line(rows[0]), rule, ...rows.slice(1).map(line)].join('\n');
}
// In a cell a | is written \| and a new line <br>.
const shown = (c) => c.replace(/\\\|/g, '|').replace(/<br\s*\/?>/gi, '\n');
const kept = (c) => c.replace(/\r/g, '').replace(/\n+$/, '').replace(/(\\*)\|/g, (_, b) => (b.length % 2 ? b + '|' : b + '\\|')).replace(/\n/g, '<br>').trim();

const el = (tag, cls, text) => { const e = document.createElement(tag); if (cls) e.className = cls; if (text) e.textContent = text; return e; };
const plainOnly = (() => { const e = el('div'); try { e.contentEditable = 'plaintext-only'; return e.contentEditable === 'plaintext-only'; } catch { return false; } })();
const TOOLS = [
  ['row', 'Add a row below', '＋ Row'], ['col', 'Add a column to the right', '＋ Column'], ['norow', 'Delete this row', '－ Row'], ['nocol', 'Delete this column', '－ Column'],
  ['left', 'Left', '⇤'], ['center', 'Centre', '⇔'], ['right', 'Right', '⇥'], ['source', 'Edit the table as text', '⌨'], ['drop', 'Delete the table', '✕'],
];

export class TableWidget extends WidgetType {
  constructor(src, host, readOnly) { super(); this.src = src; this.host = host; this.readOnly = readOnly; }
  eq(o) { return o.src === this.src && o.readOnly === this.readOnly; }
  get estimatedHeight() { return 34 * (this.src.split('\n').length - 1) + 12; }
  ignoreEvent() { return true; }
  toDOM(view) {
    const box = el('div', 'cm-tablebox');
    box.contentEditable = 'false';
    const tools = el('div', 'cm-tabletools');
    for (const [what, title, label] of TOOLS) { const b = el('button', '', label); b.type = 'button'; b.title = title; b.dataset.do = what; tools.append(b); }
    const table = el('table');
    const scroll = el('div', 'scroll');
    scroll.append(table);
    box.append(tools, scroll);
    box.ui = { view, at: null };
    this.fill(box);
    this.listen(box, view);
    return box;
  }
  updateDOM(box, view) {
    if (!box.ui) return false;
    box.ui.view = view;
    this.fill(box);
    return true;
  }
  fill(box) {
    const t = readTable(this.src), table = box.querySelector('table');
    box.w = this;
    box.data = t;
    box.classList.toggle('fixed', this.readOnly);
    while (table.rows.length > t.rows.length) table.deleteRow(-1);
    t.rows.forEach((r, y) => {
      const tr = table.rows[y] || table.insertRow();
      while (tr.cells.length > r.length) tr.lastElementChild.remove();
      r.forEach((src, x) => {
        let c = tr.cells[x];
        if (!c) { c = el(y ? 'td' : 'th'); c.dir = 'auto'; tr.append(c); if (!this.readOnly) { c.contentEditable = plainOnly ? 'plaintext-only' : 'true'; c.spellcheck = true; } }
        c.style.textAlign = t.align[x] || '';
        if (document.activeElement === c || c.src === src) return;
        this.show(c, src);
      });
    });
  }
  show(c, src) {
    c.src = src;
    const made = renderInline(src, this.host);
    c.replaceChildren(...made.childNodes);
    finish(c, this.host.dark());
  }
  listen(box, view) {
    const table = box.querySelector('table');
    const cell = (e) => { const c = e.target.closest && e.target.closest('td,th'); return c && table.contains(c) ? c : null; };
    const where = (c) => [c.parentNode.rowIndex, c.cellIndex];
    // the whole table is written anew from what is on the screen
    const put = (change) => {
      const t = { align: [...box.data.align], rows: box.data.rows.map((r) => [...r]) };
      if (change(t) === false) return;
      const from = view.posAtDOM(box), src = writeTable(t), was = box.w.src;
      if (view.state.sliceDoc(from, from + was.length) !== was || src === was) return;
      view.dispatch({ changes: { from, to: from + was.length, insert: src }, userEvent: 'input.table' });
    };
    const go = (y, x) => {
      const r = table.rows[y], c = r && r.cells[x];
      if (!c) return;
      c.focus();
      const s = getSelection(), g = document.createRange();
      g.selectNodeContents(c);
      s.removeAllRanges(); s.addRange(g);
    };
    box.go = go;
    if (this.readOnly) { box.addEventListener('click', (e) => this.host.click(e)); return; }
    table.addEventListener('focusin', (e) => {
      const c = cell(e);
      if (!c) return;
      box.ui.at = where(c);
      box.classList.add('on');
      box.classList.toggle('low', box.getBoundingClientRect().top - view.scrollDOM.getBoundingClientRect().top < 40); // no room above it
      if (c.dataset.raw !== '1') { c.dataset.raw = '1'; const [y, x] = where(c), src = shown(box.data.rows[y][x]); if (c.textContent !== src || c.firstElementChild) c.textContent = src; }
    });
    table.addEventListener('focusout', (e) => {
      const c = cell(e);
      if (!c) return;
      delete c.dataset.raw;
      const [y, x] = where(c);
      if (box.data.rows[y]) this.show(c, box.data.rows[y][x] ?? '');
      setTimeout(() => { if (!box.contains(document.activeElement)) box.classList.remove('on'); });
    });
    const typed = (c) => { const [y, x] = where(c); put((t) => { t.rows[y][x] = kept(c.innerText.replace(/\u00a0/g, ' ')); }); };
    table.addEventListener('input', (e) => { const c = cell(e); if (c && !e.isComposing) typed(c); });
    table.addEventListener('compositionend', (e) => { const c = cell(e); if (c) typed(c); });
    table.addEventListener('paste', (e) => {
      const c = cell(e);
      if (!c) return;
      const text = e.clipboardData.getData('text/plain').replace(/\r/g, '');
      const grid = text.replace(/\n$/, '').split('\n').map((l) => l.split('\t'));
      e.preventDefault();
      if (grid.length < 2 && grid[0].length < 2) { document.execCommand('insertText', false, text); return; }
      const [y, x] = where(c); // cells copied from a spreadsheet go into cells
      c.blur();
      put((t) => {
        while (t.align.length < x + Math.max(...grid.map((r) => r.length)) && t.align.length < 60) { t.align.push(''); t.rows.forEach((r) => r.push('')); }
        while (t.rows.length < y + grid.length) t.rows.push(t.align.map(() => ''));
        grid.forEach((r, j) => r.forEach((v, i) => { if (x + i < t.align.length) t.rows[y + j][x + i] = kept(v); }));
      });
    });
    table.addEventListener('keydown', (e) => {
      const c = cell(e);
      if (!c || e.isComposing) return;
      const [y, x] = where(c), n = box.data.align.length, m = box.data.rows.length;
      const stop = () => { e.preventDefault(); e.stopPropagation(); };
      if (e.key === 'Tab') {
        stop();
        if (e.shiftKey) { if (x || y) go(x ? y : y - 1, x ? x - 1 : n - 1); return; }
        if (x === n - 1 && y === m - 1) put((t) => { t.rows.push(t.align.map(() => '')); });
        go(x === n - 1 ? y + 1 : y, x === n - 1 ? 0 : x + 1);
      } else if (e.key === 'Enter' && !e.shiftKey) {
        stop();
        if (y === m - 1) put((t) => { t.rows.push(t.align.map(() => '')); });
        go(y + 1, x);
      } else if (e.key === 'ArrowDown' && y < m - 1 && !e.shiftKey) { stop(); go(y + 1, x); } else if (e.key === 'ArrowUp' && y > 0 && !e.shiftKey) { stop(); go(y - 1, x); } else if (e.key === 'Escape' || (e.key === 'ArrowDown' && y === m - 1) || (e.key === 'ArrowUp' && y === 0)) {
        stop();
        const from = view.posAtDOM(box), up = e.key === 'ArrowUp', pos = up ? Math.max(0, from - 1) : Math.min(view.state.doc.length, from + box.w.src.length + 1);
        c.blur(); view.focus();
        view.dispatch({ selection: { anchor: pos }, scrollIntoView: true });
      } else if ((e.ctrlKey || e.metaKey) && !e.altKey && /^[zy]$/i.test(e.key)) {
        stop(); c.blur(); view.focus();
        this.host.undo(view, e.key.toLowerCase() === 'y' || e.shiftKey);
      } else e.stopPropagation();
    });
    table.addEventListener('mousedown', (e) => { if (e.target.closest('a') && !e.target.closest('[data-raw]')) { e.preventDefault(); this.host.click(e); } });
    table.addEventListener('click', (e) => { if (e.target.closest('a')) e.preventDefault(); });
    const tools = box.querySelector('.cm-tabletools');
    tools.addEventListener('mousedown', (e) => e.preventDefault()); // the cell stays the one in use
    tools.addEventListener('click', (e) => {
      const what = e.target.dataset.do, [y, x] = box.ui.at || [0, 0];
      if (!what) return;
      if (document.activeElement && box.contains(document.activeElement)) document.activeElement.blur();
      const from = view.posAtDOM(box);
      if (what === 'source') { view.focus(); view.dispatch({ selection: { anchor: from + 1 } }); return; }
      if (what === 'drop') { view.focus(); view.dispatch({ changes: { from, to: Math.min(view.state.doc.length, from + box.w.src.length + 1) } }); return; }
      put((t) => {
        if (what === 'row') t.rows.splice(y + 1, 0, t.align.map(() => ''));
        else if (what === 'col') { t.align.splice(x + 1, 0, ''); t.rows.forEach((r) => r.splice(x + 1, 0, '')); } else if (what === 'norow') { if (!y || t.rows.length < 2) return false; t.rows.splice(y, 1); } else if (what === 'nocol') { if (t.align.length < 2) return false; t.align.splice(x, 1); t.rows.forEach((r) => r.splice(x, 1)); } else t.align[x] = t.align[x] === what ? '' : what;
        return true;
      });
      go(Math.min(box.data.rows.length - 1, what === 'row' ? y + 1 : y), Math.min(box.data.align.length - 1, what === 'col' ? x + 1 : x));
    });
  }
}
