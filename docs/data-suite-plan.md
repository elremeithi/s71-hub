# Leaving Nextcloud: a plan for the data suite

Built so far: step 1, the trash and the [off-site copy](../backrest/README.md), step 2, [calendars and contacts](../README.md#calendars-and-contacts), with a page of its own in the hub, step 3, [Drop](../README.md#drop-links-for-guests), step 4, [notes as files](../README.md#notes-as-files), and the kit and guide for step 5, [Leaving Nextcloud](../nextcloud/README.md). Drop has been tried behind a real Nginx Proxy Manager, not yet through Cloudflare. The rest is a plan. "Today" comes from the code in this repository and Shelf on 24 December 2026. Outside projects were checked the same day, in their own repositories; the Cloudflare and Collabora memory figures come from search results, because those sites could not be opened from here.

## Recommendation

Don't install another suite. The hub already does files, phone photos, office documents, PDFs and Markdown notes. Three things are missing: **a calendar and contacts server, links for guests, and a trash**.

Run Radicale inside the hub for the first, build one page called **Drop** for the second, and add the third to Shelf. Then move the files and stop Nextcloud. Everything stays in ordinary files (`.ics`, `.vcf`, `.md`, `.docx`, photos), so you can leave again.

## What you have and what's missing

Sizes: **S** is a change to one app, **M** a new hub page or service like Reader & Links, **L** several of those (none needed).

| Need | Today | Gap | Smallest fix | Size |
|---|---|---|---|---|
| Drive | Shelf: gallery, name search, uploads that resume, zip. FastDAV: network drive | Deleting is final | Trash, below | S |
| Phone photos | Shelf for Android syncs any folder by itself, and can free the phone once each file is checked | No faces or map | None needed | – |
| File drop with guests | Nothing. Flowchat's file drop is for your own devices | All of it | Drop: a link to one folder | M |
| Sharing without an account | Only 24-hour, one-file links for TVs | All of it | The same Drop page | – |
| Notes | Flowchat → Notes: a rich editor that reads and writes Nextcloud's Markdown, live on all devices | Was one encrypted file, without folders, pictures or import | Built: the same editor, with one `.md` file per note in a Shelf folder if you choose it | M |
| Calendars, contacts | Nothing of the hub's own | A server for DAVx5 | Radicale, run by the hub | M |
| …in the browser | Thunderbird, in its container | It's a mail app for one person at a time | A page in the hub itself, so it doesn't depend on a mail app | M |
| Documents, sheets, slides | Office page: WordCraft, GridCraft, DeckCraft on Shelf's files. Warns if a file is open elsewhere | WordCraft and GridCraft call themselves alpha, DeckCraft early; no live co-editing | Test with your own files first | – |
| PDF | PdfCraft: read, comment, fill, sign, split, combine, reorder | Also alpha; weak at changing existing text | None needed | – |
| Versions | Office keeps 10. Shelf's phone sync keeps replaced files. Syncking has an archive | FastDAV overwrites | Leave it; backups cover it | – |
| Trash | None: Shelf and FastDAV delete for good | All of it | A hidden trash folder per share, emptied after 30 days, for both | S |
| Search | File names in Shelf, text in Flowchat notes | Text inside documents | Leave it for now | – |
| Backups | The hub zips its settings and app data on a schedule, with encryption if you set a password | Shared folders are left out by default, and the zips stay on this server | Backrest, sending an encrypted copy elsewhere | S |
| Leaving Nextcloud | The [moving kit](../nextcloud/README.md): copies, lists links, compares | – | None needed | – |

## Alternatives considered

"Measured" means run here on 24 December 2026. "None given": its README has no figure.

| Project | Licence | Latest release | Memory | Verdict |
|---|---|---|---|---|
| [Radicale](https://github.com/Kozea/Radicale) | GPL-3 | [3.9.4, 22 Dec 2026](https://pypi.org/project/Radicale/) | Measured: 36 MB idle, 66 MB after loading 5,000 events and 1,000 contacts | **Use.** Plain files; can trust the hub's sign-in; its [manual covers DAVx5](https://github.com/Kozea/Radicale/blob/master/DOCUMENTATION.md) |
| [RustiCal](https://github.com/lennart-k/rustical) | AGPL-3 | 0.20.3, 19 Dec 2026 | None given | Can push changes to DAVx5 at once, but warns of rough edges and keeps a database |
| [Baïkal](https://github.com/sabre-io/Baikal) | GPL-3 | 0.13.1, 7 Dec 2026 | None given | Sound, but adds PHP |
| [go-webdav](https://github.com/emersion/go-webdav), to write our own | MIT | 0.8.2, 23 Dec 2026 | – | Its server side has no "only what changed" sync |
| [copyparty](https://github.com/9001/copyparty) | MIT | 1.20.29, 4 Dec 2026 | Measured: 54 MB idle | Stopgap if a trip comes before Drop is ready |
| [Immich](https://github.com/immich-app/immich) | AGPL-3 | 4.0.1, 21 Dec 2026 | [6 GB minimum](https://github.com/immich-app/immich/blob/main/docs/docs/install/requirements.md) | Guests can upload, but far too big for that alone |
| [SilverBullet](https://github.com/silverbulletmd/silverbullet) | MIT | 3.0.1, 26 Nov 2026 | None given | Plain `.md` files too, but a second editor to learn |
| [Joplin Server](https://github.com/laurent22/joplin) | [Personal use only](https://github.com/laurent22/joplin/blob/dev/packages/server/LICENSE.md) | Joplin 3.8.6, 18 Dec 2026 | Not checked | Tied to Joplin's own apps |
| [Collabora Online](https://github.com/CollaboraOnline/online) | MPL-2.0 | Active; last commit 18 Dec 2026 | Users report [1 GB plus up to 100 MB each](https://help.nextcloud.com/t/system-requirements-for-collabora-online/30694) | **Plan B** for documents ArtCraft gets wrong |
| [ONLYOFFICE Docs](https://github.com/ONLYOFFICE/DocumentServer) | AGPL-3 | 10.0.0, Oct 2026 | [4 GB or more](https://github.com/ONLYOFFICE/Docker-DocumentServer) | Heavier than Collabora |
| [Stirling PDF](https://github.com/Stirling-Tools/Stirling-PDF) | MIT, with paid parts | 3.6.2, 17 Dec 2026 | [2 to 6 GB suggested](https://github.com/Stirling-Tools/Stirling-Tools.github.io/blob/main/docs/Server/Install/Docker.md) | PdfCraft already covers your list |
| [OpenCloud](https://github.com/opencloud-eu/opencloud) | Apache-2.0 | 9.3.0, 8 Dec 2026 | None given | Another whole suite; it uses Radicale for calendars too |
| [Backrest](https://github.com/garethgeorge/backrest) (runs [restic](https://github.com/restic/restic)) | GPL-3 | 1.15.1, 10 Dec 2026 | None given | **Use** |

## The steps

Each step is useful even if you stop there.

| Step | You get | Work | Then switch off in Nextcloud | Way back |
|---|---|---|---|---|
| **1. Safe drive** | Phone photos go to Shelf, deleted files can come back, and a second copy exists off the server | Trash (S), Backrest (S) | Auto-upload in its phone app | Turn auto-upload on again |
| **2. Calendars and contacts** | DAVx5 syncs with the hub | Radicale (M), then a page in the hub (M) | Calendar, Contacts and Tasks apps | Point DAVx5 at the old account |
| **3. Drop** | Guests see or add trip photos from a link | Drop (M) | Make no new public links there | Old links work until step 5 |
| **4. Notes** | Notes as files you own, in the editor you know | Flowchat change (M) | Notes app | Copy the folder back |
| **5. Move and stop** | Nextcloud's memory and upkeep are gone | An evening of yours, with the [moving kit](../nextcloud/README.md) | The whole container, kept for 60 days | Start it again |
| **6. Only if needed** | A second office editor | Collabora (M) | – | Switch it off |

**Step 2.** The hub starts Radicale like its other apps (this adds Python to the hub's image), and only the hub can reach it. DAVx5 signs in with a device password that opens calendars and contacts only, as DialDeck's does for its data. The hub also answers the standard discovery address, so DAVx5 needs just the hub's address. Radicale's "only what changed" sync worked in the test here; DAVx5 itself was not tried. In the browser, the hub's **Calendar & contacts** page reads and changes the same files. It works whichever mail app is on, or none. The page expands repeating events itself: ical.js, the usual library for that, never comes back from some rules (`FREQ=DAILY;BYMONTH=2;BYMONTHDAY=30`), so one broken event could freeze the page.

**Step 3 (built).** A link opens one Shelf folder, to look, to add, or both. It has an end date (30 days unless changed, a year at most), an optional password and size limits. Guests give a name, can't delete or replace anything, and need no app. Uploads go in 8 MB pieces, as Shelf's do now, because [Cloudflare's free plan refuses requests over 100 MB](https://developers.cloudflare.com/support/troubleshooting/http-status-codes/4xx-client-error/error-413), and go on after a break. Links live on an address of their own, which leads to port 8186, where nothing else of the hub answers. [The README](../README.md#drop-links-for-guests) has the steps. Three things were decided while building it:

- **The hub keeps each link's key, not only its hash**, because the page has to show the link and its QR code again later. It's in a file only the hub's own user can read, like the hub's other secrets. The key stands after the `#` of the link, so it isn't in any log.
- **Drop runs inside the hub, not as a program of its own.** The country firewall, the panic button and Shelf's small pictures work without handing the hub's secret to another program. In exchange, every step in a guest folder is done with the rights of `PUID`, not the hub's.
- **Shelf's top folder, `appdata` and the hub's own folders can't be shared**, because Shelf often shows the whole server.

**Step 4.** Built, and off until you switch it on in Flowchat's Settings. The encrypted notes stay until you remove them. On the phone, use the hub's page. For offline notes, sync the folder with the RaidPilot app and open it in [Markor](https://github.com/gsantner/markor) (Apache-2.0, October 2026). Phone sync never passes on a deletion, so delete a note in both places; an option for that would be a change to the phone app. It doesn't sync the pictures either, because Nextcloud's `.attachments.…` folders are hidden.

**Step 5.** A script for Unraid's terminal and a [guide](../nextcloud/README.md). It copies and never changes anything in Nextcloud. If people still use your links, send them new ones from Drop first, because the old ones stop working with Nextcloud.

**Switches.** Radicale and Drop each get a row under Settings → Services and an `ENABLE_…` setting. Notes have an `ENABLE_NOTES` setting, but their switch is in Flowchat's own Settings, next to the folder and the button that copies the encrypted notes: nothing is started or stopped for them. Off means stopped, data kept. Backrest and Collabora are containers the hub can start and stop, as it does for Mail; Backrest must be on for its schedule to run. Drop and Notes live inside programs you already run, so they add little.

## Moving the data

First [back up Nextcloud](https://github.com/nextcloud/documentation/blob/master/admin_manual/maintenance/backup.rst): files, settings and database. Then copy, never move. The [moving kit](../nextcloud/README.md) does the "How" column for Nextcloud 28 to 35, and its guide has the order. This was found out while building it:

- **`calendar:export` exists from Nextcloud 32.** For older ones the kit reads the calendars through their `?export` address, which the Calendar page uses too. There is no command for contacts in any version.
- **That command loses text when it prints:** words like `<info>` vanish from events. The kit has it write to `php://stdout`, which doesn't.
- **Switching encryption off doesn't decrypt anything.** The kit looks at the files themselves, and stops if some are still encrypted.
- **In maintenance mode only Nextcloud's core commands work.** So calendars, contacts and links come first, and files after Nextcloud is closed.

| What | How | Check | Way back | Not carried over |
|---|---|---|---|---|
| Calendars and tasks | `occ calendar:export` or the `?export` address for each, then **Bring in a file** in the hub | Number of events, and a few repeating ones | The Calendar page's import, or `occ calendar:import` from 32 | Sharing, subscriptions (add them again), birthdays, trash |
| Contacts | The `?export` address of each address book, then **Bring in a file** | Number of contacts, photos, groups | Import the `.vcf` | Sharing |
| Phone | Add the hub as a second DAVx5 account. Once the counts match, turn off sync on the old one | New event appears both ways | Turn the old account on again | – |
| Notes | Switch on [notes as files](../README.md#notes-as-files), then copy what is in the `Notes` folder into the new one with `cp -a`. Categories are folders; pictures are in `.attachments.…` | Number of files | Copy back, then `occ files:scan` | Favourites |
| Files | If encryption is or was on, decrypt first. Then copy `data/<user>/files` with dates to a normal share | Compare both sides by checksum | Copy changed files back, then `occ files:scan` | Old versions, trash, comments, tags |
| Shares | List your links, make new ones in Drop for those still used, and send them | Open each while signed out | Old links work while Nextcloud runs | The old addresses |

Before step 5, check what else still signs in to Nextcloud. DialDeck may keep its sync data there; if so, switch it to the hub first. Then stop the container and keep its data and database for 60 days. If you return, changes made since must be copied back by hand.

## Risks

| Risk | What to do |
|---|---|
| Only one copy exists while moving | Finish step 1 and test a restore before anything moves. Parity doesn't protect against deletion or ransomware |
| Guest links open your home to strangers | Own address, end dates, size limits, no overwriting, and guests' files never run as web pages |
| The country firewall also blocks guests and your phone abroad | Allow the country before a trip |
| Office apps are young and may change a document's layout | Try ten real files, including Arabic ones, before step 5. Office keeps 10 earlier versions |
| PdfCraft and the Office page weren't tried on a phone for this plan | Test before relying on it to sign on the phone |
| Calendar apps can't use your two-step code | Device passwords limited to calendars, each one revocable |
| The hub becomes the one thing everything depends on | Plain files, and Radicale can run on its own with the same folder |
| Drop is new, public-facing code | Done on 25 December 2026, with a try behind a real Nginx Proxy Manager. Found and fixed: small files that unpack into huge pictures could fill the server's memory, one link's guests could hold all the places, and a download went on after its link had ended |

## Questions only you can answer

1. **Does anyone else use your Nextcloud, or share a calendar with you?** Recommended: keep the hub yours alone. Give them a device password for the shared calendar and Drop links for files.
2. **Which other Nextcloud apps do you use (Talk, Deck, Passwords, Bookmarks)?** Recommended: anything untouched for a month goes. Name the rest before step 5.
3. **Where should the second copy live?** Recommended: outside the house, on rented storage or a relative's server, encrypted. A USB disk is fine as a start.
4. **May notes be plain files instead of Flowchat's encrypted store?** Recommended: yes. Other apps can open them, and the off-site copy is still encrypted.
5. **How should guest links work by default?** Recommended: `share.example.com`, look and add, ends after 30 days, password optional.
6. **Do you edit documents with other people at the same time?** Recommended: if not, skip step 6.
