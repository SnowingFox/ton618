# Bare-Metal KVM / Firecracker Deployment (E2B Embed)

Deploy and operate the full upstream **E2B Embed** stack
([`../e2b-runtime/embed/`](../e2b-runtime/embed/)) on your own bare-metal Linux
hosts (Ubuntu 24.04 LTS or Debian 12+ with KVM). Each sandbox runs inside an
isolated **Firecracker microVM** with full memory + filesystem pause/resume and
named snapshot support.

> **No `/dev/kvm` or older kernel (< 6.8)?** Use the Docker fallback control
> plane in [`../e2bd/`](../e2bd/) instead.

## Contents

| Path | Purpose |
|---|---|
| [`preflight.sh`](./preflight.sh) | Host pre-flight checker (`/dev/kvm`, `vmx`/`svm`, kernel, cgroup v2, disk/FS, RAM/hugepages, NIC/MTU, Docker) |
| [`compose.yaml`](./compose.yaml) | Bare-metal Docker Compose entrypoint (includes `../e2b-runtime/embed/compose/compose.yaml`) |
| [`.env.example`](./.env.example) | Pinned E2B Embed versions + bare-metal `HUGEPAGES`, `NBDS_MAX`, limits, and OTEL defaults |
| [`sysctl/90-ton618-e2b.conf`](./sysctl/90-ton618-e2b.conf) | Kernel networking, conntrack, neighbour-table, and fd/inotify tuning |
| [`firewall/apply-iptables.sh`](./firewall/apply-iptables.sh) | Hardens the 9 internal-only Embed ports (`5008`, etc.), allowlists clients on `3000`/`3002`, and blocks RFC1918/metadata egress |
| [`firewall/e2b-bare-metal.nft`](./firewall/e2b-bare-metal.nft) | Equivalent native `nftables` ruleset |
| [`nginx/e2b-edge.conf.example`](./nginx/e2b-edge.conf.example) | TLS reverse proxy config with WebSocket & Connect-RPC streaming settings for Shell & Desktop |
| [`systemd/`](./systemd/) | Reboot-safe `e2b-embed.service` + nightly `e2b-backup.{sh,service,timer}` |

## 1. Prerequisites & Host Sizing

- **OS:** Ubuntu 24.04 LTS (recommended) or Debian 12+ on dedicated bare-metal `x86_64` or `aarch64`
- **Kernel:** Linux `>= 6.8` (`x86_64`) or `>= 6.10` (`aarch64`, required for `userfaultfd` write-protect; install `linux-generic-hwe-24.04`), 4 KiB page size, `glibc >= 2.34`, `cgroup v2`
- **Hardware virtualization:** Intel VT-x (`vmx`) / AMD-V (`svm`) enabled in BIOS/UEFI with `/dev/kvm`, `/dev/net/tun`, and `nbd` kernel module available
- **Docker:** Docker Engine `>= 27` with Docker Compose plugin `>= 2.24`
- **Host packages:** `sudo apt-get update && sudo apt-get install -y iptables rsync e2fsprogs iproute2 python3-venv`
- **Storage:** Fast NVMe/SSD (`ext4`, `xfs`, or `btrfs`) mounted at `/var/lib/e2b` (`>= 200 GiB` recommended for templates & snapshots)

### HugePages Sizing for `ton618`

Firecracker reserves each running sandbox's entire guest RAM from the 2 MiB
HugePages pool (`HUGEPAGES * 2 MiB`). `ton618`'s default **Large** size is
**4 vCPU / 8 GiB RAM = 4,096 hugepages**, and taking a live snapshot temporarily
requires one extra sandbox's memory:

| Host RAM | Reserve for OS + Stores | `HUGEPAGES` (2 MiB) | Pool Size | Concurrent 8 GiB Large Sandboxes (+1 snapshot headroom) |
|---|---|---|---|---|
| 32 GiB | 8 GiB | `12288` | 24 GiB | 2 (+1) |
| 64 GiB | 16 GiB | `24576` | 48 GiB | 5 (+1) |
| 128 GiB | 24 GiB | `53248` | 104 GiB | 12 (+1) |
| 256 GiB | 32 GiB | `114688` | 224 GiB | 27 (+1) |
| 512 GiB | 64 GiB | `229376` | 448 GiB | 55 (+1) |

> Upstream E2B Embed ships `HUGEPAGES=2048` (4 GiB), which fits only 512 MiB
> `base` sandboxes. Always raise `HUGEPAGES` in `.env` before running `ton618`
> 8 GiB Large sandboxes.

## 2. Step-by-Step Deployment

### Step 1: Run pre-flight checks

```bash
./sandbox/bare-metal/preflight.sh
```

Fix any `[FAIL]` items before continuing.

