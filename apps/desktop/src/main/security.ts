/**
 * Security policy for the desktop app (TON-115). Pure functions, no Electron imports, so
 * they are unit-tested under `bun test`.
 *
 * - `buildAppCsp`: the Content-Security-Policy for the app renderer. The built-in browser
 *   tabs live in a separate session (`persist:ton618-browser`) and never get this header.
 * - `isTrustedAppFrame`: whether an IPC message came from the app renderer's own main frame
 *   (not a browser tab, a subframe, a popup or a page that navigated away).
 * - `parseTon618DeepLink`: strict parsing of `ton618://` URLs from the OS.
 */

import { DESKTOP_PROFILE, normalizeDesktopProtocol } from "../shared/profile";

/** The app renderer's entry, as main loads it (file:// in packaged builds, Vite in dev). */
export interface AppRendererEntry {
  /** URL the main window loads: `file:///.../out/renderer/index.html` or `http://localhost:5179/`. */
  url: string;
}

/**
 * Origins the renderer must reach over HTTP/WS. The renderer talks to ton618-server directly
 * (local server on loopback, or the remote server the user configured), so both the http and
 * ws forms of that origin are allowed.
 */
export function connectSourcesFor(apiBaseUrls: readonly string[]): string[] {
  const out = new Set<string>();
  for (const raw of apiBaseUrls) {
    let u: URL;
    try {
      u = new URL(raw);
    } catch {
      continue;
    }
    if (u.protocol !== "http:" && u.protocol !== "https:") continue;
    out.add(u.origin);
    out.add(`${u.protocol === "https:" ? "wss:" : "ws:"}//${u.host}`);
  }
  return [...out];
}

export interface AppCspOptions {
  /** ton618-server origins the renderer talks to (local and the configured remote). */
  apiBaseUrls: readonly string[];
  /** Vite dev server origin in `electron-vite dev` (adds HMR websocket and inline styles from HMR). */
  devServerUrl?: string;
}

/**
 * Strict CSP for the app renderer:
 * - scripts only from the app bundle (no inline, no eval);
 * - no plugins, no <base> hijack, no form posts, no framing of the app;
 * - network only to ton618-server (local and the configured remote); images from the app,
 *   ton618-server (attachments) and https (avatars from GitHub/Lark/Google);
 * - `frame-src 'none'`: no frames from anywhere, not even app files. Sandboxed `srcdoc` HTML
 *   previews still render (srcdoc frames are not fetched, so frame-src does not apply);
 * - `style-src 'unsafe-inline'` is required: React `style={}` props, Tailwind runtime
 *   variables and Shiki token colors are inline styles. Inline styles cannot run script.
 */
export function buildAppCsp(options: AppCspOptions): string {
  const servers = connectSourcesFor(options.apiBaseUrls);
  const serverHttpOrigins = servers.filter((s) => s.startsWith("http"));
  const connect = new Set<string>(["'self'", ...servers]);
  const script = new Set<string>(["'self'"]);
  if (options.devServerUrl) {
    try {
      const dev = new URL(options.devServerUrl);
      connect.add(dev.origin);
      connect.add(`ws://${dev.host}`);
      script.add(dev.origin);
      // `electron-vite dev` only: the React Fast Refresh preamble is an inline module script.
      script.add("'unsafe-inline'");
    } catch {
      // Ignore a malformed dev URL; the policy stays strict.
    }
  }
  const directives: Array<[string, string[]]> = [
    ["default-src", ["'self'"]],
    ["script-src", [...script]],
    ["style-src", ["'self'", "'unsafe-inline'"]],
    ["img-src", ["'self'", "data:", "blob:", "https:", ...serverHttpOrigins]],
    ["font-src", ["'self'", "data:"]],
    ["media-src", ["'self'", "data:", "blob:", ...serverHttpOrigins]],
    ["connect-src", [...connect]],
    ["worker-src", ["'self'", "blob:"]],
    ["frame-src", ["'none'"]],
    ["child-src", ["'none'"]],
    ["object-src", ["'none'"]],
    ["base-uri", ["'none'"]],
    ["form-action", ["'none'"]],
    ["frame-ancestors", ["'none'"]],
  ];
  return directives.map(([name, values]) => `${name} ${values.join(" ")}`).join("; ");
}

/**
 * Whether `frameUrl` is the app renderer document. Packaged builds load one file
 * (`.../out/renderer/index.html`); dev loads the Vite server origin. A frame that navigated to
 * anything else (an agent page, a data: URL) is not trusted, even inside the main window.
 */
export function isAppRendererUrl(frameUrl: string | undefined | null, entry: AppRendererEntry): boolean {
  if (!frameUrl) return false;
  let frame: URL;
  let app: URL;
  try {
    frame = new URL(frameUrl);
    app = new URL(entry.url);
  } catch {
    return false;
  }
  if (app.protocol === "file:") {
    return frame.protocol === "file:" && frame.host === app.host && frame.pathname === app.pathname;
  }
  return frame.origin === app.origin;
}

/** Minimal view of an IPC sender frame (Electron's WebFrameMain), so the check is testable. */
export interface SenderFrameLike {
  url: string;
  /** null for a top-level frame. */
  parent: unknown;
  detached?: boolean;
}

