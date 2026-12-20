import { describe, expect, test } from "bun:test";
import { spawnSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";

const REPO_ROOT = path.resolve(import.meta.dir, "..");
const readRepo = (rel: string): string => readFileSync(path.join(REPO_ROOT, rel), "utf8");

function extractVerifyIngressFn(): string {
  const remote = readRepo("deploy/lighthouse/remote.sh");
  const start = remote.indexOf("verify_cloudflared_preview_ingress()");
  const end = remote.indexOf("\n# setup_supply:", start);
  expect(start).toBeGreaterThan(-1);
  expect(end).toBeGreaterThan(start);
  return remote.slice(start, end);
}

function runVerifyIngress(yamlContent: string | null): { status: number | null; stderr: string } {
  const dir = mkdtempSync(path.join(tmpdir(), "ton-ingress-test-"));
  try {
    const cfgPath = path.join(dir, "config.yml");
    if (yamlContent !== null) {
      writeFileSync(cfgPath, yamlContent);
    }
    const fnSrc = extractVerifyIngressFn();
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

  test("remote.sh calls verify_cloudflared_preview_ingress BEFORE SSH early-return and BEFORE reload", () => {
    const remote = readRepo("deploy/lighthouse/remote.sh");
    const verifyInSetup = remote.indexOf("verify_cloudflared_preview_ingress /etc/cloudflared/config.yml || return 1");
    const sshWarn = remote.indexOf("WARNING: public :22 stays open");
    expect(verifyInSetup).toBeGreaterThan(-1);
    expect(sshWarn).toBeGreaterThan(verifyInSetup);

    const verifyInRelease = remote.indexOf("verify_cloudflared_preview_ingress /etc/cloudflared/config.yml || exit 1");
    const upgradeServer = remote.indexOf('upgrade_server "$rev" || exit 1');
    expect(verifyInRelease).toBeGreaterThan(-1);
    expect(upgradeServer).toBeGreaterThan(verifyInRelease);
  });

  test("verify_cloudflared_preview_ingress fails closed when config file is missing", () => {
    const res = runVerifyIngress(null);
    expect(res.status).not.toBe(0);
    expect(res.stderr).toContain("missing or unreadable");
  });

  test("verify_cloudflared_preview_ingress rejects wrong hostname, partial path, misordered, and wrong service", () => {
    // Wrong hostname (other.example) + ton618.ai-skills.sh catch-all -> MUST fail
    const wrongHost = runVerifyIngress(`
ingress:
  - hostname: other.example
    path: ^/sandbox-preview(/|$)
    service: http://127.0.0.1:8000
  - hostname: ton618.ai-skills.sh
    service: http://127.0.0.1:3000
  - service: http_status:404
`);
    expect(wrongHost.status).not.toBe(0);

    // Partial path matching only deploy-health-probe -> MUST fail
    const partialPath = runVerifyIngress(`
ingress:
  - hostname: ton618.ai-skills.sh
    path: ^/(api|sandbox-preview/deploy-health-probe)(/|$)
    service: http://127.0.0.1:8000
  - hostname: ton618.ai-skills.sh
    service: http://127.0.0.1:3000
  - service: http_status:404
`);
    expect(partialPath.status).not.toBe(0);

    // Preview rule placed AFTER ton618.ai-skills.sh catch-all -> MUST fail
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

    // Wrong target service (http://127.0.0.1:3000) -> MUST fail
    const wrongService = runVerifyIngress(`
ingress:
  - hostname: ton618.ai-skills.sh
    path: ^/sandbox-preview(/|$)
    service: http://127.0.0.1:3000
  - service: http_status:404
`);
    expect(wrongService.status).not.toBe(0);

    // Sample/probe-specific regex targeting specific IDs -> MUST fail (exact complete-prefix allowlist)
    const sampleRegex = runVerifyIngress(`
ingress:
  - hostname: ton618.ai-skills.sh
    path: ^/sandbox-preview/(deploy-health-probe|RandomPreviewId0123456789abcdef)(/|$)
    service: http://127.0.0.1:8000
  - hostname: ton618.ai-skills.sh
    service: http://127.0.0.1:3000
  - service: http_status:404
`);
    expect(sampleRegex.status).not.toBe(0);

    // Nested shadowing rule BEFORE valid /sandbox-preview rule -> MUST fail closed
    const nestedShadow = runVerifyIngress(`
ingress:
  - hostname: ton618.ai-skills.sh
    path: ^/sandbox-preview/[A-Za-z0-9]+/assets/(.*)$
    service: http://127.0.0.1:3000
  - hostname: ton618.ai-skills.sh
    path: ^/sandbox-preview(/|$)
    service: http://127.0.0.1:8000
  - hostname: ton618.ai-skills.sh
    service: http://127.0.0.1:3000
  - service: http_status:404
`);
    expect(nestedShadow.status).not.toBe(0);

    // Wildcard hostname catch-all (`*.ai-skills.sh`) BEFORE valid preview rule -> MUST fail closed
    const wildcardCatchAll = runVerifyIngress(`
ingress:
  - hostname: "*.ai-skills.sh"
    service: http://127.0.0.1:3000
  - hostname: ton618.ai-skills.sh
    path: ^/sandbox-preview(/|$)
    service: http://127.0.0.1:8000
  - service: http_status:404
`);
    expect(wildcardCatchAll.status).not.toBe(0);

    // Wildcard hostname + nested preview path (`*.ai-skills.sh`) BEFORE valid preview rule -> MUST fail closed
    const wildcardNested = runVerifyIngress(`
ingress:
  - hostname: "*.ai-skills.sh"
    path: ^/sandbox-preview/.+/assets/
    service: http://127.0.0.1:3000
  - hostname: ton618.ai-skills.sh
    path: ^/sandbox-preview(/|$)
    service: http://127.0.0.1:8000
  - hostname: ton618.ai-skills.sh
    service: http://127.0.0.1:3000
  - service: http_status:404
`);
    expect(wildcardNested.status).not.toBe(0);

    // Catch-all path `.*` pointing at 8000 -> MUST fail (must be an allowlisted complete-prefix rule)
    const catchAllPath = runVerifyIngress(`
ingress:
  - hostname: ton618.ai-skills.sh
    path: .*
    service: http://127.0.0.1:8000
  - service: http_status:404
`);
    expect(catchAllPath.status).not.toBe(0);
  });

  test("verify_cloudflared_preview_ingress accepts valid standalone and combined rules before catch-all", () => {
    const standalone = runVerifyIngress(`
ingress:
  - hostname: ton618.ai-skills.sh
    path: ^/sandbox-preview(/|$)
    service: http://127.0.0.1:8000
  - hostname: ton618.ai-skills.sh
    path: ^/(api|ws|gateway)(/|$)
    service: http://127.0.0.1:8000
  - hostname: ton618.ai-skills.sh
    service: http://127.0.0.1:3000
  - service: http_status:404
`);
    expect(standalone.status).toBe(0);

    const combined = runVerifyIngress(`
ingress:
  - hostname: ton618.ai-skills.sh
    path: ^/(api|ws|gateway|sandbox-preview)(/|$)
    service: http://127.0.0.1:8000/
  - hostname: ton618.ai-skills.sh
    service: http://127.0.0.1:3000
  - service: http_status:404
`);
    expect(combined.status).toBe(0);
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
