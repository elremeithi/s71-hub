// Says whether the cursor is in a text field, so that a tablet's keyboard can open by itself.
'use strict';
let was = false;
function look() {
  let e = document.activeElement;
  while (e?.shadowRoot?.activeElement) e = e.shadowRoot.activeElement;
  const typing = document.hasFocus() && !!e && (e.isContentEditable || document.designMode === 'on'
    || (e.localName === 'textarea' && !e.readOnly)
    || (e.localName === 'input' && !e.readOnly && /^(text|search|email|url|tel|password|number|date|time|month|week|datetime-local)$/.test(e.type)));
  if (typing !== was) browser.runtime.sendMessage({ typing: was = typing });
}
for (const type of ['focusin', 'focusout']) document.addEventListener(type, () => setTimeout(look), true);
for (const type of ['focus', 'blur']) window.addEventListener(type, () => setTimeout(look));
look();

// F6 would take the keyboard to the address bar, which isn't shown.
window.addEventListener('keydown', (e) => { if (e.key === 'F6') e.preventDefault(); }, true);
