# Shelf

A small, fast web file manager with a media gallery. One Go binary plus ffmpeg, no database.

- Thumbnail grid for pictures and videos, with a list view, sorting and an adjustable tile size
- Full-screen viewer for images, video and audio: arrow keys or swipe to step through, `F` for fullscreen, pinch / wheel / double-tap to zoom pictures
- Plays almost any video or audio format: files the browser cannot play are transcoded on the fly, with seeking, and a switch in the viewer chooses between the original file and a transcode at full size, 1080p, 720p or 480p
- Works with touch and resizes itself for phones, tablets and desktops
- Upload (button, drag and drop, whole folders), new folder, rename, move, copy, delete
- Download single files, or several files and folders as one zip
- Recursive search by name
- Optional login and a read-only mode

## Run

Edit the folder path and password in `docker-compose.yml`, then:

```bash
docker compose up -d --build
```

Open http://localhost:8080.

## Unraid

Every push to `main` builds a new image and publishes it as
`ghcr.io/elremeithi/shelf:latest`, so Unraid can install and update it like any
other app.

1. Save the template to the Community Applications private folder:

   ```bash
   mkdir -p /boot/config/plugins/community.applications/private/elremeithi
   wget -qO /boot/config/plugins/community.applications/private/elremeithi/shelf.xml https://raw.githubusercontent.com/elremeithi/shelf/main/unraid/shelf.xml
   ```

2. Open **Apps** → **Private Apps** → **shelf** → **Install**. Set **Files** to the share you want to browse, set a **Password** → **Apply**.

The template runs Shelf as `nobody:users` (99:100) with umask 000, so uploads have the same ownership and permissions as files written over SMB. Thumbnails go to `/mnt/user/appdata/shelf`.

Updates show up in the Docker tab like any other container. The **Auto Update Applications** plugin can install them on a schedule.

## Android app

`android/` holds **Shelf sync**, an Android app (8.0 and newer) that pairs folders on the phone with folders on the server.

- **Two-way**: new and changed files are copied both ways. Deleting a file on one side never deletes it on the other. When a phone edit replaces a server file, the old one is kept in the folder's hidden `.shelf-versions`; when both sides changed a file, both copies are kept.
- **Move to server**: frees space on the phone. Each file is uploaded, the server confirms it stored identical bytes (SHA-256), and only then is it removed from the phone. A different file already on the server under the same name is kept, and the phone's copy is stored beside it.
- Any phone folder can go to any server folder; missing server folders are created.
- Uploads go in small checked pieces, several at once, and go on where a dropped connection stopped them; files appear on the server only once complete and checked.
- Syncs run automatically (every 15 minutes to once a day, optionally only on Wi-Fi or while charging) or with **Sync now**.
- Several servers: the name next to the Shelf logo in the top bar is a dropdown to switch servers, add one, edit or remove it. Each sync folder keeps syncing with the server it was set up on.
- The app opens on the server's root folder: the full web interface (gallery, player, uploads), already signed in. The sync icon in the top bar, or **Sync folders** in its menu, leads to the sync settings.

Files on the server are never deleted by the app.

Build it with JDK 17+ and the Android SDK (platform 35):

```bash
cd android && ./gradlew assembleDebug
```

For a release build, sign with your own key; it must stay the same for every update:

```bash
SHELF_KEYSTORE=/path/release.jks SHELF_KEYSTORE_PASSWORD=... ./gradlew assembleRelease
```

The sync engine tests run against a real server: start Shelf, then set `SHELF_TEST_URL`, `SHELF_TEST_DATA` (the folder it serves), `SHELF_TEST_USER` and `SHELF_TEST_PASS` and run `./gradlew testDebugUnitTest`.

## Settings

| Variable | Default | Meaning |
| --- | --- | --- |
| `SHELF_USER`, `SHELF_PASSWORD` | unset | Login. With either unset there is no login at all. |
| `SHELF_READONLY` | off | `1` disables uploads and every change. |
| `SHELF_SHOW_HIDDEN` | off | `1` shows dotfiles. |
| `SHELF_ROOT` | `/data` | Folder to serve. |
| `TRASH_DAYS` | `30` | Days deleted files stay in the trash (a hidden `.s71-trash` folder in each share). `0` deletes at once. |
| `SHELF_CACHE` | `/cache` | Thumbnail cache. Safe to delete. |
| `SHELF_ADDR` | `:8080` | Listen address. |

| `PUID`, `PGID` | `1000` | User and group the server runs as, and that own uploads. |
| `UMASK` | `022` | Permission mask for uploaded files and new folders. |

Put it behind a reverse proxy with HTTPS before exposing it beyond your own network.

## Keys

| Where | Key | Action |
| --- | --- | --- |
| Browser | `/` | Search |
| Browser | Ctrl/Cmd-click, Shift-click | Select, select a range |
| Browser | `Ctrl+A`, `Delete`, `Backspace` | Select all, delete, go up |
| Viewer | `←` `→` | Previous, next |
| Viewer | `F` | Fullscreen |
| Viewer | `Space`, `M` | Play/pause, mute |
| Viewer | `Esc` | Close |

Touch: long-press selects, swipe left/right steps through the viewer, swipe down closes it, tap hides or shows its bars.

## Notes

