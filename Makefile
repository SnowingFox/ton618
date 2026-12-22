.PHONY: release-daemon release-server sandbox-template-cli help install db-up db-down server dev-auth dev-mock dev-mock-web reload daemon dev-web dev-desktop dev build build-server build-cli link-cli check test test-go typecheck docker-up docker-down

help:
	@echo "ton618 targets:"
	@echo "  make install      Install JS/TS dependencies via Bun and tidy Go modules"
	@echo "  make db-up        Start PostgreSQL 17 via Docker Compose"
	@echo "  make server       Build and run Go ton618-server locally (:8618, supports hot reload)"
	@echo "  make dev-auth     Run ton618-server in full multi-tenant auth mode (TON618_AUTH_MODE=jwt, dev_log OTP on loopback)"
	@echo "  make dev-mock     Run a separate jwt server with developer mock sign-in personas (:8628, DB ton618_dev)"
	@echo "  make dev-mock-web Run Vite against dev-mock (:5179, sign-in required, no local secret)"
	@echo "  make reload       Atomically rebuild ton618-server and hot-reload without interrupting turns"
	@echo "  make daemon       Run Go ton618-daemon edge node connecting to ws://127.0.0.1:8618/ws/nodes"
	@echo "  make dev-web      Run Vite Web SPA (:5178)"
	@echo "  make dev-desktop  Run Electron Desktop app"
	@echo "  make build-cli    Build the ton CLI (apps/cli/dist/cli.js)"
	@echo "  make release-daemon  Build ton618-daemon for darwin/linux x arm64/amd64 + checksums + install.sh (dist/daemon)"
	@echo "  make release-server  Build linux ton618-server + the ton CLI bundle in the packaged layout (dist/server/{bin,share/ton618})"
	@echo "  make sandbox-template-cli  Copy the ton CLI bundle into the sandbox template build context (ton-cli/cli.js)"
	@echo "  make link-cli     Build and link 'ton' into ~/.local/bin/ton"
	@echo "  make build        Build Go binaries + ton CLI + Web SPA + Desktop app"
	@echo "  make check        Run repo hygiene checks (600-line file-size & @ton618/ui primitives ratchets)"
	@echo "  make test         Run Go (-race) + Bun unit tests + repo checks (Go uses a throwaway ton618_test_* database)"
	@echo "  make test-go      Run only the Go tests on a throwaway database (GO_TEST_ARGS='./internal/db/ -run X')"
	@echo "  make typecheck    Run TypeScript checks across workspace"
	@echo "  make docker-up    One-click Docker Compose up (Postgres + Server + Web at :8618)"

install:
	bun install
	cd server && go mod tidy

db-up:
	docker compose up -d postgres

db-down:
	docker compose down

# The server has no default database: DATABASE_URL wins, else the local one from `make db-up`.
LOCAL_DATABASE_URL ?= postgres://ton618:ton618@127.0.0.1:5438/ton618?sslmode=disable
WITH_DATABASE = DATABASE_URL="$${DATABASE_URL:-$(LOCAL_DATABASE_URL)}"

server: build-server
	cd server && $(WITH_DATABASE) ./bin/ton618-server

dev-auth: build-server
	cd server && $(WITH_DATABASE) TON618_AUTH_MODE=jwt TON618_EMAIL_PROVIDER=$${TON618_EMAIL_PROVIDER:-dev_log} TON618_EMAIL_SIGNIN=$${TON618_EMAIL_SIGNIN:-on} TON618_ALLOWED_ORIGINS="http://localhost:5178,http://127.0.0.1:5178,https://ton618.ai-skills.sh" ./bin/ton618-server

# Developer mock sign-in (docs/auth-and-product-setup.md "Developer mock sign-in"): a separate
# jwt server with /api/dev/auth/* personas on its own port and its own throwaway database
# (created on first run), so mock users never land in the live `ton618` database. The live
# :8618 server and `make dev-web` are untouched. Pair with `make dev-mock-web`.
DEV_MOCK_ADDR ?= 127.0.0.1:8628
DEV_MOCK_DATABASE_URL ?= postgres://ton618:ton618@127.0.0.1:5438/ton618_dev?sslmode=disable
DEV_MOCK_WEB_PORT ?= 5179

dev-mock: build-server
	cd server && TON618_AUTH_MODE=jwt TON618_DEV_AUTH=1 \
		TON618_ADDR="$(DEV_MOCK_ADDR)" \
		DATABASE_URL="$${DATABASE_URL:-$(DEV_MOCK_DATABASE_URL)}" \
		TON618_EMAIL_PROVIDER=$${TON618_EMAIL_PROVIDER:-dev_log} \
		TON618_EMAIL_SIGNIN=$${TON618_EMAIL_SIGNIN:-on} \
		TON618_EMBEDDED_LOCAL_NODE=$${TON618_EMBEDDED_LOCAL_NODE:-false} \
		TON618_ALLOWED_ORIGINS="http://localhost:$(DEV_MOCK_WEB_PORT),http://127.0.0.1:$(DEV_MOCK_WEB_PORT)" \
		./bin/ton618-server

# Vite against the dev-mock server: no local-owner secret injection (the browser must sign in).
dev-mock-web:
	cd apps/web && TON618_DEV_MOCK=1 TON618_API_TARGET="$${TON618_API_TARGET:-http://$(DEV_MOCK_ADDR)}" bunx vite --port $(DEV_MOCK_WEB_PORT)

