import { cpSync, readFileSync, writeFileSync } from "node:fs";
import path from "node:path";

// deploy.sh uploads the whole folder deploy/lighthouse and calls <upload>/deploy/remote.sh there: remote.sh reads the
// files beside it (hold-turns.sh). A test that takes remote.sh alone out of its folder stops in its first lines, and
// every case that expects a failure passes without having tested anything (TON-527).

const SOURCE = path.resolve(import.meta.dir, "../deploy/lighthouse");
const DISPATCH = '\ncase "${1:-}" in';

/**
 * Lays the host scripts out in dir as deploy.sh uploads them and returns the path of remote.sh there. `standIns` is shell
 * code that replaces functions and programs. It comes after the script's own functions and before the command is chosen.
 */
export function layOutHostScripts(dir: string, standIns: string): string {
  const deploy = path.join(dir, "deploy");
  cpSync(SOURCE, deploy, { recursive: true });
  const remote = path.join(deploy, "remote.sh");
  const script = readFileSync(remote, "utf8");
  const at = script.lastIndexOf(DISPATCH);
  if (at < 0) throw new Error("remote.sh no longer chooses its command with a case at its end");
  writeFileSync(remote, `${script.slice(0, at)}\n${standIns}\n${script.slice(at)}`);
  return remote;
}
