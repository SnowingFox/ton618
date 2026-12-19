/**
 * URL handling for the desktop browser: turns address-bar / CLI input into a URL and
 * decides which schemes a tab may load. Pure (no Electron) so it is unit-tested.
 *
 * Agents on any execution target can drive this browser through the server, so local
 * files (`file://`) and browser internals (`chrome://`, `devtools://`, `javascript:`)
 * are refused unless GALAXIA_BROWSER_ALLOW_FILE=1 allows `file://`.
 */

const LOCAL_HOST_RE = /^(localhost|127(?:\.\d{1,3}){3}|0\.0\.0\.0|\[::1\]|[\w-]+\.local|[\w-]+\.localhost)$/i;
const HOST_PORT_RE = /^([\w.-]+|\[[0-9a-f:]+\]):\d{1,5}(?:[/?#].*)?$/i;
const SCHEME_RE = /^([a-z][a-z0-9+.-]*):/i;
const SEARCH_URL = "https://duckduckgo.com/?q=";

export class BrowserUrlError extends Error {
  readonly code = "invalid_args";
}

export interface UrlPolicy {
  allowFile?: boolean;
}

function hostOf(input: string): string {
  return input.split(/[/?#]/, 1)[0]!.replace(/:\d+$/, "");
}

function looksLikeHost(input: string): boolean {
  if (/\s/.test(input)) return false;
  const host = hostOf(input);
  if (LOCAL_HOST_RE.test(host)) return true;
  // A dot with a plausible TLD (`example.com`, `docs.rs/x`), or an IPv4 address.
  return /^[\w-]+(\.[\w-]+)*\.[a-z]{2,}$/i.test(host) || /^\d{1,3}(\.\d{1,3}){3}$/.test(host);
}

/**
 * Normalize user input into a loadable URL:
 * - empty -> `about:blank`
 * - `localhost:3000/x`, `127.0.0.1:8080` -> `http://...`; `example.com` -> `https://example.com`
 * - anything else without a scheme -> a web search
 * Throws BrowserUrlError for refused schemes.
 */
export function normalizeBrowserUrl(raw: unknown, policy: UrlPolicy = {}): string {
  const input = typeof raw === "string" ? raw.trim() : raw == null ? "" : String(raw).trim();
  if (!input) return "about:blank";

  let candidate: string;
  if (HOST_PORT_RE.test(input) && !/^[a-z][a-z0-9+.-]*:\/\//i.test(input)) {
    const local = LOCAL_HOST_RE.test(hostOf(input)) || /^\d/.test(input);
    candidate = `${local ? "http" : "https"}://${input}`;
  } else if (SCHEME_RE.test(input)) {
    candidate = input;
  } else if (looksLikeHost(input)) {
    candidate = `${LOCAL_HOST_RE.test(hostOf(input)) ? "http" : "https"}://${input}`;
  } else {
    candidate = `${SEARCH_URL}${encodeURIComponent(input)}`;
  }

  let parsed: URL;
  try {
    parsed = new URL(candidate);
  } catch {
    throw new BrowserUrlError(`not a valid URL: ${input}`);
  }
  if (!isAllowedUrl(parsed.href, policy)) {
    throw new BrowserUrlError(
      parsed.protocol === "file:"
        ? "file:// URLs are disabled for the galaxia browser (set GALAXIA_BROWSER_ALLOW_FILE=1 in the desktop app's environment to allow them)"
        : `the galaxia browser does not open ${parsed.protocol} URLs`,
    );
  }
  return parsed.href;
}

/** Whether a tab may load `url` (also used to block in-page navigations). */
export function isAllowedUrl(url: string, policy: UrlPolicy = {}): boolean {
  let parsed: URL;
  try {
    parsed = new URL(url);
  } catch {
    return false;
  }
  switch (parsed.protocol) {
    case "http:":
    case "https:":
    case "data:":
    case "blob:":
      return true;
    case "about:":
      return parsed.href === "about:blank" || parsed.href === "about:srcdoc";
    case "file:":
      return policy.allowFile === true;
    default:
      return false;
  }
}
