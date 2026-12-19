/**
 * Security policy for the desktop app (TON-115). Pure functions, no Electron imports, so
 * they are unit-tested under `bun test`.
 *
 * - `buildAppCsp`: the Content-Security-Policy for the app renderer. The built-in browser
 *   tabs live in a separate session (`persist:ton618-browser`) and never get this header.
 * - `isTrustedAppFrame`: whether an IPC message came from the app renderer's own main frame
 *   (not a browser tab, a subframe, a popup or a page that navigated away).
 * - `parseGalaxiaDeepLink`: strict parsing of `galaxia://` URLs from the OS (the pre-rename
 *   `ton618://` scheme is accepted too for this release, TON-187).
 */

/** The app renderer's entry, as main loads it (file:// in packaged builds, Vite in dev). */
export interface AppRendererEntry {
  /** URL the main window loads: `file:///.../out/renderer/index.html` or `http://localhost:5179/`. */
  url: string;
}

/**
 * Origins the renderer must reach over HTTP/WS. The renderer talks to galaxia-server directly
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
  /** galaxia-server origins the renderer talks to (local and the configured remote). */
  apiBaseUrls: readonly string[];
  /** Vite dev server origin in `electron-vite dev` (adds HMR websocket and inline styles from HMR). */
  devServerUrl?: string;
}

/**
 * Strict CSP for the app renderer:
 * - scripts only from the app bundle (no inline, no eval);
 * - no plugins, no <base> hijack, no form posts, no framing of the app;
 * - network only to galaxia-server (local and the configured remote); images from the app,
 *   galaxia-server (attachments) and https (avatars from GitHub/Lark/Google);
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

export type GalaxiaDeepLink = {
  kind: "auth-callback";
  code: string;
  nonce: string;
};

const DEEP_LINK_MAX_LENGTH = 2048;
const DEEP_LINK_TOKEN_RE = /^[A-Za-z0-9_-]{8,256}$/;

/**
 * Strictly parse a `galaxia://` URL handed over by the OS (open-url / argv). Only
 * `galaxia://auth/callback?code=<token>&nonce=<token>` is accepted: no credentials, port,
 * fragment, extra path, extra or repeated query parameters, or odd characters. Anything else
 * returns null and is ignored.
 */
export const DEEP_LINK_SCHEMES = ["galaxia", "ton618"] as const;

/**
 * The URL schemes a build registers with the OS for its profile's `protocol` (TON-190): none
 * when the profile has no scheme (it signs in inside the app only), else that scheme, plus the
 * pre-rename `ton618` scheme when the build uses `galaxia` (TON-187, kept for this release).
 */
export function deepLinkSchemesFor(protocol: string | null | undefined): string[] {
  const scheme = protocol?.trim().toLowerCase();
  if (!scheme) return [];
  return scheme === "galaxia" ? ["galaxia", "ton618"] : [scheme];
}

/** Whether raw starts with a deep-link scheme this app handles (galaxia:// or legacy ton618://). */
export function isGalaxiaDeepLink(raw: unknown): raw is string {
  return typeof raw === "string" && /^(?:galaxia|ton618):\/\//i.test(raw);
}

export function parseGalaxiaDeepLink(raw: unknown): GalaxiaDeepLink | null {
  if (typeof raw !== "string") return null;
  const input = raw;
  if (!input || input.length > DEEP_LINK_MAX_LENGTH) return null;
  // Control characters and whitespace never appear in a real callback (checked before any trim).
  if (/[\u0000- \u007f]/.test(input)) return null;
  if (!isGalaxiaDeepLink(input)) return null;
  let url: URL;
  try {
    url = new URL(input);
  } catch {
    return null;
  }
  if (url.protocol !== "galaxia:" && url.protocol !== "ton618:") return null;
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

/** First argv entry that is a `galaxia://` (or legacy `ton618://`) URL (Windows/Linux pass deep links in argv). */
export function findDeepLinkArg(argv: readonly unknown[]): string | null {
  for (const arg of argv) {
    if (isGalaxiaDeepLink(arg)) {
      return arg;
    }
  }
  return null;
}
