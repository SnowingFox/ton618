# Lighthouse deploy (ton618.ai-skills.sh)

Production runs on one Tencent Lighthouse host (`170.106.106.170`, Ubuntu 24.04, 2 vCPU,
3.6 GB RAM) behind a Cloudflare Tunnel. Nothing is reachable on a public port, SSH included:
SSH goes through the tunnel too (see [SSH](#ssh-through-the-tunnel-ton-111)).

| Public | Tunnel → host | Service |
|---|---|---|
| `ton618.ai-skills.sh/{api,ws,gateway,sandbox-preview}` | `127.0.0.1:8000` | `ton618-server` (Go, jwt auth) |
| `ton618.ai-skills.sh/*` (everything else, incl. `/previews/:id`) | `127.0.0.1:3000` | `ton618-site` (apps/site, `next start`) |
| `docs-ton618.ai-skills.sh` | `127.0.0.1:8001` | `ton618-docs` (apps/docs, `next start`) |
| `ssh-ton618.ai-skills.sh` | `localhost:22` | `sshd` (keys only; `cloudflared access ssh` on the client) |
| n/a | `127.0.0.1:5432` | Postgres 17 (Docker `ton618-postgres`, volume `ton618_pgdata`) |
| n/a | `127.0.0.1:8100` | `ton618-gateway` (Official model gateway, Go) |
| n/a | `10.86.0.1:3425` | `magpie` (Official supply; dummy link, keys enforced, nftables: ton618-gw and root only) |

The tunnel (`cloudflared.service`, `/etc/cloudflared/config.yml`) is managed outside this
directory; see `deploy/lighthouse/cloudflared-ingress.example.yml` and `apps/site/ROUTING.md`
for the required ingress rules.

### Sandbox previews ingress (TON-253)

`^/sandbox-preview(/|$)` MUST route directly to `ton618-server` (`http://127.0.0.1:8000`) BEFORE the
`ton618-site` (`127.0.0.1:3000`) fallback in `/etc/cloudflared/config.yml` (and any reverse-proxy /
nginx ingress on self-hosted deployments). Otherwise `/sandbox-preview/<id>` falls through to the
Next.js site catch-all instead of receiving the server's mandatory opaque-origin `sandbox` CSP.
Verify after updating tunnel/nginx ingress:

```sh
curl -sI https://ton618.ai-skills.sh/sandbox-preview/nonexistent-probe | grep -iE '^(HTTP/|content-security-policy:|cache-control:)'
# Expect: HTTP/2 404, Content-Security-Policy: sandbox ... (NO allow-same-origin), Cache-Control: private, no-store
```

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
   from `systemd/`, the SSH hardening from `ssh/`, the nightly backup from `backup/` and
   unattended security updates (`apt/`);
4. runs `remote.sh release`: `bun install`, `next build` for docs and site (on the host, about
   3 minutes; the swap covers the build peak), switches `/opt/ton618/current` to
   `/opt/ton618/releases/<rev>`, hands `ton618-server` and `ton618-gateway` over to the new
   binaries without cutting anything ([Zero-downtime deploys](#zero-downtime-deploys-ton-145)),
   restarts site + docs and keeps the last 3 releases;
5. waits for the three local health checks.

The deployed commit is in `/opt/ton618/REVISION` (and `revision` in `/api/health`). To roll
back, run `deploy.sh <older-ref>`. For the server alone, `/opt/ton618/bin/ton618-server.prev`
is the previous binary.

### Zero-downtime deploys (TON-145)

A deploy never cancels a running agent turn or cuts a model stream.

- **ton618-server** (`Type=notify`, `NotifyAccess=all`, `KillMode=process`,
  `ExecReload=kill -USR2`): `remote.sh` puts the new binary at `/opt/ton618/bin/ton618-server`
  and runs `systemctl reload ton618-server`. The running server starts that binary with its
  listening socket (the hot-reload handoff `make reload` uses locally). The new process
  reports `READY=1` + `MAINPID=<itself>` and serves every new request. The old one stays in
  the cgroup and keeps running its turns until they finish, at most `TON618_DRAIN_TIMEOUT`
  (default 30m). Turns still running then end as "Interrupted by a server update": resumable,
  and the next message (or Retry) continues the same session. Paired devices get `node.drain`
  and open a session to the new process at once; the old one keeps only the sockets its turns
  use. The deploy checks that `/api/health` reports the new `pid` and `revision`.
- **Where Cloud is on there is no hot reload.** Two servers beside each other can each start an agent
  in the same sandbox (TON-429). `remote.sh` holds new turns, waits until the running ones have
  finished (`TON618_DEPLOY_IDLE_WAIT`, default 20 minutes; then it stops and restarts nothing),
  restarts, waits for the agents of the running sandboxes and ends the hold. No turn is cut, and
  messages sent meanwhile start by themselves (`hold-turns.sh`). If somebody else holds new turns
  already, the deploy stops and leaves that hold alone. If the database doesn't say whose hold it is,
  the deploy asks again, then stops and ends the hold only if it is its own. If its own hold can't be
  ended, the deploy fails and says so; the hold ends by itself after 25 minutes.
- **Hard restart** only on a first start, when the unit or `/etc/ton618/env` changed (a
  reload keeps the old environment; checksums in `/opt/ton618/state`), or when the service is
  down. It first waits for the main process's running turns (`TON618_DEPLOY_IDLE_WAIT`,
  default 600 s). Generations that are already draining survive a stop or restart
  (`KillMode=process`).
- If the new binary does not take over within 90 s, the deploy fails, the old process keeps
  serving and the previous binary is put back at the path.
- If the new process crashes while the old one drains, the old one starts a replacement.
- **ton618-gateway**: a changed binary gets SIGUSR2 (same handoff: the old process finishes the
  Official streams it serves, cap `TON618_GATEWAY_DRAIN_TIMEOUT`, 30m); unchanged, only
  `systemctl reload` (SIGHUP: routes). It restarts only when its unit or `gateway.env` (keys)
  changed. `magpie` and `ton618-supply-net` restart only when their unit, rules or version
  changed.
- site + docs are restarted (stateless; a page load during the ~2 s restart may 502).

Check a drain: `curl -s 127.0.0.1:8000/api/health` (`drainingPeers`, `drainingTurns`),
`systemctl status ton618-server` (the draining process is listed in the cgroup) and
`journalctl -u ton618-server | grep drain`.

## Downloads

`/install.sh` and `/downloads/*` reach the site, and the site passes them on to ton618-server. The tunnel
needs no rule for them. In `/etc/ton618/site.env`:

```sh
TON618_FILES_SERVER_URL=http://127.0.0.1:8000
```

Then `sudo systemctl restart ton618-site`. The files themselves are in the server's `TON618_DOWNLOADS_DIR`
(`/etc/ton618/env`). Way back: delete the line and restart the site; `/install.sh` is then the site's own copy,
which installs from GitHub.

Check: `curl -fsSI https://ton618.ai-skills.sh/downloads/daemon/ton618-daemon-checksums.txt` answers 200 with
`text/plain` and `no-store`. How it works: `apps/site/ROUTING.md`.

## Ads

An ad can stand under an answer in the web app (`packages/views/ads`, `packages/core/ads`). Off unless
`/etc/ton618/site.env` (root, 0600) switches it on:

```sh
ADS_SAMPLE=1           # the sample built into the app: asks nobody, loads nothing
GRAVITY_ADS_LIVE=1     # real, billed ads; needs the key too
GRAVITY_API_KEY=…
```

- **Switch real ads off:** delete the `GRAVITY_ADS_LIVE=1` line and `sudo systemctl restart ton618-site`.
- A new key: change the line, same restart. The site reads the key at run time only. Without a key
  the live switch does nothing and the sample shows, if it is on.
- Switching live or sample **on** needs a deploy: the app learns at build time that it may ask.
- An ad shows only to a person alone with their own work: a thread they created that nobody else can
  see, under the newest finished answer to a message they sent, and not after a reload.
- Real ads: never for the EU, EEA, Switzerland, the UK, the US or an unknown country
  (`CF-IPCountry`, `ad-countries.ts`); at most 20 a day per person and 800 for the site
  (`handlers_answer_ad.go`); one request per answer.
- Gravity is told one of 30 fixed topics and a random number. `/privacy` on the site says it in full:
  change that page together with the code.
- Check: `POST /ads/answer` from the app answers `{"ad":null,"reason":…}` with `off`, `country`,
  `not_here`, `no_topic`, `limit` or `no_ad`. `off` means the switch or the key is missing.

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
  - State lives in `/var/lib/ton618`: `secret.key`, `blobs/`, `worktrees/`, `saves/`.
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

## Backups (TON-113)

`ton618-backup.timer` runs `/usr/local/sbin/ton618-backup` (from `backup/`) every night at
19:30 UTC (03:30 Asia/Shanghai). Each run writes one tar, root 0600, into
`/var/backups/ton618` (0700) and keeps the newest 14:

| In the tar | What |
|---|---|
| `db/ton618.pgdump`, `db/ton618_telemetry.pgdump` | `pg_dump -Fc` of every ton618 database in `ton618-postgres` |
| `files.tar.gz` | `/var/lib/ton618` (`secret.key`, `local-secret`, `blobs/`; not `worktrees/`, not `saves/`), `/etc/ton618` (env files, Postgres password, gateway keys, `backup.pass`), `/etc/cloudflared` (tunnel config and credentials) |
| not in it: `saves/` | the checked saves of cloud sandboxes (`TON618_CLOUD_SAVES_DIR`). They have no second copy: when this disk is lost, they are lost. After a restore on a new host, run `sudo -u ton618 touch /var/lib/ton618/saves/ton618-saves`; until then the server stores no new ones, because it can't tell a lost folder from one that is away |
| `INFO` | time, release, Postgres version, sizes and the row count of every table, read from the same snapshot as the dump |
| `SHA256SUMS` | checksums of the above |

`secret.key` seals the stored connector and BYOK secrets: a dump without it restores accounts
but not their secrets, so the two always travel together. The tar holds every secret of the
host, so treat each copy like `/etc/ton618`. Blobs are in it while they are small; if
`du -sh /var/lib/ton618/blobs` grows past a few GB, move blobs to R2 (`TON618_R2_*`) instead.

A failed run exits non-zero and leaves nothing behind, so the unit shows up in
`systemctl --failed` and `journalctl -u ton618-backup -p err`.

```sh
sudo ton618-backup                 # back up now
sudo ton618-backup list
sudo ton618-backup drill           # restore the newest backup into throwaway restore_drill_*
                                   # databases in the same Postgres, compare every table's row
                                   # count with INFO, drop them; exits non-zero on any mismatch
systemctl list-timers ton618-backup.timer
journalctl -u ton618-backup -n 20
```

Run the drill after changing the backup or upgrading Postgres. Restore for real (the server is
stopped so nothing writes in between):

```sh
F=/var/backups/ton618/ton618-<stamp>.tar
W=$(sudo mktemp -d) && sudo tar -xf "$F" -C "$W" && sudo sh -c "cd $W && sha256sum -c SHA256SUMS"
sudo systemctl stop ton618-server ton618-gateway
sudo docker exec ton618-postgres psql -U ton618 -d postgres -c 'drop database ton618 with (force)' -c 'create database ton618'
sudo sh -c "docker exec -i ton618-postgres pg_restore -U ton618 -d ton618 --no-owner --exit-on-error < $W/db/ton618.pgdump"
# same for ton618_telemetry if wanted
sudo tar -xzf "$W/files.tar.gz" -C / var/lib/ton618/secret.key var/lib/ton618/local-secret   # only on a new host
sudo systemctl start ton618-gateway ton618-server && sudo rm -rf "$W"
```

On a rebuilt host, restore `/etc/ton618` and `/etc/cloudflared` from `files.tar.gz` before
`deploy.sh` (setup keeps existing secrets and only generates missing ones), then the database
as above.

**Off-host copy: not set up yet.** The backups live on the same disk as the database, so they
cover a bad migration or an operator mistake, not the loss of the host or the account. An
off-host copy needs a place to put it (for example a Cloudflare R2 bucket with a token scoped
to it), and it must be encrypted before it leaves the host, with the key kept off-host too.

## Security updates (TON-112)

`remote.sh setup` (or `remote.sh updates`) configures unattended-upgrades:

- `/etc/apt/apt.conf.d/50unattended-upgrades` allows `${distro_codename}-security` (the Tencent
  image ships it commented out, so the host went months without security fixes). `-updates`
  stays off, as in Ubuntu's stock file. The original is kept as
  `/root/50unattended-upgrades.bak-ton112`.
- `Automatic-Reboot "true"` at 20:30 UTC (04:30 Asia/Shanghai; `Automatic-Reboot-Time` is in
  host local time, and setup computes it from the time zone), only when an update needs it.
  A reboot is about a minute of downtime; every service, Docker Postgres, cloudflared and the
  SSH firewall start at boot.
- `apt-daily-upgrade.timer` runs at 20:00 UTC (`apt/apt-daily-upgrade.timer.conf`), after the
  19:30 UTC backup.

Docker, cloudflared and Node come from their own sources and are not covered. Check now and then:
`apt list --upgradable 2>/dev/null | grep -c -- -security` should be about 0, and
`/var/log/unattended-upgrades/unattended-upgrades.log` should list `noble-security` among the
allowed origins.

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
- Everybody gets GPT, DeepSeek, GLM and MiniMax over OpenRouter, paid per call. The owner's Codex serves the owner
  only and comes first for them. Each call names a price limit, so OpenRouter picks no provider that costs more than
  our list price. Free use: `TON618_OFFICIAL_FREE_*` in `/etc/ton618/env`; what all calls cost is on Admin > Billing, and at
  `TON618_OFFICIAL_FREE_CAP_USD` a month no Official model runs, also not with credits.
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
