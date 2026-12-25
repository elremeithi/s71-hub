# Leaving Nextcloud, with the moving kit

`move.sh` copies what you keep in Nextcloud to ordinary files on a share: calendars, contacts, notes and files, and it lists your public links. You run it in Unraid's terminal and follow this guide. Your own part fits in one evening; with a lot of files, the copy itself can run through the night.

**It only copies.** It never writes to Nextcloud or its folders, and never replaces or deletes a file in the place it copies to. So every step can be stopped with Ctrl+C and run again. The few steps that do change something in Nextcloud are commands in this guide, for you to run.

## What it works with

| | |
|---|---|
| **Nextcloud** | 28 to 35 |
| **Containers** | [LinuxServer's](https://github.com/linuxserver/docker-nextcloud), the [official image](https://github.com/nextcloud/docker), and [All-in-One](https://github.com/nextcloud/all-in-one). It refuses others, because it can't know how they run Nextcloud's commands |
| **Files** | In a folder on the server. Not in object storage (S3), and not while encrypted: see [If encryption is on](#if-encryption-is-on) |

## Beforehand

Take your time for this part. It can be done days earlier.

1. **Finish the off-site copy, and bring one file back from it.** Let it include Nextcloud's data folder and its `appdata`. See [Off-site copy](../backrest/README.md). A second folder on the same server doesn't help if the server breaks.

2. **Add a share for the copy.** In Unraid: **Shares → Add Share**, with the name `from-nextcloud`. Set its SMB **Export** to **No** for now, because everybody's files will be in it. Under **Primary storage** pick **Array**, unless your pool has room for everything.

3. **Get the kit.** Open the terminal (`>_` at the top right in Unraid). The kit goes in memory and is gone after a restart; then just get it again.

   ```bash
   cd /root
   ```

   ```bash
   curl -fsSLO https://raw.githubusercontent.com/elremeithi/s71-hub/main/nextcloud/move.sh
   ```

4. **Let it look.** This copies nothing. It says what you have, what it won't copy, and what to do first.

   ```bash
   bash move.sh check
   ```

5. **Copy the database.** You need it only if something goes wrong with the server before you're done. `check` says which database you have.
   - **sqlite3:** it's a file in the data folder, so step 1 covers it.
   - **All-in-One:** use the backup on its own page.
   - **pgsql:** see [Nextcloud's manual](https://github.com/nextcloud/documentation/blob/master/admin_manual/maintenance/backup.rst).
   - **mysql** (this is MariaDB too): four commands. They expect a container `mariadb`, and a user and a database both called `nextcloud`. It asks for that user's password, which is in Nextcloud's `config.php` as `dbpassword`.

   ```bash
   docker exec -it mariadb sh -c 'mariadb-dump --single-transaction --default-character-set=utf8mb4 -u nextcloud -p nextcloud >/tmp/nextcloud.sql'
   ```

   ```bash
   docker cp mariadb:/tmp/nextcloud.sql /mnt/user/from-nextcloud/nextcloud.sql
   ```

   ```bash
   docker exec mariadb rm /tmp/nextcloud.sql
   ```

   The last line of the copy should start with `-- Dump completed`:

   ```bash
   tail -n 1 /mnt/user/from-nextcloud/nextcloud.sql
   ```

6. **See what else signs in to Nextcloud.** For each user, open **Personal settings → Security → Devices & sessions**. It shows every app and when it was last used. Give each a new place first:
   - **A browser extension that syncs through WebDAV**, such as DialDeck: [switch it to the hub](../README.md#dialdeck), and check that it syncs.
   - **Nextcloud's phone app:** turn off its auto-upload, and let Shelf for Android sync the photos.
   - **Nextcloud's desktop app:** let it finish syncing, then quit it.
   - **Calendar and contact apps:** step 3 below.

7. **Other Nextcloud apps.** `check` names the ones it doesn't copy, such as Deck, Talk or Passwords. Take out what you need from each app's own page.

8. **Switch on Calendars & contacts in the hub**, if you haven't: Settings → Services.

## The evening

Steps 1 to 4 need Nextcloud running. From step 5 on, it's closed for everyone.

### 1. Calendars and tasks

```bash
bash move.sh calendars
```

It shows each user's calendars and asks before it saves them. From Nextcloud 32 it uses Nextcloud's own export. Before that it reads them through Nextcloud's address, and asks for an app password: make one in Nextcloud under **Personal settings → Security → Devices & sessions → Create new app password**.

### 2. Contacts

```bash
bash move.sh contacts
```

This always needs Nextcloud's address and an app password for each user, because Nextcloud has no command for contacts. The password is kept in memory only, never in a file or the log.

Use an address that goes straight to Nextcloud, such as `https://192.168.1.10:444`. One with a sign-in page in front of it doesn't work.

### 3. Bring them into the hub

1. In the hub, open **Settings**, then **Set up** next to **Calendars & contacts**, and pick **Bring in a file**. Do this once for each `.ics` and `.vcf` file in `from-nextcloud/calendars` and `from-nextcloud/contacts`. Each file makes a new calendar or address book, so don't bring one in twice.
2. **Check:** the hub says how many it brought in. Compare with the numbers the kit showed; they're in `from-nextcloud/log.txt` too. A repeating event counts once.
3. Pick **Add a device** and add the hub to your phone, next to the Nextcloud account. [More about this](../README.md#calendars-and-contacts).
4. **Check on the phone:** a few repeating events, a contact with a photo, and a new event that shows up in the hub.
5. Turn off sync for the old Nextcloud account in DAVx⁵. Leave the account there for now.

### 4. Public links

```bash
bash move.sh links
```

The list is in `from-nextcloud/reports/public links.txt`: the folder or file, what guests can do, when it ends, and whether it has a password. The address itself isn't in it, only its first letters.

The old addresses stop working when Nextcloud stops. **If people still use some of these links, make new ones before step 5** with [Drop](../README.md#drop-links-for-guests), the hub's own page for guests, and send them. A Drop link opens a folder of Shelf's, so for a folder that is only in Nextcloud, do steps 5 to 8 first, then make the link from the copy. What you did up to here stays good.

You're done with the app passwords now. Remove them in Nextcloud, on the page where you made them.

### 5. Close Nextcloud

Maintenance mode keeps files from changing while you copy. Everyone else sees a "maintenance" page.

LinuxServer's container:

```bash
docker exec -it nextcloud occ maintenance:mode --on
```

The official image:

```bash
docker exec -it -u www-data nextcloud php occ maintenance:mode --on
```

All-in-One:

```bash
docker exec -it -u www-data nextcloud-aio-nextcloud php occ maintenance:mode --on
```

### 6. Files

First look. This copies nothing: it shows how much there is, whether it fits, and which names Windows or Shelf can't use.

```bash
bash move.sh files
```

If you'd like to rename some of those, turn maintenance mode off (the same command with `--off`), rename them in Nextcloud, and close it again. Otherwise they're copied as they are.

Then copy:

```bash
bash move.sh files --copy
```

Keep the window open. If it closes, or the server restarts, run the same command: it goes on with what isn't there yet. Dates are kept, and the copies belong to the hub's user, so Shelf and your network shares can use them.

### 7. Notes

```bash
bash move.sh notes
```

Your notes came along with the files already. This puts them in a folder of their own, with their pictures. They're ordinary `.md` files, and categories are folders.

To go on writing in them, copy what is in `from-nextcloud/notes/<user>` to the folder you use for [notes as files](../README.md#notes-as-files) in Flowchat, or pick that folder itself there. Do that after step 8, because `compare` looks at this copy too.

### 8. Compare

```bash
bash move.sh compare
```

It reads every file on both sides and compares them by checksum. This takes about as long as the copy, or longer. If you stop it, it goes on where it was.

**Go on only when it says `Every file is in the copy, byte for byte.`** Otherwise it lists what differs:

- **Not in the copy:** run step 6 again, then compare again.
- **Different:** the kit never replaces a file. Look at both. If the copy is the wrong one, delete it yourself, then run steps 6 and 8 again.

### 9. Stop the container

1. On Unraid's **Docker** page, stop Nextcloud and turn off its **Autostart**. Stop All-in-One on its own page instead.
2. Stop its database too, if no other app uses it.
3. **Keep everything for 60 days:** the containers, their `appdata`, the database and the data folder. Put the date in your calendar.
4. Add the `from-nextcloud` share to your off-site copy.

Your files are now in `/mnt/user/from-nextcloud/files`, a folder for each user. Shelf shows them right away. You can move them to your usual shares, with Shelf or Unraid's file manager. Do that only after step 8, and don't run `files --copy` after it: it would copy everything again.

**After 60 days:** if you missed nothing, remove the containers, the data folder and the database yourself. The kit never does.

## Going back

**Before step 9** there's nothing to undo. Turn maintenance mode off, and Nextcloud is as it was:

```bash
docker exec -it nextcloud occ maintenance:mode --off
```

For the other images, use their command from step 5 with `--off`.

**After it:** start the database, then Nextcloud, and turn maintenance mode off as above. Turn sync for the old account back on in DAVx⁵, and auto-upload in Nextcloud's phone app.

What changed since then has to go back by hand:

- **Files:** upload them on Nextcloud's own page. This lists what was changed after a date; fill in the day you moved. Files you added with an older date aren't in it.

  ```bash
  find /mnt/user/from-nextcloud/files -type f -newermt '2027-01-15'
  ```

- **If you copy them into the data folder instead,** give them the same owner as the files next to them. Then let Nextcloud look for them. For LinuxServer's container:

  ```bash
  docker exec -it nextcloud occ files:scan --all
  ```

- **Calendars and contacts:** download them in the hub, then import them on Nextcloud's Calendar and Contacts pages.

## What isn't carried over

| | |
|---|---|
| **Files** | Old versions, trash, comments, tags, favourites, and who a file was shared with. Links to other places on the disk are listed, not followed |
| **Calendars** | Sharing, trash, and the birthdays calendar: the hub makes its own. Calendars that others share with you are saved with their owner. For calendars you follow by address, the addresses are in `followed calendars.txt`; add them again on your phone |
| **Contacts** | Sharing |
| **Notes** | Favourites |
| **External storage and team folders** | `check` names them and says where the files are |

## If encryption is on

With server-side encryption, the files in the data folder can only be read through Nextcloud. Then `check`, `files`, `notes` and `compare` stop, and nothing is copied. Calendars, contacts and links work all the same.

Decrypting **changes the files in Nextcloud**, so have a copy that you've tried bringing a file back from. Keep Nextcloud's `config` and data folders in it: the keys are there. Then, with maintenance mode off:

LinuxServer's container:

```bash
docker exec -it nextcloud occ encryption:decrypt-all
```

The official image (for All-in-One, use `nextcloud-aio-nextcloud`):

```bash
docker exec -it -u www-data nextcloud php occ encryption:decrypt-all
```

- It closes Nextcloud while it works, and opens it again afterwards. If it asks for a password, it wants the recovery key. Without one, run it for each user, with the user's name at the end of the command, and give that user's own password.
- If it stops halfway, run it again until it's complete. Then run `check` again.
- **If the kit says encryption is off but files are still encrypted:** someone only switched it off, which leaves the files as they were. `decrypt-all` then says there's nothing to do. Switch encryption on first with `encryption:enable` in place of `encryption:decrypt-all`, then decrypt.

End-to-end encrypted folders are something else: only your own devices can open them. Take the files out with Nextcloud's app.

## If something is different

| | |
|---|---|
| More than one Nextcloud | Add `--container NAME` |
| Only one user | Add `--user NAME`. For several, repeat it |
| Another place | Add `--to /mnt/user/other-share/folder` to every step |
| Hub apps with another `PUID` or `PGID` | Add `--owner PUID:PGID` |
| Notes folder isn't found | `bash move.sh notes --user NAME --notes-folder FOLDER` |
| Everything it can do | `bash move.sh --help` |

What it did is in `from-nextcloud/log.txt`, without passwords or whole links. Lists are in `from-nextcloud/reports`.

## How "it only copies" is kept

- **One place runs commands in Nextcloud,** and takes only the 16 in the list `READS` in [move.sh](move.sh), word for word. All of them read. Three more places reach outside: questions to Docker, a few Nextcloud addresses, and the copying itself, which skips everything that's already there.
- **[The tests](test/test_move.py)** run the kit against a stand-in for Docker. They fail if anything else is run, if one file in Nextcloud's folders changes, if a file in the target is replaced or deleted, or if a password shows up anywhere. The build runs them on every change.
- **What Nextcloud does by itself:** even when it's only read, it can write to its own log and cache. When asked for its links, it removes the expired ones, as it does when you open its page.
- **Two ways around bugs.** Nextcloud's calendar export drops words like `<info>` from your events when it prints them, so the kit has it write to `php://stdout`, which is the same output without that. And the kit doesn't use the `occ` shortcut in LinuxServer's container, because that reads a calendar's name as part of a command.

## What was tried, and what wasn't

- **Tried** with real Nextcloud servers 28.0.14, 31.0.14 and 35.0.4 on SQLite: 40,000 files, Arabic names and names with line breaks. The files it made were brought into the hub, with the same counts. Decrypting was tried on 31. For the versions in between, the commands were compared in Nextcloud's source.
- **Not tried:** the three containers themselves and an Unraid server; stand-ins took their place. The commands for them come from their own manuals. The `mariadb-dump` commands weren't run either, so do look at that last line.
