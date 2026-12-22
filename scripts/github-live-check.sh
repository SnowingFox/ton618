#!/usr/bin/env bash
# Checks personal GitHub access (TON-371) against the real GitHub, with an organization, a GitHub App
# and two accounts that exist only for this. People do the clicks (create, connect, install); this
# script never asks for a token and never prints one.
#
#   scripts/github-live-check.sh start          # own server and database on this computer
#   scripts/github-live-check.sh check <org>    # after both people connected
#   scripts/github-live-check.sh revoked <org>  # after Milo revoked the App on GitHub
#   scripts/github-live-check.sh request <org>  # after Milo asked an organization for the App
#   scripts/github-live-check.sh stop           # keeps its data, `start` goes on with it
#   scripts/github-live-check.sh delete         # stops and deletes its data
#
# The same checks run against a stand-in for GitHub in `go test ./internal/turn -run TestGitHubChecks`.
#
# It touches nothing of your own ton618: its own Postgres, HOME, key and ports, all in one folder
# (TON618_GITHUB_CHECK_DIR, default ~/.cache/ton618-github-check).
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
dir="${TON618_GITHUB_CHECK_DIR:-$HOME/.cache/ton618-github-check}"
# The App's callback address contains the port, so it stays the same between starts.
port="${TON618_GITHUB_CHECK_PORT:-8741}"
pgport="${TON618_GITHUB_CHECK_PG_PORT:-55472}"
url="http://localhost:$port"
db="ton618_test_github"
dsn="postgres://ton618@127.0.0.1:$pgport/$db?sslmode=disable"

die() {
	echo "github-live-check: $*" >&2
	exit 1
}

case "$port$pgport" in *[!0-9]*) die "ports must be numbers" ;; esac
case "$port" in 8618 | 5178) die "port $port belongs to your own ton618" ;; esac
[ "$pgport" != 5438 ] || die "port 5438 belongs to your own ton618's database"

