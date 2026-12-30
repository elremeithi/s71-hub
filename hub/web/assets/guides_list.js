'use strict';
// The setup guides themselves: what each service needs the first time. How they're shown, and what
// the parts of a step mean, is in guides.js; which steps are done, in guides.go.
// Write for someone who never set up a server: one thing per step, the exact names on the screen.
const gdHome = (port = '', scheme = 'http') => `${scheme}://${Guide.g.home || '192.168.1.10'}${port ? ':' + port : ''}`;
const gdCopy = (text) => `<span class="gd-cp"><code>${esc(text)}</code><button class="btn sm" type="button" data-cp="${esc(text)}">Copy</button></span>`;
const gdSet = (rows) => `<ol><li>In Unraid: <b>Docker</b>, click the picture of <b>S71-Hub</b>, then <b>Edit</b>.</li>${rows.map((r) => `<li>${r}</li>`).join('')}<li>Press <b>Apply</b> at the bottom. RaidPilot starts again, which takes about a minute.</li></ol>`;
const gdAdvanced = 'Switch on <b>Advanced View</b> at the top right to see it.';
const gdDone = (step) => Guide.g.done?.has(step);

const GUIDE_GROUPS = [['start', 'Start here'], ['files', 'Files, notes and papers'], ['life', 'Calendar, photos, places and passwords'], ['media', 'Shows, podcasts and links'], ['net', 'Network and safety'], ['more', 'More']];

