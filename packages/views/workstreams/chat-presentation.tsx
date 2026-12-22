import * as React from "react";
import { Reply, X } from "lucide-react";
import {
  useAuthMe,
  useWithdrawQueuedMessage,
  type CaptainAvatar as CaptainAvatarValue,
  type QueuedMessage,
  type WorkstreamMember,
} from "@ton618/core";
import {
  Button,
  LarkLogo,
  Skeleton,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
} from "@ton618/ui";
import { PersonAvatar } from "../automations/person-avatar";
import { CaptainAvatar } from "../captains/captain-avatar";
import { formatRelativeTimeAgo } from "../common/format";
import type { RowPlace } from "../thread/chat-row-groups";
import { useGroupEnd } from "../thread/chat-row-rhythm";
import {
  groupQueued,
  messageOrigin,
  resolveChatPerson,
  stripConnectorMetadata,
  type ChatPerson,
} from "./workstream-model";

/**
 * Chat presentation (TON-228 / TON-240): Capy captain chat layout. Agent and teammate rows sit
 * on the left with a small name line above, a bottom-aligned avatar, and a secondary bubble; your
 * own messages sit on the right with no avatar. Copy/actions and timestamps are hidden at rest
 * and appear only on hover, keyboard focus, or touch tap/long-press.
 */

/** What a turn in chat presentation needs to know about the room. */
export interface ChatRoom {
  members: readonly WorkstreamMember[];
  /** Members still loading (TON-345): unknown senders draw as same-size placeholders, not names. */
  membersPending?: boolean;
  viewerId?: string;
  captain: { id: string; name: string; avatar?: CaptainAvatarValue };
  /** Fallback sender id for legacy single-owner captain turns without a stamped senderUserId. */
  defaultSenderUserId?: string;
}

export const ChatRoomContext = React.createContext<ChatRoom | null>(null);

/** The chat room when the conversation is drawn as a chat (null = the transcript look). */
export function useChatRoom(): ChatRoom | null {
  return React.useContext(ChatRoomContext);
}

/* -------------------------------------------------------------------------- */
/* Touch reveal (tap or long-press on touch devices)                           */
/* -------------------------------------------------------------------------- */

const LONG_PRESS_MS = 450;
const INTERACTIVE_SELECTOR =
  'a, button, input, textarea, select, [role="button"], [role="menuitem"], [data-slot="attachment-thumbnail"]';

export interface TouchRevealHandlers {
  onClick: React.MouseEventHandler<HTMLElement>;
  onPointerDown: React.PointerEventHandler<HTMLElement>;
  onPointerUp: React.PointerEventHandler<HTMLElement>;
  onPointerCancel: React.PointerEventHandler<HTMLElement>;
  onPointerMove: React.PointerEventHandler<HTMLElement>;
}

function isTouchContext(pointerType?: string): boolean {
  if (pointerType === "touch") return true;
  if (typeof window === "undefined" || !window.matchMedia) return false;
  return window.matchMedia("(hover: none), (pointer: coarse)").matches;
}

/**
 * Manages tap / long-press reveal of hidden message actions + timestamps on touch devices.
 * Mouse interactions rely on pure CSS `:hover` / `:focus-within` with zero state churn.
 */
