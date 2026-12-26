#!/bin/sh
# Builds the app cleaner (see src/cleaner/Main.java) into OUT/lib, and with a JDK that has jlink's
# files, a Java of just the parts it needs into OUT/java.
#
#   build.sh OUT [LIBS]     LIBS keeps the downloads for the next time
#
# What it's made with is in libs.txt, with the checksums. R8 only builds the small part that goes
# into cleaned apps (cut/), and doesn't end up in OUT.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
mkdir -p "$1"
out=$(cd "$1" && pwd)
libs=${2:-$out/build/libs}
tmp=$out/build
rm -rf "$out/lib" "$out/java" "$tmp/cut" "$tmp/main"
mkdir -p "$out/lib" "$libs" "$tmp/cut" "$tmp/main"

while read -r sum path; do
  f=$libs/$(basename "$path")
  [ -f "$f" ] && echo "$sum  $f" | sha256sum -c - >/dev/null 2>&1 && continue
  ok=
  # Maven Central says no when it's busy: Google's copy of it has the same files
  for from in https://dl.google.com/dl/android/maven2 https://repo.maven.apache.org/maven2 https://maven-central.storage-download.googleapis.com/maven2; do
    if wget -q -O "$f" "$from/$path" && echo "$sum  $f" | sha256sum -c - >/dev/null 2>&1; then ok=1; break; fi
  done
  [ "$ok" ] || { echo "couldn't get $path, or it isn't what it should be" >&2; exit 1; }
done < "$here/libs.txt"

# what goes into the apps: it has to run on every Android, so it's plain Java 8
javac --release 8 -Xlint:-options -d "$tmp/cut" $(find "$here/cut" -name '*.java')
java -cp "$libs"/r8-*.jar com.android.tools.r8.D8 --release --no-desugaring --min-api 14 --output "$tmp" "$tmp"/cut/raidpilot/cut/*.class
mv "$tmp/classes.dex" "$tmp/main/cut.dex"

for j in ARSCLib apksig guava smali-dexlib2; do cp "$libs/$j"-*.jar "$out/lib/"; done
javac --release 21 -Xlint:all,-processing,-this-escape,-serial -d "$tmp/main" -cp "$out/lib/*" $(find "$here/src" -name '*.java')
(cd "$tmp" && jar --extract --file "$out"/lib/apksig-*.jar LICENSE && mv LICENSE "$out/LICENSE-APACHE.txt" && jar --extract --file "$out"/lib/smali-dexlib2-*.jar LICENSE && mv LICENSE "$out/LICENSE-DEXLIB2.txt")
cp "$here/LICENSES.txt" "$out/"
jar --create --file "$out/lib/cleaner.jar" -C "$tmp/main" .

if [ -d "$(dirname "$(dirname "$(readlink -f "$(command -v java)")")")/jmods" ]; then
  jlink --add-modules java.base,java.logging,jdk.unsupported --strip-debug --no-header-files --no-man-pages --compress zip-6 --output "$out/java"
fi
