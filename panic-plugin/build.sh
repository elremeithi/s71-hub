#!/usr/bin/env bash
# Builds the plugin: panic-plugin/build.sh <output folder>
# It makes s71-panic-<version>-x86_64-1.txz (a Slackware package, as Unraid installs) and
# s71-panic.plg with the package's checksum. The same source gives the same package.
set -euo pipefail
cd "$(dirname "$0")"
out=${1:?usage: build.sh <output folder>}
mkdir -p "$out"; out=$(cd "$out" && pwd)
v=$(tr -d ' \n' < VERSION)
[[ $v =~ ^20[0-9]{2}\.[0-9]{2}\.[0-9]{2}[a-z]?$ ]] || { echo "VERSION must look like 2026.12.24 or 2026.12.24a: Unraid compares it as text"; exit 1; }
repo=${GITHUB_REPOSITORY:-elremeithi/s71-hub}
pkg="s71-panic-$v-x86_64-1.txz"

root=$(mktemp -d); trap 'rm -rf "$root"' EXIT
p=usr/local/emhttp/plugins/s71-panic
mkdir -p "$root/usr/local/sbin" "$root/etc/rc.d" "$root/$p/include"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOFLAGS=-buildvcs=false go build -trimpath -ldflags="-s -w -buildid= -X main.version=$v" -o "$root/usr/local/sbin/s71-panic" .
install -m 755 rc.s71-panic "$root/etc/rc.d/rc.s71-panic"
install -m 644 web/S71Panic.page web/README.md "$root/$p/"
install -m 644 web/action.php "$root/$p/include/"
# the same file the hub's helper installs as s71-unlock
install -m 644 ../hub/web/s71-unlock.php "$root/$p/s71-unlock.php"
chmod 755 "$root/usr/local/sbin/s71-panic"

# Only files, and the plugin's own folders: naming /usr or /etc would set their permissions.
(cd "$root" && { find etc usr -type f; find "$p" -type d; } | LC_ALL=C sort | tar --no-recursion --owner=0 --group=0 --numeric-owner --mode=u=rwX,go=rX \
  --mtime='2026-01-01 00:00Z' --format=ustar -cf - -T -) | xz -9 -T1 > "$out/$pkg"
sha=$(sha256sum "$out/$pkg" | cut -d' ' -f1)
sed -e "s|@VERSION@|$v|g" -e "s|@SHA256@|$sha|g" -e "s|@REPOSITORY@|$repo|g" s71-panic.plg > "$out/s71-panic.plg"
if grep -n '@[A-Z0-9]*@' "$out/s71-panic.plg"; then echo "something wasn't filled in"; exit 1; fi
echo "$out/$pkg"
