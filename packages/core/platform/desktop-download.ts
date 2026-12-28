/**
 * Where "Download TON 618 Desktop" points (TON-146: desktop first wherever a device is
 * involved; TON-190: one source per deployment). The server the user is on answers
 * `GET /api/desktop/download` (server/internal/api/handlers_desktop_download.go): its own
 * hosted build under /downloads/desktop/, or the GitHub release it is configured for. The Add a
 * device dialog, onboarding and the marketing site all read that answer; nothing here hard-codes
 * a version or a release URL.
 *
 * Artifact names follow apps/desktop/electron-builder.yml (the prefix comes from the build
 * profile): <prefix>-<v>-mac-<arm64|x64>.dmg, <prefix>-<v>-linux-<x86_64|arm64>.AppImage,
 * <prefix>-<v>-linux-<amd64|arm64>.deb. The server reports each asset's os/arch/kind.
 */

export type DesktopOS = "macos" | "linux" | "windows" | "other";
export type DesktopArch = "arm64" | "x64";

/** One package of the desktop app (GET /api/desktop/download). */
export interface DesktopDownloadAsset {
  os: "macos" | "linux";
  arch: DesktopArch;
  kind: "dmg" | "zip" | "AppImage" | "deb";
  name: string;
  url: string;
}

/** GET /api/desktop/download: this server's desktop download source. */
export interface DesktopDownloadInfo {
  /** "server": hosted by this server; "github": a GitHub release. */
  source: "server" | "github";
  version?: string;
  /** The app's name ("TON 618", or another build's), when the server knows it. */
  productName?: string;
  /** Custom URL scheme registered by this server's Desktop app (default "ton618"). */
  protocol?: string;
  assets: DesktopDownloadAsset[];
  /** Every package (release page or the server's /downloads/desktop/). */
  pageUrl: string;
  notesUrl?: string;
  publishedAt?: string;
  /** Where devices reach this server (pairing commands). */
  serverUrl: string;
  /** `curl -fsSL <this> | sh` installs ton618-daemon (macOS/Linux). */
  installScriptUrl: string;
}

export interface DesktopDownload {
  os: DesktopOS;
  arch: DesktopArch;
  /** The button label: "Download for macOS". */
  label: string;
  /** Short muted note under the button: "Apple silicon · 0.2.1". */
  note: string;
  url: string;
  /** Other packages for the same OS ("Intel Mac", ".deb"), shown as quiet links. */
  alternates: ReadonlyArray<{ label: string; url: string }>;
}

function find(
  info: DesktopDownloadInfo,
  os: DesktopDownloadAsset["os"],
  arch: DesktopArch,
  kind: DesktopDownloadAsset["kind"],
): DesktopDownloadAsset | undefined {
  return info.assets.find((a) => a.os === os && a.arch === arch && a.kind === kind);
}

function withVersion(text: string, version?: string): string {
  return version ? `${text} · ${version}` : text;
}

/**
 * Pick the package for an OS/arch from the server's answer. A platform the server has no
 * package for (Windows, a missing arch) gets its download page.
 */
export function resolveDesktopDownload(
  info: DesktopDownloadInfo,
  os: DesktopOS,
  arch: DesktopArch,
): DesktopDownload {
  const name = info.productName?.trim() || "TON 618";
  if (os === "macos") {
    const other: DesktopArch = arch === "arm64" ? "x64" : "arm64";
    const mine = find(info, "macos", arch, "dmg");
    const alt = find(info, "macos", other, "dmg");
    if (mine || alt) {
      const pick = mine ?? alt!;
      return {
        os,
        arch: pick.arch,
        label: "Download for macOS",
        note: withVersion(pick.arch === "arm64" ? "Apple silicon" : "Intel", info.version),
        url: pick.url,
        alternates:
          mine && alt ? [{ label: other === "arm64" ? "Apple silicon" : "Intel Mac", url: alt.url }] : [],
      };
    }
  }
  if (os === "linux") {
    const image = find(info, "linux", arch, "AppImage");
    const deb = find(info, "linux", arch, "deb");
    const pick = image ?? deb;
    if (pick) {
      return {
        os,
        arch,
        label: "Download for Linux",
        note: withVersion(`${pick.kind === "deb" ? ".deb" : "AppImage"} · ${arch}`, info.version),
        url: pick.url,
        alternates: image && deb ? [{ label: ".deb", url: deb.url }] : [],
      };
    }
  }
  const platforms = [
    info.assets.some((a) => a.os === "macos") && "macOS",
    info.assets.some((a) => a.os === "linux") && "Linux",
  ].filter(Boolean) as string[];
  const forNow = platforms.length ? `${platforms.join(" and ")} for now` : "See all downloads";
  return {
    os,
    arch,
    label: `Download ${name} Desktop`,
    note: os === "windows" ? forNow : withVersion(platforms.join(" and ") || "All platforms", info.version),
    url: info.pageUrl,
    alternates: [],
  };
}

/**
 * The one-line terminal setup for this server (TON-190): installs ton618-daemon and pairs this
 * computer with a single-use setup key. The key goes to `sh -s --` (it is not in the URL, so
 * proxies and access logs never see it).
 */
export function deviceInstallCommand(info: Pick<DesktopDownloadInfo, "installScriptUrl" | "serverUrl">, setupKey: string): string {
  return `curl -fsSL ${shellQuote(info.installScriptUrl)} | sh -s -- --server ${shellQuote(info.serverUrl)} --key ${shellQuote(setupKey)}`;
}

/** Quote for a POSIX shell only when needed (URLs and keys usually need none). */
export function shellQuote(value: string): string {
  return /^[A-Za-z0-9_@%+=:,./-]+$/.test(value) ? value : `'${value.replace(/'/g, `'\\''`)}'`;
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
