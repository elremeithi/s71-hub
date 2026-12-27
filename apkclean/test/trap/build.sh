#!/bin/sh
# Builds the trap: build.sh OUT.apk. It needs a JDK, and ANDROID_HOME with build tools and a platform.
set -eu
cd "$(dirname "$0")"
out=$1 tmp=$(mktemp -d)
tools=$(ls -d "$ANDROID_HOME"/build-tools/* | sort -V | tail -1)
jar=$(ls "$ANDROID_HOME"/platforms/android-3*/android.jar | sort -V | tail -1)
javac --release 8 -Xlint:-options -cp "$jar" -d "$tmp" src/com/example/flashlight/Trap.java
"$tools/d8" --release --lib "$jar" --output "$tmp" "$tmp/com/example/flashlight/Trap.class"
"$tools/aapt2" link -o "$tmp/a.apk" -I "$jar" --manifest AndroidManifest.xml
(cd "$tmp" && jar uf a.apk classes.dex)
"$tools/zipalign" -f 4 "$tmp/a.apk" "$tmp/b.apk"
keytool -genkeypair -keystore "$tmp/k.jks" -storepass trap12 -keypass trap12 -alias k -keyalg RSA -dname CN=trap -validity 9999 >/dev/null 2>&1
"$tools/apksigner" sign --ks "$tmp/k.jks" --ks-pass pass:trap12 --out "$out" "$tmp/b.apk"
