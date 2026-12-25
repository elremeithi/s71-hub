#!/usr/bin/env bash
# Starts the published image the way Unraid does (default settings, a password, volumes) and
# checks that it really works: health, sign-in, every app running, the apps answering behind the
# hub, and the Windows app download. Usage: .github/smoke.sh <image>
set -euo pipefail
IMG="$1"; B=http://127.0.0.1:8080; PASS=smoke-test-password
mkdir -p "$RUNNER_TEMP/cfg" "$RUNNER_TEMP/bk" "$RUNNER_TEMP/data"
docker run -d --name hub -p 8080:8080 -p 8186:8186 -e HUB_PASSWORD=$PASS -e TZ=UTC \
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
for path in $(jq -r '.apps[] | select(.enabled and .id != "calendars" and .id != "vaultwarden") | "/app/\(.id)/\(.entry)"' me.json); do
  code=$(curl -s -o /dev/null -w '%{http_code}' -b jar "$B$path")
  echo "  $path -> $code"
  case $code in 2*|3*) ;; *) echo "::error::$path did not answer behind the hub ($code)"; exit 1;; esac
done
api POST /api/calendars/items '{"kind":"calendar","name":"Smoke"}' >/dev/null
pw=$(api POST /api/calendars/devices '{"name":"phone"}' | jq -r .password)
code=$(curl -s -o dav.xml -w '%{http_code}' -u "phone:$pw" -X PROPFIND -H 'Depth: 1' $B/cal/s71/)
[ "$code" = 207 ] && grep -q Smoke dav.xml || { echo "::error::a device can't reach its calendars ($code)"; exit 1; }
echo "Calendars ok"
# Vaultwarden: off until it's on and has an address, which nothing else of the hub answers at.
api PUT /api/services/vaultwarden '{"on":true}' >/dev/null
api PUT /api/vaultwarden '{"address":"https://vault.example.com"}' >/dev/null
vault() { curl -s -H 'Host: vault.example.com' -o vault.txt -w '%{http_code}' "$B$1"; }
for i in $(seq 30); do [ "$(vault /alive)" = 200 ] && break; sleep 1; done
[ "$(vault /alive)" = 200 ] && [ "$(vault /)" = 200 ] && grep -qi '<app-root' vault.txt || { echo "::error::Vaultwarden doesn't answer at its address"; exit 1; }
[ "$(vault /admin)" = 403 ] && [ "$(vault /api/me)" != 200 ] || { echo "::error::Vaultwarden's address is too open"; exit 1; }
api POST /api/backups '{"part":"vaultwarden"}' >/dev/null
for i in $(seq 30); do ls "$RUNNER_TEMP"/bk/s71-hub-vaultwarden-*.zip >/dev/null 2>&1 && break; sleep 1; done
unzip -l "$RUNNER_TEMP"/bk/s71-hub-vaultwarden-*.zip | grep -q vaultwarden/db.sqlite3 || { echo "::error::no backup of the vault"; exit 1; }
[ "$(stat -c %u:%g "$RUNNER_TEMP/cfg/vaultwarden/db.sqlite3")" = 99:100 ] || { echo "::error::the vault's files belong to somebody else"; exit 1; }
echo "Vaultwarden ok: $(curl -s -H 'Host: vault.example.com' $B/api/config | jq -c '[.version,.server.name]')"
# Drop: its port is closed until it's on. Then a guest adds a file, which belongs to PUID:PGID.
G=http://127.0.0.1:8186
! curl -s -m 5 -o /dev/null $G/ || { echo "::error::the guests' port answers while Drop is off"; exit 1; }
mkdir -m 777 "$RUNNER_TEMP/data/Guests"
api PUT /api/services/drop '{"on":true}' >/dev/null
api PUT /api/drop/address '{"address":"https://share.example.com"}' >/dev/null
key=$(api POST /api/drop/links "{\"folder\":\"Guests\",\"look\":true,\"add\":true,\"ends\":\"$(date -u -d '+3 days' +%F)\",\"maxBytes\":1073741824,\"maxFile\":1073741824}" | jq -r '.links[0].url' | sed 's/.*#//')
L=$G/g/${key:0:8}
guest() { curl -fs -b guest.jar -c guest.jar -H 'X-Drop: 1' -X "$1" "$L$2" -d "$3"; }
guest POST /open "{\"key\":\"${key:8}\",\"name\":\"Sam\"}" >/dev/null
up=$(guest POST /add '{"name":"hello.txt","size":5}' | jq -r .id)
guest PUT "/add/$up?at=0" hello >/dev/null
[ "$(stat -c %u:%g "$RUNNER_TEMP/data/Guests/hello.txt")" = 99:100 ] || { echo "::error::a guest's file belongs to $(stat -c %u:%g "$RUNNER_TEMP/data/Guests/hello.txt")"; exit 1; }
[ "$(curl -s -o /dev/null -w '%{http_code}' -b jar $G/api/me)" = 404 ] || { echo "::error::the hub answers on the guests' port"; exit 1; }
echo "Drop ok"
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
