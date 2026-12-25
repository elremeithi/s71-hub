#!/usr/bin/env bash
# Tries links, windows, files, typing, touch and staying signed in on a built image, with a stand-in
# for the mail site: a network of its own, where Fastmail's names lead to world.py. Nothing here
# talks to Fastmail. Needs Docker, openssl, Node and Playwright (or playwright-core and CHROME).
# Usage: fastmail/test/run.sh <image>
set -euo pipefail
IMG="$1"; T=$(cd "$(dirname "$0")" && pwd); W=$(mktemp -d); PASS=stand-in-password
mkdir "$W/tls" "$W/log" "$W/config" "$W/files"; : >"$W/log/world"
"$T/certs.sh" "$W/tls" "$T/../defaults/policies.json"
trap 'echo "--- container log"; docker logs fm-try 2>&1 | tail -60; docker rm -fv fm-try fm-world >/dev/null 2>&1 || true; docker network rm fm-test >/dev/null || true' EXIT
docker network create --subnet 93.184.215.0/24 fm-test >/dev/null
docker run -d --name fm-world --network fm-test --ip 93.184.215.14 -v "$T:/t:ro" -v "$W/tls:/tls:ro" -v "$W/log:/log" python:3-slim python /t/world.py /log/world /tls >/dev/null
for _ in $(seq 60); do docker logs fm-world 2>&1 | grep -q "world ready" && break; sleep 0.5; done

read -ra RIGHTS <<<"$(sed -n 's|.*<ExtraParams>\(.*\)</ExtraParams>.*|\1|p' "$T/../s71-fastmail.xml")"
docker run -d --name fm-try "${RIGHTS[@]}" --network fm-test --dns 93.184.215.14 -p 8193:8193 -e FM_PASSWORD=$PASS -e FM_FILE_TRANSFER=yes \
  -v "$W/config:/config" -v "$W/files:/files" -v "$W/tls/ca.pem:/test/ca.pem:ro" \
  -v "$W/tls/policies.json:/usr/lib/firefox-esr/distribution/policies.json:ro" "$IMG" >/dev/null
up() { for _ in $(seq 60); do curl -fs http://127.0.0.1:8193/healthz >/dev/null && break; sleep 1; done; sleep 8; }
up
node "$T/page.js" use http://127.0.0.1:8193 $PASS "$W/log/world" "$W/files"
echo "--- killed, and started again"
docker kill fm-try >/dev/null; docker start fm-try >/dev/null; up
node "$T/page.js" again http://127.0.0.1:8193 $PASS "$W/log/world" "$W/files"
