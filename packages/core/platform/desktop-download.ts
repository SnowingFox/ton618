/**
 * Where "Download TON 618 Desktop" points (TON-146: desktop first wherever a device is
 * involved). One source for the app's Add a device dialog and onboarding; the marketing site
 * keeps its own copy of the version (apps/site/lib/site.ts DESKTOP_RELEASE) and should move
 * here when it next changes.
 *
 * Artifact names follow apps/desktop/electron-builder.yml:
 * - mac:   ton618-desktop-<v>-mac-<arm64|x64>.dmg
 * - linux: ton618-desktop-<v>-linux-<x86_64|arm64>.AppImage, ton618-desktop-<v>-linux-<amd64|arm64>.deb
 *   (electron-builder names the AppImage arch x86_64 and the deb arch amd64 on Intel).
 *
 * Bump DESKTOP_RELEASE only after that GitHub release has its assets, or the links 404.
 */
import { DEFAULT_RELEASE_REPO } from "./version";

export const DESKTOP_RELEASE = "0.2.1";

const RELEASES_URL = `https://github.com/${DEFAULT_RELEASE_REPO}/releases`;
export const DESKTOP_RELEASES_URL = `${RELEASES_URL}/latest`;

export type DesktopOS = "macos" | "linux" | "windows" | "other";
export type DesktopArch = "arm64" | "x64";

export interface DesktopDownload {
  os: DesktopOS;
  arch: DesktopArch;
  /** The button label: "Download for macOS". */
  label: string;
  /** Short muted note under the button: "Apple silicon · 0.2.0". */
  note: string;
  url: string;
  /** Other packages for the same OS ("Intel Mac", ".deb"), shown as quiet links. */
  alternates: ReadonlyArray<{ label: string; url: string }>;
}

function asset(name: string, version: string): string {
  return `${RELEASES_URL}/download/v${version}/${name}`;
}

export function macDmgUrl(arch: DesktopArch, version = DESKTOP_RELEASE): string {
  return asset(`ton618-desktop-${version}-mac-${arch}.dmg`, version);
}

export function linuxAppImageUrl(arch: DesktopArch, version = DESKTOP_RELEASE): string {
  return asset(
    `ton618-desktop-${version}-linux-${arch === "x64" ? "x86_64" : "arm64"}.AppImage`,
    version,
  );
}

export function linuxDebUrl(arch: DesktopArch, version = DESKTOP_RELEASE): string {
  return asset(`ton618-desktop-${version}-linux-${arch === "x64" ? "amd64" : "arm64"}.deb`, version);
}

/** Pick the package for an OS/arch. Windows has no published build yet: the releases page. */
export function resolveDesktopDownload(
  os: DesktopOS,
  arch: DesktopArch,
  version = DESKTOP_RELEASE,
): DesktopDownload {
  if (os === "macos") {
    const other: DesktopArch = arch === "arm64" ? "x64" : "arm64";
    return {
      os,
      arch,
      label: "Download for macOS",
      note: `${arch === "arm64" ? "Apple silicon" : "Intel"} · ${version}`,
      url: macDmgUrl(arch, version),
      alternates: [
        { label: other === "arm64" ? "Apple silicon" : "Intel Mac", url: macDmgUrl(other, version) },
      ],
    };
  }
  if (os === "linux") {
    return {
      os,
      arch,
      label: "Download for Linux",
      note: `AppImage · ${arch === "arm64" ? "arm64" : "x64"} · ${version}`,
      url: linuxAppImageUrl(arch, version),
      alternates: [{ label: ".deb", url: linuxDebUrl(arch, version) }],
    };
  }
  return {
    os,
    arch,
    label: "Download TON 618 Desktop",
    note: os === "windows" ? "macOS and Linux for now" : `macOS and Linux · ${version}`,
    url: DESKTOP_RELEASES_URL,
    alternates: [],
  };
}

/**
 * OS and CPU from a browser user agent. Chromium tells Apple silicon from Intel only through
 * client hints (see detectDesktopArch); Safari and Firefox report "Intel" on every Mac, so a
 * Mac defaults to arm64 (every Mac sold since 2020). An iPad that claims to be a Mac
 * (maxTouchPoints > 1) is not a desktop.
 */
export function detectDesktopPlatform(
  userAgent: string,
  maxTouchPoints = 0,
): { os: DesktopOS; arch: DesktopArch } {
  const ua = userAgent.toLowerCase();
  if (/macintosh|mac os x/.test(ua) && maxTouchPoints <= 1) return { os: "macos", arch: "arm64" };
  if (/android|iphone|ipad/.test(ua)) return { os: "other", arch: "arm64" };
  if (ua.includes("linux")) {
    return { os: "linux", arch: /aarch64|arm64|armv8/.test(ua) ? "arm64" : "x64" };
  }
  if (ua.includes("windows")) return { os: "windows", arch: /arm64/.test(ua) ? "arm64" : "x64" };
  return { os: "other", arch: "x64" };
}

type UADataWithArch = {
  getHighEntropyValues?: (hints: string[]) => Promise<{ architecture?: string; bitness?: string }>;
};

/** Chromium only: the real CPU ("arm" or "x86"). Resolves undefined elsewhere. */
export async function detectDesktopArch(): Promise<DesktopArch | undefined> {
  if (typeof navigator === "undefined") return undefined;
  const uaData = (navigator as Navigator & { userAgentData?: UADataWithArch }).userAgentData;
  if (!uaData?.getHighEntropyValues) return undefined;
  try {
    const { architecture } = await uaData.getHighEntropyValues(["architecture"]);
    if (architecture === "x86") return "x64";
    if (architecture === "arm") return "arm64";
  } catch {
    // Hints refused: keep the user-agent guess.
  }
  return undefined;
}
