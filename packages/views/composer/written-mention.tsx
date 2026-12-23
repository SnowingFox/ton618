import * as React from "react";
import type { TurnAttachment } from "@ton618/core";
import { MentionChip } from "./mention-chip";
import { mentionWireToken } from "./mention-tokens";

const MessageAttachments = React.createContext<readonly TurnAttachment[] | undefined>(undefined);

/** The attachments of the message whose Markdown is inside: they say who and what its mentions are. */
export function MessageAttachmentsProvider({ attachments, children }: {
  attachments?: readonly TurnAttachment[];
  children: React.ReactNode;
}): React.JSX.Element {
  return <MessageAttachments.Provider value={attachments}>{children}</MessageAttachments.Provider>;
}

/** A mention in Markdown, `@person:ada` as the message holds it. */
export function WrittenMention({ text }: { text: string }): React.JSX.Element {
  const attachments = React.useContext(MessageAttachments);
  const attachment = attachments?.find((a) => `@${mentionWireToken(a)}` === text);
  return <MentionChip text={text} kind={/^@(\w+):/.exec(text)?.[1] ?? ""} attachment={attachment} />;
}
