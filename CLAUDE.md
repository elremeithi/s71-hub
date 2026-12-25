# RaidPilot: notes for changes

## Never give page parts names that ad blockers hide

Brave Shields, uBlock Origin and AdBlock hide elements whose class or id looks like an ad, on
every site, a moment after the page draws. ArrDeck's header was named `ad-top` and vanished
that way. In the hub, every app and the desktop client, never use names such as:

- `ad`, `ads`, `adv`, anything starting with `ad-`, `ad_`, `ads-` or `adSomething`, or ending in `-ad` / `-ads`
- anything containing `advert`, `sponsor`, `adsense`, `adslot`, `adunit`, `adbox`, `adbanner`
- `banner`, `promo` and their `-…` variants, ad sizes like `300x250` / `728x90`

`hub/adblock_names_test.go` checks every page, style and script in the repository and fails
the build on such a name. Don't weaken it; rename the page part instead.

## Always show a progress bar

The owner's standing rule, for every session: whenever you report on work, show a text
progress bar for every task, the main task and each of its sub-tasks, for example:

```
Mail notices          [██████████░░░░░░░░░░]  50%
  Hub side            [████████████████████] 100%
  S71 Mail side       [██████████░░░░░░░░░░]  50%
```

Use 20 blocks, round to the nearest step, and update the bars each time you report.

## The server it runs on

Assume an older 4-core processor with AVX2 (no AVX-512), 32 GB of DDR3 memory and other work
going on. Choose defaults, AI models and background work that stay quick on it. Memory speed is
the limit for an AI model there, so the size of the model file decides how fast it writes. Try a
model on the assistant's own requests before offering it: see `hub/ai_try_test.go`.

## Names: RaidPilot is the hub, Dashboard is the Unraid page

Until December 2026 the hub was called S71 Hub, and the Unraid page inside it RaidPilot. On
screen and in the guides, write **RaidPilot** (or "the hub") and **Dashboard**, without "the"
in front of it. S71 Mail and S71 Panic keep their names.

These old names do real work, so leave them as they are:

- the image and repository `s71-hub`, the container and template name `S71-Hub`, `/config` folders,
  backup names (`s71-hub-….zip`) and the app name inside a backup, so old backups still restore
- the Dashboard app's id `raidpilot`: `/app/raidpilot/`, `ENABLE_RAIDPILOT`, `RAIDPILOT_PORT`,
  `RAIDPILOT_DEMO`, the header `x-requested-with: raidpilot`
- Cloudflare rules, found by the start of their description: `S71 Hub country firewall` and
  `S71 Hub panic` (also in `hub/web/s71-unlock.php`)
- sign-in realms (`S71 Hub calendars and contacts`, `DialDeck on S71 Hub`, `S71 Hub podcasts`):
  apps save passwords under them
- the Samba line `# hook for S71 Hub` and `s71-hub.conf`, headers `X-S71…`, the webhook's
  `"from": "S71 Hub"`, links that start with `s71hub:`
- the Windows app's file `S71Hub.exe`, registry keys, data folder and mutex; the phone app's id
  and its `S71HubApp/` marker
- labels in other projects: **S71 Hub account** in DialDeck, **S71 Hub address** and **S71 Hub key**
  in the S71-Mail container
