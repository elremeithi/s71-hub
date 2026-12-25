# S71 Fastmail

[Fastmail](https://www.fastmail.com/)'s own web app, kept open and signed in on your server, and shown in a browser page. In RaidPilot it can be the Mail app: **Mail → Settings → Mail app**. It works on its own too.

It is the real app.fastmail.com, so mail, calendar, contacts and files are there as you know them. A Firefox without tabs or an address bar runs it on the server, also when nobody is looking, and [Xpra](https://github.com/Xpra-org/xpra) sends its picture to the page. Fastmail doesn't allow its page inside another one, so a plain frame isn't possible.

This isn't made by Fastmail or connected with it. You need an account there.

## Install on Unraid

1. In RaidPilot, open **Mail**. The page gives one command for Unraid's terminal, which puts the template on the server with RaidPilot's address filled in.
2. In Unraid: **Docker → Add Container**, pick **S71-Fastmail** at **Template**, and set a **Password** (at least 8 characters). Pick a new one, not your Fastmail password. Apply.
3. Back in RaidPilot, the page has found the container: press **Use it**. Open it, sign in with that password, then sign in to Fastmail with **Keep me logged in** ticked.

By hand, or without RaidPilot:

1. Add the container from the template `s71-fastmail.xml`. Set a **Password** for the page (at least 8 characters). Pick a new one, not your Fastmail password. Without one it doesn't start.
2. To show it inside RaidPilot, set **Shown inside the hub** to RaidPilot's address as you open it, e.g. `http://192.168.1.10:8080`. For more than one address, put a space between them.
3. Open `http://<server>:8193/`, sign in with that password, then sign in to Fastmail with **Keep me logged in** ticked.
4. In RaidPilot, open **Mail → Settings**, pick Fastmail, and enter that address.

## Keep it at home

**The page shows all your mail, and with plain `http` that mail crosses your network unencrypted.** Keep it on your home network or your VPN. To reach it from outside, put it behind HTTPS (Nginx Proxy Manager, Cloudflare Tunnel) with a sign-in in front, such as Cloudflare Access. The proxy must pass WebSockets. Don't forward the port on your router.

Anyone who knows the password, or can read the `/config` folder, can read and send your mail. After 10 wrong passwords in 10 minutes, an address has to wait.

## Links

- **A link to any other site opens in your own browser**, in a new tab, as if you had clicked it there. The browser on the server never opens it. The site gets no word of where you came from.
- **If your browser holds the tab back,** the page shows which site the link goes to, with **Open** and **Copy**. Allow pop-ups for the page and it won't ask again.
- **Fastmail's own windows** (writing, a message in a new window, printing, a PDF) stay inside, as windows with a title bar.
- Only `http` and `https` links go out. `mailto:` opens a new message in Fastmail; anything else does nothing.
- **Pages that start at Fastmail and end elsewhere** open in your own browser too, where you aren't signed in to Fastmail: connecting another provider's account, for example, or paying. Do those at app.fastmail.com in your own browser.

## Staying signed in

Fastmail keeps a sign-in with **Keep me logged in** for 30 days. Whether using it makes that longer isn't documented; if it asks again, sign in again on the page. The sign-in is in `/config` and outlives restarts, updates and crashes. If Firefox closes or breaks, it opens again by itself; if Fastmail can't be reached, it tries again until it can.

Passkeys and security keys don't work here, as they are on your device and the browser isn't. Use a password with a code.

## Tablets

You get Fastmail's desktop layout everywhere. Held upright, a tablet shows everything somewhat smaller, so that folders, list and message still fit side by side.

- A tap is a click, a finger scrolls, and a long press is a right click.
- The device's own keyboard opens when you tap into a text field, and the button in the corner opens it too. It writes Arabic and uses its suggestions.
- Two things need a mouse: dragging, and selecting text by pulling over it. Pinching does nothing.

## Settings

| Setting | Default | What it does |
| --- | --- | --- |
| `FM_PASSWORD` | none, required | The password for the page. `FM_PASSWORD_FILE` reads it from a file instead. Changing it signs every browser out. |
| `FM_FRAME_ANCESTORS` | empty | The pages that may show it in a frame. Empty: only itself. |
| `FM_FILE_TRANSFER` | `no` | `yes` lets you drop files on the page. They land in the files folder. |
| `FM_MAX_SCREEN` | `3840x3840` | The largest window. As high as wide, so that a tablet held upright fits. Smaller uses less memory. |
| `PUID`, `PGID` | `99`, `100` | The user that owns the files. Never root. |
| `TZ` | UTC | Your time zone, e.g. `Europe/London`. |

`/config` holds the browser's profile with your sign-in. `/files` is where attachments are saved and picked from. Keep the template's **Extra Parameters**: they leave the container only the rights it needs, and `--stop-timeout=30` lets Firefox close properly.

## Good to know

- **Attachments:** Fastmail sees the server's files, not your computer's. Share the files folder on your network, or turn on `FM_FILE_TRANSFER` and drop a file on the page, then attach it from there.
- **New mail:** Fastmail's notifications show on the page while it's open in a browser. When it's closed, none arrive. Your phone's Fastmail app is the place for those.
- **One screen at a time:** opening it on another device moves it there, just as you left it, and it takes that device's size. So the device you opened last decides. The other shows a button to take it back.
- **Copy and paste** work both ways. Over plain `http`, use Ctrl+C and Ctrl+V rather than the menu.
- **No sound, camera or printer.** To print, save as PDF to the files folder.
- **Memory:** about 700 MB before you sign in. Fastmail with a large mailbox takes more.

## What the browser can reach

The browser on the server has no network of its own: the kernel refuses it every connection. Its one way out is the gate, which passes encrypted connections (port 443) to these names and nothing else, never to an address on your home network:

`*.fastmail.com`, `*.fastmailusercontent.com`, `*.fastmailcdn.com`, `user.fm`, `hcaptcha.com`, `*.hcaptcha.com`

That is what Fastmail's web app needs. The error-report and statistics services it also names are left out. So a harmful mail that got the better of the browser couldn't reach your network or fetch more from elsewhere.

What this doesn't stop: such an attack could still send things out through Fastmail itself, for example as a mail from your account, and it would have your mailbox. It could also show anything it likes on the page. And a hole in the server's kernel would get past it, as with any container.

## How it is built

- Firefox is Debian's package, the extended support release. Each image build picks up its latest security fixes; it doesn't update itself.
- `extension/` takes out the links and keeps the windows in order. `gate/` is a small Go program, most of it shared (`xpra/gate/`): the sign-in page, the browser's way out, and the only thing that listens on the network.
- `defaults/` are Firefox's settings and rules, `web/` makes the page look like an app and handles touch.
- Xpra and its web client are built from fixed versions with checksums (`xpra/build-xpra.sh`, shared with [S71 Thunderbird](../thunderbird/README.md) and [S71 Browser](../browser/README.md)).
- `test/` has a small stand-in for a mail site, with names that lead to it. The tests of links, windows, files and sign-in use that, so they need no account.
