'use strict';
const $ = (s) => document.querySelector(s);
const post = async (method, path, body) => {
  const r = await fetch(path, { method, headers: { 'X-S71': '1', 'Content-Type': 'application/json' }, body: body && JSON.stringify(body) });
  if (r.status === 401) { location.reload(); throw new Error('Sign in again.'); }
  const j = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(j.error || 'That didn\'t work.');
  return j;
};
const say = (text) => { $('#problem').textContent = text || ''; };

async function draw() {
  const { sessions } = await post('GET', '/api/sessions');
  $('#open').hidden = !sessions.length;
  $('#list').replaceChildren(...sessions.map((s) => {
    const row = document.createElement('div'), txt = document.createElement('div'), sub = document.createElement('div');
    row.className = 'row';
    txt.textContent = s.site || 'Blank page';
    sub.className = 'muted';
    sub.textContent = `Opened ${new Date(s.created).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}. Closes in ${Math.max(1, Math.round(s.left / 60))} min if you don't use it.`;
    txt.append(sub);
    const show = document.createElement('button'), close = document.createElement('button');
    show.textContent = 'Show';
    show.onclick = () => { location.href = `/s/${s.id}/`; };
    close.textContent = 'Close and wipe';
    close.onclick = async () => {
      close.disabled = true;
      await post('DELETE', '/api/sessions/' + s.id).catch((e) => say(e.message));
      say(''); draw();
    };
    row.append(txt, show, close);
    return row;
  }));
}
$('#go').onsubmit = async (e) => {
  e.preventDefault();
  say('');
  try { location.href = (await post('POST', '/api/sessions', { url: $('#url').value, mobile: matchMedia('(pointer: coarse)').matches && Math.min(screen.width, screen.height) < 600 })).page; } catch (err) { say(err.message); draw().catch(() => {}); }
};
draw().catch((e) => say(e.message));
setInterval(() => { if (!document.hidden) draw().catch(() => {}); }, 15000);
