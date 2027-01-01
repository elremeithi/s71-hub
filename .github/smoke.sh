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

# Migration: exercise the embedded worker through the actual image's owner HTTPS
# proxy boundary. Every byte stays in generated loopback fixtures and private
# tmpfs, without passing live URLs or credentials. Fail before moving latest.
migration_api() {
  curl --max-time 40 -fs -b jar -H 'X-S71: 1' -H 'Content-Type: application/json' \
    -H 'X-Forwarded-Proto: https' -H 'Origin: https://127.0.0.1:8080' \
    -X "$1" "$B/api/migration/$2" ${3:+-d "$3"}
}
migration_api GET status | jq -e '.embedded and (.live == false) and .mode == "synthetic-only"' >/dev/null
migration_preview=$(migration_api POST preview '{}')
echo "$migration_preview" | jq -e '.ok and .view.files == 3 and .view.identical == 1 and (.view.excluded_roots["nonlocal-mount"] == 2) and (.view.conflicts | length == 1)' >/dev/null
migration_token=$(echo "$migration_preview" | jq -r '.view.preview_token')
migration_review=$(echo "$migration_preview" | jq -c '{confirm:.view.preview_token,id:.view.conflicts[0].id,decision:"keep-both",suffix:.view.conflicts[0].suggested_suffix}')
migration_api POST review "$migration_review" | jq -e '.ok and .view.conflicts[0].decision == "keep-both"' >/dev/null
migration_verify=$(jq -nc --arg token "$migration_token" '{confirm:$token}')
migration_api POST verify "$migration_verify" | jq -e '.verified and .copied == 2 and .identical == 1' >/dev/null
migration_api POST verify "$migration_verify" | jq -e '.verified and (.copied // 0) == 0' >/dev/null
migration_api POST reset '{}' | jq -e '.ok' >/dev/null
echo "Embedded Nextcloud migration fixture ok; production transfer disabled"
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
# Documents: a scanned bill in English and Arabic is read, and found by words of both.
api PUT /api/documents/settings '{"folder":"Papers"}' >/dev/null
curl -fs -b jar -H 'X-S71: 1' --data-binary @hub/testdata/documents/scan.pdf "$B/api/documents?name=IMG_1.pdf" >/dev/null
for i in $(seq 60); do [ "$(api GET /api/documents | jq -r '.documents[0].state')" = "" ] || break; sleep 1; done
api GET /api/documents | jq -c '[.ready, .problem, (.documents[] | .state, .error, .title, .kind, .until, .amount, .thumb)]'
[ "$(api GET /api/documents | jq -r '.documents[0] | .kind + " " + .until + " " + .amount')" = "bill 2026-12-24 AED 758.75" ] || { echo "::error::Documents misread the bill"; exit 1; }
for q in 'total%20amount%20due' '%D8%A7%D9%84%D9%83%D9%87%D8%B1%D8%A8%D8%A7%D8%A1' 2045118776; do
  [ "$(api GET "/api/documents/find?q=$q" | jq '.found | length')" = 1 ] || { echo "::error::Documents doesn't find $q"; exit 1; }
done
[ "$(stat -c %u:%g "$RUNNER_TEMP"/data/Papers/*/IMG_1.pdf)" = 99:100 ] || { echo "::error::the document belongs to somebody else"; exit 1; }
echo "Documents ok (read in ${i}s)"
# Home network: the line is watched, and its speed is measured with the real thing. That can be busy or away: only a warning.
api PUT /api/homenet/settings '{"speedMost":25}' >/dev/null
api POST /api/homenet/speed '{}' >/dev/null
for i in $(seq 60); do [ "$(api GET /api/homenet/speed | jq .measuring)" = null ] && break; sleep 1; done
api GET /api/homenet | jq -c '[.line.up, .line.ms, .speeds]'
api GET /api/homenet | jq -e '.line.up and .speeds[0].down > 1 and .speeds[0].up > 1' >/dev/null || echo "::warning::Home network couldn't measure the line"
echo "Home network ok"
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
