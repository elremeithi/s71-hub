# S71 Fastmail: Fastmail's own web app, kept open and signed in on the server, in a browser page
# through Xpra's HTML5 client. The browser in it is Debian's Firefox (the extended support release,
# from its signed security repository, so a rebuild brings the latest fixes). Xpra is built from
# fixed versions with checksums, see xpra/build-xpra.sh, which S71-Thunderbird and S71-Browser share.
# Build:  docker build -f fastmail/Dockerfile .   (from the repository's top folder)
FROM golang:1.26-alpine AS gate
WORKDIR /src/fastmail/gate
COPY xpra/gate/ /src/xpra/gate/
COPY fastmail/gate/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /gate .

FROM debian:trixie-slim AS xpra
RUN apt-get update && apt-get install -y --no-install-recommends \
      ca-certificates curl gcc g++ libc6-dev pkgconf python3-dev python3-setuptools python3-cairo-dev python-gi-dev \
      libgtk-3-dev libx11-dev libxcomposite-dev libxdamage-dev libxpresent-dev libxtst-dev libxkbfile-dev \
      libxres-dev libxrandr-dev libdrm-dev libyuv-dev libvpx-dev libx264-dev libopenh264-dev libdav1d-dev \
      libwebp-dev libturbojpeg0-dev liblz4-dev libbrotli-dev libzstd-dev libseccomp-dev libxxhash-dev \
      libqrencode-dev libproc2-dev \
      python3-cairo python3-gi python3-gi-cairo gir1.2-gtk-3.0
WORKDIR /src
COPY xpra/build-xpra.sh ./
COPY xpra/web/ ./web/
RUN ./build-xpra.sh /opt/xpra

FROM debian:trixie-slim
LABEL org.opencontainers.image.source=https://github.com/elremeithi/s71-hub
COPY --from=xpra /opt/xpra /opt/xpra
COPY fastmail/web/ /opt/xpra/share/xpra/www/
# Changes weekly in the build workflow, so this step isn't reused with old packages.
ARG WEEK=
RUN echo "packages of ${WEEK:-today}" && apt-get update && apt-get install -y --no-install-recommends \
      firefox-esr $(cat /opt/xpra/packages) \
      libpci3 xvfb xauth x11-xkb-utils xkb-data dbus dbus-x11 libnotify4 ca-certificates tzdata libglib2.0-bin \
      python3 python3-cairo python3-dbus python3-gi python3-gi-cairo python3-pil python3-xdg \
      python3-setproctitle python3-cryptography python3-xlib gir1.2-gtk-3.0 \
      hunspell-en-us adwaita-icon-theme shared-mime-info \
      fonts-noto-core fonts-noto-cjk fonts-noto-color-emoji fonts-liberation \
    && rm -rf /var/lib/apt/lists/*
COPY fastmail/ /tmp/fastmail/
RUN F=/usr/lib/firefox-esr H=/usr/lib/mozilla/native-messaging-hosts && cd /tmp/fastmail \
    && mkdir -p $F/defaults/pref $F/distribution /etc/firefox/policies $H /opt/s71 \
    && cp defaults/autoconfig.js $F/defaults/pref/s71.js && cp defaults/s71.cfg $F/s71.cfg \
    && cp defaults/policies.json $F/distribution/policies.json && cp defaults/s71.links.json $H/ \
    && python3 pack-extension.py extension /opt/s71/links.xpi \
    && cp entrypoint.sh link defaults/userChrome.css /opt/s71/ && cd / && rm -r /tmp/fastmail \
    && useradd -u 7193 -U -d /nonexistent -M -s /usr/sbin/nologin gate \
    && firefox-esr --version && PYTHONPATH=/opt/xpra/lib/python3/dist-packages /opt/xpra/bin/xpra --version
COPY --from=gate /gate /opt/s71/gate
ENV PUID=99 PGID=100 FM_LISTEN=:8193
VOLUME ["/config", "/files"]
EXPOSE 8193
STOPSIGNAL SIGTERM
HEALTHCHECK --interval=30s --timeout=10s --start-period=60s --retries=3 CMD ["/opt/s71/gate", "check"]
ENTRYPOINT ["/opt/s71/entrypoint.sh"]
