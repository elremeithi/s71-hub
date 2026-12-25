# Dashboard

A self-hosted, mobile-first web app for managing Unraid servers. It talks only to the
**official Unraid API** (GraphQL at `https://<your-server>/graphql`) using an **API key**.
No SSH, no scraping of the web UI.

Install it on your phone's home screen (it is a PWA) and you get a native-feeling app for:

| Area | What you can do |
|---|---|
| Dashboard | Hostname, Unraid and API versions, uptime, CPU (total and per thread), RAM, array usage, parity status, network throughput, temperatures, UPS |
| Docker | Start, stop, restart, pause and resume; logs; WebUI link; autostart toggle; search and filters; **live CPU/RAM/network stats**; check for updates; update one or all (the container Dashboard runs in goes last, as its update ends the page for a minute) |
| Docker, advanced | **Force update** of one container, a chosen set, or all of them; remove a container (optionally with its image) |
| VMs | Start, shut down, pause, resume, reboot; advanced: force stop, hard reset |
| Storage | Start and stop the array (with passphrase for encrypted arrays); parity check start, pause, resume and cancel, with or without corrections; parity history; every disk with temperature, usage, errors, spin state, SMART status, serial and firmware; shares |
| Notifications | A panel from the side, opened with the bell: unread and archived; archive one or all; delete; send a test notification. A tap beside it, the X, Esc or Back closes it |
| Logs | syslog, docker.log, libvirt and every other file the API exposes, with follow mode |
| Plugins | List of installed plugins; install one from the address of its `.plg` file and follow it line by line |
| Unraid settings | SSH on, off and its port; UPS settings; the API keys with their rights (never the keys themselves) |
| Container folders | Group containers in folders and order them, with API 4.30 or newer. Unraid's API keeps them; its own Docker page doesn't show them yet |
| Multi-server | Add any number of servers and switch between them |
| Security | Password login, scrypt hash, HttpOnly SameSite cookie, CSRF header check, login rate limit. API keys stay on the Dashboard server and never reach the browser |

## Built for few taps

| Task | Taps |
|---|---|
| Update a container that has an update (Dashboard → Needs attention) | 2: **Update**, then confirm |
| Archive an alert (Dashboard) | 1 |
| Start, restart or resume a container or VM (Docker / VMs tab) | 1 on the row |
| Stop a container, shut down a VM | 2 on the row (tap, then confirm) |
| Force update one container on a phone | 3: row, **Force update**, confirm |
| Force update one container on a wide screen | 2: ⚡ on the row, confirm |
| Bulk start/stop/restart/update/force | long-press a row (or **Select**), tick others, tap the action |
| See update progress | nothing: a progress bar sits above the tab bar; tap it for the log |

- **Tap to confirm.** Risky buttons turn red and ask again in place ("Stop?", "Force?").
  A second tap within 4 seconds runs the action. There are no confirmation dialogs to dismiss.
- **Installing a plugin, SSH and UPS settings** ask for the Dashboard password. Inside RaidPilot they ask for the hub's
  code, and so do starting and stopping the array; the hub checks it before Dashboard hears of it.
- **Quick actions on every row.** Phones get update, restart and start/stop on each row.
  Screens 760 px wide or more also show force update, logs and WebUI.
- **Long-press** (or right-click) a container to start selecting.
- **Remembers** your last tab, Docker filter and live-stats setting.
- **Keyboard** (desktop): `1`–`5` switch tabs, `n` opens notifications, `/` searches containers,
  `u` updates all, `s` toggles select mode, `r` refreshes, `?` lists the shortcuts.

## How "force update" works

Unraid's `updateContainer` API mutation runs Unraid's own
`/usr/local/emhttp/plugins/dynamix.docker.manager/scripts/update_container <name>`. That
script **always** re-pulls the image and re-creates the container from its template,
whether or not Unraid thinks an update exists. It is what the Docker page's "force update"
link does in Advanced View.

- **Update** sends that mutation for containers flagged `isUpdateAvailable`.
- **Force update** sends it whatever the flag says. Use it for stuck "update ready" badges,
  broken digests, a `:latest` tag that moved without Unraid noticing, or a broken container.
- Afterwards Dashboard calls `refreshDockerDigests` so the update badges are correct again.

