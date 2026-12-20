import { describe, expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import path from "node:path";

const REPO_ROOT = path.resolve(import.meta.dir, "..");
const readRepo = (rel: string): string => readFileSync(path.join(REPO_ROOT, rel), "utf8");

describe("Sandbox Preview production & dev ingress routing (TON-253 H-1)", () => {
  test("Lighthouse cloudflared ingress template routes /sandbox-preview to ton618-server before Next.js fallback", () => {
    const yml = readRepo("deploy/lighthouse/cloudflared-ingress.example.yml");
    const serverRuleIdx = yml.search(/path:\s*\^\/\(api\|ws\|gateway\|sandbox-preview\)\(\/\|\$\)/);
    const serverSvcIdx = yml.indexOf("service: http://127.0.0.1:8000");
    const siteFallbackIdx = yml.indexOf("service: http://127.0.0.1:3000");
    expect(serverRuleIdx).toBeGreaterThan(-1);
    expect(serverSvcIdx).toBeGreaterThan(serverRuleIdx);
    expect(siteFallbackIdx).toBeGreaterThan(serverSvcIdx);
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
