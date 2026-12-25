#!/bin/sh
# Prints the version of each app in this repository as JSON, read from the app's own source.
# The image build writes it to hub/versions.json, which the hub shows on its Settings page.
# Run from the repository root: sh scripts/versions.sh > hub/versions.json
set -e
q() { sed -n "$1" "$2" | head -n1; }
raidpilot=$(q 's/.*"version": *"\([^"]*\)".*/\1/p' apps/raidpilot/package.json)
shelf=$(q 's/^const version = "\([^"]*\)".*/\1/p' apps/shelf/main.go)
syncking=$(q 's/^var Version = "\([^"]*\)".*/\1/p' apps/syncking/internal/node/node.go)
fastdav=$(tr -d ' \n' < apps/fastdav/VERSION)
flowchat=$(q "s/^const SERVER_VERSION = '\([^']*\)'.*/\1/p" apps/flowchat/server.js)
dialdeck=$(q 's/.*"version": *"\([^"]*\)".*/\1/p' apps/dialdeck/package.json)
arrdeck=$(q 's/^const arrDeckVersion = "\([^"]*\)".*/\1/p' hub/arrdeck_app.go)
radicale=$(q 's/^radicale==\([^ ;]*\).*/\1/p' calendars/requirements.txt)
vaultwarden=$(q 's/^FROM vaultwarden\/server:\([0-9.]*\)-alpine@.*/\1/p' Dockerfile)
llama=$(q 's/^ARG LLAMA_COMMIT=\(.......\).*/\1/p' Dockerfile)
for v in "$raidpilot" "$shelf" "$syncking" "$fastdav" "$flowchat" "$dialdeck" "$arrdeck" "$radicale" "$vaultwarden" "$llama"; do
  [ -n "$v" ] || { echo "versions.sh: an app's version can't be read" >&2; exit 1; }
done
cat <<EOF
{
  "raidpilot": "$raidpilot",
  "shelf": "$shelf",
  "syncking": "$syncking",
  "fastdav": "$fastdav",
  "flowchat": "$flowchat",
  "dialdeck": "$dialdeck",
  "arrdeck": "$arrdeck",
  "radicale": "$radicale",
  "vaultwarden": "$vaultwarden",
  "llama.cpp": "$llama"
}
EOF
