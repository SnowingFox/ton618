const CONTROL_CHAR_RE = /[\u0000-\u001f\u007f]/;
const HTTP_SCHEME_PREFIX_RE = /^https?:\/\//i;

/**
 * Validates that `raw` is a syntactically valid absolute `http://` or `https://` URL
 * with a non-empty hostname and no embedded control characters. Rejects `javascript:`,
 * `data:`, `vbscript:`, `file:`, protocol-relative (`//`), and scheme-relative (`https:foo`)
 * URLs before they reach `<a href>` or `window.open`.
 */
export function safeHttpUrl(raw: string | null | undefined): string | null {
  if (typeof raw !== "string") return null;
  const trimmed = raw.trim();
  if (!trimmed || CONTROL_CHAR_RE.test(trimmed) || !HTTP_SCHEME_PREFIX_RE.test(trimmed)) {
    return null;
  }
  try {
    const parsed = new URL(trimmed);
    if (
      (parsed.protocol === "http:" || parsed.protocol === "https:") &&
      parsed.hostname.length > 0
    ) {
      return trimmed;
    }
    return null;
  } catch {
    return null;
  }
}
