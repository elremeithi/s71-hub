#!/usr/bin/env bash
# Cross-compiles Syncking desktop/server builds into dist/.
#   Windows (.exe, no console window), macOS (.app bundle), Linux (binary + .desktop),
#   syncking-server for Linux/Windows/macOS.
set -euo pipefail
cd "$(dirname "$0")/.."
V="${VERSION:-1.0.0}"
LD="-s -w -X syncking/internal/node.Version=$V"
OUT=dist
mkdir -p "$OUT"
build() { # os arch out [extra ldflags] [pkg]
  CGO_ENABLED=0 GOOS=$1 GOARCH=$2 go build -trimpath -ldflags="$LD ${4:-}" -o "$3" "${5:-./cmd/syncking}"
}

for arch in amd64 arm64; do
  d=$(mktemp -d)
  build windows $arch "$d/Syncking.exe" "-H windowsgui"
  build windows $arch "$d/syncking-cli.exe" ""   # console build for servers/scripts
  build windows $arch "$d/syncking-server.exe" "" ./cmd/syncking-server
  (cd "$d" && zip -qr - .) > "$OUT/syncking-$V-windows-$arch.zip"
  rm -r "$d"
done

for arch in amd64 arm64; do
  d=$(mktemp -d); app="$d/Syncking.app/Contents"
  mkdir -p "$app/MacOS" "$app/Resources"
  build darwin $arch "$app/MacOS/syncking"
  build darwin $arch "$d/syncking-server" "" ./cmd/syncking-server
  cat > "$app/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>CFBundleName</key><string>Syncking</string>
  <key>CFBundleIdentifier</key><string>app.syncking.desktop</string>
  <key>CFBundleVersion</key><string>$V</string>
  <key>CFBundleShortVersionString</key><string>$V</string>
  <key>CFBundleExecutable</key><string>syncking</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>LSMinimumSystemVersion</key><string>11.0</string>
  <key>LSUIElement</key><true/>
</dict></plist>
PLIST
  (cd "$d" && zip -qr - .) > "$OUT/syncking-$V-macos-$arch.zip"
  rm -r "$d"
done

for arch in amd64 arm64 arm; do
  d=$(mktemp -d)/syncking-$V
  mkdir -p "$d"
  GOARM=7 build linux $arch "$d/syncking"
  GOARM=7 build linux $arch "$d/syncking-server" "" ./cmd/syncking-server
  cp packaging/syncking.desktop packaging/syncking.service packaging/syncking-server.service packaging/install.sh "$d/"
  cp internal/api/ui/icon.svg "$d/syncking.svg"
  tar -C "$(dirname "$d")" -czf "$OUT/syncking-$V-linux-$arch.tar.gz" "syncking-$V"
  rm -r "$(dirname "$d")"
done
ls -la "$OUT"
