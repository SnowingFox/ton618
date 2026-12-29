import * as React from "react";
import {
  Activity,
  Check,
  Copy,
  Ellipsis,
  Hash,
  Reply,
  SmilePlus,
  SquarePen,
} from "lucide-react";
import {
  DEFAULT_REACTION_MESSAGE_KEY,
  isBotReaction,
  isOptimisticTurnId,
  useAuthMe,
  useComposerStore,
  useSetTurnReaction,
  useTurnReactions,
  type ChatBlock,
} from "@ton618/core";
import {
  Button,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  copyText,
  toast,
} from "@ton618/ui";
import {
  formatReplyPreview,
  requestFocusComposer,
} from "../composer/composer-reply-banner";
import { useChatRoom } from "../workstreams/chat-presentation";
import { ChatTraceDialog } from "./chat-trace-dialog";
import { useTraceSteps } from "./chat-trace-steps";

const EMOJIS = ["👍", "❤️", "🎉", "👀", "✅", "😂"] as const;

/** One size and stroke for every icon in the hover row, so no glyph reads heavier (TON-335). */
const ROW_ICON = { className: "size-3", strokeWidth: 1.75, "aria-hidden": true } as const;

export interface ChatMessageActionsProps {
  threadId: string;
  turnId: string;
  /** Per-bubble reaction key (e.g. "user", "assistant", or "assistant:<blockId>"). */
  messageKey?: string;
  text: string;
  /** Display name of the bubble's sender (used for structured reply references, TON-316). */
  senderName?: string;
  isMine?: boolean;
  readOnly?: boolean;
  onEdit?: () => void;
  blocks?: readonly ChatBlock[];
  captainName?: string;
  timestamp?: string;
  timestampTooltip?: string;
  /** ISO-8601 timestamp for semantic `<time dateTime>`. */
  timestampIso?: string;
  /** Render the hover timestamp inside the action row (e.g. for right-aligned user messages without a name line). */
  showTimestamp?: boolean;
}

/**
 * Capy-style borderless side-mounted sticky hover actions attached beside a chat bubble (TON-315):
 * - Left-aligned captain/teammate bubbles: right-side sticky rail with React, Reply, Copy, More.
 * - Right-aligned own bubbles: left-side sticky rail with Reply, Copy, (Edit), More + inline `<time>`.
 * Hidden at rest on both desktop and touch; revealed on hover, keyboard focus, open popup, or
 * mobile tap/long-press without overlapping adjacent messages or causing horizontal overflow.
 */
