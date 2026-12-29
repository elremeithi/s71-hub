#!/usr/bin/env bash
# Run against a spare authorized phone. Use the same workload and screen-off time on both builds.
set -eu
pkg=app.shelf.sync
component=$pkg/.BrowseActivity
adb get-state >/dev/null
adb shell dumpsys package "$pkg" | grep -m1 versionName
case "${1:-snapshot}" in
  launch)
    # Cold launches stop background services. Never use this mode on a phone needed for alerts.
    for n in 1 2 3 4 5; do
      echo "Cold launch $n"
      adb shell am start -W -S -n "$component" | grep -E 'Status|Time|State'
      sleep 3
      adb shell input keyevent KEYCODE_HOME
      sleep 2
      echo "Warm return $n"
      adb shell am start -W -n "$component" | grep -E 'Status|Time|State'
      sleep 2
    done ;;
  snapshot)
    adb shell dumpsys gfxinfo "$pkg" | grep -E 'frames rendered|Janky frames|percentile' || true
    adb shell dumpsys meminfo "$pkg" | grep -E 'TOTAL|Java Heap' || true
    adb shell dumpsys batterystats --charged "$pkg" | grep -Ei 'wake lock|wakeups|cpu:|network:|estimated power|mAh' || true ;;
  *) echo 'Use launch or snapshot' >&2; exit 2 ;;
esac
