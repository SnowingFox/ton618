import { describe, expect, test } from "bun:test";
import { spawnSync } from "node:child_process";
import { readFileSync } from "node:fs";
import path from "node:path";
import { CI_GROUPS, ROOT, WEB_UNIT_FOLDERS, countTests, groupOf, testFiles } from "./test-groups.mjs";

const files = testFiles(); // read once: it opens every test file
const workflow = (name) => readFileSync(path.join(ROOT, ".github/workflows", name), "utf8");

// TON-527: 69 test files ran nowhere, among them the guards of the deploy script, which had been red for days.
describe("every test file has a run", () => {
  test("no test file is left out", () => {
    expect(files.length).toBeGreaterThan(400);
    expect(files.filter((t) => t.group === null).map((t) => t.file)).toEqual([]);
  });

  test("CI runs the groups that need no browser", () => {
    const parts = /group: \[(.*)\]/.exec(workflow("script-tests.yml"))[1].split(",").map((part) => part.trim());
    expect(parts.sort()).toEqual([...CI_GROUPS].sort());
    const groups = new Set(files.map((t) => t.group));
    expect([...groups].sort()).toEqual([...CI_GROUPS, "browser", "ratchets", "web-unit-tests"].sort());
    for (const folder of WEB_UNIT_FOLDERS) expect(workflow("web-unit-tests.yml")).toMatch(new RegExp(`bun test .*${folder}(\\s|$)`, "m"));
    expect(workflow("file-size-ratchet.yml")).toContain("bun test scripts/check-file-size.test.mjs");
    expect(workflow("ui-primitives-ratchet.yml")).toContain("bun test scripts/check-ui-primitives.test.mjs");
  });

  test("a test is sorted by what it uses", () => {
    expect(groupOf("scripts/new.test.ts", 'import { test } from "bun:test";')).toBe("scripts");
    expect(groupOf("scripts/new.test.mjs", 'import { chromium } from "playwright";')).toBe("browser");
    expect(groupOf("scripts/new.test.mjs", 'import { hasChromium } from "./chat-motion-browser.mjs";')).toBe("browser");
    expect(groupOf("scripts/new.test.mjs", 'import {\n  chromium,\n} from "playwright";')).toBe("browser");
    expect(groupOf("scripts/new.test.mjs", `const sample = 'import { chromium } from "playwright";';`)).toBe("scripts");
    expect(groupOf("server/web/new.test.ts", "")).toBeNull();
  });

  test("this test itself runs in CI", () => {
    expect(files.find((t) => t.file === "scripts/test-groups.test.mjs")?.group).toBe("scripts");
  });

  test("the tests of a file are counted", () => {
    expect(countTests("bun test v1.4.2\n\n 30 pass\n 12 skip\n 0 fail\nRan 42 tests")).toEqual({ passed: 30, skipped: 12 });
    expect(countTests("\x1b[2m Test Files \x1b[22m 1 passed (1)\n\x1b[2m      Tests \x1b[22m \x1b[32m21 passed\x1b[39m (21)\n")).toEqual({ passed: 21, skipped: 0 });
    expect(countTests(" 0 pass\n 5 skip\n 0 fail\n").passed).toBe(0);
  });

  test("a group without files is an error, not a pass", () => {
    const run = spawnSync(process.execPath, [path.join(ROOT, "scripts/run-test-group.mjs"), "scripts", "no-such-file"], { encoding: "utf8" });
    expect(run.status).toBe(2);
    expect(run.stderr).toContain("no test file matches");
  }, 30_000);
});
