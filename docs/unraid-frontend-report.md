# An Unraid frontend you can use from anywhere: report

Status: investigation only, no product code. December 2026.

The ask: "an alternative GUI/dashboard for Unraid, a frontend I can use from anywhere, with its own
login, that sits in front of Unraid and uses the API to show everything." The note added Rust, API
plus userscripts, and a passkey / device / QR login.

## The short answer

Most of this already exists. RaidPilot has its own sign-in, and Dashboard is its first page: an
Unraid dashboard (Docker, VMs, array, parity, disks, shares, notifications, logs, plugins) that
talks only to the official Unraid API. What's missing is (1) the planned "one login" (device
approval, then passkey, then QR), (2) a few things the API can't do, and (3) a safe way to reach
the Unraid pages the API will never cover.

Recommendation: **build it into RaidPilot (option A), not as a separate Rust container**. Fill the
gaps in Dashboard and the hub. Put the stock webGui behind the hub's sign-in on its own port
for the rest. Use injected scripts only to tidy those pages.

## 1. What the official Unraid API can do today

The API is a GraphQL server (`/graphql`) that has been built into Unraid OS since 7.2
(October 2025). Before that it came with the Connect plugin. It's developed in the open in
`unraid/api` (GPL-2.0-or-later). Releases are frequent: 4.37.16 came out on 2026-12-17. The
notes below come from its current schema (`api/generated-schema.graphql`).

**Sign-in for apps.** An app sends an API key in the `x-api-key` header. Keys have roles (`ADMIN`,
`CONNECT`, `VIEWER`, `GUEST`) and/or fine-grained permissions: a resource (ARRAY, DOCKER, VMS,
SHARE, DISK, LOGS, NOTIFICATIONS, FLASH, CONFIG, ...) paired with an action (create / read /
update / delete, "own" or "any"). That means you can make a read-only key for a status page and a
separate key for actions. There's also a consent page where an app asks for scopes and the owner
approves them. Unraid 7.2 added OIDC/SSO login for the webGui. The browser's cookie session works
on the API too, but it must send the webGui's CSRF token with it. An API key doesn't need one.

**Live updates.** The API has subscriptions over WebSocket (`graphql-ws`): CPU, memory, network
and temperature, the array, parity history, Docker container stats, new notifications, log file
tail, UPS, and plugin install progress. The hub and Dashboard poll today. Subscriptions would
make the dashboard live and lighten the load on Unraid.

| Area | Read | Change |
|---|---|---|
| Array | state, capacity, every disk (temp, errors, spin, SMART status, usage) | start/stop (with passphrase), add disk, mount/unmount a disk, clear stats |
| Parity | status, history | start (correcting or not), pause, resume, cancel |
| Disks | all physical disks, assignable disks | (through the array mutations) |
| Shares | name, size/free, include/exclude, cache, allocator, split level, floor | **none**: can't create or edit a share |
| Docker | containers, ports, mounts, networks, template path, WebUI link, update state, logs, live stats | start, stop, restart, pause, unpause, remove, update one/some/all, autostart order, folders, refresh digests |
| VMs | domains and state | start, stop, pause, resume, force stop, reboot, reset. **Can't create or edit a VM** |
| Notifications | list, overview, live feed | create, archive, unarchive, delete, mark unread |
| Logs | list of files, read a file, live tail | none |
| Plugins | installed plugins | install a plugin or language pack (with progress) |
| System | info, metrics, vars, network interfaces, UPS, time, flash, registration | time, UPS settings, temperature sensors, SSH on/off and port, server name, flash backup (rclone) |
| Users | `me`, API keys | API keys only; **no Unraid user or SMB user management** |
| Settings | the API's own settings | only the API's own (sandbox, origins, SSO). **Not Unraid's settings pages** |

**What it can't do** (still webGui only): reboot and shut down the server; turn SMB/NFS
on or off; create or edit shares, users or SMB security; create or edit VMs; add a container
or edit its template; most Settings pages (network, disk settings, scheduler, mover settings,
notification agents); the plugin update and remove pages; the terminal; file manager; diagnostics.
The hub already covers reboot, shutdown and SMB/NFS with its User Scripts helper
(`web/host-helper.sh`).

