import type { SteerBlock, TurnAttachment } from "@ton618/core";

/**
 * Who a steer is drawn as (TON-332). Ownership comes only from what the server stored, never
 * from the text: blocks folded from several senders before the fix have no record of where one
 * message ended, so they are shown whole in a neutral group instead of a guessed person bubble.
 *
 * - `person`: a person's bubble. `fromPerson` is set, or the block predates sender marks and is
 *   plain text (no inbound header anywhere).
 * - `inbound`: the quiet "Message from …" row. One message with a stored `source`.
 * - `group`: one visible neutral group ("Messages received together") with all its text and
 *   attachments. Folded blocks (several steer ids) and steers whose sender is unknown but whose
 *   text carries an inbound header (a peer dropped the source, or a pre-source crew message).
 */
export type SteerPresentation = "person" | "inbound" | "group";

/**
 * A header ton618 puts at the start of a message it delivers on someone's behalf. Mirrors the
 * server (threadMessageHeader, formatCrewWakeMessage, issue wakes, automations, flow_idle,
 * connectors/format.go, outcome decisions). Used only to decide that a sender-less steer is NOT
 * safely a person's; it never assigns a sender.
 */
const INBOUND_HEADER_RE =
  /^\[(?:message from [^\s\]]+[^\n]*\]|crew update\]|issue (?:comment|answer)\]|automation(?: failed)?\]|outcome(?: check)?\]|wake-up\]|flow stale\]|via [^\n]*· conversation [^\n]*\])/;

/** True when any blank-line paragraph of `text` starts with an inbound message header. */
export function containsInboundHeader(text: string): boolean {
  return (text ?? "")
    .trim()
    .split(/\n{2,}/)
    .some((p) => INBOUND_HEADER_RE.test(p.replace(/^\s+/, "")));
}

type SteerSenderFields = Pick<SteerBlock, "source" | "fromPerson" | "mergedSteerIds" | "text" | "steerText">;

/** How to draw one steer block. The only hard rule: a stored person sender is never collapsed. */
export function steerPresentation(steer: SteerSenderFields): SteerPresentation {
  if (steer.fromPerson && !steer.source) return "person";
  if ((steer.mergedSteerIds?.length ?? 0) > 1) return "group";
  if (steer.source) return "inbound";
  return containsInboundHeader(steer.steerText || steer.text || "") ? "group" : "person";
}

/** How to draw a text-only legacy steer (`turn.steers`, no block, no sender). */
export function legacySteerPresentation(text: string): Exclude<SteerPresentation, "inbound"> {
  return containsInboundHeader(text) ? "group" : "person";
}

/** The paragraphs a neutral group shows, in order (blank-line separated, as received). */
export function groupParagraphs(text: string): string[] {
  return (text ?? "")
    .trim()
    .split(/\n{2,}/)
    .map((p) => p.trim())
    .filter(Boolean);
}

/** Every attachment of a group, once each (by id, else by data URL / path). */
export function groupAttachments(attachments: readonly TurnAttachment[] | undefined): TurnAttachment[] {
  const seen = new Set<string>();
  const out: TurnAttachment[] = [];
  for (const a of attachments ?? []) {
    const key = a.id || a.blobId || a.dataUrl || a.drivePath || a.path || a.name;
    if (key && seen.has(key)) continue;
    if (key) seen.add(key);
    out.push(a);
  }
  return out;
}
