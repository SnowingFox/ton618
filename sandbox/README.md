# `sandbox/`: Self-Hosted E2B Runtime & Bare-Metal Sandbox Stack

This directory holds `ton618`'s self-hosted, open-source cloud sandbox
infrastructure — combining the vendored upstream **E2B Runtime** (Apache-2.0,
including E2B Embed for bare-metal KVM / Firecracker) with our custom
bare-metal deployment configs, our Ubuntu 24.04 agent template, and a
lightweight Docker fallback (`e2bd`) for hosts without KVM.

## Architecture Comparison

Choose the backend that matches your Linux hosts:

| Capability | Bare-Metal KVM (`bare-metal/` + `e2b-runtime/embed/`) | Docker Fallback (`e2bd/`) |
|---|---|---|
| **Isolation boundary** | **Firecracker microVM** (dedicated guest kernel per sandbox via `/dev/kvm`) | Unprivileged Docker container (`runc`, or optional gVisor `runsc`) + managed `iptables` chains |
| **Host requirements** | Bare-metal Linux `x86_64` / `arm64`, `/dev/kvm`, kernel `>= 6.8` (`>= 6.10` arm64), 4 KiB pages, cgroup v2, `nbd`, Docker 27+ / Compose 2.24+ | Any Linux host with Docker Engine (works without `/dev/kvm`, on older kernels, and on cgroup v1) |
| **In-sandbox daemon** | Official E2B `envd` (Connect-RPC PTY, exec, filesystem, `/files`, metrics) | Same vendored E2B `envd` + 45-line [`envd-docker.patch`](./templates/ubuntu-24-04/envd-docker.patch) (`ENVD_FORWARD_IP=auto`) |
| **Pause / Resume** | **Full memory + filesystem** (`E2B_MEMORY_SNAPSHOTS=true`) | **Filesystem only** (`docker stop`/`start`, ~0.45s resume; `E2B_MEMORY_SNAPSHOTS=false`) |
| **Snapshots** | Native Firecracker disk + memory snapshots | `docker commit` filesystem snapshots with LRU disk cap & TTL eviction |
| **Control-plane stores** | Postgres, Redis, ClickHouse, Vector, optional OTEL Collector, Web Dashboard | Single static Go binary (stdlib only) + atomic JSON state file |
| **Template builds** | Native E2B template-manager API + Dockerfile builds | Standard `docker build` listed in live-reloaded `/etc/e2bd/templates.json` |
| **Shell & Desktop tabs** | Full support (`envd` PTY on `:49983`, on-demand XFCE/VNC on `:6080`) | Full support (`envd` PTY on `:49983`, on-demand XFCE/VNC on `:6080`) |
| **Best for** | Production bare-metal hosts with KVM, strong multi-tenant isolation, instant memory resume | Non-KVM hosts, older kernels, low-overhead single-binary deployments |

## Directory Layout

```text
sandbox/
├── README.md                      # This overview
├── e2b-runtime/                   # Vendored upstream github.com/e2b-dev/runtime (Apache-2.0)
│   ├── UPSTREAM.md                # Exact upstream commit SHA, date, and vendor notes
│   ├── LICENSE                    # Apache License 2.0
│   ├── embed/                     # E2B Embed (Docker Compose, Kubernetes, Terraform)
│   ├── packages/                  # api, orchestrator, client-proxy, envd, auth, shared, ...
│   ├── firecracker/               # Guest kernel & Firecracker build configs
│   └── spec/                      # OpenAPI & protobuf specs
├── bare-metal/                    # Custom bare-metal KVM / Firecracker deployment stack
│   ├── README.md                  # Full operator & ton618 wiring runbook
│   ├── preflight.sh               # Host pre-flight checker (KVM, vmx/svm, kernel, cgroup2, disk, RAM, NIC)
│   ├── compose.yaml               # Bare-metal Compose wrapper including e2b-runtime/embed/compose
│   ├── .env.example               # Pinned versions + bare-metal HUGEPAGES / NBDS_MAX / OTEL defaults
│   ├── sysctl/                    # Kernel network, conntrack, and hugepages/map_count tuning
│   ├── firewall/                  # iptables script + nftables ruleset (port & egress isolation)
│   ├── nginx/                     # TLS edge proxy with WebSocket/Connect-RPC streaming settings
│   └── systemd/                   # Reboot-safe e2b-embed.service + nightly backup timer
├── e2bd/                          # Custom lightweight E2B-compatible Docker fallback (Go stdlib)
│   ├── README.md                  # Setup, security model, gVisor notes, and API coverage
│   └── deploy/                    # systemd unit, env example, templates.json example, backup timer
├── templates/
│   └── ubuntu-24-04/              # Default Ubuntu 24.04 + zsh + Chrome + on-demand XFCE/VNC template
│       ├── Dockerfile             # Multi-stage (`base` for Firecracker, `docker` for e2bd)
│       ├── zshrc                  # Clean, fast default ~/.zshrc
│       ├── ton618-env.sh          # Shared shell environment & PATH
│       ├── ton618-desktop         # On-demand XFCE4 + TigerVNC + websockify :6080 launcher
│       ├── google-chrome-wrapper  # Container-safe Chrome/Chromium wrapper
│       ├── envd-docker.patch      # Patch for packages/envd in Docker mode
│       ├── build-envd.sh          # Reproducible static Linux envd builder from e2b-runtime/
│       ├── template_smoke.py      # End-to-end template, PTY, and Desktop WS smoke test
│       └── xfce4-defaults/        # Minimal XFCE4 theme/panel/helper config
└── scripts/
    └── sync-e2b-upstream.sh       # Reproducible upstream E2B runtime sync script
```

