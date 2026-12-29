// Loaded by HubWeb on the configured hub only. The dashboard can be framed or direct.
(function (channel) {
  if (window.__rpActivityCopy) return;
  window.__rpActivityCopy = true;
  const send = window.prompt.bind(window);
  const seen = new WeakSet();
  function attach(doc) {
    if (!doc || seen.has(doc) || !/^\/app\/raidpilot\/?$/.test(doc.location.pathname)) return;
    seen.add(doc);
    function decorate() {
      for (const row of doc.querySelectorAll('#v-activity .act-row')) {
        const old = row.querySelector('.act-copy');
        if (old && old.hasAttribute('data-rp-native')) continue;
        const title = row.querySelector('.grow > .title');
        const sub = row.querySelector('.grow > .muted.small');
        if (!title || !sub) continue;
        const button = doc.createElement('button');
        button.type = 'button';
        button.className = 'icon-btn act-copy';
        button.setAttribute('data-rp-native', '');
        button.setAttribute('aria-label', 'Copy activity for ' + title.textContent.slice(0,80));
        button.title = 'Copy activity';
        Object.assign(button.style, {alignSelf:'flex-start',flex:'0 0 56px',width:'56px',height:'56px',
          display:'grid',placeItems:'center',padding:'0',background:'var(--unraid-orange, #ff8c2f)',color:'var(--accent-ink, #1a1200)',touchAction:'manipulation'});
        button.innerHTML = '<svg aria-hidden="true" width="28" height="28" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"><rect x="8" y="8" width="13" height="13" rx="2"/><path d="M15 5V4a1 1 0 0 0-1-1H5a2 2 0 0 0-2 2v9a1 1 0 0 0 1 1h1"/></svg>';
        button.addEventListener('click', function (event) {
          event.stopPropagation();
          if (!event.isTrusted || !button.isConnected || !button.getClientRects().length) return;
          send(channel, JSON.stringify([title.innerText.slice(0,160), sub.innerText.slice(0,1000)]));
        });
        if (old) old.replaceWith(button); else row.appendChild(button);
      }
    }
    new MutationObserver(decorate).observe(doc.documentElement,{childList:true,subtree:true});
    decorate();
  }
  function frame(f) {
    if (f && f.matches && f.matches('iframe.frame[title="raidpilot"]') && !f.classList.contains('hidden')) {
      try { attach(f.contentDocument); } catch (_) {}
    }
  }
  if (location.pathname === '/') {
    document.addEventListener('load', e => frame(e.target), true);
    document.querySelectorAll('iframe.frame[title="raidpilot"]').forEach(frame);
    new MutationObserver(() => frame(document.querySelector('iframe.frame[title="raidpilot"]')))
      .observe(document.documentElement,{attributes:true,attributeFilter:['class'],subtree:true});
  } else attach(document);
})
