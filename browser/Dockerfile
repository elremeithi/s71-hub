# S71 Browser: a throwaway Firefox on the server, shown in a browser page through Xpra's HTML5
# client. Firefox is Debian's package (the extended support release, from its signed security
# repository, so a rebuild brings the latest fixes). Xpra is built from fixed versions with
# checksums, see xpra/build-xpra.sh, which S71-Thunderbird shares.
# Build:  docker build -f browser/Dockerfile .   (from the repository's top folder)
FROM golang:1.26-alpine AS server
WORKDIR /src/browser/server
COPY xpra/gate/ /src/xpra/gate/
COPY browser/server/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /browser .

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
COPY browser/web/ /opt/xpra/share/xpra/www/
# Changes weekly in the build workflow, so this step isn't reused with old packages.
ARG WEEK=
RUN echo "packages of ${WEEK:-today}" && apt-get update && apt-get install -y --no-install-recommends \
      firefox-esr tini $(cat /opt/xpra/packages) \
      libpci3 xvfb xauth x11-xkb-utils xkb-data ca-certificates tzdata libglib2.0-bin \
      python3 python3-cairo python3-dbus python3-gi python3-gi-cairo python3-pil python3-xdg \
      python3-setproctitle python3-cryptography python3-xlib gir1.2-gtk-3.0 \
      adwaita-icon-theme shared-mime-info \
      fonts-noto-core fonts-noto-cjk fonts-noto-color-emoji fonts-liberation \
    && rm -rf /var/lib/apt/lists/*
COPY browser/defaults/ /tmp/defaults/
# The users are explained in browser/server/sessions.go. /keep is closed to all but root: the
# browser can't reach the downloads folder in it.
RUN F=/usr/lib/firefox-esr && mkdir -p $F/defaults/pref $F/distribution /etc/firefox/policies /session /keep/downloads \
    && cp /tmp/defaults/autoconfig.js $F/defaults/pref/s71.js && cp /tmp/defaults/s71.cfg $F/s71.cfg \
    && cp /tmp/defaults/policies.json $F/distribution/policies.json && rm -r /tmp/defaults \
    && chmod 700 /keep \
    && printf 'web:x:7100:7100::/nonexistent:/usr/sbin/nologin\negress:x:7101:7101::/nonexistent:/usr/sbin/nologin\n' >> /etc/passwd \
    && printf 'web:x:7100:\negress:x:7101:\nscreens:x:7110:\n' >> /etc/group \
    && for i in 1 2 3 4; do \
         echo "screen$i:x:711$i:711$i::/nonexistent:/usr/sbin/nologin" >> /etc/passwd; echo "screen$i:x:711$i:" >> /etc/group; \
         echo "browser$i:x:712$i:7101::/nonexistent:/usr/sbin/nologin" >> /etc/passwd; \
       done \
    && firefox-esr --version && PYTHONPATH=/opt/xpra/lib/python3/dist-packages /opt/xpra/bin/xpra --version
COPY --from=server /browser /opt/s71/browser
ENV PUID=99 PGID=100
VOLUME /keep/downloads
EXPOSE 8192
STOPSIGNAL SIGTERM
HEALTHCHECK --interval=30s --timeout=10s --start-period=60s --retries=3 CMD ["/opt/s71/browser", "check"]
ENTRYPOINT ["/usr/bin/tini", "--", "/opt/s71/browser", "supervise"]
