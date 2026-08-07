# syntax=docker/dockerfile:1

# ---- Frontend build stage ------------------------------------------------
FROM node:22-alpine AS frontend
WORKDIR /src/web
COPY web/package.json web/package-lock.json* ./
RUN npm ci
COPY web/ ./
RUN npm run build

# ---- Go build stage -------------------------------------------------------
FROM golang:1.25-alpine AS backend
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# Overwrite the placeholder web/dist with the real build before go:embed
# (in web/embed.go) picks it up during `go build`.
COPY --from=frontend /src/web/dist ./web/dist
ARG TARGETOS=linux
ARG TARGETARCH=amd64
# Baked into the binary and exposed via GET /api/health + the web UI so
# it's always possible to confirm exactly which commit a running
# container is built from, instead of inferring it from behavior. Passed
# in by CI as the commit sha (see .github/workflows/docker-publish.yml);
# defaults to "dev" for a plain local `docker build`.
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/mangarium ./cmd/mangarium

# ---- Runtime stage ----------------------------------------------------
FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata wget su-exec

COPY --from=backend /out/mangarium /usr/local/bin/mangarium
COPY docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh
RUN chmod +x /usr/local/bin/docker-entrypoint.sh

# No fixed non-root user/USER directive: the image starts as root and
# docker-entrypoint.sh drops to PUID:PGID (default 1000:1000, override to
# match whoever owns your library on the host) before running Mangarium,
# so it can always write to bind-mounted volumes regardless of who Docker
# auto-created them as.
ENV MANGARIUM_LIBRARY_ROOT=/library \
    MANGARIUM_DATA_DIR=/data \
    MANGARIUM_PORT=8080 \
    MANGARIUM_WORKERS=2 \
    MANGARIUM_LOG_LEVEL=info \
    PUID=1000 \
    PGID=1000

VOLUME ["/library", "/data"]
EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD wget -qO- "http://127.0.0.1:${MANGARIUM_PORT}/api/health" || exit 1

ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]