## Quickstart

### Path 1: Bare-Metal Linux with KVM (Recommended)

```bash
# 1. Check host hardware, kernel, KVM, hugepages, disk, and Docker:
./sandbox/bare-metal/preflight.sh

# 2. Apply sysctl & firewall hardening (guard port 5008 and internal ports):
sudo install -m 0644 sandbox/bare-metal/sysctl/90-ton618-e2b.conf /etc/sysctl.d/90-ton618-e2b.conf
sudo sysctl --system
TRUSTED_CLIENT_CIDRS="<ton618-server-ip>/32" \
  sudo -E ./sandbox/bare-metal/firewall/apply-iptables.sh

# 3. Configure .env (size HUGEPAGES for 8 GiB Large sandboxes) and start:
cd sandbox/bare-metal
cp .env.example .env && chmod 600 .env
docker compose up -d --wait
docker compose --profile test run --rm smoke
```

See [`bare-metal/README.md`](./bare-metal/README.md) for Postgres team limit
tuning, TLS + WebSocket reverse proxy configuration, Prometheus/OTEL scraping,
backups, and zero-downtime multi-node upgrades.

### Path 2: Non-KVM Linux Host (Docker Fallback)

```bash
# 1. Build static Linux e2bd binary and patched envd:
(cd sandbox/e2bd && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o /tmp/e2bd .)
./sandbox/templates/ubuntu-24-04/build-envd.sh --arch amd64

# 2. On the Linux sandbox host, build the Ubuntu 24.04 template and start e2bd:
cd sandbox/templates/ubuntu-24-04
docker build -t e2b-template/ubuntu-24-04:latest .
```

See [`e2bd/README.md`](./e2bd/README.md) for systemd installation, XFS `pquota`
disk limits, and `ton618` configuration (`E2B_MEMORY_SNAPSHOTS=false`).

## Customizing Templates

[`templates/ubuntu-24-04/`](./templates/ubuntu-24-04/) provides the default
`ton618-agent` image with Ubuntu 24.04, `zsh` as the default login shell,
Node 24 / Python 3.12 / Go 1.26 / Rust / JDK 21, `claude` / `codex` /
`opencode` CLIs, Google Chrome, and on-demand XFCE4 + VNC + websockify (`:6080`).

- Override mirrors or tool versions via Docker `--build-arg` (`APT_MIRROR`,
  `NPM_REGISTRY`, `PIP_INDEX`, `GO_VERSION`, `NODE_VERSION`, etc.).
- Verify any custom build end-to-end with
  [`templates/ubuntu-24-04/template_smoke.py`](./templates/ubuntu-24-04/template_smoke.py).
- See [`templates/ubuntu-24-04/README.md`](./templates/ubuntu-24-04/README.md)
  for full build instructions.

## Syncing Upstream `e2b-dev/runtime`

`sandbox/e2b-runtime/` is tracked directly in this repository (not as a git
submodule) so bare-metal fixes and custom patches live in normal commits and
PRs. To pull a newer upstream release or commit:

```bash
# Preview upstream changes without modifying the tree:
./sandbox/scripts/sync-e2b-upstream.sh --dry-run

# Sync to upstream main or a pinned tag/commit SHA:
./sandbox/scripts/sync-e2b-upstream.sh --ref <tag-or-sha>
```

After syncing:

1. Check `git diff sandbox/e2b-runtime/` and align pinned versions in
   `sandbox/bare-metal/.env.example` with `sandbox/e2b-runtime/embed/compose/.env`.
2. Re-verify the Docker `envd` patch:
   `./sandbox/templates/ubuntu-24-04/build-envd.sh --check`
3. Update the vendored commit SHA in root [`THIRD_PARTY_NOTICES.md`](../THIRD_PARTY_NOTICES.md).
4. Run `bun run check:file-size` and verify `sandbox/e2bd` tests (`cd sandbox/e2bd && go test -race ./...`).

## License & Repository Hygiene

- `sandbox/e2b-runtime/` is governed by the **Apache License 2.0** (see
  [`e2b-runtime/LICENSE`](./e2b-runtime/LICENSE) and root
  [`THIRD_PARTY_NOTICES.md`](../THIRD_PARTY_NOTICES.md)).
- `sandbox/e2b-runtime/` is explicitly excluded from the 600-line file-size
  ratchet in [`scripts/file-size-baseline.mjs`](../scripts/file-size-baseline.mjs);
  all custom code under `sandbox/e2bd/`, `sandbox/bare-metal/`, and
  `sandbox/templates/` continues to obey the 600-line source / 1,000-line test
  budget.
