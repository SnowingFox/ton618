# Lighthouse deploy (ton618.ai-skills.sh)

Production runs on one Tencent Lighthouse host (`170.106.106.170`, Ubuntu 24.04, 2 vCPU,
3.6 GB RAM) behind a Cloudflare Tunnel. Nothing listens on a public port except SSH.

| Public | Tunnel → host | Service |
|---|---|---|
| `ton618.ai-skills.sh/{api,ws,gateway}` | `127.0.0.1:8000` | `ton618-server` (Go, jwt auth) |
| `ton618.ai-skills.sh/*` (everything else) | `127.0.0.1:3000` | `ton618-site` (apps/site, `next start`) |
| `docs-ton618.ai-skills.sh` | `127.0.0.1:8001` | `ton618-docs` (apps/docs, `next start`) |
| n/a | `127.0.0.1:5432` | Postgres 17 (Docker `ton618-postgres`, volume `ton618_pgdata`) |

The tunnel (`cloudflared.service`, `/etc/cloudflared/config.yml`) is managed outside this
directory. See `apps/site/ROUTING.md` for the routing.

## Redeploy

```sh
deploy/lighthouse/deploy.sh            # origin/main
deploy/lighthouse/deploy.sh <ref>      # any commit, branch or tag
```

It needs `go`, `git`, `rsync` and the SSH key `~/.ssh/id_ed25519_ton618_deploy` (override with
`TON618_DEPLOY_HOST`, `TON618_DEPLOY_KEY`). It:

1. cross-compiles `ton618-server` for linux/amd64 on your machine;
2. uploads it with a `git archive` of the ref;
3. runs `remote.sh setup` on the host (idempotent): a 4 GB swapfile, Node and Bun under
   `/usr/local`, the `ton618` system user, `/var/lib/ton618`, Postgres, and the systemd units
   from `systemd/`;
4. runs `remote.sh release`: `bun install`, `next build` for docs and site (on the host, about
   3 minutes; the swap covers the build peak), switches `/opt/ton618/current` to
   `/opt/ton618/releases/<rev>`, restarts the three services and keeps the last 3 releases;
5. waits for the three local health checks.

The deployed commit is in `/opt/ton618/REVISION`. To roll back, run `deploy.sh <older-ref>`.
For the server alone, `/opt/ton618/bin/ton618-server.prev` is the previous binary.

## Configuration

- `/etc/ton618/env` (root, 0600) holds secrets and per-host values: public URL, allowed
  origins, Google OAuth and `DATABASE_URL`. `env.example` lists them. `setup` writes
  `DATABASE_URL` once, with the password it generated into `/etc/ton618/postgres.env`.
- `systemd/ton618-server.service` holds the fixed production settings, and they override
  the env file:
  - `TON618_AUTH_MODE=jwt`: multi-user sign-in. Local trust mode would make every tunnel
    request the owner.
  - `TON618_ENV=production`.
  - Embedded local node, machines and the machine listener are all off. Agents don't run on
    this box; users pair their own computers or devboxes.
  - State lives in `/var/lib/ton618`: `secret.key`, `blobs/`, `worktrees/`.
- The units run as the unprivileged `ton618` user with `ProtectSystem=strict`.

## Operate

```sh
ssh -i ~/.ssh/id_ed25519_ton618_deploy ubuntu@170.106.106.170
sudo systemctl status ton618-server ton618-site ton618-docs
sudo journalctl -u ton618-server -f
sudo docker exec -it ton618-postgres psql -U ton618 ton618
```

Back up the database with
`sudo docker exec ton618-postgres pg_dump -U ton618 ton618 | gzip > ton618-$(date +%F).sql.gz`.
