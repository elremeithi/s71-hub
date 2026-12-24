#!/bin/sh
# Builds Xpra (the server half only) and its HTML5 client from pinned, checksummed sources
# into $1 (default /opt/xpra). The images that show a program in a browser page (thunderbird/,
# browser/) run it in their build stage, and then add their own app.js and connect.html to the page.
set -eu
DEST=${1:-/opt/xpra}
HERE=$(cd "$(dirname "$0")" && pwd)
XPRA=7.0.3
XPRA_URL=https://files.pythonhosted.org/packages/da/fc/5da814d31803c21328bd1ffeefc1f26eed6132879e73ac0788429192a85d/xpra-$XPRA.tar.gz
XPRA_SUM=d62e75b3ede6c0a014f52bf8b7f0cbc6b98b910c634773780d240f25be9f2e74
# The distributions' Cython is too old for this Xpra: its picture encoders then fail to load.
CYTHON_URL=https://files.pythonhosted.org/packages/27/c1/b51acd1bb1f807c6a8b7ac3b2f1cd9b65bdea8a54daa4423e4bd4060c66d/cython-3.3.2-py3-none-any.whl
CYTHON_SUM=93ebae3f7d1cd0ce5e49cdc8df2e83c54596fe2f1971767738efb78f43e4032b
HTML5=22.2
HTML5_URL=https://github.com/Xpra-org/xpra-html5/archive/refs/tags/v$HTML5.tar.gz
HTML5_SUM=0e8c4c56df5453fc8158464fb7f11efa2983715a03633a626748f2efa8dd4caf

W=$(mktemp -d)
trap 'rm -rf "$W"' EXIT
cd "$W"
curl -fsSL --retry 4 -o xpra.tgz "$XPRA_URL"
curl -fsSL --retry 4 -o html5.tgz "$HTML5_URL"
curl -fsSL --retry 4 -o cython.zip "$CYTHON_URL"
printf '%s  xpra.tgz\n%s  html5.tgz\n%s  cython.zip\n' "$XPRA_SUM" "$HTML5_SUM" "$CYTHON_SUM" | sha256sum -c -
PY=${PYTHON:-/usr/bin/python3}
"$PY" -m zipfile -e cython.zip "$W/cython"
export PYTHONPATH="$W/cython"
# Xpra's build also runs the cython command, which a wheel only has once it's installed.
mkdir "$W/bin"
printf '#!/bin/sh\nexec "%s" -c "from Cython.Compiler.Main import setuptools_main as m; m()" "$@"\n' "$PY" > "$W/bin/cython"
chmod +x "$W/bin/cython"
export PATH="$W/bin:$PATH"
cython --version
tar xzf xpra.tgz
tar xzf html5.tgz

# Only what a browser needs: no desktop windows, sound, printing, webcams, VNC, SSH, QUIC
# or screen sharing of a real display. Left out here, they can't be switched on later either.
cd "$W/xpra-$XPRA"
"$PY" setup.py install --root=/ --prefix="$DEST" --install-layout=deb \
  --without-gtk3 --without-terminal_client --without-opengl --without-shadow --without-proxy \
  --without-rfb --without-quic --without-ssh --without-mdns \
  --without-audio --without-gstreamer --without-printing --without-webcam --without-v4l2 \
  --without-nvidia --without-vpl --without-libva --without-evdi --without-pipewire \
  --without-wayland_client --without-wayland_server --without-uinput --without-service \
  --without-sd_listen --without-pam --without-de265 --without-avif \
  --without-remote_encoder --without-wireshark --without-docs --without-example --without-tests

# A codec that doesn't load would only show up as a blurry or slow window: check here.
cd /
PYTHONPATH="$DEST/lib/python3/dist-packages" "$PY" -c '
import xpra.codecs.argb.argb, xpra.codecs.jpeg.encoder, xpra.codecs.webp.encoder
import xpra.codecs.libyuv.converter, xpra.codecs.x264.encoder, xpra.codecs.vpx.encoder
import xpra.x11.bindings.window, xpra.net.lz4.lz4, xpra.net.websockets.mask'

# The client's web page, with web/ laid over it. grep stops the build if a new version of the
# client no longer has the line the script tag goes after.
WWW=$DEST/share/xpra/www
mkdir -p "$WWW"
cp -r "$W/xpra-html5-$HTML5/html5/." "$WWW/"
cp "$HERE/web/s71.js" "$HERE/web/s71.css" "$HERE/web/default-settings.txt" "$WWW/"
grep -q '<script type="text/javascript" src="js/Client.js"></script>' "$WWW/index.html"
sed -i 's|<script type="text/javascript" src="js/Client.js"></script>|&\n    <script type="text/javascript" src="app.js"></script>\n    <script type="text/javascript" src="s71.js"></script>\n    <link rel="stylesheet" href="s71.css" />|' "$WWW/index.html"
sed -i 's|<title>[^<]*</title>|<title>S71</title>|' "$WWW/index.html"

# The packages that hold the libraries Xpra was linked with. The Dockerfile installs these in the
# final image, so their names (which carry versions) don't have to be kept up by hand.
find "$DEST" -name '*.so' -exec ldd {} + 2>/dev/null | awk '$2 == "=>" && $3 ~ /^\// { print $3 }' | sort -u |
  while read -r lib; do dpkg -S "$(realpath "$lib")" 2>/dev/null || dpkg -S "$lib" 2>/dev/null || true; done |
  grep -v diversion | cut -d: -f1 | sort -u > "$DEST/packages"
grep -q '^libx264-' "$DEST/packages"