### Step 2: Apply bare-metal sysctl & firewall hardening

```bash
sudo install -m 0644 sandbox/bare-metal/sysctl/90-ton618-e2b.conf /etc/sysctl.d/90-ton618-e2b.conf
sudo sysctl --system

# Guard internal E2B ports (especially unauthenticated orchestrator gRPC :5008)
# and restrict :3000 / :3002 to your ton618-server IP(s) or reverse-proxy subnet:
TRUSTED_CLIENT_CIDRS="10.20.0.10/32" \
  sudo -E ./sandbox/bare-metal/firewall/apply-iptables.sh
```

On hosts using native `nftables`, customize `trusted_clients_v4` and
`forward_egress` in [`firewall/e2b-bare-metal.nft`](./firewall/e2b-bare-metal.nft)
and load it via `sudo nft -f /etc/nftables.d/e2b-bare-metal.nft`.

### Step 3: Configure `.env` and start E2B Embed

```bash
cd sandbox/bare-metal
cp .env.example .env
chmod 600 .env
# Edit HUGEPAGES, NBDS_MAX, MAX_SANDBOXES_PER_NODE, and pin secrets:
#   TEAM_API_KEY=e2b_$(openssl rand -hex 24)
#   ADMIN_TOKEN=$(openssl rand -hex 32)
#   SANDBOX_ACCESS_TOKEN_HASH_SEED=$(openssl rand -hex 32)
docker compose up -d --wait
```

Retrieve the generated/pinned SDK environment variables:

```bash
docker compose exec ready cat /run/e2b/sdk.env
```

### Step 4: Raise team limits in E2B Postgres

E2B Embed defaults to `10` concurrent sandboxes and a `1h` max lifetime. Align
them with `ton618`'s 24h `TON618_CLOUD_MAX_RUN` and your node capacity (takes
effect in the API within 5 minutes):

```bash
docker compose exec postgres psql -U postgres \
  -c "UPDATE public.default_limits SET concurrent_sandboxes = 100, max_length_hours = 24" \
  -c "UPDATE public.project_limits SET concurrent_sandboxes = 100, max_length_hours = 24"
```

### Step 5: Verify with smoke test and install systemd unit

```bash
docker compose --profile test run --rm smoke

# Persist across host reboots (re-runs host-setup to recreate /var/run/netns & TCPMSS):
sudo install -m 0644 systemd/e2b-embed.service /etc/systemd/system/e2b-embed.service
sudo systemctl daemon-reload
sudo systemctl enable e2b-embed.service
```

### Step 6: Build the custom `ton618-agent` template

Build our Ubuntu 24.04 + zsh + Chrome + on-demand XFCE/VNC template from
[`../templates/ubuntu-24-04/`](../templates/ubuntu-24-04/) using E2B's template
builder (`--target base`, since E2B Embed injects its own Firecracker `envd`
from `/fc-envd/envd`) and publish it under the alias `ton618-agent`. See
[`../templates/ubuntu-24-04/README.md`](../templates/ubuntu-24-04/README.md).

## 3. Wiring `ton618` to Bare-Metal E2B

Configure `ton618-server` via environment variables (seeds the read-only
`default` service) OR via **Admin -> Cloud Services** (`POST /api/admin/cloud/services`).

### Option A: Single-Endpoint Header Routing (Recommended for E2B Embed)

E2B Embed's `client-proxy` (`:3002`) natively routes every sandbox port using
the `E2b-Sandbox-Id` and `E2b-Sandbox-Port` headers — no wildcard DNS required:

```env
TON618_CLOUD_PROVIDER=e2b
E2B_API_KEY=e2b_<your-team-api-key>
E2B_API_URL=https://api.sandbox.example.com        # -> host :3000
E2B_SANDBOX_URL=https://sandbox.example.com        # -> host :3002 (header routing)
E2B_MEMORY_SNAPSHOTS=true
TON618_E2B_TEMPLATE=ton618-agent
TON618_E2B_DESKTOP=auto
TON618_E2B_DESKTOP_PORT=6080
# Optional private CA bundle when using internal PKI:
# TON618_E2B_CA_FILE=/etc/ton618/sandbox-ca.pem
```

On a trusted private LAN/VPN without TLS termination, plain `http://<host-ip>:3000`
and `http://<host-ip>:3002` are also supported by `ton618`.

### Option B: Wildcard Subdomain Routing (`E2B_DOMAIN`)

If you have wildcard DNS (`*.sandbox.example.com`) and a wildcard TLS cert
pointing to `:3002`, omit `E2B_SANDBOX_URL` and set `E2B_DOMAIN`:

