# syntax=docker/dockerfile:1
# Multi-stage Dockerfile: builds Web SPA (Bun + Vite), the `ton` CLI bundle, and the Go server &
# daemon -> minimal Alpine runtime

FROM oven/bun:1 AS web-builder
WORKDIR /app

COPY package.json bun.lock tsconfig.base.json ./
COPY packages/ui/package.json packages/ui/package.json
COPY packages/core/package.json packages/core/package.json
COPY packages/views/package.json packages/views/package.json
COPY apps/web/package.json apps/web/package.json
COPY apps/desktop/package.json apps/desktop/package.json
COPY apps/cli/package.json apps/cli/package.json

RUN bun install --frozen-lockfile

COPY packages ./packages
COPY apps/web ./apps/web
COPY apps/cli ./apps/cli

RUN bun run build:web \
 && bun run build:cli

FROM golang:1.25-alpine AS server-builder
WORKDIR /src/server

RUN apk add --no-cache git ca-certificates

COPY server/go.mod server/go.sum ./
RUN go mod download

COPY server ./
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/ton618-server ./cmd/ton618-server \
 && CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/ton618-daemon ./cmd/ton618-daemon

FROM alpine:3.21 AS runtime
RUN apk add --no-cache ca-certificates git openssh-client bash curl tzdata

WORKDIR /app
COPY --from=server-builder /out/ton618-server /usr/local/bin/ton618-server
COPY --from=server-builder /out/ton618-daemon /usr/local/bin/ton618-daemon
COPY --from=web-builder /app/apps/web/dist /app/web
# The `ton` CLI the server syncs into cloud sandboxes and machines at turn start (TON-347). The
# server finds it beside its binary: /usr/local/bin/../share/ton618/cli.js. One self-contained file.
COPY --from=web-builder /app/apps/cli/dist/cli.js /usr/local/share/ton618/cli.js

ENV TON618_ADDR=0.0.0.0:8618 \
    TON618_WEB_DIST=/app/web \
    TON618_EMBEDDED_LOCAL_NODE=true

EXPOSE 8618

HEALTHCHECK --interval=10s --timeout=3s --start-period=10s --retries=5 \
  CMD curl -fsS http://127.0.0.1:8618/api/health || exit 1

ENTRYPOINT ["/usr/local/bin/ton618-server"]
