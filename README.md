# RaidPilot

One Unraid container for all the S71 apps, with one sign-in and a Windows 11-style menu on the left.

RaidPilot was called S71 Hub until December 2026, and its Dashboard was called RaidPilot. The container (`S71-Hub`), the image (`s71-hub`), the settings and the backup files keep their names, so updates and old backups keep working.

| App | What it does | In the hub |
|---|---|---|
| Dashboard | Docker, VMs, array, disks, notifications | The first page you see; own port 8181 |
| Shelf | File manager and gallery | Menu (also on its own port 8180) |
| Syncking | Peer-to-peer file sync | Menu (sync port 38400); own port 8182; optional server for use away from home on port 38401 |
| FastDAV | WebDAV server | Menu (WebDAV over HTTPS on 8443); own port 8183 |
| Flowchat | Chat, notes and file drop between devices | Menu; own port 8184 |
| DialDeck | Sync storage and background screenshots for the DialDeck extension | Menu (built into the hub) |
| ArrDeck | Radarr, Sonarr, Prowlarr, Bazarr and Mangarr in the browser | Menu (its own app, run by the hub) |
| Documents | Papers found by any word on them, with a reminder before one runs out | Menu (built into the hub) |
| App cleaner | Checks Android apps for malware, and takes their trackers out | Menu, once switched on (built into the hub) |
| Drop | Links that let guests look at a folder or add files to it | Menu, once switched on (built into the hub); guests use port 8186 |

You can reorder the menu items: click **Edit order** in the menu, then drag them or use the arrows. You can also set the order with `HUB_MENU_ORDER`.

## Install on Unraid