postgres_bin() {
	for d in "$(dirname "$(command -v initdb 2>/dev/null || echo /none/x)")" /opt/homebrew/opt/postgresql@*/bin /usr/local/opt/postgresql@*/bin /usr/lib/postgresql/*/bin; do
		if [ -x "$d/initdb" ] && [ -x "$d/pg_ctl" ]; then
			echo "$d"
			return
		fi
	done
	die "Postgres isn't installed (macOS: brew install postgresql@17)"
}

# The server this script started, or nothing. A PID alone could be another process by now.
server_pid() {
	local pid
	pid="$(cat "$dir/server.pid" 2>/dev/null || true)"
	if [ -n "$pid" ] && ps -o command= -p "$pid" 2>/dev/null | grep -qF "$dir/ton618-server"; then echo "$pid"; fi
}

stop_server() {
	local pid
	pid="$(server_pid)"
	if [ -n "$pid" ]; then
		kill "$pid"
		for _ in $(seq 1 50); do
			kill -0 "$pid" 2>/dev/null || break
			sleep 0.2
		done
		if kill -0 "$pid" 2>/dev/null; then die "the server (pid $pid) doesn't stop"; fi
	fi
	rm -f "$dir/server.pid"
}

# run_server <operator user id>
run_server() {
	(cd "$dir/home" && exec env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME="$dir/home" TMPDIR="$dir/tmp" LANG=en_US.UTF-8 \
		DATABASE_URL="$dsn" TON618_DATABASE_URL="$dsn" \
		TON618_ADDR="127.0.0.1:$port" TON618_PUBLIC_URL="$url" TON618_ALLOWED_ORIGINS="$url" \
		TON618_AUTH_MODE=jwt TON618_DEV_AUTH=1 TON618_EMAIL_PROVIDER=dev_log \
		TON618_OFFICIAL_OWNER_USER_ID="$1" TON618_SECRET_KEY_FILE="$dir/secret.key" \
		TON618_WEB_DIST="$root/apps/web/dist" TON618_MAGPIE_URL=http://127.0.0.1:9 \
		TON618_EMBEDDED_LOCAL_NODE=false TON618_MACHINES_ENABLED=false \
		nohup "$dir/ton618-server" >>"$dir/server.log" 2>&1 </dev/null) &
	echo $! >"$dir/server.pid"
	for _ in $(seq 1 150); do
		if curl -sf "http://127.0.0.1:$port/api/health" >/dev/null 2>&1; then return; fi
		[ -n "$(server_pid)" ] || die "the server ended, see $dir/server.log"
		sleep 0.2
	done
	die "the server doesn't answer, see $dir/server.log"
}

start() {
	local pg admin
	pg="$(postgres_bin)"
	if [ -n "$(server_pid)" ]; then stop_server; fi
	if curl -s -o /dev/null --max-time 2 "http://127.0.0.1:$port/"; then die "port $port is in use (TON618_GITHUB_CHECK_PORT picks another one)"; fi
	mkdir -p "$dir/home" "$dir/tmp"
	chmod 700 "$dir"
	touch "$dir/made-by-github-live-check"
	echo "Building the server and the web app..."
	(cd "$root/server" && go build -o "$dir/ton618-server" ./cmd/ton618-server) &
	local gobuild=$!
	if [ ! -f "$root/apps/web/dist/index.html" ] || [ -n "$(find "$root/apps/web/src" "$root/packages" -name node_modules -prune -o -type f -newer "$root/apps/web/dist/index.html" -print 2>/dev/null | head -1)" ]; then
		(cd "$root" && bun run build:web) >"$dir/web.log" 2>&1 || die "the web app doesn't build, see $dir/web.log"
	fi
	wait "$gobuild" || die "the server doesn't build"
	if [ ! -f "$dir/pg/PG_VERSION" ]; then
		"$pg/initdb" -D "$dir/pg" -U ton618 --auth=trust -E UTF8 --locale=C >"$dir/pg.log" 2>&1 || die "initdb failed, see $dir/pg.log"
	fi
	if ! "$pg/pg_ctl" -D "$dir/pg" status >/dev/null 2>&1; then
		"$pg/pg_ctl" -D "$dir/pg" -l "$dir/pg.log" -w -o "-p $pgport -c listen_addresses=127.0.0.1 -c unix_socket_directories= -c timezone=UTC" start >/dev/null || die "Postgres doesn't start, see $dir/pg.log"
	fi
	if ! "$pg/psql" -X -h 127.0.0.1 -p "$pgport" -U ton618 -d postgres -Atc "SELECT datname FROM pg_database" | grep -qx "$db"; then
		"$pg/createdb" -h 127.0.0.1 -p "$pgport" -U ton618 "$db"
	fi
	# Only the operator of a server may create its GitHub App: here that is Ada, once she exists.
	run_server ""
	admin="$(curl -sf -H 'Content-Type: application/json' -d '{"persona":"team-admin"}' "http://127.0.0.1:$port/api/dev/auth/login" |
		python3 -I -c 'import json,sys; print(json.load(sys.stdin)["user"]["id"])')" || die "Ada can't sign in, see $dir/server.log"
	stop_server
	run_server "$admin"
	echo "Ready: $url (this computer only). Next: the click page, then: $0 check <org>"
}

run_checks() {
	local org="${2:-}"
	[ -n "$org" ] || die "usage: $0 $1 <organization>"
	[ -n "$(server_pid)" ] || die "the test server isn't running: $0 start"
	# Tokens never reach the output of the test; the filter is a second safeguard.
	(cd "$root/server" && env -u DATABASE_URL -u TON618_DATABASE_URL TON618_GITHUB_LIVE="$1" TON618_GITHUB_LIVE_ORG="$org" \
		TON618_GITHUB_LIVE_KEY_FILE="$dir/secret.key" TON618_TEST_DATABASE_URL="$dsn" \
		go test ./internal/turn -run 'TestGitHubLive$' -count=1 -v -timeout 5m 2>&1) |
		sed -E 's/(gh[a-z]|github_pat)_[A-Za-z0-9_]+/<token>/g; s/^ +github_[a-z_]+_test\.go:[0-9]+: //' |
		{ grep -vE '^(=== RUN|PASS$|FAIL$|exit status)' || true; }
}

stop() {
	stop_server
	if [ -f "$dir/pg/PG_VERSION" ]; then "$(postgres_bin)/pg_ctl" -D "$dir/pg" -w stop >/dev/null 2>&1 || true; fi
}

case "${1:-}" in
start) start ;;
check | revoked | request) run_checks "$@" ;;
stop) stop && echo "Stopped. Its data is in $dir" ;;
delete)
	[ -f "$dir/made-by-github-live-check" ] || die "$dir isn't a folder this script made"
	stop
	rm -rf "$dir"
	echo "Deleted $dir. The organization and the App on GitHub are still there."
	;;
*)
	sed -n '2,19p' "$0" | sed 's/^# \{0,1\}//'
	exit 2
	;;
esac
