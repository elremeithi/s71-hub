# S71 Browser

Opens links you don't trust, and sign-in pages you're not sure about, in a browser that runs on your server instead of on your PC. You see its picture and type into it; the page itself never runs on your device. Each session starts clean, reaches the internet but not your home network, and is wiped when you close it. It's made for RaidPilot (**Settings → Services → Isolated browser**) and works on its own too.

## Install on Unraid

1. In RaidPilot, switch on **Isolated browser** under Settings → Services, and open it in the menu. The page gives one command for Unraid's terminal, which puts the template on the server with RaidPilot's address filled in.
2. In Unraid: **Docker → Add Container**, pick **S71-Browser** at **Template**, and set a **Password** (at least 8 characters). Apply.
3. Back in RaidPilot, the page has filled in the container's address. Type the same password and save.

If you forward ports on your router, see **Also block** below. By hand, or without RaidPilot:

1. Add the container from the template `s71-browser.xml`. Set a **Password** (at least 8 characters). Leave **Network Type** on `bridge` and **Extra Parameters** as they are: they are part of the protection, and it doesn't start without them.
2. To show it inside the hub, set **Shown inside the hub** to the hub's address as you open it, e.g. `http://192.168.1.10:8080`.
3. If you forward ports on your router, put your home's own name or address on the internet in **Also block**, e.g. `home.example.com`. Many routers answer on it from the inside too.
4. In the hub, switch on **Isolated browser** under Settings → Services, open it in the menu, and enter `http://<server>:8192` and the same password. From then on the menu opens the browser itself.

Keep the page on your home network or your VPN. From outside, put it behind HTTPS with a sign-in in front; the proxy must pass WebSockets.

## Using it

- **Text you copy there** waits behind **Copied text** in the bar. It reaches your device only when you press **Copy to this device**, as plain text you can read first.
- **Text from your device** goes there only when you paste it.
- **Downloads** land in the downloads folder on the server when they're finished. Nothing opens them, and they aren't marked as programs. File types Windows acts on when you only look at the folder (shortcuts, `desktop.ini`) get `.download` added to their name.
- **On a phone**, also in the RaidPilot app, it's a phone's browser: it tells sites it's Firefox on Android, so they send their mobile pages, and has one small bar. A finger scrolls, two fingers zoom, a long press opens the menu, and the phone's keyboard opens when you tap a text field. Pages get clicks, not touches, so what only works by swiping (some picture carousels) doesn't. A tablet gets the computer's version. A browser that's already open stays the kind it was opened as.
- **Closing:** **Close and wipe**, or close Firefox's window. A session nobody has open closes after 5 minutes, and one nobody uses after 30.
- Two sessions at a time by default. Each is separate from the other.
- No sound, camera, microphone, printing or add-ons, and no passwords are saved. Video plays without sound and isn't smooth.

## What protects you, and what doesn't

**The network block holds even if a page takes over the browser.** Before Firefox starts, the kernel is told that it and everything it starts can't make network connections at all (a seccomp filter, which can't be taken off again). Its only way out is a small program running as another user. That program looks up each name itself, checks the address, and connects to exactly the address it checked, so a name that changes its answer (DNS rebinding) gains nothing. It refuses private, link-local, Docker and other special ranges, this container's own networks, cloud metadata addresses, names such as `tower.local`, everything over IPv6 (home devices often have public IPv6 addresses), and the ports below 1024 except 80 and 443. The container needs no extra rights for this, tries the block each time it starts, and doesn't start if it fails.

**Wiping.** Everything a session writes is in memory. Each session runs as its own two users, so at the end every program, file and piece of shared memory they own is found and removed. If anything can't be, the whole container stops.

**What you see is untrusted too.** The picture is drawn in a frame that can't reach the page around it, its sign-in or your clipboard.

**What this doesn't cover:**

- **The kernel is shared.** A page that breaks out of Firefox, then its sandbox, and then has an unknown hole in the Linux kernel reaches the server. A virtual machine would be stronger.
- **Your home's own address on the internet** isn't known to the container. That's what **Also block** is for.
- **Phishing.** A password you type into a fake page still goes to its owner.
- **Your address.** Sites see your home's internet address, as always.
- **Downloaded files** are as dangerous as anywhere else once you open them on your PC.

## Settings

| Setting | Default | What it does |
| --- | --- | --- |
| `IB_PASSWORD` | none, required | The password for the page and for the hub. `IB_PASSWORD_FILE` reads it from a file instead. |
| `IB_FRAME_ANCESTORS` | empty | The pages that may show it in a frame. Empty: only itself. |
| `IB_BLOCK` | empty | More to block: addresses, ranges such as `198.51.100.0/24`, and names, with commas between. |
| `IB_SESSIONS` | `2` | Sessions at a time, 1 to 4. |
| `IB_IDLE` | `30` | Minutes without use before a session closes. |
| `IB_MAX_DOWNLOAD` | `500` | The largest download, in MB. |
| `IB_MAX_SCREEN` | `2560x2560` | The largest window, in dots. The longer side counts for both, so that a phone or tablet held upright fits. |
| `IB_DEBUG` | empty | `1` puts what Firefox and Xpra print in the log. That can include addresses of pages. |
| `PUID`, `PGID` | `99`, `100` | The user that owns the downloads. Never root. |
| `TZ` | UTC | Your time zone, e.g. `Europe/London`. Sites can see it. |

`/keep/downloads` is the only thing kept. There is nothing to back up. Signing in ends when the container restarts.

## How it is built

- Firefox is Debian's package, the extended support release. Each image build picks up its latest security fixes, so update the container now and then. Firefox and not Chromium because Firefox's own sandbox keeps working in a container without extra rights (Chromium's has to be switched off there), and because it can use a proxy on a socket file, so it needs no network at all.
- Xpra and its web client are built from fixed versions with checksums (`xpra/build-xpra.sh`, shared with [S71 Thunderbird](../thunderbird/README.md)).
- `server/` is one Go program with four parts, each its own user: the supervisor that starts and wipes sessions, the page (`web.go`), the way out (`egress.go`) and the jail (`xpra/gate/jail`, shared with [S71 Fastmail](../fastmail/README.md)).
- `.github/smoke-browser.sh` tries every image before it's published: it acts as a browser that has been taken over, against a made-up internet and home network, and looks for anything left after a session. It also uses it as a phone would.
