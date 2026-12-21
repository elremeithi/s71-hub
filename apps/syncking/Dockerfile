# Syncking server (tracker + relay) or headless agent.
#   docker build -t syncking .
#   docker run -d -p 38380:38380 -p 38390:38390 syncking                       # tracker + relay
#   docker run -d -p 8888:8888 -v /data:/data -v syncking:/config syncking \
#       /syncking -headless -home /config -gui 0.0.0.0:8888                    # headless agent
# Agent options via environment: SYNCKING_GUI_USER, SYNCKING_GUI_PASSWORD,
# SYNCKING_PORT, and PUID / PGID / UMASK (as on Unraid).
FROM --platform=$BUILDPLATFORM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
ARG TARGETOS=linux
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags="-s -w -X syncking/internal/node.Version=$VERSION" -o /out/ ./cmd/...

FROM scratch
COPY --from=build /out/syncking /out/syncking-server /
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
EXPOSE 38380 38390 8888
ENTRYPOINT []
CMD ["/syncking-server", "run"]
