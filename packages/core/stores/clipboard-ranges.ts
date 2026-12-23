import type { TurnAttachment } from "../protocol/targets";
import { movePasted, NO_PASTED, type PastedPart } from "./pasted-parts";

// The server may strip surrounding whitespace on a steer. Bind the ranges to the
// trimmed message, so changed, stale or malformed metadata leaves all text visible.
function messageStamp(text: string): string {
  let hash = 0;
  for (let i = 0; i < text.length; i++) hash = (Math.imul(hash, 31) + text.charCodeAt(i)) | 0;
  return `${text.length}:${hash}`;
}

/** One display-only attachment travels with the turn and its events. No pasted bytes are copied. */
export function withClipboardRanges(
  text: string,
  parts: readonly PastedPart[] | undefined,
  attachments: readonly TurnAttachment[] = [],
): TurnAttachment[] {
  const visible = attachments.filter((a) => a.kind !== "clipboard");
  if (!parts?.length) return visible;
  const offset = text.length - text.trimStart().length;
  const ranges = parts.filter((p) => !p.lost).map((p) => [p.start - offset, p.length]);
  if (ranges.length)
    visible.push({
      id: `clipboard:${parts[0]!.id}`,
      kind: "clipboard",
      name: "Clipboard",
      ref: JSON.stringify({ stamp: messageStamp(text.trim()), ranges }),
    });
  return visible;
}

export function clipboardRanges(
  text: string,
  attachments?: readonly TurnAttachment[],
): readonly PastedPart[] {
  const marker = attachments?.find((a) => a.kind === "clipboard");
  if (!marker?.ref) return NO_PASTED;
  try {
    const { stamp, ranges } = JSON.parse(marker.ref);
    if (!Array.isArray(ranges) || stamp !== messageStamp(text.trim())) return NO_PASTED;
    const offset = text.length - text.trimStart().length;
    const parts: PastedPart[] = [];
    let end = 0;
    for (const range of ranges) {
      if (!Array.isArray(range) || !Number.isSafeInteger(range[0]) || !Number.isSafeInteger(range[1]))
        return NO_PASTED;
      const from = offset + range[0];
      const start = Math.max(0, from);
      if (start < end || (from < 0 && offset !== 0)) return NO_PASTED;
      end = Math.min(text.length, from + range[1]);
      if (end <= start || (from + range[1] > text.length && text.trimEnd() !== text)) return NO_PASTED;
      parts.push({ id: `${marker.id}:${parts.length}`, start, length: end - start });
    }
    return parts;
  } catch {
    return NO_PASTED;
  }
}

/** Editing surrounding prose preserves a paste. Editing the paste itself makes that text explicit. */
export function editedClipboardRanges(before: string, after: string, attachments: TurnAttachment[]) {
  const pasted = clipboardRanges(before, attachments);
  const moved = movePasted({ text: before, pasted }, after).filter((part) => {
    const prior = pasted.find((p) => p.id === part.id);
    return (
      prior &&
      before.slice(prior.start, prior.start + prior.length) ===
        after.slice(part.start, part.start + part.length)
    );
  });
  return withClipboardRanges(after, moved, attachments);
}
