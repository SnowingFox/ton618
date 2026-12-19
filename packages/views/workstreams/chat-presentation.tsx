import * as React from "react";
import { X } from "lucide-react";
import {
  useAuthMe,
  useWithdrawQueuedMessage,
  type CaptainAvatar as CaptainAvatarValue,
  type QueuedMessage,
  type WorkstreamMember,
} from "@ton618/core";
import { LarkLogo, Tooltip, TooltipContent, TooltipTrigger, cn } from "@ton618/ui";
import { PersonAvatar } from "../automations/person-avatar";
import { CaptainAvatar } from "../captains/captain-avatar";
import { formatRelativeTimeAgo } from "../common/format";
import { groupQueued, messageOrigin, resolveChatPerson, stripConnectorMetadata, type ChatPerson } from "./workstream-model";

/**
 * Chat presentation (TON-228): the look of a workstream conversation. Every human message
 * carries its sender's avatar and name; the captain answers with its own avatar. People who are
 * not you sit on the left, you on the right, like a group chat.
 */

/** What a turn in chat presentation needs to know about the room. */
export interface ChatRoom {
  members: readonly WorkstreamMember[];
  viewerId?: string;
  captain: { id: string; name: string; avatar?: CaptainAvatarValue };
}

export const ChatRoomContext = React.createContext<ChatRoom | null>(null);

/** The chat room when the conversation is drawn as a chat (null = the transcript look). */
export function useChatRoom(): ChatRoom | null {
  return React.useContext(ChatRoomContext);
}

/** A person's 24px face for the chat column (picture or neutral glyph, never a letter tile). */
export function ChatPersonAvatar({ person, size = 24, className }: { person: ChatPerson; size?: number; className?: string }) {
  return <PersonAvatar url={person.avatarUrl} seed={person.userId || person.name} size={size} className={className} />;
}

/** Small origin mark beside a sender's name: "from Lark · Billing v2 room" (TON-229 seam). */
export function MessageOriginMark({ via, where }: { via: "lark" | "slack" | ""; where?: string }) {
  if (!via) return null;
  const label = via === "lark" ? "Lark" : "Slack";
  return (
    <span data-slot="message-origin" className="inline-flex min-w-0 items-center gap-1 text-micro text-muted-foreground-3">
      {via === "lark" ? <LarkLogo className="size-3 shrink-0" aria-hidden="true" /> : null}
      <span className="truncate">
        from {label}
        {where ? ` · ${where}` : ""}
      </span>
    </span>
  );
}

/** The name line above a chat message: name, origin mark, time (on hover). */
function SenderLine({
  person,
  origin,
  timestamp,
  align,
}: {
  person: ChatPerson;
  origin?: { via: "lark" | "slack" | ""; where?: string };
  timestamp?: string;
  align: "start" | "end";
}) {
  return (
    <div
      data-slot="chat-sender"
      className={cn(
        "flex h-5 min-w-0 items-center gap-1.5 px-1 text-micro",
        align === "end" ? "flex-row-reverse" : "flex-row",
      )}
    >
      <span className="min-w-0 truncate font-medium text-muted-foreground-1">{person.isYou ? "You" : person.name}</span>
      {origin && <MessageOriginMark via={origin.via} where={origin.where} />}
      {timestamp && (
        <span className="shrink-0 text-muted-foreground-3 tabular-nums opacity-0 transition-opacity duration-150 group-hover/chatmsg:opacity-100">
          {timestamp}
        </span>
      )}
    </div>
  );
}

/**
 * A human message in a chat: avatar column + name line + the bubble (children). Others on the
 * left, you on the right. `actions` sits under the bubble (copy, edit, rewind).
 */
export function ChatHumanMessage({
  person,
  origin,
  timestamp,
  children,
  actions,
}: {
  person: ChatPerson;
  origin?: { via: "lark" | "slack" | ""; where?: string };
  timestamp?: string;
  children: React.ReactNode;
  actions?: React.ReactNode;
}) {
  const mine = person.isYou;
  return (
    <div
      data-slot="chat-human-message"
      data-sender={person.userId || undefined}
      className={cn("group/chatmsg group/prompt flex min-w-0 items-start gap-2", mine ? "flex-row-reverse" : "flex-row")}
    >
      <ChatPersonAvatar person={person} size={26} className="mt-[22px]" />
      <div className={cn("flex min-w-0 max-w-[82%] flex-col", mine ? "items-end" : "items-start")}>
        <SenderLine person={person} origin={origin} timestamp={timestamp} align={mine ? "end" : "start"} />
        {children}
        {actions}
      </div>
    </div>
  );
}

/** The bubble style of a human chat message (yours are a touch darker). */
export function chatBubbleClass(mine: boolean): string {
  return cn(
    "max-w-full rounded-2xl px-3.5 py-2.5 text-[13.5px] leading-[1.58] text-foreground",
    mine ? "rounded-tr-md bg-secondary/80" : "rounded-tl-md border-[0.5px] border-border-1 bg-card",
  );
}

