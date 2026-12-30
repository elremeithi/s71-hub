'use strict';

// No user text goes to an inference service. Learn small local topic vectors
// from curated examples only when the user explicitly enables ranking.
function marketClassifier(samples, method) {
  const words = text => text.toLowerCase().match(/[a-z0-9]+/g) || [];
  const categories = ['Security', 'Regulation', 'Markets', 'Liquidity', 'Network', 'Other'];
  const vectors = [];
  for (const topic of categories) {
    const rows = samples[topic];
    if (!Array.isArray(rows) || !rows.length) throw Error('Missing topic');
    for (const row of method === 'nearest' ? rows : [rows.join(' ')]) {
      vectors.push([topic, new Set(words(row))]);
    }
  }
  return title => {
    const terms = new Set(words(title));
    let best = 0, label = '';
    for (const [topic, vector] of vectors) {
      let common = 0;
      for (const t of terms) if (vector.has(t)) common++;
      const score = common / Math.sqrt(terms.size * vector.size);
      if (common >= 2 && score > best) { best = score; label = topic; }
    }
    return {label, weight: label === 'Other' ? -1 : best};
  };
}

async function marketRead(path, signal, timeout) {
  const task = new AbortController();
  const stop = () => task.abort();
  signal.addEventListener('abort', stop);
  const timer = setTimeout(stop, timeout);
  try {
    const r = await fetch(path, {signal: task.signal, redirect: 'error', credentials: 'same-origin'});
    if (!r.ok) throw Error('Unavailable');
    return await r.json();
  } finally {
    clearTimeout(timer);
    signal.removeEventListener('abort', stop);
  }
}

