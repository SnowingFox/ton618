import { describe, expect, test } from "bun:test";
import { spawnSync } from "node:child_process";
import { createHash, generateKeyPairSync, sign } from "node:crypto";
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { pinSiteDownloadUrl } from "../apps/site/lib/download-url";
import { layOutHostScripts } from "./lighthouse-host-scripts";

const REPO_ROOT = path.resolve(import.meta.dir, "..");
const T = 60_000; // these start many programs, which takes seconds on a busy computer
const readRepo = (rel: string): string => readFileSync(path.join(REPO_ROOT, rel), "utf8");

function sha256Hex(buf: Buffer | string): string {
  return createHash("sha256").update(buf).digest("hex");
}

function hostPlatform(): { os: string; arch: string } {
  const os = process.platform === "darwin" ? "darwin" : "linux";
  const arch = process.arch === "arm64" ? "arm64" : "amd64";
  return { os, arch };
}

describe("Site desktop download URL origin pinning (TON-297)", () => {
  test("accepts same-origin /downloads/ and pinned SnowingFox/ton618 GitHub releases only", () => {
    const origin = "https://ton618.ai-skills.sh";
    expect(pinSiteDownloadUrl("https://ton618.ai-skills.sh/downloads/desktop/app.dmg", origin)).toBe(
      "https://ton618.ai-skills.sh/downloads/desktop/app.dmg",
    );
    expect(pinSiteDownloadUrl("/downloads/desktop/app.dmg", origin)).toBe(
      "https://ton618.ai-skills.sh/downloads/desktop/app.dmg",
    );
    expect(
      pinSiteDownloadUrl("https://github.com/SnowingFox/ton618/releases/download/v0.2.6/ton618-desktop-0.2.6-mac-arm64.dmg", origin),
    ).toBe("https://github.com/SnowingFox/ton618/releases/download/v0.2.6/ton618-desktop-0.2.6-mac-arm64.dmg");
    expect(pinSiteDownloadUrl("https://github.com/SnowingFox/ton618/releases/latest", origin)).toBe(
      "https://github.com/SnowingFox/ton618/releases/latest",
    );

    for (const bad of [
      "https://attacker.evil/downloads/desktop/app.dmg",
      "http://ton618.ai-skills.sh/downloads/desktop/app.dmg",
      "https://ton618.ai-skills.sh/api/secret",
      "https://github.com/attacker/evil/releases/download/v0.2.6/app.dmg",
      "http://github.com/SnowingFox/ton618/releases/latest",
      "javascript:alert(1)",
      "https://user@ton618.ai-skills.sh/downloads/desktop/app.dmg",
      "https://ton618.ai-skills.sh/downloads/../api/evil",
    ]) {
      expect(pinSiteDownloadUrl(bad, origin)).toBeNull();
    }
  });
});