reload: build-server
	@ADDR="$${TON618_ADDR:-127.0.0.1:8618}"; \
	if curl -sf "http://$$ADDR/api/health" >/dev/null 2>&1; then \
		echo "Hot-reloading ton618-server on http://$$ADDR (active turns will keep draining)..."; \
		SECRET_FILE="$${TON618_LOCAL_SECRET_FILE:-$$HOME/.ton618/local-secret}"; \
		if [ -r "$$SECRET_FILE" ]; then \
			curl -sfS -X POST -H "Authorization: Bearer $$(cat "$$SECRET_FILE")" "http://$$ADDR/api/server/reload"; \
		else \
			curl -sfS -X POST "http://$$ADDR/api/server/reload"; \
		fi; echo ""; \
	else \
		echo "No running ton618-server on http://$$ADDR; starting fresh..."; \
		cd server && $(WITH_DATABASE) ./bin/ton618-server; \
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

# Release assets for `curl -fsSL https://ton618.ai-skills.sh/install.sh | sh` (TON-89): static
# ton618-daemon binaries, their sha256 sums and the install script, in dist/daemon. Upload them
# to the GitHub release: gh release upload <tag> dist/daemon/* --clobber
# Self-updating daemons (TON-198) install these and check that `version` prints the release, so
# build them from the tagged commit.
DAEMON_DIST := dist/daemon
DAEMON_VERSION ?= $(shell cat server/cmd/ton618-daemon/VERSION 2>/dev/null || git describe --tags --always --dirty 2>/dev/null || echo dev)
release-daemon:
	rm -rf $(DAEMON_DIST) && mkdir -p $(DAEMON_DIST)
	for os in darwin linux; do for arch in arm64 amd64; do \
		(cd server && CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath \
			-ldflags "-s -w -X main.version=$(DAEMON_VERSION)" \
			-o ../$(DAEMON_DIST)/ton618-daemon-$$os-$$arch ./cmd/ton618-daemon) || exit 1; \
	done; done
	cp apps/site/public/install.sh $(DAEMON_DIST)/install.sh
	cd $(DAEMON_DIST) && shasum -a 256 ton618-daemon-* > ton618-daemon-checksums.txt
	@# A server hosting these itself (TON618_DOWNLOADS_DIR/daemon) offers this version (TON-198).
	echo "$(DAEMON_VERSION)" > $(DAEMON_DIST)/ton618-daemon-version.txt
	@cat $(DAEMON_DIST)/ton618-daemon-checksums.txt

build-cli:
	bun run build:cli
	chmod +x apps/cli/dist/cli.js

# A packaged server (TON-347): dist/server/bin/ton618-server-linux-<arch> beside
# dist/server/share/ton618/cli.js, the `ton` CLI the server syncs into cloud sandboxes and
# machines. Install both keeping that layout (<bin dir>/../share/ton618/cli.js), or point
# TON618_CLI_BUNDLE at the bundle. The server logs which bundle it found at boot.
SERVER_DIST := dist/server
SERVER_REVISION ?= $(shell git rev-parse --short=12 HEAD 2>/dev/null || echo dev)
release-server: build-cli
	rm -rf $(SERVER_DIST) && mkdir -p $(SERVER_DIST)/bin $(SERVER_DIST)/share/ton618
	for arch in amd64 arm64; do \
		(cd server && CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath \
			-ldflags "-s -w -X github.com/SnowingFox/ton618/server/internal/api.ServerRevision=$(SERVER_REVISION)" \
			-o ../$(SERVER_DIST)/bin/ton618-server-linux-$$arch ./cmd/ton618-server) || exit 1; \
	done
	install -m 0644 apps/cli/dist/cli.js $(SERVER_DIST)/share/ton618/cli.js
	cd $(SERVER_DIST) && shasum -a 256 bin/* share/ton618/cli.js

# The sandbox template bakes a `ton` CLI as a fallback for servers without a bundle; the
# per-turn sync replaces it with the server's own. Run before building the template image.
sandbox-template-cli: build-cli
	install -m 0644 apps/cli/dist/cli.js sandbox/templates/ubuntu-24-04/ton-cli/cli.js

link-cli: build-cli
	mkdir -p "$(HOME)/.local/bin"
	ln -sf "$(CURDIR)/apps/cli/dist/cli.js" "$(HOME)/.local/bin/ton"

build: build-server build-cli
	bun run build:web
	bun run build:desktop

check:
	bun run check

# Go tests read only TON618_TEST_DATABASE_URL and refuse the live `ton618` database (TON-193);
# scripts/go-test.sh creates and drops a ton618_test_* database unless you pass your own.
test: test-go
	bun run test
	bun run check

test-go:
	./scripts/go-test.sh

typecheck:
	bun run typecheck

docker-up:
	docker compose up --build -d

docker-down:
	docker compose down

# Cloud sandboxes get their agent from the server's downloads dir: `make release-daemon` builds
# the linux daemons + checksums into dist/daemon; copy them to TON618_DOWNLOADS_DIR/daemon
# (docs/cloud/CONTRACT.md). The docker machine image is retired (TON-207).
