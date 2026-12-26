# shellcheck shell=bash
# New turns are held while ton618-server restarts (sourced by remote.sh). Where Cloud is on, two servers beside each
# other can each start an agent in the same sandbox, and the two cut each other off (TON-429). So there is no hot
# reload there: hold new turns, let the running ones finish, stop, start, wait for the agents, end the hold. No turn is
# cut, and messages sent meanwhile start by themselves. The rules of the hold are in the database (migration 096).

HOLD_BY="deploy script $(date -u +%Y%m%dT%H%M%SZ)-$$" # this run: nobody else's hold is used or ended
HOLD_IDS=""
HELD=""
# shellcheck disable=SC2034 # read by remote.sh: the new version is live, but the hold could not be ended
HOLD_STUCK=""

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

# our_hold <seconds>: this run's hold is on, for at least that long.
our_hold() {
  [ "$(db_line "SELECT turn_hold_on(h) AND h.started_by = '$HOLD_BY' AND h.held_until > clock_timestamp() + make_interval(secs => $1) FROM turn_hold h WHERE h.id")" = t ]
}

# whose_hold <started>: ours = this run's hold is on, for as long as a deploy needs it; other = somebody else holds new
# turns; none = nobody does; short = ours, but its time is too short by now. Nothing after five questions without an answer. started is empty when turn_hold_start gave no
# answer either: it may still be at work, so "none" is asked again too.
whose_hold() {
  local answer="" _
  for _ in 1 2 3 4 5; do
    answer="$(db_line "SELECT CASE WHEN NOT turn_hold_on(h) THEN 'none' WHEN h.started_by <> '$HOLD_BY' THEN 'other' WHEN h.held_until > clock_timestamp() + make_interval(secs => 1380) THEN 'ours' ELSE 'short' END FROM turn_hold h WHERE h.id")" || answer=""
    [ -n "$answer" ] && [ "$answer$1" != none ] && break
    sleep 2
  done
  echo "$answer"
}

# END_OUR_HOLD ends the hold only if it is this run's. The row is locked before its owner is read: turn_hold_end ends whatever
# hold is on, and somebody else could take one between the look and the end (TH-2784's review of TON-438).
END_OUR_HOLD="SELECT CASE WHEN turn_hold_on(h) AND h.started_by = '$HOLD_BY' THEN (SELECT 'ended, '||e.waiting_messages||' message(s) waited' FROM turn_hold_end('$HOLD_BY') e WHERE NOT e.active) ELSE 'over already' END FROM (SELECT * FROM turn_hold WHERE id FOR UPDATE) h"

# end_hold: gives new turns free again, if the hold is this run's. Fails when it could not. Safe to call twice.
end_hold() {
  local answer="" _
  [ -n "$HELD" ] || return 0
  for _ in 1 2 3 4 5; do
    answer="$(db_line "$END_OUR_HOLD")" || answer=""
    [ -n "$answer" ] && { HELD=""; log "hold on new turns: $answer"; return 0; }
    sleep 2
  done
  log "ERROR: could not end the hold on new turns; it ends by itself within 25 minutes, or with this, which leaves any other hold alone: $END_OUR_HOLD"
  return 1
}

# hold_and_drain: holds new turns and returns when nothing runs. After TON618_DEPLOY_IDLE_WAIT (default 20 minutes, at
# most 22) it ends the hold and fails: nothing was restarted and no turn was cut. A hold that is on already belongs to
# somebody else: it is left alone, and nothing is restarted. When the database doesn't say whose it is, end_hold asks once
# more and ends it only if it is this run's (TON-438).
hold_and_drain() {
  local max="${TON618_DEPLOY_IDLE_WAIT:-1200}" begun now a r last="" started=1
  [ "$max" -le 1320 ] || max=1320 # the hold lasts 25 minutes, and the restart needs some of them
  begun="$(date +%s)"
  db_line "SELECT active FROM turn_hold_start('$HOLD_BY', 25, 'update')" >/dev/null || started=""
  case "$(whose_hold "$started")" in
  ours) HELD=1 ;;
  other) log "ERROR: somebody else holds new turns; nothing was restarted"; return 1 ;;
  none) log "ERROR: could not hold new turns; nothing was restarted"; return 1 ;;
  *)
    log "ERROR: the database didn't say in time who holds new turns; nothing was restarted"
    HELD=1
    end_hold || true
    return 1
    ;;
  esac
  while :; do
    a="$(server_health | { json_field activeTurns || true; })"
    r="$(db_line "SELECT ready, running_turns, (SELECT COUNT(*) FROM cloud_sandboxes WHERE state NOT IN ('killed','failed','paused','running')) FROM turn_hold_status")" || r="no answer"
    # The last question before the restart: the hold is still this run's and lasts longer than a restart takes.
    [ "$a $r" = "0 t 0 0" ] && our_hold 120 && return 0
    [ "$a $r" = "$last" ] || log "waits for running turns (server: ${a:-?}, database: $r)"
    last="$a $r"
    now="$(date +%s)"
    if [ $((now - begun)) -ge "$max" ]; then
      log "ERROR: a turn still runs after ${max}s, or the hold is gone; nothing was restarted"
      end_hold || true
      return 1
    fi
    sleep 1
  done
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
  HOLD_IDS="$(db_line "SELECT COALESCE(string_agg(quote_literal(id::text), ','), '') FROM thread_queued_messages WHERE held")" || HOLD_IDS=""
  end_hold || return 1
  [ -n "$HOLD_IDS" ] || return 0
  for _ in $(seq 1 60); do
    left="$(db_line "SELECT COUNT(*) FROM thread_queued_messages WHERE id::text IN ($HOLD_IDS)")" || left="?"
    [ "$left" = 0 ] && return 0
    sleep 1
  done
  log "WARNING: $left message(s) that waited have not started yet"
}
