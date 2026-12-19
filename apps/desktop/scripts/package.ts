#!/usr/bin/env bun
/**
 * Package the desktop app for one build profile (TON-190).
 *
 *   bun scripts/package.ts [--profile profiles/public.json] [--version 0.2.2] [--skip-bins] -- <electron-builder args>
 *   e.g. bun scripts/package.ts --profile ~/kit/desktop-profile.json -- --mac --arm64 --x64 --publish never
 *
 * The profile (src/shared/profile.ts) sets the server the app signs in to, its names, its
 * bundle id and where updates come from. This script:
 *   1. builds the Go binaries (scripts/build-bins.sh) unless --skip-bins,
 *   2. builds the app with the profile baked in (DESKTOP_PROFILE -> electron.vite.config.ts),
 *   3. runs electron-builder with electron-builder.yml plus the profile's overrides: appId,
 *      productName, artifact names, the URL scheme, and the update feed (GitHub releases, or
 *      a generic feed at <server>/downloads/desktop for `updates.provider: "server"`).
 * Output goes to dist/<profile id>/. The public profile gives exactly today's build.
 */
import { spawnSync } from "node:child_process";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { homedir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { deepLinkSchemesFor } from "../src/main/security";
import { profileProblems, updateFeedUrl, type DesktopProfile } from "../src/shared/profile";

const here = resolve(dirname(new URL(import.meta.url).pathname), "..");

const sep = process.argv.indexOf("--");
const own = sep >= 0 ? process.argv.slice(2, sep) : process.argv.slice(2);
const builderArgs = sep >= 0 ? process.argv.slice(sep + 1) : ["--publish", "never"];
const flag = (name: string): string | undefined => {
  const i = own.indexOf(name);
  return i >= 0 ? own[i + 1] : undefined;
};

const profilePath = resolve(
  (flag("--profile") ?? "profiles/public.json").replace(/^~(?=$|\/)/, homedir()),
);
const profile = JSON.parse(readFileSync(profilePath, "utf8")) as DesktopProfile;
const problems = profileProblems(profile);
if (problems.length) {
  console.error(`invalid profile ${profilePath}:\n  - ${problems.join("\n  - ")}`);
  process.exit(2);
}
const version = flag("--version");

function run(cmd: string, args: string[], env: NodeJS.ProcessEnv = {}): void {
  console.log(`$ ${cmd} ${args.join(" ")}`);
  const res = spawnSync(cmd, args, { cwd: here, stdio: "inherit", env: { ...process.env, ...env } });
  if (res.status !== 0) process.exit(res.status ?? 1);
}

if (!own.includes("--skip-bins")) run("sh", ["scripts/build-bins.sh"]);
run("bunx", ["electron-vite", "build"], { DESKTOP_PROFILE: profilePath });

// electron-builder.yml plus the profile's overrides.
const base = Bun.YAML.parse(readFileSync(join(here, "electron-builder.yml"), "utf8")) as Record<string, any>;
const prefix = profile.artifactPrefix;
const cfg: Record<string, any> = {
  ...base,
  appId: profile.appId,
  productName: profile.productName,
  directories: { ...base.directories, output: `dist/${profile.id}` },
  // Absolute paths: the generated config lives outside this folder.
  beforePack: resolve(here, base.beforePack ?? "./scripts/mac-update-floor.cjs"),
  extraMetadata: { productName: profile.productName, ...(version ? { version } : {}) },
  // The public galaxia build also registers the pre-rename ton618:// scheme (TON-187).
  protocols: profile.protocol ? [{ name: profile.productName, schemes: deepLinkSchemesFor(profile.protocol) }] : [],
  mac: { ...base.mac, artifactName: `${prefix}-\${version}-mac-\${arch}.\${ext}` },
  dmg: { ...base.dmg, artifactName: `${prefix}-\${version}-mac-\${arch}.\${ext}` },
  linux: {
    ...base.linux,
    executableName: prefix,
    desktop: { ...base.linux?.desktop, entry: { ...base.linux?.desktop?.entry, StartupWMClass: profile.productName } },
    artifactName: `${prefix}-\${version}-linux-\${arch}.\${ext}`,
  },
  win: { ...base.win, artifactName: `${prefix}-\${version}-windows-\${arch}.\${ext}` },
  publish:
    profile.updates.provider === "server"
      ? { provider: "generic", url: updateFeedUrl(profile) }
      : { provider: "github", owner: profile.updates.owner, repo: profile.updates.repo, releaseType: "release" },
};
const out = join(here, "dist", ".profiles");
mkdirSync(out, { recursive: true });
const cfgPath = join(out, `electron-builder.${profile.id}.json`);
writeFileSync(cfgPath, JSON.stringify(cfg, null, 2));
console.log(`profile ${profile.id}: ${profile.productName} (${profile.appId}) -> ${profile.serverUrl}`);

run("bunx", ["electron-builder", "--projectDir", here, "--config", cfgPath, ...builderArgs]);