/** Minimal view of an IPC event, so the check is testable. */
export interface IpcEventLike {
  sender: { id: number; isDestroyed?: () => boolean };
  senderFrame: SenderFrameLike | null | undefined;
}

/**
 * An IPC message is trusted when it comes from the top-level frame of an app window (one of
 * `appWebContentsIds`) whose document is the app renderer. Browser tabs (WebContentsViews in
 * their own session), subframes and documents that navigated away are refused.
 */
export function isTrustedAppFrame(
  event: IpcEventLike,
  appWebContentsIds: ReadonlySet<number>,
  entry: AppRendererEntry,
): boolean {
  if (!event || !event.sender) return false;
  if (event.sender.isDestroyed?.()) return false;
  if (!appWebContentsIds.has(event.sender.id)) return false;
  const frame = event.senderFrame;
  if (!frame || frame.detached) return false;
  if (frame.parent !== null && frame.parent !== undefined) return false;
  return isAppRendererUrl(frame.url, entry);
}

/** Whether `raw` (http(s)/ws(s) URL) points at the same host and port as one of `allowed`. */
export function isSameServer(raw: string, allowed: readonly string[]): boolean {
  const key = (value: string): string | null => {
    try {
      const u = new URL(value.trim());
      const secure = u.protocol === "https:" || u.protocol === "wss:";
      if (!secure && u.protocol !== "http:" && u.protocol !== "ws:") return null;
      const port = u.port || (secure ? "443" : "80");
      return `${secure ? "s" : "p"}|${u.hostname.toLowerCase()}|${port}`;
    } catch {
      return null;
    }
  };
  const target = key(raw);
  return target !== null && allowed.some((a) => key(a) === target);
}

export type Ton618DeepLink = {
  kind: "auth-callback";
  code: string;
  nonce: string;
};

const DEEP_LINK_MAX_LENGTH = 2048;
const DEEP_LINK_TOKEN_RE = /^[A-Za-z0-9_-]{8,256}$/;

/**
 * Strictly parse a `<protocol>://` URL handed over by the OS (open-url / argv). Only
 * `<protocol>://auth/callback?code=<token>&nonce=<token>` matching the build profile's scheme is
 * accepted: no credentials, port, fragment, extra path, extra or repeated query parameters, or odd
 * characters. When `protocol` is null/empty/invalid, every URL is rejected.
 */
export function parseTon618DeepLink(
  raw: unknown,
  protocol: string | null = DESKTOP_PROFILE.protocol,
): Ton618DeepLink | null {
  const scheme = normalizeDesktopProtocol(protocol);
  if (!scheme || typeof raw !== "string") return null;
  const input = raw;
  if (!input || input.length > DEEP_LINK_MAX_LENGTH) return null;
  // Control characters and whitespace never appear in a real callback (checked before any trim).
  if (/[\u0000- \u007f]/.test(input)) return null;
  const prefix = `${scheme}://`;
  if (input.slice(0, prefix.length).toLowerCase() !== prefix) return null;
  let url: URL;
  try {
    url = new URL(input);
  } catch {
    return null;
  }
  if (url.protocol !== `${scheme}:`) return null;
  if (url.username || url.password || url.port || url.hash) return null;
  if (url.hostname.toLowerCase() !== "auth") return null;
  if (url.pathname !== "/callback" && url.pathname !== "/callback/") return null;
  const keys = [...url.searchParams.keys()];
  if (keys.length !== 2 || new Set(keys).size !== 2) return null;
  const code = url.searchParams.get("code");
  const nonce = url.searchParams.get("nonce");
  if (!code || !nonce) return null;
  if (!DEEP_LINK_TOKEN_RE.test(code) || !DEEP_LINK_TOKEN_RE.test(nonce)) return null;
  return { kind: "auth-callback", code, nonce };
}

/**
 * Parse a callback URL returned directly to the app's own sign-in page (completeInAppSignIn).
 * When the profile has a protocol, the URL must match it exactly. When the profile has no OS
 * protocol (`null`, TON-190 in-app-only builds), any safe custom scheme with the exact
 * `//auth/callback?code=...&nonce=...` shape is accepted.
 */
export function parseInAppAuthCallback(
  raw: unknown,
  protocol: string | null = DESKTOP_PROFILE.protocol,
): Ton618DeepLink | null {
  if (protocol !== null) return parseTon618DeepLink(raw, protocol);
  if (typeof raw !== "string") return null;
  const sep = raw.indexOf("://");
  if (sep <= 0) return null;
  const scheme = normalizeDesktopProtocol(raw.slice(0, sep));
  if (!scheme) return null;
  return parseTon618DeepLink(raw, scheme);
}

/** First argv entry that is a `<protocol>://` URL (Windows/Linux pass deep links in argv). */
export function findDeepLinkArg(
  argv: readonly unknown[],
  protocol: string | null = DESKTOP_PROFILE.protocol,
): string | null {
  const scheme = normalizeDesktopProtocol(protocol);
  if (!scheme) return null;
  const prefix = `${scheme}://`;
  for (const arg of argv) {
    if (typeof arg === "string" && arg.slice(0, prefix.length).toLowerCase() === prefix) {
      return arg;
    }
  }
  return null;
}
