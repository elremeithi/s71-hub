# RaidPilot: one container with every S71 app behind one sign-in.
# Build:  docker build -t s71-hub .
FROM golang:1.26-alpine AS go
ENV CGO_ENABLED=0 GOFLAGS=-trimpath
WORKDIR /src
COPY hub/go.mod hub/go.sum hub/
COPY apps/shelf/go.mod apps/shelf/go.sum apps/shelf/
COPY apps/shelf/transfer apps/shelf/transfer
COPY apps/fastdav/go.mod apps/fastdav/go.sum apps/fastdav/
COPY apps/syncking/go.mod apps/syncking/go.sum apps/syncking/
COPY desktop/go.mod desktop/go.sum desktop/
RUN cd hub && go mod download && cd ../apps/shelf && go mod download && cd ../fastdav && go mod download && cd ../syncking && go mod download \
 && cd /src/desktop && go mod download
COPY hub hub
COPY apps/shelf apps/shelf
COPY apps/fastdav apps/fastdav
COPY apps/syncking apps/syncking
COPY desktop desktop
ARG VERSION=dev
ARG BUILD=
RUN mkdir /out \
 && cd /src/hub && go build -ldflags="-s -w -X main.version=${VERSION} -X 'main.build=${BUILD}'" -o /out/hub . \
 && cd /src/apps/shelf && go build -ldflags="-s -w" -o /out/shelf . \
 && cd /src/apps/fastdav && go build -ldflags="-s -w" -o /out/fastdav . \
 && cd /src/apps/syncking && go build -ldflags="-s -w" -o /out/ ./cmd/syncking ./cmd/syncking-server \
 && cd /src/desktop && GOOS=windows GOARCH=amd64 go build -ldflags="-s -w -H windowsgui -X main.version=${VERSION}" -o /out/S71Hub.exe .

# The assistant's engine: llama.cpp's server, CPU only, with a build for each CPU generation
# (it picks the fastest one the server's CPU can run). Built without its web page and without
# HTTPS or download support: it only ever reads model files from disk. Same base image as below,
# so the libraries match.
FROM node:22-alpine AS llama
RUN apk add --no-cache build-base cmake git linux-headers
ARG LLAMA_COMMIT=cbaade73f34790b5c1df0127cb878bc1bc81e974
WORKDIR /src
RUN git init -q && git remote add origin https://github.com/ggml-org/llama.cpp \
 && git fetch -q --depth 1 origin ${LLAMA_COMMIT} && git checkout -q FETCH_HEAD