/**
 * The captain's side of a chat turn: its avatar beside the reply column. The column holds the
 * live work while it runs and the folded steps + answer bubble when it's done.
 */
export function ChatCaptainColumn({
  room,
  working,
  children,
}: {
  room: ChatRoom;
  working: boolean;
  children: React.ReactNode;
}) {
  return (
    <div data-slot="chat-captain" className="flex min-w-0 items-start gap-2">
      <span className="relative mt-[22px] shrink-0">
        <CaptainAvatar avatar={room.captain.avatar} name={room.captain.name} seed={room.captain.id} size={26} />
      </span>
      <div className="flex min-w-0 flex-1 flex-col">
        <div className="flex h-5 items-center gap-1.5 px-1 text-micro">
          <span className="font-medium text-muted-foreground-1">{room.captain.name}</span>
          {working && <span className="size-1 rounded-full bg-muted-foreground-3 motion-safe:animate-pulse" aria-hidden="true" />}
        </div>
        <div className="flex min-w-0 flex-col gap-2.5">{children}</div>
      </div>
    </div>
  );
}

/** The final answer of a settled chat turn, as a bubble. */
export function ChatAnswerBubble({ children }: { children: React.ReactNode }) {
  return (
    <div
      data-slot="chat-answer"
      className="w-fit max-w-full min-w-0 rounded-2xl rounded-tl-md border-[0.5px] border-border-1 bg-card px-3.5 py-2.5"
    >
      {children}
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Queued messages                                                             */
/* -------------------------------------------------------------------------- */

/**
 * Members' messages waiting for the running turn to end: visible to everyone, with their
 * sender. The sender (or the owner) can withdraw one.
 */
export function QueuedMessages({
  threadId,
  queue,
  members,
  canModerate,
}: {
  threadId: string;
  queue: readonly QueuedMessage[];
  members: readonly WorkstreamMember[];
  canModerate?: boolean;
}) {
  const me = useAuthMe({ staleTime: 60_000 });
  const viewerId = me.data?.userId;
  const withdraw = useWithdrawQueuedMessage();
  const groups = React.useMemo(() => groupQueued(queue), [queue]);
  if (groups.length === 0) return null;
  return (
    <div data-slot="workstream-queue" aria-live="polite" className="mx-auto flex w-full max-w-[740px] flex-col gap-1 px-0.5 pb-1.5">
      <div className="flex h-5 items-center px-1 text-micro text-muted-foreground-3">
        <span>Up next{groups.length > 1 ? ` · ${groups.length}` : ""}</span>
      </div>
      {groups.map((group) => {
        const head = group[0]!;
        const person = resolveChatPerson(head.senderUserId, members, viewerId);
        const origin = messageOrigin(head.source);
        const canWithdraw = person.isYou || canModerate;
        return (
          <div
            key={head.id}
            data-slot="queued-message"
            className="glass-rise-in flex min-w-0 items-start gap-2 rounded-xl border-[0.5px] border-dashed border-border-2 bg-panel px-2.5 py-2"
          >
            <ChatPersonAvatar person={person} size={20} className="mt-px" />
            <div className="flex min-w-0 flex-1 flex-col gap-0.5">
              <div className="flex min-w-0 items-center gap-1.5 text-micro">
                <span className="font-medium text-muted-foreground-1">{person.isYou ? "You" : person.name}</span>
                <MessageOriginMark via={origin.via} where={origin.where} />
                <span className="text-muted-foreground-3">· waiting · {formatRelativeTimeAgo(head.createdAt)}</span>
              </div>
              {group.map((q) => (
                <div key={q.id} className="group/queued flex min-w-0 items-start gap-1">
                  <p className="min-w-0 flex-1 whitespace-pre-wrap break-words text-caption text-foreground/85 line-clamp-3">
                    {stripConnectorMetadata(q.message) || (q.attachments?.length ? `${q.attachments.length} attachment${q.attachments.length > 1 ? "s" : ""}` : "")}
                  </p>
                  {canWithdraw && (
                    <Tooltip>
                      <TooltipTrigger
                        render={
                          <button
                            type="button"
                            aria-label="Withdraw this message"
                            disabled={withdraw.isPending}
                            onClick={() => withdraw.mutate({ threadId, queuedId: q.id })}
                            className="inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 opacity-0 transition-opacity duration-150 hover:bg-secondary hover:text-foreground focus-visible:opacity-100 group-hover/queued:opacity-100"
                          />
                        }
                      >
                        <X className="size-3" />
                      </TooltipTrigger>
                      <TooltipContent side="top">Withdraw</TooltipContent>
                    </Tooltip>
                  )}
                </div>
              ))}
            </div>
          </div>
        );
      })}
    </div>
  );
}
