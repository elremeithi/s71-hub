#!/usr/bin/env bash
# Tries a built Fastmail image before it is published: no start without a password, then health,
# sign-in, the browser running as a normal user with no network but its way out, and a clean stop.
# Fastmail itself isn't asked: its name leads nowhere here.
# Usage: .github/smoke-fastmail.sh <image>
set -euo pipefail
IMG="$1"; B=http://127.0.0.1:8193; PASS=smoke-test-password; W=$(mktemp -d)
if docker run --rm "$IMG" >"$W/nopass" 2>&1; then echo "::error::it started without a password"; exit 1; fi
grep -q FM_PASSWORD "$W/nopass" || { cat "$W/nopass"; echo "::error::it failed for another reason"; exit 1; }
echo "no password: refused"

# The rights the template gives it, and no others.
read -ra RIGHTS <<<"$(sed -n 's|.*<ExtraParams>\(.*\)</ExtraParams>.*|\1|p' "$(dirname "$0")/../fastmail/s71-fastmail.xml")"
docker run -d --name fm "${RIGHTS[@]}" --add-host app.fastmail.com:192.0.2.1 -p 8193:8193 -e FM_PASSWORD=$PASS "$IMG" >/dev/null
trap 'echo "--- container log"; docker logs fm 2>&1 | tail -80; docker rm -fv fm >/dev/null' EXIT
for i in $(seq 60); do curl -fs $B/healthz >/dev/null && break; sleep 1; done
curl -fs $B/healthz >/dev/null || { echo "::error::it never answered /healthz"; exit 1; }
curl -fs $B/api/version; echo
# Signed out, / is only the sign-in form, and nothing behind it is served.
curl -fs -o "$W/form" $B/
grep -q 'type="password"' "$W/form" || { echo "::error::no sign-in form"; exit 1; }
if grep -qE 's71\.js|Client\.js' "$W/form"; then echo "::error::the page opens without signing in"; exit 1; fi
for f in index.html s71.js app.js js/Client.js connect.html; do
  c=$(curl -s -o /dev/null -w '%{http_code}' $B/$f)
  [ "$c" = 401 ] || { echo "::error::/$f answered $c without signing in"; exit 1; }
done
c=$(curl -s -o /dev/null -w '%{http_code}' -H 'Connection: Upgrade' -H 'Upgrade: websocket' -H 'Sec-WebSocket-Version: 13' -H 'Sec-WebSocket-Key: dGVzdHRlc3R0ZXN0dGVzdA==' $B/)
[ "$c" = 401 ] || { echo "::error::a connection to the screen answered $c without signing in"; exit 1; }
curl -s -o "$W/wrong" -w '%{http_code}' -d "password=wrong-password" $B/signin | grep -q 403 || { echo "::error::a wrong password wasn't refused"; exit 1; }
echo "signed out: only the form"
curl -fs -c "$W/jar" -o /dev/null -d "password=$PASS" $B/signin
curl -fs -b "$W/jar" -o "$W/page" $B/; grep -q s71.js "$W/page" || { echo "::error::the page isn't there after signing in"; exit 1; }
echo "sign-in ok"

sleep 20
# Every process of the browser: a normal user, no rights, and the kernel's block on the network.
docker exec fm bash -c '
  for p in $(grep -laz "^/usr/lib/firefox-esr/" /proc/[0-9]*/cmdline | cut -d/ -f3); do
    awk "/^Uid|^CapEff|^NoNewPrivs|^Seccomp:/ {printf \"%s%s \", \$1, \$2}" /proc/$p/status 2>/dev/null; echo
  done' | sort | uniq -c | tee "$W/procs"
grep -q "Uid:99 " "$W/procs" || { echo "::error::the browser isn't running as user 99"; exit 1; }
if grep -vq "Uid:99 CapEff:0000000000000000 NoNewPrivs:1 Seccomp:2" "$W/procs"; then echo "::error::a part of the browser has more rights than it should"; exit 1; fi
docker exec fm setpriv --reuid 99 --regid 100 --clear-groups --no-new-privs /opt/s71/gate jail -screen /opt/s71/gate jail-test || { echo "::error::the block on the network doesn't hold"; exit 1; }
echo "no network of its own: ok"

# Its way out leads to Fastmail's names only, and never to an address at home, whatever a name says.
cat >"$W/out.py" <<'P'
import socket, sys
def ask(name, port):
    s = socket.socket(socket.AF_UNIX); s.settimeout(20); s.connect("/run/s71/net/out.sock")
    s.sendall(b"\5\1\0"); s.recv(2)
    s.sendall(b"\5\1\0\3" + bytes([len(name)]) + name.encode() + port.to_bytes(2, "big"))
    return s.recv(10)[1]
bad = [n for n in (("example.com", 443), ("app.fastmail.com.example.com", 443), ("127.0.0.1", 8193), ("192.168.1.1", 443), ("app.fastmail.com", 80), ("home.fastmail.com", 443)) if ask(*n) == 0]
print("let out:", bad); sys.exit(1 if bad else 0)
P
docker exec fm bash -c 'echo "192.168.1.1 home.fastmail.com" >> /etc/hosts'
docker exec -i fm python3 - <"$W/out.py" || { echo "::error::the way out leads to more than Fastmail"; exit 1; }
echo "way out: Fastmail only"

docker logs fm >"$W/log" 2>&1
if grep -q "the browser stopped after" "$W/log"; then echo "::error::the browser keeps closing"; exit 1; fi
# Killed, it comes back.
docker exec fm bash -c 'kill -9 $(cat /run/s71/screen/browser.pid)'; sleep 8
docker exec fm bash -c 'kill -0 $(cat /run/s71/screen/browser.pid)' || { echo "::error::the browser didn't come back"; exit 1; }
echo "back after a crash: ok"
sleep 5
docker stop fm >/dev/null
docker logs fm >"$W/log" 2>&1
grep -q "s71-fastmail: stopped" "$W/log" || { echo "::error::it didn't stop cleanly"; exit 1; }
if grep -q "didn't close by itself" "$W/log"; then echo "::error::the browser didn't close by itself"; exit 1; fi
echo "clean stop ok"