**Calls that need no sign-in** (marked `@Public` in the source): the API root, the OIDC
authorize and callback routes, `isSSOEnabled`, the login page's theme, and the activation code
data. None of them is a big leak on its own, but they're one more reason to keep `/graphql`
LAN-only and let only the hub reach it.

## 2. What the classic webGui needs

The webGui is PHP behind Unraid's nginx (emhttp). Every POST must carry the session's
`csrf_token`, either as a form field or the `X-CSRF-Token` header. It's checked in
`local_prepend.php`, and a wrong or missing token gets "csrf_token" in syslog. The token sits in
`/var/local/emhttp/var.ini`, and each page also has it in JavaScript. The pages also send
`Content-Security-Policy: frame-ancestors 'self'`, so another site can't show them in an iframe.

What that means:
- **Driving the webGui from a server** (scraping, posting forms) needs a logged-in root session
  and the token. The hub would have to keep the root password. Every Unraid update can move a
  form field. Don't do it.
- **Userscripts** run inside the real page, so they have the session and the token for free.
  But they only help someone who can already open the webGui. They don't add a login or make it
  safe to reach from outside.
- **Showing the webGui inside the hub** only works if it comes from the same origin (through a
  proxy) or after changing nginx's `NGINX_CUSTOMFA` setting.
- **Don't put the webGui on the internet as it is.** Two command injection flaws in its PHP
  pages were published in June 2026 (CVE-2026-9772, CVE-2026-9773, fixed in 7.3.x). An
  authentication bypass came before them (CVE-2025-29266, fixed in 7.0.1). Anything that reaches
  it from outside has to pass through the hub's own sign-in first.

## 3. What RaidPilot already does with Unraid

The hub builds on this, so a new tool would duplicate it:

- **One GraphQL client**: `unraidGQL` (`hub/unraidlogs.go`), using `UNRAID_URL` and
  `UNRAID_API_KEY`. The Guard has its own small `gql` (`hub/guard.go`) for alerts and stopping
  the array.
- **Containers**: `unraidContainers`, `setAutostart` (sends the whole autostart list, as Unraid
  requires) and `unraidVMs` in `hub/panic.go`. Docker start/stop through the API is used by
  Mail's switch (`hub/mail.go`), the importer (`hub/import.go`) and the panic button.
- **Server page** (`hub/server.go`): array start/stop through the API. Reboot, shutdown and
  SMB/NFS on/off go through the User Scripts helper.
- **Panic button** (`hub/panic.go`): stops containers and VMs, turns off autostart, can stop the
  array, sends an Unraid alert. `s71-unlock` works from the Unraid terminal.
- **Ransomware alert** (`hub/guard.go`): Unraid notification with importance ALERT, plus "stop
  the array now".
- **Logs** (`hub/unraidlogs.go`, `hub/logs_api.go`): Unraid's logs from a read-only `/var/log`
  mount or through the API, a timeline, and a troubleshooting bundle with secrets masked.
- **Public status page** (`hub/status.go`): info, metrics, array, parity history, mover, Docker,
  VMs, UPS and network, cached for all visitors.
- **Assistant tools** (`hub/ai_tools.go`): server status, containers, VMs, logs. Container, VM,
  parity and array actions wait for approval.
- **Dashboard** (`apps/raidpilot`, Node, MIT, the hub's first page, own port 8181): the full
  mobile dashboard from the table in section 1. It covers Docker (with live stats, updates,
  force update), VMs, storage, parity, disks with SMART, shares, notifications, logs with follow,
  plugins, and more than one server. API keys never reach the browser.
- **Sign-in**: the hub's password or authenticator code. In away hours, a new sign-in waits
  until you approve it on the phone (fingerprint, face or PIN) (`hub/approve.go`). The "one login"
  is now built (`hub/login.go`, `hub/passkey.go`): approve on a signed-in device (number matching),
  then passkeys, then a QR code, with the password always kept as the way back in.

## 4. The options

**A. Extend RaidPilot (Go) and Dashboard.** Add the missing parts to what's there. For pages the
API can't do, the hub serves the stock webGui on its own port, only after its own sign-in (like
the app ports). Unraid's own login still shows behind it. Optionally the hub injects a small script
into those pages (a "back to hub" bar, hiding clutter). That gives you userscripts without a
browser extension, on every device.

