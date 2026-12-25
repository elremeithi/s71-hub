# Off-site copy, with Backrest

An encrypted copy of your folders outside your home. [Backrest](https://github.com/garethgeorge/backrest) makes it with [restic](https://restic.net), in a container of its own. RaidPilot connects to it, shows how each copy is doing, and sends an Unraid notification when one fails, is late, or can't be made.

The hub's own backups stay on the server. They don't help if the server is stolen or burns, or if ransomware reaches the shares. This does.

## Set it up

1. **Add the container** from [s71-backrest.xml](s71-backrest.xml). Fill in **Restored files**: a new folder on one of your shares. If you use a USB disk, fill in **Disk for a copy** too.
2. **Connect it right away.** A new Backrest has no sign-in, so everyone on your home network can change it. In the hub, open **Backup & restore → Off-site copy → Set it up**. Enter its address, e.g. `http://192.168.1.10:9898`, and a name and password of your choice. The hub makes them Backrest's sign-in.
3. **Say where the copy goes.** Press **Open Backrest**, sign in, and choose **Add Repo**:
   - **Repo Name:** any name, e.g. `offsite`. It can't be changed later.
   - **Repository URI:** see the table below.
   - **Password:** press **Generate**. This password encrypts the copy.
   - Press **Test Configuration**, then **Submit**.
4. **Keep that password outside the server**, on paper or in a password manager on your phone. Without it nobody can open the copy, you included.
5. **Say what goes in it.** Choose **Add Plan**: the folders under `/shares`, and a schedule. The next section has settings that work well.
6. **Bring one file back.** See below. Do this before you rely on it.

## Where the copy can go

| Place | Repository URI | Also needed |
|---|---|---|
| Another computer with SSH: a relative's server, or a rented storage box | `sftp:user@host.example.com:/backups/unraid` | Backrest offers to make a key for it |
| Storage that speaks S3, including Backblaze B2 | `s3:https://s3.example.com/bucket-name` | Under **Environment & Flags**: `AWS_ACCESS_KEY_ID=…` and `AWS_SECRET_ACCESS_KEY=…` |
| A USB disk | `/copy` | **Disk for a copy** in the container. Take the disk elsewhere, and swap it with a second one |

For Backblaze B2, restic's documentation [recommends the S3 address](https://restic.readthedocs.io/en/stable/030_preparing_a_new_repo.html#backblaze-b2) over its own `b2:` one.

**Someone who takes over your server can delete the copy too**, because Backrest has the keys to it. If the storage offers snapshots, versions or object lock, switch them on: they keep what was deleted for a while.

## Settings that work well

| In the plan | Value |
|---|---|
| **Paths** | Each folder you can't replace, e.g. `/shares/Documents`, `/shares/Photos`, and the folder the hub's backups go to. Not all of `/shares`: films and app caches make it large |
| **Excludes** | `.s71-trash`, the trash of Shelf and FastDAV |
| **Schedule** | Every day, at night |
| **Retention** | By time: 7 daily, 4 weekly, 12 monthly |

Include the folder with the hub's backups: they hold the settings and data of the hub's apps in a consistent state. The live databases in `appdata` can be copied halfway through a change.

The first copy can take days on a home connection. Later ones only send what changed.

## Bring a file back

In Backrest, open the plan, pick a date, and open its **Snapshot Browser**. Choose a file or folder, then **Restore to path**, with a new folder under `/restore`, e.g. `/restore/test`. Backrest refuses a folder that already exists. The hub's page shows when you last did this.

**If the server is gone:** install restic or Backrest on any computer and use the same Repository URI, keys and password.

```bash
restic -r sftp:user@host.example.com:/backups/unraid snapshots
```

```bash
restic -r sftp:user@host.example.com:/backups/unraid restore latest --target ./restored
```

## What the container may do

- It reads your shares, but can't change or delete them. It writes to its own folders, **Restored files**, and the disk for a copy.
- It doesn't get Docker's socket, which would give it the whole server. Backrest's Docker features don't work for that reason.
- Anyone who can sign in to Backrest can read everything in your shares. Don't forward its port on your router.

**Switched off** in the hub means the container is stopped, and no copies are made. This needs `UNRAID_URL` and `UNRAID_API_KEY`, as do the notifications. If your container has another name, set `BACKREST_CONTAINER` in the hub. `ENABLE_OFFSITE=false` keeps it off for good.
