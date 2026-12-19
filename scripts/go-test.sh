#!/bin/sh
# Run the Go test suite against a throwaway Postgres database (TON-193).
#
# Go tests read only TON618_TEST_DATABASE_URL and refuse the live `ton618` database. When the
# variable is unset, this script creates ton618_test_<epoch>_<pid> on the compose Postgres
# (127.0.0.1:${POSTGRES_PORT:-5438}), runs `go test -race` with it, and drops it (plus the
# _telemetry / _telemetry_api databases the tests derive from it) on exit.
#
#   make test-go                                  # whole suite, throwaway database
#   GO_TEST_ARGS='./internal/db/ -run TestX' make test-go
#   TON618_TEST_DATABASE_URL=postgres://…/ton618_test_mine make test-go   # bring your own
set -eu

cd "$(dirname "$0")/../server"

PGUSER_="${POSTGRES_USER:-ton618}"
PGPASS_="${POSTGRES_PASSWORD:-ton618}"
PGHOST_="${POSTGRES_HOST:-127.0.0.1}"
PGPORT_="${POSTGRES_PORT:-5438}"
GO_TEST_ARGS="${GO_TEST_ARGS:-./...}"

# psql against the maintenance database: local psql when present, else the compose container.
admin_sql() {
	if command -v psql >/dev/null 2>&1; then
		PGPASSWORD="$PGPASS_" psql -X -q -v ON_ERROR_STOP=1 -h "$PGHOST_" -p "$PGPORT_" -U "$PGUSER_" -d postgres -c "$1"
	else
		(cd .. && docker compose exec -T postgres psql -X -q -v ON_ERROR_STOP=1 -U "$PGUSER_" -d postgres -c "$1")
	fi
}

created=""
cleanup() {
	status=$?
	if [ -n "$created" ]; then
		for db in "$created" "${created}_telemetry" "${created}_telemetry_api"; do
			case "$db" in
			*_test_*) admin_sql "DROP DATABASE IF EXISTS \"$db\" WITH (FORCE)" >/dev/null 2>&1 || echo "go-test: could not drop $db" >&2 ;;
			*) echo "go-test: refusing to drop $db (not a *_test_* database)" >&2 ;;
			esac
		done
	fi
	exit "$status"
}

if [ -z "${TON618_TEST_DATABASE_URL:-}" ]; then
	name="ton618_test_$(date +%s)_$$"
	case "$name" in *_test_*) ;; *) echo "go-test: bad database name $name" >&2; exit 1 ;; esac
	trap cleanup EXIT INT TERM
	admin_sql "CREATE DATABASE \"$name\"" >/dev/null
	created="$name"
	TON618_TEST_DATABASE_URL="postgres://${PGUSER_}:${PGPASS_}@${PGHOST_}:${PGPORT_}/${name}?sslmode=disable"
	echo "go-test: throwaway database $name"
fi

case "$TON618_TEST_DATABASE_URL" in
*test*) ;;
*) echo "go-test: TON618_TEST_DATABASE_URL must name a ton618_test_* database" >&2; exit 1 ;;
esac

# DATABASE_URL / GALAXIA_TELEMETRY_DATABASE_URL (and its pre-rename TON618_ name) usually point at
# the live server; never pass them on.
# shellcheck disable=SC2086 # GO_TEST_ARGS is a word list on purpose
env -u DATABASE_URL -u GALAXIA_TELEMETRY_DATABASE_URL -u TON618_TELEMETRY_DATABASE_URL TON618_TEST_DATABASE_URL="$TON618_TEST_DATABASE_URL" \
	go test -race $GO_TEST_ARGS