export function useTouchReveal(): {
  revealed: boolean;
  setRevealed: React.Dispatch<React.SetStateAction<boolean>>;
  containerRef: React.RefObject<HTMLDivElement | null>;
  bubbleTouchProps: TouchRevealHandlers;
} {
  const [revealed, setRevealed] = React.useState(false);
  const containerRef = React.useRef<HTMLDivElement | null>(null);
  const longPressTimerRef = React.useRef<number>(0);
  const suppressNextClickRef = React.useRef(false);
  const lastPointerTypeRef = React.useRef<string>("");

  const clearTimer = React.useCallback(() => {
    if (longPressTimerRef.current) {
      window.clearTimeout(longPressTimerRef.current);
      longPressTimerRef.current = 0;
    }
  }, []);

  React.useEffect(() => () => clearTimer(), [clearTimer]);

  React.useEffect(() => {
    if (!revealed || typeof document === "undefined") return;
    const onOutside = (event: PointerEvent) => {
      const target = event.target as HTMLElement | null;
      if (!target) return;
      if (containerRef.current?.contains(target)) return;
      if (
        target.closest(
          '[data-slot="popover-content"], [data-slot="dropdown-menu-content"], [data-slot="dialog-content"]',
        )
      ) {
        return;
      }
      setRevealed(false);
    };
    document.addEventListener("pointerdown", onOutside, true);
    return () => document.removeEventListener("pointerdown", onOutside, true);
  }, [revealed]);

  const onPointerDown: React.PointerEventHandler<HTMLElement> = React.useCallback(
    (event) => {
      lastPointerTypeRef.current = event.pointerType;
      clearTimer();
      if (event.pointerType !== "touch") return;
      longPressTimerRef.current = window.setTimeout(() => {
        longPressTimerRef.current = 0;
        suppressNextClickRef.current = true;
        setRevealed(true);
      }, LONG_PRESS_MS);
    },
    [clearTimer],
  );

  const onClick: React.MouseEventHandler<HTMLElement> = React.useCallback((event) => {
    if (suppressNextClickRef.current) {
      suppressNextClickRef.current = false;
      return;
    }
    if (!isTouchContext(lastPointerTypeRef.current)) return;
    const target = event.target as HTMLElement | null;
    if (target?.closest(INTERACTIVE_SELECTOR)) return;
    if (typeof window !== "undefined" && window.getSelection()?.toString()) return;
    setRevealed((prev) => !prev);
  }, []);

  const bubbleTouchProps = React.useMemo<TouchRevealHandlers>(
    () => ({
      onClick,
      onPointerDown,
      onPointerUp: clearTimer,
      onPointerCancel: clearTimer,
      onPointerMove: clearTimer,
    }),
    [onClick, onPointerDown, clearTimer],
  );

  return { revealed, setRevealed, containerRef, bubbleTouchProps };
}

interface ChatRowRevealContextValue {
  revealed: boolean;
  /** The row has no name line, so its messages show their time in the hover actions (TON-382). */
  continues: boolean;
}

const ChatRowRevealContext = React.createContext<ChatRowRevealContextValue | null>(null);

export function useChatRowReveal(): ChatRowRevealContextValue | null {
  return React.useContext(ChatRowRevealContext);
}

/* -------------------------------------------------------------------------- */
/* Avatars, labels, and thinking state                                         */
/* -------------------------------------------------------------------------- */

/**
 * True while the room's members are still loading and this sender is not known yet (TON-345):
 * their name and face draw as placeholders of the same size instead of "Former member".
 */
function useSenderPending(person: ChatPerson): boolean {
  const room = useChatRoom();
  if (!room?.membersPending || person.isYou || !person.userId) return false;
  return !room.members.some((m) => m.userId === person.userId);
}

/** A person's face for the chat column (picture or neutral glyph, never a letter tile). */
export function ChatPersonAvatar({
  person,
  size = 24,
  className,
}: {
  person: ChatPerson;
  size?: number;
  className?: string;
}) {
  const pending = useSenderPending(person);
  if (pending) {
    return (
      <Skeleton
        data-slot="chat-person-pending"
        className={cn("shrink-0 rounded-full", className)}
        style={{ width: size, height: size }}
      />
    );
  }
  return (
    <PersonAvatar
      url={person.avatarUrl}
      seed={person.userId || person.name}
      size={size}
      className={className}
    />
  );
}

/** Small origin mark beside a sender's name: "from Lark · Billing v2 room" (TON-229 seam). */
export function MessageOriginMark({
  via,
  where,
}: {
  via: "lark" | "slack" | "";
  where?: string;
}) {
  if (!via) return null;
  const label = via === "lark" ? "Lark" : "Slack";
  return (
    <span
      data-slot="message-origin"
      className="inline-flex min-w-0 items-center gap-1 text-micro text-muted-foreground-3"
    >
      {via === "lark" ? <LarkLogo className="size-3 shrink-0" aria-hidden="true" /> : null}
      <span className="truncate">
        from {label}
        {where ? ` · ${where}` : ""}
      </span>
    </span>
  );
}

