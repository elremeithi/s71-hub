# S71 Thunderbird: Mozilla Thunderbird in a browser page, through Xpra's HTML5 client.
# Thunderbird is Debian's package (the extended support release, from its signed repository, so a
# rebuild brings the latest security fixes). Xpra, its web client and Cython are built from fixed
# versions with checksums, see xpra/build-xpra.sh, which S71-Browser shares.
# Build:  docker build -f thunderbird/Dockerfile .   (from the repository's top folder)
FROM golang:1.26-alpine AS gate
WORKDIR /src/thunderbird/gate
COPY xpra/gate/ /src/xpra/gate/
COPY thunderbird/gate/ ./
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
COPY thunderbird/web/ /opt/xpra/share/xpra/www/
# Changes weekly in the build workflow, so this step isn't reused with old packages.
ARG WEEK=
RUN echo "packages of ${WEEK:-today}" && apt-get update && apt-get install -y --no-install-recommends \
      thunderbird $(cat /opt/xpra/packages) \
      libpci3 xvfb xauth x11-xkb-utils xkb-data dbus dbus-x11 ca-certificates tzdata libglib2.0-bin \
      python3 python3-cairo python3-dbus python3-gi python3-gi-cairo python3-pil python3-xdg \
      python3-setproctitle python3-cryptography python3-xlib gir1.2-gtk-3.0 \
      hunspell-en-us adwaita-icon-theme shared-mime-info \
      fonts-noto-core fonts-noto-cjk fonts-noto-color-emoji fonts-liberation \
    && rm -rf /var/lib/apt/lists/*
COPY thunderbird/defaults/s71.js /usr/lib/thunderbird/defaults/pref/s71.js
COPY thunderbird/defaults/policies.json /usr/lib/thunderbird/distribution/policies.json
COPY thunderbird/s71-link.desktop /usr/share/applications/s71-link.desktop
RUN mkdir -p /etc/xdg && printf '[Default Applications]\nx-scheme-handler/http=s71-link.desktop\nx-scheme-handler/https=s71-link.desktop\n' > /etc/xdg/mimeapps.list \
    && /usr/lib/thunderbird/thunderbird --version \
    && PYTHONPATH=/opt/xpra/lib/python3/dist-packages /opt/xpra/bin/xpra --version
COPY --from=gate /gate /opt/s71/gate
COPY thunderbird/entrypoint.sh thunderbird/quit-thunderbird thunderbird/open-link /opt/s71/
ENV PUID=99 PGID=100 TB_LISTEN=:8191
VOLUME ["/config", "/files"]
EXPOSE 8191
STOPSIGNAL SIGTERM
HEALTHCHECK --interval=30s --timeout=10s --start-period=60s --retries=3 CMD ["/opt/s71/gate", "check"]
ENTRYPOINT ["/opt/s71/entrypoint.sh"]