Updates run as background jobs on the Dashboard server, so you can close the app while
they run. A pull can take longer than a reverse proxy allows (Cloudflare stops waiting
after about 100 s). When that happens Dashboard keeps polling until the container shows up
re-created, and only then marks it done.

## Setup

### 1. Create an API key on Unraid

Needs Unraid 7.x with the Unraid API built in, or 6.12+ with the Unraid Connect plugin.

*Settings → Management Access → API Keys → Create*. Give it read access plus update rights on
Docker, VMs, Array and Notifications, and on Config (plugins, UPS) and Vars (SSH) if you want to change those here. If a dashboard section is missing permissions, Dashboard
says which one.

Or make two keys: one with the role **Viewer** that shows things, and a second, with those
update rights, that Dashboard uses only for changes.

### 2. Run Dashboard

**On Unraid itself (recommended):** build the image, then add the container with the
template in `unraid/raidpilot.xml`. Copy it to
`/boot/config/plugins/dockerMan/templates-user/my-raidpilot.xml` and add it from
*Docker → Add Container*.

```bash
docker build -t raidpilot:latest .
```

**With compose, on any machine:**

```bash
docker compose up -d
```

**Without Docker** (Node 20 or newer, no dependencies; live updates need Node 22):

```bash
npm start
```

Open `http://<host>:8484`, create the login password, then add a server:

- **URL**: your domain (for example `https://tower.example.com`) or a LAN address
  (`http://192.168.1.10`). `/graphql` is added for you.
- **API key**: the key from step 1. Press **Test connection** before saving.
- **Key for changes**: the second key, if you made two.

Environment variables (all optional):

| Variable | Meaning |
|---|---|
| `PORT` | Listen port, default `8484` |
| `DATA_DIR` | Where config is stored, default `./data` (`/config` in Docker) |
| `ADMIN_PASSWORD` | Sets the login password on first start |
| `UNRAID_URL`, `UNRAID_API_KEY`, `UNRAID_NAME` | Adds a server on first start |
| `UNRAID_ACTION_API_KEY` | The key for changes for that server. Both keys then always come from here, and this one isn't saved |
| `COOKIE_SECURE=1` | Set when Dashboard itself is served over HTTPS |
| `MOCK=1` | Demo mode with a fake server, for trying the UI |

### Behind Cloudflare

If your Unraid domain is behind Cloudflare with Bot Fight Mode or a WAF rule, requests from
Dashboard may get a challenge page ("Attention Required"). Dashboard reports this as
*blocked by Cloudflare*. Fix it in either of these ways:

- Point Dashboard at the LAN address (best when Dashboard runs on the same network), or
- Add a Cloudflare WAF skip rule for `/graphql` requests that carry the `x-api-key` header.

Live updates (CPU, memory, network, container load, notifications, following a log) use a
WebSocket to `/graphql`. Your proxy has to allow WebSocket upgrades on that path. Without it
Dashboard asks on a timer.

## Try it without a server

```bash
npm run demo
```

Then open <http://localhost:8484>. Every screen works against simulated data, including
force-update jobs.

## Layout

```
src/server.js   HTTP server: auth, REST endpoints for the UI, background update jobs
src/unraid.js   Unraid API client: every GraphQL operation used, by name
src/live.js     Live updates: one WebSocket to each Unraid, server-sent events to the pages
src/mock.js     Demo server answering the same operations
public/         The web app (plain JS, no build step)
unraid/         Unraid container template
```

Every GraphQL operation in `src/unraid.js` was written against the schema published in the
`unraid/api` repository (`api/generated-schema.graphql`). If your API version is older and
lacks a field, that dashboard section is skipped and the rest still loads. For plugins, SSH, UPS, API
keys and folders Dashboard first asks what the API offers: it sends those operations in one text and
runs only a harmless question from it. The API checks the whole text and names the lines it doesn't know.

## Not available through the API

The Unraid API has no endpoint for these, so Dashboard does not offer them:

- Disk spin up/down
- Server reboot/shutdown
- User Scripts
- Removing plugins, or checking them for updates
- A backup of the boot device: the schema has `initiateFlashBackup`, but it answers "Not implemented"
- A shell

Use the Unraid web UI for those.
