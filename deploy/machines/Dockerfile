# syntax=docker/dockerfile:1
# ton618 cloud machine base image (docs/machines/PLAN.md "Base image").
#
# Build with `make machine-image` (tags ton618/machine:latest). The build context is this
# directory: `make machine-daemon` first places the linux ton618-daemon binary and the `ton`
# CLI bundle under ./bin. Only the cached node:22-bookworm base is used (no other pulls).
FROM node:22-bookworm

ARG CLAUDE_CODE_VERSION=latest

ENV DEBIAN_FRONTEND=noninteractive \
    LANG=C.UTF-8 \
    LC_ALL=C.UTF-8

RUN apt-get update \
 && apt-get install -y --no-install-recommends git curl ca-certificates python3 sudo jq ripgrep openssh-client procps less tini gh \
 && rm -rf /var/lib/apt/lists/*

# The machine user: uid/gid 1000 with passwordless sudo (setup scripts may apt-get install).
# node:22-bookworm already has `node` as 1000:1000, so rename it instead of adding a second user.
RUN groupmod -n user node \
 && usermod -l user -d /home/user -m -c "ton618 machine" -s /bin/bash node \
 && echo "user ALL=(ALL) NOPASSWD:ALL" > /etc/sudoers.d/90-user \
 && chmod 0440 /etc/sudoers.d/90-user \
 && visudo -cf /etc/sudoers.d/90-user

# Coding harness CLIs (Claude Code; others install on demand through harness_install jobs).
RUN npm install -g "@anthropic-ai/claude-code@${CLAUDE_CODE_VERSION}" \
 && npm cache clean --force \
 && claude --version

# ton618 runtime: daemon + `ton` CLI.
COPY bin/ton618-daemon /opt/ton618/bin/ton618-daemon
COPY bin/ton-cli/ /opt/ton618/cli/
RUN cd /opt/ton618/cli \
 && npm install --omit=dev --no-audit --no-fund \
 && npm cache clean --force \
 && chmod 0755 /opt/ton618/cli/cli.js /opt/ton618/bin/ton618-daemon \
 && ln -s /opt/ton618/cli/cli.js /opt/ton618/bin/ton \
 && ln -s /opt/ton618/bin/ton /usr/local/bin/ton \
 && ln -s /opt/ton618/bin/ton618-daemon /usr/local/bin/ton618-daemon \
 && printf '#!/bin/sh\n# ton618 gh shim: short-lived token for the current repo from the control plane (never stored).\nexec /opt/ton618/bin/ton618-daemon gh "$@"\n' > /usr/local/bin/gh \
 && chmod 0755 /usr/local/bin/gh \
 && ln -s /usr/local/bin/gh /opt/ton618/bin/gh

# Git and gh: no stored tokens on the machine; credentials come from the control plane on
# demand. /usr/local/bin/gh (ahead of /usr/bin even in login shells, whose /etc/profile
# resets PATH) asks the daemon for a token scoped to the repo and execs /usr/bin/gh with
# GH_TOKEN in that process only.
# useHttpPath lets the broker scope a credential to one repository.
RUN git config --system credential.helper "/opt/ton618/bin/ton618-daemon credential" \
 && git config --system credential.useHttpPath true \
 && git config --system init.defaultBranch main \
 && git config --system --add safe.directory '*'

COPY entrypoint.sh /opt/ton618/bin/entrypoint.sh
RUN chmod 0755 /opt/ton618/bin/entrypoint.sh \
 && mkdir -p /workspace /var/lib/ton618 \
 && chown user:user /workspace /var/lib/ton618

ENV PATH=/opt/ton618/bin:/home/user/.local/bin:$PATH \
    HOME=/home/user \
    CLAUDE_CONFIG_DIR=/workspace/.ton618/claude \
    TON618_DAEMON_SOCK=/var/lib/ton618/daemon.sock \
    TON618_REAL_GH=/usr/bin/gh \
    IS_SANDBOX=1

VOLUME ["/workspace"]
WORKDIR /workspace
USER user

LABEL org.opencontainers.image.title="ton618 machine" \
      org.opencontainers.image.description="Cloud machine image: ton618-daemon (machine mode), ton CLI, Claude Code"

# tini (PID 1) reaps orphaned tool processes on any runtime (docker, Cloudflare). entrypoint.sh
# prepares /workspace and execs `/opt/ton618/bin/ton618-daemon machine` (extra args that start
# with "-" go to the daemon, e.g. --version).
ENTRYPOINT ["/usr/bin/tini", "--", "/opt/ton618/bin/entrypoint.sh"]
CMD ["/opt/ton618/bin/ton618-daemon", "machine"]