const GUIDES = [
  // ---------------------------------------------------------------- start here
  { id: 'unraid', name: 'Dashboard', icon: 'raidpilot', page: 'home', go: 'home', group: 'start', first: true, svc: 'raidpilot',
    short: 'Let RaidPilot see your server: disks, containers, temperatures.',
    what: 'Dashboard shows how your Unraid server is doing. For that, Unraid gives RaidPilot a key: a long password for programs.',
    need: ['Unraid\'s own page, open in another tab', 'About five minutes'],
    steps: [
      { id: 'key', t: 'Give RaidPilot a key to look', no: 'RaidPilot has no key yet. Check that both the address and the key are filled in, and that you pressed Apply. Give it a minute.',
        h: () => `<p>First make the key:</p><ol><li>In Unraid: <b>Settings → Management Access → API Keys → Create</b>.</li>
          <li>Name it <b>RaidPilot display</b> and give it the role <b>Viewer</b>. It can then look, and change nothing.</li><li>Copy the key it shows.</li></ol>
          <p>Then hand it to RaidPilot:</p>${gdSet(['<b>Dashboard: Unraid address</b>: the address you open Unraid with, for example <code>' + esc(gdHome()) + '</code>.', '<b>Dashboard: Unraid API key</b>: paste the key.'])}` },
      { id: 'actions', opt: true, t: 'A second key, to change things', no: 'RaidPilot doesn\'t have the second key yet. After Apply, give it a minute.',
        h: () => `<p>With the first key you can only look. With this one you can also start and stop containers and VMs from RaidPilot.</p>
          <ol><li>In Unraid: <b>Settings → Management Access → API Keys → Create</b> again. Name it <b>RaidPilot changes</b>.</li>
          <li>Give it <b>no role</b>, only these permissions:<ul><li><b>Docker</b>: read, update, delete</li><li><b>VMs</b>: read, update</li><li><b>Array</b>: read, update</li><li><b>Notifications</b>: read, create, update, delete</li><li><b>Me</b>: read</li></ul></li></ol>
          ${gdSet(['<b>Dashboard: Unraid API key for changes</b>: paste this second key.'])}` },
    ],
    tips: '<p>Settings, <b>Unraid keys</b> shows what each key may do, and warns if one can do more than it needs.</p>' },

  { id: 'signin', name: 'A safe sign-in', icon: 'key', group: 'start', first: true,
    short: 'A code from your phone besides the password, so a stolen password isn\'t enough.',
    what: 'RaidPilot opens your files, photos and passwords. Besides your password, let it ask for a code that only your phone has.',
    need: ['Your phone with an authenticator app: Aegis, 2FAS, or the one in your password manager'],
    steps: [
      { id: 'code', t: 'Codes from an authenticator app', no: 'RaidPilot doesn\'t have the secret yet. Paste it into the container settings and press Apply, then give it a minute.',
        h: () => `<div id="gdCode"><p><button class="btn" type="button" id="gdMake">Make a code for my app</button></p></div>
          <p>When the app's code works, give the secret to RaidPilot. From then on it asks for a code at each sign-in:</p>${gdSet(['<b>Two-step sign-in secret</b>: paste the secret from above.'])}`,
        wire: (box, { say }) => {
          const b = $('#gdMake', box);
          b.onclick = async () => {
            const s = await api('POST', '/api/guides/signin/code', {}).catch((e) => { say(esc(e.message)); return null; });
            if (!s) return;
            $('#gdCode', box).innerHTML = `<ol><li>Scan this with the app:<div class="invite-qr">${s.qr || ''}</div></li>
              <li>Type the code that the app shows now, to be sure that it works:<div class="row"><input class="inp" id="gdTry" inputmode="numeric" maxlength="8" autocomplete="off" aria-label="Code from the app" style="width:140px"><button class="btn" type="button" id="gdTest">Try it</button><span id="gdOk"></span></div></li>
              <li>This is the secret. Write it down somewhere safe too, for when the phone is lost:<br>${gdCopy(s.secret)}</li></ol>`;
            const t = async () => { try { await api('POST', '/api/guides/signin/code', { secret: s.secret, code: $('#gdTry', box).value }); say(''); $('#gdOk', box).innerHTML = '<span class="gd-tick ok">✓</span> It works'; } catch (e) { say(esc(e.message[0].toUpperCase() + e.message.slice(1)) + '.', 'note'); } };
            $('#gdTest', box).onclick = t;
            $('#gdTry', box).onkeydown = (e) => { if (e.key === 'Enter') t(); };
          };
        } },
      { id: 'passkey', opt: true, t: 'Sign in with your finger or face', go: ['settings', 'Open Settings, Passkeys'],
        h: '<p>A <b>passkey</b> lets this computer or phone sign in with your fingerprint, face or PIN, without typing a password.</p><p>On the next page, go to <b>Passkeys</b> and press <b>Add a passkey</b>. It needs RaidPilot open at an https address: if the button is grey, do the guide <b>RaidPilot from outside</b> first.</p>' },
      { id: 'phone', opt: true, t: 'Your phone as an emergency key',
        h: '<p>The <b>panic button</b> locks the server for everyone. Your phone can open it again, also when you can\'t sign in.</p><ol><li>In the RaidPilot app on your phone, open the menu (☰).</li><li>Tap <b>Unlock the server</b> and follow it.</li></ol>' },
    ],
    tips: '<p>Lost the phone? Take the secret out of the container settings in Unraid, and RaidPilot asks only for the password again.</p>' },

  { id: 'phone', name: 'RaidPilot on your phone', icon: 'phone', group: 'start', first: true,
    short: 'The Android app: everything in one app, plus clipboard, Timeline and folder sync.',
    what: 'The RaidPilot app opens every service on your phone or tablet. It also sends copied text to your computer, records your Timeline and syncs folders.',
    need: ['An Android phone or tablet, at home on your Wi-Fi'],
    steps: [
      { id: 'app', t: 'Install the app and sign in', no: 'No phone has signed in with the app yet.',
        h: () => `<ol><li>On the phone, open this address in the browser and sign in:<br>${gdCopy(location.origin)}</li><li>Go to <b>Settings</b>. Under <b>Apps</b>, next to <b>Shelf</b>, tap <b>Android app</b>.</li>
          <li>Open the downloaded file. Android asks whether this browser may install apps: allow it.</li><li>In the app choose <b>Scan pairing QR</b>. On this screen choose <b>Pair phone</b> and select services. Check the phone and matching text before approving.</li></ol>
          <button type="button" class="btn primary" data-phone-pair>Pair phone</button>
          <p>Already signed in on the phone? Open <b>Pair phone</b> in its menu to use that session.</p>
          <p class="dim">This page notices by itself when your phone is in.</p>` },
      { id: 'shizuku', opt: true, by: 'me', t: 'Let Shizuku do the hard parts',
        h: '<p><b>Shizuku</b> is a free app that lets RaidPilot do more on the phone without root: send a copy at once, record reliably, back up apps, keep apps awake.</p><ol><li>Install Shizuku and start it, as it explains itself.</li><li>In the RaidPilot app, each page that can use it has a button that asks for it. Choose <b>Allow all the time</b>.</li></ol>' },
      { id: 'clip', opt: true, by: 'me', t: 'Copy on the phone, paste on the computer',
        h: '<ol><li>In the app\'s menu (☰), tap <b>Clipboard sync</b> and switch it on.</li><li>For the codes that banks and sites send you, tap <b>One-time codes</b> there.</li></ol><p>What you copy then shows under <b>Clipboard</b> here, and in the Windows app.</p>' },
    ],
    tips: '<p>The app tells you when there\'s a new version. Long-press the home screen for its widgets.</p>' },

  { id: 'windows', name: 'RaidPilot for Windows', icon: 'clip', group: 'start',
    short: 'A small app by the clock: clipboard, codes and sign-in requests.',
    what: 'A small app next to the clock in Windows. Copy on one device and paste on the other, and get your phone\'s one-time codes on the computer.',
    need: ['A Windows computer'],
    steps: [{ id: 'app', t: 'Install it and sign in', no: 'No computer has signed in with the app yet.',
      h: () => `<ol><li>On the computer: <a href="/api/downloads/windows" download>download the app</a> and open it. If Windows warns that it doesn't know it, press <b>More info</b>, then <b>Run anyway</b>.</li><li>It asks for RaidPilot's address:<br>${gdCopy(location.origin)}</li><li>Sign in as you do here.</li></ol>` }] },

  { id: 'backup', name: 'Backups', icon: 'backup', page: 'backup', go: 'backup', group: 'start', first: true, auto: false,
    short: 'A copy of all your settings and data, every night, by itself.',
    what: 'Every night RaidPilot packs its settings, notes, calendars and the data of its apps into one file. If something breaks, you bring it all back with one press.',
    steps: [
      { id: 'nightly', t: 'Switch the nightly backup on', ok: 'Switch it on',
        save: async () => { const b = await api('GET', '/api/backups'); await api('PUT', '/api/backups/settings', { ...b.settings, nightly: true }); return 'A backup every night'; },
        h: '<p>One press, and RaidPilot makes a backup each night and clears away the oldest ones. The page has more choices, such as the hour and how many to keep.</p>' },
      { id: 'password', t: 'Lock the backups with a password', no: 'There\'s no backup password yet. After Apply, give RaidPilot a minute.',
        h: () => `<p>A backup holds your keys and passwords. With a password of its own, nobody can read it.</p>${gdSet(['<b>Backup password</b>: think of a long one.'])}<p><b>Write it down</b> somewhere else than on this server. Without it, nobody can open the backups, you included.</p>` },
    ],
    tips: '<p>These backups are on the same server. For a copy outside your home, do the guide <b>Off-site copy</b> as well.</p>' },

  { id: 'helper', name: 'Server helper', icon: 'power', page: 'server', go: 'server', group: 'start', auto: false,
    short: 'Restart or shut down the server, wake computers, and shut down safely in a power cut.',
    what: 'A container can\'t restart the server it runs on. A small script in Unraid does that when RaidPilot asks: it also wakes your computers, and shuts the server down in a power cut.',
    need: ['Unraid\'s own page, open in another tab'],
    steps: [
      { id: 'plugin', by: 'me', t: 'Install the plugin User Scripts', h: '<ol><li>In Unraid, open <b>Apps</b> and search for <b>User Scripts</b>.</li><li>Press <b>Install</b>. If it\'s there already, go on.</li></ol>', when: () => !gdDone('helper.on') },
      { id: 'on', t: 'Paste RaidPilot\'s script', no: 'RaidPilot hasn\'t heard from the script yet. It runs once a minute, so give it a moment. Check that the schedule is Custom, with five stars, and that you pressed Apply.', h: () => gdScript(false), wire: (b, x) => gdScriptCopy(b, x) },
      { id: 'new', t: 'Paste the newer script', no: 'The old script still answers. Save the new one, and give it a minute.', when: () => gdDone('helper.on'), h: () => gdScript(true), wire: (b, x) => gdScriptCopy(b, x) },
    ],
    tips: '<p><b>Server</b> in the menu now restarts and shuts down. <b>Home network</b> can wake computers.</p>' },

  { id: 'outside', name: 'RaidPilot from outside', icon: 'globe', group: 'start', auto: false,
    short: 'Open RaidPilot away from home, at a name of its own with https.',
    what: 'At home you open RaidPilot by its number. Away from home it needs a name, such as <code>hub.example.com</code>, and https, so that nobody can read along.',
    need: ['A domain name of your own', 'Nginx Proxy Manager, or a Cloudflare Tunnel', 'A code or passkey for your sign-in: do <b>A safe sign-in</b> first'],
    steps: [
      { id: 'site', by: 'me', t: 'Give RaidPilot a name', go: ['nginx/sites', 'Open the Nginx page'],
        h: () => `<p>Choose one:</p><ul><li><b>Nginx Proxy Manager:</b> on the Nginx page here, make a new site. Name: <code>hub.example.com</code> with your own domain. It goes to <code>${esc(Guide.g.local || gdHome('8080'))}</code>. Switch on https and <b>WebSockets</b>.</li>
          <li><b>Cloudflare Tunnel:</b> add a public hostname with that name, of the type HTTP, to the same number and port.</li></ul><p>Then open the new name on your phone, with Wi-Fi off. RaidPilot's sign-in should show.</p>` },
      { id: 'address', t: 'Tell RaidPilot its name', no: 'RaidPilot doesn\'t know its https address yet. After Apply, give it a minute.',
        h: () => `${gdSet([gdAdvanced, '<b>Public address</b>: the whole address, for example <code>https://hub.example.com</code>.', '<b>Behind a reverse proxy</b>: <code>true</code>. RaidPilot then sees who is really visiting.', '<b>Secure cookies</b>: <code>true</code>, if you only open it with https from now on. With <code>true</code>, signing in at the number at home no longer works.'])}` },
      { id: 'proxy', t: 'Let it see who visits', no: '“Behind a reverse proxy” isn\'t true yet.', when: () => gdDone('outside.address') && !gdDone('outside.proxy'), h: () => gdSet([gdAdvanced, '<b>Behind a reverse proxy</b>: <code>true</code>.']) },
      { id: 'countries', opt: true, by: 'me', t: 'Keep strangers\' countries out', go: ['firewall', 'Open the Firewall'], h: '<p>If you only use RaidPilot from a few countries, let only those in. You can always switch it off again.</p>' },
    ] },

  // ---------------------------------------------------------------- files
  { id: 'shelf', name: 'Shelf', page: 'shelf', go: 'app/shelf', group: 'files', svc: 'shelf',
    short: 'Your files, from any browser and phone.',
    what: 'Shelf shows the shares of your server in the browser: open, upload, move and share files.',
    steps: [{ id: 'files', t: 'Show it your shares', no: 'Shelf\'s folder is still empty. Check the path, and that you pressed Apply.',
      h: () => `<p>Shelf shows one folder of the server, and everything in it. Now it finds nothing there.</p>${gdSet(['<b>Shelf: files</b>: <code>/mnt/user</code> for all your shares, or one share, such as <code>/mnt/user/documents</code>.'])}` },
    { id: 'phone', opt: true, by: 'me', t: 'Sync folders of your phone', h: '<ol><li>In the RaidPilot app\'s menu (☰), tap <b>Sync folders</b>.</li><li>Pick a folder of the phone, such as the camera\'s, and where it goes on the server.</li></ol>' }],
    tips: '<p>What you delete goes to a trash and stays there for 30 days.</p>' },

  { id: 'notes', name: 'Notes', page: 'notes', go: 'app/notes', group: 'files', svc: 'notes',
    short: 'Write notes, lists and tables. They\'re ordinary files.',
    what: 'Notes keeps each note as a file in a folder of yours, so you can always read them without RaidPilot too.',
    steps: [
      { id: 'folder', t: 'Choose where your notes live', go: ['app/notes', 'Open Notes'], no: 'No folder is chosen yet.', h: '<p>Open Notes and choose a folder. If you aren\'t sure, take the one it suggests.</p>' },
      { id: 'nextcloud', opt: true, by: 'me', t: 'Bring your notes from Nextcloud', go: ['app/notes', 'Open Notes'],
        h: '<ol><li>In Nextcloud: your picture at the top right, <b>Settings → Security</b>. At the bottom make an <b>app password</b> and copy it.</li><li>In Notes here: <b>Bring in</b>, then <b>From Nextcloud</b>. Enter Nextcloud\'s address, your name there and that password.</li></ol><p>Nothing is changed or deleted in Nextcloud.</p>' },
    ] },

  { id: 'documents', name: 'Documents', page: 'documents', go: 'documents', group: 'files', svc: 'documents',
    short: 'Bills, contracts and guarantees, found by any word on them.',
    what: 'Scan or upload your papers. RaidPilot reads them, in Arabic and English, finds them by any word, and reminds you before something runs out.',
    steps: [
      { id: 'folder', t: 'Choose where your papers go', f: [{ id: 'folder', label: 'Folder in Shelf', ph: 'Documents/Papers' }], ok: 'Use this folder',
        save: async (v) => { await api('PUT', '/api/documents/settings', { folder: v.folder }); return 'Your papers go there now'; },
        h: '<p>Papers are kept as ordinary files in a folder of Shelf. If it doesn\'t exist yet, RaidPilot makes it.</p>',
        wire: async (box) => { const d = await api('GET', '/api/documents').catch(() => null), i = $('#gd_folder', box); if (d && i && !i.value) i.value = d.folder || d.suggest || ''; } },
      { id: 'one', t: 'Add your first paper', opt: true, go: ['documents', 'Open Documents'], no: 'There\'s no paper yet.', h: '<p>Drop a PDF or a photo on the page. On the phone, use <b>Scan</b> and hold the camera over the paper.</p>' },
    ] },

  { id: 'pdfcraft', name: 'PdfCraft', page: 'pdfcraft', go: 'pdfcraft', group: 'files', svc: 'pdfcraft',
    short: 'Open and edit PDFs on the hub.',
    what: 'Upload a PDF to edit it. Private Mode keeps it in this tab only. Download your saved PDF before ending the session.',
    steps: [{ id: 'installed', t: 'Install PdfCraft', go: ['pdfcraft', 'Open PdfCraft'], no: 'Install the editor once.', h: '<p>Choose Install on the PdfCraft page, then choose Upload PDF.</p>' }],
    tips: '<p>On a phone, turn sideways for more space.</p>' },
  { id: 'office', name: 'Office', page: 'office', go: 'office', group: 'files', svc: 'office',
    short: 'Edit Word, Excel and PowerPoint files in the browser.',
    what: 'Office edits the documents in Shelf right in the browser, on any computer.',
    steps: [{ id: 'installed', t: 'Download the office apps', go: ['office', 'Open Office'], no: 'They aren\'t there yet. The download can take a few minutes.', h: '<p>They\'re downloaded once to your server. On the Office page, press <b>Install</b> and wait until it\'s done.</p>' }],
    tips: '<p>From then on, open any document on the Office page. Saving keeps it where it was.</p>' },

  { id: 'syncking', name: 'Syncking', page: 'syncking', go: 'app/syncking', group: 'files', svc: 'syncking',
    short: 'The same folder on all your computers and phones.',
    what: 'Syncking keeps folders the same on several devices. A change on one shows up on the others.',
    need: ['Another device to sync with: a computer, or a phone with a Syncthing app'],
    steps: [
      { id: 'address', t: 'Tell Syncking where your server is', no: 'There\'s no address yet. After Apply, give it a minute.',
        h: () => `<p>Your devices need the server's number at home to find it.</p>${gdSet([`<b>Syncking: server address</b>: ${Guide.g.home ? gdCopy(Guide.g.home) : 'your server\'s number, for example <code>192.168.1.10</code>'}`])}` },
      { id: 'device', by: 'me', t: 'Link your first device', go: ['app/syncking', 'Open Syncking'], h: '<ol><li>In Syncking here: <b>My devices → Link a device</b>. It shows a link and a QR code.</li><li>On the other device, open Syncking and choose <b>Link this device</b>. Paste the link, or scan the code.</li></ol>' },
      { id: 'folder', by: 'me', t: 'Share your first folder', go: ['app/syncking', 'Open Syncking'], h: '<p>Under <b>Folders</b>, press <b>Add folder</b>, choose it, and tick the devices that should have it.</p>' },
    ],
    tips: '<p>To sync away from home too, do the guide <b>Syncking server</b>.</p>' },

  { id: 'syncserver', name: 'Syncking server', icon: 'syncserver', page: 'settings/syncserver', go: 'settings/syncserver', group: 'files', svc: 'syncserver',
    short: 'Lets your devices sync when they aren\'t at home.',
    what: 'When a phone is on mobile data, it can\'t reach your server directly. This is the meeting point for them, and it\'s yours alone.',
    need: ['Your router\'s page', 'A name that leads to your home, such as <code>sync.example.com</code>'],
    steps: [
      { id: 'port', by: 'me', t: 'Open a port in your router', h: () => `<p>In the router's page, look for <b>Port forwarding</b> and add:</p><ul><li>Port from outside: <code>38401</code>, type <b>TCP</b></li><li>Goes to: <code>${esc(Guide.g.home || '192.168.1.10')}</code>, port <code>38401</code></li></ul><p>Only your own devices get in there, also when others find the port.</p>` },
      { id: 'address', t: 'Give it its address', go: ['settings/syncserver', 'Open its page'], no: 'There\'s no address yet.', h: '<p>On its page, enter the name that leads to your home, and save. If the name is at Cloudflare, its cloud has to be <b>grey</b> (DNS only), because this isn\'t a website.</p>' },
    ] },

  { id: 'fastdav', name: 'FastDAV', page: 'fastdav', go: 'app/fastdav', group: 'files', svc: 'fastdav',
    short: 'Your files as a network drive (WebDAV), also in other apps.',
    what: 'FastDAV lets other programs open your files: Windows Explorer, a file manager on the phone, backup apps.',
    steps: [
      { id: 'password', by: 'me', t: 'Make a password for the device', go: ['app/fastdav', 'Open FastDAV'], h: '<p>Each device gets a password of its own, so you can take it back later without changing the others.</p><p>On FastDAV\'s page, under <b>App passwords</b>, type the device\'s name and press <b>Create</b>. Copy the password: it\'s shown only once.</p>' },
      { id: 'device', by: 'me', t: 'Connect the device', h: () => `<p>In the app or program, choose <b>WebDAV</b> and enter:</p><ul><li>Address: ${gdCopy(gdHome('8443', 'https'))}</li><li>Name: <b>${esc(S.me.user)}</b>, unless you gave FastDAV users of its own</li><li>Password: the one you just made</li></ul><p>If the device warns about the certificate, download the CA certificate from FastDAV's page and install it there.</p>` },
    ] },

  { id: 'drop', name: 'Drop', page: 'drop', go: 'drop', group: 'files', svc: 'drop',
    short: 'Links for guests: look at one folder, or add files to it.',
    what: 'Send a friend a link. They see one folder of yours, or can add photos to it, with nothing but a browser.',
    need: ['A name of its own, such as <code>share.example.com</code>', 'Nginx Proxy Manager, or a Cloudflare Tunnel'],
    steps: [
      { id: 'site', by: 'me', t: 'Make the name lead to Drop', go: ['nginx/sites', 'Open the Nginx page'], h: () => `<p>Guests get a name that opens Drop and nothing else of yours.</p><ul><li>Name: <code>share.example.com</code>, with your own domain</li><li>Goes to: <code>${esc(gdHome('8186'))}</code></li><li>With https, and <b>Force SSL</b> on</li></ul>` },
      { id: 'address', t: 'Tell RaidPilot that name', f: [{ id: 'address', label: 'Address for guests', ah: 'drop', ph: 'https://share.example.com' }], save: async (v) => { await api('PUT', '/api/drop/address', { address: v.address }); }, h: '<p>RaidPilot puts it in front of every link it makes.</p>' },
    ],
    tips: '<p>Press <b>New link</b> on the Drop page, choose a folder and how long the link should live. Then open it on your phone to see what guests see.</p>' },

  // ---------------------------------------------------------------- life
  { id: 'calendars', name: 'Calendar & contacts', page: 'calendars', go: 'calendars', group: 'life', svc: 'calendars',
    short: 'Your calendars and address book on all devices, without Google.',
    what: 'Appointments, tasks and contacts live on your own server, and your phone and computer keep in step with it.',
    need: ['For an Android phone: the app <b>DAVx⁵</b>'],
    steps: [
      { id: 'bring', opt: true, by: 'me', t: 'Bring in what you have', go: ['settings/calendars', 'Open its settings'], h: '<ol><li>Save your calendar elsewhere as a file (<code>.ics</code>), and your contacts too (<code>.vcf</code>). In Google: Calendar → Settings → Import & export, and Contacts → Export.</li><li>On the page here, bring in both files.</li></ol>' },
      { id: 'device', t: 'Connect your phone or computer', go: ['settings/calendars', 'Open its settings'], no: 'No device is connected yet.', h: '<ol><li>On the page here, go to <b>Your devices</b> and press the button to add one.</li><li>Scan the code it shows with the phone\'s camera. DAVx⁵ opens with everything filled in.</li><li>In DAVx⁵, tick the calendars and contacts you want on the phone.</li></ol>' },
      { id: 'holidays', opt: true, t: 'Holidays and Hijri dates', go: ['calendars', 'Open the calendar'], no: 'None chosen yet.', h: '<p>In the calendar, press <b>Public holidays…</b> and choose your countries. There\'s also a switch for <b>Hijri dates</b>, which brings the Islamic holidays.</p>' },
    ] },

  { id: 'vaultwarden', name: 'Vaultwarden', page: 'vaultwarden', go: 'vaultwarden/settings', group: 'life', svc: 'vaultwarden',
    short: 'Your own password manager, with the Bitwarden apps.',
    what: 'All your passwords in one safe place, on your own server. You use the normal Bitwarden apps with it.',
    need: ['A name of its own, such as <code>vault.example.com</code>', 'Nginx Proxy Manager, or a Cloudflare Tunnel'],
    steps: [
      { id: 'address', t: 'Give it an address', f: [{ id: 'address', label: 'Its address', ah: 'vault', ph: 'https://vault.example.com' }], save: async (v) => { await api('PUT', '/api/vaultwarden', { address: v.address }); }, h: '<p>The Bitwarden apps only work with a name and https. Choose one that nothing else uses.</p>' },
      { id: 'reached', t: 'Make that name lead here', go: ['vaultwarden/settings', 'Open Vaultwarden\'s page'], no: 'RaidPilot hasn\'t seen the name work yet. On Vaultwarden\'s page, press “Check it”: it says what\'s missing.', h: '<p>On its page, press <b>Add the site</b>: Nginx opens with everything filled in, and you only save. Then press <b>Check it</b>.</p>' },
      { id: 'account', by: 'me', t: 'Make your account', go: ['vaultwarden/settings', 'Open Vaultwarden\'s page'], h: '<ol><li>On its page, switch <b>New accounts</b> on.</li><li>Open the vault and create yours. The <b>master password</b> can\'t be reset by anyone: write it down.</li><li>Switch <b>New accounts</b> off again.</li></ol>' },
      { id: 'apps', by: 'me', t: 'Connect the Bitwarden apps', h: '<p>In the Bitwarden app or browser extension, before signing in: at <b>Logging in on</b> (or the wheel), choose <b>Self-hosted</b> and enter your vault\'s address. Then sign in with your new account.</p>' },
    ] },

  { id: 'timeline', name: 'Timeline', page: 'timeline', go: 'timeline', group: 'life', svc: 'timeline',
    short: 'Where you were, on a map, kept only on your server.',
    what: 'Your phone writes down where you go, and only your own server gets it. You see your days, drives and visits on a map.',
    need: ['The RaidPilot app on your phone: do <b>RaidPilot on your phone</b> first'],
    steps: [
      { id: 'phone', t: 'Switch the recording on', no: 'Nothing has arrived yet. The phone sends every so often. On its page “Timeline recording”, tap “Send now”.', h: '<ol><li>In the app\'s menu (☰), tap <b>Timeline recording</b>.</li><li>With Shizuku, one button allows everything. Without it, allow the location <b>All the time</b>, and let the app run in the background.</li><li>Switch it on. From app 2.8 you also choose how closely it records: Low, Medium or High.</li></ol><p class="dim">This page notices when the first places arrive.</p>' },
      { id: 'countries', t: 'Names of shops and places', go: ['timeline/settings', 'Open its settings'], no: 'No country is chosen yet.', h: '<p>So that your visits have names, RaidPilot keeps a list of places of your country on the server. Nobody learns what you look up. Under <b>Add a country</b>, choose yours.</p>' },
      { id: 'google', opt: true, by: 'me', t: 'Bring your history from Google or Waze', go: ['timeline/settings', 'Open its settings'], h: '<p>On the phone: <b>Settings → Location → Location services → Timeline → Export Timeline data</b> gives a file. Bring it in on the settings page. It\'s all put on the map, also years back.</p>' },
    ] },

  { id: 'places', name: 'Places', page: 'places', go: 'places', group: 'life', svc: 'places',
    short: 'One list of addresses for all phones. One tap starts the navigation.',
    what: 'Keep your addresses here once. On any of your phones, tap Navigate, and Vela, Ungoogled Maps or Waze starts at once.',
    steps: [
      { id: 'one', t: 'Add your first place', go: ['places', 'Open Places'], no: 'The list is still empty.', h: '<p>Press <b>Add a place</b>. Paste a link from Google Maps, Waze or another map, or type the address. A description, photos and files can go with it.</p>' },
      { id: 'map', opt: true, by: 'me', t: 'Let Vela start by itself', h: '<p>If you use <b>Vela Maps</b>: go to <b>Settings → Navigation → Links from other apps</b> and choose <b>Start navigation</b>. Otherwise it only shows the place.</p>' },
    ] },

  { id: 'immich', name: 'Immich', page: 'immich', go: 'immich', group: 'life', svc: 'immich',
    short: 'A photo folder that sorts itself, shown in Immich.',
    what: 'RaidPilot sorts photos into folders by year and month, and Immich shows them. You keep ordinary files with ordinary names.',
    need: ['Immich, running on your server', 'A folder of Shelf for the photos'],
    steps: [
      { id: 'folder', t: 'Choose the photo folder', go: ['immich', 'Open the page'], no: 'No folder is chosen yet.', h: '<p>On the page, choose the folder where your photos live, or take the one it suggests.</p>' },
      { id: 'connect', t: 'Connect Immich', go: ['immich', 'Open the page'], no: 'Immich isn\'t connected yet.', h: '<p>Immich gives RaidPilot a key. The page says where to make it, and which rights to tick. Then press <b>Connect</b>.</p>' },
      { id: 'library', t: 'Show the folder in Immich', go: ['immich', 'Open the page'], no: 'Immich doesn\'t show the folder yet.', h: '<p>Immich\'s container has to see the folder too. The page shows the one line to add in Unraid. After that, press the button that makes the library.</p>' },
      { id: 'phone', opt: true, by: 'me', t: 'Send the phone\'s photos by themselves', h: '<p>In the RaidPilot app: <b>Sync folders</b>. From: <code>DCIM/Camera</code>. To: the folder <b>Drop here/Phone</b> inside your photo folder. RaidPilot sorts what arrives.</p>' },
    ] },

  { id: 'mail', name: 'Mail', page: 'mail', go: 'mail/settings', group: 'life', on: () => !!S.me.mail?.enabled,
    short: 'Fastmail or Thunderbird inside RaidPilot.',
    what: 'Your mail opens inside RaidPilot, always signed in and always open. It runs in a small container of its own next to RaidPilot.',
    steps: [
      { id: 'which', t: 'Choose your mail program', when: () => !S.me.mail?.enabled,
        h: () => (S.me.services?.find((s) => s.id === 'fastmail')?.locked ? '<p>Mail is switched off in the container settings (<code>ENABLE_MAIL</code>). Set it to <code>true</code> in Unraid first.</p>'
          : '<ul class="gd-pick"><li><button class="btn" type="button" data-mail="fastmail">Fastmail</button> if your mail is at Fastmail</li><li><button class="btn" type="button" data-mail="thunderbird">Thunderbird</button> for any other mail account</li></ul>'),
        wire: (box, { say }) => $$('[data-mail]', box).forEach((b) => { b.onclick = async () => { try { await api('PUT', '/api/services/' + b.dataset.mail, { on: true }); await loadMe(); renderNav(); Guide.show(Guide.find('mail'), 'address'); } catch (e) { say(esc(e.message)); } }; }) },
      { id: 'address', t: 'Install its container', go: ['mail/settings', 'Open the Mail page'], no: 'The mail program isn\'t connected yet.', h: '<ol><li>The Mail page shows one command. Copy it into Unraid\'s terminal (the <b>&gt;_</b> at the top right in Unraid).</li><li>Then in Unraid: <b>Docker → Add Container</b>, choose the new template, set a password of at least 8 characters, press <b>Apply</b>.</li><li>Back on the Mail page, RaidPilot has found it. Press <b>Use it</b>.</li></ol>' },
      { id: 'account', by: 'me', t: 'Sign in to your mail', go: ['mail/here', 'Open your mail'], h: '<p>First the password you gave the container, then your mail account\'s own sign-in. For Fastmail, tick <b>Keep me logged in</b>.</p>' },
    ] },

  // ---------------------------------------------------------------- media
  { id: 'arrdeck', name: 'ArrDeck', page: 'arrdeck', go: 'app/arrdeck', group: 'media', svc: 'arrdeck',
    short: 'Radarr, Sonarr and Prowlarr on one page.',
    what: 'ArrDeck shows your films, shows and downloads in one place, on the computer and the phone.',
    need: ['Radarr or Sonarr, running on your server'],
    steps: [
      { id: 'server', t: 'Connect Radarr or Sonarr', go: ['app/arrdeck', 'Open ArrDeck'], no: 'ArrDeck knows no program yet.', h: '<ol><li>In Radarr or Sonarr: <b>Settings → General</b>. Copy the <b>API Key</b>.</li><li>In ArrDeck, open its settings and add a server. Enter the address, paste the key, and press <b>Test</b>.</li></ol><p>Under each address, <b>What do I write here?</b> looks for it on your server. If you used the app nzb360, bring in its settings instead.</p>' },
      { id: 'prowlarr', opt: true, t: 'Connect Prowlarr', go: ['app/arrdeck', 'Open ArrDeck'], no: 'Prowlarr isn\'t connected yet.', h: '<p>The same way: in Prowlarr, <b>Settings → General → API Key</b>. With it you can search all your sources at once.</p>' },
    ] },

  { id: 'torrents', name: 'Torrents', page: 'torrents', go: 'torrents', group: 'media', svc: 'torrents',
    short: 'Search with Prowlarr, download with qBittorrent.',
    what: 'One search box over all the sources in Prowlarr. One press sends a find to qBittorrent.',
    need: ['Prowlarr and qBittorrent, running on your server'],
    steps: [
      { id: 'prowlarr', t: 'Connect Prowlarr, for the search', h: '<p>In Prowlarr: <b>Settings → General</b>. Copy the <b>API Key</b>.</p>',
        f: [{ id: 'url', label: 'Prowlarr\'s address', ah: 'prowlarr', ph: 'http://192.168.1.10:9696' }, { id: 'key', label: 'API key', type: 'password' }], ok: 'Connect',
        save: (v) => gdTorrents({ prowlarrUrl: v.url, prowlarrKey: v.key }) },
      { id: 'qbit', t: 'Connect qBittorrent, for the downloads', h: '<p>The name and password are those of its web page. A new qBittorrent writes a password in its log: in Unraid, click its picture, then <b>Logs</b>.</p>',
        f: [{ id: 'url', label: 'qBittorrent\'s address', ah: 'qbit', ph: 'http://192.168.1.10:8080' }, { id: 'user', label: 'User name', value: 'admin' }, { id: 'pass', label: 'Password', type: 'password' }], ok: 'Connect',
        save: (v) => gdTorrents({ qbitUrl: v.url, qbitUser: v.user, qbitPass: v.pass }) },
    ] },

  { id: 'podcasts', name: 'Podcasts', page: 'podcasts', go: 'podcasts', group: 'media', svc: 'podcasts',
    short: 'Your podcasts, in step between your phone and here.',
    what: 'RaidPilot knows which episodes you heard. Podcast apps such as AntennaPod keep in step with it.',
    steps: [
      { id: 'one', t: 'Subscribe to a podcast', h: '<p>Enter the address of its feed. If you have many already, bring them in as a file (<b>OPML</b>) on the page, under <b>Apps, sync & import</b>.</p>', go: ['podcasts/sync', 'Bring in a file instead'],
        f: [{ id: 'url', label: 'Feed address', ph: 'https://example.com/podcast.xml' }], ok: 'Subscribe', save: async (v) => 'Subscribed to ' + (await api('POST', '/api/podcasts/subscribe', { url: v.url })).title },
      { id: 'app', opt: true, by: 'me', t: 'Connect AntennaPod', go: ['podcasts/sync', 'Open the page'], h: '<ol><li>In AntennaPod: <b>Settings → Synchronization</b>, and choose <b>Nextcloud</b> as the provider. RaidPilot answers in its place.</li><li>Enter the address that the page here shows.</li><li>A browser page opens: allow it there.</li></ol>' },
    ] },

  { id: 'links', name: 'Reader & Links', page: 'links', go: 'links', group: 'media', svc: 'links',
    short: 'News from any site in one list, short links and QR codes.',
    what: 'Follow sites and read their news in one list. Make short links and QR codes too. Nothing has to be set up for those.',
    steps: [{ id: 'feed', opt: true, t: 'Follow your first site', go: ['links/reader', 'Open the Reader'], no: 'You follow no site yet.', h: '<p>Paste the address of a site or its feed, and press <b>Follow</b>. From another reader, bring in a file (OPML).</p>' }] },

  { id: 'dialdeck', name: 'DialDeck', page: 'dialdeck', go: 'dialdeck', group: 'media', svc: 'dialdeck',
    short: 'Your speed-dial page, the same in every browser.',
    what: 'DialDeck is a browser extension that shows your favourite sites in a new tab. RaidPilot keeps them the same in all your browsers.',
    need: ['The DialDeck extension in your browser'],
    steps: [
      { id: 'browser', t: 'Sign in from the extension', no: 'No browser has signed in yet.', h: () => `<ol><li>In DialDeck: <b>Settings → Sync</b>, and choose <b>S71 Hub account</b>.</li><li>Address:<br>${gdCopy(location.origin)}</li><li>Your RaidPilot name and password.</li></ol>` },
      { id: 'shots', opt: true, t: 'Pictures of the sites', go: ['dialdeck', 'Open DialDeck\'s page'], no: 'There\'s no screenshot service yet.', h: '<p>A small browser on the server can take a picture of each site. In Unraid, install <b>browserless</b> from Apps, then enter its address on the page under <b>Background screenshots</b>.</p>' },
    ] },

  // ---------------------------------------------------------------- network and safety
  { id: 'pihole', name: 'Pi-hole', page: 'pihole', go: 'pihole', group: 'net', svc: 'pihole',
    short: 'Blocks trackers at home, and on your phones when you\'re out.',
    what: 'Pi-hole keeps trackers away from every device at home. RaidPilot shows what it does, changes its lists, and brings it to your phones when they\'re away.',
    need: ['Pi-hole 6, running at home'],
    steps: [
      { id: 'connect', t: 'Connect Pi-hole', h: '<ol><li>In Pi-hole: <b>Settings → Web interface / API</b>.</li><li>Press <b>Configure app password</b> and copy it. Then press the button there that switches it on.</li></ol>',
        f: [{ id: 'url', label: 'Pi-hole\'s address', ah: 'pihole', ph: 'http://192.168.1.53' }, { id: 'password', label: 'App password', type: 'password' }], ok: 'Connect',
        save: async (v) => {
          try { await api('PUT', '/api/pihole/settings', { url: v.url, password: v.password, dns: '' }); } catch (e) { throw /timeout|deadline|reach/i.test(e.message) && !/Host access/.test(e.message) ? new Error(e.message + '. If Pi-hole has a number of its own on this server: in Unraid, Settings, Docker, switch on “Host access to custom networks”.') : e; }
          return 'Connected to Pi-hole';
        } },
      { id: 'away', opt: true, t: 'Pi-hole on your devices, everywhere', go: ['pihole/phones', 'Open Devices'], no: 'No device is set up yet.',
        h: () => `<p>Two ways. Both are on the page <b>Devices</b>:</p><ul><li><b>With a tunnel (WireGuard):</b> the device also reaches your home. In your router, forward port <code>51820</code>, type <b>UDP</b>, to <code>${esc(Guide.g.home || '192.168.1.10')}</code>. Then add the device and import its configuration by QR code, clipboard or file.</li><li><b>Without (Private DNS):</b> only the blocking, with nothing to install. It needs a name of its own and a certificate. The page goes through it.</li></ul>` },
    ] },

  { id: 'nginx', name: 'Nginx', page: 'nginx', go: 'nginx', group: 'net', svc: 'nginx',
    short: 'Names and https for your services, without Nginx Proxy Manager\'s own page.',
    what: 'Nginx Proxy Manager gives your services names such as <code>films.example.com</code>. From here you make a new one in seconds, with your own defaults.',
    need: ['Nginx Proxy Manager, running at home', 'Its administrator\'s e-mail address and password'],
    steps: [
      { id: 'connect', t: 'Connect Nginx Proxy Manager', h: '<p>RaidPilot signs in there for you and keeps the sign-in encrypted. You can make an account just for it: in Nginx Proxy Manager, under <b>Users</b>, as an administrator.</p>',
        f: [{ id: 'url', label: 'Its address at home', ah: 'npm', ph: 'http://192.168.1.10:81' }, { id: 'user', label: 'E-mail address there', type: 'email' }, { id: 'password', label: 'Password there', type: 'password' }, { id: 'otp', label: 'Its code from your authenticator app', hide: true, num: true },
          { id: 'confirm', label: 'And to be sure it\'s you: your RaidPilot password, or the code from your authenticator app if you use one', type: 'password' }], ok: 'Connect',
        save: async (v) => { const r = await api('PUT', '/api/nginx/connection', v); return r.needOtp ? { show: 'otp', say: 'This account asks for a code too. Enter it, and RaidPilot stays signed in.' } : 'Connected'; } },
      { id: 'defaults', t: 'Say what new sites usually look like', go: ['nginx', 'Open the Nginx page'], no: 'There are no defaults yet: at least your domain.', h: '<p>On the Nginx page, press <b>Defaults</b> at the top. Once: your domain, the certificate and the usual switches. After that, a new site takes a name and a port, nothing else.</p>' },
    ] },

  { id: 'homenet', name: 'Home network', page: 'homenet', go: 'homenet', group: 'net', svc: 'homenet',
    short: 'Internet speed, devices at home, waking computers, power cuts.',
    what: 'This page watches your internet and your devices by itself. A few things get better when you tell it more.',
    steps: [
      { id: 'plan', opt: true, t: 'The speed you pay for', f: [{ id: 'down', label: 'Download, in Mbit/s', num: true, ph: '500' }, { id: 'up', label: 'Upload, in Mbit/s', num: true, ph: '100', opt: true }],
        save: async (v) => { await api('PUT', '/api/homenet/settings', { planDown: parseInt(v.down, 10) || 0, planUp: parseInt(v.up, 10) || 0 }); }, h: '<p>It\'s on your provider\'s bill. RaidPilot then says whether you get what you pay for.</p>' },
      { id: 'ups', opt: true, t: 'Your UPS, for power cuts', f: [{ id: 'at', label: 'Where the UPS is plugged in: the number of that computer or NAS', ph: '192.168.1.20' }], ok: 'Find it',
        save: async (v) => { const r = await api('POST', '/api/homenet/ups/find', { at: v.at }); await api('PUT', '/api/homenet/settings', { ups: r.at, upsName: r.name || r.names?.[0] || '' }); return 'Found your UPS'; },
        h: '<p>A <b>UPS</b> is the battery that keeps things running in a power cut. On a <b>Synology</b>, first: <b>Control Panel → Hardware & Power → UPS</b>. Tick <b>Enable network UPS server</b>, press <b>Permitted DiskStation Devices</b>, and add this server\'s number.</p><p>RaidPilot can then shut Unraid down before the battery is empty: you switch that on under <b>UPS</b> on the page.</p>' },
      { id: 'wake', opt: true, t: 'Wake your computers from here', when: () => !gdDone('helper.new'), go: ['guides', 'Open Setup guides'], h: '<p>For this, RaidPilot needs its small script on the server. Do the guide <b>Server helper</b>.</p>' },
    ] },

  { id: 'firewall', name: 'Firewall', icon: 'shield', page: 'firewall', go: 'firewall', group: 'net', auto: false,
    short: 'Decide from which countries RaidPilot can be opened.',
    what: 'Most break-in tries come from far away. Let in only the countries you\'re in. At home you always get in.',
    steps: [{ id: 'on', opt: true, t: 'Choose your countries', go: ['firewall', 'Open the Firewall'], no: 'It\'s still off.', h: '<p>Choose <b>Allow only these countries</b>, and pick your country and those you travel to. If you ever lock yourself out, <code>FIREWALL=off</code> in the container settings opens it again.</p>' }] },

  { id: 'browser', name: 'Isolated browser', page: 'browser', go: 'browser/settings', group: 'net', svc: 'browser',
    short: 'Open links you don\'t trust, away from your computer.',
    what: 'A suspicious link opens in a browser on the server, in a container of its own. Nothing of it reaches your computer, and it forgets everything afterwards.',
    steps: [{ id: 'connect', t: 'Install its container', go: ['browser/settings', 'Open its page'], no: 'The browser isn\'t connected yet.', h: '<ol><li>The page shows one command. Copy it into Unraid\'s terminal (the <b>&gt;_</b> at the top right in Unraid).</li><li>Then in Unraid: <b>Docker → Add Container</b>, choose the new template, set a password of at least 8 characters, press <b>Apply</b>.</li><li>Back on the page, RaidPilot has found it. Type that password there and save.</li></ol>' }] },

  { id: 'offsite', name: 'Off-site copy', icon: 'offsite', go: 'backup', group: 'net', svc: 'offsite',
    short: 'An encrypted copy of your files outside your home.',
    what: 'If the server is stolen, burns or gets ransomware, this copy is still there. The program Backrest makes it, and encrypts it before it leaves.',
    need: ['A place for the copy: a storage box, S3 storage, a relative\'s server, or a USB disk you take away'],
    steps: [
      { id: 'container', by: 'me', t: 'Install Backrest', when: () => !gdDone('offsite.connect'), h: () => `<ol><li>In Unraid's terminal (the <b>&gt;_</b> at the top right), run this. It adds the template:<br>${gdCopy('wget -O /boot/config/plugins/dockerMan/templates-user/my-S71-Backrest.xml https://raw.githubusercontent.com/elremeithi/s71-hub/main/backrest/s71-backrest.xml')}</li><li><b>Docker → Add Container</b>. At <b>Template</b>, choose <b>S71-Backrest</b>.</li><li>At <b>Restored files</b>, enter a new folder on one of your shares. Press <b>Apply</b>.</li></ol>` },
      { id: 'connect', t: 'Connect it right away', h: '<p>A new Backrest has no password, so anyone at home could change it. Choose a name and a password now: RaidPilot makes them Backrest\'s sign-in.</p>',
        f: [{ id: 'url', label: 'Backrest\'s address', ah: 'backrest', ph: 'http://192.168.1.10:9898', value: () => gdHome('9898') }, { id: 'user', label: 'A name', value: () => S.me.user }, { id: 'key', label: 'A password', type: 'password' }], ok: 'Connect',
        save: async (v) => { await api('PUT', '/api/offsite/settings', { url: v.url, public: '', user: v.user, key: v.key }); return 'Connected to Backrest'; } },
      { id: 'where', by: 'me', t: 'Say where the copy goes', h: () => `<ol><li><a href="${esc(gdHome('9898'))}" target="_blank" rel="noopener noreferrer">Open Backrest</a>, sign in, and press <b>Add Repo</b>.</li><li><b>Repo Name</b>: <code>offsite</code>.</li><li><b>Repository URI</b>: where it goes. Another server: <code>sftp:user@host.example.com:/backups/unraid</code>. S3 storage: <code>s3:https://s3.example.com/bucket-name</code>. A USB disk: <code>/copy</code>.</li><li><b>Password</b>: press <b>Generate</b>. Copy it, you need it in the next step.</li><li><b>Test Configuration</b>, then <b>Submit</b>.</li></ol>` },
      { id: 'password', t: 'Keep that password safe', ok: 'I wrote it down', save: async () => { await api('POST', '/api/offsite/kept-key', {}); return 'Good'; }, h: '<p>The copy is encrypted with the password from the last step. Without it <b>nobody</b> can open the copy, you included.</p><p>Write it on paper, or keep it in a password manager on your phone. Not only on this server: if that\'s gone, you need the password most.</p>' },
      { id: 'what', by: 'me', t: 'Say what goes in it, and when', h: '<ol><li>In Backrest, press <b>Add Plan</b> and pick the repo.</li><li><b>Paths</b>: the folders you can\'t replace, such as <code>/shares/Documents</code> and <code>/shares/Photos</code>, and the folder with RaidPilot\'s backups. Not the films.</li><li><b>Excludes</b>: <code>.s71-trash</code></li><li><b>Schedule</b>: every night. <b>Retention</b>: 7 daily, 4 weekly, 12 monthly.</li></ol><p>The first copy can take days. After that only what changed is sent.</p>' },
      { id: 'tried', t: 'Bring one file back', no: 'RaidPilot hasn\'t seen a restore yet. After it\'s done in Backrest, it can take a few minutes to show here.', h: '<p>A backup only counts once you have brought something back from it.</p><ol><li>In Backrest, open the plan, pick a date and open its <b>Snapshot Browser</b>.</li><li>Choose one file, <b>Restore to path</b>, and enter <code>/restore/test</code>.</li><li>Look at the file in your folder for restored files.</li></ol>' },
    ] },

  { id: 'gateway', name: 'Gateway', icon: 'key', page: 'settings/gateway', go: 'settings/gateway', group: 'net', auto: false,
    short: 'RaidPilot\'s sign-in in front of your other sites.',
    what: 'Sites of yours that have a weak sign-in, or none, ask RaidPilot first. You approve a new device on your phone.',
    need: ['The sites behind Nginx Proxy Manager', 'RaidPilot at an https address: do <b>RaidPilot from outside</b> first'],
    steps: [
      { id: 'address', t: 'Set RaidPilot\'s two addresses', go: ['settings/gateway', 'Open Gateway'], no: 'The addresses aren\'t saved yet.', h: '<p>The page suggests both: the one people sign in at, and the one nginx uses at home. Check them and press <b>Save</b>.</p>' },
      { id: 'site', t: 'Add your first site', go: ['settings/gateway', 'Open Gateway'], no: 'There\'s no site yet.', h: '<p>Press <b>Add a site</b> and enter its name. RaidPilot gives you the lines for nginx. With the Nginx page connected, one switch there does it.</p>' },
    ] },

  { id: 'public', name: 'Public page', icon: 'globe', page: 'public', go: 'public', group: 'net', auto: false,
    short: 'A page for others that says whether your services run.',
    what: 'Family or friends see on it whether your services are up. It shows only what you pick, and nothing else can be reached from it.',
    steps: [{ id: 'on', opt: true, t: 'Choose what it shows', go: ['public', 'Open its settings'], no: 'The page is still off.', h: '<p>Pick the parts, write a title and switch it on. Then open it in a private window to see what others see.</p>' }] },

  // ---------------------------------------------------------------- more
  { id: 'assistant', name: 'Assistant', icon: 'ai', page: 'settings/assistant', go: 'assistant', group: 'more', svc: 'assistant',
    short: 'Ask in plain words. The model runs on your own server.',
    what: 'A chat that knows your server: “Is everything OK?”, “Add these films”, “What\'s using the disk?”. Nothing you write leaves your home.',
    steps: [{ id: 'model', t: 'Download a model', go: ['settings/assistant', 'Open its settings'], no: 'No model is in use yet. A download can take a few minutes.', h: '<p>A model is the assistant\'s brain: one big file. On the page, take the one that\'s recommended for your server and press <b>Download</b>. It\'s used as soon as it\'s there.</p>' }],
    tips: '<p>It asks before it changes anything. What it may do is under its settings.</p>' },

  { id: 'phoneprivacy', name: 'Phone privacy', page: 'phoneprivacy', go: 'phoneprivacy', group: 'more', svc: 'phoneprivacy',
    short: 'What Google and other apps can see on your phone.',
    what: 'The RaidPilot app looks at your phone and sends a report here, only here. You see what each app may do, and what to switch off.',
    need: ['The RaidPilot app on your phone', 'Shizuku, started'],
    steps: [{ id: 'report', t: 'Let the phone make a report', no: 'No report has arrived yet.', h: '<ol><li>In the app\'s menu (☰), tap <b>Privacy check</b>.</li><li>Allow Shizuku, and start the check. It takes about a minute.</li></ol><p class="dim">This page notices when the report arrives.</p>' }] },

  { id: 'people', name: 'People', icon: 'users', page: 'settings/people', go: 'settings/people', group: 'more', auto: false,
    short: 'Family and friends with a sign-in of their own.',
    what: 'Give others their own RaidPilot, with only the services you open to them. They never see your files.',
    steps: [{ id: 'one', opt: true, t: 'Add someone', go: ['settings/people', 'Open People'], no: 'There\'s nobody yet.', h: '<p>Press <b>Add someone</b>, type a name and tick what they may use. Send them the link: they choose their own password.</p>' }] },

  { id: 'signinapps', name: 'Sign-in for apps', icon: 'key', page: 'settings/signin-apps', go: 'settings/signin-apps', group: 'more', auto: false,
    short: 'Other programs use RaidPilot\'s sign-in (OpenID Connect).',
    what: 'Programs such as Immich can let you in with your RaidPilot sign-in, so you have one password less.',
    need: ['RaidPilot at an https address: do <b>RaidPilot from outside</b> first'],
    steps: [
      { id: 'address', t: 'Set the address', go: ['settings/signin-apps', 'Open the page'], no: 'The address isn\'t saved yet.', h: '<p>The page suggests RaidPilot\'s https address. Check it and save.</p>' },
      { id: 'app', t: 'Add your first app', go: ['settings/signin-apps', 'Open the page'], no: 'There\'s no app yet.', h: '<p>Press <b>Add an app</b>. The page gives you three values to copy into that program\'s settings for OpenID Connect.</p>' },
    ] },

  { id: 'apkclean', name: 'App cleaner', page: 'apkclean', go: 'apkclean', group: 'more', svc: 'apkclean',
    short: 'Checks Android apps for malware, and takes trackers out of them.', what: 'Upload an app (APK), and RaidPilot says whether it\'s safe to install. It can also take its trackers out and pack it again. For simple apps such as players and readers, not for banks.',
    steps: [], tips: '<p>Drop an APK on the page. Under <b>Malware check</b> you see whether it\'s safe, and it\'s checked again whenever there are new virus patterns. The first patterns take some minutes to arrive.</p><p>Then choose what to take out, if you like. The cleaned app has another signature, so the old one has to be uninstalled first.</p>' },
  { id: 'pctools', name: 'Tools', page: 'pctools', go: 'pctools', group: 'more', svc: 'pctools',
    short: 'Set up a new Windows computer or phone quickly.', what: 'Install many programs at once, clean up Windows, and back up the apps of a phone to put them on another.',
    steps: [{ id: 'phone', opt: true, by: 'me', t: 'Back up your phone\'s apps', h: '<ol><li>Start <b>Shizuku</b> on the phone.</li><li>In the RaidPilot app\'s menu (☰), tap <b>Phone apps</b>. Pick the apps and back them up.</li><li>On another phone, the same page installs all or some of them.</li></ol>' }] },
  { id: 'flowchat', name: 'Flowchat', page: 'flowchat', go: 'app/flowchat', group: 'more', svc: 'flowchat',
    short: 'Send messages and files to yourself, between your devices.', what: 'A chat with yourself: text, links and files, on every device where RaidPilot is open.',
    steps: [], tips: '<p>Open Flowchat on two devices and send something. It shows up on the other one at once.</p>' },
  { id: 'clipboard', name: 'Clipboard', icon: 'clip', page: 'clipboard', go: 'clipboard', group: 'more', auto: false,
    short: 'What you copied, on all your devices.', what: 'Copy on one device, paste on another. One-time codes from your phone show up here too.',
    steps: [], tips: '<p>It works with the RaidPilot apps: do <b>RaidPilot on your phone</b> and <b>RaidPilot for Windows</b>.</p>' },
];

