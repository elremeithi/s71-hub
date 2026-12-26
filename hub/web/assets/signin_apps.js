'use strict';
// Settings → Sign-in for apps: other apps on the server that take the hub's sign-in as theirs, over
// OpenID Connect (oidc.go). Uses the helpers in hub.js, which is loaded after this.

// What each app needs. back: where it has the browser sent back to, from the address people open it
// at. how: the steps in the app itself, with v = { issuer, id, secret, url }.
const saCopy = (label, value) => `<li>${esc(label)}: <code class="sa-val">${esc(value)}</code> <button class="btn sm link" data-copy="${esc(value)}" aria-label="Copy ${esc(label)}">Copy</button></li>`;
const saText = (lines) => `<div class="sa-text"><pre class="sv-script" tabindex="0">${esc(lines.join('\n'))}</pre><button class="btn sm" data-copy="${esc(lines.join('\n'))}">Copy the text</button></div>`;
const saVars = 'In Unraid: the container\'s <b>Edit</b> page, <b>Add another Path, Port, Variable</b>, one Variable for each line.';
const SA_KINDS = {
  immich: { name: 'Immich', eg: 'https://photos.example.com', mail: true, back: (u) => [u + '/auth/login', u + '/user-settings'], also: ['app.immich:///oauth-callback'],
    how: (v) => `<li>In Immich, signed in as its admin, open <b>Administration → Settings → Authentication Settings → OAuth</b> and switch it on.</li>${saCopy('Issuer URL', v.issuer)}${saCopy('Client ID', v.id)}${saCopy('Client secret', v.secret)}
      <li>Scope: <code>openid email profile</code>. Button text: <code>Sign in with RaidPilot</code>. Leave the rest as it is, and save.</li>
      <li>Sign in with the new button. An Immich account with the same e-mail address becomes that person's; for anyone else Immich makes a new one (<b>Auto Register</b>).</li>` },
  jellyfin: { name: 'Jellyfin', eg: 'https://tv.example.com', back: (u) => [u + '/sso/OID/redirect/raidpilot'],
    how: (v) => `<li>Jellyfin needs a plugin for this. In <b>Dashboard → Plugins</b>, add this repository, then install <b>SSO-Auth</b> from the catalog and restart Jellyfin:</li>${saCopy('Repository', 'https://raw.githubusercontent.com/9p4/jellyfin-plugin-sso/manifest-release/manifest.json')}
      <li>Open the plugin's settings and add a provider named <code>raidpilot</code>, exactly so.</li>${saCopy('OID Endpoint', v.issuer)}${saCopy('OpenID Client ID', v.id)}${saCopy('OID Secret', v.secret)}
      <li><b>Enabled</b>, <b>Enable Authorization by Plugin</b> and <b>Enable All Folders</b>: on. Roles: <code>raidpilot-users</code>. Admin Roles: <code>raidpilot-admins</code>. Role Claim: <code>groups</code>. Request Additional Scopes: <code>groups</code>. Default username claim: <code>preferred_username</code>. Scheme Override: <code>https</code>, if Jellyfin's address starts with that.</li>
      ${v.url ? saCopy('Sign in at', v.url + '/sso/OID/start/raidpilot') : ''}<li>TV and phone apps can't show this page: they use Jellyfin's Quick Connect, or its own password.</li>` },
  openwebui: { name: 'Open WebUI', eg: 'https://ai.example.com', mail: true, back: (u) => [u + '/oauth/oidc/callback'],
    how: (v) => `<li>Give the Open WebUI container these variables, then start it again. ${saVars}</li>${saText([`WEBUI_URL=${v.url || 'https://ai.example.com'}`, 'ENABLE_OAUTH_SIGNUP=true', 'OAUTH_MERGE_ACCOUNTS_BY_EMAIL=true', `OAUTH_CLIENT_ID=${v.id}`, `OAUTH_CLIENT_SECRET=${v.secret}`, `OPENID_PROVIDER_URL=${v.issuer}/.well-known/openid-configuration`, 'OAUTH_PROVIDER_NAME=RaidPilot', 'OAUTH_SCOPES=openid email profile', 'OAUTH_CODE_CHALLENGE_METHOD=S256'])}
      <li>An account with the same e-mail address becomes that person's.</li>` },
  paperless: { name: 'Paperless-ngx', eg: 'https://papers.example.com', mail: true, back: (u) => [u + '/accounts/oidc/raidpilot/login/callback/'],
    how: (v) => `<li>Give the Paperless container these variables, then start it again. ${saVars} <code>PAPERLESS_URL</code> has to be set to Paperless's own address too.</li>${saText(['PAPERLESS_APPS=allauth.socialaccount.providers.openid_connect', 'PAPERLESS_SOCIALACCOUNT_PROVIDERS=' + JSON.stringify({ openid_connect: { SCOPE: ['openid', 'profile', 'email'], OAUTH_PKCE_ENABLED: true, APPS: [{ provider_id: 'raidpilot', name: 'RaidPilot', client_id: v.id, secret: v.secret, settings: { server_url: v.issuer, token_auth_method: 'client_secret_basic' } }] } })])}
      <li>To use the account you have: sign in the old way once, open your profile there and connect RaidPilot.</li>` },
  audiobookshelf: { name: 'Audiobookshelf', eg: 'https://books.example.com', back: (u) => [u + '/auth/openid/callback', u + '/auth/openid/mobile-redirect'],
    how: (v) => `<li>In Audiobookshelf open <b>Settings → Authentication</b>, switch on <b>OpenID Connect Authentication</b>, enter the issuer and press <b>Auto-populate</b>.</li>${saCopy('Issuer URL', v.issuer)}${saCopy('Client ID', v.id)}${saCopy('Client secret', v.secret)}
      <li>Signing algorithm: <code>RS256</code>. Subfolder for redirect URLs: <code>None</code>. Match existing users by: <b>username</b>, when they have the same one in both. Leave password sign-in on until this works.</li>` },
  mealie: { name: 'Mealie', eg: 'https://recipes.example.com', mail: true, back: (u) => [u + '/login'],
    how: (v) => `<li>Give the Mealie container these variables, then start it again. ${saVars}</li>${saText(['OIDC_AUTH_ENABLED=true', 'OIDC_SIGNUP_ENABLED=true', `OIDC_CONFIGURATION_URL=${v.issuer}/.well-known/openid-configuration`, `OIDC_CLIENT_ID=${v.id}`, `OIDC_CLIENT_SECRET=${v.secret}`, 'OIDC_PROVIDER_NAME=RaidPilot', 'OIDC_USER_GROUP=raidpilot-users', 'OIDC_ADMIN_GROUP=raidpilot-admins'])}` },
  grafana: { name: 'Grafana', eg: 'https://graphs.example.com', mail: true, back: (u) => [u + '/login/generic_oauth'],
    how: (v) => `<li>Give the Grafana container these variables, then start it again. ${saVars}</li>${saText([`GF_SERVER_ROOT_URL=${v.url || 'https://graphs.example.com'}`, 'GF_AUTH_GENERIC_OAUTH_ENABLED=true', 'GF_AUTH_GENERIC_OAUTH_NAME=RaidPilot', `GF_AUTH_GENERIC_OAUTH_CLIENT_ID=${v.id}`, `GF_AUTH_GENERIC_OAUTH_CLIENT_SECRET=${v.secret}`, 'GF_AUTH_GENERIC_OAUTH_SCOPES=openid profile email groups', `GF_AUTH_GENERIC_OAUTH_AUTH_URL=${v.issuer}/oidc/authorize`, `GF_AUTH_GENERIC_OAUTH_TOKEN_URL=${v.issuer}/oidc/token`, `GF_AUTH_GENERIC_OAUTH_API_URL=${v.issuer}/oidc/userinfo`, 'GF_AUTH_GENERIC_OAUTH_LOGIN_ATTRIBUTE_PATH=preferred_username', 'GF_AUTH_GENERIC_OAUTH_NAME_ATTRIBUTE_PATH=name', 'GF_AUTH_GENERIC_OAUTH_USE_PKCE=true', "GF_AUTH_GENERIC_OAUTH_ROLE_ATTRIBUTE_PATH=contains(groups[], 'raidpilot-admins') && 'Admin' || 'Viewer'"])}` },
  vaultwarden: { name: 'Vaultwarden', eg: 'https://vault.example.com', mail: true, back: (u) => [u + '/identity/connect/oidc-signin'],
    how: (v) => `<li>Give the Vaultwarden container these variables, then start it again. ${saVars}</li>${saText(['SSO_ENABLED=true', 'SSO_ONLY=false', `SSO_AUTHORITY=${v.issuer}`, 'SSO_SCOPES=email profile', 'SSO_PKCE=true', 'SSO_AUTH_ONLY_NOT_SESSION=true', `SSO_CLIENT_ID=${v.id}`, `SSO_CLIENT_SECRET=${v.secret}`])}
      <li>The master password stays: it's what unlocks the vault, and only you know it.</li>` },
  '': { name: 'Another app', eg: 'https://app.example.com', back: null,
    how: (v) => `<li>In the app's settings look for <b>OpenID Connect</b>, <b>OIDC</b>, <b>OAuth</b> or <b>SSO</b>, and enter these. Most apps need the first three.</li>${saCopy('Issuer', v.issuer)}${saCopy('Client ID', v.id)}${saCopy('Client secret', v.secret)}${saCopy('Discovery address', v.issuer + '/.well-known/openid-configuration')}${saCopy('Authorization address', v.issuer + '/oidc/authorize')}${saCopy('Token address', v.issuer + '/oidc/token')}${saCopy('User info address', v.issuer + '/oidc/userinfo')}${saCopy('Keys address (JWKS)', v.issuer + '/oidc/keys')}
      <li>Scopes: <code>openid profile email</code>, and <code>groups</code> if the app can use groups: you're in <code>raidpilot-admins</code> and <code>raidpilot-users</code>, everybody else is in <code>raidpilot-users</code>. Signing algorithm: <code>RS256</code>.</li>` },
};
const saKind = (k) => SA_KINDS[k] || SA_KINDS[''];
const saLines = (t) => t.split('\n').map((x) => x.trim()).filter(Boolean);
const saBase = (u) => { u = u.trim().replace(/\/+$/, ''); return u && !/^https?:\/\//i.test(u) ? 'https://' + u : u; };

async function pageSignInApps(el, pg) {
  let d, checked = null;
  const load = async () => { d = await api('GET', '/api/oidc'); draw(); };

  function draw() {
    if (pg.dead) return;
    const ready = !!d.issuer;
    el.innerHTML = `<div class="pb-head"><h1>Sign-in for apps</h1><div style="flex:1"></div><a class="btn" href="#/settings">← Settings</a></div>
      <p class="sub">Apps such as Immich or Jellyfin can take your RaidPilot sign-in instead of a password of their own: they get a <b>Sign in with RaidPilot</b> button. It works with apps that support OpenID Connect, also called OIDC, OAuth or SSO. For sites that can't do that, use the <a href="#/settings/gateway">Gateway</a>.</p>
      <h2>RaidPilot, as the apps see it</h2>
      <div class="card"><div class="row gw-addr">
        <label class="f grow"><span>Its own https address, where you sign in</span><input class="inp" id="saIssuer" data-ah="hubPublic" value="${esc(d.issuer || d.suggest)}" placeholder="https://hub.example.com" autocapitalize="off" spellcheck="false"></label>
        <label class="f grow"><span>Your e-mail address in the apps</span><input class="inp" id="saMail" type="email" value="${esc(d.mail)}" placeholder="you@example.com" autocapitalize="off" spellcheck="false"></label>
        <button class="btn ${ready ? '' : 'primary'}" id="saSave">Save</button></div>
        <p class="dim small" style="margin:0">Many apps find your account by its e-mail address, so enter the one you use there. Only the apps you add below get to see it.${d.apps.length ? ' If you change the first address, set it in each app again.' : ''}</p>
        ${ready ? `<div class="row" style="margin-top:12px"><button class="btn sm" id="saCheck">Check the address</button>${checked ? `<span class="pill ${checked.ok ? 'ok' : 'bad'}">${checked.ok ? 'Works' : 'Not reachable'}</span>` : ''}</div>${checked ? `<div class="${checked.ok ? 'note' : 'err'}" style="margin-top:8px">${esc(checked.text)}</div>` : ''}` : ''}</div>
      <div class="row" style="margin:22px 0 8px"><h2 style="margin:0;flex:1">Apps</h2><button class="btn ${ready ? 'primary' : ''}" id="saNew" ${ready ? '' : 'disabled title="Save the address first"'}>Add an app</button></div>
      <div class="cards">${d.apps.map((a) => `<div class="card" data-app="${esc(a.id)}"><div class="row"><div class="grow"><b>${esc(a.name)}</b> ${a.used ? `<span class="pill ok">Last sign-in ${ago(a.used)}</span>` : '<span class="pill warn">Not used yet</span>'}
          <div class="muted small">${a.url ? `<a href="${esc(a.url)}" target="_blank" rel="noopener">${esc(a.url.replace(/^https?:\/\//, ''))}</a> · ` : ''}${a.strong ? 'asks again, only your phone\'s prompt or a passkey' : a.again ? 'asks again' : 'opens for a signed-in browser'}${a.people ? ` · open to ${a.people} other${a.people === 1 ? '' : 's'}` : ' · only you'}</div></div>
          <div class="row gw-btns"><button class="btn sm" data-do="setup">Steps</button><button class="btn sm" data-do="edit">Edit</button><button class="btn sm danger" data-do="remove">Remove</button></div></div>
          ${a.strong && !d.phones && !d.passkeys ? '<div class="err">Nobody can open it yet: it takes your phone\'s prompt or a passkey, and neither is set up.</div>' : ''}</div>`).join('') || '<p class="muted small" style="margin:0">None yet.</p>'}</div>
      <p class="dim small" style="margin-top:14px">An app is only for you until you open it to somebody under <a href="#/settings/people">People</a>. After signing in, an app keeps a sign-in of its own: to end one that's open, sign out in the app. Keep one way in without RaidPilot, such as the app's own admin password, for a day the hub isn't running.</p>`;
    $('#saSave', el).onclick = async () => {
      const body = { issuer: $('#saIssuer', el).value, mail: $('#saMail', el).value };
      const a = await askSignInCode(d, 'Save how apps see RaidPilot');
      if (!a) return;
      try { d = await api('PUT', '/api/oidc', { ...body, code: a.code }); checked = null; toast('Saved'); draw(); } catch (e) { toast(e.message, 'bad'); }
    };
    $('#saNew', el).onclick = () => edit(null);
    const ck = $('#saCheck', el);
    if (ck) ck.onclick = async () => { ck.disabled = true; ck.textContent = 'Checking…'; try { checked = await api('POST', '/api/oidc/check'); } catch (e) { toast(e.message, 'bad'); } draw(); };
  }

  function edit(a) {
    const v = a || { name: '', kind: 'immich', url: '', back: [], again: false, strong: false };
    const totp = d.codeKind === 'totp';
    const dl = dialog(`<div class="body"><h3>${a ? 'Edit ' + esc(a.name) : 'Add an app'}</h3>
      ${a ? '' : `<label class="f"><span>App</span><select class="inp" id="saKind">${Object.entries(SA_KINDS).map(([k, x]) => `<option value="${k}">${esc(x.name)}</option>`).join('')}</select></label>`}
      <label class="f"><span>Name</span><input class="inp" id="saName" maxlength="40" value="${esc(v.name)}"></label>
      <label class="f"><span id="saUrlText"></span><textarea class="inp" id="saUrl" rows="2" autocapitalize="off" spellcheck="false"></textarea></label>
      <label class="f"><span>Where the app has people sent back to, one per line</span><textarea class="inp mono small" id="saBack" rows="4" autocapitalize="off" spellcheck="false"></textarea><span class="dim small" style="margin-top:4px" id="saBackText"></span></label>
      <label class="switch" style="margin:4px 0 14px"><input type="checkbox" id="saAgain" ${v.again ? 'checked' : ''}><span>Ask again<br><span class="muted small">Being signed in to RaidPilot isn't enough: each sign-in to the app takes your phone's prompt, a passkey or your password. For apps that can do harm.</span></span></label>
      <label class="switch" style="margin:4px 0 14px"><input type="checkbox" id="saStrong" ${v.strong ? 'checked' : ''}><span>Not with the password<br><span class="muted small">Only your phone's prompt or a passkey opens it. Then it's yours alone: it can't be opened to other people.</span></span></label>
      <label class="f"><span>${totp ? 'Code from your authenticator app' : 'Your password'}</span><input class="inp" id="saCode" ${totp ? 'inputmode="numeric" autocomplete="one-time-code" maxlength="8"' : 'type="password" autocomplete="current-password"'}></label>
      <div class="gw-err" role="alert"></div></div>
      <div class="foot"><button class="btn primary" id="saOk">${a ? 'Save' : 'Add it'}</button><button class="btn" data-close>Cancel</button></div>`);
    const q = (id) => $(id, dl.el);
    const url = q('#saUrl'), back = q('#saBack'), name = q('#saName');
    let kind = v.kind, named = !!a, typed = !!a;
    url.value = v.url; back.value = v.back.join('\n');
    const fill = () => { // what the app's kind and address say, until somebody types their own
      const k = saKind(kind);
      if (!named) name.value = kind ? k.name : '';
      q('#saUrlText').textContent = a ? 'Where you open it' : 'Where you open it. More than one address: one per line';
      url.placeholder = k.eg;
      q('#saBackText').textContent = k.back ? 'Filled in from the address above. An app is sent nowhere else.' : 'The app\'s own page or guide names it: "redirect URI" or "callback URL".';
      if (!typed && k.back) back.value = [...saLines(url.value).flatMap((u) => k.back(saBase(u))), ...(k.also || [])].join('\n');
      else if (!typed) back.value = '';
    };
    if (!a) q('#saKind').onchange = (e) => { kind = e.target.value; typed = false; fill(); };
    name.oninput = () => { named = true; };
    url.oninput = fill;
    back.oninput = () => { typed = true; };
    fill();
    (a ? name : url).focus();
    const strong = q('#saStrong'), again = q('#saAgain');
    strong.onchange = () => { if (strong.checked) again.checked = true; };
    again.onchange = () => { if (!again.checked) strong.checked = false; };
    q('#saOk').onclick = async () => {
      const body = { name: name.value, kind, url: saBase(saLines(url.value)[0] || ''), back: saLines(back.value), again: again.checked, strong: strong.checked, code: q('#saCode').value.trim() };
      try {
        const r = await api(a ? 'PUT' : 'POST', '/api/oidc/apps' + (a ? '/' + a.id : ''), body);
        dl.close();
        await load();
        if (!a) steps(d.apps.find((x) => x.id === r.id), r.secret);
      } catch (e) { const b = $('.gw-err', dl.el); b.innerHTML = `<div class="err">${esc(e.message)}</div>`; b.scrollIntoView({ block: 'nearest' }); }
    };
  }

  // steps shows what to enter in the app. The secret is there only right after it was made.
  function steps(a, secret) {
    const k = saKind(a.kind);
    const dl = dialog(`<div class="body"><h3>Set up ${esc(a.name)}</h3>
      ${secret ? '<div class="note">The client secret below isn\'t shown again. Don\'t post it anywhere.</div>' : '<div class="note">The client secret was shown when it was made. If you need it again, make a new one: the old one stops working then.</div>'}
      ${k.mail && !d.mail ? '<div class="err">This app needs an e-mail address. Enter yours on this page first.</div>' : ''}
      <ol class="sv-steps small">${k.how({ issuer: d.issuer, id: a.id, secret: secret || '(the client secret)', url: a.url })}</ol>
      <p class="dim small" style="margin-bottom:0">Try it in a private window, and keep the app's own sign-in until it works.</p></div>
      <div class="foot">${secret ? '' : '<button class="btn" id="saAnew">Make a new secret</button>'}<button class="btn primary" data-close>Done</button></div>`, { wide: true });
    $$('[data-copy]', dl.el).forEach((b) => { b.onclick = async () => {
      try { await navigator.clipboard.writeText(b.dataset.copy); toast('Copied'); } catch { const t = b.parentNode.querySelector('code, pre'); getSelection().selectAllChildren(t); toast('Press Ctrl+C to copy the selected text'); }
    }; });
    const anew = $('#saAnew', dl.el);
    if (anew) anew.onclick = async () => {
      const c = await askSignInCode(d, 'Make a new secret for ' + a.name, '<p class="muted">Nobody can sign in to the app with RaidPilot until you enter the new one there.</p>');
      if (!c) return;
      try { const r = await api('POST', `/api/oidc/apps/${a.id}/secret`, { code: c.code }); dl.close(); steps(a, r.secret); } catch (e) { toast(e.message, 'bad'); }
    };
  }

  el.addEventListener('click', async (e) => {
    const b = e.target.closest('[data-do]');
    const a = b && d.apps.find((x) => x.id === b.closest('[data-app]').dataset.app);
    if (!a) return;
    if (b.dataset.do === 'setup') steps(a);
    else if (b.dataset.do === 'edit') edit(a);
    else if (await confirmBox('Remove ' + a.name + '?', 'Nobody can sign in to it with RaidPilot any more. Be sure the app\'s own sign-in works first. Whoever is signed in there now stays signed in.', 'Remove', true)) {
      try { await api('DELETE', '/api/oidc/apps/' + a.id); toast('Removed'); await load(); } catch (x) { toast(x.message, 'bad'); }
    }
  });
  await load();
}
