#!/usr/bin/env bash
# Starts the published image the way Unraid does (default settings, a password, volumes) and
# checks that it really works: health, sign-in, every app running, the apps answering behind the
# hub, and the Windows app download. Usage: .github/smoke.sh <image>
set -euo pipefail
IMG="$1"; B=http://127.0.0.1:8080; PASS=smoke-test-password
mkdir -p "$RUNNER_TEMP/cfg" "$RUNNER_TEMP/bk" "$RUNNER_TEMP/data"
docker run -d --name hub -p 8080:8080 -e HUB_PASSWORD=$PASS -e TZ=UTC \
  -v "$RUNNER_TEMP/cfg:/config" -v "$RUNNER_TEMP/bk:/backups" -v "$RUNNER_TEMP/data:/data/shelf" "$IMG"
trap 'echo "--- container log"; docker logs hub 2>&1 | tail -80' EXIT
for i in $(seq 60); do curl -fs $B/healthz >/dev/null && break; sleep 1; done
curl -fs $B/healthz >/dev/null || { echo "::error::the hub never answered /healthz"; exit 1; }
echo "healthz ok after ${i}s"

curl -fs -c jar -H 'X-S71: 1' -H 'Content-Type: application/json' -d "{\"user\":\"admin\",\"password\":\"$PASS\"}" $B/api/login >/dev/null
echo "sign-in ok"
api() { curl -fs -b jar -H 'X-S71: 1' -H 'Content-Type: application/json' -X "$1" "$B$2" ${3:+-d "$3"}; }
api PUT /api/services/calendars '{"on":true}' >/dev/null   # off until switched on
sleep 20   # let every app start (and crash, if one would)
curl -fs -b jar $B/api/me > me.json
jq -r '"version " + .version' me.json
jq -r '.apps[] | "  \(.id): \(.state) (restarts \(.restarts))"' me.json
bad=$(jq -r '[.apps[] | select(.enabled and (.state != "running" or .restarts > 0)) | .id] | join(" ")' me.json)
[ -z "$bad" ] || { echo "::error::apps not running cleanly: $bad"; exit 1; }

# each app at the page the hub's menu opens (/app/<id>/<entry>); calendars has no page, see below
for path in $(jq -r '.apps[] | select(.enabled and .id != "calendars") | "/app/\(.id)/\(.entry)"' me.json); do
  code=$(curl -s -o /dev/null -w '%{http_code}' -b jar "$B$path")
  echo "  $path -> $code"
  case $code in 2*|3*) ;; *) echo "::error::$path did not answer behind the hub ($code)"; exit 1;; esac
done
api POST /api/calendars/items '{"kind":"calendar","name":"Smoke"}' >/dev/null
pw=$(api POST /api/calendars/devices '{"name":"phone"}' | jq -r .password)
code=$(curl -s -o dav.xml -w '%{http_code}' -u "phone:$pw" -X PROPFIND -H 'Depth: 1' $B/cal/s71/)
[ "$code" = 207 ] && grep -q Smoke dav.xml || { echo "::error::a device can't reach its calendars ($code)"; exit 1; }
echo "Calendars ok"
code=$(curl -s -o win.exe -w '%{http_code}' -b jar $B/api/clip/download/windows)
[ "$code" = 200 ] && [ "$(head -c2 win.exe)" = MZ ] || { echo "::error::Windows app download failed ($code)"; exit 1; }
echo "Windows app download ok ($(stat -c %s win.exe) bytes)"
n=$(curl -fs -b jar "$B/api/logs?src=hub" | jq '.entries | length')
[ "$n" -gt 0 ] || { echo "::error::the Logs page has no hub entries"; exit 1; }
curl -fs -b jar -o bundle.zip $B/api/logs/bundle && [ "$(head -c2 bundle.zip)" = PK ] || { echo "::error::troubleshooting bundle failed"; exit 1; }
unzip -l bundle.zip | tail -n +4 | head -20
! unzip -p bundle.zip | grep -q "$PASS" || { echo "::error::the bundle shows the hub password"; exit 1; }
echo "Logs ok ($n hub entries, bundle $(stat -c %s bundle.zip) bytes, no password in it)"
echo "SMOKE TEST PASSED"