// The script for Unraid's User Scripts, which the page Server has too.
const gdScript = (again) => `<ol>${again ? '<li>In Unraid: <b>Settings → User Scripts</b>, and at <b>s71-hub-helper</b> choose <b>Edit script</b>.</li>' : '<li>In Unraid: <b>Settings → User Scripts → Add new script</b>. Name it <code>s71-hub-helper</code>.</li><li>Click its name, then <b>Edit script</b>.</li>'}
  <li>Delete what's there, and paste this script:<br><button class="btn" type="button" id="gdHelp">Copy the script</button></li><li>Press <b>Save changes</b>.</li>
  ${again ? '' : `<li>At its schedule choose <b>Custom</b> and enter five stars with spaces between them: ${gdCopy('* * * * *')}</li><li>Press <b>Apply</b>.</li>`}</ol><p class="dim">This page notices by itself when the script runs, within a minute or two.</p>`;
const gdScriptCopy = (box, { say }) => {
  let text = '';
  fetch('/api/server/helper.sh').then(async (r) => { if (r.ok) text = await r.text(); }).catch(() => {});
  $('#gdHelp', box).onclick = () => (text ? ptCopy(text) : say('The script isn\'t here yet. Press again in a moment.', 'note'));
};

// Torrents saves all of its settings at once, so the others go along as they are.
async function gdTorrents(v) {
  const d = await api('GET', '/api/torrents');
  await api('PUT', '/api/torrents/settings', { prowlarrUrl: d.prowlarrUrl || '', qbitUrl: d.qbitUrl || '', qbitUser: d.qbitUser || '', category: d.category || '', savePath: d.savePath || '', ...v });
  return 'Connected';
}
