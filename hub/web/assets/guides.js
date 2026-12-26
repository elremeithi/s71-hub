'use strict';
// Setup guides: for every service, what has to be done the first time, one small step after the
// other, for people who never set up a server. guides.go says which steps are done already, so a
// guide starts at the first one that isn't. The words are in guides_list.js. Shown by hub.js,
// whose helpers it uses.
//
// A guide opens by itself the first time you open a service that needs something, once for all your
// devices. After that it's behind "Setup guide" at the top of the page, and under #/guides.
//
// A step:
//   id      with the guide's id its name in guides.go: "pihole.connect"
//   t, h    its title, and what to do (html, or a function that gives it)
//   f       fields to fill in: { id, label, ah (addrhelp.js), type, ph, value, hide }
//   save    takes what was typed and saves it; what it returns is said, { show: id } shows one more field
//   go      [address, label] of the page of the hub where it's done; the way back stays on the screen
//   opt     can be left out
//   by      'me': the hub can't see whether it's done, so you say it
//   when    whether it's needed at all
//   no      what to say when it isn't done yet
//   wire    runs after the step is drawn
const Guide = {
  g: {}, at: 0, open: null, // what the hub knows, when it said so, and the guide on the screen

  async load(old = 0) {
    if (Guide.g.done && Date.now() - Guide.at < old) return Guide.g;
    const r = await api('GET', '/api/guides');
    Guide.g = { ...r, seen: new Set(r.seen), done: new Set(r.done) };
    Guide.at = Date.now();
    return Guide.g;
  },
  find: (id) => GUIDES.find((x) => x.id === id),
  name: (x) => x.name.replace(/^A /, 'a '), // in a sentence
  // the guide of the page that's open
  here() {
    const h = location.hash.replace(/^#\/?/, '') || 'home', [kind, sub] = h.split('/');
    const at = kind === 'app' ? sub : kind;
    return GUIDES.find((x) => x.page === kind + '/' + sub) || GUIDES.find((x) => x.page === at);
  },
  svc: (x) => (x.svc ? S.me.services?.find((s) => s.id === x.svc) : null),
  isOn: (x) => (x.on ? x.on() : !x.svc || !!Guide.svc(x)?.on),
  // A service that's off starts with its switch.
  steps(x) {
    const own = x.steps.filter((s) => !s.when || s.when(Guide.g));
    return Guide.isOn(x) || x.on ? own : [{ id: '', t: 'Switch it on', on: true, h: () => {
      const v = Guide.svc(x);
      return v?.locked ? `<p>${esc(x.name)} is switched off in the container settings, so it can't be switched on here.</p>
        <ol><li>In Unraid: <b>Docker → S71-Hub → Edit</b>.</li><li>Find <code>${esc(v.env || 'ENABLE_' + v.id.toUpperCase())}</code> and set it to <code>true</code>. Press <b>Apply</b>.</li><li>After a minute, come back here.</li></ol>`
        : `<p>${esc(x.name)} is off now, so it takes no memory. One press switches it on.</p>`;
    } }, ...own];
  },
  isDone: (x, s) => (s.on ? Guide.isOn(x) : Guide.g.done.has(x.id + '.' + s.id)),
  left: (x) => Guide.steps(x).filter((s) => !s.opt && !Guide.isDone(x, s)).length,
  tick: async (x, step, undo = false) => { const r = await api('PUT', '/api/guides/' + x.id, { step, undo }); Guide.g.done = new Set(r.done); },

  // ---------- one guide, in a box ----------
  // at: the step to show; without one the first page, which says what it's about
  async show(x, at = null, self = false) {
    Guide.chip(null);
    try { await Promise.all([Guide.load(), loadMe()]); } catch (e) { toast(e.message, 'bad'); return; }
    Guide.open?.close();
    if (!Guide.g.seen.has(x.id)) { Guide.g.seen.add(x.id); api('PUT', '/api/guides/' + x.id, {}).catch(() => {}); }
    const d = dialog('<div class="gd"></div>'), box = $('.gd', d.el);
    d.el.classList.add('gd-dialog');
    d.el.setAttribute('aria-label', 'Setup guide: ' + x.name);
    let changed = false; // then the page behind shows it, once the guide is closed
    const me = { close: () => { d.close(); clearInterval(timer); Guide.open = null; if (changed) route(); } };
    Guide.open = me;
    let steps = Guide.steps(x), cur = at === null ? -1 : Math.max(0, steps.findIndex((s) => s.id === at)), more = [];
    const start = () => { const i = steps.findIndex((s) => !Guide.isDone(x, s) && !s.opt); return i >= 0 ? i : Math.max(0, steps.findIndex((s) => !Guide.isDone(x, s))); };
    const leave = () => { if (steps.length && Guide.left(x) && cur >= 0) toast('You can go on later: Setup guides in the menu'); me.close(); };
    // A press beside the box doesn't close it: what's typed would be gone.
    d.el.parentNode.addEventListener('click', (e) => { if (e.target === d.el.parentNode) e.stopImmediatePropagation(); }, true);
    const key = (e) => { if (!d.el.isConnected) removeEventListener('keydown', key); else if (e.key === 'Escape' && $$('.backdrop').at(-1) === d.el.parentNode) leave(); };
    addEventListener('keydown', key);

    const head = (i) => `<div class="gd-top"><span class="gd-ic">${icon(x.icon || x.id, 20)}</span><b>${esc(i < 0 || i >= steps.length ? x.name : 'Setting up ' + Guide.name(x))}</b><button class="btn icon" data-gd="leave" aria-label="Close">${icon('x')}</button></div>
      ${steps.length ? `<div class="gd-bar" role="img" aria-label="${i < 0 ? '' : i >= steps.length ? 'All steps' : `Step ${i + 1} of ${steps.length}`}">${steps.map((s, n) => `<i class="${Guide.isDone(x, s) ? 'ok' : ''} ${n === i ? 'now' : ''}"></i>`).join('')}</div>` : ''}`;
    const frame = (i, body, foot) => { box.innerHTML = `<div class="body">${head(i)}${body}<div class="gd-msg" role="status"></div></div><div class="foot">${foot}</div>`; d.el.scrollTop = 0; };
    const say = (t, k = 'err') => { const m = $('.gd-msg', box); if (m) { m.innerHTML = t ? `<div class="${k}">${t}</div>` : ''; if (t) m.scrollIntoView({ block: 'nearest' }); } };

    const first = () => {
      const left = Guide.left(x), all = steps.length && !left, n = steps.filter((s) => !s.opt).length;
      frame(-1, `<h3>${!steps.length ? 'Nothing to set up' : all ? 'It\'s set up' : n > 1 ? `${left < n ? 'Go on with' : 'Set up'} ${esc(Guide.name(x))}, step by step` : `Set up ${esc(Guide.name(x))}`}</h3>
        <p>${x.what}</p>
        ${x.need?.length && !all ? `<p class="gd-h">Before you start, you need</p><ul class="gd-need">${x.need.map((t) => `<li>${t}</li>`).join('')}</ul>` : ''}
        ${steps.length ? `<p class="gd-h">${all ? 'The steps' : 'What we do'}</p><ol class="gd-list">${steps.map((s, i) => `<li><button data-to="${i}"><span class="gd-tick ${Guide.isDone(x, s) ? 'ok' : ''}">${Guide.isDone(x, s) ? '✓' : i + 1}</span><span>${esc(s.t)}${s.opt ? ' <small>if you like</small>' : ''}</span></button></li>`).join('')}</ol>` : ''}
        ${x.tips && (all || !steps.length) ? `<p class="gd-h">Good to know</p><div class="gd-text">${x.tips}</div>` : ''}
        ${self ? '<p class="dim small">This opens by itself only once. Later you find it at the top of this page, and in the menu under Setup guides.</p>' : ''}`,
      !steps.length || all ? `${x.go && !onPage() ? `<a class="btn primary" href="#/${x.go}" data-gd="close">Open ${esc(x.name)}</a>` : ''}<button class="btn ${x.go && !onPage() ? '' : 'primary'}" data-gd="close">Close</button>`
        : `<button class="btn primary" data-gd="start">${left < n ? 'Go on' : 'Start'}</button><button class="btn" data-gd="leave">Not now</button>`);
    };
    const onPage = () => Guide.here() === x;
    const last = () => {
      const left = steps.filter((s) => !s.opt && !Guide.isDone(x, s));
      frame(steps.length, left.length ? `<h3>Nearly there</h3><p>${left.length === 1 ? 'One step is' : left.length + ' steps are'} still open. ${esc(x.name)} may not do everything until then.</p>
          <ol class="gd-list">${left.map((s) => `<li><button data-to="${steps.indexOf(s)}"><span class="gd-tick">${steps.indexOf(s) + 1}</span><span>${esc(s.t)}</span></button></li>`).join('')}</ol>`
        : `<div class="gd-yes" aria-hidden="true">✓</div><h3>${esc(x.name)} is ready</h3>${x.tips ? `<div class="gd-text">${x.tips}</div>` : ''}`,
      `${x.go && !onPage() ? `<a class="btn primary" href="#/${x.go}" data-gd="close">Open ${esc(x.name)}</a>` : ''}<button class="btn ${x.go && !onPage() ? '' : 'primary'}" data-gd="done">Done</button>`);
    };
    const draw = () => {
      more = [];
      if (cur < 0) return first();
      if (cur >= steps.length) return last();
      const s = steps[cur], ok = Guide.isDone(x, s), locked = s.on && Guide.svc(x)?.locked;
      const h = typeof s.h === 'function' ? s.h(Guide.g) : s.h;
      const fields = ok && s.save && !s.again ? '' : (s.f || []).map((f) => `<label class="f ${f.hide ? 'hidden' : ''}" data-f="${f.id}"><span>${f.label}</span><input class="inp" id="gd_${f.id}" ${f.ah ? `data-ah="${f.ah}"` : ''} type="${f.type || 'text'}" value="${esc(typeof f.value === 'function' ? f.value(Guide.g) || '' : f.value || '')}" placeholder="${esc(f.ph || '')}" autocomplete="${f.type === 'password' ? 'new-password' : 'off'}" autocapitalize="off" spellcheck="false" ${f.num ? 'inputmode="numeric"' : ''}></label>`).join('');
      frame(cur, `<p class="gd-n">Step ${cur + 1} of ${steps.length}${s.opt ? ' · if you like' : ''}</p><h3>${esc(s.t)}</h3>
        ${ok ? '<p class="gd-is"><span class="gd-tick ok">✓</span> This is done.</p>' : ''}<div class="gd-text">${h}</div>${fields ? `<form class="gd-form">${fields}<button hidden></button></form>` : ''}
        ${s.go ? `<p><a class="btn" href="#/${s.go[0]}" data-gd="away">${esc(s.go[1])}</a></p>` : ''}`,
      `${ok ? '<button class="btn primary" data-gd="next">Next</button>'
        : locked ? '<button class="btn primary" data-gd="check">Check again</button>'
        : `<button class="btn primary" data-gd="${s.on ? 'on' : s.save ? 'save' : s.by === 'me' ? 'mine' : 'check'}">${s.on ? 'Switch it on' : s.save ? s.ok || 'Save and go on' : s.by === 'me' ? 'Done, next' : 'Check'}</button>
          <button class="btn" data-gd="next">${s.opt ? 'Skip' : 'Later'}</button>`}<button class="btn gd-back" data-gd="back">Back</button>`);
      s.wire?.(box, { again, say, next });
      $('.gd-form', box)?.addEventListener('submit', (e) => { e.preventDefault(); $('[data-gd=save]', box)?.click(); });
    };
    const next = () => { cur++; draw(); };
    const again = async () => { await Guide.load(); draw(); };
    const seen = async () => { await Promise.all([Guide.load(), loadMe()]); steps = Guide.steps(x); };

    const doing = {
      start: () => { cur = start(); draw(); }, next, back: () => { cur--; draw(); }, leave, close: me.close, done: me.close,
      away: () => { sessionStorage.setItem('s71.guide', JSON.stringify([x.id, steps[cur].id])); me.close(); setTimeout(() => Guide.chip(), 300); },
      mine: async () => { await Guide.tick(x, steps[cur].id); next(); },
      on: async () => {
        await api('PUT', '/api/services/' + x.svc, { on: true });
        for (let i = 0; i < 8 && !Guide.isOn(x); i++) { await new Promise((r) => setTimeout(r, 400)); await loadMe(); }
        renderNav();
        await seen(); // its own steps come now; the switch is no longer one of them
        changed = true;
        cur = 0; toast(x.name + ' is on');
        if (steps.length) draw(); else { cur = -1; draw(); }
      },
      check: async () => {
        const s = steps[cur];
        try { await seen(); } catch { say('RaidPilot doesn\'t answer right now. After you press Apply in Unraid it starts again, which takes about a minute. Then press Check once more.'); return; }
        if (Guide.isDone(x, s) || s.on && steps[cur] !== s) { toast('Done'); if (s.on) draw(); else next(); } else say((typeof s.no === 'function' ? s.no(Guide.g) : s.no) || 'RaidPilot doesn\'t see it yet. Go through the lines above once more, then press Check again.', 'note');
      },
      save: async () => {
        const s = steps[cur], v = Object.fromEntries((s.f || []).map((f) => [f.id, $('#gd_' + f.id, box)?.value.trim() || '']));
        const miss = (s.f || []).find((f) => !f.opt && !v[f.id] && (!f.hide || more.includes(f.id)));
        if (miss) { $('#gd_' + miss.id, box)?.focus(); say(`Please fill in “${miss.label.replace(/<[^>]*>/g, '')}”.`, 'note'); return; }
        const r = await s.save(v, Guide.g);
        if (r?.show) { more.push(r.show); $(`[data-f=${r.show}]`, box).classList.remove('hidden'); $('#gd_' + r.show, box).focus(); say(r.say, 'note'); return; }
        if (s.by === 'me') await Guide.tick(x, s.id);
        await seen();
        changed = true;
        toast(typeof r === 'string' ? r : 'Saved');
        loadMe().then(renderNav).catch(() => {});
        next();
      },
    };
    box.addEventListener('click', async (e) => {
      const to = e.target.closest('[data-to]');
      if (to) { cur = +to.dataset.to; draw(); return; }
      const cp = e.target.closest('[data-cp]');
      if (cp) { e.preventDefault(); ptCopy(cp.dataset.cp); return; } // pctools.js
      const b = e.target.closest('[data-gd]');
      if (!b) return;
      const busy = b.tagName === 'BUTTON' && ['on', 'check', 'save', 'mine'].includes(b.dataset.gd), was = b.innerHTML;
      if (busy) { b.disabled = true; b.innerHTML = '<span class="spin"></span> ' + was; say(''); }
      try { await doing[b.dataset.gd](); } catch (er) { const t = er.message || String(er); say(esc(t[0].toUpperCase() + t.slice(1)) + (/[.!?]$/.test(t) ? '' : '.')); }
      if (busy && b.isConnected) { b.disabled = false; b.innerHTML = was; }
    });
    draw();
    if (at !== null && steps[cur] && Guide.isDone(x, steps[cur])) next();
    // What you do elsewhere, in Unraid or on the phone, shows up here by itself.
    const timer = setInterval(async () => {
      if (!d.el.isConnected) { clearInterval(timer); Guide.open = null; return; }
      const s = steps[cur];
      if (document.hidden || !s || s.on || s.by === 'me' || s.save || Guide.isDone(x, s)) return;
      await Guide.load().catch(() => {});
      if (d.el.isConnected && steps[cur] === s && Guide.isDone(x, s)) { toast('Done: ' + s.t); draw(); }
    }, 5000);
  },

  // ---------- the way back, while a step is done on another page ----------
  chip(on) {
    $('#gdChip')?.remove();
    clearInterval(Guide.look);
    if (on === null) { sessionStorage.removeItem('s71.guide'); return; }
    let at;
    try { at = JSON.parse(sessionStorage.getItem('s71.guide')); } catch { /* none */ }
    const x = at && Guide.find(at[0]);
    if (!x) return;
    const steps = Guide.steps(x), i = steps.findIndex((s) => s.id === at[1]);
    if (i < 0) return;
    const c = document.createElement('div');
    c.id = 'gdChip';
    c.innerHTML = `<span class="gd-ic">${icon(x.icon || x.id, 18)}</span><div><b>Setting up ${esc(Guide.name(x))}</b><span>Step ${i + 1} of ${steps.length}: ${esc(steps[i].t)}</span></div><button class="btn sm primary">Go on</button><button class="btn icon" aria-label="Leave the guide">${icon('x', 14)}</button>`;
    document.body.appendChild(c);
    $$('button', c)[0].onclick = async () => {
      if (steps[i].by === 'me') await Guide.tick(x, steps[i].id).catch(() => {});
      Guide.show(x, steps[i].id);
    };
    $$('button', c)[1].onclick = () => Guide.chip(null);
    const look = async () => {
      if (document.hidden || steps[i].by === 'me') return;
      await Guide.load(4000).catch(() => {});
      if (c.isConnected && Guide.isDone(x, steps[i])) { c.classList.add('ok'); $('div span', c).textContent = 'Done: ' + steps[i].t; clearInterval(Guide.look); }
    };
    Guide.look = setInterval(look, 5000);
  },

  // ---------- by itself, the first time ----------
  async arrive() {
    const x = Guide.here(), at = location.hash;
    if (!x || S.me.person || x.auto === false || sessionStorage.getItem('s71.guide')) return;
    await new Promise((r) => setTimeout(r, 1200)); // the page draws first
    if (location.hash !== at) return;
    await Guide.load(60000).catch(() => {});
    const typing = document.activeElement?.matches?.('input, textarea, select, [contenteditable]');
    if (location.hash !== at || !Guide.g.done || Guide.g.quiet || Guide.g.seen.has(x.id) || !Guide.left(x) || $('.backdrop') || typing || document.hidden) return;
    Guide.show(x, null, true);
  },
  // "Setup guide" next to a page's name, also after the page is drawn again
  button() {
    const h = $('#main .page h1');
    if (!h || $('.gd-ask', h) || !S.me || S.me.person) return;
    const x = Guide.here();
    if (!x) return;
    const b = document.createElement('button');
    b.type = 'button'; b.className = 'gd-ask'; b.innerHTML = icon('guides', 15) + 'Setup guide';
    b.onclick = () => Guide.show(x);
    h.append(' ', b);
  },
  start() {
    if (S.me.person) return;
    new MutationObserver(Guide.button).observe($('#main'), { childList: true, subtree: true });
    addEventListener('hashchange', () => { Guide.open?.close(); Guide.arrive(); }); // Back leaves the guide too
    Guide.load().then(() => { Guide.chip(); Guide.arrive(); }).catch(() => {});
  },
};

// ---------- all of them: #/guides ----------
async function pageGuides(el, pg) {
  const row = (x) => {
    const steps = Guide.steps(x), left = Guide.left(x), v = Guide.svc(x), on = Guide.isOn(x);
    const n = steps.filter((s) => !s.opt).length;
    const [k, t] = !on ? ['', 'Off'] : !n && steps.some((s) => Guide.isDone(x, s)) ? ['ok', 'Ready'] : !n && x.auto === false && steps.length ? ['', 'If you like'] : !n ? ['ok', 'Works by itself'] : !left ? ['ok', 'Ready'] : left < n ? ['warn', `${n - left} of ${n} steps`] : ['', n === 1 ? 'One step' : n + ' steps'];
    return `<button class="setting gd-row" data-guide="${x.id}"><span class="gd-ic">${icon(x.icon || x.id, 22)}</span><span class="txt"><b>${esc(x.name)}</b><span>${x.short}${v?.locked ? ' Off in the container settings.' : ''}</span></span><span class="pill ${k}">${t}</span></button>`;
  };
  const draw = () => {
    const need = GUIDES.filter((x) => x.first && Guide.left(x));
    el.innerHTML = `<h1>Setup guides</h1><p class="sub">Every service, step by step, in plain words. RaidPilot ticks what's done already. Pick one: you can stop at any time and go on later.</p>
      ${need.length ? `<div class="note gd-next"><b>A good next step:</b> ${esc(need[0].name)}. ${need[0].short} <button class="btn sm primary" data-guide="${need[0].id}">Start</button></div>` : ''}
      ${GUIDE_GROUPS.map(([k, t]) => { const l = GUIDES.filter((x) => x.group === k); return `<h2>${t}</h2><div class="cards">${l.map(row).join('')}</div>`; }).join('')}
      <h2>These guides</h2><div class="cards"><div class="setting"><div class="txt"><b>Open a guide by itself</b><span>The first time you open a service that still needs something. Once for each service.</span></div><label class="switch"><input type="checkbox" id="gdSelf" ${Guide.g.quiet ? '' : 'checked'} aria-label="Open a guide by itself the first time"></label></div></div>`;
    $('#gdSelf', el).onchange = async (e) => { try { await api('PUT', '/api/guides', { quiet: !e.target.checked }); Guide.g.quiet = !e.target.checked; toast('Saved'); } catch (x) { e.target.checked = !e.target.checked; toast(x.message, 'bad'); } };
    $$('[data-guide]', el).forEach((b) => { b.onclick = () => Guide.show(Guide.find(b.dataset.guide)); });
  };
  await Promise.all([Guide.load(), loadMe()]);
  draw();
  let was = '';
  every(pg, 4000, async () => {
    if ($('.backdrop')) { was = ''; return; }
    if (was === '' || Date.now() - Guide.at > 20000) { await Promise.all([Guide.load(), loadMe()]).catch(() => {}); if (!pg.dead) draw(); was = 'x'; }
  });
}