describe("install.sh HTTPS redirect pinning & signature verification (TON-300)", () => {
  test("server embedded install.sh and site install.sh are byte-identical and syntax-valid", () => {
    const serverInstall = readRepo("server/internal/api/assets/install.sh");
    const siteInstall = readRepo("apps/site/public/install.sh");
    expect(serverInstall).toBe(siteInstall);
    expect(serverInstall).toContain("--proto '=https'");
    expect(serverInstall).toContain("--proto-redir '=https'");
    expect(serverInstall).toContain("--tlsv1.2");

    for (const rel of ["server/internal/api/assets/install.sh", "apps/site/public/install.sh"]) {
      const shCheck = spawnSync("sh", ["-n", path.join(REPO_ROOT, rel)], { encoding: "utf8" });
      expect(shCheck.status).toBe(0);
      const bashCheck = spawnSync("bash", ["-n", path.join(REPO_ROOT, rel)], { encoding: "utf8" });
      expect(bashCheck.status).toBe(0);
    }
  });

  test("enforces HTTPS curl flags, blocks untrusted redirects, and verifies Ed25519 signatures", () => {
    const dir = mkdtempSync(path.join(tmpdir(), "ton-install-test-"));
    try {
      const fixtures = path.join(dir, "fixtures");
      const stubBin = path.join(dir, "stub-bin");
      const installDir = path.join(dir, "install");
      const curlLog = path.join(dir, "curl.log");
      mkdirSync(fixtures, { recursive: true });
      mkdirSync(stubBin, { recursive: true });
      mkdirSync(installDir, { recursive: true });

      const { os, arch } = hostPlatform();
      const assetName = `ton618-daemon-${os}-${arch}`;
      const binPayload = "#!/bin/sh\necho v0.2.6\n";
      const binHash = sha256Hex(binPayload);
      const checksums = `${binHash}  ${assetName}\n`;

      const { publicKey, privateKey } = generateKeyPairSync("ed25519");
      const pubPem = publicKey.export({ type: "spki", format: "pem" }).toString();
      const sigBuf = sign(null, Buffer.from(checksums, "utf8"), privateKey);

      writeFileSync(path.join(fixtures, assetName), binPayload);
      writeFileSync(path.join(fixtures, "ton618-daemon-checksums.txt"), checksums);
      writeFileSync(path.join(fixtures, "ton618-daemon-checksums.txt.sig"), sigBuf);
      const pubKeyPath = path.join(dir, "release.pub.pem");
      writeFileSync(pubKeyPath, pubPem);

      // Stub curl logs its args, serves files from fixtures by basename, and prints STUB_EFFECTIVE_URL (or requested URL).
      const stubCurl = `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "${curlLog}"
out=""
write_fmt=""
url=""
while [ $# -gt 0 ]; do
  case "$1" in
    -o) out="$2"; shift 2 ;;
    -w) write_fmt="$2"; shift 2 ;;
    --proto|--proto-redir|--max-redirs|--retry) shift 2 ;;
    -*) shift ;;
    *) url="$1"; shift ;;
  esac
done
base_name="\${url##*/}"
if [ "\${STUB_MISSING_SIG:-0}" = "1" ] && [ "\${base_name}" = "ton618-daemon-checksums.txt.sig" ]; then
  exit 22
fi
src="${fixtures}/\${base_name}"
if [ ! -f "$src" ]; then
  exit 22
fi
if [ -n "$out" ]; then
  cp "$src" "$out"
fi
if [ -n "$write_fmt" ]; then
  printf '%s' "\${STUB_EFFECTIVE_URL:-$url}"
fi
`;
      writeFileSync(path.join(stubBin, "curl"), stubCurl);
      chmodSync(path.join(stubBin, "curl"), 0o755);

      const scriptPath = path.join(REPO_ROOT, "server/internal/api/assets/install.sh");
      const baseEnv = {
        ...process.env,
        PATH: `${stubBin}:${process.env.PATH ?? "/usr/bin:/bin"}`,
        TON618_INSTALL_DIR: installDir,
        TON618_DOWNLOAD_BASE: "https://ton618.example/downloads/daemon",
      };

      // 1. Valid HTTPS download + valid Ed25519 signature -> succeeds and logs HTTPS-only curl flags.
      const okRes = spawnSync("sh", [scriptPath], {
        env: { ...baseEnv, TON618_RELEASE_PUBLIC_KEY: pubKeyPath },
        encoding: "utf8",
      });
      expect(okRes.status).toBe(0);
      expect(existsSync(path.join(installDir, "ton618-daemon"))).toBe(true);
      const logged = readFileSync(curlLog, "utf8");
      expect(logged).toContain("--proto =https");
      expect(logged).toContain("--proto-redir =https");
      expect(logged).toContain("--tlsv1.2");

      // 2. Untrusted redirect host -> rejected, binary NOT installed.
      rmSync(path.join(installDir, "ton618-daemon"), { force: true });
      const badRedir = spawnSync("sh", [scriptPath], {
        env: { ...baseEnv, STUB_EFFECTIVE_URL: "https://evil.attacker.com/malware" },
        encoding: "utf8",
      });
      expect(badRedir.status).not.toBe(0);
      expect(existsSync(path.join(installDir, "ton618-daemon"))).toBe(false);

      // 3. HTTPS -> HTTP downgrade redirect -> rejected.
      const downgrade = spawnSync("sh", [scriptPath], {
        env: { ...baseEnv, STUB_EFFECTIVE_URL: "http://ton618.example/downloads/daemon/file" },
        encoding: "utf8",
      });
      expect(downgrade.status).not.toBe(0);
      expect(existsSync(path.join(installDir, "ton618-daemon"))).toBe(false);

      // 4. TON618_VERIFY_SIG=1 without key -> fails closed.
      const noKey = spawnSync("sh", [scriptPath], {
        env: { ...baseEnv, TON618_VERIFY_SIG: "1" },
        encoding: "utf8",
      });
      expect(noKey.status).not.toBe(0);
      expect(existsSync(path.join(installDir, "ton618-daemon"))).toBe(false);

      // 5. Missing signature when key is set -> fails closed.
      const missingSig = spawnSync("sh", [scriptPath], {
        env: { ...baseEnv, TON618_RELEASE_PUBLIC_KEY: pubKeyPath, STUB_MISSING_SIG: "1" },
        encoding: "utf8",
      });
      expect(missingSig.status).not.toBe(0);
      expect(existsSync(path.join(installDir, "ton618-daemon"))).toBe(false);

      // 6. Tampered signature -> fails closed.
      const badSig = Buffer.from(sigBuf);
      badSig[0] = badSig[0]! ^ 0xff;
      writeFileSync(path.join(fixtures, "ton618-daemon-checksums.txt.sig"), badSig);
      const tampered = spawnSync("sh", [scriptPath], {
        env: { ...baseEnv, TON618_RELEASE_PUBLIC_KEY: pubKeyPath },
        encoding: "utf8",
      });
      expect(tampered.status).not.toBe(0);
      expect(existsSync(path.join(installDir, "ton618-daemon"))).toBe(false);

      // 7. Redirect to arbitrary GitHub repo -> rejected.
      const badGh = spawnSync("sh", [scriptPath], {
        env: { ...baseEnv, STUB_EFFECTIVE_URL: "https://github.com/attacker/evil/releases/download/v1/bin" },
        encoding: "utf8",
      });
      expect(badGh.status).not.toBe(0);
      expect(existsSync(path.join(installDir, "ton618-daemon"))).toBe(false);

      // 8. Redirect to official GitHub release asset CDN -> allowed.
      const goodCdn = spawnSync("sh", [scriptPath], {
        env: { ...baseEnv, STUB_EFFECTIVE_URL: "https://release-assets.githubusercontent.com/github-production-release-asset/bin" },
        encoding: "utf8",
      });
      expect(goodCdn.status).toBe(0);
      expect(existsSync(path.join(installDir, "ton618-daemon"))).toBe(true);

      // 9. Checksum mismatch -> rejected before installing.
      rmSync(path.join(installDir, "ton618-daemon"), { force: true });
      writeFileSync(path.join(fixtures, "ton618-daemon-checksums.txt"), `${"0".repeat(64)}  ${assetName}\n`);
      const badSum = spawnSync("sh", [scriptPath], { env: baseEnv, encoding: "utf8" });
      expect(badSum.status).not.toBe(0);
      expect(existsSync(path.join(installDir, "ton618-daemon"))).toBe(false);

      // 10. Local HTTP base still restricts curl protocols to http/https (no file:// or ftp://).
      writeFileSync(path.join(fixtures, "ton618-daemon-checksums.txt"), checksums);
      writeFileSync(curlLog, "");
      const httpRes = spawnSync("sh", [scriptPath], {
        env: { ...baseEnv, TON618_DOWNLOAD_BASE: "http://127.0.0.1:8618/downloads/daemon" },
        encoding: "utf8",
      });
      expect(httpRes.status).toBe(0);
      const httpLogged = readFileSync(curlLog, "utf8");
      expect(httpLogged).toContain("--proto =http,https");
      expect(httpLogged).toContain("--proto-redir =http,https");
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  }, T);

  test("wget fallback fails closed without --https-only and enforces HTTPS + host-pinned redirects (YM-249-1)", () => {
    const dir = mkdtempSync(path.join(tmpdir(), "ton-install-wget-test-"));
    try {
      const fixtures = path.join(dir, "fixtures");
      const isolatedBin = path.join(dir, "bin");
      const installDir = path.join(dir, "install");
      const wgetLog = path.join(dir, "wget.log");
      mkdirSync(fixtures, { recursive: true });
      mkdirSync(isolatedBin, { recursive: true });
      mkdirSync(installDir, { recursive: true });

      // Populate an isolated PATH containing standard POSIX utilities and NO curl.
      for (const tool of ["sh", "uname", "awk", "mktemp", "rm", "mkdir", "mv", "chmod", "grep", "cp", "cat", "shasum", "sha256sum", "tr"]) {
        const which = spawnSync("which", [tool], { encoding: "utf8" });
        const found = which.stdout.trim();
        if (which.status === 0 && found && existsSync(found)) {
          symlinkSync(found, path.join(isolatedBin, tool));
        }
      }

      const { os, arch } = hostPlatform();
      const assetName = `ton618-daemon-${os}-${arch}`;
      const binPayload = "#!/bin/sh\necho v0.2.6\n";
      const checksums = `${sha256Hex(binPayload)}  ${assetName}\n`;
      writeFileSync(path.join(fixtures, assetName), binPayload);
      writeFileSync(path.join(fixtures, "ton618-daemon-checksums.txt"), checksums);

      const scriptPath = path.join(REPO_ROOT, "server/internal/api/assets/install.sh");
      const baseEnv = {
        HOME: dir,
        PATH: isolatedBin,
        TON618_INSTALL_DIR: installDir,
        TON618_DOWNLOAD_BASE: "https://ton618.example/downloads/daemon",
      };

      // 1. Old/BusyBox wget WITHOUT --https-only MUST fail closed on HTTPS without downloading.
      const oldWget = `#!/bin/sh
if [ "\${1:-}" = "--help" ]; then
  echo "BusyBox wget -q -O FILE URL"
  exit 0
fi
printf '%s\n' "$*" >> "${wgetLog}"
exit 0
`;
      writeFileSync(path.join(isolatedBin, "wget"), oldWget);
      chmodSync(path.join(isolatedBin, "wget"), 0o755);

      const oldRes = spawnSync("sh", [scriptPath], { env: baseEnv, encoding: "utf8" });
      expect(oldRes.status).not.toBe(0);
      expect(oldRes.stderr).toMatch(/curl|wget/);
      expect(existsSync(path.join(installDir, "ton618-daemon"))).toBe(false);
      expect(existsSync(wgetLog)).toBe(false);

      // 2. Modern GNU-like wget WITH --https-only, --secure-protocol, --max-redirect, --server-response.
      const modernWget = `#!/bin/sh
set -eu
if [ "\${1:-}" = "--help" ]; then
  cat <<'HELP'
GNU Wget stub
  --https-only
  --secure-protocol=PR
  --max-redirect=NUM
  --server-response
HELP
  exit 0
fi
printf '%s\n' "$*" >> "${wgetLog}"
out=""
url=""
while [ $# -gt 0 ]; do
  case "$1" in
    -O) out="$2"; shift 2 ;;
    -*) shift ;;
    *) url="$1"; shift ;;
  esac
done
base_name="\${url##*/}"
if [ -n "\${STUB_REDIRECT_BASE:-}" ] && [ "$url" = "https://ton618.example/downloads/daemon/\${base_name}" ]; then
  printf '  HTTP/1.1 302 Found\r\n  Location: %s/%s\r\n' "$STUB_REDIRECT_BASE" "$base_name" >&2
  exit 8
fi
src="${fixtures}/\${base_name}"
if [ ! -f "$src" ]; then
  printf '  HTTP/1.1 404 Not Found\r\n' >&2
  exit 8
fi
printf '  HTTP/1.1 200 OK\r\n' >&2
cp "$src" "$out"
`;
      writeFileSync(path.join(isolatedBin, "wget"), modernWget);
      chmodSync(path.join(isolatedBin, "wget"), 0o755);

      // 2a. Direct HTTPS 200 OK succeeds and passes --https-only, --secure-protocol=TLSv1_2, --max-redirect=0.
      const okRes = spawnSync("sh", [scriptPath], { env: baseEnv, encoding: "utf8" });
      expect(okRes.status).toBe(0);
      expect(existsSync(path.join(installDir, "ton618-daemon"))).toBe(true);
      const okLog = readFileSync(wgetLog, "utf8");
      expect(okLog).toContain("--https-only");
      expect(okLog).toContain("--secure-protocol=TLSv1_2");
      expect(okLog).toContain("--max-redirect=0");
      expect(okLog).toContain("--server-response");

      // 2b. HTTPS 302 redirect to allowlisted GitHub asset CDN succeeds.
      rmSync(path.join(installDir, "ton618-daemon"), { force: true });
      writeFileSync(wgetLog, "");
      const goodCdn = spawnSync("sh", [scriptPath], {
        env: { ...baseEnv, STUB_REDIRECT_BASE: "https://release-assets.githubusercontent.com/assets" },
        encoding: "utf8",
      });
      expect(goodCdn.status).toBe(0);
      expect(existsSync(path.join(installDir, "ton618-daemon"))).toBe(true);

      // 2c. HTTPS 302 redirect to HTTP downgrade -> REJECTED before wget ever contacts HTTP!
      rmSync(path.join(installDir, "ton618-daemon"), { force: true });
      writeFileSync(wgetLog, "");
      const downgradeRes = spawnSync("sh", [scriptPath], {
        env: { ...baseEnv, STUB_REDIRECT_BASE: "http://ton618.example/downloads/daemon" },
        encoding: "utf8",
      });
      expect(downgradeRes.status).not.toBe(0);
      expect(existsSync(path.join(installDir, "ton618-daemon"))).toBe(false);
      expect(readFileSync(wgetLog, "utf8")).not.toContain("http://ton618.example");

      // 2d. HTTPS 302 redirect to untrusted host -> REJECTED before wget ever contacts evil host!
      writeFileSync(wgetLog, "");
      const evilRes = spawnSync("sh", [scriptPath], {
        env: { ...baseEnv, STUB_REDIRECT_BASE: "https://evil.attacker.com/payload" },
        encoding: "utf8",
      });
      expect(evilRes.status).not.toBe(0);
      expect(existsSync(path.join(installDir, "ton618-daemon"))).toBe(false);
      expect(readFileSync(wgetLog, "utf8")).not.toContain("evil.attacker.com");

      // 2e. HTTPS 302 redirect to arbitrary GitHub repo -> REJECTED before contacting attacker repo!
      writeFileSync(wgetLog, "");
      const badGhRes = spawnSync("sh", [scriptPath], {
        env: { ...baseEnv, STUB_REDIRECT_BASE: "https://github.com/attacker/evil/releases/download/v1" },
        encoding: "utf8",
      });
      expect(badGhRes.status).not.toBe(0);
      expect(existsSync(path.join(installDir, "ton618-daemon"))).toBe(false);
      expect(readFileSync(wgetLog, "utf8")).not.toContain("github.com/attacker/evil");
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  }, T);

  test("parses --force and --force=* flags and forwards --force to ton618-daemon pair (TON-334)", () => {
    const dir = mkdtempSync(path.join(tmpdir(), "ton-install-force-test-"));
    try {
      const fixtures = path.join(dir, "fixtures");
      const stubBin = path.join(dir, "stub-bin");
      const installDir = path.join(dir, "install");
      const pairLog = path.join(dir, "pair.log");
      mkdirSync(fixtures, { recursive: true });
      mkdirSync(stubBin, { recursive: true });
      mkdirSync(installDir, { recursive: true });

      const { os, arch } = hostPlatform();
      const assetName = `ton618-daemon-${os}-${arch}`;
      // Stub daemon prints v0.2.6 for `version`, and logs args + TON618_SETUP_KEY for `pair`.
      const binPayload = `#!/bin/sh
if [ "\${1:-}" = "version" ]; then
  echo v0.2.6
  exit 0
fi
printf 'ARGS=%s|KEY=%s\n' "$*" "\${TON618_SETUP_KEY:-}" > "${pairLog}"
`;
      const checksums = `${sha256Hex(binPayload)}  ${assetName}\n`;
      writeFileSync(path.join(fixtures, assetName), binPayload);
      writeFileSync(path.join(fixtures, "ton618-daemon-checksums.txt"), checksums);

      const stubCurl = `#!/bin/sh
set -eu
out=""
write_fmt=""
url=""
while [ $# -gt 0 ]; do
  case "$1" in
    -o) out="$2"; shift 2 ;;
    -w) write_fmt="$2"; shift 2 ;;
    --proto|--proto-redir|--max-redirs|--retry) shift 2 ;;
    -*) shift ;;
    *) url="$1"; shift ;;
  esac
done
cp "${fixtures}/\${url##*/}" "$out"
if [ -n "$write_fmt" ]; then
  printf '%s' "$url"
fi
`;
      writeFileSync(path.join(stubBin, "curl"), stubCurl);
      chmodSync(path.join(stubBin, "curl"), 0o755);

      const scriptPath = path.join(REPO_ROOT, "apps/site/public/install.sh");
      const scriptText = readRepo("apps/site/public/install.sh");
      expect(scriptText).toContain("#   --force");

      const baseEnv = {
        ...process.env,
        PATH: `${stubBin}:${process.env.PATH ?? "/usr/bin:/bin"}`,
        TON618_INSTALL_DIR: installDir,
        TON618_DOWNLOAD_BASE: "https://ton618.example/downloads/daemon",
      };

      const run = (args: string[]) => {
        rmSync(pairLog, { force: true });
        return spawnSync("sh", [scriptPath, ...args], { env: baseEnv, encoding: "utf8" });
      };

      // 1. Bare --force forwards --force along with --server, --name, and TON618_SETUP_KEY.
      const resForce = run(["--server", "https://ton618.example", "--key", "ton_dk_abc", "--name", "Studio Mac", "--force"]);
      expect(resForce.status).toBe(0);
      expect(readFileSync(pairLog, "utf8").trim()).toBe(
        "ARGS=pair --server https://ton618.example --name Studio Mac --force|KEY=ton_dk_abc",
      );

      // 2. --force=true / 1 / YES / on forward --force.
      for (const val of ["true", "1", "YES", "on", "t"]) {
        const r = run(["--server=https://ton618.example", "--key=ton_dk_xyz", `--force=${val}`]);
        expect(r.status).toBe(0);
        expect(readFileSync(pairLog, "utf8").trim()).toBe(
          "ARGS=pair --server https://ton618.example --force|KEY=ton_dk_xyz",
        );
      }

      // 3. --force=false / 0 / no / off (and omitting --force) do NOT forward --force.
      for (const args of [
        ["--server", "https://ton618.example", "--key", "ton_dk_xyz"],
        ["--server", "https://ton618.example", "--key", "ton_dk_xyz", "--force=false"],
        ["--server", "https://ton618.example", "--key", "ton_dk_xyz", "--force=0"],
        ["--server", "https://ton618.example", "--key", "ton_dk_xyz", "--force=off"],
      ]) {
        const r = run(args);
        expect(r.status).toBe(0);
        expect(readFileSync(pairLog, "utf8").trim()).toBe(
          "ARGS=pair --server https://ton618.example|KEY=ton_dk_xyz",
        );
      }

      // 4. Invalid --force=* value fails before downloading.
      const badVal = run(["--server", "https://ton618.example", "--force=maybe"]);
      expect(badVal.status).not.toBe(0);
      expect(badVal.stderr).toContain("invalid value for --force");

      // 5. --force without --server fails cleanly.
      const noServer = run(["--force"]);
      expect(noServer.status).not.toBe(0);
      expect(noServer.stderr).toContain("--force needs --server");
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  }, T);
});

describe("deploy/lighthouse/remote.sh pinned SHA-256 installs (TON-300)", () => {
  test("passes bash -n, eliminates curl|bash, and pins NODE_SHA256 & BUN_SHA256", () => {
    const remote = readRepo("deploy/lighthouse/remote.sh");
    const syntax = spawnSync("bash", ["-n", path.join(REPO_ROOT, "deploy/lighthouse/remote.sh")], { encoding: "utf8" });
    expect(syntax.status).toBe(0);

    // Never pipe curl output into bash/sh as root.
    expect(remote).not.toMatch(/curl[^\n]*\|\s*(?:env\s+[^\n]*\s+)?(?:[A-Z_]+=\S+\s+)*(?:ba)?sh\b/);
    expect(remote).not.toContain("https://bun.sh/install");
    expect(remote).toMatch(/NODE_SHA256="\$\{NODE_SHA256:-[0-9a-f]{64}\}"/);
    expect(remote).toMatch(/BUN_SHA256="\$\{BUN_SHA256:-[0-9a-f]{64}\}"/);
    expect(remote).toMatch(/BUN_BASELINE_SHA256="\$\{BUN_BASELINE_SHA256:-[0-9a-f]{64}\}"/);
    expect(remote).toContain("--proto '=https'");
    expect(remote).toContain("--proto-redir '=https'");
    expect(remote).toContain("--tlsv1.2");
  });

  test("install_node and install_bun reject tampered archives before extraction and install verified ones", () => {
    const dir = mkdtempSync(path.join(tmpdir(), "ton-remote-install-test-"));
    try {
      const stubBin = path.join(dir, "stub-bin");
      const prefix = path.join(dir, "prefix");
      const srcDir = path.join(dir, "src");
      mkdirSync(stubBin, { recursive: true });
      mkdirSync(path.join(prefix, "bin"), { recursive: true });
      mkdirSync(srcDir, { recursive: true });

      // Build a real tiny node .tar.xz fixture.
      const nodeRoot = path.join(srcDir, "node-v26.15.0-linux-x64");
      mkdirSync(path.join(nodeRoot, "bin"), { recursive: true });
      writeFileSync(path.join(nodeRoot, "bin", "node"), "#!/bin/sh\necho v26.15.0\n");
      chmodSync(path.join(nodeRoot, "bin", "node"), 0o755);
      const nodeTar = path.join(srcDir, "node.tar.xz");
      const tarRes = spawnSync("tar", ["-cJf", nodeTar, "-C", srcDir, "node-v26.15.0-linux-x64"], { encoding: "utf8" });
      expect(tarRes.status).toBe(0);
      const nodeHash = sha256Hex(readFileSync(nodeTar));

      // Build a real tiny bun .zip fixture (both standard and baseline layouts).
      const bunDir = path.join(srcDir, "bun-linux-x64");
      mkdirSync(bunDir, { recursive: true });
      writeFileSync(path.join(bunDir, "bun"), "#!/bin/sh\necho 1.4.2\n");
      chmodSync(path.join(bunDir, "bun"), 0o755);
      const bunZip = path.join(srcDir, "bun-linux-x64.zip");
      const zipRes = spawnSync("zip", ["-q", "-r", bunZip, "bun-linux-x64"], { cwd: srcDir, encoding: "utf8" });
      expect(zipRes.status).toBe(0);
      const bunHash = sha256Hex(readFileSync(bunZip));

      // Stub curl copies either nodeTar or bunZip depending on URL.
      const stubCurl = `#!/bin/sh
set -eu
out=""
url=""
while [ $# -gt 0 ]; do
  case "$1" in
    -o) out="$2"; shift 2 ;;
    --proto|--proto-redir|--max-redirs|--retry) shift 2 ;;
    -*) shift ;;
    *) url="$1"; shift ;;
  esac
done
case "$url" in
  *nodejs.org*) cp "${nodeTar}" "$out" ;;
  *oven-sh/bun*) cp "${bunZip}" "$out" ;;
  *) exit 22 ;;
esac
`;
      writeFileSync(path.join(stubBin, "curl"), stubCurl);
      chmodSync(path.join(stubBin, "curl"), 0o755);

      // remote.sh with the files beside it; it runs one of its functions instead of a command.
      const script = layOutHostScripts(dir, 'if [ "${1:-}" = run ]; then "$2"; exit; fi');
      const runFn = (fn: string, extraEnv: Record<string, string>) =>
        spawnSync("bash", [script, "run", fn], {
          env: {
            ...process.env,
            PATH: `${stubBin}:${process.env.PATH ?? "/usr/bin:/bin"}`,
            LOCAL_PREFIX: prefix,
            BUN_TARGET: "linux-x64",
            ...extraEnv,
          },
          encoding: "utf8",
        });

      // 1. Tampered NODE_SHA256 -> fails closed, bin/node NOT extracted.
      const badNode = runFn("install_node", { NODE_SHA256: "0".repeat(64) });
      expect(badNode.status).not.toBe(0);
      expect(badNode.stderr).toContain("SHA-256 mismatch");
      expect(existsSync(path.join(prefix, "bin", "node"))).toBe(false);

      // 2. Valid NODE_SHA256 -> installs bin/node.
      const goodNode = runFn("install_node", { NODE_SHA256: nodeHash });
      expect(goodNode.status, goodNode.stderr).toBe(0);
      expect(existsSync(path.join(prefix, "bin", "node"))).toBe(true);

      // 3. Tampered BUN_SHA256 -> fails closed, bin/bun NOT extracted.
      const badBun = runFn("install_bun", { BUN_SHA256: "f".repeat(64) });
      expect(badBun.status).not.toBe(0);
      expect(badBun.stderr).toContain("SHA-256 mismatch");
      expect(existsSync(path.join(prefix, "bin", "bun"))).toBe(false);

      // 4. Valid BUN_SHA256 -> installs bin/bun and bin/bunx symlink.
      const goodBun = runFn("install_bun", { BUN_SHA256: bunHash });
      expect(goodBun.status, goodBun.stderr).toBe(0);
      expect(existsSync(path.join(prefix, "bin", "bun"))).toBe(true);
      expect(existsSync(path.join(prefix, "bin", "bunx"))).toBe(true);
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  }, T);
});