- **Playback.** "Original" sends the file untouched. If the browser cannot play it (HEVC or 10-bit video in most browsers, AVI, WMV, MPEG-2, AC3/DTS sound, WMA, ...) Shelf switches to a transcode by itself. A transcode is H.264 video with AAC stereo sound, streamed as HLS; "full size" keeps the source resolution at near-lossless quality (x264 CRF 18).
- **Transcoding cost.** It is done in software by ffmpeg, one encode per viewer, at most two at once. 1080p is fine on most CPUs; 4K HEVC sources may not reach real time on a small NAS, so pick 1080p or 720p there. There is no GPU acceleration, HDR is not tone-mapped (colours look flat), and only the first audio track is used, without subtitles.
- **Disk.** Transcoded segments are kept under the cache folder (`hls/`) while you watch and removed 15 minutes after the last request.
- HEIC and TIFF pictures are shown through a server-made JPEG preview, as far as the bundled ffmpeg can read them.
- There is a single account, not per-user permissions or share links.

## Windows app

`windows/` holds **Shelf Sync for Windows** (Windows 10 and 11, x64 and ARM64): one `ShelfSync.exe`, no installer.

- Opens the server's files in a window (Microsoft Edge WebView2, part of Windows 11 and most Windows 10 PCs), signed in automatically. Next to the Shelf logo, the server's name is a dropdown to switch servers.
- **Sync folders**: any folder on the PC with any server folder, two-way or move to server, with the same rules as the Android app. Files on the server are never deleted, transfers go in pieces and resume after drops, and downloaded files keep the server's dates.
- Keeps syncing in the background with a tray icon (Open Shelf, Sync folders, Sync all now, Start with Windows, Quit). Closing the window leaves it running; Quit stops it.
- Passwords and session tokens are sealed with Windows DPAPI, so only your Windows account on that PC can read them. Settings are in `%APPDATA%\ShelfSync`.

The program is not code-signed, so the first start shows "Windows protected your PC": choose **More info**, then **Run anyway**.

Build it on any OS with Go:

```bash
cd windows && GOOS=windows GOARCH=amd64 go build -ldflags="-H windowsgui" -o ShelfSync.exe .
```

`go run .` on Linux or macOS starts the same sync engine and settings page without the window, and prints the page's address. `go test ./core/` runs the sync tests against a Shelf server built from this repository.

## Playing on a TV

**In the Android app**, tap the TV button in the top bar (or in the viewer) and pick a device. While a TV is connected the button is filled in, and opening a photo, video or song plays it on the TV. The app finds and drives:

| TVs and players | How |
| --- | --- |
| Chromecast, Google TV, Android TV, and TVs with Chromecast built-in (Sony, TCL, Hisense, Philips, Vizio…) | Google Cast (no Google Play services needed) |
| Most Samsung, LG, Sony, Panasonic, Philips and Hisense smart TVs, and many receivers | DLNA / UPnP |
| Roku players and Roku TVs (TCL, Hisense…) | Roku's control protocol |

While casting, a remote sits at the bottom of the app (play/pause, seek, stop, volume), and stepping through the viewer sends each photo, video or song to the TV. If a TV cannot play a file's format, the server converts it on the fly (HLS for Google Cast and Roku, an MPEG-TS or MP3 stream for DLNA); when a TV refuses the original, the app switches to the conversion by itself. **Mirror whole screen** opens Android's own screen casting (Miracast, Smart View, Cast screen) for anything else.

**In a browser**, the viewer shows a TV button where the browser can cast: Chrome (Chromecast) and Safari on iPhone, iPad and Mac (AirPlay, including AirPlay TVs from Samsung, LG, Sony and Vizio).

Not reachable from Android: AirPlay-only devices and Fire TV. Use Safari, or screen mirroring.

TVs cannot log in, so they get *cast links*: URLs that work for 24 hours and only for one file. Changing the password cancels all of them. The TV must be able to reach the server's address (same network, or a public address).

## Behind Cloudflare or another proxy

Large transfers are split into pieces automatically, so they work through proxies that limit request size or cut long connections (Cloudflare's free plan refuses request bodies over 100 MB):

- **Uploads** go in pieces of 128 KB, each with a SHA-256 checksum, as BitTorrent (version 2) does it: in any order, several at once, and only the ones that are missing are sent again. A file that's stopped halfway goes on where it was, also after the browser or the server was started again. It appears only when it's complete and checked. How it works is in [`transfer/hash.go`](transfer/hash.go). Uploads nobody goes on with are removed after seven days. Older versions of the app send 8 MB at a time, which still works.
- **Downloads** in the app are fetched as 16 MB range requests and resume after a drop.
- **Downloads** in the browser go through a small service worker that fetches them in 16 MB pieces and re-requests a piece that drops; the browser still sees one normal download. Browsers only allow this on `https://` addresses (and `localhost`); on a plain `http://` LAN address downloads go straight to the server, which is fine there.

Folder downloads as a zip are built on the fly and cannot be split; for very large folders use the app's sync instead.

## Troubleshooting uploads

- **"Shelf cannot write to this folder"** (banner) or **"permission denied: Shelf runs as user …"**: the user set by `PUID`/`PGID` has no write access to that folder on the server. Either give it access (on Unraid, shares normally belong to `nobody:users`, which is 99:100; a folder created by root, or by Docker for a path that did not exist yet, does not) or set `PUID`/`PGID` to the folder's owner. The container log also notes at start-up when the top folder is not writable.
- **Uploading at the top level fails, subfolders work**: the top folder is the mapped path itself. On Unraid, map a share (for example `/mnt/user/media`) rather than `/mnt/user/`, or upload inside a share.
- **"the connection was cut"** or **"refused the file as too large"**: a reverse proxy or tunnel in front of Shelf is blocking or limiting uploads. For nginx, set `client_max_body_size 0;` and `proxy_request_buffering off;` for Shelf.

## Develop

```bash
SHELF_ROOT=./some-folder SHELF_CACHE=./.cache go run .
```

Needs Go 1.26+ and `ffmpeg`/`ffprobe` (with libx264) on the PATH.

The bundled player library is hls.js (Apache 2.0), see `THIRD-PARTY.txt`.
