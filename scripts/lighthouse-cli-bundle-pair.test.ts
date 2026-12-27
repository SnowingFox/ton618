import { describe, expect, test } from "bun:test";
import { spawnSync } from "node:child_process";
import { existsSync, lstatSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, realpathSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";

import { layOutHostScripts } from "./lighthouse-host-scripts";

// TON-347: a Lighthouse release swaps ton618-server and the `ton` CLI bundle it syncs into cloud
// sandboxes as one pair. If the release fails after the swap (gateway, ingress check, a rejected
// restart, a handoff that never takes over), both go back together, including a server or bundle
// that was absent before. A failed retry of the live revision never breaks the live CLI.
// The real `remote.sh release` runs with the files beside it, as deploy.sh calls it; systemd, bun, the gateway, the
// database and the health endpoint are stand-ins.

const T = 60_000; // generous: the failed-handoff case runs the real 90-step wait (sleep stubbed)

type Prior = { server: boolean; bundle: "link" | "file" | "absent"; cfg?: string };
type Fail = "none" | "bun-install" | "gateway" | "ingress" | "restart" | "handoff" | "hold";
type Run = { rev: string; server: string; cli: string; fail?: Fail; active?: boolean; cfg?: string; cloud?: boolean };

function makeHost(prior: Prior) {
  const dir = mkdtempSync(path.join(tmpdir(), "ton-release-pair-"));
  const root = path.join(dir, "root");
  const share = path.join(root, "share", "ton618");
  mkdirSync(path.join(root, "bin"), { recursive: true });
  mkdirSync(path.join(root, "state"), { recursive: true });
  mkdirSync(path.join(root, "etc"), { recursive: true });
  writeFileSync(path.join(root, "etc", "env"), "");
  mkdirSync(share, { recursive: true });
  if (prior.server) writeFileSync(path.join(root, "bin", "ton618-server"), "server A\n");
  if (prior.bundle === "link") {
    writeFileSync(path.join(share, "cli-aaaaaaaaaaaa.js"), "cli A\n");
    symlinkSync(path.join(share, "cli-aaaaaaaaaaaa.js"), path.join(share, "cli.js"));
  } else if (prior.bundle === "file") {
    writeFileSync(path.join(share, "cli.js"), "cli A\n");
  }
  if (prior.cfg) writeFileSync(path.join(root, "state", "ton618-server.sum"), prior.cfg + "\n");
  return { dir, root, share, cleanup: () => rmSync(dir, { recursive: true, force: true }) };
}

function release(h: ReturnType<typeof makeHost>, r: Run) {
  const fail = r.fail ?? "none";
  const src = mkdtempSync(path.join(h.dir, "upload-"));
  const tree = mkdtempSync(path.join(h.dir, "tree-"));
  for (const d of ["apps/docs/.next", "apps/site/.next", "apps/cli", "deploy/lighthouse/gateway", "deploy/lighthouse/magpie"]) {
    mkdirSync(path.join(tree, d), { recursive: true });
  }
  writeFileSync(path.join(tree, "deploy/lighthouse/magpie/magpie-supply"), "#!/bin/sh\n");
  expect(spawnSync("tar", ["-czf", path.join(src, "source.tar.gz"), "-C", tree, "."]).status).toBe(0);
  writeFileSync(path.join(src, "ton618-server"), r.server + "\n");
  const pid = path.join(h.dir, "pid");
  writeFileSync(pid, "100");
  // What the script reached, in order: a release that fails must have come as far as the step that fails.
  const steps = path.join(h.dir, "steps");
  writeFileSync(steps, "");
  const q = JSON.stringify;
  const stubs = `
ROOT=${q(h.root)}
STATE=${q(path.join(h.root, "state"))}
ETC=${q(path.join(h.root, "etc"))}
step() { echo "$1" >> ${q(steps)}; }
fails() { [ ${q(fail)} = "$1" ] && step "$1 fails"; }
log() { :; }
sleep() { :; }
chown() { :; }
journalctl() { :; }
config_sum() { echo ${q(r.cfg ?? "cfg-1")}; }
systemctl() {
  case "$1 \${2:-}" in
  "is-active --quiet") [ ${q(r.active === false ? "no" : "yes")} = yes ] ;;
  "restart ton618-server") if fails restart; then return 1; fi; step restarted; echo 200 > ${q(pid)} ;;
  "reload ton618-server") step reloaded ;;
  *) : ;;
  esac
}
# The database, asked through docker. Without Cloud nothing is counted; with it a hold can be refused.
docker() {
  case "\${!#}" in
  *"FROM cloud_services"*) echo ${r.cloud ? 1 : 0} ;;
  *turn_hold_start*) if fails hold; then return 1; fi; step held; echo t ;;
  *"THEN 'ours'"*) if fails hold; then echo none; else echo ours; fi ;;
  *"FROM turn_hold_status"*) echo "t 0 0" ;;
  *turn_hold_end*) step freed; echo "ended, 0 message(s) waited" ;;
  *"FROM cloud_sandboxes"*) echo 0 ;;
  *string_agg*) echo "" ;;
  *) echo t ;;
  esac
}
upgrade_gateway() { ! fails gateway; }
/usr/local/sbin/magpie-supply() { :; }
verify_cloudflared_preview_ingress() { ! fails ingress; }
bun() {
  case "$1 \${2:-}" in
  "install --frozen-lockfile") ! fails bun-install ;;
  "run build:cli") mkdir -p apps/cli/dist; [ -z ${q(r.cli)} ] || echo ${q(r.cli)} > apps/cli/dist/cli.js ;;
  *) : ;;
  esac
}
/usr/local/bin/bun() { bun "$@"; }
main_pid() { cat ${q(pid)}; }
server_health() {
  if fails handoff; then return 1; fi
  echo 200 > ${q(pid)}
  printf '{"pid":"200","revision":"%s","drainingTurns":0,"activeTurns":0}' ${q(r.rev)}
}
# The release puts magpie-supply into /usr/local/sbin. Nothing outside the test's own folder is written.
install() {
  case "\${!#}" in
  ${h.dir}/*) command install "$@" ;;
  /usr/local/sbin/magpie-supply) [ -f "\${*: -2:1}" ] ;;
  *) echo "the test must not write \${!#}" >&2; return 1 ;;
  esac
}
date() { if [ "$1" = -d ]; then echo 1000; else command date "$@"; fi; } # GNU only as well
# GNU mv -T is not on every test machine; the swap itself is what is tested.
mv() { if [ "$1" = -Tf ]; then rm -f "$3"; command mv -f "$2" "$3"; else command mv "$@"; fi; }
`;
  const res = spawnSync("bash", [layOutHostScripts(src, stubs), "release", src, r.rev], {
    encoding: "utf8",
    env: { ...process.env, PATH: process.env.PATH ?? "/usr/bin:/bin" },
  });
  return { status: res.status, stderr: res.stderr, steps: [...new Set(readFileSync(steps, "utf8").split("\n").filter(Boolean))] };
}

/** The release failed, and at this step: not before it. */
function expectFailedAt(res: ReturnType<typeof release>, fail: Fail) {
  expect(res.status, res.stderr).not.toBe(0);
  expect(res.steps, res.stderr).toContain(`${fail} fails`);
}

function inspect(h: ReturnType<typeof makeHost>) {
  const server = path.join(h.root, "bin", "ton618-server");
  const link = path.join(h.share, "cli.js");
  let bundle = "absent";
  let target = "";
  if (existsSync(link)) {
    bundle = readFileSync(link, "utf8").trim();
    target = realpathSync(link);
  } else {
    try {
      lstatSync(link);
      bundle = "dangling";
    } catch {}
  }
  const stateFile = path.join(h.root, "state", "ton618-server.sum");
  return {
    server: existsSync(server) ? readFileSync(server, "utf8").trim() : "absent",
    bundle,
    target,
    state: existsSync(stateFile) ? readFileSync(stateFile, "utf8").trim() : "",
    bundles: readdirSync(h.share).filter((f) => /^cli-[0-9a-f]+\.js$/.test(f)),
  };
}

function withHost(prior: Prior, fn: (h: ReturnType<typeof makeHost>) => void) {
  const h = makeHost(prior);
  try {
    fn(h);
  } finally {
    h.cleanup();
  }
}

const B: Run = { rev: "bbbbbbbbbbbb", server: "server B", cli: "cli B" };

describe("Lighthouse release swaps the server and its ton CLI as one pair (TON-347)", () => {
  test("a successful release serves binary B with B's bundle, a content-addressed copy outside the release dir", () => {
    withHost({ server: true, bundle: "link", cfg: "cfg-1" }, (h) => {
      const res = release(h, B);
      expect(res.status, res.stderr).toBe(0);
      const s = inspect(h);
      expect([s.server, s.bundle]).toEqual(["server B", "cli B"]);
      expect(path.dirname(s.target)).toBe(realpathSync(h.share));
      expect(path.basename(s.target)).toMatch(/^cli-[0-9a-f]{12}\.js$/);
    });
  }, T);

  for (const bundle of ["link", "file", "absent"] as const) {
    for (const fail of ["gateway", "ingress", "handoff"] as const) {
      test(`a ${fail} failure restores binary A and its CLI (prior bundle: ${bundle})`, () => {
        withHost({ server: true, bundle, cfg: "cfg-1" }, (h) => {
          expectFailedAt(release(h, { ...B, fail }), fail);
          const s = inspect(h);
          expect([s.server, s.bundle]).toEqual(["server A", bundle === "absent" ? "absent" : "cli A"]);
        });
      }, T);
    }
  }

  // Review v2 M1a: the hard-restart paths (unit/env changed, service not running) must fail the
  // release when the restart is rejected, restore the pair and keep the old config state.
  for (const [label, run] of [
    ["unit or env changed", { ...B, fail: "restart", cfg: "cfg-2" }],
    ["service not running", { ...B, fail: "restart", active: false }],
  ] as const) {
    test(`a rejected hard restart (${label}) fails the release and restores A+A`, () => {
      withHost({ server: true, bundle: "link", cfg: "cfg-1" }, (h) => {
        expectFailedAt(release(h, run as Run), "restart");
        const s = inspect(h);
        expect([s.server, s.bundle, s.state]).toEqual(["server A", "cli A", "cfg-1"]);
      });
    }, T);
  }

  test("an accepted hard restart records the new config and keeps B+B", () => {
    withHost({ server: true, bundle: "link", cfg: "cfg-1" }, (h) => {
      const res = release(h, { ...B, cfg: "cfg-2" });
      expect(res.status, res.stderr).toBe(0);
      const s = inspect(h);
      expect([s.server, s.bundle, s.state]).toEqual(["server B", "cli B", "cfg-2"]);
    });
  }, T);

  // Where Cloud is on, hold-turns.sh decides (TON-429): no hot reload, new turns are held around the restart.
  test("with Cloud on the server is restarted under a hold, which ends after it", () => {
    withHost({ server: true, bundle: "link", cfg: "cfg-1" }, (h) => {
      const res = release(h, { ...B, cloud: true });
      expect(res.status, res.stderr).toBe(0);
      expect(res.steps).toEqual(["held", "restarted", "freed"]);
      const s = inspect(h);
      expect([s.server, s.bundle]).toEqual(["server B", "cli B"]);
    });
  }, T);

  test("with Cloud on and no hold nothing is restarted, and A+A come back", () => {
    withHost({ server: true, bundle: "link", cfg: "cfg-1" }, (h) => {
      const res = release(h, { ...B, cloud: true, fail: "hold" });
      expectFailedAt(res, "hold");
      expect(res.steps).not.toContain("restarted");
      const s = inspect(h);
      expect([s.server, s.bundle]).toEqual(["server A", "cli A"]);
    });
  }, T);

  // Review v2 L2: a failed first install leaves neither half behind.
  for (const fail of ["restart", "ingress"] as const) {
    test(`a failed first install (${fail}) leaves no server and no CLI`, () => {
      withHost({ server: false, bundle: "absent" }, (h) => {
        expectFailedAt(release(h, { ...B, fail, active: false }), fail);
        const s = inspect(h);
        expect([s.server, s.bundle]).toEqual(["absent", "absent"]);
      });
    }, T);
  }

  test("a build that produced no CLI bundle fails before anything is swapped", () => {
    withHost({ server: true, bundle: "link", cfg: "cfg-1" }, (h) => {
      const res = release(h, { ...B, cli: "" });
      expect(res.status).not.toBe(0);
      expect(res.stderr).toContain("the ton CLI bundle was not built");
      const s = inspect(h);
      expect([s.server, s.bundle]).toEqual(["server A", "cli A"]);
    });
  }, T);

  // Review v2 M2: retrying the live revision rebuilds its release dir; the live CLI must survive a
  // failure there, so a process started now still finds its bundle.
  test("a failed retry of the live revision keeps the live CLI resolvable", () => {
    withHost({ server: false, bundle: "absent" }, (h) => {
      const A: Run = { rev: "aaaaaaaaaaaa", server: "server A", cli: "cli A", active: false };
      const first = release(h, A);
      expect(first.status, first.stderr).toBe(0);
      const live = realpathSync(path.join(h.root, "current"));
      expectFailedAt(release(h, { ...A, active: true, fail: "bun-install" }), "bun-install");
      const s = inspect(h);
      expect([s.server, s.bundle]).toEqual(["server A", "cli A"]);
      // The live release dir (site, docs, routes.json) was not rebuilt in place either.
      expect(realpathSync(path.join(h.root, "current"))).toBe(live);
      expect(existsSync(path.join(live, "apps", "site", ".next"))).toBe(true);
    });
  }, T);

  test("old CLI bundles are pruned like releases, never the linked one", () => {
    withHost({ server: false, bundle: "absent" }, (h) => {
      for (let i = 1; i <= 5; i++) {
        const res = release(h, { rev: `rev${i}`.padEnd(12, "0"), server: `server ${i}`, cli: `cli ${i}`, active: i > 1 });
        expect(res.status, res.stderr).toBe(0);
      }
      const s = inspect(h);
      expect(s.bundle).toBe("cli 5");
      expect(s.bundles.length).toBeLessThanOrEqual(3);
      expect(s.bundles).toContain(path.basename(s.target));
    });
  }, T);
});
