'use strict';

// One live invitation per browser. The QR contains only a short-lived claim secret.
document.addEventListener('click', async (event) => {
  if (!event.target.closest('[data-phone-pair]')) return;
  if (location.protocol !== 'https:') { toast('Open RaidPilot at its HTTPS address to pair a phone.', 'bad'); return; }
  const options = {
    clipboard: 'Clipboard, codes, alerts, Wake and prompts',
    settings: 'Shared phone settings and their backups',
    sms: 'SMS upload after permission on the phone',
    timeline: 'Timeline recording and suggestions',
    places: 'Places and their files',
    apps: 'Phone app backup and reinstall',
    privacy: 'Phone privacy reports',
    share: 'Share to Shelf, Flowchat, Notes and Documents',
    folders: 'Folder sync with read and write access'
  };
  let services;
  try { services = await api('POST', '/api/phone-pair', {action: 'options'}); }
  catch (e) { toast(e.message, 'bad'); return; }
  for (const key of Object.keys(options)) if (!services.grants.includes(key)) delete options[key];
  const d = dialog(`<div class="body"><h3>Pair an Android phone</h3>
    <p>The phone will sign in as <b>${esc(services.user)}</b> and open the web pages this account can access. Choose the extra background access to give it.</p>
    <div id="pairChoices">${Object.entries(options).map(([id, text]) =>
      `<label style="display:block;padding:6px 0"><input type="checkbox" value="${id}" ${id === 'clipboard' ? 'checked' : ''}> ${esc(text)}</label>`).join('')}</div>
    <div id="pairStatus" role="status"></div></div><div class="foot">
    <button class="btn primary" id="pairProceed">Show QR</button><button class="btn" data-close>Cancel</button></div>`);
  const status = $('#pairStatus', d.el), next = $('#pairProceed', d.el);
  const call = (action, detail = {}) => api('POST', '/api/phone-pair', { action, id, ...detail });
  let id = '', timer, approved = false;
  const watch = new MutationObserver(() => {
    if (d.el.isConnected) return;
    watch.disconnect();
    clearTimeout(timer);
    if (id && !approved) call('cancel').catch(() => {});
  });
  watch.observe($('#dlg'), {childList: true});
  function error(e) { status.textContent = e.message; next.hidden = true; }
  async function poll() {
    if (!d.el.isConnected || approved) return;
    try {
      const data = await call('status');
      if (!data.device) { timer = setTimeout(poll, 1800); return; }
      status.innerHTML = `<h3>Check the phone</h3><p>${esc(data.device)} · ${esc(data.ip)}</p>
         <p>Approve only if the phone shows the same text and is in your hands.</p><h2>${esc(data.match)}</h2>`;
      next.textContent = 'Approve phone';
      next.hidden = false;
      next.disabled = false;
      next.onclick = async () => {
        next.disabled = true;
        try {
          await call('approve');
          approved = true;
          d.close();
          toast('Approved. Finish setup on your phone.');
        } catch (e) { error(e); }
      };
    } catch (e) { error(e); }
  }
  next.onclick = async () => {
    const grants = $$('input:checked', d.el).map((x) => x.value);
    if (!grants.length) { status.textContent = 'Select at least one phone service.'; return; }
    next.disabled = true;
    try {
      let data = await call('start', { grants });
      if (data.verify) {
        const code = await askCode('Confirm pairing', 'Verify your account to enroll a phone.', data.verify, false);
        if (!code || !d.el.isConnected) { next.disabled = false; return; }
        data = await call('start', { grants, code });
      }
      id = data.id;
      if (!d.el.isConnected) { await call('cancel'); return; }
      $('#pairChoices', d.el).textContent = grants.map((key) => options[key]).join(' · ');
      next.hidden = true;
      status.innerHTML = `<p>In RaidPilot on Android tap <b>Scan pairing QR</b>. Expires in two minutes. Keep this screen private.</p>${data.qr}`;
      // Keep each QR square on whole physical pixels, including high-density displays.
      const svg = $('svg', status);
      const units = svg.viewBox.baseVal.width, scale = window.devicePixelRatio || 1;
      const room = Math.min(380, status.clientWidth || 320);
      const width = units * Math.max(1, Math.floor(room * scale / units)) / scale;
      svg.style.cssText = `display:block;width:${width}px;max-width:100%;height:auto;margin:auto`;
      timer = setTimeout(poll, 1500);
    } catch (e) { status.textContent = e.message; next.disabled = false; }
  };
});
