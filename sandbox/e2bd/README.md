# `e2bd`: Lightweight E2B-Compatible Control Plane (Docker Fallback)

`e2bd` is a zero-dependency Go E2B-compatible sandbox control plane and edge
proxy backed by Docker Engine (and upstream E2B `envd` inside each container).

Use `e2bd` on bare-metal or VM Linux hosts that **do not have `/dev/kvm`** or
run an **older kernel (< 6.8) / cgroup v1**. On Linux hosts **with KVM**, prefer
full Firecracker microVMs via [`../bare-metal/`](../bare-metal/) (E2B Embed).

## Architecture

- **In-sandbox daemon (`envd`):** Uses the real Apache-2.0 `envd` built from
  [`../e2b-runtime/packages/envd/`](../e2b-runtime/packages/envd/) with our small
  [`envd-docker.patch`](../templates/ubuntu-24-04/envd-docker.patch)
  (`ENVD_FORWARD_IP=auto`), run with `-isnotfc -no-cgroups`. Gives identical
  Connect-RPC process, PTY, filesystem, `/files`, and `/health` APIs.
- **Control plane & proxy (`e2bd`):** Pure Go standard library, single binary,
  atomic JSON state file (`/var/lib/e2bd/state/state.json`), live-reloaded
  `/etc/e2bd/templates.json` and `/etc/e2bd/api-keys`, and automatic
  reconciliation across restarts (`KillMode=process` keeps running sandboxes
  alive during `e2bd` upgrades).
- **Pause & snapshots (filesystem-only):**
  - `POST /sandboxes/{id}/pause` stops the container while keeping its writable
    layer (`pauseMode: "filesystem"`). Set `E2B_MEMORY_SNAPSHOTS=false` in
    `ton618`.
  - `POST /sandboxes/{id}/snapshots` runs `docker commit` into
    `e2b-snap/<templateID>:<buildID>` with LRU disk-cap eviction and unused-TTL
    cleanup.
- **Isolation:** Unprivileged containers (`CapDrop: ALL`, minimal `CapAdd`,
  `no-new-privileges`, `icc=false`, IPv6 disabled, `pids=4096`, `nofile=65536`,
  per-sandbox `StorageOpt size=<disk>M` on XFS `pquota`), plus managed
  `iptables` chains (`E2B-SANDBOX`, `E2B-SANDBOX-IN`, `E2B-API`) blocking
  RFC1918 / CGNAT / loopback / link-local metadata egress and host ports.
- **Optional gVisor (`runsc`):** Set `E2BD_RUNTIME=runsc` to isolate new
  sandboxes with gVisor (`--platform=systrap --overlay2=none`; `e2bd` writes
  `/etc/resolv.conf` via `envd` before `/init` because gVisor's netstack cannot
  reach Docker's `127.0.0.11`). Expect ~2–4x slower metadata-heavy filesystem
  workloads compared to `runc`.

## Implemented E2B Endpoints

- `GET /health`, `GET /healthz`
- `POST /v2/sandboxes`, `POST /sandboxes` (`Idempotency-Key`, `network.allowPublicTraffic`, `hostname`)
- `GET /v2/sandboxes`, `GET /sandboxes`, `GET /sandboxes/{id}`, `DELETE /sandboxes/{id}`
- `POST /sandboxes/{id}/timeout`, `/refreshes`, `/pause`, `/resume`, `/connect`, `POST /v2/sandboxes/{id}/connect`
- `GET /sandboxes/{id}/metrics`, `GET /sandboxes/metrics` (10s background ring-buffer sampler)
- `GET /v2/sandboxes/{id}/logs`, `GET /sandboxes/{id}/logs`
- `POST /sandboxes/{id}/snapshots`, `GET /snapshots`
- `GET /templates/aliases/{alias}` (exposes `os` + `capabilities` for `ton618` Desktop/Shell detection)
- `GET /templates/{id}`, `DELETE /templates/{id}`, `DELETE /templates/tags`
- Sandbox HTTP + WebSocket traffic proxy via `E2b-Sandbox-Id` + `E2b-Sandbox-Port` headers or `<port>-<id>.<domain>` Host, enforcing `e2b-traffic-access-token` on non-`envd` ports when `allowPublicTraffic: false`.

## Build & Test

```bash
cd sandbox/e2bd
go vet ./...
go test -race ./...

# Cross-compile static Linux binary:
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o e2bd .
```

## Deploy on a Linux Host

1. Configure Docker on an XFS filesystem mounted with `pquota` (needed for
   per-container `--storage-opt size=…`) and `"live-restore": true` in
   `/etc/docker/daemon.json`.
2. Build the Ubuntu 24.04 template image on the host (see
   [`../templates/ubuntu-24-04/README.md`](../templates/ubuntu-24-04/README.md)).
3. Install binary, config, API keys, and systemd units:
   ```bash
   sudo install -m 0755 e2bd /usr/local/bin/e2bd
   sudo install -d -m 0700 /etc/e2bd /var/lib/e2bd/state
   sudo install -m 0600 deploy/e2bd.env.example /etc/e2bd/e2bd.env
   sudo install -m 0644 deploy/templates.json.example /etc/e2bd/templates.json
   printf 'e2b_%s\n' "$(openssl rand -hex 24)" | sudo tee /etc/e2bd/api-keys >/dev/null
   sudo chmod 0600 /etc/e2bd/api-keys
   sudo install -m 0644 deploy/e2bd.service /etc/systemd/system/e2bd.service
   sudo systemctl daemon-reload
   sudo systemctl enable --now e2bd
   ```
4. Wire `ton618-server`:
   ```env
   TON618_CLOUD_PROVIDER=e2b
   E2B_API_KEY=e2b_<from /etc/e2bd/api-keys>
   E2B_API_URL=https://sandbox.example.com
   E2B_SANDBOX_URL=https://sandbox.example.com
   E2B_MEMORY_SNAPSHOTS=false
   TON618_E2B_TEMPLATE=ton618-agent
   TON618_E2B_DESKTOP=auto
   ```
5. Verify with [`../templates/ubuntu-24-04/template_smoke.py`](../templates/ubuntu-24-04/template_smoke.py).