**B. A separate Rust frontend container** (axum + leptos, or axum + a small JS front end). It
would need its own login, sessions, device approval, passkeys and QR, rate limits and audit log,
plus its own GraphQL client and every page Dashboard already has. It would reach the same API
and the same limits. The upside is a small, fast binary. The Rust `runraid` crate (MIT) has a
typed client to borrow from.

**C. Userscripts on the stock webGui** (Tampermonkey or similar). Cheap for cosmetic changes.
But there's no login of its own, it does nothing on phones without an extension, it breaks when
pages change, and it means exposing the webGui, which is exactly what must not happen.

| | A. In the hub | B. Separate Rust app | C. Userscripts only |
|---|---|---|---|
| Effort to "everything" | Small to medium: gaps only | Large: redo Dashboard plus a full login | Small, but can't add a login |
| Login (device approval, passkey, QR) | Built once, used by every app | Built a second time | None of its own |
| Safe from anywhere | Yes: webGui and API stay behind the hub | Yes, if the login is right | No: needs the webGui exposed |
| Survives Unraid updates | API: good (typed, versioned). webGui pass-through: good. Injected tweaks: may break, only cosmetic | Same as A for the API | Poor: tied to page markup |
| LAN / offline (no internet) | Works: all local | Works | Works |
| Phones | Dashboard is a PWA already | Has to be built | Mostly no |
| New containers / attack surface | None | One more container and login | None, but webGui exposed |
| "Everything" covered | API areas natively, the rest through the webGui behind the hub | API areas only, unless it also proxies the webGui | Everything the webGui has |

## 5. Open-source projects worth a look

| Project | What | License | Active | Use |
|---|---|---|---|---|
| `unraid/api` | The official API (NestJS) and the schema | GPL-2.0+ | Daily | Read the schema and permissions; don't copy code into the hub |
| `unraid/webgui` | The stock webGui pages | (no license file at the top; part of Unraid OS) | Weekly | See which pages and POST fields an injected tweak would touch |
| UnraidDeck (`Zabra9Red/unraiddeck`) | Single-container dashboard: Docker socket, API with schema introspection, SSH fallback, TOTP | MIT | Oct 2026 | Ideas: hide sections the schema doesn't have, passive disk temps, safe container update. It mounts the Docker socket and uses SSH, which the hub avoids |
| `jmagar/unraid-mcp` (now `unraid`) | MCP servers in Python and Rust (`runraid`) over the API | MIT | Nov 2026 | The Rust client if Rust is ever wanted; a list of what each query needs |
| `ruaan-deysel/unraid-api` and `ha-unraid` | Python client and Home Assistant integration | Apache-2.0 | Daily | A good map of which fields work on which API version |
| `unshade/unraidctl` | Go CLI with an API key | GPL-3.0 | Dec 2025 | Go reference only; GPL-3.0, don't copy into the hub |

None of them is a better base than Dashboard plus the hub. Borrow ideas, not code.

## 6. Risks

- **The API changes often.** Fields come and go. The hub already falls back when `autoStart`
  is missing. Keep doing that, or check the schema once at start (as UnraidDeck does) and hide what
  isn't there.
