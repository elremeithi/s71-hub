/* global $, $$, S, api, dialog, esc, icon, toast, tlCountry, tlDate */
// Timeline → vacation mode (timeline_away.go): one question, "Where are you?", and then no more:
// the phone asks about no stay, and stays get their names by themselves.

const awayWhere = (a) => [a.place, a.country && tlCountry(a.country)].filter(Boolean).join(', ');

async function awaySend(body) {
  try { return await api('POST', '/api/timeline/away', body); } catch (e) { toast(e.message, 'bad'); return null; }
}

// awayAsk asks where you are; what comes back is the new state, or null when it was left.
function awayAsk(now) {
  return new Promise((done) => {
    const d = dialog(`<div class="body"><h3>Where are you?</h3>
      <p class="muted" style="margin-top:0">${now.on ? 'If you\'ve moved on, the days from now on show the new place.' : 'Or where you\'re going. This is the only thing you\'re asked.'}</p>
      <label class="f"><span>Country</span><select class="inp" id="awC"><option value="">Loading…</option></select></label>
      <label class="f"><span>Town or place, if you like</span><input class="inp" id="awP" maxlength="60" value="${esc(now.on && now.place || '')}" autocomplete="off"></label>
      <p class="small muted" id="awN" style="margin-bottom:0"></p></div>
      <div class="foot"><button class="btn primary" id="awOk">${now.on ? 'Save' : 'Switch on'}</button><button class="btn" data-close>Cancel</button></div>`);
    d.el.parentNode.addEventListener('click', (e) => { if (e.target.closest('[data-close]') || e.target === d.el.parentNode) done(null); });
    const c = $('#awC', d.el), note = $('#awN', d.el);
    let all = [];
    const say = () => {
      const x = all.find((v) => v.id === c.value);
      note.textContent = !x ? 'Without a country, places are named from the lists that are here already.'
        : x.on ? '' : S.me.person ? `The place names of ${x.label} aren't here. The owner of this RaidPilot can add them under Timeline, Settings.`
          : `Its place names are fetched now (${x.size >= 1e6 ? Math.round(x.size / 1e6) + ' MB' : 'under 1 MB'}) and stay on your server.`;
    };
    api('GET', '/api/timeline/names/countries').catch(() => ({ countries: [] })).then((r) => {
      if (!c.isConnected) return;
      all = r.countries.map((x) => ({ ...x, label: tlCountry(x.id) })).sort((a, b) => a.label.localeCompare(b.label));
      if (now.on && now.country && !all.some((x) => x.id === now.country)) all.unshift({ id: now.country, on: true, label: tlCountry(now.country) });
      c.innerHTML = `<option value="">${all.length ? 'Choose…' : 'The list can\'t be fetched now'}</option>` + all.map((x) => `<option value="${x.id}">${esc(x.label)}</option>`).join('');
      if (now.on) c.value = now.country || '';
      say();
    });
    c.onchange = say;
    const ok = async () => {
      $('#awOk', d.el).disabled = true;
      const r = await awaySend({ on: true, country: c.value, place: $('#awP', d.el).value });
      if (!r) { $('#awOk', d.el).disabled = false; return; }
      d.close();
      toast(now.on ? 'Saved' : 'Vacation mode is on');
      done(r);
    };
    $('#awOk', d.el).onclick = ok;
    $('#awP', d.el).onkeydown = (e) => { if (e.key === 'Enter') ok(); };
    c.focus();
  });
}

// awayStrip is the line above a day's map: today while it's on, and any day that was a vacation.
function awayStrip(now, day, isToday) {
  if (now.on && isToday) {
    return `<div class="setting tl-away">${icon('away')}<div class="txt"><b>On vacation${awayWhere(now) ? ': ' + esc(awayWhere(now)) : ''}</b>
        <span>Your phone doesn't ask where you are, and stays get their names by themselves.${now.names ? '' : ' The place names of this country aren\'t here yet: the owner of this RaidPilot can add them.'}</span></div>
      <button class="btn sm" id="awWhere">${awayWhere(now) ? 'I\'m somewhere else' : 'Where are you?'}</button><button class="btn sm primary" id="awBack">I'm back home</button></div>`;
  }
  return day.away ? `<p class="small muted tl-away-day">${icon('away')} On vacation${awayWhere(day.away) ? ' in ' + esc(awayWhere(day.away)) : ''}</p>` : '';
}

// awayRows is the part of the Settings tab.
function awayRows(now) {
  const past = now.past || [];
  return `<h2>Vacation mode</h2>
    <div class="setting"><div class="txt"><b>I'm on vacation</b><span>You're asked once where you are. After that your phone doesn't ask "Are you at…?", and every stay gets the likeliest name by itself.${now.on ? ` On since ${tlDate(now.from)}.` : ''}</span></div>
      <label class="switch"><input type="checkbox" id="awOn" aria-label="Vacation mode" ${now.on ? 'checked' : ''}></label></div>
    ${now.on ? `<div class="setting"><div class="txt"><b>${esc(awayWhere(now) || 'Where are you?')}</b><span>In another country this changes by itself, when your phone joins a mobile network there.</span></div><button class="btn" id="awWhere">Change</button></div>` : ''}
    ${past.length ? `<details class="card tl-away-past"><summary>Earlier (${past.length})</summary>${past.map((a) => `<div class="row"><span class="grow">${esc(awayWhere(a) || 'Vacation')} <span class="small muted">${tlDate(a.from)} – ${tlDate(a.to)}</span></span><button class="btn sm" data-away="${a.from}" title="Its days stay; stays without your answer may lose their names">Forget</button></div>`).join('')}</details>` : ''}`;
}

// awayWire makes the buttons of both work. changed gets the new state.
function awayWire(el, now, changed) {
  const back = async () => { const r = await awaySend({ on: false }); if (r) { toast('Vacation mode is off'); changed(r); } };
  const ask = async () => { const r = await awayAsk(now); if (r) changed(r); return r; };
  if ($('#awWhere', el)) $('#awWhere', el).onclick = ask;
  if ($('#awBack', el)) $('#awBack', el).onclick = back;
  if ($('#awOn', el)) $('#awOn', el).onchange = async (e) => { if (!e.target.checked) { await back(); return; } if (!(await ask())) e.target.checked = false; };
  $$('[data-away]', el).forEach((b) => { b.onclick = async () => { try { changed(await api('DELETE', '/api/timeline/away?from=' + b.dataset.away)); } catch (e) { toast(e.message, 'bad'); } }; });
}
