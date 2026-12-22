# S71 Relay: run it on any machine outside your home with a public address.
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /relay .

FROM gcr.io/distroless/static-debian12:nonroot
LABEL org.opencontainers.image.source=https://github.com/elremeithi/s71-hub
COPY --from=build /relay /relay
WORKDIR /data
EXPOSE 8080 80 443
ENTRYPOINT ["/relay"]
