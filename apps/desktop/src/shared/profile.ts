import publicProfile from "../../profiles/public.json";

/**
 * A desktop build profile (TON-190): which server a build talks to and what it is called. One
 * profile is baked into each build at package time (electron.vite.config.ts reads
 * DESKTOP_PROFILE, scripts/package.ts applies the same file to electron-builder). The repo
 * ships only the public profile (profiles/public.json); other deployments keep theirs next to
 * their own deploy scripts and pass its path.
 */
export interface DesktopProfile {
  /** Short id, e.g. "public". Shown nowhere; used for build output names. */
  id: string;
  /** App name: the .app bundle, window titles, the userData folder. */
  productName: string;
  /** Bundle id / AppUserModelId. A different id installs side by side with the public app. */
  appId: string;
  /** File name prefix of the packages, e.g. "ton618-desktop" -> ton618-desktop-0.2.1-mac-arm64.dmg. */
  artifactPrefix: string;
  /** The server this build signs in to by default (remote mode). */
  serverUrl: string;
  /** How the UI names that server ("TON 618 Cloud"). */
  serverName: string;
  /** "local" runs this computer's own server first; "remote" opens signed out on serverUrl. */
  defaultMode: "local" | "remote";
  /**
   * URL scheme for browser sign-in hand-offs (`ton618://auth/callback`). null: the build
   * registers no scheme and signs in inside the app only, so it never takes the public app's
   * links when both are installed.
   */
  protocol: string | null;
  /** launchd label / systemd unit of this build's background device service. */
  serviceLabel: string;
  /** Where that service keeps its pairing (default ~/.ton618/daemon.json). */
  daemonConfig?: string;
  /** Where updates come from. "server": the server's own /downloads/desktop feed. */
  updates:
    | { provider: "github"; owner: string; repo: string }
    | { provider: "server"; url?: string };
}

declare const __DESKTOP_PROFILE__: DesktopProfile | undefined;

/** The profile of this build (the public one in tests and unpackaged dev runs). */
export const DESKTOP_PROFILE: DesktopProfile =
  typeof __DESKTOP_PROFILE__ !== "undefined" && __DESKTOP_PROFILE__
    ? __DESKTOP_PROFILE__
    : (publicProfile as DesktopProfile);

/** Base URL of a server-hosted update feed (latest-mac.yml etc.), or null for GitHub. */
export function updateFeedUrl(profile: DesktopProfile = DESKTOP_PROFILE): string | null {
  if (profile.updates.provider !== "server") return null;
  const base = profile.updates.url?.trim() || `${profile.serverUrl.replace(/\/+$/, "")}/downloads/desktop`;
  return base.replace(/\/+$/, "");
}

const DESKTOP_PROTOCOL_RE = /^[a-z][a-z0-9+.-]{0,63}$/;

const FORBIDDEN_DESKTOP_PROTOCOLS = new Set([
  "about",
  "blob",
  "chrome",
  "chrome-extension",
  "data",
  "devtools",
  "file",
  "ftp",
  "ftps",
  "http",
  "https",
  "javascript",
  "mailto",
  "tel",
  "vbscript",
  "view-source",
  "ws",
  "wss",
]);

/** Whether `scheme` is a safe custom lowercase RFC 3986 URI scheme for Desktop deep links. */
export function isValidDesktopProtocol(scheme: unknown): scheme is string {
  return (
    typeof scheme === "string" &&
    DESKTOP_PROTOCOL_RE.test(scheme) &&
    !FORBIDDEN_DESKTOP_PROTOCOLS.has(scheme)
  );
}

/** Normalize an optional protocol to a valid lowercase scheme, or null when unset/invalid. */
export function normalizeDesktopProtocol(protocol: string | null | undefined): string | null {
  if (typeof protocol !== "string") return null;
  const trimmed = protocol.trim().toLowerCase();
  return isValidDesktopProtocol(trimmed) ? trimmed : null;
}

/** Validate a profile file (scripts/package.ts, tests). Returns a list of problems. */
export function profileProblems(p: Partial<DesktopProfile>): string[] {
  const out: string[] = [];
  const need = ["id", "productName", "appId", "artifactPrefix", "serverUrl", "serverName", "serviceLabel"] as const;
  for (const k of need) {
    if (typeof p[k] !== "string" || !(p[k] as string).trim()) out.push(`${k} is required`);
  }
  if (p.defaultMode !== "local" && p.defaultMode !== "remote") out.push("defaultMode must be local or remote");
  if (p.protocol !== null && !isValidDesktopProtocol(p.protocol)) {
    out.push("protocol must be a safe lowercase custom URL scheme or null");
  }
  if (typeof p.serverUrl === "string") {
    try {
      const u = new URL(p.serverUrl);
      if (u.protocol !== "https:" && u.protocol !== "http:") out.push("serverUrl must be http(s)");
    } catch {
      out.push("serverUrl is not a URL");
    }
  }
  if (typeof p.serviceLabel === "string" && !/^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$/.test(p.serviceLabel)) {
    out.push("serviceLabel may only use letters, digits, dot, dash, underscore");
  }
  if (typeof p.artifactPrefix === "string" && !/^[a-z0-9][a-z0-9._-]*$/.test(p.artifactPrefix)) {
    out.push("artifactPrefix must be lowercase file-name characters");
  }
  const u = p.updates as DesktopProfile["updates"] | undefined;
  if (!u || (u.provider !== "github" && u.provider !== "server")) out.push("updates.provider must be github or server");
  return out;
}
