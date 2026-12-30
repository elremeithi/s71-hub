// Installed only on the enrolled hub's top-level Dashboard. No arbitrary notification payload.
(function (action, feedback, active) {
  if (window !== top || !['', '#/home', '#/app/raidpilot'].includes(location.hash)) return;
  window.rpStopDrill?.();
  const root = document.getElementById('main');
  if (!root) return;
  const observer = new MutationObserver(render);
  let original;
  function stop() {
    observer.disconnect();
    root.querySelectorAll('[data-rp-native-test],[data-rp-drill]').forEach(e=>e.remove());
    if (original) {
      original.hidden = false;
      original.style.removeProperty('display');
    }
    window.removeEventListener('hashchange', stop);
    delete window.rpStopDrill;
  }
  function button(label, code) {
    const b = document.createElement('button');
    b.type = 'button'; b.className = 'btn'; b.textContent = label;
    b.style.cssText = 'min-height:48px;margin:4px;white-space:normal';
    b.onclick = event => {
      if (event.isTrusted && !document.hidden) location.href = action + code;
    };
    return b;
  }
  function render() {
    const details = root.querySelector(':scope > section > div[role=alert] + details');
    if (details?.querySelector('summary')?.textContent.trim() !== 'Critical alerts') return;
    const browser = details.querySelector(':scope > button');
    if (!browser || details.querySelector('[data-rp-drill]')) return;
    // Only the native drill should be reachable inside this WebView.
    original = browser;
    browser.hidden = true;
    browser.style.display = 'none';
    const controls = document.createElement('div');
    controls.dataset.rpDrill = '1';
    controls.append(button('Test critical alert on this phone','test'),button('Android alert settings','settings'));
    const note = document.createElement('p');
    note.role = 'status';
    note.style.whiteSpace = 'pre-line';
    note.textContent = 'Local Android test only. Hub delivery is separate.\n' + feedback;
    controls.append(note);
    details.querySelector('summary').after(controls);
    if (active) {
      const row = document.createElement('div');
      row.dataset.rpNativeTest = '1'; row.role = 'alert';
      row.style.cssText = 'background:#671e19;color:white;padding:8px;border-radius:10px';
      row.append('TEST · No incident · Android ',button('Acknowledge test','ack'));
      details.before(row);
    }
  }
  root.querySelectorAll('[data-rp-native-test],[data-rp-drill]').forEach(e=>e.remove());
  window.rpStopDrill = stop;
  window.addEventListener('hashchange',stop);
  observer.observe(root,{childList:true,subtree:true});
  render();
})
