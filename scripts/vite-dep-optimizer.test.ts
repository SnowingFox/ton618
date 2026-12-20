import { describe, expect, test } from "bun:test";
import { existsSync, mkdtempSync, readFileSync, rmSync } from "node:fs";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import path from "node:path";
import { pathToFileURL } from "node:url";

const REPO_ROOT = path.resolve(import.meta.dir, "..");
const WEB_ROOT = path.join(REPO_ROOT, "apps/web");
const DESKTOP_ROOT = path.join(REPO_ROOT, "apps/desktop");

const webRequire = createRequire(path.join(WEB_ROOT, "package.json"));
const desktopRequire = createRequire(path.join(DESKTOP_ROOT, "package.json"));
const viewsRequire = createRequire(path.join(REPO_ROOT, "packages/views/package.json"));

/** Returns true if a single esbuild target supports ES2022 top-level await. */
function isTopLevelAwaitTarget(target: string): boolean {
  const normalized = target.trim().toLowerCase();
  if (normalized === "esnext") return true;
  const esYear = /^es(\d{4})$/.exec(normalized);
  if (esYear) return Number(esYear[1]) >= 2022;
  const chrome = /^chrome(\d+)$/.exec(normalized);
  if (chrome) return Number(chrome[1]) >= 89;
  const edge = /^edge(\d+)$/.exec(normalized);
  if (edge) return Number(edge[1]) >= 89;
  const firefox = /^firefox(\d+)$/.exec(normalized);
  if (firefox) return Number(firefox[1]) >= 89;
  const safari = /^safari(\d+)$/.exec(normalized);
  if (safari) return Number(safari[1]) >= 15;
  return false;
}

function assertSupportsTopLevelAwait(target: string | string[] | false | undefined, label: string): string | string[] {
  expect(target, `${label} must be explicitly configured (Vite defaults to es2020)`).toBeTruthy();
  if (typeof target !== "string" && !Array.isArray(target)) {
    throw new Error(`${label} must be a string or string[], got ${String(target)}`);
  }
  const targets = Array.isArray(target) ? target : [target];
  expect(targets.length, `${label} must not be empty`).toBeGreaterThan(0);
  for (const t of targets) {
    expect(isTopLevelAwaitTarget(t), `${label} target "${t}" does not support top-level await`).toBe(true);
  }
  return target;
}

async function loadVite() {
  const vitePkgPath = webRequire.resolve("vite/package.json");
  const vitePkg = JSON.parse(readFileSync(vitePkgPath, "utf8")) as {
    exports?: { "."?: { import?: string } };
  };
  const esmRel = vitePkg.exports?.["."]?.import;
  const entry = esmRel ? path.resolve(path.dirname(vitePkgPath), esmRel) : webRequire.resolve("vite");
  return (await import(pathToFileURL(entry).href)) as typeof import("vite");
}

async function loadElectronVite() {
  const entry = desktopRequire.resolve("electron-vite");
  return (await import(pathToFileURL(entry).href)) as {
    resolveConfig: (
      inlineConfig: { configFile?: string },
      command: "serve" | "build",
      defaultMode?: string,
    ) => Promise<{
      config?: {
        renderer?: {
          root?: string;
          optimizeDeps?: { esbuildOptions?: { target?: string | string[] } };
          build?: { target?: string | string[] | false };
        };
      };
    }>;
  };
}

function loadViteEsbuild() {
  const vitePkg = webRequire.resolve("vite/package.json");
  const viteRequire = createRequire(vitePkg);
  return viteRequire("esbuild") as {
    build: (opts: Record<string, unknown>) => Promise<{
      errors: unknown[];
      outputFiles?: Array<{ text: string }>;
    }>;
  };
}

