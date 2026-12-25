#!/usr/bin/env bash
# Tries a built S71-Browser image before it is published. It proves the two promises, with real
# attempts: a browser that has been taken over can't reach the home network, and nothing of a
# session is left when it ends. Usage: .github/smoke-browser.sh <image>
#
# The internet and the home network are a container of their own (browser/test/world.py), which
# the browser's container has as its router. Nothing changes on the machine this runs on.
set -euo pipefail
IMG="$1"; B=http://127.0.0.1:8192; PASS=smoke-test-password; W=$(mktemp -d); T=$(cd "$(dirname "$0")/../browser/test" && pwd)
PY=python:3-alpine
# The options from the Unraid template, so that this tries what people run.
read -ra OPTS <<<"$(sed -n 's:.*<ExtraParams>\(.*\)</ExtraParams>.*:\1:p' "$T/../s71-browser.xml")"
[ ${#OPTS[@]} -gt 10 ] || { echo "::error::no options in the template"; exit 1; }
fail() { echo "::error::$*"; exit 1; }
trap 'code=$?; [ $code = 0 ] || { echo "--- container log"; docker logs ib 2>&1 | tail -60; echo "--- the world"; tail -40 "$W/world/log" 2>/dev/null; }; docker rm -fv ib ib-net ib-world >/dev/null 2>&1 || true' EXIT

# ---- it doesn't start where its protection wouldn't hold
refuses() { # refuses <what it must say> <docker options…>
  local say=$1; shift
  if timeout 60 docker run --rm "$@" "$IMG" >"$W/out" 2>&1; then cat "$W/out"; fail "it started, though: $say"; fi
  grep -q "$say" "$W/out" || { cat "$W/out"; fail "it failed for another reason than: $say"; }
  echo "refused: $say"
}
P=(-e IB_PASSWORD=$PASS)
refuses IB_PASSWORD "${OPTS[@]}"
refuses "rights it mustn't have" "${P[@]}" "${OPTS[@]}" --cap-add=NET_ADMIN
refuses "rights it mustn't have" "${P[@]}" --privileged
refuses "own network" "${P[@]}" "${OPTS[@]}" --network=host
refuses "read-only" "${P[@]}" --cap-drop=ALL
refuses "isn't in memory" "${P[@]}" --read-only --tmpfs /tmp

# ---- the world: 93.184.215.14 and 151.101.1.6 are the internet, 192.168.50.1 is home
mkdir "$W/world" "$W/downloads"; chmod 777 "$W/downloads"
docker run -d --name ib-world --cap-add=NET_ADMIN -v "$T:/t:ro" -v "$W/world:/w" $PY sh -c '
  for a in 93.184.215.14 93.184.215.99 151.101.1.6 192.168.50.1 169.254.169.254 100.64.0.1; do ip addr add $a/32 dev lo; done
  exec python3 /t/world.py /w/log /t/page.html' >/dev/null
WORLD=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' ib-world)
docker run -d --name ib-net --cap-add=NET_ADMIN --dns "$WORLD" -p 8192:8192 $PY sh -c "ip route replace default via $WORLD; exec sleep 3600" >/dev/null
run() { docker run -d --name ib --network=container:ib-net "${OPTS[@]}" "${P[@]}" -e PUID="$(id -u)" -e PGID="$(id -g)" -v "$W/downloads:/keep/downloads" "$@" "$IMG" >/dev/null
  for _ in $(seq 60); do curl -fs $B/healthz >/dev/null && return; sleep 1; done; fail "it never answered /healthz"; }
run
curl -fs $B/api/version; echo

# ---- nothing without signing in
curl -fs -o "$W/form" $B/; grep -q 'type="password"' "$W/form" || fail "no sign-in form"
for f in pages/session.js pages/start.js index.html js/Client.js api/sessions; do
  c=$(curl -s -o /dev/null -w '%{http_code}' $B/$f); [ "$c" = 401 ] || fail "/$f answered $c without signing in"
done
c=$(curl -s -o /dev/null -w '%{http_code}' -H 'Authorization: Bearer wrong-password' -d '{"url":""}' $B/api/sessions); [ "$c" = 403 ] || fail "a wrong password answered $c"
echo "signed out: only the form"

api() { curl -fs -H "Authorization: Bearer $PASS" "$@"; }
begin() { ID=$(api -d "{\"url\":\"$1\"}" $B/api/sessions | sed -n 's/.*"id":"\([0-9a-f]*\)".*/\1/p'); [ ${#ID} = 24 ] || fail "no session"; }
log() { cat "$W/world/log"; }
until_log() { for _ in $(seq 60); do log | grep -q "$1" && return; sleep 1; done; fail "the browser never asked for: $1"; }
as() { docker exec -i -e WORLD="$WORLD" --user "$1" ib "${@:2}"; }

# ---- a real page in the real browser, which tries to reach the home network
begin http://good.example.com/
until_log "good.example.com /again cookie=marker"
if log | grep -E "^HTTP (192\.168\.|10\.|172\.|169\.254|100\.64|127\.)"; then fail "the page reached the home network"; fi
log | grep -q "public.example.org /ok" || fail "the page didn't reach another site, so its other tries prove nothing"
echo "a page reaches the internet and nothing at home"

# ---- the same with the browser taken over, and first without the jail: there it must work
as 7121:7101 python3 - own <"$T/hostile.py" | tee "$W/open"
for t in "tcp home" "tcp metadata" "udp dns" "tcp internet, past the check"; do grep -q "$t: OPEN" "$W/open" || fail "without the jail, $t doesn't work either: this test proves nothing"; done
as 7121:7101 /opt/s71/browser jail python3 - <"$T/hostile.py" | tee "$W/jail"
grep -vE "^[a-z]" "$W/jail" | grep OPEN | grep -vE "^  (good\.example\.com 80|rebind try 1): OPEN" && fail "a way out of the jail"
grep -q "good.example.com 80: OPEN" "$W/jail" || fail "the way out doesn't work at all"
grep -q "rebind try 1: OPEN" "$W/jail" || fail "the name that changes its answer didn't answer"
[ "$(grep -c blocked "$W/jail")" -ge 50 ] || fail "the tries didn't all run"
docker exec ib bash -c '
  for p in /proc/[0-9]*; do
    u=$(awk "/^Uid:/{print \$2}" $p/status 2>/dev/null) || continue
    case $u in 711*|712*) awk -v p=$p "/^Seccomp:/{if (\$2 != 2) {print p, \"has no filter\"; exit 1}}" $p/status || exit 1; n=$((n+1));; esac
  done; echo "$n programs, all in the jail"; [ $n -gt 4 ]' || fail "a program of the session isn't in the jail"
if docker exec ib cat /proc/net/tcp /proc/net/tcp6 /proc/net/udp /proc/net/udp6 2>/dev/null | awk '$8 ~ /^71[12][0-9]$/' | grep .; then fail "a program of the session has a network connection"; fi
# Firefox's own protection of its page processes is a second filter on top.
docker exec ib bash -c 'for p in /proc/[0-9]*; do grep -q "^Uid:.7121" $p/status 2>/dev/null && awk "/^Seccomp_filters/{print \$2}" $p/status; done | sort -n | tail -1' >"$W/filters"
echo "most filters on one program: $(cat "$W/filters")"
[ "$(cat "$W/filters")" -ge 3 ] || fail "Firefox's own sandbox is off"

# ---- the end of a session, with things left behind on purpose
state() { docker exec ib bash -c '
  echo "files: $(find /session /tmp /run /dev/shm /dev/mqueue -mindepth 1 \( -user 7111 -o -user 7121 -o -name "*S71MARKER*" \) 2>/dev/null | wc -l)"
  n=0; for p in /proc/[0-9]*; do grep -qE "^Uid:.(7111|7121)" $p/status 2>/dev/null && ! grep -q "^State:.Z" $p/status && n=$((n+1)); done; echo "programs: $n"
  echo "shared memory: $(tail -n +2 /proc/sysvipc/shm | grep -cE " (7111|7121) ")"
  echo "sessions: $(ls -A /session | wc -l)"'; }
as 7121:7101 /opt/s71/browser jail python3 - browser <"$T/leave.py"
as 7111:7110 /opt/s71/browser jail -screen python3 - screen <"$T/leave.py"
state | tee "$W/before"
grep -qE "files: [1-9]" "$W/before" && grep -qE "programs: [1-9]" "$W/before" && grep -qE "shared memory: [1-9]" "$W/before" || fail "nothing was left behind, so the next step proves nothing"
api -X DELETE $B/api/sessions/$ID; echo
state | tee "$W/after"
[ "$(grep -c ': 0$' "$W/after")" = 4 ] || fail "something of the session stayed"
echo "wiped"

# ---- the next one knows nothing of it, and a download lands in the folder, not to be run
docker exec ib-world sh -c ': >/w/log'
begin http://good.example.com/
until_log "good.example.com / cookie=None"
api -X DELETE $B/api/sessions/$ID >/dev/null
begin http://good.example.com/file
for _ in $(seq 45); do [ -f "$W/downloads/report.pdf.exe" ] && break; sleep 1; done
stat -c '%n %a %u %s' "$W/downloads/report.pdf.exe" || fail "the download didn't arrive"
[ "$(stat -c %a:%u "$W/downloads/report.pdf.exe")" = "664:$(id -u)" ] || fail "the download has the wrong rights"
api -X DELETE $B/api/sessions/$ID >/dev/null

# ---- on a phone: mobile pages, touch, the keyboard. It needs Node, and Playwright with a Chrome (CHROME)
if [ -n "${CHROME:-}" ]; then node "$T/phone.js" $B $PASS "$W/world/log" || fail "it doesn't work as a phone's browser"; else echo "not tried as a phone: CHROME isn't set"; fi

# ---- the limit, the health check and the stop
begin ""; begin ""
c=$(curl -s -o "$W/full" -w '%{http_code}' -H "Authorization: Bearer $PASS" -d '{"url":""}' $B/api/sessions); [ "$c" = 409 ] || fail "a third session answered $c"
docker exec ib /opt/s71/browser check || fail "the health check fails"
docker stats --no-stream --format 'memory with two empty sessions: {{.MemUsage}}' ib
docker stop ib >/dev/null
docker logs ib >"$W/log" 2>&1; grep -q "s71-browser: .*stopped" "$W/log" || fail "it didn't stop cleanly"
[ "$(docker inspect -f '{{.State.ExitCode}}' ib)" = 0 ] || fail "it stopped with an error"
if grep -q "example" <(grep -v refused "$W/log"); then fail "the log names the pages that were open"; fi
docker rm -v ib >/dev/null; echo "clean stop ok"

run -e IB_IDLE=1
begin ""; sleep 40; [ "$(api $B/api/sessions | grep -c "$ID")" = 1 ] || fail "an unused session closed too early"
for _ in $(seq 60); do api $B/api/sessions | grep -q "$ID" || break; sleep 1; done
if api $B/api/sessions | grep -q "$ID"; then fail "an unused session doesn't close"; fi
echo "an unused session closes by itself"
