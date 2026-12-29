import { execFileSync } from "node:child_process";
import { existsSync, readFileSync } from "node:fs";
import path from "node:path";

// Which run a test file belongs to (TON-527). The groups are read from the files themselves, so a new test is in one of
// them at once; test-groups.test.mjs fails for a file that no run takes.

export const ROOT = path.resolve(import.meta.dir, "..");

/** Folders that .github/workflows/web-unit-tests.yml hands to `bun test`. */
export const WEB_UNIT_FOLDERS = ["packages/ui", "packages/core", "packages/views", "apps/cli"];

/** The groups of .github/workflows/script-tests.yml. */
export const CI_GROUPS = ["scripts", "desktop", "site", "worker"];

const WORKER = "deploy/cloudflare/machines-worker";
const OWN_WORKFLOW = ["scripts/check-file-size.test.mjs", "scripts/check-ui-primitives.test.mjs"]; // the two ratchets
const NEEDS_SITE_BUILD = ["scripts/site-downloads.test.mjs", "scripts/site-pages.test.mjs"];
const USES_A_BROWSER = /^(?:import\b|\}).* from ["'](?:playwright|\.\/[\w-]+-browser\.mjs)["']/m; // an import, not a text that names one

/** The group of a test file, or null when nothing runs it. */
export function groupOf(file, text) {
  if (WEB_UNIT_FOLDERS.some((folder) => file.startsWith(`${folder}/`))) return "web-unit-tests";
  if (OWN_WORKFLOW.includes(file)) return "ratchets";
  if (file.startsWith("apps/desktop/")) return "desktop";
  if (file.startsWith(`${WORKER}/`)) return "worker";
  if (!file.startsWith("scripts/")) return null;
  if (NEEDS_SITE_BUILD.includes(file)) return "site";
  return USES_A_BROWSER.test(text) ? "browser" : "scripts";
}

/** Every JavaScript and TypeScript test file of the repository with its group. */
export function testFiles() {
  const tracked = execFileSync("git", ["ls-files", "--cached", "--others", "--exclude-standard"], { cwd: ROOT, encoding: "utf8", maxBuffer: 64 << 20 });
  return tracked
    .split("\n")
    .filter((file) => /\.(test|spec)\.[cm]?[jt]sx?$/.test(file) && existsSync(path.join(ROOT, file)))
    .map((file) => ({ file, group: groupOf(file, readFileSync(path.join(ROOT, file), "utf8")) }));
}

/** What a group needs and doesn't have here: its tests would be skipped, which must not look like a pass. */
export async function missingFor(group) {
  if (group === "site" && !existsSync(path.join(ROOT, "apps/site/.next/BUILD_ID"))) return "a build of the site: cd apps/site && bun run build";
  if (group === "browser") {
    const { chromium } = await import("playwright");
    if (!existsSync(chromium.executablePath())) return "Chromium: bunx playwright install chromium";
  }
  if (group === "worker" && !existsSync(path.join(ROOT, WORKER, "node_modules/vitest"))) return `its packages: cd ${WORKER} && npm ci`;
  return null;
}

/** How many tests passed and were skipped, read from what `bun test` or vitest printed at its end. */
export function countTests(output) {
  const text = output.replace(/\x1b\[[0-9;]*m/g, "");
  const last = (pattern) => Number([...text.matchAll(pattern)].at(-1)?.[1] ?? 0);
  return { passed: last(/^ *(\d+) pass$/gm) || last(/^ *Tests .*?(\d+) passed/gm), skipped: last(/^ *(\d+) skip$/gm) || last(/^ *Tests .*?(\d+) skipped/gm) };
}

/** The command that runs these files of a group, and the folder it runs in. */
export function commandFor(group, files) {
  if (group === "worker") return { cwd: path.join(ROOT, WORKER), command: ["npx", "--no-install", "vitest", "run", ...files.map((file) => path.relative(WORKER, file))] };
  return { cwd: ROOT, command: [process.execPath, "test", "--timeout", "60000", ...files.map((file) => `./${file}`)] };
}
