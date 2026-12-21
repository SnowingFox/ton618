import { describe, expect, test } from "bun:test";
import { spawnSync } from "node:child_process";
import { chmodSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";

// TON-347 review L1: the sandbox template smoke must fail when the baked `ton` fallback is
// missing or broken. Its old check piped `ton --version | head -1`, which exits 0 with
// "command not found". TON_CHECK is the shell check the smoke runs as the sandbox user.

const SMOKE = readFileSync(path.resolve(import.meta.dir, "../sandbox/templates/ubuntu-24-04/template_smoke.py"), "utf8");

function tonCheck(): string {
  const m = SMOKE.match(/^TON_CHECK = r"""\n([\s\S]*?)\n"""$/m);
  if (!m?.[1]) throw new Error("template_smoke.py has no TON_CHECK block");
  return m[1];
}

function runCheck(tonScript: string | null) {
  const dir = mkdtempSync(path.join(tmpdir(), "ton-smoke-check-"));
  try {
    if (tonScript !== null) {
      writeFileSync(path.join(dir, "ton"), tonScript);
      chmodSync(path.join(dir, "ton"), 0o755);
    }
    const res = spawnSync("/bin/sh", ["-c", tonCheck()], { encoding: "utf8", env: { PATH: `${dir}:/usr/bin:/bin` } });
    return { status: res.status, stdout: res.stdout.trim(), stderr: res.stderr.trim() };
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

describe("template smoke: ton fallback check (TON-347)", () => {
  test("fails when ton is not on PATH", () => {
    const r = runCheck(null);
    expect(r.status).not.toBe(0);
    expect(r.stderr).toContain("ton");
  });

  test("fails when ton --version exits non-zero", () => {
    expect(runCheck("#!/bin/sh\necho broken >&2\nexit 3\n").status).not.toBe(0);
  });

  test("fails when ton prints no version", () => {
    expect(runCheck("#!/bin/sh\necho 'node: bad option'\n").status).not.toBe(0);
  });

  test("passes and prints the version for a working ton (stderr noise ignored)", () => {
    const r = runCheck("#!/bin/sh\necho 'ExperimentalWarning: localStorage' >&2\necho 'ton v0.2.1'\n");
    expect(r.status).toBe(0);
    expect(r.stdout).toBe("ton v0.2.1");
  });

  test("the smoke runs TON_CHECK unless EXPECT_TON=0, without swallowing its exit status", () => {
    expect(SMOKE).toMatch(/EXPECT_TON = os\.environ\.get\("EXPECT_TON", "1"\) != "0"/);
    expect(SMOKE).toMatch(/sbx\.commands\.run\(TON_CHECK, timeout=\d+\)/);
    expect(SMOKE).not.toMatch(/"ton:ton --version \| head -1"/);
  });
});
