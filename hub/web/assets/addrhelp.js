'use strict';
// "What do I write here?": an explanation next to every field that asks where something is, for people
// who never set up a server before. A field only says what it's about:
//
//   <input data-ah="radarr">
//
// and gets a button under it, wherever it's drawn. The words are in ADDR below. ArrDeck's own page (arrdeck_app.go) uses it too,
// so it takes nothing from hub.js but the few functions that both have.
//
// Kinds of addresses:
//   home     a program on the server, by its number: http://192.168.1.10:7878
//   outside  a name of its own that works from anywhere: https://vault.example.com
//   name     only the name, without https://
//   other    explained in its own words
(() => {
const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const ahKey = (where) => `<b>The API key</b> is a long password for programs. ${where}`;
const ADDR = window.ADDR = {
  radarr: { name: 'Radarr', port: 7878, find: /^(binhex-|hotio-)?radarr/i, next: ahKey('In Radarr: Settings, General, API Key. Copy it into the field next to this one, then press Test.') },
  sonarr: { name: 'Sonarr', port: 8989, find: /sonarr/i, next: ahKey('In Sonarr: Settings, General, API Key. Copy it into the field next to this one, then press Test.') },
  bazarr: { name: 'Bazarr', port: 6767, find: /bazarr/i, next: ahKey('In Bazarr, open Settings → General and copy the API key.') },
  prowlarr: { name: 'Prowlarr', port: 9696, find: /prowlarr/i, next: ahKey('In Prowlarr: Settings, General, API Key. Copy it into the field for it, then connect.') },
  mangarr: { name: 'Mangarr', port: 8787, find: /mangarr/i, next: ahKey('In Mangarr: Settings, API key. Then press Test.') },
  mangaharbor: { name: 'MangaHarbor', port: 3000, find: /mangaharbor/i, next: 'Press Test to see whether RaidPilot gets through.' },
  qbit: { name: 'qBittorrent', port: 8080, find: /qbittorrent/i, next: 'Then enter the user name and password of its Web UI. A new qBittorrent makes a password itself and writes it in its log: in Unraid, click its picture, then Logs. Change it in qBittorrent under Tools, Options, Web UI.' },
  isolated: { name: 'the isolated browser', port: 8192, find: /isolated|s71-browser/i, next: 'Then type the password that you gave the container, and save.' },
  fastmail: { name: 'the Fastmail container', port: 8193, find: /fastmail/i, next: 'Then type the password that you gave the container, and save.' },
  thunderbird: { name: 'Thunderbird', port: 8191, find: /thunderbird/i, next: 'Then type the password that you gave the container, and save.' },
  backrest: { name: 'Backrest', port: 9898, find: /backrest/i, next: 'Choose a name and a password for it. A new Backrest takes them as its own.' },
  immich: { name: 'Immich', port: 2283, find: /^immich(?!.*(machine|ml|postgres|redis|db|valkey))/i, next: ahKey('The steps are under “How to make the key”, below. Then press Connect.') },
  npm: { name: 'Nginx Proxy Manager', port: 81, find: /nginx.?proxy.?manager|^npm|proxy-?manager/i, next: 'Then the e-mail address and password you sign in there with. RaidPilot needs an administrator\'s account.',
    care: 'Nginx Proxy Manager has three doors. The two for visitors are usually 80 and 443. RaidPilot needs the third, where you see its own page: usually 81.' },
  pihole: { name: 'Pi-hole', port: 0, find: /pi-?hole/i, example: 'http://192.168.1.53', next: 'Then the password of its page. If you don\'t know it: in Unraid, click Pi-hole\'s picture, then Console, and type <span class="mono">pihole setpassword</span>.',
    care: 'Pi-hole often has an address all of its own, such as 192.168.1.53, without a number behind it. If its page needs /admin at the end, leave that out here.' },
  piholeDns: { kind: 'other', title: 'Where Pi-hole answers', html: `<p>Phones that are away from home ask Pi-hole through RaidPilot. Pi-hole answers such questions at its number, on door 53. That's nearly always the same number as Pi-hole's page.</p><p><b>Leave it as it is</b>, unless phones have no internet through the tunnel. Example: <span class="mono">192.168.1.53</span></p>` },
  ai: { name: 'your AI program', port: 11434, find: /ollama|llama|localai|open-?webui|lm-?studio/i, next: 'Next to it, type the name of the model, exactly as that program shows it. In Ollama, <span class="mono">ollama list</span> shows the names.', care: 'It\'s 11434 for Ollama, 1234 for LM Studio and 8080 for llama.cpp. If it runs on your PC and not on the server, use the PC\'s number, and allow connections from the network in that program.' },
  shots: { name: 'the browser that makes the pictures', port: 3000, find: /browserless|chrom/i, next: 'If you gave it a token (a password for programs), enter that too.' },
  unraid: { name: 'Unraid', port: 0, example: 'http://192.168.1.10', home: 1, next: 'Unraid\'s own page is on the server itself, so there\'s usually no number behind it. If yours has one, such as :8008, write it too.' },
  hubLocal: { name: 'RaidPilot', port: 8080, find: /^(s71-hub|raidpilot)/i, next: 'nginx uses it to ask RaidPilot whether somebody may come in, so it has to be the address at home and not the one outside.' },
  goes: { name: 'the program that should open', port: 0, example: '192.168.1.10:7878', next: 'You can leave out http://. RaidPilot tries both ways by itself.', any: 1 },
  serverIp: { kind: 'other', title: 'Your server\'s number', html: `<p>Every device at home has a number, its IP address. Your server's is at the top of the browser when you open Unraid at home, such as <span class="mono">192.168.1.10</span>.</p><p>With it saved here, a new site only needs the port: you write <span class="mono">7878</span>, and RaidPilot makes <span class="mono">192.168.1.10:7878</span> of it.</p><p>The number should never change. If your router gives the server a new one from time to time, set it to always give the same (often called “static lease” or “address reservation”).</p>` },

  hubPublic: { kind: 'outside', name: 'RaidPilot', sub: 'hub', port: 8080, now: 1, next: 'If you open RaidPilot at such an address already, it\'s the one at the top of your browser now.' },
  vault: { kind: 'outside', name: 'Vaultwarden', sub: 'vault', port: 8080, ws: 1, next: 'After saving, RaidPilot can add the site to Nginx Proxy Manager for you, tries the address and says what\'s missing. Then make your account at that address.', care: 'It can\'t be the address of RaidPilot itself, but it goes to the same place. Choose it for good: with another address later, every app has to sign in again and passkeys stop working.' },
  drop: { kind: 'outside', name: 'your guests', sub: 'share', port: 8186, next: 'Guests\' links then start with it. Your own address of RaidPilot stays unknown to them.' },
  isolatedPub: { kind: 'outside', name: 'the isolated browser', sub: 'browse', port: 8192, empty: 1, ws: 1 },
  mailPub: { kind: 'outside', name: 'your mail', sub: 'mail', port: 8193, empty: 1, ws: 1 },
  backrestPub: { kind: 'outside', name: 'Backrest', sub: 'backrest', port: 9898, empty: 1 },
  siteName: { kind: 'name', title: 'The name of the site', example: 'unraid.example.com', html: `<p>It's what you type in the browser to open the site from outside, without <span class="mono">https://</span> and without anything behind it.</p><p>The name has to go through nginx: it has to be one of your sites in Nginx Proxy Manager. If it isn't there yet, make it first, on the <a href="#/nginx" data-close>Nginx page</a>.</p>` },
  newSite: { kind: 'name', title: 'A name for the new site', example: 'films', html: `<p>Choose a short word that says what it is, such as <span class="mono">films</span> or <span class="mono">photos</span>. Your domain is put behind it: <span class="mono">films.example.com</span>. That's what you type in the browser later.</p><p><b>The name has to lead to your home.</b> In the settings of your domain (often Cloudflare, under DNS), there has to be an entry for it, or one with a star (<span class="mono">*.example.com</span>) that covers every name. You make that entry once.</p>` },
  domain: { kind: 'name', title: 'Your domain', example: 'example.com', html: '<p>The name you bought for your home, such as <span class="mono">example.com</span>. New sites then only need a short word in front of it.</p><p>No domain yet? You can buy one at Cloudflare or at any other seller, for about the price of a meal a year. Without one, everything still works at home, by numbers.</p>' },
  statusName: { kind: 'name', title: 'A name for the public page', example: 'status.example.com', html: '<p>With a name of its own, people see only this page there, and not where RaidPilot is. You can leave it empty: then the page is at the address of RaidPilot, under <span class="mono">/status</span>.</p><p>Make the name on the Nginx page (or in Cloudflare), and let it go to the same place as RaidPilot. Then write it here, without <span class="mono">https://</span>.</p>' },
  linkName: { kind: 'name', title: 'A short name for your links', example: 'go.example.com', html: '<p>Short links then look like <span class="mono">go.example.com/films</span>. You can leave it empty: links then start with RaidPilot\'s own address.</p><p>Make the name on the Nginx page, and let it go to the same place as RaidPilot. Then write it here, without <span class="mono">https://</span>.</p>' },
  appName: { kind: 'name', title: 'A name of its own for this app', example: 'files.example.com', html: '<p>You can leave this empty: the app opens from RaidPilot\'s menu anyway. With a name of its own, the app also opens at that address, after RaidPilot\'s sign-in.</p><p>Make the name on the Nginx page, and let it go to the same place as RaidPilot. Then write it here, without <span class="mono">https://</span>.</p>' },
  dnsName: { kind: 'name', title: 'The end of the phones\' names', example: 'dns.example.com', html: '<p>Each phone gets a secret name that ends in this, such as <span class="mono">k3f9….dns.example.com</span>, and asks Pi-hole there.</p><p>In the settings of your domain (often Cloudflare, under DNS), make an entry with a star, <span class="mono">*.dns.example.com</span>, that leads to your home. In Cloudflare its cloud has to be grey. Then write <span class="mono">dns.example.com</span> here, without the star.</p>' },
  syncName: { kind: 'name', title: 'Where your devices find RaidPilot', example: 'sync.example.com', html: '<p>Your devices ask RaidPilot where the others are. Write a name or a number they can reach it at.</p><p><b>Only at home:</b> your server\'s number, such as <span class="mono">192.168.1.10</span>.<br><b>From anywhere:</b> a name that leads to your home, such as <span class="mono">sync.example.com</span>. Ports 38400 and 38401 have to be forwarded to the server in your router. In Cloudflare the cloud next to the name has to be grey: it only passes on websites.</p>' },
  vpnName: { kind: 'name', title: 'Where phones find your home', example: 'vpn.example.com', html: '<p>Phones that are away connect to your home at this name. It has to lead to your router: make an entry for it in the settings of your domain (often Cloudflare, under DNS), with the cloud grey.</p><p>In your router, forward port <b>51820, UDP</b>, to your server. No domain? Many routers have a free name of their own, often called DDNS. You can also use the number that a “what is my IP” site shows, as long as it stays the same.</p>' },
  webdav: { kind: 'other', title: 'The WebDAV address', html: `<p>WebDAV is a way for programs to keep files on a server. Your cloud has an address just for that, which is longer than the one you open in the browser:</p>
    <table class="t small"><tr><th>Nextcloud</th><td class="mono">https://cloud.example.com/remote.php/dav/files/YOURNAME/</td></tr><tr><th>Koofr</th><td class="mono">https://app.koofr.net/dav/Koofr</td></tr><tr><th>FastDAV in RaidPilot</th><td>is shown on FastDAV's page</td></tr></table>
    <p>In Nextcloud it's also under Files, then Files settings, at the bottom left.</p><p>For the password, make one just for this in your cloud (often called “app password”), and don't use your normal one.</p>` },
  podMove: { kind: 'other', title: 'The address of your cloud', html: '<p>The address that you open in the browser to get to your Nextcloud, such as <span class="mono">https://cloud.example.com</span>. Leave out everything after the name.</p><p>For the password, make one just for this: in Nextcloud, your picture, Personal settings, Security, and at the bottom “Create new app password”.</p>' },
};

const ahPart = (big, small) => `<span class="ah-part"><b class="mono">${esc(big)}</b><small>${small}</small></span>`;
function ahAddress(x, value) {
  const eg = x.example || `http://192.168.1.10:${x.port}`, m = /^(https?:\/\/)?([^:/]+)(:\d+)?/.exec(eg);
  return `<div class="ah-parts" role="img" aria-label="Example: ${esc(eg)}">${m[1] ? ahPart(m[1], 'always the same') : ''}${ahPart(m[2], x.name === 'Pi-hole' ? 'Pi-hole\'s number' : 'your server\'s number, its IP address')}${m[3] ? ahPart(m[3], `the door of ${esc(x.name)}, its port`) : ''}</div>`;
}
const AH_WORDS = {
  home: (x) => `<p>RaidPilot has to know where ${esc(x.name)} is in your home. That's a number and not a name:</p>${ahAddress(x)}
      ${x.care ? `<p>${x.care}</p>` : ''}
      <div data-ahfound></div>
      <h4>Find it yourself</h4>
      <ol>${x.home ? '<li>Open Unraid at home, as you always do.</li><li>Look at the top of the browser. What stands there, up to the first single /, is the address. Copy it.</li>' : `<li>Open Unraid, and there the <b>Docker</b> tab.</li><li>Click the picture of ${x.any ? 'the program' : esc(x.name)}, then <b>WebUI</b>. Its page opens.</li><li>Look at the top of the browser. The address up to the first single / is what you need, such as <span class="mono">${esc(x.example || `http://192.168.1.10:${x.port}`)}</span>. Copy it.</li>`}<li>Paste it here.</li></ol>
      ${x.home ? '' : '<p class="small muted">No WebUI in the menu? The same is in the container\'s row, under LAN IP:Port. Write <span class="mono">http://</span> in front of it.</p>'}
      <h4>What doesn't work</h4>
      <ul><li><span class="mono">localhost</span> and <span class="mono">127.0.0.1</span>. They mean “this program itself”, so RaidPilot would look inside its own container.</li>
        ${x.home ? '' : '<li>An address that starts with <b>172.17</b>. It\'s Docker\'s own and changes.</li><li>If the program has a number all of its own (Unraid\'s network type br0 or macvlan), RaidPilot may not get through. Then switch on <b>Host access to custom networks</b> in Unraid, under Settings, Docker.</li>'}</ul>
      <h4>What to do next</h4><p>${x.next}</p>`,
  outside: (x) => `${x.empty ? '<p><b>You can leave this empty.</b> It\'s only for when you open it from outside your home, or when RaidPilot itself has an https address: a browser then doesn\'t show a page without https inside it.</p>' : ''}
      <p>This is an address of its own for ${esc(x.name)} that works from anywhere, not only at home. It's a name and not a number:</p>
      <div class="ah-parts" role="img" aria-label="Example: https://${x.sub}.example.com">${ahPart('https://', 'always the same: it keeps strangers from reading along')}${ahPart(x.sub, 'a word you choose')}${ahPart('.example.com', 'the domain you own')}</div>
      ${x.care ? `<p>${x.care}</p>` : ''}
      ${x.now && location.protocol === 'https:' ? `<div class="card ah-found"><div class="row"><span class="grow">You're at <b class="mono">${esc(location.origin)}</b> now.</span><button class="btn sm primary" type="button" data-ahuse="${esc(location.origin)}">Use this</button></div></div>` : ''}
      <h4>How to get one</h4>
      <ol><li><b>A domain.</b> If you don't have one, buy one, for example at Cloudflare. It costs about as much as a meal, each year.</li>
        <li><b>The name.</b> In the settings of your domain, under DNS, make an entry for <span class="mono">${x.sub}</span> that leads to your home. An entry with a star (<span class="mono">*</span>) covers every name at once.</li>
        <li><b>The way to the program.</b> ${window.hubHasNginx?.() ? 'On the <a href="#/nginx" data-close>Nginx page</a>' : 'In Nginx Proxy Manager'}, add a site: name <span class="mono">${x.sub}</span>, and it goes to <span class="mono">192.168.1.10:${x.port}</span>, with your server's own number.${x.ws ? ' Leave WebSockets on.' : ''} That also gets the certificate, which makes https work.</li>
        <li><b>Write the address here</b>, with <span class="mono">https://</span> in front and nothing after the name.</li></ol>
      <p class="small muted">With a Cloudflare Tunnel, step 2 and 3 are one: add a public hostname there that goes to the same place.</p>
      <h4>What to do next</h4><p>${x.next ? x.next + ' ' : ''}Try it on your phone with Wi-Fi switched off: if the page opens, everything is right.</p>`,
  name: (x) => `${x.html}<p>Example: <span class="mono">${esc(x.example)}</span></p>`,
  other: (x) => x.html,
};

// ahOpen shows the explanation for a field, and can fill it in.
window.ahOpen = ahOpen;
function ahOpen(input) {
  const x = ADDR[input.dataset.ah], kind = x.kind || 'home', now = () => input.value.trim();
  const title = x.title || (kind === 'outside' ? `An address for ${x.name}` : `The address of ${x.name}`);
  const d = window.hubDialog(`<div class="body ah-body"><h3>${esc(title)}</h3>${AH_WORDS[kind](x)}</div>
    <div class="foot">${kind === 'home' || kind === 'outside' ? '<button class="btn" type="button" data-ahtry>Open what I wrote</button>' : ''}<button class="btn primary" type="button" data-close>Got it</button></div>`);
  const use = (v) => { input.value = v; input.dispatchEvent(new Event('input', { bubbles: true })); input.dispatchEvent(new Event('change', { bubbles: true })); d.close(); input.focus(); };
  d.el.addEventListener('click', (e) => { const b = e.target.closest('[data-ahuse]'); if (b) use(b.dataset.ahuse); });
  const tryIt = d.el.querySelector('[data-ahtry]');
  if (tryIt) {
    tryIt.disabled = !now();
    tryIt.title = now() ? `Opens ${now()} in a new tab. If its page shows, the address is right.` : 'Nothing is written in the field yet';
    tryIt.onclick = () => { const v = /^https?:\/\//i.test(now()) ? now() : 'http://' + now(); try { window.open(new URL(v).href, '_blank', 'noopener'); } catch { window.hubToast('That isn\'t an address yet', 'bad'); } };
  }
  const box = d.el.querySelector('[data-ahfound]');
  if (!box || !(x.find || x.any)) return;
  box.innerHTML = '<div class="card ah-found muted"><span class="spin"></span> Looking on your server…</div>';
  fetch('/api/containers', { credentials: 'same-origin' }).then(async (a) => {
    const r = await a.json();
    if (!a.ok) throw new Error(r.error);
    const all = r.containers.filter((c) => c.at && (x.any || x.find.test(c.name))).map((c) => ({ ...c, at: x.any || /^https?:/.test(c.at) ? c.at : 'http://' + c.at }));
    box.innerHTML = all.length ? `<div class="card ah-found"><b>RaidPilot found ${all.length === 1 ? 'it' : 'these'} on your server</b>${all.map((c) => `<div class="row"><span class="grow">${esc(c.name)}: <span class="mono">${esc(c.at)}</span>${c.running ? '' : ' <span class="pill warn">not running</span>'}</span><button class="btn sm primary" type="button" data-ahuse="${esc(c.at)}">Use this</button></div>`).join('')}</div>`
      : `<div class="card ah-found muted">RaidPilot looked on your server and found nothing with that name. Maybe it has another name or runs elsewhere, or it isn't installed yet: get it in Unraid under <b>Apps</b>.</div>`;
  }).catch(() => { box.innerHTML = '<div class="card ah-found muted">RaidPilot can look for it by itself once it knows Unraid: enter Unraid\'s address and key in the container settings (UNRAID_URL and UNRAID_API_KEY).</div>'; });
}

// Every field with data-ah gets its button, also in dialogs and after a page is drawn again.
function ahWire(root) {
  for (const i of root.querySelectorAll?.('input[data-ah]:not([data-ahok])') || []) {
    if (!ADDR[i.dataset.ah]) continue;
    i.dataset.ahok = '1';
    const b = document.createElement('button');
    b.type = 'button'; b.className = 'ah-ask'; b.textContent = 'What do I write here?';
    b.onclick = (e) => { e.preventDefault(); ahOpen(i); };
    if (i.closest('.setting')) { // beside the field there: the button goes under the words
      (i.closest('.setting').querySelector('.txt') || i.parentElement).appendChild(b);
    } else i.closest('.ng-suf, label') ? i.closest('label')?.insertAdjacentElement('beforeend', b) : i.insertAdjacentElement('afterend', b);
  }
}
new MutationObserver((l) => { for (const m of l) for (const n of m.addedNodes) if (n.nodeType === 1) ahWire(n.parentElement || n); }).observe(document.documentElement, { childList: true, subtree: true });
})();
