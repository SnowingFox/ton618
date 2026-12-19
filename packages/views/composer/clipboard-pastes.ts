import { newId, type ClipboardPaste } from "@ton618/core";
import { formatFileSize } from "./attachments";

/** Minimum line count that collapses a plain-text paste into a Clipboard chip. */
export const LARGE_PASTE_MIN_LINES = 5;
/** Minimum character length that collapses even a 1-line minified paste (HTML/JSON/logs). */
export const LARGE_PASTE_MIN_CHARS = 500;
/** Character cap for the inline popover preview (full text is always expanded & sent). */
export const CLIPBOARD_PREVIEW_CHAR_LIMIT = 12_000;
/** Window after Cmd/Ctrl+Shift+V during which the next paste stays inline as raw text. */
export const RAW_PASTE_SHORTCUT_WINDOW_MS = 750;

const utf8Encoder = typeof TextEncoder !== "undefined" ? new TextEncoder() : null;

/** Normalize Windows/classic-Mac line endings to LF, matching native `<textarea>` paste behavior. */
export function normalizePastedText(text: string): string {
  return text.replace(/\r\n?/g, "\n");
}

/**
 * Count logical lines in a pasted snippet. A single trailing newline (added when copying whole
 * lines from editors or terminals) does not add an extra line, so a single minified line with a
 * trailing `\n` still reports `1`.
 */
export function countPasteLines(text: string): number {
  if (!text) return 0;
  const normalized = normalizePastedText(text);
  const effective = normalized.endsWith("\n") ? normalized.slice(0, -1) : normalized;
  if (!effective) return 1;
  let lines = 1;
  for (let i = 0; i < effective.length; i += 1) {
    if (effective.charCodeAt(i) === 10) lines += 1;
  }
  return lines;
}

/** Measure exact UTF-8 byte length of a pasted string. */
export function measureUtf8Bytes(text: string): number {
  if (!text) return 0;
  if (utf8Encoder) return utf8Encoder.encode(text).byteLength;
  return text.length;
}

/**
 * Return true when pasted plain text is large enough to collapse into a compact `Clipboard` chip:
 * either `>= 5` lines or `>= 500` characters (including 1 giant minified line). Whitespace-only
 * pastes never collapse.
 */
export function shouldCollapsePastedText(text: string): boolean {
  if (!text) return false;
  const normalized = normalizePastedText(text);
  if (!normalized.trim()) return false;
  return (
    normalized.length >= LARGE_PASTE_MIN_CHARS ||
    countPasteLines(normalized) >= LARGE_PASTE_MIN_LINES
  );
}

/** Build a `ClipboardPaste` snapshot preserving the full normalized text verbatim. */
export function createClipboardPaste(text: string): ClipboardPaste {
  const normalized = normalizePastedText(text);
  return {
    id: `clip-${newId()}`,
    text: normalized,
    lineCount: Math.max(1, countPasteLines(normalized)),
    charCount: normalized.length,
    byteSize: measureUtf8Bytes(normalized),
  };
}

/** Compact chip label matching `Clipboard (1 line)` / `Clipboard (48 lines)`. */
export function formatClipboardChipLabel(paste: Pick<ClipboardPaste, "lineCount">): string {
  return paste.lineCount === 1
    ? "Clipboard (1 line)"
    : `Clipboard (${paste.lineCount.toLocaleString("en-US")} lines)`;
}

/** Compact size string: KB/MB when >= 1 KB, otherwise character count. */
export function formatClipboardSize(paste: Pick<ClipboardPaste, "charCount" | "byteSize">): string {
  if (paste.byteSize >= 1024) {
    return formatFileSize(paste.byteSize);
  }
  return `${paste.charCount.toLocaleString("en-US")} ${paste.charCount === 1 ? "char" : "chars"}`;
}

/** Popover header metadata: e.g. `1 line · 18.4 KB` or `48 lines · 2.4 KB`. */
export function formatClipboardMeta(
  paste: Pick<ClipboardPaste, "lineCount" | "charCount" | "byteSize">,
): string {
  const lines =
    paste.lineCount === 1
      ? "1 line"
      : `${paste.lineCount.toLocaleString("en-US")} lines`;
  return `${lines} · ${formatClipboardSize(paste)}`;
}

/** Tooltip text on hover over a clipboard chip. */
export function formatClipboardTooltip(
  paste: Pick<ClipboardPaste, "lineCount" | "charCount" | "byteSize">,
): string {
  return `${formatClipboardChipLabel(paste)} · ${formatClipboardSize(paste)} · Click to preview`;
}

