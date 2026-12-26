# OpenAtlas server image built from source (Linux, CGO-free static Go binary + embedded web UI).
# Build from the project root:
#   docker build -f deploy/Dockerfile -t openatlas:1.0.0-rc3 .

FROM golang:1.26-alpine AS build
WORKDIR /src

# go.mod / go.sum first for layer caching.
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -trimpath -ldflags="-s -w" -o /out/openatlas ./cmd/openatlas

FROM alpine:3.21
# alpine:3.21 already ships ca-certificates-bundle and BusyBox wget; no runtime-stage apk needed.
RUN addgroup -S -g 10001 openatlas \
    && adduser -S -D -H -u 10001 -G openatlas openatlas \
    && mkdir -p /data \
    && chown -R openatlas:openatlas /data

COPY --from=build /out/openatlas /usr/local/bin/openatlas

USER openatlas:openatlas
ENV OPENATLAS_DATA_DIR=/data \
    OPENATLAS_LISTEN=0.0.0.0:8080 \
    OPENATLAS_REFRESH_HOURS=12
VOLUME ["/data"]
EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:8080/api/health || exit 1

ENTRYPOINT ["/usr/local/bin/openatlas"]
CMD ["serve"]