describe("Vite dev dependency optimization for @novnc/novnc (TON-237)", () => {
  test("apps/web/vite.config.ts sets optimizeDeps.esbuildOptions.target and build.target to a top-level-await-capable target", async () => {
    const { resolveConfig } = await loadVite();
    const resolved = await resolveConfig(
      {
        root: WEB_ROOT,
        configFile: path.join(WEB_ROOT, "vite.config.ts"),
        logLevel: "silent",
      },
      "serve",
      "development",
    );

    assertSupportsTopLevelAwait(
      resolved.optimizeDeps.esbuildOptions?.target,
      "apps/web optimizeDeps.esbuildOptions.target",
    );
    assertSupportsTopLevelAwait(resolved.build.target, "apps/web build.target");
  });

  test("apps/desktop/electron.vite.config.ts sets renderer optimizeDeps.esbuildOptions.target and build.target to a top-level-await-capable target", async () => {
    const { resolveConfig } = await loadElectronVite();
    const prevProfile = process.env.DESKTOP_PROFILE;
    process.env.DESKTOP_PROFILE = path.join(DESKTOP_ROOT, "profiles/public.json");
    try {
      const resolved = await resolveConfig(
        { configFile: path.join(DESKTOP_ROOT, "electron.vite.config.ts") },
        "serve",
        "development",
      );
      const renderer = resolved.config?.renderer;
      expect(renderer).toBeDefined();
      assertSupportsTopLevelAwait(
        renderer?.optimizeDeps?.esbuildOptions?.target,
        "apps/desktop renderer.optimizeDeps.esbuildOptions.target",
      );
      assertSupportsTopLevelAwait(renderer?.build?.target, "apps/desktop renderer.build.target");
    } finally {
      if (prevProfile === undefined) delete process.env.DESKTOP_PROFILE;
      else process.env.DESKTOP_PROFILE = prevProfile;
    }
  });

  test("esbuild bundles @novnc/novnc cleanly with the configured web and desktop targets", async () => {
    const { resolveConfig } = await loadVite();
    const { resolveConfig: resolveElectronConfig } = await loadElectronVite();
    const esbuild = loadViteEsbuild();
    const novncEntry = viewsRequire.resolve("@novnc/novnc");

    const webConfig = await resolveConfig(
      {
        root: WEB_ROOT,
        configFile: path.join(WEB_ROOT, "vite.config.ts"),
        logLevel: "silent",
      },
      "serve",
      "development",
    );
    const webTarget = assertSupportsTopLevelAwait(
      webConfig.optimizeDeps.esbuildOptions?.target,
      "apps/web optimizeDeps.esbuildOptions.target",
    );

    const prevProfile = process.env.DESKTOP_PROFILE;
    process.env.DESKTOP_PROFILE = path.join(DESKTOP_ROOT, "profiles/public.json");
    let desktopTarget: string | string[];
    try {
      const desktopConfig = await resolveElectronConfig(
        { configFile: path.join(DESKTOP_ROOT, "electron.vite.config.ts") },
        "serve",
        "development",
      );
      desktopTarget = assertSupportsTopLevelAwait(
        desktopConfig.config?.renderer?.optimizeDeps?.esbuildOptions?.target,
        "apps/desktop renderer.optimizeDeps.esbuildOptions.target",
      );
    } finally {
      if (prevProfile === undefined) delete process.env.DESKTOP_PROFILE;
      else process.env.DESKTOP_PROFILE = prevProfile;
    }

    for (const target of [webTarget, desktopTarget]) {
      const result = await esbuild.build({
        entryPoints: [novncEntry],
        bundle: true,
        format: "esm",
        platform: "browser",
        target,
        write: false,
        logLevel: "silent",
      });
      expect(result.errors).toEqual([]);
      const bundle = result.outputFiles?.[0]?.text ?? "";
      expect(bundle.length).toBeGreaterThan(10_000);
      expect(bundle).toContain("RFB");
    }
  });

  test("Vite optimizeDeps pre-bundles @novnc/novnc cleanly with apps/web/vite.config.ts", async () => {
    const { resolveConfig, optimizeDeps } = await loadVite();
    const cacheDir = mkdtempSync(path.join(tmpdir(), "ton237-vite-opt-"));
    try {
      const resolved = await resolveConfig(
        {
          root: WEB_ROOT,
          configFile: path.join(WEB_ROOT, "vite.config.ts"),
          cacheDir,
          logLevel: "silent",
          optimizeDeps: {
            entries: [],
            noDiscovery: true,
            include: ["@ton618/views > @novnc/novnc"],
          },
        },
        "serve",
        "development",
      );

      const metadata = await optimizeDeps(resolved, true);
      const novncDep = metadata.optimized["@ton618/views > @novnc/novnc"] ?? metadata.optimized["@novnc/novnc"];
      expect(novncDep).toBeDefined();
      expect(existsSync(novncDep.file)).toBe(true);
      const output = readFileSync(novncDep.file, "utf8");
      expect(output).toContain("RFB");
    } finally {
      rmSync(cacheDir, { recursive: true, force: true });
    }
  });
});
