'use strict';
// The Server page's "File share prompts": who used the shares (SMB), who is blocked, and the
// settings. Names, users and shares come from other computers, so everything goes through esc().

function sharesCard(sh, helperOn) {
  if (!sh) return '';
  const st = sh.settings;
  const known = sh.devices.filter((d) => !sh.blocked.some((b) => b.addr === d.addr));
  const fresh = known.filter((d) => d.new).length;
  const state = !st.on ? '<span class="pill">off</span>'
    : !sh.helper ? '<span class="pill warn">needs the helper</span>'
      : !sh.current ? '<span class="pill warn">waiting for the server</span>'
        : sh.learnUntil ? '<span class="pill accent">learning</span>' : '<span class="pill ok">on</span>';
  const notes = [];
  if (st.on || sh.blocked.length) {
    if (!sh.helper) notes.push(helperOn ? 'The RaidPilot helper on the server is an older version: paste the script again (below).' : 'The RaidPilot helper isn\u2019t running on the server (below). Until it does, nothing is seen or blocked.');
    else if (!sh.current) notes.push('Nothing heard from the helper about file sharing yet. It reports within a minute.');
    else if (sh.error) notes.push(sh.error + '.');
    else if (!sh.running) notes.push('SMB is off on the server, so nobody can connect.');
    else if (!sh.json) notes.push('This server\u2019s Samba can\u2019t list its connections as JSON (smbstatus --json), so nobody can be seen. Blocking still works.');
  }
  if (st.on && !sh.phones) notes.push('Set up a phone first (above). Until then computers are listed here, and nothing is asked.');
  const about = ['computers that haven\u2019t used the file shares before', st.away ? 'computers seen before that connect in your away hours' : '', st.wrong ? `${st.wrong} wrong passwords within 10 minutes` : ''].filter(Boolean);
  const asks = (about.length > 1 ? about.slice(0, -1).join(', ') + ' and ' : '') + about.at(-1);
  const text = !st.on ? 'Get a prompt with <b>That was me</b>, <b>Block</b> and <b>Panic</b> when a computer that hasn\u2019t been here before uses your file shares (SMB). Off until you turn it on.'
    : `Your phones are asked about ${asks}.${sh.learnUntil ? ` Until ${new Date(sh.learnUntil).toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' })}, computers are only remembered.` : ''}`;
  const BL = { on: ['ok', 'blocked'], own: ['bad', 'not blocked: the server\u2019s own address'], waiting: ['warn', 'not blocked yet'] };
  const blocked = sh.blocked.map((b) => `<div class="row sv-row"><div><b>${esc(b.name || b.addr)}</b> <span class="pill ${BL[b.state][0]}">${BL[b.state][1]}</span><div class="muted small sw-line">${b.name ? esc(b.addr) + ' \u00b7 ' : ''}${b.user ? 'was connected as ' + esc(b.user) + ' \u00b7 ' : ''}${esc(when(b.at))}, by ${esc(b.by)}</div></div><div><button class="btn" data-sw="undo" data-addr="${esc(b.addr)}">Undo</button></div></div>`).join('');
  const rows = known.slice(0, 100).map((d) => `<div class="row sv-row"><div><b>${esc(d.name || d.addr || 'Unknown')}</b> ${d.new ? '<span class="pill warn">new</span>' : ''} ${d.live ? '<span class="pill ok">connected</span>' : ''}
      <div class="muted small sw-line">${[d.name ? d.addr : '', d.mac, (d.users || []).join(', '), (d.shares || []).join(', ')].filter(Boolean).map(esc).join(' \u00b7 ')}</div><div class="dim small">Last seen ${esc(ago(d.last))}</div></div>
      <div>${d.addr ? `<button class="btn" data-sw="block" data-addr="${esc(d.addr)}" data-name="${esc(d.name || '')}">Block</button>` : ''} <button class="btn" data-sw="forget" data-id="${esc(d.id)}">Forget</button></div></div>`).join('');
  return `<div class="card"><h3 class="sv-h">File share prompts ${state}</h3>
    <p class="muted small" style="margin:0 0 8px">${text}</p>
    ${notes.map((n) => `<p class="small" style="margin:0 0 8px"><b>${esc(n)}</b></p>`).join('')}
    ${blocked ? '<h4 class="small muted" style="margin:10px 0 0">Blocked from the file shares</h4>' + blocked : ''}
    <div class="btns" style="margin-top:8px"><button class="btn" data-sw="edit">${st.on ? 'Change\u2026' : 'Set up\u2026'}</button></div>
    ${rows ? `<details class="sw-list"${sharesCard.open ? ' open' : ''}><summary class="small">Computers seen (${known.length}${fresh ? ', ' + fresh + ' new' : ''})</summary>${rows}</details>` : ''}
  </div>`;
}

async function sharesClick(b, sh, codeKind, done) {
  const { sw, addr, id, name } = b.dataset;
  try {
    if (sw === 'edit') return editShares(sh, codeKind, done);
    if (sw === 'block') {
      if (!(await confirmBox(`Block ${name || addr}?`, `Its connection is closed and ${esc(addr)} can\u2019t use the file shares until you undo it here. Other computers aren\u2019t affected.`, 'Block', true))) return;
      toast((await api('POST', '/api/server/shares/block', { addr })).result);
    } else if (sw === 'forget') {
      await api('POST', '/api/server/shares/forget', { id });
      toast('Forgotten: it\u2019s new again the next time it connects');
    } else if (sw === 'undo') {
      const code = await askCode('Undo the block?', `${esc(addr)} can use the file shares again, with its user name and password.`, codeKind, false);
      if (code == null) return;
      await api('POST', '/api/server/shares/undo', { addr, code });
      toast('It can use the file shares again');
    }
    done();
  } catch (e) { toast(e.message, 'err'); }
}

function editShares(sh, codeKind, done) {
  const st = sh.settings;
  const opts = (list, v) => list.map(([k, t]) => `<option value="${k}" ${String(k) === String(v) ? 'selected' : ''}>${t}</option>`).join('');
  const wrong = [[0, 'Never'], [3, '3 within 10 minutes'], [5, '5 within 10 minutes'], [10, '10 within 10 minutes'], [20, '20 within 10 minutes']];
  if (!wrong.some(([k]) => k === st.wrong)) wrong.push([st.wrong, st.wrong + ' within 10 minutes']);
  const learn = [[0, 'Only those connected now'], [1, 'For 1 day'], [3, 'For 3 days'], [7, 'For 7 days']];
  if (!learn.some(([k]) => k === st.learn)) learn.push([st.learn, 'For ' + st.learn + ' days']);
  const dl = dialog(`<div class="body"><h3>File share prompts</h3>
    <label class="switch" style="margin:8px 0"><input type="checkbox" id="swOn" ${st.on ? 'checked' : ''}><span>Ask about new computers on the file shares (SMB)</span></label>
    <label class="switch" style="margin:8px 0"><input type="checkbox" id="swAway" ${st.away ? 'checked' : ''}><span>Also ask about computers seen before, during my away hours</span></label>
    <label class="f"><span>Ask about wrong passwords</span><select class="inp" id="swWrong">${opts(wrong, st.wrong)}</select></label>
    <p class="dim small" style="margin:0 0 8px">For this, Samba keeps a log of sign-ins in the server\u2019s memory, which also gives the computers\u2019 names and catches short visits.</p>
    <label class="f"><span>First, remember computers without asking</span><select class="inp" id="swLearn">${opts(learn, st.learn)}</select></label>
    <label class="f"><span>If I don\u2019t answer</span><select class="inp" id="swThen">${opts([['nothing', 'Do nothing'], ['block', 'Block that address']], st.then)}</select></label>
    <label class="f"><span>Never ask about (one a line)</span><textarea class="inp" id="swQuiet" rows="3" spellcheck="false" placeholder="192.168.1.20&#10;172.17.0.0/16&#10;52:54:00:12:34:56">${esc(st.quiet.join('\n'))}</textarea></label>
    <p class="dim small" style="margin:0 0 8px">Addresses, ranges or network cards (from the list of computers). Names can\u2019t be used: a computer can call itself anything.</p>
    <label class="f"><span>${codeKind === 'totp' ? 'Code from your authenticator app' : 'Hub password'}</span><input class="inp" id="swCode" ${codeKind === 'totp' ? 'inputmode="numeric" maxlength="8" autocomplete="one-time-code"' : 'type="password" autocomplete="current-password"'}></label>
    </div><div class="foot"><button class="btn primary" data-ok>Save</button><button class="btn" data-close>Cancel</button></div>`);
  $('[data-ok]', dl.el).onclick = async () => {
    const code = $('#swCode', dl.el).value.trim();
    if (!code) return $('#swCode', dl.el).focus();
    const settings = {
      on: $('#swOn', dl.el).checked, away: $('#swAway', dl.el).checked, wrong: +$('#swWrong', dl.el).value, learn: +$('#swLearn', dl.el).value,
      then: $('#swThen', dl.el).value, quiet: $('#swQuiet', dl.el).value.split('\n').map((s) => s.trim()).filter(Boolean),
    };
    try { await api('PUT', '/api/server/shares/settings', { settings, code }); dl.close(); toast('Saved'); done(); } catch (err) { toast(err.message, 'err'); }
  };
}
