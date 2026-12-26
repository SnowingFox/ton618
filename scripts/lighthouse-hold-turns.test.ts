import { describe, expect, test } from "bun:test";
import { spawnSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";

// TON-438: where Cloud is on, a deploy holds new turns while it restarts the server. It ends its own hold whatever answers of
// the database are lost, and never touches the hold of somebody else. The real hold_and_drain runs; the database is a stand-in
// that keeps who holds new turns in a file and loses the answers a case names.

const SCRIPT = path.resolve(import.meta.dir, "../deploy/lighthouse/hold-turns.sh");

/** An answer that is lost: `start 1` = the first one to turn_hold_start. "after" = the database did it, and only the answer is lost. */
type Lost = { question: "start" | "whose" | "end"; times: number; after?: boolean };

function drain(lost: Lost[] = [], holder = "") {
  const dir = mkdtempSync(path.join(tmpdir(), "ton-hold-"));
  const at = (name: string) => path.join(dir, name);
  writeFileSync(at("holder"), holder);
  writeFileSync(at("asked"), "");
  const rules = lost.map((l) => `${l.question}) [ "$n" -gt ${l.times} ] || ${l.after ? "{ act >/dev/null; return 1; }" : "return 1"} ;;`).join("\n    ");
  const script = `set -euo pipefail
ETC=${JSON.stringify(dir)}
. ${JSON.stringify(SCRIPT)}
log() { echo "$*"; }
sleep() { :; }
server_health() { echo '{"activeTurns":0}'; }
json_field() { cat >/dev/null; echo 0; }
db_line() {
  local sql="$1" kind n
  case "$sql" in
  *turn_hold_start*) kind=start ;;
  *turn_hold_end*) kind=end ;;
  *"secs => 1380"*) kind=whose ;;
  *turn_hold_status*) kind=status ;;
  *) kind=last ;;
  esac
  echo "$kind" >>"$ETC/asked"
  n="$(grep -c "^$kind$" "$ETC/asked")"
  act() {
    local holder; holder="$(cat "$ETC/holder")"
    case "$kind" in
    start) [ -n "$holder" ] || printf '%s' "$HOLD_BY" >"$ETC/holder"; echo t ;;
    whose) if [ -z "$holder" ]; then echo none; elif [ "$holder" = "$HOLD_BY" ]; then echo ours; else echo other; fi ;;
    end) if [ "$holder" = "$HOLD_BY" ]; then : >"$ETC/holder"; echo "ended, 0 message(s) waited"; else echo "over already"; fi ;;
    status) echo "t 0 0" ;;
    last) [ "$holder" = "$HOLD_BY" ] && echo t || echo f ;;
    esac
  }
  case "$kind" in
    ${rules}
  esac
  act
}
rc=0
hold_and_drain || rc=$?
echo "rc=$rc held=$HELD ours=$([ "$(cat "$ETC/holder")" = "$HOLD_BY" ] && echo yes || echo no)"
`;
  try {
    const run = spawnSync("bash", ["-c", script], { encoding: "utf8" });
    expect(run.stderr).toBe("");
    const lines = run.stdout.trim().split("\n");
    return { end: lines.at(-1), said: lines.slice(0, -1).join("\n"), holder: readFileSync(at("holder"), "utf8"), asked: readFileSync(at("asked"), "utf8").trim().split("\n") };
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

const READY = "rc=0 held=1 ours=yes"; // the restart comes next, and ends the hold after it
const STOPPED = "rc=1 held= ours=no"; // nothing is restarted, and no hold of this run is left

describe("a deploy that holds new turns", () => {
  test("goes on when the hold is its own", () => {
    expect(drain()).toMatchObject({ end: READY, said: "" });
  });

  test("asks again when the first question gets no answer", () => {
    expect(drain([{ question: "whose", times: 1 }])).toMatchObject({ end: READY, said: "" });
    expect(drain([{ question: "whose", times: 4 }])).toMatchObject({ end: READY, said: "" });
  });

  test("ends its own hold when it never hears whose it is", () => {
    const run = drain([{ question: "whose", times: 99 }]);
    expect(run.end).toBe(STOPPED);
    expect(run.said).toContain("the database didn't say in time who holds new turns; nothing was restarted");
    expect(run.said).toContain("hold on new turns: ended");
    expect(run.said).not.toContain("somebody else");
    expect(run.asked.filter((q) => q === "whose")).toHaveLength(5);
  });

  test("goes on when only the answer to its start was lost", () => {
    expect(drain([{ question: "start", times: 1, after: true }])).toMatchObject({ end: READY });
  });

  test("stops when it couldn't start a hold", () => {
    const run = drain([{ question: "start", times: 1 }]);
    expect(run.end).toBe(STOPPED);
    expect(run.said).toBe("ERROR: could not hold new turns; nothing was restarted");
  });

  test("leaves the hold of somebody else alone, also without an answer", () => {
    const known = drain([], "operator");
    expect(known).toMatchObject({ end: STOPPED, holder: "operator", said: "ERROR: somebody else holds new turns; nothing was restarted" });
    expect(known.asked).not.toContain("end");
    expect(drain([{ question: "whose", times: 99 }], "operator")).toMatchObject({ end: STOPPED, holder: "operator" });
  });

  test("says how to end it by hand when the database is gone for good", () => {
    const run = drain([{ question: "whose", times: 99 }, { question: "end", times: 99 }]);
    expect(run.end).toBe("rc=1 held=1 ours=yes");
    expect(run.said).toContain("could not end the hold on new turns; it ends by itself within 25 minutes");
    // By hand it is the same statement: the owner is read under a lock, so a hold that somebody takes meanwhile stays.
    expect(run.said).toMatch(/turn_hold_end\('deploy script .*FROM \(SELECT \* FROM turn_hold WHERE id FOR UPDATE\) h$/m);
  });
});
