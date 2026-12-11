.PHONY: help install db-up db-down server reload daemon dev-web dev-desktop dev build build-server build-cli link-cli test typecheck docker-up docker-down

help:
	@echo "ton618 targets:"
	@echo "  make install      Install JS/TS dependencies via Bun and tidy Go modules"
	@echo "  make db-up        Start PostgreSQL 17 via Docker Compose"
	@echo "  make server       Build and run Go ton618-server locally (:8618, supports hot reload)"
	@echo "  make reload       Atomically rebuild ton618-server and hot-reload without interrupting turns"
	@echo "  make daemon       Run Go ton618-daemon edge node connecting to ws://127.0.0.1:8618/ws/nodes"
	@echo "  make dev-web      Run Vite Web SPA (:5178)"
	@echo "  make dev-desktop  Run Electron Desktop app"
	@echo "  make build-cli    Build the ton CLI (apps/cli/dist/cli.js)"
	@echo "  make link-cli     Build and link 'ton' into ~/.local/bin/ton"
	@echo "  make build        Build Go binaries + ton CLI + Web SPA + Desktop app"
	@echo "  make test         Run Go (-race) + Bun unit tests"
	@echo "  make typecheck    Run TypeScript checks across workspace"
	@echo "  make docker-up    One-click Docker Compose up (Postgres + Server + Web at :8618)"

install:
	bun install
	cd server && go mod tidy

db-up:
	docker compose up -d postgres

db-down:
	docker compose down

server: build-server
	cd server && ./bin/ton618-server

reload: build-server
	@ADDR="$${TON618_ADDR:-127.0.0.1:8618}"; \
	if curl -sf "http://$$ADDR/api/health" >/dev/null 2>&1; then \
		echo "Hot-reloading ton618-server on http://$$ADDR (active turns will keep draining)..."; \
		curl -sfS -X POST "http://$$ADDR/api/server/reload"; echo ""; \
	else \
		echo "No running ton618-server on http://$$ADDR; starting fresh..."; \
		cd server && ./bin/ton618-server; \
	fi

daemon:
	cd server && go run ./cmd/ton618-daemon --server ws://127.0.0.1:8618/ws/nodes

dev-web:
	bun run dev:web

dev-desktop:
	bun run dev:desktop

build-server:
	mkdir -p server/bin
	cd server && go build -o bin/ton618-server.new ./cmd/ton618-server && mv bin/ton618-server.new bin/ton618-server && go build -o bin/ton618-daemon.new ./cmd/ton618-daemon && mv bin/ton618-daemon.new bin/ton618-daemon

build-cli:
	bun run build:cli
	chmod +x apps/cli/dist/cli.js

link-cli: build-cli
	mkdir -p "$(HOME)/.local/bin"
	ln -sf "$(CURDIR)/apps/cli/dist/cli.js" "$(HOME)/.local/bin/ton"

build: build-server build-cli
	bun run build:web
	bun run build:desktop

test:
	cd server && go test -race ./...
	bun run test

typecheck:
	bun run typecheck

docker-up:
	docker compose up --build -d

docker-down:
	docker compose down