export function ChatMessageActions({
  threadId,
  turnId,
  messageKey = DEFAULT_REACTION_MESSAGE_KEY,
  text,
  senderName,
  isMine = false,
  readOnly = false,
  onEdit,
  blocks,
  captainName,
  timestamp,
  timestampTooltip,
  timestampIso,
  showTimestamp = false,
}: ChatMessageActionsProps): React.JSX.Element {
  const setReplyTo = useComposerStore((state) => state.setReplyTo);
  const reactionsQuery = useTurnReactions(threadId, turnId);
  const reactionMutation = useSetTurnReaction();
  const me = useAuthMe({ staleTime: 60_000 });
  const room = useChatRoom();
  const [copied, setCopied] = React.useState(false);
  const [traceOpen, setTraceOpen] = React.useState(false);
  const [reactOpen, setReactOpen] = React.useState(false);
  const [menuOpen, setMenuOpen] = React.useState(false);
  const canViewTrace = useTraceSteps(blocks).length > 0;
  const viewerId = room?.viewerId || me.data?.userId;
  const myEmojis = React.useMemo(() => {
    const out = new Set<string>();
    for (const r of reactionsQuery.data?.reactions ?? []) {
      const rKey = r.messageKey || DEFAULT_REACTION_MESSAGE_KEY;
      if (rKey === messageKey && !isBotReaction(r) && viewerId && r.userId === viewerId) {
        out.add(r.emoji);
      }
    }
    return out;
  }, [reactionsQuery.data?.reactions, messageKey, viewerId]);
  const isPendingTurn = isOptimisticTurnId(turnId);
  const canReact = !readOnly && !isPendingTurn && !isMine;
  const canReply = !readOnly && !isPendingTurn;
  const popupOpen = reactOpen || menuOpen;

  const toggleReaction = (emoji: string) => {
    setReactOpen(false);
    if (!canReact) return;
    reactionMutation.mutate(
      { threadId, turnId, emoji, messageKey, toggle: true },
      { onError: () => toast.error("Could not save reaction") },
    );
  };

  const copyMessage = async () => {
    if (await copyText(text)) {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1600);
    }
  };

  const reply = () => {
    if (!canReply) return;
    const resolvedSender =
      senderName?.trim() ||
      (messageKey === "user"
        ? (isMine ? me.data?.name?.trim() || "You" : "Member")
        : captainName?.trim() || room?.captain.name?.trim() || "Assistant");
    setReplyTo(threadId, {
      turnId,
      messageKey,
      senderName: resolvedSender,
      preview: formatReplyPreview(text, "Attachment"),
    });
    requestFocusComposer(threadId);
  };

  const copyLink = async () => {
    const base =
      room?.threadPath && typeof window !== "undefined"
        ? `${window.location.origin}${room.threadPath}`
        : typeof window === "undefined"
          ? ""
          : window.location.href.split("#")[0];
    if (await copyText(`${base}#turn-${turnId}`)) toast.success("Copied message link");
  };

  const copyId = async () => {
    if (await copyText(turnId)) toast.success("Copied message ID");
  };

  const timestampNode =
    showTimestamp && timestamp ? (
      <time
        data-slot="chat-action-timestamp"
        dateTime={timestampIso}
        title={timestampTooltip || timestamp}
        className="px-1 text-micro text-muted-foreground-3 tabular-nums whitespace-nowrap select-none"
      >
        {timestamp}
      </time>
    ) : null;

  return (
    <>
      <div
        data-slot="chat-message-actions"
        data-bubble-actions="true"
        data-open={popupOpen ? "true" : undefined}
        className={cn(
          "z-10 flex w-max items-start transition-opacity duration-150",
          // Mobile / touch (< sm): revealed inline below the bubble without horizontal overflow.
          "max-sm:hidden max-sm:mt-1 max-sm:w-auto max-sm:max-w-full max-sm:group-data-[revealed=true]/chatmsg:flex max-sm:focus-within:flex max-sm:data-[open=true]:flex",
          isMine ? "max-sm:justify-end" : "max-sm:justify-start",
          // Desktop (sm+): Capy borderless side-mounted sticky rail (no border, bg-popover, or shadow).
          "sm:pointer-events-none sm:absolute sm:inset-y-0 sm:flex sm:opacity-0",
          "sm:*:pointer-events-auto sm:*:sticky sm:*:top-0 md:*:top-(--scroll-fade-ramp,32px)",
          isMine ? "sm:right-full sm:justify-end sm:pr-1" : "sm:left-full sm:pl-1",
          "group-hover/chatmsg:opacity-100",
          "group-focus-within/chatmsg:opacity-100",
          "group-data-[revealed=true]/chatmsg:opacity-100",
          "data-[open=true]:opacity-100",
        )}
      >
        <div className="flex items-center gap-0.5 py-1 max-sm:flex-wrap max-sm:py-0">
          {canReact ? (
            <Popover open={reactOpen} onOpenChange={setReactOpen}>
              <PopoverTrigger
                render={
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label="React to message"
                    title="React"
                    className="text-muted-foreground-2 hover:text-foreground"
                  />
                }
              >
                <SmilePlus {...ROW_ICON} />
              </PopoverTrigger>
              <PopoverContent
                className="w-auto flex-row gap-1 p-1.5 flat-overlay"
                align={isMine ? "end" : "start"}
              >
                {EMOJIS.map((emoji) => (
                  <Button
                    key={emoji}
                    type="button"
                    aria-label={`React ${emoji}`}
                    size="icon-xs"
                    variant={myEmojis.has(emoji) ? "secondary" : "ghost"}
                    className="text-[13px]"
                    onClick={() => toggleReaction(emoji)}
                  >
                    <span aria-hidden="true">{emoji}</span>
                  </Button>
                ))}
              </PopoverContent>
            </Popover>
          ) : null}

          {canReply ? (
            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label="Reply to message"
                    onClick={reply}
                    className="text-muted-foreground-2 hover:text-foreground"
                  />
                }
              >
                <Reply {...ROW_ICON} />
              </TooltipTrigger>
              <TooltipContent side="top">Reply</TooltipContent>
            </Tooltip>
          ) : null}

          <Tooltip>
            <TooltipTrigger
              render={
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  aria-label="Copy message"
                  onClick={() => void copyMessage()}
                  className="text-muted-foreground-2 hover:text-foreground"
                />
              }
            >
              {copied ? <Check {...ROW_ICON} /> : <Copy {...ROW_ICON} />}
            </TooltipTrigger>
            <TooltipContent side="top">{copied ? "Copied" : "Copy"}</TooltipContent>
          </Tooltip>

          {!readOnly && isMine && onEdit ? (
            <Tooltip>
              <TooltipTrigger
                render={
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label="Edit message"
                    onClick={onEdit}
                    className="text-muted-foreground-2 hover:text-foreground"
                  />
                }
              >
                <SquarePen {...ROW_ICON} />
              </TooltipTrigger>
              <TooltipContent side="top">Edit</TooltipContent>
            </Tooltip>
          ) : null}

          <DropdownMenu open={menuOpen} onOpenChange={setMenuOpen}>
            <DropdownMenuTrigger
              render={
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  aria-label="More message actions"
                  title="More"
                  className="text-muted-foreground-2 hover:text-foreground"
                />
              }
            >
              <Ellipsis {...ROW_ICON} />
            </DropdownMenuTrigger>
            <DropdownMenuContent align={isMine ? "end" : "start"} className="w-44 flat-overlay">
              {canReply ? (
                <DropdownMenuItem onClick={reply}>
                  <Reply className="size-3.5" />
                  Reply
                </DropdownMenuItem>
              ) : null}
              <DropdownMenuItem onClick={() => void copyMessage()}>
                <Copy className="size-3.5" />
                Copy message
              </DropdownMenuItem>
              {!readOnly && isMine && onEdit ? (
                <DropdownMenuItem onClick={onEdit}>
                  <SquarePen className="size-3.5" />
                  Edit message
                </DropdownMenuItem>
              ) : null}
              <DropdownMenuItem onClick={() => void copyLink()}>
                <Copy className="size-3.5" />
                Copy link
              </DropdownMenuItem>
              <DropdownMenuItem onClick={() => void copyId()}>
                <Hash className="size-3.5" />
                Copy message ID
              </DropdownMenuItem>
              {canViewTrace ? (
                <DropdownMenuItem onClick={() => setTraceOpen(true)}>
                  <Activity className="size-3.5" />
                  View trace
                </DropdownMenuItem>
              ) : null}
            </DropdownMenuContent>
          </DropdownMenu>

          {timestampNode}
        </div>
      </div>

      <ChatTraceDialog
        turnId={turnId}
        threadId={threadId}
        blocks={blocks}
        captainName={captainName}
        timestamp={timestamp}
        open={traceOpen}
        onOpenChange={setTraceOpen}
      />
    </>
  );
}
