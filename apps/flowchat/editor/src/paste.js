// Text copied from a web page, Word or Nextcloud comes with its looks; here they become Markdown.
import TurndownService from 'turndown';
import DOMPurify from 'dompurify';

let td = null;
function service() {
  if (td) return td;
  td = new TurndownService({ headingStyle: 'atx', hr: '---', bulletListMarker: '-', codeBlockStyle: 'fenced', emDelimiter: '*' });
  td.addRule('strike', { filter: ['del', 's', 'strike'], replacement: (c) => (c.trim() ? `~~${c}~~` : c) });
  td.addRule('mark', { filter: ['mark'], replacement: (c) => (c.trim() ? `==${c}==` : c) });
  td.addRule('under', { filter: ['u'], replacement: (c) => (c.trim() ? `<u>${c}</u>` : c) });
  td.addRule('item', {
    filter: 'li',
    replacement(content, node) {
      const list = node.parentNode, i = [...list.children].indexOf(node), box = node.querySelector(':scope > input[type="checkbox"], :scope > label > input[type="checkbox"], :scope > p > input[type="checkbox"]');
      const mark = list.nodeName === 'OL' ? `${(Number(list.getAttribute('start')) || 1) + i}. ` : '- ';
      const done = box ? box.checked || box.hasAttribute('checked') : node.getAttribute('data-checked') === 'true', todo = box || node.hasAttribute('data-checked');
      return mark + (todo ? `[${done ? 'x' : ' '}] ` : '') + content.trim().replace(/\n{2,}/g, '\n').replace(/\n/g, `\n${' '.repeat(mark.length)}`) + (node.nextElementSibling ? '\n' : '');
    },
  });
  td.addRule('table', {
    filter: (n) => n.nodeName === 'TABLE' && n.rows.length > 0 && !n.querySelector('table'),
    replacement(_, node) {
      const rows = [...node.rows].map((r) => [...r.cells].map((c) => td.turndown(c.innerHTML || ' ').replace(/\\?\|/g, '\\|').replace(/\s*\n\s*/g, '<br>').trim()));
      const n = Math.max(...rows.map((r) => r.length));
      if (n < 2 && rows.length < 2) return `\n\n${rows.flat().join(' ')}\n\n`;
      const line = (r) => `| ${Array.from({ length: n }, (__, i) => r[i] || '').join(' | ')} |`;
      return `\n\n${[line(rows[0]), `|${' --- |'.repeat(n)}`, ...rows.slice(1).map(line)].join('\n')}\n\n`;
    },
  });
  td.addRule('picture', { filter: 'img', replacement: (_, n) => { const s = n.getAttribute('src') || ''; return /^https?:/i.test(s) ? `![${(n.alt || '').replace(/[[\]\n]/g, ' ')}](${s.replace(/[()\s]/g, encodeURIComponent)})` : n.alt || ''; } });
  td.remove(['style', 'script', 'title', 'head', 'meta', 'link', 'noscript']);
  return td;
}
/** The Markdown of copied HTML; '' when it has no looks worth keeping. */
export function fromHtml(html) {
  if (html.length > 3e6) return '';
  const box = DOMPurify.sanitize(html.replace(/<!--(?:Start|End)Fragment-->/g, ''), { RETURN_DOM_FRAGMENT: true, ADD_ATTR: ['data-checked'], FORBID_TAGS: ['style'], ADD_TAGS: ['input'] });
  const div = document.createElement('div');
  div.append(box);
  // Google Docs wraps all of it in one <b> that isn't bold
  for (const b of div.querySelectorAll('b[style*="font-weight:normal"], b[style*="font-weight: normal"]')) b.replaceWith(...b.childNodes);
  if (!div.querySelector('h1,h2,h3,h4,h5,h6,b,strong,i,em,a[href],ul,ol,table,blockquote,pre,code,del,s,mark,u,img,hr')) return '';
  return service().turndown(div).replace(/\u00a0/g, ' ').replace(/[ \t]+$/gm, '').replace(/\n{3,}/g, '\n\n').trim();
}
