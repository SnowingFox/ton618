import { describe, expect, test } from "bun:test";
import { spawnSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";

const REPO_ROOT = path.resolve(import.meta.dir, "..");
const readRepo = (rel: string): string => readFileSync(path.join(REPO_ROOT, rel), "utf8");

function runVerifyIngress(yamlContent: string): { status: number | null; stderr: string } {
  const dir = mkdtempSync(path.join(tmpdir(), "ton-ingress-test-"));
  try {
    const cfgPath = path.join(dir, "config.yml");
    writeFileSync(cfgPath, yamlContent);
    const remote = readRepo("deploy/lighthouse/remote.sh");
    const start = remote.indexOf("verify_cloudflared_preview_ingress()");
    const end = remote.indexOf("\n# setup_supply:", start);
    expect(start).toBeGreaterThan(-1);
    expect(end).toBeGreaterThan(start);
    const fnSrc = remote.slice(start, end);
    const script = `set -euo pipefail\n${fnSrc}\nverify_cloudflared_preview_ingress "${cfgPath}"\n`;
    const res = spawnSync("bash", ["-c", script], { encoding: "utf8" });
    return { status: res.status, stderr: res.stderr };
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

describe("Sandbox Preview production & dev ingress routing (TON-253 H-1)", () => {
  test("Lighthouse cloudflared ingress template passes remote.sh fail-closed guard", () => {
    const yml = readRepo("deploy/lighthouse/cloudflared-ingress.example.yml");
    const ok = runVerifyIngress(yml);
    expect(ok.status).toBe(0);
  });

  test("remote.sh verify_cloudflared_preview_ingress fails closed on missing, misordered, or wrong-target rules", () => {
    const missing = runVerifyIngress(`
ingress:
  - hostname: ton618.ai-skills.sh
    path: ^/(api|ws|gateway)(/|$)
    service: http://127.0.0.1:8000
  - hostname: ton618.ai-skills.sh
    service: http://127.0.0.1:3000
  - service: http_status:404
`);
    expect(missing.status).not.toBe(0);
    expect(missing.stderr).toContain("missing a ^/sandbox-preview");

    const misordered = runVerifyIngress(`
ingress:
  - hostname: ton618.ai-skills.sh
    service: http://127.0.0.1:3000
  - hostname: ton618.ai-skills.sh
    path: ^/sandbox-preview(/|$)
    service: http://127.0.0.1:8000
  - service: http_status:404
`);
    expect(misordered.status).not.toBe(0);
    expect(misordered.stderr).toContain("AFTER the Next.js site fallback");

    const wrongService = runVerifyIngress(`
ingress:
  - hostname: ton618.ai-skills.sh
    path: ^/sandbox-preview(/|$)
    service: http://127.0.0.1:3000
  - service: http_status:404
`);
    expect(wrongService.status).not.toBe(0);
  });

  test("deploy.sh enforces post-deploy public /sandbox-preview 404 + sandbox CSP + no-store probe", () => {
    const deploy = readRepo("deploy/lighthouse/deploy.sh");
    expect(deploy).toContain("/sandbox-preview/deploy-health-probe");
    expect(deploy).toContain('PROBE_STATUS" != "404"');
    expect(deploy).toContain("sandbox");
    expect(deploy).toContain("allow-same-origin");
    expect(deploy).toContain("no-store");
  });

  test("ROUTING.md and deploy/lighthouse/README.md document /sandbox-preview server ingress", () => {
    const routing = readRepo("apps/site/ROUTING.md");
    expect(routing).toContain("/sandbox-preview");
    expect(routing).toContain("api|ws|gateway|sandbox-preview");

    const readme = readRepo("deploy/lighthouse/README.md");
    expect(readme).toContain("sandbox-preview");
    expect(readme).toContain("127.0.0.1:8000");
  });

  test("apps/site/next.config.ts rewrites /sandbox-preview and never overwrites its security headers", () => {
    const cfg = readRepo("apps/site/next.config.ts");
    expect(cfg).toContain('"/sandbox-preview"');
    expect(cfg).toContain("sandbox-preview/");
    expect(cfg).toContain("(?!sandbox-preview(?:/|$))");
  });

  test("apps/web/vite.config.ts proxies /sandbox-preview with ws:true and without local secret injection", () => {
    const vite = readRepo("apps/web/vite.config.ts");
    const idx = vite.indexOf('"/sandbox-preview"');
    expect(idx).toBeGreaterThan(-1);
    const block = vite.slice(idx, idx + 220);
    expect(block).toContain("ws: true");
    expect(block).not.toContain("withLocalSecret");
  });
});
