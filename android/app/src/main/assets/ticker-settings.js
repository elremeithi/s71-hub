// Android's device preference belongs in the real Settings grid. Never post it to the hub.
(function (action, enabled) {
  if (location.hash !== '#/settings' || window !== top) return;
  if (window.rpTickerSettings) window.rpTickerSettings();
  const root = document.querySelector('main');
  if (!root) return;
  const observer = new MutationObserver(render);
  function stop() {
    observer.disconnect();
    window.removeEventListener('hashchange', render);
    delete window.rpTickerSettings;
  }
  function render() {
    if (location.hash !== '#/settings') return stop();
    const grid = root.querySelector('[data-modes] ~ .svc-grid');
    if (!grid) return;
    const choice = root.querySelector('[data-modes] [data-choice="phone-ticker"]');
    // Keep the separate account-wide drawer preference as a text action.
    if (choice && !choice.closest('.setting').querySelector('[data-ticker-shortcut]')) {
      const label = choice.closest('label');
      label.style.display = 'none';
      const button = document.createElement('button');
      button.type = 'button';
      button.className = 'btn sm';
      button.dataset.tickerShortcut = '';
      button.textContent = choice.checked ? 'Hide shortcut' : 'Show shortcut';
      button.onclick = () => choice.click();
      label.after(button);
    }
    let row = grid.querySelector('[data-ticker-master]');
    if (!row) {
      row = document.createElement('div');
      row.className = 'setting';
      row.dataset.tickerMaster = '';
      row.innerHTML = '<div class="txt"><b>Crypto ticker</b><span></span></div><label class="switch"><input type="checkbox" aria-label="Enable crypto ticker"></label>';
      const icon = document.createElement('span');
      icon.style.color = 'var(--muted)';
      icon.setAttribute('aria-hidden', 'true');
      icon.innerHTML = '<svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M3 4v16h18M5 15l5-6 4 3 6-7"/></svg>';
      row.prepend(icon);
      row.querySelector('label').style.cssText = 'min-height:48px;min-width:48px;justify-content:center';
      grid.append(row);
    }
    const input = row.querySelector('input');
    const visible = !choice || choice.checked;
    input.checked = enabled;
    input.disabled = !visible && !enabled;
    const note = visible ? 'Online · This phone' : 'Shortcut hidden · Choose Cloud, All or show the shortcut';
    if (row.querySelector('.txt span').textContent !== note) row.querySelector('.txt span').textContent = note;
    input.onclick = event => {
      event.preventDefault();
      if (!event.isTrusted || location.hash !== '#/settings' || (!enabled && !visible)) return;
      location.href = action + (enabled ? 'off' : 'on');
    };
  }
  window.rpTickerSettings = stop;
  window.addEventListener('hashchange', render);
  observer.observe(root, {childList:true, subtree:true});
  render();
})
