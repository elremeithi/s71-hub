#!/bin/sh
# Installs Syncking for the current user (Linux desktop).
set -e
cd "$(dirname "$0")"
mkdir -p "$HOME/.local/bin" "$HOME/.local/share/icons/hicolor/scalable/apps"
cp syncking "$HOME/.local/bin/syncking"
cp syncking.svg "$HOME/.local/share/icons/hicolor/scalable/apps/syncking.svg"
"$HOME/.local/bin/syncking" -autostart on
echo "Syncking installed. Start it from your app menu or run: ~/.local/bin/syncking"
