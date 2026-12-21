import { describe, expect, test } from "bun:test";
import { spawnSync } from "node:child_process";
import { existsSync, lstatSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, realpathSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";

// TON-347: a Lighthouse release swaps ton618-server and the `ton` CLI bundle it syncs into cloud
// sandboxes as one pair. If the release fails after the swap (gateway, ingress check, a rejected
// restart, a handoff that never takes over), both go back together, including a server or bundle
// that was absent before. A failed retry of the live revision never breaks the live CLI.
// The real release() runs; systemd, bun, the gateway and the health endpoint are stand-ins.

const REPO_ROOT = path.resolve(import.meta.dir, "..");
const REMOTE = readFileSync(path.join(REPO_ROOT, "deploy/lighthouse/remote.sh"), "utf8");
const REMOTE_FUNCTIONS = REMOTE.slice(0, REMOTE.lastIndexOf('\ncase "${1:-}" in'));
const T = 60_000; // generous: the failed-handoff case runs the real 90-step wait (sleep stubbed)

type Prior = { server: boolean; bundle: "link" | "file" | "absent"; cfg?: string };
type Fail = "none" | "bun-install" | "gateway" | "ingress" | "restart" | "handoff";
type Run = { rev: string; server: string; cli: string; fail?: Fail; active?: boolean; cfg?: string };

function makeHost(prior: Prior) {
  const dir = mkdtempSync(path.join(tmpdir(), "ton-release-pair-"));
  const root = path.join(dir, "root");
  const share = path.join(root, "share", "ton618");
  mkdirSync(path.join(root, "bin"), { recursive: true });
  mkdirSync(path.join(root, "state"), { recursive: true });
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
  for (const d of ["apps/docs/.next", "apps/site/.next", "apps/cli", "deploy/lighthouse/gateway"]) {
    mkdirSync(path.join(tree, d), { recursive: true });
  }
  expect(spawnSync("tar", ["-czf", path.join(src, "source.tar.gz"), "-C", tree, "."]).status).toBe(0);
  writeFileSync(path.join(src, "ton618-server"), r.server + "\n");
  const pid = path.join(h.dir, "pid");
  writeFileSync(pid, "100");
  const q = JSON.stringify;
  const stubs = `
ROOT=${q(h.root)}
STATE=${q(path.join(h.root, "state"))}
ETC=${q(path.join(h.root, "etc"))}
log() { :; }
sleep() { :; }
chown() { :; }
journalctl() { :; }
config_sum() { echo ${q(r.cfg ?? "cfg-1")}; }
systemctl() {
  case "$1 \${2:-}" in
  "is-active --quiet") [ ${q(r.active === false ? "no" : "yes")} = yes ] ;;
  "restart ton618-server") [ ${q(fail)} != restart ] && echo 200 > ${q(pid)} ;;
  *) : ;;
  esac
}
upgrade_gateway() { [ ${q(fail)} != gateway ]; }
/usr/local/sbin/magpie-supply() { :; }
verify_cloudflared_preview_ingress() { [ ${q(fail)} != ingress ]; }
bun() {
  case "$1 \${2:-}" in
  "install --frozen-lockfile") [ ${q(fail)} != bun-install ] ;;
  "run build:cli") mkdir -p apps/cli/dist; [ -z ${q(r.cli)} ] || echo ${q(r.cli)} > apps/cli/dist/cli.js ;;
  *) : ;;
  esac
}
/usr/local/bin/bun() { bun "$@"; }
main_pid() { cat ${q(pid)}; }
server_health() {
  [ ${q(fail)} != handoff ] || return 1
  echo 200 > ${q(pid)}
  printf '{"pid":"200","revision":"%s","drainingTurns":0,"activeTurns":0}' ${q(r.rev)}
}
# GNU mv -T is not on every test machine; the swap itself is what is tested.
mv() { if [ "$1" = -Tf ]; then rm -f "$3"; command mv -f "$2" "$3"; else command mv "$@"; fi; }
`;
  const lib = path.join(h.dir, "remote-lib.sh");
  writeFileSync(lib, REMOTE_FUNCTIONS + "\n" + stubs);
  return spawnSync("bash", ["-euo", "pipefail", "-c", `source ${q(lib)}; release ${q(src)} ${q(r.rev)}`], {
    encoding: "utf8",
    env: { ...process.env, PATH: process.env.PATH ?? "/usr/bin:/bin" },
  });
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
          expect(release(h, { ...B, fail }).status).not.toBe(0);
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
        expect(release(h, run as Run).status).not.toBe(0);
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

  // Review v2 L2: a failed first install leaves neither half behind.
  for (const fail of ["restart", "ingress"] as const) {
    test(`a failed first install (${fail}) leaves no server and no CLI`, () => {
      withHost({ server: false, bundle: "absent" }, (h) => {
        expect(release(h, { ...B, fail, active: false }).status).not.toBe(0);
        const s = inspect(h);
        expect([s.server, s.bundle]).toEqual(["absent", "absent"]);
      });
    }, T);
  }

  test("a build that produced no CLI bundle fails before anything is swapped", () => {
    withHost({ server: true, bundle: "link", cfg: "cfg-1" }, (h) => {
      expect(release(h, { ...B, cli: "" }).status).not.toBe(0);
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
      expect(release(h, { ...A, active: true, fail: "bun-install" }).status).not.toBe(0);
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
