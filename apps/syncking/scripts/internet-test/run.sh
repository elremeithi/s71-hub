#!/usr/bin/env bash
# End-to-end test: two Syncking devices in different homes, each behind its own
# NAT router and firewall, syncing over a simulated internet through a public
# tracker/relay server. Needs Linux, root (network namespaces), iproute2, curl, python3.
#
#   sudo scripts/internet-test/run.sh
set -uo pipefail
SP=$(cd "$(dirname "$0")" && pwd)
ROOT=$(cd "$SP/../.." && pwd)
BIN=$ROOT/bin
W=${WORKDIR:-/tmp/syncking-internet-test}
(cd "$ROOT" && CGO_ENABLED=0 go build -o bin/ ./cmd/...) || exit 1
x() { ip netns exec "$@"; }
noproxy() { env -u HTTP_PROXY -u HTTPS_PROXY -u http_proxy -u https_proxy -u ALL_PROXY -u all_proxy "$@"; }
api() { local h=$1 m=$2 p=$3; shift 3; x "$h" curl -s -m 10 --noproxy '*' -H 'X-Syncking: 1' -H 'Content-Type: application/json' -X "$m" "http://127.0.0.1:8888/api/$p" "$@"; }
js() { python3 -c "import sys,json; d=json.load(sys.stdin); print($1)"; }
ok() { echo "  PASS  $*"; }
bad() { echo "  FAIL  $*"; FAILED=1; }
FAILED=0
waitfor() { # seconds description command...
  local t=$1 d=$2; shift 2; local s=$SECONDS
  until "$@" >/dev/null 2>&1; do
    if (( SECONDS - s > t )); then bad "$d (timeout ${t}s)"; return 1; fi
    sleep 1
  done
  ok "$d ($((SECONDS - s))s)"
}
tree_sum() { [ -d "$1" ] || { echo "missing-$RANDOM"; return; }; (cd "$1" && find . -path ./.syncking -prune -o -type f -print0 | sort -z | xargs -0 sha256sum | sha256sum | cut -c1-16); }
same_tree() { [ "$(tree_sum "$1")" = "$(tree_sum "$2")" ]; }

start_agents() {
  for h in homeA homeB; do
    x $h bash -c "$(declare -f); noproxy $BIN/syncking -home $W/$h-cfg -gui 127.0.0.1:8888 -headless" >> $W/$h.log 2>&1 &
  done
  for h in homeA homeB; do
    for _ in $(seq 30); do api $h GET status >/dev/null && break; sleep 0.3; done
  done
}
stop_agents() { pkill -f "$W/home[AB]-cfg" || true; sleep 1; }
via() { api homeA GET peers | js "d[0]['via']+' '+d[0]['addr'] if d else 'none'"; }

pkill -f "$W/" 2>/dev/null; sleep 0.5
rm -rf "$W"; mkdir -p "$W"
bash "$SP/network.sh" >/dev/null

echo "== setup"
x srv bash -c "$(declare -f noproxy); noproxy $BIN/syncking-server run -tracker :38380 -relay :38390" > $W/server.log 2>&1 &
sleep 1
start_agents
for h in homeA homeB; do
  api $h PATCH settings -d "{\"deviceName\":\"$h\",\"trackers\":[\"http://198.51.100.10:38380\"],\"relays\":[\"198.51.100.10:38390\"]}" >/dev/null
done
PORTB=$(api homeB GET status | js "d['port']")
echo "  homeA = 192.168.1.10 behind 198.51.100.2   homeB = 10.0.0.10 behind 198.51.100.3 (port $PORTB)"

# test data in home A
DA=$W/dataA; DB=$W/dataB
mkdir -p $DA/photos/2026 $DA/docs
head -c 30000000 /dev/urandom > $DA/video.mp4
for i in $(seq 1 150); do head -c $((RANDOM * 3)) /dev/urandom > $DA/photos/2026/img_$i.jpg; done
for i in $(seq 1 50); do echo "document $i $(date)" > $DA/docs/doc_$i.txt; done
echo "  data: $(find $DA -type f | wc -l) files, $(du -sh $DA | cut -f1)"