```env
TON618_CLOUD_PROVIDER=e2b
E2B_API_KEY=e2b_<your-team-api-key>
E2B_API_URL=https://api.sandbox.example.com
E2B_DOMAIN=sandbox.example.com
E2B_MEMORY_SNAPSHOTS=true
TON618_E2B_TEMPLATE=ton618-agent
```

`ton618` then dials `https://<port>-<sandboxID>.sandbox.example.com` for both
envd (`49983`) and desktop websockify (`6080`).

### Direct WebSocket & Streaming Proxy Requirements (Shell & Desktop)

Browsers **never** connect directly to the E2B host. All browser traffic flows
through `ton618-server`:

1. **Shell tab (`GET /ws/cloud/sandboxes/{id}/shell`)**: `ton618-server` opens a
   streaming Connect-RPC HTTP/1.1 connection (`application/connect+json`) to
   `envd` port `49983` (`E2b-Sandbox-Port: 49983`, `X-Access-Token`).
2. **Desktop tab (`GET /ws/cloud/sandboxes/{id}/desktop`)**: `ton618-server`
   invokes `/usr/local/bin/ton618-desktop start` via `envd`, then upgrades a
   full-duplex WebSocket to `websockify` port `6080` (`GET /websockify`,
   `E2b-Sandbox-Port: 6080`) while injecting `e2b-traffic-access-token`
   server-side (`allowPublicTraffic: false` guarantees direct unauthenticated
   requests to `:6080` return `403`).

Any reverse proxy placed between `ton618-server` and E2B Embed **must**:

- Use **HTTP/1.1** upstream with `Upgrade` and `Connection: upgrade` headers preserved (see [`nginx/e2b-edge.conf.example`](./nginx/e2b-edge.conf.example)).
- Disable response and request buffering (`proxy_buffering off; proxy_request_buffering off;`) so interactive PTY keystrokes and VNC frames stream without lag.
- Set idle read/send timeouts to `>= 3600s` (default 60s nginx timeouts will drop idle Shell and Desktop tabs).
- Allow upstream WebSocket frames up to `16 MiB` (4K VNC framebuffer updates) and HTTP bodies up to `256 MiB` (envd `/files` transfers).
- Preserve `E2b-Sandbox-Id`, `E2b-Sandbox-Port`, `X-Access-Token`, `e2b-traffic-access-token`, `X-API-Key`, and `X-Request-Id` headers untouched.

## 4. Observability & Prometheus Metrics Scraping

E2B Embed ships with two complementary telemetry layers:

1. **Built-in OpenTelemetry collector (`COMPOSE_PROFILES=otel`)**:
   - Enabled in `.env.example` (`E2B_OTEL_COLLECTOR_GRPC_ENDPOINT=127.0.0.1:4317`).
   - Collects `e2b.*` metrics from `api`, `orchestrator`, and `client-proxy` and
     writes them into ClickHouse (`sandbox_metrics_gauge`, `team_metrics_gauge`,
     `team_metrics_sum`), powering `GET /sandboxes/{id}/metrics` in `ton618`.
   - Health check: `curl -sf http://127.0.0.1:13133`.
2. **Prometheus scraping**:
   - **Option 1 (Push OTLP -> Prometheus):** Start Prometheus with
     `--web.enable-otlp-receiver` (or run an external `otelcol` with the
     `prometheus` exporter on `:8889` / `prometheusremotewrite` exporter) and set
     `E2B_OTEL_COLLECTOR_GRPC_ENDPOINT=<collector-host>:4317` (commenting out
     `COMPOSE_PROFILES=otel`), or add a `prometheus` exporter block to
     `sandbox/e2b-runtime/embed/compose/config/otel/otel-collector.yaml`.
   - **Option 2 (Host & hardware metrics via `node_exporter`):** Run Prometheus
     `node_exporter` on the bare-metal host (bound to the private management NIC)
     and alert on:
     - HugePages exhaustion: `node_memory_HugePages_Free / node_memory_HugePages_Total < 0.15`
     - Disk headroom on `/var/lib/e2b`: `node_filesystem_avail_bytes{mountpoint="/var/lib/e2b"} / node_filesystem_size_bytes < 0.15`
     - Conntrack saturation: `node_nf_conntrack_entries / node_nf_conntrack_entries_limit > 0.8`
     - E2B service health probes: `http://127.0.0.1:3000/health`, `http://127.0.0.1:3003/`, `http://127.0.0.1:5008/health`, `http://127.0.0.1:44313/health` (Vector).
3. **Logs:** Sandbox & template-build logs flow through Vector (`127.0.0.1:30006`)
   into ClickHouse `sandbox_logs` (7-day retention). Container logs are capped at
   `5 x 50 MiB` per service.

## 5. Backup & Restore

