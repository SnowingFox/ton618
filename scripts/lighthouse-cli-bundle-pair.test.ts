import { describe, expect, test } from "bun:test";
import { spawnSync } from "node:child_process";
import { existsSync, lstatSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";

// TON-347 review M1: a Lighthouse release swaps ton618-server and the `ton` CLI bundle it syncs
// into cloud sandboxes as one pair. When a release fails after the swap (ingress check, a
// handoff that never takes over), both go back together, including a bundle that was absent
// before, so a later restart never runs binary A with CLI B.

const REPO_ROOT = path.resolve(import.meta.dir, "..");
const REMOTE = readFileSync(path.join(REPO_ROOT, "deploy/lighthouse/remote.sh"), "utf8");
const REMOTE_FUNCTIONS = REMOTE.slice(0, REMOTE.lastIndexOf('\ncase "${1:-}" in'));
const REV = "bbbbbbbbbbbb";

type Scenario = {
  priorBundle: "link" | "absent";
  failAt: "none" | "ingress" | "handoff";
};

function runRelease(s: Scenario) {
  const dir = mkdtempSync(path.join(tmpdir(), "ton-release-pair-"));
  const root = path.join(dir, "root");
  const src = path.join(dir, "upload");
  const relA = path.join(root, "releases", "aaaaaaaaaaaa");
  const bundleA = path.join(relA, "apps", "cli", "dist", "cli.js");
  mkdirSync(path.dirname(bundleA), { recursive: true });
  writeFileSync(bundleA, "cli A\n");
  mkdirSync(path.join(root, "bin"), { recursive: true });
  writeFileSync(path.join(root, "bin", "ton618-server"), "server A\n");
  mkdirSync(path.join(root, "share", "ton618"), { recursive: true });
  if (s.priorBundle === "link") symlinkSync(bundleA, path.join(root, "share", "ton618", "cli.js"));

  // The upload: the source tree and the new server binary.
  const tree = path.join(dir, "tree");
  for (const d of ["apps/docs", "apps/site/.next", "apps/docs/.next", "apps/cli", "deploy/lighthouse/gateway"]) {
    mkdirSync(path.join(tree, d), { recursive: true });
  }
  mkdirSync(src, { recursive: true });
  expect(spawnSync("tar", ["-czf", path.join(src, "source.tar.gz"), "-C", tree, "."]).status).toBe(0);
  writeFileSync(path.join(src, "ton618-server"), "server B\n");

  const state = path.join(dir, "pid");
  writeFileSync(state, "100");
  // Host stand-ins: systemd, bun, the gateway and the health endpoint. The real release() runs.
  const overrides = `
ROOT=${JSON.stringify(root)}
log() { :; }
sleep() { :; }
chown() { :; }
journalctl() { :; }
systemctl() { :; }
config_sum() { echo same; }
state_get() { echo same; }
upgrade_gateway() { :; }
/usr/local/sbin/magpie-supply() { :; }
verify_cloudflared_preview_ingress() { [ ${JSON.stringify(s.failAt)} != ingress ]; }
bun() { if [ "$1 $2" = "run build:cli" ]; then mkdir -p apps/cli/dist && echo "cli B" > apps/cli/dist/cli.js; fi; }
/usr/local/bin/bun() { bun "$@"; }
# The reload: the new process takes over (pid 200 serving $REV) unless the handoff fails.
main_pid() { cat ${JSON.stringify(state)}; }
server_health() {
  if [ ${JSON.stringify(s.failAt)} = handoff ]; then return 1; fi
  echo 200 > ${JSON.stringify(state)}
  printf '{"pid":"200","revision":"%s","drainingTurns":0}' "$2_rev"
}
upgrade_server_rev=""
# GNU mv -T is not on every test machine; the swap itself is what is tested.
mv() { if [ "$1" = -Tf ]; then rm -f "$3"; command mv -f "$2" "$3"; else command mv "$@"; fi; }
`;
  const lib = path.join(dir, "remote-lib.sh");
  writeFileSync(lib, REMOTE_FUNCTIONS + "\n" + overrides.replace('"$2_rev"', JSON.stringify(REV)) + "\n");
  const res = spawnSync("bash", ["-euo", "pipefail", "-c", `source "${lib}"; release "${src}" "${REV}"`], {
    encoding: "utf8",
    env: { ...process.env, PATH: process.env.PATH ?? "/usr/bin:/bin" },
  });

  const link = path.join(root, "share", "ton618", "cli.js");
  const bundle = existsSync(link) ? readFileSync(link, "utf8").trim() : "absent";
  const isLink = existsSync(link) && lstatSync(link).isSymbolicLink();
  const target = isLink ? realpathSync(link) : "";
  const server = readFileSync(path.join(root, "bin", "ton618-server"), "utf8").trim();
  rmSync(dir, { recursive: true, force: true });
  return { status: res.status, stderr: res.stderr, server, bundle, isLink, target, root };
}

describe("Lighthouse release swaps the server and its ton CLI as one pair (TON-347)", () => {
  test("a successful release serves binary B with B's own bundle, linked from its release dir", () => {
    const r = runRelease({ priorBundle: "link", failAt: "none" });
    expect(r.status, r.stderr).toBe(0);
    expect(r.server).toBe("server B");
    expect(r.bundle).toBe("cli B");
    expect(r.isLink).toBe(true);
    expect(r.target).toContain(path.join("releases", REV, "apps", "cli", "dist", "cli.js"));
  });

  test("a failed handoff puts binary A and CLI A back together", () => {
    const r = runRelease({ priorBundle: "link", failAt: "handoff" });
    expect(r.status).not.toBe(0);
    expect(r.server).toBe("server A");
    expect(r.bundle).toBe("cli A");
  });

  test("a failure before the handoff (ingress check) also restores the pair", () => {
    const r = runRelease({ priorBundle: "link", failAt: "ingress" });
    expect(r.status).not.toBe(0);
    expect(r.server).toBe("server A");
    expect(r.bundle).toBe("cli A");
  });

  test("a bundle that was absent before is absent again after a failed release", () => {
    const r = runRelease({ priorBundle: "absent", failAt: "handoff" });
    expect(r.status).not.toBe(0);
    expect(r.server).toBe("server A");
    expect(r.bundle).toBe("absent");
  });

  test("the release never writes the bundle in place: share/ton618/cli.js is only ever a link", () => {
    expect(REMOTE).not.toMatch(/install -m 0644 "\$dir\/apps\/cli\/dist\/cli\.js" "\$ROOT\/share\/ton618\/cli\.js/);
  });
});
