#!/usr/bin/env bash
# Tries Backrest's image with the options and folders of our template: it can copy files it may
# only read, bring them back with their owner and rights, and can't change the shares.
# Usage: .github/smoke-backrest.sh
set -euo pipefail
W=$(mktemp -d); X=$(cd "$(dirname "$0")/../backrest" && pwd)/s71-backrest.xml; B=http://127.0.0.1:9898
tag() { sed -n "s:.*<$1>\(.*\)</$1>.*:\1:p" "$X"; }
IMG=$(tag Repository); read -ra OPTS <<<"$(tag ExtraParams)"
[ ${#OPTS[@]} -ge 5 ] || { echo "::error::no options in the template"; exit 1; }
trap 'c=$?; [ $c = 0 ] || docker logs br 2>&1 | tail -60; docker rm -fv br >/dev/null 2>&1 || true' EXIT
fail() { echo "::error::$*"; exit 1; }
mkdir -p "$W"/{shares/Documents/.s71-trash,restore,copy,config,data,cache,rclone}
echo "kept safe" >"$W/shares/Documents/letter.txt"; echo gone >"$W/shares/Documents/.s71-trash/old.txt"
sudo chown -R 99:100 "$W/shares"; sudo chmod 700 "$W/shares/Documents"; sudo chmod 600 "$W/shares/Documents/letter.txt"
sudo chown -R 0:0 "$W"/{config,data,cache,rclone}; sudo chown 99:100 "$W/restore" "$W/copy"; sudo chmod 755 "$W/restore" "$W/copy"
# The folders as the template has them, with its own modes.
VOLS=()
while read -r target mode; do VOLS+=(-v "$W/$(basename "$target"):$target:$mode"); done < <(sed -n '/Type="Path"/s:.*Target="\([^"]*\)".*Mode="\([^"]*\)".*:\1 \2:p' "$X" | grep -v '^/flash')
docker run -d --name br "${OPTS[@]}" "${VOLS[@]}" -p 9898:9898 "$IMG" >/dev/null
for _ in $(seq 60); do curl -fs $B/healthz >/dev/null && break; sleep 1; done; curl -fs $B/healthz >/dev/null || fail "it never answered"
A=(); c() { curl -s "${A[@]}" -H 'Content-Type: application/json' -d "$2" "$B/v1.$1"; }
# As the hub connects a new one (hub/offsite.go).
h=$(c Authentication/HashPassword '{"value":"smoke-test-password"}' | jq -r .value)
c Backrest/SetConfig "$(c Backrest/GetConfig '{}' | jq -c --arg h "$h" '.instance="unraid" | .auth={users:[{name:"admin",passwordBcrypt:$h}]}')" >/dev/null
[ "$(curl -s -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' -d '{}' $B/v1.Backrest/GetConfig)" = 401 ] || fail "it has no sign-in"
A=(-u admin:smoke-test-password)
c Backrest/AddRepo '{"repo":{"id":"offsite","uri":"/copy","password":"a-password-for-the-copy","autoInitialize":true}}' | jq -e '.repos[0].guid' >/dev/null || fail "no repository"
c Backrest/SetConfig "$(c Backrest/GetConfig '{}' | jq -c '.plans=[{id:"documents",repo:"offsite",paths:["/shares/Documents"],excludes:[".s71-trash"],schedule:{cron:"0 3 * * *"},retention:{policyTimeBucketed:{daily:7,weekly:4,monthly:12}}}]')" | jq -e '.plans[0].id' >/dev/null || fail "no plan"
[ "$(c Backrest/Backup '{"value":"documents"}' | jq -c .)" = '{}' ] || fail "the copy failed"
c Backrest/GetSummaryDashboard '{}' | jq -c '.planSummaries[0].recentBackups' | tee "$W/sum"; grep -q '\["STATUS_SUCCESS"\]' "$W/sum" || fail "the copy isn't a good one"
sleep 3; S=$(c Backrest/GetOperations '{"selector":{},"lastN":"20"}' | jq -r '[.operations[]|select(.operationBackup and .snapshotId)][-1].snapshotId')
c Backrest/ListSnapshotFiles "{\"repoId\":\"offsite\",\"snapshotId\":\"$S\",\"path\":\"/shares/Documents\"}" | tee "$W/files"; echo
grep -q letter.txt "$W/files" || fail "the file isn't in the copy"; ! grep -q s71-trash "$W/files" || fail "the trash is in the copy"
! sudo grep -rq "kept safe" "$W/copy" || fail "the copy isn't encrypted"
c Backrest/Restore "{\"planId\":\"documents\",\"repoId\":\"offsite\",\"snapshotId\":\"$S\",\"path\":\"/shares/Documents\",\"target\":\"/restore/test\"}"; echo
for _ in $(seq 30); do F=$(sudo find "$W/restore" -name letter.txt); [ -n "$F" ] && break; sleep 1; done; [ -n "$F" ] || fail "nothing came back"
sleep 2; [ "$(sudo cat "$F")" = "kept safe" ] || fail "it came back different"
[ "$(sudo stat -c '%u:%g %a' "$F")" = "99:100 600" ] || fail "it came back with other rights: $(sudo stat -c '%u:%g %a' "$F")"
c Backrest/GetOperations '{"selector":{},"lastN":"5"}' | jq -c '.operations[]|select(.operationRestore)|[.status,.displayMessage]' | tee "$W/op"; grep -q STATUS_SUCCESS "$W/op" || fail "the restore isn't a good one"
if docker exec br sh -c 'echo x >/shares/Documents/letter.txt || rm -rf /shares/Documents || touch /shares/new' 2>/dev/null; then fail "it can change the shares"; fi
[ "$(sudo cat "$W/shares/Documents/letter.txt")" = "kept safe" ] || fail "it changed a share"
docker restart br >/dev/null; for _ in $(seq 60); do curl -fs $B/healthz >/dev/null && break; sleep 1; done
c Backrest/GetSummaryDashboard '{}' | grep -q '"documents"' || fail "it forgot its settings"
echo "copied, encrypted, brought back, and the shares are untouched"
