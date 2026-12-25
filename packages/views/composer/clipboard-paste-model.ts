import { extractClipboardFiles, formatFileSize } from "./attachments";
import { commandEnd } from "./composer-logic";
import { MENTION_ICON_SLOT } from "./mention-tokens";

/** A paste goes into the text box as text. Only one this long becomes a chip (TON-220, TON-494). */
export const LARGE_PASTE_LINES = 40;
export const LARGE_PASTE_CHARS = 4000;

/** Lines in a paste. The newline that ends the last line does not start another one. */
export function countPasteLines(text: string): number {
  let lines = 1;
  for (let i = text.indexOf("\n"); i !== -1 && i < text.length - 1; i = text.indexOf("\n", i + 1)) {
    lines += 1;
  }
  return lines;
}

export function isLargePaste(text: string): boolean {
  if (!text.trim()) return false;
  return text.length >= LARGE_PASTE_CHARS || countPasteLines(text) >= LARGE_PASTE_LINES;
}

/** Copied files often come with their names or paths as text. That is not a pasted text. */
function isListOfFileNames(text: string, files: readonly Pick<File, "name">[]): boolean {
  if (files.length === 0) return false;
  const lines = text.split("\n").map((line) => line.trim()).filter(Boolean);
  return lines.every((line) =>
    files.some(({ name }) => line === name || line.endsWith(`/${name}`) || line.endsWith(`\\${name}`)),
  );
}

/**
 * Text that only works in the text box: a prompt that opens with a command (`/plan …`), and text
 * copied from a composer with its @mention chips, which are drawn and sent from the box.
 */
function belongsInTextBox(text: string): boolean {
  return commandEnd(text) > 0 || text.includes(`@${MENTION_ICON_SLOT}`);
}

/** The text of a paste that should become a chip, with the line ends a text box would give it. */
export function largePasteText(clipboard: DataTransfer | null): string | undefined {
  const text = (clipboard?.getData("text/plain") ?? "").replace(/\r\n?/g, "\n");
  if (!isLargePaste(text) || belongsInTextBox(text)) return undefined;
  return isListOfFileNames(text, extractClipboardFiles(clipboard)) ? undefined : text;
}

/** Cmd/Ctrl+Shift+V (with Option too in the Mac app): paste as plain text, so nothing collapses. */
export function isPlainPasteKey(event: {
  key: string;
  code: string;
  metaKey: boolean;
  ctrlKey: boolean;
  shiftKey: boolean;
}): boolean {
  if (!event.shiftKey || !(event.metaKey || event.ctrlKey)) return false;
  if (event.key.toLowerCase() === "v") return true;
  // Option, or a Cyrillic or Greek layout, types another character on the V key. A Latin layout
  // that moves V (Dvorak) types an ASCII one there, and then this is a different shortcut.
  return event.code === "KeyV" && !/^[ -~]$/.test(event.key);
}

export function pasteLabel(text: string, number?: number): string {
  const lines = countPasteLines(text);
  const summary = `${lines.toLocaleString("en-US")} ${lines === 1 ? "line" : "lines"}`;
  return number ? `Clipboard ${number} · ${summary}` : `Clipboard (${summary})`;
}

export function pasteSizeLabel(text: string): string {
  return formatFileSize(new TextEncoder().encode(text).length);
}
