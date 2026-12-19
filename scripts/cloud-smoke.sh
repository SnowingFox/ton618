#!/usr/bin/env bash
# Cloud smoke (TON-203) against a real E2B-compatible endpoint, in about 5 minutes.
#
# Needs only the E2B_* variables in the environment (the official SDK names), for example:
#
#   set -a; . ~/.galaxia/secrets/e2b.env; set +a     # E2B_API_KEY, E2B_DOMAIN, E2B_API_URL, ...
#   scripts/cloud-smoke.sh
#
# What it runs, each step printing the request ids it used:
#   1. provider level (no galaxia server involved): health/auth/list check, create, exec through
#      envd, files, named snapshot + start from it + delete (and a deleted snapshot gives a clean
#      404), timeout kill, filesystem pause/resume, list by scope, orphan check, request ids.
#   2. service level: the real Service, state machine and a throwaway database with short
#      timeouts: create -> a turn (hold, exec, release) -> idle pause -> resume -> snapshot ->
#      a new sandbox from the snapshot -> retention kill -> orphan check.
#
# The end-to-end turn (an agent inside dialing back to /ws/nodes) needs a server the sandboxes
# can reach: see docs/cloud/LOCAL.md, or run it on a deployment with GALAXIA_CLOUD_SERVER_URL.
#
# Optional: GALAXIA_E2B_TEMPLATE (base template, default "base"), GALAXIA_E2B_CA_FILE.
# Never prints the endpoint or the key. Exits non-zero on any failure.
set -euo pipefail

if [ -z "${E2B_API_KEY:-}" ]; then
	echo "cloud-smoke: E2B_API_KEY is not set (source your E2B env file first)" >&2
	exit 2
fi
: "${GALAXIA_E2B_TEMPLATE:=base}"
export GALAXIA_E2B_TEMPLATE

root="$(cd "$(dirname "$0")/.." && pwd)"
start=$(date +%s)

# Strip anything that looks like a URL or host from the output, so logs can be shared.
redact() { sed -E 's#https?://[^ "]+#<url>#g'; }

echo "== 1/2 provider level (E2B driver against the endpoint)"
(cd "$root/server" && GALAXIA_E2B_LIVE=1 go test ./internal/sandbox/providers/e2b/ -run 'TestLiveE2B' -count=1 -v -timeout 15m 2>&1) \
	| { grep -E '^(=== RUN|--- |    live_test|ok|FAIL|PASS)|request_id|took' || true; } | redact

echo "== 2/2 service level (state machine, throwaway database)"
GO_TEST_ARGS='./internal/sandbox/ -run TestCloudSmoke -count=1 -v -timeout 15m' \
	GALAXIA_CLOUD_SMOKE=1 "$root/scripts/go-test.sh" 2>&1 \
	| { grep -E '^(=== RUN|--- |    smoke_test|ok|FAIL|PASS|go-test)|request_id|took' || true; } | redact

echo "== cloud smoke passed in $(( $(date +%s) - start ))s"
