'use strict';
// An invitation, or a link for a new password. Its key is after the # in the address, which a
// browser doesn't send by itself; it goes with these two requests only.
const $ = (s) => document.querySelector(s);
const key = location.hash.slice(1);

function showErr(msg) {
  $('#err').innerHTML = '';
  if (!msg) return;
  const d = document.createElement('div');
  d.className = 'err';
  d.textContent = msg;
  $('#err').appendChild(d);
}

async function post(path, body) {
  const r = await fetch(path, { method: 'POST', headers: { 'Content-Type': 'application/json', 'X-S71': '1' }, body: JSON.stringify(body) });
  const j = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(j.error || 'That didn\'t work. Try again.');
  return j;
}

(async () => {
  let d;
  try { d = await post('/api/join/look', { key }); } catch (e) { $('#sub').textContent = 'This link doesn\'t work'; showErr(e.message); return; }
  $('#sub').textContent = d.again ? 'Choose a new password' : 'Welcome';
  $('#hello').textContent = d.again ? `Hello ${d.name}. Your other devices are signed out when you save it.`
    : `Hello ${d.name}. Choose a password, and you're in.` + (d.services.length ? ` Open to you: ${d.services.join(', ')}.` : '');
  $('#user').value = d.user;
  $('#minText').textContent = `Password, at least ${d.min} characters`;
  if (d.signedIn) $('#here').textContent = 'Somebody is signed in to RaidPilot in this browser. That sign-in ends here if you go on.';
  $('#f').classList.remove('hidden');
  $('#p1').focus();
  $('#f').onsubmit = async (e) => {
    e.preventDefault();
    showErr('');
    if ($('#p1').value !== $('#p2').value) { showErr('The two passwords differ.'); return; }
    const b = $('#f button');
    b.disabled = true;
    try { await post('/api/join', { key, password: $('#p1').value }); location.replace('/'); } catch (x) { showErr(x.message); b.disabled = false; }
  };
})();
