# shellcheck shell=bash
# New turns are held while ton618-server restarts (sourced by remote.sh). Where Cloud is on, two servers beside each
# other can each start an agent in the same sandbox, and the two cut each other off (TON-429). So there is no hot
# reload there: hold new turns, let the running ones finish, stop, start, wait for the agents, end the hold. No turn is
# cut, and messages sent meanwhile start by themselves. The rules of the hold are in the database (migration 096).

HOLD_BY="deploy script"
HOLD_IDS=""
HELD=""

# db_line <sql>: one answer of the ton618 database.
db_line() {
  docker exec -i "${TON618_POSTGRES_CONTAINER:-ton618-postgres}" psql -X -q -v ON_ERROR_STOP=1 -U ton618 -d ton618 -At -F ' ' -c "$1" </dev/null
}

# cloud_is_on: a provider is set, a service is stored, or a sandbox still exists. No answer counts as on.
cloud_is_on() {
  local p rows
  p="$(sed -n 's/^TON618_CLOUD_PROVIDER=//p' "$ETC/env" | tail -n 1 | tr -d "\"' ")"
  case "$p" in "" | off | none) ;; *) return 0 ;; esac
  grep -q '^E2B_API_KEY=.' "$ETC/env" && return 0
  rows="$(db_line "SELECT (SELECT COUNT(*) FROM cloud_services WHERE enabled) + (SELECT COUNT(*) FROM cloud_sandboxes WHERE state NOT IN ('killed','failed'))")" || return 0
  [ "$rows" != 0 ]
}

# end_hold: gives new turns free again. Safe to call twice.
end_hold() {
  [ -n "$HELD" ] || return 0
  HELD=""
  log "$(db_line "SELECT 'new turns start again, '||waiting_messages||' message(s) waited' FROM turn_hold_end('$HOLD_BY')" || echo "WARNING: could not end the hold; it ends by itself after 25 minutes")"
}

# hold_and_drain: holds new turns and returns when nothing runs. After TON618_DEPLOY_IDLE_WAIT (default 20 minutes) it
# ends the hold and fails: nothing was restarted and no turn was cut.
hold_and_drain() {
  local max="${TON618_DEPLOY_IDLE_WAIT:-1200}" begun now a r last=""
  begun="$(date +%s)"
  db_line "SELECT active FROM turn_hold_start('$HOLD_BY', 25, 'update')" >/dev/null || { log "ERROR: could not hold new turns"; return 1; }
  HELD=1
  while :; do
    a="$(server_health | { json_field activeTurns || true; })"
    r="$(db_line "SELECT ready, running_turns, (SELECT COUNT(*) FROM cloud_sandboxes WHERE state NOT IN ('killed','failed','paused','running')) FROM turn_hold_status")" || r="no answer"
    [ "$a $r" = "0 t 0 0" ] && break
    [ "$a $r" = "$last" ] || log "waits for running turns (server: ${a:-?}, database: $r)"
    last="$a $r"
    now="$(date +%s)"
    if [ $((now - begun)) -ge "$max" ]; then
      log "ERROR: a turn still runs after ${max}s; nothing was restarted"
      end_hold
      return 1
    fi
    sleep 1
  done
  HOLD_IDS="$(db_line "SELECT COALESCE(string_agg(quote_literal(id::text), ','), '') FROM thread_queued_messages WHERE held")" || HOLD_IDS=""
}

# after_restart: waits until the agent of every running sandbox has used its token again, then ends the hold. A turn that
# came before its agent would make the server start a second one.
after_restart() {
  local since missing=x i left
  since="$(date -d "$(systemctl show -p ActiveEnterTimestamp --value ton618-server)" +%s)"
  for i in $(seq 1 90); do
    missing="$(db_line "SELECT COUNT(*) FROM cloud_sandboxes s WHERE s.state = 'running' AND s.agent_connected_at IS NOT NULL AND NOT EXISTS (SELECT 1 FROM node_tokens n WHERE n.node_id = s.node_id AND n.revoked_at IS NULL AND n.last_used_at >= to_timestamp($since) - INTERVAL '2 seconds')")" || missing="?"
    [ "$missing" = 0 ] && break
    sleep 1
  done
  [ "$missing" = 0 ] || log "WARNING: after ${i}s the agent of $missing running sandbox(es) is not back"
  end_hold
  [ -n "$HOLD_IDS" ] || return 0
  for _ in $(seq 1 60); do
    left="$(db_line "SELECT COUNT(*) FROM thread_queued_messages WHERE id::text IN ($HOLD_IDS)")" || left="?"
    [ "$left" = 0 ] && return 0
    sleep 1
  done
  log "WARNING: $left message(s) that waited have not started yet"
}
