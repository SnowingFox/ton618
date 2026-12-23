import * as React from "react";
import { CornerDownRight, Lock } from "lucide-react";
import { crewReplyStatus, useCrewReply, type TurnAttachment } from "@ton618/core";
import { Skeleton, StreamingMarkdown } from "@ton618/ui";
import { firstLine, type CrewReplyEntry } from "./crew-update-model";
import { resolveInboundMessage } from "./inbound-message-model";
import { MessageAttachmentsProvider } from "../composer/written-mention";
import { AttachmentThumbnails } from "./turn-attachments";

/** A reply's text, only for a server record (fallback replies have no text by rule, M6). */
function useCrewReplyText(captainId: string, reply: CrewReplyEntry | undefined, enabled: boolean) {
  return useCrewReply(captainId, reply?.threadId, reply?.callId, enabled);
}

/** The reply's body: the agent-facing `[message from …]` envelope stripped, like the crew page. */
function replyBody(text: string | undefined): string {
  if (!text) return "";
  const inbound = resolveInboundMessage(text, { kind: "thread" });
  return (inbound?.body ?? text).trim();
}

const VIA_LEAD: Record<string, string> = { tell: "To", answer: "Answered", approve: "Approval for", plan: "Plan for" };

/** One reply under a request in the expanded line: "↳ To TH-7 …" and its text when readable. */
export function CrewReplyRow({
  captainId,
  reply,
  chip,
}: {
  captainId: string;
  reply: CrewReplyEntry;
  chip: React.ReactNode;
}): React.JSX.Element {
  const q = useCrewReplyText(captainId, reply, true);
  const body = replyBody(q.data?.text);
  const attachments: TurnAttachment[] = q.data?.attachments ?? [];
  return (
    <div data-slot="crew-update-reply" className="flex min-w-0 flex-col gap-0.5">
      <div className="flex min-w-0 items-center gap-1 text-micro text-muted-foreground-3">
        <CornerDownRight className="size-3 shrink-0" aria-hidden="true" />
        <span className="shrink-0">{VIA_LEAD[reply.via] ?? "To"}</span>
        {chip}
      </div>
      {reply.callId && reply.via === "tell" && (
        <div className="ml-4 min-w-0">
          {q.isLoading ? (
            <Skeleton className="h-8 w-2/3 rounded-xl" />
          ) : crewReplyStatus(q.data) === "pending" || (q.isError && !q.data) ? (
            <p data-slot="crew-update-reply-pending" className="text-[12px] text-muted-foreground-3">
              Waiting for the crew thread to take it
            </p>
          ) : crewReplyStatus(q.data) === "cancelled" ? (
            <p data-slot="crew-update-reply-cancelled" className="text-[12px] text-muted-foreground-3">
              Not delivered (withdrawn before the crew took it)
            </p>
          ) : q.data?.private ? (
            <p data-slot="crew-update-reply-private" className="inline-flex items-center gap-1 text-[12px] text-muted-foreground-3">
              <Lock className="size-3" aria-hidden="true" />
              Reply sent to a private thread
            </p>
          ) : body || attachments.length > 0 ? (
            <div className="flex min-w-0 flex-col gap-1.5 rounded-xl rounded-tl-md bg-secondary/60 px-2.5 py-1.5">
              {attachments.length > 0 && <AttachmentThumbnails attachments={attachments} />}
              {body && (
                <MessageAttachmentsProvider attachments={attachments}>
                  <StreamingMarkdown
                    content={body}
                    isStreaming={false}
                    className="text-[12.5px] leading-[1.55] text-foreground/90 [&_p]:leading-[1.55]"
                  />
                </MessageAttachmentsProvider>
              )}
            </div>
          ) : null}
        </div>
      )}
    </div>
  );
}

/** The collapsed line's one-line preview of the captain's last reply (only when readable). */
export function CrewReplyPreview({
  captainId,
  captainName,
  reply,
}: {
  captainId: string;
  captainName: string;
  reply: CrewReplyEntry | undefined;
}): React.JSX.Element | null {
  const q = useCrewReplyText(captainId, reply, reply?.via === "tell");
  if (!reply || reply.via !== "tell" || !reply.callId) return null;
  if (q.isLoading) return <Skeleton className="h-4 w-1/2 rounded-sm" />;
  if (q.data?.private) {
    return (
      <p data-slot="crew-update-preview" className="min-w-0 truncate text-[12px] text-muted-foreground-3">
        <span className="text-muted-foreground-2">{captainName}:</span> Reply sent to a private thread
      </p>
    );
  }
  if (crewReplyStatus(q.data) !== "delivered") return null;
  const line = firstLine(replyBody(q.data?.text));
  if (!line) return null;
  return (
    <p data-slot="crew-update-preview" className="min-w-0 truncate text-[12px] text-muted-foreground-3">
      <span className="text-muted-foreground-2">{captainName}:</span> {line}
    </p>
  );
}
