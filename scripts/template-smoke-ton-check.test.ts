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

// Review v2 L3: the image build's own check of the baked `ton` (sandbox/templates/ubuntu-24-04/
// ton-cli/verify.sh, run by the Dockerfile) must fail on a non-zero exit even when the CLI printed
// a valid version first, and record the version it checked.
describe("template image build: ton fallback verify (TON-347)", () => {
  const VERIFY = path.resolve(import.meta.dir, "../sandbox/templates/ubuntu-24-04/ton-cli/verify.sh");
  function runVerify(tonScript: string) {
    const dir = mkdtempSync(path.join(tmpdir(), "ton-verify-"));
    try {
      writeFileSync(path.join(dir, "ton"), tonScript);
      chmodSync(path.join(dir, "ton"), 0o755);
      const out = path.join(dir, "VERSION");
      const res = spawnSync("/bin/sh", [VERIFY, out], { encoding: "utf8", env: { PATH: `${dir}:/usr/bin:/bin` } });
      let version = "";
      try {
        version = readFileSync(out, "utf8").trim();
      } catch {}
      return { status: res.status, version };
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  }

  test("fails when ton prints a version and then exits 3", () => {
    const r = runVerify("#!/bin/sh\necho 'ton v0.2.1'\nexit 3\n");
    expect(r.status).not.toBe(0);
    expect(r.version).toBe("");
  });

  test("fails on output that is not a version", () => {
    expect(runVerify("#!/bin/sh\necho oops\n").status).not.toBe(0);
  });

  test("records the version of a working ton", () => {
    const r = runVerify("#!/bin/sh\necho 'warn' >&2\necho 'ton v0.2.1'\n");
    expect(r.status).toBe(0);
    expect(r.version).toBe("ton v0.2.1");
  });

  test("the Dockerfile runs verify.sh, never a tee pipeline", () => {
    const docker = readFileSync(path.resolve(import.meta.dir, "../sandbox/templates/ubuntu-24-04/Dockerfile"), "utf8");
    expect(docker).toContain("sh /tmp/ton-cli/verify.sh /opt/ton618/cli/VERSION");
    expect(docker).not.toMatch(/ton --version[^\n]*\| *tee/);
  });
});
