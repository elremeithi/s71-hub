# S71 Hub: notes for changes

## Never give page parts names that ad blockers hide

Brave Shields, uBlock Origin and AdBlock hide elements whose class or id looks like an ad, on
every site, a moment after the page draws. ArrDeck's header was named `ad-top` and vanished
that way. In the hub, every app and the desktop client, never use names such as:

- `ad`, `ads`, `adv`, anything starting with `ad-`, `ad_`, `ads-` or `adSomething`, or ending in `-ad` / `-ads`
- anything containing `advert`, `sponsor`, `adsense`, `adslot`, `adunit`, `adbox`, `adbanner`
- `banner`, `promo` and their `-…` variants, ad sizes like `300x250` / `728x90`

`hub/adblock_names_test.go` checks every page, style and script in the repository and fails
the build on such a name. Don't weaken it; rename the page part instead.