RUN cmake -S . -B build -DCMAKE_BUILD_TYPE=Release -DGGML_NATIVE=OFF -DGGML_BACKEND_DL=ON -DGGML_CPU_ALL_VARIANTS=ON \
      -DLLAMA_BUILD_TESTS=OFF -DLLAMA_BUILD_EXAMPLES=OFF -DLLAMA_BUILD_UI=OFF -DLLAMA_USE_PREBUILT_UI=OFF \
      -DLLAMA_OPENSSL=OFF -DLLAMA_BUILD_APP=OFF \
 && cmake --build build --target llama-server -j"$(nproc)" \
 && mkdir /out && cp build/bin/llama-server /out/ && find build/bin -name '*.so*' -exec cp -P {} /out/ \; \
 && strip --strip-unneeded /out/llama-server /out/*.so* 2>/dev/null; ls -la /out

# Radicale, the calendar and contacts server (hub/calendars.go), in a Python folder of its own. The
# versions and checksums are in calendars/requirements.txt. Same base image as below, so Python matches.
FROM node:22-alpine AS radicale
RUN apk add --no-cache python3 py3-pip
COPY calendars/requirements.txt /tmp/
RUN python3 -m venv --without-pip /opt/s71/radicale \
 && pip --python /opt/s71/radicale/bin/python3 install --no-cache-dir --require-hashes --only-binary :all: -r /tmp/requirements.txt

# Vaultwarden, the server for the Bitwarden apps (hub/vault.go): the official program and web page,
# as its makers publish them. Its licence is AGPL-3.0, and its source is at
# https://github.com/dani-garcia/vaultwarden and https://github.com/vaultwarden/vw_web_builds.
# New versions come by themselves, once they've been tried: .github/workflows/vaultwarden-update.yml.
FROM vaultwarden/server:1.38.0-alpine@sha256:2a74f1a9c84a5c51a516e506628b0ceadc4b86d59612857a724f4a0f91aa9707 AS vaultwarden
# maps from the scripts back to their source, for debugging: half of its size
RUN find /web-vault -name '*.map' -delete

# The app cleaner (hub/apkclean.go): a small Java program that takes trackers out of Android apps, with
# a Java of only the parts it uses. The libraries in it, with their checksums: apkclean/libs.txt.
FROM eclipse-temurin:21-jdk-alpine@sha256:c07bb82e004a166b5d3d63b84ad70e2e822f228505e2e0c0b8dfdc2890d22f13 AS apkclean
COPY apkclean /src
RUN /src/build.sh /out && rm -r /out/build && /out/java/bin/java --version

# The editor of the Notes page (apps/flowchat/editor): it's put together from its libraries, whose versions
# and checksums are in package-lock.json. Their licences come along, in licences.txt.
FROM node:22-alpine AS notes
COPY apps/flowchat/editor /src
RUN cd /src && npm ci --ignore-scripts --no-audit --no-fund && node build.mjs /out

# The scanner of Documents (scanner/): its engine, put together from its parts, and its models. A bent page is
# made flat with them, as a test. Their licences come along, in licences.txt.
FROM node:22-alpine AS scanner
ADD https://huggingface.co/DevWorld/flattener/resolve/1.1.0/gate.onnx https://huggingface.co/DevWorld/flattener/resolve/1.1.0/orient.onnx https://huggingface.co/DevWorld/flattener/resolve/1.1.0/dewarp.onnx /models/
COPY scanner /src
RUN cd /models && sha256sum -c /src/models.txt && cd /src && npm ci --ignore-scripts --no-audit --no-fund \
 && npm run check && SCANNER_MODELS=/models npm test && node build.mjs /models /out && chmod -R a+rX /out

FROM node:22-alpine
# ffmpeg: Shelf thumbnails and video; tzdata: TZ; ca-certificates: Unraid / *arr over HTTPS.
# libgomp: the assistant engine's threads; python3: Radicale.
# clamscan and freshclam: the malware check of the app cleaner (hub/apkmalware.go).
# tesseract, poppler and libheif: Documents reads papers with them, in English and Arabic (hub/documents_read.go).
RUN apk add --no-cache ffmpeg tzdata ca-certificates libgomp python3 \
      tesseract-ocr tesseract-ocr-data-eng tesseract-ocr-data-ara tesseract-ocr-data-osd poppler-utils libheif-tools clamav-scanner freshclam \
 && mkdir -p /config /backups /data/shelf /data/sync /data/dav /opt/s71/apps
COPY --from=go /out/hub /usr/local/bin/hub
COPY --from=go /out/shelf /opt/s71/apps/shelf/shelf
COPY --from=go /out/fastdav /opt/s71/apps/fastdav/fastdav
COPY --from=go /out/syncking /out/syncking-server /opt/s71/apps/syncking/
# The RaidPilot app for Windows, offered for download on the Clipboard page.
COPY --from=go /out/S71Hub.exe /opt/s71/desktop/S71Hub.exe
COPY --from=llama /out/ /opt/s71/llama/
COPY --from=radicale /opt/s71/radicale /opt/s71/radicale
COPY --from=apkclean /out /opt/s71/apkclean
COPY --from=scanner /out /opt/s71/scanner
COPY --from=vaultwarden /vaultwarden /opt/s71/apps/vaultwarden/vaultwarden
COPY --from=vaultwarden /web-vault /opt/s71/apps/vaultwarden/web-vault
RUN /opt/s71/radicale/bin/python3 -I -m radicale --version && /opt/s71/apps/vaultwarden/vaultwarden --version && /opt/s71/apkclean/java/bin/java --version && clamscan --version && freshclam --version
COPY apps/raidpilot/package.json /opt/s71/apps/raidpilot/package.json
COPY apps/raidpilot/src /opt/s71/apps/raidpilot/src
COPY apps/raidpilot/public /opt/s71/apps/raidpilot/public
COPY apps/flowchat/server.js apps/flowchat/notefiles.js apps/flowchat/notemore.js apps/flowchat/find.js /opt/s71/apps/flowchat/
COPY apps/flowchat/public /opt/s71/apps/flowchat/public
COPY --from=notes /out /opt/s71/apps/flowchat/public/notes/vendor
COPY apps/dialdeck /opt/s71/apps/dialdeck
# Private fixture-only Nextcloud import worker, bundled in this image with stdlib Python.
COPY migration-helper/migration.py migration-helper/review_migration.py migration-helper/lab_fixture.py migration-helper/docker_worker.py /opt/s71/migration/
RUN python3 -I -B -c "import sys; sys.path.insert(0, '/opt/s71/migration'); import migration, review_migration, lab_fixture, docker_worker"
ENV HUB_LISTEN=:8080 HUB_CONFIG_DIR=/config HUB_BACKUP_DIR=/backups HUB_APPS_DIR=/opt/s71/apps PUID=99 PGID=100 UMASK=000
EXPOSE 8080 8443 38400 38401 8180 8181 8182 8183 8184 8185 8186 853 51820/udp
VOLUME ["/config", "/backups"]
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s CMD ["hub", "healthcheck"]
STOPSIGNAL SIGTERM
ENTRYPOINT ["hub"]
