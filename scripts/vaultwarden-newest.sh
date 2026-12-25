#!/usr/bin/env bash
# Says which Vaultwarden to try next, for .github/workflows/vaultwarden-update.yml. Needs gh and docker.
#
#   vaultwarden-newest.sh              the newest release, if it's newer than the one in the Dockerfile
#   vaultwarden-newest.sh rehearse     the one in the Dockerfile, after the release before it
#
# Prints image=, before= and version=, or nothing when there's nothing to do.
set -euo pipefail
cd "$(dirname "$0")/.."
now=$(sed -n 's/^FROM \(vaultwarden\/server:[^ ]*\) AS vaultwarden$/\1/p' Dockerfile)
have=${now#*:}; have=${have%%-alpine*}
say() { echo "$*" >&2; }
[[ $have =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { say "no version in the Dockerfile: $now"; exit 1; }
image() { # <version>: with its checksum, so that what was tried is what's published
  local sum; sum=$(docker buildx imagetools inspect "vaultwarden/server:$1-alpine" --format '{{.Manifest.Digest}}')
  [[ $sum =~ ^sha256:[0-9a-f]{64}$ ]] || { say "no checksum for $1: $sum"; exit 1; }
  echo "vaultwarden/server:$1-alpine@$sum"
}
newer() { [ "$1" != "$2" ] && [ "$(printf '%s\n%s\n' "$1" "$2" | sort -V | tail -1)" = "$1" ]; }

# Finished releases that have been out for a day: a mistake in one is often put right within hours.
old=$(date -u -d '1 day ago' +%Y-%m-%dT%H:%M:%SZ)
all=$(gh api 'repos/dani-garcia/vaultwarden/releases?per_page=30' --jq ".[] | select(.draft or .prerelease | not) | select(.published_at < \"$old\") | .tag_name" | grep -E '^[0-9]+\.[0-9]+\.[0-9]+$' | sort -V)

if [ "${1:-}" = rehearse ]; then
  before=$(while read -r v; do if newer "$have" "$v"; then echo "$v"; fi; done <<< "$all" | tail -1)
  [ -n "$before" ] || { say "no release before $have"; exit 1; }
  new=$have; from=$(image "$before"); to=$now
else
  new=$(tail -1 <<< "$all")
  if ! newer "$new" "$have"; then say "Vaultwarden $have is the newest"; exit 0; fi
  if [ "${new%%.*}" != "${have%%.*}" ]; then
    echo "::warning title=Vaultwarden::$new is out. The first number changed, so a person has to look at what's different." >&2; exit 0
  fi
  from=$now; to=$(image "$new")
fi
say "from $from to $to"
printf 'version=%s\nimage=%s\nbefore=%s\n' "$new" "$to" "$from"
