#!/usr/bin/env bash
# End-to-end test of a private server, as RaidPilot runs it. Home B is the hub: a Syncking and
# "syncking-server private" next to it, behind a router that forwards only the server's port.
# Home A is a phone on mobile data. The two can't reach each other directly, so they only meet
# through the server. Then strangers try the port, everything restarts, and an app from before
# private servers takes the phone's place.
#
#   sudo scripts/internet-test/private.sh [old-syncking]
#
# old-syncking is a Syncking 1.0.10 or older; without it that part is left out. Needs the same as run.sh.
set -uo pipefail
SP=$(cd "$(dirname "$0")" && pwd)
ROOT=$(cd "$SP/../.." && pwd)
BIN=$ROOT/bin
OLD=${1:-}
W=${WORKDIR:-/tmp/syncking-private-test}
(cd "$ROOT" && CGO_ENABLED=0 go build -o bin/ ./cmd/...) || exit 1
. "$SP/common.sh"

PORT=38401
PUB=198.51.100.3:$PORT # home B's address on the internet
KEY=$("$BIN/syncking-server" key)
ADDR=http://$PUB/key-$KEY

server_start() { # [extra options]
  x homeB env SYNCKING_SERVER_KEY="$KEY" "$BIN/syncking-server" private -listen :$PORT -status 127.0.0.1:38402 "$@" >> $W/server.log 2>&1 &
  for _ in $(seq 30); do server_status "d['service']" >/dev/null 2>&1 && break; sleep 0.2; done
}
server_stop() { pkill -f "$BIN/syncking-server private"; while pgrep -f "$BIN/syncking-server private" >/dev/null; do sleep 0.2; done; }
server_status() { x homeB curl -s -m 5 --noproxy '*' http://127.0.0.1:38402/ | js "$1"; }
agent() { # home program [environment...]
  local h=$1 prog=$2; shift 2
  x "$h" bash -c "$(declare -f noproxy); noproxy env $* $prog -home $W/$h-cfg -gui 127.0.0.1:8888 -headless" >> $W/$h.log 2>&1 &
  for _ in $(seq 40); do api "$h" GET status >/dev/null && break; sleep 0.3; done
}
agent_stop() { pkill -f "$W/$1-cfg"; while pgrep -f "$W/$1-cfg" >/dev/null; do sleep 0.2; done; }
hub_start() { agent homeB "$BIN/syncking" SYNCKING_PORT=38400 SYNCKING_DATA=$W/hub-data SYNCKING_SERVER="$ADDR" SYNCKING_SERVER_LOCAL=127.0.0.1:$PORT; }
via() { api homeB GET peers | js "d[0]['via'] if d else 'none'"; }
relayed() { [ "$(via)" = relay ]; }
link_phone() { # joins home A to the hub's identity with the link in its QR code
  local link=$1
  api homeA POST identity/join -d "{\"link\":\"$link\"}" >/dev/null
  waitfor 90 "the phone's request reached the hub" eval '[ "$(api homeB GET approvals | js "len(d)")" = 1 ]'
  api homeB POST "approvals/$(api homeB GET approvals | js "d[0]['id']")" -d '{"allow":true}' >/dev/null
}
settings() { api homeA GET settings | js "$1"; }
says() { # namespace line -> the server's answer to one line on a plain connection
  x "$1" python3 - "$2" <<'P'
import socket, sys
s = socket.create_connection(("198.51.100.3", 38401), 5); s.settimeout(25)
s.sendall(sys.argv[1].encode() + b"\n")
try: print(s.recv(200).decode(errors="replace").splitlines()[0])
except Exception: print("closed")
P
}
code() { x srv curl -s -m 10 --noproxy '*' -o /dev/null -w '%{http_code}' "$@"; }

rm -rf "$W"; mkdir -p "$W/hub-data"
bash "$SP/network.sh" >/dev/null
# Router B forwards the server's port and nothing else.
x rtrB iptables -t nat -A PREROUTING -i wanB -p tcp --dport $PORT -j DNAT --to-destination 10.0.0.10:$PORT
x rtrB iptables -I FORWARD 1 -i wanB -p tcp -d 10.0.0.10 --dport $PORT -j ACCEPT

echo "== the hub: Syncking and a private server"
server_start; hub_start
DEVB=$(api homeB GET status | js "d['device']")
online() { server_status "[x['online'] for x in d['devices'] if x['device']=='$1'][0]" | grep -q True; }
waitfor 20 "the hub's Syncking uses the server by itself" online "$DEVB"
[ "$(api homeB GET settings | js "d['trackers'][0]")" = "$ADDR" ] && ok "its settings have the public address" || bad "wrong address in the hub's Syncking"
x homeB curl -s -m 3 --noproxy '*' "http://$PUB/" >/dev/null && bad "the hub can reach its own public address: the test proves less" || ok "the public address doesn't work from inside home B"

echo "== a new phone on mobile data, with only the link from the QR code"
agent homeA "$BIN/syncking"
api homeB POST identity -d '{"name":"Me"}' >/dev/null
link_phone "$(api homeB POST identity/link | js "d['link']")"
waitfor 60 "linked through the server" eval '[ "$(api homeA GET identity | js "len(d[\"devices\"])")" = 2 ]'
D=$W/hub-data/Photos; P=$W/phone/Photos
api homeA PATCH settings -d "{\"defaultFolderPath\":\"$W/phone\"}" >/dev/null
mkdir -p $D; head -c 20000000 /dev/urandom > $D/video.mp4
for i in $(seq 50); do head -c $((RANDOM * 3)) /dev/urandom > $D/img_$i.jpg; done
api homeB POST folders -d "{\"path\":\"$D\",\"name\":\"Photos\"}" >/dev/null
waitfor 180 "a folder of the hub arrived on the phone" same_tree $D $P
relayed && ok "through the relay, the only way" || bad "connected by $(via)"
echo "taken on the phone" > $P/new.txt
waitfor 60 "a file from the phone arrived on the hub" same_tree $D $P
B=$(server_status "d['bytes']"); (( B > 20000000 )) && ok "the server counted $((B / 1000000)) MB, while still connected" || bad "counted $B bytes"
server_status "'  devices: '+', '.join(('connected ' if x['online'] else 'seen ')+x['ip']+' through '+x.get('via','?') for x in d['devices'])"

echo "== a stranger who finds the port"
STR=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
R0=$(server_status "d['relayed']")
for l in "REGISTER $STR" "CONNECT $DEVB $STR" "ACCEPT 00000000000000000000000000000000"; do
  a=$(says srv "$l"); [[ $a == closed || $a == "ERR not-allowed" ]] && ok "${l%% *}: $a" || bad "$l answered: $a"
done
[ "$(code http://$PUB/)" = 404 ] && [ "$(code http://$PUB/key-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/)" = 404 ] && ok "the web page and a wrong key: not found" || bad "the web side answered a stranger"
[ "$(code -d "{\"lookup\":\"$(printf 'ab%.0s' $(seq 16))\",\"device\":\"$STR\",\"port\":1}" http://$PUB/announce)" = 404 ] && ok "announcing without the key: not found" || bad "announced without the key"
x srv bash -c "$(declare -f noproxy); noproxy $BIN/syncking -home $W/srv-cfg -gui 127.0.0.1:8888 -headless" >> $W/srv.log 2>&1 &
for _ in $(seq 40); do api srv GET status >/dev/null && break; sleep 0.3; done
for u in "$PUB" "http://$PUB/key-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"; do
  api srv POST server-check -d "{\"host\":\"$u\"}" | js "sys.exit(1 if d['trackerOk'] or d['relayOk'] else 0)" && ok "a Syncking without the key gets nothing at ${u#http://}" || bad "a Syncking without the key got in at $u"
done
agent_stop srv
[ "$(server_status "d['relayed']")" = "$R0" ] && ok "nothing was relayed for them ($(server_status "d['refused']") refused)" || bad "a stranger was relayed"
relayed && ok "the phone stayed connected" || bad "the phone lost its connection"

echo "== restarts"
server_stop; sleep 2; server_start
echo "after the server's restart" > $D/restart1.txt
waitfor 120 "the server restarted: the devices are back by themselves" same_tree $D $P
agent_stop homeB; hub_start
echo "after the hub's restart" > $P/restart2.txt
waitfor 120 "the hub's Syncking restarted" same_tree $D $P
agent_stop homeA; agent homeA "$BIN/syncking"
echo "after the phone's restart" > $D/restart3.txt
waitfor 120 "the phone restarted" same_tree $D $P

echo "== a new address (key) in the hub"
KEY2=$("$BIN/syncking-server" key); OLDADDR=$ADDR; KEY=$KEY2; ADDR=http://$PUB/key-$KEY
agent_stop homeB; server_stop; server_start; hub_start
sleep 5
[ "$(api homeA POST server-check -d "{\"host\":\"$OLDADDR\"}" | js "d['relayOk']")" = False ] && ok "the old address is refused" || bad "the old address still works"
[ "$(via)" = none ] && ok "a phone that is away has to get the new one" || bad "connected by $(via)"
api homeA PATCH settings -d "{\"trackers\":[\"$ADDR\"]}" >/dev/null
echo "with the new address" > $D/newkey.txt
waitfor 120 "pasted on the phone, it syncs again" same_tree $D $P

if [ -n "$OLD" ]; then
  echo "== an app from before private servers"
  agent_stop homeA; rm -rf $W/homeA-cfg $W/phone
  agent homeA "$OLD"
  # The tracker and relay fields of its Connection page, as the hub's page says.
  api homeA PATCH settings -d "{\"trackers\":[\"$ADDR\"],\"relays\":[\"$PUB\"],\"defaultFolderPath\":\"$W/phone\"}" >/dev/null
  link_phone "$(api homeB POST identity/link | js "d['link']")"
  waitfor 180 "the folder arrived on the old app" same_tree $D $P
  relayed && ok "through the relay" || bad "connected by $(via)"
  [ "$(settings "d['trackers'][0]+' '+d['relays'][0]")" = "$ADDR $PUB" ] && ok "the hub's settings fit it" || bad "old app has $(settings "str(d['trackers'])+str(d['relays'])")"
  DEVA=$(api homeA GET status | js "d['device']")
  server_status "[x['old'] for x in d['devices'] if x['device']=='$DEVA'][0]" | grep -q True && ok "the server marks it as an old app" || bad "not marked as old"
  a=$(says srv "REGISTER $DEVA"); [ "$a" = "ERR not-allowed" ] && ok "a stranger who knows its device ID is refused" || bad "a stranger took its place: $a"
  server_stop; sleep 2; server_start
  echo "old app, after a restart" > $D/old.txt
  waitfor 150 "back after the server's restart" same_tree $D $P
  server_stop; server_start -old-apps=false
  sleep 40
  [ "$(via)" = none ] && online "$DEVB" && ok "old apps switched off: it's refused, the hub's Syncking isn't" || bad "old app still connected by $(via)"
fi

for h in homeA homeB; do pkill -f "$W/$h-cfg"; done; server_stop
for n in inet srv rtrA rtrB homeA homeB; do ip netns del $n 2>/dev/null; done
echo
[ $FAILED = 0 ] && echo "ALL CHECKS PASSED" || { echo "SOME CHECKS FAILED"; exit 1; }
