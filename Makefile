.PHONY: help install db-up db-down server dev-auth dev-mock dev-mock-web reload daemon dev-web dev-desktop dev build build-server build-cli link-cli test typecheck docker-up docker-down machine-daemon machine-image machine-template-agent37

help:
	@echo "ton618 targets:"
	@echo "  make install      Install JS/TS dependencies via Bun and tidy Go modules"
	@echo "  make db-up        Start PostgreSQL 17 via Docker Compose"
	@echo "  make server       Build and run Go ton618-server locally (:8618, supports hot reload)"
	@echo "  make dev-auth     Run ton618-server in full multi-tenant auth mode (TON618_AUTH_MODE=jwt, dev_log OTP)"
	@echo "  make dev-mock     Run a separate jwt server with developer mock sign-in personas (:8628, DB ton618_dev)"
	@echo "  make dev-mock-web Run Vite against dev-mock (:5179, sign-in required, no local secret)"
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
	@echo "  make machine-image  Build the cloud machine image ton618/machine:latest (daemon + ton CLI + Claude Code)"
	@echo "  make machine-template-agent37  Publish the machine image as agent37 template \$$TON618_AGENT37_TEMPLATE (cloud build; needs TON618_AGENT37_API_KEY)"

install:
	bun install
	cd server && go mod tidy

db-up:
	docker compose up -d postgres

db-down:
	docker compose down

server: build-server
	cd server && ./bin/ton618-server

dev-auth: build-server
	cd server && TON618_AUTH_MODE=jwt TON618_EMAIL_PROVIDER=$${TON618_EMAIL_PROVIDER:-dev_log} TON618_ALLOWED_ORIGINS="http://localhost:5178,http://127.0.0.1:5178,https://ton618.ai-skills.sh" ./bin/ton618-server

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

# --- Cloud machine image (docs/machines/PLAN.md "Base image") ---
MACHINE_IMAGE ?= ton618/machine:latest
MACHINE_BIN := deploy/machines/bin
# The daemon is built for the architecture of the Docker daemon that will run the machines.
MACHINE_ARCH ?= $(shell docker version --format '{{.Server.Arch}}' 2>/dev/null || go env GOARCH)
MACHINE_VERSION ?= $(shell git describe --always --dirty 2>/dev/null || echo dev)

# Cross-compile ton618-daemon for linux/$(MACHINE_ARCH) and stage the `ton` CLI bundle with a
# package.json pinning the runtime deps bun resolved (installed with npm inside the image).
machine-daemon:
	mkdir -p $(MACHINE_BIN)/ton-cli
	cd server && CGO_ENABLED=0 GOOS=linux GOARCH=$(MACHINE_ARCH) go build -trimpath \
		-ldflags "-s -w -X main.version=$(MACHINE_VERSION)" -o ../$(MACHINE_BIN)/ton618-daemon ./cmd/ton618-daemon
	bun run build:cli
	cp apps/cli/dist/cli.js $(MACHINE_BIN)/ton-cli/cli.js
	node -e 'const path=require("path");const pkg=require("./apps/cli/package.json");const deps={};for(const [n,v] of Object.entries(pkg.dependencies||{})){if(String(v).startsWith("workspace:"))continue;let ver=v;try{ver=require(path.join(path.dirname(require.resolve(n+"/package.json",{paths:["apps/cli"]})),"package.json")).version}catch{}deps[n]=ver}require("fs").writeFileSync("$(MACHINE_BIN)/ton-cli/package.json",JSON.stringify({name:"@ton618/cli",private:true,type:pkg.type||"module",bin:{ton:"./cli.js"},dependencies:deps},null,2)+"\n")'

machine-image: machine-daemon
	docker build -t $(MACHINE_IMAGE) deploy/machines
	docker image prune -f --filter label=org.opencontainers.image.title="ton618 machine" >/dev/null

# Publish the same image context as an agent37 workspace template (docs/machines/PLAN.md
# "agent37 provider"): agent37 builds the Dockerfile in its cloud (linux/amd64 only), so the
# daemon is cross-compiled for amd64 whatever this machine is. Costs agent37 storage; needs
# TON618_AGENT37_API_KEY. DRY_RUN=1 packs the context and prints the requests only.
AGENT37_TEMPLATE ?= $(or $(TON618_AGENT37_TEMPLATE),ton618-machine)
machine-template-agent37:
	$(MAKE) machine-daemon MACHINE_ARCH=amd64
	scripts/agent37-template-build.sh deploy/machines "$(AGENT37_TEMPLATE)"