Running sandboxes are stateless/ephemeral in `ton618` (code is pushed to git
branches before timeout kill). What must be backed up is the **control-plane
state**: PostgreSQL (`teams`, API keys, templates, limits), the `seed-state`
volume (`/run/e2b/team-api-key` + `/run/e2b/api.env`), and `.env` / host configs.

### Enable nightly backups

```bash
sudo install -m 0644 systemd/e2b-backup.service /etc/systemd/system/
sudo install -m 0644 systemd/e2b-backup.timer /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now e2b-backup.timer

# Trigger an immediate test backup:
sudo systemctl start e2b-backup.service
ls -lh /var/backups/e2b-embed/
```

### Restore procedure (tested drill)

```bash
ARCHIVE=/var/backups/e2b-embed/e2b-embed-<timestamp>.tar.gz
RESTORE_DIR="$(mktemp -d)"
tar -xzf "$ARCHIVE" -C "$RESTORE_DIR"

cd /opt/ton618/sandbox/bare-metal
cp "${RESTORE_DIR}/config/.env" .env && chmod 600 .env
docker compose up -d postgres

# Restore PostgreSQL custom-format dump:
docker compose exec -T postgres pg_restore -U postgres -d postgres --clean --if-exists \
  < "${RESTORE_DIR}/postgres.dump"

# Restore seed-state secrets (keeps TEAM_API_KEY and SANDBOX_ACCESS_TOKEN_HASH_SEED identical):
docker compose run --rm --no-deps --entrypoint sh api-secrets -c \
  'tar -xf - -C /run/e2b' < "${RESTORE_DIR}/seed-state.tar"

# Bring up the full stack (rebuilds/verifies Firecracker artifacts):
docker compose up -d --wait
rm -rf "$RESTORE_DIR"
```

> `/var/lib/e2b/storage/templates` is rebuildable from your template definitions
> and `ton618` prebuilds. If you want faster disaster recovery without
> rebuilding templates, replicate `/var/lib/e2b/storage/templates` with `rsync`
> or ZFS/LVM snapshots separately.

## 6. Zero-Downtime Upgrade Runbook

### A. Control-plane-only upgrade (`api`, `client-proxy`, `dashboard`) — Single Node

Updating `api`, `client-proxy`, or `dashboard` without changing the orchestrator
pin keeps all running Firecracker VMs alive:

```bash
cd /opt/ton618/sandbox/bare-metal
# 1. Back up Postgres + secrets first:
sudo ./systemd/e2b-backup.sh

# 2. Update E2B_API_IMAGE / E2B_CLIENT_PROXY_IMAGE / E2B_DASHBOARD_IMAGE in .env
#    and pull the new images ahead of time:
docker compose pull api db-migrator client-proxy dashboard

# 3. Apply DB migrations (backward-compatible), then recreate API & proxy only:
docker compose run --rm db-migrator
docker compose up -d --no-deps --force-recreate api
# Wait until `curl -sf http://127.0.0.1:3000/health` returns 200, then:
docker compose up -d --no-deps --force-recreate client-proxy dashboard
```

### B. Full stack / Orchestrator / Kernel upgrade — Multi-Node Zero-Downtime Drain

Restarting `orchestrator` on a single machine terminates sandboxes on that host
(a single Firecracker node cannot live-migrate VMs locally). Achieve **true zero
user-facing downtime** by running two bare-metal hosts registered in `ton618`'s
multi-service `cloud_services` table (**Admin -> Cloud Services**):

1. **Drain Node A in `ton618`:** Disable Node A (`PATCH /api/admin/cloud/services/{nodeA} {"enabled": false}`).
   - All **new** sandbox creates immediately route to Node B (`priority` order).
   - Existing sandboxes pinned to Node A keep running turns normally until they
     commit/push WIP and idle-kill (default 5 min after last turn).
2. **Wait for Node A to empty:**
   ```bash
   # On Node A, verify 0 running sandboxes:
   curl -sf -H "X-API-Key: $E2B_API_KEY" http://127.0.0.1:3000/v2/sandboxes?state=running | jq length
   ```
3. **Upgrade Node A:**
   ```bash
   sudo ./systemd/e2b-backup.sh
   # Sync repo / update .env pins (or install kernel HWE updates + reboot)
   docker compose up -d --wait --pull always --remove-orphans
   docker compose --profile test run --rm smoke
   ```
4. **Re-enable Node A** in `ton618` (`enabled: true`) and click **Test** in
   Admin -> Cloud Services.
5. **Repeat steps 1–4 for Node B.**

### C. Rolling Back an Upgrade

1. Restore previous `.env` pins (and previous `postgres.dump` if a breaking
   migration ran) from `/var/backups/e2b-embed/`.
2. Run `docker compose up -d --wait --remove-orphans`.
3. Re-run `docker compose --profile test run --rm smoke` before re-enabling the
   node in `ton618`.
