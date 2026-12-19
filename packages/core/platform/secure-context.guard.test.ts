import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { dirname, join, relative, resolve } from "node:path";
import { describe, it } from "node:test";
import { fileURLToPath } from "node:url";

/**
 * Guard for TON-175: secure-context-only APIs are undefined on plain HTTP origins (a phone on the
 * LAN, a self-host without TLS), so a bare call crashes the view or a Copy button silently fails.
 * - `crypto.randomUUID`: use `newId()` from `@galaxia/core`.
 * - `navigator.clipboard`: use `copyText()` from `@galaxia/ui` (falls back to execCommand).
 * This scans every client source tree and fails on any direct use outside the two helpers.
 */
const REPO = resolve(dirname(fileURLToPath(import.meta.url)), "../../..");
const ROOTS = ["packages", "apps/web/src", "apps/desktop/src/renderer", "apps/site"];
const RULES = [
  { name: "randomUUID", pattern: /\brandomUUID\b/, allowed: new Set(["packages/core/platform/new-id.ts"]) },
  { name: "navigator.clipboard", pattern: /\bnavigator\.clipboard\b/, allowed: new Set(["packages/ui/lib/clipboard.ts"]) },
];
const SKIP_DIRS = new Set(["node_modules", "dist", "out", "build", ".next", ".turbo", "coverage"]);

function* sourceFiles(dir: string): Generator<string> {
  let entries;
  try {
    entries = readdirSync(dir, { withFileTypes: true });
  } catch {
    return;
  }
  for (const entry of entries) {
    if (entry.isDirectory()) {
      if (!SKIP_DIRS.has(entry.name) && !entry.name.startsWith(".")) yield* sourceFiles(join(dir, entry.name));
    } else if (/\.(ts|tsx|js|jsx|mjs)$/.test(entry.name) && !/\.test\.(ts|tsx)$/.test(entry.name)) {
      yield join(dir, entry.name);
    }
  }
}

function offendersFor(rule: (typeof RULES)[number]): { scanned: number; offenders: string[] } {
  const offenders: string[] = [];
  let scanned = 0;
  for (const root of ROOTS) {
    for (const file of sourceFiles(join(REPO, root))) {
      const rel = relative(REPO, file);
      if (rule.allowed.has(rel)) continue;
      scanned += 1;
      readFileSync(file, "utf8")
        .split("\n")
        .forEach((line, i) => {
          if (rule.pattern.test(line)) offenders.push(`${rel}:${i + 1}: ${line.trim()}`);
        });
    }
  }
  return { scanned, offenders };
}

describe("secure-context guard", () => {
  it("client code never calls crypto.randomUUID directly (use newId from @galaxia/core)", () => {
    const { scanned, offenders } = offendersFor(RULES[0]!);
    assert.ok(scanned > 100, `scanned only ${scanned} files`);
    assert.deepEqual(offenders, []);
  });

  it("client code never uses navigator.clipboard directly (use copyText from @galaxia/ui)", () => {
    const { scanned, offenders } = offendersFor(RULES[1]!);
    assert.ok(scanned > 100, `scanned only ${scanned} files`);
    assert.deepEqual(offenders, []);
  });
});
