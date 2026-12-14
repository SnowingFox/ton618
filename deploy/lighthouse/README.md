# Lighthouse deploy (ton618.ai-skills.sh)

Production runs on one Tencent Lighthouse host (`170.106.106.170`, Ubuntu 24.04, 2 vCPU,
3.6 GB RAM) behind a Cloudflare Tunnel. Nothing is reachable on a public port, SSH included:
SSH goes through the tunnel too (see [SSH](#ssh-through-the-tunnel-ton-111)).

| Public | Tunnel → host | Service |
|---|---|---|
| `ton618.ai-skills.sh/{api,ws,gateway}` | `127.0.0.1:8000` | `ton618-server` (Go, jwt auth) |
| `ton618.ai-skills.sh/*` (everything else) | `127.0.0.1:3000` | `ton618-site` (apps/site, `next start`) |
| `docs-ton618.ai-skills.sh` | `127.0.0.1:8001` | `ton618-docs` (apps/docs, `next start`) |
| `ssh-ton618.ai-skills.sh` | `localhost:22` | `sshd` (keys only; `cloudflared access ssh` on the client) |
| n/a | `127.0.0.1:5432` | Postgres 17 (Docker `ton618-postgres`, volume `ton618_pgdata`) |
| n/a | `127.0.0.1:8100` | `ton618-gateway` (Official model gateway, Go) |
| n/a | `10.86.0.1:3425` | `magpie` (Official supply; dummy link, keys enforced, nftables: ton618-gw and root only) |

The tunnel (`cloudflared.service`, `/etc/cloudflared/config.yml`) is managed outside this
directory. See `apps/site/ROUTING.md` for the routing.

### Sign-in: GitHub + Google, email codes off (TON-81)

Production sets `TON618_EMAIL_SIGNIN=off` in `/etc/ton618/env`: the server builds no email
code service, `/api/auth/providers` reports `"email": false`, and `POST /api/auth/email/start`
and `/verify` answer 404 from the server itself. (Before TON-81 the dev_log mailer printed
sign-in codes to the journal, so anyone who could read the log could sign in as anyone.)

The tunnel also keeps a rule, added as a stopgap on 2026-12-14, that answers 404 for
`^/api/auth/email(/|$)` on `ton618.ai-skills.sh` before the request reaches the server
(backup of the earlier config: `/etc/cloudflared/config.yml.bak-ton81`). **We keep it as
defense in depth**: it costs nothing, and if someone turns email back on by mistake (or a
future build regresses the switch) the endpoints stay closed at the edge. When email sign-in
is turned back on deliberately (a real mail provider and `TON618_EMAIL_SIGNIN=auto|on`), remove
that ingress rule from `config.yml` and `sudo systemctl restart cloudflared` in the same change.

Check both layers:

```sh
curl -s https://ton618.ai-skills.sh/api/auth/providers                          # "email":false
curl -s -o /dev/null -w '%{http_code}\n' -X POST https://ton618.ai-skills.sh/api/auth/email/start   # 404 (tunnel)
ssh … 'curl -s -o /dev/null -w "%{http_code}\n" -X POST http://127.0.0.1:8000/api/auth/email/start'  # 404 (server)
sudo journalctl -u ton618-server | grep 'email sign-in'                         # off (TON618_EMAIL_SIGNIN=off)
```

## Redeploy

```sh
deploy/lighthouse/deploy.sh            # origin/main
deploy/lighthouse/deploy.sh <ref>      # any commit, branch or tag
```

It needs `go`, `git`, `rsync`, `cloudflared`, the SSH key `~/.ssh/id_ed25519_ton618_deploy`
(override with `TON618_DEPLOY_HOST`, `TON618_DEPLOY_KEY`) and the `~/.ssh/config` block from
[SSH](#ssh-through-the-tunnel-ton-111), since public :22 is closed. It:

1. cross-compiles `ton618-server` for linux/amd64 on your machine;
2. uploads it with a `git archive` of the ref;
3. runs `remote.sh setup` on the host (idempotent): a 4 GB swapfile, Node and Bun under
   `/usr/local`, the `ton618` system user, `/var/lib/ton618`, Postgres, the systemd units
   from `systemd/`, and the SSH hardening from `ssh/`;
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

## SSH through the tunnel (TON-111)

Public port 22 is closed. SSH reaches the host only through the Cloudflare Tunnel: the ingress
rule `ssh-ton618.ai-skills.sh -> ssh://localhost:22` in `/etc/cloudflared/config.yml` (above the
catch-all), and the DNS route `cloudflared tunnel route dns ac507941 ssh-ton618.ai-skills.sh`.
The hostname carries no Cloudflare Access policy, so the SSH key is what authenticates, as
before; the difference is that only Cloudflare's edge can open a TCP connection to sshd.

On each operator machine, install `cloudflared` (`brew install cloudflared`) and append to
`~/.ssh/config`:

```sshconfig
Host 170.106.106.170 ton618-prod
    HostName 170.106.106.170
    User ubuntu
    IdentityFile ~/.ssh/id_ed25519_ton618_deploy
    IdentitiesOnly yes
    ProxyCommand /opt/homebrew/bin/cloudflared access ssh --hostname ssh-ton618.ai-skills.sh
```

Because the block matches the IP, `deploy.sh`, `rsync` and every `ssh ubuntu@170.106.106.170`
keep working unchanged. Use `which cloudflared` for the path on Linux. Check it with
`ssh ton618-prod 'echo $SSH_CONNECTION'`: the peer is `127.0.0.1`.

On the host (`remote.sh setup` installs both, idempotently; `remote.sh ssh` runs only this part):

- `ssh/00-ton618-hardening.conf` -> `/etc/ssh/sshd_config.d/`: `PasswordAuthentication no`,
  `KbdInteractiveAuthentication no`, `PermitRootLogin no`, `X11Forwarding no`. It loads before
  cloud-init's `50-cloud-init.conf` (whose `PasswordAuthentication yes` is commented out too),
  and sshd keeps the first value it reads; `sudo sshd -T | grep -E 'password|root'` shows the
  result.
- `ssh/ton618-ssh.nft` -> `/etc/ton618/ton618-ssh.nft`, loaded at boot by
  `ton618-ssh-firewall.service`: its own nftables table `inet ton618_ssh` accepts :22 from
  loopback (where cloudflared connects) and established connections and drops the rest. It does
  not touch Tencent's `YJ-FIREWALL-INPUT` chain or `ton618_supply`. `setup` only turns it on when
  cloudflared already has the `ssh://localhost:22` ingress, so a new host is never locked out.

**Break-glass** when the tunnel is down: the Tencent Cloud console's VNC login as `ubuntu` with
its password (kept on purpose; sudo is NOPASSWD, so the password is console-only, since sshd
no longer takes passwords), or the console's "run command" (TAT agent, `tat_agent.service`,
which dials out and is not affected by the firewall). The Lighthouse web console's OrcaTerm
connects over SSH to :22 and no longer works. From either, `sudo systemctl stop
ton618-ssh-firewall` reopens :22 (key logins only) until the next boot.

Changing it: test with `sudo sshd -t`, keep a session open, `sudo systemctl reload ssh`, then
open a new one. For the firewall, arm a rollback first
(`sudo systemd-run --on-active=10min systemctl stop ton618-ssh-firewall`) and stop that timer
once a new session works.

## Operate

```sh
ssh ton618-prod            # = ssh -i ~/.ssh/id_ed25519_ton618_deploy ubuntu@170.106.106.170
sudo systemctl status ton618-server ton618-site ton618-docs
sudo journalctl -u ton618-server -f
sudo docker exec -it ton618-postgres psql -U ton618 ton618
```

Back up the database with
`sudo docker exec ton618-postgres pg_dump -U ton618 ton618 | gzip > ton618-$(date +%F).sql.gz`.

## Official gateway and magpie (TON-66)

Official is our gateway: we own and maintain the supply and the relay. `ton618-server` signs who
each Official request is for (workspace, user, tier) and forwards it to `ton618-gateway`, which
serves it from **operator-owned supply only** in a self-hosted magpie and reserves and settles
credits through the server's ledger. Users' own subscriptions and BYOK keys never come here.

- `magpie` runs the pinned `magpie-cli-linux-amd64` (`MAGPIE_VERSION` / `MAGPIE_SHA256` in
  `remote.sh`; upgrades go through that file, self-update is off, telemetry off) as user
  `magpie`, data in `/var/lib/magpie` (0700). It listens on `10.86.0.1:3425`, a dummy link, where
  every request needs a gateway key; `ton618-supply.nft` lets only `ton618-gw` and root reach it.
  On `127.0.0.1` magpie would accept any caller without a key, so never bind it there.
- Three tier keys plus a read-only one, generated by `magpie-supply sync` into
  `/etc/ton618/gateway.env` (root 0600) and allow-listed in magpie from `gateway/routes.json`:
  `ton618-shared` (every workspace: operator API keys only), `ton618-team` (the owner's workspace
  members: plus subscription accounts marked team), `ton618-owner` (everything operator-owned).
- Who is owner/team: `TON618_OFFICIAL_OWNER_USER_ID` and `TON618_OFFICIAL_OWNER_WORKSPACE_ID` in
  `/etc/ton618/env`. Unset, everyone uses the shared pool.
- Backups: `magpie-backup.timer` seals `magpie backup --sign-ins` nightly into
  `/var/backups/magpie` (14 kept) with the passphrase in `/etc/ton618/backup.pass`.

Operate (root):

```sh
sudo magpie-supply status
sudo magpie-supply provider-add openrouter /root/openrouter.key   # root 0600 file, shredded after
sudo magpie-supply account-add codex           # a NEW operator ChatGPT account; prints a sign-in link
sudo magpie-supply account-visibility codex/<email> team   # or owner (the default)
sudo magpie-supply sync                        # re-apply key allow-lists after editing routes.json
sudo magpie-supply web                         # break-glass only: magpie web on 127.0.0.1:3430 (ssh -L)
```

The Codex sign-in redirects to `localhost:1455`. Forward it while signing in:
`ssh -L 1455:127.0.0.1:1455 …`, then open the printed link in the browser on that computer.
