# Syncking

Private, peer-to-peer file sync. There's no cloud copy of your files: devices sync directly with each other,
end-to-end encrypted. It ships as a desktop app (Windows, macOS, Linux), a headless server/NAS agent, an
Android app, and self-hostable discovery and relay infrastructure.

Everything runs from **one ~8 MB static Go binary** with no runtime or dependencies to install. The UI is plain
HTML/JS embedded in that binary, and the Android app is a 3 MB native shell around the same engine.

## Features

Everything is free and unlocked — there are no tiers, licenses or accounts.

- Unlimited folders, devices, file sizes; block-level transfer (1 MiB blocks, dedup, resume)
- Read & write / read-only / encrypted access levels (encrypted peers store data they can't read)
- Share by link or QR (permission, expiry, number of uses, approval required) or by raw key
- LAN discovery, tracker, relay (works behind NAT/firewalls), predefined hosts
- File versioning (Archive with retention), conflict copies, IgnoreList
- Read-only “overwrite changed files”, send-only folders, keep-deletes (backup mode)
- Real-time change detection, pause/resume, history, transfers, peers views
- Bandwidth limits (with LAN exemption)
- Android: camera backup, Wi-Fi-only / charging-only, start on boot, QR scan, share sheet
- Headless server mode with password-protected remote web UI and REST API
- Identity across your devices
- Selective sync: placeholders (`.synckp`), download on demand, “free up space”
- Link devices to one identity: every folder on any of your devices is added to a newly linked device
  automatically, with no keys or links to copy (sync everything, on-demand placeholders, or off;
  phones default to on-demand)
- Privacy controls under My devices: make a folder private (it's deleted from your other devices and
  they're refused), delete a folder from one specific device (with undo), or remove a device (it deletes
  your folders, then all your devices refuse it). Removing a folder on this device keeps its files.
- Pull down to refresh on touch screens
- Folder permissions: ban a peer or ignore its changes
- Bandwidth schedule (different limits / pause by day and hour)

## Layout

```
cmd/syncking            agent: desktop app, headless server, Android engine
cmd/syncking-server     tracker + relay server
internal/secret        key hierarchy and all cryptography
internal/proto         wire protocol, signed records, version vectors
internal/folder        sync engine: scan, pull, conflicts, archive, selective sync, encrypted store
internal/node          connections, handshake, discovery (LAN/tracker/relay), invites, identity, limits
internal/api           REST API + embedded web UI (internal/api/ui)
android/               Android app (Kotlin, no AppCompat/Jetpack; runs the engine as a foreground service)
packaging/             systemd units, .desktop file, Linux installer
scripts/               build-release.sh (desktop/server), build-android.sh (APKs)
```

## Security model

- **Keys.** A folder's read-write key is an Ed25519 seed. Read-only and encrypted keys are derived from it one-way,
  so a lower key can never produce a higher one.
- **Records.** Every file record is signed with the folder's read-write key. Peers verify signatures, so read-only
  and encrypted peers can relay updates but can't forge them.
- **Encryption.** File names, metadata and content are encrypted (AES-256-GCM) with keys only read-only and
  read-write holders have. Encrypted peers store and relay ciphertext; blocks are content-addressed by
  SHA-256 of the ciphertext, so anyone can check their integrity.
- **Connections.** Peers talk over TLS 1.3 using per-device certificates, so a device ID is the hash of its key.
  Folder membership is proven with challenge/response bound to the TLS channel. Folder IDs are blinded during
  the handshake, so a stranger learns nothing about your folders.
- **Relays and trackers** only ever see ciphertext and blinded folder lookups.

## Build

Requires Go 1.24+.

```bash
go test ./...
```

```bash
scripts/build-release.sh
```

```bash
GRADLE=gradle ANDROID_HOME=/path/to/sdk scripts/build-android.sh
```

`build-release.sh` puts Windows, macOS and Linux archives in `dist/`. `build-android.sh` puts the APKs in `dist/`.

### Internet test

Two devices in different homes, each behind its own NAT router and firewall, sync over a simulated internet
through a public tracker/relay server. The test covers approval links, a 33 MB transfer over the relay, edits,
deletes, the archive, an offline conflict, the upgrade to a direct connection once a port is forwarded, and
reconnecting after a restart. It needs Linux and root, for network namespaces.

```bash
sudo scripts/internet-test/run.sh
```

`scripts/internet-test/private.sh [old-syncking]` does the same for a private server (below) next to a Syncking in one
home, with a phone that can only reach it through that server: linking, syncing both ways, strangers, restarts, a
changed key and, given an old Syncking, an app from before private servers.

## Run

- **Desktop:** run `syncking` (`Syncking.exe` / `Syncking.app`). It opens the UI in your browser. Run
  `syncking -autostart on` to start at login and register `syncking://` links.
- **Headless server / NAS:** run `syncking -headless -gui 0.0.0.0:8888`. Set a UI username and password first, under
  Preferences → Advanced. You can also use `packaging/syncking.service` or the Docker image.
- **Infrastructure:** run `syncking-server run` (tracker on :38380, relay on :38390), or the Syncking-Server app on
  Unraid. Then enter its address on one device under Preferences → Connection → Syncking server; linked devices get
  it automatically. You can also bake it in via `DefaultTracker`/`DefaultRelay` in `internal/config/config.go`.
  Anyone who finds this server can use it, and there are few limits: run a private one instead if it's just for you.
- **A private server:** run `SYNCKING_SERVER_KEY=$(syncking-server key) syncking-server private`. Lookup and relay share
  one TCP port, 38401, and only devices that know the key get in. Its address is `http://<host>:38401/key-<key>`; enter
  it in the same field. RaidPilot runs this one for you.

### How a private server lets devices in

- The device connects with TLS 1.3 and its own certificate, so the server knows its device ID. Both sides then prove
  they know the key with an HMAC bound to that connection, so the key is never sent and a server that doesn't have it
  is refused.
- Syncking 1.0.10 and older use the address as an ordinary tracker (Tracker servers) and `<host>:38401` as a relay
  (Relay servers). They send the key unencrypted. The server relays for such a device only after it announced itself
  with the key, from the same IP address (IPv6: the same /64), in the last 15 minutes. With a provider that gives each
  connection another address, such an app can't use the relay: update it. `-old-apps=false` refuses these apps.
- Limits: 512 connections, of which 64 without the key (16 per IP address, 15 seconds each), 64 relayed at once,
  500 devices, and `-mbps` for everything relayed.
- Links that link a device to your identity carry the address (`s=`). Links to a folder carry it only when you say the
  link is for a device of yours, because it lets the receiver use your server.
- `SYNCKING_SERVER` (addresses, comma-separated) makes a Syncking use private servers without setting them up in the UI,
  and `SYNCKING_SERVER_LOCAL` (`127.0.0.1:38401`) is where it reaches them when it runs next to the server.

## Unraid

Each release publishes a Docker image, `ghcr.io/elremeithi/syncking`, and two Unraid apps: **Syncking** (the
sync app) and **Syncking-Server** (lookup and relay, so your devices reach each other over the internet).

1. Download `syncking-unraid-install.sh` from the release and copy it to the flash share, for example
   `\\tower\flash\syncking\`. It contains both templates.
2. In the Unraid **Terminal**, run:
   ```bash
   bash /boot/syncking/syncking-unraid-install.sh
   ```
3. Open **Apps → Private Apps** and install **Syncking**: set a web UI password, click **Apply**, then open the web UI
   on port 8888. Your shares are mounted at `/data` and files are owned by `nobody:users` (PUID 99 / PGID 100).
   It uses host networking, so LAN discovery works.
4. Optionally install **Syncking-Server** and forward TCP ports **38380** and **38390** on your router to the Unraid
   server. On one device, open **Preferences → Connection → Syncking server**, enter your public address (a DNS name
   or IP), click **Test**, then **Use this server**. Linked devices get the setting automatically.

If the address is on Cloudflare, its DNS record must be **DNS only** (grey cloud): Cloudflare's proxy doesn't carry the
relay's TCP traffic or port 38380. The server never sees your files: it stores blinded folder lookups and passes
along end-to-end encrypted data. Anyone who knows its address can use it as a relay for their own Syncking devices.

The agent's environment variables also work with plain Docker: `SYNCKING_GUI_USER`, `SYNCKING_GUI_PASSWORD`,
`SYNCKING_PORT`, `SYNCKING_DATA`, `PUID`, `PGID` and `UMASK`. The server accepts `SYNCKING_TRUST_PROXY=1` when its
lookup port is behind a reverse proxy or Cloudflare tunnel.

## REST API

Every UI action is a JSON API under `/api/`. Authenticate with the `X-API-Key` header (the key is shown in
Preferences → Advanced). Examples: `GET /api/folders`, `POST /api/folders {path,key}`,
`POST /api/folders/{id}/links`, `GET /api/events?since=N&timeout=25`.

## Not done yet

- The Android APK builds, but it hasn't been run on a device or emulator. Windows and macOS builds are
  cross-compiled and untested on those systems. Only Linux was exercised end to end.
- There's no UPnP/NAT-PMP port mapping and no DHT. Behind NAT, peers rely on the relay.
- There's no tray icon: the desktop UI opens in the system browser, which keeps the app light. On macOS,
  `syncking://` links must be pasted, because handling them needs Apple Events.
- Symlinks, extended attributes and ACLs aren't synced. Files can't be streamed before they finish downloading.
- Banning a peer is enforced by every honest peer. For guaranteed revocation, re-share the content under a new key.
- Each folder's index is held in memory and sent in full on every connect. That's fine up to a few hundred
  thousand files, but very large folders need delta index exchange.
- There's no iOS app, and no business/enterprise management console.
