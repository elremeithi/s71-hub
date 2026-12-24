#!/usr/bin/env bash
# Tries a built Thunderbird image before it is published: no start without a password, then
# health, sign-in, Thunderbird running as a normal user, and a clean stop.
# Usage: .github/smoke-thunderbird.sh <image>
set -euo pipefail
IMG="$1"; B=http://127.0.0.1:8191; PASS=smoke-test-password; W=$(mktemp -d)
if docker run --rm "$IMG" >"$W/nopass" 2>&1; then echo "::error::it started without a password"; exit 1; fi
grep -q TB_PASSWORD "$W/nopass" || { cat "$W/nopass"; echo "::error::it failed for another reason"; exit 1; }
echo "no password: refused"

docker run -d --name tb --stop-timeout=30 --shm-size=256m -p 8191:8191 -e TB_PASSWORD=$PASS "$IMG" >/dev/null
trap 'echo "--- container log"; docker logs tb 2>&1 | tail -80; docker rm -fv tb >/dev/null' EXIT
for i in $(seq 60); do curl -fs $B/healthz >/dev/null && break; sleep 1; done
curl -fs $B/healthz >/dev/null || { echo "::error::it never answered /healthz"; exit 1; }
curl -fs $B/api/version; echo
[ "$(curl -s -o /dev/null -w '%{http_code}' $B/)" != 200 ] || { echo "::error::the page opens without signing in"; exit 1; }
curl -fs -c "$W/jar" -o /dev/null -d "password=$PASS" $B/signin
curl -fs -b "$W/jar" -o "$W/page" $B/; grep -q s71.js "$W/page" || { echo "::error::the page isn't there after signing in"; exit 1; }
echo "sign-in ok"

sleep 25
docker exec tb bash -c 'grep -laz "^/usr/lib/thunderbird/thunderbird" /proc/[0-9]*/cmdline | head -1 | cut -d/ -f3 | xargs -I{} stat -c "Thunderbird runs as user %u" /proc/{}' | tee "$W/user"
grep -q "user 99" "$W/user" || { echo "::error::Thunderbird isn't running as user 99"; exit 1; }
docker logs tb >"$W/log" 2>&1
if grep -q "Thunderbird stopped after" "$W/log"; then echo "::error::Thunderbird keeps closing"; exit 1; fi
docker stop tb >/dev/null
docker logs tb >"$W/log" 2>&1
grep -q "s71-thunderbird: stopped" "$W/log" || { echo "::error::it didn't stop cleanly"; exit 1; }
if grep -q "didn't close by itself" "$W/log"; then echo "::error::Thunderbird didn't close by itself"; exit 1; fi
echo "clean stop ok"
