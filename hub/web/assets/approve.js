'use strict';
// A signed-in device opened a sign-in request's QR code: show who's asking, then approve or
// turn it down. The request and its key are in the #fragment, so they never reach a server log.
const B = location.pathname.startsWith('/.s71/') ? '/.s71' : '';
const $ = (s) => document.querySelector(s);
const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const [id, key] = location.hash.slice(1).split('.');
const body = $('#body');

function post(path, data) {
  return fetch(B + path, { method: 'POST', headers: { 'Content-Type': 'application/json', 'X-S71': '1' }, credentials: 'same-origin', body: JSON.stringify(data || {}) })
    .then(async (r) => { const j = await r.json().catch(() => ({})); return { r, j }; });
}
function err(msg) { $('#err').innerHTML = msg ? `<div class="err">${esc(msg)}</div>` : ''; }

async function load() {
  if (!id || !key) { body.innerHTML = '<p class="muted">This link isn\'t a whole sign-in code. Scan the QR code again.</p>'; return; }
  const { r, j } = await post('/api/login/requests/' + encodeURIComponent(id) + '/peek', { key });
  if (r.status === 401) {
    const next = B + '/login/approve' + location.hash;
    body.innerHTML = `<p class="muted">This device isn't signed in to the hub, so it can't approve another one.</p>
      <a class="btn primary wide" style="display:grid;place-items:center" href="${B}/login?next=${encodeURIComponent(next)}">Sign in here first</a>`;
    return;
  }
  if (!r.ok) { body.innerHTML = `<p class="muted">${esc(j.error || 'This sign-in request ran out.')}</p>`; return; }
  if (j.state !== 'waiting') { body.innerHTML = '<p class="muted">This sign-in request was already answered, or it ran out.</p>'; return; }
  const where = j.where ? ' (' + esc(j.where) + ')' : '';
  body.innerHTML = `<p class="muted">Let this device sign in to your hub${j.site ? ' and open ' + esc(j.site) : ''}?</p>
    <div class="note"><b style="color:#fff">${esc(j.device)}</b><br>${esc(j.ip)}${where}<br><span class="dim small">Asked ${new Date(j.at).toLocaleTimeString()}</span></div>
    <p class="dim small">Approve only if it's the screen in front of you.</p>
    <div style="display:flex;gap:8px"><button class="btn primary" style="flex:1;height:36px" id="yes">Approve</button><button class="btn" style="flex:1;height:36px" id="no">Turn down</button></div>`;
  const answer = async (yes) => {
    err('');
    const { r: r2, j: j2 } = await post('/api/login/requests/' + encodeURIComponent(id), { answer: yes ? 'approve' : 'decline', key });
    if (!r2.ok) return err(j2.error || 'That didn\'t work');
    body.innerHTML = `<p class="muted">${yes ? 'Approved: the other screen signs in now.' : 'Turned down.'}</p><a class="btn wide" style="display:grid;place-items:center" href="${B || ''}/">Open the hub</a>`;
    history.replaceState(null, '', location.pathname); // the key is used up
  };
  $('#yes').onclick = () => answer(true);
  $('#no').onclick = () => answer(false);
}
load().catch((e) => err(e.message));
