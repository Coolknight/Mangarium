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
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w" -o /out/mangarium ./cmd/mangarium

# ---- Runtime stage ----------------------------------------------------
FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata wget && \
    addgroup -S mangarium && adduser -S mangarium -G mangarium && \
    mkdir -p /library /data && chown -R mangarium:mangarium /library /data

COPY --from=backend /out/mangarium /usr/local/bin/mangarium

USER mangarium
ENV MANGARIUM_LIBRARY_ROOT=/library \
    MANGARIUM_DATA_DIR=/data \
    MANGARIUM_PORT=8080 \
    MANGARIUM_WORKERS=2 \
    MANGARIUM_LOG_LEVEL=info

VOLUME ["/library", "/data"]
EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD wget -qO- "http://127.0.0.1:${MANGARIUM_PORT}/api/health" || exit 1

ENTRYPOINT ["/usr/local/bin/mangarium"]