1. GitHub builds the image on every push: `ghcr.io/elremeithi/s71-hub:latest`. The first time, make the package public or sign Unraid in to ghcr.io (see [RELEASING.md](RELEASING.md)).
2. Add the template under **Apps → Private Apps** (two commands, in [RELEASING.md](RELEASING.md#2-unraid-the-app-under-private-apps)), then **Install**. Or copy `hub/unraid-template.xml` to `/boot/config/plugins/dockerMan/templates-user/my-S71-Hub.xml`, go to **Docker → Add container** and choose **S71-Hub**.
3. Set at least **Password**. Every app has its own settings in the template: an on/off switch, plus its addresses, keys, users and ports. To change any of them later, go to **Docker → S71-Hub → Edit**.
4. Open `http://<server>:8080`. A [setup guide](#setup-guides) opens and takes you through the first steps.

### Settings to know about

- **Backup password (`BACKUP_PASSWORD`).** Set this to encrypt backups with AES-256.
  > **Warning:** without it, backups are ordinary zips, and they contain your app passwords, API keys and the hub's user file in plain text.
  >
  > If you lose the password, nobody can open the encrypted backups.
- **Two-step sign-in (`HUB_TOTP_SECRET`).** A base32 secret for an authenticator app.
- **Behind a reverse proxy (`HUB_TRUST_PROXY`).** Set to `true` only if a proxy such as SWAG or NPM sits in front of the hub. Also set `HUB_PUBLIC_URL` and `HUB_COOKIE_SECURE=true` when you use HTTPS.
- **Each app's own port.** The hub also serves each app by itself on a port of its own, as its old container did: Shelf 8180, Dashboard 8181, Syncking's web page 8182, FastDAV's web page 8183, Flowchat 8184 and ArrDeck 8185. Set each one to the port its old container used, and bookmarks, the apps on your devices, a reverse proxy or a Cloudflare Tunnel keep working at the same address (like `shelf.example.com`).
  - Shelf, Flowchat and FastDAV check their own sign-in there, as before. Dashboard, Syncking and ArrDeck have none, so their own ports ask for the hub's sign-in first. ArrDeck's port serves the whole hub, opening at ArrDeck.
  - To move one, change only its port (for example **Shelf port**) in the template. Change the matching variable (`SHELF_PORT`, `RAIDPILOT_PORT`, `SYNCKING_WEB_PORT`, `FASTDAV_WEB_PORT`, `FLOWCHAT_PORT`, `ARRDECK_PORT`: the container side) only if you also change the container port. Set the variable to `off` to turn one off.
  - Installed before these ports existed? In **Docker → S71-Hub → Edit**, use **Add another Path, Port, Variable**: choose *Port*, set **Container Port** to the app's number above and **Host Port** to the one you want.
- **Unraid templates path (`/unraid-templates`).** Mount `/boot/config/plugins/dockerMan/templates-user` here, read-only, so backups include your exact container template. Without it, the backup includes a template rebuilt from the current settings.
- **Trash (`TRASH_DAYS`).** What you delete in Shelf, on its phone app or through FastDAV stays in a trash for 30 days. See [Trash](#trash). `0` turns it off.
- **PUID/PGID/UMASK.** The apps run as this user (default `99:100`, Unraid's nobody:users), so files on your shares keep normal owners.

## Setup guides

Every service that needs something the first time has a guide: one small step per screen, in plain words. The first time you open such a service, its guide opens by itself. Later it's behind **Setup guide** at the top of the page. **Setup guides** in the menu lists all of them, and says which are ready, which have steps left, and which services are off.

- **RaidPilot ticks what's done.** A guide starts at the first step that's still open. What you do elsewhere, in Unraid or on your phone, is ticked within a few seconds. Only steps that RaidPilot can't see, such as a port in your router, you tick yourself.
- **Connecting happens in the guide.** You type the address and the key or password there, and RaidPilot tries them at once and says what's wrong. **What do I write here?** under an address looks for the program on your server.
- **Some steps are on another page.** The guide takes you there, and a strip at the bottom brings you back to where you were.
- **You can stop at any time.** Steps marked "if you like" can be left out. If you don't want guides to open by themselves, switch that off at the bottom of the list.
- **A service that's off** can be switched on in its guide.

The guide **A safe sign-in** makes the secret for your authenticator app and lets you try its code before you put it into the container settings, so a mistake can't lock you out. RaidPilot doesn't keep it.

Guides are for the owner, in a browser or the RaidPilot app. For a new service, add its steps to `hub/web/assets/guides_list.js` and what's done to `hub/guides.go`; a test checks that both know the same steps.

## Backup and restore

Go to **Backup & restore** in the menu.

- **Full backup.** One zip holds:
  - the hub settings and every app's data;
  - the container template;
  - a `README.txt` and a `backup-info.json` manifest.

  To move to a new Unraid server: install the container, sign in with the password from the template, and restore the zip.
- **Per-app backups.** Each app has its own backup and restore. Restoring one app leaves the others alone.
- **Shared folders.** Shelf, Syncking and FastDAV folders are left out by default, because those shares are usually backed up elsewhere. You can turn them on. Their trash is never in a backup. [Notes](#notes) are the exception: they are in every full backup. The installer files under Tools are left out too, until you turn them on there, and so are the phones' apps, which are in Shelf's folder.
- **Format.** Backups use ZIP64, so there's no 4 GB limit. Each new zip is read back to check it before it's kept.
- **Restore safety.** Before a restore, the current data is moved to `/config/.before-restore-<time>`. Notes kept as files stay in their folder: one that has changed since the backup is kept beside the restored one, as `<name> (before restore <time>)`.
- **Nightly backups** are optional. They keep the newest N copies.

**Off-site copy.** These zips stay on the server. For an encrypted copy outside your home, of your shares and these zips, press **Set it up** under **Off-site copy** on the same page. It uses [Backrest](https://github.com/garethgeorge/backrest) in a container of its own. [backrest/README.md](backrest/README.md) has the steps.

## Moving in from the separate containers

Already running Shelf, FastDAV, FlowChat, RaidPilot, Syncking or the DialDeck worker as their own containers? **Backup & restore → Move in from the old containers** brings them into the hub, so everything carries on where it left off. There's no restore, and devices don't sign in again.

1. In the hub's container settings, map **Old app data** (`/import`, read only) to `/mnt/user/appdata`, and **Unraid templates** to `/boot/config/plugins/dockerMan/templates-user`. The hub finds the old containers through their templates.
2. Open the page. Each old container is listed, with what carries over and anything to check first.
3. Press **Move in**. For each one the hub:
   - stops the old container and turns off its autostart;
   - copies its data in (the old copy is left untouched, so you can go back by starting it again);
   - brings its settings along: passwords, keys and the rest.

   The hub's own data for that app is kept aside in `/config/.before-import-…` first.

What carries on:
- **Shelf:** phones and PCs stay signed in. The hub runs Shelf with the old sign-in key, user and password, so the tokens it gave out stay valid. Thumbnails come along too.
- **FastDAV:** every user and device app password, and the HTTPS certificate devices already trust. If the hub's files folder is a different one, each user's folder is adjusted to stay on the same files.
- **FlowChat:** messages, notes, files and codes, and signed-in devices. Its data is locked with its password, which comes along. If the hub's container settings set another password, FlowChat moves the data over to it.
- **Syncking:** the device identity, so your PCs and phones reconnect by themselves, with no pairing again. Each synced folder is pointed at the same server folder through the hub's mappings; a folder the hub can't reach is named on the page.
- **Dashboard:** its servers and settings.
- **DialDeck:** the worker's Nextcloud folder, passphrase and screenshot service, so the browser extension carries on unchanged.
- **ArrDeck:** Sonarr, Radarr and Prowlarr connect with their API keys, read from their own settings.

**Old addresses.** If devices reach an app at its own address, like `shelf.example.com`, enter it under **Old addresses**. Then, in your reverse proxy, point that address at the hub's address and port. The hub serves the app there exactly as the old container did, with the app's own sign-in, so devices keep their address. This works for Shelf, FlowChat and FastDAV's web page; WebDAV itself uses the hub's WebDAV port.

Settings set in the hub's own container settings always win over the ones that came with an app.

## DialDeck

The hub stores DialDeck's sync data. The data stays encrypted with your DialDeck passphrase, and the hub only ever sees the encrypted files.

- **Sign in from the extension.** In DialDeck, go to **Settings → Sync → S71 Hub account**. Enter the hub address and your hub username and password. The browser gets its own device password, which you can revoke on the DialDeck page.
- **Any WebDAV client.** Create a device password on the DialDeck page and use `http://<server>:8080/dialdeck/dav/`.
- **Another WebDAV server.** You can keep the data on Nextcloud, FastDAV or similar instead.
- **Background screenshots.** On the DialDeck page, point the hub at a headless browser in another container:
  - **browserless** (`ghcr.io/browserless/chromium`), using its address and token;
  - or **any Chrome DevTools endpoint**, for example `http://<server>:9222`.

  The hub takes thumbnails for dials set to *Screenshot* and saves them into the sync data. In DialDeck, set Screenshots to *Server worker*.

## ArrDeck

ArrDeck runs as an app of its own inside the container, like the others: it has its own row under Settings → Apps (status, version, **Logs**, **Restart**), and its problems show in its own log, including anything that stops its page from loading in the browser. On the ArrDeck page, add your Radarr, Sonarr, Prowlarr, Bazarr and Mangarr servers, or import an nzb360 backup. The hub keeps the API keys and makes the calls for the browser, so the keys never reach the browser.

**Two or more servers.** Open ArrDeck → Settings → Add server. Give each profile a name, enter its own addresses and API keys, test each connection and choose Save servers. Select the active server above the tabs. Each profile has independent search results, indexer filters, quality profiles and root folder choices. Re-enter credentials when changing a service address.

**Bazarr.** Use its base address (usually port 6767, including any reverse proxy prefix) and key from Settings → General. The Bazarr tab lists missing subtitles for movies and episodes. Confirm a search to let the selected server download missing subtitles for a movie or an entire series. Shared users retain their existing movie and show permissions.

**Mangarr (manga).** The Manga tab has the library, new chapters, the download queue, wanted (missing) chapters and Add; manga also show up in ArrDeck's Search. Two different apps are called Mangarr, and their APIs differ, so pick yours under **Which Mangarr** in ArrDeck → Settings. **Test** detects it and switches for you.
- [Asion001/mangarr](https://github.com/Asion001/mangarr) (port 8787, the default). Adding a title looks it up in your metadata providers, then lets you pick the source to download from (Mangarr's quick search shows the best matches with a score).
- [KiranTheRam/mangarr](https://github.com/KiranTheRam/mangarr) (port 6996). Adding a title needs only the library folder; Mangarr finds the sources itself.

The API key is in Mangarr's settings (or set with `MANGARR_API_KEY` there). In the container settings, `MANGARR_URL`, `MANGARR_API_KEY` and `MANGARR_FLAVOR` (`asion` or `kiran`) fill in the first server.

## Mail

Mail is Fastmail or Thunderbird, each in a container of its own. Each has a switch under **Settings → Services**. One runs at a time, so switching one on switches the other off:

- **Fastmail** (`S71-Fastmail`, the default): Fastmail's own web app, kept open and signed in on the server. Links in your mail open in your own browser. See [fastmail/README.md](fastmail/README.md). **Own window** on the Mail page opens Fastmail itself in a window of your browser instead, which needs no container.
- **Thunderbird** (`S71-Thunderbird`): the real Mozilla Thunderbird with its add-ons, shown in the browser. See [thunderbird/README.md](thunderbird/README.md).

Each has its own addresses, accounts and settings. Both follow **When I pick Mail in the menu**: this page, inside the hub, or full page. Changing the app, there or under **Mail → Settings → Mail app**, starts its container and stops the other one.

**No mail in the hub:** switch both off. The containers stop and stay off after a restart of the server, and Mail leaves the menu and the home page. Accounts and settings are kept for when you switch one on again.

**Setting one up:** switch it on and open **Mail**. The page has one command for Unraid's terminal, which puts the template on the server with everything filled in but the password. Add the container from it, and the page finds it and takes its address by itself.

Finding, starting and stopping the containers needs `UNRAID_URL` and `UNRAID_API_KEY`. If your containers have other names, set `FASTMAIL_CONTAINER` and `THUNDERBIRD_CONTAINER`.

## Isolated browser

Opens links you don't trust in a browser that runs on the server, not on your PC. Each session starts clean, can't reach your home network, and is wiped when you close it. It's off until you switch it on.

1. Switch it on: Settings → Services → **Isolated browser**, and open it in the menu.
2. Follow the steps there: a command for Unraid's terminal puts the template on the server, and you add the `S71-Browser` container from it with a password. The page then fills in its address; type the same password and save. [browser/README.md](browser/README.md) has the details, and what it does and doesn't protect you from.
3. From now on **Isolated browser** in the menu opens the browser itself, beside the menu: the one that's still open, or a clean one. The button with three lines, at the right of its bar, leads to a box for a link, the open browsers and the settings.

**On a phone**, also in the RaidPilot app, it shows mobile pages, as wide as the phone, with a small bar. Tablets and computers get the full browser.

**From other apps:** put `https://<your hub>/open#` in front of a link. The hub shows the link and asks before it opens it, so another site can't open anything by itself. Only http and https links work.

With `UNRAID_URL` and `UNRAID_API_KEY` set, the hub starts the container when you open the browser and stops it after 10 minutes without a session. **Keep the container running** on its page turns that off. If your container has another name, set `BROWSER_CONTAINER`. `ENABLE_BROWSER=false` keeps it off for good.

## Nginx

The **Nginx** page runs your Nginx Proxy Manager (its own container, tried with 2.17.1), so you
don't have to open it: sites, redirects, ports, closed names, certificates and access lists.

1. Open **Nginx** in the menu and enter Nginx Proxy Manager's address at home
   (`http://192.168.1.10:81`), an administrator's e-mail address and password there, and your
   RaidPilot password or code. An account made just for RaidPilot is best. With two-step sign-in it
   asks for that code once and stays signed in. The sign-in is kept encrypted.
2. Look at **Defaults** once: your domain, your server, the certificate (one for `*.example.com` is
   best), always https, WebSockets, blocking common attacks, an access list, or RaidPilot's own
   sign-in. The first time they're taken from the sites you have.

From then on a new site takes a name and an address: `films` and `7878` make
`films.example.com` go to port 7878 of your server. The address box offers your running containers
(with an Unraid key), RaidPilot finds out by itself whether the app speaks http or https, and tries
the site right after adding it. If its name isn't in your domain's DNS yet, it says so: the page
doesn't change DNS.

- **Nothing stays broken.** When nginx refuses a change, Nginx Proxy Manager keeps it and the site is
  gone. RaidPilot puts it back at once and says what nginx didn't like.
- **Undo.** Every change and deletion made here can be put back under **History**, which also shows
  Nginx Proxy Manager's own record.
- **Behind RaidPilot's sign-in** is a switch: it puts the [gateway](#gateway-the-hubs-sign-in-for-other-sites)'s
  text into the site, keeps it up to date, and never shows its key. Enter the two addresses under
  Settings → Gateway first.
- **Your code** is asked for when a change could open something: taking off a sign-in or an access list,
  text for nginx, Unraid's or Nginx Proxy Manager's own pages, the ports for the terminal and file
  shares, and RaidPilot's own site. That site can't be switched off or deleted here, and a change to
  it is put back when RaidPilot stops answering.

Only the owner sees the page; the phone and PC apps can't use it. Nginx Proxy Manager keeps working
as before, also when RaidPilot is off. `ENABLE_NGINX=false` takes the page away. If RaidPilot can't
reach a container that has an address of its own, switch on Unraid's Settings → Docker →
**Host access to custom networks**.

## Pi-hole and your phones

The hub manages the Pi-hole on this server (its own container, Pi-hole 6) on its **Pi-hole** page:
blocking on, off or paused, today's numbers, recent lookups with one-click Allow or Block, the
allow and block lists, and blocklists, with HaGeZi's well-kept lists one click away. Every site you allow yourself, there or in Lookups,
is kept under **Lists → My allowed sites**, with the day, what it's for, and a Remove button. In Pi-hole,
make an app password (Settings, Web interface / API, Configure app password) and give it with
Pi-hole's address in the page's Settings tab.

**Overview → Restart Pi-hole** asks Pi-hole 6 to restart its DNS service (FTL). Lookups may
pause briefly while the hub waits for Pi-hole to reconnect. The Docker container stays up.
If Pi-hole refuses the request, check its API permissions and `webserver.api.allow_destructive`.

**Lists → Allow a whole service** lets you choose a preset or enter a custom name and domains.
Review the domains before confirming. The rule covers each listed name and all its subdomains,
including trackers there, for devices in Pi-hole’s Default group. Presets cover common domains
and you can edit them if a service uses other hosts. **Remove** deletes just that service rule.
Your individual site rules, other groups and blocklists stay in place.

**Phones** get Pi-hole anywhere, over mobile data, through a WireGuard tunnel the hub runs
itself (no extra container rights). Forward UDP port 51820 on your router to the server, give the
name phones reach it at (e.g. your dynamic DNS name), and add a phone to get its QR code. Each
phone is:

- **DNS only**: only lookups use the tunnel, so it's light on battery and your upload.
- **Everything through S71**: all its traffic leaves from S71, like an exit node.

The hub enforces the mode whatever the phone's own settings say, and a phone can never reach
the hub's internal apps or other phones. Lookups reach Pi-hole with the phone's tunnel address
attached (EDNS client subnet, which Pi-hole reads by default), so Pi-hole lists each phone on its
own. On the phone, WG Tunnel can use Shizuku to switch the tunnel off on your home Wi-Fi; set
Android's Private DNS to Off or Automatic, since a Private DNS name overrides the tunnel's DNS.

### Private DNS, without a VPN

Android can also send its lookups to Pi-hole by itself, with the setting **Private DNS**. That needs
no app, and leaves the phone's one VPN slot free. Only lookups go home, encrypted, and Pi-hole lists
each phone on its own. It's off until you switch it on, under **Pi-hole → Phones**, and it needs:

1. **A record** for `*.dns.example.com` (a name of your choice) that leads to your home's address. In
   Cloudflare, set it to *DNS only*: the proxy (orange cloud) doesn't pass lookups on.
2. **A certificate** for `*.dns.example.com` in Nginx Proxy Manager, from Let's Encrypt with your
   domain's DNS. Make it on the **Nginx** page. RaidPilot takes it from there, and each renewed one too.
3. **The port:** on your router, forward TCP port 853 to port 8853 of the server. If you installed
   S71-Hub before this existed, add the port to the container: container port 853, host port 8853, TCP.

Then add a phone, and enter its name on the phone under Settings → Network & internet → Private DNS.
Each phone has a name with a long random part, which is what lets it in: other callers aren't
answered, so your Pi-hole isn't open to the internet. The network the phone is on can see that name,
but not what it looks up. If a name gets out, remove the phone and add it again.

While the server or your internet at home is off, and after the panic button, a phone with Private
DNS finds nothing. Set it to Automatic until they're back.

## Tools

**Tools** in the menu has what you need to set up a new PC, under **Windows & Linux**, and a new phone, under [**Android**](#tools-for-android). Nothing needs setting up first; `ENABLE_PCTOOLS=false` takes the page away.

- **Apps.** Tick what you want and pick **See the script**. Windows uses winget. Linux uses apt, dnf or pacman, whichever fits the distribution you choose, and Flathub for what that doesn't have. The script skips what's installed, carries on when one fails, and lists what failed at the end. Add, change, hide and group apps with **Edit** and **Add an app**, and keep what's ticked as a named set, such as "Work laptop".
- **Settings.** Common preferences for Windows and Linux (GNOME), and scripts of your own. Each says what it changes and shows its script. The PC notes the old value first, so **Undo the settings**, next to the script, can put it back. A few can't be undone, and say so.
- **Checklist.** Your own steps in your own order, with notes, links and commands to copy. Add each PC by name to tick them off separately.
- **Installer files.** Drivers, licensed apps and tools, with a version, notes and their SHA-256. Uploads carry on where they stopped.

**Running the script on the new PC.** Download it, paste it, or pick **Make a one-time link** for a short line to type there. The script lists what it will do and asks before it starts. For settings marked *administrator*, run it in an administrator window. A one-time link works once, within 10 minutes, over https or on your home network only, and holds that script and nothing else. The scripts never contain the hub's passwords or keys.

**Who can change it.** Only a browser signed in to the hub; the phone, Windows and extension apps can't use the PC side. Adding or changing an app, a script, a command or link in the checklist, or an installer file also asks for your authenticator code (your password, without two-step sign-in), once every 15 minutes.

**Where the installer files are.** In `/config/pctools-files`. To keep them on a share, add a path to the container with that as its container path. Files you copy in yourself are listed too. Full backups leave them out unless you switch that on under Installer files; Backup & restore can always back them up on their own.

### Tools for Android

**A new phone with your apps on it, in one go.** The RaidPilot app sends the apps you installed to the server, and installs them on another phone. It needs [Shizuku](https://shizuku.rikka.app) running on both, which lets an app do what otherwise takes a cable and a computer.

1. On the old phone: the RaidPilot app → menu → **Phone apps** → **Back up**. Apps that are there already aren't sent again. Switch on **Back up by itself** and new ones and updates follow once a day, on Wi-Fi while charging.
2. On the new phone: sign in to the RaidPilot app, open **Phone apps** → **Install**, tick all or a few, and tap **Install**.

- **Only the apps,** not what's in them: no accounts, settings, messages or game progress. Android keeps those to the app itself.
- **Where they are.** In Shelf's folder, under `Phone apps`: a folder for each app, one in it for each version, with ordinary APK files. The Android tab changes the folder, and how many versions it keeps. A version that one of your phones still has always stays.
- **Another kind of phone.** Many apps come in parts made for one kind of processor and screen. The app looks at that before it installs, and says which ones don't fit.
- **Checked twice.** RaidPilot takes the checksum of each file when it arrives. If a file in the folder is changed afterwards, it isn't handed out any more. The phone checks it again, and that the same maker signed it, before it installs anything. The phone's sign-in can add apps and fetch them, not delete or replace any.
- **What doesn't come along.** An app you paid for asks Google Play whether you did. Banking apps may want to be installed from the Play Store. System apps aren't backed up: the new phone has its own.

**Keep apps awake.** Mail or messages come late because the phone puts the app to sleep? In the RaidPilot app: menu → **Keep apps awake**, and tick it. With Shizuku this takes the app out of battery saving, the limits on work in the background and Android's groups of rarely used apps, and it's put back when the phone undoes it. On a Samsung, also add the app under Settings → Battery → Background usage limits → **Never sleeping apps**: only you can change that list.

## App cleaner

Takes the trackers out of an Android app: you upload its APK file, RaidPilot shows which trackers are in it, cuts the ones you tick, and gives you the app back to install. It's off until you switch it on.

**For simple apps:** music players, readers, games, tools. Don't use it for apps that check whether they were changed. Banking, payment and government apps, password managers and sign-in apps refuse to run afterwards, or lock you out. RaidPilot warns you when an app looks like one of these. It doesn't get around licences, purchases or protection against copying.

1. **Switch it on:** Settings → Services → **App cleaner**, and open it in the menu.
2. **Upload the app.** It takes `.apk` files, and packages with several parts (`.apks`, `.xapk`, `.apkm`), which become one file.
3. **Choose what to cut.** Advertising and analytics are ticked. Crash reports, notifications, maps and signing in with other accounts often do something you want, so they say what stops working, and aren't ticked.
4. **Download and install.** The cleaned app has another signature than the original, so Android doesn't install it over the original: remove that first, and with it the app's data on the phone. Later versions that you clean here do install over it, because RaidPilot always signs with the same key.

**What it does.** Calls to the internet from a tracker's code lead nowhere, its start is stopped, the makers' own off switches are set, its servers' addresses are made useless, and the permission for the advertising ID is taken out. The app's own code stays as it is. If an app's maker has renamed the code of a tracker, RaidPilot can't recognise all of it, but it still finds the addresses of its servers. Google's or the app's own servers can still see that you use the app.

**The lists.** RaidPilot brings its own list of trackers. If you like, it also uses the list of [εxodus](https://reports.exodus-privacy.eu.org) and [HaGeZi's block list](https://github.com/hagezi/dns-blocklists). It looks for new ones every day; under **What it knows** you can choose every week, every month or never.

**Malware check.** Every app you upload is also checked for malware, trojans and viruses, before you install it anywhere. The answer is **Looks safe to install**, **Be careful** or **Don't install it**, with the reasons. It looks in four ways:

- **Known viruses:** [ClamAV](https://www.clamav.net), the open virus scanner, with its makers' daily patterns. They take about 400 MB in RaidPilot's settings folder. The scanner uses about 1.5 GB of memory while it looks, and none otherwise. It waits while less than 2.5 GB is free.
- **Known bad files, signatures and servers:** the public lists of [Echap](https://github.com/AssoEchap/stalkerware-indicators) (apps for spying on somebody), [Zimperium](https://github.com/Zimperium/IOC) (bank trojans and others) and HaGeZi (dangerous servers).
- **How the app behaves:** RaidPilot reads its code for what malware does, such as tapping on the screen in your place, reading codes from messages, or hiding another app inside. That finds malware nobody has reported yet. The rules are in `hub/apk_malware.json`, and newer ones arrive with the lists.
- **Whether it's real:** a well-known name on an app from somebody else, or a well-known app signed by another key.

Apps you uploaded are checked again every time the patterns, lists or rules are newer. When the answer gets worse, you get a notice, also on your phone. For that, the files of the newest 60 apps stay on the server, up to 10 GB; switch it off for an app on its page. Nothing you upload leaves your server, and no app is ever started. No scanner finds everything, and now and then one is wrong about a harmless app.

Don't need it? **App cleaner → Malware check → Switch the malware check off** deletes its database, some 400 MB, and the answers it gave. Switching the whole app cleaner off deletes the database too. Switched on again, RaidPilot fetches it anew.

The phone app has a malware check of its own, for the apps that are on the phone: menu → **Malware check** (from version 3.2). It uploads nothing.

**Your key.** RaidPilot makes the key that signs your apps, and keeps it in its settings folder. It's in RaidPilot's backups. Without it, a new version of an app doesn't install over the one you have.

The files of apps that aren't checked again are deleted after 7 days. A cleaned app stays until you delete it. Only you can use the app cleaner, not people you added, and not the phone app or the Windows app. `ENABLE_APKCLEAN=false` keeps it off for good.

It's built with [ARSCLib](https://github.com/REAndroid/ARSCLib), [apksig](https://android.googlesource.com/platform/tools/apksig/), [dexlib2](https://github.com/google/smali) and [Guava](https://github.com/google/guava), and runs on [Eclipse Temurin](https://adoptium.net). Their licences are in the image, in `/opt/s71/apkclean`.

## Logs

**Logs** in the menu puts everything needed for troubleshooting in one place:

- **Hub & apps:** a live view of the hub and every service in it: sign-in, requests, firewall, backups, clipboard, ransomware alert, public page, the Unraid API, DialDeck, ArrDeck, and the output of each app (Dashboard, Shelf, Syncking, FastDAV, Flowchat, ArrDeck). Each line has a time, a source and a level. You can filter by source and level, and search. Each source shows its error and warning counts for the last day. An app's **Logs** button under Settings opens it here.
  - Apps starting, answering, crashing (with their last words, which usually say why), restarting and stopping are all logged.
  - Sign-ins (and failed ones), sign-outs and settings changes are logged too.
  - Server errors and slow requests are always logged. **Detailed logging** adds every request, plus each clipboard item's kind and size (never its text or code). Turn it on while chasing a problem.
- **Unraid:** syslog, docker.log, dmesg, nginx, libvirt and the rest, with search and a level filter. They are read from Unraid's `/var/log`, mapped read-only by the template's **Unraid logs** setting, or else through the Unraid API (`UNRAID_URL` / `UNRAID_API_KEY`).
- **Timeline:** the hub, its apps and an Unraid log of your choice, merged in time order, to see what Unraid was doing when something in the hub went wrong.
- **Download troubleshooting bundle:** one zip with the hub's log files, each app's recent output, the hub's state, and the end of each of Unraid's logs. The state covers versions, app states, disk space, and which settings are set: values only for harmless ones, never secrets.

Passwords, API keys and tokens are masked everywhere: on the page, in the files and in the bundle. The hub's log is kept in `/config/hub/logs` (10 MB per file, 5 files), so it survives restarts and container updates. It also goes to the container's own log (Docker → S71-Hub → Logs).

## Nightly check

At midnight RaidPilot goes through itself and your server, from the main parts to the smaller things, and writes down what's broken or worth a look. It's on from the start; **Settings → Nightly check** has the switch, the time, and **Check now**.

- **It only reports.** Nothing is repaired, restarted or changed. What it says comes from trying things, one after the other so that an older processor hardly notices, and not from the assistant's AI model. A round takes a minute or two, and stops after 12 minutes at the latest.
- **The main parts first:** settings can be saved and there's room left; every part of the pages loads; about 35 of RaidPilot's own addresses are tried without a sign-in, and must all refuse; the https address answers and its certificate isn't about to run out; the internet can be reached and the clock is right; Unraid answers, with its array, disks, temperatures, space, last parity check, UPS and containers; the last backup is recent and opens; the copy outside your home is recent; and every app runs and shows its page.
- **Then the services:** Pi-hole (with a real lookup), Nginx Proxy Manager's sites and certificates, sites behind RaidPilot's sign-in, the phones' tunnel, the firewall's list of countries, the helper on Unraid, the relay, Radarr, Sonarr, Prowlarr, Bazarr and Mangarr (with what they say about themselves), torrents, mail, the assistant, Drop, and what each page asks for when it's opened.
- **Then the smaller things:** feeds and podcasts that fail, holiday lists, whether the phone still sends its places, and the errors in the log since the last check, with the same ones counted together.
- What's switched off or not set up is listed as not tested. Whatever fails is tried again a few seconds later, so a container that's just restarting isn't reported.
- **Notifications** go out through Unraid, only when something new turns up or is still there after three days. **Ignore this** keeps a finding out of them and off the list.
- **Copy the report** gives the findings as text, with the details somebody needs to fix them. Passwords and keys are left out. The last 14 reports are kept.
- If the server is off at midnight, the check runs a few minutes after it starts. During a backup it waits.
- The assistant can read it too: ask "what did last night's check find?"
- To see whether the internet can be reached and the clock is right, it asks github.com for the time. That's the only thing it asks outside what RaidPilot already uses.

## Assistant

A chat (**Assistant** in the menu) that answers questions about the server and does things for you: restart a container or a hub app, start, stop or reboot a VM such as Home Assistant, start or stop the array, run a parity check, read the logs, add movies and shows through ArrDeck, and control Home Assistant devices.

- **Offline.** The model runs inside the hub (llama.cpp, CPU only). Nothing you ask leaves your network. The only time the hub goes online for it is when you press **Download** on the Setup tab, and the file is checked against its published checksum. You can also use an engine already on your network (Ollama, llama.cpp, LocalAI); the hub only accepts private and local addresses for it.
- **Small and quick.** The recommended model, LFM3 1.7B, is a 1 GB download and uses about 2 GB of memory while loaded, half of which Linux can take back when something else needs it. In our tests on the assistant's own requests it did the right thing 42 times out of 44; Qwen3 1.7B, which was recommended before, 32 times, so it isn't offered any more. If you have it, it goes on working. The Setup tab then offers **Switch to it**: one press downloads LFM3 and uses it as soon as it's there and checked. **Delete** next to Qwen3 frees its space. On an older 4-core CPU it answers in a few seconds. It runs at low priority, so the mover, parity checks and transfers come first. After 30 idle minutes (you can change this) it frees the memory; the next message then takes a few seconds longer.
- **Plain requests need no model.** "Restart plex", "stop the array", "add Dune (2021) and Arrival" or "what's downloading?" are understood by the hub itself: the card is there at once, even while the model isn't loaded, and a small model can't misread it. The model gets everything else.
- **You stay in charge.** Each action waits for your approval. The card shows what the hub itself will do, worked out from your Unraid; the model's wording plays no part in it. Stopping the array, unlocking a door, disarming an alarm or forcing a VM off also need your hub password (or authenticator code). On Setup you choose, per action, whether it runs by itself, needs approval, needs the password, or is off. The hub also checks that you actually named what an action is for: "restart plex" restarts the Plex container even if the model picks the wrong tool.
- **Movies and shows.** With Radarr or Sonarr set up in ArrDeck, ask for titles in a sentence, or paste a whole list, up to 150 titles in one message. Numbers, bullets, years, "season 2", ratings, and IMDb, TMDB or TVDB links are all understood. The hub looks every title up in Radarr and Sonarr and shows one card with posters: untick what you don't want, choose between two titles with the same name, and pick the quality and the folder (it starts with what most of your library uses, then with what you chose last). What you already have is listed and left alone. One press adds them all and starts the downloads.
  - It also tells you what's downloading, what comes out in the next week, whether you have a title and which episodes are missing. It can search for a title again, stop following it, or remove it from the library; the files stay.
  - To have titles added without asking, set **Add movies and shows** to **Runs right away** on the Setup page. Then only certain matches are added: two movies with the same name, or a title you didn't write yourself, still wait for you.
  - Radarr and Sonarr go online to look a title up, and the posters on the card come from TMDB and TVDB, as in ArrDeck. That's the only part of a request that leaves your network.
- Every approval, decline and result is in **Logs → Assistant**. Each message shows when it was sent, received and answered.
- Rebooting or shutting down the server isn't something the assistant does: it points you to the **Server** page, which can.
- More services can be added: each is one file with its actions (`hub/ai_links.go` explains how, `hub/ai_arr.go` is the example), and the settings page, the suggestions and the cards follow from it.
- Optional, later: for Home Assistant, set `HA_URL` (for example `http://192.168.1.20:8123`) and `HA_TOKEN` (in Home Assistant: your profile → Security → Long-lived access tokens).
- Models are kept in `/config/ai-models` (`HUB_AI_MODELS`). They aren't in backups: download them again after a restore.

## Unraid keys

The hub and Dashboard reach Unraid with an API key. One key in `UNRAID_API_KEY` can do everything, as before. Two are safer, because the one in use all day can then only look:

| Setting | Used for | Rights to give it in Unraid |
|---|---|---|
| `UNRAID_API_KEY` | Showing things: Dashboard, the public page, logs, load history | Role **Viewer** |
| `UNRAID_ACTION_API_KEY` | Changes: start, stop, update, alerts, the array | No role. Docker: read, update, delete. VMs: read, update. Array: read, update. Notifications: read, create, update, delete. Me: read |

1. In Unraid: *Settings → Management Access → API Keys → Create*, once for each key.
2. Put them in the container settings and press **Apply**.
3. Look at **Settings → Unraid keys** in the hub. It asks Unraid what each key may do, and says what's missing and what's more than the hub uses. Then delete the old key in Unraid.

The key for changes needs three more rights only if you do these things from the hub: Vars read and update (SSH), Config read and update (plugins and UPS), API key read (the list of keys). A plugin runs as root, so a key that may install one is as strong as Admin.

The keys stay on the server: no page, app or answer contains one, or a piece of one. The key for changes isn't saved in Dashboard's folder either, so it isn't in backups. With two keys set, they also replace the one Dashboard saved for this server before. A key saved in Dashboard is only ever sent to the address it was entered for.

**What Dashboard can change on Unraid itself,** under **Tools**: install a plugin and follow it line by line, turn SSH on or off and set its port, change the UPS settings, and see which API keys there are with what rights. It asks Unraid's API what it can do and leaves out what it can't, so an older Unraid shows less. With Unraid's API 4.30 or newer you can also group containers in folders and order them (Docker → ••• → **New folder**). Unraid's API keeps them; going by its source, Unraid's own Docker page doesn't show them yet.

- Installing a plugin, SSH, the UPS and starting or stopping the array ask for your authenticator code, or your password without one, as the **Server** page does. Stopping or removing a container still takes two taps.
- A plugin only installs from an `https://` address, because it runs as root.
- App tokens (phone, Windows, browser extension) can't reach Dashboard, so none of this works with one.
- **Backup of the boot device:** the API has a name for it, but answers "Not implemented". Use Unraid's own pages.

**Live numbers:** CPU, memory, network, container load, notifications and new log lines come in as Unraid sends them, instead of being asked for every few seconds. That needs a WebSocket to `UNRAID_URL`; the address at home has it. Without one, or with an older Unraid, Home asks on a timer as before. Unraid only sends while a page that shows them is open and in view. A page that's open when you sign its browser out can get them for up to 5 minutes more.

## What's happening (Dashboard)

The top of Dashboard names what keeps the server busy: a parity check, the mover, file transfers (with the computer's address), containers, VMs and anything else.

**Large file transfers:** a big copy between a computer at home and the server, of any size, is recognised by itself once it has run for two minutes and moved a few gigabytes. Dashboard then shows which computer, to which share and disk, how fast, how much so far, and what it does to the disks. **Large file transfers** under it lists the earlier ones.

- With turbo writes ("reconstruct write"), Unraid reads all the other disks of the array while it writes one and parity. Every disk is busy at the same speed, and that's normal.
- It goes by the server's network cards and by how hard Samba or NFS works, so downloads, the mover and parity checks aren't mistaken for one.
- The computer's name comes from the RaidPilot helper, when it runs. The share and folder come from Unraid's File Activity plugin, when it's installed and on. Without them you see the computer's address and the disk.
- Several computers connected at once? Add `SYS_PTRACE` (below) to know for certain which one it is.

**Ransomware alert:** the hub watches in the background, whether or not a page is open. It reacts when a computer keeps reading files on the user shares and writing them back at a similar rate for over a minute, with no mover running. Ransomware that is encrypting files looks like that; so can a big sync or backup.

When that happens, the hub:
- creates an Unraid notification with importance **Alert**, which Unraid's notification agents (email, Discord, …) deliver;
- shows a red warning on Dashboard;
- sends a reminder every 30 minutes while it continues.

It needs `UNRAID_URL` and `UNRAID_API_KEY`, the same ones Dashboard uses. The API key must be allowed to create notifications. In Unraid's notification settings, make sure your agents are turned on for **Alert** notices. Turn this off with `RANSOMWARE_ALERT=false`.

**Panic buttons on the alert:**
- **Stop the array now.** All disks are unmounted, so file sharing stops and nothing more can be changed. Containers and VMs that use the array stop too. Start the array again from Storage. This is the strongest action Unraid's API allows: it has no way to turn off only SMB, block one computer or shut the server down.
- **This is expected.** Silences the warning for that computer for 4 hours (for a copy, sync or backup you started). Other computers are still watched.
- **What to do.** Steps for what the server can't do itself, such as unplugging that computer.

**Optional auto-stop:** set `RANSOMWARE_AUTO_STOP_MINUTES`, for example to 10. If nobody reacts to the alert in that time and files are still being rewritten, the hub stops the array and sends a second notification. It's off by default.

**Where the data comes from:**
- **Parity, mover, network and disk numbers:** the Unraid API.
- **Who is doing the reading and writing:** the server's process list, because the Unraid API has none. The template maps `/proc` to `/host/proc` read-only for this.

**Seeing every transfer:** to read every program's disk activity, and to see which computer an SMB transfer comes from, the hub needs `--cap-add=SYS_PTRACE` under **Extra Parameters**. The template has it since 26 December 2026. A container installed before that keeps its own settings: in Unraid, **Docker → S71-Hub → Edit → Advanced View**, add it after what's there, and **Apply**.

> **Trade-off:** `SYS_PTRACE` lets the container inspect other programs on the server. The hub only reads activity counters and connection addresses. If you don't want that, take it out of Extra Parameters: everything else works without it.

Without the mapping, the parity, mover and disk lines still work.

## Trash

Deleting in Shelf (the page or the phone app) or through FastDAV moves the file or folder to a trash, where it stays for 30 days.

- **Restore.** In Shelf, choose **Undo** right after deleting, or the trash button at the top. In FastDAV, open its page and go to **Trash**. A file goes back to its old folder; if its name is taken by now, it gets a new one.
- **Free the space sooner.** Files in the trash still use disk space. Delete single ones or empty the trash in the same two places. In Shelf, **Delete forever** skips the trash.
- **Where it is.** Each share has its own hidden folder, `.s71-trash`, so deleting is instant however large the folder is. Shelf and FastDAV show the same trash for the same share. Syncking doesn't sync it, and backups leave it out.
- **Not in the trash:** files replaced by a newer copy, files deleted over SMB or by Syncking (which has its own archive), and files deleted on the server itself. A whole share can't go to the trash: delete what is inside it, or delete the share on Unraid's **Shares** page.
- **How long.** Set **Shelf and FastDAV: days in the trash** (`TRASH_DAYS`) in the container settings. With `0` there is no trash, and deleting is final. Notes deleted in Flowchat still go there for 30 days.

## Leaving Nextcloud

A kit for the server copies your calendars, contacts, notes and files out of Nextcloud, lists your public links, and compares both sides. It only copies: Nextcloud stays as it is, so you can go back. Follow the [guide](nextcloud/README.md); it fits in one evening.

## Calendars and contacts

The hub can keep your calendars, tasks and contacts, on a page of its own and for your phone, Thunderbird and any other app that speaks CalDAV and CardDAV. It doesn't need Mail. It runs [Radicale](https://github.com/Kozea/Radicale) for this. It's off until you switch it on.

1. **Switch it on:** Settings → Services → **Calendars & contacts**, then **Set up**.
2. **Bring in what you have.** Export each calendar as `.ics` and your contacts as `.vcf` from Nextcloud, Google or an iPhone, then pick **Bring in a file**. Each file becomes a new calendar or address book. The page says how many events and contacts are in, and names any it couldn't read.
3. **Add your phone.** Open the hub at its HTTPS address and pick **Add a device**. On Android, install [DAVx⁵](https://www.davx5.com/) and scan the code: it opens with everything filled in. The page has the steps for iPhone and Thunderbird too.
4. **Open it in the menu:** **Calendar & contacts**. It shows the same calendars, tasks and contacts as your devices, and a change on either side shows on the other. The settings are under **Calendars and devices** there.

- **The page.** Month, week, day and list views, events that repeat (change or delete one, this and later ones, or all), reminders, tasks with dates, and contacts with pictures and groups. Deleting has an **Undo** for a few seconds. If an entry was changed on another device while you had it open, the page says so and saves nothing.
- **Invitations** are shown with who comes, but the page can't answer them, and changes you make there aren't sent to the others.
- **On Android.** Tested with DAVx⁵ 4.5.24 on Android 15: calendars, birthdays, shared calendars, contacts with photos, and tasks in [jtx Board](https://jtx.techbee.at/).
  - What you change on the phone reaches the hub by itself, usually within two minutes. What changes on the hub reaches the phone at the next sync: every 4 hours, or when you press **Synchronize now**. DAVx⁵'s account settings have the interval.
  - If the same event changes in both places before a sync, the hub's version stays and DAVx⁵ drops the phone's without telling you.
  - Events from more than 90 days ago stay on the hub only, unless you change that in DAVx⁵'s account settings.
- **On iPhone.** Nothing to install, but calendars and contacts are two separate accounts. In Settings → Apps, open **Calendar → Calendar Accounts** and add a CalDAV account, then **Contacts → Contacts Accounts** and add a CardDAV account. Use the hub's HTTPS address. Not tested on an iPhone yet.
- **Passwords.** Each device gets its own, shown once. It opens your calendars and contacts and nothing else of the hub, so it needs no two-step code. If you lose a device, remove its password on the same page.
- **Sharing.** **Share with someone** makes a password for another person. They see only the calendars you pick, and can change only those you allow.
- **Birthdays.** Switch on **Birthdays calendar** next to an address book, and your devices and the page get a calendar of the birthdays in it.
- **Public holidays.** On the calendar page, **Public holidays…** adds a country's, or a region's, as a calendar you can only look at, also on your phone. Every day says how sure it is:
  - **Official**: on the government's own list, or in its announcement. Lists are read for the UK, France, Japan, Hong Kong, Singapore and the US (federal holidays).
  - **By law**: a fixed day the government names, such as the UAE's National Day. It can still be moved.
  - **2 collections agree**, or **Not certain** when only one has it: no official list is read for that country yet.
  - **Expected**: follows the moon and isn't announced yet, so it can move by a day or two.

  Days that aren't certain have a broken edge, and "(expected)" or "(not certain)" in their name on your phone. Once a day is announced, open it and pick **Change the day**; when the list has it as official, that counts again. 

  **Look for changes** sets how often the hub checks: every day, or from every 3 hours to once a week. **Check now** does it at once, and **What changed** lists days that moved or were announced. The list is made every 3 hours on GitHub from the governments' sites (`holidays/build.py`). The hub doesn't tell GitHub which countries you picked. When an announcement is due within two days, the hub looks every hour.
- **Hijri dates.** The **Hijri** button on the calendar page switches them on and off. Each day then shows both dates, and the Islamic days are in the calendar: Islamic New Year, Ashura, the Prophet's birthday, Isra and Mi'raj, the first day of Ramadan, both Eids and the Day of Arafah. A day that's already there as a public holiday isn't shown twice. **Show Hijri months** lays the month out from the 1st to the 29th or 30th of the Hijri month.
  - **Dates as in** picks the country, as the same month can begin on different days. The UAE's come from the Awqaf authority's own page and the state news agency, Morocco's from its Ministry of Habous, Malaysia's from JAKIM and Türkiye's from Diyanet. Saudi Arabia's is the Umm al-Qura calendar.
  - **Hijri months…** lists when each month begins and how sure that is: **Announced**, **In the calendar** (published beforehand), **Expected** or **Not confirmed** (worked out, no announcement read). Expected ones can move by a day or two. If you hear an announcement before the hub does, set the day with **Change**.
  - A Hijri day begins at sunset the evening before. The dates shown are for the daytime.
  - Hijri dates and the Islamic days are only on the page. Your phone's calendar app has its own Hijri setting.
- **Deleted ones.** A calendar or address book deleted here or on a device is kept for 30 days under **Deleted**. Single events and contacts aren't.
- **Where they are.** Plain `.ics` and `.vcf` files under `/config/calendars/data`, in the hub's backups.
- **Address.** `/cal/` on the hub's own address, such as `https://hub.example.com/cal/`. A login page in front of the hub, such as Cloudflare Access, must let `/cal/` through, because calendar apps can't sign in to it.

`ENABLE_CALENDARS=false` keeps it off for good.

## Vaultwarden

A password vault for the Bitwarden apps and browser extensions, on your own server. RaidPilot runs the official [Vaultwarden](https://github.com/dani-garcia/vaultwarden) with its [web vault](https://github.com/vaultwarden/vw_web_builds), as their makers publish them, unchanged. It's off until you switch it on.

**You need** a name of its own with an https certificate, such as `vault.example.com`: the Bitwarden apps don't work without https. RaidPilot's own address can't be used for it.

1. **Switch it on:** Settings → Services → **Vaultwarden**. Then open **Vaultwarden** in the menu. Do you have Vaultwarden in a container already? Go to [Moving in](#moving-in-from-your-own-vaultwarden-container) instead of the next steps.
2. **Give it its address,** such as `https://vault.example.com`.
3. **Send that name to RaidPilot.** With Nginx Proxy Manager connected, **Add the site** fills in the new site for you. In another reverse proxy, send the name to RaidPilot's own address and port, with WebSockets on (they bring changes to your devices at once). The name also has to be in your domain's DNS. **Check it** says whether the name leads to RaidPilot, with https and WebSockets.
4. **Make your account.** Switch **New accounts** on, open the vault, make the account, and switch it off again.
5. **In the Bitwarden apps,** choose **Self-hosted** as the server before you sign in, and enter the address.

- **In RaidPilot.** The menu opens the web vault inside RaidPilot. Only pages you opened RaidPilot at yourself may show it that way. The vault keeps its own sign-in: signing in to RaidPilot doesn't open it, and your master password never reaches RaidPilot.
- **Admin page.** Vaultwarden's own page for accounts, invitations and trying out mail is closed at the vault's address. **Open** on the settings page asks for your RaidPilot password or code, and gives a link that works once. It stays open for an hour, in that browser only.
- **More settings.** Mail, notices to phones and the rest: one line each, as in [Vaultwarden's list](https://github.com/dani-garcia/vaultwarden/blob/main/.env.template). To sign in to the vault with RaidPilot, copy the lines from [Sign-in for apps](#sign-in-for-apps) there; the master password is still needed to open it. RaidPilot sets the address, the port, the folder and the admin key itself, so those are refused.
- **Behind a reverse proxy,** set **Behind a reverse proxy** (`HUB_TRUST_PROXY`) to `true` in RaidPilot's container settings. Otherwise Vaultwarden sees all visitors as one, and somebody who guesses passwords can hold up your own sign-in.
- **The panic button and the country firewall** cover the vault's address too.

### New versions of Vaultwarden

They come with RaidPilot's own updates, so there's nothing to do but update S71-Hub. Every night a job on GitHub looks for a new version. Once it has been out for a day, the job makes a vault with the version before, fills it, updates it, and checks that the web vault, Bitwarden's command line app and a phone's sign-in carry on. It also checks that Vaultwarden's makers really built the image. Only then is a new RaidPilot published with it. If something fails, nothing is published, and GitHub sends a mail.

Before a new version starts on your vault for the first time, RaidPilot makes a backup of the vault as it was. That one stays until the next update, whatever **Backups to keep** says.

### Backups of the vault

It's in every full backup, and has its own, much smaller ones: every hour, whenever something has changed. RaidPilot keeps the newest 48, and one a day for 30 days. Change that under **Backups** on its page. Vaultwarden keeps running meanwhile: its own backup command makes a clean copy of the database, and the keys, attachments and settings go with it.

**Bringing it back, also on a new server:** put the zip in the backup folder (or upload it) and press **Restore** under [Backup & restore](#backup-and-restore). It has the address and the settings, so nothing has to be set up first. Then send the same name to the new server. **At the same address, your apps and browser extensions stay signed in.** Entries changed after the backup was made are gone from the server; a device that still has them takes the server's version when it syncs, so export the vault there first.

This is tested with the real programs whenever something about it changes, and once a month (`vaultwarden/test`): the web vault, Bitwarden's command line app, and a device that signs in the way the phone apps do. A clean RaidPilot gets one backup, and all three carry on, without a new sign-in.

**Keep the backups safe.** Entries are always encrypted with your master password. But a backup also has the account names and the keys that keep apps signed in, so set `BACKUP_PASSWORD` before you copy backups elsewhere. If you forget the master password, no backup helps: keep it, and your two-step recovery code, on paper.

### Moving in from your own Vaultwarden container

1. In RaidPilot's container settings, map **Old app data** (`/import`, read only) to `/mnt/user/appdata`, and **Unraid templates** to `/boot/config/plugins/dockerMan/templates-user`.
2. Open **Vaultwarden** in the menu. The old container is listed under **Move in from its own container**. Press **Move in…**: RaidPilot stops it, switches its autostart off, copies its data and takes over its settings. The old copy stays as it is, so you can go back by starting it again.
3. In your reverse proxy, send the same address to RaidPilot instead of the old container. Everybody stays signed in.

A vault in MySQL, MariaDB or PostgreSQL can't move in: RaidPilot keeps it in SQLite, as Vaultwarden does by itself.

`ENABLE_VAULTWARDEN=false` keeps it off for good.

## Notes

**Notes** in the menu is a full Markdown editor. Every note is a plain text file (`.md`) in a folder of Shelf, so Shelf, phone sync and other editors open the same notes. Flowchat keeps them, so it has to be on, and its own Notes tab shows the same ones.

**The files are not encrypted on the server's disk.** Whoever can read that folder can read the notes.

**Start.** Open **Notes**, type a folder and press **Start**. With Shelf showing all of Unraid's shares, start with a share you have, such as `documents/Notes`. Notes that are in it already show up.

### Moving over from Nextcloud

1. In Nextcloud, open **Settings** → **Security** and make an **app password**.
2. In RaidPilot, open **Notes** → **Bring in, take out** → **From Nextcloud**. Type Nextcloud's address, your user name and the app password.
3. RaidPilot fetches every note with its folder, date, favourite mark and pictures. The password is used once and isn't kept. Nothing changes in Nextcloud, and doing it again brings only what is new.

Without Nextcloud running, copy the *contents* of its `Notes` folder: `cp -a "<nextcloud data>/<user>/files/Notes/." /mnt/user/documents/Notes/`, then `chown -R 99:100 /mnt/user/documents/Notes`. Favourites don't come along that way.

**Other apps:** **From a ZIP file** takes Markdown and text files, such as an export from Joplin, Obsidian or Notion, and Google Keep's from Google Takeout.

### What it can do

- **Write** with the marks shown as what they mean: headings, lists, boxes to tick, tables you edit in place, code in colours, formulas, diagrams (Mermaid), callouts, folded parts, footnotes. **Edit**, **Source**, **Both** and **Read** switch the view. Type `/` for everything there is, `[[` to link another note, `#` for a tag and `:` for an emoji.
- **Files.** Drop or paste pictures, PDFs, sound and video into a note. They go into a hidden folder beside it, as Nextcloud does it. Text copied from a web page keeps its headings, lists, links and tables.
- **Order.** Folders, tags, favourites and sorting. Select several notes to move or delete them together.
- **Find** words in all notes, or a note by its name with **Ctrl P**. Links to a note follow when it's renamed, and a note lists the ones that link to it.
- **To-dos** of all notes on one page, to tick there.
- **Earlier versions** of a note, with what changed, to look at or to put back. Deleted notes are under **Recently deleted**.
- **Templates**: a few come with it, and the notes in a folder named `Templates` are yours. **Today's note** goes into `Journal`.
- **Take them out** as a ZIP with folders and pictures, or one note as Markdown, a web page or a PDF (print).

Writing goes on while the connection is gone, and the text is sent when it's back.

### Good to know

- **Changes from outside** show up within about 20 seconds for new, renamed and deleted notes, 5 seconds for the note you have open, and 3 minutes for the text of the others. Nothing is read while no page shows Notes, so the disks can sleep. File-change events aren't used, because they don't always arrive on Unraid's user shares.
- **Changed in two places.** If the two changes are clearly apart, they are put together. If not, both versions are kept, the other one beside yours as `<name> (other version, <time>).md`, and the page says so.
- **Deleting** moves the note to Shelf's [trash](#trash). Its pictures stay.
- **Limits:** 10,000 notes, 2 MB for a note, 100 MB for a file in it. Pictures on other websites are shown as a link and not loaded, because loading them tells that website that you read the note.
- **Backup.** A full backup holds the files and their pictures under **Flowchat: notes as files**. The off-site copy covers them only if their share is one it copies.
- **People.** Somebody you give both Flowchat and Shelf gets Notes too, as files in their own folder. They bring notes in from a ZIP; only you can have the server fetch from a Nextcloud.
- **The notes Flowchat had before** are encrypted and stay as they are. **Flowchat** → **Settings** → **Notes as files…** → **Copy to files** brings them along, and **Stop using files** goes back to them. The files stay.
- **On Flowchat's own port** you can read and edit these notes, but not switch this on or off, change the folder or bring notes in.

**On the phone** Notes opens in the RaidPilot app. To have the notes without a connection, add their folder there as a **two-way** sync folder, and open the phone's copy in [Markor](https://github.com/gsantner/markor).

- **Deletions** stay on their side, unless you tick **Also pass on deletions** for the folder (app 2.6 or newer). A note deleted on the phone then goes to Shelf's [trash](#trash), and one deleted on the server goes from the phone for good. When many are gone at once, it asks first. In an older app, delete or rename a note in both places.
- **Pictures of notes** come along from app 2.6 on.

**Settings** → **Services** → **Notes** takes the page out of the menu. `ENABLE_NOTES=false` takes the notes as files away altogether. The files stay either way.

## Drop (links for guests)

A link opens one folder of Shelf's files to people without an account: to look, to add their own files, or both. They need only a browser, on a phone or a computer. It's off until you switch it on.

1. **Check the port.** In Unraid, **Docker → S71-Hub → Edit**, there must be a **Drop port** (8186). Installed before Drop existed? Use **Add another Path, Port, Variable**, choose *Port*, and set **Container Port** to `8186` and **Host Port** to a free one.
2. **Give it an address of its own**, such as `share.example.com`:
   - *Cloudflare Tunnel:* add a public hostname `share.example.com` with the service `http://192.168.1.10:8186`. Don't put Cloudflare Access in front of it, because guests have no account.
   - *Reverse proxy (NPM, SWAG):* add a proxy host `share.example.com` to `http://192.168.1.10:8186`, with a certificate and **Force SSL**. RaidPilot's own **Nginx** page can do it too. NPM needs nothing else: *Block Common Exploits*, *HTTP/2* and *Cache Assets* may be on. Another proxy has to pass at least 8 MB in one request (`client_max_body_size 10m;` in nginx).
   - With either one, set `HUB_TRUST_PROXY=true` in the container settings. Otherwise the hub sees all guests at the proxy's address, and wrong passwords from one slow down the others.
3. **Switch it on:** Settings → Services → **Drop**.
4. **Enter the address:** **Drop** in the menu, **Set up**. Then press **Try it**: the page that opens should say *Open your link*. If it doesn't, the address doesn't reach the Drop port yet.
5. **Make a link:** **New link**. Pick a folder or make a new one, and choose the last day. Then send the link, or let guests scan its QR code.

A new link lets guests look and add, and ends after 30 days, unless you change that. A password is optional; send it another way than the link. 20 GB in all and 4 GB for one file is the starting limit.

**What guests can do.** They give a name, see pictures and videos, and download single files or everything as one zip (10,000 files at most, 5,000 in one folder). They can't delete, rename or replace anything: a file whose name is taken becomes `beach (2).jpg`. They never see hidden files, Shelf's trash or anything outside the folder. Folders inside it do show. Uploads go in pieces of 8 MB, so they pass Cloudflare's free plan, and go on by themselves after a break. If the page was closed, picking the same file again within a day goes on where it stopped.

**What you see.** For each link: who added what and when, how much of the limit is used, and buttons to copy, change, end and delete it. The names are what guests typed themselves. Deleting a link leaves its folder and files alone.

- **Why its own address?** Strangers can reach it, and their files are shown there. On that port only the guests' page answers: no sign-in, no app, nothing of the hub. The hub's own address never opens a guest link. If a file from a guest ever did something it shouldn't, it would be on an address where you aren't signed in.
- **The link is a secret.** Its key stands after the `#`, which browsers don't send along when they open a page, so it isn't in the logs of your proxy, Cloudflare or the hub. The hub keeps the key in `/config/drop/links.json`, so that the page can show the link again. Only the hub's own user can read that file.
- **Folders you can't share.** All of Shelf at once, hidden folders, symbolic links, `appdata`, and folders with the hub's own settings or backups.
- **Rights.** The hub works in the folder as the user in `PUID` and `PGID`, so guests see only what that user may read, and their files belong to it.
- **When the disk is nearly full**, uploads stop: 5% of it stays free, but at least 1 GB and at most 10 GB.
- **Country firewall.** It counts here too. If you allow only some countries, add your guests' ones under **Firewall**.
- **Backups** have the links and the lists of who added what, not the shared files. After restoring an old backup, look at the list: a link you ended or deleted since is open again until its last day.
- **Panic button.** Guest links stop while the server is locked.

`ENABLE_DROP=false` keeps it off for good. `DROP_LISTEN` changes the port inside the container.

## Timeline

A location history of your own, instead of Google's. The phone app records where you go and sends it here; each day shows on a map with its stays and trips. Nothing goes anywhere else.

- **Every point, in a list.** The number of points at the top of a day opens them all: when, where in GPS numbers, how exact, and how fast. They're grouped by stop and by trip, and a tap on a stop or a trip opens only its own. On the way, each recorded point is a dot on the map; tap one for its numbers, to copy them or to open them in a map app.
- **Where are you?** A stop shows as soon as there's a point there, also before it's long enough to be a stay (10 minutes unless you change it), with that question next to it. What you answer stays with it when the stop gets longer.
- **Visits.** Every place says how often you were there, for how long in all, and lists the times. A spot you went to more than once shows up under **Places** even before it has a name.
- **Real names.** Under **Settings** on the Timeline page, pick the countries you go to. RaidPilot fetches the whole list of shops, offices and other places of each from [Overture Maps](https://overturemaps.org) (made ready once a month by `placenames/build.py`) and looks your stays up in it here, so nobody is asked about where you've been.
- **Were you there?** Each stay gets the likeliest name by itself: how close the place is, how exact the phone was, what kind of place it is (a restaurant for 45 minutes at noon, a hotel for a night, a mall from further away), how long and when you stayed, and what you said before. It says *automatic*, and *Maybe* when several places are about as likely: with many shops in one building, a phone can't tell which one you were in. **Yes** confirms it; **No…** lists the other places there, takes a name of your own, or says it's not a place. A spot where you're often at night is called Home. Names by themselves can be switched off under **Settings**; then they're only offered.
- **From your map app.** With the phone app's version 2.3 or newer, share a place from Vela Maps, Waze, Google Maps, Organic Maps or another map app to RaidPilot and choose **Timeline**. A file of saved places (Vela's own, GPX, KML or GeoJSON) works too. Those names come first. With [Shizuku](https://github.com/RikkaApps/Shizuku), the app also fetches where each drive in Vela Maps went, by itself, and the way there if you want.
- **To your map app.** Places download as GPX, KML and GeoJSON, and as a list for Vela Maps that has your visits in each place's note. **Waze** next to a place drives there.
- **Past drives from Waze.** Waze shows no other app where you've driven. Where privacy law makes it (the EU, the US and Brazil, says [its help page](https://support.google.com/waze/answer/9002354)), it gives you your data as a ZIP with the drives of about the last 3 months: unpack it, then bring the `account_activity` files in under **Settings** on the Timeline page. It shows them on a map first. Times the Timeline already knows are left out. New drives need none of this, as the phone app records them itself.
- **Past years from Google.** Under **Settings** on the Timeline page, bring in what Google recorded: an old export from [Google Takeout](https://takeout.google.com) (the ZIP as it is, `Records.json`, or the months in `Semantic Location History`) or a new one that the phone made (`Timeline.json`, `location-history.json`). It shows them on a map first and keeps nothing until you say yes. A point a minute on the way and one in ten minutes while you stay somewhere are kept: a year takes about 5 MB. Google's names of places are offered for stays nearby. What your phone recorded for RaidPilot itself stays as it is. If the Timeline is set to delete old days, set that to **Forever** first.
- **What a lost phone gives away.** The app's sign-in can add points, names and your answers but never read them. To ask you about a place, the phone gets public names near a point it sends, the same for everybody, and nothing about what you've saved or said.

### Vacation mode

Under **Timeline → Settings → I'm on vacation**, or in the phone's app under Timeline. It asks one thing, "Where are you?": a country, and a town if you like. After that:

- the phone doesn't ask "Are you at…?" any more, and every stay gets the likeliest name by itself, also if **Name stays by itself** is off;
- the country's place names are fetched, if they aren't here yet;
- each day shows where you were, and the place you sleep at without a name there is called "Where you stayed";
- in another country the days change to it by themselves, once the phone has been on a mobile network there for half an hour. Back in your own country, the app switches vacation mode off and says so, with a button to keep it on. On a vacation at home, switch it off yourself.

What you answer on the page still goes before any name worked out by RaidPilot. Switching it on the phone needs app 2.4 or newer; older versions don't ask anything.

## Places

One list of the places you drive to, for all your phones: home, work, the school, a clinic. Each can have an address, a description (the gate's code, "ring twice"), a group, an emoji, files such as a picture of the entrance, and the way you go there: by car, on foot or by bicycle. Nothing needs setting up; `ENABLE_PLACES=false` takes it out of the menu.

**Starting the way there**

- **In the RaidPilot app** (2.7 or newer), **Places** shows the list with the icons of the map apps on that phone. A tap on an icon starts the way there. It finds Vela Maps, Ungoogled Maps, Waze, Google Maps, Organic Maps, CoMaps, OsmAnd, HERE, Magic Earth and any other app that opens places. **Start with** sets one for that phone, and a place can always open in one of its own.
- **Put it on the home screen** makes a button for a place: one tap, and the map app starts.
- The list, the descriptions and files up to 10 MB are kept on the phone, so they're there without a connection too.
- **In a browser**, **Navigate** opens a map app or its website. A browser can't see which map apps a phone has, so it asks which one to use.
- **Vela Maps** shows the route first. To make it start at once: in Vela, **Settings → Navigation → Links from other apps → Start navigation**.
- Organic Maps, CoMaps, HERE and Magic Earth take only "show this place" from other apps, so there it's one more tap.

**Adding places**

- Paste a link from a map app, or the numbers. RaidPilot reads links from Google Maps, Waze, OpenStreetMap, Apple Maps, Organic Maps, CoMaps and HERE, plus codes, and positions written in any of the usual ways. Links that carry the position are read on your server. Google's short ones (`maps.app.goo.gl`) say nothing by themselves, so your server asks Google where they lead.
- On the phone, share a place from a map app to RaidPilot and choose **Places: add it to the list**.
- Search by name: first in the lists of place names on your server (the ones the [Timeline](#timeline) uses). OpenStreetMap is asked only when you press its button.
- Bring in a file: GPX, KML, KMZ, GeoJSON or CSV, which is what Organic Maps, OsmAnd, Google My Maps and Google Takeout (**Saved**) give you. Places that are there already are left out.
- The list can leave again as GPX, KML or GeoJSON.

**One list with the [Timeline](#timeline).** A place you name there is here too, and one you add here names your stays there. Changes and deletions count for both. The Timeline keeps each place's size, and this page the description, files and icon. A place that has only an address isn't in the Timeline until you give it a position. Deleting the whole Timeline leaves the places.

It is in `/config/places` and in your backups (part **Places**), files included. A phone's own sign-in can read the list and add to it. It can't change or delete anything. [People](#people) you add can have a list of their own.

## Search

One box for everything. Press **Ctrl+K** (⌘K on a Mac) on any page, or click **Search everything** at the top of the menu; on a phone it's the magnifying glass at the top.

It looks in:

- **Files** in Shelf, by name, and **Documents** by any word on the paper
- **Notes** and **Flowchat**, the whole text. One-time codes aren't searched.
- **Calendar and contacts**, **Places**, the **Clipboard**, **Links**, the **Reader** and **Podcasts**
- your movies and shows in ArrDeck, and Unraid's containers
- RaidPilot's own pages and settings: type "passkey" or "blocklist" and go straight there

Good to know:

- English and Arabic, with or without accents and vowel marks. Several words may be in any order. If nothing has exactly your words, it shows what comes close, so a typing mistake isn't the end.
- Results come as they're found, so a slow part doesn't hold up the rest. **Show all** lists up to 100 of one kind.
- A result opens in its place: the file marked in its folder, the message in its chat, the day in the calendar.
- The first search for a while goes through your folders, as browsing them in Shelf would, so sleeping disks wake up. Everything else shows at once meanwhile.
- Nothing is stored and nothing leaves your server. File names are kept in memory for up to 15 minutes after a search, so the next one is quick.
- Other people in RaidPilot find only what is theirs or shared with them.
- **DialDeck** and **Vaultwarden** aren't searched. They are encrypted, and the server can't read them.
- The assistant can use it too: "find the water bill" shows the same results in the chat.

## Documents

Bills, contracts, the passport, a warranty: papers you can find again by any word on them, in English and Arabic, with a reminder before one runs out. Open **Documents** in the menu and choose a folder of Shelf. That's all the setting up there is. `ENABLE_DOCUMENTS=false` takes it out of the menu.

**Adding papers**

- **Scan** makes one PDF of the papers in front of your camera, or of photos you have. This happens in the browser or the phone app; only the finished PDF is sent.
  - With **Use the camera**, a line follows the edges of the page. Hold still and the photo is taken by itself (**By hand** turns that off). Then lay down the next page, and press **Done** after the last.
  - Bent and creased pages are made flat, turned upright, and freed of shadows. Each page can be in colour, grey, black and white, or as in the photo.
  - If something is missing, press **Corners** and drag them onto the paper, or **Retake**. **Flatten** off leaves the page as it is, only pulled straight.
  - The first scan on a phone or computer fetches the scanner's engine from your server, 47 MB, and keeps it. A page then takes a few seconds, on the device itself: your server has no work with it. The engine is [Flattener](https://github.com/deveworld/flattener), which is open and free. In a browser that can't run it, the scanner finds the edges by simpler rules and asks you to check them.
  - A browser only gives the camera to an `https://` address. Without one, **Take a photo** opens the phone's own camera.
- **Upload**, or drop files onto the page.
- **Put files into the folder** yourself, with Shelf, over SMB or by syncing. The page looks when you open it, and by itself twice a day. Folders inside are read too.
- It reads PDF, photos and scans (JPG, PNG, HEIC, WebP, TIFF), Word, Excel, PowerPoint, OpenDocument and text files. A paper you have already isn't taken twice.

**Finding them**

- Type any words, a name or a number. Every word has to be on the paper; words between quotes have to follow each other. Capitals, Arabic vowel signs and the different forms of alef make no difference, and `2045118776` also finds `2045 118 776`.
- If nothing has exactly that, papers with words that are a letter or two off are shown, since scans are sometimes misread.
- Filter by what it is, from whom, your own tags, or **Runs out soon**.

**What it fills in by itself**

RaidPilot proposes a title, what the paper is, whom it's from, its number, its amount, its date, and the date it runs out or has to be paid. These are guesses made with rules, on your server, without the assistant's AI model. **Check the dates**, then press **Save**: what you saved isn't guessed again. Handwriting isn't read, and the digits ٠١٢٣ are often misread on a scan.

**Reminders**

- At 9 in the morning, through Unraid's own notifications. Each kind has its own days: a bill 3 days before, a passport 7 months, 2 months and 2 weeks before. A paper can have other days, or none. **Paid** or **Renewed** ends them.
- **More… → Dates in my calendar** also puts the dates into a calendar called Documents, with alarms, for phones that have [your calendars](#calendars-and-contacts). [People](#people) you add get their reminders this way.

**Your files stay as they are.** They are ordinary files in your folder. RaidPilot renames one only if you tick that when saving, and **Delete** moves it to [the trash](#trash). If you move or rename a file yourself, RaidPilot recognises it by what's in it. If the folder can't be reached, nothing is taken off the list.

One paper is read at a time, with low priority: about 3 seconds for a scanned page on an older 4-core processor, and next to nothing for a PDF that has its text in it. What RaidPilot knows about the papers is in `/config/documents` and in your backups (part **Documents**). The files themselves are in Shelf, which backups leave out unless you add it. The phone app's own sign-in can add papers. It can't see, change or delete any.

## Home network

Your line to the internet, what is on your network, and the UPS, on one page. `ENABLE_HOMENET=false` takes it out of the menu.

**The internet**

- Every 30 seconds RaidPilot knocks at 1.1.1.1, 8.8.8.8 and 9.9.9.9 (Cloudflare, Google, Quad9), one after the other, and sends nothing. When none answers, it writes down from when until when. It asks your router as well, if that answers, and so tells the provider's line from trouble at home. With [Pi-hole](#pi-hole-and-your-phones) connected, it also notices when only names aren't found. After 2 minutes or more, a notice follows once it's back.
- **Measure now** finds the download and upload speed with Cloudflare's speed test, and how long answers take while the line is busy. It can also measure by itself, from once a day to every hour; that is off at first, because each time uses up to 300 MB (you choose). Say what you pay for, and it tells you when three measurements in a row are far below.

**Devices**

- Who is on the network comes from Pi-hole, and from the [RaidPilot helper](#server-controls) on Unraid (version 4), which knows the hardware addresses of what your server speaks with. A container can't look around at home by itself.
- What is there the first time counts as known. After that, a new device gives a notice. Give devices names of your own. Phones make up a new address now and then: the notice says so when the name is one you know.
- **Wake** sends a sleeping computer the Wake-on-LAN signal and tells you when it answers. It takes the helper, version 4: paste its script again if yours is older. The computer needs a network cable, and Wake on LAN switched on in its BIOS and in Windows.

**The UPS**

The UPS is plugged into one machine, and that one tells the others over the network with [NUT](https://networkupstools.org). On a Synology: Control Panel → Hardware & Power → UPS, tick **Enable network UPS server** and add Unraid's address to the permitted devices. Then give RaidPilot the Synology's address.

- It shows the charge, how long it lasts and the load, keeps a list of the power cuts, and gives a notice when the power goes, when the battery is nearly empty, when the power is back, and when the UPS asks for a new battery.
- **Does Unraid shut down in time?** looks whether Unraid is signed in at the UPS server, and gives the steps if it isn't: Unraid's NUT plugin as a slave, UPS name `ups`, user `monuser`, password `secret` (a Synology has these built in).
- Without the plugin, RaidPilot can shut Unraid down itself, through the helper: after so many minutes on battery, below a charge you choose, and at once when the battery is nearly empty, when the machine with the UPS tells everyone to shut down, or when it goes away during a power cut. This is off until you switch it on. The plugin is the better way, since it also works while Docker is stopped.
- Put the switch and the router between the two on the UPS as well, and try it once: pull the UPS's plug out of the wall for a minute.

The assistant knows it too: "how is the internet?", "wake the office PC". Everything is in `/config/homenet` and in your backups. Only you see this page, not other [people](#people). The phone app's own sign-in learns only the names of the computers with a **Wake** button, and can wake those.

## Phone privacy

What Google can get from your Android phone, next to the same phone with Google's own Android and with GrapheneOS. The RaidPilot app (2.5 or newer) looks, and **Phone privacy** in the menu shows it:

1. On the phone: menu → **Privacy check** → **Check this phone**. It needs [Shizuku](https://shizuku.rikka.app), because Android doesn't tell an app what other apps may do.
2. The report opens here. Check again after a change, and it says what's different. The last 12 reports of each phone are kept.

For 16 kinds of data (where you are, messages, contacts, microphone, the phone's own numbers, …) it says which of Google's apps may get them, when Android last saw them do so, and how to take it back. The levels:

| | |
| --- | --- |
| **No switch for it** | A right that came with the phone, or one that Android doesn't let you take away |
| **Allowed from the start** | You didn't choose it, and you can take it back |
| **You allowed it** | Also "only this time" |
| **Asked, not allowed** | An app would like to, and may not |
| **Nobody** | No app of Google's has it or asks for it |

Below that: what you can change now, who does the phone's jobs (keyboard, assistant, passwords, backup, clock, …), and how much Google's apps sent in 7 days, with how much of it while they weren't on the screen.

- **What leaves the phone:** facts about Google's apps, and only to RaidPilot. Of your other apps only how many there are, how many get notifications through Google and how many may read the advertising ID. Names of accounts, Wi-Fi networks, profiles and other apps stay on the phone. The check only reads.
- **What it can't see:** what Google does with a right, what's in your Google account, and what other apps pass on to Google. On GrapheneOS, files and contacts picked with Storage Scopes and Contact Scopes count as not allowed.
- **Where the comparison comes from:** "Google's own Android" was measured on Google's developer image, before signing in. A Pixel has a few more of Google's apps. The GrapheneOS column comes from its [features](https://grapheneos.org/features), [usage guide](https://grapheneos.org/usage#sandboxed-google-play) and [FAQ](https://grapheneos.org/faq#default-connections), not from a phone.
- Only the owner sees it. Switch it off under **Settings → Services** (`ENABLE_PHONEPRIVACY`).

## Immich: a photo folder that sorts itself

**Immich** in the menu gives you one folder for photos and videos. What you put in is sorted by day and place, and the official [Immich](https://immich.app) shows it as an external library:

```
Photos/Drop here/                                 put them in here
Photos/Library/2026/2026-12-25 Dubai/IMG_1234.jpg they end up here
Photos/Needs a look/                              no date, or not a photo
Photos/Immich backup/                             copies of Immich's database
```

**Set it up.** Open **Immich** in the menu and press **Make the folder**; it goes into Shelf's files. Then connect Immich: its address at home, and an API key that its administrator makes with the rights the page lists. The page shows the path to add to Immich's container on Unraid, checks it, and adds the library.

**How it sorts**
- A file is taken once it has been still for a minute, so half-copied ones stay where they are.
- The day comes from the photo itself, or from its name (`IMG-20261225-WA0001.jpg`), or from the small file that Google Photos puts beside an exported photo. Videos only know universal time; they get the day it was where they were made.
- The place comes from the photo. For photos without one, it's where the Timeline says you were then, or the place you gave in vacation mode. The names of towns are on your server ([GeoNames](https://www.geonames.org), CC BY 4.0), so nobody is asked.
- Photos and videos that belong together stay together: Live Photos, raw files with their JPEG, and `.xmp` or `.aae` files beside them.
- Two different photos with the same name on the same day become `IMG_1.jpg` and `IMG_1 (2).jpg`.
- An exact copy of a photo that's in the library already is deleted from **Drop here**. Every byte is compared right before.
- What can't be sorted goes to **Needs a look**. Give those a day on the page, and they go into the library.

**What it never does:** change a photo, put a file over another one, or move a photo that's in the library. Immich would take a moved photo for a new one and forget its albums and faces. So a changed switch counts for new photos only.

**The switches,** and how they start: a folder for each year (on), the place in the folder's name (on), the files' own names (on), finding the place with the Timeline (on), telling Immich the day and place that a photo itself doesn't have, in a small `.xmp` file beside it (on), the date in a file's name (on), deleting exact copies (on), copies of Immich's database (on), and letting Immich delete files (**off**).

**When Immich may not delete,** its container gets the folder read-only. Then Immich can't write what you change there either: a new date, place, rating or description of such a photo can be lost when Immich reads the file again. Albums, favourites and faces are kept in its database and aren't affected.

**From your phone.** In the RaidPilot app, add a sync folder from `DCIM/Camera` to `Photos/Drop here/Phone`. **Two-way sync** leaves the photos on the phone, also after they're sorted; **Move to server** takes them off it. Don't back up the same photos with Immich's own app as well, or they show twice.

**Moving to another PC.** The newest 7 copies of Immich's database are kept in **Immich backup**, with a guide beside them, so there's one folder to copy. Photos that were uploaded to Immich itself aren't in it: they're in Immich's own upload folder.

**Switch it off** under Settings → Services, or for good with `ENABLE_IMMICH=false`. The folder stays.

## SMS Sync

Open **Settings → Services → SMS Sync** to control the owner’s archive. `ENABLE_SMS=false` disables access without erasing data. Only sign in on devices you trust. The archive includes sensitive messages and one-time codes.

1. On each phone with the [SMS Sync build](android/README.md), sign in under **Clipboard** with the owner’s HTTPS hub address. Choose **SMS Sync settings → Enable SMS Sync** and grant the SMS permissions. Each phone opts in independently. A new app sign-in requires enabling sync again.
2. Open **SMS Sync** in the hub on any signed-in phone or browser. Pick a phone or search across phones. Conversations are separated by phone and exact sender address. This page always reads the server archive. Copy messages or individual web links without opening the links.
3. Incoming SMS requests an expedited sync. Android may delay the job. Periodic checks pick up sent messages and missed arrivals. **Sync now** requests another check. Turn sync off and back on to rescan history. Deleting a text on the phone leaves the archive intact.

### SMS backup and restore

- **Back up Docker** downloads all synced phones. **Restore Docker** merges a RaidPilot SMS JSON backup into the archive. Identical address, timestamp, direction and body on the same source phone count once.
- **SMS Sync settings → Back up this phone** saves local sent and received SMS independently of sync. **Restore to this phone** merges a phone or Docker file into Android. A Docker file combines every source phone. Existing messages stay and exact duplicates are skipped across phones. Restored messages are marked read. No automatic writes to your phone inbox.
- Use a local file and stop syncing before restoring to a phone. Turn on airplane mode and disable Wi-Fi calling, then approve the temporary default SMS role. **Switch back to your messaging app before reconnecting**, even after cancellation or errors. RaidPilot cannot send replies or receive MMS. Retry an interrupted restore with the same file.
- These are plaintext SMS backups. Protect downloaded files and Docker storage under `/config/sms/messages`. Keep a separate backup before changing phones. The archive accepts up to 200,000 messages and 64 MiB including record overhead. MMS, RCS, drafts, calls and attachments are outside this format.

## RaidPilot app for Android

One app for the whole hub: its menu, pages and apps, plus what the phone does for it (sync folders, clipboard and one-time codes, prompts, unlocking, Timeline, the list of [places](#places), keeping apps awake, backing up its apps, the privacy check and playing on a TV). It is the Shelf app under a new name since version 2.0, so it installs as an update over Shelf 1.x and keeps its settings.

1. Install it from **Settings → Apps → Shelf → Android app**, or update Shelf the way you did before.
2. On a computer, open your hub over HTTPS. In the Android setup guide or signed-in devices section, choose **Pair phone**, select background services and display the QR. Keep the code private. It expires after two minutes.
3. On the new phone tap **Scan pairing QR**, check the hub address and services, then **Request pairing**. Compare the text on both screens. Approve on the computer only if it matches and you have the phone in hand. Finish permissions and folder selection on Android.
4. If already signed in to the web pages on the phone, choose **Pair phone → Use my RaidPilot sign-in** in the menu. An older or unverified session can require the password or authenticator again. You can still enter an address manually. Each alternate address has its own web sign-in.

- **One setup, separate access.** The QR pairs a normal web session with selected background services. Your account permissions apply to the web pages. The Android background token has only the selected access. Folder sync has its own read/write token. Revoke each unwanted sign-in under **Settings → Signed-in devices**. Signing out of Clipboard alone leaves the web and folder sessions intact.
- **Trusted devices.** A passkey sign-in or a browser you explicitly trust after verification can approve a pending login without typing the two-digit number. A previously enrolled phone uses its device key. Check the requesting device and site before approving. Remove trust or sign out when you stop using a browser.
- **Several phones.** See [setup and conflict handling](android/README.md#pairing-and-multiple-phones) for what syncs, backup retention and when RaidPilot asks before deleting data.
- **What opens inside.** Only the hub's own address, over a valid certificate. Every other link opens in the browser. The camera, microphone and location are asked for when a hub page wants them.
- **Alerts from RaidPilot** (app 3.0). What RaidPilot tells Unraid also shows on the phone at once: a power cut, a computer or phone nobody knows, a backup that failed, what the nightly check found, a paper that runs out. It doesn't need Unraid's API keys. The app keeps no other server for it: while clipboard sync is on it comes over that connection, else the app asks every quarter of an hour. Menu → **Alerts** shows the last 30 days and has the switches. Only the owner gets them.
- **Wake a PC** (app 3.0). A Quick Settings tile and a shortcut wake the computers that have a **Wake** button under [Home network](#home-network).
- **Share** (any app → Share → RaidPilot): to the clipboard, a Shelf folder, Flowchat, Places or the Timeline, and since app 3.0 one or more files to [Documents](#documents), and a text or link to Notes: a new note, or a line added to the note named **Shared**. The app's own sign-in can add these, not read them.
- **Scan a paper** (app 3.0): the shortcut opens the scanner of Documents.
- **Passkeys** don't work inside the app; approve with your fingerprint instead.
- **Widgets and shortcuts.** Menu → **Widgets and shortcuts** puts widgets on the home screen (the hub's apps, Server, Pi-hole with a pause button, Clipboard, Sync folders), and a shortcut with its own icon for any app or page of the hub. The Server and Pi-hole widgets read a few figures from `/api/glance`; that doesn't count as using the hub, so it keeps no sign-in alive. By themselves they ask only over https.

### Shelf in the app, sync folders and casting

Choose **Folder sync** during pairing to connect the hub’s file service, then select the folders on the phone. Existing manual connections remain separate. For manual setup through the hub, use these settings.

- **Server address:** `http://<server>:8080/app/shelf` (or your HTTPS address followed by `/app/shelf`).
- **Username:** your hub username.
- **Password:**
  - the **Shelf: phone app password** (`SHELF_APP_PASSWORD`) if you set one; or
  - your hub password, but only while two-step sign-in is off. With `HUB_TOTP_SECRET` set, you must set an app password.

  Wrong passwords count toward the same lockout as the hub's sign-in page.
- **How it stays private:** the app gets Shelf's usual token. A TV gets a link that works for one file for 24 hours. Every other request without a hub sign-in is refused.
- **What the TV needs:** it fetches media straight from the address the app uses, so the TV must be able to reach that address. A LAN address is safest.

## Syncking on bridge networking

Docker's default bridge network keeps LAN broadcasts from reaching the container, so Syncking can't find your devices, or be found, by itself. There are two ways to fix it:

1. **Set `SYNCKING_ADDRESS`** to the server's LAN address, for example `192.168.1.10`. Syncking then puts that address in its invite links, QR codes and connection details, so your devices connect directly over the LAN. Automatic discovery stays off.
2. **For full automatic discovery,** set the container's **Network Type** to `br0` with its own IP, or to `host`. With `host`, make sure ports 8080, 8443 and 38400 are free on the server.

Or switch on the hub's own Syncking server (below) and add the server's LAN address to it: devices that have its address then find the hub, and each other, by themselves.

## Syncking away from home

Two Syncking devices that can't connect directly, such as a phone on mobile data and the hub, need a server both can reach: it tells each one where the other is and, when there's no direct way, passes their files along. Syncking has no public servers built in, so without one of your own it waits until the devices are on the same network. The hub can be that server. It's off until you switch it on.

1. **Port.** The template maps TCP port **38401**. If you installed the hub before this version, add it yourself: Docker tab → S71Hub → Edit → Add another Path, Port, Variable → Port, container and host port 38401, TCP.
2. **Switch it on:** Settings → Services → **Syncking server**, then **Set up**.
3. **Add its address,** as your devices reach it. You can add up to three:
   - **Away from home, without a VPN:** a name that points at your home connection, such as `sync.example.com`. Forward TCP port 38401 on your router to the server, and nothing else for this. In Cloudflare, set the name's DNS record to **DNS only** (grey cloud): this isn't web traffic, so Cloudflare's proxy, a Cloudflare tunnel and Nginx Proxy Manager's proxy hosts don't carry it.
   - **Through a VPN home** (the hub's phone tunnel, Tailscale, WireGuard): the server's address in that VPN or its LAN address, such as `192.168.1.10`. Forward nothing.
   - **At home:** the LAN address.
4. **Your devices.** The hub's Syncking uses it at once. Linked devices get the address the next time they sync with the hub, and new ones get it in the QR code under Syncking → My devices. On any other device, copy the address from the page into Syncking → Preferences → Connection → **Syncking server**.

**Who can use it.** Only devices that have the full address: it ends in a long random key, and without it the server neither answers lookups nor passes anything along. Keep it to your own devices. If one is lost, **Make a new address** stops the old one at once. The server never sees your files, which are encrypted from device to device; it does see your devices' IDs, their IP addresses and how much they send. The hub's country firewall doesn't cover this port.

**Limits:** 50 Mbit/s for everything passed along (change it on the page), 64 connections passed along at once and 500 devices. Connections without the key are closed after 15 seconds at most.

**Syncking 1.0.10 and older** works too, with the address in two places: the page shows what to paste. Those versions send the key unencrypted, so once every device is newer, switch off **Let in Syncking 1.0.10 and older** and make a new address.

**If a device doesn't connect:** the page shows which devices are connected, through which address, and whether strangers were turned away. No sign of your device there means it doesn't reach the port: check the port forward and the DNS record. `ENABLE_SYNCSERVER=false` keeps the server off for good.

## Layout

```
hub/            Go: sign-in, app supervisor, proxy, DialDeck, ArrDeck, backups, web UI
apps/raidpilot  Node      apps/flowchat  Node      apps/dialdeck  Node (screenshot worker)
apps/shelf      Go        apps/fastdav   Go        apps/syncking  Go
calendars       the versions of Radicale (Python) and what it needs
vaultwarden     tests of the official Vaultwarden inside the hub, with real Bitwarden clients
holidays        makes the list of public holidays (Python), published every 3 hours
apkclean        the app cleaner's own tool (Java), and its test on an emulated phone
towns           makes the list of towns that names photo folders (Python)
```

Each app runs as a child process on 127.0.0.1 and is served at `/app/<id>/`. The hub signs requests with a secret it makes at every boot, so the apps trust the hub's sign-in and skip their own login screens.

## Known limitations

- **FastDAV.** WebDAV clients connect to port 8443 directly, with FastDAV's own user and password. They don't go through the hub sign-in.
- **Syncking discovery.** Syncking can't find devices by itself on bridge networking. See "Syncking on bridge networking" above, and "Syncking away from home" for a server that solves it.

## Panic button

The red **Panic** button at the top of Dashboard locks the server down when something looks wrong: ransomware, a break-in, a stolen password. Hold it for a moment (a tap does nothing), then choose:

- **For 10 minutes:** everything comes back by itself afterwards.
- **Until I unlock it at home:** it stays locked until you unlock it from your home network.

What it does, all at once:
- **Locks the hub.** Everyone is signed out, open pages and apps are cut off, and every app stops. From outside your home, every address answers only "Server locked".
- **Tells you.** It sends an Unraid notification, so your email and Discord hear about it.
- **Saves a report** of what was going on: activity, a ransomware alert, sign-ins, visitors and the logs. It's kept in `/config/hub/panic/`.
- **Cuts the internet off** with a block-everything rule at Cloudflare, using the firewall's `CLOUDFLARE_API_TOKEN`. By default it covers the hub's own domain; set **Panic: Cloudflare domains** for more.
- **Locks up file sharing.** SMB and NFS go off at once and stay off, even if the array starts again, until you unlock. This needs the RaidPilot helper (see Server controls).
- **Stops every container and VM**, nginx and tunnels included, and turns their autostart off, so a restart doesn't bring them back. The hub's own container is never stopped.
- **Stops the array**, if you tick it (only with "until I unlock it"). File sharing ends, so no PC can change a file. The hub stops with it. At home, start the array in Unraid's page; the hub comes back still locked.
- **Calls your router**, if you set **Panic: router lock address**.

**To unlock,** open the hub at home by its local address, for example `http://192.168.1.10:8080`. It shows the report and asks for your password and code. Leave **Start again what was running** off to look around first: everything stays stopped, and you start what you trust yourself. Unlocking always removes the Cloudflare rule and puts autostart back as it was.

**If the hub can't unlock it** (Docker or the hub won't start), unlock from Unraid itself. The RaidPilot helper (Server page) installs an `s71-unlock` command, which needs neither Docker nor the hub. In the Unraid terminal, at home or over your VPN:

```bash
s71-unlock
```

It takes the Cloudflare rule down, calls the router's unlock address, lets file sharing back on, puts the containers' autostart back and tells the hub, which then starts unlocked. To also start again the containers and VMs that were running:

```bash
s71-unlock --restore
```

It reads the Cloudflare token and router address from the hub's template on the flash drive, and what the lock changed from the hub's appdata folder. If the array is stopped, it does Cloudflare and the router, and asks you to run it again once the array is started.

The unlock page only opens from a home address: no VPN, and nothing through Cloudflare.

### Unlocking from your phone

Without it, the server unlocks only from your home network. To unlock from anywhere, set up a phone first, while the server is unlocked: in the RaidPilot app, **menu → Unlock the server**. The phone makes a key in Android's key store, which signs only after your fingerprint, face or the phone's PIN, and hands the hub its public half (with your hub code).

During a lock, the app tells you the server is locked; tap **Unlock**, enter the hub code, and confirm with your fingerprint. It takes all three: the phone, you, and the code. Each try uses a one-time challenge that's good for two minutes. The lock's Cloudflare rule lets only these two calls through, so the usual address works if it still reaches the hub (nginx stopped means it won't). For that case, give the phone the hub's local address, which works at home or over a VPN that runs on Unraid itself (Tailscale or WireGuard plugins keep running during a lock; the router cut-off would stop them). The phones that can unlock are listed on the **Server** page, where you can remove one.

### Phone prompts

The phones set up to unlock the server also get prompts with **That was me**, **Block** and **Panic**:

- **New sign-ins** to the hub, on the web page or from an app (all of them, only during away hours, or none).
- **Ransomware alerts**, next to the Unraid notification.

During your **away hours** a new sign-in waits: it gets in only after you approve it on the phone with your fingerprint, face or PIN. The sign-in page says so and goes on by itself once you approve. An app sign-in (Shelf, the Windows app) gets a message instead; approve it, then sign in again within 10 minutes. Away hours are hours you set (for example 23:00 to 07:00), plus, once the hub has about two weeks of your use, the hours you're usually not on it. That's a plain count of the hours you used the web page or copied something, over the last four weeks, kept on the hub. The Server page shows it as a strip of 24 hours.

With no answer in time (10 minutes unless you change it), the hub does what you chose: nothing, sign that device out, or press the panic button (internet, file sharing and containers, until you unlock). A held sign-in never gets in by itself. Change these on the **Server** page; it takes your password or code. With no phone set up, nothing is asked or held.

### Prompts for file shares (SMB)

The phone can also ask about your Unraid shares: **New computer on your file shares**, with the computer's name and address, the user, and the shares. It's off until you turn it on.

1. Set up the RaidPilot helper (see Server controls). Already have it? Paste the script again: this needs version 3.
2. On the **Server** page, under **File share prompts**, choose **Set up**, turn it on and enter your password or code.

You choose what it asks about:
- computers that haven't used the shares before (always, when it's on);
- computers seen before, when they connect during your away hours;
- many wrong passwords from one address within 10 minutes (5, unless you change it).

For the first three days it only remembers who connects. Computers connected at the moment you turn it on are never asked about. Addresses, ranges and network cards on the quiet list aren't either. A computer unseen for 90 days is new again. At most three prompts wait at once, and eight are sent in an hour; the rest are listed on the Server page.

**Block** closes that computer's connection and refuses its address, within about 15 seconds, until you choose **Undo** on the Server page. Everyone else stays connected. **Panic** does what it always does. An app's sign-in (the Windows app, the browser extension) can't answer these prompts, and can't block, undo or change settings. If Shelf says your phone was signed out since you set it up, set up unlocking again in Shelf, or use the Server page.

How it works: Samba reads a file named after the computer that is connecting, and only a blocked computer has one. The helper adds one line for this to Samba's settings in memory. `smb-extra.conf` (SMB Extras) is never changed, and a reboot starts from Unraid's own settings. The blocked addresses are also kept in `/boot/config/plugins/s71-hub/smb-blocked`, so the helper blocks them again on its first run after a reboot, up to a minute after sharing starts.

What to know:
- The helper looks every 10 seconds. A shorter visit is seen only while wrong passwords are watched, because Samba then keeps a log of sign-ins (in memory). Nothing is seen while the helper isn't running.
- A computer can call itself anything, so names decide nothing. It is recognised by address and network card. Phones and laptops with a random network card address can look new again.
- A block goes by address. If the same network card comes back at another address, the phone asks again. Behind a router or VPN several computers can share one address, and a block stops them all.
- Blocking is for SMB only. NFS has no sign-in and no user names, so the hub doesn't watch it. Limit NFS shares to the addresses you trust in Unraid's own share settings.

To undo every block by hand, without the hub, turn off the `s71-hub-helper` schedule, wait a minute, and run this in the Unraid terminal:

```bash
rm -f /boot/config/plugins/s71-hub/smb-blocked /etc/samba/s71-hub/*.conf
```

### The relay

Your phone reaches the hub directly when it can: at home, over a VPN, or through your usual address. The relay is for when it can't, which is also when the panic button has stopped nginx. It's a tiny program, `relay/` in this repository, that runs on any machine **outside your home** with a public address (a small VPS, for example). The hub keeps one outgoing connection to it; phones send to it; the hub answers. It keeps working during a panic lock, unless the router cut-off took the internet away.

The relay can't read or fake anything. Each phone shares its own key with the hub when you set it up, and everything through the relay is sealed with it (AES-256-GCM). Each answer is bound to its question, and old or repeated messages are turned away. Unlocking still takes the phone's fingerprint-locked key and your hub code.

**Free, on Cloudflare (the easiest):** `relay/worker/` is the same relay as a Cloudflare Worker. It runs on Cloudflare's free Workers plan, with no server to look after. The hub stays connected to it over a WebSocket that Cloudflare lets sleep while nothing happens, so it stays well within the free limits. You need Node.js on your PC and a free Cloudflare account. In the `relay/worker` folder of this repository:

```bash
npx wrangler login
```

```bash
npx wrangler secret put RELAY_TOKEN
```

(paste a long random token, for example from `openssl rand -hex 24`)

```bash
npx wrangler deploy
```

It prints the relay's address, something like `https://s71-relay.<your-name>.workers.dev`. Set that as **Relay address** and the same token as **Relay token** in the hub's container settings. A `workers.dev` address is never blocked by the panic button's Cloudflare rule. To update it later, pull this repository and run `npx wrangler deploy` again.

**On your own machine:** the Go relay runs anywhere outside your home with a public address (a small VPS, for example). Pick a long random token, for example from `openssl rand -hex 24`:

```bash
docker run -d --name s71-relay --restart unless-stopped -p 80:80 -p 443:443 -v s71-relay:/data -e RELAY_TOKEN=your-token -e RELAY_DOMAIN=relay.example.com ghcr.io/elremeithi/s71-relay:latest
```

Point `relay.example.com` at that machine first; it gets its own Let's Encrypt certificate. Already have an HTTPS proxy there? Leave out `RELAY_DOMAIN` and the two ports, and proxy to port 8080. Then set **Relay address** (`RELAY_URL`) and **Relay token** (`RELAY_TOKEN`) in the hub's container settings. The Server page shows whether it's connected. If the relay's name is on one of the Cloudflare domains the panic button blocks, the block rule leaves it out. Phones learn its address the next time Shelf connects to the hub.

### The S71 Panic plugin

Optional. The hub is a container, so it can't use the server's firewall, and it can't unlock anything when Docker is down. This Unraid plugin (`panic-plugin/`) does both. With it, a panic lock also cuts the internet off with Unraid's own firewall, for the server and its containers, IPv4 and IPv6. Your home network, the console and Unraid's web page always stay open. A lock lasts through a restart: the plugin puts it back before the array starts.

It's new: its firewall rules are tested with real iptables, but it hasn't run on a real Unraid server yet. Do the steps under **The first time** below before you rely on it.

**Set it up:**
1. In Unraid: **Plugins → Install Plugin**, and paste `https://github.com/elremeithi/s71-hub/releases/download/s71-panic/s71-panic.plg`
2. Open **Settings → S71 Panic** and copy the key.
3. **Docker → S71-Hub → Edit**, Advanced View: paste it in **Panic plugin key** and press Apply. The hub's Server page then says **connected**.
4. If you reach home over a VPN on this server, add its UDP port under **VPN ports** on the plugin's page. That goes for Unraid's own WireGuard and for one in a container, such as the hub's phone tunnel (51820). For Tailscale, turn **Tailscale** on there. Otherwise a lock cuts the VPN off too.
5. On each phone, in Shelf: **Clipboard sync → Set up unlocking from this phone**, with `http://192.168.1.10:5371` (your server's address) as the hub's address at home.
6. If you use `s71-unlock`, paste the helper script again (Server page), so it lifts this firewall too.

**Ways to unlock,** any one of them:
- The hub, as before.
- Unraid's web page: **Settings → S71 Panic → Unlock**.
- The keyboard on the server, or SSH: `s71-panic unlock` (`--restore` also starts again what was running). `s71-panic status` tells you what works, and `s71-panic rules` prints the firewall rules without loading them.
- Your phone, at home, over your VPN or through the relay: its fingerprint-locked key and your hub code, as with the hub.
- Last resort: start Unraid in **Safe Mode**. Plugins don't load, so nothing is locked.

**Your hub code is still needed on the phone,** with the hub down too. The plugin reads the same authenticator secret (or password) from the hub's template on the flash drive, and checks the code the way the hub does. If it can't, it refuses. Keep the flash drive's share private (Main → Flash → SMB Security), because that template holds your secrets with or without this plugin.

**What it can't cut off:**
- Containers with their own address on your network (`br0`, macvlan or ipvlan), and VMs on the bridge: their traffic may never pass the server's firewall. The page lists such containers. The panic button's "Stop every container and VM" does stop them.
- Visitors who come in through another machine at home, such as a proxy on it: they look like your home network.

**If the Pi-hole for your home is on this server,** it can't look up new names during a lock, so web pages stop opening on every device that uses it. Open the server by its address, such as `http://192.168.1.10`, which always works.

**If the hub's email or Discord alert is slow,** the firewall may cut it off. The hub sends it first, but doesn't wait for it to arrive.

**The first time, try it at the server,** with a screen and keyboard attached:
1. At the keyboard, sign in as root and run `s71-panic rules`. It should list your home network's address range, and end without an error.
2. Run `s71-panic lock --for 10m`. It ends by itself after 10 minutes, whatever happens.
3. From a PC at home: the Unraid page, a file share and `http://192.168.1.10:8080` should still open.
4. At the keyboard, `ping -c 2 1.1.1.1` should fail. So should `docker exec S71-Hub wget -T 5 -O- https://example.com`.
5. On **Settings → Docker**, stop and start Docker, then try step 4 again.
6. On your phone, at home on Wi-Fi: unlock from Shelf. Then lock again from **Settings → S71 Panic** and unlock there.
7. Lock without a time (`s71-panic lock`), restart the server, and check that `s71-panic status` says **LOCKED** before you start the array. Then run `s71-panic unlock`.
8. Last, press **Panic** in the hub and unlock it from the hub.

To remove it: **Plugins → S71 Panic → Remove**. That lifts its firewall rules and deletes its files and settings. Take the key out of the hub's settings afterwards.

## Server controls

The **Server** page can:
- reboot or shut down the server, cleanly, like Unraid's own buttons;
- stop or start the array;
- turn SMB and NFS file sharing off and on.

Everything except turning sharing off asks for your password, or for your code when two-step sign-in is on.

Unraid's API can't reboot, shut down or turn sharing off, so a small helper script does those. The hub leaves a request in its own appdata folder, and the script carries it out within seconds. The hub never needs your root password.

To set it up, once:
1. Install **User Scripts** from Unraid's Apps.
2. Add a script called `s71-hub-helper`.
3. Paste in the script from the Server page (**Copy the script**).
4. Set its schedule to **Custom** with `* * * * *`.

The helper only knows these actions:
- reboot and shut down;
- SMB off and on;
- NFS off and on;
- when you turn on the file share prompts: read who uses the SMB shares, and refuse the addresses you blocked.

It ignores any request older than two minutes. Sharing turned off from the hub stays off until you turn it on there. Don't share the appdata folder itself over SMB.

## Firewall (block or allow countries)

**Firewall** in the menu. Choose **Block these countries** or **Allow only these countries**, pick the countries, and save. It covers everything the hub serves on its web port: the sign-in page, every app, and the public page. Blocked visitors get a plain "Not available" page.

- **Your local network is always let in** (and VPN addresses such as Tailscale), so a bad rule can always be fixed from home. The hub also refuses to save a rule that would block the device you are saving it from. Locked out while away? Set `FIREWALL=off` in the container settings.
- **Always allowed:** addresses or ranges that are let in whatever their country.
- **Where the country comes from:** the free [DB-IP](https://db-ip.com) "IP to Country Lite" database (CC BY 4.0), about 5 MB, downloaded to `/config/hub/geoip` when you turn the firewall on and refreshed monthly. Nothing is downloaded while the firewall is off. Visitors that come through Cloudflare use Cloudflare's own country (`CF-IPCountry`), which is trusted only when the request really came from a Cloudflare address.
- **Behind a reverse proxy or Cloudflare:** the real visitor address is taken from `X-Forwarded-For`, trusting only hops that are local proxies or Cloudflare, so a visitor can't fake their address. (Sign-in limits use the same rule when `HUB_TRUST_PROXY=true`.)
- **Also block at Cloudflare:** set `CLOUDFLARE_API_TOKEN` (permissions: Zone → Zone WAF → Edit, Zone → Zone → Read) and `HUB_PUBLIC_URL`. The hub then keeps one custom WAF rule named "S71 Hub country firewall", limited to the hub's host name, so blocked visitors never reach the server. Your other Cloudflare rules are left alone; turning the switch off removes the rule. Cloudflare's free plan allows 5 custom rules; this uses one.
- **Guests of [Drop](#drop-links-for-guests)** are checked too. If you allow only some countries, add the ones your guests are in while their link is open. The rule at Cloudflare covers only the hub's own name, not the guests'.
- **Not covered:** FastDAV (port 8443), Syncking's sync port and the Syncking server's port are reached directly, not through the hub's web port.
- If every visitor shows up with a local address such as 172.17.0.1, Docker is hiding the real address (usually IPv6 port mapping); put a reverse proxy in front, or use Cloudflare.

## Gateway (the hub's sign-in for other sites)

Puts the hub's sign-in in front of other sites on your server, such as Unraid's own page, Nginx Proxy Manager or your router: approve on your phone, a passkey, a QR code, or your password. nginx asks the hub before it lets each request through. A site you don't list is not touched.

**You need** the hub and the site each on their own `https` name (`hub.example.com`, `unraid.example.com`), both going through Nginx Proxy Manager or another nginx. They can be on different domains.

**Set it up**

1. **Settings → Gateway.** Check the two addresses: the hub's own `https` address, and the one nginx reaches it at on your network, such as `http://192.168.1.10:8080`. Save.
2. **Add a site:** its host name, a name, and how long a sign-in lasts. Turn on **Ask again** for sites that can do harm: being signed in to the hub is then not enough, and each new sign-in there takes your phone's prompt, a passkey or your password.
3. **Copy the text** the hub shows. In Nginx Proxy Manager, edit that proxy host: **Force SSL** on, **Access List** on **Publicly Accessible**, and paste the text under **Advanced** (the gear). For a plain nginx, use the other tab. With the [Nginx](#nginx) page connected there is nothing to paste: the hub puts the text in itself, and keeps it up to date.
4. Press **Check it**. The hub opens the site signed out and says whether it's protected. If it says **Closed to everyone**, nginx can't reach the hub at the address from step 1.

**Undo it:** take the text out of the proxy host, then press **Remove**. The other way round, the site stays closed until the text is gone.

**If the hub is down,** or locked with the panic button, these sites stay closed and say so. At home, open them at their own address, which doesn't go through nginx: `http://192.168.1.10` for Unraid, `http://192.168.1.10:81` for Nginx Proxy Manager. Know these addresses before you start. Away from home, use your VPN.

**Keep someone out:** sign their browser out under **Settings → Signed-in devices**. It's closed out of every site at its next click. **End** on the Gateway page ends one site only, and a browser that's still signed in to the hub gets back in by itself, unless the site asks again. Settings also lists who opened which site.

**What stops working.** Anything that can't show a web page gets a 401 at that host name:

- phone and desktop apps, and scripts: Unraid's API and the apps that use it, Home Assistant, Jellyfin, Plex and Nextcloud apps, WebDAV, webhooks, Nginx Proxy Manager's API. Let them use the site's own address at home or over a VPN, or don't put that site behind the gateway. The hub's own link to Unraid (`UNRAID_URL`) isn't affected when it uses the local address.
- **Paths left open** let such an app through on one path, for example `/graphql` for Unraid's API. Anyone on the internet can then reach that path and everything under it, so only list one that checks a key of its own. Addresses written in an unusual way (`..`, `%2f`, `//`, `;`) are never let through.
- The site's own sign-in stays. Unraid still asks for its password after the hub does.

**Good to know**

- **It only guards the way through nginx.** A forwarded port or a Cloudflare Tunnel that goes straight to the site skips it.
- **An access list set to Satisfy Any lets people past the hub.** An access list with a password locks everyone out. **Check it** finds the first one.
- **What's open stays open.** After you sign a browser out, a page's live connection (WebSocket) or a running download goes on until it closes. New requests are refused at once.
- **Cloudflare may keep copies** of a site's pictures, scripts and styles and hand them out without asking nginx. Add a Cache Rule that bypasses the cache for these host names.
- **The text holds the site's key,** which proves to the hub that nginx is asking. Don't post it. If it got out, remove the site and add it again.
- **Port:** if the hub stops and another program takes over its port and answers every address, nginx takes that for a yes. Keep the hub's port for the hub.
- Signing in to open a site also signs that browser in to the hub. Your country firewall applies to these sites too.
- To switch the gateway off, set `ENABLE_GATEWAY=false`. Listed sites then stay closed until you take their text out of nginx.

### Unraid's own pages, from anywhere

The hub can put Unraid's own pages (the webGui) behind its sign-in, so they open from anywhere. **They have full control of the server:** its files, a terminal as root, every setting. So this kind of site starts strict: a sign-in lasts an hour, is asked for again each time, and takes your phone's prompt or a passkey. The hub's password doesn't open it. Unraid's own login still comes after that, so keep a strong root password.

1. Set up a passkey (**Settings → Sign-in**) or your phone (**Server → Phones that can unlock the server**). Without one of them nobody gets in.
2. Set `HUB_TOTP_SECRET`. Without the authenticator code, whoever learns your hub password can sign in to the hub and add a passkey of their own.
3. In Nginx Proxy Manager, make a proxy host for Unraid's name, such as `unraid.example.com`: the scheme and port Unraid uses at home, **Websockets Support** on, **Cache Assets** and **Block Common Exploits** off, a certificate, **Force SSL** on.
4. **Settings → Gateway → Add Unraid's own pages.** Fill in that name, and Unraid's address at home. Paste the text into the proxy host, then press **Check it**: it also looks at Unraid's SSL setting.

**Open Unraid's own pages** is then on the **Server** page, and under **Tools** on Dashboard. At home it opens Unraid's own address, which works when the hub or nginx is down. From outside it opens the address behind the sign-in. If the hub is down, that one stays closed.

What the text takes care of, going by [Unraid's own nginx setup](https://github.com/unraid/webgui/blob/master/etc/rc.d/rc.nginx):

| Behind another name | What happens |
|---|---|
| Unraid sends the browser on to `http://` | The text turns it back into this name, with https |
| Terminal and log windows are refused (403), because the address in the browser isn't the one Unraid sees | The text checks where the window was opened from, then leaves that out. Another site can't open one |
| Live pages, VNC and SPICE | They stay open, from this site's own pages only |
| The progress of a plugin or an update, and big uploads | Passed on as they come, with no size limit |
| CSRF token and session cookie | They work as they are: the token isn't tied to a name, and Unraid makes a cookie for each name |
| Showing it inside the hub | Unraid forbids it (`frame-ancestors 'self'`), so it opens in a new tab |

What it can't take care of:

- **Use SSL/TLS on Strict** (Unraid: Settings → Management Access): Unraid then answers only to its `myunraid.net` name. Choose No, or Yes with https and its port in nginx.
- **`/graphql`, Unraid's API, stays closed** to anything that isn't signed in. The switch in the site's settings opens it to the whole internet, for an app outside your home that talks to that API itself. The hub and Dashboard don't need it: they use `UNRAID_URL`, which must be the address at home.
- **Unraid's login locks after 3 wrong passwords, for 15 minutes.** It counts by address, and everyone who comes through nginx has the same one, so they're all locked out together. At home, use Unraid's own address.
- **The WebUI links of your containers** point to addresses at home, so they don't open from outside.
- **A terminal or VNC window that's open stays open** until you close it, also after the sign-in has ended.
- **Cloudflare's free plan stops uploads over 100 MB.** Upload big files at home.

## Sending files

Everything that sends a file to RaidPilot (Shelf, Documents, Flowchat, backups, the App cleaner, PC tools, imports, pictures on the clipboard) sends it in small pieces, in the way BitTorrent does:

- **It goes on where it stopped.** A line that breaks off, a sleeping laptop, a closed page or a restarted server costs a second or two of sending, not the file. Choose the same file again within seven days and only what's missing is sent.
- **It's checked.** Each piece of 128 KB has a SHA-256 checksum, in BitTorrent v2's own tree of checksums. A piece that was damaged on the way, or on the disk, is sent again. A file is handed over only once all of it is right.
- **It fits through proxies.** No request is larger than 32 MB, so Cloudflare's limit of 100 MB doesn't matter; behind a proxy that lets less through, the requests shrink by themselves. On a file that takes minutes to store, no request is kept waiting for longer than 20 seconds.
- **It's as fast as the line.** Three requests run at once, each made as large as the line moves in two seconds: megabytes at home, a single piece on a bad mobile connection.

There's nothing to set up. **Drop**'s guest pages have a receiver of their own, with its own limits for strangers: one line at a time, the same small checked pieces. Downloads in a browser are the browser's own, which can go on where they stopped. Services with a protocol of their own (network drives over WebDAV, calendars, DialDeck, Thunderbird) keep to it; Syncking has sent files in checked blocks from the start.

## Public status page

**Public page** in the menu turns on a read-only page at `/status` that anyone can open without signing in. Use it to show the server's health to family or friends. It is off by default; while off, `/status` answers "Not found". A signed-in admin can still preview it.

- **Widgets:** Server, Storage, Parity check, What's happening, Load (with the last 24 hours), Disks, Power (UPS), Services, Virtual machines, Network addresses and Media library (counts from ArrDeck). Turn each on or off, drag them into order, and set the width (S, M or L).
- **What stays private:**
  - The page's data is built only from the widgets that are on.
  - Serial numbers are never shown.
  - Computer names and addresses, container names and ransomware alerts are shown only when their option is on.
  - Network addresses and media counts are off by default.
  - Services can show just a count, or only the containers you pick.
- **Its own domain (optional):** point a domain such as `status.example.com` at the hub and enter it on the Public page screen. That domain then serves only the status page. The sign-in, the API and the apps answer "Not found" there.
- **Load history:** the hub records processor and memory use the whole time it runs, whether the public page is on or off (it needs `UNRAID_URL` and `UNRAID_API_KEY`). It records every 15 seconds by default; you can change this under Public page (15 s, 30 s, 1 min or 5 min). Points are kept for 30 days in `/config/hub/status-history.csv` (about 3.5 MB at 15 seconds), so they survive restarts and are included in the hub's backup. After 30 days, the oldest points are dropped. New points are added to the end of the file, which is tidied once an hour, rather than rewriting the whole file each time. The public chart shows the last 24 hours as 5-minute averages, and times when nothing was recorded show as a break in the line. Signed-in pages can read up to 30 days from `GET /api/history?hours=1..720`.
- **Load on the server:** it uses the same `UNRAID_URL` and `UNRAID_API_KEY` as Dashboard. The hub reads Unraid at most once per refresh period, for all visitors together. If Unraid can't be reached, the page says so instead of showing old numbers.
- **Firewall:** the country firewall also applies to this page.

## Sign-in for apps

Immich, Jellyfin, Open WebUI, Paperless-ngx, Audiobookshelf, Mealie, Grafana, Vaultwarden and many other apps can show a **Sign in with RaidPilot** button instead of asking for a password of their own. It works with every app that supports OpenID Connect (also called OIDC, OAuth or SSO). RaidPilot signs you in, with your phone, a passkey or your password, and tells the app who you are.

1. Open **Settings → Sign-in for apps**. Enter RaidPilot's own https address and the e-mail address you use in your apps, then press **Save** and **Check the address**. The apps' containers must be able to reach that address.
2. Press **Add an app**, pick it and enter where you open it. The addresses it sends people back to are filled in; for **Another app**, take them from the app's own guide ("redirect URI" or "callback URL").
3. Follow the steps it shows. The client secret is shown once; **Steps → Make a new secret** replaces it.

- **Keep a way in without RaidPilot,** such as the app's own admin password, for a day the hub isn't running.
- **Only you, at first.** An app opens for nobody else until you tick it for them under **People**.
- **Ask again** makes every sign-in to the app take your phone's prompt, a passkey or your password, also when you're signed in to RaidPilot. **Not with the password** leaves only the phone and a passkey.
- **The app keeps a sign-in of its own.** Closing an app to somebody, or switching them off, stops new sign-ins at once, but doesn't end one that's open in the app. End that in the app.
- **Your account in the app** is usually found by its e-mail address, sometimes by its username. The apps you add get your username, name, e-mail address and groups if they ask for them, nothing else, and what they get opens nothing in RaidPilot.
- **Groups:** you're in `raidpilot-admins` and `raidpilot-users`, everybody else is in `raidpilot-users`.
- **Phone and TV apps** use the button too where the app supports it (Immich and Audiobookshelf do). Jellyfin's TV apps don't: use its Quick Connect.
- **For the technically minded:** authorization code flow with PKCE (S256), RS256, `client_secret_basic` or `client_secret_post`, no refresh tokens. Discovery is at `/.well-known/openid-configuration` and answers only when an app is set up. The key is in the hub's settings and its backup.

Radarr, Sonarr, Prowlarr, qBittorrent, Nginx Proxy Manager and Unraid can't sign in this way: put them behind the gateway. RaidPilot sends such a site no header with your name, because at home anybody could send the same header straight to the site.

## People

Give family or friends a sign-in of their own: **Settings → People → Add someone**. You pick what's open to them and get a link (and a QR code) to send. They choose their own password with it; it works once, for 7 days.

- **Their own data.** Everyone has their own clipboard, Shelf, Flowchat, Office documents, calendars and contacts, documents, podcasts, reader and short links, timeline and DialDeck. They never see yours, and your pages don't show theirs. The data is on your server, in `/config/people`, and in your backups (part **People**), so whoever has the server can read it there. Their files are in Shelf's share: see below.
- **Only what you open.** Someone new has nothing open until you tick it. Your own Shelf, Flowchat and documents, Pi-hole, Dashboard, backups, logs and every setting of the server stay yours alone. What a page fetches for them (feeds, pictures) can come from the internet only, never from your home network.
- **Their files.** Shelf and Office show them one folder of your Shelf and nothing outside it, also not through a link inside it. It's `People/` and their username, unless you pick another (**Change** → **Their folder in your Shelf**). RaidPilot makes the folder; you see it in your own Shelf. Two people can't have the same folder, or one inside the other. If you pick another folder later, the files in the old one stay where they are.
- **Shelf and Flowchat start when they open them** and stop after 20 minutes without use, so people who aren't there cost no memory. The first page then takes a second or so longer. With both, they get [Notes](#notes) too, in their own folder. Office uses the apps you installed; only you can install or update them.
- **Shelf's folder sync on their phone:** the server's address is RaidPilot's own with `/app/shelf` behind it, and they sign in with their username and password. With an authenticator app, folder sync needs a password of its own: **Settings → Password for Shelf's folder sync**. It opens their Shelf and nothing else.
- **ArrDeck and Torrents are yours, shared.** Open them only to people you'd let use your server for downloading:
  - **ArrDeck** shows them your movies and shows, what's coming and what's downloading. They can add a title, with one of your quality profiles and folders, and have it searched for. They can't delete or change anything, pick a release by hand, or see manga, indexers, settings, addresses and paths.
  - **Torrents** lets them search with your indexers and download with your qBittorrent. Their downloads go into a folder with their username, inside the folder your downloads go to, and have a tag in qBittorrent (`RaidPilot`, their username and an id). They see, pause and remove only their own; your list says who added what. A pasted magnet link is cut down to the torrent, its name and its trackers on the internet.
- **Other sites and apps.** Under **Other sites and apps** you can open single sites behind the [gateway](#gateway-the-hubs-sign-in-for-other-sites) and single [apps that sign in with RaidPilot](#sign-in-for-apps). They then see them on their first page. Unraid's own pages, and whatever is set to **Not with the password**, can't be opened to anybody. What somebody can do in a site or app is decided there, so look at its own users too. For apps you can enter the person's e-mail address; only you can change it, because many apps find an account by it.
- **Signing in.** They sign in on the same page, with their username and password, a passkey, or by approving on one of their own signed-in devices. They can add an authenticator app of their own under Settings. The phone prompts and away hours are for the owner's sign-ins. The RaidPilot apps for Android and Windows work with their username too, for what's open to them.
- **You stay in charge.** Under **Change** you can open or close a service, sign them out everywhere, switch them off, make a link for a new password, or remove them. Opening something or removing someone asks for your authenticator code (or password). Every sign-in is under Recent sign-ins with their name, and Panic signs everybody out.
- **Removed people:** what they had is kept for 30 days in `/config/people-removed`, then deleted. Their files stay in your Shelf, and their downloads in qBittorrent.
- **One for all:** place names in the Timeline, how often holidays are checked, and the short links' domain are set by you. A short link's name can be used once.

## Clipboard sync

**Clipboard** in the menu passes copied text and pictures (screenshots, PrintScreen, Snipping Tool, "Copy image") between your devices the moment they're copied. Copied files are not synced.

- **Windows:** the RaidPilot app, downloaded from the Clipboard page.
- **Phone:** the RaidPilot app for Android (called Shelf before version 2.0).
- **Any browser:** the Clipboard page itself.

**One-time codes:** a message that brings you a code shows up as a code with a Copy button. RaidPilot reads the message the way a person would: what the number is called, what stands around it, and what else it could be. It knows how some 30 languages write it, and skips amounts, phone numbers, order numbers, dates and years. No program finds every code: if one is missed, or something else is taken for one, add a word under Rules, or on the phone.

**On the phone** (the RaidPilot app, menu → **One-time codes**): a code in a text message, an email or an app's notification is put on the phone's clipboard the moment it arrives, also without a connection, and goes to your PC. With Shizuku one tap allows all it needs, including the codes that Android 15 and later hide from apps in notifications. **Check that it works** sends a real notification through Android's own shell. You can have it say the code, remove the notification or mark the message as read, leave a sender or an app alone, and add words of your own. Android sometimes stops passing notifications on without telling anyone; the app checks every quarter of an hour and when you unlock the phone, and puts it back. For an email the phone sees what the mail app's notification shows, so a code far down in a long email isn't in it.

**Pop-ups:** a code from another device pops up at once on every hub page (bottom right; across the bottom on a phone) as "One-time code delivered", with **Copy code**. It stays until copied or closed. On a phone or tablet, a tap next to it closes it, and so does a swipe to the left or right; the code stays on the Clipboard page. Once the browser's notifications are allowed (Clipboard page), a code also shows as a desktop notification when the hub is in the background or installed as an app. On a PC where the RaidPilot app for Windows is running, the browser skips its own notification, since the app already shows one. Text and pictures don't pop up: they stay in the list on the Clipboard page. Each browser chooses for itself, under "Pop-ups in this browser": a switch each for codes, text and pictures, with Show all and Hide all. The Windows app has the same switches.

**One item at a time:** a copy of two or more files or pictures (Ctrl+C on several pictures in File Explorer) is ignored as a whole. One picture file is sent as a picture.

**Privacy:** text is kept only in the hub's memory. It is never written to disk or put in backups. Codes are dropped after 10 minutes and other text after 10 minutes, an hour or a day (your choice), and all text goes when the hub restarts.

**Pictures** are kept in `/config/hub/clip-images`, which backups leave out, for 1 hour, 6 hours, 24 hours (the default), 3 days or 7 days (your choice under Rules). Then they are deleted from the hub, and from each device's history. Up to 25 MB each and 1 GB in all; the oldest go first. Image sync can be turned off under Rules. "Never sync" rules (words, or `/patterns/`) are applied by every device before sending. Text copied from password managers on Windows is never sent.

**Sign-in for apps:** each app signs in with `POST /api/app/login` and gets its own token, listed under Settings → Signed-in devices. Signing it out there ends its connection at once. The token only does what the apps need: clipboard, sharing to Shelf and Flowchat, answering phone prompts, seeing and turning down sign-in requests, sending timeline points and setting up the phone's unlock key. Everything else, such as backups and settings, needs a signed-in browser.

**Android limit:** apps can't read the clipboard in the background. To send something copied on the phone, use Share → Send to my PC, or the Send clipboard tile in Quick Settings (RaidPilot app, menu → Clipboard sync). Receiving, and codes from notifications, work in the background.

**Sign-in requests on the PC:** when a new browser asks to sign in to the hub, the Windows app's pop-up opens too, with **Turn down**. Approving stays on the phone or on a hub page, with the number on the new screen.

The Windows app's source is in `desktop/`.
