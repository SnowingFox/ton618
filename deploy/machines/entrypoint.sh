#!/bin/sh
# ton618 machine entrypoint: prepare /workspace, then run the daemon in machine mode.
#
#   docker run ton618/machine:latest              → ton618-daemon machine
#   docker run ton618/machine:latest --version    → ton618-daemon machine --version
#   docker run ton618/machine:latest claude -v    → runs that command instead (diagnostics)
set -eu

WORKSPACE=/workspace
SEED=/opt/ton618/workspace-seed

prepare_workspace() {
	if [ ! -w "$WORKSPACE" ]; then
		sudo -n chown "$(id -u):$(id -g)" "$WORKSPACE" 2>/dev/null || true
	fi

	# A machine created from a native snapshot (docker commit) gets a fresh, empty volume; the
	# snapshot carries the workspace in $SEED instead. Copy it in once, only into an empty
	# workspace, so an existing volume is never overwritten.
	if [ -d "$SEED" ] && [ ! -e "$WORKSPACE/.ton618/seeded" ]; then
		if [ -z "$(ls -A "$WORKSPACE" 2>/dev/null | grep -v '^\.ton618$' || true)" ]; then
			sudo -n cp -a "$SEED/." "$WORKSPACE/" && sudo -n chown -R "$(id -u):$(id -g)" "$WORKSPACE" || true
		fi
		mkdir -p "$WORKSPACE/.ton618" && : > "$WORKSPACE/.ton618/seeded" || true
	fi

	mkdir -p "$WORKSPACE/.ton618/claude" "$WORKSPACE/.ton618/worktrees" 2>/dev/null || true
	if [ -n "${TON618_DAEMON_SOCK:-}" ]; then
		mkdir -p "$(dirname "$TON618_DAEMON_SOCK")" 2>/dev/null || true
	fi
}

prepare_workspace

if [ "$#" -eq 0 ]; then
	set -- /opt/ton618/bin/ton618-daemon machine
fi
case "$1" in
	/opt/ton618/bin/ton618-daemon | ton618-daemon) ;;
	-*) set -- /opt/ton618/bin/ton618-daemon machine "$@" ;;
esac
exec "$@"