echo "== round 1: strict NAT on both sides (no port forwarding)"
FID=$(api homeA POST folders -d "{\"path\":\"$DA\",\"name\":\"Shared\"}" | js "d['id']")
LINK=$(api homeA POST folders/$FID/links -d '{"level":"rw","approval":true,"maxUses":1,"expireHours":24}' | js "d['link']")
echo "  share link: ${LINK:0:60}..."
api homeB POST folders/link -d "{\"link\":\"$LINK\",\"path\":\"$DB\"}" >/dev/null
has_approval() { [ "$(api homeA GET approvals | js 'len(d)')" = 1 ]; }
waitfor 90 "approval request reached the owner over the internet" has_approval
[ ! -e $DB/video.mp4 ] && ok "nothing synced before approval" || bad "synced before approval"
AID=$(api homeA GET approvals | js "d[0]['id']")
api homeA POST approvals/$AID -d '{"allow":true}' >/dev/null
T0=$SECONDS
waitfor 240 "all files arrived in home B" same_tree $DA $DB
echo "  transfer: 33 MB in $((SECONDS - T0))s; connection: $(via)"
[[ "$(via)" == relay* ]] && ok "connected through the relay (NAT on both sides)" || bad "expected relay, got $(via)"
[ "$(api homeB GET folders/$FID | js "d['level']")" = rw ] && ok "home B has read & write access" || bad "wrong access level"

echo "  -- changes in both directions"
echo "edited in home B" > $DB/docs/doc_1.txt
mkdir -p $DB/fromB && head -c 2000000 /dev/urandom > $DB/fromB/new.bin
waitfor 90 "edit + new file from B reached A" same_tree $DA $DB
rm $DA/photos/2026/img_1.jpg; rm -r $DA/docs
deleted_on_b() { [ -d $DB/photos ] && [ ! -e $DB/photos/2026/img_1.jpg ] && [ ! -e $DB/docs/doc_2.txt ]; }
waitfor 90 "deletions from A reached B" deleted_on_b
same_tree $DA $DB && ok "folders identical (sha256 of every file)" || bad "folders differ"
ls $DB/.syncking/Archive/photos/2026/ 2>/dev/null | grep -q img_1 && ok "deleted file kept in B's archive" || bad "no archive copy"

echo "  -- conflict: both edit the same file while home B is offline"
x rtrB iptables -I FORWARD 1 -i wanB -j DROP; x rtrB iptables -I FORWARD 1 -o wanB -j DROP
sleep 2
echo "A's version" > $DA/video-notes.txt; sleep 1
echo "B's version, longer" > $DB/video-notes.txt
sleep 4
x rtrB iptables -D FORWARD -i wanB -j DROP; x rtrB iptables -D FORWARD -o wanB -j DROP
conflict_ok() { ls $DA | grep -q video-notes.Conflict && ls $DB | grep -q video-notes.Conflict && same_tree $DA $DB; }
waitfor 180 "after reconnecting, both sides converge with a conflict copy" conflict_ok

echo "== round 2: port forwarded on router B (like UPnP or a manual rule)"
x rtrB iptables -t nat -A PREROUTING -i wanB -p tcp --dport $PORTB -j DNAT --to-destination 10.0.0.10:$PORTB
x rtrB iptables -I FORWARD 1 -i wanB -p tcp -d 10.0.0.10 --dport $PORTB -j ACCEPT
is_direct() { via | grep -q "^direct 198.51.100.3"; }
waitfor 120 "relayed connection upgraded to a direct one" is_direct
echo "  connection: $(via)"
head -c 20000000 /dev/urandom > $DA/direct.bin
T0=$SECONDS
waitfor 120 "20 MB over the direct connection" same_tree $DA $DB
echo "  transfer: 20 MB in $((SECONDS - T0))s"

echo "  -- restart both devices: they must find each other again"
stop_agents; start_agents
waitfor 90 "reconnected directly after restart" is_direct
echo "after restart" > $DB/restart.txt
waitfor 60 "change after restart synced" same_tree $DA $DB

echo "== summary"
api homeA GET peers | js "'  peers seen by A: '+', '.join(p['name']+' via '+p['via'] for p in d)"

stop_agents; pkill -f "$W/" 2>/dev/null
for n in inet srv rtrA rtrB homeA homeB; do ip netns del $n 2>/dev/null; done
echo
[ $FAILED = 0 ] && echo "ALL CHECKS PASSED" || echo "SOME CHECKS FAILED"
