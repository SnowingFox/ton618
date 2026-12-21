import type { MessageSource, SteerBlock, TurnAttachment } from "@ton618/core";

/**
 * Coalesced steers (TON-332). Before the fix, Claude Code steers queued at the same time were
 * folded into one steer block: the owner's message, a crew thread's `[message from TH-n]`, a
 * `[crew update]` or a wake-up, joined with blank lines under ONE source (the last sender's) and
 * with every image on the block. The transcript drew that block as a one-line "Message from TH-n"
 * row, and the owner's text and images disappeared into its hover card.
 *
 * {@link splitCoalescedSteer} cuts such a block back into the messages it was made of, so old
 * transcripts heal on load: what a person wrote renders as their own bubble with the images, and
 * each inbound part keeps its quiet row. Blocks written by the fixed server are one message each
 * and come back unchanged.
 */

/**
 * A header ton618 puts at the start of a message it delivers on someone's behalf. Mirrors the
 * server: threadMessageHeader (handlers_turns.go), formatCrewWakeMessage / issue wakes
 * (bot_wake.go, issue_ask_wake.go), automations/service.go, flow_idle.go, connectors/format.go,
 * and steer_origin.go's inboundHeaderRE.
 */
const INBOUND_HEADER_RE =
  /^\[(?:message from [^\s\]]+[^\n]*\]|crew update\]|issue (?:comment|answer)\]|automation\] |outcome check\] |outcome\] |wake-up\] |flow stale\] |via [^\n]*· conversation [^\n]*\])/;

/** True when `text` starts with an inbound message header. */
export function startsWithInboundHeader(text: string): boolean {
  return INBOUND_HEADER_RE.test(text.replace(/^\s+/, ""));
}

/**
 * True when drawing `text` as the inbound message `source` describes would hide what a person
 * wrote: the text starts with a person's words and an inbound header only follows later.
 */
export function hidesPersonText(text: string, source: MessageSource | null | undefined): boolean {
  const raw = (text ?? "").trim();
  if (!source || !raw || startsWithInboundHeader(raw)) return false;
  return raw.split(/\n{2,}/).some(startsWithInboundHeader);
}

/** One message recovered from a (possibly coalesced) steer block. */
export interface SteerPart {
  /** Stable React key (`<blockId>:<index>`). */
  key: string;
  /** `person`: typed by a person (the owner or a member); `inbound`: delivered by ton618. */
  origin: "person" | "inbound";
  text: string;
  /** Inbound parts: the block's structured source, on the part it describes. */
  source?: MessageSource;
  /** A coalesced block's images and files go to the person's part. */
  attachments: TurnAttachment[];
}

type SteerSplitInput = Pick<SteerBlock, "id" | "text" | "steerText" | "source" | "attachments" | "mergedSteerIds">;

interface ParagraphGroup {
  origin: SteerPart["origin"];
  paragraphs: string[];
}

/**
 * The messages in `block`, oldest first. A block that is one message returns one part, as is;
 * only a folded block (several steer ids) or one whose source would hide a person's leading text
 * is split.
 */
export function splitCoalescedSteer(block: SteerSplitInput): SteerPart[] {
  const raw = (block.steerText || block.text || "").trim();
  const attachments = block.attachments ?? [];
  const folded = (block.mergedSteerIds?.length ?? 0) > 1;
  const groups = folded || hidesPersonText(raw, block.source) ? groupParagraphs(raw, block) : [];
  if (groups.length < 2) {
    const inbound = Boolean(block.source) || startsWithInboundHeader(raw);
    return [{ key: `${block.id}:0`, origin: inbound ? "inbound" : "person", text: raw, source: block.source, attachments }];
  }

  // The block's source names one inbound sender (the last one folded in): it goes to the part
  // whose header matches it, else to the last inbound part.
  const inboundIdx = groups.flatMap((g, i) => (g.origin === "inbound" ? [i] : []));
  const src = block.source;
  const sourceIdx = src
    ? (inboundIdx.find((i) => headerMatchesSource(groups[i]!.paragraphs[0]!, src)) ?? inboundIdx[inboundIdx.length - 1])
    : undefined;
  // Agents rarely attach images to `ton threads tell`; the owner's pasted screenshots are what
  // got swallowed, so the first person part carries them.
  const firstPerson = groups.findIndex((g) => g.origin === "person");
  const attachmentIdx = firstPerson >= 0 ? firstPerson : (sourceIdx ?? groups.length - 1);

  return groups.map((g, i) => ({
    key: `${block.id}:${i}`,
    origin: g.origin,
    text: g.paragraphs.join("\n\n").trim(),
    source: i === sourceIdx ? src : undefined,
    attachments: i === attachmentIdx ? attachments : [],
  }));
}

/**
 * Groups the blank-line paragraphs of a folded steer into messages. An inbound header opens an
 * inbound message. A crew update is one paragraph (header + `- TH-n …` lines), so plain text after
 * it is a person's; a thread message, comment or wake-up body may span blank lines, so plain text
 * after one stays in it, unless the folded block has more steers than the messages found, in which
 * case the trailing paragraph of the last such inbound message was a person's steer.
 */
function groupParagraphs(raw: string, block: SteerSplitInput): ParagraphGroup[] {
  const groups: ParagraphGroup[] = [];
  for (const paragraph of raw.split(/\n{2,}/)) {
    const last = groups[groups.length - 1];
    if (startsWithInboundHeader(paragraph)) groups.push({ origin: "inbound", paragraphs: [paragraph] });
    else if (last && (last.origin === "person" || !isCrewUpdate(last))) last.paragraphs.push(paragraph);
    else groups.push({ origin: "person", paragraphs: [paragraph] });
  }
  const steers = block.mergedSteerIds?.length ?? 0;
  const inbound = groups.filter((g) => g.origin === "inbound").length;
  const personParagraphs = groups.reduce((n, g) => n + (g.origin === "person" ? g.paragraphs.length : 0), 0);
  let hidden = steers - inbound - personParagraphs;
  for (let i = groups.length - 1; i >= 0 && hidden > 0; i--) {
    const g = groups[i]!;
    while (hidden > 0 && g.origin === "inbound" && !isCrewUpdate(g) && g.paragraphs.length > 1) {
      const paragraph = g.paragraphs.pop()!;
      const next = groups[i + 1];
      if (next?.origin === "person") next.paragraphs.unshift(paragraph);
      else groups.splice(i + 1, 0, { origin: "person", paragraphs: [paragraph] });
      hidden--;
    }
  }
  return groups;
}

function isCrewUpdate(group: ParagraphGroup): boolean {
  return group.origin === "inbound" && group.paragraphs[0]!.replace(/^\s+/, "").startsWith("[crew update]");
}

function headerMatchesSource(header: string, source: MessageSource): boolean {
  const h = header.replace(/^\s+/, "");
  switch (source.kind) {
    case "thread":
      return Boolean(source.threadCode) && h.startsWith(`[message from ${source.threadCode}`);
    case "crew_update":
      return h.startsWith("[crew update]");
    case "issue_comment":
      return h.startsWith("[issue ");
    case "timer":
      return h.startsWith("[wake-up]");
    case "automation":
      return h.startsWith("[automation]");
    case "outcome":
      return h.startsWith("[outcome");
    case "flow":
      return h.startsWith("[flow stale]");
    case "connector":
      return h.startsWith("[via ");
    default:
      return false;
  }
}
