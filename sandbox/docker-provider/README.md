# docker-provider

Runs ton618's Cloud sandboxes as containers of one Docker host. It is the reference for the [open provider protocol](../../docs/cloud/PROVIDER-PROTOCOL.md): Go standard library only, and Docker holds all state.

**Containers share the host's kernel.** Use it for people you trust. For a server with open sign-up use microVMs ([`../bare-metal/`](../bare-metal/)), and don't run anything else on this host.

```bash
cd sandbox/docker-provider
CGO_ENABLED=0 go build -trimpath -o docker-provider .
PROVIDER_API_KEY=$(openssl rand -hex 24) PROVIDER_IMAGE=registry.example.com/ton618-agent:1 ./docker-provider
```

| Variable | Meaning |
|---|---|
| `PROVIDER_API_KEY` | Required, at least 24 characters |
| `PROVIDER_IMAGE` | Required: the base image, for example [`../templates/ubuntu-24-04`](../templates/ubuntu-24-04) |
| `PROVIDER_ALLOWED_IMAGES` | Prefixes of other images that a project may use, separated by commas. `*` allows every image. Unset: only `PROVIDER_IMAGE`, and projects can't choose a base image |
| `PROVIDER_ADDR` | Default `127.0.0.1:8700`. Put a proxy with TLS in front of it |
| `PROVIDER_NETWORK` | Docker network, default `bridge`. Use one of its own with `--opt com.docker.network.bridge.enable_icc=false`, and block the host and private ranges in the firewall |
| `PROVIDER_RUNTIME` | For example `runsc` (gVisor) |
| `PROVIDER_DISK_LIMIT` | `true`: each sandbox gets a disk of the size that ton618 asks for. Docker can do that only with `overlay2` on XFS mounted with `pquota`, or with `btrfs` or `zfs`; on others every start would fail. Unset: a sandbox can fill the host's disk |
| `PROVIDER_DATA_ROOT` | Where Docker keeps its data, default `/var/lib/docker`. ton618 hears how much of this disk is free, and starts nothing new when it is nearly full |
| `PROVIDER_ROOT_APART` | `true`: nobody in a sandbox can become root, so there is no `sudo`, and ton618 offers a terminal |

A pause is `docker stop`: files stay, programs end. A sandbox whose time is over is paused, never deleted. Don't run `docker system prune` here: a paused sandbox is a stopped container.

Tests: `go test ./...` (needs no Docker).