function pageMarketNews(el, pg) {
  const sources = {coindesk: ['CoinDesk', 'www.coindesk.com'], decrypt: ['Decrypt', 'decrypt.co']};
  const key = 'marketNews1';
  let saved = {};
  try { saved = JSON.parse(localStorage.getItem(key)) || {}; } catch {}
  el.innerHTML = `<h1>Crypto market news</h1>
    <p class="muted">Publisher headlines. A market move alongside a story does not establish its cause.</p>
    <div class="card"><div class="row" style="flex-wrap:wrap;gap:14px">
    <label><input type="checkbox" name="coindesk"> CoinDesk</label>
    <label><input type="checkbox" name="decrypt"> Decrypt</label>
    <label>Refresh <select name="minutes"><option value="15">15 min</option><option value="30">30 min</option><option value="60">Hourly</option><option value="240">4 hours</option></select></label>
    <label>Timeout <select name="timeout"><option>5</option><option>10</option><option>15</option></select> s</label></div>
    <p><label><input type="checkbox" name="ai"> AI topic ranking on this device</label></p>
    <label>Local model <select name="model"><option value="centroid">Topic centroid</option><option value="nearest">Nearest example</option></select></label>
    <button class="btn" type="button">Refresh</button>
    <p class="small muted">Preferences apply on this device. Refresh runs only while this page is visible. AI off shows original headlines by date.</p></div>
    <p role="status"></p><div class="market-list"></div>`;
  const controls = Array.from(el.querySelectorAll('[name]'));
  for (const c of controls) {
    if (c.type === 'checkbox') c.checked = c.name === 'ai' ? saved.ai === true : saved[c.name] !== false;
    else c.value = Array.from(c.options).some(o => o.value === saved[c.name]) ? saved[c.name] : ({minutes:'30',timeout:'10',model:'centroid'})[c.name];
  }
  const options = () => Object.fromEntries(controls.map(c => [c.name,c.type === 'checkbox' ? c.checked : c.value]));
  const list = el.querySelector('.market-list'), status = el.querySelector('[role=status]');
  let timer, current, due = 0;
  function stop() { clearTimeout(timer); current?.abort(); }
  async function refresh() {
    stop();
    if (pg.dead || document.hidden) return;
    current = new AbortController();
    const signal = current.signal, opt = options();
    const selected = Object.keys(sources).filter(id => opt[id]);
    list.replaceChildren();
    if (!selected.length) { status.textContent = 'Select a source to load news.'; return; }
    status.textContent = 'Checking sources…';
    const read = path => marketRead(path, signal, Number(opt.timeout)*1000).catch(() => null);
    const feeds = await Promise.all(selected.map(id => read('/api/market-news/' + id)));
    if (signal.aborted) return;
    const rows = [], notes = [];
    selected.forEach((id,i) => {
      const feed = feeds[i], [source,host] = sources[id];
      if (!Array.isArray(feed?.items)) { notes.push(source + ' unavailable'); return; }
      notes.push(source + (feed.stale ? ' stale · ' : ' checked · ') + when(feed.at));
      for (const item of feed.items) {
        try {
          const url = new URL(item.URL), time = Date.parse(item.Date);
          if (url.origin !== 'https://'+host || url.username || url.password || !Number.isFinite(time) || typeof item.Title !== 'string') continue;
          rows.push({title:item.Title, href:url.origin+url.pathname, time, source});
        } catch {}
      }
    });
    let classify;
    if (opt.ai && rows.length) {
      const samples = await read('/assets/market-model.json');
      if (signal.aborted) return;
      try { classify = marketClassifier(samples,opt.model); notes.unshift('AI topic estimates'); }
      catch { notes.unshift('AI unavailable · keyword order'); }
    }
    const titles = new Set(), links = new Set();
    rows.sort((a,b) => b.time-a.time);
    const unique = rows.filter(r => {
      const norm = r.title.normalize('NFKC').toLowerCase().replace(/[^\p{L}\p{N}]/gu,'');
      if (!norm || titles.has(norm) || links.has(r.href)) return false;
      titles.add(norm); links.add(r.href);
      return true;
    });
    if (opt.ai) {
      for (const r of unique) {
        const result = classify?.(r.title);
        r.label = result?.label;
        r.score = (result?.weight ?? Number(/\b(hack|exploit|etf|fed|outage|liquidations|depeg|bankruptcy)\b/i.test(r.title))) - (Date.now()-r.time)/86400000 * 0.2;
      }
      unique.sort((a,b) => b.score-a.score);
    }
    if (classify) {
      // Summarize only assigned topics. Never generate a price or a causal claim.
      const totals = new Map();
      for (const {label} of unique) if (label && label !== 'Other') totals.set(label, (totals.get(label) || 0)+1);
      const counts = [...totals].map(([label,n]) => label+' ('+n+')');
      if (counts.length) notes.splice(1,0,counts.join(', '));
    }
    status.textContent = notes.join(' · ');
    for (const r of unique) {
      const card = document.createElement('article'), link = document.createElement('a'), meta = document.createElement('p');
      card.className = 'card'; card.style.overflowWrap = 'anywhere';
      link.href = r.href; link.target = '_blank'; link.rel = 'noopener noreferrer';
      link.textContent = r.title;
      meta.className = 'small muted';
      meta.textContent = r.source + ' · ' + when(r.time) + (r.label ? ' · AI estimate · '+r.label : '');
      card.append(link,meta); list.append(card);
    }
    if (!unique.length) status.textContent += ' · No recent stories';
    const delay = Number(opt.minutes)*60000;
    due = Date.now()+delay; timer = setTimeout(refresh,delay);
  }
  function visibility() {
    if (document.hidden) { if (status.textContent === 'Checking sources…') due = 0; stop(); }
    else if (Date.now() >= due) refresh();
    else timer = setTimeout(refresh,due-Date.now());
  }
  document.addEventListener('visibilitychange',visibility);
  pg.onLeave = () => { stop(); document.removeEventListener('visibilitychange',visibility); };
  el.querySelector('button').onclick = refresh;
  for (const c of controls) c.onchange = () => {
    try { localStorage.setItem(key,JSON.stringify(options())); } catch {}
    refresh();
  };
  refresh();
}
