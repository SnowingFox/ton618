#!/usr/bin/env bash
# Publish the ton618 machine image as an agent37 workspace template through agent37's cloud
# build (docs/machines/PLAN.md "agent37 provider"; https://www.agent37.com/docs/agents-api/templates.md
# "Build an image in the cloud"). Run it through `make machine-template-agent37`, which first
# stages the linux/amd64 daemon and the `ton` CLI into deploy/machines/bin.
#
#   scripts/agent37-template-build.sh <context-dir> [template-name]
#
# Env:
#   TON618_AGENT37_API_KEY (or AGENT37_API_KEY)  sk_live_… key; required, never printed
#   TON618_AGENT37_URL       API base (default https://api.agent37.com/v1)
#   TON618_AGENT37_TEMPLATE  template name when the argument is omitted (default ton618-machine)
#   DRY_RUN=1                pack the context and print the requests, call nothing
#
# Steps: pack <context-dir> (Dockerfile at its root) into a gzipped tar, POST /template-builds
# {name, size_bytes}, PUT the tar to the presigned upload_url, POST /template-builds/{id}/start,
# then tail /template-builds/{id}/logs until the build succeeds or fails. A successful build
# publishes the next revision of the template; existing instances keep theirs. Finally the
# template's entrypoint is pinned to the Dockerfile's (tini → entrypoint.sh, which runs
# `ton618-daemon machine`) unless it already is. Builds are free while the agent37 wallet holds a
# balance; the template's storage is billed by agent37.
set -euo pipefail

die() { echo "agent37-template-build: $*" >&2; exit 1; }

ctx_dir=${1:-}
name=${2:-${TON618_AGENT37_TEMPLATE:-ton618-machine}}
base=${TON618_AGENT37_URL:-https://api.agent37.com/v1}
base=${base%/}
key=${TON618_AGENT37_API_KEY:-${AGENT37_API_KEY:-}}
dry=${DRY_RUN:-}
entrypoint='["/usr/bin/tini","--","/opt/ton618/bin/entrypoint.sh"]'

[ -n "$ctx_dir" ] || die "usage: $0 <context-dir> [template-name]"
[ -f "$ctx_dir/Dockerfile" ] || die "$ctx_dir has no Dockerfile at its root"
[ -x "$ctx_dir/bin/ton618-daemon" ] || die "$ctx_dir/bin/ton618-daemon is missing (run: make machine-daemon MACHINE_ARCH=amd64)"
[[ "$name" =~ ^[a-z][a-z0-9-]{1,62}$ ]] || die "template name $name must match ^[a-z][a-z0-9-]{1,62}$"
[[ "$name" != agent37-* ]] || die "the agent37- prefix is reserved for system templates"
command -v jq >/dev/null || die "jq is required"
command -v curl >/dev/null || die "curl is required"
if [ -z "${SKIP_ARCH_CHECK:-}" ] && command -v file >/dev/null; then
	file -b "$ctx_dir/bin/ton618-daemon" | grep -Eq 'x86-64|x86_64' ||
		die "$ctx_dir/bin/ton618-daemon is not linux/amd64 (agent37 builds and runs amd64 only)"
fi
[ -n "$dry" ] || [ -n "$key" ] || die "set TON618_AGENT37_API_KEY (or AGENT37_API_KEY)"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
tarball="$work/context.tar.gz"
# COPYFILE_DISABLE keeps macOS tar from adding ._ AppleDouble files to the context.
COPYFILE_DISABLE=1 tar --exclude-vcs --exclude='.DS_Store' -czf "$tarball" -C "$ctx_dir" .
bytes=$(wc -c <"$tarball" | tr -d ' ')
[ "$bytes" -le 1000000000 ] || die "context is $bytes bytes, over agent37's 1 GB cap"
echo "context: $ctx_dir → $bytes bytes gzipped, template $name"

# api METHOD PATH [JSON-BODY]: prints the response body; non-2xx fails with agent37's error.
# The key reaches curl as a config line on stdin, so it is never on a command line.
api() {
	local method=$1 path=$2 body=${3:-} out status
	out="$work/resp.json"
	local args=(-sS -o "$out" -w '%{http_code}' -X "$method" --url "$base$path" -H 'Accept: application/json' -K -)
	if [ -n "$body" ]; then
		args+=(-H 'Content-Type: application/json' --data-binary "$body")
	fi
	status=$(curl "${args[@]}" <<<"header = \"Authorization: Bearer $key\"") || die "$method $path: request failed"
	if [ "${status:0:1}" != 2 ]; then
		echo "agent37-template-build: $method $path: HTTP $status: $(jq -c '.error // .' "$out" 2>/dev/null || cat "$out")" >&2
		return 1
	fi
	cat "$out"
}

create_body=$(jq -nc --arg name "$name" --argjson size "$bytes" \
	'{name: $name, size_bytes: $size, description: "ton618 cloud machine: ton618-daemon (machine mode), ton CLI, Claude Code"}')
if [ -n "$dry" ]; then
	echo "dry run: POST $base/template-builds $create_body"
	echo "dry run: PUT <upload_url> (context.tar.gz, $bytes bytes)"
	echo "dry run: POST $base/template-builds/<id>/start"
	echo "dry run: GET $base/template-builds/<id>/logs?offset=N until succeeded"
	echo "dry run: PATCH $base/templates/$name {\"entrypoint\":$entrypoint} (unless already set)"
	exit 0
fi

build=$(api POST /template-builds "$create_body") || exit 1
id=$(jq -r '.id // empty' <<<"$build")
upload=$(jq -r '.upload_url // empty' <<<"$build")
[ -n "$id" ] && [ -n "$upload" ] || die "unexpected create response (no id or upload_url)"
echo "build $id created; uploading the context"

# The presigned URL is a bearer credential: never print it, send no agent37 key to it.
up_status=$(curl -sS -o "$work/upload.out" -w '%{http_code}' -X PUT -H 'Expect:' \
	--data-binary @"$tarball" --url "$upload") || die "context upload failed"
[ "${up_status:0:1}" = 2 ] || die "context upload: HTTP $up_status"

api POST "/template-builds/$id/start" '{}' >/dev/null || exit 1
echo "build $id started; tailing the build log"

offset=0
status=building
while :; do
	chunk=$(api GET "/template-builds/$id/logs?offset=$offset") || { sleep 5; continue; }
	jq -j '.data // ""' <<<"$chunk"
	offset=$(jq -r --argjson o "$offset" '.offset // $o' <<<"$chunk")
	status=$(jq -r '.status // "unknown"' <<<"$chunk")
	case "$status" in
	succeeded) break ;;
	failed) die "build $id failed: $(jq -c '.error // {}' <<<"$chunk")" ;;
	esac
	sleep 3
done

revision=$(jq -r '.template.revision // empty' <<<"$chunk")
digest=$(jq -r '.template.image_digest // empty' <<<"$chunk")
echo
echo "published $name@$revision ($digest)"

tmpl=$(api GET "/templates/$name") || exit 1
if [ "$(jq -c '.entrypoint' <<<"$tmpl")" != "$entrypoint" ]; then
	patched=$(api PATCH "/templates/$name" "$(jq -nc --argjson e "$entrypoint" '{entrypoint: $e}')") || exit 1
	revision=$(jq -r '.revision // empty' <<<"$patched")
	echo "pinned the entrypoint: $name@$revision"
fi
echo "template ready: set TON618_AGENT37_TEMPLATE=$name (or $name@$revision to pin this revision)"
