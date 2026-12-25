#!/usr/bin/env bash
# Tries links, windows, files, typing, touch and staying signed in on a built image, with a stand-in
# for the mail site: world.py answers for Fastmail's names, on an address of the internet that this
# machine takes for itself meanwhile. (Not on a Docker network: the container counts its own network
# as home, and refuses to go there.) Nothing here talks to Fastmail.
# Needs Docker, sudo, openssl, Python, Node and Playwright (or playwright-core and CHROME).
# Usage: fastmail/test/run.sh <image>
set -euo pipefail
IMG="$1"; T=$(cd "$(dirname "$0")" && pwd); W=$(mktemp -d); PASS=stand-in-password; NET=93.184.215.14
mkdir "$W/tls" "$W/config" "$W/files"; : >"$W/log"
"$T/certs.sh" "$W/tls" "$T/../defaults/policies.json"
end() {
  echo "--- container log"; docker logs fm-try 2>&1 | grep -v "^20" | tail -60
  docker rm -fv fm-try >/dev/null || true
  sudo pkill -f "$T/world.py" || true
  sudo ip addr del $NET/32 dev lo || true
}
trap end EXIT
sudo ip addr add $NET/32 dev lo
sudo python3 "$T/world.py" "$W/log" "$W/tls" $NET >"$W/world" 2>&1 &
for _ in $(seq 60); do grep -q "world ready" "$W/world" && break; sleep 0.5; done
grep -q "world ready" "$W/world" || { cat "$W/world"; exit 1; }

read -ra RIGHTS <<<"$(sed -n 's|.*<ExtraParams>\(.*\)</ExtraParams>.*|\1|p' "$T/../s71-fastmail.xml")"
docker run -d --name fm-try "${RIGHTS[@]}" --dns $NET -p 8193:8193 -e FM_PASSWORD=$PASS -e FM_FILE_TRANSFER=yes \
  -v "$W/config:/config" -v "$W/files:/files" -v "$W/tls/ca.pem:/test/ca.pem:ro" \
  -v "$W/tls/policies.json:/usr/lib/firefox-esr/distribution/policies.json:ro" "$IMG" >/dev/null
up() { for _ in $(seq 60); do curl -fs http://127.0.0.1:8193/healthz >/dev/null && break; sleep 1; done; sleep 8; }
up
node "$T/page.js" use http://127.0.0.1:8193 $PASS "$W/log" "$W/files"
echo "--- killed, and started again"
docker kill fm-try >/dev/null; docker start fm-try >/dev/null; up
node "$T/page.js" again http://127.0.0.1:8193 $PASS "$W/log" "$W/files"