/** The avatar beside a group's last message. Its place stays, so no bubble moves when it does. */
function GroupAvatar({ place, children }: { place?: RowPlace; children: React.ReactNode }) {
  const last = useGroupEnd(place);
  return (
    <span data-slot="chat-avatar" className="col-start-1 row-start-2 flex min-h-6.5 w-6 self-end pb-0.5">
      {last && children}
    </span>
  );
}

/**
 * The time of a message without a name line (TON-382), in the corner of its row on hover, focus or
 * tap. Messages with hover actions show it there instead.
 */
function RowTime({ timestamp, tooltip, iso }: { timestamp?: string; tooltip?: string; iso?: string }) {
  if (!timestamp) return null;
  return (
    <time
      data-slot="chat-timestamp"
      dateTime={iso}
      title={tooltip || timestamp}
      className="pointer-events-none absolute right-0 bottom-0 z-10 rounded-sm bg-panel px-1 text-[10.5px] leading-4 text-muted-foreground-2 tabular-nums opacity-0 transition-opacity duration-150 group-hover/chatgroup:opacity-100 group-focus-within/chatgroup:opacity-100 group-data-[revealed=true]/chatgroup:opacity-100 group-has-[[data-slot=chat-action-timestamp]]/chatgroup:hidden"
    >
      {timestamp}
    </time>
  );
}

