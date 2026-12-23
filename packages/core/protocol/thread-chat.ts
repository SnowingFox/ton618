import type { MessageSource, TurnAttachment } from "./targets";

/** One message of a conversation, without the work between (`ton threads chat`, TON-428). */
export interface ChatMessage {
  /** The turn id, plus `/<steer id>` for a message that came while it ran, or `/answer`. */
  ref: string;
  turnId: string;
  turnIndex: number;
  from: "person" | "thread" | "system" | "self";
  source?: MessageSource;
  text: string;
  attachments?: TurnAttachment[];
  at?: string;
}

export interface ThreadChat {
  threadId: string;
  threadCode?: string;
  title?: string;
  isCaptain?: boolean;
  /** Oldest first. */
  messages: ChatMessage[];
  /** Ask for older messages with this turn number; absent at the start. */
  before?: number;
}
