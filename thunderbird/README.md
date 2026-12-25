# S71 Thunderbird

Mozilla Thunderbird, with its add-ons, running on your server and shown in a browser page. In RaidPilot it can be the Mail app, in place of Fastmail: **Mail → Settings → Mail app**. It works on its own too.

It is the real desktop program, so everything it does is there: add-ons, calendar, address books, filters, OpenPGP. [Xpra](https://github.com/Xpra-org/xpra) sends its windows to the page.

## Install on Unraid

1. In RaidPilot, open **Mail**, and under **Settings → Mail app** pick Thunderbird. The page gives one command for Unraid's terminal, which puts the template on the server with RaidPilot's address filled in.
2. In Unraid: **Docker → Add Container**, pick **S71-Thunderbird** at **Template**, and set a **Password** (at least 8 characters). Apply.
3. Back in RaidPilot, the page has found the container: press **Use it**. Open it, sign in with that password, and add your mail accounts in Thunderbird.

By hand, or without RaidPilot:

1. Add the container from the template `s71-thunderbird.xml`. Set a **Password** (at least 8 characters). Without one it doesn't start.
2. To show it inside the hub, set **Shown inside the hub** to the hub's address as you open it, e.g. `http://192.168.1.10:8080`. For more than one address, put a space between them.
3. Open `http://<server>:8191/`, sign in, and add your mail accounts in Thunderbird.
4. In the hub, open **Mail → Settings**, pick Thunderbird, and enter that address.

## Keep it at home

**The page shows all your mail, and with plain `http` that mail crosses your network unencrypted.** Keep it on your home network or your VPN. To reach it from outside, put it behind HTTPS (Nginx Proxy Manager, Cloudflare Tunnel) with a sign-in in front, such as Cloudflare Access. The proxy must pass WebSockets. Don't forward the port on your router.

Anyone who knows the password can read and send your mail. After 10 wrong passwords in 10 minutes, an address has to wait.

## Settings

| Setting | Default | What it does |
| --- | --- | --- |
| `TB_PASSWORD` | none, required | The password for the page. `TB_PASSWORD_FILE` reads it from a file instead. Changing it signs every browser out. |
| `TB_FRAME_ANCESTORS` | empty | The pages that may show it in a frame. Empty: only itself. |
| `TB_FILE_TRANSFER` | `no` | `yes` lets you drop files on the page. They land in the files folder. |
| `TB_MAX_SCREEN` | `3840x2160` | The largest window. Smaller uses less memory. |
| `PUID`, `PGID` | `99`, `100` | The user that owns the files. Never root. |
| `TZ` | UTC | Your time zone, e.g. `Europe/London`. |

`/config` holds the Thunderbird profile: accounts, saved mail passwords, add-ons and mail kept on this machine. Back it up while the container is stopped. `/files` is where attachments are saved and picked from.

Keep `--stop-timeout=30`: on a stop, Thunderbird is closed properly, and a message you were writing goes to Drafts.

## Good to know

- **Add-ons:** menu → Add-ons and Themes, as on a PC. They stay after restarts and updates.
- **Attachments:** Thunderbird sees the server's files, not your computer's. Share the files folder on your network, or turn on `TB_FILE_TRANSFER` and drop a file on the page, then attach it.
- **Links** in a message open in your own browser. It may ask once whether the page may open pop-ups.
- **One screen at a time:** opening it on another device moves it there, just as you left it. The first one shows a button to take it back.
- **Copy and paste** work both ways. Over plain `http`, use Ctrl+C and Ctrl+V rather than the menu.
- **Phones:** writing works, with a keyboard button in the corner. The three-column mail view stays a desktop view, so a mail app made for phones is easier there.
- **No sound, printing or camera.** To print, save as PDF to the files folder.
- New mail shows only on its page: the hub doesn't tell you about it.

## How it is built

- Thunderbird is Debian's package, the extended support release. Each image build picks up its latest security fixes; Thunderbird doesn't update itself.
- Xpra and its web client are built from fixed versions with checksums (`xpra/build-xpra.sh`, shared with [S71 Browser](../browser/README.md)).
- `gate/` is a small Go program, most of it shared (`xpra/gate/`): the sign-in page, the rule for frames, and the only thing that listens on the network. Xpra listens on a private socket behind it.
- `xpra/web/` makes the page look like an app: Thunderbird fills it, without Xpra's toolbar.