/** The name line above a teammate's chat message: name, origin mark, hover-only timestamp. */
function SenderLine({
  person,
  origin,
  timestamp,
  timestampTooltip,
  timestampIso,
}: {
  person: ChatPerson;
  origin?: { via: "lark" | "slack" | ""; where?: string };
  timestamp?: string;
  timestampTooltip?: string;
  timestampIso?: string;
}) {
  const pending = useSenderPending(person);
  return (
    <div
      data-slot="chat-sender"
      className="mb-0.5 flex h-4 min-w-0 items-center gap-1.5 px-0.5 text-micro"
    >
      {pending ? (
        <Skeleton className="h-2.5 w-20 rounded-[3px]" />
      ) : (
        <span className="min-w-0 truncate font-medium text-muted-foreground-2">{person.name}</span>
      )}
      {origin && <MessageOriginMark via={origin.via} where={origin.where} />}
      {timestamp && (
        <time
          data-slot="chat-timestamp"
          dateTime={timestampIso}
          title={timestampTooltip || timestamp}
          className="shrink-0 text-[10.5px] text-muted-foreground-2 tabular-nums opacity-0 transition-opacity duration-150 group-hover/chatmsg:opacity-100 group-focus-within/chatmsg:opacity-100 group-data-[revealed=true]/chatmsg:opacity-100 group-has-[[data-open=true]]/chatmsg:opacity-100"
        >
          {timestamp}
        </time>
      )}
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Human & captain message rows                                                */
/* -------------------------------------------------------------------------- */

/**
 * A human message in a chat: others sit on the left with a bottom-aligned avatar and name line
 * above; your own messages sit on the right with no avatar or "You" header. Hover/focus/tap
 * actions sit beside the bubble and stay hidden at rest.
 */
export function ChatHumanMessage({
  person,
  origin,
  timestamp,
  timestampTooltip,
  timestampIso,
  replyHeader,
  children,
  actions,
  reactions,
  place,
}: {
  person: ChatPerson;
  origin?: { via: "lark" | "slack" | ""; where?: string };
  timestamp?: string;
  timestampTooltip?: string;
  timestampIso?: string;
  replyHeader?: React.ReactNode;
  children: React.ReactNode;
  actions?: React.ReactNode;
  reactions?: React.ReactNode;
  /** Where the message sits in its group (TON-382); on its own without one. */
  place?: RowPlace;
}) {
  const mine = person.isYou;
  const continues = place?.name === false;
  const { revealed, containerRef, bubbleTouchProps } = useTouchReveal();

  if (mine) {
    return (
      <div
        ref={containerRef}
        data-slot="chat-human-message"
        data-sender={person.userId || undefined}
        data-revealed={revealed ? "true" : undefined}
        className="group/chatmsg group/prompt flex min-w-0 justify-end"
      >
        <div className="flex w-full min-w-0 flex-col items-end">
          {origin?.via && (
            <div className="mb-0.5 flex h-4 items-center gap-1.5 px-0.5 text-micro">
              <MessageOriginMark via={origin.via} where={origin.where} />
            </div>
          )}
          {replyHeader}
          <div
            data-slot="chat-bubble-anchor"
            className="relative flex w-fit max-w-[92%] min-w-0 flex-col items-end sm:max-w-[77%]"
            {...bubbleTouchProps}
          >
            {children}
            {actions}
          </div>
          {reactions}
        </div>
      </div>
    );
  }

  return (
    <div
      ref={containerRef}
      data-slot="chat-human-message"
      data-sender={person.userId || undefined}
      data-revealed={revealed ? "true" : undefined}
      className="group/chatmsg group/prompt group/chatgroup relative grid min-w-0 grid-cols-[1.5rem_minmax(0,1fr)] gap-x-2"
    >
      {continues ? (
        <span className="sr-only">{person.name}</span>
      ) : (
        <div className="col-start-2 row-start-1 min-w-0">
          <SenderLine
            person={person}
            origin={origin}
            timestamp={timestamp}
            timestampTooltip={timestampTooltip}
            timestampIso={timestampIso}
          />
        </div>
      )}
      <GroupAvatar place={place}>
        <ChatPersonAvatar
          person={person}
          size={24}
          className="size-6 rounded-(--radius-inner)"
        />
      </GroupAvatar>
      <div className="col-start-2 row-start-2 flex min-w-0 flex-col items-start">
        {replyHeader}
        <div
          data-slot="chat-bubble-anchor"
          className="relative flex w-fit max-w-[92%] min-w-0 flex-col items-start sm:max-w-[77%]"
          {...bubbleTouchProps}
        >
          {children}
          {actions}
        </div>
        {reactions}
      </div>
      {continues && <RowTime timestamp={timestamp} tooltip={timestampTooltip} iso={timestampIso} />}
    </div>
  );
}

/** The bubble style of a human chat message. */
export function chatBubbleClass(mine: boolean): string {
  return cn(
    "w-fit min-w-0 max-w-full rounded-2xl px-2.5 py-1.5 text-[12.5px] leading-[1.55]",
    mine
      ? "rounded-br-md bg-chat-bubble-mine text-chat-bubble-mine-foreground"
      : "rounded-bl-md bg-secondary/80 text-foreground",
  );
}

/**
 * The captain's side of a chat turn: bottom-aligned avatar beside a small name line and the
 * secondary answer bubble. Hover/focus/tap reveals the time. In a group (`place`, TON-382) only the
 * first row has the name line and only the last the avatar.
 */
export function ChatCaptainColumn({
  room,
  working,
  timestamp,
  timestampTooltip,
  timestampIso,
  alwaysShowTime = false,
  place,
  children,
}: {
  room: Pick<ChatRoom, "captain">;
  working: boolean;
  timestamp?: string;
  timestampTooltip?: string;
  timestampIso?: string;
  /** Keep the time visible at rest (a captain's message inside a crew thread, TON-349). */
  alwaysShowTime?: boolean;
  place?: RowPlace;
  children: React.ReactNode;
}) {
  const { revealed, containerRef, bubbleTouchProps } = useTouchReveal();
  const continues = place?.name === false;
  const revealContext = React.useMemo(() => ({ revealed, continues }), [revealed, continues]);

  return (
    <ChatRowRevealContext.Provider value={revealContext}>
      <div
        ref={containerRef}
        data-slot="chat-captain"
        data-revealed={revealed ? "true" : undefined}
        className="group/chatrow group/chatgroup relative grid min-w-0 grid-cols-[1.5rem_minmax(0,1fr)] gap-x-2"
      >
        {continues ? <span className="sr-only">{room.captain.name}</span> : <div className="col-start-2 row-start-1 mb-0.5 flex h-4 min-w-0 items-center gap-1.5 px-0.5 text-micro">
          <span className="font-medium text-muted-foreground-2">{room.captain.name}</span>
          {!working && timestamp && (
            <time
              data-slot="chat-timestamp"
              dateTime={timestampIso}
              title={timestampTooltip || timestamp}
              className={cn(
                "shrink-0 text-[10.5px] text-muted-foreground-2 tabular-nums",
                !alwaysShowTime &&
                  "opacity-0 transition-opacity duration-150 group-hover/chatrow:opacity-100 group-focus-within/chatrow:opacity-100 group-data-[revealed=true]/chatrow:opacity-100 group-has-[[data-open=true]]/chatrow:opacity-100",
              )}
            >
              {timestamp}
            </time>
          )}
        </div>}
        <GroupAvatar place={place}>
          <CaptainAvatar
            avatar={room.captain.avatar}
            name={room.captain.name}
            seed={room.captain.id}
            size={24}
            className="size-6 rounded-(--radius-inner)"
          />
        </GroupAvatar>
        {/* Cards don't outdent here: it would eat the gap to the avatar (TON-380). */}
        <div className="col-start-2 row-start-2 flex w-full min-w-0 flex-col gap-1 [--ui-tool-call-card-outdent:0px]" {...bubbleTouchProps}>
          {children}
        </div>
        {continues && !working && <RowTime timestamp={timestamp} tooltip={timestampTooltip} iso={timestampIso} />}
      </div>
    </ChatRowRevealContext.Provider>
  );
}

/** The answer bubble of a chat turn, using secondary surface and bottom-left alignment. */
export function ChatAnswerBubble({
  children,
  bubbleRef,
  growing = false,
}: {
  children: React.ReactNode;
  /** The bubble element, for the streaming size transition (TON-335). */
  bubbleRef?: React.Ref<HTMLDivElement>;
  /** Size is driven by the streaming content: ease width/height and clip while it changes. */
  growing?: boolean;
}) {
  return (
    <div
      ref={bubbleRef}
      data-slot="chat-answer"
      data-growing={growing || undefined}
      className={cn(
        "w-fit max-w-full min-w-0 rounded-2xl rounded-bl-md bg-secondary/80 px-2.5 py-1.5",
        growing && "overflow-hidden transition-[width,height] duration-[var(--motion-base)] ease-[var(--motion-ease)] motion-reduce:transition-none",
      )}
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
    <div
      data-slot="workstream-queue"
      aria-live="polite"
      className="mx-auto flex w-full max-w-[var(--conversation-width,740px)] flex-col gap-1 px-0.5 pb-1.5"
    >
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
                <span className="font-medium text-muted-foreground-1">
                  {person.isYou ? "You" : person.name}
                </span>
                <MessageOriginMark via={origin.via} where={origin.where} />
                <span className="text-muted-foreground-3">
                  · waiting · {formatRelativeTimeAgo(head.createdAt)}
                </span>
              </div>
              {group.map((q) => (
                <div key={q.id} className="group/queued flex min-w-0 items-start gap-1">
                  <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                    {q.replyTo && (
                      <div
                        data-slot="queued-reply-ref"
                        className="flex min-w-0 items-center gap-1 text-micro text-muted-foreground-3"
                      >
                        <Reply className="size-3 shrink-0" aria-hidden="true" />
                        <span className="shrink-0 font-medium text-muted-foreground-2">
                          {q.replyTo.senderName}
                        </span>
                        {q.replyTo.preview ? (
                          <span className="min-w-0 truncate">{q.replyTo.preview}</span>
                        ) : null}
                      </div>
                    )}
                    <p className="min-w-0 whitespace-pre-wrap break-words text-caption text-foreground/85 line-clamp-3">
                      {stripConnectorMetadata(q.message) ||
                        (q.attachments?.length
                          ? `${q.attachments.length} attachment${q.attachments.length > 1 ? "s" : ""}`
                          : "")}
                    </p>
                  </div>
                  {canWithdraw && (
                    <Tooltip>
                      <TooltipTrigger
                        render={
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon-xs"
                            aria-label="Withdraw this message"
                            disabled={withdraw.isPending}
                            onClick={() => withdraw.mutate({ threadId, queuedId: q.id })}
                            className="size-5 shrink-0 text-muted-foreground-3 opacity-0 transition-opacity duration-150 focus-visible:opacity-100 group-hover/queued:opacity-100"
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
