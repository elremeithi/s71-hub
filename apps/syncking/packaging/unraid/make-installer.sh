#!/usr/bin/env bash
# Writes a self-contained Unraid installer with every template in this folder
# embedded, so only one file has to reach the server.
#   packaging/unraid/make-installer.sh > syncking-unraid-install.sh
set -euo pipefail
cd "$(dirname "$0")"
cat <<'HEAD'
#!/bin/bash
# Adds Syncking and Syncking-Server to Unraid: Apps -> Private Apps, and
# Docker -> Add Container -> Template. Run in the Unraid Terminal:
#   bash syncking-unraid-install.sh
set -e
apps=/boot/config/plugins/community.applications/private/syncking
user=/boot/config/plugins/dockerMan/templates-user
mkdir -p "$apps" "$user"
rm -f "$apps/syncking.xml" # name used by 1.0.3-1.0.9; replaced below
put() { # name, then the template on stdin
  cat > "$apps/$1.xml"
  cp "$apps/$1.xml" "$user/my-$1.xml"
  echo "Added $1"
}
HEAD
for f in *.xml; do
  name=$(sed -n 's:.*<Name>\(.*\)</Name>.*:\1:p' "$f" | head -1)
  echo "put '$name' <<'SYNCKING_TEMPLATE_END'"
  cat "$f"
  echo "SYNCKING_TEMPLATE_END"
done
echo 'echo "Done. Open Apps -> Private Apps."'
