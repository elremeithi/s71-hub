#!/usr/bin/env bash
# Builds the Go engine for each Android ABI and packages the APKs into dist/.
set -euo pipefail
cd "$(dirname "$0")/.."
JNI=android/app/src/main/jniLibs
LDFLAGS="-s -w -X syncking/internal/node.Version=${VERSION:-1.0.0}"
mkdir -p "$JNI/arm64-v8a" "$JNI/armeabi-v7a" "$JNI/x86_64"
CGO_ENABLED=0 GOOS=android GOARCH=arm64 go build -trimpath -ldflags="$LDFLAGS" -o "$JNI/arm64-v8a/libsyncking.so" ./cmd/syncking
CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -ldflags="$LDFLAGS" -o "$JNI/armeabi-v7a/libsyncking.so" ./cmd/syncking
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="$LDFLAGS" -o "$JNI/x86_64/libsyncking.so" ./cmd/syncking
cd android
export ANDROID_HOME="${ANDROID_HOME:-/opt/android-sdk}"
echo "sdk.dir=$ANDROID_HOME" > local.properties
"${GRADLE:-gradle}" --no-daemon -q assembleRelease
mkdir -p ../dist
cp app/build/outputs/apk/release/*.apk ../dist/
ls -la ../dist/*.apk