/** Bound the preview text rendered inside the popover DOM without altering the stored text. */
export function sliceClipboardPreview(
  text: string,
  limit = CLIPBOARD_PREVIEW_CHAR_LIMIT,
): { text: string; truncated: boolean } {
  if (text.length <= limit) return { text, truncated: false };
  return { text: text.slice(0, limit), truncated: true };
}

/**
 * Serialize typed prompt text together with collapsed clipboard chips in insertion order.
 * Preserves every pasted snippet verbatim (no trimming of leading indentation, no truncation).
 */
export function serializeComposerTextWithPastes(
  text: string,
  pastes: readonly ClipboardPaste[],
): string {
  if (pastes.length === 0) return text;
  const pastedBlock = pastes.map((p) => p.text).join("\n\n");
  if (!text.trim()) return pastedBlock;
  return `${text}\n\n${pastedBlock}`;
}

/**
 * Expand a collapsed clipboard snippet back into the textarea at the current selection/caret,
 * inserting minimal newline boundaries only when adjacent to non-whitespace text.
 */
export function expandClipboardPasteIntoText(
  currentValue: string,
  pasteText: string,
  selection?: { start: number; end: number },
): { nextValue: string; nextCaret: number } {
  const start = selection
    ? Math.max(0, Math.min(selection.start, currentValue.length))
    : currentValue.length;
  const end = selection
    ? Math.max(start, Math.min(selection.end, currentValue.length))
    : start;
  const before = currentValue.slice(0, start);
  const after = currentValue.slice(end);
  const leadSep = before.length > 0 && !/\s$/.test(before) ? "\n" : "";
  const trailSep = after.length > 0 && !/^\s/.test(after) ? "\n" : "";
  const nextValue = `${before}${leadSep}${pasteText}${trailSep}${after}`;
  const nextCaret = before.length + leadSep.length + pasteText.length;
  return { nextValue, nextCaret };
}

/** Detect `Cmd/Ctrl+Shift+V` (including macOS `Cmd+Option+Shift+V` where `key` is `◊`). */
export function isRawPasteShortcut(event: {
  key: string;
  code?: string;
  metaKey: boolean;
  ctrlKey: boolean;
  shiftKey: boolean;
  altKey?: boolean;
}): boolean {
  if (!event.shiftKey || !(event.metaKey || event.ctrlKey)) return false;
  if (event.key.toLowerCase() === "v") return true;
  return Boolean(event.altKey) && event.code === "KeyV";
}

function basenameFromLocalFileLine(line: string): string | null {
  const trimmed = line.trim();
  if (!trimmed) return null;
  let pathPart: string;
  if (/^file:\/\//i.test(trimmed)) {
    pathPart = trimmed.replace(/^file:\/\//i, "");
    try {
      pathPart = decodeURIComponent(pathPart);
    } catch {
      return null;
    }
  } else if (/^\/[^/\0]/.test(trimmed) || /^~[\\/]/.test(trimmed)) {
    // POSIX absolute or home-relative path (no scheme).
    pathPart = trimmed;
  } else if (/^[a-zA-Z]:[\\/]/.test(trimmed) || /^\\\\[^\\]+\\/.test(trimmed)) {
    // Windows drive path (`C:\...`) or UNC share (`\\host\...`).
    pathPart = trimmed;
  } else {
    return null;
  }
  const stripped = pathPart.replace(/[\\/]+$/, "");
  const parts = stripped.split(/[\\/]/);
  return parts[parts.length - 1] || null;
}

/**
 * True when `plainText` is just the OS-synthesized list of pasted filenames or local file paths
 * (e.g. copying files in macOS Finder puts basenames, while Linux/Windows file managers put
 * local paths or `file://` URIs into `text/plain`). Never matches URLs (`https://...`) or prose.
 */
export function isOnlyPastedFileNames(
  plainText: string,
  files: readonly Pick<File, "name">[],
): boolean {
  if (files.length === 0 || !plainText.trim()) return false;
  const names = new Set(files.map((f) => f.name.trim()).filter(Boolean));
  if (names.size === 0) return false;
  const lines = normalizePastedText(plainText)
    .split("\n")
    .map((line) => line.trim())
    .filter(Boolean);
  if (lines.length === 0 || lines.length > files.length) return false;
  return lines.every((line) => {
    if (names.has(line)) return true;
    const base = basenameFromLocalFileLine(line);
    return base !== null && names.has(base);
  });
}
