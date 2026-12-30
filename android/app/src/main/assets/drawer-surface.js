function drawerSurface(el) {
  if (!el || !el.closest('main') || document.querySelector('dialog[open], [aria-modal="true"], .backdrop, .modal:not([hidden])') ||
      window.visualViewport?.scale > 1.01 || !window.getSelection()?.isCollapsed) return false;
  const blocked = 'input, textarea, select, option, label, button, a, audio, video, iframe, canvas, object, embed, [contenteditable], [draggable=true], [role=slider], [role=scrollbar], [role=textbox], [role=spinbutton], [role=button], [role=switch], [role=application], [role=dialog], .leaflet-container, .tl-mapbox, .maplibregl-map, .mapboxgl-map, .CodeMirror, .monaco-editor, [data-no-drawer]';
  if (el.closest(blocked) || document.activeElement?.closest('input, textarea, select, [contenteditable], [role=textbox]')) return false;
  for (let node = el; node; node = node.parentElement) {
    const css = getComputedStyle(node);
    if (node.isContentEditable || css.touchAction === 'none' || css.touchAction.includes('pan-x') ||
        (node.scrollWidth > node.clientWidth + 1 && /auto|scroll/.test(css.overflowX))) return false;
  }
  return true;
}
