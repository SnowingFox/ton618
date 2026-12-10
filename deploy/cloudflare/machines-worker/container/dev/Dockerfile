# Smoke-test image for local `wrangler dev`: a plain Debian userland whose main process sleeps,
# so start/exec/snapshot/stop can be exercised without the ton618 daemon. BASE_IMAGE can point at
# a registry mirror when Docker Hub is unreachable (wrangler builds for linux/amd64).
ARG BASE_IMAGE=node:22-bookworm
FROM ${BASE_IMAGE}
LABEL ton618.test="w10"
RUN mkdir -p /workspace
WORKDIR /workspace
CMD ["sleep", "infinity"]
