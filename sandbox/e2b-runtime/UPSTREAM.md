# Upstream E2B Runtime Provenance

This directory is a vendored copy of the upstream open-source E2B Runtime
repository, tracked directly in `ton618` so we can customize and maintain our
bare-metal KVM / Firecracker sandbox stack alongside `ton618`.

## Snapshot Metadata

- **Upstream repository:** `https://github.com/e2b-dev/runtime`
- **License:** Apache License 2.0 (see [`LICENSE`](./LICENSE))
- **Upstream commit SHA:** `e9cad2a89a40a0c6d3316c32f9813129ca22eda1`
- **Upstream commit date:** `2026-12-20T13:26:00Z`
- **Upstream commit subject:** `feat(api): update sandboxes through the private sandbox service`
- **Vendored date:** `2026-12-20`
- **Vendored footprint:** 3,648 files, ~38 MB (excluding git metadata)

## What Is Included

- `embed/` — E2B Embed single-node bare-metal / Docker Compose / Kubernetes / Terraform stack
- `packages/api/` — E2B REST control-plane API & DB migrations
- `packages/orchestrator/` — Firecracker VM orchestrator & template manager
- `packages/client-proxy/` — Edge proxy for sandbox traffic (`E2b-Sandbox-Id` / `E2b-Sandbox-Port` and subdomain routing)
- `packages/envd/` — In-sandbox daemon (Connect-RPC process/PTY/filesystem/files/metrics)
- `packages/auth/`, `packages/clickhouse/`, `packages/scheduling-api/`, `packages/shared/`, `packages/local-dev/`, `packages/otel-collector/`
- `firecracker/` — Guest kernel & Firecracker build configs
- `spec/` — OpenAPI & protobuf specifications
- `docs/`, `scripts/`, `Makefile`, `go.work`, `LICENSE`

## Pruned / Adjusted During Vendoring

To keep this repository clean, self-contained, and compliant with repository
hygiene guards:

1. **Removed `.git/`** so `sandbox/e2b-runtime/` is tracked directly as normal
   files rather than a nested git repository.
2. **Removed upstream CI/editor metadata**: `.github/workflows/`,
   `.github/actions/`, `.cursor/`, `.vscode/`, and `.devcontainer/` (`.github/assets/`
   is retained because upstream READMEs link those diagrams).
3. **Removed local dev `.env.local` samples** (`packages/*/.env.local`,
   `packages/shared/scripts/.env.local`) that are gitignored at the repository
   root and contain hardcoded local development signing keys.
4. **Pruned unused optional-build-tag indirect Go module lines**: upstream
   depends on `github.com/gin-gonic/gin`, whose optional `//go:build sonic` JSON
   codec adds unused indirect `sonic`/`gopkg` entries to `go.mod` / `go.sum` in
   `packages/{api,auth,orchestrator,shared}`. Zero `.go` files in E2B import
   them, and removing those indirect lines preserves `go build -mod=readonly`
   and `go list -mod=readonly` across every package.

## Syncing With Upstream

Use [`../scripts/sync-e2b-upstream.sh`](../scripts/sync-e2b-upstream.sh) to pull
a newer commit or tag cleanly:

```bash
./sandbox/scripts/sync-e2b-upstream.sh              # sync latest origin/main
./sandbox/scripts/sync-e2b-upstream.sh --ref <sha>  # pin a specific commit or tag
./sandbox/scripts/sync-e2b-upstream.sh --dry-run    # preview changes only
```

After syncing:

1. Review `git diff sandbox/e2b-runtime/` (especially `embed/compose/` pins and
   any custom bare-metal patches we carry).
2. Verify the Docker-mode `envd` patch still applies cleanly:
   `git -C sandbox/e2b-runtime apply --check ../templates/ubuntu-24-04/envd-docker.patch`
   (or run `./sandbox/templates/ubuntu-24-04/build-envd.sh --check`).
3. Update the pinned commit SHA in root `THIRD_PARTY_NOTICES.md`.
4. Run `bun run check:file-size` and the forbidden-terms scan before committing.
