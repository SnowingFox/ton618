import { resolve } from "node:path";
import { updateFeedUrl, type DesktopProfile } from "../src/shared/profile";

export interface ElectronBuilderConfigOptions {
  desktopDir: string;
  version?: string;
}

/**
 * Merge base electron-builder.yml with a DesktopProfile's overrides (appId, productName,
 * artifact names, custom URL scheme in `protocols` -> macOS CFBundleURLSchemes / Linux
 * x-scheme-handler, and update feed). Pure helper so packaging tests verify custom profiles.
 */
export function buildElectronBuilderConfig(
  base: Record<string, any>,
  profile: DesktopProfile,
  opts: ElectronBuilderConfigOptions,
): Record<string, any> {
  const prefix = profile.artifactPrefix;
  return {
    ...base,
    appId: profile.appId,
    productName: profile.productName,
    directories: { ...base.directories, output: `dist/${profile.id}` },
    // Absolute paths: the generated config lives outside this folder.
    beforePack: resolve(opts.desktopDir, base.beforePack ?? "./scripts/mac-update-floor.cjs"),
    extraMetadata: { productName: profile.productName, ...(opts.version ? { version: opts.version } : {}) },
    protocols: profile.protocol ? [{ name: profile.productName, schemes: [profile.protocol] }] : [],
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
}
