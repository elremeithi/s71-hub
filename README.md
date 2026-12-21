# S71 Hub

One Unraid container for all the S71 apps, with one sign-in and a Windows 11-style menu on the left.

| App | What it does | In the hub |
|---|---|---|
| RaidPilot | Docker, VMs, array, disks, notifications | The Home screen (not in the menu) |
| Shelf | File manager and gallery | Menu |
| Syncking | Peer-to-peer file sync | Menu (sync port 38400) |
| FastDAV | WebDAV server | Menu (WebDAV over HTTPS on 8443) |
| Flowchat | Chat, notes and file drop between devices | Menu |
| DialDeck | Sync storage and background screenshots for the DialDeck extension | Menu (built into the hub) |
| ArrDeck | Radarr, Sonarr and Prowlarr in the browser | Menu (built into the hub) |

You can reorder the menu items: click **Edit order** in the menu, then drag them or use the arrows. You can also set the order with `HUB_MENU_ORDER`.

## Install on Unraid

1. Build and push the image (`ghcr.io/elremeithi/s71-hub:latest`):

   ```bash
   docker build --build-arg VERSION=0.1.0 -t ghcr.io/elremeithi/s71-hub:latest .
   ```

2. Copy `hub/unraid-template.xml` to `/boot/config/plugins/dockerMan/templates-user/my-S71-Hub.xml` on the server. Then go to **Docker → Add container** and choose **S71 Hub**.
3. Set at least **Password**. Every app has its own settings in the template: an on/off switch, plus its addresses, keys, users and ports. To change any of them later, go to **Docker → S71 Hub → Edit**.
4. Open `http://<server>:8080`.

### Settings to know about

- **Backup password (`BACKUP_PASSWORD`).** Set this to encrypt backups with AES-256.
  > **Warning:** without it, backups are ordinary zips, and they contain your app passwords, API keys and the hub's user file in plain text.
  >
  > If you lose the password, nobody can open the encrypted backups.
- **Two-step sign-in (`HUB_TOTP_SECRET`).** A base32 secret for an authenticator app.
- **Behind a reverse proxy (`HUB_TRUST_PROXY`).** Set to `true` only if a proxy such as SWAG or NPM sits in front of the hub. Also set `HUB_PUBLIC_URL` and `HUB_COOKIE_SECURE=true` when you use HTTPS.
- **Unraid templates path (`/unraid-templates`).** Mount `/boot/config/plugins/dockerMan/templates-user` here, read-only, so backups include your exact container template. Without it, the backup includes a template rebuilt from the current settings.
- **PUID/PGID/UMASK.** The apps run as this user (default `99:100`, Unraid's nobody:users), so files on your shares keep normal owners.

## Backup and restore

Go to **Backup & restore** in the menu.

- **Full backup.** One zip holds:
  - the hub settings and every app's data;
  - the container template;
  - a `README.txt` and a `backup-info.json` manifest.

  To move to a new Unraid server: install the container, sign in with the password from the template, and restore the zip.
- **Per-app backups.** Each app has its own backup and restore. Restoring one app leaves the others alone.
- **Shared folders.** Shelf, Syncking and FastDAV folders are left out by default, because those shares are usually backed up elsewhere. You can turn them on.
- **Format.** Backups use ZIP64, so there's no 4 GB limit. Each new zip is read back to check it before it's kept.
- **Restore safety.** Before a restore, the current data is moved to `/config/.before-restore-<time>`.
- **Nightly backups** are optional. They keep the newest N copies.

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

On the ArrDeck page, add your Radarr, Sonarr and Prowlarr servers, or import an nzb360 backup. The hub keeps the API keys and makes the calls for the browser, so the keys never reach the browser.

## Layout

```
hub/            Go: sign-in, app supervisor, proxy, DialDeck, ArrDeck, backups, web UI
apps/raidpilot  Node      apps/flowchat  Node      apps/dialdeck  Node (screenshot worker)
apps/shelf      Go        apps/fastdav   Go        apps/syncking  Go
```

Each app runs as a child process on 127.0.0.1 and is served at `/app/<id>/`. The hub signs requests with a secret it makes at every boot, so the apps trust the hub's sign-in and skip their own login screens.

## Known limitations

- **Shelf casting.** Casting to a TV may not work, because the TV can't sign in to the hub.
- **Syncking discovery.** Syncking can't find devices on your network by itself when the container uses bridge networking. Add devices by address, or use host networking.
- **FastDAV.** WebDAV clients connect to port 8443 directly, with FastDAV's own user and password. They don't go through the hub sign-in.