- **The permissions system is being rewritten** (on Unraid's roadmap). Keys made today may need
  new permissions later. The hub should say clearly which permission a failed action needed.
- **One admin key for everything.** Today the hub, Dashboard, the public page and the Guard share
  `UNRAID_API_KEY`. A read-only key for the public page and the dashboard, with a separate key
  for actions, limits the damage if the hub leaks a key.
- **The webGui pass-through.** It's root-level access to the server. It must only open after the
  hub's strongest sign-in (a passkey or an approved device, never just a password from outside), and
  it should be off by default. Keep Unraid's own login behind it.
- **Public API calls and the webGui must never be reachable from outside directly**: only the
  hub's port, through the existing Cloudflare/nginx path.

## 7. Plan

| Phase | What | Size |
|---|---|---|
| 0 | Owner answers the questions below | — |
| 1 | The hub's "one login": device approval pop-up, then passkey (WebAuthn), then QR sign-in from a signed-in phone. Needed before anything root-level goes on the internet | M (already planned separately) |
| 2 | Dashboard and the hub use subscriptions for live stats, notifications and log tail instead of polling | S–M |
| 3 | Fill API gaps in Dashboard: plugin install with progress, flash backup, SSH and UPS settings, API key list with permissions, container folders and order | M |
| 4 | Split keys: read-only for the public page and dashboard, an action key for changes. A Settings card that shows what each key may do | S |
| 5 | The webGui behind the hub: its own port, off by default, passkey or approved device required, nchan WebSockets proxied, Unraid's login kept | M |
| 6 | Optional injected script on those pages: a bar back to the hub, a few hidden or reordered bits. Cosmetic only, so a break is harmless | S |
| — | Separate Rust app | Not recommended. If wanted later, start from `runraid`'s client and keep the hub's login in front of it |

Rough sizes: S is a day or two, M is about a week of focused work.

## 8. Questions for the owner

1. Is "everything" the API areas plus the webGui behind the hub (option A), or does every Unraid
   screen have to be redrawn in the hub's style? Redrawing shares, users, VM creation and settings
   means scraping the webGui, which breaks with updates.
2. Is Rust a must, or was it only a suggestion? If it's a must, would you accept a Rust part
   *inside* the hub's container behind the hub's login, rather than a second login?
3. Should Dashboard stay a Node app inside the hub, or slowly move to Go pages in the hub?
4. Should the webGui pass-through exist at all from outside, or only at home and over the VPN?
5. May the hub use two API keys (read-only and actions)?
6. Which phone approves sign-ins (the Shelf app as today), and is QR sign-in only for a
   computer next to that phone?

## Sources

- Unraid API source and schema: https://github.com/unraid/api (`api/generated-schema.graphql`,
  `api/src/unraid-api/auth/`, `api/CHANGELOG.md`)
- Unraid API docs: https://docs.unraid.net/API/ and https://docs.unraid.net/API/how-to-use-the-api
- API roadmap: https://docs.unraid.net/API/upcoming-features/
- Unraid 7.2.0 release notes (API built in, SSO): https://docs.unraid.net/unraid-os/release-notes/7.2.0/
  and https://unraid.net/blog/unraid-7-2-0
- Unraid webGui source (CSRF check, nginx headers): https://github.com/unraid/webgui
  (`emhttp/plugins/dynamix/include/local_prepend.php`, `etc/rc.d/rc.nginx`)
- CVE-2026-9772: https://nvd.nist.gov/vuln/detail/CVE-2026-9772 and https://zerodayinitiative.com/advisories/ZDI-26-385
- CVE-2026-9773: https://www.tenable.com/cve/CVE-2026-9773
- CVE-2025-29266: https://nvd.nist.gov/vuln/detail/cve-2025-29266
- UnraidDeck: https://github.com/Zabra9Red/unraiddeck
- unraid-mcp / runraid: https://github.com/jmagar/unraid-mcp
- unraid-api (Python) and ha-unraid: https://github.com/ruaan-deysel/unraid-api and https://github.com/ruaan-deysel/ha-unraid
- unraidctl: https://github.com/unshade/unraidctl
- In this repo: `apps/raidpilot/README.md`, `hub/unraidlogs.go`, `hub/panic.go`, `hub/server.go`,
  `hub/guard.go`, `hub/status.go`, `hub/ai_tools.go`, `hub/approve.go`, `README.md`
